package studio

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/kubai087/kubai-icons/packages/mygo/line"
)

// SidebarOptions configures the Kubai Studio left sidebar rail.
type SidebarOptions struct {
	Label       string
	ScrollLabel string
	Header      func()
	Search      func()
	Footer      func()
	// Embedded configures the sidebar as a secondary (Layer 2) sidebar inside a
	// host window whose outer chrome already owns the leftmost traffic lights
	// (e.g. WelcomeWindow's 80 DIP icon rail). It adds a 1 DIP left separator
	// border, replaces the traffic-light spacer with a HeaderBar-aligned top bar,
	// and uses balanced 14 DIP horizontal padding.
	Embedded             bool
	EmbeddedTitle        func() string
	EmbeddedHeaderHeight func() float32
	// CustomWindowControls aligns the top spacer with BeePlayer's custom Windows
	// titlebar chrome (20 DIP top margin) instead of macOS traffic lights.
	CustomWindowControls bool
	// Width overrides the default 236 DIP sidebar width reactively (e.g. 300 DIP in Big Screen mode).
	Width func() float32
}

const embeddedSidebarPadX float32 = 14

// SidebarContainer renders the pixel-aligned Kubai Studio left sidebar rail
// with macOS traffic-light draggable spacing (or HeaderBar-aligned embedded chrome),
// optional search slot, scrollable nav body, and optional sticky footer.
func SidebarContainer(titleBar ui.Reader[ui.TitleBar], colors func() Colors, opts SidebarOptions, body func()) {
	readTB := func() ui.TitleBar {
		if titleBar == nil {
			return ui.TitleBar{}
		}
		return titleBar.Get()
	}
	outerPadX := func() float32 {
		if opts.Embedded {
			return embeddedSidebarPadX
		}
		return SidebarOuterPadLeft(readTB())
	}

	col := ui.Column().Style(
		s.Height(s.Fill),
		s.MinHeight(0),
		s.NoShrink(true),
		s.Dynamic(func() s.Attr {
			sc := colors()
			w := SidebarWidth
			if opts.Width != nil {
				if custom := opts.Width(); custom > 0 {
					w = custom
				}
			}
			if opts.Embedded {
				divider := s.RGBA(0, 0, 0, 0.06)
				if sc.Dark {
					divider = s.RGBA(255, 255, 255, 0.07)
				}
				return s.Of(
					s.Width(w),
					s.Background(sc.Appearance.Background("sidebar", sc.Canvas)),
					s.Radius(sc.Appearance.Radius("sidebar", 0)),
					s.BorderWidth(0, 1, 0, 0),
					s.BorderColor(divider),
				)
			}
			return s.Of(
				s.Width(w),
				s.Background(sc.Appearance.Background("sidebar", sc.SidebarBg)),
				s.Radius(sc.Appearance.Radius("sidebar", 0)),
				s.BorderWidth(0, 1, 0, 0),
				s.BorderColor(sc.SidebarBorder),
			)
		}),
	)
	if opts.Label != "" {
		col.Label(opts.Label)
	}
	col.Children(func() {
		if opts.Embedded {
			// Draggable top margin vertically centering the 36 DIP frosted pill search
			// input with Welcome's 40 DIP header row (Y=30..66 on macOS; Y=22..58 on
			// Windows with custom window controls; below tb.Bottom for native right controls).
			ui.Box().
				DragWindow().
				Label("Embedded Sidebar Header").
				Style(
					s.Width(s.Fill),
					s.NoShrink(true),
					s.Dynamic(func() s.Attr {
						if opts.EmbeddedHeaderHeight != nil {
							return s.Height(opts.EmbeddedHeaderHeight())
						}
						topPad, rowH := EmbeddedRailHeaderMetrics(readTB(), opts.CustomWindowControls)
						return s.Height(topPad + (rowH-36)/2)
					}),
				)
		} else {
			// Draggable top spacer clearing left-side window controls (macOS traffic lights).
			// On Windows/Linux with custom or right-side caption buttons (Left == 0), avoid
			// leaving an oversized traffic-light gap above the left sidebar.
			ui.Box().DragWindow().Style(s.Dynamic(func() s.Attr {
				tb := readTB()
				if opts.CustomWindowControls || (tb.Left <= 0 && tb.Right > 0) {
					return s.Of(s.Width(s.Fill), s.Height(DefaultControlsLeft), s.NoShrink(true))
				}
				top := max(tb.Bottom, float32(28))
				return s.Of(s.Width(s.Fill), s.Height(top+SidebarTopGap), s.NoShrink(true))
			}))
		}

		if opts.Header != nil {
			ui.Box().DragWindow().Style(
				s.Width(s.Fill),
				s.NoShrink(true),
				s.Dynamic(func() s.Attr {
					padX := outerPadX()
					return s.Padding(0, padX, 18, padX)
				}),
			).Children(opts.Header)
		}

		if opts.Search != nil {
			searchBottom := float32(12)
			if opts.Header != nil {
				searchBottom = 14
			} else if opts.Embedded {
				searchBottom = 14
			}
			ui.Box().Style(
				s.Width(s.Fill),
				s.NoShrink(true),
				s.Dynamic(func() s.Attr {
					padX := outerPadX()
					return s.Padding(0, padX, searchBottom, padX)
				}),
			).Children(opts.Search)
		}

		sv := ui.ScrollView().Style(
			s.Grow(1),
			s.MinHeight(0),
			s.Width(s.Fill),
		)
		if opts.ScrollLabel != "" {
			sv.Label(opts.ScrollLabel)
		}
		sv.Children(func() {
			ui.Column().Style(
				s.Width(s.Fill),
				s.Gap(2),
				s.Dynamic(func() s.Attr {
					padX := outerPadX()
					return s.Padding(0, padX, 16, padX)
				}),
			).Children(func() {
				if body != nil {
					body()
				}
			})
		})

		if opts.Footer != nil {
			ui.Column().Style(
				s.Width(s.Fill),
				s.NoShrink(true),
				s.Gap(2),
				s.Dynamic(func() s.Attr {
					sc := colors()
					padX := outerPadX()
					return s.Of(
						s.BorderWidth(1, 0, 0, 0),
						s.BorderColor(sc.Hairline),
						s.Padding(10, padX, 12, padX),
					)
				}),
			).Children(opts.Footer)
		}
	})
}

// PillSearchFieldOptions configures PillSearchField, BeePlayer's unified borderless
// capsule search input modeled directly after the Home header search box.
type PillSearchFieldOptions struct {
	Label       string
	Placeholder string
	IconLabel   string
	ClearLabel  string
	OnClear     func()
	OnSubmit    func()
	SubmitLabel string
	ExtraStyle  s.Attr
}

// PillSearchField renders BeePlayer's canonical Home-style borderless capsule search input
// (36 DIP height, 18 DIP radius, zero border, muted fill, 13.5 DIP leading search icon,
// and circular clear button).
func PillSearchField(query *ui.Signal[string], colors func() Colors, opts PillSearchFieldOptions) *ui.TextInputElement {
	inp := ui.TextInput(query).
		Search().
		Placeholder(opts.Placeholder).
		OnTextKey(func(k ui.TextKey) bool {
			if k.Key != ui.KeyEscape || k.Mods != 0 || k.Text() == "" {
				return false
			}
			k.SetText("")
			if opts.OnClear != nil {
				opts.OnClear()
			}
			return true
		})
	if opts.Label != "" {
		inp.Label(opts.Label)
	}
	if opts.OnSubmit != nil {
		inp.OnSubmit(opts.OnSubmit)
	}

	inp.Style(
		s.Height(36),
		s.MinHeight(36),
		s.Padding(4, 30, 4, 34),
		s.Radius(18),
		s.BorderWidth(0),
		s.FontSize(12.5),
		s.Dynamic(func() s.Attr {
			sc := colors()
			bg, hover, active := PillSurfaceColors(sc)
			return s.Of(
				s.Background(bg),
				s.TextColor(sc.TextPrimary),
				s.Hover(s.Background(hover)),
				s.Focused(s.Background(active)),
				searchAppearance(sc, 36, 12.5, 34),
			)
		}),
		opts.ExtraStyle,
	)

	clearLabel := opts.ClearLabel
	if clearLabel == "" {
		clearLabel = "Clear Search"
	}

	inp.Children(func() {
		showSubmit := opts.OnSubmit != nil && opts.SubmitLabel != ""
		iconBox := ui.Box().
			Role(ui.RoleNone).
			PassThrough(!showSubmit).
			Style(
				s.Position(s.Absolute),
				s.Top(0),
				s.Bottom(0),
				s.Left(11),
				s.Width(16),
				s.Align(s.Center),
				s.Justify(s.Center),
			)
		if opts.IconLabel != "" {
			iconBox.Label(opts.IconLabel)
		}
		iconBox.Children(func() {
			renderIcon := func() { themeLineIcon(colors, line.Search(), 13.5, 1.8, SubtleIconColor) }
			if showSubmit {
				ui.ButtonBase().Label(opts.SubmitLabel).Tooltip(opts.SubmitLabel).OnClick(opts.OnSubmit).
					Style(s.Width(24), s.Height(28), s.NoShrink(true), s.Radius(12),
						s.Align(s.Center), s.Justify(s.Center), s.Cursor(s.CursorPointer),
						s.Dynamic(func() s.Attr { return s.Hover(s.Background(colors().HoverBg)) }),
					).Children(renderIcon)
				return
			}
			renderIcon()
		})

		ui.Show(func() bool { return query.Get() != "" }, func() {
			ui.Box().Style(
				s.Position(s.Absolute),
				s.Top(0),
				s.Bottom(0),
				s.Right(7),
				s.Justify(s.Center),
			).Children(func() {
				ui.ButtonBase().
					Label(clearLabel).
					OnClick(func() {
						query.Set("")
						if opts.OnClear != nil {
							opts.OnClear()
						}
						inp.Focus()
					}).
					Style(
						s.Width(18),
						s.Height(18),
						s.Radius(9),
						s.Align(s.Center),
						s.Justify(s.Center),
						s.Cursor(s.CursorPointer),
						s.Dynamic(func() s.Attr {
							return s.Hover(s.Background(colors().HoverBg))
						}),
					).Children(func() {
					themeLineIcon(colors, line.X(), 12, 1.85, SubtleIconColor)
				})
			})
		})
	})

	return inp
}

// SearchFieldOptions configures SidebarSearchField.
type SearchFieldOptions struct {
	Label       string
	Placeholder string
	IconLabel   string
	ClearLabel  string
	OnClear     func()
}

// SidebarSearchField renders a Home-style borderless capsule search input whose outer edges
// align with the macOS red traffic light and all sidebar nav pills, and whose 20x20 icon slot
// and text rail match every sidebar navigation row identically.
func SidebarSearchField(query *ui.Signal[string], colors func() Colors, opts SearchFieldOptions) *ui.TextInputElement {
	const (
		searchIconLeft    = SidebarInnerPadX
		searchTextPadLeft = searchIconLeft + SidebarIconBoxSize + SidebarIconGap
	)

	inp := ui.TextInput(query).
		Search().
		Placeholder(opts.Placeholder).
		OnTextKey(func(k ui.TextKey) bool {
			if k.Key != ui.KeyEscape || k.Mods != 0 || k.Text() == "" {
				return false
			}
			k.SetText("")
			if opts.OnClear != nil {
				opts.OnClear()
			}
			return true
		})
	if opts.Label != "" {
		inp.Label(opts.Label)
	}

	inp.Style(
		s.Width(s.Fill),
		s.Height(36),
		s.MinHeight(36),
		s.Padding(4, 30, 4, searchTextPadLeft),
		s.Radius(18),
		s.BorderWidth(0),
		s.FontSize(12.5),
		s.Dynamic(func() s.Attr {
			sc := colors()
			bg, hover, active := PillSurfaceColors(sc)
			return s.Of(
				s.Background(bg),
				s.TextColor(sc.TextPrimary),
				s.Hover(s.Background(hover)),
				s.Focused(s.Background(active)),
				searchAppearance(sc, 36, 12.5, searchTextPadLeft),
			)
		}),
	)

	iconLabel := opts.IconLabel
	if iconLabel == "" {
		iconLabel = "Sidebar Search Icon"
	}
	clearLabel := opts.ClearLabel
	if clearLabel == "" {
		clearLabel = "Clear Search"
	}

	inp.Children(func() {
		ui.Box().
			Role(ui.RoleNone).
			Label(iconLabel).
			PassThrough(true).
			Style(
				s.Position(s.Absolute),
				s.Top(0),
				s.Bottom(0),
				s.Left(searchIconLeft),
				s.Width(SidebarIconBoxSize),
				s.Align(s.Center),
				s.Justify(s.Center),
			).Children(func() {
			themeLineIcon(colors, line.Search(), 13.5, 1.8, SubtleIconColor)
		})

		ui.Show(func() bool { return query.Get() != "" }, func() {
			ui.Box().Style(
				s.Position(s.Absolute),
				s.Top(0),
				s.Bottom(0),
				s.Right(7),
				s.Justify(s.Center),
			).Children(func() {
				ui.ButtonBase().
					Label(clearLabel).
					OnClick(func() {
						query.Set("")
						if opts.OnClear != nil {
							opts.OnClear()
						}
						inp.Focus()
					}).
					Style(
						s.Width(18),
						s.Height(18),
						s.Radius(9),
						s.Align(s.Center),
						s.Justify(s.Center),
						s.Cursor(s.CursorPointer),
						s.Dynamic(func() s.Attr {
							return s.Hover(s.Background(colors().HoverBg))
						}),
					).Children(func() {
					themeLineIcon(colors, line.X(), 12, 1.85, SubtleIconColor)
				})
			})
		})
	})

	return inp
}

// SidebarGroupHeader renders a calm static macOS-style section label aligned
// to the sidebar's inner icon rail (SidebarOuterPadLeft(tb) + SidebarInnerPadX).
// If trailing is non-nil, it is placed flush-right inside the group header row.
func SidebarGroupHeader(title string, first bool, colors func() Colors, trailing func()) {
	topPad := float32(14)
	if first {
		topPad = 4
	}
	if trailing == nil {
		ui.Box().
			Role(ui.RoleNone).
			Label("Sidebar Group "+title).
			Style(
				s.Width(s.Fill),
				s.Padding(topPad, SidebarInnerPadX, 4, SidebarInnerPadX),
			).Children(func() {
			ui.Text(title).
				Label("Sidebar Group Label "+title).
				Style(
					s.FontSize(11),
					s.FontWeight(s.Semibold),
					s.LetterSpacing(0.2),
					s.SingleLine(true),
					s.Dynamic(func() s.Attr {
						return s.TextColor(colors().TextMuted)
					}),
				)
		})
		return
	}

	ui.Row().
		Role(ui.RoleNone).
		Label("Sidebar Group "+title).
		Style(
			s.Width(s.Fill),
			s.Align(s.Center),
			s.Padding(topPad, SidebarInnerPadX, 4, SidebarInnerPadX),
			s.Gap(6),
		).Children(func() {
		ui.Text(title).
			Label("Sidebar Group Label "+title).
			Style(
				s.Grow(1),
				s.MinWidth(0),
				s.FontSize(11),
				s.FontWeight(s.Semibold),
				s.LetterSpacing(0.2),
				s.SingleLine(true),
				s.Dynamic(func() s.Attr {
					return s.TextColor(colors().TextMuted)
				}),
			)
		trailing()
	})
}

// NavRowOptions configures a Kubai Studio sidebar navigation row.
type NavRowOptions struct {
	ID         string
	Label      string
	Title      string
	Tooltip    string
	Selected   func() bool
	OnClick    func()
	RenderIcon func(hovered func() bool) ui.Element
	Trailing   func()
	// Soft matches Welcome's borderless frosted sidebar selection/hover palette.
	Soft bool
	// BigScreen enables 10-foot row sizing, typography, and focus visuals.
	BigScreen func() bool
}

// SidebarNavRow renders one calm Kubai sidebar navigation pill sharing the exact outer box,
// inner icon slot (20x20), and label rail of SidebarSearchField.
func SidebarNavRow(opts NavRowOptions, colors func() Colors) ui.Element {
	return sidebarNavRow(opts, colors, nil, nil)
}

func sidebarNavRow(opts NavRowOptions, colors func() Colors, highlighted func() bool, onFocus func(bool)) ui.Element {
	var rowHovered bool
	var iconEl ui.Element

	ariaLabel := opts.Label
	if ariaLabel == "" {
		ariaLabel = opts.Title
	}

	rowH := float32(33)
	rowR := sidebarNavRadius
	if opts.Soft {
		rowH = 36
	}
	isBig := func() bool { return opts.BigScreen != nil && opts.BigScreen() }

	btn := ui.ButtonBase().
		Label(ariaLabel).
		OnClick(func() {
			if opts.OnClick != nil {
				opts.OnClick()
			}
		}).
		Style(
			s.Width(s.Fill),
			s.Padding(0, SidebarInnerPadX, 0, SidebarInnerPadX),
			s.Radius(rowR),
			s.Align(s.Center),
			s.Justify(s.Start),
			s.Gap(SidebarIconGap),
			s.Cursor(s.CursorPointer),
			s.Dynamic(func() s.Attr {
				if isBig() {
					return ui.Animate(NavTransition)
				}
				a := colors().Appearance
				return s.Of(
					s.Radius(a.Radius("sidebar", rowR)),
					s.PaddingX(a.Padding("sidebar", SidebarInnerPadX)),
					s.Gap(a.Spacing(SidebarIconGap)),
					ui.Animate(a.Transition(NavTransition)),
				)
			}),
			s.Dynamic(func() s.Attr {
				sc := colors()
				big := isBig()
				h := sc.Appearance.Height(rowH)
				if !big {
					sc.TextPrimary = sc.Appearance.Foreground("sidebar", sc.TextPrimary)
					sc.TextSecondary = sc.Appearance.Foreground("sidebar", sc.TextSecondary)
				}
				var focusAttr s.Attr
				if big {
					tk := BigScreenLayoutTokens(0)
					h = 50
					focusAttr = BigScreenFocusPillAttr(sc, tk)
				}
				selected := opts.Selected != nil && opts.Selected()
				if highlighted != nil {
					if selected || highlighted() {
						return s.Of(s.Height(h), s.TextColor(sc.TextPrimary), focusAttr)
					}
					return s.Of(s.Height(h), s.TextColor(sc.TextSecondary), focusAttr)
				}

				if selected {
					return s.Of(
						s.Height(h),
						s.Background(sidebarNavHighlightColor(sc, opts.Soft, true)),
						s.TextColor(sc.TextPrimary),
						focusAttr,
					)
				}
				return s.Of(
					s.Height(h),
					s.Background(s.Transparent),
					s.TextColor(sc.TextSecondary),
					s.Hover(s.Background(sidebarNavHighlightColor(sc, opts.Soft, false)), s.TextColor(sc.TextPrimary)),
					focusAttr,
				)
			}),
		)

	if opts.Tooltip != "" {
		btn.Tooltip(opts.Tooltip)
	}

	btn.OnHover(func(in bool) {
		rowHovered = in
		if iconEl.Valid() {
			iconEl.Repaint()
		}
	})
	if onFocus != nil {
		btn.OnFocus(onFocus)
	}

	btn.Children(func() {
		if opts.RenderIcon != nil {
			iconEl = opts.RenderIcon(func() bool { return rowHovered })
			if iconEl.Valid() && opts.ID != "" {
				iconEl.Role(ui.RoleNone).Label("Sidebar Icon " + opts.ID)
			}
		}
		lbl := ui.Text(opts.Title).
			Role(ui.RoleNone).
			Style(
				s.Grow(1),
				s.MinWidth(0),
				s.SingleLine(true),
				s.Ellipsis("…"),
				s.Dynamic(func() s.Attr {
					fs := float32(13)
					if isBig() {
						fs = BigScreenLayoutTokens(0).Type.Control
					}
					if opts.Selected != nil && opts.Selected() {
						return s.Of(s.FontSize(fs), s.FontWeight(s.Semibold), colors().Appearance.Typography(fs))
					}
					return s.Of(s.FontSize(fs), s.FontWeight(s.Medium), colors().Appearance.Typography(fs))
				}),
			)
		if opts.ID != "" {
			lbl.Label("Sidebar Label " + opts.ID)
		}
		if opts.Trailing != nil {
			opts.Trailing()
		}
	})

	return btn
}

// HeaderBarOptions configures the right-pane draggable studio header bar.
type HeaderBarOptions struct {
	Label      string
	TitleLabel string
	Title      func() string
	Leading    func()
	Trailing   func()
	// FlushLeft aligns the header's leading edge directly to ContentPadX (28 DIP)
	// instead of the card-inner rail (ContentPadX + CardInnerRailX = 45 DIP).
	// Settings keeps the default false; Welcome enables FlushLeft so page titles
	// align flush with section headers, filter bars, and media grids beneath them.
	FlushLeft bool
	// BigScreen enables 10-foot header height, typography, and PagePadX alignment.
	BigScreen func() bool
	// MaxWidth optionally returns a maximum width (> 0) to constrain and
	// horizontally center the header's inner content column so it aligns with a
	// centered max-width reading column beneath it. Ignored when nil, <= 0, or
	// in BigScreen mode.
	MaxWidth func() float32
	// WindowControls optionally renders custom window chrome pinned to the outer
	// right edge of the header bar even when MaxWidth centers the title column.
	WindowControls func()
}

// HeaderBar renders a compact, calm draggable top header bar aligned to macOS traffic lights
// and either the right-pane card inner leading rail (ContentPadX + CardInnerRailX) or,
// when FlushLeft is true, directly to ContentPadX.
func HeaderBar(titleBar ui.Reader[ui.TitleBar], colors func() Colors, opts HeaderBarOptions) {
	readTB := func() ui.TitleBar {
		if titleBar == nil {
			return ui.TitleBar{}
		}
		return titleBar.Get()
	}
	isBig := func() bool { return opts.BigScreen != nil && opts.BigScreen() }
	readMaxWidth := func() float32 {
		if opts.MaxWidth == nil || isBig() {
			return 0
		}
		return opts.MaxWidth()
	}

	renderTitleContent := func() {
		if opts.Leading != nil {
			opts.Leading()
		}
		titleEl := ui.Text(func() string {
			if opts.Title != nil {
				return opts.Title()
			}
			return ""
		}).Style(
			s.Grow(1),
			s.MinWidth(0),
			s.LetterSpacing(-0.2),
			s.SingleLine(true),
			s.Ellipsis("…"),
			s.Dynamic(func() s.Attr {
				if isBig() {
					tk := BigScreenLayoutTokens(0)
					return s.Of(s.FontSize(tk.Settings.PageTitleFontSize), s.FontWeight(s.Bold), s.TextColor(colors().TextPrimary))
				}
				sc := colors()
				return s.Of(s.FontSize(16), s.FontWeight(s.Semibold), s.TextColor(sc.TextPrimary), sc.Appearance.Typography(16))
			}),
		)
		if opts.TitleLabel != "" {
			titleEl.Label(opts.TitleLabel)
		}
		if opts.Trailing != nil {
			ui.Row().Style(s.Align(s.Center), s.Gap(8), s.NoShrink(true)).Children(opts.Trailing)
		}
	}

	if opts.MaxWidth != nil {
		outer := ui.Column().
			DragWindow().
			Style(
				s.Width(s.Fill),
				s.NoShrink(true),
				s.Align(s.Center),
				s.Justify(s.Center),
				s.Dynamic(func() s.Attr {
					b := readTB()
					if isBig() {
						tk := BigScreenLayoutTokens(0)
						headerH := max(b.Height, tk.Chrome.HeaderHeight+12)
						return s.Of(
							s.Height(headerH),
							s.Padding(0, b.Right+tk.Settings.PadX, 0, tk.Settings.PadX),
						)
					}
					headerH := max(b.Height, float32(48))
					padRight := ContentPadX
					if readMaxWidth() <= 0 {
						padRight = b.Right + ContentPadX
					}
					return s.Of(
						s.Height(headerH),
						s.Padding(0, padRight, 0, ContentPadX),
					)
				}),
			)
		if opts.Label != "" {
			outer.Label(opts.Label)
		}
		outer.Children(func() {
			ui.Row().Style(
				s.Width(s.Fill),
				s.Align(s.Center),
				s.Gap(10),
				s.Dynamic(func() s.Attr {
					if isBig() {
						return s.Attr{}
					}
					padLeft := CardInnerRailX
					if opts.FlushLeft {
						padLeft = 0
					}
					if mw := readMaxWidth(); mw > 0 {
						return s.Of(
							s.MaxWidth(mw),
							s.Padding(0, 0, 0, padLeft),
						)
					}
					return s.Padding(0, 0, 0, padLeft)
				}),
			).Children(func() {
				renderTitleContent()
				if opts.WindowControls != nil {
					ui.Show(func() bool { return isBig() || readMaxWidth() <= 0 }, opts.WindowControls)
				}
			})
			if opts.WindowControls != nil {
				ui.Show(func() bool { return !isBig() && readMaxWidth() > 0 }, func() {
					ui.Row().Style(
						s.Position(s.Absolute),
						s.Top(0),
						s.Bottom(0),
						s.Right(0),
						s.Align(s.Center),
						s.Dynamic(func() s.Attr {
							b := readTB()
							return s.Padding(0, b.Right+ContentPadX, 0, 0)
						}),
					).Children(opts.WindowControls)
				})
			}
		})
		return
	}

	row := ui.Row().
		DragWindow().
		Style(
			s.Width(s.Fill),
			s.NoShrink(true),
			s.Align(s.Center),
			s.Gap(10),
			s.Dynamic(func() s.Attr {
				b := readTB()
				if isBig() {
					tk := BigScreenLayoutTokens(0)
					headerH := max(b.Height, tk.Chrome.HeaderHeight+12)
					return s.Of(
						s.Height(headerH),
						s.Padding(0, b.Right+tk.Settings.PadX, 0, tk.Settings.PadX),
					)
				}
				padLeft := ContentPadX + CardInnerRailX
				if opts.FlushLeft {
					padLeft = ContentPadX
				}
				headerH := max(b.Height, float32(48))
				return s.Of(
					s.Height(headerH),
					s.Padding(0, b.Right+ContentPadX, 0, padLeft),
				)
			}),
		)
	if opts.Label != "" {
		row.Label(opts.Label)
	}

	row.Children(func() {
		renderTitleContent()
		if opts.WindowControls != nil {
			opts.WindowControls()
		}
	})
}

// StudioCard renders a standard 1 DIP bordered Kubai Studio rounded card container.
func StudioCard(label string, colors func() Colors, extra s.Attr, body func()) ui.Element {
	col := ui.Column().
		Role(ui.RoleNone).
		Style(
			s.Width(s.Fill),
			s.Radius(12),
			s.BorderWidth(CardBorderWidth),
			s.Overflow(s.Clip),
			s.Dynamic(func() s.Attr {
				sc := colors()
				return s.Of(
					s.Background(sc.CardBg),
					s.BorderColor(sc.CardBorder),
				)
			}),
			extra,
			s.Dynamic(func() s.Attr { return colors().Appearance.Frame("card", 12) }),
		)
	if label != "" {
		col.Label(label)
	}
	col.Children(func() {
		if body != nil {
			body()
		}
	})
	return col
}

// SoftCardBg returns Welcome's calm borderless tonal card surface
// (#171717 on #0A0A0A dark canvas; #F5F5F5 on #FFFFFF light canvas).
func SoftCardBg(sc Colors) s.Color {
	if sc.Dark {
		return sc.CardBg
	}
	return sc.WellBg
}

// SoftCard renders a borderless rounded tonal card container matching Welcome's
// Sources, Downloads, and About views.
func SoftCard(label string, colors func() Colors, extra s.Attr, body func()) ui.Element {
	col := ui.Column().
		Role(ui.RoleNone).
		Style(
			s.Width(s.Fill),
			s.Radius(14),
			s.BorderWidth(0),
			s.Overflow(s.Clip),
			s.Dynamic(func() s.Attr {
				return s.Background(SoftCardBg(colors()))
			}),
			extra,
			s.Dynamic(func() s.Attr { return colors().Appearance.Frame("card", 14) }),
		)
	if label != "" {
		col.Label(label)
	}
	col.Children(func() {
		if body != nil {
			body()
		}
	})
	return col
}
