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
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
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
		// Let AppKit order these non-activating panels partly offscreen.
		// Moving a panel away from its initial position must keep it visible.
		const titled = 1
		style := objc.Send[uint](window, objc.RegisterName("styleMask"))
		window.Send(objc.RegisterName("setStyleMask:"), style&^titled)
		window.Send(objc.RegisterName("setAnimationBehavior:"), 2) // NSWindowAnimationBehaviorNone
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

type testScreen struct {
	mygo.Display
	left bool
}

func previewTestDisplay(t *testing.T) testScreen {
	t.Helper()
	var screen testScreen
	mygo.RunOnMain(func() { screen.Display, screen.left = PreviewScreen(mygo.Screen.Displays()) })
	if !usable(screen.Bounds) {
		t.Fatal("native window tests require a connected display")
	}
	return screen
}

func nativeTestWindowContent() {
	ui.Box().DragWindow().Style(s.Width(s.Fill), s.Height(s.Fill))
}

func TestPreviewWindowDragHandle(t *testing.T) {
	t.Run("user drags a parked window back from its narrow edge", func(t *testing.T) {
		// Given the resized PiP still exposes 16 points at the screen edge.
		tt := ui.NewTester(nativeTestWindowContent, 256, 144)
		defer tt.Close()
		// When the mouse drags the strip toward the desktop.
		tt.Drag(ui.Point{X: 12, Y: 72}, ui.Point{X: -60, Y: 72})
		// Then MyGo hands the drag to the window manager.
		if tt.WindowDrags() != 1 {
			t.Fatalf("edge did not start one window drag, got %d", tt.WindowDrags())
		}
	})
}

func nativeTestWindowOptions(width int) mygo.WindowOptions {
	return mygo.WindowOptions{
		Width: width, Hidden: true, Frameless: true,
		DisableFocus: true, DisableShadow: true,
		Content: ui.View(nativeTestWindowContent),
	}
}

func newParkedTestWindow(t *testing.T, screen testScreen, width, height int) *mygo.Window {
	t.Helper()
	opts := nativeTestWindowOptions(width)
	pos := PreviewWindowPosition(screen.Display, screen.left, width, height)
	opts.Position, opts.Height = &pos, height
	w := mygo.NewWindow(opts)
	t.Cleanup(w.Destroy)
	assertTestWindowEdge(t, screen, w)
	return w
}

func enterParkedTestPIP(t *testing.T, screen testScreen, options PIPOptions, width int) *pipController {
	t.Helper()
	options.Window = nativeTestWindowOptions(width)
	pip := NewPIPController(options).(*pipController)
	// PiP starts in the bottom-right corner of its layout area. Offset that
	// corner without changing the real window sizes or snapping logic.
	pip.layoutArea = workArea(screen.Display)
	x := PreviewWindowPosition(screen.Display, screen.left, width, 0).X
	pip.layoutArea.X = x + width + pip.options.Margin - pip.layoutArea.Width
	if err := pip.Enter(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pip.Exit)
	w := pip.Window()
	assertTestWindowEdge(t, screen, w)
	// Once dragged inward, snap to the physical work area on release.
	// Otherwise the virtual right edge would immediately pull PiP back out.
	w.OnMove(func() {
		if !pip.applyingBounds && visibleTestEdge(screen, w.Bounds()) > PreviewWindowEdge {
			pip.layoutArea = mygo.Rectangle{}
		}
	})
	return pip
}

func visibleTestEdge(screen testScreen, frame mygo.Rectangle) int {
	if screen.left {
		return frame.X + frame.Width - screen.Bounds.X
	}
	return screen.Bounds.X + screen.Bounds.Width - frame.X
}

func isParkedAtEdge(screen testScreen, frame mygo.Rectangle) bool {
	visible := visibleTestEdge(screen, frame)
	return usable(screen.Bounds) && visible >= 16 && visible <= PreviewWindowEdge &&
		frame.Width > visible && frame.Y < screen.Bounds.Y+screen.Bounds.Height && frame.Y+frame.Height > screen.Bounds.Y
}

func assertTestWindowEdge(t *testing.T, screen testScreen, w *mygo.Window) {
	t.Helper()
	if w == nil {
		t.Fatal("native test window was not created")
	}
	mygo.RunOnMain(func() {
		r := w.Bounds()
		window := objc.ID(w.NativeHandle())
		alpha := w.Opacity()
		clickThrough := objc.Send[bool](window, objc.RegisterName("ignoresMouseEvents"))
		if !isParkedAtEdge(screen, r) || w.IsFocused() || clickThrough || !w.IsMovable() || (w.IsVisible() && alpha != 1) {
			t.Errorf("expected a draggable test window showing only a 16–%d point edge strip, got bounds %+v on screen %+v, focused=%t, clickThrough=%t, movable=%t, opacity=%g",
				PreviewWindowEdge, r, screen.Bounds, w.IsFocused(), clickThrough, w.IsMovable(), alpha)
		}
	})
}

func TestNativePIP(t *testing.T) {
	if os.Getenv("BEEPLAYER_NATIVE_WINDOW_TEST") != "1" {
		t.Skip("requires an interactive macOS desktop session")
	}
	t.Run("user opens pauses resizes and closes a floating player", func(t *testing.T) {
		// Given a native main window with the hide-and-pause PiP preference.
		screen := previewTestDisplay(t)
		main := newParkedTestWindow(t, screen, 400, 250)
		main.ShowInactive()
		assertTestWindowEdge(t, screen, main)
		var states []PIPStatus
		paused := false
		minimized := make(chan struct{}, 1)
		// When the user enters PiP and requests a narrower preview.
		pip := enterParkedTestPIP(t, screen, PIPOptions{
			MainWindow: main, MainWindowBehavior: PIPHideMainWindow, PauseOnEnter: true, PauseOnClose: true, PauseOnMinimize: true,
			SetPaused: func(next bool) { paused = next },
			OnStatus:  func(status PIPStatus) { states = append(states, status) },
		}, 268) // After shrinking to 256, 16 of the initial 28 points remain.
		w := pip.Window()
		if !w.IsAlwaysOnTop() || main.IsVisible() || !paused || pip.Status() != PIPInPIP {
			t.Fatalf("PiP did not enter with the chosen window and playback preferences")
		}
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
			screen := previewTestDisplay(t)
			main := newParkedTestWindow(t, screen, 480, 320)
			main.ShowInactive()
			assertTestWindowEdge(t, screen, main)
			before := main.Bounds()
			minimized := make(chan struct{}, 1)
			off := main.OnMinimize(func() { minimized <- struct{}{} })
			defer off()
			// When PiP opens and the main window applies the preference.
			pip := enterParkedTestPIP(t, screen, PIPOptions{MainWindow: main, MainWindowBehavior: scenario.behavior}, 320)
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
