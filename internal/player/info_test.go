package player

import (
	"github.com/nexmoe/BeePlayer/internal/model"
	"runtime"
	"testing"
)

func TestUserPlaybackUpdatesStayLightWithPreviews(t *testing.T) {
	t.Run("user plays a video with many timeline previews", func(t *testing.T) {
		// Given several megabytes of timeline previews for an open video.
		p := NewPlaybackInfo()
		p.SetThumbnails([]model.Thumbnail{{RGBA: make([]byte, 8<<20)}}, 1)
		p.EmitOSD(model.OSDMessage{Type: model.OSDScreenshot, ScreenshotRGBA: make([]byte, 8<<20)})
		runtime.GC()
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		// When playback positions and snapshots are updated repeatedly.
		for i := 0; i < 5; i++ {
			p.Update(func(s *Snapshot) { s.Position++ })
			_ = p.Snapshot()
		}
		runtime.ReadMemStats(&after)
		// Then playback does not allocate copies of the preview pixels.
		if allocated := after.TotalAlloc - before.TotalAlloc; allocated > 2<<20 {
			t.Fatalf("playback updates allocated %d bytes for unchanged previews", allocated)
		}
	})
}

func TestUserCanObservePlaybackState(t *testing.T) {
	// Given a new playback session and an observer.
	p := NewPlaybackInfo()
	changes := 0
	off := p.OnChange(func() { changes++ })
	// When playback starts and an invalid transition is requested.
	if !p.SetState(model.StateLoading) || p.SetState(model.StateIdle) {
		t.Fatal("transition guard failed")
	}
	// Then the valid state is visible and the invalid transition has no effect.
	if p.Snapshot().State != model.StateLoading || changes != 1 {
		t.Fatal("unexpected playback state or notifications")
	}
	off()
	p.SetState(model.StatePlaying)
	if changes != 1 {
		t.Fatal("unsubscribed observer was called")
	}
}

func TestUserKeepsPreviewsIsolatedAcrossFiles(t *testing.T) {
	t.Run("user switches videos while timeline previews are loading", func(t *testing.T) {
		// Given previews generated for the first video.
		p := NewPlaybackInfo()
		source := []model.Thumbnail{{RealTime: 1, Width: 1, Height: 1, RGBA: []byte{1, 2, 3, 255}}}
		p.SetThumbnails(source, 1)
		source[0].RGBA[0] = 99
		// When a consumer changes a returned preview and the next file opens.
		first := p.ThumbnailAt(1)
		if first == nil || first.RGBA[0] != 1 {
			t.Fatal("preview changed with its source buffer")
		}
		first.RGBA[0] = 88
		if again := p.ThumbnailAt(1); again == nil || again.RGBA[0] != 1 {
			t.Fatal("preview changed with a consumer's copy")
		}
		p.SetThumbnails(nil, 0)
		// Then the previous video's preview is no longer visible.
		if p.ThumbnailAt(1) != nil || p.Snapshot().ThumbnailCount != 0 || p.Snapshot().ThumbnailsProgress != 0 {
			t.Fatal("old previews remained after opening the next video")
		}
	})
}

func TestUserCanReadDetachedPlaybackDataAndOSDEvents(t *testing.T) {
	// Given media metadata and an OSD subscriber.
	p := NewPlaybackInfo()
	p.Update(func(s *Snapshot) {
		s.Artwork = []byte{1, 2}
		s.Duration = 10
		s.Position = 3
	})
	p.SetThumbnails([]model.Thumbnail{{RealTime: 1, RGBA: []byte{7}}, {RealTime: 5, RGBA: []byte{8}}}, 1)
	var got model.OSDMessage
	off := p.OnOSD(func(m model.OSDMessage) { got = m })
	// When the user reads and mutates a snapshot and receives a message.
	snap := p.Snapshot()
	snap.Artwork[0] = 9
	p.ThumbnailAt(1).RGBA[0] = 0
	p.EmitOSD(model.OSDMessage{Type: model.OSDVolume, Text: "42"})
	off()
	// Then the internal data remains intact, and the event contains the message.
	fresh := p.Snapshot()
	if fresh.Artwork[0] != 1 || p.ThumbnailAt(1).RGBA[0] != 7 || fresh.ThumbnailCount != 2 || fresh.Remaining != 7 || p.ThumbnailAt(4).RealTime != 5 || got.Text != "42" || fresh.LastOSD.Type != model.OSDVolume {
		t.Fatal("unexpected snapshot or OSD")
	}
}
