//go:build darwin && !ios

package platform

import (
	"sync"
	"time"

	"github.com/ebitengine/purego"
	"github.com/ebitengine/purego/objc"
	"github.com/egoist/mygo"
)

// Match MyGo's typed objc_msgSend binding: the four CGFloat fields of NSRect
// form a homogeneous floating-point aggregate on ARM64, followed by a BOOL
// in an integer register. A selector plus a list of integer words loses that ABI.
var sendWindowFrame = sync.OnceValue(func() func(objc.ID, objc.SEL, appKitWindowFrame, bool) {
	var send func(objc.ID, objc.SEL, appKitWindowFrame, bool)
	purego.RegisterLibFunc(&send, purego.RTLD_DEFAULT, "objc_msgSend")
	return send
})

// AnimateWindowBounds animates a MyGo outer frame on AppKit's main thread.
func AnimateWindowBounds(win *mygo.Window, targetX, targetY, targetW, targetH int, duration time.Duration) {
	if win == nil {
		return
	}
	bounds := mygo.Rectangle{X: targetX, Y: targetY, Width: targetW, Height: targetH}
	mygo.RunOnMain(func() {
		window := objc.ID(win.NativeHandle())
		if window == 0 {
			win.SetBounds(bounds)
			return
		}

		screens := objc.ID(objc.GetClass("NSScreen")).Send(objc.RegisterName("screens"))
		primary := screens.Send(objc.RegisterName("firstObject"))
		if primary == 0 {
			win.SetBounds(bounds)
			return
		}
		primaryFrame := objc.Send[appKitWindowFrame](primary, objc.RegisterName("frame"))
		// SetBounds takes an outer frame including the titlebar. MyGo applies
		// frameRectForContentRect: only to its separate SetContentBounds API.
		target := toAppKitWindowFrame(bounds, primaryFrame.Height)

		contextClass := objc.ID(objc.GetClass("NSAnimationContext"))
		contextClass.Send(objc.RegisterName("beginGrouping"))
		defer contextClass.Send(objc.RegisterName("endGrouping"))
		context := contextClass.Send(objc.RegisterName("currentContext"))
		context.Send(objc.RegisterName("setDuration:"), duration.Seconds())
		easeInOut := objc.ID(objc.GetClass("NSString")).Send(objc.RegisterName("stringWithUTF8String:"), "easeInEaseOut")
		timing := objc.ID(objc.GetClass("CAMediaTimingFunction")).Send(objc.RegisterName("functionWithName:"), easeInOut)
		context.Send(objc.RegisterName("setTimingFunction:"), timing)
		animator := window.Send(objc.RegisterName("animator"))
		sendWindowFrame()(animator, objc.RegisterName("setFrame:display:"), target, true)
	})
}

func disablePreviewAnimation(win *mygo.Window) {
	if window := objc.ID(win.NativeHandle()); window != 0 {
		window.Send(objc.RegisterName("setAnimationBehavior:"), 2) // NSWindowAnimationBehaviorNone
	}
}
