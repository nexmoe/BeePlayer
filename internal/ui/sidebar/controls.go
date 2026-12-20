package sidebar

import (
	"math"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// sidebarInputStyle returns a cohesive translucent dark glass input style
// matching BeePlayer's sidebar cards and pill action buttons (never solid black).
func sidebarInputStyle() s.Attr {
	tk := cinemaSidebarTokens
	return s.Of(
		s.Height(28),
		s.MinHeight(28),
		s.Padding(0, 10),
		s.Radius(8),
		s.Background(tk.inputBg),
		s.BorderWidth(1),
		s.BorderColor(tk.inputBorder),
		s.TextColor(tk.textPrimary),
		s.FontSize(12),
		ui.Animate(controlPressTransition),
		s.Hover(s.Background(tk.inputHoverBg), s.BorderColor(tk.inputHoverBorder)),
		s.Focused(s.Background(tk.inputFocusBg), s.BorderColor(tk.accent)),
	)
}

// sidebarSearchStyle returns a cohesive translucent pill search-field style
// that preserves MyGo SearchField's icon and clear-button insets.
func sidebarSearchStyle() s.Attr {
	tk := cinemaSidebarTokens
	return s.Of(
		s.MinHeight(28),
		s.Padding(5, 26, 5, 28),
		s.Radius(14),
		s.Background(tk.inputBg),
		s.BorderWidth(1),
		s.BorderColor(tk.inputBorder),
		s.TextColor(tk.textPrimary),
		s.FontSize(12),
		ui.Animate(controlPressTransition),
		s.Hover(s.Background(tk.inputHoverBg), s.BorderColor(tk.inputHoverBorder)),
		s.Focused(s.Background(tk.inputFocusBg), s.BorderColor(tk.accent)),
	)
}

// sidebarSelect renders a sleek translucent dropdown selector built on ui.SelectBase.
func sidebarSelect(
	selected *ui.Signal[string],
	options []string,
	label string,
	onChange func(),
) ui.Element {
	return sidebarSelectNamed(selected, func() []string { return options }, nil, label, onChange)
}

// sidebarSelectNamed renders a sleek translucent dropdown selector with custom option display names.
// Both the trigger button and popup menu use cohesive dark translucent cinema styling (never solid black).
func sidebarSelectNamed(
	selected *ui.Signal[string],
	optionsFn func() []string,
	name func(string) string,
	label string,
	onChange func(),
) ui.Element {
	tk := cinemaSidebarTokens
	sel := ui.SelectBase(selected)

	displayName := func(v string) string {
		if name != nil {
			return name(v)
		}
		return v
	}

	el := sel.Trigger.
		Label(label).
		Style(
			s.Height(28),
			s.MinHeight(28),
			s.MinWidth(0),
			s.Padding(0, 10),
			s.Radius(8),
			s.Background(tk.inputBg),
			s.BorderWidth(1),
			s.BorderColor(tk.inputBorder),
			s.TextColor(tk.textPrimary),
			s.Align(s.Center),
			s.Justify(s.SpaceBetween),
			s.Gap(6),
			s.Cursor(s.CursorPointer),
			ui.Animate(controlPressTransition),
			s.Hover(s.Background(tk.inputHoverBg), s.BorderColor(tk.inputHoverBorder)),
			s.Pressed(s.Background(tk.inputPressedBg), s.Scale(0.985)),
			s.Focused(s.BorderColor(tk.accent)),
		).
		Children(func() {
			ui.Text(func() string { return displayName(selected.Get()) }).Style(
				s.Grow(1),
				s.FontSize(12),
				s.SingleLine(true),
				s.TextColor(tk.textPrimary),
			)
			ui.Icon(sbIcon("chevron-down")).Style(
				s.Width(13),
				s.Height(13),
				s.NoShrink(true),
				s.TextColor(tk.textSecondary),
			)
		})

	if onChange != nil {
		el.OnChange(onChange)
	}

	sel.Popup(func(panel ui.Element) {
		panel.Style(
			s.Padding(4),
			s.Radius(10),
			s.Background(tk.popupBg),
			s.BorderWidth(1),
			s.BorderColor(tk.popupBorder),
			s.Shadow(s.BoxShadow{Y: 8, Blur: 24, Color: s.RGBA(0, 0, 0, 0.42)}),
			s.Overflow(s.Scroll),
		)
		for _, opt := range ui.Untrack(optionsFn) {
			val := opt
			lbl := displayName(val)
			sel.Item(val).
				Label(lbl).
				Style(
					s.Padding(6, 9),
					s.Radius(6),
					s.Gap(8),
					s.Align(s.Center),
					s.TextColor(tk.textPrimary),
					s.Cursor(s.CursorPointer),
					ui.Animate(rowHoverTransition),
					s.Hover(s.Background(tk.pillHoverBg)),
					s.Focused(s.Background(tk.accent), s.TextColor(tk.accentText)),
				).
				Children(func() {
					ui.Text(func() string {
						if selected.Get() == val {
							return "✓"
						}
						return ""
					}).Style(s.Width(12), s.NoShrink(true), s.FontSize(11.5), s.FontWeight(s.Semibold))
					ui.Text(lbl).Style(s.FontSize(12), s.SingleLine(true))
				})
		}
	})

	return el
}

// sidebarStepper renders a sleek translucent up/down stepper matching pillActionButton's height and surface.
func sidebarStepper(
	value *ui.Signal[float64],
	lo, hi, step float64,
	label string,
	onChange func(),
) ui.Element {
	tk := cinemaSidebarTokens

	applyDelta := func(delta float64) {
		v := math.Max(lo, math.Min(hi, value.Peek()+delta))
		if step > 0 {
			v = math.Min(hi, lo+math.Round((v-lo)/step)*step)
		}
		value.Set(v)
		if onChange != nil {
			onChange()
		}
	}

	return ui.Column().
		Label(label).
		Focusable().
		OnKey(func(k ui.KeyEvent) bool {
			if k.Mods != 0 {
				return false
			}
			switch k.Key {
			case ui.KeyUp, ui.KeyRight:
				applyDelta(step)
				return true
			case ui.KeyDown, ui.KeyLeft:
				applyDelta(-step)
				return true
			default:
				return false
			}
		}).
		Style(
			s.Width(24),
			s.Height(28),
			s.Radius(8),
			s.Background(tk.inputBg),
			s.BorderWidth(1),
			s.BorderColor(tk.inputBorder),
			s.Overflow(s.Clip),
			s.NoShrink(true),
			s.Align(s.Stretch),
			ui.Animate(controlPressTransition),
			s.Hover(s.BorderColor(tk.inputHoverBorder)),
			s.Focused(s.BorderColor(tk.accent)),
		).
		Children(func() {
			ui.ButtonBase().
				Label(label + " Increment").
				Tooltip("Increase").
				Disabled(func() bool { return value.Get() >= hi }).
				Style(
					s.Grow(1),
					s.Align(s.Center),
					s.Justify(s.Center),
					s.TextColor(tk.textPrimary),
					s.Cursor(s.CursorPointer),
					ui.Animate(controlPressTransition),
					s.Hover(s.Background(tk.inputHoverBg)),
					s.Pressed(s.Background(tk.inputPressedBg)),
					s.Disabled(s.Opacity(0.35)),
				).
				OnClick(func() { applyDelta(step) }).
				Children(func() {
					ui.Icon(sbIcon("chevron-up")).Style(s.Width(10), s.Height(10))
				})

			ui.Box().Style(s.Width(s.Fill), s.Height(1), s.Background(tk.hairline))

			ui.ButtonBase().
				Label(label + " Decrement").
				Tooltip("Decrease").
				Disabled(func() bool { return value.Get() <= lo }).
				Style(
					s.Grow(1),
					s.Align(s.Center),
					s.Justify(s.Center),
					s.TextColor(tk.textPrimary),
					s.Cursor(s.CursorPointer),
					ui.Animate(controlPressTransition),
					s.Hover(s.Background(tk.inputHoverBg)),
					s.Pressed(s.Background(tk.inputPressedBg)),
					s.Disabled(s.Opacity(0.35)),
				).
				OnClick(func() { applyDelta(-step) }).
				Children(func() {
					ui.Icon(sbIcon("chevron-down")).Style(s.Width(10), s.Height(10))
				})
		})
}
