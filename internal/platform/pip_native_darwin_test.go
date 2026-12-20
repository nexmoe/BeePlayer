package platform

import (
	"fmt"
	"os"
	"reflect"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ebitengine/purego/objc"
	"github.com/egoist/mygo"
)

func TestMain(m *testing.M) {
	if os.Getenv("BEEPLAYER_NATIVE_WINDOW_TEST") != "1" {
		os.Exit(m.Run())
	}
	result := make(chan int, 1)
	mygo.App.OnWindowAllClosed(func() {})
	var tookFocus atomic.Bool
	mygo.App.OnDidBecomeActive(func() { tookFocus.Store(true) })
	mygo.App.OnWindowCreated(func(w *mygo.Window) {
		window := objc.ID(w.NativeHandle())
		// AppKit lets borderless windows remain partially offscreen when
		// ordered in. Reveal the strip only once its position is confirmed.
		const titled = 1
		style := objc.Send[uint](window, objc.RegisterName("styleMask"))
		window.Send(objc.RegisterName("setStyleMask:"), style&^titled)
		window.Send(objc.RegisterName("setIgnoresMouseEvents:"), true)
		window.Send(objc.RegisterName("setAnimationBehavior:"), 2) // NSWindowAnimationBehaviorNone
		hide := func() { w.SetOpacity(0) }
		reveal := func() {
			if w.IsVisible() && !w.IsMinimized() && isParkedAtEdge(rightmostDisplay(), w.Bounds()) {
				w.SetOpacity(1)
			} else {
				hide()
			}
		}
		hide()
		w.OnShow(reveal)
		w.OnRestore(reveal)
		w.OnMove(reveal)
		w.OnResize(reveal)
		w.OnHide(hide)
		w.OnMinimize(hide)
		w.OnFocus(func() { tookFocus.Store(true) })
	})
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
	code := <-result
	if tookFocus.Load() {
		fmt.Fprintln(os.Stderr, "native window tests took focus from the desktop")
		code = 1
	}
	os.Exit(code)
}

const nativeTestWindowEdge = 44

func rightmostTestDisplay(t *testing.T) mygo.Display {
	t.Helper()
	var rightmost mygo.Display
	mygo.RunOnMain(func() { rightmost = rightmostDisplay() })
	if !usable(rightmost.Bounds) {
		t.Fatal("native window tests require a connected display")
	}
	return rightmost
}

func rightmostDisplay() mygo.Display {
	var rightmost mygo.Display
	for _, d := range mygo.Screen.Displays() {
		if !usable(rightmost.Bounds) || d.Bounds.X+d.Bounds.Width > rightmost.Bounds.X+rightmost.Bounds.Width {
			rightmost = d
		}
	}
	return rightmost
}

func newParkedTestWindow(t *testing.T, screen mygo.Display, width, height int) *mygo.Window {
	t.Helper()
	w := mygo.NewWindow(mygo.WindowOptions{
		Width: width, Height: height, Hidden: true, Frameless: true,
		DisableFocus: true, DisableShadow: true, DisableMove: true,
		Position: &mygo.Point{X: screen.Bounds.X + screen.Bounds.Width - nativeTestWindowEdge, Y: workArea(screen).Y + 24},
	})
	t.Cleanup(w.Destroy)
	assertTestWindowEdge(t, screen, w)
	return w
}

func newParkedTestPIP(screen mygo.Display, options PIPOptions, width int) *pipController {
	options.Window.Width = width
	options.Window.DisableFocus = true
	options.Window.DisableShadow = true
	options.Window.DisableMove = true
	pip := NewPIPController(options).(*pipController)
	// Dock to a region whose right side is beyond the physical display. Keep
	// the real window sizes and snapping logic, with only a narrow strip visible.
	pip.layoutArea = workArea(screen)
	right := screen.Bounds.X + screen.Bounds.Width + width - nativeTestWindowEdge + pip.options.Margin
	pip.layoutArea.Width = right - pip.layoutArea.X
	return pip
}

func isParkedAtEdge(screen mygo.Display, frame mygo.Rectangle) bool {
	visible := screen.Bounds.X + screen.Bounds.Width - frame.X
	return usable(screen.Bounds) && visible >= 16 && visible <= nativeTestWindowEdge &&
		frame.Width > visible && frame.Y < screen.Bounds.Y+screen.Bounds.Height && frame.Y+frame.Height > screen.Bounds.Y
}

func assertTestWindowEdge(t *testing.T, screen mygo.Display, w *mygo.Window) {
	t.Helper()
	if w == nil {
		t.Fatal("native test window was not created")
	}
	mygo.RunOnMain(func() {
		r := w.Bounds()
		window := objc.ID(w.NativeHandle())
		alpha := w.Opacity()
		clickThrough := objc.Send[bool](window, objc.RegisterName("ignoresMouseEvents"))
		if !isParkedAtEdge(screen, r) || w.IsFocused() || !clickThrough || (w.IsVisible() && alpha != 1) {
			t.Errorf("expected a click-through test window showing only a 16–%d point edge strip, got bounds %+v on screen %+v, focused=%t, clickThrough=%t, opacity=%g",
				nativeTestWindowEdge, r, screen.Bounds, w.IsFocused(), clickThrough, alpha)
		}
	})
}

func TestNativePIP(t *testing.T) {
	if os.Getenv("BEEPLAYER_NATIVE_WINDOW_TEST") != "1" {
		t.Skip("requires an interactive macOS desktop session")
	}
	t.Run("user opens pauses resizes and closes a floating player", func(t *testing.T) {
		// Given a native main window with the hide-and-pause PiP preference.
		screen := rightmostTestDisplay(t)
		main := newParkedTestWindow(t, screen, 400, 250)
		main.ShowInactive()
		assertTestWindowEdge(t, screen, main)
		var states []PIPStatus
		paused := false
		minimized := make(chan struct{}, 1)
		pip := newParkedTestPIP(screen, PIPOptions{
			MainWindow: main, MainWindowBehavior: PIPHideMainWindow, PauseOnEnter: true, PauseOnClose: true, PauseOnMinimize: true,
			SetPaused: func(next bool) { paused = next },
			OnStatus:  func(status PIPStatus) { states = append(states, status) },
		}, 280)
		defer pip.Exit()
		// When the user enters PiP and requests a narrower preview.
		if err := pip.Enter(); err != nil {
			t.Fatal(err)
		}
		w := pip.Window()
		if w == nil || !w.IsAlwaysOnTop() || main.IsVisible() || !paused || pip.Status() != PIPInPIP {
			t.Fatalf("PiP did not enter with the chosen window and playback preferences")
		}
		assertTestWindowEdge(t, screen, w)
		pip.Resize(256, 0)
		pip.Snap()
		if got := w.Bounds(); got.Width != 256 || got.Height != 144 {
			t.Fatalf("resize yielded %+v", got)
		}
		// When the video's effective aspect changes, the preview refits and
		// keeps the same corner even as its height changes.
		pip.SetAspect(4.0 / 3)
		var r, area mygo.Rectangle
		mygo.RunOnMain(func() {
			r = w.Bounds()
			area = pip.layoutArea
		})
		if r.Width != 256 || r.Height != 192 || r != SnapPIP(r, area, 12) {
			t.Fatalf("effective aspect update left the preview at %+v in %+v", r, area)
		}

		assertTestWindowEdge(t, screen, w)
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
		assertTestWindowEdge(t, screen, main)
		want := []PIPStatus{PIPIntermediate, PIPInPIP, PIPIntermediate, PIPNotInPIP}
		if !reflect.DeepEqual(states, want) {
			t.Fatalf("statuses %v, want %v", states, want)
		}
	})
}

func TestNativePIPMainWindowBehavior(t *testing.T) {
	if os.Getenv("BEEPLAYER_NATIVE_WINDOW_TEST") != "1" {
		t.Skip("requires an interactive macOS desktop session")
	}
	for _, scenario := range []struct {
		name     string
		behavior PIPMainWindowBehavior
	}{
		{"user leaves the main window open", PIPKeepMainWindow},
		{"user temporarily hides the main window", PIPHideMainWindow},
		{"user temporarily minimizes the main window", PIPMinimizeMainWindow},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			// Given a visible window at a known location.
			screen := rightmostTestDisplay(t)
			main := newParkedTestWindow(t, screen, 480, 320)
			main.ShowInactive()
			assertTestWindowEdge(t, screen, main)
			before := main.Bounds()
			minimized := make(chan struct{}, 1)
			off := main.OnMinimize(func() { minimized <- struct{}{} })
			defer off()
			pip := newParkedTestPIP(screen, PIPOptions{MainWindow: main, MainWindowBehavior: scenario.behavior}, 320)
			defer pip.Exit()
			// When PiP opens and the main window applies the preference.
			if err := pip.Enter(); err != nil {
				t.Fatal(err)
			}
			assertTestWindowEdge(t, screen, pip.Window())
			if scenario.behavior == PIPMinimizeMainWindow {
				select {
				case <-minimized:
				case <-time.After(4 * time.Second):
					t.Fatal("main window did not minimize")
				}
			} else if main.IsVisible() != (scenario.behavior == PIPKeepMainWindow) {
				t.Fatal("unexpected main window visibility in PiP")
			}
			if scenario.behavior != PIPKeepMainWindow {
				moved := before
				moved.Y += 40
				main.SetBounds(moved)
			}
			// Then closing PiP returns the visible main window to the original frame.
			pip.Exit()
			if got := main.Bounds(); got != before || main.IsMinimized() || !main.IsVisible() {
				t.Fatalf("main window returned at %+v, want %+v (visible=%t minimized=%t)", got, before, main.IsVisible(), main.IsMinimized())
			}
			assertTestWindowEdge(t, screen, main)
		})
	}
}
