package player

import (
	"testing"

	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/model"
)

// Surface: native skip controls with delayed media-server metadata.
func TestSkipOfferPlayback(t *testing.T) {
	t.Run("user waits for metadata then skips the fallback intro only once", func(t *testing.T) {
		// Given a seekable episode still waiting for the media server.
		core, _ := newSegmentTestCore(t)
		setTestPreference(t, core.deps.Config, config.KeySkipIntroMode, "auto")
		core.Info.Update(func(s *Snapshot) {
			s.segmentsPending = true
			s.Duration, s.Position = 300, 15
		})
		offer := []model.MediaSegment{{Kind: model.SegmentIntro, Start: 10, End: 60}}
		release := core.OfferSkipSegments(1, offer)
		defer release()
		// When the plugin supplies its range early, playback waits for the server first.
		if s := core.Info.Snapshot(); s.Position != 15 || len(s.Segments) != 0 {
			t.Fatalf("skipped before server reply: %v, %+v", s.Position, s.Segments)
		}
		core.SetMediaSegments(nil)
		// Then the native auto-skip advances to the saved end and permits a manual rewind.
		if s := core.Info.Snapshot(); s.Position != 60 || s.ActiveSegment != nil {
			t.Fatalf("auto skip: %v, %+v", s.Position, s.ActiveSegment)
		}
		core.propertyChanged("time-pos", 60.0)
		core.propertyChanged("time-pos", 15.0)
		if s := core.Info.Snapshot(); s.Position != 15 || s.ActiveSegment != nil {
			t.Fatalf("rewind: %v, %+v", s.Position, s.ActiveSegment)
		}
	})
	t.Run("user avoids overlong skips and keeps the current plugin after an update", func(t *testing.T) {
		// Given a short episode where the old rule would skip most of the content.
		core, _ := newSegmentTestCore(t)
		core.Info.Update(func(s *Snapshot) { s.Duration, s.Position = 60, 2 })
		old := core.OfferSkipSegments(1, []model.MediaSegment{{Kind: model.SegmentIntro, End: 45}})
		if s := core.Info.Snapshot(); s.ActiveSegment != nil {
			t.Fatalf("unexpected long marker: %+v", s.ActiveSegment)
		}
		// When a replacement rule is ready before the previous one is withdrawn.
		current := core.OfferSkipSegments(1, []model.MediaSegment{{Kind: model.SegmentIntro, End: 10}})
		old()
		// Then the user can still dismiss the new prompt and it is gone on disable.
		if s := core.Info.Snapshot(); s.ActiveSegment == nil || s.ActiveSegment.End != 10 {
			t.Fatalf("updated marker: %+v", s.ActiveSegment)
		}
		core.DismissActiveSegment()
		if s := core.Info.Snapshot(); s.ActiveSegment != nil {
			t.Fatalf("dismissed marker: %+v", s.ActiveSegment)
		}
		current()
		if s := core.Info.Snapshot(); len(s.Segments) != 0 {
			t.Fatalf("stale timeline after disable: %+v", s.Segments)
		}
	})
}
