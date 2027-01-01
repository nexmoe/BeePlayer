//go:build darwin && !ios

package render

import (
	"testing"
	"time"
)

func TestUserVideoOutputPreservesManualOptions(t *testing.T) {
	t.Run("user can edit a renderer option before leaving a temporary output", func(t *testing.T) {
		// Given a playing track and a temporary native output setting.
		ctrl, engine := offscreenEngine(t)
		engine.SetViewportSize(64, 64, 1)
		if err := ctrl.LoadFile("av://lavfi:color=c=red:s=64x64:r=60,drawbox=y=32:w=64:h=32:color=blue:t=fill"); err != nil {
			t.Fatal(err)
		}
		waitForOffscreenPixels(t, engine, false)
		restore, err := switchVideoOutput(ctrl, []videoOutputOption{{"target-peak", "700"}})
		if err != nil {
			t.Fatal(err)
		}
		// When the user adjusts the peak manually during playback.
		if err := ctrl.SetString("options/target-peak", "850"); err != nil {
			t.Fatal(err)
		}
		restore()
		// Then the renderer must not restore over that edit.
		if got, err := ctrl.GetString("options/target-peak"); err != nil || got != "850" {
			t.Fatalf("peak=%q err=%v", got, err)
		}
	})
}

func TestUserHDRFollowsDisplay(t *testing.T) {
	t.Run("user moves paused HDR video to a different display and back to SDR", func(t *testing.T) {
		// Given the bundled mpv library rendering a track with a known peak.
		ctrl, engine := offscreenEngine(t)
		engine.SetViewportSize(64, 64, 1)
		if err := ctrl.LoadFile("av://lavfi:color=c=red:s=64x64:r=60,drawbox=y=32:w=64:h=32:color=blue:t=fill"); err != nil {
			t.Fatal(err)
		}
		waitForOffscreenPixels(t, engine, false)
		if err := ctrl.SetString("pause", "yes"); err != nil {
			t.Fatal(err)
		}
		engine.SetHDRPeak(650)
		engine.SetHDR(true)
		waitForOffscreenPixels(t, engine, true)
		assertPeak := func(want string) {
			t.Helper()
			until := time.Now().Add(2 * time.Second)
			for {
				got, err := ctrl.GetString("options/target-peak")
				if err != nil {
					t.Fatal(err)
				}
				if got == want {
					return
				}
				if time.Now().After(until) {
					t.Fatalf("target-peak=%q, want %q", got, want)
				}
				time.Sleep(5 * time.Millisecond)
			}
		}
		assertPeak("650")
		// When a new monitor changes the target without toggling HDR.
		engine.SetHDRPeak(790)
		engine.SetHDRPeak(810)
		assertPeak("810")
		// Then an unknown HDR peak preserves EDR highlights until switching
		// back to SDR returns control to mpv.
		engine.SetHDRPeak(0)
		assertPeak("1000")
		engine.SetHDRPeak(690)
		assertPeak("690")
		engine.SetHDR(false)
		waitForOffscreenPixels(t, engine, false)
		assertPeak("auto")
	})
}

func TestUserUnconfirmedFramesStayHidden(t *testing.T) {
	t.Run("user cannot see stale frames while a replacement video track is checked", func(t *testing.T) {
		// Given a displayed clip, including a pending redraw at the source boundary.
		ctrl, e := offscreenEngine(t)
		e.SetViewportSize(64, 64, 1)
		if err := ctrl.LoadFile("av://lavfi:color=c=red:s=64x64:r=60,drawbox=y=32:w=64:h=32:color=blue:t=fill"); err != nil {
			t.Fatal(err)
		}
		waitForOffscreenPixels(t, e, false)
		before := e.FrameSerial()
		e.ForceRedraw()
		// When the next track has no verified color path yet.
		e.SetVideoSuppressed(true)
		e.SetVideoSuppressed(true)
		if _, changed, ok := e.Frame(time.Now()); changed || ok {
			t.Fatal("a cached image escaped the P5 gate")
		}
		// Then the player can resume rendering after verification without
		// reopening the file or exposing the previously displayed frame.
		e.SetVideoSuppressed(false)
		if _, changed, ok := awaitEngineFrame(t, e); !changed || !ok || e.FrameSerial() < before {
			t.Fatal("display did not resume")
		}
	})
}
