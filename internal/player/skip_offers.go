package player

import (
	"math"
	"slices"

	"github.com/nexmoe/BeePlayer/internal/model"
)

// Offers are immutable. Their identity lets an old plugin instance retire
// without accidentally withdrawing the replacement's markers.
type skipOffer struct {
	segments []model.MediaSegment
}

func (s *Snapshot) AcceptsSkipSegments() bool {
	return segmentPlaybackReady(s) && s.CanSeek() && !s.Live && s.IsAudioOnly != model.MediaIsAudio &&
		s.CurrentURL != "" && s.Duration > 0 && !math.IsInf(s.Duration, 0)
}

// OfferSkipSegments adds missing intro/outro markers to this playback only.
// The returned release function is owned by the plugin runtime.
func (c *Core) OfferSkipSegments(generation uint64, segments []model.MediaSegment) func() {
	offer := &skipOffer{segments: normalizePlaybackSegments(segments)}
	var skip *seekRequest
	added := false
	c.Info.Update(func(s *Snapshot) {
		if generation != s.PlaybackGeneration || !s.AcceptsSkipSegments() || len(offer.segments) == 0 {
			return
		}
		s.skipOffers = append(slices.Clone(s.skipOffers), offer)
		added = true
		deriveChapterSegments(s)
		skip = c.refreshActiveSegment(s)
	})
	c.queueAutomaticSegmentSkip(skip)
	if !added {
		return nil
	}
	return func() {
		var skip *seekRequest
		c.Info.Update(func(s *Snapshot) {
			i := slices.Index(s.skipOffers, offer)
			if i < 0 {
				return
			}
			s.skipOffers = slices.Delete(slices.Clone(s.skipOffers), i, i+1)
			deriveChapterSegments(s)
			skip = c.refreshActiveSegment(s)
		})
		c.queueAutomaticSegmentSkip(skip)
	}
}

func (s *Snapshot) mergeSkipOffers() {
	if len(s.skipOffers) == 0 || !s.AcceptsSkipSegments() {
		return
	}
	// Server/embedded markers win. Never chain two overlapping skips or
	// install a second intro from a different plugin for the same episode.
	segments := slices.Clip(s.Segments)
	for _, offer := range slices.Backward(s.skipOffers) {
		for _, seg := range offer.segments {
			if (seg.Kind != model.SegmentIntro && seg.Kind != model.SegmentOutro) || seg.End > s.Duration || seg.End-seg.Start > s.Duration/2 {
				continue
			}
			if !slices.ContainsFunc(segments, func(other model.MediaSegment) bool {
				return seg.Kind == other.Kind || seg.Start < other.End && seg.End > other.Start
			}) {
				segments = append(segments, seg)
			}
		}
	}
	if len(segments) > len(s.Segments) {
		s.Segments = normalizePlaybackSegments(segments)
	}
}
