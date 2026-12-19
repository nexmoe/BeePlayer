package platform

import (
	"fmt"
	"os"
	"reflect"
	"testing"
	"time"

	"github.com/egoist/mygo"
)

func TestMain(m *testing.M) {
	if os.Getenv("BEEPLAYER_NATIVE_WINDOW_TEST") != "1" {
		os.Exit(m.Run())
	}
	result := make(chan int, 1)
	mygo.App.SetActivationPolicy(mygo.ActivationPolicyAccessory)
	mygo.App.WhenReady(func() {
		go func() {
			result <- m.Run()
			mygo.App.Quit()
		}()
	})
	if err := mygo.App.Run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	os.Exit(<-result)
}

func TestNativePIP(t *testing.T) {
	if os.Getenv("BEEPLAYER_NATIVE_WINDOW_TEST") != "1" {
		t.Skip("requires an interactive macOS desktop session")
	}
	t.Run("user opens pauses resizes and closes a floating player", func(t *testing.T) {
		// Given a native main window with the hide-and-pause PiP preference.
		main := mygo.NewWindow(mygo.WindowOptions{Title: "BeePlayer PiP test", Width: 400, Height: 250, Hidden: true})
		main.ShowInactive()
		defer main.Destroy()
		var states []PIPStatus
		paused := false
		minimized := make(chan struct{}, 1)
		pip := NewPIPController(PIPOptions{
			MainWindow: main, MainWindowBehavior: PIPHideMainWindow, PauseOnEnter: true, PauseOnClose: true, PauseOnMinimize: true,
			SetPaused: func(next bool) { paused = next },
			OnStatus:  func(status PIPStatus) { states = append(states, status) },
		})
		defer pip.Exit()
		// When the user enters PiP and requests a narrower preview.
		if err := pip.Enter(); err != nil {
			t.Fatal(err)
		}
		w := pip.Window()
		if w == nil || !w.IsAlwaysOnTop() || main.IsVisible() || !paused || pip.Status() != PIPInPIP {
			t.Fatalf("PiP did not enter with the chosen window and playback preferences")
		}
		pip.Resize(256, 0)
		pip.Snap()
		if got := w.Bounds(); got.Width != 256 || got.Height != 144 {
			t.Fatalf("resize yielded %+v", got)
		}
		pip.SetPaused(false)
		if paused {
			t.Fatal("PiP controls did not resume playback")
		}
		// When the user minimizes PiP, it stays active and pauses.
		off := w.OnMinimize(func() { minimized <- struct{}{} })
		w.Minimize()
		select {
		case <-minimized:
			if !paused || pip.Status() != PIPInPIP {
				t.Fatal("minimizing should pause and retain PiP")
			}
		case <-time.After(4 * time.Second):
			t.Fatal("native window did not finish minimizing")
		}
		off()
		w.Close()
		// Then closing via the desktop returns to the main window and pauses playback.
		if pip.Status() != PIPNotInPIP || pip.Window() != nil || !main.IsVisible() || !paused || !w.IsDestroyed() {
			t.Fatal("close did not return playback to the main window")
		}
		want := []PIPStatus{PIPIntermediate, PIPInPIP, PIPIntermediate, PIPNotInPIP}
		if !reflect.DeepEqual(states, want) {
			t.Fatalf("statuses %v, want %v", states, want)
		}
	})
}
