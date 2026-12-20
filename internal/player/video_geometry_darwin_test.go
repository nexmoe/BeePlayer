package player

import (
	"runtime"
	"testing"
	"time"

	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/mpv"
)

func TestNativeVideoDisplayGeometry(t *testing.T) {
	t.Run("user rotates crops and overrides the aspect of a video", func(t *testing.T) {
		// Given a real libmpv player and a synthetic widescreen clip.
		lib, err := mpv.LoadLibrary("../../deps/darwin-" + runtime.GOARCH + "/libmpv.2.dylib")
		if err != nil {
			t.Skipf("BeePlayer libmpv unavailable: %v", err)
		}
		core := NewCore(1, CoreDeps{
			MPV:            mpv.NewNativeController(lib),
			PreInitOptions: map[string]string{"pause": "yes"},
		})
		defer core.Shutdown()
		updates := make(chan struct{}, 1)
		defer core.Info.OnChange(func() {
			select {
			case updates <- struct{}{}:
			default:
			}
		})()

		checkSize := func(w, h, rotation int) {
			t.Helper()
			deadline := time.NewTimer(3 * time.Second)
			defer deadline.Stop()
			for {
				snap := core.Info.Snapshot()
				gotW, gotH := snap.VideoDisplaySize()
				if snap.State == model.StatePaused && gotW == w && gotH == h && snap.DisplayRotation == rotation {
					return
				}
				select {
				case <-updates:
				case <-deadline.C:
					t.Fatalf("display = %dx%d, want %dx%d (state %s, output %dx%d at %d°)", gotW, gotH, w, h, snap.State, snap.DisplayWidth, snap.DisplayHeight, snap.DisplayRotation)
				}
			}
		}
		if n := core.OpenURLs([]string{"av://lavfi:color=c=red:s=160x90:r=24"}); n != 1 {
			t.Fatalf("opened %d clips, want 1", n)
		}
		checkSize(160, 90, 0)

		// When the user changes rotation, crop or picture aspect while paused.
		// Then the observed playback geometry reflects each change.
		if err := core.SetRotation(90); err != nil {
			t.Fatal(err)
		}
		checkSize(90, 160, 90)
		if err := core.SetRotation(270); err != nil {
			t.Fatal(err)
		}
		checkSize(90, 160, 270)
		if err := core.SetRotation(0); err != nil {
			t.Fatal(err)
		}
		checkSize(160, 90, 0)
		if err := core.SetAspect("4:3"); err != nil {
			t.Fatal(err)
		}
		checkSize(160, 120, 0)
		if err := core.SetCrop("80x60+0+0"); err != nil {
			t.Fatal(err)
		}
		checkSize(80, 80, 0)
		if err := core.SetCrop(""); err != nil {
			t.Fatal(err)
		}
		checkSize(160, 120, 0)
		if err := core.SetAspect("no"); err != nil {
			t.Fatal(err)
		}
		checkSize(160, 90, 0)
		if err := core.SetCrop("80x80+0+0"); err != nil {
			t.Fatal(err)
		}
		checkSize(80, 80, 0)
		if err := core.SetCrop(""); err != nil {
			t.Fatal(err)
		}
		checkSize(160, 90, 0)
	})
}
