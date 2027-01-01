package player

import (
	"slices"
	"testing"

	"github.com/nexmoe/BeePlayer/internal/model"
)

func TestPlaybackControlsFollowRemotePlayback(t *testing.T) {
	core, backend := newSegmentTestCore(t)
	core.Info.Update(func(s *Snapshot) { s.Position, s.Duration = 25, 100 })
	var actions []string
	var positions []float64
	remote := core.AttachRemotePlayback("episode.mkv", 1, RemoteStatus{Position: 25, Duration: 100}, func(action string, seconds float64) error {
		actions = append(actions, action)
		positions = append(positions, seconds)
		return nil
	})
	if remote == nil {
		t.Fatal("receiver did not take over the current playback")
	}
	_ = core.TogglePause()
	_ = core.SeekTo(43)
	_ = core.SeekBy(-5)
	_ = core.Resume()
	if !slices.Equal(actions, []string{"toggle", "seek", "seek-relative", "resume"}) || !slices.Equal(positions, []float64{0, 43, -5, 0}) {
		t.Fatalf("receiver commands = %v at %v", actions, positions)
	}
	remote.Update(RemoteStatus{Position: 52, Duration: 100, Paused: true})
	if view := core.PlaybackSnapshot(); !view.ExternalPlayback || view.Position != 52 || view.State != model.StatePaused {
		t.Fatalf("playback controls did not follow receiver state: %+v", view)
	}
	if core.Info.Snapshot().Position != 25 {
		t.Fatal("decoder position changed during casting")
	}
	remote.Detach(true)
	expectSegmentSeek(t, backend, "52")
	if view := core.PlaybackSnapshot(); view.ExternalPlayback || view.Position != 52 {
		t.Fatalf("local playback did not pick up the receiver's position: %+v", view)
	}
}
