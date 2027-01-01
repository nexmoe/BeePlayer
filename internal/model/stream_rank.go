package model

import (
	"cmp"
	"slices"
	"strconv"
	"strings"
)

// ParseResolutionHeight extracts the highest vertical video resolution (in pixels)
// from a resolution or metadata string such as "2160p", "720p–1080p",
// "1080p · ≈2.0 GiB", "1920x1080", or "4K". Returns 0 when unknown.
func ParseResolutionHeight(raw string) int {
	s := strings.ToLower(strings.TrimSpace(raw))
	if s == "" {
		return 0
	}
	best := 0
	for _, tok := range strings.FieldsFunc(s, func(r rune) bool {
		return r == ' ' || r == '·' || r == '-' || r == '–' || r == '—' || r == '/' || r == ',' || r == '(' || r == ')'
	}) {
		switch tok {
		case "4k", "uhd":
			best = max(best, 2160)
			continue
		case "2k", "qhd":
			best = max(best, 1440)
			continue
		case "fhd":
			best = max(best, 1080)
			continue
		case "hd":
			best = max(best, 720)
			continue
		}
		if w, h, ok := strings.Cut(tok, "x"); ok {
			if wn, err := strconv.Atoi(w); err == nil && wn > 0 {
				if hn, err := strconv.Atoi(h); err == nil && hn >= 144 && hn <= 8640 {
					best = max(best, hn)
				}
			}
			continue
		}
		if strings.HasSuffix(tok, "p") {
			if hn, err := strconv.Atoi(strings.TrimSuffix(tok, "p")); err == nil && hn >= 144 && hn <= 8640 {
				best = max(best, hn)
			}
		}
	}
	return best
}

// StreamQualityTier maps vertical video height to a discrete visual quality tier
// so smart selection prefers higher clarity among fluent routes.
func StreamQualityTier(height int) int {
	switch {
	case height >= 2000:
		return 4 // 4K / 2160p
	case height >= 1350:
		return 3 // 2K / 1440p
	case height >= 960:
		return 2 // 1080p
	case height >= 640:
		return 1 // 720p
	case height > 0:
		return 0 // SD (< 720p)
	default:
		return -1 // Unknown resolution
	}
}

// StreamFluentThreshold returns the minimum effective download speed (bytes/sec)
// required for comfortable, rebuffer-free playback at the given quality tier.
func StreamFluentThreshold(tier int) float64 {
	switch tier {
	case 4: // 4K
		return 5.0 * 1024 * 1024
	case 3: // 1440p
		return 3.0 * 1024 * 1024
	case 2: // 1080p
		return 1.8 * 1024 * 1024
	case 1, -1: // 720p or unknown. A missing video header is not evidence of SD.
		return 900 * 1024
	default: // SD
		return 500 * 1024
	}
}

// StreamRank is shared by source menus and playback. The UI displays the raw
// throughput even when recent failures reduce the speed used for ranking.
type StreamRank struct {
	Size                   StreamSize
	Height                 int
	Speed                  float64
	RequiredBytesPerSecond int64
	TTFBMillis             int64
}

func (s StreamNetworkSample) Rank(resolution string) StreamRank {
	return s.RankWithSize(StreamSize{Resolution: resolution})
}

// RankWithSize uses the numeric size from the same probe as the network
// sample. A formatted label can lose both precision and the adaptive range.
func (s StreamNetworkSample) RankWithSize(size StreamSize) StreamRank {
	height := s.Height
	if height == 0 {
		height = ParseResolutionHeight(size.Resolution)
	}
	return StreamRank{Size: size, Height: height, Speed: float64(s.BytesPerSecond) * (1 - s.HistoryPenalty), TTFBMillis: s.TTFBMillis, RequiredBytesPerSecond: s.RequiredBytesPerSecond}
}

func (r StreamRank) Fluent() bool {
	return !r.Constrained() && r.Speed >= StreamFluentThreshold(StreamQualityTier(r.Height))
}

// A range describes multiple adaptive renditions. Neither end alone
// represents what the player will receive.
func (s StreamSize) averageBytesPerSecond() float64 {
	if s.Bytes <= 0 || s.UpperBytes > 0 || s.DurationSeconds <= 0 {
		return 0
	}
	return float64(s.Bytes) / s.DurationSeconds
}

// Keep twice the bandwidth needed by the more demanding of the sampled
// segments and the full-file average, including on progressive files.
func (r StreamRank) Constrained() bool {
	demand := max(float64(r.RequiredBytesPerSecond), r.Size.averageBytesPerSecond())
	return r.TTFBMillis > 1800 || r.Speed < 2*demand
}

// Compare only peers of the same edition and tier. For untimed files of
// the same episode, total bytes are a weaker proxy for bitrate. Never
// compare bytes against bytes per second.
func (s StreamSize) qualityWeight() float64 {
	if s.UpperBytes > 0 || s.Bytes <= 0 {
		return 0
	}
	if s.DurationSeconds > 0 {
		return s.averageBytesPerSecond()
	}
	return float64(s.Bytes)
}

func (r StreamRank) comparableSize(other StreamRank) bool {
	return StreamQualityTier(r.Height) == StreamQualityTier(other.Height) &&
		(r.Size.DurationSeconds > 0) == (other.Size.DurationSeconds > 0) &&
		r.Size.qualityWeight() > 0 && other.Size.qualityWeight() > 0
}

// Small differences can be audio, muxing overhead, or segment variation.
// Require a larger margin when either total was estimated from samples.
func (r StreamRank) richerThan(other StreamRank) bool {
	margin := 1.10
	if r.Size.Estimated || other.Size.Estimated {
		margin = 1.25
	}
	return r.Size.qualityWeight() >= margin*other.Size.qualityWeight()
}

func compareStreamClass(a, b StreamRank) int {
	af, bf := a.Fluent(), b.Fluent()
	if af != bf {
		if af {
			return -1
		}
		return 1
	}
	if af {
		if c := cmp.Compare(StreamQualityTier(b.Height), StreamQualityTier(a.Height)); c != 0 {
			return c
		}
	} else if a.Constrained() != b.Constrained() {
		if a.Constrained() {
			return 1
		}
		return -1
	}
	return 0
}

// CompareStreamRanks applies the same ordering to a pair. A tolerance
// relative to a group maximum cannot be used as a sort comparator.
func CompareStreamRanks(a, b StreamRank) int {
	if c := compareStreamClass(a, b); c != 0 {
		return c
	}
	closeSpeed := min(a.Speed, b.Speed) >= max(a.Speed, b.Speed)*0.85
	if !a.Constrained() && (a.Fluent() || closeSpeed) && a.comparableSize(b) {
		if a.richerThan(b) {
			return -1
		}
		if b.richerThan(a) {
			return 1
		}
	}
	if closeSpeed {
		if c := compareLatency(a, b); c != 0 {
			return c
		}
	}
	return cmp.Compare(b.Speed, a.Speed)
}

func compareLatency(a, b StreamRank) int {
	if a.TTFBMillis <= 0 || b.TTFBMillis <= 0 {
		return cmp.Compare(max(b.TTFBMillis, 0), max(a.TTFBMillis, 0))
	}
	return cmp.Compare(a.TTFBMillis, b.TTFBMillis)
}

// SortStreamRanks first establishes a network order. Within a fluent
// quality tier there is enough headroom to prefer a richer encode. Below
// that threshold only let quality decide between similarly fast routes.
func SortStreamRanks[T any](items []T, rank func(T) StreamRank) {
	slices.SortStableFunc(items, func(x, y T) int {
		a, b := rank(x), rank(y)
		return cmp.Or(compareStreamClass(a, b), cmp.Compare(b.Speed, a.Speed))
	})
	for len(items) > 0 {
		leader := rank(items[0])
		end := 1
		for end < len(items) && compareStreamClass(leader, rank(items[end])) == 0 {
			end++
		}
		for start := 0; start < end; {
			speed := rank(items[start]).Speed
			next := start + 1
			for next < end && rank(items[next]).Speed >= speed*0.85 {
				next++
			}
			band := items[start:next]
			slices.SortStableFunc(band, func(x, y T) int { return compareLatency(rank(x), rank(y)) })
			if !leader.Fluent() && !leader.Constrained() {
				preferMediaQuality(band, rank)
			}
			start = next
		}
		if leader.Fluent() {
			preferMediaQuality(items[:end], rank)
		}
		items = items[end:]
	}
}

// Anchor the margin to the richest comparable rendition. Preserve network
// order for near-equal encodes and leave missing or adaptive sizes in place.
func preferMediaQuality[T any](items []T, rank func(T) StreamRank) {
	for i := 0; i+1 < len(items); i++ {
		base := rank(items[i])
		if base.Size.qualityWeight() <= 0 {
			continue
		}
		richest := base
		for _, item := range items[i+1:] {
			if r := rank(item); base.comparableSize(r) && r.Size.qualityWeight() > richest.Size.qualityWeight() {
				richest = r
			}
		}
		if !richest.richerThan(base) {
			continue
		}
		for j := i + 1; j < len(items); j++ {
			if r := rank(items[j]); base.comparableSize(r) && !richest.richerThan(r) {
				// Insert at the front of this peer group. A swap would
				// reverse the network order of similar smaller files.
				promoted := items[j]
				for k := j - 1; k >= i; k-- {
					if base.comparableSize(rank(items[k])) {
						items[j] = items[k]
						j = k
					}
				}
				items[i] = promoted
				break
			}
		}
	}
}
