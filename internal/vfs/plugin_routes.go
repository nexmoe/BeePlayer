package vfs

import (
	"bytes"
	"context"
	"io"
	"math"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/nexmoe/BeePlayer/internal/logger"
	"github.com/nexmoe/BeePlayer/internal/model"
)

// PlaybackRoute keeps ephemeral credentials and timeline evidence within the
// playback request. Short-lived menu measurements exclude the stream itself.
type PlaybackRoute struct {
	Stream      PluginStream
	TimelineID  [32]byte
	TTFBMillis  int64
	duration    float64
	cuts        []float64
	score       float64
	height      int
	sampleBytes int
	firstBytes  int
	firstBody   time.Duration
	nextBody    time.Duration
	nextTTFB    int64
	measurement StreamNetworkSample
	size        StreamSize
}

type routeHistory struct {
	mu      sync.Mutex
	hosts   map[string]routeRecord
	samples map[[32]byte]PlaybackRoute
}
type routeRecord struct {
	at      time.Time
	penalty float64
}

func (h *routeHistory) penalty(host string) float64 {
	h.mu.Lock()
	defer h.mu.Unlock()
	prev := h.hosts[host]
	if time.Since(prev.at) > 10*time.Minute {
		return 0
	}
	return prev.penalty
}

func (h *routeHistory) record(host string, success bool) float64 {
	h.mu.Lock()
	defer h.mu.Unlock()
	prev := h.hosts[host]
	if time.Since(prev.at) > 10*time.Minute {
		prev.penalty = 0
	}
	prev.at = time.Now()
	prev.penalty *= .65
	if !success {
		prev.penalty += .35
	}
	if h.hosts == nil || len(h.hosts) >= 256 {
		h.hosts = make(map[string]routeRecord)
	}
	h.hosts[host] = prev
	return prev.penalty
}

type StreamNetworkSample = model.StreamNetworkSample

// ProbeStreamDetails uses the same manifest and media bytes for size,
// quality, throughput and ranking. A second size pass would duplicate the
// first segment and distort the transfer sample on a warm connection.
func (s *PluginSource) ProbeStreamDetails(ctx context.Context, stream PluginStream) (StreamSize, StreamNetworkSample) {
	if route, ok := s.recentRoute(stream); ok {
		logRouteSample("menu", route, true, 0)
		return route.size, route.measurement
	}
	if !enterPlaybackProbe(ctx) {
		return StreamSize{}, StreamNetworkSample{}
	}
	defer leavePlaybackProbe()
	// A concurrent startup or detail may have finished this row in the queue.
	if route, ok := s.recentRoute(stream); ok {
		logRouteSample("menu", route, true, 0)
		return route.size, route.measurement
	}
	start := time.Now()
	timeout, done := context.WithTimeout(ctx, PlaybackProbeBudget)
	defer done()
	route := s.samplePlaybackRoute(timeout, stream, routeProbe{})
	if ctx.Err() == nil {
		route = s.rememberRoute(route)
	}
	logRouteSample("menu", route, false, time.Since(start))
	return route.size, route.measurement
}

func (s *PluginSource) ProbeStreamNetwork(ctx context.Context, stream PluginStream) StreamNetworkSample {
	_, sample := s.ProbeStreamDetails(ctx, stream)
	return sample
}

func (s *PluginSource) probeRoute(ctx context.Context, stream PluginStream, pos float64) PlaybackRoute {
	return s.samplePlaybackRoute(ctx, stream, routeProbe{position: pos, recordHistory: true, recovery: pos > 0})
}

type routeProbe struct {
	position                float64
	recordHistory, recovery bool
}

// Segment ranges need an offset into a larger object. Leave those to the player.
func (t *mediaTimeline) probeSegment(pos float64) (*url.URL, float64) {
	for _, seg := range t.parts {
		if pos >= seg.seconds {
			pos -= seg.seconds
			continue
		}
		if seg.bytes > 0 {
			return nil, 0
		}
		u, err := t.base.Parse(seg.uri)
		if err != nil || t.base.Scheme == "https" && u.Scheme != "https" {
			return nil, 0
		}
		return u, seg.seconds
	}
	return nil, 0
}

func (s *PluginSource) samplePlaybackRoute(ctx context.Context, stream PluginStream, probe routeProbe) (out PlaybackRoute) {
	out.Stream = stream
	origin, err := url.Parse(stream.URL)
	if err != nil || origin.Hostname() == "" {
		return
	}
	var quality videoHeights
	for _, variant := range stream.Variants {
		quality.declared(variant.Resolution)
	}
	defer func() {
		if quality.high > 0 {
			out.height = quality.high
			out.size.Resolution = quality.label()
		}
		measured := out.measurement.BytesPerSecond > 0
		if ctx.Err() != nil && !measured {
			return
		}
		var factor float64
		if probe.recordHistory {
			factor = 1 - s.routes.record(origin.Hostname(), measured)
		} else {
			factor = 1 - .65*s.routes.penalty(origin.Hostname())
		}
		if measured {
			out.measurement.Height = out.height
			out.measurement.HistoryPenalty = 1 - factor
			out.score = float64(out.measurement.BytesPerSecond) * factor
		}
	}()
	p := sizeProbe{source: s, stream: stream, ctx: ctx, quality: &quality}
	media := origin
	var sample *url.URL
	var firstSeconds, secondSeconds float64
	format := strings.ToLower(stream.Format)
	if format == "hls" || format == "m3u8" || strings.HasSuffix(strings.ToLower(origin.Path), ".m3u8") {
		timeline := p.timeline(origin, nil)
		if timeline == nil {
			return
		}
		out.duration, out.cuts = timeline.duration, timeline.cuts
		if len(timeline.rates) > 1 || len(timeline.rates) == 1 && timeline.rates[0].average {
			out.size = timeline.declaredSize()
		}
		out.TimelineID = timeline.timelineID
		// mpv opens the first segment even when resuming. Use the other
		// sample at the seek target, or at 30 seconds on a fresh start.
		pos := 0.0
		if probe.recovery {
			pos = probe.position
		}
		media, firstSeconds = timeline.probeSegment(pos)
		if media == nil {
			return
		}
		if !probe.recovery && (timeline.duration >= 90 || probe.position > 0) {
			target := probe.position
			if target <= 0 {
				target = 30
			}
			sample, secondSeconds = timeline.probeSegment(target)
			if sample == nil {
				return
			}
		}
	} else if format == "dash" || format == "mpd" || strings.HasSuffix(strings.ToLower(origin.Path), ".mpd") {
		return
	}
	first := p.sampleRoute(media, routeSampleBytes)
	out.sampleBytes = first.sampleBytes
	out.firstBytes, out.firstBody = first.sampleBytes, first.body
	// A loaded player's selector can use the media lengths already read
	// during startup. HLS segment sizes are estimates, never file sizes.
	bytes, seconds := float64(first.length), firstSeconds
	if first.length <= 0 {
		seconds = 0
	}
	if quality.high == 0 {
		quality.add(first.height)
	}
	out.TTFBMillis = first.ttfb
	if first.sampleBytes > 0 {
		out.measurement = StreamNetworkSample{TTFBMillis: first.ttfb, BytesPerSecond: routeThroughput(first)}
		if first.length > 0 && firstSeconds > 0 {
			out.measurement.RequiredBytesPerSecond = first.segmentRate(firstSeconds)
		}
	}
	if sample != nil && sample.String() != media.String() && first.sampleBytes > 0 {
		// Spend the unused part of a short intro's allowance on the
		// actual episode, without increasing the two-segment byte budget.
		other := p.sampleRoute(sample, max(routeSampleBytes, 2*routeSampleBytes-first.sampleBytes))
		out.sampleBytes += other.sampleBytes
		out.nextBody, out.nextTTFB = other.body, other.ttfb
		if first.length > 0 && other.length > 0 {
			bytes += float64(other.length)
			seconds += secondSeconds
		} else {
			// A short opening alone cannot predict the full episode size.
			seconds = 0
		}
		// Some single-rendition masters mislabel the actual video. Require
		// two matching headers so one insert cannot change a declared tier.
		if quality.low == quality.high && first.height > 0 && first.height == other.height {
			quality = videoHeights{}
			quality.add(first.height)
		} else if quality.high == 0 {
			quality.add(other.height)
		}
		if other.sampleBytes == 0 {
			out.measurement = StreamNetworkSample{}
		} else {
			out.measurement.BytesPerSecond = routeThroughput(first, other)
			if other.length > 0 {
				out.measurement.RequiredBytesPerSecond = max(out.measurement.RequiredBytesPerSecond, other.segmentRate(secondSeconds))
			}
		}
	}
	out.size.DurationSeconds = out.duration
	if out.duration == 0 {
		out.size.DurationSeconds = first.duration
		out.size.Bytes = first.length
	} else if out.size.Bytes == 0 && seconds > 0 && bytes*out.duration/seconds < math.MaxInt64 {
		out.size.Bytes = int64(math.Round(bytes * out.duration / seconds))
		out.size.Estimated = true
	}
	return
}

// Account for request latency in each segment's download window.
func (r routeSample) segmentRate(seconds float64) int64 {
	window := seconds - float64(r.ttfb)/1000
	if window <= 0 || float64(r.length)/window >= math.MaxInt64 {
		return math.MaxInt64
	}
	return int64(math.Ceil(float64(r.length) / window))
}

type routeSample struct {
	duration      float64
	length        int64
	sampleBytes   int
	ttfb          int64
	body, elapsed time.Duration
	height        int
}

// Pool timed payloads by actual bytes and body time. The request latency
// already reduces the segment's download window in segmentRate. A fully
// buffered intro has no useful transfer clock and must not set the speed
// of the next segment. If every read was a burst, use end-to-end time.
func routeThroughput(samples ...routeSample) int64 {
	var timedBytes, totalBytes int
	var body, elapsed time.Duration
	for _, s := range samples {
		totalBytes += s.sampleBytes
		elapsed += s.elapsed
		if s.body >= 10*time.Millisecond {
			timedBytes += s.sampleBytes
			body += s.body
		}
	}
	if timedBytes == 0 {
		timedBytes, body = totalBytes, max(2*time.Millisecond, elapsed)
	}
	return int64(min(float64(timedBytes)/body.Seconds(), routeMaxBytesPerSec))
}

const (
	routeSampleBytes    = 256 << 10
	routeMP4SampleBytes = 1 << 20
	routeSampleBodyCap  = 650 * time.Millisecond
	routeMaxBytesPerSec = 50 * 1024 * 1024
)

func (p sizeProbe) sampleRoute(media *url.URL, limit int) (result routeSample) {
	begin := time.Now()
	// Limit the body separately so a slow extension cannot cancel metadata
	// requests or the other candidates in the startup comparison.
	transfer := p
	ctx, cancel := context.WithCancel(p.ctx)
	defer cancel()
	transfer.ctx = ctx
	resp := transfer.request(media, "GET", false)
	if resp == nil {
		return
	}
	data := result.measure(resp, begin, cancel, limit)
	if result.sampleBytes > 0 {
		result.length = mediaLength(resp)
		result.height, result.duration = p.videoInfo(media, data, result.length)
	}
	return
}

// Close the body before following any MP4 offset. Metadata requests must
// neither prolong the initial transfer nor count against its measured rate.
func (result *routeSample) measure(resp *http.Response, begin time.Time, cancel context.CancelFunc, limit int) (prefix []byte) {
	defer resp.Body.Close()
	ct := strings.ToLower(resp.Header.Get("Content-Type"))
	if (resp.StatusCode != 200 && resp.StatusCode != 206) || strings.HasPrefix(ct, "text/") || strings.Contains(ct, "json") || strings.Contains(ct, "mpegurl") {
		return
	}
	data := make([]byte, limit)
	n, err := resp.Body.Read(data)
	if n <= 0 || err != nil && err != io.EOF {
		return
	}
	first := time.Now()
	result.ttfb = max(1, first.Sub(begin).Milliseconds())
	total := n
	bodyDeadline := first.Add(routeSampleBodyCap)
	// A read can block even before the first 256 KiB. Bound every body,
	// including short HLS segments, independently of the outer probe.
	timer := time.AfterFunc(time.Until(bodyDeadline), cancel)
	defer timer.Stop()
	for err == nil && time.Now().Before(bodyDeadline) {
		if total == len(data) {
			// A cold progressive download can still be ramping up after
			// 256 KiB. Continue the same response under the same deadline.
			if total != routeSampleBytes || string(data[4:8]) != "ftyp" || mediaLength(resp) < routeMP4SampleBytes {
				break
			}
			data = slices.Grow(data, routeMP4SampleBytes-total)[:routeMP4SampleBytes]
		}
		n, err = resp.Body.Read(data[total:])
		if n > 0 {
			total += n
		}
		if err != nil {
			// A stalled connection with only a tiny prefix is not
			// evidence that the segment is playable.
			if !time.Now().Before(bodyDeadline) && total >= 16<<10 {
				break
			}
			if err != io.EOF {
				return
			}
			break
		}
	}
	end := time.Now()
	result.body, result.elapsed = end.Sub(first), end.Sub(begin)
	sample := bytes.TrimSpace(data[:total])
	if total < 188 || bytes.HasPrefix(sample, []byte("<")) || bytes.HasPrefix(sample, []byte("#EXTM3U")) {
		return
	}
	result.sampleBytes = total
	return data[:total]
}

func (r PlaybackRoute) rank() model.StreamRank {
	return model.StreamRank{Size: r.size, Height: r.height, Speed: r.score, TTFBMillis: r.TTFBMillis, RequiredBytesPerSecond: r.measurement.RequiredBytesPerSecond}
}

func comparePlaybackRoutes(a, b PlaybackRoute) int {
	return model.CompareStreamRanks(a.rank(), b.rank())
}

// PlaybackProbeBudget is the shared time limit for measuring a candidate.
const PlaybackProbeBudget = 4500 * time.Millisecond

// RankPlaybackRoutes waits for all candidates within the startup budget.
// If none complete, the original stream still gets the player's full timeout.
func (s *PluginSource) RankPlaybackRoutes(parent context.Context, stream PluginStream) []PlaybackRoute {
	return s.RankPlaybackRoutesAt(parent, stream, 0)
}

// RankPlaybackRoutesAt samples the saved position when starting without a
// fresh menu comparison. An explicit selection keeps its original route.
func (s *PluginSource) RankPlaybackRoutesAt(parent context.Context, stream PluginStream, position float64) []PlaybackRoute {
	return s.rankPlaybackRoutes(parent, stream, position, true, PlaybackProbeBudget)
}

// PreviewPlaybackSource applies the startup ranking to the same eligible
// candidates without changing host history. Playback resolves and ranks afresh.
func (s *PluginSource) PreviewPlaybackSource(ctx context.Context, stream PluginStream) string {
	route := s.rankPlaybackRoutes(ctx, stream, 0, false, 8000*time.Millisecond)[0]
	if len(stream.Alternatives) > 0 && route.score == 0 {
		return ""
	}
	return route.Stream.SourceLabel
}

func (s *PluginSource) rankPlaybackRoutes(parent context.Context, stream PluginStream, position float64, recordHistory bool, budget time.Duration) []PlaybackRoute {
	alternatives := stream.Alternatives
	stream.Alternatives = nil
	fallback := []PlaybackRoute{{Stream: stream}}
	if len(alternatives) == 0 {
		return fallback
	}
	candidates := append([]PluginStream{stream}, alternatives[:min(11, len(alternatives))]...)
	phase := "preview"
	if recordHistory {
		phase = "startup"
	}
	start := time.Now()
	routes, pending := s.probeCandidates(parent, candidates, position, budget, phase)
	winner := stream
	if len(routes) > 0 {
		winner = routes[0].Stream
	} else if len(pending) > 0 {
		winner = pending[0]
		fallback[0].Stream = winner
	}
	logger.Event(logger.General, logger.LevelDebug, "playback.route_selected",
		logger.Field{Key: "phase", Value: phase},
		logger.Field{Key: "source", Value: routeLogLabel(winner)},
		logger.Field{Key: "position_s", Value: position},
		logger.Field{Key: "candidates", Value: len(candidates)},
		logger.Field{Key: "measured", Value: len(routes)},
		logger.Field{Key: "pending", Value: len(pending)},
		logger.Field{Key: "fallback", Value: len(routes) == 0},
		logger.Field{Key: "elapsed_ms", Value: time.Since(start).Milliseconds()})
	if len(routes) == 0 {
		return fallback
	}
	primary := routes[0]
	keep := routes[:1]
	for _, route := range routes[1:] {
		if primary.matches(route, primary.duration) {
			keep = append(keep, route)
		}
	}
	// Slow origins must not delay startup. They remain provisional until
	// recovery rechecks the exact playback timeline and requested segment.
	if primary.duration > 0 && primary.Stream.Language != "" && (primary.Stream.AdFilter == nil || primary.TimelineID != [32]byte{}) {
		for _, alt := range pending {
			if alt.Language == primary.Stream.Language && alt.SourceGroup == primary.Stream.SourceGroup && alt.SourceGroup != "" {
				keep = append(keep, PlaybackRoute{Stream: alt})
			}
		}
	}
	return keep
}

func (s *PluginSource) probeCandidates(parent context.Context, candidates []PluginStream, position float64, budget time.Duration, phase string) ([]PlaybackRoute, []PluginStream) {
	if !enterPlaybackProbe(parent) {
		return nil, candidates
	}
	defer leavePlaybackProbe()
	// When origins are tested serially, a broken first site must not use
	// the entire window and then be selected by fallback. Allow more time
	// only until we have a usable result, with a per-site deadline.
	window := budget
	if phase == "startup" {
		window = 3 * budget
	}
	ctx, cancel := context.WithTimeout(parent, window)
	defer cancel()
	deadline := time.Now().Add(budget)
	var routes []PlaybackRoute
	var pending []PluginStream
	// An offline comparison is not a recommendation. Let a new playback
	// attempt recover from an outage instead of replaying only failures.
	retryFailures := phase == "startup" && len(candidates) != 0
	if retryFailures {
		for _, stream := range candidates {
			if route, ok := s.recentRoute(stream); !ok || route.score > 0 {
				retryFailures = false
				break
			}
		}
	}
	// Read every cached result even when the first uncached route is slow.
	// A partial cold start leaves the rest to the player's background pass.
	for _, stream := range candidates {
		var route PlaybackRoute
		var reused bool
		start := time.Now()
		if phase != "recovery" && !retryFailures {
			route, reused = s.recentRoute(stream)
		}
		if !reused {
			if ctx.Err() != nil || len(routes) != 0 && time.Now().After(deadline) {
				pending = append(pending, stream)
				continue
			}
			probe := routeProbe{position: position, recordHistory: phase != "preview", recovery: phase == "recovery"}
			until := time.Now().Add(PlaybackProbeBudget)
			if len(routes) != 0 && deadline.Before(until) {
				until = deadline
			}
			request, done := context.WithDeadline(ctx, until)
			route = s.samplePlaybackRoute(request, stream, probe)
			timedOut := request.Err() != nil
			done()
			if timedOut && route.score <= 0 {
				pending = append(pending, stream)
				continue
			}
			if phase != "recovery" && parent.Err() == nil {
				route = s.rememberRoute(route)
			}
		}
		logRouteSample(phase, route, reused, time.Since(start))
		if route.score > 0 {
			routes = append(routes, route)
			if phase == "recovery" && route.rank().Fluent() && route.height >= 640 && route.score >= 2<<20 {
				break
			}
		}
	}
	model.SortStreamRanks(routes, PlaybackRoute.rank)
	return routes, pending
}

func (r PlaybackRoute) matches(alt PlaybackRoute, duration float64) bool {
	if r.Stream.AdFilter != nil || alt.Stream.AdFilter != nil {
		if r.TimelineID == [32]byte{} || r.TimelineID != alt.TimelineID {
			return false
		}
	}
	if r.duration <= 0 || duration <= 0 || alt.duration <= 0 || r.Stream.SourceGroup == "" || r.Stream.SourceGroup != alt.Stream.SourceGroup ||
		r.Stream.Language == "" || r.Stream.Language != alt.Stream.Language || len(r.cuts) != len(alt.cuts) {
		return false
	}
	// Seek to an equivalent presentation time only for very close edits.
	tolerance := min(2., duration*.002)
	if math.Abs(r.duration-duration) > tolerance || math.Abs(alt.duration-duration) > tolerance {
		return false
	}
	for i, t := range r.cuts {
		if math.Abs(t-alt.cuts[i]) > tolerance {
			return false
		}
	}
	return true
}

// RecoverPlaybackRoutes checks the actual target segment rather than assuming
// that a route probed minutes ago still works. Never return to the failing URL.
func (s *PluginSource) RecoverPlaybackRoutes(ctx context.Context, routes []PlaybackRoute, position, duration float64) []PlaybackRoute {
	if len(routes) < 2 {
		return nil
	}
	if u, err := url.Parse(routes[0].Stream.URL); err == nil {
		s.routes.record(u.Hostname(), false)
	}
	var candidates []PluginStream
	for _, alt := range routes[1:] {
		if alt.Stream.Expired() || alt.Stream.URL == routes[0].Stream.URL {
			continue
		}
		if alt.duration == 0 || routes[0].matches(alt, duration) {
			candidates = append(candidates, alt.Stream)
		}
	}
	var good []PlaybackRoute
	probed, _ := s.probeCandidates(ctx, candidates, position, 4*time.Second, "recovery")
	for _, alt := range probed {
		if routes[0].matches(alt, duration) {
			good = append(good, alt)
		}
	}
	return good
}
