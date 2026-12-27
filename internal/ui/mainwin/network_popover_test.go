package mainwin

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/player"
)

// Surface: cinema playback controls.
func TestNetworkControl(t *testing.T) {
	t.Run("user sees throughput next to the seek bar and only a safe host in network details", func(t *testing.T) {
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
			if !ok || !exists || btn.X < seek.X+seek.W || btn.X+btn.W > width || !tt.HasText("↓ 1.50 MB/s") {
				t.Fatalf("at width %g: seek=%+v btn=%+v text=%q", width, seek, btn, tt.Texts())
			}
		}
		if err := tt.Click(i18n.T("osc.network.label")); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		// Then bitrate, speed and buffered duration are visible but credentials are never displayed.
		if !tt.HasText("video.example:443") || !tt.HasText("6.5 s") || !tt.HasText("1.50 MB/s") || strings.Contains(strings.Join(tt.Texts(), " "), "private") {
			t.Fatalf("network details: %q", tt.Texts())
		}
		core.Info.Update(func(s *player.Snapshot) { s.IsNetworkResource = false; s.CurrentURL = "/tmp/local.mp4" })
		tt.Frame()
		if _, exists := tt.Find(i18n.T("osc.network.label")); exists || tt.HasText("video.example:443") {
			t.Fatal("network control remained on local playback")
		}
	})
}
