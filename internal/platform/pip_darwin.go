//go:build darwin && !ios

package platform

import (
	"github.com/ebitengine/purego/objc"
	"github.com/egoist/mygo"
)

const nativePIPAutoSnap = true

func pipMouseDown() bool {
	return objc.Send[uint](objc.ID(objc.GetClass("NSEvent")), objc.RegisterName("pressedMouseButtons"))&1 != 0
}

func animatePIPBounds(win *mygo.Window, target mygo.Rectangle) bool {
	workspace := objc.ID(objc.GetClass("NSWorkspace")).Send(objc.RegisterName("sharedWorkspace"))
	if objc.Send[bool](workspace, objc.RegisterName("accessibilityDisplayShouldReduceMotion")) ||
		!win.IsVisible() || win.IsMinimized() {
		return false
	}
	window := objc.ID(win.NativeHandle())
	if window == 0 {
		return false
	}
	current := win.Bounds()
	frame := objc.Send[cocoaRect](window, objc.RegisterName("frame"))
	// Apply the delta in AppKit's bottom-left coordinates, including height
	// changes, so the transform also works on displays above the primary one.
	frame.X += float64(target.X - current.X)
	frame.Y += float64(current.Y + current.Height - target.Y - target.Height)
	frame.W, frame.H = float64(target.Width), float64(target.Height)
	window.Send(objc.RegisterName("setFrame:display:animate:"), frame, true, true)
	return true
}
