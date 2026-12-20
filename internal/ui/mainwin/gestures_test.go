package mainwin

import (
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/config"
	appuib "github.com/nexmoe/BeePlayer/internal/ui"
)

func TestPinchFullscreen(t *testing.T) {
	t.Run("user pinches out to enter and pinches in to leave fullscreen", func(t *testing.T) {
		// Given a window with fullscreen pinch enabled.
		w, _, cfg, _ := newTestMainWindow(t)
		if err := cfg.Set(config.KeyPinchAction, config.PinchActionFullscreen); err != nil {
			t.Fatal(err)
		}
		at := time.Unix(0, 0)
		// When several small samples combine to pass the threshold.
		for i := range 4 {
			w.handlePinchAt(ui.Pinch{Scale: 1.04}, at.Add(time.Duration(i)*time.Millisecond))
			if i < 3 && w.isFullScreenSig.Peek() {
				t.Fatal("entered fullscreen below the threshold")
			}
		}
		if !w.isFullScreenSig.Peek() {
			t.Fatal("outward pinch did not enter fullscreen")
		}
		// Then a reversal within the gesture cannot exit, while a new inward gesture can.
		w.handlePinchAt(ui.Pinch{Scale: .7}, at.Add(20*time.Millisecond))
		if !w.isFullScreenSig.Peek() {
			t.Fatal("the same gesture left fullscreen")
		}
		w.handlePinchAt(ui.Pinch{Scale: .8}, at.Add(time.Second))
		if w.isFullScreenSig.Peek() {
			t.Fatal("a new inward pinch did not leave fullscreen")
		}
	})
}

func TestPinchBounds(t *testing.T) {
	t.Run("user scales around the window center with a locked video aspect", func(t *testing.T) {
		// Given a centered window with a 16:9 video, titlebar, and docked sidebar.
		start := mygo.Rectangle{X: 400, Y: 300, Width: 840, Height: 380}
		area := mygo.Rectangle{Width: 1700, Height: 1000}
		// When the user pinches to grow the video by 25%.
		got, _ := scaledVideoBounds(start, area, 0, 20, 200, 16.0/9, 1.25)
		// Then the fixed chrome stays fixed and the window grows around the same center.
		want := mygo.Rectangle{X: 320, Y: 255, Width: 1000, Height: 470}
		if got != want {
			t.Fatalf("bounds %+v, want %+v", got, want)
		}
	})
}

func TestVideoStagePinchIsolation(t *testing.T) {
	t.Run("user pinches over the sidebar and then over video", func(t *testing.T) {
		// Given a docked sidebar and the fullscreen pinch preference.
		w, _, cfg, sidebar := newTestMainWindow(t)
		if err := cfg.Set(config.KeyPinchAction, config.PinchActionFullscreen); err != nil {
			t.Fatal(err)
		}
		tt := ui.NewTester(w.View, 960, 540)
		defer tt.Close()
		sidebar.Show(appuib.SidebarPlaylist)
		tt.Frame()
		body, ok := tt.Find("Sidebar Body")
		if !ok {
			t.Fatal("sidebar is not present")
		}
		// When the user pinches over the sidebar.
		tt.Pinch(ui.Point{X: body.X + body.W/2, Y: body.Y + 120}, 1.4)
		// Then only a pinch over video can enter fullscreen.
		if w.isFullScreenSig.Peek() {
			t.Fatal("a sidebar pinch entered fullscreen")
		}
		tt.Pinch(ui.Point{X: 280, Y: 200}, 1.4)
		if !w.isFullScreenSig.Peek() {
			t.Fatal("a video pinch did not enter fullscreen")
		}
	})
}

func TestForceTouchAction(t *testing.T) {
	t.Run("user assigns deep-click actions to video playback", func(t *testing.T) {
		// Given a visible OSC and a windowed player.
		w, _, cfg, _ := newTestMainWindow(t)
		// When the user deep clicks with each saved preference.
		for _, value := range []string{"none", "hideOSC", "fullscreen"} {
			if err := cfg.Set(config.KeyForceTouchAction, value); err != nil {
				t.Fatal(err)
			}
			w.handleForceTouch(w.forceTouchAction())
			// Then only the corresponding window control changes.
			if w.controlsVisible.Peek() != (value == "none") || w.isFullScreenSig.Peek() != (value == "fullscreen") {
				t.Fatalf("deep click for %q left controls visible=%t fullscreen=%t", value, w.controlsVisible.Peek(), w.isFullScreenSig.Peek())
			}
		}
	})
}
