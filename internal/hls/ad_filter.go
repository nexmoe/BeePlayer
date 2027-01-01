package hls

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"math"
	"net/url"
	"path"
	"strconv"
	"strings"
)

// AdFilter is an opt-in policy for one resolved playback route. A missing
// foreignBlockMaxSeconds selects the default, while an explicit zero disables it.
type AdFilter struct {
	AdPaths                []string    `json:"adPaths,omitempty"`
	Fingerprints           [][]float64 `json:"fingerprints,omitempty"`
	MaxDropRatio           *float64    `json:"maxDropRatio,omitempty"`
	ForeignBlockMaxSeconds *float64    `json:"foreignBlockMaxSeconds,omitempty"`
	invalid                bool
}

// Malformed optional metadata must neither reject an otherwise playable
// source nor silently turn into the default cue and directory policy.
func (f *AdFilter) UnmarshalJSON(data []byte) error {
	type wire AdFilter
	var value wire
	d := json.NewDecoder(bytes.NewReader(data))
	d.DisallowUnknownFields()
	if len(data) > 32<<10 || d.Decode(&value) != nil {
		*f = AdFilter{invalid: true}
		return nil
	}
	*f = AdFilter(value)
	return nil
}

func (f *AdFilter) limits() (ratio, foreign float64, ok bool) {
	if f.invalid || len(f.AdPaths) > 64 || len(f.Fingerprints) > 64 {
		return
	}
	for _, prefix := range f.AdPaths {
		if len(prefix) < 2 || len(prefix) > 256 || prefix[0] != '/' || prefix[1] == '/' || strings.ContainsAny(prefix, "?#\\\r\n\t") ||
			path.Clean(prefix) != strings.TrimSuffix(prefix, "/") {
			return
		}
	}
	for _, fp := range f.Fingerprints {
		if len(fp) == 0 || len(fp) > 64 {
			return
		}
		for _, duration := range fp {
			if !(duration > 0 && duration <= 90) {
				return
			}
		}
	}
	ratio, foreign = .15, 60
	if f.MaxDropRatio != nil {
		ratio = *f.MaxDropRatio
	}
	if f.ForeignBlockMaxSeconds != nil {
		foreign = *f.ForeignBlockMaxSeconds
	}
	return ratio, foreign, ratio > 0 && ratio <= .35 && foreign >= 0 && foreign <= 90
}

// FilterStats contains only bounded reason codes and measurements. The
// manifest, segment names, signed URLs and rule contents never enter logs.
type FilterStats struct {
	RemovedSegments int
	RemovedSeconds  float64
	Evidence        []string
	Reason          string
}

type FilterResult struct {
	Text string
	FilterStats
	// Original segment ordinals let a master verify that its variants
	// removed exactly the same inserts, including at the very beginning.
	removed []int
}

// TimelineID is an in-memory comparison of the actual presentation order.
// Equal duration alone cannot prove the same cuts or segment boundaries.
// A zero value means we cannot verify the timeline for automatic failover.
func (r FilterResult) TimelineID() [32]byte {
	if r.Reason != "filtered" && r.Reason != "clean-or-unverified" {
		return [32]byte{}
	}
	var key strings.Builder
	for raw := range strings.SplitSeq(r.Text, "\n") {
		line := strings.TrimSpace(raw)
		if line == "#EXT-X-DISCONTINUITY" {
			key.WriteByte('|')
		} else if arg, ok := strings.CutPrefix(line, "#EXTINF:"); ok {
			sec, _, _ := strings.Cut(arg, ",")
			d, _ := strconv.ParseFloat(sec, 64)
			key.WriteString(strconv.FormatFloat(d, 'f', -1, 64))
			key.WriteByte('\n')
		}
	}
	return sha256.Sum256([]byte(key.String()))
}

type filterSegment struct {
	start, end int
	seconds    float64
	dir        string
	boundary   bool
	evidence   string
}

// FilterPlaylist only edits complete, unencrypted VOD media playlists. The
// input is returned byte-for-byte if the whole timeline cannot be verified.
func FilterPlaylist(text string, base *url.URL, rules *AdFilter) FilterResult {
	keep := func(reason string) FilterResult {
		return FilterResult{Text: text, FilterStats: FilterStats{Reason: reason}}
	}
	if rules == nil {
		return keep("disabled")
	}
	ratio, foreign, valid := rules.limits()
	if !valid {
		return keep("invalid-rules")
	}
	if len(text) > maxManifest || base == nil || base.Hostname() == "" || (base.Scheme != "https" && base.Scheme != "http") {
		return keep("invalid-playlist")
	}
	src := strings.TrimSpace(strings.TrimPrefix(text, "\ufeff"))
	if !strings.HasPrefix(src, "#EXTM3U") {
		return keep("invalid-playlist")
	}
	lines := strings.Split(src, "\n")
	count := strings.Count(src, "#EXTINF:")
	if count > 32768 {
		return keep("too-many-segments")
	}
	segments := make([]filterSegment, 0, count)
	dirs := make(map[string]float64)
	var total, seconds float64
	var start int
	var seenHeader, ended, boundary, cue, armed, marker bool
	for i, raw := range lines {
		line := strings.TrimSpace(raw)
		if line == "" {
			continue
		}
		if ended {
			return keep("invalid-playlist")
		}
		tag, arg, _ := strings.Cut(line, ":")
		switch tag {
		case "#EXTM3U":
			if seenHeader || i != 0 || line != tag {
				return keep("invalid-playlist")
			}
			seenHeader = true
			continue
		case "#EXT-X-VERSION", "#EXT-X-TARGETDURATION", "#EXT-X-INDEPENDENT-SEGMENTS", "#EXT-X-PLAYLIST-TYPE", "#EXT-X-MEDIA-SEQUENCE":
			if len(segments) > 0 || seconds != 0 {
				return keep("invalid-playlist")
			}
			continue
		case "#EXT-X-KEY", "#EXT-X-SESSION-KEY":
			return keep("encrypted")
		case "#EXT-X-MEDIA", "#EXT-X-STREAM-INF":
			return keep("master")
		case "#EXT-X-ENDLIST":
			if line != tag || seconds != 0 {
				return keep("invalid-playlist")
			}
			ended = true
			continue
		case "#EXT-X-CUE-OUT":
			if cue {
				return keep("invalid-cue")
			}
			cue = true
			continue
		case "#EXT-X-CUE-OUT-CONT":
			if !cue {
				return keep("invalid-cue")
			}
			continue
		case "#EXT-X-CUE-IN":
			if !cue {
				return keep("invalid-cue")
			}
			cue = false
			continue
		case "#EXT-X-DISCONTINUITY":
			if boundary || line != tag {
				return keep("invalid-boundary")
			}
			marker, armed, boundary = armed, false, true
			continue
		case "#EXTINF":
			if seconds != 0 {
				return keep("invalid-duration")
			}
			part, _, _ := strings.Cut(arg, ",")
			d, err := strconv.ParseFloat(part, 64)
			if err != nil || !(d > 0 && d < 86400) {
				return keep("invalid-duration")
			}
			seconds = d
			continue
		}
		if line[0] == '#' {
			// Unknown EXT tags may anchor the timeline, describe byte
			// ranges, external tracks, initialization data or encryption.
			if strings.HasPrefix(line, "#EXT") || strings.Contains(line, "URI=") {
				return keep("complex-timeline")
			}
			if strings.HasPrefix(line, "# ppvod-ad-injected") {
				armed = true
			}
			continue
		}
		if seconds == 0 {
			return keep("invalid-duration")
		}
		u, err := base.Parse(line)
		if err != nil || u.Hostname() == "" || u.User != nil || u.Fragment != "" || (u.Scheme != "http" && u.Scheme != "https") {
			return keep("invalid-uri")
		}
		switch strings.ToLower(path.Ext(u.Path)) {
		case ".vtt", ".ttml":
			return keep("subtitles")
		}
		s := filterSegment{start: start, end: i, seconds: seconds, boundary: boundary}
		switch {
		case cue:
			s.evidence = "cue"
		case marker:
			s.evidence = "marker"
		default:
			for _, prefix := range rules.AdPaths {
				if strings.HasPrefix(u.Path, prefix) {
					s.evidence = "path"
					break
				}
			}
		}
		if foreign > 0 {
			s.dir = strings.ToLower(u.Host) + u.Path[:strings.LastIndexByte(u.Path, '/')+1]
			dirs[s.dir] += seconds
		}
		segments = append(segments, s)
		total += seconds
		start, seconds, boundary = i+1, 0, false
	}
	if !ended || !seenHeader {
		return keep("live-or-incomplete")
	}
	if cue {
		return keep("unclosed-ad-break")
	}
	if len(segments) < 3 {
		return keep("short-playlist")
	}

	var main string
	for dir, d := range dirs {
		if d >= total*.8 {
			main = dir
			break
		}
	}
	// Only consider complete discontinuity-bounded blocks. The program's
	// opening and tail are never inferred to be an insert by duration alone.
	for first := 0; first < len(segments); {
		end := first + 1
		for end < len(segments) && !segments[end].boundary {
			end++
		}
		if segments[first].boundary && (end < len(segments) || boundary) {
			block := segments[first:end]
			evidence := blockEvidence(block, rules.Fingerprints, main, foreign)
			for i := range block {
				if block[i].evidence == "" {
					block[i].evidence = evidence
				}
			}
		}
		first = end
	}

	stats := FilterStats{Reason: "filtered"}
	seen := map[string]bool{}
	run := 0.
	for _, s := range segments {
		if s.evidence == "" {
			run = 0
			continue
		}
		run += s.seconds
		if run > 90 {
			return keep("ad-block-too-long")
		}
		stats.RemovedSegments++
		stats.RemovedSeconds += s.seconds
		if !seen[s.evidence] {
			stats.Evidence = append(stats.Evidence, s.evidence)
			seen[s.evidence] = true
		}
	}
	if stats.RemovedSegments == 0 {
		return keep("clean-or-unverified")
	}
	if stats.RemovedSegments == len(segments) || stats.RemovedSeconds > ratio*total {
		return keep("safety-limit")
	}
	var out strings.Builder
	ordinals := make([]int, 0, stats.RemovedSegments)
	out.Grow(len(src) + 1)
	write := func(line string) { out.WriteString(line); out.WriteByte('\n') }
	var removed, kept bool
	for i, s := range segments {
		drop := s.evidence != ""
		if drop {
			ordinals = append(ordinals, i)
		}
		if !drop && kept && removed && !s.boundary {
			write("#EXT-X-DISCONTINUITY")
		}
		for _, raw := range lines[s.start : s.end+1] {
			line := strings.TrimSpace(raw)
			if line == "" || strings.HasPrefix(line, "#EXT-X-CUE-") || strings.HasPrefix(line, "# ppvod-ad-injected") {
				continue
			}
			if drop && (line[0] != '#' || strings.HasPrefix(line, "#EXTINF:") || line == "#EXT-X-DISCONTINUITY") {
				continue
			}
			write(line)
		}
		removed, kept = drop, kept || !drop
	}
	write("#EXT-X-ENDLIST")
	return FilterResult{Text: out.String(), FilterStats: stats, removed: ordinals}
}

func blockEvidence(block []filterSegment, fps [][]float64, main string, foreign float64) string {
fingerprint:
	for _, fp := range fps {
		if len(block) != len(fp) {
			continue
		}
		for i, v := range fp {
			if math.Abs(v-block[i].seconds) > .04+1e-9 {
				continue fingerprint
			}
		}
		return "fingerprint"
	}
	if main != "" {
		var seconds float64
		for _, s := range block {
			seconds += s.seconds
			if s.dir == main || seconds > foreign {
				return ""
			}
		}
		return "foreign"
	}
	return ""
}
