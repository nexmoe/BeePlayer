package vfs

import (
	"bytes"
	"context"
	"io"
	"math"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/nexmoe/BeePlayer/internal/model"
)

// PlaybackRoute keeps ephemeral credentials and timeline evidence within the
// playback request. Only host-level performance history survives a file change.
type PlaybackRoute struct {
	Stream      PluginStream
	TimelineID  [32]byte
	TTFBMillis  int64
	duration    float64
	cuts        []float64
	score       float64
	measurement StreamNetworkSample
}

type routeHistory struct {
	mu    sync.Mutex
	hosts map[string]routeRecord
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

// ProbeStreamNetwork samples the opening media without updating playback history.
func (s *PluginSource) ProbeStreamNetwork(ctx context.Context, stream PluginStream) StreamNetworkSample {
	return s.samplePlaybackRoute(ctx, stream, 0, false, false).measurement
}

func (s *PluginSource) probeRoute(ctx context.Context, stream PluginStream, pos float64) PlaybackRoute {
	return s.samplePlaybackRoute(ctx, stream, pos, true, true)
}

func (s *PluginSource) samplePlaybackRoute(ctx context.Context, stream PluginStream, pos float64, compare, recordHistory bool) (out PlaybackRoute) {
	out.Stream = stream
	origin, err := url.Parse(stream.URL)
	if err != nil || origin.Hostname() == "" {
		return
	}
	start := time.Now()
	defer func() {
		if !compare || ctx.Err() == context.Canceled {
			return
		}
		if recordHistory {
			out.score *= 1 - s.routes.record(origin.Hostname(), out.score > 0)
		} else {
			out.score *= 1 - .65*s.routes.penalty(origin.Hostname())
		}
	}()
	p := sizeProbe{source: s, stream: stream, ctx: ctx}
	media := origin
	var sample *url.URL
	format := strings.ToLower(stream.Format)
	if format == "hls" || format == "m3u8" || strings.HasSuffix(strings.ToLower(origin.Path), ".m3u8") {
		timeline := p.timeline(origin, nil)
		if timeline == nil {
			return
		}
		out.duration, out.cuts = timeline.duration, timeline.cuts
		out.TimelineID = timeline.timelineID
		// The opening can be hot in a CDN even when the rest of the
		// episode is slow or missing. Sample a second, bounded body
		// concurrently under the same deadline, never during recovery.
		if compare && pos == 0 && timeline.duration >= 90 {
			remaining := 30.0
			for _, seg := range timeline.parts {
				if remaining >= seg.seconds {
					remaining -= seg.seconds
					continue
				}
				if seg.bytes > 0 {
					return
				}
				sample, err = timeline.base.Parse(seg.uri)
				if err != nil || timeline.base.Scheme == "https" && sample.Scheme != "https" {
					return
				}
				break
			}
		}
		for _, seg := range timeline.parts {
			if pos >= seg.seconds {
				pos -= seg.seconds
				continue
			}
			// A byte-range playlist may require an offset into a large object;
			// leave those to native playback rather than sampling an unrelated range.
			if seg.bytes > 0 {
				return
			}
			media, err = timeline.base.Parse(seg.uri)
			if err != nil || (timeline.base.Scheme == "https" && media.Scheme != "https") {
				return
			}
			break
		}
		if media == origin {
			return
		}
	} else if format == "dash" || format == "mpd" || strings.HasSuffix(strings.ToLower(origin.Path), ".mpd") {
		return
	}
	var second chan routeSample
	if sample != nil && sample.String() != media.String() {
		second = make(chan routeSample, 1)
		go func() { second <- p.sampleRoute(sample, start) }()
	}
	first := p.sampleRoute(media, start)
	out.score, out.TTFBMillis = first.score, first.ttfb
	if first.score > 0 {
		out.measurement = StreamNetworkSample{TTFBMillis: first.ttfb, BytesPerSecond: first.bytesPerSecond}
	}
	if second != nil {
		other := <-second
		out.score = min(out.score, other.score)
	}
	return
}

type routeSample struct {
	score          float64
	ttfb           int64
	bytesPerSecond int64
}

func (p sizeProbe) sampleRoute(media *url.URL, start time.Time) (result routeSample) {
	begin := time.Now()
	resp := p.request(media, "GET", false)
	if resp == nil {
		return
	}
	defer resp.Body.Close()
	ct := strings.ToLower(resp.Header.Get("Content-Type"))
	if (resp.StatusCode != 200 && resp.StatusCode != 206) || strings.HasPrefix(ct, "text/") || strings.Contains(ct, "json") || strings.Contains(ct, "mpegurl") {
		return
	}
	const limit = 96 << 10
	data := make([]byte, limit)
	n, err := resp.Body.Read(data)
	if n <= 0 || err != nil && err != io.EOF {
		return
	}
	first := time.Now()
	result.ttfb = max(1, first.Sub(begin).Milliseconds())
	total := n
	if err == nil && n < limit {
		n, err = io.ReadFull(resp.Body, data[n:])
		if err != nil && err != io.EOF && err != io.ErrUnexpectedEOF {
			return
		}
		total += n
	}
	sample := bytes.TrimSpace(data[:total])
	if total < 188 || bytes.HasPrefix(sample, []byte("<")) || bytes.HasPrefix(sample, []byte("#EXTM3U")) {
		return
	}
	// Estimate time to load another MiB. Cap near-instantaneous samples so a
	// tiny first part or a single OS socket read cannot dominate the ranking.
	rate := min(float64(total)/max(.002, time.Since(first).Seconds()), 50*1024*1024)
	result.bytesPerSecond = int64(rate)
	result.score = 1 / (time.Since(start).Seconds() + first.Sub(begin).Seconds() + 1048576/rate)
	return
}

// RankPlaybackRoutes probes in parallel, allowing stragglers a brief grace
// period after the first successful sample. A timeout cannot make playback
// fail if the original URL would still work under the player's own timeout.
func (s *PluginSource) RankPlaybackRoutes(parent context.Context, stream PluginStream) []PlaybackRoute {
	return s.rankPlaybackRoutes(parent, stream, true)
}

// PreviewPlaybackSource applies the startup ranking to the same eligible
// candidates without changing host history. Playback resolves and ranks afresh.
func (s *PluginSource) PreviewPlaybackSource(ctx context.Context, stream PluginStream) string {
	route := s.rankPlaybackRoutes(ctx, stream, false)[0]
	if len(stream.Alternatives) > 0 && route.score == 0 {
		return ""
	}
	return route.Stream.SourceLabel
}

func (s *PluginSource) rankPlaybackRoutes(parent context.Context, stream PluginStream, recordHistory bool) []PlaybackRoute {
	alternatives := stream.Alternatives
	stream.Alternatives = nil
	fallback := []PlaybackRoute{{Stream: stream}}
	if len(alternatives) == 0 {
		return fallback
	}
	candidates := append([]PluginStream{stream}, alternatives[:min(4, len(alternatives))]...)
	routes, pending := s.probeCandidates(parent, candidates, 0, 2500*time.Millisecond, recordHistory)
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

func (s *PluginSource) probeCandidates(parent context.Context, candidates []PluginStream, position float64, budget time.Duration, recordHistory bool) ([]PlaybackRoute, []PluginStream) {
	ctx, cancel := context.WithTimeout(parent, budget)
	defer cancel()
	results := make(chan PlaybackRoute, len(candidates))
	for _, stream := range candidates {
		go func() {
			if recordHistory {
				results <- s.probeRoute(ctx, stream, position)
			} else {
				results <- s.samplePlaybackRoute(ctx, stream, position, true, false)
			}
		}()
	}
	var routes []PlaybackRoute
	complete := map[string]bool{}
	var grace <-chan time.Time
loop:
	for range candidates {
		select {
		case candidate := <-results:
			if candidate.score > 0 || ctx.Err() == nil {
				complete[candidate.Stream.URL] = true
			}
			if candidate.score > 0 {
				if len(routes) == 0 {
					grace = time.After(450 * time.Millisecond)
				}
				routes = append(routes, candidate)
			}
		case <-grace:
			break loop
		case <-ctx.Done():
			break loop
		}
	}
	slices.SortStableFunc(routes, func(a, b PlaybackRoute) int {
		if a.score > b.score {
			return -1
		}
		if a.score < b.score {
			return 1
		}
		return 0
	})
	var pending []PluginStream
	for _, candidate := range candidates {
		if !complete[candidate.URL] {
			pending = append(pending, candidate)
		}
	}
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
	probed, _ := s.probeCandidates(ctx, candidates, position, 4*time.Second, true)
	for _, alt := range probed {
		if routes[0].matches(alt, duration) {
			good = append(good, alt)
		}
	}
	return good
}
