package agentpane

import (
	"math"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/ui/sidebar/chrome"
	"github.com/nexmoe/BeePlayer/internal/ui/studio"
)

const FloatingWindowMinSize float32 = 320

// Preserve the desired frame when the keyboard temporarily reduces the viewport.
func fitAgentFrame(frame, area ui.Rect) ui.Rect {
	frame.W = min(max(FloatingWindowMinSize, frame.W), area.W)
	frame.H = min(max(FloatingWindowMinSize, frame.H), area.H)
	frame.X = max(area.X, min(frame.X, area.X+area.W-frame.W))
	frame.Y = max(area.Y, min(frame.Y, area.Y+area.H-frame.H))
	return frame
}

type agentWindowDrag struct {
	frame       *ui.Signal[ui.Rect]
	normalFrame ui.Reader[ui.Rect]
	area        ui.Reader[ui.Rect]
	dragging    *ui.Signal[bool]
	expanded    ui.Reader[bool]
	colors      func() studio.Colors
	onResize    func(before, after ui.Rect)
}

// Negative directions move the leading edge, positive directions move the
// trailing edge. A title-bar drag moves the whole window.
func (d agentWindowDrag) handler(horizontal, vertical float32) func(ui.PointerEvent) {
	var start ui.Point
	var from ui.Rect
	widthOnly := horizontal != 0 && vertical == 0
	return func(ev ui.PointerEvent) {
		switch ev.Kind {
		case ui.PointerPress:
			if ev.Button == 0 && (!d.expanded.Peek() || widthOnly) {
				start, from = ev.Window, d.normalFrame.Peek()
				d.dragging.Set(true)
			}
		case ui.PointerMove:
			if !d.dragging.Peek() || (d.expanded.Peek() && !widthOnly) {
				return
			}
			r, area := from, d.area.Peek()
			dx, dy := ev.Window.X-start.X, ev.Window.Y-start.Y
			if horizontal == 0 && vertical == 0 {
				r.X += dx
				r.Y += dy
			} else {
				if horizontal < 0 {
					r.W = min(from.X+from.W-area.X, max(FloatingWindowMinSize, from.W-dx))
					r.X = from.X + from.W - r.W
				} else if horizontal > 0 {
					r.W = min(area.X+area.W-from.X, max(FloatingWindowMinSize, from.W+dx))
				}
				if vertical < 0 {
					r.H = min(from.Y+from.H-area.Y, max(FloatingWindowMinSize, from.H-dy))
					r.Y = from.Y + from.H - r.H
				} else if vertical > 0 {
					r.H = min(area.Y+area.H-from.Y, max(FloatingWindowMinSize, from.H+dy))
				}
			}
			d.frame.Set(fitAgentFrame(r, area))
		case ui.PointerRelease, ui.PointerCancel:
			if ev.Kind == ui.PointerRelease && d.dragging.Peek() && (horizontal != 0 || vertical != 0) {
				if r := d.frame.Peek(); r != (ui.Rect{}) && (r.W != from.W || r.H != from.H) {
					d.onResize(from, r)
				}
			}
			d.dragging.Set(false)
		}
	}
}

func (d agentWindowDrag) renderHandles() {
	const edge, corner = 6, 18
	handle := func(x, y float32, attrs ...s.Attr) ui.Element {
		return ui.Box().Role(ui.RoleNone).Style(s.Position(s.Absolute), s.ZIndex(2), s.Of(attrs...)).OnPointer(d.handler(x, y))
	}
	sides := s.Of(s.Width(edge), s.Cursor(s.CursorResizeEW), s.Dynamic(func() s.Attr {
		if d.expanded.Get() {
			return s.Of(s.Top(0), s.Bottom(0))
		}
		return s.Of(s.Top(corner), s.Bottom(corner))
	}))
	handle(-1, 0, sides, s.Left(0))
	handle(1, 0, sides, s.Right(0))
	ui.Show(func() bool { return !d.expanded.Get() }, func() {
		ends := s.Of(s.Left(corner), s.Right(corner), s.Height(edge), s.Cursor(s.CursorResizeNS))
		square := s.Of(s.Width(corner), s.Height(corner))
		handle(0, -1, ends, s.Top(0))
		handle(0, 1, ends, s.Bottom(0))
		handle(-1, -1, square, s.Top(0), s.Left(0), s.Cursor(s.CursorResizeNWSE))
		handle(1, -1, square, s.Top(0), s.Right(0), s.Cursor(s.CursorResizeNESW))
		handle(-1, 1, square, s.Bottom(0), s.Left(0), s.Cursor(s.CursorResizeNESW))

		gripHovered := ui.NewSignal(false)
		handle(1, 1, square, s.Bottom(0), s.Right(0), s.Cursor(s.CursorResizeNWSE)).
			OnHover(func(in bool) { gripHovered.Set(in) }).
			Draw(func(p *ui.Painter, r ui.Rect) {
				dark := true
				if d.colors != nil {
					dark = d.colors().Dark
				}
				tk := chrome.WindowPalette(dark)
				alpha := float32(0.18)
				if gripHovered.Get() || d.dragging.Get() {
					alpha = 0.42
				}
				// Concentric arc hugging the 20px outer window corner cleanly outside the composer margin.
				const (
					arcRadius = 14.5
					steps     = 10
					startDeg  = 28.0
					endDeg    = 62.0
				)
				cx, cy := r.X-2, r.Y-2
				pts := make([][2]float32, steps+1)
				for i := 0; i <= steps; i++ {
					rad := (startDeg + (endDeg-startDeg)*float64(i)/steps) * math.Pi / 180
					pts[i] = [2]float32{
						cx + float32(math.Cos(rad)*arcRadius),
						cy + float32(math.Sin(rad)*arcRadius),
					}
				}
				p.StrokePolyline(pts, 1.5, tk.Tint(alpha))
			})
	})
}
