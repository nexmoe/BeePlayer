package settings

import (
	"context"
	"fmt"
	"github.com/nexmoe/BeePlayer/internal/agent"
	"github.com/nexmoe/BeePlayer/internal/download"
	"github.com/nexmoe/BeePlayer/internal/library"
	syncpkg "github.com/nexmoe/BeePlayer/internal/sync"
	"github.com/nexmoe/BeePlayer/internal/vfs"
	"maps"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/ffmpeg"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/keybind"
	"github.com/nexmoe/BeePlayer/internal/logger"
	"github.com/nexmoe/BeePlayer/internal/platform"
	"github.com/nexmoe/BeePlayer/internal/player"
	"github.com/nexmoe/BeePlayer/internal/plugin"
	"github.com/nexmoe/BeePlayer/internal/pluginui"
	"github.com/nexmoe/BeePlayer/internal/subtitle"
	"github.com/nexmoe/BeePlayer/internal/tvcontrol"
	bui "github.com/nexmoe/BeePlayer/internal/ui"
	"github.com/nexmoe/BeePlayer/internal/ui/emptystate"
	"github.com/nexmoe/BeePlayer/internal/ui/studio"
)

// Shared layout rail constants (in DIPs) delegated to internal/ui/studio so
// Settings and Welcome share exact pixel alignment.
const (
	settingsSidebarWidth        float32 = studio.SidebarWidth
	settingsSidebarTopGap       float32 = studio.SidebarTopGap
	settingsSidebarInnerPadX    float32 = studio.SidebarInnerPadX
	settingsSidebarIconBoxSize  float32 = studio.SidebarIconBoxSize
	settingsSidebarIconGap      float32 = studio.SidebarIconGap
	settingsDefaultControlsLeft float32 = studio.DefaultControlsLeft

	settingsContentPadX               float32 = studio.ContentPadX
	settingsContentMaxWidth           float32 = 860
	settingsCompactBreakpoint         float32 = 680
	settingsEmbeddedCompactBreakpoint float32 = 760 // 80 DIP outer rail + 680 DIP settings pane
	settingsOuterRailBreakpoint       float32 = 680
	settingsCompactContentPadX        float32 = 16
	settingsCardBorderWidth           float32 = studio.CardBorderWidth
	settingsCardPadX                  float32 = studio.CardPadX
	settingsCardInnerRailX            float32 = studio.CardInnerRailX
	settingsCardIconBoxSize           float32 = studio.CardIconBoxSize
	settingsCardIconGap               float32 = studio.CardIconGap
	settingsCardIconInset             float32 = studio.CardIconInset

	// Embedded Welcome-harmonized card metrics (borderless soft tonal cards matching About/Sources).
	settingsEmbeddedCardPadX      float32 = 18
	settingsEmbeddedIconWellSize  float32 = 32
	settingsEmbeddedIconGap       float32 = 14
	settingsEmbeddedCardIconInset float32 = settingsEmbeddedCardPadX + settingsEmbeddedIconWellSize + settingsEmbeddedIconGap

	// Unified relaxed vertical rhythm shared across all Settings pages.
	settingsSectionGap        float32 = 40
	settingsCompactSectionGap float32 = 34
	settingsSectionTitleGap   float32 = 12
	settingsSectionCardGap    float32 = 18
	settingsContentBottomPad  float32 = 48
)

// settingsCardInnerRail returns the horizontal distance from a settings card's
// outer left edge to its inner leading content/icon rail (18 DIP for borderless
// embedded SoftCards; 17 DIP = 1 border + 16 pad for standalone StudioCards).
func settingsCardInnerRail(embedded bool) float32 {
	if embedded {
		return settingsEmbeddedCardPadX
	}
	return settingsCardInnerRailX
}

// sidebarOuterPadLeft returns the sidebar outer left/right padding aligned directly
// with the macOS red traffic light's leftmost edge (TitleBar.ControlsLeft).
func sidebarOuterPadLeft(tb ui.TitleBar) float32 {
	return studio.SidebarOuterPadLeft(tb)
}

// pageUsesFullWidth reports whether a settings page renders a wide multi-column
// grid (such as the Plugins Store / Installed grid) that should span the full
// right pane instead of the centered max-width reading column.
func pageUsesFullWidth(pageID string) bool {
	return pageID == PagePlugin
}

func (w *SettingsWindow) activeContentMaxWidth() float32 {
	if w.isBigScreen() {
		return 0
	}
	if strings.TrimSpace(w.searchQuery.Get()) == "" && pageUsesFullWidth(w.selectedPage.Get()) {
		return 0
	}
	return settingsContentMaxWidth
}

// SettingsDeps bundles all application services consumed by the 12 settings pages.
type SettingsDeps struct {
	Agent                       *agent.Service
	MCPHTTPConnection           func() (url, authorization string)
	Library                     *library.Service
	VFSRegistry                 *vfs.Registry
	Downloads                   *download.Manager
	CloudSync                   *syncpkg.Service
	SyncV2                      SyncV2Controller
	Config                      *config.Store
	Secrets                     *config.SecretsStore
	History                     *config.HistoryStore
	Keybinds                    *keybind.Manager
	KeybindsDir                 string
	Subtitles                   *subtitle.Registry
	SubtitleSourceConfiguration func(string) SubtitleSourceConfiguration
	ConfigureSubtitleSource     func(context.Context, string, SubtitleSourceDraft) error
	ClearSubtitleSource         func(string) error
	PluginTools                 map[string]plugin.ExecutableTool
	OnPluginToolUpdated         func()
	Plugins                     *plugin.Manager
	PluginsDir                  string
	PluginStore                 *plugin.StoreClient
	PluginSlots                 *pluginui.SlotRegistry
	PluginSDUI                  *pluginui.SDUISurfaceStore
	PluginSurfaces              *pluginui.SurfacePool
	PluginThemes                *pluginui.ThemeManager
	OnPluginAction              func(pluginui.ActionEvent)
	OnOpenPluginPage            func(pluginID, pagePath string)
	ThumbCache                  *ffmpeg.CacheManager
	SubCacheDir                 string
	ArtworkCacheDir             string
	PluginTempDir               string
	LogDir                      string
	Logger                      *logger.Logger
	Extras                      platform.PlatformExtras
	Players                     *player.Manager
	Actions                     bui.AppActions
	Version                     string
	Build                       string
	MPVVersion                  string
	FFmpegVersion               string
	OnCheckForUpdates           func()
	OpenExternalURL             func(string)
	OnPageSelected              func(string)
	OnKeybindsChanged           func(profile string)
	OnPluginsChanged            func()
	OfferSourceSetup            func(pluginID string) bool
	OnPluginSettingChanged      func(pluginID, key string, value any) error
	SavePluginPreferences       func(pluginID string, values map[string]any) error
	OnTMDBKeyChanged            func()
	OnTestTMDBKey               func(ctx context.Context, rawKey, mirrorURL string) (library.TMDBTestResult, error)
	OnOMDbKeyChanged            func()
	OnTestOMDbKey               func(ctx context.Context, rawKey, mirrorURL string) (library.OMDbTestResult, error)
	OnCloudSync                 func(context.Context) error
	OnOpenWelcomeSources        func()
	OnScanLibraryNow            func(context.Context) error
	OnScrapePendingNow          func(context.Context) error
	HostWindow                  func() *mygo.Window
	OnOpenHost                  func(pageID string)
}

// SettingsWindow manages BeePlayer's 12-page preferences view embedded inside
// the main Welcome window as a two-layer sidebar route.
type SettingsWindow struct {
	tvControl studio.TVControls

	deps SettingsDeps

	mu           sync.Mutex
	uiCtx        *ui.Context
	uiCtxs       map[*ui.Context]int
	mountedViews int
	searchInput  *ui.TextInputElement
	embedded     bool
	goos         string
	lastSysDark  bool

	// Native iOS UINavigationController pushed detail window state.
	pushedDetailWin   *mygo.Window
	nativePushHook    func(hostWin *mygo.Window, page *Page) bool
	forceAsyncSecrets bool

	pagesLocale  string
	pagesDirty   bool
	pagesSlotRev uint64
	pages        []*Page
	pagesByID    map[string]*Page
	searchIndex  *SearchIndex
	pageScrolls  map[string]*ui.ScrollState
	pagesRev     *ui.Signal[uint64]

	pluginPrefs   *pluginPrefStore
	embeddedHosts map[string]*pluginui.WebViewSurfaceHost

	subtitleSourceTarget *ui.Signal[string]
	subtitleSourceReturn *ui.Signal[func()]
	selectedPage         *ui.Signal[string]
	selectedSec          *ui.Signal[string]
	searchQuery          *ui.Signal[string]
	highlightKey         *ui.Signal[string]
	advEnabled           *ui.Signal[bool]
	compactShowingDetail *ui.Signal[bool]
	nativeDetailOpen     *ui.Signal[bool]
	libraryState         *LibraryPageState
	downloadsState       *DownloadsPageState
	syncState            *SyncPageState
	keybindState         *KeyBindingsState
	aiState              *AIPageState
	pluginState          *PluginPageState
	utilitiesState       *UtilitiesPageState
	assocState           *AssociationsPageState
	storageState         *StoragePageState
	aboutState           *AboutPageState

	sduiRev  *ui.Signal[uint64]
	slotsRev *ui.Signal[uint64]

	// TV / Big Screen adaptation & SafeApply rollback state
	OnExitBigScreen     func()
	bigScreenSig        *ui.Signal[bool]
	bigScreenPrefSig    *ui.Signal[bool]
	safeApply           *tvcontrol.SafeApplyController
	safeApplyActive     *ui.Signal[bool]
	safeApplyLabel      *ui.Signal[string]
	safeApplyRemaining  *ui.Signal[int]
	safeApplyTickCancel func()

	// Mobile edge-swipe-back & reactive system bars tracking
	lastSystemBarStyle mygo.BarStyle
}

// The plugin dialog also binds a context on Sources and Home so a Store
// install can finish there. Only actual Settings views count as mounted.
func (w *SettingsWindow) bindSettingsView(c *ui.Context) {
	w.bindUIContext(c)
	w.mu.Lock()
	w.mountedViews++
	w.mu.Unlock()
	ui.OnCleanup(func() {
		w.mu.Lock()
		w.mountedViews--
		w.mu.Unlock()
	})
}

func (w *SettingsWindow) bindUIContext(c *ui.Context) {
	if c == nil {
		return
	}
	w.mu.Lock()
	if w.uiCtxs == nil {
		w.uiCtxs = make(map[*ui.Context]int, 2)
	}
	// During navigation the plugin dialog and embedded settings can share
	// the same context. Keep posting installs there until both unmount.
	w.uiCtxs[c]++
	// Keep the root context preferred if one is already mounted; only promote c
	// when no primary uiCtx is bound yet so pushing/popping a native iOS detail
	// window never clobbers the root Settings tab's uiCtx.
	if w.uiCtx == nil {
		w.uiCtx = c
	}
	w.mu.Unlock()
	if w.aiState != nil && w.aiState.providersDirty.Swap(false) {
		c.Post(func() {
			w.aiState.Refresh()
		})
	}
	ui.OnCleanup(func() {
		w.mu.Lock()
		w.uiCtxs[c]--
		if w.uiCtxs[c] > 0 {
			w.mu.Unlock()
			return
		}
		delete(w.uiCtxs, c)
		if w.uiCtx == c {
			w.uiCtx = nil
			for rem := range w.uiCtxs {
				w.uiCtx = rem
				break
			}
		}
		w.mu.Unlock()
	})
}

func (w *SettingsWindow) activeUIContextLocked() *ui.Context {
	if w.uiCtx != nil {
		return w.uiCtx
	}
	for c := range w.uiCtxs {
		if c != nil {
			return c
		}
	}
	return nil
}

// postMainAsync schedules fn onto the UI thread when a UI context or MyGo main
// loop is active. It returns false when unmounted in headless tests so callers
// can defer work instead of writing ui.Signal from a background goroutine.
func (w *SettingsWindow) postMainAsync(fn func()) bool {
	w.mu.Lock()
	c := w.activeUIContextLocked()
	w.mu.Unlock()
	if c != nil {
		c.Post(fn)
		return true
	}
	if mygo.App.IsReady() {
		mygo.RunOnMain(fn)
		return true
	}
	return false
}

func (w *SettingsWindow) postMain(fn func()) {
	if w.postMainAsync(fn) {
		return
	}
	fn()
}

func (w *SettingsWindow) showToast(opts studio.ToastOptions) {
	if w == nil || strings.TrimSpace(opts.Title) == "" {
		return
	}
	if studio.ShowToast(nil, opts) != "" {
		return
	}
	w.postMainAsync(func() {
		w.mu.Lock()
		c := w.activeUIContextLocked()
		w.mu.Unlock()
		studio.ShowToast(c, opts)
	})
}

func (w *SettingsWindow) toastSuccess(msg string) {
	w.showToast(studio.ToastOptions{Tone: studio.ToastSuccess, Title: msg})
}

func (w *SettingsWindow) toastError(msg string) {
	w.showToast(studio.ToastOptions{Tone: studio.ToastError, Title: msg})
}

func (w *SettingsWindow) toastInfo(msg string) {
	w.showToast(studio.ToastOptions{Tone: studio.ToastInfo, Title: msg})
}

func (w *SettingsWindow) dismissToast(id string) {
	if w == nil {
		return
	}
	w.mu.Lock()
	c := w.activeUIContextLocked()
	w.mu.Unlock()
	studio.DismissToast(c, id)
}

func (w *SettingsWindow) openWelcomeSources() {
	if w.deps.OnOpenWelcomeSources != nil {
		w.deps.OnOpenWelcomeSources()
		return
	}
	if w.deps.Actions.OpenInitialWindow != nil {
		w.deps.Actions.OpenInitialWindow()
	}
}

// SetMediaServices supplies the lazily opened v0.2 services on the UI thread.
func (w *SettingsWindow) SetMediaServices(lib *library.Service, sources *vfs.Registry, downloads *download.Manager, cloud *syncpkg.Service) {
	w.deps.Library, w.deps.VFSRegistry, w.deps.Downloads, w.deps.CloudSync = lib, sources, downloads, cloud
	w.RefreshMediaViews()
}

// SetSyncV2 supplies the lazily initialized Sync v2 controller on the UI thread.
func (w *SettingsWindow) SetSyncV2(ctrl SyncV2Controller) {
	w.deps.SyncV2 = ctrl
	w.postMain(func() {
		if w.syncState != nil {
			w.syncState.AttachController(ctrl)
		}
	})
}

// SetAgentService supplies the lazily opened Agent service on the UI thread.
func (w *SettingsWindow) SetAgentService(svc *agent.Service) {
	w.deps.Agent = svc
	w.postMain(func() {
		if w.aiState != nil {
			w.aiState.Refresh()
			if w.selectedPage.Peek() == PageAI {
				w.aiState.EnsureCLIsSynced()
			}
		}
	})
}

// RefreshMediaViews refreshes live library counts, artwork cache size, and writable
// cloud sync sources whenever sources or media change.
func (w *SettingsWindow) RefreshMediaViews() {
	w.postMain(func() {
		if w.utilitiesState != nil {
			switch w.selectedPage.Peek() {
			case PageStorage, PageAdvanced:
				w.utilitiesState.RefreshStats()
			}
		}
		if w.libraryState != nil {
			w.libraryState.RefreshStats()
		}
		if w.syncState != nil {
			w.syncState.RefreshSyncSources()
		}
	})
}

// New constructs a SettingsWindow with all 12 settings pages and full-text search index.
func New(deps SettingsDeps) *SettingsWindow {
	if deps.Config == nil {
		deps.Config, _ = config.OpenStore("")
	}
	if deps.Secrets == nil {
		deps.Secrets = config.NewMemorySecretsStore()
	}
	if deps.Extras == nil {
		deps.Extras = platform.NewPlatformExtras()
	}
	if deps.PluginStore == nil {
		deps.PluginStore = &plugin.StoreClient{}
	}

	w := &SettingsWindow{
		deps:                 deps,
		pagesByID:            make(map[string]*Page, 12),
		pageScrolls:          make(map[string]*ui.ScrollState, 12),
		pagesRev:             ui.NewSignal[uint64](0),
		pluginPrefs:          newPluginPrefStore(deps.PluginsDir),
		embeddedHosts:        make(map[string]*pluginui.WebViewSurfaceHost),
		subtitleSourceTarget: ui.NewSignal(""),
		subtitleSourceReturn: ui.NewSignalFunc[func()](nil, nil),
		selectedPage:         ui.NewSignal(PageGeneral),
		selectedSec:          ui.NewSignal(""),
		searchQuery:          ui.NewSignal(""),
		highlightKey:         ui.NewSignal(""),
		advEnabled:           ui.NewSignal(deps.Config.Bool(config.KeyEnableAdvancedSettings)),
		compactShowingDetail: ui.NewSignal(false),
		nativeDetailOpen:     ui.NewSignal(false),
		bigScreenSig:         ui.NewSignal(platform.IsTVOrBigScreen()),
		bigScreenPrefSig:     ui.NewSignal(platform.IsBigScreen()),
		safeApply:            tvcontrol.NewSafeApplyController(),
		safeApplyActive:      ui.NewSignal(false),
		safeApplyLabel:       ui.NewSignal(""),
		safeApplyRemaining:   ui.NewSignal(0),
	}
	for _, id := range []string{
		PageGeneral,
		PagePlayback, PageVideo, PageAudio, PageSubtitles, PageControl,
		PageStorage, PageAssociations,
		PageAI, PagePlugin, PageAdvanced, PageAbout,
	} {
		w.pageScrolls[id] = ui.NewScrollState()
	}
	_ = deps.Config.Subscribe(config.KeyStreamDiskBudgetMB, func(config.Key, any) { go player.StreamDiskCache(deps.Config) })
	_ = deps.Config.Subscribe(config.KeyEnableAdvancedSettings, func(config.Key, any) {
		w.advEnabled.Set(deps.Config.Bool(config.KeyEnableAdvancedSettings))
	})
	if deps.Logger != nil {
		_ = deps.Config.Subscribe(config.KeyLogLevel, func(config.Key, any) {
			deps.Logger.SetLevel(logger.Level(deps.Config.Int(config.KeyLogLevel)))
		})
	}
	w.libraryState = newLibraryPageState(w)
	w.downloadsState = newDownloadsPageState(w)
	w.syncState = newSyncPageState(w)
	w.keybindState = newKeyBindingsState(w)
	w.aiState = newAIPageState(w)
	w.pluginState = newPluginPageState(w)
	w.utilitiesState = newUtilitiesPageState(w)
	w.assocState = newAssociationsPageState(w)
	w.storageState = newStoragePageState(w)
	w.aboutState = newAboutPageState(w)
	// Defer building all 13 settings pages and the full-text search index until
	// Settings is opened in a live desktop session.
	if !mygo.App.IsReady() {
		w.rebuildPagesLocked(i18n.Locale())
	}
	return w
}

func (w *SettingsWindow) invalidatePages() {
	w.mu.Lock()
	previous := w.pagesByID
	w.pagesDirty = true
	w.mu.Unlock()
	if w.pagesRev != nil {
		w.postMain(func() {
			// A plugin can remove its own page during deactivation. Repair the
			// selection without firing onSettingsOpen or recursively refreshing
			// the plugin list while that lifecycle transaction is still active.
			repairSelection := func(next string) {
				w.selectedPage.Set(next)
				w.selectedSec.Set("")
				w.highlightKey.Set("")
			}
			if w.selectedPage.Peek() == PageReview && !w.deps.Plugins.Active(plugin.StudioID) {
				repairSelection(PagePlugin)
			}
			// A removed plugin can free a page ID for another plugin. Keep the
			// selected owner when possible, never redirect to the new occupant.
			if old := previous[w.selectedPage.Peek()]; old != nil && old.schemaPluginID != "" {
				next := w.schemaPageID(old.schemaPluginID)
				if next == "" {
					next = PagePlugin
				}
				if next != old.ID {
					repairSelection(next)
				}
			}
			w.pagesRev.Set(w.pagesRev.Peek() + 1)
		})
	}
}

func (w *SettingsWindow) rebuildPagesLocked(loc string) {
	withGroup := func(group string, p *Page) *Page {
		p.Group = group
		return p
	}
	associations := w.buildPageAssociations()
	associations.Title = i18n.T("settings.associations.title")
	pages := []*Page{
		// Standalone ungrouped top entry
		withGroup("", w.buildPageGeneral()),
		// Group 1: Playback
		withGroup(i18n.T("settings.group.playback"), w.buildPagePlayback()),
		withGroup(i18n.T("settings.group.playback"), w.buildPageVideo()),
		withGroup(i18n.T("settings.group.playback"), w.buildPageAudio()),
		withGroup(i18n.T("settings.group.playback"), w.buildPageSubtitles()),
		withGroup(i18n.T("settings.group.playback"), w.buildPageControl()),
		// Group 2: System & Files
		withGroup(i18n.T("settings.group.systemFiles"), w.buildPageStorage()),
	}
	if !isMobileSettings() {
		pages = append(pages, withGroup(i18n.T("settings.group.systemFiles"), associations))
	}
	pages = append(pages,
		// Group 3: Extensions & Tools
		withGroup(i18n.T("settings.group.extensionsTools"), w.buildPageAI()),
		withGroup(i18n.T("settings.group.extensionsTools"), w.buildPagePlugin()),
		withGroup(i18n.T("settings.group.extensionsTools"), w.buildPageAdvanced()),
		withGroup(i18n.T("settings.group.extensionsTools"), w.buildPageAbout()),
	)
	if !isMobileSettings() && w.deps.Plugins.Active(plugin.StudioID) {
		pages = append(pages, stripPageItemIcons(withGroup(pluginSettingsGroup(loc), w.buildPageReview())))
	}

	// Filter DesktopOnly sections and items cleanly when running on mobile.
	if isMobileSettings() {
		for _, p := range pages {
			kept := make([]*Section, 0, len(p.Sections))
			for _, sec := range p.Sections {
				if f := filterDesktopOnlySection(sec); f != nil {
					kept = append(kept, f)
				}
			}
			p.Sections = kept
		}
	}

	// Append slot-contributed sections (settings.page.<id>.sections) to built-in pages,
	// never modifying PagePlugin (Protected Chrome).
	w.appendSlotPageSections(loc, pages)

	byID := make(map[string]*Page, len(pages))
	for _, p := range pages {
		byID[p.ID] = p
	}

	// Append plugin settingsSchema pages and settings.pages slot pages.
	// Plugin settings pages are strictly forbidden from using item icons.
	for _, p := range w.buildPluginSchemaPages(loc, byID) {
		stripPageItemIcons(p)
		pages = append(pages, p)
		byID[p.ID] = p
	}
	for _, p := range w.buildSlotSettingsPages(loc, byID) {
		stripPageItemIcons(p)
		pages = append(pages, p)
		byID[p.ID] = p
	}

	var slotRev uint64
	if w.deps.PluginSlots != nil {
		slotRev = w.deps.PluginSlots.Revision()
	}
	w.pages = pages
	w.pagesByID = byID
	w.searchIndex = NewSearchIndex(pages)
	w.pagesLocale = loc
	w.pagesDirty = false
	w.pagesSlotRev = slotRev
}

func (w *SettingsWindow) ensurePagesLocale() ([]*Page, map[string]*Page, *SearchIndex) {
	return w.pagesForLocale(i18n.Locale())
}

func (w *SettingsWindow) pagesForLocale(loc string) ([]*Page, map[string]*Page, *SearchIndex) {
	var slotRev uint64
	if w.deps.PluginSlots != nil {
		slotRev = w.deps.PluginSlots.Revision()
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.pagesLocale != loc || len(w.pages) == 0 || w.pagesDirty || w.pagesSlotRev != slotRev {
		w.rebuildPagesLocked(loc)
	}
	return w.pages, w.pagesByID, w.searchIndex
}

// UpdateTitle is a no-op because Settings now renders inline inside the main
// Welcome window rather than in a standalone preferences window.
func (w *SettingsWindow) UpdateTitle() {}

// Open selects pageID (if non-empty) and asks the host main window to focus the
// inline Settings route. Standalone Settings windows are deprecated.
func (w *SettingsWindow) Open(pageID string) {
	if pageID != "" {
		w.SelectPage(pageID)
	}
	if w.deps.OnOpenHost != nil {
		w.deps.OnOpenHost(pageID)
	}
}

// Close releases active AI subscriptions, pushed detail windows, and plugin webview hosts.
func (w *SettingsWindow) Close() {
	if w.pluginState != nil {
		w.pluginState.finishPermissionReview(false)
		w.ClosePluginDialog()
	}
	w.stopSafeApplyTicker()
	w.popNativeIOSDetail()
	if w.aboutState != nil {
		w.aboutState.stopTimers()
	}
	if w.aiState != nil {
		w.aiState.Close()
	}
	w.cleanupPluginHosts()
}

func (w *SettingsWindow) cleanupPluginHosts() {
	if w.pluginState != nil {
		w.pluginState.disposePageSheetHost()
	}
	w.mu.Lock()
	hosts := maps.Clone(w.embeddedHosts)
	clear(w.embeddedHosts)
	w.mu.Unlock()
	for _, h := range hosts {
		if h != nil {
			h.Dispose()
		}
	}
}

// Window returns the host main *mygo.Window when attached, or nil otherwise.
func (w *SettingsWindow) Window() *mygo.Window {
	if w.deps.HostWindow != nil {
		return w.deps.HostWindow()
	}
	return nil
}

func (w *SettingsWindow) useCustomWindowControls() bool {
	goos := w.goos
	if goos == "" {
		goos = runtime.GOOS
	}
	return studio.UseCustomWindowControlsForOS(goos)
}

func (w *SettingsWindow) renderWindowControls(colors func() studio.Colors) {
	if !w.useCustomWindowControls() {
		return
	}
	studio.WindowControls(studio.WindowControlsOptions{
		Window:    w.Window,
		Colors:    colors,
		ForceShow: true,
	})
}

// IsMounted reports whether the Settings UI is currently mounted in a live view.
func (w *SettingsWindow) IsMounted() bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.mountedViews > 0
}

// SelectedPage returns the currently active settings page ID.
func (w *SettingsWindow) SelectedPage() string {
	return w.selectedPage.Peek()
}

// ScrollTVPage scrolls the active settings content or search results list by dy DIPs.
func (w *SettingsWindow) ScrollTVPage(dy float32) bool {
	if dy == 0 {
		return false
	}
	key := w.selectedPage.Peek()
	if strings.TrimSpace(w.searchQuery.Peek()) != "" {
		key = "__search__"
	}
	scroll := w.pageScrolls[key]
	if scroll == nil {
		return false
	}
	baseY := scroll.Y()
	if _, ty, ok := scroll.Target(); ok {
		baseY = ty
	}
	nextY := max(float32(0), min(scroll.MaxY(), baseY+dy))
	if nextY == baseY {
		return false
	}
	scroll.ScrollTo(scroll.X(), nextY, ui.Animation{
		Duration: 90 * time.Millisecond,
		Ease:     ui.EaseOut,
	})
	return true
}

// NavigationLocation describes the visible settings destination without
// exposing any editable setting or credential values.
func (w *SettingsWindow) NavigationLocation() (page, section, query string) {
	compact := w.isCompactViewport()
	if !compact || !w.compactShowingDetail.Peek() {
		if q := strings.TrimSpace(w.searchQuery.Peek()); q != "" {
			return "", "", q
		}
		if compact {
			return "", "", ""
		}
	}
	return w.selectedPage.Peek(), w.selectedSec.Peek(), ""
}

// OnEnterSettings notifies lazy service hooks and refreshes live page state
// whenever the user navigates to the inline Settings route.
func (w *SettingsWindow) OnEnterSettings() {
	pageID := w.selectedPage.Peek()
	if pageID == "" {
		pageID = PageGeneral
	}
	if w.deps.OnPageSelected != nil {
		w.deps.OnPageSelected(pageID)
	}
	w.refreshPageState(pageID)
}

// OnLeaveSettings disposes embedded plugin webview hosts and pauses AI event
// subscriptions when navigating away from the inline Settings route.
func (w *SettingsWindow) OnLeaveSettings() {
	w.subtitleSourceReturn.Set(nil)
	w.Close()
}

// ResetCompactRoot returns compact Settings navigation to the Level 1 category list.
func (w *SettingsWindow) ResetCompactRoot() {
	w.popNativeIOSDetail()
	if w.compactShowingDetail != nil {
		w.compactShowingDetail.Set(false)
	}
}

// NavigateBack handles Escape / Cmd+[ while the inline Settings route is active.
func (w *SettingsWindow) NavigateBack() bool {
	if w.pluginState != nil && w.pluginState.permDiffOpen.Peek() {
		w.pluginState.finishPermissionReview(false)
		return true
	}
	if w.ClosePluginDialog() {
		return true
	}
	if w.selectedPage.Peek() == PageSubtitles && w.returnFromOnlineSubtitleSettings() {
		return true
	}

	if strings.TrimSpace(w.searchQuery.Peek()) != "" {
		w.searchQuery.Set("")
		return true
	}
	if w.popNativeIOSDetail() {
		if w.compactShowingDetail != nil {
			w.compactShowingDetail.Set(false)
		}
		return true
	}
	w.mu.Lock()
	c := w.activeUIContextLocked()
	embedded := w.embedded
	w.mu.Unlock()
	if w.compactShowingDetail != nil && w.compactShowingDetail.Peek() {
		breakpoint := settingsCompactBreakpoint
		if embedded {
			breakpoint = settingsEmbeddedCompactBreakpoint
		}
		if c != nil {
			sz := c.Size().Peek()
			if sz.Width > 0 && sz.Width < breakpoint {
				w.compactShowingDetail.Set(false)
				return true
			}
		}
	}
	return false
}

// FocusSearch focuses the Settings sidebar search field when mounted.
func (w *SettingsWindow) FocusSearch() {
	w.mu.Lock()
	inp := w.searchInput
	w.mu.Unlock()
	if inp != nil {
		inp.Focus()
	}
}

// Pages returns all 12 settings pages in display order for the active locale.
func (w *SettingsWindow) Pages() []*Page {
	pages, _, _ := w.ensurePagesLocale()
	return append([]*Page(nil), pages...)
}

// Search performs real-time full-text search across all 12 settings pages.
func (w *SettingsWindow) Search(query string) []SearchEntry {
	_, _, searchIndex := w.ensurePagesLocale()
	return searchIndex.Search(query)
}

// SelectPage navigates to the specified page ID if it exists.
func (w *SettingsWindow) SelectPage(pageID string) {
	targetSec := ""
	switch pageID {
	case PageUI:
		pageID = PageGeneral
	case PageLibrary:
		w.showProviderPlugins(storeCategoryScraper)
		return
	case PageDownloads:
		pageID = PageAdvanced
		targetSec = sectionID(PageAdvanced, "Offline Downloads")
	case PageSync, "cloud-sync":
		pageID = PageGeneral
		if config.CloudSyncFeatureEnabled {
			targetSec = sectionID(PageGeneral, "Cloud Sync")
		}
	case PageKeyBindings:
		pageID = PageControl
		targetSec = sectionID(PageKeyBindings, "Configuration")
	case PageNetwork:
		pageID = PageAdvanced
		targetSec = sectionID(PageAdvanced, "Network")
	case PageUtilities:
		pageID = PageAdvanced
	}
	w.openCompactDetail(pageID, targetSec, "")
}

func (w *SettingsWindow) isNativeIOS() bool {
	if w == nil {
		return false
	}
	if w.goos != "" {
		return w.goos == "ios"
	}
	return runtime.GOOS == "ios"
}

func (w *SettingsWindow) isMobileCompactRoot() bool {
	return isMobileSettings() || w.isNativeIOS()
}

func (w *SettingsWindow) isCompactViewport() bool {
	w.mu.Lock()
	embedded := w.embedded
	c := w.activeUIContextLocked()
	w.mu.Unlock()
	if c == nil {
		return false
	}
	sz := c.Size().Peek()
	breakpoint := settingsCompactBreakpoint
	if embedded {
		breakpoint = settingsEmbeddedCompactBreakpoint
	}
	return sz.Width > 0 && sz.Width < breakpoint
}

func colorToHex(c s.Color) string {
	rgb := c.SRGB()
	return fmt.Sprintf("#%02X%02X%02X", rgb.R, rgb.G, rgb.B)
}

func (w *SettingsWindow) resolveCanvasHex() string {
	pref := config.ThemeDark
	if w.deps.Config != nil {
		pref = config.Theme(w.deps.Config.Int(config.KeyThemeMaterial))
	}
	w.mu.Lock()
	sysDark := w.lastSysDark
	w.mu.Unlock()
	if w.deps.PluginThemes != nil {
		sc := w.deps.PluginThemes.ResolveStudioColors(pref, sysDark)
		return colorToHex(sc.Canvas)
	}
	sc := studio.ResolveColors(pref, sysDark)
	return colorToHex(sc.Canvas)
}

func (w *SettingsWindow) shouldLoadSecretsAsync() bool {
	if w != nil && w.forceAsyncSecrets {
		return true
	}
	return mygo.App.IsReady()
}

func (w *SettingsWindow) isCurrentPushedDetail(dw *mygo.Window) bool {
	if w == nil || dw == nil {
		return true
	}
	if dw.IsDestroyed() {
		return false
	}
	w.mu.Lock()
	cur := w.pushedDetailWin
	w.mu.Unlock()
	return cur == dw
}

func (w *SettingsWindow) openCompactDetail(pageID, targetSec, highlight string) {
	w.openCompactDetailWithMode(pageID, targetSec, highlight, false)
}

func (w *SettingsWindow) openCompactDetailFromRoot(pageID, targetSec, highlight string) {
	w.openCompactDetailWithMode(pageID, targetSec, highlight, true)
}

func (w *SettingsWindow) openCompactDetailWithMode(pageID, targetSec, highlight string, fromRoot bool) {
	_, pagesByID, _ := w.ensurePagesLocale()
	page := pagesByID[pageID]
	if page == nil {
		return
	}
	if fromRoot && w.isNativeIOS() {
		// Tapping a Level 1 row means the root list is already visible on screen;
		// any existing pushedDetailWin is either popping or awaiting EventPopped.
		// Detach it BEFORE mutating selectedPage so its Dynamic/Effects do not
		// re-render the dying window, and so pushNativeIOSDetail pushes a fresh one.
		w.mu.Lock()
		w.pushedDetailWin = nil
		w.mu.Unlock()
	}
	w.setSelectedPage(pageID)
	w.refreshPageState(pageID)
	w.selectedSec.Set(targetSec)
	w.highlightKey.Set(highlight)
	if w.pushNativeIOSDetail(page) {
		return
	}
	if w.compactShowingDetail != nil {
		w.compactShowingDetail.Set(true)
	}
}

func (w *SettingsWindow) pushNativeIOSDetail(page *Page) bool {
	if w == nil || page == nil || !w.isNativeIOS() || w.deps.HostWindow == nil {
		return false
	}
	w.mu.Lock()
	embedded := w.embedded
	hook := w.nativePushHook
	existing := w.pushedDetailWin
	w.mu.Unlock()
	if !embedded || !w.isCompactViewport() {
		return false
	}
	hostWin := w.deps.HostWindow()
	if hostWin == nil || hostWin.IsDestroyed() {
		return false
	}
	if hook != nil {
		if hook(hostWin, page) {
			if w.nativeDetailOpen != nil {
				w.nativeDetailOpen.Set(true)
			}
			if w.compactShowingDetail != nil {
				w.compactShowingDetail.Set(true)
			}
			return true
		}
		return false
	}
	if !mygo.App.IsReady() {
		return false
	}
	if existing != nil && !existing.IsDestroyed() {
		existing.SetTitle(page.Title)
		if w.nativeDetailOpen != nil {
			w.nativeDetailOpen.Set(true)
		}
		if w.compactShowingDetail != nil {
			w.compactShowingDetail.Set(true)
		}
		return true
	}

	bgHex := w.resolveCanvasHex()
	var detailWin *mygo.Window
	detailWin = mygo.NewWindow(mygo.WindowOptions{
		Title:           page.Title,
		BackgroundColor: bgHex,
		Hidden:          true,
		Content:         ui.View(w.renderNativeIOSDetailView(func() *mygo.Window { return detailWin })),
	})

	detailWin.OnClosed(func() {
		w.mu.Lock()
		isCurrent := w.pushedDetailWin == detailWin
		if isCurrent {
			w.pushedDetailWin = nil
		}
		w.mu.Unlock()
		if !isCurrent {
			return
		}
		w.postMain(func() {
			if w.nativeDetailOpen != nil {
				w.nativeDetailOpen.Set(false)
			}
			if w.compactShowingDetail != nil {
				w.compactShowingDetail.Set(false)
			}
		})
	})

	w.mu.Lock()
	if w.pushedDetailWin != nil && !w.pushedDetailWin.IsDestroyed() {
		existing = w.pushedDetailWin
		w.mu.Unlock()
		if !detailWin.IsDestroyed() {
			detailWin.Destroy()
		}
		existing.SetTitle(page.Title)
		if w.nativeDetailOpen != nil {
			w.nativeDetailOpen.Set(true)
		}
		if w.compactShowingDetail != nil {
			w.compactShowingDetail.Set(true)
		}
		return true
	}
	w.pushedDetailWin = detailWin
	w.mu.Unlock()

	if w.nativeDetailOpen != nil {
		w.nativeDetailOpen.Set(true)
	}
	if w.compactShowingDetail != nil {
		w.compactShowingDetail.Set(true)
	}
	hostWin.Push(detailWin)
	return true
}

func (w *SettingsWindow) popNativeIOSDetail() bool {
	if w == nil {
		return false
	}
	w.mu.Lock()
	detailWin := w.pushedDetailWin
	w.pushedDetailWin = nil
	w.mu.Unlock()
	if w.nativeDetailOpen != nil {
		w.nativeDetailOpen.Set(false)
	}
	if detailWin == nil || detailWin.IsDestroyed() || !mygo.App.IsReady() {
		return false
	}
	detailWin.Pop()
	return true
}

func (w *SettingsWindow) syncPushedDetailBgHex(hex string) {
	w.mu.Lock()
	detailWin := w.pushedDetailWin
	w.mu.Unlock()
	if detailWin != nil && !detailWin.IsDestroyed() {
		_ = detailWin.SetBackgroundColor(hex)
	}
}

func (w *SettingsWindow) refreshPageState(pageID string) {
	switch pageID {
	case PageGeneral:
		w.syncState.RefreshSyncSources()
	case PageStorage, PageAdvanced:
		w.utilitiesState.RefreshStats()
	case PageAI:
		w.aiState.Refresh()
		w.aiState.EnsureCLIsSynced()
	case PagePlugin:
		w.pluginState.RefreshInstalled()
	}
}

func (w *SettingsWindow) setSelectedPage(id string) {
	if w.deps.OnPageSelected != nil {
		w.deps.OnPageSelected(id)
	}
	w.selectedPage.Set(id)
}

// Library returns the media library page controller for testing and integration.
func (w *SettingsWindow) Library() *LibraryPageState { return w.libraryState }

// Downloads returns the offline downloads page controller for testing and integration.
func (w *SettingsWindow) Downloads() *DownloadsPageState { return w.downloadsState }

// Sync returns the cloud sync page controller for testing and integration.
func (w *SettingsWindow) Sync() *SyncPageState { return w.syncState }

// KeyBindings returns the keybinding page controller for testing and integration.
func (w *SettingsWindow) KeyBindings() *KeyBindingsState { return w.keybindState }

// AI returns the AI settings page controller for testing and integration.
func (w *SettingsWindow) AI() *AIPageState { return w.aiState }

// Plugins returns the plugin page controller for testing and integration.
func (w *SettingsWindow) Plugins() *PluginPageState { return w.pluginState }

// Associations returns the file associations page controller for testing and integration.
func (w *SettingsWindow) Associations() *AssociationsPageState { return w.assocState }

// Storage returns the storage page controller for testing and integration.
func (w *SettingsWindow) Storage() *StoragePageState { return w.storageState }

// View returns the root MyGo native UI view for Settings (standalone layout,
// preserved for unit tests and direct rendering).
func (w *SettingsWindow) View() func() {
	return w.renderRoot(false)
}

// SetTVControls connects the embedded category list and settings to the
// welcome window's directional navigation for the lifetime of this view.
func (w *SettingsWindow) SetTVControls(register studio.TVControls) {
	w.tvControl = register
}

// EmbeddedView returns the MyGo native UI view for Settings embedded inside the
// main WelcomeWindow to the right of its 80 DIP outer icon rail (two-layer sidebar).
func (w *SettingsWindow) EmbeddedView() func() {
	return w.renderRoot(true)
}

// LastSystemBarStyle returns the most recently synchronized standalone Settings SystemBars style.
func (w *SettingsWindow) LastSystemBarStyle() mygo.BarStyle {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.lastSystemBarStyle
}

// reservedTopOcclusionInsets inspects iPhone Duo's Reserved.Occlusions (such as
// the inner display camera cutout) and returns extra leading/trailing padding so
// Settings header controls never collide with the camera cutout.
// contentTopY is the vertical start of the header content in window coordinates
// (typically safe.Top + topPad); occlusions ending above contentTopY or sitting
// on a floating vertical-dock edge (Reserved.VerticalBar) are skipped.
func reservedTopOcclusionInsets(res ui.Reserved, winW, regionLeft, regionRight, contentTopY float32) (extraLeft, extraRight float32) {
	if winW <= 0 {
		return 0, 0
	}
	for _, occ := range res.Occlusions {
		if occ.W <= 0 || occ.H <= 0 || occ.Y > 72 {
			continue
		}
		if contentTopY >= occ.Y+occ.H-2 {
			continue
		}
		if occ.X+occ.W <= winW*0.45 {
			if res.VerticalBar == ui.SideLeft {
				continue
			}
			need := (occ.X + occ.W + 8) - regionLeft
			if need > extraLeft {
				extraLeft = need
			}
		} else if occ.X >= winW*0.55 {
			if res.VerticalBar == ui.SideRight {
				continue
			}
			need := (winW - occ.X + 8) - regionRight
			if need > extraRight {
				extraRight = need
			}
		}
	}
	return extraLeft, extraRight
}

var (
	settingsCompactPushTransition = &ui.Transition{
		Animation: ui.Animation{
			Spring: ui.SpringOptions{
				Duration: 320 * time.Millisecond,
				Bounce:   0,
			},
		},
		ExitDuration: 240 * time.Millisecond,
		ExitEase:     ui.CubicBezier(0.22, 1, 0.36, 1),
		Pose:         true,
		Opacity:      true,
	}
)

const (
	settingsEdgeSwipeZoneWidth       float32 = 28
	settingsEdgeSwipeCommitDistance  float32 = 88
	settingsEdgeSwipeCommitVelocity  float32 = 520
	settingsEdgeSwipeMinVelocityDrag float32 = 28
)

type settingsEdgeSample struct {
	t time.Time
	x float32
}

// SettingsEdgeSwipeState tracks left-edge interactive swipe-back on compact Settings Level 2.
type SettingsEdgeSwipeState struct {
	active           bool
	startX           float32
	dragX            float32
	crossedThreshold bool
	samples          [4]settingsEdgeSample
	n                int
}

func (st *SettingsEdgeSwipeState) record(t time.Time, x float32) {
	copy(st.samples[1:], st.samples[:len(st.samples)-1])
	st.samples[0] = settingsEdgeSample{t: t, x: x}
	if st.n < len(st.samples) {
		st.n++
	}
}

func (st *SettingsEdgeSwipeState) velocity(now time.Time) float32 {
	if st.n < 2 {
		return 0
	}
	last := st.samples[0]
	first := last
	for i := 1; i < st.n; i++ {
		if now.Sub(st.samples[i].t) > 100*time.Millisecond {
			break
		}
		first = st.samples[i]
	}
	dt := float32(last.t.Sub(first.t).Seconds())
	if dt <= 0 {
		return 0
	}
	return (last.x - first.x) / dt
}

func (st *SettingsEdgeSwipeState) Begin(windowX, localX float32, now time.Time) bool {
	if localX < 0 || localX > settingsEdgeSwipeZoneWidth {
		st.Reset()
		return false
	}
	st.active = true
	st.startX = windowX
	st.dragX = 0
	st.crossedThreshold = false
	st.n = 0
	st.record(now, windowX)
	return true
}

func (st *SettingsEdgeSwipeState) Update(windowX float32, now time.Time) float32 {
	dx, _ := st.UpdateWithThreshold(windowX, now)
	return dx
}

func (st *SettingsEdgeSwipeState) UpdateWithThreshold(windowX float32, now time.Time) (dx float32, crossed bool) {
	if !st.active {
		return 0, false
	}
	st.record(now, windowX)
	dx = windowX - st.startX
	if dx < 0 {
		dx = 0
	}
	st.dragX = dx
	if dx >= settingsEdgeSwipeCommitDistance && !st.crossedThreshold {
		st.crossedThreshold = true
		crossed = true
	} else if dx < settingsEdgeSwipeCommitDistance-8 && st.crossedThreshold {
		st.crossedThreshold = false
	}
	return dx, crossed
}

func (st *SettingsEdgeSwipeState) End(windowX float32, now time.Time, canceled bool) bool {
	if !st.active {
		return false
	}
	st.record(now, windowX)
	dx := windowX - st.startX
	if dx < 0 {
		dx = 0
	}
	vx := st.velocity(now)
	st.Reset()
	if canceled {
		return false
	}
	if dx > settingsEdgeSwipeCommitDistance {
		return true
	}
	return dx >= settingsEdgeSwipeMinVelocityDrag && vx >= settingsEdgeSwipeCommitVelocity
}

func (st *SettingsEdgeSwipeState) Reset() {
	st.active = false
	st.startX = 0
	st.dragX = 0
	st.crossedThreshold = false
	st.n = 0
}

func (w *SettingsWindow) renderRoot(embedded bool) func() {
	return func() {
		c := ui.Current()
		w.mu.Lock()
		w.embedded = embedded
		w.mu.Unlock()
		w.bindSettingsView(c)
		if embedded {
			ui.OnCleanup(func() {
				w.OnLeaveSettings()
			})
		}
		titleBar := c.TitleBar()
		winSize := c.Size()
		safeArea := c.SafeArea()
		reserved := c.Reserved()
		compactBreakpoint := settingsCompactBreakpoint
		if embedded {
			compactBreakpoint = settingsEmbeddedCompactBreakpoint
		}
		isCompact := ui.NewMemo(func() bool {
			sz := winSize.Get()
			return sz.Width > 0 && sz.Width < compactBreakpoint
		})

		if !embedded {
			ui.Shortcut(0, ui.KeyEscape, func() {
				if !isCompact.Get() || w.compactShowingDetail == nil || !w.compactShowingDetail.Peek() {
					return
				}
				if c.FocusInOverlay() || c.PopoverMenuOpen() {
					return
				}
				w.compactShowingDetail.Set(false)
			})
		}
		// The descriptors and search index contain translated strings built together.
		// Read the window locale even on a cache hit so MyGo refreshes them on a switch.
		curLocale := func() string {
			if l := c.Locale(); l != "" {
				return l
			}
			return i18n.Locale()
		}
		w.pagesForLocale(curLocale())

		// Reactive subscriptions for PluginThemes, PluginSlots, and PluginSDUI.
		themeRev := ui.NewSignal[uint64](0)
		slotsRev := ui.NewSignal[uint64](0)
		sduiRev := ui.NewSignal[uint64](0)
		if w.deps.PluginThemes != nil {
			ui.OnCleanup(w.deps.PluginThemes.Subscribe(func() {
				w.postMain(func() { themeRev.Set(themeRev.Peek() + 1) })
			}))
		}
		if w.deps.PluginSlots != nil {
			ui.OnCleanup(w.deps.PluginSlots.Subscribe(func() {
				w.postMain(func() {
					w.invalidatePages()
					slotsRev.Set(w.deps.PluginSlots.Revision())
				})
			}))
		}
		if w.deps.PluginSDUI != nil {
			ui.OnCleanup(w.deps.PluginSDUI.Subscribe(func(string, string) {
				w.postMain(func() { sduiRev.Set(sduiRev.Peek() + 1) })
			}))
		}
		w.sduiRev = sduiRev
		w.slotsRev = slotsRev

		// Reactively watch TV / Big Screen preference and enable spatial D-pad focus.
		c.Post(w.syncBigScreenSignals)
		ui.OnCleanup(platform.WatchTVOrBigScreen(func() {
			w.postMain(w.syncBigScreenSignals)
		}))
		ui.Effect(func() {
			c.SetSpatialFocus(w.isBigScreen())
		})

		// Track OS dark mode outside ui.Themed so ThemeSystem responds live to OS changes.
		sysDark := ui.NewMemo(func() bool { return c.Theme().Dark })
		themeSig := bindPref(w.deps.Config, config.KeyThemeMaterial,
			func() config.Theme { return config.Theme(w.deps.Config.Int(config.KeyThemeMaterial)) },
			func(v config.Theme) { _ = w.deps.Config.Set(config.KeyThemeMaterial, v) },
		)
		studioColors := func() studio.Colors {
			if w.deps.PluginThemes != nil {
				_ = themeRev.Get()
				return w.deps.PluginThemes.ResolveStudioColors(themeSig.Get(), sysDark.Get())
			}
			return studio.ResolveColors(themeSig.Get(), sysDark.Get())
		}
		colors := func() kubaiColors {
			if w.deps.PluginThemes != nil {
				return fromStudioColors(studioColors())
			}
			return resolveKubaiColors(themeSig.Get(), sysDark.Get())
		}
		uiTheme := ui.NewMemo(func() *ui.Theme {
			bigScreen := w.isBigScreen()
			base := resolveKubaiTheme(themeSig.Get(), sysDark.Get())
			if w.deps.PluginThemes == nil {
				return studio.SuppressFocusRingTheme(base, bigScreen)
			}
			sc := studioColors()
			if sc.Dark {
				base = studio.DarkUITheme
			} else {
				base = studio.LightUITheme
			}
			cp := *base
			cp.Dark = sc.Dark
			cp.Background = sc.Canvas
			cp.Surface = sc.RaisedBg
			cp.SurfaceHover = sc.RaisedHover
			cp.SurfacePressed = sc.RaisedPressed
			cp.Border = sc.CardBorder
			cp.BorderStrong = sc.RaisedBorder
			cp.Text = sc.TextPrimary
			cp.TextMuted = sc.TextSecondary
			cp.Accent = sc.Brand
			cp.Danger = sc.Danger
			cp.Warning = sc.Warning
			cp.Success = sc.Positive
			if bigScreen {
				cp.Focus = s.Transparent
			}
			return sc.Appearance.Theme(&cp)
		})

		pageScrolls := w.pageScrolls

		ui.Effect(func() {
			if w.selectedPage.Get() == PagePlugin && mygo.App.IsReady() {
				w.pluginState.EnsureStoreLoaded()
			}
			if w.selectedPage.Get() == PageAssociations && mygo.App.IsReady() {
				w.assocState.EnsureDefaultStatusLoaded()
			}
		})
		ui.Effect(func() {
			if host := w.pluginState.pageSheetHost.Get(); host != nil {
				sc := studioColors()
				snap := pluginui.CSSDesignTokens(pluginui.SurfaceStyleStudio, sc, toThemePalette(sc), curLocale())
				host.SetTheme(snap)
			}
		})

		// Install the unified studio toast viewport when not already provided by a host window.
		studio.EnsureToastViewport(studioColors, studio.ToastViewportOptions{
			DismissLabel: func() string { return i18n.T("common.dismiss") },
		})

		ui.Effect(func() {
			sd := sysDark.Get()
			sc := colors()
			w.mu.Lock()
			w.lastSysDark = sd
			w.mu.Unlock()
			w.syncPushedDetailBgHex(colorToHex(sc.canvas))
		})

		if !embedded {
			ui.Effect(func() {
				sc := colors()
				barStyle := mygo.BarStyleDark
				if sc.dark {
					barStyle = mygo.BarStyleLight
				}
				w.mu.Lock()
				prev := w.lastSystemBarStyle
				w.lastSystemBarStyle = barStyle
				w.mu.Unlock()
				if prev != barStyle {
					mygo.SystemBars.SetStyle(barStyle)
				}
			})
		}

		// Wrap the Settings view in ui.Themed so every native MyGo control,
		// popup, select, table, switch, slider, number input, and dialog shares the exact Kubai palette.
		ui.Themed(uiTheme).
			Label("Settings Root").
			Style(
				s.Position(s.Relative),
				s.Width(s.Fill),
				s.Height(s.Fill),
				s.MinWidth(0),
				s.MinHeight(0),
				s.Grow(1),
				s.Direction(s.Horizontal),
				s.Align(s.Stretch),
				s.Dynamic(func() s.Attr {
					sc := colors()
					attrs := []s.Attr{
						s.Background(sc.canvas),
						s.TextColor(sc.textPrimary),
					}
					if w.isBigScreen() && !embedded {
						sz := winSize.Get()
						m := SettingsTVMetrics(true, sz.Width, sz.Height)
						attrs = append(attrs, s.Padding(m.OverscanPadY, m.OverscanPadX))
					}
					return s.Of(attrs...)
				}),
			).Children(func() {
			// Full-bleed edge-to-edge SafeArea root canvas layer for standalone mobile Settings
			// so status bar, Dynamic Island, and Home Indicator never show black bars.
			if !embedded {
				ui.Box().
					Role(ui.RoleNone).
					Label("Settings Root Canvas Bleed").
					PassThrough(true).
					Style(
						s.Position(s.Absolute),
						s.ZIndex(0),
						s.Dynamic(func() s.Attr {
							safe := safeArea.Get()
							return s.Of(
								s.Top(-safe.Top),
								s.Right(-safe.Right),
								s.Bottom(-safe.Bottom),
								s.Left(-safe.Left),
								s.Background(colors().canvas),
							)
						}),
					)
			}

			ui.Dynamic(func() {
				if isCompact.Get() {
					w.renderCompactView(titleBar, winSize, safeArea, reserved, embedded, studioColors, colors, curLocale, slotsRev, pageScrolls, isCompact.Get)
					return
				}

				// When embedded inside iOS's full-bleed native tab viewport, reserve hardware
				// notch safe.Left (< 60 DIP) before the secondary sidebar while keeping 0 on
				// iPhone Duo floating vertical-dock edges so content spans symmetrically.
				if embedded && w.isNativeIOS() {
					ui.Box().
						Role(ui.RoleNone).
						Style(
							s.NoShrink(true),
							s.Dynamic(func() s.Attr {
								dockL, _ := w.nativeIOSHorizontalDockInsets(safeArea, reserved, true)
								return s.Of(s.Width(dockL), s.Background(colors().canvas))
							}),
						)
				}

				// Left Sidebar Rail (236 DIP desktop / 300 DIP Big Screen)
				customCtrl := w.useCustomWindowControls()
				sidebarOpts := studio.SidebarOptions{
					ScrollLabel:          "Settings Categories",
					CustomWindowControls: customCtrl,
					Width: func() float32 {
						return SettingsTVMetrics(w.isBigScreen(), 0, 0).SidebarWidth
					},
					Search: func() {
						w.renderSidebarSearchField(studioColors, embedded)
					},
				}
				if embedded {
					sidebarOpts.Label = "Settings Secondary Sidebar"
					sidebarOpts.Embedded = true
					sidebarOpts.EmbeddedHeaderHeight = func() float32 {
						b := ui.TitleBar{}
						if titleBar != nil {
							b = titleBar.Get()
						}
						if w.isBigScreen() {
							tk := studio.BigScreenLayoutTokens(0)
							return tk.BigScreenHeaderCenterY(b, customCtrl) - tk.Chrome.SearchHeight/2
						}
						if w.isNativeIOS() {
							topPad, _ := studio.HeaderChromeInsets(b, customCtrl, studio.ContentPadX, studio.ContentPadX)
							return topPad + 2
						}
						topPad, rowH := studio.EmbeddedRailHeaderMetrics(b, customCtrl)
						return topPad + (rowH-36)/2
					}
				}
				studio.SidebarContainer(titleBar, studioColors, sidebarOpts, func() {
					// Leave room above the first category for the TV focus lift.
					ui.Show(w.isBigScreen, func() {
						ui.Box().Style(s.Height(2), s.NoShrink(true))
					})
					ui.Dynamic(func() {
						_ = slotsRev.Get()
						_ = w.pagesRev.Get()
						pages, _, _ := w.pagesForLocale(curLocale())
						entries := make([]studio.NavListEntry, 0, len(pages))
						for _, page := range pages {
							entries = append(entries, studio.NavListEntry{
								Group: page.Group,
								Row:   w.sidebarCategoryRow(page, embedded),
							})
						}
						rows := studio.SidebarNavList(entries, studioColors)
						if embedded && w.tvControl.Register != nil {
							for i, entry := range entries {
								w.tvControl.Register("category:"+entry.Row.ID, rows[i], entry.Row.OnClick)
							}
						}
					})
				})

				// Right Content Canvas: Calm Page Header + Borderless Soft Cards (embedded) / Studio Cards (standalone)
				ui.Column().Style(
					s.Grow(1),
					s.MinWidth(0),
					s.MinHeight(0),
					s.Height(s.Fill),
					s.Dynamic(func() s.Attr {
						return s.Background(colors().canvas)
					}),
				).Children(func() {
					pageTitleFn := func() string {
						_ = slotsRev.Get()
						_ = w.pagesRev.Get()
						if q := strings.TrimSpace(w.searchQuery.Get()); q != "" {
							return i18n.Tf("settings.searchResultsFor", map[string]any{"query": q})
						}
						_, pagesByID, _ := w.pagesForLocale(curLocale())
						if cur := pagesByID[w.selectedPage.Get()]; cur != nil {
							return cur.Title
						}
						return ""
					}

					if embedded {
						// Harmonized Welcome header rhythm: Top=28 (PagePadX) on macOS, Top=20 on
						// Windows with custom window controls (Row=40 centered at Y=40 matching the
						// left-rail BeePlayer logo), Bottom=16, bold editorial title aligned to the
						// centered max-width reading column.
						ui.Column().
							DragWindow().
							Label("Settings Header").
							Style(
								s.Width(s.Fill),
								s.NoShrink(true),
								s.Align(s.Center),
								s.Dynamic(func() s.Attr {
									b := ui.TitleBar{}
									if titleBar != nil {
										b = titleBar.Get()
									}
									m := SettingsTVMetrics(w.isBigScreen(), 0, 0)
									padX := m.ContentPadX
									rowH := float32(40)
									topPad, headerRightPad := studio.HeaderChromeInsets(b, customCtrl, settingsContentPadX, padX)
									bottomPad := float32(16)
									if m.IsBigScreen {
										tk := studio.BigScreenLayoutTokens(0)
										rowH = tk.Chrome.HeaderHeight
										topPad = tk.BigScreenHeaderCenterY(b, customCtrl) - rowH/2
										bottomPad = topPad
									} else if !(embedded && w.isNativeIOS()) {
										topPad, rowH = studio.EmbeddedRailHeaderMetrics(b, customCtrl)
										bottomPad = topPad
									}
									leftPad := padX
									rightPad := headerRightPad
									if customCtrl && w.activeContentMaxWidth() > 0 {
										rightPad = padX
									}
									_, dockR := w.nativeIOSHorizontalDockInsets(safeArea, reserved, embedded && w.isNativeIOS())
									if reserved != nil && winSize != nil && !(embedded && w.isNativeIOS()) {
										safe := ui.Insets{}
										if safeArea != nil {
											safe = safeArea.Get()
										}
										regionL := safe.Left + m.SidebarWidth
										if embedded && !w.isNativeIOS() {
											regionL += 80
										}
										occL, occR := reservedTopOcclusionInsets(reserved.Get(), winSize.Get().Width, regionL, safe.Right, safe.Top+topPad)
										leftPad = max(leftPad, occL)
										rightPad = max(rightPad, occR)
									}
									rightPad += dockR
									return s.Of(
										s.Height(topPad+rowH+bottomPad),
										s.Padding(topPad, rightPad, bottomPad, leftPad),
									)
								}),
							).Children(func() {
							ui.Row().Style(
								s.Width(s.Fill),
								s.Height(s.Fill),
								s.Align(s.Center),
								s.Gap(10),
								s.Dynamic(func() s.Attr {
									padLeft := settingsCardInnerRail(true)
									if mw := w.activeContentMaxWidth(); mw > 0 {
										return s.Of(
											s.MaxWidth(mw),
											s.Padding(0, 0, 0, padLeft),
										)
									}
									return s.Padding(0, 0, 0, padLeft)
								}),
							).Children(func() {
								ui.Text(pageTitleFn).
									Label("Settings Page Title").
									Style(
										s.Grow(1),
										s.MinWidth(0),
										s.FontWeight(s.Bold),
										s.LetterSpacing(-0.35),
										s.SingleLine(true),
										s.Ellipsis("…"),
										s.Dynamic(func() s.Attr {
											m := SettingsTVMetrics(w.isBigScreen(), 0, 0)
											sc := colors()
											return s.Of(s.FontSize(m.PageTitleFontSize), sc.appearance.Typography(m.PageTitleFontSize), s.TextColor(sc.textPrimary))
										}),
									)
								w.renderExitBigScreenButton(colors)
								if customCtrl {
									ui.Show(func() bool { return w.activeContentMaxWidth() <= 0 }, func() {
										w.renderWindowControls(studioColors)
									})
								}
							})
							if customCtrl {
								ui.Show(func() bool { return w.activeContentMaxWidth() > 0 }, func() {
									ui.Row().Style(
										s.Position(s.Absolute),
										s.Top(0),
										s.Bottom(0),
										s.Right(0),
										s.Align(s.Center),
										s.Dynamic(func() s.Attr {
											b := ui.TitleBar{}
											if titleBar != nil {
												b = titleBar.Get()
											}
											m := SettingsTVMetrics(w.isBigScreen(), 0, 0)
											topPad, rightPad := studio.HeaderChromeInsets(b, customCtrl, settingsContentPadX, m.ContentPadX)
											return s.Padding(topPad, rightPad, topPad, 0)
										}),
									).Children(func() {
										w.renderWindowControls(studioColors)
									})
								})
							}
						})
					} else {
						// Compact, calm draggable top titlebar header aligned with macOS traffic lights
						trailing := func() {
							ui.Row().Style(s.Align(s.Center), s.Gap(8), s.NoShrink(true)).Children(func() {
								w.renderExitBigScreenButton(colors)
							})
						}
						var winControls func()
						if customCtrl {
							winControls = func() {
								w.renderWindowControls(studioColors)
							}
						}
						ui.Box().Style(
							s.Width(s.Fill),
							s.NoShrink(true),
							s.Dynamic(func() s.Attr {
								if reserved == nil || winSize == nil {
									return s.Attr{}
								}
								m := SettingsTVMetrics(w.isBigScreen(), 0, 0)
								safe := ui.Insets{}
								if safeArea != nil {
									safe = safeArea.Get()
								}
								occL, occR := reservedTopOcclusionInsets(reserved.Get(), winSize.Get().Width, safe.Left+m.SidebarWidth, safe.Right, safe.Top)
								if occL == 0 && occR == 0 {
									return s.Attr{}
								}
								return s.Padding(0, occR, 0, occL)
							}),
						).Children(func() {
							studio.HeaderBar(titleBar, studioColors, studio.HeaderBarOptions{
								Label:          "Settings Header",
								TitleLabel:     "Settings Page Title",
								Title:          pageTitleFn,
								Trailing:       trailing,
								WindowControls: winControls,
								BigScreen:      w.isBigScreen,
								MaxWidth:       w.activeContentMaxWidth,
							})
						})
					}

					// Inline 10-second auto-rollback confirmation banner for high-risk TV settings
					ui.Show(func() bool { return w.safeApplyActive != nil && w.safeApplyActive.Get() }, func() {
						ui.Column().Style(s.Width(s.Fill), s.NoShrink(true), s.Align(s.Center), s.Dynamic(func() s.Attr {
							px := SettingsTVMetrics(w.isBigScreen(), 0, 0).ContentPadX
							_, dockR := w.nativeIOSHorizontalDockInsets(safeArea, reserved, embedded && w.isNativeIOS())
							return s.Padding(0, px+dockR, 12, px)
						})).Children(func() {
							ui.Box().Style(
								s.Width(s.Fill),
								s.Dynamic(func() s.Attr {
									padLeft := settingsCardInnerRail(true)
									if mw := w.activeContentMaxWidth(); mw > 0 {
										return s.Of(
											s.MaxWidth(mw),
											s.Padding(0, 0, 0, padLeft),
										)
									}
									return s.Padding(0, 0, 0, padLeft)
								}),
							).Children(func() {
								w.renderSafeApplyBanner(colors)
							})
						})
					})

					// Scrollable page content or instant search results
					readWideBottomInset := func() float32 {
						return w.scrollBottomInset(embedded, safeArea)
					}
					readWideEdgeInsets := func() (float32, float32) {
						_, dockR := w.nativeIOSHorizontalDockInsets(safeArea, reserved, embedded && w.isNativeIOS())
						return 0, dockR
					}
					lastWidePage := ""
					ui.Dynamic(func() {
						_ = slotsRev.Get()
						_ = w.pagesRev.Get()
						_, pagesByID, searchIndex := w.pagesForLocale(curLocale())
						q := strings.TrimSpace(w.searchQuery.Get())
						if q != "" {
							lastWidePage = ""
							w.renderSearchResults(searchIndex, q, colors, false, embedded, readWideBottomInset, readWideEdgeInsets)
							return
						}
						pageID := w.selectedPage.Get()
						cur := pagesByID[pageID]
						if cur == nil {
							return
						}
						animatePage := w.isBigScreen() && lastWidePage != "" && lastWidePage != pageID
						lastWidePage = pageID
						scroll := pageScrolls[pageID]
						if scroll == nil {
							scroll = ui.NewScrollState()
							pageScrolls[pageID] = scroll
						}
						topPad := float32(8)
						if embedded {
							topPad = 4
						}
						colAttrs := []s.Attr{
							s.Width(s.Fill),
							s.Gap(settingsSectionGap),
							s.Dynamic(func() s.Attr {
								if w.isBigScreen() || pageUsesFullWidth(pageID) {
									return s.Attr{}
								}
								return s.MaxWidth(settingsContentMaxWidth)
							}),
						}
						if animatePage {
							colAttrs = append(colAttrs,
								ui.Animate(studio.BigScreenPageTransition),
								s.Enter(s.Opacity(0), s.Y(8)),
							)
						}
						ui.ScrollView().TrackScroll(scroll).Style(
							s.Grow(1),
							s.MinHeight(0),
							s.Width(s.Fill),
							s.Align(s.Center),
							s.Dynamic(func() s.Attr {
								px := SettingsTVMetrics(w.isBigScreen(), 0, 0).ContentPadX
								_, dockR := readWideEdgeInsets()
								return s.Padding(topPad, px+dockR, settingsContentBottomPad+readWideBottomInset(), px)
							}),
						).Children(func() {
							ui.Column().Style(colAttrs...).Children(func() {
								w.renderPageContent(cur, colors, nil, embedded)
							})
						})
					})
				})
			})

			w.renderPluginModals(colors)
		})
	}
}

// renderSidebarSearchField delegates to studio.SidebarSearchField to preserve exact
// traffic-light and icon-rail alignment across Settings and Welcome.
func (w *SettingsWindow) renderSidebarSearchField(colors func() studio.Colors, embedded bool) {
	inp := studio.SidebarSearchField(w.searchQuery, colors, studio.SearchFieldOptions{
		Label:       i18n.T("settings.searchLabel"),
		Placeholder: i18n.T("settings.searchPlaceholder"),
		IconLabel:   "Settings Search Icon",
		ClearLabel:  i18n.T("settings.clearSearch"),
	})
	if embedded && w.tvControl.RegisterSearch != nil {
		w.tvControl.RegisterSearch(inp, w.searchQuery)
		inp.Style(s.Dynamic(func() s.Attr {
			tk := studio.BigScreenLayoutTokens(0)
			return s.Of(s.Height(tk.Chrome.SearchHeight), s.Radius(tk.Chrome.SearchHeight/2), s.FontSize(tk.Type.Body), studio.BigScreenHeaderFocusAttr(colors(), tk))
		}))
	}
	w.mu.Lock()
	w.searchInput = inp
	w.mu.Unlock()
	ui.OnCleanup(func() {
		w.mu.Lock()
		if w.searchInput == inp {
			w.searchInput = nil
		}
		w.mu.Unlock()
	})
}

func (w *SettingsWindow) sidebarCategoryRow(page *Page, soft bool) studio.NavRowOptions {
	return studio.NavRowOptions{
		ID:        page.ID,
		Label:     page.Title,
		Title:     page.Title,
		Soft:      soft,
		BigScreen: w.isBigScreen,
		Selected:  func() bool { return w.selectedPage.Get() == page.ID },
		OnClick: func() {
			w.setSelectedPage(page.ID)
			w.refreshPageState(page.ID)
			w.selectedSec.Set("")
			w.highlightKey.Set("")
			w.searchQuery.Set("")
		},
		RenderIcon: func(hovered func() bool) ui.Element {
			if page.IconImage != nil {
				return ui.Box().Style(
					s.Width(settingsSidebarIconBoxSize),
					s.Height(settingsSidebarIconBoxSize),
					s.Align(s.Center),
					s.Justify(s.Center),
					s.NoShrink(true),
				).Children(func() {
					studio.RenderPluginIcon(page.IconImage, page.ID, settingsSidebarIconBoxSize, 5)
				})
			}
			return kubaiPageIconView(page.Icon, settingsSidebarIconBoxSize, hovered)
		},
	}
}

func (w *SettingsWindow) renderPageContent(cur *Page, colors func() kubaiColors, compact func() bool, embedded bool) {
	for _, sec := range cur.Sections {
		w.renderSectionWithMode(sec, colors, compact, embedded)
	}
}

// renderCompactSearchField renders an iOS-crafted rounded pill search bar (Height 40, Radius 12)
// for the top of compact Level 1 Settings.
func (w *SettingsWindow) renderCompactSearchField(colors func() studio.Colors) {
	inp := ui.TextInput(w.searchQuery).
		Search().
		Placeholder(i18n.T("settings.searchPlaceholder")).
		OnTextKey(func(k ui.TextKey) bool {
			if k.Key != ui.KeyEscape || k.Mods != 0 || k.Text() == "" {
				return false
			}
			k.SetText("")
			return true
		})
	inp.Label(i18n.T("settings.searchLabel"))

	inp.Style(
		s.Width(s.Fill),
		s.Height(40),
		s.MinHeight(40),
		s.Padding(6, 34, 6, 38),
		s.Radius(12),
		s.BorderWidth(0),
		s.FontSize(14),
		ui.Animate(settingsRowTransition),
		s.Dynamic(func() s.Attr {
			sc := colors()
			bg, hover, active := studio.PillSurfaceColors(sc)
			return s.Of(
				s.Background(bg),
				s.TextColor(sc.TextPrimary),
				s.Hover(s.Background(hover)),
				s.Focused(s.Background(active)),
			)
		}),
	)

	clearLabel := i18n.T("settings.clearSearch")
	if clearLabel == "" {
		clearLabel = "Clear Search"
	}

	inp.Children(func() {
		ui.Box().
			Role(ui.RoleNone).
			Label("Settings Search Icon").
			PassThrough(true).
			Style(
				s.Position(s.Absolute),
				s.Top(0),
				s.Bottom(0),
				s.Left(12),
				s.Width(20),
				s.Align(s.Center),
				s.Justify(s.Center),
			).Children(func() {
			kubaiLineIconView("search", 15, 1.85, kubaiSubtleIconColor)
		})

		ui.Show(func() bool { return w.searchQuery.Get() != "" }, func() {
			ui.Box().Style(
				s.Position(s.Absolute),
				s.Top(0),
				s.Bottom(0),
				s.Right(8),
				s.Justify(s.Center),
			).Children(func() {
				ui.ButtonBase().
					Label(clearLabel).
					OnClick(func() {
						w.searchQuery.Set("")
						inp.Focus()
					}).
					Style(
						s.Width(22),
						s.Height(22),
						s.Radius(11),
						s.Align(s.Center),
						s.Justify(s.Center),
						s.Cursor(s.CursorPointer),
						s.Dynamic(func() s.Attr {
							return s.Hover(s.Background(colors().HoverBg))
						}),
					).Children(func() {
					kubaiLineIconView("x", 13, 1.9, kubaiSubtleIconColor)
				})
			})
		})
	})

	w.mu.Lock()
	w.searchInput = inp
	w.mu.Unlock()
	ui.OnCleanup(func() {
		w.mu.Lock()
		if w.searchInput == inp {
			w.searchInput = nil
		}
		w.mu.Unlock()
	})
}

// renderNativeIOSDetailView renders Level 2 Settings detail content inside a natively
// pushed UIKit mygo.Window (hostWin.Push), letting UIKit provide the 120Hz push/pop
// parallax animation, native interactive swipe-back gesture, and Liquid Glass navigation bar.
func (w *SettingsWindow) renderNativeIOSDetailView(winFn func() *mygo.Window) func() {
	return func() {
		c := ui.Current()
		w.bindSettingsView(c)
		winSize := c.Size()
		safeArea := c.SafeArea()
		reserved := c.Reserved()

		curLocale := func() string {
			if l := c.Locale(); l != "" {
				return l
			}
			return i18n.Locale()
		}
		w.pagesForLocale(curLocale())

		themeRev := ui.NewSignal[uint64](0)
		slotsRev := ui.NewSignal[uint64](0)
		if w.deps.PluginThemes != nil {
			ui.OnCleanup(w.deps.PluginThemes.Subscribe(func() {
				w.postMain(func() { themeRev.Set(themeRev.Peek() + 1) })
			}))
		}
		if w.deps.PluginSlots != nil {
			ui.OnCleanup(w.deps.PluginSlots.Subscribe(func() {
				w.postMain(func() {
					w.invalidatePages()
					slotsRev.Set(w.deps.PluginSlots.Revision())
				})
			}))
		}

		sysDark := ui.NewMemo(func() bool { return c.Theme().Dark })
		themeSig := bindPref(w.deps.Config, config.KeyThemeMaterial,
			func() config.Theme { return config.Theme(w.deps.Config.Int(config.KeyThemeMaterial)) },
			func(v config.Theme) { _ = w.deps.Config.Set(config.KeyThemeMaterial, v) },
		)
		studioColors := func() studio.Colors {
			if w.deps.PluginThemes != nil {
				_ = themeRev.Get()
				return w.deps.PluginThemes.ResolveStudioColors(themeSig.Get(), sysDark.Get())
			}
			return studio.ResolveColors(themeSig.Get(), sysDark.Get())
		}
		colors := func() kubaiColors {
			if w.deps.PluginThemes != nil {
				return fromStudioColors(studioColors())
			}
			return resolveKubaiColors(themeSig.Get(), sysDark.Get())
		}
		uiTheme := ui.NewMemo(func() *ui.Theme {
			base := resolveKubaiTheme(themeSig.Get(), sysDark.Get())
			if w.deps.PluginThemes == nil {
				return base
			}
			sc := studioColors()
			if sc.Dark {
				base = studio.DarkUITheme
			} else {
				base = studio.LightUITheme
			}
			cp := *base
			cp.Dark = sc.Dark
			cp.Background = sc.Canvas
			cp.Surface = sc.RaisedBg
			cp.SurfaceHover = sc.RaisedHover
			cp.SurfacePressed = sc.RaisedPressed
			cp.Border = sc.CardBorder
			cp.BorderStrong = sc.RaisedBorder
			cp.Text = sc.TextPrimary
			cp.TextMuted = sc.TextSecondary
			cp.Accent = sc.Brand
			cp.Danger = sc.Danger
			cp.Warning = sc.Warning
			cp.Success = sc.Positive
			return sc.Appearance.Theme(&cp)
		})

		ui.Effect(func() {
			sd := sysDark.Get()
			sc := colors()
			w.mu.Lock()
			w.lastSysDark = sd
			w.mu.Unlock()
			if winFn != nil && mygo.App.IsReady() {
				if dw := winFn(); dw != nil && w.isCurrentPushedDetail(dw) {
					_ = dw.SetBackgroundColor(colorToHex(sc.canvas))
				}
			}
		})
		ui.Effect(func() {
			_ = slotsRev.Get()
			_ = w.pagesRev.Get()
			if winFn != nil && !w.isCurrentPushedDetail(winFn()) {
				return
			}
			_, pagesByID, _ := w.pagesForLocale(curLocale())
			cur := pagesByID[w.selectedPage.Get()]
			if cur != nil && winFn != nil && mygo.App.IsReady() {
				if dw := winFn(); dw != nil && w.isCurrentPushedDetail(dw) {
					dw.SetTitle(cur.Title)
				}
			}
		})

		studio.EnsureToastViewport(studioColors, studio.ToastViewportOptions{
			DismissLabel: func() string { return i18n.T("common.dismiss") },
		})

		readPadX := func() float32 {
			if winSize != nil {
				vw := winSize.Get().Width
				if vw >= 600 {
					return 24
				}
				if vw >= 380 {
					return 20
				}
			}
			return settingsCompactContentPadX
		}

		ui.Themed(uiTheme).
			Label("Settings Native Detail Root").
			Style(
				s.Position(s.Relative),
				s.Width(s.Fill),
				s.Height(s.Fill),
				s.MinWidth(0),
				s.MinHeight(0),
				s.Grow(1),
				s.Direction(s.Vertical),
				s.Align(s.Stretch),
				s.Dynamic(func() s.Attr {
					sc := colors()
					return s.Of(s.Background(sc.canvas), s.TextColor(sc.textPrimary))
				}),
			).Children(func() {
			// Full-bleed canvas background behind iOS SafeArea (top nav bar & bottom tab bar/home indicator).
			ui.Box().
				Role(ui.RoleNone).
				Label("Settings Native Detail Canvas Bleed").
				PassThrough(true).
				Style(
					s.Position(s.Absolute),
					s.ZIndex(0),
					s.Dynamic(func() s.Attr {
						safe := safeArea.Get()
						return s.Of(
							s.Top(-safe.Top),
							s.Right(-safe.Right),
							s.Bottom(-safe.Bottom),
							s.Left(-safe.Left),
							s.Background(colors().canvas),
						)
					}),
				)

			// Bleed scroll container behind iOS's floating Liquid Glass dock on all edges
			// (left, right, and bottom) so Level 2 Settings pages scroll visibly underneath
			// both bottom and vertical translucent docks with zero hard clip line.
			ui.Column().
				Role(ui.RoleNone).
				Label("Settings Native Detail Body").
				Style(
					s.Position(s.Absolute),
					s.Top(0),
					s.ZIndex(1),
					s.Overflow(s.Clip),
					s.Dynamic(func() s.Attr {
						safe := safeArea.Get()
						return s.Of(
							s.Left(-safe.Left),
							s.Right(-safe.Right),
							s.Bottom(-nativeIOSDockInset(safeArea)),
						)
					}),
				).Children(func() {
				ui.Show(func() bool { return w.safeApplyActive != nil && w.safeApplyActive.Get() }, func() {
					ui.Box().Style(s.Width(s.Fill), s.NoShrink(true), s.Dynamic(func() s.Attr {
						px := readPadX()
						dockL, dockR := w.nativeIOSHorizontalDockInsets(safeArea, reserved, true)
						return s.Padding(10, px+dockR, 4, px+dockL)
					})).Children(func() {
						w.renderSafeApplyBanner(colors)
					})
				})

				ui.Dynamic(func() {
					_ = slotsRev.Get()
					_ = w.pagesRev.Get()
					if winFn != nil && !w.isCurrentPushedDetail(winFn()) {
						return
					}
					_, pagesByID, _ := w.pagesForLocale(curLocale())
					pageID := w.selectedPage.Get()
					cur := pagesByID[pageID]
					if cur == nil {
						return
					}
					scroll := w.pageScrolls[pageID]
					if scroll == nil {
						scroll = ui.NewScrollState()
						w.pageScrolls[pageID] = scroll
					}
					ui.ScrollView().
						TrackScroll(scroll).
						Label("Settings Native Detail Scroll").
						Style(
							s.Grow(1),
							s.MinHeight(0),
							s.Width(s.Fill),
							s.Gap(settingsCompactSectionGap),
							s.Dynamic(func() s.Attr {
								px := readPadX()
								dockL, dockR := w.nativeIOSHorizontalDockInsets(safeArea, reserved, true)
								return s.Padding(12, px+dockR, 44+nativeIOSDockInset(safeArea), px+dockL)
							}),
						).Children(func() {
						w.renderPageContent(cur, colors, func() bool { return true }, true)
					})
				})
			})

			w.renderPluginModals(colors)
		})
	}
}

// renderCompactView renders the Cupertino + Kubai two-level mobile navigation stack
// when viewport width is narrower than the active compact breakpoint.
func (w *SettingsWindow) renderCompactView(
	titleBar ui.Reader[ui.TitleBar],
	winSize ui.Reader[ui.Size],
	safeArea ui.Reader[ui.Insets],
	reserved ui.Reader[ui.Reserved],
	embedded bool,
	studioColors func() studio.Colors,
	colors func() kubaiColors,
	curLocale func() string,
	slotsRev *ui.Signal[uint64],
	pageScrolls map[string]*ui.ScrollState,
	compact func() bool,
) {
	hasOuterLeftRail := func() bool {
		if !embedded || winSize == nil || w.isNativeIOS() {
			return false
		}
		vw := winSize.Get().Width
		return vw >= settingsOuterRailBreakpoint
	}
	readTopInset := func() float32 {
		// MyGo's root already applies Context.SafeArea() padding on mobile, so only
		// add top clearance for desktop window controls (titleBar.Bottom > 0).
		if titleBar == nil {
			return 0
		}
		tb := titleBar.Get()
		if tb.Bottom <= 0 {
			return 0
		}
		// Always clear right-side caption buttons (Windows/Linux) even when the outer left rail is shown.
		if tb.Right > 0 {
			return tb.Bottom + 4
		}
		if !hasOuterLeftRail() {
			return tb.Bottom + 10
		}
		return 0
	}
	readOcclusionInsets := func(topPad float32) (float32, float32) {
		if embedded && w.isNativeIOS() {
			return 0, 0
		}
		if reserved == nil || winSize == nil {
			return 0, 0
		}
		res := reserved.Get()
		vw := winSize.Get().Width
		safe := ui.Insets{}
		if safeArea != nil {
			safe = safeArea.Get()
		}
		regL, regR := safe.Left, safe.Right
		if hasOuterLeftRail() {
			if res.VerticalBar == ui.SideRight {
				regR += 80
			} else {
				regL += 80
			}
		}
		return reservedTopOcclusionInsets(res, vw, regL, regR, safe.Top+readTopInset()+topPad)
	}
	readViewportW := func() float32 {
		if winSize != nil {
			if vw := winSize.Get().Width; vw > 0 {
				return vw
			}
		}
		return 402
	}
	readPadX := func() float32 {
		if winSize != nil {
			vw := winSize.Get().Width
			if vw >= 600 {
				return 24
			}
			if vw >= 380 {
				return 20
			}
		}
		return settingsCompactContentPadX
	}
	readBottomInset := func() float32 {
		return w.scrollBottomInset(embedded, safeArea)
	}
	readDockEdgeInsets := func() (float32, float32) {
		return w.nativeIOSHorizontalDockInsets(safeArea, reserved, embedded && w.isNativeIOS())
	}

	swipeDragX := ui.NewSignal(float32(0))
	swipeDragging := ui.NewSignal(false)
	showInlineDetail := func() bool {
		if w.compactShowingDetail == nil || !w.compactShowingDetail.Get() {
			return false
		}
		if w.nativeDetailOpen != nil && w.nativeDetailOpen.Get() {
			return false
		}
		return true
	}

	ui.Box().
		Label("Settings Compact Shell").
		Style(
			s.Position(s.Relative),
			s.Overflow(s.Clip),
			s.Grow(1),
			s.MinWidth(0),
			s.MinHeight(0),
			s.Width(s.Fill),
			s.Height(s.Fill),
			s.Dynamic(func() s.Attr {
				sc := colors()
				if hasOuterLeftRail() {
					return s.Of(
						s.Background(sc.canvas),
						s.BorderWidth(0, 0, 0, 1),
						s.BorderColor(sc.sidebarBorder),
					)
				}
				return s.Background(sc.canvas)
			}),
		).Children(func() {
		// Level 1 Root Layer: stays mounted on root, and peeks underneath with
		// subtle parallax while the user interactively edge-swipes back from Level 2.
		ui.Show(func() bool { return !showInlineDetail() || swipeDragging.Get() }, func() {
			ui.Column().
				Role(ui.RoleNone).
				Label("Settings Compact Root Stage").
				Style(
					s.Position(s.Absolute),
					s.Top(0),
					s.Right(0),
					s.Bottom(0),
					s.Left(0),
					s.ZIndex(1),
					s.Dynamic(func() s.Attr {
						vw := readViewportW()
						parallax := min(vw*0.24, float32(96))
						if swipeDragging.Get() {
							dx := swipeDragX.Get()
							progress := float32(0)
							if vw > 0 {
								progress = min(float32(1), max(float32(0), dx/vw))
							}
							return s.Of(
								ui.Animate(nil),
								s.X(-parallax*(1-progress)),
								s.Opacity(0.72+0.28*progress),
								s.Background(colors().canvas),
							)
						}
						return s.Of(
							ui.Animate(settingsCompactPushTransition),
							s.Enter(s.X(-parallax*0.75), s.Opacity(0.8)),
							s.Exit(s.X(-parallax), s.Opacity(0.72)),
							s.X(0),
							s.Opacity(1),
							s.Background(colors().canvas),
						)
					}),
				).Children(func() {
				w.renderCompactRootView(readTopInset, readBottomInset, readDockEdgeInsets, readPadX, readOcclusionInsets, safeArea, embedded, studioColors, colors, curLocale, slotsRev)
			})
		})

		// Level 2 Detail Layer (Android & narrow desktop fallback with animated slide
		// + live finger-tracking left-edge swipe-back). On iOS with HostWindow, native
		// hostWin.Push(detailWin) owns Level 2 so nativeDetailOpen suppresses this layer.
		ui.Show(showInlineDetail, func() {
			w.renderCompactDetailView(readTopInset, readBottomInset, readDockEdgeInsets, readPadX, readViewportW, readOcclusionInsets, swipeDragX, swipeDragging, safeArea, embedded, studioColors, colors, curLocale, slotsRev, pageScrolls, func() bool { return true })
		})
	})
}

func (w *SettingsWindow) renderCompactRootView(
	readTopInset func() float32,
	readBottomInset func() float32,
	readDockEdgeInsets func() (float32, float32),
	readPadX func() float32,
	readOcclusionInsets func(topPad float32) (float32, float32),
	safeArea ui.Reader[ui.Insets],
	embedded bool,
	studioColors func() studio.Colors,
	colors func() kubaiColors,
	curLocale func() string,
	slotsRev *ui.Signal[uint64],
) {
	// Top safe-area / traffic-light clearance spacer (draggable on desktop narrow windows)
	ui.Box().DragWindow().Style(s.Dynamic(func() s.Attr {
		top := readTopInset()
		return s.Of(s.Width(s.Fill), s.Height(top), s.NoShrink(true))
	}))

	// Compact root title header is shown ONLY on narrow desktop windows that need
	// custom window controls / draggable titlebar chrome. On mobile (iOS & Android),
	// start cleanly with the Search bar followed by grouped category cards.
	showCompactRootTitle := !w.isMobileCompactRoot()
	if showCompactRootTitle {
		ui.Row().
			DragWindow().
			Label("Settings Compact Header").
			Style(
				s.Width(s.Fill),
				s.NoShrink(true),
				s.Align(s.Center),
				s.Gap(8),
				s.Dynamic(func() s.Attr {
					px := readPadX()
					dockL, dockR := readDockEdgeInsets()
					occL, occR := readOcclusionInsets(12)
					leftPad := max(px+settingsCardInnerRail(embedded), occL) + dockL
					rightPad := max(px, occR) + dockR
					if w.useCustomWindowControls() {
						rightPad = max(float32(12), occR) + dockR
					}
					return s.Padding(12, rightPad, 10, leftPad)
				}),
			).Children(func() {
			ui.Text(func() string {
				_ = curLocale()
				return i18n.T("settings.windowTitle")
			}).
				Label("Settings Compact Root Title").
				Style(
					s.Grow(1),
					s.MinWidth(0),
					s.FontSize(26),
					s.FontWeight(s.Bold),
					s.LetterSpacing(-0.45),
					s.SingleLine(true),
					s.Ellipsis("…"),
					s.Dynamic(func() s.Attr {
						sc := colors()
						return s.Of(s.TextColor(sc.textPrimary), sc.appearance.Typography(26))
					}),
				)
			w.renderWindowControls(studioColors)
		})
	}

	// Full-width rounded pill search bar at top of Level 1 (Height 40, Radius 12).
	ui.Box().Style(
		s.Width(s.Fill),
		s.NoShrink(true),
		s.Dynamic(func() s.Attr {
			px := readPadX()
			dockL, dockR := readDockEdgeInsets()
			topPad := float32(0)
			if !showCompactRootTitle {
				topPad = 10
			}
			leftPad, rightPad := px+dockL, px+dockR
			if !showCompactRootTitle {
				occL, occR := readOcclusionInsets(topPad)
				leftPad = max(px, occL) + dockL
				rightPad = max(px, occR) + dockR
			}
			return s.Padding(topPad, rightPad, 14, leftPad)
		}),
	).Children(func() {
		w.renderCompactSearchField(studioColors)
	})

	// Either inline search results or grouped category list
	ui.Dynamic(func() {
		_ = slotsRev.Get()
		_ = w.pagesRev.Get()
		pages, _, searchIndex := w.pagesForLocale(curLocale())
		if q := strings.TrimSpace(w.searchQuery.Get()); q != "" {
			w.renderSearchResults(searchIndex, q, colors, true, embedded, readBottomInset, readDockEdgeInsets)
			return
		}

		// Group consecutive pages by Page.Group so ungrouped entries form a top card
		// and each named group gets a clean iOS Inset Grouped section header + card.
		type pageGroup struct {
			name  string
			pages []*Page
		}
		var groups []pageGroup
		for _, p := range pages {
			if len(groups) == 0 || groups[len(groups)-1].name != p.Group {
				groups = append(groups, pageGroup{name: p.Group, pages: []*Page{p}})
			} else {
				groups[len(groups)-1].pages = append(groups[len(groups)-1].pages, p)
			}
		}

		ui.ScrollView().
			Label("Settings Categories").
			Style(
				s.Grow(1),
				s.MinHeight(0),
				s.Width(s.Fill),
			).Children(func() {
			ui.Column().Style(
				s.Width(s.Fill),
				s.Gap(20),
				s.Dynamic(func() s.Attr {
					px := readPadX()
					dockL, dockR := readDockEdgeInsets()
					return s.Padding(2, px+dockR, 44+readBottomInset(), px+dockL)
				}),
			).Children(func() {
				compactRowPadX := settingsCardPadX
				if embedded {
					compactRowPadX = settingsEmbeddedCardPadX
				}
				compactInnerRail := settingsCardInnerRail(embedded)
				for gi, grp := range groups {
					group := grp
					if group.name != "" {
						topPad := float32(14)
						if gi == 0 {
							topPad = 4
						}
						ui.Box().
							Role(ui.RoleNone).
							Label("Sidebar Group "+group.name).
							Style(
								s.Width(s.Fill),
								s.Padding(topPad, compactInnerRail, 4, compactInnerRail),
							).Children(func() {
							ui.Text(group.name).
								Label("Sidebar Group Label "+group.name).
								Style(
									s.FontSize(11),
									s.FontWeight(s.Semibold),
									s.LetterSpacing(0.2),
									s.SingleLine(true),
									s.Dynamic(func() s.Attr {
										return s.TextColor(studioColors().TextMuted)
									}),
								)
						})
					}
					renderCard := studio.StudioCard
					if embedded {
						renderCard = studio.SoftCard
					}
					renderCard(
						fmt.Sprintf("Compact Category Group %d", gi),
						studioColors,
						s.Radius(16),
						func() {
							for pi, p := range group.pages {
								page := p
								if pi > 0 {
									// 1px inset hairline aligned with category title text:
									// row left pad + 24 DIP Kubai icon slot + 14 DIP gap.
									ui.Box().Style(
										s.Width(s.Fill),
										s.Padding(0, compactRowPadX, 0, compactRowPadX+24+14),
									).Children(func() {
										ui.Divider().Role(ui.RoleNone).Style(s.Dynamic(func() s.Attr {
											sc := colors()
											if embedded {
												if sc.dark {
													return s.Background(s.RGBA(255, 255, 255, 0.08))
												}
												return s.Background(s.RGBA(0, 0, 0, 0.07))
											}
											return s.Background(sc.hairline)
										}))
									})
								}
								w.renderCompactCategoryRow(page, embedded, colors)
							}
						},
					)
				}
				w.renderExitBigScreenButton(colors)
			})
		})
	})
}

func (w *SettingsWindow) renderCompactCategoryRow(page *Page, embedded bool, colors func() kubaiColors) {
	rowPadX := settingsCardPadX
	if embedded {
		rowPadX = settingsEmbeddedCardPadX
	}
	btn := ui.ButtonBase().
		FocusRing(false).
		Label(page.Title).
		OnClick(func() {
			if platform.IsMobile() || w.isNativeIOS() {
				mygo.Haptics.Selection()
			}
			w.searchQuery.Set("")
			w.openCompactDetailFromRoot(page.ID, "", "")
		}).
		Style(
			s.Width(s.Fill),
			s.MinHeight(54),
			s.Padding(11, rowPadX),
			s.Align(s.Center),
			s.Justify(s.Start),
			s.Gap(14),
			s.Cursor(s.CursorPointer),
			ui.Animate(settingsRowTransition),
			s.Dynamic(func() s.Attr {
				sc := colors()
				hoverBg := sc.hoverBg
				pressedBg := sc.pressedBg
				if embedded {
					if sc.dark {
						hoverBg = s.RGBA(255, 255, 255, 0.05)
						pressedBg = s.RGBA(255, 255, 255, 0.10)
					} else {
						hoverBg = s.RGBA(0, 0, 0, 0.035)
						pressedBg = s.RGBA(0, 0, 0, 0.075)
					}
				}
				return s.Of(
					s.Background(s.Transparent),
					s.TextColor(sc.textPrimary),
					s.Hover(s.Background(hoverBg)),
					s.Pressed(s.Background(pressedBg)),
				)
			}),
		)

	btn.Children(func() {
		compactCategoryIconView(page.Icon, page.IconImage, page.ID, "Compact Category Badge "+page.ID)
		ui.Text(page.Title).
			Role(ui.RoleNone).
			Label("Compact Category Label "+page.ID).
			Style(
				s.Grow(1),
				s.MinWidth(0),
				s.FontSize(15),
				s.FontWeight(s.Medium),
				s.SingleLine(true),
				s.Ellipsis("…"),
				s.Dynamic(func() s.Attr {
					sc := colors()
					return s.Of(s.TextColor(sc.textPrimary), sc.appearance.Typography(15))
				}),
			)
		ui.Box().
			Role(ui.RoleNone).
			Style(
				s.Width(16),
				s.Height(16),
				s.Align(s.Center),
				s.Justify(s.Center),
				s.NoShrink(true),
			).Children(func() {
			kubaiLineIconView("chevron-right", 14, 1.9, kubaiSubtleIconColor)
		})
	})
}

func (w *SettingsWindow) renderCompactDetailView(
	readTopInset func() float32,
	readBottomInset func() float32,
	readDockEdgeInsets func() (float32, float32),
	readPadX func() float32,
	readViewportW func() float32,
	readOcclusionInsets func(topPad float32) (float32, float32),
	dragX *ui.Signal[float32],
	dragging *ui.Signal[bool],
	safeArea ui.Reader[ui.Insets],
	embedded bool,
	studioColors func() studio.Colors,
	colors func() kubaiColors,
	curLocale func() string,
	slotsRev *ui.Signal[uint64],
	pageScrolls map[string]*ui.ScrollState,
	compact func() bool,
) {
	var swipeState SettingsEdgeSwipeState

	ui.Column().
		Role(ui.RoleNone).
		Label("Settings Compact Detail Stage").
		Style(
			s.Position(s.Absolute),
			s.Top(0),
			s.Right(0),
			s.Bottom(0),
			s.Left(0),
			s.ZIndex(2),
			s.Dynamic(func() s.Attr {
				sc := colors()
				vw := readViewportW()
				if dragging.Get() {
					dx := dragX.Get()
					return s.Of(
						ui.Animate(nil),
						s.Background(sc.canvas),
						s.X(dx),
						s.Shadow(s.BoxShadow{X: -8, Blur: 24, Color: s.RGBA(0, 0, 0, 0.24)}),
					)
				}
				return s.Of(
					ui.Animate(settingsCompactPushTransition),
					s.Enter(s.X(min(vw*0.32, float32(128))), s.Opacity(0.92)),
					s.Exit(s.X(vw), s.Opacity(0.94)),
					s.Background(sc.canvas),
					s.X(0),
					s.Opacity(1),
				)
			}),
		).Children(func() {
		// Top safe-area / traffic-light clearance spacer
		ui.Box().DragWindow().Style(s.Dynamic(func() s.Attr {
			top := readTopInset()
			return s.Of(s.Width(s.Fill), s.Height(top), s.NoShrink(true))
		}))

		// Compact Level 2 Cupertino navigation header bar: Back left, centered title, right balance spacer.
		ui.Row().
			DragWindow().
			Label("Settings Header").
			Style(
				s.Width(s.Fill),
				s.Height(52),
				s.NoShrink(true),
				s.Align(s.Center),
				s.Gap(8),
				s.BorderWidth(0, 0, 1, 0),
				s.Dynamic(func() s.Attr {
					sc := colors()
					dockL, dockR := readDockEdgeInsets()
					occL, occR := readOcclusionInsets(0)
					leftPad := max(float32(8), occL) + dockL
					rightPad := max(float32(12), occR) + dockR
					return s.Of(
						s.Padding(0, rightPad, 0, leftPad),
						s.Background(sc.canvas),
						s.BorderColor(sc.hairline),
					)
				}),
			).Children(func() {
			backLabel := i18n.T("common.back")
			ui.Box().Style(s.Width(76), s.NoShrink(true), s.Align(s.Start), s.Justify(s.Center)).Children(func() {
				ui.ButtonBase().
					FocusRing(false).
					Label(backLabel).
					OnClick(func() {
						w.compactShowingDetail.Set(false)
					}).
					Style(
						s.Height(44),
						s.MinWidth(44),
						s.Padding(0, 10, 0, 6),
						s.Radius(8),
						s.Align(s.Center),
						s.Gap(4),
						s.NoShrink(true),
						s.Cursor(s.CursorPointer),
						ui.Animate(settingsRowTransition),
						s.Dynamic(func() s.Attr {
							sc := colors()
							return s.Of(
								s.TextColor(sc.brand),
								s.Hover(s.Background(sc.hoverBg)),
								s.Pressed(s.Background(sc.pressedBg)),
							)
						}),
					).Children(func() {
					kubaiLineIconView("chevron-left", 16, 1.9, func(bool) s.Color { return colors().brand })
					ui.Text(func() string {
						_ = curLocale()
						return i18n.T("common.back")
					}).
						Role(ui.RoleNone).
						Style(
							s.FontSize(14),
							s.FontWeight(s.Medium),
							s.SingleLine(true),
							s.Dynamic(func() s.Attr { return s.TextColor(colors().brand) }),
						)
				})
			})

			ui.Text(func() string {
				_ = slotsRev.Get()
				_ = w.pagesRev.Get()
				_, pagesByID, _ := w.pagesForLocale(curLocale())
				if cur := pagesByID[w.selectedPage.Get()]; cur != nil {
					return cur.Title
				}
				return ""
			}).
				Label("Settings Page Title").
				Style(
					s.Grow(1),
					s.MinWidth(0),
					s.FontSize(16),
					s.FontWeight(s.Semibold),
					s.LetterSpacing(-0.2),
					s.SingleLine(true),
					s.Ellipsis("…"),
					s.TextAlign(s.Center),
					s.Dynamic(func() s.Attr {
						sc := colors()
						return s.Of(s.TextColor(sc.textPrimary), sc.appearance.Typography(16))
					}),
				)

			if w.useCustomWindowControls() {
				w.renderWindowControls(studioColors)
			} else {
				// Symmetrical trailing balance box so the page title remains optically centered.
				ui.Box().Role(ui.RoleNone).Style(s.Width(76), s.NoShrink(true))
			}
		})

		// Inline SafeApply confirmation banner in compact detail view
		ui.Show(func() bool { return w.safeApplyActive != nil && w.safeApplyActive.Get() }, func() {
			ui.Box().Style(s.Width(s.Fill), s.NoShrink(true), s.Dynamic(func() s.Attr {
				px := readPadX()
				dockL, dockR := readDockEdgeInsets()
				return s.Padding(10, px+dockR, 4, px+dockL)
			})).Children(func() {
				w.renderSafeApplyBanner(colors)
			})
		})

		// Scrollable detail page content with compact horizontal padding + generous bottom clearance
		ui.Dynamic(func() {
			_ = slotsRev.Get()
			_ = w.pagesRev.Get()
			_, pagesByID, _ := w.pagesForLocale(curLocale())
			pageID := w.selectedPage.Get()
			cur := pagesByID[pageID]
			if cur == nil {
				return
			}
			scroll := pageScrolls[pageID]
			if scroll == nil {
				scroll = ui.NewScrollState()
				pageScrolls[pageID] = scroll
			}
			ui.ScrollView().TrackScroll(scroll).Style(
				s.Grow(1),
				s.MinHeight(0),
				s.Width(s.Fill),
				s.Gap(settingsCompactSectionGap),
				s.Dynamic(func() s.Attr {
					px := readPadX()
					dockL, dockR := readDockEdgeInsets()
					return s.Padding(16, px+dockR, 44+readBottomInset(), px+dockL)
				}),
			).Children(func() {
				w.renderPageContent(cur, colors, compact, embedded)
			})
		})

		// Left-edge interactive swipe-back strip (28 DIP wide, starts below the 52 DIP header).
		ui.Box().
			Role(ui.RoleNone).
			Label("Settings Edge Swipe Back").
			DragAxis(s.Horizontal).
			OnPointer(func(ev ui.PointerEvent) {
				now := time.Now()
				if c := ui.Current(); c != nil {
					now = c.Now()
				}
				switch ev.Kind {
				case ui.PointerPress:
					if ev.Button != 0 {
						return
					}
					if swipeState.Begin(ev.Window.X, ev.X, now) {
						dragging.Set(true)
						dragX.Set(0)
					}
				case ui.PointerMove:
					if !swipeState.active {
						return
					}
					dx, crossed := swipeState.UpdateWithThreshold(ev.Window.X, now)
					dragX.Set(dx)
					if crossed {
						mygo.Haptics.Light()
					}
				case ui.PointerRelease, ui.PointerCancel:
					if !swipeState.active {
						return
					}
					committed := swipeState.End(ev.Window.X, now, ev.Kind == ui.PointerCancel)
					dragging.Set(false)
					dragX.Set(0)
					if committed {
						w.compactShowingDetail.Set(false)
					}
				}
			}).
			Style(
				s.Position(s.Absolute),
				s.Bottom(0),
				s.Width(settingsEdgeSwipeZoneWidth),
				s.ZIndex(18),
				s.Background(s.Transparent),
				s.Dynamic(func() s.Attr {
					dockL, _ := readDockEdgeInsets()
					return s.Of(s.Top(readTopInset()+52), s.Left(dockL))
				}),
			)
	})
}

func (w *SettingsWindow) renderSection(sec *Section, colors func() kubaiColors) {
	w.renderSectionWithMode(sec, colors, nil, false)
}

func (w *SettingsWindow) renderSectionWithMode(sec *Section, colors func() kubaiColors, compact func() bool, embedded bool) {
	if sec.Visible != nil {
		ui.Show(sec.Visible, func() {
			w.renderSectionBody(sec, colors, compact, embedded)
		})
		return
	}
	w.renderSectionBody(sec, colors, compact, embedded)
}

func (w *SettingsWindow) renderSectionBody(sec *Section, colors func() kubaiColors, compact func() bool, embedded bool) {
	secID := sec.ID
	var secElem ui.Element

	// Split section items into visual card groups wherever CardBreak() appears.
	var groups [][]*Item
	var current []*Item
	for _, it := range sec.Items {
		if it == nil {
			continue
		}
		if it.IsCardBreak {
			if len(current) > 0 {
				groups = append(groups, current)
				current = nil
			}
			continue
		}
		if it.Render == nil {
			continue
		}
		if embedded && w.tvControl.RegisterInput != nil && it.inlineTV {
			current = append(current, it.Children...)
			continue
		}
		current = append(current, it)
	}
	if len(current) > 0 {
		groups = append(groups, current)
	}

	ui.Column().Ref(&secElem).Style(s.Width(s.Fill), s.Gap(settingsSectionTitleGap)).Children(func() {
		if sec.Title != "" {
			ui.Box().Style(
				s.Width(s.Fill),
				s.Padding(0, 0, 0, settingsCardInnerRail(embedded)),
			).Children(func() {
				if embedded {
					ui.Text(sec.Title).Style(
						s.FontWeight(s.Semibold),
						s.LetterSpacing(-0.1),
						s.Dynamic(func() s.Attr {
							fs := float32(14)
							if w.isBigScreen() {
								fs = SettingsTVMetrics(true, 0, 0).SectionHeaderFontSize
							}
							sc := colors()
							return s.Of(s.FontSize(fs), sc.appearance.Typography(fs), s.TextColor(sc.textPrimary))
						}),
					)
				} else {
					ui.Text(sec.Title).Style(
						s.FontWeight(s.Semibold),
						s.LetterSpacing(0.3),
						s.Dynamic(func() s.Attr {
							fs := float32(12)
							if w.isBigScreen() {
								fs = SettingsTVMetrics(true, 0, 0).SectionHeaderFontSize
							}
							sc := colors()
							return s.Of(s.FontSize(fs), sc.appearance.Typography(fs), s.TextColor(sc.textSecondary))
						}),
					)
				}
			})
		}

		bodyGap := settingsSectionCardGap
		if sec.Frameless {
			bodyGap = settingsSectionGap
		}
		ui.Column().Style(s.Width(s.Fill), s.Gap(bodyGap)).Children(func() {
			rc := &renderCtx{
				colors:        colors,
				highlightKey:  w.highlightKey,
				tvControl:     w.tvControl,
				disabled:      sec.Disabled,
				compact:       compact,
				bigScreen:     w.isBigScreen,
				bigScreenPeek: w.isBigScreenPeek,
				safeApply:     w.BeginSafeApply,
				embedded:      embedded,
			}

			if sec.Frameless {
				for _, grp := range groups {
					for _, item := range grp {
						item.Render(rc)
					}
				}
				return
			}

			for gi, grp := range groups {
				items := grp
				hasIcons := false
				for _, it := range items {
					if it.Icon != "" {
						hasIcons = true
						break
					}
				}
				cardRC := *rc
				cardRC.iconColumn = hasIcons
				// Keep the appearance recovery controls legible even if the
				// active plugin uses identical foreground and background colors.
				if items[0].PrefKey == config.KeyPluginUIEnabled {
					cardRC.colors = builtinSettingsColors(colors)
				}
				inset := settingsCardPadX
				if embedded {
					inset = settingsEmbeddedCardPadX
					if hasIcons {
						inset = settingsEmbeddedCardIconInset
					}
				} else if hasIcons {
					inset = settingsCardIconInset
				}
				renderCard := studio.StudioCard
				if embedded {
					renderCard = studio.SoftCard
				}
				cardExtra := s.Attr{}
				if compact != nil && compact() {
					cardExtra = s.Radius(16)
				}
				renderCard(
					fmt.Sprintf("Settings Card %s %d", secID, gi),
					func() studio.Colors { return toStudioColors(cardRC.sc()) },
					cardExtra,
					func() {
						for i, item := range items {
							if i > 0 {
								renderInsetHairline(&cardRC, inset, item.Title)
							}
							item.Render(&cardRC)
						}
					},
				)
			}
		})
	})

	if secID != "" {
		ui.Effect(func() {
			if w.selectedSec.Get() == secID {
				secElem.ScrollIntoView(ui.ScrollIntoViewOptions{Align: s.Start, NearestContainer: true})
			}
		})
	}
}

// TVSearch exposes ranked settings actions to the embedded search overlay
// without applying its draft to the category sidebar.
func (w *SettingsWindow) TVSearch(query string, add func(id, title, page string, open func())) {
	_, _, index := w.ensurePagesLocale()
	entries := index.search(query, library.PinyinQuery(query))
	if strings.TrimSpace(query) == "" {
		for _, entry := range index.entries {
			switch entry.PrefKey {
			case config.KeyAppLanguage, config.KeyThemeMaterial, config.KeyHardwareDecoder, config.KeyVideoBrightness, config.KeySubVisible:
				entries = append(entries, entry)
			}
		}
	}
	for _, entry := range entries {
		id := entry.PageID + ":" + entry.SectionID + ":" + string(entry.PrefKey) + ":" + entry.Title
		add(id, entry.Title, entry.PageTitle, func() { w.openSearchEntry(entry, false) })
	}
}

func (w *SettingsWindow) openSearchEntry(e SearchEntry, compact bool) {
	if compact && (platform.IsMobile() || w.isNativeIOS()) {
		mygo.Haptics.Selection()
	}
	secID := e.SectionID
	if secID == "" {
		secID = sectionID(e.PageID, e.Section)
	}
	highlight := e.Title
	if e.PrefKey != "" {
		highlight = string(e.PrefKey)
	}
	if compact {
		w.searchQuery.Set("")
		w.openCompactDetailFromRoot(e.PageID, secID, highlight)
		return
	}
	w.setSelectedPage(e.PageID)
	w.refreshPageState(e.PageID)
	w.selectedSec.Set(secID)
	w.highlightKey.Set(highlight)
	// Publish the target before replacing the results with its page.
	w.searchQuery.Set("")
	if w.tvControl.FocusSearchHit != nil {
		key := "setting:" + string(e.PrefKey)
		if e.PrefKey == "" {
			key = "setting:action:" + e.Title
		}
		w.tvControl.FocusSearchHit(key)
	}
}

func (w *SettingsWindow) renderSearchResults(searchIndex *SearchIndex, query string, colors func() kubaiColors, compact bool, embedded bool, readBottomInset func() float32, readEdgeInsets func() (float32, float32)) {
	results := searchIndex.Search(query)
	padX := settingsContentPadX
	if compact {
		padX = settingsCompactContentPadX
	}
	scrollStyle := []s.Attr{
		s.Grow(1),
		s.MinHeight(0),
		s.Width(s.Fill),
		s.Gap(12),
		s.Dynamic(func() s.Attr {
			bottom := float32(32)
			if compact {
				bottom = 44
			}
			if readBottomInset != nil {
				bottom += readBottomInset()
			}
			dockL, dockR := float32(0), float32(0)
			if readEdgeInsets != nil {
				dockL, dockR = readEdgeInsets()
			}
			return s.Padding(6, padX+dockR, bottom, padX+dockL)
		}),
	}
	if !compact {
		scrollStyle = append(scrollStyle, s.Align(s.Center))
	}
	searchScroll := w.pageScrolls["__search__"]
	if searchScroll == nil {
		searchScroll = ui.NewScrollState()
		w.pageScrolls["__search__"] = searchScroll
	}
	ui.ScrollView().TrackScroll(searchScroll).Style(scrollStyle...).Children(func() {
		if len(results) == 0 {
			emptystate.Render(emptystate.Config{
				Label:        "Settings Search Empty Card",
				Style:        s.MinHeight(s.Percent(100)),
				Illustration: emptystate.SearchIllustration(),
				Title:        i18n.T("settings.noMatchingTitle"),
				Description:  i18n.T("settings.noMatchingHint"),
				Colors:       settingsEmptyStatePalette(colors),
			})
			return
		}

		renderResultsBody := func() {
			rowPadX := settingsCardPadX
			if embedded {
				rowPadX = settingsEmbeddedCardPadX
			}
			countPadLeft := settingsCardInnerRail(embedded)
			ui.Row().Style(
				s.Align(s.Center),
				s.Gap(8),
				s.Padding(0, 0, 0, countPadLeft),
			).Children(func() {
				ui.Text(i18n.Tf("settings.matchingCount", map[string]any{"count": len(results)})).
					Label("Settings Search Results Count").
					Style(
						s.FontSize(12.5),
						s.FontWeight(s.Medium),
						s.FontFeatures("tnum"),
						s.Dynamic(func() s.Attr { return s.TextColor(colors().textSecondary) }),
					)
			})

			resRadius := float32(12)
			resBorder := float32(1)
			if compact {
				resRadius = 16
				if embedded {
					resBorder = 0
				}
			} else if embedded {
				resRadius = 14
				resBorder = 0
			}
			ui.Column().
				Role(ui.RoleNone).
				Label("Settings Search Results Card").
				Style(
					s.Width(s.Fill),
					s.Radius(resRadius),
					s.BorderWidth(resBorder),
					s.Overflow(s.Clip),
					s.Dynamic(func() s.Attr {
						sc := colors()
						if embedded {
							return s.Background(studio.SoftCardBg(toStudioColors(sc)))
						}
						return s.Of(s.Background(sc.cardBg), s.BorderColor(sc.cardBorder))
					}),
				).Children(func() {
				for i, entry := range results {
					if i > 0 {
						insetLeft := rowPadX + settingsCardIconBoxSize + settingsCardIconGap
						if compact {
							insetLeft = rowPadX + 24 + 14
						}
						ui.Box().Style(s.Width(s.Fill), s.Padding(0, rowPadX, 0, insetLeft)).Children(func() {
							ui.Divider().Style(s.Dynamic(func() s.Attr {
								return s.Background(colors().hairline)
							}))
						})
					}
					e := entry
					open := func() { w.openSearchEntry(e, compact) }
					btn := ui.ButtonBase().FocusRing(false).Label(e.Title + " — " + e.PageTitle).OnClick(open)
					if embedded && w.tvControl.Register != nil {
						w.tvControl.Register(fmt.Sprintf("setting:result:%d", i), btn, open)
						btn.Style(s.Dynamic(func() s.Attr {
							return studio.BigScreenFocusPillAttr(toStudioColors(colors()), studio.BigScreenLayoutTokens(0))
						}))
					}
					btn.Style(
						s.Width(s.Fill),
						s.Padding(12, rowPadX),
						s.Cursor(s.CursorPointer),
						ui.Animate(settingsRowTransition),
						s.Dynamic(func() s.Attr {
							sc := colors()
							return s.Of(
								s.Hover(s.Background(sc.hoverBg)),
								s.Pressed(s.Background(sc.pressedBg)),
							)
						}),
					).Children(func() {
						crumb := e.PageTitle
						if e.Section != "" {
							crumb += " › " + e.Section
						}
						gap := settingsCardIconGap
						if compact {
							gap = 14
						}
						ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(gap)).Children(func() {
							if compact {
								compactCategoryIconView(e.PageIcon, e.PageIconImage, e.PageID, "")
							} else {
								ui.Box().Style(
									s.Width(settingsCardIconBoxSize),
									s.Height(settingsCardIconBoxSize),
									s.Align(s.Start),
									s.Justify(s.Center),
									s.NoShrink(true),
								).Children(func() {
									if studio.RenderPluginIcon(e.PageIconImage, e.PageID, 18, 4.5) {
										return
									}
									kubaiPageIconView(e.PageIcon, 18, nil)
								})
							}
							ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
								ui.Text(e.Title).Style(s.FontSize(13.5), s.FontWeight(s.Medium), s.Dynamic(func() s.Attr {
									return s.TextColor(colors().textPrimary)
								}))
								if e.Description != "" {
									ui.Text(e.Description).Style(s.FontSize(11.5), s.LineHeight(1.4), s.Dynamic(func() s.Attr {
										return s.TextColor(colors().textSecondary)
									}))
								}
								if compact {
									ui.Box().Style(s.Padding(4, 0, 0, 0), s.AlignSelf(s.Start)).Children(func() {
										ui.Badge(crumb).Style(kubaiBadgeStyle(colors, ""))
									})
								}
							})
							if compact {
								ui.Box().
									Role(ui.RoleNone).
									Style(
										s.Width(16),
										s.Height(16),
										s.Align(s.Center),
										s.Justify(s.Center),
										s.NoShrink(true),
									).Children(func() {
									kubaiLineIconView("chevron-right", 14, 1.9, kubaiSubtleIconColor)
								})
							} else {
								ui.Badge(crumb).Style(kubaiBadgeStyle(colors, ""), s.NoShrink(true))
							}
						})
					})
				}
			})
		}
		if compact {
			renderResultsBody()
		} else {
			ui.Column().Style(
				s.Width(s.Fill),
				s.Gap(20),
				s.Dynamic(func() s.Attr {
					if w.isBigScreen() {
						return s.Attr{}
					}
					return s.MaxWidth(settingsContentMaxWidth)
				}),
			).Children(renderResultsBody)
		}
	})
}

func sectionID(pageID, title string) string {
	return pageID + ":" + strings.ToLower(strings.ReplaceAll(strings.TrimSpace(title), " ", "-"))
}

// Embedded Settings shares the floating controls of the surrounding window.
func (w *SettingsWindow) scrollBottomInset(embedded bool, safeArea ui.Reader[ui.Insets]) float32 {
	if !embedded {
		return 0
	}
	if w.isBigScreen() {
		return studio.TVPromptInset()
	}
	if w.isNativeIOS() {
		return nativeIOSDockInset(safeArea)
	}
	return 0
}

// nativeIOSDockInset returns safeArea.Bottom when it reflects a floating Liquid
// Glass tab bar / home indicator (<= 120 DIP), and 0 when a software keyboard is open.
func nativeIOSDockInset(safeArea ui.Reader[ui.Insets]) float32 {
	if safeArea == nil {
		return 0
	}
	b := safeArea.Get().Bottom
	if b <= 0 || b > 120 {
		return 0
	}
	return b
}

// nativeIOSHorizontalDockInsets returns inner horizontal insets for hardware
// cutouts (< 60 DIP, e.g. iPhone landscape Dynamic Island) when Settings renders
// inside a full-bleed iOS native tab viewport or pushed detail window, while
// returning (0, 0) for floating side-dock edges (iPhone Duo safe.Left/Right >= 60
// or Reserved.VerticalBar != 0) so Level 1 and Level 2 Settings content spans
// symmetrically from px to px directly behind the translucent floating dock.
func (w *SettingsWindow) nativeIOSHorizontalDockInsets(safeArea ui.Reader[ui.Insets], reserved ui.Reader[ui.Reserved], active bool) (left, right float32) {
	if !active || safeArea == nil {
		return 0, 0
	}
	if reserved != nil && reserved.Get().VerticalBar != 0 {
		return 0, 0
	}
	safe := safeArea.Get()
	if safe.Left < 60 {
		left = safe.Left
	}
	if safe.Right < 60 {
		right = safe.Right
	}
	return left, right
}
