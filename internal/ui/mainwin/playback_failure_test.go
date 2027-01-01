package mainwin

import (
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/player"
)

func TestPlaybackFailureOverlay(t *testing.T) {
	mw, core, _, _ := newTestMainWindow(t)
	tt := ui.NewTester(mw.View, 360, 480)
	t.Cleanup(tt.Close)
	title := i18n.T("player.failure.title")
	core.Info.Update(func(s *player.Snapshot) {
		s.State = model.StateIdle
		s.PlaybackFailure = &player.PlaybackFailure{Title: "Episode 6", Network: true}
	})
	for range 4 {
		tt.Frame()
	}
	if !tt.HasExactText(title) || !tt.HasText(i18n.T("player.failure.network")) || !tt.HasText("Episode 6") {
		t.Fatalf("failure state missing from idle player: %v", tt.Texts())
	}
	core.Info.Update(func(s *player.Snapshot) {
		s.State = model.StateLoading
		s.PlaybackFailure = nil
	})
	for range 4 {
		tt.Frame()
	}
	if tt.HasExactText(title) {
		t.Fatal("failure remained visible after opening media")
	}
}
