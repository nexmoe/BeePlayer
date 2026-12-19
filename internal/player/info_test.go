package player

import (
	"github.com/nexmoe/BeePlayer/internal/model"
	"testing"
)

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

func TestUserCanReadDetachedPlaybackDataAndOSDEvents(t *testing.T) {
	// Given media metadata and an OSD subscriber.
	p := NewPlaybackInfo()
	p.Update(func(s *Snapshot) {
		s.Artwork = []byte{1, 2}
		s.Duration = 10
		s.Position = 3
		s.Thumbnails = []model.Thumbnail{{RealTime: 1, RGBA: []byte{7}}, {RealTime: 5, RGBA: []byte{8}}}
	})
	var got model.OSDMessage
	off := p.OnOSD(func(m model.OSDMessage) { got = m })
	// When the user reads and mutates a snapshot and receives a message.
	snap := p.Snapshot()
	snap.Artwork[0] = 9
	snap.Thumbnails[0].RGBA[0] = 0
	p.EmitOSD(model.OSDMessage{Type: model.OSDVolume, Text: "42"})
	off()
	// Then the internal data remains intact, and the event contains the message.
	fresh := p.Snapshot()
	if fresh.Artwork[0] != 1 || fresh.Thumbnails[0].RGBA[0] != 7 || fresh.Remaining != 7 || p.ThumbnailAt(4).RealTime != 5 || got.Text != "42" || fresh.LastOSD.Type != model.OSDVolume {
		t.Fatal("unexpected snapshot or OSD")
	}
}
