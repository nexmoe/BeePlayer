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
	Embedded      bool
	EmbeddedTitle func() string
	// CustomWindowControls aligns the top spacer with BeePlayer's custom Windows
	// titlebar chrome (20 DIP top margin) instead of macOS traffic lights.
	CustomWindowControls bool
}

const embeddedSidebarPadX float32 = 14

// SidebarContainer renders the pixel-aligned 236 DIP Kubai Studio left sidebar rail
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
		s.Width(SidebarWidth),
		s.Height(s.Fill),
		s.MinHeight(0),
		s.NoShrink(true),
		s.Dynamic(func() s.Attr {
			sc := colors()
			if opts.Embedded {
				divider := s.RGBA(0, 0, 0, 0.06)
				if sc.Dark {
					divider = s.RGBA(255, 255, 255, 0.07)
				}
				return s.Of(
					s.Background(sc.Canvas),
					s.BorderWidth(0, 1, 0, 0),
					s.BorderColor(divider),
				)
			}
			return s.Of(
				s.Background(sc.SidebarBg),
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
						topPad, _ := HeaderChromeInsets(readTB(), opts.CustomWindowControls, ContentPadX, ContentPadX)
						return s.Height(topPad + 2)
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
		ui.Animate(RowTransition),
		s.Dynamic(func() s.Attr {
			sc := colors()
			bg, hover, active := PillSurfaceColors(sc)
			return s.Of(
				s.Background(bg),
				s.TextColor(sc.TextPrimary),
				s.Hover(s.Background(hover)),
				s.Focused(s.Background(active)),
			)
		}),
		opts.ExtraStyle,
	)

	clearLabel := opts.ClearLabel
	if clearLabel == "" {
		clearLabel = "Clear Search"
	}

	inp.Children(func() {
		iconBox := ui.Box().
			Role(ui.RoleNone).
			PassThrough(true).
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
			LineIconView(line.Search(), 13.5, 1.8, SubtleIconColor)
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
					LineIconView(line.X(), 12, 1.85, SubtleIconColor)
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
		ui.Animate(RowTransition),
		s.Dynamic(func() s.Attr {
			sc := colors()
			bg, hover, active := PillSurfaceColors(sc)
			return s.Of(
				s.Background(bg),
				s.TextColor(sc.TextPrimary),
				s.Hover(s.Background(hover)),
				s.Focused(s.Background(active)),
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
			LineIconView(line.Search(), 13.5, 1.8, SubtleIconColor)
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
					LineIconView(line.X(), 12, 1.85, SubtleIconColor)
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
}

// SidebarNavRow renders one calm Kubai sidebar navigation pill sharing the exact outer box,
// inner icon slot (20x20), and label rail of SidebarSearchField.
func SidebarNavRow(opts NavRowOptions, colors func() Colors) ui.Element {
	return sidebarNavRow(opts, colors, nil)
}

func sidebarNavRow(opts NavRowOptions, colors func() Colors, highlighted func() bool) ui.Element {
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

	btn := ui.ButtonBase().
		Label(ariaLabel).
		OnClick(func() {
			if opts.OnClick != nil {
				opts.OnClick()
			}
		}).
		Style(
			s.Width(s.Fill),
			s.Height(rowH),
			s.Padding(0, SidebarInnerPadX, 0, SidebarInnerPadX),
			s.Radius(rowR),
			s.Align(s.Center),
			s.Justify(s.Start),
			s.Gap(SidebarIconGap),
			s.Cursor(s.CursorPointer),
			ui.Animate(NavTransition),
			s.Dynamic(func() s.Attr {
				sc := colors()
				selected := opts.Selected != nil && opts.Selected()
				if highlighted != nil {
					if selected || highlighted() {
						return s.TextColor(sc.TextPrimary)
					}
					return s.TextColor(sc.TextSecondary)
				}

				if selected {
					return s.Of(
						s.Background(sidebarNavHighlightColor(sc, opts.Soft, true)),
						s.TextColor(sc.TextPrimary),
					)
				}
				return s.Of(
					s.Background(s.Transparent),
					s.TextColor(sc.TextSecondary),
					s.Hover(s.Background(sidebarNavHighlightColor(sc, opts.Soft, false)), s.TextColor(sc.TextPrimary)),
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
				s.FontSize(13),
				s.SingleLine(true),
				s.Ellipsis("…"),
				s.Dynamic(func() s.Attr {
					if opts.Selected != nil && opts.Selected() {
						return s.FontWeight(s.Semibold)
					}
					return s.FontWeight(s.Medium)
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

	padLeft := ContentPadX + CardInnerRailX
	if opts.FlushLeft {
		padLeft = ContentPadX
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
			s.FontSize(16),
			s.FontWeight(s.Semibold),
			s.LetterSpacing(-0.2),
			s.SingleLine(true),
			s.Ellipsis("…"),
			s.Dynamic(func() s.Attr { return s.TextColor(colors().TextPrimary) }),
		)
		if opts.TitleLabel != "" {
			titleEl.Label(opts.TitleLabel)
		}
		if opts.Trailing != nil {
			ui.Row().Style(s.Align(s.Center), s.Gap(8), s.NoShrink(true)).Children(opts.Trailing)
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
