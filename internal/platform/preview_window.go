package platform

import "github.com/egoist/mygo"

// PreviewWindowEdge is the draggable part of a background window in display points.
const PreviewWindowEdge = 28

// PreviewScreen chooses the outside edge of the desktop. Prefer the right
// side unless the Dock occupies it. A neighboring display must not receive
// the rest of the window.
func PreviewScreen(displays []mygo.Display) (screen mygo.Display, left bool) {
	var first, last mygo.Display
	for _, d := range displays {
		if !usable(d.Bounds) {
			continue
		}
		if !usable(first.Bounds) || d.Bounds.X < first.Bounds.X {
			first = d
		}
		if !usable(last.Bounds) || d.Bounds.X+d.Bounds.Width > last.Bounds.X+last.Bounds.Width {
			last = d
		}
	}
	area := workArea(last)
	if area.X+area.Width < last.Bounds.X+last.Bounds.Width && workArea(first).X == first.Bounds.X {
		return first, true
	}
	return last, false
}

// PreviewWindowPosition works in desktop coordinates, including negative origins.
func PreviewWindowPosition(d mygo.Display, left bool, width, height int) mygo.Point {
	area := workArea(d)
	x := d.Bounds.X + d.Bounds.Width - PreviewWindowEdge
	if left {
		x = d.Bounds.X + PreviewWindowEdge - width
	}
	return mygo.Point{X: x, Y: area.Y + max(0, (area.Height-height)/2)}
}

// ParkPreviewOnShow positions a titled window once, after AppKit has constrained
// its first frame to the display. Keep that intermediate frame invisible.
func ParkPreviewOnShow(win *mygo.Window, p mygo.Point) {
	disablePreviewAnimation(win)
	win.SetOpacity(0)
	var off func()
	off = win.OnShow(func() {
		off()
		win.SetPosition(p.X, p.Y)
		win.SetOpacity(1)
	})
}
