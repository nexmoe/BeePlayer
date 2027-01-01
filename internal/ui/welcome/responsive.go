package welcome

import (
	"fmt"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/platform"
	"github.com/nexmoe/BeePlayer/internal/ui/studio"
)

const (
	// Responsive viewport breakpoints (in DIPs).
	CompactBreakpoint float32 = 680
	MediumBreakpoint  float32 = 960

	// Compact / phone chrome metrics (in DIPs).
	CompactPagePadX     float32 = 16
	CompactPagePadXWide float32 = 20
	BottomNavHeight     float32 = 64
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

func viewportTitleBar() ui.TitleBar {
	c := ui.Current()
	if c == nil {
		return ui.TitleBar{}
	}
	return c.TitleBar().Get()
}

func viewportReserved() ui.Reserved {
	c := ui.Current()
	if c == nil {
		return ui.Reserved{}
	}
	return c.Reserved().Get()
}

// verticalBarEdge returns the iOS 27.1+ iPhone Duo vertical bar edge (SideLeft or SideRight)
// when the system prefers a column navigation bar rather than a bottom bar.
func verticalBarEdge() ui.Side {
	return viewportReserved().VerticalBar
}

// isRightAlignedRail reports whether the 80 DIP Cinema icon rail should dock on the
// trailing (right) edge per iPhone Duo's iOS 27.1+ Reserved.VerticalBar hint.
func isRightAlignedRail() bool {
	return !isCompactLayout() && verticalBarEdge() == ui.SideRight
}

// reservedTopOcclusionInsets inspects iPhone Duo's Reserved.Occlusions (such as the
// inner display camera cutout) and returns extra leading/trailing padding so floating
// header buttons never collide with the camera.
func reservedTopOcclusionInsets(vw float32) (extraLeft, extraRight float32) {
	if vw <= 0 {
		return 0, 0
	}
	for _, occ := range viewportReserved().Occlusions {
		if occ.W <= 0 || occ.H <= 0 || occ.Y > 72 {
			continue
		}
		if occ.X+occ.W <= vw*0.45 {
			extraLeft = max(extraLeft, occ.X+occ.W+8)
		} else if occ.X >= vw*0.55 {
			extraRight = max(extraRight, (vw-occ.X)+8)
		}
	}
	return extraLeft, extraRight
}

func currentLayoutMode() welcomeLayoutMode {
	if platform.IsTVOrBigScreen() {
		return layoutWide
	}
	if verticalBarEdge() != 0 && viewportWidth() >= 560 {
		return layoutMedium
	}
	return layoutModeForWidth(viewportWidth())
}

func isCompactLayout() bool {
	return currentLayoutMode() == layoutCompact
}

func compactPagePadXForWidth(vw float32) float32 {
	if vw >= 600 {
		return 24
	}
	if vw >= 380 {
		return CompactPagePadXWide
	}
	return CompactPagePadX
}

func currentPagePadX() float32 {
	if platform.IsTVOrBigScreen() {
		return BigScreenOverscanPadX
	}
	if isCompactLayout() {
		return compactPagePadXForWidth(viewportWidth())
	}
	return PagePadX
}

// compactHeaderTopPad returns generous top clearance for compact headers.
// Note: MyGo's root element already insets children by Context.SafeArea(), so
// mobile viewports only need comfortable optical padding (12 DIP) instead of
// double-adding safe.Top; narrow desktop windows clear window controls (tb.Bottom+12).
func compactHeaderTopPad(tb ui.TitleBar) float32 {
	if tb.Bottom > 0 {
		return max(tb.Bottom+12, float32(18))
	}
	return 12
}

// compactHeaderRightPad returns right padding for a compact header row.
// When topPad already clears tb.Bottom (e.g. Windows/Linux right-side caption
// buttons at Y=0..32 while topPad >= 32), controls span the full width instead
// of wasting tb.Right (138 DIP) on narrow windows.
func compactHeaderRightPad(tb ui.TitleBar, topPad, padX float32) float32 {
	if tb.Right > 0 && (tb.Bottom <= 0 || topPad < tb.Bottom) {
		return max(tb.Right, padX)
	}
	return padX
}

// compactHeroTopPad returns top padding for the Home Spotlight editorial block in compact
// mode so the Hero title clears the floating search pill with calm breathing room while
// staying compact enough for short cover displays like iPhone Duo folded (466×678 DIP).
func compactHeroTopPad(tb ui.TitleBar) float32 {
	gap := float32(22)
	if platform.IsShortViewport(viewportSize().Height) {
		gap = 14
	}
	return compactHeaderTopPad(tb) + HeaderRowH + gap
}

// compactDetailHeroTopPad returns top padding for Detail Hero Content in compact mode so
// the title clears the 36 DIP floating Back button cleanly across iPhone 17 & iPhone Duo.
func compactDetailHeroTopPad(tb ui.TitleBar) float32 {
	gap := float32(34)
	if platform.IsShortViewport(viewportSize().Height) {
		gap = 22
	}
	return compactHeaderTopPad(tb) + 36 + gap
}

// isMobileShortLandscape reports a wide mobile viewport with constrained height,
// such as iPhone Duo unfolded landscape (951×669 DIP).
func isMobileShortLandscape() bool {
	if !platform.IsMobile() {
		return false
	}
	sz := viewportSize()
	return sz.Width >= CompactBreakpoint && platform.IsShortViewport(sz.Height)
}

func currentRailWidth() float32 {
	if isCompactLayout() {
		return 0
	}
	if platform.IsTVOrBigScreen() {
		return BigScreenRailWidth
	}
	return SidebarRailWidth
}

func currentRailLeftOffset() float32 {
	if isCompactLayout() || isRightAlignedRail() {
		return 0
	}
	if platform.IsTVOrBigScreen() {
		return BigScreenRailWidth
	}
	return SidebarRailWidth
}

func currentRailRightOffset() float32 {
	if isRightAlignedRail() {
		if platform.IsTVOrBigScreen() {
			return BigScreenRailWidth
		}
		return SidebarRailWidth
	}
	return 0
}

func bottomNavTotalHeight() float32 {
	if !isCompactLayout() {
		return 0
	}
	return BottomNavHeight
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
// on compact widths (< 680 DIP) it adapts to iPhone 17 (402×874), iPhone Duo cover
// (466×678), and iPhone Duo unfolded portrait (669×951).
func spotlightCardMetrics(desktopInactiveW float32) (activeW, inactiveW, cardH float32) {
	if platform.IsTVOrBigScreen() {
		return 420, max(float32(164), desktopInactiveW*1.3), 236
	}
	if !isCompactLayout() {
		if isMobileShortLandscape() {
			return 316, desktopInactiveW, 168
		}
		return 332, desktopInactiveW, 188
	}
	sz := viewportSize()
	vw, vh := sz.Width, sz.Height
	padX := compactPagePadXForWidth(vw)
	avail := vw - 2*padX
	switch platform.ClassifyPosture(vw, vh) {
	case platform.PostureFoldableUnfoldedTal:
		// iPhone Duo unfolded portrait (669×951 DIP): generous wide card + full peek.
		return min(float32(380), max(float32(320), avail-160)), 140, 200
	case platform.PostureFoldableCover:
		// iPhone Duo folded cover (466×678 DIP): slightly shorter card so hero + shelf breathe.
		return min(float32(328), max(float32(256), avail-64)), 118, 156
	default:
		activeW = min(float32(316), max(float32(240), avail-48))
		if activeW > avail && avail > 180 {
			activeW = avail
		}
		cardH = 174
		if platform.IsShortViewport(vh) {
			cardH = 152
		}
		return activeW, 112, cardH
	}
}

func shelfCardWidth(desktopW, minCompactW, peekMargin float32) float32 {
	if platform.IsTVOrBigScreen() {
		return max(desktopW*1.35, float32(280))
	}
	if !isCompactLayout() {
		return desktopW
	}
	vw := viewportWidth()
	padX := compactPagePadXForWidth(vw)
	avail := vw - 2*padX - peekMargin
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

	cleanNavLabel := func(lbl string) string {
		return strings.TrimSpace(strings.TrimRight(lbl, "…."))
	}

	items := []bottomNavSpec{
		{
			id:         NavHome,
			label:      cleanNavLabel(i18n.T("welcome.nav.home")),
			shortLabel: cleanNavLabel(i18n.T("welcome.nav.home")),
			icons:      builtinRailIconPair(NavHome),
			active:     func() bool { return w.isRailNavActive(NavHome) },
			onClick:    func() { w.SelectNav(NavHome) },
		},
		{
			id:         NavAllMedia,
			label:      cleanNavLabel(i18n.T("welcome.group.library")),
			shortLabel: cleanNavLabel(i18n.T("welcome.group.library")),
			icons:      builtinRailIconPair(NavAllMedia),
			active:     func() bool { return w.isRailNavActive(NavAllMedia) },
			onClick:    func() { w.SelectNav(NavAllMedia) },
		},
		{
			id:         NavSources,
			label:      cleanNavLabel(i18n.T("welcome.group.sources")),
			shortLabel: cleanNavLabel(i18n.T("welcome.group.sources")),
			icons:      builtinRailIconPair(NavSources),
			active:     func() bool { return w.isRailNavActive(NavSources) },
			onClick:    func() { w.SelectNav(NavSources) },
			indicatorColor: func(pal railPalette) (s.Color, bool) {
				_ = w.progressRev.Get()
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
				_ = w.progressRev.Get()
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
			label:      cleanNavLabel(i18n.T("welcome.nav.downloads")),
			shortLabel: cleanNavLabel(i18n.T("welcome.nav.downloads")),
			icons:      builtinRailIconPair(NavDownloads),
			active:     func() bool { return w.isRailNavActive(NavDownloads) },
			onClick:    func() { w.SelectNav(NavDownloads) },
			renderBadge: func() {
				ui.DynamicOn(func() int {
					_ = w.dataRev.Get()
					if w.deps.Downloads == nil {
						return 0
					}
					return w.deps.Downloads.ActiveCount()
				}, func(active int) {
					if active > 0 {
						renderRailCornerBadge("Active Downloads Badge", fmt.Sprintf("%d", active), "danger", colors)
					}
				})
			},
		},
		{
			id:         NavSettings,
			label:      cleanNavLabel(i18n.T("welcome.footer.settings")),
			shortLabel: cleanNavLabel(i18n.T("welcome.footer.settings")),
			icons:      builtinRailIconPair("settings"),
			active:     func() bool { return w.isRailNavActive(NavSettings) },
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
			s.Gap(4),
			s.BorderWidth(1, 0, 0, 0),
			s.Dynamic(func() s.Attr {
				pal := palette()
				return s.Of(
					s.Height(BottomNavHeight),
					s.Padding(8, 12, 8, 12),
					s.Background(pal.bg),
					s.BorderColor(pal.divider),
				)
			}),
		).Children(func() {
		for _, spec := range items {
			it := spec
			isActive := func() bool { return it.active != nil && it.active() }
			hovered := ui.NewSignal(false)
			ui.ButtonBase().
				Label(it.label).
				OnHover(hovered.Set).
				OnClick(it.onClick).
				Style(
					s.Position(s.Relative),
					s.Grow(1),
					s.Width(0),
					s.MinWidth(0),
					s.Height(48),
					s.Direction(s.Vertical),
					s.Align(s.Center),
					s.Justify(s.Center),
					s.Gap(4),
					s.Background(s.Transparent),
					s.Cursor(s.CursorPointer),
					ui.Animate(railIconColorTransition),
					s.Dynamic(func() s.Attr {
						pal := palette()
						if isActive() {
							return s.TextColor(pal.iconActive)
						}
						return s.Of(
							s.TextColor(pal.iconInactive),
							s.Hover(s.TextColor(pal.iconActive)),
						)
					}),
				).Children(func() {
				// Cupertino-style sleek icon-only capsule pill (no chunky outer box behind icon+label)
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
							if hovered.Get() {
								return s.Background(pal.hoverBg)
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
						s.FontSize(10.5),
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
