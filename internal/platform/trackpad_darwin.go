//go:build darwin && !ios

package platform

import (
	"github.com/ebitengine/purego/objc"
	"github.com/egoist/mygo"
)

// WatchTrackpad supplements MyGo's incremental pinch events with AppKit's
// gesture boundaries and Force Touch stages. Call it on the UI thread.
func WatchTrackpad(win *mygo.Window, pinchPhase func(active bool, x, y float32), pressure func(stage int, x, y float32)) func() {
	const magnify, pressureEvent = 30, 34
	const began, ended, canceled = 1 << 0, 1 << 3, 1 << 4
	window := appKitWindow(win)
	if window == 0 {
		return func() {}
	}
	events := objc.ID(objc.GetClass("NSEvent"))
	block := objc.NewBlock(func(_ objc.Block, event objc.ID) objc.ID {
		if event.Send(objc.RegisterName("window")) != window {
			return event
		}
		switch objc.Send[uint](event, objc.RegisterName("type")) {
		case magnify:
			switch phase := objc.Send[uint](event, objc.RegisterName("phase")); {
			case phase&began != 0:
				x, y := trackpadLocation(window, event)
				pinchPhase(true, x, y)
			case phase&(ended|canceled) != 0:
				pinchPhase(false, 0, 0)
			}
		case pressureEvent:
			stage := objc.Send[int](event, objc.RegisterName("stage"))
			if stage >= 2 {
				x, y := trackpadLocation(window, event)
				pressure(stage, x, y)
			}
		}
		return event
	})
	monitor := events.Send(objc.RegisterName("addLocalMonitorForEventsMatchingMask:handler:"), uint64(1<<magnify|1<<pressureEvent), block)
	block.Release()
	return func() {
		if monitor != 0 {
			events.Send(objc.RegisterName("removeMonitor:"), monitor)
		}
	}
}

func trackpadLocation(window, event objc.ID) (float32, float32) {
	type point struct{ X, Y float64 }
	view := window.Send(objc.RegisterName("contentView"))
	p := objc.Send[point](view, objc.RegisterName("convertPoint:fromView:"),
		objc.Send[point](event, objc.RegisterName("locationInWindow")), objc.ID(0))
	if !objc.Send[bool](view, objc.RegisterName("isFlipped")) {
		p.Y = objc.Send[cocoaRect](view, objc.RegisterName("bounds")).H - p.Y
	}
	return float32(p.X), float32(p.Y)
}
