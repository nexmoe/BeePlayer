package welcome

import (
	"context"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/mobilebridge"
	"github.com/nexmoe/BeePlayer/internal/platform"
	"github.com/nexmoe/BeePlayer/internal/ui/studio"
)

const (
	nativeTabHome     = 0
	nativeTabLibrary  = 1
	nativeTabSources  = 2
	nativeTabMe       = 3
	nativeTabSettings = 4
)

// nativeTabSpec defines one root tab in iOS's native UITabBarController (mygo.NewTabs).
type nativeTabSpec struct {
	nav    string
	symbol string
	title  func() string
}

func cleanNativeTabTitle(raw string) string {
	return strings.TrimSpace(strings.TrimRight(raw, "…."))
}

// nativeIOSTabSpecs returns the 5 canonical BeePlayer root tabs rendered with
// BeePlayer's exact Kubai Line template icons so UIKit draws native Liquid Glass
// bottom/floating/vertical tab bars across iPhone, iPad, and iPhone Duo.
func nativeIOSTabSpecs() []nativeTabSpec {
	return []nativeTabSpec{
		{
			nav:    NavHome,
			symbol: "",
			title:  func() string { return cleanNativeTabTitle(i18n.T("welcome.nav.home")) },
		},
		{
			nav:    NavAllMedia,
			symbol: "",
			title:  func() string { return cleanNativeTabTitle(i18n.T("welcome.group.library")) },
		},
		{
			nav:    NavSources,
			symbol: "",
			title:  func() string { return cleanNativeTabTitle(i18n.T("welcome.group.sources")) },
		},
		{
			nav:    NavMe,
			symbol: "",
			title:  func() string { return cleanNativeTabTitle(i18n.T("welcome.nav.me")) },
		},
		{
			nav:    NavSettings,
			symbol: "",
			title:  func() string { return cleanNativeTabTitle(i18n.T("welcome.footer.settings")) },
		},
	}
}

// nativeIOSTabTitles returns the 5 localized tab bar item titles applied via
// mobilebridge.SetTabBarTitles (without enabling UIKit's root UINavigationBar).
func nativeIOSTabTitles() []string {
	specs := nativeIOSTabSpecs()
	titles := make([]string, len(specs))
	for i, spec := range specs {
		titles[i] = spec.title()
	}
	return titles
}

// buildNativeIOSTabItem constructs a mygo.TabItem with empty Title (so MyGo sets
// barAtRoot = false and UIKit never shows a root large-title UINavigationBar)
// and BeePlayer's exact Kubai Line 72x72 @3x template icon PNG.
func buildNativeIOSTabItem(spec nativeTabSpec, win *mygo.Window) mygo.TabItem {
	return mygo.TabItem{
		Title:  "",
		Symbol: "",
		Icon:   nativeTabIconPNG(spec.nav),
		Window: win,
	}
}

// nativeTabIndexForNav maps any WelcomeWindow navigation ID (including library
// categories, source browser routes, About, and plugin pages) to its owning iOS tab index.
func nativeTabIndexForNav(nav string) int {
	if _, ok := ParseSourceNavID(nav); ok {
		return nativeTabSources
	}
	if _, ok := ParsePluginNavID(nav); ok {
		return nativeTabHome
	}
	switch nav {
	case NavAllMedia, NavMovies, NavSeries, NavVideos:
		return nativeTabLibrary
	case NavSources:
		return nativeTabSources
	case NavMe, NavRecents, NavFavorites, NavDownloads:
		return nativeTabMe
	case NavSettings:
		return nativeTabSettings
	default:
		return nativeTabHome
	}
}

func nativeTabNavForIndex(idx int) string {
	specs := nativeIOSTabSpecs()
	if idx < 0 || idx >= len(specs) {
		return NavHome
	}
	return specs[idx].nav
}

type nativeTabsState struct {
	mu           sync.Mutex
	tabs         *mygo.Tabs
	tabWins      []*mygo.Window
	activeIdx    int
	offSelect    func()
	tabBarHidden bool
	setTabBarFn  func(hidden bool) // optional test hook; nil calls mobilebridge.SetTabBarHidden
	selectTabFn  func(idx int)     // optional test hook; called when syncing native tab selection
	auxSheet     *mygo.Sheet
	auxSheetWin  *mygo.Window
	override     int // 0 = auto, 1 = force enabled, 2 = force disabled (tests)
}

var nativeTabCtxRegistry sync.Map // map[*ui.Context]bool

func registerNativeTabContext(c *ui.Context) func() {
	if c == nil {
		return func() {}
	}
	nativeTabCtxRegistry.Store(c, true)
	var once sync.Once
	return func() {
		once.Do(func() {
			nativeTabCtxRegistry.Delete(c)
		})
	}
}

// isNativeTabUIContext reports whether the current mounted UI view is rendered
// inside an iOS native UITabBarController tab window (where UIKit owns both the
// tab/vertical bar chrome and the root navigation bar).
func isNativeTabUIContext() bool {
	if c := currentUIContextSafe(); c != nil {
		_, ok := nativeTabCtxRegistry.Load(c)
		return ok
	}
	return false
}

// useNativeIOSTabs reports whether WelcomeWindow should host its 5 primary routes
// inside iOS's native UITabBarController (mygo.NewTabs). Desktop & Android keep
// their adaptive Go rail/bottom-nav navigation.
func (w *WelcomeWindow) useNativeIOSTabs() bool {
	if w == nil {
		return false
	}
	if w.isBigScreenPeek() || platform.IsTVOrBigScreen() {
		return false
	}
	w.nativeTabs.mu.Lock()
	override := w.nativeTabs.override
	w.nativeTabs.mu.Unlock()
	switch override {
	case 1:
		return true
	case 2:
		return false
	}
	if w.goos != "" {
		return w.goos == "ios"
	}
	return defaultUseNativeIOSTabs()
}

func (w *WelcomeWindow) hasNativeTabs() bool {
	if w == nil {
		return false
	}
	w.nativeTabs.mu.Lock()
	defer w.nativeTabs.mu.Unlock()
	return (w.nativeTabs.tabs != nil && len(w.nativeTabs.tabWins) > 0) || w.nativeTabs.setTabBarFn != nil
}

func (w *WelcomeWindow) activeNativeTabWindow() *mygo.Window {
	w.nativeTabs.mu.Lock()
	defer w.nativeTabs.mu.Unlock()
	if len(w.nativeTabs.tabWins) == 0 {
		return nil
	}
	idx := w.nativeTabs.activeIdx
	if idx < 0 || idx >= len(w.nativeTabs.tabWins) {
		idx = 0
	}
	win := w.nativeTabs.tabWins[idx]
	if win != nil && !win.IsDestroyed() {
		return win
	}
	for _, cand := range w.nativeTabs.tabWins {
		if cand != nil && !cand.IsDestroyed() {
			return cand
		}
	}
	return nil
}

func (w *WelcomeWindow) nativeWindowForHost() *mygo.Window {
	return w.activeNativeTabWindow()
}

// showNativeIOSTabs constructs 5 Hidden tab windows with BeePlayer's Kubai Line
// template icons and mounts them in iOS's native UITabBarController via mygo.NewTabs.
// Root tab WindowOptions and TabItem pass Title: "" so MyGo keeps barAtRoot = false
// (no giant UIKit root UINavigationBar), then mobilebridge.SetTabBarTitles populates
// each UITabBarItem.title cleanly on the bottom Liquid Glass tab bar.
func (w *WelcomeWindow) showNativeIOSTabs() *mygo.Window {
	if existing := w.activeNativeTabWindow(); existing != nil {
		w.syncNativeTabSelection(w.selectedNav.Peek())
		return existing
	}

	pref := w.readThemePref()
	bgHex := welcomeWindowBgHex(pref)
	specs := nativeIOSTabSpecs()
	tabWins := make([]*mygo.Window, len(specs))
	tabItems := make([]mygo.TabItem, len(specs))

	for i, spec := range specs {
		idx := i
		tabNav := spec.nav
		win := mygo.NewWindow(mygo.WindowOptions{
			Title:           "",
			BackgroundColor: bgHex,
			Hidden:          true,
			Content:         ui.View(w.viewForNativeTab(idx, tabNav)),
		})
		win.OnFileDrop(func(e *mygo.FileDropEvent) {
			if e == nil || len(e.Paths) == 0 || w.IsPlayerFullScreen() {
				return
			}
			w.handleDroppedPaths(e.Paths)
		})
		tabWins[idx] = win
		tabItems[idx] = buildNativeIOSTabItem(spec, win)
	}

	tabs, err := mygo.NewTabs(tabItems...)
	if err != nil {
		// Clean up created hidden windows and fall back cleanly to single window.
		for _, win := range tabWins {
			if win != nil && !win.IsDestroyed() {
				win.Close()
			}
		}
		return nil
	}

	titles := nativeIOSTabTitles()
	go func() {
		_ = mobilebridge.SetTabBarTitles(context.Background(), titles)
	}()

	initialIdx := nativeTabIndexForNav(w.selectedNav.Peek())
	offSelect := tabs.OnSelect(func(idx int) {
		w.handleNativeTabSelected(idx)
	})

	w.nativeTabs.mu.Lock()
	w.nativeTabs.tabs = tabs
	w.nativeTabs.tabWins = tabWins
	w.nativeTabs.activeIdx = initialIdx
	w.nativeTabs.offSelect = offSelect
	w.nativeTabs.mu.Unlock()

	if w.nativeActiveTab != nil {
		w.poster.post(func() {
			w.nativeActiveTab.Set(initialIdx)
		})
	}

	w.mu.Lock()
	w.win = tabWins[initialIdx]
	w.mu.Unlock()

	if initialIdx != 0 {
		tabs.Select(initialIdx)
	}
	return tabWins[initialIdx]
}

func (w *WelcomeWindow) handleNativeTabSelected(idx int) {
	specs := nativeIOSTabSpecs()
	if idx < 0 || idx >= len(specs) {
		return
	}
	w.nativeTabs.mu.Lock()
	w.nativeTabs.activeIdx = idx
	var activeWin *mygo.Window
	if idx < len(w.nativeTabs.tabWins) {
		activeWin = w.nativeTabs.tabWins[idx]
	}
	w.nativeTabs.mu.Unlock()

	if activeWin != nil {
		w.mu.Lock()
		w.win = activeWin
		w.mu.Unlock()
	}

	targetNav := specs[idx].nav
	w.poster.post(func() {
		if w.nativeActiveTab != nil && w.nativeActiveTab.Peek() != idx {
			w.nativeActiveTab.Set(idx)
		}
		if targetNav == NavSettings {
			w.OpenSettings("")
			return
		}
		if nativeTabIndexForNav(w.selectedNav.Peek()) != idx {
			w.selectNavInternal(targetNav, false)
		} else if w.detailID.Peek() != "" {
			w.PopDetail()
		}
	})
}

func (w *WelcomeWindow) syncNativeTabSelection(navID string) {
	idx := nativeTabIndexForNav(navID)
	w.nativeTabs.mu.Lock()
	tabs := w.nativeTabs.tabs
	selectHook := w.nativeTabs.selectTabFn
	changed := w.nativeTabs.activeIdx != idx
	if tabs != nil || selectHook != nil {
		w.nativeTabs.activeIdx = idx
	}
	var activeWin *mygo.Window
	if tabs != nil && idx >= 0 && idx < len(w.nativeTabs.tabWins) {
		activeWin = w.nativeTabs.tabWins[idx]
	}
	w.nativeTabs.mu.Unlock()

	if activeWin != nil {
		w.mu.Lock()
		w.win = activeWin
		w.mu.Unlock()
	}
	if w.nativeActiveTab != nil && w.nativeActiveTab.Peek() != idx {
		w.nativeActiveTab.Set(idx)
	}
	if selectHook != nil {
		selectHook(idx)
	}
	if tabs != nil && changed {
		tabs.Select(idx)
	}
}

func (w *WelcomeWindow) syncNativeTabTitles() {
	if !w.hasNativeTabs() {
		return
	}
	titles := nativeIOSTabTitles()
	go func() {
		_ = mobilebridge.SetTabBarTitles(context.Background(), titles)
	}()
}

func (w *WelcomeWindow) applyNativeTabsTheme(canvasHex string) {
	w.nativeTabs.mu.Lock()
	wins := append([]*mygo.Window(nil), w.nativeTabs.tabWins...)
	auxWin := w.nativeTabs.auxSheetWin
	w.nativeTabs.mu.Unlock()
	for _, win := range wins {
		if win != nil && !win.IsDestroyed() {
			_ = win.SetBackgroundColor(canvasHex)
		}
	}
	if auxWin != nil && !auxWin.IsDestroyed() {
		_ = auxWin.SetBackgroundColor(canvasHex)
	}
}

func (w *WelcomeWindow) closeNativeIOSTabs() {
	w.nativeTabs.mu.Lock()
	off := w.nativeTabs.offSelect
	sheet := w.nativeTabs.auxSheet
	wins := w.nativeTabs.tabWins
	w.nativeTabs.tabs = nil
	w.nativeTabs.tabWins = nil
	w.nativeTabs.offSelect = nil
	w.nativeTabs.tabBarHidden = false
	w.nativeTabs.auxSheet = nil
	w.nativeTabs.auxSheetWin = nil
	w.nativeTabs.mu.Unlock()

	if off != nil {
		off()
	}
	if sheet != nil {
		sheet.Dismiss()
	}
	for _, win := range wins {
		if win != nil && !win.IsDestroyed() {
			win.Close()
		}
	}
}

func (w *WelcomeWindow) setNativeTabBarHidden(hidden bool) {
	w.nativeTabs.mu.Lock()
	w.nativeTabs.tabBarHidden = hidden
	hook := w.nativeTabs.setTabBarFn
	w.nativeTabs.mu.Unlock()
	if hook != nil {
		hook(hidden)
		return
	}
	go func() {
		_ = mobilebridge.SetTabBarHidden(context.Background(), hidden)
	}()
}

// pushNativePlayerWindow hides UIKit's native UITabBar while the fullscreen
// embedded player renders directly inside the active tab (zero pushed UIKit
// UINavigationController screen, zero duplicate nav bar, and zero iOS 26
// swipe-right pop hijack).
func (w *WelcomeWindow) pushNativePlayerWindow(host PlayerRouteHost) bool {
	if host == nil || !w.hasNativeTabs() {
		return false
	}
	w.setNativeTabBarHidden(true)
	return true
}

// popNativePlayerWindow restores UIKit's native UITabBar when leaving the
// in-tab fullscreen player.
func (w *WelcomeWindow) popNativePlayerWindow(_ bool) bool {
	if !w.hasNativeTabs() {
		return false
	}
	w.setNativeTabBarHidden(false)
	return true
}

// presentNativeAuxSheet presents an auxiliary view using UIKit's native
// UISheetPresentationController (mygo.PresentSheet) with medium (0.6) & large (1.0)
// detents, native grabber, and interactive swipe-down dismissal.
func (w *WelcomeWindow) presentNativeAuxSheet(title string, view func()) bool {
	if view == nil || !w.hasNativeTabs() {
		return false
	}
	parent := w.nativeWindowForHost()
	if parent == nil {
		return false
	}

	w.dismissNativeAuxSheet()

	pref := w.readThemePref()
	bgHex := welcomeWindowBgHex(pref)
	if strings.TrimSpace(title) == "" {
		title = "BeePlayer"
	}

	var sheetWin *mygo.Window
	sheetWin = mygo.NewWindow(mygo.WindowOptions{
		Title:           title,
		Hidden:          true,
		BackgroundColor: bgHex,
		Content: ui.View(func() {
			w.poster.bind()
			c := ui.Current()
			var sysDark ui.Reader[bool]
			if c != nil {
				sysDark = ui.NewMemo(func() bool { return c.Theme().Dark })
			}
			themePref := w.watchThemePref()
			uiTheme := ui.NewMemo(func() *ui.Theme {
				_ = w.pluginRev.Get()
				osDark := true
				if sysDark != nil {
					osDark = sysDark.Get()
				}
				if tm := w.pluginThemes(); tm != nil {
					return studioColorsToUITheme(tm.ResolveStudioColors(themePref.Get(), osDark))
				}
				return studio.ResolveTheme(themePref.Get(), osDark)
			})
			colors := func() studio.Colors {
				_ = w.pluginRev.Get()
				osDark := true
				if sysDark != nil {
					osDark = sysDark.Get()
				}
				if tm := w.pluginThemes(); tm != nil {
					return tm.ResolveStudioColors(themePref.Get(), osDark)
				}
				return studio.ResolveColors(themePref.Get(), osDark)
			}
			ui.Themed(uiTheme).
				Label("Native Aux Sheet Root").
				Style(
					s.Position(s.Relative),
					s.Width(s.Fill),
					s.Height(s.Fill),
					s.MinHeight(0),
					s.Dynamic(func() s.Attr {
						sc := colors()
						return s.Of(s.Background(sc.Canvas), s.TextColor(sc.TextPrimary))
					}),
				).Children(func() {
				ui.Box().
					Role(ui.RoleNone).
					PassThrough(true).
					Style(
						s.Position(s.Absolute),
						s.ZIndex(0),
						s.Dynamic(func() s.Attr {
							return s.Of(
								fullBleedSafeAreaAttr(viewportSafeArea()),
								s.Background(colors().Canvas),
							)
						}),
					)
				ui.Box().
					Style(
						s.Position(s.Relative),
						s.ZIndex(1),
						s.Width(s.Fill),
						s.Height(s.Fill),
						s.MinHeight(0),
					).Children(view)
			})
		}),
	})

	sheet := mygo.PresentSheet(parent, sheetWin, mygo.SheetOptions{
		Detents: []float64{0.6, 1.0},
	})

	sheetWin.OnClosed(func() {
		w.nativeTabs.mu.Lock()
		isCurrent := w.nativeTabs.auxSheetWin == sheetWin
		if isCurrent {
			w.nativeTabs.auxSheet = nil
			w.nativeTabs.auxSheetWin = nil
		}
		w.nativeTabs.mu.Unlock()
		if !isCurrent {
			return
		}
		w.auxSheetMu.Lock()
		w.auxSheetView = nil
		w.auxSheetMu.Unlock()
		w.poster.post(func() {
			if w.auxSheetOpen != nil && w.auxSheetOpen.Peek() {
				w.auxSheetOpen.Set(false)
				w.auxSheetRev.Set(w.auxSheetRev.Peek() + 1)
			}
		})
	})

	w.nativeTabs.mu.Lock()
	w.nativeTabs.auxSheet = sheet
	w.nativeTabs.auxSheetWin = sheetWin
	w.nativeTabs.mu.Unlock()
	return true
}

func (w *WelcomeWindow) dismissNativeAuxSheet() bool {
	w.nativeTabs.mu.Lock()
	sheet := w.nativeTabs.auxSheet
	w.nativeTabs.auxSheet = nil
	w.nativeTabs.auxSheetWin = nil
	w.nativeTabs.mu.Unlock()
	if sheet == nil {
		return false
	}
	sheet.Dismiss()
	return true
}

// viewForNativeTab builds the root MyGo view for one native iOS tab window
// hosted inside UITabBarController. Both renderWelcomeSidebarRail and
// renderWelcomeBottomNavBar are omitted because iOS's native UITabBarController
// provides the bottom / floating / iPhone Duo vertical navigation bar.
func (w *WelcomeWindow) viewForNativeTab(tabIdx int, tabNav string) func() {
	return func() {
		w.poster.bind()
		c := ui.Current()
		unregNative := registerNativeTabContext(c)
		viewCtx, viewCancel := context.WithCancel(context.Background())

		// Only Tab 0 owns shared window-level plugin/library subscriptions so 5
		// mounted tab windows never multiply background subscriptions.
		if tabIdx == nativeTabHome {
			w.bindPluginSubscriptions()
			w.watchLibraryGridLimit()
			if w.deps.History != nil {
				ui.OnCleanup(w.deps.History.Subscribe(func(recentChanged bool) {
					if recentChanged {
						w.Refresh()
					}
				}))
			}
			type splitRefreshProvider interface {
				SubscribeData(fn func()) func()
				SubscribeProgress(fn func()) func()
			}
			if split, ok := w.deps.Library.(splitRefreshProvider); ok {
				if unsub := split.SubscribeData(func() { w.Refresh() }); unsub != nil {
					ui.OnCleanup(unsub)
				}
				if unsub := split.SubscribeProgress(func() { w.RefreshProgress() }); unsub != nil {
					ui.OnCleanup(unsub)
				}
			} else {
				if w.deps.Library != nil {
					if unsub := w.deps.Library.Subscribe(func() { w.Refresh() }); unsub != nil {
						ui.OnCleanup(unsub)
					}
				}
				if w.deps.Sources != nil {
					if unsub := w.deps.Sources.Subscribe(func() { w.Refresh() }); unsub != nil {
						ui.OnCleanup(unsub)
					}
				}
				if w.deps.Downloads != nil {
					if unsub := w.deps.Downloads.Subscribe(func() { w.Refresh() }); unsub != nil {
						ui.OnCleanup(unsub)
					}
				}
			}
			w.sourceProvider = nil
			w.reconcileSourceStatuses(w.sources())
			ui.Watch(w.libraryCategory.Get, func(next, prev LibraryCategory) {
				if next != CategoryAll {
					w.cancelPluginSearch()
				}
			})
			ui.Watch(w.searchQuery.Get, func(next, prev string) {
				if strings.TrimSpace(next) == "" {
					w.cancelPluginSearch()
					if w.searchSort.Peek() != SortRelevance {
						w.searchSort.Set(SortRelevance)
					}
					return
				}
				if w.detailID.Peek() != "" {
					w.PopDetail()
				}
				if !isLibraryNav(w.selectedNav.Peek()) {
					w.libraryCategory.Set(CategoryAll)
					w.resetLibraryFilters()
					w.pluginRouteStack.Set(nil)
					w.closeRematchDialog()
					w.selectedNav.Set(NavAllMedia)
				}
				w.syncNativeTabSelection(NavAllMedia)
			})
		}

		if tabIdx == nativeTabHome {
			activeCoverTag := ui.NewMemo(func() string {
				if w.detailID.Get() != "" {
					return w.detailCoverTag.Get()
				}
				return w.detailReturningTag.Get()
			})
			w.coverMorphSel = ui.NewSelector(activeCoverTag)
		}

		ui.OnCleanup(func() {
			unregNative()
			viewCancel()
			if tabIdx == nativeTabHome {
				w.coverMorphSel = nil
				w.cancelPluginSearch()
				w.clearScanDoneTimers()
				w.clearDefaultPlayerTimer()
				w.sourceForm.cancelMediaAuth()
				w.unbindPluginSubscriptions()
			}
		})

		var titleBar ui.Reader[ui.TitleBar]
		var sysDark ui.Reader[bool]
		if c != nil {
			titleBar = c.TitleBar()
			_ = c.Locale()
			sysDark = ui.NewMemo(func() bool { return c.Theme().Dark })
		}

		themePref := w.watchThemePref()
		uiTheme := ui.NewMemo(func() *ui.Theme {
			_ = w.pluginRev.Get()
			osDark := true
			if sysDark != nil {
				osDark = sysDark.Get()
			}
			if tm := w.pluginThemes(); tm != nil {
				return studioColorsToUITheme(tm.ResolveStudioColors(themePref.Get(), osDark))
			}
			return studio.ResolveTheme(themePref.Get(), osDark)
		})
		colors := func() studio.Colors {
			_ = w.pluginRev.Get()
			osDark := true
			if sysDark != nil {
				osDark = sysDark.Get()
			}
			if tm := w.pluginThemes(); tm != nil {
				return tm.ResolveStudioColors(themePref.Get(), osDark)
			}
			return studio.ResolveColors(themePref.Get(), osDark)
		}

		isActiveTab := func() bool {
			if w.nativeActiveTab != nil {
				return w.nativeActiveTab.Get() == tabIdx
			}
			return nativeTabIndexForNav(w.effectiveBrowseNav()) == tabIdx
		}
		isImmersiveDetail := func() bool {
			return isActiveTab() && w.detailID.Get() != ""
		}
		isImmersiveHome := func() bool {
			if tabNav != NavHome || isImmersiveDetail() {
				return false
			}
			curNav := w.effectiveBrowseNav()
			if curNav == NavAbout {
				return false
			}
			if _, isPlugin := ParsePluginNavID(curNav); isPlugin {
				return false
			}
			return w.hasHomeSpotlight()
		}
		isImmersiveAny := func() bool {
			return isImmersiveDetail() || isImmersiveHome()
		}

		// Keep native SystemBars and window backing color in sync.
		ui.Effect(func() {
			if !isActiveTab() {
				return
			}
			_ = w.pluginRev.Get()
			pref := themePref.Get()
			sc := colors()
			fullscreenPlayer := w.playerOpen.Get() && !w.playerMinimized.Get()
			barStyle := ResolveSystemBarStyle(sc.Dark, isImmersiveAny(), fullscreenPlayer)
			w.applyWindowTheme(pref, false, colorToHex(sc.Canvas), barStyle)
		})

		studio.ToastViewport(colors, studio.ToastViewportOptions{
			Placement:    studio.ToastTopCenter,
			DismissLabel: func() string { return i18n.T("common.dismiss") },
		})

		ui.Themed(uiTheme).
			Label("Native Tab Root "+tabNav).
			Style(
				s.Position(s.Relative),
				s.Width(s.Fill),
				s.Height(s.Fill),
				s.MinHeight(0),
				s.Direction(s.Vertical),
				s.Align(s.Stretch),
				s.Dynamic(func() s.Attr {
					sc := colors()
					return s.Of(
						s.Background(sc.Canvas),
						s.TextColor(sc.TextPrimary),
					)
				}),
			).Children(func() {
			// Edge-to-edge root canvas bleed behind UIKit's translucent top nav bar,
			// Dynamic Island, landscape notch, and native Liquid Glass tab bar.
			ui.Box().
				Role(ui.RoleNone).
				Label("Welcome Root Canvas Bleed").
				PassThrough(true).
				Style(
					s.Position(s.Absolute),
					s.ZIndex(0),
					s.Dynamic(func() s.Attr {
						return s.Of(
							fullBleedSafeAreaAttr(viewportSafeArea()),
							s.Background(colors().Canvas),
						)
					}),
				)

			// Full-Window Cinema Cover Backdrop for Home Spotlight & Detail Hero.
			ui.Show(isImmersiveAny, func() {
				w.renderFullWindowBackdrop(viewCtx, isImmersiveHome, isImmersiveDetail, colors)
			})

			// Primary Browse Stage for this native tab (NO Go sidebar rail, NO Go bottom nav bar).
			// Extends behind UIKit's floating Liquid Glass dock on all floating dock edges
			// (left, right, and bottom) so horizontal shelves and vertical scrolls glide
			// seamlessly underneath the translucent dock with zero hard clip line.
			ui.Box().
				Role(ui.RoleNone).
				Label("Welcome Browse Stage Viewport").
				Style(
					s.Position(s.Absolute),
					s.Top(0),
					s.ZIndex(2),
					s.Overflow(s.Clip),
					s.Dynamic(func() s.Attr {
						safe := viewportSafeArea()
						bg := colors().Canvas
						if isImmersiveAny() {
							bg = s.Transparent
						}
						return s.Of(
							s.Left(-safe.Left),
							s.Right(-safe.Right),
							s.Bottom(-nativeDockScrollBottomInset()),
							s.Background(bg),
						)
					}),
				).Children(func() {
				ui.Show(func() bool { return !isImmersiveDetail() }, func() {
					browseEnter := s.Enter(s.Opacity(0), s.Y(-10))
					if w.detailCoverTag.Peek() != "" {
						browseEnter = s.Enter(s.Opacity(0.75), s.Scale(0.975))
					}
					ui.Column().
						Role(ui.RoleNone).
						Label("Welcome Browse Stage").
						Style(
							s.Position(s.Absolute),
							s.Insets(0),
							s.ZIndex(1),
							ui.Animate(browseStageTransition),
							browseEnter,
							s.Exit(s.Opacity(0.75), s.Scale(0.975)),
						).Children(func() {
						if tabNav != NavSettings {
							tabHeaderNav := func() string {
								curNav := w.effectiveBrowseNav()
								switch tabNav {
								case NavHome:
									if _, ok := ParsePluginNavID(curNav); ok {
										return curNav
									}
									if curNav == NavAbout {
										return NavAbout
									}
									return NavHome
								case NavAllMedia:
									return NavAllMedia
								case NavSources:
									if _, ok := ParseSourceNavID(curNav); ok {
										return curNav
									}
									return NavSources
								case NavMe:
									return NavMe
								default:
									return tabNav
								}
							}
							w.renderHeaderBarForNav(titleBar, colors, isImmersiveHome, tabHeaderNav)
						}
						ui.Dynamic(func() {
							curNav := w.effectiveBrowseNav()
							switch tabNav {
							case NavHome:
								if route, ok := ParsePluginNavID(curNav); ok {
									w.renderPluginPageView(viewCtx, route, colors)
									return
								}
								if curNav == NavAbout {
									w.renderAboutView(viewCtx, colors)
									return
								}
								w.renderHomeView(viewCtx, colors)
							case NavAllMedia:
								w.renderLibraryGridView(viewCtx, colors)
							case NavSources:
								if srcID, ok := ParseSourceNavID(curNav); ok {
									w.renderSourceBrowserView(viewCtx, srcID, colors)
									return
								}
								w.renderSourcesView(viewCtx, colors)
							case NavMe:
								w.renderMeView(viewCtx, colors)
							case NavSettings:
								w.renderSettingsView(colors)
							default:
								w.renderHomeView(viewCtx, colors)
							}
						})
					})
				})
			})

			// Subtle spatial depth dimming scrim + 100% opaque expanding whole-card surface
			// + symmetric return-to-card flight layer on the active native tab.
			w.renderDetailDimScrim(isImmersiveDetail, colors)
			w.renderDetailCardBackdropLayer(viewCtx, isImmersiveDetail, colors)
			ui.Show(isActiveTab, func() {
				w.renderDetailReturnCardLayer(colors)
			})

			// Detail Stage on the active native tab (bleeds behind UIKit's floating Liquid Glass dock).
			ui.Show(isImmersiveDetail, func() {
				mobileSlide := w.isMobileDetailPresentationPeek()
				fromCard := w.detailCoverTag.Peek() != ""
				stageTr, enterAttr, exitAttr := w.detailStageMotion(mobileSlide)
				var contentOpacity *ui.Animated
				if fromCard {
					contentOpacity = ui.NewAnimated(float32(0.01), ui.Animation{
						Duration: 220 * time.Millisecond,
						Delay:    85 * time.Millisecond,
						Ease:     ui.CubicBezier(0.22, 1, 0.36, 1),
					})
					contentOpacity.Set(1)
				}
				ui.Column().
					Role(ui.RoleNone).
					Label("Welcome Detail Stage").
					Style(
						s.Position(s.Absolute),
						s.ZIndex(4),
						s.Overflow(s.Clip),
						ui.Animate(stageTr),
						enterAttr,
						exitAttr,
						s.Dynamic(func() s.Attr {
							safe := viewportSafeArea()
							dragX := w.detailSwipeDragX.Get()
							attrs := []s.Attr{
								s.Top(-safe.Top),
								s.Left(-safe.Left),
								s.Right(-safe.Right),
								s.Bottom(-safe.Bottom),
								s.Padding(safe.Top, 0, 0, 0),
								s.X(dragX),
							}
							if contentOpacity != nil {
								attrs = append(attrs, s.Opacity(contentOpacity.Get()))
							}
							if mobileSlide && dragX > 0 {
								attrs = append(attrs, s.Shadow(s.BoxShadow{X: -8, Blur: 24, Color: s.RGBA(0, 0, 0, 0.28)}))
							}
							if w.detailSwipeDragging.Get() {
								attrs = append(attrs, ui.Animate(nil))
							}
							return s.Of(attrs...)
						}),
					).Children(func() {
					ui.Dynamic(func() {
						if did := w.detailID.Get(); did != "" {
							w.renderDetailView(viewCtx, did, colors)
						}
					})
				})
			})

			// Stationary left-edge swipe-back zone for Detail on the active native tab.
			ui.Show(isImmersiveDetail, func() {
				ui.Box().
					Role(ui.RoleNone).
					Style(
						s.Position(s.Absolute),
						s.ZIndex(11),
						s.Top(68),
						s.Width(EdgeSwipeZoneWidth),
						s.Dynamic(func() s.Attr {
							safe := viewportSafeArea()
							return s.Of(s.Left(-safe.Left), s.Bottom(-safe.Bottom))
						}),
					).Children(func() {
					renderEdgeSwipeBackZone(
						"Detail Edge Swipe Back",
						nil,
						w.detailSwipeDragX,
						w.detailSwipeDragging,
						func() { w.PopDetail() },
					)
				})
			})

			// Floating translucent Detail Back header on the active native tab.
			ui.Show(isImmersiveDetail, func() {
				w.renderDetailFloatingHeader(titleBar, colors)
			})

			// Active-tab overlays, in-tab fullscreen Player Route, and inline modals.
			ui.Show(isActiveTab, func() {
				w.renderSourceModal(colors)
				ui.Dynamic(func() {
					_ = w.settingsRev.Get()
					if tabNav != NavSettings {
						if host, ok := w.settingsHost().(sourcePluginDialogHost); ok {
							host.RenderPluginDialogs(colors)
						}
					}
				})
				w.renderDeleteSourceDialog(colors)
				w.renderSourceSetup(colors)
				w.renderRematchDialog(viewCtx, colors)
				if !platform.IsMobile() {
					w.renderMiniPlayerBar(colors)
				}
				// Always render the full-bleed #000000 Player Route in-tab at ZIndex(20)
				// (while mobilebridge.SetTabBarHidden hides UIKit's native UITabBar) —
				// zero pushed UIKit UINavigationController screen, zero duplicate nav bar,
				// and zero iOS 26 swipe-right pop hijack.
				w.renderPlayerRouteOverlay()
				// When hosted in real iOS UITabBarController, OpenAuxSheet uses mygo.PresentSheet;
				// fall back to in-view aux sheet overlay only outside native tabs (e.g. headless ui.Tester).
				if !w.hasNativeTabs() {
					w.renderAuxSheetOverlay(colors)
				}
				w.renderInlineOpenURLModal(colors)
				w.renderCardContextMenuOverlay(colors)
			})
		})
	}
}
