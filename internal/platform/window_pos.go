// Package platform connects BeePlayer's playback and window state to desktop capabilities.
package platform

import (
	"math"
	"strconv"
	"strings"
	"sync"

	"github.com/egoist/mygo"
	"github.com/nexmoe/BeePlayer/internal/model"
)

// WindowPositioner resolves geometry in the same DIPs used by MyGo's windows
// and displays. Wayland retains the window size without setting absolute coordinates.
type WindowPositioner struct {
	Wayland    bool
	mu         sync.Mutex
	bounds     mygo.Rectangle
	area       mygo.Rectangle
	displayID  int64
	remembered bool
}

func NewWindowPositioner() *WindowPositioner { return &WindowPositioner{Wayland: IsWayland()} }

// Resolve computes geometry relative to the display's usable area. As in IINA,
// width takes precedence over height when both are supplied.
func (p *WindowPositioner) Resolve(g model.GeometryDef, d mygo.Display, current mygo.Rectangle) mygo.Rectangle {
	area := workArea(d)
	if !usable(area) {
		return p.placement(current)
	}
	aspect := float64(current.Width) / float64(current.Height)
	if !positive(aspect) {
		aspect = 16.0 / 9
	}
	r := current
	sized := false
	if g.HasSize {
		w, okw := geometryValue(g.W, area.Width)
		h, okh := geometryValue(g.H, area.Height)
		if okw && w > 0 {
			r.Width, r.Height = fitSize(w, w/aspect, area)
			sized = true
		} else if okh && h > 0 {
			r.Width, r.Height = fitSize(h*aspect, h, area)
			sized = true
		}
	}
	r = clampBounds(r, area)
	if g.HasPos {
		if x, ok := geometryOffset(g.X, g.XSign, area.Width, r.Width); ok {
			r.X = area.X + x
		}
		if y, ok := geometryOffset(g.Y, g.YSign, area.Height, r.Height); ok {
			r.Y = area.Y + y
		}
	} else if sized {
		r.X, r.Y = area.X+(area.Width-r.Width)/2, area.Y+(area.Height-r.Height)/2
	}
	return p.placement(clampBounds(r, area))
}

// Apply uses the active MyGo display layout and applies the resolved geometry.
func (p *WindowPositioner) Apply(w *mygo.Window, g model.GeometryDef) mygo.Rectangle {
	current := w.Bounds()
	d := mygo.Screen.DisplayMatching(current)
	bounds := p.Resolve(g, d, current)
	p.ApplyBounds(w, bounds)
	return bounds
}

// ApplyBounds applies a resolved or restored rectangle to a MyGo window.
func (p *WindowPositioner) ApplyBounds(w *mygo.Window, r mygo.Rectangle) {
	if p.Wayland {
		w.SetSize(r.Width, r.Height)
	} else {
		w.SetBounds(r)
	}
}

// Remember records the most recent normal window size and its display.
func (p *WindowPositioner) Remember(d mygo.Display, bounds mygo.Rectangle) {
	if !usable(bounds) {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.bounds, p.area, p.displayID = p.placement(bounds), workArea(d), d.ID
	p.remembered = true
}

// Restore keeps remembered geometry visible after a work-area or display change.
func (p *WindowPositioner) Restore(d mygo.Display) (mygo.Rectangle, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.remembered {
		return mygo.Rectangle{}, false
	}
	r := p.bounds
	area := workArea(d)
	if d.ID == p.displayID && usable(p.area) && usable(area) {
		r.X += area.X - p.area.X
		r.Y += area.Y - p.area.Y
	}
	return p.placement(clampBounds(r, area)), true
}

func (p *WindowPositioner) placement(r mygo.Rectangle) mygo.Rectangle {
	if p.Wayland {
		r.X, r.Y = 0, 0
	}
	return r
}

func geometryValue(raw string, span int) (float64, bool) {
	raw = strings.TrimSpace(raw)
	value, percent := strings.CutSuffix(raw, "%")
	n, err := strconv.ParseFloat(value, 64)
	if err != nil || n < 0 || math.IsNaN(n) || math.IsInf(n, 0) {
		return 0, false
	}
	if percent {
		n = n / 100 * float64(span)
	}
	return n, !math.IsInf(n, 0)
}

func geometryOffset(raw, sign string, span, length int) (int, bool) {
	n, ok := geometryValue(raw, span)
	if !ok {
		return 0, false
	}
	if strings.HasSuffix(strings.TrimSpace(raw), "%") {
		n -= float64(length) / 2
	}
	if sign == "-" {
		n = float64(span-length) - n
	}
	return int(math.Round(min(max(n, 0), float64(span-length)))), true
}

func workArea(d mygo.Display) mygo.Rectangle {
	if !usable(d.WorkArea) {
		return d.Bounds
	}
	return d.WorkArea
}

func usable(r mygo.Rectangle) bool { return r.Width > 0 && r.Height > 0 }
func positive(n float64) bool      { return n > 0 && !math.IsInf(n, 0) }

func fitSize(w, h float64, area mygo.Rectangle) (int, int) {
	if !positive(w) || !positive(h) || !usable(area) {
		return 1, 1
	}
	scale := min(1, float64(area.Width)/w, float64(area.Height)/h)
	return max(1, int(math.Round(w*scale))), max(1, int(math.Round(h*scale)))
}

func clampBounds(r, area mygo.Rectangle) mygo.Rectangle {
	if !usable(area) {
		return r
	}
	r.Width = min(max(1, r.Width), area.Width)
	r.Height = min(max(1, r.Height), area.Height)
	r.X = min(max(area.X, r.X), area.X+area.Width-r.Width)
	r.Y = min(max(area.Y, r.Y), area.Y+area.Height-r.Height)
	return r
}
