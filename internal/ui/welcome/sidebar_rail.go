package welcome

import (
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/egoist/mygo/plugins/glass"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/platform"
	"github.com/nexmoe/BeePlayer/internal/pluginui"
	"github.com/nexmoe/BeePlayer/internal/review"
	"github.com/nexmoe/BeePlayer/internal/ui/studio"
)

// VidBee desktop icon-rail sidebar metrics (in DIPs), matching VidBee's AppSidebar:
// w-20 (80), h-12 w-12 rounded-2xl (48x48, r=16), h-5 w-5 icon (20x20), gap-2 (8), gap-1 (4).
const (
	SidebarRailWidth    float32 = 80
	SidebarRailBorderW  float32 = 0
	SidebarItemTileSize float32 = 48
	SidebarItemRadius   float32 = 9999
	SidebarItemIconSize float32 = 20
	SidebarItemGap      float32 = 8
	SidebarLabelGap     float32 = 4
	SidebarLabelHeight  float32 = 14
	SidebarLabeledItemH float32 = SidebarItemTileSize + SidebarLabelGap + SidebarLabelHeight
	SidebarDividerSlotH float32 = 9
	SidebarNavTileLeft  float32 = (SidebarRailWidth - SidebarItemTileSize) / 2
)

var (
	railIconColorTransition = &ui.Transition{
		Animation: ui.Animation{
			Duration: 120 * time.Millisecond,
			Ease:     ui.EaseOut,
			Oklab:    true,
		},
		Colors: true,
	}

	tvRailItemTransition = &ui.Transition{
		Animation: ui.Animation{
			Spring: ui.SpringOptions{
				Duration: 220 * time.Millisecond,
				Bounce:   0,
			},
			Oklab: true,
		},
		Width:  true,
		Colors: true,
	}

	tvSidebarSelectedTransition = &ui.Transition{
		Animation: ui.Animation{
			Spring: ui.SpringOptions{
				Duration: 200 * time.Millisecond,
				Bounce:   0,
			},
			Oklab: true,
		},
		ExitDuration: 120 * time.Millisecond,
		ExitEase:     ui.EaseOut,
		Width:        true,
		Pose:         true,
		Opacity:      true,
		Colors:       true,
	}

	tvSidebarHoverTransition = &ui.Transition{
		Animation: ui.Animation{
			Spring: ui.SpringOptions{
				Duration: 160 * time.Millisecond,
				Bounce:   0,
			},
			Oklab: true,
		},
		ExitDuration: 80 * time.Millisecond,
		ExitEase:     ui.EaseOut,
		Width:        true,
		Pose:         true,
		Opacity:      true,
		Colors:       true,
		Shadow:       true,
	}
)

type railPalette struct {
	bg           s.Color
	divider      s.Color
	iconActive   s.Color
	iconInactive s.Color
	selectedBg   s.Color
	hoverBg      s.Color
	focusBg      s.Color
	focusRim     s.Color
	focusShadow  s.BoxShadow
	labelMuted   s.Color
	statusActive s.Color
	indicatorRed s.Color
}

func applyRailStyle(sc studio.Colors, p railPalette) railPalette {
	a := sc.Appearance
	p.bg = a.Background("sidebar", p.bg)
	p.iconActive = a.Foreground("sidebar", p.iconActive)
	p.iconInactive = a.Foreground("sidebar", p.iconInactive)
	p.labelMuted = a.Foreground("sidebar", p.labelMuted)
	return p
}

func railIconFilled(style string, active bool) bool {
	return style == "filled" || (style != "outline" && active)
}

func resolveRailPalette(sc studio.Colors) railPalette {
	if sc.Dark {
		baseBg := sc.Canvas
		if sc.SidebarBg != studio.DarkColors.SidebarBg {
			baseBg = sc.SidebarBg
		}
		divider := s.RGBA(255, 255, 255, 0.09)
		if sc.SidebarBorder != studio.DarkColors.SidebarBorder {
			divider = sc.SidebarBorder
		}
		iconActive := s.Hex("#FAFAFA")
		if sc.TextPrimary != studio.DarkColors.TextPrimary {
			iconActive = sc.TextPrimary
		}
		iconInactive := s.Hex("#8E8E93")
		if sc.TextSecondary != studio.DarkColors.TextSecondary {
			iconInactive = sc.TextSecondary
		}
		labelMuted := s.Hex("#72767A")
		if sc.TextMuted != studio.DarkColors.TextMuted {
			labelMuted = sc.TextMuted
		}
		return railPalette{
			bg:           baseBg,
			divider:      divider,
			iconActive:   iconActive,
			iconInactive: iconInactive,
			selectedBg:   s.RGBA(255, 255, 255, 0.12),
			hoverBg:      s.RGBA(255, 255, 255, 0.06),
			focusBg:      s.RGBA(255, 255, 255, 0.22),
			focusRim:     s.RGBA(255, 255, 255, 0.72),
			focusShadow:  s.BoxShadow{Y: 6, Blur: 18, Color: s.RGBA(0, 0, 0, 0.38)},
			labelMuted:   labelMuted,
			statusActive: sc.Brand,
			indicatorRed: s.Hex("#EF4444"),
		}
	}

	baseBg := sc.Canvas
	if sc.SidebarBg != studio.LightColors.SidebarBg {
		baseBg = sc.SidebarBg
	}
	divider := s.RGBA(224, 219, 210, 0.60)
	if sc.SidebarBorder != studio.LightColors.SidebarBorder {
		divider = sc.SidebarBorder
	}
	iconActive := s.Hex("#171717")
	if sc.TextPrimary != studio.LightColors.TextPrimary {
		iconActive = sc.TextPrimary
	}
	iconInactive := s.Hex("#737373")
	if sc.TextSecondary != studio.LightColors.TextSecondary {
		iconInactive = sc.TextSecondary
	}
	labelMuted := s.Hex("#50565C")
	if sc.TextMuted != studio.LightColors.TextMuted {
		labelMuted = sc.TextMuted
	}
	return railPalette{
		bg:           baseBg,
		divider:      divider,
		iconActive:   iconActive,
		iconInactive: iconInactive,
		selectedBg:   s.Hex("#EFEFEF"),
		hoverBg:      s.RGBA(0, 0, 0, 0.045),
		focusBg:      sc.Brand.Alpha(0.15),
		focusRim:     sc.Brand,
		focusShadow:  s.BoxShadow{Y: 6, Blur: 18, Color: s.RGBA(15, 23, 42, 0.14)},
		labelMuted:   labelMuted,
		statusActive: sc.Brand,
		indicatorRed: s.Hex("#EF4444"),
	}
}

type railNavItem struct {
	id             string
	label          string
	caption        string
	tooltip        string
	icons          railIconPair
	active         func() bool
	iconTint       func(railPalette) (s.Color, bool)
	onClick        func()
	showLabel      bool
	showTooltip    bool
	indicatorColor func(railPalette) (s.Color, bool)
	indicatorPulse func() bool
	renderBadge    func()
	contextMenu    func(m *ui.Menu)
}

type railNavEntry struct {
	dividerTitle string
	item         *railNavItem
}

type railItemSlot struct {
	top    float32
	height float32
}

// The drawer overlays the stage. Its icon centers and the content inset never move.
const tvDrawerWidth float32 = 338

// sidebarRailTopSpacer returns the top draggable clearance above the navigation rail.
func sidebarRailTopSpacer(tb ui.TitleBar, rightAligned bool) float32 {
	return sidebarRailTopSpacerFor(tb, rightAligned, false)
}

// sidebarRailTopSpacerFor aligns the 48x48 first nav tile vertically (same CenterY)
// with the page header row across macOS traffic lights, native right caption bars,
// Windows custom window controls (CenterY=40), and fullscreen windows.
func sidebarRailTopSpacerFor(tb ui.TitleBar, rightAligned, customControls bool) float32 {
	if customControls {
		topPad, rowH := studio.EmbeddedRailHeaderMetrics(tb, true)
		return max(float32(0), topPad+(rowH-SidebarItemTileSize)/2)
	}
	if rightAligned && tb.Right > 0 {
		return max(float32(36), tb.Bottom+6)
	}
	topPad, rowH := studio.EmbeddedRailHeaderMetrics(tb, false)
	return max(float32(0), topPad+(rowH-SidebarItemTileSize)/2)
}

// renderWelcomeSidebarRail renders the VidBee-desktop-style 80 DIP icon rail
// floating at ZIndex(5) over the full-width Home stage (transparent when the
// Cinema cover backdrop is active), with Fluid Functionalism traveling highlights,
// top-aligned primary destinations, and bottom icon-only Settings & toggles.
func (w *WelcomeWindow) renderWelcomeSidebarRail(
	titleBar ui.Reader[ui.TitleBar],
	colors func() studio.Colors,
	isImmersive func() bool,
) {
	readTB := func() ui.TitleBar {
		if titleBar == nil {
			return ui.TitleBar{}
		}
		return titleBar.Get()
	}
	floatingRail := func() bool {
		if isImmersive == nil || !isImmersive() {
			return false
		}
		a := colors().Appearance
		return a.Material != "solid" && !a.Background("sidebar", s.Color{}).IsSet()
	}
	basePalette := func(sc studio.Colors) railPalette {
		if floatingRail() {
			if sc.Dark {
				return railPalette{
					bg:           s.Transparent,
					divider:      s.RGBA(255, 255, 255, 0.12),
					iconActive:   s.Hex("#FFFFFF"),
					iconInactive: s.RGBA(255, 255, 255, 0.72),
					selectedBg:   s.RGBA(255, 255, 255, 0.18),
					hoverBg:      s.RGBA(255, 255, 255, 0.10),
					focusBg:      s.RGBA(255, 255, 255, 0.22),
					focusRim:     s.RGBA(255, 255, 255, 0.72),
					focusShadow:  s.BoxShadow{Y: 6, Blur: 18, Color: s.RGBA(0, 0, 0, 0.38)},
					labelMuted:   s.RGBA(255, 255, 255, 0.56),
					statusActive: sc.Brand,
					indicatorRed: s.Hex("#EF4444"),
				}
			}
			return railPalette{
				bg:           s.Transparent,
				divider:      s.RGBA(15, 23, 42, 0.10),
				iconActive:   s.Hex("#171717"),
				iconInactive: s.Hex("#4B5563"),
				selectedBg:   s.RGBA(15, 23, 42, 0.10),
				hoverBg:      s.RGBA(15, 23, 42, 0.06),
				focusBg:      sc.Brand.Alpha(0.15),
				focusRim:     sc.Brand,
				focusShadow:  s.BoxShadow{Y: 6, Blur: 18, Color: s.RGBA(15, 23, 42, 0.14)},
				labelMuted:   s.Hex("#50565C"),
				statusActive: sc.Brand,
				indicatorRed: s.Hex("#EF4444"),
			}
		}
		return resolveRailPalette(sc)
	}

	palette := func() railPalette { sc := colors(); return applyRailStyle(sc, basePalette(sc)) }
	railBg := func() s.Color {
		tk := w.layoutTokens()
		bg := palette().bg
		if tk.BigScreen && w.isReducedGlass() && colors().Dark {
			bg = s.RGBA(12, 14, 20, 0.94)
		} else if isFoldableUnfoldedLandscape() && (isImmersive == nil || !isImmersive()) {
			sc := colors()
			if sc.Dark {
				bg = sc.Canvas.Alpha(0.90)
			} else {
				bg = sc.Canvas.Alpha(0.94)
			}
		}
		return bg
	}

	// Subtle scrim behind the expanded TV sidebar drawer so focus separates
	// smoothly from the browse stage without shifting content behind it.
	ui.Show(func() bool { return w.isBigScreen() && w.tvRail.Get() != "" }, func() {
		ui.Box().
			Role(ui.RoleNone).
			Label("TV Sidebar Drawer Scrim").
			PassThrough(true).
			IgnoreInput(true).
			Style(
				s.Position(s.Absolute),
				s.Insets(0),
				s.ZIndex(4),
				ui.Animate(studio.BackdropTransition),
				s.Enter(s.Opacity(0)),
				s.Exit(s.Opacity(0)),
				s.Dynamic(func() s.Attr {
					sc := colors()
					if sc.Dark {
						return s.Background(s.RGBA(0, 0, 0, 0.36))
					}
					return s.Background(s.RGBA(15, 23, 42, 0.14))
				}),
			)
	})

	var railCol ui.Element
	railCol = ui.Column().
		Label("Welcome Sidebar Rail").
		Style(
			s.Position(s.Absolute),
			s.Top(0),
			s.Bottom(0),
			s.ZIndex(5),
			s.Align(s.Center),
			s.Dynamic(func() s.Attr {
				wRail := effectiveRailWidth()
				bg := railBg()
				attrs := []s.Attr{s.Width(wRail), s.Background(bg)}
				if w.isBigScreen() && w.tvRail.Get() != "" {
					attrs = append(attrs, s.Width(tvDrawerWidth))
				}
				if isRightAlignedRail() {
					attrs = append(attrs, s.Right(0))
				} else {
					attrs = append(attrs, s.Left(0))
				}
				if isFoldableUnfoldedLandscape() && (isImmersive == nil || !isImmersive()) {
					div := palette().divider
					if isRightAlignedRail() {
						attrs = append(attrs, s.BorderWidth(0, 0, 0, 1), s.BorderColor(div))
					} else {
						attrs = append(attrs, s.BorderWidth(0, 1, 0, 0), s.BorderColor(div))
					}
				}
				return s.Of(attrs...)
			}),
		)
	railCol.Children(func() {
		// Edge-to-edge SafeArea background bleed so iPad / iPhone Duo unfolded rails
		// never leave black bars above, below, or beside the rail.
		ui.Box().
			Role(ui.RoleNone).
			Label("Welcome Sidebar Rail Safe Bleed").
			PassThrough(true).
			Style(
				s.Position(s.Absolute),
				s.ZIndex(0),
				s.Dynamic(func() s.Attr {
					safe := viewportSafeArea()
					bg := railBg()
					if isRightAlignedRail() {
						return s.Of(
							s.Top(-safe.Top),
							s.Bottom(-safe.Bottom),
							s.Left(0),
							s.Right(-safe.Right),
							s.Background(bg),
						)
					}
					return s.Of(
						s.Top(-safe.Top),
						s.Bottom(-safe.Bottom),
						s.Left(-safe.Left),
						s.Right(0),
						s.Background(bg),
					)
				}),
			)

		// Animated TV drawer panel sliding smoothly over the browse stage on open/close.
		ui.Show(func() bool { return w.isBigScreen() && w.tvRail.Get() != "" }, func() {
			ui.Box().
				Role(ui.RoleNone).
				Label("TV Sidebar Drawer Surface").
				PassThrough(true).
				Style(
					s.Position(s.Absolute),
					s.ZIndex(0),
					ui.Animate(studio.BigScreenDrawerTransition),
					s.Enter(s.Opacity(0), s.X(-32)),
					s.Exit(s.Opacity(0), s.X(-24)),
					s.Dynamic(func() s.Attr {
						safe := viewportSafeArea()
						shadow := s.BoxShadow{X: 10, Blur: 40, Color: s.RGBA(0, 0, 0, .38)}
						if !colors().Dark {
							shadow = s.BoxShadow{X: 10, Blur: 36, Color: s.RGBA(15, 23, 42, .16)}
						}
						if isRightAlignedRail() {
							return s.Of(
								s.Top(-safe.Top),
								s.Bottom(-safe.Bottom),
								s.Right(-safe.Right),
								s.Width(tvDrawerWidth+safe.Right),
								s.Background(colors().Canvas),
								s.Shadow(shadow),
							)
						}
						return s.Of(
							s.Top(-safe.Top),
							s.Bottom(-safe.Bottom),
							s.Left(-safe.Left),
							s.Width(tvDrawerWidth+safe.Left),
							s.Background(colors().Canvas),
							s.Shadow(shadow),
						)
					}),
				)
		})

		// Progressive backdrop blur + soft feathered canvas veil behind the floating
		// sidebar icons so the poster wall backdrop still tints the rail and cards
		// gliding underneath stay legible without adding any visible box or border.
		ui.Show(func() bool { return floatingRail() && (!w.isBigScreen() || w.tvRail.Get() == "") }, func() {
			ui.Box().
				Role(ui.RoleNone).
				Label("Welcome Sidebar Rail Blur").
				PassThrough(true).
				MaterialFunc(func() ui.Material {
					if w.isReducedGlass() {
						return nil
					}
					angle := float32(90)
					if isRightAlignedRail() {
						angle = 270
					}
					return glass.Blur{
						Radius: 22,
						Mask: &ui.LinearGradient{
							Angle: angle,
							Stops: []ui.GradientStop{
								{Color: s.RGBA(0, 0, 0, 1.00), At: 0.00},
								{Color: s.RGBA(0, 0, 0, 0.92), At: 0.25},
								{Color: s.RGBA(0, 0, 0, 0.74), At: 0.45},
								{Color: s.RGBA(0, 0, 0, 0.42), At: 0.65},
								{Color: s.RGBA(0, 0, 0, 0.14), At: 0.82},
								{Color: s.Transparent, At: 1.00},
							},
						},
					}
				}).
				Style(
					s.Position(s.Absolute),
					s.ZIndex(0),
					s.Dynamic(func() s.Attr {
						safe := viewportSafeArea()
						if isRightAlignedRail() {
							return s.Of(
								s.Top(-safe.Top),
								s.Bottom(-safe.Bottom),
								s.Left(-24),
								s.Right(-safe.Right),
							)
						}
						return s.Of(
							s.Top(-safe.Top),
							s.Bottom(-safe.Bottom),
							s.Left(-safe.Left),
							s.Right(-24),
						)
					}),
				).Children(func() {
				ui.Box().
					Role(ui.RoleNone).
					PassThrough(true).
					Style(
						s.Position(s.Absolute),
						s.Insets(0),
						s.Dynamic(func() s.Attr {
							sc := colors()
							c := sc.Canvas
							angle := float32(90)
							if isRightAlignedRail() {
								angle = 270
							}
							var alphas [6]float32
							switch {
							case w.isReducedGlass() && sc.Dark:
								alphas = [6]float32{0.88, 0.82, 0.66, 0.38, 0.12, 0.0}
							case w.isReducedGlass():
								alphas = [6]float32{0.92, 0.86, 0.70, 0.42, 0.14, 0.0}
							case sc.Dark:
								alphas = [6]float32{0.72, 0.66, 0.50, 0.26, 0.08, 0.0}
							default:
								alphas = [6]float32{0.82, 0.76, 0.60, 0.32, 0.10, 0.0}
							}
							pos := [6]float32{0.00, 0.25, 0.45, 0.65, 0.82, 1.00}
							stops := make([]ui.GradientStop, len(pos))
							for i := range pos {
								stops[i] = ui.GradientStop{Color: c.Alpha(alphas[i]), At: pos[i]}
							}
							return ui.GradientFill(ui.LinearGradient{
								Angle: angle,
								Oklab: true,
								Stops: stops,
							})
						}),
					)
			})
		})

		// Draggable top spacer: clears macOS traffic lights when present on this rail's
		// edge, and stays compact on Windows/Linux (right-side caption buttons) or fullscreen.
		ui.Box().DragWindow().Style(s.Dynamic(func() s.Attr {
			tk := w.layoutTokens()
			tb, custom := readTB(), w.useCustomWindowControls()
			var top float32
			if tk.BigScreen {
				top = tk.BigScreenHeaderCenterY(tb, custom) - tk.Rail.TileSize/2
			} else {
				top = sidebarRailTopSpacerFor(tb, isRightAlignedRail(), custom)
			}
			return s.Of(s.Width(s.Fill), s.Height(top), s.NoShrink(true), s.ZIndex(1))
		}))

		// Scrollable primary navigation rail, top-aligned vertically.
		navScroll := ui.ScrollView().
			Label("Welcome Navigation").
			Scrollbars(false).
			Style(
				s.Grow(1),
				s.MinHeight(0),
				s.Width(s.Fill),
				s.ZIndex(1),
			)
		navScroll.Children(func() {
			ui.Column().
				Style(
					s.Width(s.Fill),
					s.Align(s.Center),
					s.Justify(s.Start),
					s.Padding(0, 0, 8, 0),
				).Children(func() {
				ui.Dynamic(func() {
					_ = w.pluginRev.Get()
					tk := w.layoutTokens()
					railW := effectiveRailWidth()
					entries := w.buildPrimaryRailEntries(colors)
					w.renderRailNavGroup("primary", entries, palette, tk, railW)
				})
			})
		})

		// Bottom footer action group (Studio, Big Screen toggle, Settings).
		ui.Column().
			Style(
				s.Width(s.Fill),
				s.NoShrink(true),
				s.Align(s.Center),
				s.ZIndex(1),
				s.Dynamic(func() s.Attr {
					tk := w.layoutTokens()
					return s.Padding(8, 0, tk.Rail.FooterPadBottom, 0)
				}),
			).Children(func() {
			ui.Dynamic(func() {
				tk := w.layoutTokens()
				railW := effectiveRailWidth()
				bottomEntries := w.buildBottomRailEntries()
				w.renderRailNavGroup("bottom", bottomEntries, palette, tk, railW)
			})
		})

	})
}

func (w *WelcomeWindow) buildPrimaryRailEntries(colors func() studio.Colors) []railNavEntry {
	homeItem := func(augs []pluginui.SlotMutation) *railNavItem {
		label := i18n.T("welcome.nav.home")
		var badgeFn func()
		if len(augs) > 0 {
			copied := append([]pluginui.SlotMutation(nil), augs...)
			badgeFn = func() { renderRailAugmentBadges(NavHome, copied, colors) }
		}
		return &railNavItem{
			id:          NavHome,
			label:       label,
			tooltip:     label,
			icons:       builtinRailIconPair(NavHome),
			active:      func() bool { return w.isRailNavActive(NavHome) },
			onClick:     func() { w.SelectNav(NavHome) },
			showLabel:   false,
			showTooltip: true,
			renderBadge: badgeFn,
		}
	}

	libraryItem := func(augs []pluginui.SlotMutation) *railNavItem {
		label := i18n.T("welcome.group.library")
		var badgeFn func()
		if len(augs) > 0 {
			copied := append([]pluginui.SlotMutation(nil), augs...)
			badgeFn = func() { renderRailAugmentBadges(NavAllMedia, copied, colors) }
		}
		return &railNavItem{
			id:          NavAllMedia,
			label:       label,
			tooltip:     label,
			icons:       builtinRailIconPair(NavAllMedia),
			active:      func() bool { return w.isRailNavActive(NavAllMedia) },
			onClick:     func() { w.SelectNav(NavAllMedia) },
			showLabel:   false,
			showTooltip: true,
			renderBadge: badgeFn,
		}
	}

	sourcesItem := func(augs []pluginui.SlotMutation) *railNavItem {
		label := i18n.T("welcome.group.sources")
		var badgeFn func()
		if len(augs) > 0 {
			copied := append([]pluginui.SlotMutation(nil), augs...)
			badgeFn = func() { renderRailAugmentBadges(NavSources, copied, colors) }
		}
		return &railNavItem{
			id:          NavSources,
			label:       label,
			tooltip:     label,
			icons:       builtinRailIconPair(NavSources),
			active:      func() bool { return w.isRailNavActive(NavSources) },
			onClick:     func() { w.SelectNav(NavSources) },
			showLabel:   false,
			showTooltip: true,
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
			renderBadge: badgeFn,
			contextMenu: func(m *ui.Menu) {
				srcs := w.sources()
				for _, src := range srcs {
					item := src
					m.Item(item.Name).OnClick(func() { w.OpenSource(item.ID) })
				}
				if len(srcs) > 0 {
					m.Separator()
				}
				m.Item(i18n.T("welcome.sources.addBtn")).OnClick(w.showSourceChoices)
			},
		}
	}

	meItem := func(augs []pluginui.SlotMutation) *railNavItem {
		label := i18n.T("welcome.nav.me")
		copied := append([]pluginui.SlotMutation(nil), augs...)
		return &railNavItem{
			id:          NavMe,
			label:       label,
			tooltip:     label,
			icons:       builtinRailIconPair(NavMe),
			active:      func() bool { return w.isRailNavActive(NavMe) },
			onClick:     func() { w.SelectNav(NavMe) },
			showLabel:   false,
			showTooltip: true,
			renderBadge: func() {
				ui.DynamicOn(func() int {
					_ = w.dataRev.Get()
					_ = w.progressRev.Get()
					if w.deps.Downloads == nil {
						return 0
					}
					return w.deps.Downloads.ActiveCount()
				}, func(active int) {
					if active > 0 {
						renderRailCornerBadge("Active Downloads Badge", fmt.Sprintf("%d", active), "danger", colors)
					}
				})
				if len(copied) > 0 {
					renderRailAugmentBadges(NavMe, copied, colors)
				}
			},
		}
	}

	pluginItem := func(it pluginui.ResolvedItem) *railNavItem {
		if it.Mutation == nil {
			return nil
		}
		m := *it.Mutation
		route := firstNonEmptyStr(m.Surface.Route, m.PluginID+"/"+m.ID)
		navID := PluginNavID(route)
		title := firstNonEmptyStr(m.Surface.Title, m.ID)
		iconName := firstNonEmptyStr(m.Surface.Icon, "puzzle")
		augs := append([]pluginui.SlotMutation(nil), it.Augments...)
		badgeTxt := mutationBadgeText(m)
		badgeTone := mutationBadgeTone(m)

		var badgeFn func()
		if badgeTxt != "" || len(augs) > 0 {
			badgeFn = func() {
				if badgeTxt != "" {
					renderRailCornerBadge("Sidebar Badge "+navID, badgeTxt, badgeTone, colors)
				}
				if len(augs) > 0 {
					renderRailAugmentBadges(navID, augs, colors)
				}
			}
		}

		return &railNavItem{
			id:      navID,
			label:   title,
			tooltip: firstNonEmptyStr(m.Surface.Tooltip, title),
			icons:   pluginRailIconPair(iconName),
			active:  func() bool { return w.isRailNavActive(navID) },
			onClick: func() {
				if m.Surface.Route != "" || m.Surface.Action == "" {
					w.NavigatePluginRoute(route)
				}
				if m.Surface.Action != "" {
					w.emitPluginAction(m.PluginID, firstNonEmptyStr(m.Surface.SurfaceID, "welcome.sidebar.nav"), m.Surface.Action, m.Surface.Meta)
				}
			},
			showLabel:   false,
			showTooltip: true,
			renderBadge: badgeFn,
		}
	}

	slots := w.pluginSlots()
	if slots == nil {
		return []railNavEntry{
			{item: homeItem(nil)},
			{item: libraryItem(nil)},
			{item: sourcesItem(nil)},
			{item: meItem(nil)},
		}
	}

	evalCtx := w.slotEvalCtx()
	navRes := slots.ResolveSlot(pluginui.SlotWelcomeSidebarNav, []pluginui.BuiltinItem{
		{ID: NavHome, AnchorID: pluginui.AnchorWelcomeSidebarHome, Label: i18n.T("welcome.nav.home")},
		{ID: NavAllMedia, AnchorID: pluginui.AnchorWelcomeSidebarLibrary, Label: i18n.T("welcome.group.library")},
		{ID: NavMe, AnchorID: pluginui.AnchorWelcomeSidebarMe, Label: i18n.T("welcome.nav.me")},
	}, evalCtx)

	var (
		entries      []railNavEntry
		meNode       *pluginui.ResolvedItem
		groupOrder   []string
		groupedItems = make(map[string][]pluginui.ResolvedItem)
	)

	// 1. Top ungrouped items (Home, Library, plus ungrouped plugin items)
	for _, it := range navRes.Items {
		if it.IsBuiltin() {
			switch it.ID {
			case NavHome:
				entries = append(entries, railNavEntry{item: homeItem(it.Augments)})
			case NavAllMedia:
				entries = append(entries, railNavEntry{item: libraryItem(it.Augments)})
			case NavMe:
				cp := it
				meNode = &cp
			}
			continue
		}
		if it.Mutation == nil {
			continue
		}
		grp := firstNonEmptyStr(it.Group, it.Mutation.Surface.Group)
		if grp == "" {
			if p := pluginItem(it); p != nil {
				entries = append(entries, railNavEntry{item: p})
			}
			continue
		}
		if _, exists := groupedItems[grp]; !exists {
			groupOrder = append(groupOrder, grp)
		}
		groupedItems[grp] = append(groupedItems[grp], it)
	}

	// 2. Ordered groups (Sources, Activity, and plugin-contributed groups)
	groupRes := slots.ResolveSlot(pluginui.SlotWelcomeSidebarGroups, []pluginui.BuiltinItem{
		{ID: "sources", AnchorID: pluginui.AnchorWelcomeSidebarSources, Label: i18n.T("welcome.group.sources")},
		{ID: "activity", AnchorID: "builtin:welcome.sidebar.activity", Label: i18n.T("welcome.group.activity")},
	}, evalCtx)

	renderedGroups := make(map[string]bool)
	takeGroupItems := func(keys ...string) []pluginui.ResolvedItem {
		var matched []pluginui.ResolvedItem
		for _, k := range keys {
			if k == "" || renderedGroups[k] {
				continue
			}
			if list, ok := groupedItems[k]; ok {
				matched = append(matched, list...)
				renderedGroups[k] = true
			}
		}
		return matched
	}

	hasPluginGroups := len(groupOrder) > 0
	if !hasPluginGroups {
		for _, gIt := range groupRes.Items {
			if !gIt.IsBuiltin() {
				hasPluginGroups = true
				break
			}
		}
	}

	for _, gIt := range groupRes.Items {
		if gIt.IsBuiltin() {
			switch gIt.ID {
			case "sources":
				if hasPluginGroups {
					entries = append(entries, railNavEntry{dividerTitle: i18n.T("welcome.group.sources")})
				}
				entries = append(entries, railNavEntry{item: sourcesItem(nil)})
			case "activity":
				actItems := takeGroupItems("activity", "Activity", gIt.Builtin.Label)
				if meNode != nil {
					entries = append(entries, railNavEntry{item: meItem(meNode.Augments)})
				}
				for _, navIt := range actItems {
					if p := pluginItem(navIt); p != nil {
						entries = append(entries, railNavEntry{item: p})
					}
				}
			}
			continue
		}
		if gIt.Mutation == nil {
			continue
		}
		m := *gIt.Mutation
		groupKey := firstNonEmptyStr(m.Surface.Group, gIt.Group, m.ID, m.Surface.Title)
		groupTitle := firstNonEmptyStr(m.Surface.Title, groupKey)
		items := takeGroupItems(groupKey, groupTitle, m.ID)
		entries = append(entries, railNavEntry{dividerTitle: groupTitle})
		for _, navIt := range items {
			if p := pluginItem(navIt); p != nil {
				entries = append(entries, railNavEntry{item: p})
			}
		}
	}

	for _, grpKey := range groupOrder {
		if renderedGroups[grpKey] {
			continue
		}
		items := groupedItems[grpKey]
		if len(items) == 0 {
			continue
		}
		entries = append(entries, railNavEntry{dividerTitle: grpKey})
		for _, navIt := range items {
			if p := pluginItem(navIt); p != nil {
				entries = append(entries, railNavEntry{item: p})
			}
		}
	}

	return entries
}

func (w *WelcomeWindow) buildBottomRailEntries() []railNavEntry {
	settingsLabel := i18n.T("welcome.footer.settings")

	entries := make([]railNavEntry, 0, 5)
	if w.isBigScreen() && w.deps.EnsureAgent != nil {
		agentLabel := i18n.T("settings.ai.title")
		entries = append(entries, railNavEntry{
			item: &railNavItem{
				id:      "agent",
				label:   agentLabel,
				tooltip: agentLabel,
				icons:   builtinRailIconPair("agent"),
				active: func() bool {
					return w.homeAgent.open != nil && w.homeAgent.open.Get()
				},
				onClick:     w.openHomeAgent,
				showLabel:   false,
				showTooltip: true,
			},
		})
	}
	if !platform.IsMobile() && !w.isBigScreen() && w.studio.available.Get() {
		entries = append(entries, railNavEntry{
			item: &railNavItem{
				id:          "studio",
				label:       "Switch to Studio Mode",
				tooltip:     studioEntryTooltip(),
				icons:       builtinRailIconPair("studio"),
				active:      func() bool { return w.isStudioModeTracked() },
				onClick:     func() { w.SetWorkspaceMode(review.ModeStudio) },
				showLabel:   false,
				showTooltip: true,
			},
		})
	}
	if !platform.IsMobile() {
		bigLabel := i18n.T("menu.bigScreenMode")
		if w.isBigScreen() {
			bigLabel = i18n.T("welcome.exitBigScreen")
		}
		entries = append(entries, railNavEntry{
			item: &railNavItem{
				id:      "bigscreen",
				label:   bigLabel,
				tooltip: bigLabel,
				icons:   builtinRailIconPair("bigscreen"),
				// Never draw a permanent Layer 1 selected background circle on the bottom
				// toggle icon so it never competes with the active primary nav destination.
				active: nil,
				iconTint: func(pal railPalette) (s.Color, bool) {
					if w.isBigScreen() {
						return pal.statusActive, true
					}
					return s.Color{}, false
				},
				onClick:     w.triggerToggleBigScreen,
				showLabel:   false,
				showTooltip: true,
			},
		})
	}
	entries = append(entries,
		railNavEntry{
			item: &railNavItem{
				id:          NavSettings,
				label:       settingsLabel,
				tooltip:     strings.TrimSpace(strings.TrimRight(settingsLabel, "….")) + " (" + studio.FormatShortcut(true, false, ",") + ")",
				icons:       builtinRailIconPair("settings"),
				active:      func() bool { return w.isRailNavActive(NavSettings) },
				onClick:     w.triggerSettings,
				showLabel:   false,
				showTooltip: true,
			},
		},
	)
	return entries
}

func (w *WelcomeWindow) isRailNavActive(id string) bool {
	nav := w.effectiveBrowseNav()
	switch id {
	case NavSources:
		if nav == NavSources {
			return true
		}
		_, isSrc := ParseSourceNavID(nav)
		return isSrc
	case NavAllMedia:
		return isLibraryNav(nav)
	case NavMe:
		return isMeNav(nav)
	default:
		return nav == id
	}
}

func (w *WelcomeWindow) renderRailNavGroup(
	groupName string,
	entries []railNavEntry,
	palette func() railPalette,
	tk studio.LayoutTokens,
	railWidth float32,
) {
	if len(entries) == 0 {
		return
	}

	bigScreen := tk.BigScreen
	tileSize := tk.Rail.TileSize
	iconSize := tk.Rail.IconSize
	if railWidth <= 0 {
		railWidth = tk.Rail.Width
	}
	tileLeft := (railWidth - tileSize) / 2
	tileRadius := tk.Rail.Radius
	itemGap := tk.Rail.Gap
	width := s.Dynamic(func() s.Attr {
		if bigScreen && w.tvRail.Get() != "" {
			return s.Width(tvDrawerWidth - 2*tileLeft)
		}
		return s.Width(tileSize)
	})

	// Pre-compute deterministic Y slot coordinates for every item tile inside the group so the
	// traveling selected/hover highlights glide instantaneously with zero measurement lag.
	var (
		items []railNavItem
		slots []railItemSlot
		curY  float32
	)
	for i, e := range entries {
		if i > 0 {
			curY += itemGap
		}
		if e.item == nil {
			curY += SidebarDividerSlotH
			continue
		}
		itemH := tileSize
		if e.item.showLabel && !bigScreen {
			itemH = SidebarLabeledItemH
		}
		slots = append(slots, railItemSlot{top: curY, height: itemH})
		items = append(items, *e.item)
		curY += itemH
	}

	hoveredIdx := ui.NewSignal(-1)
	focusedIdx := ui.NewSignal(-1)

	selectedIndex := func() int {
		for idx := range items {
			if items[idx].active != nil && items[idx].active() {
				return idx
			}
		}
		return -1
	}

	resolveProximityIndex := func(y float32) int {
		if len(slots) == 0 {
			return -1
		}
		containing := -1
		closest := -1
		closestDist := float32(math.MaxFloat32)
		for idx, sl := range slots {
			if y >= sl.top && y <= sl.top+sl.height {
				containing = idx
				break
			}
			center := sl.top + tileSize/2
			dist := float32(math.Abs(float64(y - center)))
			if dist < closestDist {
				closestDist = dist
				closest = idx
			}
		}
		if containing >= 0 {
			return containing
		}
		return closest
	}

	container := ui.Column().
		Label("Sidebar Nav Group "+groupName).
		Style(
			s.Position(s.Relative),
			s.Width(s.Fill),
			s.Align(s.Center),
			s.Gap(itemGap),
		).
		OnPointerMove(func(_, y float32) {
			if bigScreen {
				return
			}
			next := resolveProximityIndex(y)
			if hoveredIdx.Peek() != next {
				hoveredIdx.Set(next)
			}
		}).
		OnHover(func(in bool) {
			if !in && hoveredIdx.Peek() != -1 {
				hoveredIdx.Set(-1)
			}
		})

	container.Children(func() {
		// Layer 1: The active page keeps the same fill on desktop and TV.
		selTr := studio.SidebarSelectedTransition
		hoverTr := studio.SidebarHoverTransition
		if bigScreen {
			selTr = tvSidebarSelectedTransition
			hoverTr = tvSidebarHoverTransition
		}
		ui.Show(func() bool { return selectedIndex() >= 0 }, func() {
			ui.Box().
				Role(ui.RoleNone).
				Label("Sidebar Selected Highlight "+groupName).
				PassThrough(true).
				Style(
					s.Position(s.Absolute),
					s.Top(0),
					s.Left(tileLeft),
					width,
					s.Height(tileSize),
					s.Radius(tileRadius),
					s.ZIndex(0),
					s.Dynamic(func() s.Attr { return ui.Animate(currentWelcomeAppearance().Transition(selTr)) }),
					s.Enter(s.Opacity(0)),
					s.Exit(s.Opacity(0)),
					s.Dynamic(func() s.Attr {
						idx := selectedIndex()
						top := float32(0)
						if idx >= 0 && idx < len(slots) {
							top = slots[idx].top
						}
						return s.Of(
							s.Y(top),
							s.Background(palette().selectedBg),
							s.Opacity(1),
						)
					}),
				)
		})

		// Layer 2: Traveling Proximity-Hover / Focus Highlight
		ui.Show(func() bool { return (bigScreen && focusedIdx.Get() >= 0) || hoveredIdx.Get() >= 0 }, func() {
			ui.Box().
				Role(ui.RoleNone).
				Label("Sidebar Hover Highlight "+groupName).
				PassThrough(true).
				Style(
					s.Position(s.Absolute),
					s.Top(0),
					s.Left(tileLeft),
					width,
					s.Height(tileSize),
					s.Radius(tileRadius),
					s.ZIndex(1),
					s.Dynamic(func() s.Attr { return ui.Animate(currentWelcomeAppearance().Transition(hoverTr)) }),
					s.Enter(s.Opacity(0)),
					s.Exit(s.Opacity(0)),
					s.Dynamic(func() s.Attr {
						pal := palette()
						fIdx := focusedIdx.Get()
						idx := -1
						if bigScreen && fIdx >= 0 {
							idx = fIdx
						} else {
							idx = hoveredIdx.Get()
						}
						top := float32(0)
						if idx >= 0 && idx < len(slots) {
							top = slots[idx].top
						}
						if bigScreen && fIdx >= 0 {
							// Keep the ring, but don't tint the active page twice.
							fill := pal.focusBg
							if fIdx == selectedIndex() {
								fill = s.Transparent
							}
							return s.Of(
								s.Y(top),
								s.Background(fill),
								s.BorderWidth(tk.Focus.RingWidth),
								s.BorderColor(pal.focusRim),
								s.Shadow(pal.focusShadow),
							)
						}
						return s.Of(
							s.Y(top),
							s.Background(pal.hoverBg),
							s.BorderWidth(0),
						)
					}),
				)
		})

		// Layer 3: Foreground items and optional compact group dividers
		itemIdx := 0
		for _, entry := range entries {
			if entry.item == nil {
				title := entry.dividerTitle
				ui.Box().
					Role(ui.RoleNone).
					Label("Sidebar Group "+title).
					Tooltip(title).
					Style(
						s.Width(s.Fill),
						s.Height(SidebarDividerSlotH),
						s.Align(s.Center),
						s.Justify(s.Center),
						s.NoShrink(true),
					).Children(func() {
					ui.Box().
						Role(ui.RoleNone).
						Style(
							s.Width(24),
							s.Height(1),
							s.Radius(1),
							s.Dynamic(func() s.Attr {
								return s.Background(palette().divider)
							}),
						)
				})
				continue
			}

			idx := itemIdx
			item := items[idx]
			itemIdx++
			w.renderRailNavItem(item, idx, hoveredIdx, focusedIdx, palette, bigScreen, tileSize, iconSize, tileRadius)
		}
	})
}

func (w *WelcomeWindow) renderRailNavItem(
	item railNavItem,
	index int,
	hoveredIdx *ui.Signal[int],
	focusedIdx *ui.Signal[int],
	palette func() railPalette,
	bigScreen bool,
	tileSize float32,
	iconSize float32,
	tileRadius float32,
) {
	itemFocused := ui.NewSignal(false)
	activate := func() { w.activateRail(item.id, item.onClick) }
	if bigScreen {
		ui.OnCleanup(func() {
			if w.tvRail.Peek() == item.id {
				w.tvRail.Set("")
			}
		})
	}

	isActive := func() bool {
		return item.active != nil && item.active()
	}
	isFilled := func() bool {
		return isActive() || hoveredIdx.Get() == index || itemFocused.Get()
	}

	itemH := tileSize
	if item.showLabel && !bigScreen {
		itemH = SidebarLabeledItemH
	}

	ui.Column().
		Style(
			s.Width(s.Fill),
			s.Height(itemH),
			s.Align(s.Center),
			s.Justify(s.Start),
			s.Gap(SidebarLabelGap),
			s.ZIndex(2),
			s.NoShrink(true),
		).Children(func() {
		var btn ui.Element
		itemTransition := railIconColorTransition
		if bigScreen {
			itemTransition = tvRailItemTransition
		}
		btn = ui.ButtonBase().
			FocusRing(false).
			Label(item.label).
			OnClick(func() {
				mobileHapticSelection()
				activate()
			}).
			OnHover(func(in bool) {
				if in && hoveredIdx.Peek() != index {
					hoveredIdx.Set(index)
				}
			}).
			OnFocus(func(in bool) {
				itemFocused.Set(in)
				if in {
					focusedIdx.Set(index)
					if bigScreen {
						w.tvRail.Set(item.id)
					}
				} else {
					if focusedIdx.Peek() == index {
						focusedIdx.Set(-1)
					}
					if bigScreen && w.tvRail.Peek() == item.id {
						w.tvRail.Set("")
					}
				}
			}).
			Style(
				s.Position(s.Relative),
				s.Dynamic(func() s.Attr {
					if bigScreen && w.tvRail.Get() != "" {
						return s.Of(s.Width(tvDrawerWidth-(BigScreenRailWidth-tileSize)), s.Padding(0, (tileSize-iconSize)/2), s.Gap(18), s.Justify(s.Start))
					}
					return s.Of(s.Width(tileSize), s.Justify(s.Center))
				}),
				s.Height(tileSize),
				s.Radius(tileRadius),
				s.Align(s.Center),
				s.Background(s.Transparent),
				s.Cursor(s.CursorPointer),
				s.NoShrink(true),
				s.Dynamic(func() s.Attr { return ui.Animate(currentWelcomeAppearance().Transition(itemTransition)) }),
				s.Dynamic(func() s.Attr {
					pal := palette()
					txtColor := pal.iconInactive
					if isFilled() {
						txtColor = pal.iconActive
					} else if item.iconTint != nil {
						if tinted, ok := item.iconTint(pal); ok {
							txtColor = tinted
						}
					}
					return s.TextColor(txtColor)
				}),
			)

		if bigScreen {
			w.registerFocusElement(railScope, item.id, btn, false, activate)
		}
		if !bigScreen && (item.showTooltip || item.tooltip != "") {
			tip := item.tooltip
			if tip == "" {
				tip = item.label
			}
			side := ui.SideRight
			if ui.Untrack(isRightAlignedRail) {
				side = ui.SideLeft
			}
			btn.Tooltip(tip).TooltipPlacement(ui.Placement{
				Side:   side,
				Align:  s.Center,
				Offset: 8,
			})
		}

		if item.contextMenu != nil {
			btn.ContextMenu(item.contextMenu)
		}

		btn.Children(func() {
			iconEl := ui.Icon(func() *ui.SVG {
				if railIconFilled(currentWelcomeAppearance().IconStyle, isFilled()) {
					return item.icons.active
				}
				return item.icons.inactive
			}).
				Role(ui.RoleNone).
				Style(
					s.Width(iconSize),
					s.Height(iconSize),
					s.NoShrink(true),
				)
			if item.id != "" {
				iconEl.Label("Sidebar Icon " + item.id)
			}

			if bigScreen {
				ui.Show(func() bool { return w.tvRail.Get() != "" }, func() {
					ui.Text(item.label).Role(ui.RoleNone).Label("TV Navigation "+item.id).Style(
						s.Grow(1), s.MinWidth(0), s.FontSize(22), s.FontWeight(s.Semibold), s.SingleLine(true), s.Ellipsis("…"),
						ui.Animate(studio.BigScreenDrawerLabelTransition),
						s.Enter(s.Opacity(0), s.X(-8)),
						s.Exit(s.Opacity(0), s.X(-6)),
					)
				})
			}
			// Optional VidBee top-right indicator dot (top-2 right-2 h-2 w-2 rounded-full)
			if item.indicatorColor != nil {
				ui.Show(func() bool {
					_, ok := item.indicatorColor(palette())
					return ok
				}, func() {
					ui.Box().
						Role(ui.RoleNone).
						Label("Sidebar Indicator "+item.id).
						PassThrough(true).
						Style(
							s.Position(s.Absolute),
							s.Top(8),
							s.Right(8),
							s.Width(8),
							s.Height(8),
							s.Align(s.Center),
							s.Justify(s.Center),
						).Children(func() {
						ui.Show(func() bool {
							return item.indicatorPulse != nil && item.indicatorPulse()
						}, func() {
							renderPulsingDot(8, func() s.Color {
								c, _ := item.indicatorColor(palette())
								return c
							})
						}, func() {
							ui.Box().
								Role(ui.RoleNone).
								Style(
									s.Width(8),
									s.Height(8),
									s.Radius(4),
									s.Dynamic(func() s.Attr {
										c, _ := item.indicatorColor(palette())
										return s.Background(c)
									}),
								)
						})
					})
				})
			}

			if item.renderBadge != nil {
				ui.Box().
					Role(ui.RoleNone).
					PassThrough(true).
					Style(
						s.Position(s.Absolute),
						s.Top(3),
						s.Right(3),
					).Children(item.renderBadge)
			}
		})

		if item.showLabel {
			caption := item.caption
			if caption == "" {
				caption = item.label
			}
			lbl := ui.Text(caption).
				Role(ui.RoleNone).
				Style(
					s.Width(s.Fill),
					s.MaxWidth(SidebarRailWidth),
					s.Height(SidebarLabelHeight),
					s.Padding(0, 4),
					s.FontSize(11.5),
					s.FontWeight(s.Regular),
					s.LineHeight(1.2),
					s.SingleLine(true),
					s.Ellipsis("…"),
					s.TextAlign(s.Center),
					s.Dynamic(func() s.Attr {
						return s.TextColor(palette().labelMuted)
					}),
				)
			if item.id != "" {
				lbl.Label("Sidebar Label " + item.id)
			}
		}
	})
}

func renderRailCornerBadge(label, text, tone string, colors func() studio.Colors) {
	ui.Badge(text).
		Label(label).
		Style(
			s.Align(s.Center),
			s.Justify(s.Center),
			s.FontWeight(s.Bold),
			s.FontFeatures("tnum"),
			s.NoShrink(true),
			s.Dynamic(func() s.Attr {
				sc := colors()
				tk := currentLayoutTokens()
				h := float32(16)
				padX := float32(4.5)
				fs := float32(9.5)
				if tk.BigScreen {
					h = 22
					padX = 6
					fs = tk.Type.Badge
				}
				var bg s.Color
				switch tone {
				case "danger":
					bg = s.Hex("#EF4444")
				case "positive":
					bg = sc.Positive
				case "warning":
					bg = sc.Warning
				default:
					bg = sc.Brand
				}
				return s.Of(
					s.Height(h),
					s.MinWidth(h),
					s.Padding(0, padX),
					s.Radius(h/2),
					s.FontSize(fs),
					s.Background(bg),
					s.TextColor(s.Hex("#FFFFFF")),
				)
			}),
		)
}

func renderRailAugmentBadges(id string, augments []pluginui.SlotMutation, colors func() studio.Colors) {
	for _, aug := range augments {
		txt := mutationBadgeText(aug)
		if txt == "" {
			txt = strings.TrimSpace(aug.Surface.Title)
		}
		if txt == "" {
			continue
		}
		renderRailCornerBadge("Sidebar Badge "+id+" "+aug.ID, txt, mutationBadgeTone(aug), colors)
	}
}
