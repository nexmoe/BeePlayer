package welcome

import (
	"fmt"
	"math"
	"strings"
	"time"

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
	SidebarRailWidth     float32 = 80
	SidebarRailBorderW   float32 = 0
	SidebarItemTileSize  float32 = 48
	SidebarItemRadius    float32 = SidebarItemTileSize / 2
	SidebarItemIconSize  float32 = 20
	SidebarItemGap       float32 = 8
	SidebarLabelGap      float32 = 4
	SidebarLabelHeight   float32 = 14
	SidebarLabeledItemH  float32 = SidebarItemTileSize + SidebarLabelGap + SidebarLabelHeight
	SidebarDividerSlotH  float32 = 9
	SidebarBrandLogoBox  float32 = 48
	SidebarBrandLogoSize float32 = 40
	SidebarNavTileLeft   float32 = (SidebarRailWidth - SidebarItemTileSize) / 2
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
)

type railPalette struct {
	bg           s.Color
	divider      s.Color
	iconActive   s.Color
	iconInactive s.Color
	selectedBg   s.Color
	hoverBg      s.Color
	labelMuted   s.Color
	statusActive s.Color
	indicatorRed s.Color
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

// sidebarRailTopSpacer returns the top draggable spacer above the 48x48 brand
// container (which has 8 DIP vertical padding and centers the 40x40 logo mark).
// When window controls sit on the rail's edge (macOS traffic lights on the left),
// it clears tb.Bottom cleanly; on Windows/Linux with right-side caption buttons
// (tb.Left == 0) or fullscreen, it uses a compact 8 DIP spacer so the logo sits at
// Y=20 DIP (symmetric with its 20 DIP left/right inset inside the 80 DIP rail).
func sidebarRailTopSpacer(tb ui.TitleBar, rightAligned bool) float32 {
	hasControlsOnRailEdge := tb.Left > 0
	if rightAligned {
		hasControlsOnRailEdge = tb.Right > 0
	}
	if hasControlsOnRailEdge {
		return max(tb.Bottom, float32(22)) + 10
	}
	return 8
}

// renderWelcomeSidebarRail renders the VidBee-desktop-style 80 DIP icon rail
// with a pure solid background (no vibrancy/blur, no border), centered brand mark,
// Fluid Functionalism traveling highlights, vertically centered primary destinations,
// and bottom icon-only Settings & About actions.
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
	palette := func() railPalette {
		sc := colors()
		if isImmersive != nil && isImmersive() {
			if sc.Dark {
				return railPalette{
					bg:           s.Transparent,
					divider:      s.RGBA(255, 255, 255, 0.12),
					iconActive:   s.Hex("#FFFFFF"),
					iconInactive: s.RGBA(255, 255, 255, 0.62),
					selectedBg:   s.RGBA(255, 255, 255, 0.16),
					hoverBg:      s.RGBA(255, 255, 255, 0.08),
					labelMuted:   s.RGBA(255, 255, 255, 0.50),
					statusActive: sc.Brand,
					indicatorRed: s.Hex("#EF4444"),
				}
			}
			return railPalette{
				bg:           s.Transparent,
				divider:      s.RGBA(15, 23, 42, 0.10),
				iconActive:   s.Hex("#171717"),
				iconInactive: s.Hex("#6B7280"),
				selectedBg:   s.RGBA(15, 23, 42, 0.08),
				hoverBg:      s.RGBA(15, 23, 42, 0.045),
				labelMuted:   s.Hex("#50565C"),
				statusActive: sc.Brand,
				indicatorRed: s.Hex("#EF4444"),
			}
		}
		return resolveRailPalette(sc)
	}

	railFocused := ui.NewSignal(false)

	ui.Column().
		Label("Welcome Sidebar Rail").
		Style(
			s.Position(s.Relative),
			s.ZIndex(5),
			s.Height(s.Fill),
			s.MinHeight(0),
			s.NoShrink(true),
			s.Align(s.Center),
			s.Dynamic(func() s.Attr {
				wPx := SidebarRailWidth
				bg := palette().bg
				if w.isBigScreen() {
					tk := w.scaleTokens()
					wPx = tk.RailWidth
					if railFocused.Get() {
						wPx = tk.RailExpandedWidth
					}
					if w.isReducedGlass() && colors().Dark {
						bg = s.RGBA(12, 14, 20, 0.94)
					}
				}
				return s.Of(s.Width(wPx), s.Background(bg))
			}),
		).Children(func() {
		// Draggable top spacer: clears macOS traffic lights when present on this rail's
		// edge, and stays compact on Windows/Linux (right-side caption buttons) or fullscreen.
		ui.Box().DragWindow().Style(s.Dynamic(func() s.Attr {
			if w.isBigScreen() {
				return s.Of(s.Width(s.Fill), s.Height(BigScreenOverscanPadY), s.NoShrink(true))
			}
			top := sidebarRailTopSpacer(readTB(), isRightAlignedRail())
			return s.Of(s.Width(s.Fill), s.Height(top), s.NoShrink(true))
		}))

		// Brand header block: 48x48 icon container (40x40 BeePlayer mark, logo-only).
		ui.Column().
			DragWindow().
			Style(
				s.Width(s.Fill),
				s.NoShrink(true),
				s.Align(s.Center),
				s.Padding(8, 0, 8, 0),
			).Children(func() {
			ui.Box().
				Role(ui.RoleNone).
				Style(
					s.Width(SidebarBrandLogoBox),
					s.Height(SidebarBrandLogoBox),
					s.Align(s.Center),
					s.Justify(s.Center),
					s.NoShrink(true),
				).Children(func() {
				studio.BrandLogoMark(SidebarBrandLogoSize)
			})
		})

		// Scrollable primary navigation rail, vertically centered when items fit.
		navScroll := ui.ScrollView().
			Label("Welcome Navigation").
			Scrollbars(false).
			Style(
				s.Grow(1),
				s.MinHeight(0),
				s.Width(s.Fill),
			)
		navScrollSize := navScroll.Size()
		navScroll.Children(func() {
			ui.Column().
				Style(
					s.Width(s.Fill),
					s.Align(s.Center),
					s.Justify(s.Center),
					s.Padding(8, 0, 8, 0),
					s.Dynamic(func() s.Attr {
						if h := navScrollSize.Get().Height; h > 0 {
							return s.MinHeight(h)
						}
						return s.Attr{}
					}),
				).Children(func() {
				ui.Dynamic(func() {
					_ = w.pluginRev.Get()
					big := w.isBigScreen()
					entries := w.buildPrimaryRailEntries(colors)
					w.renderRailNavGroup("primary", entries, palette, big, railFocused)
				})
			})
		})

		// Bottom footer action group (Big Screen toggle, Settings & About).
		ui.Column().
			Style(
				s.Width(s.Fill),
				s.NoShrink(true),
				s.Align(s.Center),
				s.Dynamic(func() s.Attr {
					if w.isBigScreen() {
						return s.Padding(8, 0, BigScreenOverscanPadY+BigScreenGlyphBarHeight, 0)
					}
					return s.Padding(8, 0, 16, 0)
				}),
			).Children(func() {
			ui.Dynamic(func() {
				big := w.isBigScreen()
				bottomEntries := w.buildBottomRailEntries()
				w.renderRailNavGroup("bottom", bottomEntries, palette, big, railFocused)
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
				m.Item(i18n.T("welcome.sources.addBtn")).OnClick(func() { w.openAddSourceModal() })
			},
		}
	}

	downloadsItem := func(augs []pluginui.SlotMutation) *railNavItem {
		label := i18n.T("welcome.nav.downloads")
		copied := append([]pluginui.SlotMutation(nil), augs...)
		return &railNavItem{
			id:          NavDownloads,
			label:       label,
			tooltip:     label,
			icons:       builtinRailIconPair(NavDownloads),
			active:      func() bool { return w.isRailNavActive(NavDownloads) },
			onClick:     func() { w.SelectNav(NavDownloads) },
			showLabel:   false,
			showTooltip: true,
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
				if len(copied) > 0 {
					renderRailAugmentBadges(NavDownloads, copied, colors)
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
			{item: downloadsItem(nil)},
		}
	}

	evalCtx := w.slotEvalCtx()
	navRes := slots.ResolveSlot(pluginui.SlotWelcomeSidebarNav, []pluginui.BuiltinItem{
		{ID: NavHome, AnchorID: pluginui.AnchorWelcomeSidebarHome, Label: i18n.T("welcome.nav.home")},
		{ID: NavAllMedia, AnchorID: pluginui.AnchorWelcomeSidebarLibrary, Label: i18n.T("welcome.group.library")},
		{ID: NavDownloads, AnchorID: pluginui.AnchorWelcomeSidebarDownloads, Label: i18n.T("welcome.nav.downloads")},
	}, evalCtx)

	var (
		entries       []railNavEntry
		downloadsNode *pluginui.ResolvedItem
		groupOrder    []string
		groupedItems  = make(map[string][]pluginui.ResolvedItem)
	)

	// 1. Top ungrouped items (Home, Library, plus ungrouped plugin items)
	for _, it := range navRes.Items {
		if it.IsBuiltin() {
			switch it.ID {
			case NavHome:
				entries = append(entries, railNavEntry{item: homeItem(it.Augments)})
			case NavAllMedia:
				entries = append(entries, railNavEntry{item: libraryItem(it.Augments)})
			case NavDownloads:
				cp := it
				downloadsNode = &cp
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

	// 2. Ordered groups (Sources, Activity/Downloads, and plugin-contributed groups)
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
				if downloadsNode != nil {
					entries = append(entries, railNavEntry{item: downloadsItem(downloadsNode.Augments)})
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
	aboutLabel := i18n.T("settings.about.title")
	if aboutLabel == "" || aboutLabel == "settings.about.title" {
		aboutLabel = welcomeText("About", "关于")
	}

	entries := make([]railNavEntry, 0, 4)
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
				id:          "bigscreen",
				label:       bigLabel,
				tooltip:     bigLabel,
				icons:       builtinRailIconPair("bigscreen"),
				active:      func() bool { return w.isBigScreen() },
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
		railNavEntry{
			item: &railNavItem{
				id:          NavAbout,
				label:       aboutLabel,
				tooltip:     aboutLabel,
				icons:       builtinRailIconPair("about"),
				active:      func() bool { return w.isRailNavActive(NavAbout) },
				onClick:     func() { w.SelectNav(NavAbout) },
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
	default:
		return nav == id
	}
}

func (w *WelcomeWindow) renderRailNavGroup(groupName string, entries []railNavEntry, palette func() railPalette, bigScreen bool, railFocused *ui.Signal[bool]) {
	if len(entries) == 0 {
		return
	}

	tileSize := SidebarItemTileSize
	iconSize := SidebarItemIconSize
	tileLeft := SidebarNavTileLeft
	tileRadius := SidebarItemRadius
	if bigScreen {
		tileSize = BigScreenRailTileSize
		iconSize = BigScreenRailIconSize
		tileLeft = (BigScreenRailWidth - tileSize) / 2
		tileRadius = 16
	}

	// Pre-compute deterministic Y slot coordinates for every item tile inside the group so the
	// traveling selected/hover highlights glide instantaneously with zero measurement lag.
	var (
		items []railNavItem
		slots []railItemSlot
		curY  float32
	)
	for i, e := range entries {
		if i > 0 {
			curY += SidebarItemGap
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
			center := sl.top + SidebarItemTileSize/2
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
			s.Gap(SidebarItemGap),
		).
		OnPointerMove(func(_, y float32) {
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
		// Layer 1: Traveling Selected Highlight (bg-primary/10 rounded-2xl, spring.moderate 160ms)
		ui.Show(func() bool { return !bigScreen && selectedIndex() >= 0 }, func() {
			ui.Box().
				Role(ui.RoleNone).
				Label("Sidebar Selected Highlight "+groupName).
				PassThrough(true).
				Style(
					s.Position(s.Absolute),
					s.Top(0),
					s.Left(tileLeft),
					s.Width(tileSize),
					s.Height(tileSize),
					s.Radius(tileRadius),
					s.ZIndex(0),
					ui.Animate(studio.SidebarSelectedTransition),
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
						)
					}),
				)
		})

		// Layer 2: Traveling Proximity-Hover Highlight (bg-hover rounded-2xl, spring.fast 80ms)
		ui.Show(func() bool { return !bigScreen && hoveredIdx.Get() >= 0 }, func() {
			ui.Box().
				Role(ui.RoleNone).
				Label("Sidebar Hover Highlight "+groupName).
				PassThrough(true).
				Style(
					s.Position(s.Absolute),
					s.Top(0),
					s.Left(tileLeft),
					s.Width(tileSize),
					s.Height(tileSize),
					s.Radius(tileRadius),
					s.ZIndex(1),
					ui.Animate(studio.SidebarHoverTransition),
					s.Enter(s.Opacity(0)),
					s.Exit(s.Opacity(0)),
					s.Dynamic(func() s.Attr {
						idx := hoveredIdx.Get()
						top := float32(0)
						if idx >= 0 && idx < len(slots) {
							top = slots[idx].top
						}
						return s.Of(
							s.Y(top),
							s.Background(palette().hoverBg),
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
			w.renderRailNavItem(item, idx, hoveredIdx, palette, bigScreen, tileSize, iconSize, tileRadius, railFocused)
		}
	})
}

func (w *WelcomeWindow) renderRailNavItem(
	item railNavItem,
	index int,
	hoveredIdx *ui.Signal[int],
	palette func() railPalette,
	bigScreen bool,
	tileSize float32,
	iconSize float32,
	tileRadius float32,
	railFocused *ui.Signal[bool],
) {
	itemFocused := ui.NewSignal(false)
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
		btn := ui.ButtonBase().
			Label(item.label).
			OnClick(func() {
				if item.onClick != nil {
					item.onClick()
				}
			}).
			OnHover(func(in bool) {
				if in && hoveredIdx.Peek() != index {
					hoveredIdx.Set(index)
				}
			}).
			OnFocus(func(in bool) {
				itemFocused.Set(in)
				if railFocused != nil {
					railFocused.Set(in)
				}
			}).
			Style(
				s.Position(s.Relative),
				s.Height(tileSize),
				s.Radius(tileRadius),
				s.Align(s.Center),
				s.Cursor(s.CursorPointer),
				s.NoShrink(true),
				ui.Animate(railIconColorTransition),
				s.Dynamic(func() s.Attr {
					pal := palette()
					txtColor := pal.iconInactive
					if isFilled() {
						txtColor = pal.iconActive
					}
					if !bigScreen {
						return s.Of(
							s.Width(tileSize),
							s.Justify(s.Center),
							s.Background(s.Transparent),
							s.TextColor(txtColor),
						)
					}
					expanded := railFocused != nil && railFocused.Get()
					bg := s.Transparent
					if isActive() {
						bg = pal.selectedBg
					} else if hoveredIdx.Get() == index {
						bg = pal.hoverBg
					}
					attrs := []s.Attr{
						s.TextColor(txtColor),
						s.Background(bg),
						s.Direction(s.Horizontal),
					}
					if expanded {
						attrs = append(attrs, s.Width(BigScreenRailExpandedWidth-24), s.Padding(0, 16), s.Justify(s.Start), s.Gap(14))
					} else {
						attrs = append(attrs, s.Width(tileSize), s.Justify(s.Center))
					}
					if itemFocused.Get() {
						attrs = append(attrs,
							s.BorderWidth(BigScreenFocusRingWidth),
							s.BorderColor(s.Hex("#FFFFFF")),
							s.Scale(BigScreenFocusScale),
						)
					}
					return s.Of(attrs...)
				}),
			)

		if bigScreen {
			w.registerFocusElement("rail", item.id, btn, false, item.onClick)
		}
		if item.showTooltip {
			tip := item.tooltip
			if tip == "" {
				tip = item.label
			}
			btn.Tooltip(tip).TooltipPlacement(ui.Placement{
				Side:   ui.SideRight,
				Align:  s.Center,
				Offset: 8,
			})
		} else if item.tooltip != "" {
			btn.Tooltip(item.tooltip).TooltipPlacement(ui.Placement{
				Side:   ui.SideRight,
				Align:  s.Center,
				Offset: 8,
			})
		}

		if item.contextMenu != nil {
			btn.ContextMenu(item.contextMenu)
		}

		btn.Children(func() {
			iconEl := ui.Icon(func() *ui.SVG {
				if isFilled() {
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
				ui.Show(func() bool { return railFocused != nil && railFocused.Get() }, func() {
					ui.Text(item.label).
						Role(ui.RoleNone).
						Label("BigScreen Rail Label "+item.id).
						Style(
							s.FontSize(19),
							s.FontWeight(s.Semibold),
							s.SingleLine(true),
							s.Ellipsis("…"),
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
			s.Height(16),
			s.MinWidth(16),
			s.Padding(0, 4.5),
			s.Radius(8),
			s.Align(s.Center),
			s.Justify(s.Center),
			s.FontSize(9.5),
			s.FontWeight(s.Semibold),
			s.FontFeatures("tnum"),
			s.NoShrink(true),
			s.Dynamic(func() s.Attr {
				sc := colors()
				switch tone {
				case "danger":
					return s.Of(s.Background(s.Hex("#EF4444")), s.TextColor(s.Hex("#FFFFFF")))
				case "positive":
					return s.Of(s.Background(sc.Positive), s.TextColor(s.Hex("#FFFFFF")))
				case "warning":
					return s.Of(s.Background(sc.Warning), s.TextColor(s.Hex("#FFFFFF")))
				default:
					return s.Of(s.Background(sc.Brand), s.TextColor(s.Hex("#FFFFFF")))
				}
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
