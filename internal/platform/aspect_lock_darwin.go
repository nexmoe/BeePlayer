//go:build darwin && !ios

package platform

import (
	"github.com/ebitengine/purego/objc"
	"github.com/egoist/mygo"
)

var selInLiveResize = objc.RegisterName("inLiveResize")

// WindowLiveResize reports whether the native window is in a live resize
// and whether the backend exposes that state.
func WindowLiveResize(win *mygo.Window) (active, known bool) {
	handle := objc.ID(win.NativeHandle())
	return handle != 0 && objc.Send[bool](handle, selInLiveResize), true
}

// OnAspectLockFullScreenEntry observes AppKit's "will enter" notification.
// MyGo's public callback runs after the animation, which is too late to clear
// the constraint when AppKit's own fullscreen button initiates the transition.
func OnAspectLockFullScreenEntry(win *mygo.Window, fn func()) func() {
	center := objc.ID(objc.GetClass("NSNotificationCenter")).Send(objc.RegisterName("defaultCenter"))
	name := objc.ID(objc.GetClass("NSString")).Send(objc.RegisterName("stringWithUTF8String:"), "NSWindowWillEnterFullScreenNotification")
	block := objc.NewBlock(func(_ objc.Block, _ objc.ID) { fn() })
	observer := center.Send(objc.RegisterName("addObserverForName:object:queue:usingBlock:"),
		name, objc.ID(win.NativeHandle()), objc.ID(0), block)
	block.Release()
	return func() { center.Send(objc.RegisterName("removeObserver:"), observer) }
}
