//go:build !darwin || ios

package platform

import (
	"time"

	"github.com/egoist/mygo"
)

// AnimateWindowBounds applies the requested frame through the window manager.
func AnimateWindowBounds(win *mygo.Window, targetX, targetY, targetW, targetH int, _ time.Duration) {
	if win == nil {
		return
	}
	win.SetBounds(mygo.Rectangle{X: targetX, Y: targetY, Width: targetW, Height: targetH})
}

func disablePreviewAnimation(*mygo.Window) {}

const BigScreenInPlace = false

func BindBigScreenWindow(*mygo.Window, func() bool) {}
