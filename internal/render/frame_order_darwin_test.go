//go:build darwin && !ios

package render

import (
	"bytes"
	"os/exec"
	"path/filepath"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/mpv"
)

func TestUserSeesMonotonicVideoFrames(t *testing.T) {
	// Given a lossless 60 fps clip with its frame number encoded in eight wide stripes.
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip(err)
	}
	path := filepath.Join(t.TempDir(), "sequence.mkv")
	var raw bytes.Buffer
	frame := make([]byte, 64*64*3)
	for id := 1; id <= 240; id++ {
		for y := 0; y < 64; y++ {
			for x := 0; x < 64; x++ {
				v := byte(0)
				if id&(1<<(x/8)) != 0 {
					v = 255
				}
				i := (y*64 + x) * 3
				frame[i], frame[i+1], frame[i+2] = v, v, v
			}
		}
		raw.Write(frame)
	}
	cmd := exec.Command(ffmpeg, "-v", "error", "-f", "rawvideo", "-pix_fmt", "rgb24", "-s", "64x64", "-r", "60", "-i", "pipe:0", "-c:v", "ffv1", "-pix_fmt", "bgr0", "-y", path)
	cmd.Stdin = &raw
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("create frame sequence: %v: %s", err, out)
	}
	for _, hz := range []int{60, 120} {
		t.Run("user sees ordered frames at "+strconv.Itoa(hz)+" Hz", func(t *testing.T) {
			c, e := offscreenEngine(t)
			var seeks atomic.Int64
			var active atomic.Bool
			c.SetEventCallback(func(ev mpv.Event) {
				if active.Load() && ev.Type == mpv.EventSeek {
					seeks.Add(1)
				}
			})
			e.SetViewportSize(64, 64, 1)
			if err := c.LoadFile(path); err != nil {
				t.Fatal(err)
			}
			view := ui.NewEngineVideoPlayer(e)
			defer view.Close()
			tester := ui.NewTester(func() { ui.Video(view).Fit(ui.FillBox).Style(style.Width(64), style.Height(64)) }, 64, 64)
			defer tester.Close()
			if err := c.SetFlag("pause", false); err != nil {
				t.Fatal(err)
			}
			// When a consumer polls an offscreen player at the requested display rate.
			deadline := time.NewTimer(5 * time.Second)
			defer deadline.Stop()
			tick := time.NewTicker(time.Second / time.Duration(hz))
			defer tick.Stop()
			lastID, unique := 0, 0
			lastPos := float64(0)
			var started time.Time
			for {
				select {
				case <-tick.C:
					tester.Frame()
					image := tester.Image()
					id := 0
					if image.Bounds().Dx() != 64 {
						continue
					}
					for bit := 0; bit < 8; bit++ {
						if image.RGBAAt(bit*8+4, 32).R > 127 {
							id |= 1 << bit
						}
					}
					pos, err := c.GetDouble("time-pos")
					if err != nil {
						continue
					}
					if id == 0 {
						continue
					}
					if started.IsZero() {
						started = time.Now()
						active.Store(true)
						lastID = id
						lastPos = pos
						unique = 1
						continue
					}
					// Then neither decoded source-frame number nor playback position moves backwards.
					if id < lastID {
						t.Fatalf("source frame moved backward from %d to %d", lastID, id)
					}
					if pos+0.00001 < lastPos {
						t.Fatalf("time-pos moved backward from %.4f to %.4f", lastPos, pos)
					}
					if id != lastID {
						unique++
					}
					lastID = id
					lastPos = pos
					if time.Since(started) >= 3*time.Second {
						if seeks.Load() != 0 {
							t.Fatalf("unexpected seeks: %d", seeks.Load())
						}
						minimum := 110
						if hz == 120 {
							minimum = 150
						}
						if unique < minimum {
							t.Fatalf("only %d distinct frames in 3 seconds", unique)
						}
						t.Logf("%d distinct frames, last frame %d, time %.3f", unique, lastID, pos)
						return
					}
				case <-deadline.C:
					t.Fatalf("playback did not finish: last frame %d", lastID)
				}
			}
		})
	}
}
