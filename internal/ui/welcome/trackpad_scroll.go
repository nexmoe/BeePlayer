package welcome

import (
	"time"

	"github.com/egoist/mygo/ui"
)

type scrollAxis uint8

const (
	scrollUndecided scrollAxis = iota
	scrollHorizontal
	scrollVertical
)

const (
	scrollDirectionSlop = 4
	wheelGestureGap     = 120 * time.Millisecond
)

type shelfScrollGesture struct {
	axis scrollAxis
	x, y float32
	last time.Time
}

// direction locks a touchpad swipe through its momentum. Wheels without
// phases use a short gap to distinguish successive swipes and wheel bursts.
func (g *shelfScrollGesture) direction(ev ui.ScrollEvent, now time.Time) scrollAxis {
	if ev.Mods&ui.Shift != 0 || ev.Phase == ui.ScrollCanceled {
		*g = shelfScrollGesture{}
		return scrollUndecided
	}
	newWheelBurst := ev.Phase == ui.ScrollNoPhase && !ev.Momentum && now.Sub(g.last) >= wheelGestureGap
	if ev.Phase == ui.ScrollBegan || newWheelBurst {
		*g = shelfScrollGesture{}
	}
	if ev.DX == 0 && ev.DY == 0 {
		g.last = now
		return g.axis
	}
	x, y := max(ev.DX, -ev.DX), max(ev.DY, -ev.DY)
	if !ev.Precise {
		// A tilt wheel can report the stray horizontal notch separately.
		// A fresh vertical input takes priority during the wheel burst.
		if g.axis == scrollVertical && y == 0 {
			return g.axis
		}
		if y != 0 {
			g.last = now
			g.axis = dominantScrollAxis(x, y)
			return g.axis
		}
	}
	g.last = now
	if g.axis == scrollUndecided {
		g.x += x
		g.y += y
		if max(g.x, g.y) >= scrollDirectionSlop || ev.Momentum {
			g.axis = dominantScrollAxis(g.x, g.y)
		}
	}
	return g.axis
}

func dominantScrollAxis(x, y float32) scrollAxis {
	if x > y*1.25 {
		return scrollHorizontal
	}
	return scrollVertical
}

func (w *WelcomeWindow) shelfScrollHandler(shelf, page *ui.ScrollState) func(ui.ScrollEvent) bool {
	ctx := ui.Current()
	return func(ev ui.ScrollEvent) bool {
		if ev.Mods&ui.Shift != 0 || shelf.MaxX() <= 0 || ev.DX == 0 && ev.DY == 0 {
			return false
		}
		// MyGo routes both components to the first container that can move.
		// Route mixed input to the chosen container before it gets that far.
		switch w.shelfGesture.direction(ev, ctx.Now()) {
		case scrollHorizontal:
			return moveShelfScroll(shelf, ev.DX, 0, ev.Precise) || ev.DY != 0
		case scrollVertical:
			moved := page != nil && moveShelfScroll(page, 0, ev.DY, ev.Precise)
			return moved || ev.DX != 0
		}
		return true
	}
}

func moveShelfScroll(scroll *ui.ScrollState, dx, dy float32, precise bool) bool {
	if dx == 0 && dy == 0 {
		return false
	}
	currentX, currentY := scroll.X(), scroll.Y()
	x, y := currentX, currentY
	if tx, ty, queued := scroll.Target(); queued && (!precise || !scroll.Scrolling()) {
		x, y = tx, ty
	}
	nextX := min(max(0, x+dx), scroll.MaxX())
	nextY := min(max(0, y+dy), scroll.MaxY())
	if nextX == x && nextY == y {
		return x != currentX || y != currentY
	}
	if precise {
		scroll.ScrollTo(nextX, nextY)
	} else {
		scroll.ScrollTo(nextX, nextY, ui.Animation{Duration: 150 * time.Millisecond, Ease: ui.CubicBezier(0, 0, 0.3, 1)})
	}
	return true
}
