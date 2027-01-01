package appearance

import (
	"strings"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// Surface: the appearance contract used by native views. Property limits and
// transition timing cannot reliably be distinguished in a rendered frame.
func TestStyle(t *testing.T) {
	t.Run("user applies a localized font and overrides button geometry without changing card colors", func(t *testing.T) {
		// Given a theme with global scales and an explicit override including zero.
		tokens := map[string]string{
			"fontFamily": "思源黑体 CN", "fontSizeScale": "1.25", "fontWeight": "medium",
			"radiusScale": ".5", "spacingScale": "1.25", "density": "comfortable",
			"iconStyle": "filled", "iconScale": "1.25", "material": "solid", "motionScale": "0.5",
			"button.padding": "0", "button.radius": "4.5", "button.background": "#fc0", "button.foreground": "#113355",
		}
		// When the skin is applied to different native components.
		a, err := Parse(tokens)
		if err != nil {
			t.Fatal(err)
		}
		// Then explicit values win without affecting other component defaults.
		if a.FontFamily != "思源黑体 CN" || a.FontWeight != s.Medium || a.FontSize(12) != 15 || a.IconStyle != "filled" || a.IconSize(16) != 20 || a.Material != "solid" {
			t.Errorf("wrong typography, material or icon settings %+v", a)
		}
		if a.Background("button", s.Transparent) != s.Hex("#ffcc00") || a.Foreground("button", s.Transparent) != s.Hex("#113355") || a.Radius("button", 16) != 4.5 || a.Padding("button", 20) != 0 {
			t.Errorf("wrong button style %+v", a)
		}
		if a.Background("card", s.Transparent) != s.Transparent || a.Foreground("card", s.Transparent) != s.Transparent || a.Radius("card", 12) != 6 || a.Padding("card", 20) != 25 || a.Height(34) <= 34 {
			t.Errorf("wrong global scales %+v", a)
		}
		if tv := a.ForTV(); tv.Height(42) != 42 || tv.IconSize(16) != 16 || tv.FontSize(20) != 20 || tv.Padding("button", 24) != 24 || tv.Background("button", s.Transparent) != s.Hex("#ffcc00") {
			t.Errorf("TV controls must keep their dimensions and color overrides %+v", tv)
		}
		base := &ui.Transition{Animation: ui.Animation{Duration: 100 * time.Millisecond, Delay: 20 * time.Millisecond}, ExitDuration: 80 * time.Millisecond, ExitDelay: -1}
		tr := a.Transition(base)
		if tr.Animation.Duration != 50*time.Millisecond || tr.Animation.Delay != 10*time.Millisecond || tr.ExitDuration != 40*time.Millisecond || tr.ExitDelay != -1 || base.Animation.Duration != 100*time.Millisecond {
			t.Fatalf("motion was applied to the wrong values: %+v", tr)
		}
	})
	t.Run("user disables animation and rounding or returns to stock geometry", func(t *testing.T) {
		// Given a user who prefers static rectangular controls.
		base := &ui.Transition{Animation: ui.Smooth}
		a, err := Parse(map[string]string{"motionScale": "0", "radiusScale": "0"})
		if err != nil {
			t.Fatal(err)
		}
		// When compared to the built-in theme.
		stock, err := Parse(nil)
		if err != nil {
			t.Fatal(err)
		}
		// Then explicit zero differs from an unset style.
		if a.Radius("input", 8) != 0 || a.Transition(base) != nil || stock != (Style{}) || stock.Transition(base) != base || stock.Radius("input", 8) != 8 || stock.Spacing(9) != 9 || stock.FontSize(13) != 13 || stock.IconSize(14) != 14 || stock.Height(31) != 31 || stock.Transition(nil) != nil {
			t.Errorf("zero/stock style mismatch %+v", a)
		}
	})
	t.Run("user changes native window metrics without changing other windows or accessibility behavior", func(t *testing.T) {
		// Given two windows based on the same native theme.
		base := &ui.Theme{Font: "System", FontSize: 14, Radius: 8, Spacing: 4}
		a, err := Parse(map[string]string{
			"fontFamily": "Noto Sans", "fontWeight": "semibold", "fontSizeScale": "1.25",
			"spacingScale": "1.5", "radiusScale": ".5", "motionScale": "1.25",
		})
		if err != nil {
			t.Fatal(err)
		}
		// When only one window applies a plugin skin.
		local, other := a.Theme(base), (Style{}).Theme(base)
		// Then changes stay local, and a default spring scales alongside explicit durations.
		if local.Font != "Noto Sans" || local.FontSize != 17.5 || local.Radius != 4 || local.Spacing != 6 || a.FontWeight != s.Semibold {
			t.Errorf("local theme %v", local)
		}
		if other.Font != "System" || other.FontSize != 14 || other.Radius != 8 || other.Spacing != 4 || a.Theme(nil) != nil {
			t.Errorf("stock theme %v", other)
		}
		if spring := a.Transition(&ui.Transition{}).Animation.Spring.Duration; spring != ui.Smooth.Spring.Duration*5/4 {
			t.Errorf("implicit spring duration %v", spring)
		}
	})
	t.Run("user gets a validation error before any unsafe or unknown theme value can take effect", func(t *testing.T) {
		// Given unsupported fields and values that could break the layout or escape CSS.
		cases := [][2]string{
			{"fontFamily", "system; color:red"}, {"fontFamily", "font(url)"}, {"fontFamily", "\n"}, {"fontFamily", strings.Repeat("a", 65)},
			{"fontSizeScale", "1.301"}, {"fontWeight", "900"}, {"radiusScale", "-1"}, {"density", "huge"}, {"material", "none"}, {"iconStyle", "url"},
			{"motionScale", "NaN"}, {"iconScale", "Inf"}, {"spacingScale", "0.74"}, {"card.color", "#eef"},
			{"poster.background", "#ff000000"}, {"dialog.foreground", "123456"}, {"sidebar.radius", "41"}, {"button.padding", "32.1"},
			{"input.background", "#1zz"}, {"window.padding", "2"}, {"theme", "abc"}, {"iconScale", " "},
			{"input.foreground", "#abc   "}, {"motionScale", "1."},
		}
		for _, pair := range cases {
			// When a plugin submits both valid and invalid values.
			a, err := Parse(map[string]string{"card.radius": "12", pair[0]: pair[1]})
			// Then the whole style is rejected with the exact failing token.
			if err == nil || !strings.Contains(err.Error(), pair[0]) || a != (Style{}) {
				t.Errorf("field %q=%q, result %+v, err %v", pair[0], pair[1], a, err)
			}
		}
	})
}
