//go:build darwin

package player

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/nexmoe/BeePlayer/internal/mpv"
)

func TestUserCanSeekRapidlyWithoutFreezing(t *testing.T) {
	t.Run("user scrubs repeatedly while video frames continue to arrive", func(t *testing.T) {
		// Given a seekable local video and a real offscreen libmpv renderer.
		const dylib = "../../deps/darwin-" + runtime.GOARCH + "/libmpv.2.dylib"
		if _, err := os.Stat(dylib); err != nil {
			t.Skip(err)
		}
		ffmpeg, err := exec.LookPath("ffmpeg")
		if err != nil {
			t.Skip(err)
		}
		clip := filepath.Join(t.TempDir(), "seek.mp4")
		cmd := exec.Command(ffmpeg, "-v", "error", "-f", "lavfi", "-i", "testsrc2=size=320x180:rate=60:duration=12", "-c:v", "mpeg4", "-g", "60", "-y", clip)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("prepare clip: %v %s", err, out)
		}
		lib, err := mpv.LoadLibrary(dylib)
		if err != nil {
			t.Fatal(err)
		}
		c := NewCore(1, CoreDeps{MPV: mpv.NewNativeController(lib), PreInitOptions: map[string]string{"ao": "null", "pause": "no"}})
		defer c.Shutdown()
		if err := c.AttachRender(); err != nil {
			t.Fatal(err)
		}
		c.Engine.SetViewportSize(320, 180, 1)
		if c.OpenURLs([]string{clip}) != 1 {
			t.Fatal("open video")
		}
		ready := time.NewTimer(5 * time.Second)
		defer ready.Stop()
		ticker := time.NewTicker(time.Second / 120)
		defer ticker.Stop()
		for {
			select {
			case <-ticker.C:
				_, _, ok := c.Engine.Frame(time.Now())
				if ok && c.Info.Snapshot().Duration > 0 {
					goto play
				}
			case <-ready.C:
				t.Fatal("no frame")
			}
		}
	play:
		// When the user sends fifty different seek targets while frames are polled.
		deadline := time.NewTimer(5 * time.Second)
		defer deadline.Stop()
		seekTicker := time.NewTicker(10 * time.Millisecond)
		defer seekTicker.Stop()
		seeks := 0
		var maxSeek, maxFrame time.Duration
		for seeks < 50 {
			select {
			case <-seekTicker.C:
				start := time.Now()
				err := c.SeekAbsolute(func() float64 {
					if seeks == 49 {
						return 9
					}
					return float64(seeks%8) + 0.25
				}(), true)
				maxSeek = max(maxSeek, time.Since(start))
				if err != nil {
					t.Fatal(err)
				}
				seeks++
			case <-ticker.C:
				start := time.Now()
				c.Engine.Frame(time.Now())
				maxFrame = max(maxFrame, time.Since(start))
			case <-deadline.C:
				t.Fatal("seeks or frames stalled for five seconds")
			}
		}
		// Then the latest target is eventually reached and polling remains responsive.
		settled := false
		for !settled {
			select {
			case <-ticker.C:
				start := time.Now()
				c.Engine.Frame(time.Now())
				maxFrame = max(maxFrame, time.Since(start))
				pos, err := c.MPV.GetDouble("time-pos")
				settled = err == nil && pos >= 8.8 && pos < 10.5
			case <-deadline.C:
				t.Fatalf("latest seek did not settle: position %.3f", c.Info.Snapshot().Position)
			}
		}
		t.Logf("worst seek=%s frame=%s", maxSeek, maxFrame)
		if maxSeek >= 5*time.Millisecond {
			t.Fatalf("seek stalled: %v", maxSeek)
		}
		if maxFrame >= time.Millisecond {
			t.Fatalf("frame stalled: %v", maxFrame)
		}
	})
}
