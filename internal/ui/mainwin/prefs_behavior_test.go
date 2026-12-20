package mainwin

import (
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/player"
	beeui "github.com/nexmoe/BeePlayer/internal/ui"
)

func TestUserChangesWindowPlaybackBehavior(t *testing.T) {
	t.Run("user limits automatic picture-in-picture to video", func(t *testing.T) {
		// Given playing audio and video, When video-only PiP is enabled,
		// Then minimizing only enters PiP for the video player.
		cfg, _ := config.OpenStore("")
		audio := player.Snapshot{State: model.StatePlaying, IsAudioOnly: model.MediaIsAudio}
		video := player.Snapshot{State: model.StatePlaying, IsAudioOnly: model.MediaNotAudio}
		if err := cfg.Set(config.KeyTogglePipByMinimizingWindow, false); err != nil {
			t.Fatal(err)
		}
		if minimizeEntersPIP(cfg, video) {
			t.Fatal("video entered PiP while the preference was off")
		}
		if err := cfg.Set(config.KeyTogglePipByMinimizingWindow, true); err != nil {
			t.Fatal(err)
		}
		if err := cfg.Set(config.KeyTogglePipByMinimizingWindowForVideoOnly, true); err != nil {
			t.Fatal(err)
		}
		if minimizeEntersPIP(cfg, audio) || !minimizeEntersPIP(cfg, video) {
			t.Fatal("video-only PiP did not distinguish audio from video")
		}
		if err := cfg.Set(config.KeyTogglePipByMinimizingWindowForVideoOnly, false); err != nil {
			t.Fatal(err)
		}
		if !minimizeEntersPIP(cfg, audio) {
			t.Fatal("audio was excluded with video-only mode disabled")
		}
	})

	t.Run("user toggles seeking and buffering indicators separately", func(t *testing.T) {
		// Given an offscreen main-window view, When the user toggles each indicator,
		// Then only the selected playback status is shown.
		cfg, _ := config.OpenStore("")
		w := New(nil, cfg, nil, beeui.AppActions{})
		defer w.Close()
		w.snapSig.Set(player.Snapshot{State: model.StatePlaying, Seeking: true})
		tt := ui.NewTester(w.View, 800, 450)
		defer tt.Close()
		if !tt.HasText("Seeking…") {
			t.Fatalf("seeking indicator missing: %v", tt.Texts())
		}
		if err := cfg.Set(config.KeyShowSeekingThrobber, false); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		if tt.HasText("Seeking…") {
			t.Fatal("seeking indicator remained visible")
		}
		w.snapSig.Set(player.Snapshot{State: model.StatePlaying, IsNetworkResource: true, PausedForCache: true})
		tt.Frame()
		if !tt.HasText("Buffering…") {
			t.Fatalf("buffering indicator missing: %v", tt.Texts())
		}
		if err := cfg.Set(config.KeyShowBufferingThrobber, false); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		if tt.HasText("Buffering…") || tt.HasText("Opening stream…") {
			t.Fatal("buffering indicator remained visible")
		}
	})

	t.Run("user chooses whether the video area crops or letterboxes", func(t *testing.T) {
		// Given a differently proportioned viewport, When the user toggles edge-to-edge,
		// Then the renderer selects cover or contain respectively.
		if videoFit(true) != ui.Cover || videoFit(false) != ui.Contain {
			t.Fatal("edge-to-edge did not select the expected video fit")
		}
	})
}
