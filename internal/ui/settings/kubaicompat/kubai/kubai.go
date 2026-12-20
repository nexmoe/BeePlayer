// Package kubai is Kubai Icons for MyGo native UI: layered, colour-derived icons
// that move on hover, drawn by MyGo itself.
//
// Adapted from github.com/kubai087/kubai-icons/packages/mygo@v0.33.0 (MIT) for
// github.com/egoist/mygo v1.0.0-beta.15.
package kubai

import (
	"image"
	"math"
	"strconv"
	"sync"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// Variant is the look of an icon.
type Variant uint8

const (
	// Color is the default look: the accent at full strength, with white marks.
	Color Variant = iota
	// Soft is the clear look: fills lifted toward white, outlines a step deeper, white marks turned deep.
	Soft
)

// Options says how View shows an icon. The zero value is a 24 DIP icon in the default blue that moves when the pointer is over it.
type Options struct {
	// Size is the side of the icon's canvas in DIPs; 24 when 0. The shadow reaches a little past it.
	Size float32
	// Color is the accent every colour of the icon derives from; DefaultColor when zero.
	Color s.Color
	// ColorFn dynamically resolves the accent color on paint from the active theme dark mode.
	ColorFn func(dark bool) s.Color
	// Variant is Color or Soft.
	Variant Variant
	// VariantFn dynamically resolves the variant on paint from the active theme dark mode.
	VariantFn func(dark bool) Variant
	// BadgeColor is the ink of a corner badge's disc; each badge's dark grey when zero.
	BadgeColor s.Color
	// SemanticBadge inks a corner badge in its own meaning's colour, green for add and red for remove, over BadgeColor.
	SemanticBadge bool
	// Hovered plays the hover motion as if the pointer were over the icon.
	Hovered bool
	// HoveredFn dynamically reports parent hover state on paint when set.
	HoveredFn func() bool
	// Still keeps the icon at rest whatever the pointer does; Hovered / HoveredFn still moves it.
	Still bool
	// Active is the toggled state of an icon a click toggles (Icon.Tap), such as a saved bookmark.
	Active bool
	// NoShadow leaves out the drop shadow.
	NoShadow bool
	// Label names the icon for assistive technology; without one it is a decoration it does not see.
	Label string
}

// Motion is the curve every icon moves along, upstream's 460 ms on cubic-bezier(.22, 1, .36, 1).
var Motion = ui.Animation{Duration: 460 * time.Millisecond, Ease: ui.CubicBezier(0.22, 1, 0.36, 1)}

// Icon is one icon. Icon functions return the same *Icon each time; it is safe to use from any goroutine.
type Icon struct {
	name      string
	tone      string
	tap       bool
	templates []template
	tracks    []track

	mu      sync.Mutex
	cache   map[frameKey]*ui.SVG
	fills   map[fillKey]*template
	bitmaps map[bitmapKey]*ui.Bitmap
	last    *ui.Bitmap
}

// Name is the icon's upstream id, such as "folder-plus".
func (ic *Icon) Name() string { return ic.name }

// Tap reports whether a click toggles the icon (see Options.Active).
func (ic *Icon) Tap() bool { return ic.tap }

// Tone is the semantic colour of the icon's corner badge as a hex string, or "" when it has none.
func (ic *Icon) Tone() string { return ic.tone }

const (
	canvas = 31
	pad    = 2.5
	side   = canvas + 2*pad
)

const svgHead = `<svg xmlns="http://www.w3.org/2000/svg" viewBox="-2.5 -5.5 36 36" width="36" height="36" fill="none">`

type frameKey struct {
	p    paint
	v, a uint16
	out  bool
}

const cacheMax = 256

func newFrameKey(p paint, v, a float64, out bool) frameKey {
	return frameKey{p: p, v: uint16(v*1024 + 0.5), a: uint16(a*1024 + 0.5), out: out}
}

func (ic *Icon) frame(p paint, v, a float64, out bool) *ui.SVG {
	k := newFrameKey(p, v, a, out)
	ic.mu.Lock()
	sv := ic.cache[k]
	ic.mu.Unlock()
	if sv != nil {
		return sv
	}
	sv = ui.MustParseSVG([]byte(svgHead + whole(ic.markup(p, k)) + "</svg>"))
	ic.mu.Lock()
	if ic.cache == nil || len(ic.cache) >= cacheMax {
		ic.cache = make(map[frameKey]*ui.SVG)
	}
	ic.cache[k] = sv
	ic.mu.Unlock()
	return sv
}

func (ic *Icon) markup(p paint, k frameKey) string {
	v, a := float64(k.v)/1024, float64(k.a)/1024
	ps := ic.pose(v, 0, k.out)
	if ic.tap && a > 0 {
		pa := ic.pose(v, 1, k.out)
		switch {
		case a >= 1:
			ps = pa
		case pa.t == ps.t:
			ps = pose{t: ps.t, slots: lerp(ps.slots, pa.slots, a)}
		case a >= 0.5:
			ps = pa
		}
	}
	return ic.filled(p, ps.t).render(ps.slots)
}

type layerSVG struct {
	svg    *ui.SVG
	shadow bool
}

func (ic *Icon) layers(p paint, k frameKey) []layerSVG {
	defs, ls := splitLayers(ic.markup(p, k))
	out := make([]layerSVG, 0, len(ls))
	for _, l := range ls {
		if l.body == "" {
			continue
		}
		out = append(out, layerSVG{ui.MustParseSVG([]byte(svgHead + defs + l.body + "</svg>")), l.shadow})
	}
	return out
}

type bitmapKey struct {
	frameKey
	px     int
	shadow bool
}

const bitmapMax = 96

func (ic *Icon) cached(k bitmapKey) *ui.Bitmap {
	ic.mu.Lock()
	defer ic.mu.Unlock()
	return ic.bitmaps[k]
}

var budget struct {
	mu     sync.Mutex
	window time.Time
	spent  time.Duration
}

var budgetPerFrame = 8 * time.Millisecond

const budgetWindow = 12 * time.Millisecond

func overBudget() bool {
	budget.mu.Lock()
	defer budget.mu.Unlock()
	if now := time.Now(); now.Sub(budget.window) > budgetWindow {
		budget.window, budget.spent = now, 0
	}
	return budget.spent >= budgetPerFrame
}

func spend(d time.Duration) {
	budget.mu.Lock()
	budget.spent += d
	budget.mu.Unlock()
}

func (ic *Icon) bitmap(p paint, v, a float64, out bool, px int, shadow bool) *ui.Bitmap {
	k := bitmapKey{newFrameKey(p, v, a, out), px, shadow}
	ic.mu.Lock()
	b := ic.bitmaps[k]
	ic.mu.Unlock()
	if b != nil {
		return b
	}
	var img *image.RGBA
	if shadow {
		u := float64(px) / side
		c := parseHex(tint("#8AB6FF", p.c))
		img = image.NewRGBA(image.Rect(0, 0, px, px))
		for _, l := range ic.layers(p, k.frameKey) {
			li := l.svg.Image(px, px, nil)
			if l.shadow {
				shadowOnto(img, li, c, 2*u, 2*u, 0.21)
			}
			over(img, li)
		}
	} else {
		img = ic.frame(p, v, a, out).Image(px, px, nil)
	}
	b = ui.NewBitmap(img)
	ic.mu.Lock()
	if ic.bitmaps == nil || len(ic.bitmaps) >= bitmapMax {
		ic.bitmaps = make(map[bitmapKey]*ui.Bitmap)
	}
	ic.bitmaps[k] = b
	ic.mu.Unlock()
	return b
}

func (ic *Icon) filled(p paint, t int) *template {
	k := fillKey{p, t}
	ic.mu.Lock()
	defer ic.mu.Unlock()
	if f := ic.fills[k]; f != nil {
		return f
	}
	src := &ic.templates[t]
	f := &template{Text: make([]string, len(src.Text)), Refs: src.Refs}
	for i, str := range src.Text {
		f.Text[i] = p.fill(str)
	}
	if ic.fills == nil || len(ic.fills) >= cacheMax {
		ic.fills = make(map[fillKey]*template)
	}
	ic.fills[k] = f
	return f
}

type fillKey struct {
	p paint
	t int
}

func (ic *Icon) pose(v float64, active float64, out bool) pose {
	var pick *track
	for i := range ic.tracks {
		tr := &ic.tracks[i]
		if tr.Active != (active >= 1) {
			continue
		}
		if pick == nil || tr.Out == out {
			pick = tr
		}
	}
	return pick.at(v)
}

func (ic *Icon) paint(o Options, dark bool) paint {
	accent := o.Color
	if o.ColorFn != nil {
		accent = o.ColorFn(dark)
	}
	if accent == (s.Color{}) {
		accent = DefaultColor
	}
	variant := o.Variant
	if o.VariantFn != nil {
		variant = o.VariantFn(dark)
	}
	badge := ""
	switch {
	case o.SemanticBadge && ic.tone != "":
		badge = ic.tone
	case o.BadgeColor != (s.Color{}):
		badge = hexOf(o.BadgeColor)
	}
	return newPaint(colorRGB(accent), variant == Soft, badge)
}

func hexOf(c s.Color) string { return colorRGB(c).hex() }

// SVG returns the icon as an SVG in its own colours, at rest or at the end of its hover, without the shadow.
func (ic *Icon) SVG(o Options, hovered bool) *ui.SVG {
	v := 0.0
	if hovered {
		v = 1
	}
	a := 0.0
	if o.Active {
		a = 1
	}
	return ic.frame(ic.paint(o, false), v, a, false)
}

// View shows the icon, o.Size DIPs square, moving on hover.
func (ic *Icon) View(c *ui.Context, o Options) ui.Element {
	size := o.Size
	if size <= 0 {
		size = 24
	}
	box := ui.Box().Style(s.Width(size), s.Height(size), s.NoShrink(true))
	if o.Label != "" {
		box = box.Label(o.Label)
	}
	var hoverM motion
	var activeM motion
	inited := false

	return box.Draw(func(pt *ui.Painter, r ui.Rect) {
		if r.W <= 0 || r.H <= 0 {
			return
		}
		now := pt.Now()
		still := pt.ReduceMotion()
		hovered := o.Hovered
		if o.HoveredFn != nil && o.HoveredFn() {
			hovered = true
		}
		if !o.Still && pt.Hovered() {
			hovered = true
		}
		if !inited {
			hoverM = newMotion(b2f(hovered), now)
			if ic.tap {
				activeM = newMotion(b2f(o.Active), now)
			}
			inited = true
		} else {
			hoverM.toward(b2f(hovered), now, still)
			if ic.tap {
				activeM.toward(b2f(o.Active), now, still)
			}
		}

		v, moving := hoverM.moving(now)
		a := 0.0
		if ic.tap {
			var on bool
			a, on = activeM.moving(now)
			moving = moving || on
		}
		if moving {
			pt.AnimationFrame()
			v, a = math.Round(v*motionSteps)/motionSteps, math.Round(a*motionSteps)/motionSteps
		}

		p := ic.paint(o, pt.Theme().Dark)
		out := !hovered
		shadow := !o.NoShadow

		unit := r.W / canvas
		full := side * unit
		px := max(int(math.Ceil(float64(full*pt.Scale()))), 1)
		dst := ui.Rect{X: r.X - pad*unit, Y: r.Y - pad*unit, W: full, H: full}
		b := ic.cached(bitmapKey{newFrameKey(p, v, a, out), px, shadow})
		if b == nil {
			if overBudget() {
				ic.mu.Lock()
				last := ic.last
				ic.mu.Unlock()
				if last != nil {
					pt.Image(last, dst, ui.Contain)
				}
				pt.RepaintAfter(time.Millisecond)
				return
			}
			start := time.Now()
			b = ic.bitmap(p, v, a, out, px, shadow)
			spend(time.Since(start))
		}
		ic.mu.Lock()
		ic.last = b
		ic.mu.Unlock()
		pt.Image(b, dst, ui.Contain)
	})
}

const motionSteps = 64

type motion struct {
	from, to float64
	start    time.Time
}

func newMotion(to float32, now time.Time) motion {
	return motion{from: float64(to), to: float64(to), start: now}
}

func (m *motion) toward(to float32, now time.Time, still bool) {
	switch t := float64(to); {
	case still:
		m.from, m.to, m.start = t, t, now
	case t != m.to:
		m.from, m.to, m.start = m.at(now), t, now
	}
}

func (m *motion) at(now time.Time) float64 {
	v, _ := m.moving(now)
	return v
}

func (m *motion) moving(now time.Time) (float64, bool) {
	if m.from == m.to || Motion.Duration <= 0 {
		return m.to, false
	}
	t := float32(now.Sub(m.start)) / float32(Motion.Duration)
	if t >= 1 {
		return m.to, false
	}
	ease := Motion.Ease
	if ease == nil {
		ease = ui.EaseOut
	}
	return m.from + (m.to-m.from)*float64(ease(max(t, 0))), true
}

func b2f(b bool) float32 {
	if b {
		return 1
	}
	return 0
}

// String returns the icon's name.
func (ic *Icon) String() string { return "kubai." + strconv.Quote(ic.name) }
