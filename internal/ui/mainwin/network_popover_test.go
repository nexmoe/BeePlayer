package mainwin

import (
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/player"
)

// Surface: cinema playback controls.
func TestNetworkControl(t *testing.T) {
	t.Run("user sees a live badge and pause status until switching to a seekable window or a movie", func(t *testing.T) {
		// Given a live station with a rolling buffer and real video dimensions.
		mw, core, _, _ := newTestMainWindow(t)
		core.Info.Update(func(s *player.Snapshot) {
			s.Live, s.IsNetworkResource, s.SeekDisabled = true, true, true
			s.CurrentURL = "https://example.com/channel.m3u8"
		})
		tt := ui.NewTester(mw.View, 360, 540)
		defer tt.Close()
		// When opening a narrow player and pausing.
		tt.Frame()
		status, ok := tt.Find("Stream status")
		net, netOK := tt.Find(i18n.T("osc.network.label"))
		if !ok || !netOK || status.Y+status.H > net.Y || !tt.HasText("1920 × 1080") || !tt.HasText(i18n.T("welcome.card.live")) {
			t.Fatalf("status %v network %v text %v", status, net, tt.Texts())
		}
		core.Info.Update(func(s *player.Snapshot) { s.State = model.StatePaused })
		tt.Frame()
		if !tt.HasText(i18n.T("osc.network.paused")) || tt.HasText(i18n.T("osc.playbackPosition")) {
			t.Fatal(tt.Texts())
		}
		// Then a DVR window can seek, and a movie also restores the normal time display.
		core.Info.Update(func(s *player.Snapshot) { s.SeekDisabled = false })
		tt.Frame()
		if !tt.HasText(i18n.T("osc.playbackPosition")) || !tt.HasText(i18n.T("welcome.card.live")) {
			t.Fatal(tt.Texts())
		}
		core.Info.Update(func(s *player.Snapshot) { s.Live = false })
		tt.Resize(960, 540)
		tt.Frame()
		if tt.HasText(i18n.T("welcome.card.live")) || !tt.HasText("2:00") {
			t.Fatal(tt.Texts())
		}
	})
	t.Run("user can pause live picture in picture without a timeline", func(t *testing.T) {
		// Given a non-seekable live channel in picture in picture.
		mw, core, _, _ := newTestMainWindow(t)
		core.Info.Update(func(s *player.Snapshot) {
			s.Live, s.IsNetworkResource, s.SeekDisabled = true, true, true
			s.Duration = 0
		})
		mw.snapSig.Set(core.Info.Snapshot())
		tt := ui.NewTester(func() { mw.renderPIP(nil, nil) }, 480, 270)
		defer tt.Close()
		// When hovering over the player.
		tt.MoveTo(ui.Point{X: 200, Y: 112})
		tt.Advance(240 * time.Millisecond)
		// Then a live indicator replaces the progress control.
		if tt.HasText("PiP Controls Timeline") || !tt.HasText(i18n.T("common.pause")) || !tt.HasText(i18n.T("welcome.card.live")) {
			t.Fatal(tt.Texts())
		}
	})
	t.Run("user opens a stream without a duration and gets network controls without a fake timeline", func(t *testing.T) {
		// Given an active network stream without a fixed duration.
		mw, core, _, _ := newTestMainWindow(t)
		core.Info.Update(func(s *player.Snapshot) {
			s.IsNetworkResource = true
			s.CurrentURL = "https://example.com/channel.m3u8"
			s.Duration = 0
		})
		tt := ui.NewTester(mw.View, 960, 540)
		defer tt.Close()
		// When changing the player width.
		for _, width := range []float32{960, 360} {
			tt.Resize(width, 540)
			tt.Frame()
			// Then the user can still pause or check throughput without seeking to a bogus end.
			for _, key := range []string{"osc.playbackPosition", "osc.toggleRemainingTime"} {
				if _, found := tt.Find(i18n.T(key)); found {
					t.Errorf("inapplicable %s at %g", key, width)
				}
			}
			for _, key := range []string{"osc.playOrPause", "osc.network.label"} {
				if _, found := tt.Find(i18n.T(key)); !found {
					t.Errorf("missing %s at %g", key, width)
				}
			}
		}
	})
	t.Run("user sees throughput in the bottom-right controls and only a safe host in network details", func(t *testing.T) {
		// Given a signed stream, actual playback controls and live transfer statistics.
		mw, core, _, _ := newTestMainWindow(t)
		core.Info.Update(func(s *player.Snapshot) {
			s.CurrentURL = "https://user:secret@video.example:443/private/index.m3u8?token=secret"
			s.IsNetworkResource = true
			s.CacheSpeed = 1572864
			s.DemuxCacheDuration = 6.5
			s.VideoBitrate = 2345000
		})
		tt := ui.NewTester(mw.View, 960, 540)
		defer tt.Close()
		// When the user narrows the window and opens the network popover.
		for _, width := range []float32{960, 440, 360} {
			tt.Resize(width, 540)
			tt.Frame()
			btn, ok := tt.Find(i18n.T("osc.network.label"))
			seek, exists := tt.Find(i18n.T("osc.playbackPosition"))
			play, playOK := tt.Find(i18n.T("osc.playOrPause"))
			settings, settingsOK := tt.Find(i18n.T("osc.quickSettings"))
			if !ok || !exists || !playOK || !settingsOK || seek.Y+seek.H > btn.Y || seek.X+seek.W < btn.X+btn.W ||
				btn.X < play.X+play.W || btn.X+btn.W > settings.X || btn.Y+btn.H/2 != settings.Y+settings.H/2 || !tt.HasText("1.50 MiB/s") {
				t.Fatalf("at width %g: seek=%+v play=%+v rate=%+v settings=%+v text=%q", width, seek, play, btn, settings, tt.Texts())
			}
		}
		if err := tt.Click(i18n.T("osc.network.label")); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		// Then bitrate, speed and buffered duration are visible but credentials are never displayed.
		if !tt.HasText("video.example:443") || !tt.HasText("6.5 s") || !tt.HasText("1.50 MiB/s") || strings.Contains(strings.Join(tt.Texts(), " "), "private") {
			t.Fatalf("network details: %q", tt.Texts())
		}
		core.Info.Update(func(s *player.Snapshot) { s.IsNetworkResource = false; s.CurrentURL = "/tmp/local.mp4" })
		tt.Frame()
		if _, exists := tt.Find(i18n.T("osc.network.label")); exists || tt.HasText("video.example:443") {
			t.Fatal("network control remained on local playback")
		}
	})
}

func TestNetworkDiagnostics(t *testing.T) {
	t.Run("user checks playback risk and cache details in a narrow player", func(t *testing.T) {
		// Given a real player window displaying a slow stream.
		mw, core, _, _ := newTestMainWindow(t)
		core.Info.Update(func(s *player.Snapshot) {
			s.CurrentURL = "https://example.org/private.m3u8?token=secret"
			s.IsNetworkResource = true
			s.Quality = player.StreamQuality{Route: "Route B", Alternatives: 2, Consumption: 1 << 20, Ratio: .75, AtRisk: true, DepletionSeconds: 15, Stalls: 2, StallSeconds: 4.1, Target: 6, Active: 4, TTFBMillis: 125, DiskBytes: 35 << 20, MemoryBytes: 9 << 20, NextEpisode: "ready"}
		})
		tt := ui.NewTester(mw.View, 360, 540)
		defer tt.Close()
		tt.Frame()
		// When opening diagnostics and switching from quality to cache.
		for _, step := range []struct{ key, want string }{{"label", "example.org"}, {"quality", "0.75×"}, {"cache", "35.0 MB"}, {"overview", "Route B"}} {
			if err := tt.Click(i18n.T("osc.network." + step.key)); err != nil {
				t.Fatal(err)
			}
			tt.Frame()
			// Then the same player exposes the right measurements without leaking credentials.
			if !tt.HasText(step.want) || strings.Contains(strings.Join(tt.Texts(), " "), "secret") {
				t.Fatalf("after %s: %v", step.key, tt.Texts())
			}
			if r, ok := tt.Find("Network Info Popover"); !ok || r.X < 0 || r.Y < 0 || r.X+r.W > 360 || r.Y+r.H > 540 {
				t.Fatalf("clipped network panel %v", r)
			}
		}
	})
}
