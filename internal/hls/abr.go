package hls

import (
	"context"
	"math"
	"path"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Only merge independently decodable MPEG-TS video renditions with matching
// codecs and identical timelines. Keep the original multivariant selection
// for alternate audio, fragmented MP4, encryption, gaps and discontinuities.
type rendition struct {
	rate          int64
	media, mirror *playlist
	resolution    string
}

func streamAttributes(s string) map[string]string {
	fields := make(map[string]string)
	for s != "" {
		key, tail, found := strings.Cut(s, "=")
		key = strings.TrimSpace(key)
		if !found || key == "" {
			return nil
		}
		if _, duplicate := fields[key]; duplicate {
			return nil
		}
		if rest, quoted := strings.CutPrefix(tail, `"`); quoted {
			var ok bool
			fields[key], s, ok = strings.Cut(rest, `"`)
			if !ok || s != "" && s[0] != ',' {
				return nil
			}
			s = strings.TrimPrefix(s, ",")
		} else {
			fields[key], s, _ = strings.Cut(tail, ",")
		}
	}
	return fields
}

func (s *Session) prepareABR(ctx context.Context, master string) {
	if s.opts.DisableABR || len(s.variants) < 2 || len(s.variants) > 8 ||
		strings.Contains(master, "#EXT-X-MEDIA:") || strings.Contains(master, "#EXT-X-SESSION-") {
		return
	}
	var streams []*rendition
	var format string
	for line := range strings.SplitSeq(master, "\n") {
		raw, ok := strings.CutPrefix(strings.TrimSpace(line), "#EXT-X-STREAM-INF:")
		if !ok {
			continue
		}
		attrs := streamAttributes(raw)
		rate, err := strconv.ParseInt(attrs["BANDWIDTH"], 10, 64)
		codec := attrs["CODECS"]
		if err != nil || rate <= 0 || !strings.Contains(codec, "avc1.") || attrs["AUDIO"] != "" || attrs["VIDEO"] != "" || attrs["SUBTITLES"] != "" {
			return
		}
		profile := codec + "|" + attrs["VIDEO-RANGE"] + "|" + attrs["FRAME-RATE"] + "|" + attrs["CLOSED-CAPTIONS"]
		if len(streams) > 0 && profile != format {
			return
		}
		format = profile
		streams = append(streams, &rendition{rate: rate, resolution: attrs["RESOLUTION"]})
	}
	if len(streams) != len(s.variants) {
		return
	}
	// Limit startup overhead and keep the native master if any child cannot be
	// verified in time. Nothing here fetches speculative media.
	probe, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
	defer cancel()
	independent := strings.Contains(master, "#EXT-X-INDEPENDENT-SEGMENTS")
	var wg sync.WaitGroup
	for i, v := range s.variants {
		wg.Go(func() {
			text, base, err := s.fetchList(probe, v.url)
			if err != nil || !independent && !strings.Contains(text, "#EXT-X-INDEPENDENT-SEGMENTS") {
				return
			}
			p, err := s.mediaList(text, base, 0)
			if err != nil || p.init != nil || len(p.keys) > 0 {
				return
			}
			streams[i].media = p
		})
	}
	wg.Wait()
	sort.SliceStable(streams, func(i, j int) bool { return streams[i].rate < streams[j].rate })
	var ref string
	var ladder []*rendition
	for _, r := range streams {
		if r.media == nil {
			return
		}
		timeline := timelineKey(r.media)
		if timeline == "" || ref != "" && ref != timeline {
			return
		}
		ref = timeline
		if len(ladder) > 0 {
			prev := ladder[len(ladder)-1]
			if prev.rate == r.rate {
				if prev.resolution != r.resolution {
					return
				}
				prev.mirror = r.media
				continue
			}
		}
		ladder = append(ladder, r)
	}
	base := ladder[0].media
	base.ladder = ladder
	s.variants = []*variant{{media: base}}
	s.manifest = base.body
	s.flow.bitrate = ladder[0].rate
}

func timelineKey(p *playlist) string {
	for _, u := range p.segments {
		if !strings.EqualFold(path.Ext(u.Path), ".ts") {
			return ""
		}
	}
	var key strings.Builder
	count := 0
	for line := range strings.SplitSeq(string(p.body), "\n") {
		line = strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(line, "#EXT-X-DISCONTINUITY"), strings.HasPrefix(line, "#EXT-X-GAP"), strings.HasPrefix(line, "#EXT-X-I-FRAMES-ONLY"):
			return ""
		case strings.HasPrefix(line, "#EXT-X-MEDIA-SEQUENCE:"), strings.HasPrefix(line, "#EXT-X-PROGRAM-DATE-TIME:"):
			key.WriteString(line)
			key.WriteByte('\n')
		case strings.HasPrefix(line, "#EXTINF:"):
			raw, _, _ := strings.Cut(strings.TrimPrefix(line, "#EXTINF:"), ",")
			v, err := strconv.ParseFloat(raw, 64)
			if err != nil || v <= 0 || math.IsNaN(v) || math.IsInf(v, 0) {
				return ""
			}
			key.WriteString(strconv.FormatFloat(v, 'f', -1, 64))
			key.WriteByte('\n')
			count++
		}
	}
	if count != len(p.segments) {
		return ""
	}
	return key.String()
}

func (s *Session) selectedLocked(p *playlist) *playlist {
	if len(p.ladder) == 0 {
		return p
	}
	return p.ladder[s.flow.level].media
}

func (s *Session) alternateLocked(p, active *playlist) *playlist {
	for i, r := range p.ladder {
		if r.media == active {
			if r.mirror != nil {
				return r.mirror
			}
			if i > 0 {
				return p.ladder[i-1].media
			}
		}
	}
	return nil
}

func (s *Session) selectLevelLocked(p *playlist) {
	f := &s.flow
	if len(p.ladder) < 2 || f.bps == 0 {
		return
	}
	// Downshift immediately when the media consumption rate exceeds the
	// conservative budget. Restore only one level after at least three good
	// samples and sufficient buffer. All durations are adjusted for speed.
	budget := 0.78 * f.bps / f.speed
	next := f.level
	for next > 0 && float64(p.ladder[next].rate) > budget {
		next--
	}
	switch {
	case f.falling && f.buffer/f.speed < 8 && next > 0:
		next--
	case f.good >= 3 && (f.paused || f.buffer/f.speed >= 12) && next == f.level && next+1 < len(p.ladder) && float64(p.ladder[next+1].rate) < budget:
		next++
	}
	if next != f.level {
		if next < f.level {
			s.cancelPendingLocked()
		}
		f.level = next
		f.bitrate = p.ladder[next].rate
		f.good = 0
		f.switches++
	}
}
