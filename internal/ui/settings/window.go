package settings

import (
	"context"
	"fmt"
	"github.com/nexmoe/BeePlayer/internal/agent"
	"github.com/nexmoe/BeePlayer/internal/download"
	"github.com/nexmoe/BeePlayer/internal/extman"
	"github.com/nexmoe/BeePlayer/internal/library"
	syncpkg "github.com/nexmoe/BeePlayer/internal/sync"
	"github.com/nexmoe/BeePlayer/internal/vfs"
	"maps"
	"runtime"
	"strings"
	"sync"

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
)

// sidebarOuterPadLeft returns the sidebar outer left/right padding aligned directly
// with the macOS red traffic light's leftmost edge (TitleBar.ControlsLeft).
func sidebarOuterPadLeft(tb ui.TitleBar) float32 {
	return studio.SidebarOuterPadLeft(tb)
}

// SettingsDeps bundles all application services consumed by the 13 settings pages.
type SettingsDeps struct {
	Agent                  *agent.Service
	MCPHTTPConnection      func() (url, authorization string)
	ExtMan                 *extman.Manager
	Library                *library.Service
	VFSRegistry            *vfs.Registry
	Downloads              *download.Manager
	CloudSync              *syncpkg.Service
	Config                 *config.Store
	Secrets                *config.SecretsStore
	History                *config.HistoryStore
	Keybinds               *keybind.Manager
	KeybindsDir            string
	Subtitles              *subtitle.Registry
	YTDLP                  *subtitle.YTDLPManager
	Plugins                *plugin.Manager
	PluginsDir             string
	PluginStore            *plugin.StoreClient
	PluginSlots            *pluginui.SlotRegistry
	PluginSDUI             *pluginui.SDUISurfaceStore
	PluginSurfaces         *pluginui.SurfacePool
	PluginThemes           *pluginui.ThemeManager
	OnPluginAction         func(pluginui.ActionEvent)
	OnOpenPluginPage       func(pluginID, pagePath string)
	ThumbCache             *ffmpeg.CacheManager
	SubCacheDir            string
	ArtworkCacheDir        string
	PluginTempDir          string
	LogDir                 string
	Logger                 *logger.Logger
	Extras                 platform.PlatformExtras
	Players                *player.Manager
	Actions                bui.AppActions
	Version                string
	Build                  string
	MPVVersion             string
	FFmpegVersion          string
	OnCheckForUpdates      func()
	OnPageSelected         func(string)
	OnKeybindsChanged      func(profile string)
	OnBuiltinPluginChanged func(string)
	OnPluginsChanged       func()
	OnPluginSettingChanged func(pluginID, key string, value any) error
	OnTMDBKeyChanged       func()
	OnTestTMDBKey          func(ctx context.Context, rawKey, mirrorURL string) (library.TMDBTestResult, error)
	OnOMDbKeyChanged       func()
	OnTestOMDbKey          func(ctx context.Context, rawKey, mirrorURL string) (library.OMDbTestResult, error)
	OnCloudSync            func(context.Context) error
	OnExtensionsChanged    func()
	OnOpenWelcomeSources   func()
	OnScanLibraryNow       func(context.Context) error
	OnScrapePendingNow     func(context.Context) error
	HostWindow             func() *mygo.Window
	OnOpenHost             func(pageID string)
}

// SettingsWindow manages BeePlayer's 13-page preferences view embedded inside
// the main Welcome window as a two-layer sidebar route.
type SettingsWindow struct {
	deps SettingsDeps

	mu          sync.Mutex
	uiCtx       *ui.Context
	searchInput *ui.TextInputElement
	embedded    bool
	goos        string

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

	selectedPage         *ui.Signal[string]
	selectedSec          *ui.Signal[string]
	searchQuery          *ui.Signal[string]
	highlightKey         *ui.Signal[string]
	advEnabled           *ui.Signal[bool]
	compactShowingDetail *ui.Signal[bool]
	libraryState         *LibraryPageState
	downloadsState       *DownloadsPageState
	syncState            *SyncPageState
	keybindState         *KeyBindingsState
	aiState              *AIPageState
	pluginState          *PluginPageState
	utilitiesState       *UtilitiesPageState
	networkState         *NetworkPageState
	assocState           *AssociationsPageState
	storageState         *StoragePageState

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
}

func (w *SettingsWindow) bindUIContext(c *ui.Context) {
	if c == nil {
		return
	}
	w.mu.Lock()
	w.uiCtx = c
	w.mu.Unlock()
	if w.aiState != nil && w.aiState.providersDirty.Swap(false) {
		c.Post(func() {
			w.aiState.Refresh()
		})
	}
	ui.OnCleanup(func() {
		w.mu.Lock()
		if w.uiCtx == c {
			w.uiCtx = nil
		}
		w.mu.Unlock()
	})
}

// postMainAsync schedules fn onto the UI thread when a UI context or MyGo main
// loop is active. It returns false when unmounted in headless tests so callers
// can defer work instead of writing ui.Signal from a background goroutine.
func (w *SettingsWindow) postMainAsync(fn func()) bool {
	w.mu.Lock()
	c := w.uiCtx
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
func (w *SettingsWindow) SetMediaServices(extensions *extman.Manager, lib *library.Service, sources *vfs.Registry, downloads *download.Manager, cloud *syncpkg.Service) {
	w.deps.ExtMan, w.deps.Library, w.deps.VFSRegistry, w.deps.Downloads, w.deps.CloudSync = extensions, lib, sources, downloads, cloud
	w.RefreshMediaViews()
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

// RefreshMediaViews refreshes live library counts, artwork cache size, writable
// cloud sync sources, and managed extension states whenever sources or media change.
func (w *SettingsWindow) RefreshMediaViews() {
	w.postMain(func() {
		if w.utilitiesState != nil {
			w.utilitiesState.RefreshStats()
		}
		if w.libraryState != nil {
			w.libraryState.RefreshStats()
		}
		if w.syncState != nil {
			w.syncState.RefreshSyncSources()
		}
		if w.pluginState != nil {
			w.pluginState.RefreshExtensions()
		}
	})
}

// New constructs a SettingsWindow with all 13 settings pages and full-text search index.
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
		pagesByID:            make(map[string]*Page, 13),
		pageScrolls:          make(map[string]*ui.ScrollState, 13),
		pagesRev:             ui.NewSignal[uint64](0),
		pluginPrefs:          newPluginPrefStore(deps.PluginsDir),
		embeddedHosts:        make(map[string]*pluginui.WebViewSurfaceHost),
		selectedPage:         ui.NewSignal(PageGeneral),
		selectedSec:          ui.NewSignal(""),
		searchQuery:          ui.NewSignal(""),
		highlightKey:         ui.NewSignal(""),
		advEnabled:           ui.NewSignal(deps.Config.Bool(config.KeyEnableAdvancedSettings)),
		compactShowingDetail: ui.NewSignal(false),
		bigScreenSig:         ui.NewSignal(platform.IsTVOrBigScreen()),
		bigScreenPrefSig:     ui.NewSignal(platform.IsBigScreen()),
		safeApply:            tvcontrol.NewSafeApplyController(),
		safeApplyActive:      ui.NewSignal(false),
		safeApplyLabel:       ui.NewSignal(""),
		safeApplyRemaining:   ui.NewSignal(0),
	}
	for _, id := range []string{
		PageGeneral, PageLibrary,
		PagePlayback, PageVideo, PageAudio, PageSubtitles, PageControl,
		PageStorage, PageAssociations, PageNetwork,
		PageAI, PagePlugin, PageAdvanced,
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
	w.downloadsState = newDownloadsPageState()
	w.syncState = newSyncPageState(w)
	w.keybindState = newKeyBindingsState(w)
	w.aiState = newAIPageState(w)
	w.pluginState = newPluginPageState(w)
	w.utilitiesState = newUtilitiesPageState(w)
	w.networkState = newNetworkPageState(w)
	w.assocState = newAssociationsPageState(w)
	w.storageState = newStoragePageState()

	w.rebuildPagesLocked(i18n.Locale())
	return w
}

func (w *SettingsWindow) invalidatePages() {
	w.mu.Lock()
	previous := w.pagesByID
	w.pagesDirty = true
	w.mu.Unlock()
	if w.pagesRev != nil {
		w.postMain(func() {
			if w.selectedPage.Peek() == PageReview && !w.deps.Plugins.BuiltinEnabled(plugin.StudioID) {
				w.SelectPage(PagePlugin)
			}
			// A removed plugin can free a page ID for another plugin. Keep the
			// selected owner when possible, never redirect to the new occupant.
			if old := previous[w.selectedPage.Peek()]; old != nil && old.schemaPluginID != "" {
				next := w.schemaPageID(old.schemaPluginID)
				if next == "" {
					next = PagePlugin
				}
				if next != old.ID {
					w.SelectPage(next)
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
		// Standalone ungrouped top entries
		withGroup("", w.buildPageGeneral()),
		withGroup("", w.buildPageLibrary()),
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
		withGroup(i18n.T("settings.group.systemFiles"), w.buildPageNetwork()),
		// Group 3: Extensions & Tools
		withGroup(i18n.T("settings.group.extensionsTools"), w.buildPageAI()),
		withGroup(i18n.T("settings.group.extensionsTools"), w.buildPagePlugin()),
		withGroup(i18n.T("settings.group.extensionsTools"), w.buildPageAdvanced()),
	)
	if !isMobileSettings() && w.deps.Plugins.BuiltinEnabled(plugin.StudioID) {
		pages = append(pages, withGroup(pluginSettingsGroup(loc), w.buildPageReview()))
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
	for _, p := range w.buildPluginSchemaPages(loc, byID) {
		pages = append(pages, p)
		byID[p.ID] = p
	}
	for _, p := range w.buildSlotSettingsPages(loc, byID) {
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

// Close releases active AI subscriptions and plugin webview hosts.
func (w *SettingsWindow) Close() {
	w.stopSafeApplyTicker()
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
	return w.uiCtx != nil
}

// SelectedPage returns the currently active settings page ID.
func (w *SettingsWindow) SelectedPage() string {
	return w.selectedPage.Peek()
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
	w.Close()
}

// ResetCompactRoot returns compact Settings navigation to the Level 1 category list.
func (w *SettingsWindow) ResetCompactRoot() {
	if w.compactShowingDetail != nil {
		w.compactShowingDetail.Set(false)
	}
}

// NavigateBack handles Escape / Cmd+[ while the inline Settings route is active.
func (w *SettingsWindow) NavigateBack() bool {
	if strings.TrimSpace(w.searchQuery.Peek()) != "" {
		w.searchQuery.Set("")
		return true
	}
	w.mu.Lock()
	c := w.uiCtx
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

// Pages returns all 13 settings pages in display order for the active locale.
func (w *SettingsWindow) Pages() []*Page {
	pages, _, _ := w.ensurePagesLocale()
	return append([]*Page(nil), pages...)
}

// Search performs real-time full-text search across all 13 settings pages.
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
	case PageDownloads:
		pageID = PageLibrary
		targetSec = sectionID(PageLibrary, "Offline Downloads")
	case PageSync, "cloud-sync":
		pageID = PageLibrary
		targetSec = sectionID(PageLibrary, "Cloud Sync")
	case PageKeyBindings:
		pageID = PageControl
		targetSec = sectionID(PageKeyBindings, "Configuration")
	case PageUtilities:
		pageID = PageAdvanced
	}
	_, pagesByID, _ := w.ensurePagesLocale()
	if _, ok := pagesByID[pageID]; ok {
		w.setSelectedPage(pageID)
		w.refreshPageState(pageID)
		w.selectedSec.Set(targetSec)
		w.highlightKey.Set("")
		if w.compactShowingDetail != nil {
			w.compactShowingDetail.Set(true)
		}
	}
}

func (w *SettingsWindow) refreshPageState(pageID string) {
	switch pageID {
	case PageLibrary:
		w.libraryState.EnsureTMDBKeyLoaded()
		w.libraryState.RefreshStats()
		w.syncState.RefreshSyncSources()
		w.utilitiesState.RefreshStats()
	case PageStorage, PageAdvanced:
		w.utilitiesState.RefreshStats()
	case PageAI:
		w.aiState.Refresh()
		w.aiState.EnsureCLIsSynced()
	case PagePlugin:
		w.pluginState.RefreshExtensions()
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

// Network returns the network page controller for testing and integration.
func (w *SettingsWindow) Network() *NetworkPageState { return w.networkState }

// View returns the root MyGo native UI view for Settings (standalone layout,
// preserved for unit tests and direct rendering).
func (w *SettingsWindow) View() func() {
	return w.renderRoot(false)
}

// EmbeddedView returns the MyGo native UI view for Settings embedded inside the
// main WelcomeWindow to the right of its 80 DIP outer icon rail (two-layer sidebar).
func (w *SettingsWindow) EmbeddedView() func() {
	return w.renderRoot(true)
}

func (w *SettingsWindow) renderRoot(embedded bool) func() {
	return func() {
		c := ui.Current()
		w.mu.Lock()
		w.embedded = embedded
		w.mu.Unlock()
		w.bindUIContext(c)
		if embedded {
			ui.OnCleanup(func() {
				w.OnLeaveSettings()
			})
		}
		titleBar := c.TitleBar()
		winSize := c.Size()
		safeArea := c.SafeArea()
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
			return &cp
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

		// Wrap the Settings view in ui.Themed so every native MyGo control,
		// popup, select, table, switch, slider, number input, and dialog shares the exact Kubai palette.
		ui.Themed(uiTheme).
			Label("Settings Root").
			Style(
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
					if w.isBigScreen() {
						sz := winSize.Get()
						m := SettingsTVMetrics(true, sz.Width, sz.Height)
						attrs = append(attrs, s.Padding(m.OverscanPadY, m.OverscanPadX))
					}
					return s.Of(attrs...)
				}),
			).Children(func() {
			ui.Dynamic(func() {
				if isCompact.Get() {
					w.renderCompactView(titleBar, winSize, safeArea, embedded, studioColors, colors, curLocale, slotsRev, pageScrolls, isCompact.Get)
					return
				}

				// Left Sidebar Rail (236 DIP — Layer 2 secondary sidebar when embedded inside WelcomeWindow)
				customCtrl := w.useCustomWindowControls()
				sidebarOpts := studio.SidebarOptions{
					ScrollLabel:          "Settings Categories",
					CustomWindowControls: customCtrl,
					Search: func() {
						w.renderSidebarSearchField(studioColors, embedded)
					},
				}
				if embedded {
					sidebarOpts.Label = "Settings Secondary Sidebar"
					sidebarOpts.Embedded = true
				}
				studio.SidebarContainer(titleBar, studioColors, sidebarOpts, func() {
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
						studio.SidebarNavList(entries, studioColors)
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
						// left-rail BeePlayer logo), Bottom=16, flush-left bold editorial title.
						ui.Row().
							DragWindow().
							Label("Settings Header").
							Style(
								s.Width(s.Fill),
								s.NoShrink(true),
								s.Align(s.Center),
								s.Gap(10),
								s.Dynamic(func() s.Attr {
									b := ui.TitleBar{}
									if titleBar != nil {
										b = titleBar.Get()
									}
									topPad, rightPad := studio.HeaderChromeInsets(b, customCtrl, settingsContentPadX, settingsContentPadX)
									return s.Of(
										s.Height(topPad+40+16),
										s.Padding(topPad, rightPad, 16, settingsContentPadX),
									)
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
										return s.Of(s.FontSize(m.PageTitleFontSize), s.TextColor(colors().textPrimary))
									}),
								)
							w.renderExitBigScreenButton(colors)
							w.renderWindowControls(studioColors)
						})
					} else {
						// Compact, calm draggable top titlebar header aligned with macOS traffic lights
						trailing := func() {
							ui.Row().Style(s.Align(s.Center), s.Gap(8), s.NoShrink(true)).Children(func() {
								w.renderExitBigScreenButton(colors)
								if customCtrl {
									w.renderWindowControls(studioColors)
								}
							})
						}
						studio.HeaderBar(titleBar, studioColors, studio.HeaderBarOptions{
							Label:      "Settings Header",
							TitleLabel: "Settings Page Title",
							Title:      pageTitleFn,
							Trailing:   trailing,
						})
					}

					// Inline 10-second auto-rollback confirmation banner for high-risk TV settings
					ui.Show(func() bool { return w.safeApplyActive != nil && w.safeApplyActive.Get() }, func() {
						ui.Box().Style(s.Width(s.Fill), s.NoShrink(true), s.Padding(0, settingsContentPadX, 12, settingsContentPadX)).Children(func() {
							w.renderSafeApplyBanner(colors)
						})
					})

					// Scrollable page content or instant search results
					ui.Dynamic(func() {
						_ = slotsRev.Get()
						_ = w.pagesRev.Get()
						_, pagesByID, searchIndex := w.pagesForLocale(curLocale())
						q := strings.TrimSpace(w.searchQuery.Get())
						if q != "" {
							w.renderSearchResults(searchIndex, q, colors, false, embedded, nil)
							return
						}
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
						topPad := float32(6)
						secGap := float32(20)
						if embedded {
							topPad = 2
							secGap = 24
						}
						ui.ScrollView().TrackScroll(scroll).Style(
							s.Grow(1),
							s.MinHeight(0),
							s.Width(s.Fill),
							s.Padding(topPad, settingsContentPadX, 32, settingsContentPadX),
							s.Gap(secGap),
						).Children(func() {
							w.renderPageContent(cur, colors, nil, embedded)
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
func (w *SettingsWindow) renderSidebarSearchField(colors func() studio.Colors, _ bool) {
	inp := studio.SidebarSearchField(w.searchQuery, colors, studio.SearchFieldOptions{
		Label:       i18n.T("settings.searchLabel"),
		Placeholder: i18n.T("settings.searchPlaceholder"),
		IconLabel:   "Settings Search Icon",
		ClearLabel:  i18n.T("settings.clearSearch"),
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

func (w *SettingsWindow) sidebarCategoryRow(page *Page, soft bool) studio.NavRowOptions {
	return studio.NavRowOptions{
		ID:       page.ID,
		Label:    page.Title,
		Title:    page.Title,
		Soft:     soft,
		Selected: func() bool { return w.selectedPage.Get() == page.ID },
		OnClick: func() {
			w.setSelectedPage(page.ID)
			w.refreshPageState(page.ID)
			w.selectedSec.Set("")
			w.highlightKey.Set("")
			w.searchQuery.Set("")
		},
		RenderIcon: func(hovered func() bool) ui.Element {
			return kubaiPageIconView(page.Icon, settingsSidebarIconBoxSize, hovered)
		},
	}
}

func (w *SettingsWindow) renderPageContent(cur *Page, colors func() kubaiColors, compact func() bool, embedded bool) {
	for _, sec := range cur.Sections {
		w.renderSectionWithMode(sec, colors, compact, embedded)
	}
}

// renderCompactView renders the Cupertino + Kubai two-level mobile navigation stack
// when viewport width is narrower than the active compact breakpoint.
func (w *SettingsWindow) renderCompactView(
	titleBar ui.Reader[ui.TitleBar],
	winSize ui.Reader[ui.Size],
	safeArea ui.Reader[ui.Insets],
	embedded bool,
	studioColors func() studio.Colors,
	colors func() kubaiColors,
	curLocale func() string,
	slotsRev *ui.Signal[uint64],
	pageScrolls map[string]*ui.ScrollState,
	compact func() bool,
) {
	hasOuterLeftRail := func() bool {
		if !embedded || winSize == nil {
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
		// MyGo's root already pads by Context.SafeArea().Bottom on mobile.
		return 0
	}

	ui.Column().
		Label("Settings Compact Shell").
		Style(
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
		ui.Dynamic(func() {
			if w.compactShowingDetail.Get() {
				w.renderCompactDetailView(readTopInset, readBottomInset, readPadX, safeArea, embedded, studioColors, colors, curLocale, slotsRev, pageScrolls, func() bool { return true })
				return
			}
			w.renderCompactRootView(readTopInset, readBottomInset, readPadX, safeArea, embedded, studioColors, colors, curLocale, slotsRev)
		})
	})
}

func (w *SettingsWindow) renderCompactRootView(
	readTopInset func() float32,
	readBottomInset func() float32,
	readPadX func() float32,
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

	// Compact root title header (Cupertino Large Title rhythm)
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
				rightPad := px
				if w.useCustomWindowControls() {
					rightPad = 12
				}
				return s.Padding(12, rightPad, 10, px)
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
				s.Dynamic(func() s.Attr { return s.TextColor(colors().textPrimary) }),
			)
		w.renderWindowControls(studioColors)
	})

	// Full-width search bar at top of Level 1
	ui.Box().Style(
		s.Width(s.Fill),
		s.NoShrink(true),
		s.Dynamic(func() s.Attr {
			px := readPadX()
			return s.Padding(0, px, 16, px)
		}),
	).Children(func() {
		w.renderSidebarSearchField(studioColors, embedded)
	})

	// Either inline search results or grouped category list
	ui.Dynamic(func() {
		_ = slotsRev.Get()
		_ = w.pagesRev.Get()
		pages, _, searchIndex := w.pagesForLocale(curLocale())
		if q := strings.TrimSpace(w.searchQuery.Get()); q != "" {
			w.renderSearchResults(searchIndex, q, colors, true, embedded, readBottomInset)
			return
		}

		// Group consecutive pages by Page.Group so ungrouped entries form a top card
		// and each named group gets a studio.SidebarGroupHeader + grouped card.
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
				s.Gap(12),
				s.Dynamic(func() s.Attr {
					px := readPadX()
					return s.Padding(2, px, 28+readBottomInset(), px)
				}),
			).Children(func() {
				for gi, grp := range groups {
					group := grp
					if group.name != "" {
						studio.SidebarGroupHeader(group.name, gi == 0, studioColors, nil)
					}
					renderCard := studio.StudioCard
					if embedded {
						renderCard = studio.SoftCard
					}
					renderCard(
						fmt.Sprintf("Compact Category Group %d", gi),
						studioColors,
						s.Attr{},
						func() {
							for pi, p := range group.pages {
								page := p
								if pi > 0 {
									ui.Box().Style(
										s.Width(s.Fill),
										s.Padding(0, settingsCardPadX, 0, settingsCardIconInset),
									).Children(func() {
										ui.Divider().Role(ui.RoleNone).Style(s.Dynamic(func() s.Attr {
											sc := colors()
											if embedded {
												if sc.dark {
													return s.Background(s.RGBA(255, 255, 255, 0.06))
												}
												return s.Background(s.RGBA(0, 0, 0, 0.055))
											}
											return s.Background(sc.hairline)
										}))
									})
								}
								w.renderCompactCategoryRow(page, colors)
							}
						},
					)
				}
				w.renderExitBigScreenButton(colors)
			})
		})
	})
}

func (w *SettingsWindow) renderCompactCategoryRow(page *Page, colors func() kubaiColors) {
	var rowHovered bool
	var iconEl ui.Element

	btn := ui.ButtonBase().
		Label(page.Title).
		OnClick(func() {
			w.setSelectedPage(page.ID)
			w.refreshPageState(page.ID)
			w.selectedSec.Set("")
			w.highlightKey.Set("")
			w.searchQuery.Set("")
			w.compactShowingDetail.Set(true)
		}).
		Style(
			s.Width(s.Fill),
			s.MinHeight(50),
			s.Padding(12, 16),
			s.Align(s.Center),
			s.Justify(s.Start),
			s.Gap(14),
			s.Cursor(s.CursorPointer),
			ui.Animate(settingsRowTransition),
			s.Dynamic(func() s.Attr {
				sc := colors()
				return s.Of(
					s.Background(s.Transparent),
					s.TextColor(sc.textPrimary),
					s.Hover(s.Background(sc.hoverBg)),
					s.Pressed(s.Background(sc.pressedBg)),
				)
			}),
		)

	btn.OnHover(func(in bool) {
		rowHovered = in
		if iconEl.Valid() {
			iconEl.Repaint()
		}
	})

	btn.Children(func() {
		iconEl = kubaiPageIconView(page.Icon, 22, func() bool { return rowHovered })
		if iconEl.Valid() {
			iconEl.Role(ui.RoleNone).Label("Compact Category Icon " + page.ID)
		}
		ui.Text(page.Title).
			Role(ui.RoleNone).
			Label("Compact Category Label "+page.ID).
			Style(
				s.Grow(1),
				s.MinWidth(0),
				s.FontSize(14),
				s.FontWeight(s.Medium),
				s.SingleLine(true),
				s.Ellipsis("…"),
				s.Dynamic(func() s.Attr { return s.TextColor(colors().textPrimary) }),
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
			kubaiLineIconView("chevron-right", 14, 1.75, kubaiSubtleIconColor)
		})
	})
}

func (w *SettingsWindow) renderCompactDetailView(
	readTopInset func() float32,
	readBottomInset func() float32,
	readPadX func() float32,
	safeArea ui.Reader[ui.Insets],
	embedded bool,
	studioColors func() studio.Colors,
	colors func() kubaiColors,
	curLocale func() string,
	slotsRev *ui.Signal[uint64],
	pageScrolls map[string]*ui.ScrollState,
	compact func() bool,
) {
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
			s.Padding(0, 12, 0, 8),
			s.BorderWidth(0, 0, 1, 0),
			s.Dynamic(func() s.Attr {
				sc := colors()
				return s.Of(
					s.Background(sc.canvas),
					s.BorderColor(sc.hairline),
				)
			}),
		).Children(func() {
		backLabel := i18n.T("common.back")
		ui.Box().Style(s.Width(76), s.NoShrink(true), s.Align(s.Start), s.Justify(s.Center)).Children(func() {
			ui.ButtonBase().
				Label(backLabel).
				OnClick(func() {
					w.compactShowingDetail.Set(false)
				}).
				Style(
					s.Height(36),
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
				s.Dynamic(func() s.Attr { return s.TextColor(colors().textPrimary) }),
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
			return s.Padding(10, px, 4, px)
		})).Children(func() {
			w.renderSafeApplyBanner(colors)
		})
	})

	// Scrollable detail page content with compact 16 DIP horizontal padding + SafeArea bottom inset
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
			s.Gap(20),
			s.Dynamic(func() s.Attr {
				px := readPadX()
				return s.Padding(14, px, 28+readBottomInset(), px)
			}),
		).Children(func() {
			w.renderPageContent(cur, colors, compact, embedded)
		})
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
		current = append(current, it)
	}
	if len(current) > 0 {
		groups = append(groups, current)
	}

	sectionGap := float32(10)
	if embedded {
		sectionGap = 12
	}
	ui.Column().Ref(&secElem).Style(s.Width(s.Fill), s.Gap(sectionGap)).Children(func() {
		if sec.Title != "" {
			if embedded {
				ui.Text(sec.Title).Style(
					s.FontWeight(s.Semibold),
					s.LetterSpacing(-0.1),
					s.Dynamic(func() s.Attr {
						fs := float32(14)
						if w.isBigScreen() {
							fs = SettingsTVMetrics(true, 0, 0).SectionHeaderFontSize
						}
						return s.Of(s.FontSize(fs), s.TextColor(colors().textPrimary))
					}),
				)
			} else {
				ui.Box().Style(
					s.Width(s.Fill),
					s.Padding(0, 0, 0, settingsCardInnerRailX),
				).Children(func() {
					ui.Text(sec.Title).Style(
						s.FontWeight(s.Semibold),
						s.LetterSpacing(0.3),
						s.Dynamic(func() s.Attr {
							fs := float32(12)
							if w.isBigScreen() {
								fs = SettingsTVMetrics(true, 0, 0).SectionHeaderFontSize
							}
							return s.Of(s.FontSize(fs), s.TextColor(colors().textSecondary))
						}),
					)
				})
			}
		}

		ui.Column().Style(s.Width(s.Fill), s.Gap(12)).Children(func() {
			rc := &renderCtx{
				colors:        colors,
				highlightKey:  w.highlightKey,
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
				renderCard(
					fmt.Sprintf("Settings Card %s %d", secID, gi),
					func() studio.Colors { return toStudioColors(colors()) },
					s.Attr{},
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

func (w *SettingsWindow) renderSearchResults(searchIndex *SearchIndex, query string, colors func() kubaiColors, compact bool, embedded bool, readBottomInset func() float32) {
	results := searchIndex.Search(query)
	padX := settingsContentPadX
	if compact {
		padX = settingsCompactContentPadX
	}
	ui.ScrollView().Style(
		s.Grow(1),
		s.MinHeight(0),
		s.Width(s.Fill),
		s.Gap(12),
		s.Dynamic(func() s.Attr {
			bottom := float32(32)
			if compact {
				bottom = 24
				if readBottomInset != nil {
					bottom += readBottomInset()
				}
			}
			return s.Padding(6, padX, bottom, padX)
		}),
	).Children(func() {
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

		countPadLeft := settingsCardInnerRailX
		if embedded {
			countPadLeft = 0
		}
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
		if embedded {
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
					ui.Box().Style(s.Width(s.Fill), s.Padding(0, settingsCardPadX, 0, settingsCardIconInset)).Children(func() {
						ui.Divider().Style(s.Dynamic(func() s.Attr {
							return s.Background(colors().hairline)
						}))
					})
				}
				e := entry
				ui.ButtonBase().Label(e.Title+" — "+e.PageTitle).OnClick(func() {
					w.setSelectedPage(e.PageID)
					w.refreshPageState(e.PageID)
					if e.SectionID != "" {
						w.selectedSec.Set(e.SectionID)
					} else {
						w.selectedSec.Set(sectionID(e.PageID, e.Section))
					}
					if e.PrefKey != "" {
						w.highlightKey.Set(string(e.PrefKey))
					} else {
						w.highlightKey.Set(e.Title)
					}
					w.searchQuery.Set("")
					if compact && w.compactShowingDetail != nil {
						w.compactShowingDetail.Set(true)
					}
				}).Style(
					s.Width(s.Fill),
					s.Padding(12, settingsCardPadX),
					s.Cursor(s.CursorPointer),
					ui.Animate(settingsRowTransition),
					s.Dynamic(func() s.Attr {
						return s.Hover(s.Background(colors().hoverBg))
					}),
				).Children(func() {
					crumb := e.PageTitle
					if e.Section != "" {
						crumb += " › " + e.Section
					}
					ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(settingsCardIconGap)).Children(func() {
						ui.Box().Style(
							s.Width(settingsCardIconBoxSize),
							s.Height(settingsCardIconBoxSize),
							s.Align(s.Start),
							s.Justify(s.Center),
							s.NoShrink(true),
						).Children(func() {
							kubaiPageIconView(e.PageIcon, 18, nil)
						})
						ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
							ui.Text(e.Title).Style(s.FontSize(13), s.FontWeight(s.Medium), s.Dynamic(func() s.Attr {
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
						if !compact {
							ui.Badge(crumb).Style(kubaiBadgeStyle(colors, ""), s.NoShrink(true))
						}
					})
				})
			}
		})
	})
}

func sectionID(pageID, title string) string {
	return pageID + ":" + strings.ToLower(strings.ReplaceAll(strings.TrimSpace(title), " ", "-"))
}
