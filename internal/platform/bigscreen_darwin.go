//go:build darwin && !ios

package platform

import (
	"github.com/ebitengine/purego/objc"
	"github.com/egoist/mygo"
)

const BigScreenInPlace = true

// BindBigScreenWindow keeps the library on the current Space. AppKit's native
// fullscreen transition can activate Finder and slide back to its desktop.
func BindBigScreenWindow(win *mygo.Window, preview func() bool) {
	var restore func()
	leave := func() {
		if restore != nil {
			restore()
			restore = nil
		}
	}
	update := func() {
		if !IsBigScreen() {
			leave()
		} else if !preview() && restore == nil && !win.IsFullScreen() {
			restore = fillCurrentDisplay(win)
		}
	}
	// MyGo can restore a pending native fullscreen request from StateKey.
	// Cancel it only on creation, never for an already fullscreen library.
	if IsBigScreen() && !preview() {
		win.SetFullScreen(false)
		update()
	}
	off := WatchBigScreen(update)
	win.OnClose(func(*mygo.CloseEvent) { leave() }) // before MyGo saves the frame
	win.OnClosed(func() {
		off()
		leave()
	})
}

func fillCurrentDisplay(win *mygo.Window) func() {
	frame := win.Bounds()
	screen := mygo.Screen.DisplayMatching(frame)
	if !usable(screen.Bounds) {
		return nil
	}
	restoreChrome := hideBigScreenChrome(win)
	fit := func() {
		next := mygo.Screen.DisplayMatching(win.Bounds())
		if usable(next.Bounds) && win.Bounds() != next.Bounds {
			win.SetBounds(next.Bounds)
		}
	}
	fit()
	off := mygo.Screen.OnDisplaysChanged(fit)
	return func() {
		off()
		restoreChrome()
		if !win.IsDestroyed() {
			if current := mygo.Screen.DisplayMatching(frame); current.Bounds != screen.Bounds {
				frame = clampBounds(frame, workArea(current))
			}
			win.SetBounds(frame)
		}
	}
}

func hideBigScreenChrome(win *mygo.Window) func() {
	window := appKitWindow(win)
	if window == 0 {
		return func() {}
	}
	const (
		autoHideDock    = 1 << 0
		autoHideMenuBar = 1 << 2
	)
	app := objc.ID(objc.GetClass("NSApplication")).Send(objc.RegisterName("sharedApplication"))
	options := objc.Send[uint](app, objc.RegisterName("presentationOptions"))
	style := objc.Send[uint](window, objc.RegisterName("styleMask"))
	movable := win.IsMovable()
	focus := func() { app.Send(objc.RegisterName("setPresentationOptions:"), options|autoHideDock|autoHideMenuBar) }
	blur := func() { app.Send(objc.RegisterName("setPresentationOptions:"), options) }
	offFocus, offBlur := win.OnFocus(focus), win.OnBlur(blur)
	if win.IsFocused() {
		focus()
	}
	win.SetMovable(false)
	window.Send(objc.RegisterName("setStyleMask:"), 0) // NSWindowStyleMaskBorderless
	return func() {
		offFocus()
		offBlur()
		blur()
		if !win.IsDestroyed() {
			window.Send(objc.RegisterName("setStyleMask:"), style)
			win.SetMovable(movable)
		}
	}
}
