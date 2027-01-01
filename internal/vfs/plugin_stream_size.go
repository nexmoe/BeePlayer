package vfs

import (
	"bytes"
	"context"
	"encoding/binary"
	"io"
	"math"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/nexmoe/BeePlayer/internal/model"

	"github.com/bluenviron/mediacommon/v2/pkg/codecs/h264"
	"github.com/bluenviron/mediacommon/v2/pkg/codecs/h265"

	"github.com/nexmoe/BeePlayer/internal/hls"
)

type StreamSize = model.StreamSize

type sizeProbe struct {
	source  *PluginSource
	stream  PluginStream
	ctx     context.Context
	quality *videoHeights // nil for playback route ranking
}

// ProbeStreamSize accepts a resolved route. All requests, including relative
// variant and segment URLs, must still obey this provider's network grants.
func (s *PluginSource) ProbeStreamSize(ctx context.Context, stream PluginStream) StreamSize {
	u, err := url.Parse(stream.URL)
	if err != nil {
		return StreamSize{}
	}
	var quality videoHeights
	for _, variant := range stream.Variants {
		quality.declared(variant.Resolution)
	}
	p := sizeProbe{source: s, stream: stream, ctx: ctx, quality: &quality}
	var result StreamSize
	format, ext := strings.ToLower(stream.Format), strings.ToLower(path.Ext(u.Path))
	switch {
	case format == "hls" || format == "m3u8" || ext == ".m3u8":
		result = p.playlist(u, nil)
	case format == "dash" || format == "mpd" || ext == ".mpd":
		// A DASH manifest's Content-Length is unrelated to the video.
	default:
		result.Bytes = p.fileBytes(u)
	}
	result.Resolution = quality.label()
	return result
}

func (p sizeProbe) request(u *url.URL, method string, oneByte bool) *http.Response {
	byteRange := ""
	if oneByte {
		byteRange = "bytes=0-0"
	}
	return p.requestRange(u, method, byteRange)
}

func (p sizeProbe) requestRange(u *url.URL, method, byteRange string) *http.Response {
	if u == nil || u.User != nil || u.Hostname() == "" || u.Fragment != "" || (u.Scheme != "http" && u.Scheme != "https") || !p.source.opts.AllowsURL(u.String()) {
		return nil
	}
	req, err := http.NewRequestWithContext(p.ctx, method, u.String(), nil)
	if err != nil {
		return nil
	}
	origin, _ := url.Parse(p.stream.URL)
	if origin.Scheme == "https" && u.Scheme != "https" {
		return nil
	}
	if sameOrigin(u, origin) {
		for k, values := range filterSafeStreamHeaders(p.stream.Headers) {
			req.Header[k] = values
		}
	} else if p.stream.PreserveReferer {
		if ref := p.stream.Headers.Get("Referer"); ref != "" {
			req.Header.Set("Referer", ref)
		}
	}
	if byteRange != "" {
		req.Header.Set("Range", byteRange)
		req.Header.Set("Accept-Encoding", "identity")
	}
	client := p.source.client
	if p.stream.PreserveReferer {
		client = p.source.refererClient
	}
	resp, err := doHTTP(client, req)
	if err != nil {
		return nil
	}
	return resp
}

// Request one bounded prefix in place of a size-only request when neither
// the plugin nor the master declares dimensions. The remaining HLS segments
// use HEAD. Some CDNs only support HEAD or a single-byte range.
func (p sizeProbe) fileBytes(u *url.URL) int64 {
	if q := p.quality; q != nil && q.low == 0 && !q.sampled {
		q.sampled = true
		if n := p.sampleVideo(u); n > 0 {
			return n
		}
	}
	for _, method := range []string{http.MethodHead, http.MethodGet} {
		resp := p.request(u, method, method == http.MethodGet)
		if resp == nil {
			return 0
		}
		resp.Body.Close()
		if n := mediaLength(resp); n > 0 {
			return n
		}
	}
	return 0
}

func mediaLength(resp *http.Response) int64 {
	ct := strings.ToLower(resp.Header.Get("Content-Type"))
	if strings.Contains(ct, "mpegurl") || strings.Contains(ct, "dash+xml") || strings.HasPrefix(ct, "text/html") {
		return 0
	}
	if resp.StatusCode == http.StatusOK && resp.ContentLength > 0 {
		return resp.ContentLength
	}
	if resp.StatusCode == http.StatusPartialContent {
		if start, _, size, ok := contentRange(resp.Header.Get("Content-Range")); ok && start == 0 {
			return size
		}
	}
	return 0
}

type videoHeights struct {
	low, high int
	sampled   bool
}

func (q *videoHeights) add(height int) {
	if height < 1 || height > 16384 {
		return
	}
	if q.low == 0 || height < q.low {
		q.low = height
	}
	q.high = max(q.high, height)
}

func (q *videoHeights) declared(value string) {
	value = strings.ToLower(strings.TrimSpace(value))
	if w, h, ok := strings.Cut(value, "x"); ok {
		if n, err := strconv.ParseUint(w, 10, 16); err != nil || n == 0 {
			return
		}
		value = h
	} else if !strings.HasSuffix(value, "p") {
		return
	}
	if n, err := strconv.ParseUint(strings.TrimSuffix(value, "p"), 10, 16); err == nil {
		q.add(int(n))
	}
}

func (q videoHeights) label() string {
	if q.low == 0 {
		return ""
	}
	label := strconv.Itoa(q.low) + "p"
	if q.low != q.high {
		label += "–" + strconv.Itoa(q.high) + "p"
	}
	return label
}

func (p sizeProbe) sampleVideo(u *url.URL) int64 {
	const limit = 64 << 10
	ctx, cancel := context.WithTimeout(p.ctx, 2*time.Second)
	defer cancel()
	p.ctx = ctx
	resp := p.requestRange(u, http.MethodGet, "bytes=0-"+strconv.Itoa(limit-1))
	if resp == nil {
		return 0
	}
	n := mediaLength(resp)
	if n == 0 && resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		return 0
	}
	// Enforce the cap locally even when the server ignores Range.
	data, _ := io.ReadAll(io.LimitReader(resp.Body, limit))
	resp.Body.Close()
	height, _ := p.videoInfo(u, data, n)
	p.quality.add(height)
	return n
}

// A non-fast-start MP4 can have a multi-megabyte moov after mdat. Follow
// the top-level box lengths in the prefix instead of guessing a tail offset.
func mp4MetadataOffset(prefix []byte, total int64) int64 {
	if len(prefix) < 8 || string(prefix[4:8]) != "ftyp" || total <= int64(len(prefix)) {
		return 0
	}
	for off := int64(0); off+8 <= int64(len(prefix)); {
		box := prefix[off:]
		n := int64(binary.BigEndian.Uint32(box))
		if n == 1 && len(box) >= 16 {
			n = int64(binary.BigEndian.Uint64(box[8:]))
			if n < 16 {
				return 0
			}
		}
		if n < 8 || n > total-off {
			return 0
		}
		off += n
		if string(box[4:8]) == "mdat" {
			if off >= int64(len(prefix)) && total-off >= 8 {
				return off
			}
			return 0
		}
		if off > int64(len(prefix)) {
			return 0
		}
	}
	return 0
}

func (p sizeProbe) videoInfo(u *url.URL, prefix []byte, total int64) (int, float64) {
	if h := videoHeaderHeight(prefix); h > 0 {
		return h, mp4HeaderDuration(prefix)
	}
	offset := mp4MetadataOffset(prefix, total)
	if offset == 0 {
		return 0, mp4HeaderDuration(prefix)
	}
	ctx, cancel := context.WithTimeout(p.ctx, 800*time.Millisecond)
	defer cancel()
	p.ctx = ctx
	length := min(total-offset, 64<<10)
	span := "bytes=" + strconv.FormatInt(offset, 10) + "-" + strconv.FormatInt(offset+length-1, 10)
	resp := p.requestRange(u, http.MethodGet, span)
	if resp == nil {
		return 0, 0
	}
	defer resp.Body.Close()
	start, end, size, ok := contentRange(resp.Header.Get("Content-Range"))
	if resp.StatusCode != http.StatusPartialContent || !ok || start != offset || end >= offset+length || size != total {
		return 0, 0
	}
	data, _ := io.ReadAll(io.LimitReader(resp.Body, end-start+1))
	if len(data) < 8 || string(data[4:8]) != "moov" {
		return 0, 0
	}
	return videoHeaderHeight(data), mp4HeaderDuration(data)
}

// Read the movie clock from the same bounded prefix used for track height.
// A missing, truncated or indefinite clock leaves duration unknown.
func mp4HeaderDuration(data []byte) float64 {
	if len(data) < 8 || (string(data[4:8]) != "ftyp" && string(data[4:8]) != "moov") {
		return 0
	}
	for len(data) >= 8 {
		size := uint64(binary.BigEndian.Uint32(data))
		box := string(data[4:8])
		header := uint64(8)
		if size == 1 && len(data) >= 16 {
			size = binary.BigEndian.Uint64(data[8:])
			header = 16
		}
		if size < header {
			return 0
		}
		payload := data[header:min(size, uint64(len(data)))]
		switch box {
		case "moov":
			data = payload
			continue
		case "mvhd":
			if len(payload) < 20 {
				return 0
			}
			var scale uint32
			var ticks uint64
			switch payload[0] {
			case 0:
				scale = binary.BigEndian.Uint32(payload[12:])
				ticks = uint64(binary.BigEndian.Uint32(payload[16:]))
				if ticks == math.MaxUint32 {
					return 0
				}
			case 1:
				if len(payload) < 32 {
					return 0
				}
				scale = binary.BigEndian.Uint32(payload[20:])
				ticks = binary.BigEndian.Uint64(payload[24:])
				if ticks == math.MaxUint64 {
					return 0
				}
			}
			if scale == 0 {
				return 0
			}
			return float64(ticks) / float64(scale)
		}
		if size >= uint64(len(data)) {
			return 0
		}
		data = data[size:]
	}
	return 0
}

// An ISO BMFF track header stores the display dimensions as its
// last two 16.16 fixed-point numbers. Audio tracks have zero dimensions.
func videoHeaderHeight(data []byte) int {
	if len(data) >= 8 && (string(data[4:8]) == "ftyp" || string(data[4:8]) == "moov") {
		for len(data) > 8 {
			i := bytes.Index(data, []byte("tkhd"))
			if i < 4 || i+4 >= len(data) {
				break
			}
			size := int(binary.BigEndian.Uint32(data[i-4 : i]))
			data = data[i+4:]
			if (size == 92 && data[0] == 0 || size == 104 && data[0] == 1) && len(data) >= size-8 {
				if h := binary.BigEndian.Uint16(data[size-12:]); h > 0 {
					return int(h)
				}
			}
		}
		return 0
	}
	// MPEG-TS normally carries an Annex B SPS immediately after a video
	// packet header. Never guess a resolution from bitrate or file size.
	start := []byte{0, 0, 1}
	for _, nalu := range bytes.Split(data, start)[1:] {
		if len(nalu) < 4 || len(nalu) > 1024 {
			continue
		}
		switch {
		case nalu[0]&0x1f == 7:
			var s h264.SPS
			if s.Unmarshal(nalu) == nil {
				return s.Height()
			}
		case nalu[0] == 0x42:
			var s h265.SPS
			if s.Unmarshal(nalu) == nil {
				return s.Height()
			}
		}
	}
	return 0
}

type hlsPart struct {
	uri     string
	seconds float64
	bytes   int64
}

type hlsRate struct {
	bps     float64
	average bool
}

func parseHLSRate(attrs string, quality *videoHeights) hlsRate {
	var rate hlsRate
	for attr := range strings.SplitSeq(attrs, ",") {
		key, value, _ := strings.Cut(strings.TrimSpace(attr), "=")
		if key == "RESOLUTION" && quality != nil {
			quality.declared(value)
			continue
		}
		n, err := strconv.ParseUint(value, 10, 48)
		if err != nil || n == 0 {
			continue
		}
		switch key {
		case "AVERAGE-BANDWIDTH":
			rate = hlsRate{bps: float64(n), average: true}
		case "BANDWIDTH":
			if !rate.average {
				rate.bps = float64(n)
			}
		}
	}
	return rate
}

type mediaTimeline struct {
	timelineID [32]byte
	base       *url.URL
	parts      []hlsPart
	duration   float64
	rates      []hlsRate
	cuts       []float64
}

func (p sizeProbe) fetchPlaylist(ctx context.Context, u *url.URL) (string, *url.URL, error) {
	p.ctx = ctx
	resp := p.request(u, http.MethodGet, false)
	if resp == nil {
		return "", nil, hls.ErrUnsupported
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", nil, hls.ErrUnsupported
	}
	const limit = 2 << 20
	data, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil || len(data) > limit {
		return "", nil, hls.ErrUnsupported
	}
	text := strings.TrimSpace(strings.TrimPrefix(string(data), "\ufeff"))
	if !strings.HasPrefix(text, "#EXTM3U") {
		return "", nil, hls.ErrUnsupported
	}
	base := resp.Request.URL
	if p.stream.AdFilter != nil && !hls.ManifestAllowed(text, base, p.source.AllowsStreamURL) {
		return "", nil, hls.ErrDenied
	}
	return text, base, nil
}

func (p sizeProbe) timeline(u *url.URL, rates []hlsRate) *mediaTimeline {
	text, base, err := p.fetchPlaylist(p.ctx, u)
	if err != nil {
		return nil
	}
	var timelineID [32]byte
	if p.stream.AdFilter != nil && !strings.Contains(text, "#EXT-X-STREAM-INF:") {
		result := hls.FilterPlaylist(text, base, p.stream.AdFilter)
		text, timelineID = result.Text, result.TimelineID()
	}
	return p.parseTimeline(text, base, rates, timelineID)
}

func (p sizeProbe) parseTimeline(text string, base *url.URL, rates []hlsRate, timelineID [32]byte) *mediaTimeline {
	var variants []hlsRate
	var children []*url.URL
	var part hlsPart
	var parts []hlsPart
	var duration float64
	var cuts []float64
	var rate hlsRate
	var end, variant bool
	for line := range strings.SplitSeq(text, "\n") {
		line = strings.TrimSpace(line)
		tag, arg, _ := strings.Cut(line, ":")
		switch tag {
		case "#EXT-X-STREAM-INF":
			variant, rate = true, parseHLSRate(arg, p.quality)
		case "#EXT-X-DISCONTINUITY":
			cuts = append(cuts, duration)
		case "#EXT-X-ENDLIST":
			end = true
		case "#EXTINF":
			sec, _, _ := strings.Cut(arg, ",")
			part.seconds, _ = strconv.ParseFloat(sec, 64)
			if !(part.seconds > 0 && part.seconds < 86400) {
				return nil
			}
		case "#EXT-X-BYTERANGE":
			length, _, _ := strings.Cut(arg, "@")
			part.bytes, _ = strconv.ParseInt(length, 10, 64)
		default:
			if line == "" || strings.HasPrefix(line, "#") {
				continue
			}
			if variant {
				child, err := base.Parse(line)
				if rates != nil || err != nil || (base.Scheme == "https" && child.Scheme != "https") || len(children) >= 64 {
					return nil
				}
				children = append(children, child)
				if rate.bps > 0 {
					variants = append(variants, rate)
				}
				variant = false
			} else if part.seconds > 0 {
				part.uri = line
				parts = append(parts, part)
				duration += part.seconds
				part = hlsPart{}
			}
		}
	}
	if len(children) > 0 {
		qualities := append([]hlsRate{}, variants...)
		if p.stream.AdFilter != nil {
			// The normal player may verify variants concurrently. During
			// probing even the child manifests share the same network slot.
			var fetchMu sync.Mutex
			verified, err := hls.FilterVariants(p.ctx, text, children, p.stream.AdFilter, func(ctx context.Context, child *url.URL) (string, *url.URL, error) {
				fetchMu.Lock()
				defer fetchMu.Unlock()
				return p.fetchPlaylist(ctx, child)
			})
			if err != nil {
				return nil
			}
			if len(verified) > 0 {
				v := verified[0]
				return p.parseTimeline(v.Text, v.Base, qualities, v.TimelineID())
			}
			// Uncertain group: estimate size on the original first variant
			// and leave the route ineligible for automatic failover.
			p.stream.AdFilter = nil
		}
		return p.timeline(children[0], qualities)
	}
	if !end || len(parts) == 0 || part.seconds != 0 {
		return nil
	}
	return &mediaTimeline{base: base, parts: parts, duration: duration, rates: rates, cuts: cuts, timelineID: timelineID}
}

func (timeline *mediaTimeline) declaredSize() StreamSize {
	rates, duration := timeline.rates, timeline.duration
	var fallback StreamSize
	if len(rates) > 0 {
		low, high := rates[0].bps, rates[0].bps
		for _, v := range rates {
			low, high = min(low, v.bps), max(high, v.bps)
		}
		if high*duration/8 >= math.MaxInt64 {
			return StreamSize{}
		}
		fallback = StreamSize{Bytes: int64(low * duration / 8), Estimated: true}
		if high > low {
			fallback.UpperBytes = int64(high * duration / 8)
		}
	}
	return fallback
}

func (p sizeProbe) playlist(u *url.URL, rates []hlsRate) StreamSize {
	timeline := p.timeline(u, rates)
	if timeline == nil {
		return StreamSize{}
	}
	base, parts, duration, rates := timeline.base, timeline.parts, timeline.duration, timeline.rates
	fallback := timeline.declaredSize()
	if len(rates) > 0 {
		// BANDWIDTH alone is a peak and may greatly overstate an entire
		// movie. Prefer sampled media when there is only one rendition.
		if len(rates) > 1 || rates[0].average && p.quality.low != 0 {
			return fallback
		}
	}
	// Byte-range playlists already carry media lengths. For ordinary VOD,
	// sample the beginning, middle and end by time-weighted segment size.
	var bytes, seconds float64
	for i, seg := range parts {
		n := seg.bytes
		if n <= 0 {
			if i != len(parts)/6 && i != len(parts)/2 && i != len(parts)*5/6 {
				continue
			}
			child, err := base.Parse(seg.uri)
			if err != nil || (base.Scheme == "https" && child.Scheme != "https") {
				continue
			}
			if len(rates) == 1 && rates[0].average {
				// The average already determines size. Only inspect a prefix
				// for the missing resolution, without retrying for length.
				p.sampleVideo(child)
				return fallback
			}
			n = p.fileBytes(child)
		}
		if n > 0 {
			bytes += float64(n)
			seconds += seg.seconds
		}
	}
	if seconds <= 0 {
		return fallback
	}
	if bytes*duration/seconds >= math.MaxInt64 {
		return StreamSize{}
	}
	return StreamSize{Bytes: int64(math.Round(bytes * duration / seconds)), Estimated: true}
}
