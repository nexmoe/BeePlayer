package flat

import (
	"fmt"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type color = s.Color

var defaultBlue = s.Hex("#5A76F2")

func rgb(c color) (int, int, int) { return int(c.R), int(c.G), int(c.B) }

func hex(c color) string { r, g, b := rgb(c); return fmt.Sprintf("#%02X%02X%02X", r, g, b) }

type Options struct {
	Size float32
	// Color is a line icon's lines (black by default) or a two-tone icon's accent (#5A76F2 by default).
	Color s.Color
	// ColorFn dynamically resolves Color on paint from the active theme dark mode.
	ColorFn func(dark bool) s.Color
	// Light is the light tone: a two-tone icon's body, and the light parts of a LineDuo line icon.
	Light s.Color
	// FillColor is the tone a SolidTint line icon fills its areas with.
	FillColor s.Color
	// BadgeColor is the corner badge (a plus, a check, a slash...).
	BadgeColor s.Color
	// SemanticBadge inks a line icon's corner badge in its own meaning's color.
	SemanticBadge bool
	// Variant is how a line icon is drawn: Outline by default.
	Variant Variant
	// StrokeWidth is a line icon's stroke width: any width above 0, 2 by default.
	StrokeWidth float64
	// Fill is the same as Variant: Fill, kept for older code.
	Fill           bool
	Hovered, Still bool
	HoveredFn      func() bool
	Label          string
}

func (ic *Icon) SVG(o Options, hovered bool) *ui.SVG {
	var p Player
	p.Set(ic, o.variant(), o.StrokeWidth, hovered, true, time.Time{})
	svg, _ := p.Frame(time.Time{}, ic.paint(o))
	return ui.MustParseSVG(svg)
}

func (ic *Icon) View(c *ui.Context, o Options) ui.Element {
	size := o.Size
	if size <= 0 {
		size = 24
	}
	box := ui.Box().Style(s.Width(size), s.Height(size), s.NoShrink(true))
	if o.Label != "" {
		box = box.Label(o.Label)
	}
	var p Player
	return box.Draw(func(pt *ui.Painter, r ui.Rect) {
		if r.W <= 0 || r.H <= 0 {
			return
		}
		hovered := o.Hovered
		if o.HoveredFn != nil && o.HoveredFn() {
			hovered = true
		}
		if !o.Still && pt.Hovered() {
			hovered = true
		}
		opt := o
		if opt.ColorFn != nil {
			dark := false
			if th := pt.Theme(); th != nil {
				dark = th.Dark
			}
			opt.Color = opt.ColorFn(dark)
		}
		p.Set(ic, opt.variant(), opt.StrokeWidth, hovered, pt.ReduceMotion(), pt.Now())
		svg, more := p.Frame(pt.Now(), ic.paint(opt))
		if more {
			pt.AnimationFrame()
		}
		pt.Image(ui.MustParseSVG(svg), r, ui.Contain)
	})
}
