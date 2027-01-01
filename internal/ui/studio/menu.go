package studio

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/kubai087/kubai-icons/packages/mygo/line"
)

// MenuBuilder populates a borderless tvOS action menu backed by MyGo's ui.MenuBase.
// It provides unified 38px tvOS-ergonomic items, checkable items, and hairline separators
// with full Up/Down/Home/End/Enter/Space/Escape keyboard & remote navigation.
type MenuBuilder struct {
	parts  *ui.MenuParts
	colors func() Colors
}

// Parts returns the underlying ui.MenuParts for advanced submenus or custom groups.
func (m *MenuBuilder) Parts() *ui.MenuParts {
	return m.parts
}

// Item adds a standard 38px tvOS action item to the menu.
// If customChildren is omitted, a single-line text label is rendered automatically.
func (m *MenuBuilder) Item(label string, danger bool, onClick func(), customChildren ...func()) ui.Element {
	el := m.parts.Item().
		Label(label).
		OnClick(onClick).
		Style(
			s.Direction(s.Horizontal),
			s.Width(s.Fill),
			s.Height(38),
			s.MinHeight(38),
			s.Padding(0, 12),
			s.Radius(11),
			s.Align(s.Center),
			s.Justify(s.Start),
			s.Gap(10),
			s.NoShrink(true),
			s.Cursor(s.CursorPointer),
			ui.Animate(RowTransition),
			s.Dynamic(func() s.Attr {
				sc := m.colors()
				if danger {
					return s.Of(
						s.Background(s.Transparent),
						s.TextColor(sc.Danger),
						s.Hover(s.Background(sc.Danger.Alpha(0.11))),
						s.Focused(s.Background(sc.Danger.Alpha(0.16)), s.Scale(1.02)),
					)
				}
				return s.Of(
					s.Background(s.Transparent),
					s.TextColor(sc.TextPrimary),
					s.Hover(s.Background(sc.HoverBg)),
					s.Focused(s.Background(sc.HoverBg), s.Scale(1.02)),
				)
			}),
		)

	if len(customChildren) > 0 && customChildren[0] != nil {
		el.Children(customChildren[0])
	} else {
		el.Children(func() {
			ui.Text(label).
				Role(ui.RoleNone).
				Style(
					s.Grow(1),
					s.MinWidth(0),
					s.FontSize(13.5),
					s.FontWeight(s.Medium),
					s.SingleLine(true),
					s.Ellipsis("…"),
					s.TextAlign(s.Start),
				)
		})
	}
	return el
}

// CheckItem adds a checkable 38px tvOS menu item with a trailing Brand Blue checkmark when checked.
func (m *MenuBuilder) CheckItem(label string, checked *ui.Signal[bool], onClick func(), leading ...func()) ui.Element {
	isChecked := func() bool { return checked != nil && checked.Get() }
	el := m.parts.CheckItem(checked).
		Label(label).
		Style(
			s.Direction(s.Horizontal),
			s.Width(s.Fill),
			s.Height(38),
			s.MinHeight(38),
			s.Padding(0, 12),
			s.Radius(11),
			s.Align(s.Center),
			s.Justify(s.SpaceBetween),
			s.Gap(10),
			s.NoShrink(true),
			s.Cursor(s.CursorPointer),
			ui.Animate(RowTransition),
			s.Dynamic(func() s.Attr {
				sc := m.colors()
				if isChecked() {
					if sc.Dark {
						return s.Of(
							s.Background(s.RGBA(255, 255, 255, 0.10)),
							s.TextColor(sc.TextPrimary),
							s.Focused(s.Background(s.RGBA(255, 255, 255, 0.16)), s.Scale(1.02)),
						)
					}
					return s.Of(
						s.Background(s.RGBA(15, 23, 42, 0.065)),
						s.TextColor(sc.TextPrimary),
						s.Focused(s.Background(s.RGBA(15, 23, 42, 0.11)), s.Scale(1.02)),
					)
				}
				return s.Of(
					s.Background(s.Transparent),
					s.TextColor(sc.TextPrimary),
					s.Hover(s.Background(sc.HoverBg)),
					s.Focused(s.Background(sc.HoverBg), s.Scale(1.02)),
				)
			}),
		)
	if onClick != nil {
		el.OnClick(onClick)
	}
	el.Children(func() {
		ui.Row().Role(ui.RoleNone).Style(s.Grow(1), s.MinWidth(0), s.Align(s.Center), s.Gap(10)).Children(func() {
			if len(leading) > 0 && leading[0] != nil {
				leading[0]()
			}
			ui.Text(label).
				Role(ui.RoleNone).
				Style(
					s.Grow(1),
					s.MinWidth(0),
					s.FontSize(13.5),
					s.SingleLine(true),
					s.Ellipsis("…"),
					s.TextAlign(s.Start),
					s.Dynamic(func() s.Attr {
						if isChecked() {
							return s.FontWeight(s.Semibold)
						}
						return s.FontWeight(s.Medium)
					}),
				)
		})
		ui.Show(isChecked, func() {
			LineIconView(line.Check(), 14, 2.2, func(bool) s.Color { return m.colors().Brand })
		})
	})
	return el
}

// Separator inserts a calm hairline divider between menu item groups.
func (m *MenuBuilder) Separator() ui.Element {
	return m.parts.Separator().Style(
		s.Width(s.Fill),
		s.Height(1),
		s.Margin(4, 8),
		s.NoShrink(true),
		s.Dynamic(func() s.Attr { return s.Background(m.colors().Hairline) }),
	)
}

// AttachMenu turns trigger into a full ARIA/keyboard menu button backed by trigger.MenuBase(open),
// rendering a borderless floating tvOS glass menu panel whenever open is true.
func AttachMenu(
	trigger ui.Element,
	open *ui.Signal[bool],
	menuLabel string,
	width float32,
	colors func() Colors,
	build func(m *MenuBuilder),
	place ...ui.Placement,
) *ui.MenuParts {
	colors = ensureStudioColors(colors)
	if width <= 0 {
		width = 212
	}
	parts := trigger.MenuBase(open)
	parts.Popup(func(panel ui.Element) {
		if menuLabel != "" {
			panel.Label(menuLabel)
		}
		panel.Style(PopoverPanelStyle(colors, width), s.Gap(2), s.Overflow(s.Scroll))
		if build != nil {
			build(&MenuBuilder{parts: parts, colors: colors})
		}
	}, place...)
	return parts
}
