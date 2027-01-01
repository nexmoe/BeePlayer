//go:build darwin && !ios

// Surface: macOS library, View menu and desktop window management.
package app

import (
	"testing"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/apptest"
)

func TestBigScreenCurrentSpace(t *testing.T) {
	a := newBigScreenDesktop(t)
	if a == nil {
		return
	}
	w := a.WelcomeWindow
	t.Run("user enters Big Screen twice without moving the library into a macOS fullscreen Space", func(t *testing.T) {
		// Given a windowed library positioned away from the screen edges.
		mygo.RunOnMain(func() {
			win := w.Show()
			win.SetFullScreen(false)
			win.SetBounds(mygo.Rectangle{X: 74, Y: 52, Width: 860, Height: 580})
			before := win.Bounds()
			screen := mygo.Screen.DisplayMatching(before).Bounds
			for range 2 {
				// When entering Big Screen and reopening the library from the menu.
				w.OnToggleBigScreen()
				w.Show()
				// Then the same window fills its current display without asking macOS for another Space.
				if w.Window() != win || len(apptest.Windows()) != 1 || win.IsFullScreen() || win.Bounds() != screen {
					t.Errorf("expected one window on the current desktop at %+v, got %+v, native fullscreen=%t", screen, win.Bounds(), win.IsFullScreen())
				}
				w.OnToggleBigScreen()
				if win.IsFullScreen() || win.Bounds() != before {
					t.Errorf("expected the original library frame %+v, got %+v", before, win.Bounds())
				}
			}
		})
	})
	t.Run("user closes and reopens the library while in Big Screen", func(t *testing.T) {
		// Given a closed library and a request to start in Big Screen.
		mygo.RunOnMain(func() {
			w.Close()
			a.SetBigScreenMode(true)
			// When opening a fresh window and then reopening it again.
			for range 2 {
				win := w.Show()
				// Then neither opening should create a fullscreen Space.
				if win.IsFullScreen() || win.Bounds() != mygo.Screen.DisplayMatching(win.Bounds()).Bounds {
					t.Errorf("library opened at %+v, native fullscreen=%t", win.Bounds(), win.IsFullScreen())
				}
				w.Close()
			}
			a.SetBigScreenMode(false)
		})
	})
}
