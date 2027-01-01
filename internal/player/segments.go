package player

import (
	"cmp"
	"math"
	"slices"
	"time"

	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/model"
)

type segmentKey struct {
	kind       model.SegmentKind
	start, end float64
}

type segmentPlayback struct {
	generation uint64
	url        string
}

func (p segmentPlayback) matches(s *Snapshot) bool {
	return p.generation == s.PlaybackGeneration && p.url == s.CurrentURL && segmentPlaybackReady(s)
}

func segmentPlaybackReady(s *Snapshot) bool {
	return s.State == model.StatePlaying || s.State == model.StatePaused
}

func normalizePlaybackSegments(segments []model.MediaSegment) []model.MediaSegment {
	segments = slices.DeleteFunc(slices.Clone(segments), func(seg model.MediaSegment) bool {
		return !(seg.Start >= 0 && seg.End > seg.Start) || math.IsInf(seg.End, 0)
	})
	slices.SortStableFunc(segments, func(a, b model.MediaSegment) int { return cmp.Compare(a.Start, b.Start) })
	return segments
}

func resetSegments(s *Snapshot) {
	s.Segments, s.ActiveSegment, s.handledSegments = nil, nil, nil
	s.explicitSegments, s.skipOffers, s.segmentsPending = nil, nil, false
}

func setSegments(s *Snapshot, segments []model.MediaSegment) {
	s.explicitSegments = segments
	s.segmentsPending = false
	deriveChapterSegments(s)
}

func deriveChapterSegments(s *Snapshot) {
	if s.segmentsPending {
		return
	}
	s.Segments = s.explicitSegments
	if len(s.Segments) == 0 {
		s.Segments = model.ParseChapterSegments(s.Chapters, s.Duration)
	}
	s.mergeSkipOffers()
}

// SetMediaSegments sets explicit markers for the current file. An empty slice
// lets the player infer segments from chapters.
func (c *Core) SetMediaSegments(segments []model.MediaSegment) {
	c.setMediaSegments(segments, nil)
}

func (c *Core) setMediaSegments(segments []model.MediaSegment, playback *segmentPlayback) {
	segments = normalizePlaybackSegments(segments)
	var skip *seekRequest
	c.Info.Update(func(s *Snapshot) {
		if !segmentPlaybackReady(s) || playback != nil && !playback.matches(s) {
			return
		}
		if playback != nil && len(segments) == 0 && len(s.explicitSegments) > 0 {
			return
		}
		setSegments(s, segments)
		skip = c.refreshActiveSegment(s)
	})
	c.queueAutomaticSegmentSkip(skip)
}

func (c *Core) loadMediaSegments(media *TrackedMedia, playback segmentPlayback) {
	if media == nil || media.LoadSegments == nil {
		return
	}
	go func() {
		c.setMediaSegments(media.LoadSegments(), &playback)
	}()
}

func (c *Core) segmentMode(kind model.SegmentKind) string {
	switch kind {
	case model.SegmentIntro:
		return c.deps.Config.String(config.KeySkipIntroMode)
	case model.SegmentOutro:
		return c.deps.Config.String(config.KeySkipOutroMode)
	default:
		return "button"
	}
}

func segmentContains(seg model.MediaSegment, pos float64) bool {
	return seg.Start <= pos && pos < seg.End-0.25
}

func keyForSegment(seg model.MediaSegment) segmentKey {
	return segmentKey{kind: seg.Kind, start: seg.Start, end: seg.End}
}

// refreshActiveSegment runs with the PlaybackInfo lock held.
func (c *Core) refreshActiveSegment(s *Snapshot) *seekRequest {
	if segmentPlaybackReady(s) && s.CanSeek() && !s.segmentsPending {
		for _, seg := range s.Segments {
			if !segmentContains(seg, s.Position) || slices.Contains(s.handledSegments, keyForSegment(seg)) {
				continue
			}
			switch c.segmentMode(seg.Kind) {
			case "off":
				continue
			case "auto":
				if c.MPV != nil {
					request := c.takeSegment(s, seg)
					if seg.Kind == model.SegmentIntro {
						request.notice = "Skipped Intro"
					} else {
						request.notice = "Skipped Outro"
					}
					return &request
				}
			}
			if s.ActiveSegment == nil || *s.ActiveSegment != seg {
				s.ActiveSegment = &seg
			}
			return nil
		}
	}
	s.ActiveSegment = nil
	return nil
}

func (c *Core) takeSegment(s *Snapshot, seg model.MediaSegment) seekRequest {
	// Copy before appending so concurrently published Snapshots never race.
	nextHandled := make([]segmentKey, len(s.handledSegments)+1)
	copy(nextHandled, s.handledSegments)
	nextHandled[len(s.handledSegments)] = keyForSegment(seg)
	s.handledSegments = nextHandled
	s.ActiveSegment = nil
	if seg.Kind == model.SegmentOutro && s.Duration > 0 && seg.End >= s.Duration-1.0 &&
		c.deps.Config != nil && c.deps.Config.Bool(config.KeyPlaylistAutoPlayNext) &&
		snapshotHasNextPlaylistItem(s) {
		return seekRequest{
			nextItem: true,
			playback: &segmentPlayback{generation: s.PlaybackGeneration, url: s.CurrentURL},
		}
	}
	return seekRequest{
		seconds: seg.End, mode: "absolute+exact",
		playback: &segmentPlayback{generation: s.PlaybackGeneration, url: s.CurrentURL},
	}
}

func (c *Core) updatePosition(pos float64) {
	var skip *seekRequest
	c.Info.updatePositionAndSegments(pos, time.Now(), func(s *Snapshot) {
		skip = c.refreshActiveSegment(s)
	})
	c.queueAutomaticSegmentSkip(skip)
}

func (c *Core) queueAutomaticSegmentSkip(skip *seekRequest) {
	if skip != nil {
		_ = c.enqueueSeek(*skip)
	}
}

// SkipActiveSegment seeks past the active segment and suppresses it on revisits.
func (c *Core) SkipActiveSegment() bool {
	if c.MPV == nil {
		return false
	}
	var skip *seekRequest
	c.Info.Update(func(s *Snapshot) {
		if segmentPlaybackReady(s) && s.ActiveSegment != nil {
			request := c.takeSegment(s, *s.ActiveSegment)
			skip = &request
		}
	})
	return skip != nil && c.enqueueSeek(*skip) == nil
}

// DismissActiveSegment suppresses the current marker for this file.
func (c *Core) DismissActiveSegment() {
	c.Info.Update(func(s *Snapshot) {
		if s.ActiveSegment != nil {
			s.handledSegments = append(s.handledSegments, keyForSegment(*s.ActiveSegment))
			s.ActiveSegment = nil
		}
	})
}
