//go:build darwin && !ios

package platform

import (
	"os"

	"github.com/ebitengine/purego/objc"
	"github.com/egoist/mygo"
)

// A headless MyGo backend returns a small window ID instead of an
// NSWindow pointer. The first page is never mapped by AppKit.
func appKitWindow(win *mygo.Window) objc.ID {
	handle := win.NativeHandle()
	if handle < uintptr(os.Getpagesize()) {
		return 0
	}
	return objc.ID(handle)
}

var selInLiveResize = objc.RegisterName("inLiveResize")

// WindowLiveResize reports whether the native window is in a live resize
// and whether the backend exposes that state.
func WindowLiveResize(win *mygo.Window) (active, known bool) {
	handle := appKitWindow(win)
	return handle != 0 && objc.Send[bool](handle, selInLiveResize), true
}

// OnAspectLockFullScreenEntry observes AppKit's "will enter" notification.
// MyGo's public callback runs after the animation, which is too late to clear
// the constraint when AppKit's own fullscreen button initiates the transition.
func OnAspectLockFullScreenEntry(win *mygo.Window, fn func()) func() {
	window := appKitWindow(win)
	if window == 0 {
		return func() {}
	}
	center := objc.ID(objc.GetClass("NSNotificationCenter")).Send(objc.RegisterName("defaultCenter"))
	name := objc.ID(objc.GetClass("NSString")).Send(objc.RegisterName("stringWithUTF8String:"), "NSWindowWillEnterFullScreenNotification")
	block := objc.NewBlock(func(_ objc.Block, _ objc.ID) { fn() })
	observer := center.Send(objc.RegisterName("addObserverForName:object:queue:usingBlock:"),
		name, window, objc.ID(0), block)
	block.Release()
	return func() { center.Send(objc.RegisterName("removeObserver:"), observer) }
}
