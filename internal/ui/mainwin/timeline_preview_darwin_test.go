//go:build darwin

package mainwin

import (
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/ffmpeg"
	"github.com/nexmoe/BeePlayer/internal/mpv"
	"github.com/nexmoe/BeePlayer/internal/player"
	appuib "github.com/nexmoe/BeePlayer/internal/ui"
)

// Surface: macOS offscreen player with MyGo's CPU-rendered seek bar.
func TestPlaybackTimelineHover(t *testing.T) {
	t.Run("user sweeps across an indexed film and sees the final preview without moving again", func(t *testing.T) {
		// Given a paused libmpv movie with a blue scene only at the final hover target.
		lib, err := mpv.LoadLibrary("../../../deps/darwin-" + runtime.GOARCH + "/libmpv.2.dylib")
		if err != nil {
			t.Skipf("libmpv unavailable: %v", err)
		}
		bin, err := exec.LookPath("ffmpeg")
		if err != nil {
			t.Skip("requires ffmpeg")
		}
		path := filepath.Join(t.TempDir(), "scrub.mp4")
		cmd := exec.CommandContext(t.Context(), bin, "-nostdin", "-v", "error", "-f", "lavfi", "-i", "color=red:size=640x360:rate=1:duration=30",
			"-vf", "drawbox=c=blue:t=fill:enable='between(t,22,25)'", "-c:v", "mpeg4", "-g", "1", path)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("fixture: %v %s", err, out)
		}
		cfg, err := config.OpenStore("")
		if err != nil {
			t.Fatal(err)
		}
		if err := cfg.Set(config.KeyPauseWhenOpen, true); err != nil {
			t.Fatal(err)
		}
		manager := player.NewManager(player.ManagerDeps{Config: cfg, FFmpeg: &ffmpeg.Controller{FFmpeg: bin}, NewMPV: func() *mpv.Controller { return mpv.NewNativeController(lib) }})
		defer manager.ShutdownAll(10 * time.Second)
		core := manager.NewPlayerCoreWithOptions(map[string]string{"ao": "null", "vo": "null"})
		changed := make(chan struct{}, 1)
		defer core.Info.OnChange(func() {
			select {
			case changed <- struct{}{}:
			default:
			}
		})()
		if core.OpenURLs([]string{path}) != 1 {
			t.Fatal("cannot open fixture")
		}
		timeout := time.NewTimer(10 * time.Second)
		defer timeout.Stop()
		for core.Info.Published().ThumbnailsProgress != 1 {
			select {
			case <-changed:
			case <-timeout.C:
				t.Fatal("indexing timed out")
			}
		}
		if n := core.Info.Published().ThumbnailCount; n != 30 {
			t.Fatalf("incomplete index, %d frames", n)
		}
		mw := New(core, cfg, nil, appuib.AppActions{})
		defer mw.Close()
		tt := ui.NewTester(mw.View, 960, 540)
		defer tt.Close()
		mw.FadeInControls()
		tt.Frame()
		slider, ok := tt.Find("Playback Position")
		if !ok {
			t.Fatal("missing timeline")
		}
		// When the user moves faster than decoding and leaves the cursor in place.
		for _, fraction := range []float32{0.1, 0.9, 0.3, 0.6, 0.2, 0.8} {
			tt.MoveTo(ui.Point{X: slider.X + slider.W*fraction, Y: slider.Y + slider.H/2})
			tt.Frame()
		}
		// Then the final frame is blue and the timestamp remains visible.
		// Poll the rendered surface as the real background decoder posts its result.
		tick := time.NewTicker(5 * time.Millisecond)
		defer tick.Stop()
		timeout.Reset(3 * time.Second)
		for {
			select {
			case <-timeout.C:
				t.Fatalf("preview did not reach the blue scene: %v", tt.Texts())
			case <-tick.C:
				tt.Advance(16 * time.Millisecond)
			}
			frame, shown := tt.Find("Thumbnail Preview Frame")
			if _, loading := tt.Find("Thumbnail Placeholder"); !shown || loading {
				continue
			}
			color := tt.Image().RGBAAt(int(frame.X+frame.W/2), int(frame.Y+frame.H/2))
			if color.B > 180 && color.R < 60 && tt.HasText("00:24") {
				break
			}
		}
	})
}
