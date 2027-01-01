package studio

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/kubai087/kubai-icons/packages/mygo/line"
)

// TVControls binds live elements to the controller with the same actions
// as a click. Each popup has its own focus scope until it closes.
type TVControls struct {
	Register       func(string, ui.Element, func())
	RegisterSlider func(string, ui.Element, func(int) bool)
	RegisterInput  func(string, *ui.TextInputElement, *ui.Signal[string], bool)
	RegisterSearch func(*ui.TextInputElement, *ui.Signal[string])
	FocusSearchHit func(string)
	Popup          func(*ui.Signal[bool]) func(string, ui.Element, func())
}

// MenuBuilder populates a borderless tvOS action menu backed by MyGo's ui.MenuBase.
// It provides unified 38px tvOS-ergonomic items, checkable items, and hairline separators
// with full Up/Down/Home/End/Enter/Space/Escape keyboard & remote navigation.
type MenuBuilder struct {
	// Panel is the open menu surface. Callers can apply a window-specific material here.
	Panel  ui.Element
	tvItem func(string, ui.Element, func())
	parts  *ui.MenuParts
	colors func() Colors
}

// BindTVItems connects the menu rows to the TV focus scope.
func (m *MenuBuilder) BindTVItems(register func(string, ui.Element, func())) {
	m.tvItem = register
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

	if m.tvItem != nil {
		m.tvItem(label, el, onClick)
		el.Style(s.Height(56), s.MinHeight(56), s.Dynamic(func() s.Attr { return BigScreenFocusPillAttr(m.colors(), BigScreenLayoutTokens(0)) }))
	}
	if m.tvItem == nil && len(customChildren) > 0 && customChildren[0] != nil {
		el.Children(customChildren[0])
	} else {
		el.Children(func() {
			size := float32(13.5)
			if m.tvItem != nil {
				size = BigScreenLayoutTokens(0).Type.Control
			}
			ui.Text(label).
				Role(ui.RoleNone).
				Style(
					s.Grow(1),
					s.MinWidth(0),
					s.FontSize(size),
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
	fontSize := float32(13.5)
	if m.tvItem != nil {
		m.tvItem(label, el, onClick)
		fontSize = BigScreenLayoutTokens(0).Type.Control
		el.Style(s.Height(56), s.MinHeight(56), s.Dynamic(func() s.Attr { return BigScreenFocusPillAttr(m.colors(), BigScreenLayoutTokens(0)) }))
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
					s.FontSize(fontSize),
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
			themeLineIcon(m.colors, line.Check(), 14, 2.2, func(bool) s.Color { return m.colors().Brand })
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
		StylePopoverPanel(panel, colors, width).Style(s.Gap(2), s.Overflow(s.Scroll))
		if build != nil {
			build(&MenuBuilder{Panel: panel, parts: parts, colors: colors})
		}
	}, place...)
	return parts
}
