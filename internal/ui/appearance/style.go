// Package appearance resolves validated plugin theme tokens for native views.
// A Style is a comparable value. Its zero value preserves the host defaults.
package appearance

import (
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type Style struct {
	FontFamily string
	FontWeight s.Weight
	Material   string
	IconStyle  string

	fontSize, spacing, density, icon float32
	radius, motion                   dimension
	components                       [len(componentNames)]component
}

// Distinguish a deliberate zero from an absent property.
type dimension struct {
	value float32
	set   bool
}

type component struct {
	radius, padding        dimension
	background, foreground s.Color
}

var componentNames = [...]string{"button", "card", "sidebar", "dialog", "poster", "input"}

func (a *Style) lookup(name string) *component {
	for i, n := range componentNames {
		if n == name {
			return &a.components[i]
		}
	}
	return nil
}

// Parse accepts only non-palette tokens. Validate all values before a new
// theme is published so a bad property cannot leave a partially applied skin.
func Parse(tokens map[string]string) (Style, error) {
	var a Style
	for key, value := range tokens {
		if !a.apply(key, value) {
			return Style{}, fmt.Errorf("unsupported appearance token or invalid value for %q", key)
		}
	}
	return a, nil
}

func decimal(v string, min, max float64) (float32, bool) {
	// Both native code and WebViews consume these values. Reject non-decimal
	// spellings, units, non-finite numbers and whitespace at the boundary.
	if len(v) == 0 || len(v) > 24 || strings.HasSuffix(v, ".") || strings.Trim(v, "0123456789.") != "" {
		return 0, false
	}
	f, err := strconv.ParseFloat(v, 64)
	if err != nil || f < min || f > max {
		return 0, false
	}
	return float32(f), true
}

func (a *Style) apply(key, v string) bool {
	var ok bool
	switch key {
	case "fontFamily":
		if strings.TrimSpace(v) == "" || utf8.RuneCountInString(v) > 64 {
			return false
		}
		for _, r := range v {
			if !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != ' ' && r != '-' && r != '_' {
				return false
			}
		}
		a.FontFamily = strings.TrimSpace(v)
		return true
	case "fontWeight":
		switch v {
		case "regular":
			a.FontWeight = s.Regular
		case "medium":
			a.FontWeight = s.Medium
		case "semibold":
			a.FontWeight = s.Semibold
		case "bold":
			a.FontWeight = s.Bold
		default:
			return false
		}
		return true
	case "fontSizeScale":
		a.fontSize, ok = decimal(v, .85, 1.3)
	case "spacingScale":
		a.spacing, ok = decimal(v, .75, 1.5)
	case "iconScale":
		a.icon, ok = decimal(v, .75, 1.3)
	case "radiusScale":
		a.radius.value, a.radius.set = decimal(v, 0, 2)
		return a.radius.set
	case "motionScale":
		a.motion.value, a.motion.set = decimal(v, 0, 2)
		return a.motion.set
	case "density":
		switch v {
		case "normal":
			a.density = 1
		case "compact":
			a.density = .88
		case "comfortable":
			a.density = 1.15
		default:
			return false
		}
		return true
	case "material":
		a.Material = v
		return v == "auto" || v == "solid" || v == "blur" || v == "glass"
	case "iconStyle":
		a.IconStyle = v
		return v == "outline" || v == "filled"
	default:
		name, prop, _ := strings.Cut(key, ".")
		c := a.lookup(name)
		if c == nil {
			return false
		}
		switch prop {
		case "radius":
			c.radius.value, c.radius.set = decimal(v, 0, 40)
			return c.radius.set
		case "padding":
			c.padding.value, c.padding.set = decimal(v, 0, 32)
			return c.padding.set
		case "background", "foreground":
			if (len(v) != 4 && len(v) != 7) || v[0] != '#' || strings.TrimSpace(v) != v {
				return false
			}
			color, err := s.ParseHex(v)
			if err != nil || color.A != 255 {
				return false
			}
			if prop == "background" {
				c.background = color
			} else {
				c.foreground = color
			}
			return true
		}
	}
	return ok
}

// ForTV preserves focus target dimensions, font metrics and spacing on
// remote-controlled surfaces, including component-specific padding.
func (a Style) ForTV() Style {
	a.density, a.spacing, a.fontSize, a.icon = 0, 0, 0, 0
	a.FontFamily, a.FontWeight = "", 0
	for i := range a.components {
		a.components[i].padding = dimension{}
	}
	return a
}

// Theme applies global metrics to controls that follow MyGo's native theme,
// without changing shared defaults or another window's theme.
func (a Style) Theme(base *ui.Theme) *ui.Theme {
	if base == nil || (a.FontFamily == "" && a.fontSize == 0 && a.spacing == 0 && !a.radius.set) {
		return base
	}
	t := *base
	if a.FontFamily != "" {
		t.Font = a.FontFamily
	}
	if a.fontSize != 0 {
		t.FontSize = a.FontSize(base.Rem(1))
	}
	if a.spacing != 0 {
		t.Spacing = a.Spacing(base.Space(1))
	}
	t.Radius = a.Radius("", base.Radius)
	return &t
}

func (a Style) Background(name string, fallback s.Color) s.Color {
	if c := a.lookup(name); c != nil && c.background.IsSet() {
		return c.background
	}
	return fallback
}
func (a Style) Foreground(name string, fallback s.Color) s.Color {
	if c := a.lookup(name); c != nil && c.foreground.IsSet() {
		return c.foreground
	}
	return fallback
}
func (a Style) Radius(name string, base float32) float32 {
	if c := a.lookup(name); c != nil && c.radius.set {
		return c.radius.value
	}
	if a.radius.set {
		return base * a.radius.value
	}
	return base
}
func (a Style) Padding(name string, base float32) float32 {
	if c := a.lookup(name); c != nil && c.padding.set {
		return c.padding.value
	}
	return a.Spacing(base)
}
func scale(base, multiplier float32) float32 {
	if multiplier == 0 {
		return base
	}
	return base * multiplier
}
func (a Style) Spacing(base float32) float32  { return scale(base, a.spacing) }
func (a Style) Height(base float32) float32   { return scale(base, a.density) }
func (a Style) IconSize(base float32) float32 { return scale(base, a.icon) }
func (a Style) FontSize(base float32) float32 { return scale(base, a.fontSize) }

// Typography overlays just the properties supplied by the skin. In
// particular, controls keep their native weights and inherited font by default.
func (a Style) Typography(size float32) s.Attr {
	var font, fs, weight s.Attr
	if a.FontFamily != "" {
		font = s.Font(a.FontFamily)
	}
	if a.FontWeight != 0 {
		weight = s.FontWeight(a.FontWeight)
	}
	if a.fontSize != 0 && size > 0 {
		fs = s.FontSize(a.FontSize(size))
	}
	return s.Of(font, fs, weight)
}

// Frame sets the explicit color and padding overrides for an existing
// container. Without overrides the caller's own padding stays intact.
func (a Style) Frame(name string, radius float32) s.Attr {
	c := a.lookup(name)
	if c == nil {
		return s.Attr{}
	}
	var corners, pad, bg, fg s.Attr
	if c.radius.set || a.radius.set {
		corners = s.Radius(a.Radius(name, radius))
	}
	if c.padding.set {
		pad = s.Padding(c.padding.value)
	}
	if c.background.IsSet() {
		bg = s.Background(c.background)
	}
	if c.foreground.IsSet() {
		fg = s.TextColor(c.foreground)
	}
	return s.Of(corners, pad, bg, fg, a.Typography(0))
}

// Control overlays a button or input. Horizontal padding can expand without
// causing a fixed-height label to be clipped. Parent-provided focus, hover,
// and disabled treatments remain active.
func (a Style) Control(name string, height, paddingX, radius, fontSize float32) s.Attr {
	var bg, fg, size, pad, corners s.Attr
	c := a.lookup(name)
	if c == nil {
		return s.Attr{}
	}
	if c.background.IsSet() {
		bg = s.Background(c.background)
	}
	if c.foreground.IsSet() {
		fg = s.TextColor(c.foreground)
	}
	if a.density != 0 {
		h := a.Height(height)
		size = s.Of(s.Height(h), s.MinHeight(h))
	}
	if a.spacing != 0 || c.padding.set {
		pad = s.PaddingX(a.Padding(name, paddingX))
	}
	if a.radius.set || c.radius.set {
		// The host uses a large sentinel for pills. Scale the visible radius.
		corners = s.Radius(a.Radius(name, min(radius, a.Height(height)/2)))
	}
	return s.Of(bg, fg, size, pad, corners, a.Typography(fontSize))
}

// Transition never mutates the shared transition or enables effects that
// the host disabled. MyGo still applies the user's reduced-motion preference.
func (a Style) Transition(base *ui.Transition) *ui.Transition {
	if !a.motion.set || base == nil || a.motion.value == 1 {
		return base
	}
	if a.motion.value == 0 {
		return nil
	}
	scaleTime := func(d time.Duration) time.Duration {
		if d <= 0 {
			return d
		}
		return max(time.Nanosecond, time.Duration(float64(d)*float64(a.motion.value)))
	}
	tr := *base
	if sp := &tr.Animation.Spring; tr.Animation.Duration == 0 && sp.Duration == 0 && sp.Stiffness == 0 && sp.Damping == 0 {
		sp.Duration = ui.Smooth.Spring.Duration
	}
	tr.Animation.Duration = scaleTime(tr.Animation.Duration)
	tr.Animation.Delay = scaleTime(tr.Animation.Delay)
	tr.Animation.Spring.Duration = scaleTime(tr.Animation.Spring.Duration)
	tr.ExitDuration = scaleTime(tr.ExitDuration)
	tr.ExitDelay = scaleTime(tr.ExitDelay)
	return &tr
}
