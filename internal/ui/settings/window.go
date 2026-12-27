package settings

import (
	"context"
	"fmt"
	"maps"
	"github.com/nexmoe/BeePlayer/internal/agent"
	"github.com/nexmoe/BeePlayer/internal/download"
	"github.com/nexmoe/BeePlayer/internal/extman"
	"github.com/nexmoe/BeePlayer/internal/library"
	syncpkg "github.com/nexmoe/BeePlayer/internal/sync"
	"github.com/nexmoe/BeePlayer/internal/vfs"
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
	bui "github.com/nexmoe/BeePlayer/internal/ui"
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

	settingsContentPadX     float32 = studio.ContentPadX
	settingsCardBorderWidth float32 = studio.CardBorderWidth
	settingsCardPadX        float32 = studio.CardPadX
	settingsCardInnerRailX  float32 = studio.CardInnerRailX
	settingsCardIconBoxSize float32 = studio.CardIconBoxSize
	settingsCardIconGap     float32 = studio.CardIconGap
	settingsCardIconInset   float32 = studio.CardIconInset
)

// sidebarOuterPadLeft returns the sidebar outer left/right padding aligned directly
// with the macOS red traffic light's leftmost edge (TitleBar.ControlsLeft).
func sidebarOuterPadLeft(tb ui.TitleBar) float32 {
	return studio.SidebarOuterPadLeft(tb)
}

// SettingsDeps bundles all application services consumed by the 15 settings pages.
type SettingsDeps struct {
	Agent                *agent.Service
	ExtMan               *extman.Manager
	Library              *library.Service
	VFSRegistry          *vfs.Registry
	Downloads            *download.Manager
	CloudSync            *syncpkg.Service
	Config               *config.Store
	Secrets              *config.SecretsStore
	History              *config.HistoryStore
	Keybinds             *keybind.Manager
	KeybindsDir          string
	Subtitles            *subtitle.Registry
	YTDLP                *subtitle.YTDLPManager
	Plugins              *plugin.Manager
	PluginsDir           string
	PluginStore          *plugin.StoreClient
	PluginSlots          *pluginui.SlotRegistry
	PluginSDUI           *pluginui.SDUISurfaceStore
	PluginSurfaces       *pluginui.SurfacePool
	PluginThemes         *pluginui.ThemeManager
	OnPluginAction       func(pluginui.ActionEvent)
	OnOpenPluginPage     func(pluginID, pagePath string)
	ThumbCache           *ffmpeg.CacheManager
	SubCacheDir          string
	ArtworkCacheDir      string
	LogDir               string
	Logger               *logger.Logger
	Extras               platform.PlatformExtras
	Players              *player.Manager
	Actions              bui.AppActions
	Version              string
	Build                string
	MPVVersion           string
	FFmpegVersion        string
	OnCheckForUpdates    func()
	OnPageSelected       func(string)
	OnKeybindsChanged    func(profile string)
	OnPluginsChanged     func()
	OnTMDBKeyChanged     func()
	OnTestTMDBKey        func(ctx context.Context, rawKey, mirrorURL string) (library.TMDBTestResult, error)
	OnCloudSync          func(context.Context) error
	OnExtensionsChanged  func()
	OnOpenWelcomeSources func()
	OnScanLibraryNow     func(context.Context) error
	OnScrapePendingNow   func(context.Context) error
}

// SettingsWindow manages BeePlayer's 15-page preferences window.
type SettingsWindow struct {
	deps SettingsDeps

	mu    sync.Mutex
	win   *mygo.Window
	uiCtx *ui.Context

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

	selectedPage   *ui.Signal[string]
	selectedSec    *ui.Signal[string]
	searchQuery    *ui.Signal[string]
	highlightKey   *ui.Signal[string]
	advEnabled     *ui.Signal[bool]
	libraryState   *LibraryPageState
	downloadsState *DownloadsPageState
	syncState      *SyncPageState
	keybindState   *KeyBindingsState
	aiState        *AIPageState
	pluginState    *PluginPageState
	utilitiesState *UtilitiesPageState
	networkState   *NetworkPageState
	assocState     *AssociationsPageState
	storageState   *StoragePageState
	aboutState     *AboutPageState

	sduiRev  *ui.Signal[uint64]
	slotsRev *ui.Signal[uint64]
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

// New constructs a SettingsWindow with all 15 settings pages and full-text search index.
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
		deps:          deps,
		pagesByID:     make(map[string]*Page, 16),
		pageScrolls:   make(map[string]*ui.ScrollState, 16),
		pagesRev:      ui.NewSignal[uint64](0),
		pluginPrefs:   newPluginPrefStore(deps.PluginsDir),
		embeddedHosts: make(map[string]*pluginui.WebViewSurfaceHost),
		selectedPage:  ui.NewSignal(PageGeneral),
		selectedSec:   ui.NewSignal(""),
		searchQuery:   ui.NewSignal(""),
		highlightKey:  ui.NewSignal(""),
		advEnabled:    ui.NewSignal(deps.Config.Bool(config.KeyEnableAdvancedSettings)),
	}
	for _, id := range []string{
		PageGeneral,
		PageLibrary, PageDownloads, PageSync,
		PagePlayback, PageVideo, PageAudio, PageSubtitles, PageControl,
		PageStorage, PageAssociations, PageNetwork,
		PageAI, PagePlugin, PageAdvanced, PageAbout,
	} {
		w.pageScrolls[id] = ui.NewScrollState()
	}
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
	w.aboutState = newAboutPageState(w)

	w.rebuildPagesLocked(i18n.Locale())
	return w
}

func (w *SettingsWindow) invalidatePages() {
	w.mu.Lock()
	w.pagesDirty = true
	w.mu.Unlock()
	if w.pagesRev != nil {
		w.postMain(func() {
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
		// Group 1: Media & Sync
		withGroup(i18n.T("settings.group.mediaSync"), w.buildPageLibrary()),
		withGroup(i18n.T("settings.group.mediaSync"), w.buildPageDownloads()),
		withGroup(i18n.T("settings.group.mediaSync"), w.buildPageSync()),
		// Group 2: Playback
		withGroup(i18n.T("settings.group.playback"), w.buildPagePlayback()),
		withGroup(i18n.T("settings.group.playback"), w.buildPageVideo()),
		withGroup(i18n.T("settings.group.playback"), w.buildPageAudio()),
		withGroup(i18n.T("settings.group.playback"), w.buildPageSubtitles()),
		withGroup(i18n.T("settings.group.playback"), w.buildPageControl()),
		// Group 3: System & Files
		withGroup(i18n.T("settings.group.systemFiles"), w.buildPageStorage()),
		withGroup(i18n.T("settings.group.systemFiles"), associations),
		withGroup(i18n.T("settings.group.systemFiles"), w.buildPageNetwork()),
		// Group 4: Extensions & Tools
		withGroup(i18n.T("settings.group.extensionsTools"), w.buildPageAI()),
		withGroup(i18n.T("settings.group.extensionsTools"), w.buildPagePlugin()),
		withGroup(i18n.T("settings.group.extensionsTools"), w.buildPageAdvanced()),
		withGroup(i18n.T("settings.group.extensionsTools"), w.buildPageAbout()),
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

// UpdateTitle refreshes the native window title to match the active locale.
func (w *SettingsWindow) UpdateTitle() {
	w.mu.Lock()
	win := w.win
	w.mu.Unlock()
	if win != nil && !win.IsDestroyed() {
		win.SetTitle(i18n.T("settings.windowTitle"))
	}
}

// Open opens or focuses the Settings window, optionally navigating to pageID.
func (w *SettingsWindow) Open(pageID string) {
	if pageID != "" {
		w.SelectPage(pageID)
	}
	w.mu.Lock()
	existing := w.win
	w.mu.Unlock()
	if existing != nil {
		existing.Show()
		existing.Focus()
		return
	}
	win := mygo.NewWindow(mygo.WindowOptions{
		Title:         i18n.T("settings.windowTitle"),
		Width:         940,
		Height:        680,
		MinWidth:      760,
		MinHeight:     520,
		StateKey:      "beeplayer-settings",
		TitleBarStyle: mygo.TitleBarHiddenInset,
		Content:       ui.View(w.View()),
	})
	win.OnClose(func(*mygo.CloseEvent) {
		w.mu.Lock()
		if w.win == win {
			w.win = nil
		}
		w.mu.Unlock()
		if w.aiState != nil {
			w.aiState.Close()
		}
		w.cleanupPluginHosts()
	})
	w.mu.Lock()
	w.win = win
	w.mu.Unlock()
}

// Close closes the settings window if it is currently open.
func (w *SettingsWindow) Close() {
	w.mu.Lock()
	win := w.win
	w.win = nil
	w.mu.Unlock()
	if w.aiState != nil {
		w.aiState.Close()
	}
	w.cleanupPluginHosts()
	if win != nil {
		win.Close()
	}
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

// Window returns the underlying *mygo.Window, or nil when closed.
func (w *SettingsWindow) Window() *mygo.Window {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.win
}

// Pages returns all 15 settings pages in display order for the active locale.
func (w *SettingsWindow) Pages() []*Page {
	pages, _, _ := w.ensurePagesLocale()
	return append([]*Page(nil), pages...)
}

// Search performs real-time full-text search across all 15 settings pages.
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
	case "cloud-sync":
		pageID = PageSync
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
	}
}

func (w *SettingsWindow) refreshPageState(pageID string) {
	switch pageID {
	case PageLibrary:
		w.libraryState.EnsureTMDBKeyLoaded()
		w.libraryState.RefreshStats()
		w.utilitiesState.RefreshStats()
	case PageSync:
		w.syncState.RefreshSyncSources()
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

// About returns the about page controller for testing and integration.
func (w *SettingsWindow) About() *AboutPageState { return w.aboutState }

// View returns the root MyGo native UI view for the Settings window.
func (w *SettingsWindow) View() func() {
	return func() {
		c := ui.Current()
		w.bindUIContext(c)
		titleBar := c.TitleBar()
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

		// Wrap the entire Settings window in ui.Themed so every native MyGo control,
		// popup, select, table, switch, slider, number input, and dialog shares the exact Kubai palette.
		ui.Themed(uiTheme).Style(
			s.Width(s.Fill),
			s.Height(s.Fill),
			s.MinHeight(0),
			s.Direction(s.Horizontal),
			s.Align(s.Stretch),
			s.Dynamic(func() s.Attr {
				sc := colors()
				return s.Of(
					s.Background(sc.canvas),
					s.TextColor(sc.textPrimary),
				)
			}),
		).Children(func() {
			// Left Sidebar Rail (236 DIP — shared Kubai Studio rail)
			studio.SidebarContainer(titleBar, studioColors, studio.SidebarOptions{
				ScrollLabel: "Settings Categories",
				Search: func() {
					w.renderSidebarSearchField(studioColors)
				},
			}, func() {
				ui.Dynamic(func() {
					_ = slotsRev.Get()
					_ = w.pagesRev.Get()
					pages, _, _ := w.pagesForLocale(curLocale())
					lastGroup := ""
					for i, p := range pages {
						page := p
						if page.Group != "" && page.Group != lastGroup {
							studio.SidebarGroupHeader(page.Group, i == 0, studioColors, nil)
							lastGroup = page.Group
						}
						w.renderSidebarCategoryRow(page, studioColors)
					}
				})
			})

			// Right Content Canvas: Calm Page Header + Grouped Studio Cards / Search Results
			ui.Column().Style(
				s.Grow(1),
				s.MinWidth(0),
				s.MinHeight(0),
				s.Height(s.Fill),
				s.Dynamic(func() s.Attr {
					return s.Background(colors().canvas)
				}),
			).Children(func() {
				// Compact, calm draggable top titlebar header aligned with macOS traffic lights
				studio.HeaderBar(titleBar, studioColors, studio.HeaderBarOptions{
					Label:      "Settings Header",
					TitleLabel: "Settings Page Title",
					Title: func() string {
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
					},
				})

				// Scrollable page content or instant search results
				ui.Dynamic(func() {
					_ = slotsRev.Get()
					_ = w.pagesRev.Get()
					_, pagesByID, searchIndex := w.pagesForLocale(curLocale())
					q := strings.TrimSpace(w.searchQuery.Get())
					if q != "" {
						w.renderSearchResults(searchIndex, q, colors)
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
					ui.ScrollView().TrackScroll(scroll).Style(
						s.Grow(1),
						s.MinHeight(0),
						s.Width(s.Fill),
						s.Padding(6, settingsContentPadX, 32, settingsContentPadX),
						s.Gap(20),
					).Children(func() {
						if pageID == PagePlugin {
							w.renderPagePluginTabs(colors)
							ui.Dynamic(func() {
								switch w.pluginState.activeTab.Get() {
								case 1:
									w.renderUISlotsOverridesView(&renderCtx{
										colors:       colors,
										highlightKey: w.highlightKey,
									})
								case 2:
									extID := sectionID(PagePlugin, "Extensions")
									for _, sec := range cur.Sections {
										if sec.ID == extID {
											w.renderSection(sec, colors)
											break
										}
									}
								default:
									for _, sec := range cur.Sections {
										w.renderSection(sec, colors)
									}
								}
							})
							return
						}
						for _, sec := range cur.Sections {
							w.renderSection(sec, colors)
						}
					})
				})
			})

			w.renderPluginModals(colors)
		})
	}
}

// renderSidebarSearchField delegates to studio.SidebarSearchField to preserve exact
// traffic-light and icon-rail alignment across Settings and Welcome.
func (w *SettingsWindow) renderSidebarSearchField(colors func() studio.Colors) {
	studio.SidebarSearchField(w.searchQuery, colors, studio.SearchFieldOptions{
		Label:       i18n.T("settings.searchLabel"),
		Placeholder: i18n.T("settings.searchPlaceholder"),
		IconLabel:   "Settings Search Icon",
		ClearLabel:  i18n.T("settings.clearSearch"),
	})
}

// renderSidebarCategoryRow delegates to studio.SidebarNavRow with Kubai layered page icons.
func (w *SettingsWindow) renderSidebarCategoryRow(page *Page, colors func() studio.Colors) {
	studio.SidebarNavRow(studio.NavRowOptions{
		ID:       page.ID,
		Label:    page.Title,
		Title:    page.Title,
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
	}, colors)
}

func (w *SettingsWindow) renderSection(sec *Section, colors func() kubaiColors) {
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

	ui.Column().Ref(&secElem).Style(s.Width(s.Fill), s.Gap(10)).Children(func() {
		if sec.Title != "" {
			ui.Box().Style(
				s.Width(s.Fill),
				s.Padding(0, 0, 0, settingsCardInnerRailX),
			).Children(func() {
				ui.Text(sec.Title).Style(
					s.FontSize(12),
					s.FontWeight(s.Semibold),
					s.LetterSpacing(0.3),
					s.Dynamic(func() s.Attr {
						return s.TextColor(colors().textSecondary)
					}),
				)
			})
		}

		ui.Column().Style(s.Width(s.Fill), s.Gap(12)).Children(func() {
			rc := &renderCtx{
				colors:       colors,
				highlightKey: w.highlightKey,
				disabled:     sec.Disabled,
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
				if hasIcons {
					inset = settingsCardIconInset
				}
				studio.StudioCard(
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

func (w *SettingsWindow) renderSearchResults(searchIndex *SearchIndex, query string, colors func() kubaiColors) {
	results := searchIndex.Search(query)
	ui.ScrollView().Style(
		s.Grow(1),
		s.MinHeight(0),
		s.Width(s.Fill),
		s.Padding(6, settingsContentPadX, 32, settingsContentPadX),
		s.Gap(12),
	).Children(func() {
		if len(results) == 0 {
			ui.Column().
				Role(ui.RoleNone).
				Label("Settings Search Empty Card").
				Style(
					s.Width(s.Fill),
					s.Padding(40, 20),
					s.Radius(12),
					s.BorderWidth(1),
					s.Align(s.Center),
					s.Gap(8),
					s.Dynamic(func() s.Attr {
						sc := colors()
						return s.Of(s.Background(sc.cardBg), s.BorderColor(sc.cardBorder))
					}),
				).Children(func() {
				kubaiPageIconView("search", 28, nil)
				ui.Text(i18n.T("settings.noMatchingTitle")).Style(s.FontSize(14), s.FontWeight(s.Semibold), s.Dynamic(func() s.Attr {
					return s.TextColor(colors().textPrimary)
				}))
				ui.Text(i18n.T("settings.noMatchingHint")).Style(
					s.FontSize(12),
					s.Dynamic(func() s.Attr { return s.TextColor(colors().textSecondary) }),
				)
			})
			return
		}

		ui.Row().Style(
			s.Align(s.Center),
			s.Gap(8),
			s.Padding(0, 0, 0, settingsCardInnerRailX),
		).Children(func() {
			ui.Text(i18n.Tf("settings.matchingCount", map[string]any{"count": len(results)})).
				Label("Settings Search Results Count").
				Style(
					s.FontSize(12),
					s.FontWeight(s.Medium),
					s.FontFeatures("tnum"),
					s.Dynamic(func() s.Attr { return s.TextColor(colors().textSecondary) }),
				)
		})

		ui.Column().
			Role(ui.RoleNone).
			Label("Settings Search Results Card").
			Style(
				s.Width(s.Fill),
				s.Radius(12),
				s.BorderWidth(1),
				s.Overflow(s.Clip),
				s.Dynamic(func() s.Attr {
					sc := colors()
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
					if e.PageID == PagePlugin && w.pluginState != nil {
						w.pluginState.activeTab.Set(0)
					}
					w.setSelectedPage(e.PageID)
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
				}).Style(
					s.Width(s.Fill),
					s.Padding(12, settingsCardPadX),
					s.Cursor(s.CursorPointer),
					ui.Animate(settingsRowTransition),
					s.Dynamic(func() s.Attr {
						return s.Hover(s.Background(colors().hoverBg))
					}),
				).Children(func() {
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
						})
						crumb := e.PageTitle
						if e.Section != "" {
							crumb += " › " + e.Section
						}
						ui.Badge(crumb).Style(kubaiBadgeStyle(colors, ""), s.NoShrink(true))
					})
				})
			}
		})
	})
}

func sectionID(pageID, title string) string {
	return pageID + ":" + strings.ToLower(strings.ReplaceAll(strings.TrimSpace(title), " ", "-"))
}
