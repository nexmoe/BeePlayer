package welcome

import (
	"fmt"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/ui/studio"
)

const (
	// Responsive viewport breakpoints (in DIPs).
	CompactBreakpoint float32 = 680
	MediumBreakpoint  float32 = 960

	// Compact / phone chrome metrics (in DIPs).
	CompactPagePadX float32 = 16
	BottomNavHeight float32 = 58
)

type welcomeLayoutMode int

const (
	layoutWide welcomeLayoutMode = iota
	layoutMedium
	layoutCompact
)

func layoutModeForWidth(width float32) welcomeLayoutMode {
	// Unmeasured frames (width == 0) default to desktop/wide so tests and first-frame
	// builds never regress to mobile chrome.
	if width <= 0 || width >= MediumBreakpoint {
		return layoutWide
	}
	if width < CompactBreakpoint {
		return layoutCompact
	}
	return layoutMedium
}

func viewportSize() ui.Size {
	c := ui.Current()
	if c == nil {
		return ui.Size{}
	}
	return c.Size().Get()
}

func viewportWidth() float32 {
	return viewportSize().Width
}

func viewportWidthPeek() float32 {
	c := ui.Current()
	if c == nil {
		return 0
	}
	return c.Size().Peek().Width
}

func viewportSafeArea() ui.Insets {
	c := ui.Current()
	if c == nil {
		return ui.Insets{}
	}
	return c.SafeArea().Get()
}

func currentLayoutMode() welcomeLayoutMode {
	return layoutModeForWidth(viewportWidth())
}

func isCompactLayout() bool {
	return currentLayoutMode() == layoutCompact
}

func currentPagePadX() float32 {
	if isCompactLayout() {
		return CompactPagePadX
	}
	return PagePadX
}

func currentRailWidth() float32 {
	if isCompactLayout() {
		return 0
	}
	return SidebarRailWidth
}

func bottomNavTotalHeight() float32 {
	if !isCompactLayout() {
		return 0
	}
	return BottomNavHeight + viewportSafeArea().Bottom
}

func clampedModalWidth(desktopWidth float32) float32 {
	vw := viewportWidth()
	if vw <= 0 {
		return desktopWidth
	}
	maxW := vw - 24
	if maxW < desktopWidth {
		if maxW < 240 {
			return max(vw-16, 200)
		}
		return maxW
	}
	return desktopWidth
}

func clampedModalMaxHeight(desktopMaxH float32) float32 {
	vh := viewportSize().Height
	if vh <= 0 {
		return desktopMaxH
	}
	maxH := vh - 32
	if maxH < desktopMaxH {
		if maxH < 240 {
			return max(vh-16, 200)
		}
		return maxH
	}
	return desktopMaxH
}

// spotlightCardMetrics returns (activeW, inactiveW, cardH) for Home Hero expanding cards.
// On desktop it preserves exact 332 / desktopInactiveW / 188 DIP geometry;
// on compact widths (< 680 DIP) it clamps cleanly inside the viewport with a subtle next-card peek.
func spotlightCardMetrics(desktopInactiveW float32) (activeW, inactiveW, cardH float32) {
	if !isCompactLayout() {
		return 332, desktopInactiveW, 188
	}
	vw := viewportWidth()
	avail := vw - 2*CompactPagePadX
	activeW = min(float32(332), max(float32(220), avail-16))
	if activeW > avail && avail > 180 {
		activeW = avail
	}
	return activeW, 104, 166
}

func shelfCardWidth(desktopW, minCompactW, peekMargin float32) float32 {
	if !isCompactLayout() {
		return desktopW
	}
	vw := viewportWidth()
	avail := vw - 2*CompactPagePadX - peekMargin
	if avail < minCompactW {
		avail = minCompactW
	}
	if avail < desktopW {
		return avail
	}
	return desktopW
}

func effectiveShelfStepPx(desktopStep float32) float32 {
	vw := viewportWidthPeek()
	if layoutModeForWidth(vw) != layoutCompact {
		return desktopStep
	}
	return min(desktopStep, max(float32(200), vw*0.75))
}

// renderWelcomeBottomNavBar renders the compact/phone Cupertino + Kubai 5-item bottom
// navigation bar (Home, Library, Sources, Downloads, Settings) with safe-area bottom inset,
// reusing the desktop rail icons, active highlight, scan status indicator, and downloads badge.
func (w *WelcomeWindow) renderWelcomeBottomNavBar(
	colors func() studio.Colors,
	isImmersive func() bool,
) {
	palette := func() railPalette {
		sc := colors()
		pal := resolveRailPalette(sc)
		if isImmersive != nil && isImmersive() {
			if sc.Dark {
				pal.bg = sc.Canvas.Alpha(0.94)
				pal.divider = s.RGBA(255, 255, 255, 0.12)
				pal.selectedBg = s.RGBA(255, 255, 255, 0.14)
			} else {
				pal.bg = sc.Canvas.Alpha(0.96)
				pal.divider = s.RGBA(15, 23, 42, 0.10)
				pal.selectedBg = s.RGBA(15, 23, 42, 0.08)
			}
		}
		return pal
	}

	type bottomNavSpec struct {
		id             string
		label          string
		shortLabel     string
		icons          railIconPair
		active         func() bool
		onClick        func()
		indicatorColor func(railPalette) (s.Color, bool)
		indicatorPulse func() bool
		renderBadge    func()
	}

	items := []bottomNavSpec{
		{
			id:         NavHome,
			label:      i18n.T("welcome.nav.home"),
			shortLabel: i18n.T("welcome.nav.home"),
			icons:      builtinRailIconPair(NavHome),
			active:     func() bool { return w.isRailNavActive(NavHome) },
			onClick:    func() { w.SelectNav(NavHome) },
		},
		{
			id:         NavAllMedia,
			label:      i18n.T("welcome.group.library"),
			shortLabel: i18n.T("welcome.group.library"),
			icons:      builtinRailIconPair(NavAllMedia),
			active:     func() bool { return w.isRailNavActive(NavAllMedia) },
			onClick:    func() { w.SelectNav(NavAllMedia) },
		},
		{
			id:         NavSources,
			label:      i18n.T("welcome.group.sources"),
			shortLabel: i18n.T("welcome.group.sources"),
			icons:      builtinRailIconPair(NavSources),
			active:     func() bool { return w.isRailNavActive(NavSources) },
			onClick:    func() { w.SelectNav(NavSources) },
			indicatorColor: func(pal railPalette) (s.Color, bool) {
				_ = w.dataRev.Get()
				var hasErr bool
				for _, src := range w.sources() {
					if src.Status == SourceScanning {
						return pal.statusActive, true
					}
					if src.Status == SourceError {
						hasErr = true
					}
				}
				if hasErr {
					return pal.indicatorRed, true
				}
				return s.Color{}, false
			},
			indicatorPulse: func() bool {
				_ = w.dataRev.Get()
				for _, src := range w.sources() {
					if src.Status == SourceScanning {
						return true
					}
				}
				return false
			},
		},
		{
			id:         NavDownloads,
			label:      i18n.T("welcome.nav.downloads"),
			shortLabel: i18n.T("welcome.nav.downloads"),
			icons:      builtinRailIconPair(NavDownloads),
			active:     func() bool { return w.isRailNavActive(NavDownloads) },
			onClick:    func() { w.SelectNav(NavDownloads) },
			renderBadge: func() {
				ui.Dynamic(func() {
					_ = w.dataRev.Get()
					if w.deps.Downloads != nil {
						if active := w.deps.Downloads.ActiveCount(); active > 0 {
							renderRailCornerBadge("Active Downloads Badge", fmt.Sprintf("%d", active), "danger", colors)
						}
					}
				})
			},
		},
		{
			id:         "settings",
			label:      i18n.T("welcome.footer.settings"),
			shortLabel: i18n.T("welcome.footer.settings"),
			icons:      builtinRailIconPair("settings"),
			active:     func() bool { return false },
			onClick:    w.triggerSettings,
		},
	}

	ui.Row().
		Label("Welcome Bottom Nav").
		Style(
			s.Position(s.Relative),
			s.ZIndex(5),
			s.Width(s.Fill),
			s.NoShrink(true),
			s.Align(s.Center),
			s.Justify(s.SpaceAround),
			s.Gap(2),
			s.BorderWidth(1, 0, 0, 0),
			s.Dynamic(func() s.Attr {
				pal := palette()
				safe := viewportSafeArea()
				return s.Of(
					s.Height(BottomNavHeight+safe.Bottom),
					s.Padding(6, 8, 6+safe.Bottom, 8),
					s.Background(pal.bg),
					s.BorderColor(pal.divider),
				)
			}),
		).Children(func() {
		for _, spec := range items {
			it := spec
			isActive := func() bool { return it.active != nil && it.active() }
			ui.ButtonBase().
				Label(it.label).
				OnClick(it.onClick).
				Style(
					s.Position(s.Relative),
					s.Grow(1),
					s.Width(0),
					s.MinWidth(0),
					s.Height(46),
					s.Direction(s.Vertical),
					s.Align(s.Center),
					s.Justify(s.Center),
					s.Gap(2),
					s.Radius(12),
					s.Cursor(s.CursorPointer),
					ui.Animate(railIconColorTransition),
					s.Dynamic(func() s.Attr {
						pal := palette()
						if isActive() {
							return s.Of(
								s.Background(s.Transparent),
								s.TextColor(pal.iconActive),
							)
						}
						return s.Of(
							s.Background(s.Transparent),
							s.TextColor(pal.iconInactive),
							s.Hover(s.Background(pal.hoverBg), s.TextColor(pal.iconActive)),
						)
					}),
				).Children(func() {
				// Icon pill slot with active Cupertino + Kubai highlight
				ui.Box().
					Role(ui.RoleNone).
					Style(
						s.Position(s.Relative),
						s.Width(44),
						s.Height(28),
						s.Radius(14),
						s.Align(s.Center),
						s.Justify(s.Center),
						ui.Animate(railIconColorTransition),
						s.Dynamic(func() s.Attr {
							pal := palette()
							if isActive() {
								return s.Background(pal.selectedBg)
							}
							return s.Background(s.Transparent)
						}),
					).Children(func() {
					ui.Icon(func() *ui.SVG {
						if isActive() {
							return it.icons.active
						}
						return it.icons.inactive
					}).
						Role(ui.RoleNone).
						Label("Bottom Nav Icon "+it.id).
						Style(
							s.Width(19),
							s.Height(19),
							s.NoShrink(true),
						)

					if it.indicatorColor != nil {
						ui.Show(func() bool {
							_, ok := it.indicatorColor(palette())
							return ok
						}, func() {
							ui.Box().
								Role(ui.RoleNone).
								Label("Bottom Nav Indicator "+it.id).
								PassThrough(true).
								Style(
									s.Position(s.Absolute),
									s.Top(3),
									s.Right(7),
									s.Width(7),
									s.Height(7),
									s.Align(s.Center),
									s.Justify(s.Center),
								).Children(func() {
								ui.Show(func() bool {
									return it.indicatorPulse != nil && it.indicatorPulse()
								}, func() {
									renderPulsingDot(7, func() s.Color {
										c, _ := it.indicatorColor(palette())
										return c
									})
								}, func() {
									ui.Box().
										Role(ui.RoleNone).
										Style(
											s.Width(7),
											s.Height(7),
											s.Radius(3.5),
											s.Dynamic(func() s.Attr {
												c, _ := it.indicatorColor(palette())
												return s.Background(c)
											}),
										)
								})
							})
						})
					}

					if it.renderBadge != nil {
						ui.Box().
							Role(ui.RoleNone).
							PassThrough(true).
							Style(
								s.Position(s.Absolute),
								s.Top(-2),
								s.Right(2),
							).Children(it.renderBadge)
					}
				})

				ui.Text(it.shortLabel).
					Role(ui.RoleNone).
					Label("Bottom Nav Label "+it.id).
					Style(
						s.Width(s.Fill),
						s.Padding(0, 2),
						s.FontSize(10),
						s.LineHeight(1.2),
						s.SingleLine(true),
						s.Ellipsis("…"),
						s.TextAlign(s.Center),
						s.Dynamic(func() s.Attr {
							if isActive() {
								return s.FontWeight(s.Semibold)
							}
							return s.FontWeight(s.Medium)
						}),
					)
			})
		}
	})
}

func (w *WelcomeWindow) renderCompactAboutHeaderBtn(colors func() studio.Colors, isImmersive func() bool) {
	aboutLabel := i18n.T("settings.about.title")
	if aboutLabel == "" || aboutLabel == "settings.about.title" {
		aboutLabel = welcomeText("About", "关于")
	}
	ui.ButtonBase().
		Label(aboutLabel).
		Tooltip(aboutLabel).
		OnClick(func() { w.SelectNav(NavAbout) }).
		Style(minimalHeaderIconBtnStyle(colors, isImmersive)).
		Children(func() {
			welcomeLineIcon("info", 15, 1.85, func(dark bool) s.Color {
				if isImmersive != nil && isImmersive() && dark {
					return s.RGBA(255, 255, 255, 0.88)
				}
				return studio.MutedIconColor(dark)
			})
		})
}
