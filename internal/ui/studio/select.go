package studio

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/kubai087/kubai-icons/packages/mygo/line"
	"github.com/nexmoe/BeePlayer/internal/ui/theme"
)

// SelectOpt configures optional visual and interactive enhancements on studio.Select / studio.SelectNamed.
type SelectOpt func(*selectConfig)

type selectConfig struct {
	tv            TVControls
	leadingIcon   func(active bool) ui.Element
	highlighted   func() bool
	immersive     func() bool
	fontSize      func() float32
	open          *ui.Signal[bool]
	menuMinW      float32
	menuOpen      func()
	menuClose     func()
	menuDetail    func(string) string
	menuRow       func(value, label string)
	menuSecondary func(string) string
}

// WithSelectTV binds the choices of a Select with a caller-owned open signal.
func WithSelectTV(tv TVControls) SelectOpt {
	return func(c *selectConfig) { c.tv = tv }
}

// WithSelectOpen shares a caller-owned open signal with ui.SelectBaseOpen so
// parent reactive rebuilds preserve an already-open dropdown menu.
func WithSelectOpen(open *ui.Signal[bool]) SelectOpt {
	return func(c *selectConfig) { c.open = open }
}

// WithSelectLeadingIcon places a leading icon inside the borderless tvOS select pill.
func WithSelectLeadingIcon(fn func(active bool) ui.Element) SelectOpt {
	return func(c *selectConfig) { c.leadingIcon = fn }
}

// WithSelectHighlighted tints the select pill with the Kubai brand accent while fn() is true.
func WithSelectHighlighted(fn func() bool) SelectOpt {
	return func(c *selectConfig) { c.highlighted = fn }
}

// WithSelectImmersive adapts the select pill for floating over rich hero artwork backdrops.
func WithSelectImmersive(fn func() bool) SelectOpt {
	return func(c *selectConfig) { c.immersive = fn }
}

// WithSelectFontSize overrides the trigger label font size reactively.
func WithSelectFontSize(fn func() float32) SelectOpt {
	return func(c *selectConfig) { c.fontSize = fn }
}

// WithSelectMenuMinWidth overrides the minimum popover menu width (defaults to 184 DIP).
func WithSelectMenuMinWidth(w float32) SelectOpt {
	return func(c *selectConfig) { c.menuMinW = w }
}

// WithSelectMenuDetail adds a reactive trailing column without changing
// the selected value, trigger width or keyboard lookup label.
func WithSelectMenuDetail(open func(), detail func(string) string) SelectOpt {
	return func(c *selectConfig) { c.menuOpen, c.menuDetail = open, detail }
}

// WithSelectMenuClose registers a callback invoked when the select popover closes.
func WithSelectMenuClose(closeFn func()) SelectOpt {
	return func(c *selectConfig) { c.menuClose = closeFn }
}

// WithSelectMenuSecondaryDetail adds a second line to the trailing column.
func WithSelectMenuSecondaryDetail(detail func(string) string) SelectOpt {
	return func(c *selectConfig) { c.menuSecondary = detail }
}

// WithSelectMenuRow provides custom content while preserving option labels,
// keyboard navigation and the selection indicator.
func WithSelectMenuRow(render func(value, label string)) SelectOpt {
	return func(c *selectConfig) { c.menuRow = render }
}

// SelectElement wraps the unified borderless tvOS select trigger (backed by ui.SelectBase)
// and its floating glass popover menu, providing fluent drop-in method chaining.
type SelectElement struct {
	trigger    ui.Element
	onChange   func()
	menuLabel  string
	disabledFn func() bool
}

// Label sets the accessible label of the select trigger and its popover menu.
func (el *SelectElement) Label(label string) *SelectElement {
	if el == nil {
		return nil
	}
	el.trigger.Label(label)
	el.menuLabel = label + " Menu"
	return el
}

// Tooltip sets the hover tooltip on the select trigger.
func (el *SelectElement) Tooltip(tip string) *SelectElement {
	if el == nil {
		return nil
	}
	el.trigger.Tooltip(tip)
	return el
}

// Style appends style overrides (e.g. Width, MinWidth, MaxWidth, Grow, Height) to the trigger pill.
func (el *SelectElement) Style(attrs ...s.Attr) *SelectElement {
	if el == nil {
		return nil
	}
	el.trigger.Style(attrs...)
	return el
}

// OnChange registers a callback fired after the user picks an option from the popover.
func (el *SelectElement) OnChange(fn func()) *SelectElement {
	if el == nil {
		return nil
	}
	el.onChange = fn
	el.trigger.OnChange(fn)
	return el
}

// Disabled disables opening the select popover and dims the trigger while disabled is true.
// Accepts bool, func() bool, *ui.Signal[bool], *ui.Memo[bool], or *ui.Async[bool].
func (el *SelectElement) Disabled(v any) *SelectElement {
	if el == nil {
		return nil
	}
	switch x := v.(type) {
	case bool:
		el.disabledFn = func() bool { return x }
		el.trigger.Disabled(x)
	case func() bool:
		el.disabledFn = x
		el.trigger.Disabled(x)
	case *ui.Signal[bool]:
		if x != nil {
			el.disabledFn = x.Get
			el.trigger.Disabled(x)
		}
	case *ui.Memo[bool]:
		if x != nil {
			el.disabledFn = x.Get
			el.trigger.Disabled(x)
		}
	case *ui.Async[bool]:
		if x != nil {
			el.disabledFn = x.Get
			el.trigger.Disabled(x)
		}
	}
	return el
}

// Element exposes the underlying trigger ui.Element when needed.
func (el *SelectElement) Element() ui.Element {
	if el == nil {
		return ui.Element{}
	}
	return el.trigger
}

// StylePopoverPanel applies the shared menu material, layout and motion.
func StylePopoverPanel(panel ui.Element, colors func() Colors, width float32) ui.Element {
	colors = ensureStudioColors(colors)
	ctx := ui.Current()
	panel.MaterialFunc(func() ui.Material {
		sc := colors()
		tint, opacity := s.Hex("#FFFFFF"), float32(0.56)
		if sc.Dark {
			tint, opacity = s.Hex("#1E1E1E"), 0.62
		}
		// Controls can use a palette that differs from the window's glass appearance.
		if sc.Dark != ctx.Theme().Dark {
			opacity = 0.86
		}
		tint = tint.Alpha(opacity)
		return theme.StyledMaterial(sc.Appearance, theme.PopupGlassMaterial(tint), tint)
	})
	if width > 0 {
		panel.Style(s.Width(width))
	}
	return panel.Style(
		s.Padding(6),
		s.Radius(16),
		s.BorderWidth(0),
		s.Enter(s.Y(-3), s.Scale(0.98)),
		s.Exit(s.Opacity(0), s.Y(-3), s.Scale(0.98)),
		s.Dynamic(func() s.Attr {
			sc := colors()
			var bg s.Attr
			switch sc.Appearance.Material {
			case "solid":
				opaque := sc.CardBg
				opaque.A = 255
				bg = s.Background(opaque)
			case "blur":
				bg = s.Background(sc.CardBg.Alpha(.75))
			}
			return s.Of(bg, s.Radius(sc.Appearance.Radius("", 16)), ui.Animate(sc.Appearance.Transition(RowTransition)))
		}),
		s.Dynamic(func() s.Attr {
			if colors().Dark {
				return s.Shadow(s.BoxShadow{Y: 14, Blur: 36, Color: s.RGBA(0, 0, 0, 0.56)})
			}
			return s.Shadow(s.BoxShadow{Y: 12, Blur: 32, Color: s.RGBA(15, 23, 42, 0.14)})
		}),
	)
}

// PopoverItemStyle styles a 36px tvOS-ergonomic menu item inside a floating popover.
func PopoverItemStyle(colors func() Colors, danger bool) s.Attr {
	colors = ensureStudioColors(colors)
	return s.Of(
		s.Width(s.Fill),
		s.Height(36),
		s.MinHeight(36),
		s.Padding(0, 12),
		s.Radius(10),
		s.Align(s.Center),
		s.Justify(s.Start),
		s.Gap(10),
		s.Cursor(s.CursorPointer),
		ui.Animate(RowTransition),
		s.Dynamic(func() s.Attr {
			sc := colors()
			if danger {
				return s.Of(
					s.Background(s.Transparent),
					s.TextColor(sc.Danger),
					s.Hover(s.Background(sc.Danger.Alpha(0.10))),
					s.Focused(s.Background(sc.Danger.Alpha(0.14)), s.Scale(1.02)),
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
}

func ensureStudioColors(colors func() Colors) func() Colors {
	if colors != nil {
		return colors
	}
	return func() Colors {
		if ctx := ui.Current(); ctx != nil && !ctx.Theme().Dark {
			return LightColors
		}
		return DarkColors
	}
}

func readStringList[V ui.ListValue[string]](v V) []string {
	switch x := any(v).(type) {
	case []string:
		return x
	case func() []string:
		if x == nil {
			return nil
		}
		return x()
	case *ui.Signal[[]string]:
		if x == nil {
			return nil
		}
		return x.Get()
	case *ui.Memo[[]string]:
		if x == nil {
			return nil
		}
		return x.Get()
	case *ui.Async[[]string]:
		if x == nil {
			return nil
		}
		return x.Get()
	default:
		return nil
	}
}

// Select renders BeePlayer's unified borderless tvOS select pill & floating popover menu
// where each option's display label equals its value.
func Select[V ui.ListValue[string]](
	selected *ui.Signal[string],
	options V,
	colors func() Colors,
	opts ...SelectOpt,
) *SelectElement {
	return SelectNamed(selected, options, func(v string) string { return v }, colors, opts...)
}

// SelectNamed renders BeePlayer's unified borderless tvOS select pill & floating glass
// popover menu built on ui.SelectBase (full keyboard/tvOS focus navigation, ARIA listbox
// semantics, modal hit-testing, and localized/custom display labels per value).
func SelectNamed[V ui.ListValue[string]](
	selected *ui.Signal[string],
	options V,
	name func(value string) string,
	colors func() Colors,
	opts ...SelectOpt,
) *SelectElement {
	colors = ensureStudioColors(colors)
	if name == nil {
		name = func(v string) string { return v }
	}
	if selected == nil {
		selected = ui.NewSignal("")
	}
	cfg := selectConfig{menuMinW: 184}
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}

	var parts *ui.SelectParts[string]
	if cfg.open != nil {
		parts = ui.SelectBaseOpen(selected, cfg.open)
	} else {
		parts = ui.SelectBase(selected)
	}
	handle := &SelectElement{
		trigger:   parts.Trigger,
		menuLabel: "Select Menu",
	}

	isDisabled := func() bool {
		return handle.disabledFn != nil && handle.disabledFn()
	}

	active := func() bool {
		return cfg.highlighted != nil && cfg.highlighted()
	}

	immersive := func() bool {
		return cfg.immersive != nil && cfg.immersive()
	}

	currentLabel := func() string {
		cur := selected.Get()
		if cur != "" {
			return name(cur)
		}
		items := ui.Untrack(func() []string { return readStringList(options) })
		if len(items) > 0 {
			for _, it := range items {
				if it == "" {
					return name("")
				}
			}
			return name(items[0])
		}
		return name(cur)
	}

	parts.Trigger.
		Style(
			s.Height(38),
			s.MinHeight(38),
			s.Padding(0, 14),
			s.Radius(19),
			s.BorderWidth(0),
			s.Align(s.Center),
			s.Justify(s.SpaceBetween),
			s.Gap(8),
			s.Cursor(s.CursorPointer),
			ui.Animate(RowTransition),
			s.Dynamic(func() s.Attr {
				sc := colors()
				disAttr := s.Opacity(1)
				if isDisabled() {
					disAttr = s.Opacity(0.45)
				}
				if active() {
					bgAlpha := float32(0.16)
					hoverAlpha := float32(0.22)
					if !sc.Dark {
						bgAlpha = 0.12
						hoverAlpha = 0.18
					}
					return s.Of(
						disAttr,
						s.BorderWidth(0),
						s.Background(sc.Brand.Alpha(bgAlpha)),
						s.TextColor(sc.Brand),
						s.Hover(s.Background(sc.Brand.Alpha(hoverAlpha))),
						s.Focused(s.Background(sc.Brand.Alpha(hoverAlpha)), s.Scale(1.03)),
					)
				}
				if immersive() {
					if sc.Dark {
						bg := s.RGBA(255, 255, 255, 0.14)
						border := s.RGBA(255, 255, 255, 0.22)
						if parts.Open() {
							bg = s.RGBA(255, 255, 255, 0.24)
							border = s.RGBA(255, 255, 255, 0.36)
						}
						return s.Of(
							disAttr,
							s.BorderWidth(1),
							s.Background(bg),
							s.BorderColor(border),
							s.TextColor(s.Hex("#FFFFFF")),
							s.Shadow(s.BoxShadow{Y: 4, Blur: 14, Color: s.RGBA(0, 0, 0, 0.28)}),
							s.Hover(
								s.Background(s.RGBA(255, 255, 255, 0.24)),
								s.BorderColor(s.RGBA(255, 255, 255, 0.36)),
							),
							s.Pressed(s.Scale(0.98)),
							s.Focused(s.BorderColor(s.RGBA(255, 255, 255, 0.42))),
						)
					}
					bg := s.RGBA(255, 255, 255, 0.84)
					border := s.RGBA(15, 23, 42, 0.14)
					if parts.Open() {
						bg = s.Hex("#FFFFFF")
						border = s.RGBA(15, 23, 42, 0.26)
					}
					return s.Of(
						disAttr,
						s.BorderWidth(1),
						s.Background(bg),
						s.BorderColor(border),
						s.TextColor(s.Hex("#111827")),
						s.Shadow(s.BoxShadow{Y: 3, Blur: 10, Color: s.RGBA(15, 23, 42, 0.08)}),
						s.Hover(
							s.Background(s.Hex("#FFFFFF")),
							s.BorderColor(s.RGBA(15, 23, 42, 0.26)),
						),
						s.Pressed(s.Scale(0.98)),
						s.Focused(s.BorderColor(s.RGBA(15, 23, 42, 0.28))),
					)
				}
				bg, hover, activeBg := PillSurfaceColors(sc)
				if parts.Open() {
					bg = activeBg
				}
				return s.Of(
					disAttr,
					s.BorderWidth(0),
					s.Background(bg),
					s.TextColor(sc.TextPrimary),
					s.Hover(s.Background(hover)),
					s.Focused(s.Background(activeBg), s.Scale(1.03)),
					sc.Appearance.Control("input", 38, 14, 19, 13.5),
					ui.Animate(sc.Appearance.Transition(RowTransition)),
				)
			}),
		).Children(func() {
		ui.Row().Role(ui.RoleNone).Style(s.Align(s.Center), s.Gap(7), s.MinWidth(0)).Children(func() {
			if cfg.leadingIcon != nil {
				cfg.leadingIcon(active())
			}
			var labelSize s.Attr
			if cfg.fontSize != nil {
				labelSize = s.Dynamic(func() s.Attr { return s.FontSize(cfg.fontSize()) })
			} else {
				labelSize = s.Dynamic(func() s.Attr { return s.Of(s.FontSize(13.5), colors().Appearance.Typography(13.5)) })
			}
			ui.Text(currentLabel).
				Role(ui.RoleNone).
				Style(
					s.FontWeight(s.Medium),
					labelSize,
					s.SingleLine(true),
					s.Ellipsis("…"),
					s.TextAlign(s.Start),
				)
		})
		chevronColor := func(dark bool) s.Color {
			if active() {
				return colors().Brand
			}
			if immersive() {
				if dark {
					return s.RGBA(255, 255, 255, 0.78)
				}
				return s.RGBA(15, 23, 42, 0.58)
			}
			return SubtleIconColor(dark)
		}
		ui.Show(parts.Open, func() {
			themeLineIcon(colors, line.ChevronUp(), 12.5, 1.9, chevronColor)
		}, func() {
			themeLineIcon(colors, line.ChevronDown(), 12.5, 1.9, chevronColor)
		})
	})

	parts.Popup(func(panel ui.Element) {
		panel.Label(handle.menuLabel)
		if cfg.menuOpen != nil {
			cfg.menuOpen()
		}
		if cfg.menuClose != nil {
			ui.OnCleanup(func() {
				if cfg.open == nil || !cfg.open.Peek() {
					cfg.menuClose()
				}
			})
		}
		menuW := cfg.menuMinW
		if parts.Trigger.Valid() {
			if bw := parts.Trigger.Bounds().W; bw > menuW {
				menuW = bw
			}
		}
		if menuW > 340 {
			menuW = 340
		}
		var tvItem func(string, ui.Element, func())
		if cfg.tv.Popup != nil && cfg.open != nil {
			tvItem = cfg.tv.Popup(cfg.open)
			if tvItem != nil {
				menuW = max(menuW, 340)
			}
		}
		StylePopoverPanel(panel, colors, menuW).Style(s.Gap(2), s.Overflow(s.Scroll))
		rowHeight := float32(38)
		if cfg.menuRow != nil {
			rowHeight = 50
		} else if cfg.menuSecondary != nil {
			rowHeight = 48
		}
		fontSize := float32(13.5)
		if tvItem != nil {
			rowHeight = 60
			fontSize = BigScreenLayoutTokens(0).Type.Control
		}
		renderItem := func(raw string) {
			val := raw
			lbl := name(val)
			isSel := func() bool {
				return selected.Get() == val
			}
			row := parts.Item(val)
			if tvItem != nil {
				tvItem("option:"+val, row, func() {
					if selected.Peek() != val {
						selected.Set(val)
						if handle.onChange != nil {
							handle.onChange()
						}
					}
				})
				row.Style(s.Dynamic(func() s.Attr { return BigScreenFocusPillAttr(colors(), BigScreenLayoutTokens(0)) }))
			}
			row.Label(lbl).
				Style(
					s.Direction(s.Horizontal),
					s.Width(s.Fill),
					s.Height(rowHeight),
					s.MinHeight(rowHeight),
					s.Padding(0, 12),
					s.Radius(11),
					s.Align(s.Center),
					s.Justify(s.SpaceBetween),
					s.Gap(10),
					s.NoShrink(true),
					s.Cursor(s.CursorPointer),
					ui.Animate(RowTransition),
					s.Dynamic(func() s.Attr {
						sc := colors()
						if isSel() {
							if sc.Dark {
								return s.Of(
									s.Background(s.RGBA(255, 255, 255, 0.11)),
									s.TextColor(sc.TextPrimary),
									s.Focused(s.Background(s.RGBA(255, 255, 255, 0.17)), s.Scale(1.02)),
								)
							}
							return s.Of(
								s.Background(s.RGBA(15, 23, 42, 0.07)),
								s.TextColor(sc.TextPrimary),
								s.Focused(s.Background(s.RGBA(15, 23, 42, 0.11)), s.Scale(1.02)),
							)
						}
						return s.Of(
							s.Background(s.Transparent),
							s.TextColor(sc.TextSecondary),
							s.Hover(s.Background(sc.HoverBg), s.TextColor(sc.TextPrimary)),
							s.Focused(s.Background(sc.HoverBg), s.TextColor(sc.TextPrimary), s.Scale(1.02)),
						)
					}),
				).Children(func() {
				check := func() {
					ui.Show(isSel, func() {
						themeLineIcon(colors, line.Check(), 14, 2.2, func(bool) s.Color { return colors().Brand })
					})
				}
				if cfg.menuRow != nil {
					cfg.menuRow(val, lbl)
				} else {
					ui.Text(lbl).
						Role(ui.RoleNone).
						Style(
							s.Grow(1),
							s.MinWidth(0),
							s.FontSize(fontSize),
							s.SingleLine(true),
							s.Ellipsis("…"),
							s.TextAlign(s.Start),
							s.Dynamic(func() s.Attr {
								if isSel() {
									return s.FontWeight(s.Semibold)
								}
								return s.FontWeight(s.Medium)
							}),
						)
					if cfg.menuDetail != nil {
						renderDetail := func(detail func(string) string) {
							ui.Text(func() string { return detail(val) }).Style(
								s.NoShrink(true), s.FontSize(12.5), s.SingleLine(true), s.TextAlign(s.End),
								s.Dynamic(func() s.Attr { return s.TextColor(colors().TextSecondary) }),
							)
						}
						if cfg.menuSecondary != nil {
							ui.Box().Style(s.Direction(s.Vertical), s.Align(s.End), s.NoShrink(true)).Children(func() {
								renderDetail(cfg.menuDetail)
								renderDetail(cfg.menuSecondary)
							})
						} else {
							renderDetail(cfg.menuDetail)
						}
					}
				}
				if cfg.menuRow != nil || cfg.menuDetail != nil {
					ui.Box().Role(ui.RoleNone).Style(s.Width(14), s.NoShrink(true)).Children(check)
				} else {
					check()
				}
			})
		}
		if _, isStatic := any(options).([]string); isStatic {
			for _, raw := range readStringList(options) {
				renderItem(raw)
			}
		} else {
			ui.For(func() []string { return readStringList(options) }, func(v string) string { return v }, renderItem)
		}
	})

	return handle
}
