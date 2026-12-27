package welcome

import (
	"context"
	"fmt"
	"math"
	"net/url"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/ffmpeg"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/pluginui"
	"github.com/nexmoe/BeePlayer/internal/review"
	"github.com/nexmoe/BeePlayer/internal/ui/components"
	"github.com/nexmoe/BeePlayer/internal/ui/studio"
)

const (
	DefaultWindowWidth  = 1080
	DefaultWindowHeight = 720
	MinWindowWidth      = 760
	MinWindowHeight     = 520

	recentPosterWidth      = 360
	recentPosterMaxMemory  = 160
	recentPosterConcurrent = 3
)

type posterCacheEntry struct {
	bmp    *ui.Bitmap
	failed bool
}

type scanWatchEntry struct {
	startedAt   time.Time
	prevScanAt  time.Time
	sawScanning bool
}

type scanDoneNotice struct {
	itemCount int
	doneAt    time.Time
	seq       uint64
}

// uiPoster safely dispatches callbacks onto the mounted MyGo view's UI thread,
// or runs them inline when running outside a mounted view (e.g. headless unit tests).
type uiPoster struct {
	mu sync.RWMutex
	fn func(func())
}

func (p *uiPoster) bind() {
	ctx := ui.Current()
	if ctx == nil {
		return
	}
	p.mu.Lock()
	p.fn = ctx.Post
	p.mu.Unlock()
	ui.OnCleanup(func() {
		p.mu.Lock()
		p.fn = nil
		p.mu.Unlock()
	})
}

func (p *uiPoster) post(fn func()) {
	p.mu.RLock()
	post := p.fn
	p.mu.RUnlock()
	if post != nil {
		post(fn)
		return
	}
	fn()
}

// WelcomeWindow implements BeePlayer's Kubai Studio Welcome & Media Library window.
type WelcomeWindow struct {
	deps WelcomeDeps

	mu  sync.Mutex
	win *mygo.Window

	pluginMu         sync.RWMutex
	pluginViewActive bool
	pluginSubUnsubs  []func()

	thumbMu    sync.Mutex
	ff         *ffmpeg.Controller
	thumbCache *ffmpeg.ThumbnailCache
	posters    map[string]posterCacheEntry
	inFlight   map[string][]func(*ui.Bitmap)
	posterSem  chan struct{}

	poster      uiPoster
	pageScrolls map[string]*ui.ScrollState

	selectedNav        *ui.Signal[string]
	searchQuery        *ui.Signal[string]
	detailID               *ui.Signal[string]
	detailSeason           *ui.Signal[int]
	detailVersion          *ui.Signal[string]
	detailOverviewExpanded *ui.Signal[bool]
	recentsFilter      *ui.Signal[RecentsFilter]
	libraryCategory    *ui.Signal[LibraryCategory]
	librarySort        *ui.Signal[LibrarySort]
	libraryFilter      *ui.Signal[LibraryFilter]
	downloadsFilter    *ui.Signal[DownloadsFilter]
	browserSourceID    *ui.Signal[string]
	browserPath        *ui.Signal[string]
	browserEntries     *ui.Signal[[]BrowserEntry]
	browserLoading     *ui.Signal[bool]
	browserError       *ui.Signal[string]
	quickOpenDismissed *ui.Signal[bool]
	tmdbHintDismissed  *ui.Signal[bool]
	dragOver           *ui.Signal[bool]
	dataRev            *ui.Signal[uint64]
	pluginRev          *ui.Signal[uint64]
	pluginRouteStack   *ui.Signal[[]string]
	statusBanner       *ui.Signal[string]

	sourceModalOpen *ui.Signal[bool]
	sourceForm      *sourceFormState

	rematchOpen       *ui.Signal[bool]
	rematchMediaID    *ui.Signal[string]
	rematchQuery      *ui.Signal[string]
	rematchLock       *ui.Signal[bool]
	rematchLoading    *ui.Signal[bool]
	rematchApplying   *ui.Signal[string]
	rematchNoScrapers *ui.Signal[bool]
	rematchError      *ui.Signal[string]
	rematchSearched   *ui.Signal[bool]
	rematchCandidates *ui.Signal[[]RematchCandidate]
	rematchSeq        atomic.Uint64

	scanWatchMu      sync.Mutex
	watchedScans     map[string]scanWatchEntry
	lastSourceStatus map[string]SourceStatus
	recentScanDone   map[string]scanDoneNotice
	scanDoneTimers   map[string]*time.Timer
	scanDoneSeq      uint64
	scanDoneDuration time.Duration

	// Optional test/integration hooks.
	OnOpenFiles func(paths []string)
	OnOpenURL   func(rawURL string)

	// Dual-mode Cinema Library | Studio Culling Workbench state.
	studio studioModeState
}

// New constructs a redesigned Kubai Studio WelcomeWindow with optional library,
// source browser, and download providers.
func New(deps WelcomeDeps) *WelcomeWindow {
	if deps.Version == "" {
		deps.Version = "0.2.0"
	}
	// Wire AppActions fallbacks when WelcomeActions fields are not explicitly set.
	if deps.Actions.OpenFileDialog == nil {
		deps.Actions.OpenFileDialog = deps.AppActions.OpenFileDialog
	}
	if deps.Actions.OpenURLWindow == nil {
		deps.Actions.OpenURLWindow = deps.AppActions.OpenURLWindow
	}
	if deps.Actions.OpenSettingsWindow == nil {
		deps.Actions.OpenSettingsWindow = deps.AppActions.OpenSettingsWindow
	}
	if deps.Actions.RevealFile == nil {
		deps.Actions.RevealFile = deps.AppActions.ShowExternalFile
	}

	w := &WelcomeWindow{
		deps:               deps,
		ff:                 deps.FFmpeg,
		thumbCache:         deps.ThumbCache,
		posters:            make(map[string]posterCacheEntry),
		inFlight:           make(map[string][]func(*ui.Bitmap)),
		posterSem:          make(chan struct{}, recentPosterConcurrent),
		pageScrolls:        make(map[string]*ui.ScrollState),
		selectedNav:        ui.NewSignal(NavHome),
		searchQuery:        ui.NewSignal(""),
		detailID:               ui.NewSignal(""),
		detailSeason:           ui.NewSignal(1),
		detailVersion:          ui.NewSignal(""),
		detailOverviewExpanded: ui.NewSignal(false),
		recentsFilter:      ui.NewSignal(RecentsAll),
		libraryCategory:    ui.NewSignal(CategoryAll),
		librarySort:        ui.NewSignal(SortRecentlyAdded),
		libraryFilter:      ui.NewSignal(FilterAll),
		downloadsFilter:    ui.NewSignal(DownloadsFilterAll),
		browserSourceID:    ui.NewSignal(""),
		browserPath:        ui.NewSignal(""),
		browserEntries:     ui.NewSignalFunc([]BrowserEntry(nil), nil),
		browserLoading:     ui.NewSignal(false),
		browserError:       ui.NewSignal(""),
		quickOpenDismissed: ui.NewSignal(false),
		tmdbHintDismissed:  ui.NewSignal(false),
		dragOver:           ui.NewSignal(false),
		dataRev:            ui.NewSignal(uint64(1)),
		pluginRev:          ui.NewSignal(uint64(1)),
		pluginRouteStack:   ui.NewSignalFunc([]string(nil), slices.Equal),
		statusBanner:       ui.NewSignal(""),
		sourceModalOpen:    ui.NewSignal(false),
		sourceForm:         newSourceFormState(),
		rematchOpen:        ui.NewSignal(false),
		rematchMediaID:     ui.NewSignal(""),
		rematchQuery:       ui.NewSignal(""),
		rematchLock:        ui.NewSignal(true),
		rematchLoading:     ui.NewSignal(false),
		rematchApplying:    ui.NewSignal(""),
		rematchNoScrapers:  ui.NewSignal(false),
		rematchError:       ui.NewSignal(""),
		rematchSearched:    ui.NewSignal(false),
		rematchCandidates:  ui.NewSignalFunc([]RematchCandidate(nil), nil),
		watchedScans:       make(map[string]scanWatchEntry),
		lastSourceStatus:   make(map[string]SourceStatus),
		recentScanDone:     make(map[string]scanDoneNotice),
		scanDoneTimers:     make(map[string]*time.Timer),
		scanDoneDuration:   5 * time.Second,
	}
	for _, id := range []string{
		NavHome, NavRecents, NavAllMedia, NavMovies, NavSeries, NavVideos, NavFavorites, NavDownloads,
	} {
		w.pageScrolls[id] = ui.NewScrollState()
	}
	w.initStudioMode()
	return w
}

// SetThumbnailProvider configures FFmpeg and the shared disk thumbnail cache used for local video previews.
func (w *WelcomeWindow) SetThumbnailProvider(ff *ffmpeg.Controller, cache *ffmpeg.ThumbnailCache) {
	w.thumbMu.Lock()
	w.ff = ff
	w.thumbCache = cache
	w.thumbMu.Unlock()
}

// Refresh bumps the reactive data revision so history, library, sources, and downloads re-query.
func (w *WelcomeWindow) Refresh() {
	w.reconcileSourceStatuses()
	w.poster.post(func() {
		w.dataRev.Set(w.dataRev.Peek() + 1)
	})
}

// Show creates (if needed) and focuses the WelcomeWindow.
func (w *WelcomeWindow) Show() *mygo.Window {
	w.Refresh()
	w.mu.Lock()
	if w.win != nil && !w.win.IsDestroyed() {
		win := w.win
		w.mu.Unlock()
		win.Show()
		win.Focus()
		return win
	}
	w.mu.Unlock()

	pref := w.readThemePref()
	win := mygo.NewWindow(mygo.WindowOptions{
		Title:         i18n.T("welcome.windowTitle"),
		Width:         DefaultWindowWidth,
		Height:        DefaultWindowHeight,
		MinWidth:      MinWindowWidth,
		MinHeight:     MinWindowHeight,
		TitleBarStyle: mygo.TitleBarHiddenInset,
		StateKey:      "beeplayer.welcome",
		Content:       ui.View(w.View()),
	})
	w.mu.Lock()
	w.win = win
	w.mu.Unlock()

	win.OnClosed(func() {
		w.mu.Lock()
		if w.win == win {
			w.win = nil
		}
		w.mu.Unlock()
	})
	win.SetWindowButtonsTheme(studio.WindowButtonsTheme(pref))
	return win
}

// Close closes the WelcomeWindow if open.
func (w *WelcomeWindow) Close() {
	w.mu.Lock()
	win := w.win
	w.win = nil
	w.mu.Unlock()
	if win != nil && !win.IsDestroyed() {
		win.Close()
	}
}

// IsOpen reports whether the WelcomeWindow is currently open.
func (w *WelcomeWindow) IsOpen() bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.win != nil && !w.win.IsDestroyed()
}

// Window returns the underlying *mygo.Window, or nil when closed.
func (w *WelcomeWindow) Window() *mygo.Window {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.win
}

// UpdateTitle refreshes the native window title to match the active locale.
func (w *WelcomeWindow) UpdateTitle() {
	w.mu.Lock()
	win := w.win
	w.mu.Unlock()
	if win != nil && !win.IsDestroyed() {
		win.SetTitle(i18n.T("welcome.windowTitle"))
	}
}

// SelectNav switches the active sidebar destination and closes any pushed detail view.
// Legacy category nav IDs (NavMovies, NavSeries, NavFavorites) route to the unified
// Media Library view with the corresponding in-page category selected.
func (w *WelcomeWindow) SelectNav(navID string) {
	if navID == "" {
		navID = NavHome
	}
	if route, ok := ParsePluginNavID(navID); ok {
		w.NavigatePluginRoute(route)
		return
	}
	switch navID {
	case NavMovies:
		w.libraryCategory.Set(CategoryMovies)
		navID = NavAllMedia
	case NavSeries:
		w.libraryCategory.Set(CategorySeries)
		navID = NavAllMedia
	case NavVideos:
		w.libraryCategory.Set(CategoryVideos)
		navID = NavAllMedia
	case NavFavorites:
		w.libraryCategory.Set(CategoryFavorites)
		navID = NavAllMedia
	}
	w.pluginRouteStack.Set(nil)
	w.detailID.Set("")
	w.closeRematchDialog()
	w.searchQuery.Set("")
	w.selectedNav.Set(navID)
	if srcID, ok := ParseSourceNavID(navID); ok {
		w.openSourceDir(srcID, "")
	}
}

// OpenSource navigates directly to a configured source's file browser root.
func (w *WelcomeWindow) OpenSource(sourceID string) {
	w.watchSourceScanIfScanning(sourceID)
	w.SelectNav(SourceNavID(sourceID))
}

// OpenDetail pushes a media item detail view on top of the current navigation page,
// preserving the sidebar selection and underlying page ScrollState.
func (w *WelcomeWindow) OpenDetail(mediaID string) {
	if mediaID == "" {
		return
	}
	w.detailID.Set(mediaID)
	w.detailOverviewExpanded.Set(false)
	w.closeRematchDialog()
	if w.deps.Library != nil {
		if det, ok := w.deps.Library.GetDetail(mediaID); ok && det != nil {
			if len(det.Seasons) > 0 {
				w.detailSeason.Set(det.Seasons[0].Number)
			} else {
				w.detailSeason.Set(1)
			}
			if len(det.Versions) > 0 {
				w.detailVersion.Set(det.Versions[0].ID)
			} else {
				w.detailVersion.Set("")
			}
		}
	}
}

// PopDetail returns from the detail view to the underlying navigation page, restoring scroll position.
func (w *WelcomeWindow) PopDetail() {
	w.detailID.Set("")
	w.detailOverviewExpanded.Set(false)
	w.closeRematchDialog()
}

// NavigateBack handles Back button / Esc / Cmd+[ navigation.
func (w *WelcomeWindow) NavigateBack() bool {
	if w.sourceModalOpen.Peek() {
		w.closeSourceModal()
		return true
	}
	if w.rematchOpen.Peek() {
		w.closeRematchDialog()
		return true
	}
	if strings.TrimSpace(w.searchQuery.Peek()) != "" {
		w.searchQuery.Set("")
		return true
	}
	if w.detailID.Peek() != "" {
		w.PopDetail()
		return true
	}
	if w.PopPluginRoute() {
		return true
	}
	if srcID, ok := ParseSourceNavID(w.selectedNav.Peek()); ok {
		cur := cleanBrowserPath(w.browserPath.Peek())
		if cur != "" {
			w.openSourceDir(srcID, parentBrowserPath(cur))
			return true
		}
	}
	return false
}

// Search performs instant grouped search across media library, recent history, and source files.
func (w *WelcomeWindow) Search(query string) SearchResults {
	q := strings.TrimSpace(query)
	if q == "" {
		return SearchResults{}
	}
	ql := strings.ToLower(q)
	var out SearchResults

	if w.deps.Library != nil {
		out.Media = w.deps.Library.Search(q)
	}

	for _, e := range w.recentEntries() {
		if strings.Contains(strings.ToLower(e.Name), ql) ||
			strings.Contains(strings.ToLower(e.URL), ql) {
			out.Recents = append(out.Recents, e)
		}
	}

	if w.deps.Sources != nil {
		out.Files = w.deps.Sources.SearchFiles(q)
	}
	if fn := w.pluginSearchProvidersFn(); fn != nil {
		out.PluginGroups = fn(q)
	}
	return out
}

func (w *WelcomeWindow) readThemePref() config.Theme {
	if w.deps.Config == nil {
		return config.ThemeDark
	}
	return config.Theme(w.deps.Config.Int(config.KeyThemeMaterial))
}

func (w *WelcomeWindow) applyWindowTheme(pref config.Theme) {
	w.mu.Lock()
	win := w.win
	w.mu.Unlock()
	if win != nil && !win.IsDestroyed() {
		win.SetWindowButtonsTheme(studio.WindowButtonsTheme(pref))
	}
}

func (w *WelcomeWindow) recentEntries() []model.HistoryEntry {
	if w.deps.History == nil {
		return nil
	}
	return w.deps.History.Entries()
}

func (w *WelcomeWindow) sources() []SourceItem {
	if w.deps.Sources == nil {
		return nil
	}
	return w.deps.Sources.ListSources()
}

func (w *WelcomeWindow) hasConfiguredSources() bool {
	return len(w.sources()) > 0
}

func (w *WelcomeWindow) scrollFor(key string) *ui.ScrollState {
	if sc, ok := w.pageScrolls[key]; ok {
		return sc
	}
	sc := ui.NewScrollState()
	w.pageScrolls[key] = sc
	return sc
}

func (w *WelcomeWindow) playFiles(paths []string) {
	if len(paths) == 0 {
		return
	}
	if w.OnOpenFiles != nil {
		w.OnOpenFiles(paths)
		return
	}
	if w.deps.Actions.PlayFiles != nil {
		w.deps.Actions.PlayFiles(paths)
		return
	}
	if w.deps.Actions.PlayURL != nil {
		w.deps.Actions.PlayURL(paths[0])
	}
}

func (w *WelcomeWindow) playURL(raw string) {
	if raw == "" {
		return
	}
	if w.OnOpenURL != nil {
		w.OnOpenURL(raw)
		return
	}
	if w.deps.Actions.PlayURL != nil {
		w.deps.Actions.PlayURL(raw)
		return
	}
	if w.deps.Actions.PlayFiles != nil {
		w.deps.Actions.PlayFiles([]string{raw})
	}
}

func (w *WelcomeWindow) triggerOpenFile() {
	if w.deps.Actions.OpenFileDialog != nil {
		w.deps.Actions.OpenFileDialog(false)
	}
}

func (w *WelcomeWindow) triggerOpenURL() {
	if w.deps.Actions.OpenURLWindow != nil {
		w.deps.Actions.OpenURLWindow(false)
	}
}

func (w *WelcomeWindow) triggerSettings() {
	if w.deps.Actions.OpenSettingsWindow != nil {
		w.deps.Actions.OpenSettingsWindow("")
	}
}

func (w *WelcomeWindow) triggerReveal(path string) {
	if path == "" {
		return
	}
	if local, ok := localHistoryPath(path); ok {
		path = local
	}
	if w.deps.Actions.RevealFile != nil {
		w.deps.Actions.RevealFile(path)
	}
}

// View returns the root MyGo native UI view for WelcomeWindow.
func (w *WelcomeWindow) View() func() {
	return func() {
		w.poster.bind()
		w.reconcileSourceStatuses()
		w.bindPluginSubscriptions()
		viewCtx, viewCancel := context.WithCancel(context.Background())
		ui.OnCleanup(func() {
			viewCancel()
			w.clearScanDoneTimers()
			w.sourceForm.cancelMediaAuth()
			w.unbindPluginSubscriptions()
		})

		if w.deps.History != nil {
			ui.OnCleanup(w.deps.History.Subscribe(func(bool) { w.Refresh() }))
		}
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

		c := ui.Current()
		var titleBar ui.Reader[ui.TitleBar]
		var sysDark ui.Reader[bool]
		if c != nil {
			titleBar = c.TitleBar()
			// Subscribe to locale changes so switching language refreshes Welcome in place.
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

		ui.Effect(func() {
			_ = w.pluginRev.Get()
			pref := themePref.Get()
			w.applyWindowTheme(pref)
			if pool := w.pluginSurfaces(); pool != nil {
				osDark := true
				if sysDark != nil {
					osDark = sysDark.Get()
				}
				pool.SyncThemeAll(w.effectiveThemeSnapshot(pref, osDark, pluginui.SurfaceStyleStudio))
			}
		})

		var searchInput *ui.TextInputElement

		// Global Welcome keyboard shortcuts.
		ui.Shortcut(ui.Cmd, ui.KeyK, func() {
			if !w.isStudioModePeek() && searchInput != nil {
				searchInput.Focus()
			}
		})
		ui.Shortcut(ui.Cmd, ui.KeyF, func() {
			if !w.isStudioModePeek() && searchInput != nil {
				searchInput.Focus()
			}
		})
		ui.Shortcut(ui.Cmd|ui.Shift, ui.KeyP, func() {
			if w.isStudioModePeek() {
				w.SetWorkspaceMode(review.ModeCinema)
			} else {
				w.SetWorkspaceMode(review.ModeStudio)
			}
		})
		ui.Shortcut(ui.Cmd, ui.KeyO, w.triggerOpenFile)
		ui.Shortcut(ui.Cmd|ui.Shift, ui.KeyO, w.triggerOpenURL)
		ui.Shortcut(ui.Cmd, ui.KeyComma, w.triggerSettings)
		ui.Shortcut(ui.Cmd, ui.KeyBracketLeft, func() { _ = w.NavigateBack() })
		ui.Shortcut(0, ui.KeyEscape, func() { _ = w.NavigateBack() })

		ui.Themed(uiTheme).
			Style(
				s.Position(s.Relative),
				s.Width(s.Fill),
				s.Height(s.Fill),
				s.MinHeight(0),
				s.Direction(s.Horizontal),
				s.Align(s.Stretch),
				s.Dynamic(func() s.Attr {
					sc := colors()
					return s.Of(
						s.Background(sc.Canvas),
						s.TextColor(sc.TextPrimary),
					)
				}),
			).
			OnFileDragOver(func(over bool) { w.dragOver.Set(over) }).
			OnFileDrop(func(files []string) {
				w.dragOver.Set(false)
				if len(files) > 0 {
					w.playFiles(files)
				}
			}).
			Children(func() {
				// Cinema Mode: existing Kubai Studio Sidebar + Media Library views (100% unchanged).
				ui.Show(func() bool { return !w.isStudioModeTracked() }, func() {
					// Left Sidebar Rail (236 DIP — pixel-aligned to Settings via internal/ui/studio)
					studio.SidebarContainer(titleBar, colors, studio.SidebarOptions{
						ScrollLabel: "Welcome Navigation",
						Header: func() {
							ui.Row().DragWindow().Style(
								s.Width(s.Fill),
								s.Align(s.Center),
								s.Justify(s.Start),
							).Children(func() {
								studio.BrandWordmark(colors, 26)
							})
						},
						Search: func() {
							searchInput = studio.SidebarSearchField(w.searchQuery, colors, studio.SearchFieldOptions{
								Label:       i18n.T("welcome.searchLabel"),
								Placeholder: i18n.T("welcome.searchPlaceholder"),
								IconLabel:   "Welcome Search Icon",
								ClearLabel:  i18n.T("welcome.clearSearch"),
							})
						},
						Footer: func() {
							w.renderSidebarFooter(colors)
						},
					}, func() {
						w.renderSidebarBody(colors)
					})

					// Right Content Canvas
					ui.Column().Style(
						s.Grow(1),
						s.MinWidth(0),
						s.MinHeight(0),
						s.Height(s.Fill),
						s.Dynamic(func() s.Attr {
							return s.Background(colors().Canvas)
						}),
					).Children(func() {
						w.renderHeaderBar(titleBar, colors)

						ui.Dynamic(func() {
							// Read dataRev inside the outer dynamic switch only for search results;
							// individual views subscribe cleanly to dataRev as needed.
							q := strings.TrimSpace(w.searchQuery.Get())
							if q != "" {
								w.renderSearchResultsView(viewCtx, q, colors)
								return
							}
							if did := w.detailID.Get(); did != "" {
								w.renderDetailView(viewCtx, did, colors)
								return
							}
							nav := w.selectedNav.Get()
							if route, ok := ParsePluginNavID(nav); ok {
								w.renderPluginPageView(viewCtx, route, colors)
								return
							}
							if srcID, ok := ParseSourceNavID(nav); ok {
								w.renderSourceBrowserView(viewCtx, srcID, colors)
								return
							}
							switch nav {
							case NavRecents:
								w.renderRecentsView(viewCtx, colors)
							case NavAllMedia, NavMovies, NavSeries, NavVideos, NavFavorites:
								w.renderLibraryGridView(viewCtx, colors)
							case NavDownloads:
								w.renderDownloadsView(viewCtx, colors)
							default:
								w.renderHomeView(viewCtx, colors)
							}
						})
					})
				})

				// Studio Mode: full-bleed Studio Culling Workbench (all Cinema/TMDB poster walls hidden).
				ui.Show(w.isStudioModeTracked, func() {
					w.renderStudioWorkbenchView(titleBar, colors)
				})

				// Add/Edit Source modal sheet
				w.renderSourceModal(colors)

				// Interactive Rematch metadata dialog
				w.renderRematchDialog(viewCtx, colors)

				// Full-window drag-and-drop overlay
				w.renderDragOverlay(colors)
			})
	}
}

func (w *WelcomeWindow) watchThemePref() *ui.Signal[config.Theme] {
	sig := ui.NewSignal(w.readThemePref())
	if w.deps.Config == nil {
		return sig
	}
	var disposed atomic.Bool
	unsub := w.deps.Config.Subscribe(config.KeyThemeMaterial, func(config.Key, any) {
		next := w.readThemePref()
		w.poster.post(func() {
			if !disposed.Load() {
				sig.Set(next)
			}
		})
	})
	ui.OnCleanup(func() {
		disposed.Store(true)
		unsub()
	})
	return sig
}

func (w *WelcomeWindow) renderSidebarBody(colors func() studio.Colors) {
	renderSourcesSection := func() {
		// 2. Group: Sources (+ add-source button in group header)
		studio.SidebarGroupHeader(i18n.T("welcome.group.sources"), false, colors, func() {
			ui.ButtonBase().
				Label(i18n.T("welcome.sources.addBtn")).
				Tooltip(i18n.T("welcome.sources.addBtn")).
				OnClick(func() { w.openAddSourceModal() }).
				Style(
					s.Width(20),
					s.Height(20),
					s.Radius(6),
					s.Align(s.Center),
					s.Justify(s.Center),
					s.Cursor(s.CursorPointer),
					ui.Animate(studio.RowTransition),
					s.Dynamic(func() s.Attr {
						sc := colors()
						return s.Of(
							s.TextColor(sc.TextMuted),
							s.Hover(s.Background(sc.HoverBg), s.TextColor(sc.TextPrimary)),
						)
					}),
				).Children(func() {
				welcomeLineIcon("plus", 13, 1.8, studio.SubtleIconColor)
			})
		})

		ui.Dynamic(func() {
			_ = w.dataRev.Get()
			srcs := w.sources()
			if len(srcs) == 0 {
				ui.ButtonBase().
					Label(i18n.T("welcome.sources.emptyAdd")).
					OnClick(func() { w.openAddSourceModal() }).
					Style(
						s.Width(s.Fill),
						s.Height(31),
						s.Padding(0, studio.SidebarInnerPadX),
						s.Radius(10),
						s.Align(s.Center),
						s.Justify(s.Start),
						s.Gap(studio.SidebarIconGap),
						s.Cursor(s.CursorPointer),
						ui.Animate(studio.RowTransition),
						s.Dynamic(func() s.Attr {
							sc := colors()
							return s.Of(
								s.TextColor(sc.TextMuted),
								s.Hover(s.Background(sc.HoverBg), s.TextColor(sc.TextPrimary)),
							)
						}),
					).Children(func() {
					ui.Box().
						Role(ui.RoleNone).
						Label("Sidebar Icon empty-sources").
						Style(
							s.Width(studio.SidebarIconBoxSize),
							s.Height(studio.SidebarIconBoxSize),
							s.Align(s.Center),
							s.Justify(s.Center),
							s.NoShrink(true),
						).Children(func() {
						welcomeLineIcon("plus", 14, 1.75, studio.SubtleIconColor)
					})
					ui.Text(i18n.T("welcome.sources.emptyAdd")).
						Role(ui.RoleNone).
						Label("Sidebar Label empty-sources").
						Style(
							s.Grow(1),
							s.MinWidth(0),
							s.FontSize(12.5),
							s.SingleLine(true),
							s.Ellipsis("…"),
							s.TextAlign(s.Start),
						)
				})
				return
			}
			for _, src := range srcs {
				item := src
				navID := SourceNavID(item.ID)
				studio.SidebarNavRow(studio.NavRowOptions{
					ID:       navID,
					Label:    item.Name,
					Title:    item.Name,
					Tooltip:  sourceRowTooltip(item),
					Selected: func() bool { return w.detailID.Get() == "" && w.selectedNav.Get() == navID },
					OnClick:  func() { w.OpenSource(item.ID) },
					RenderIcon: func(hovered func() bool) ui.Element {
						return sourceLayeredIcon(item.Kind, studio.SidebarIconBoxSize, hovered)
					},
					Trailing: func() {
						if item.Status == SourceScanning {
							prog := effectiveScanProgress(item)
							badgeText := formatSidebarScanBadgeText(prog)
							ui.Row().
								Role(ui.RoleNone).
								Label("Source Scanning Badge " + item.ID).
								Style(
									s.Height(18),
									s.Padding(0, 6),
									s.Radius(9),
									s.Align(s.Center),
									s.Justify(s.Center),
									s.Gap(4),
									s.NoShrink(true),
									s.Dynamic(func() s.Attr {
										sc := colors()
										return s.Of(
											s.Background(sc.Brand.Alpha(0.14)),
											s.TextColor(sc.Brand),
										)
									}),
								).Children(func() {
								renderPulsingDot(5, func() s.Color { return colors().Brand })
								ui.Text(badgeText).Style(
									s.FontSize(10.5),
									s.FontWeight(s.Medium),
									s.FontFeatures("tnum"),
									s.SingleLine(true),
								)
							})
							return
						}
						dotColor := func() s.Color {
							sc := colors()
							switch item.Status {
							case SourceOffline:
								return sc.TextMuted
							case SourceError:
								return sc.Danger
							default:
								return sc.Positive
							}
						}
						dot := ui.Box().
							Role(ui.RoleNone).
							Label("Source Status " + item.ID).
							Style(
								s.Width(6),
								s.Height(6),
								s.Radius(3),
								s.NoShrink(true),
								s.Dynamic(func() s.Attr {
									return s.Background(dotColor())
								}),
							)
						if item.Status == SourceError {
							errTip := strings.TrimSpace(item.LastError)
							if errTip == "" {
								errTip = i18n.T("welcome.sources.statusError")
							}
							dot.Tooltip(errTip)
						}
					},
				}, colors)
			}
		})
	}

	renderDownloadsNav := func(augments []pluginui.SlotMutation) {
		w.renderNavItem(NavDownloads, i18n.T("welcome.nav.downloads"), func() {
			ui.Dynamic(func() {
				_ = w.dataRev.Get()
				if w.deps.Downloads != nil {
					if active := w.deps.Downloads.ActiveCount(); active > 0 {
						ui.Badge(fmt.Sprintf("%d", active)).
							Label("Active Downloads Badge").
							Style(
								studio.BadgeStyle(colors, "brand"),
								s.Height(18),
								s.Padding(0, 6),
								s.FontSize(10.5),
								s.NoShrink(true),
							)
					}
				}
			})
			renderPluginAugmentBadges(NavDownloads, augments, colors)
		}, colors)
	}

	ui.Dynamic(func() {
		_ = w.pluginRev.Get()
		slots := w.pluginSlots()
		if slots == nil {
			// 1. Top ungrouped entries: Home, Recents & unified Library
			w.renderNavItem(NavHome, i18n.T("welcome.nav.home"), nil, colors)
			w.renderNavItem(NavRecents, i18n.T("welcome.nav.recents"), nil, colors)
			w.renderNavItem(NavAllMedia, i18n.T("welcome.group.library"), nil, colors)
			renderSourcesSection()
			// 4. Group: Activity -> Downloads (with active count badge when > 0)
			studio.SidebarGroupHeader(i18n.T("welcome.group.activity"), false, colors, nil)
			renderDownloadsNav(nil)
			return
		}

		evalCtx := w.slotEvalCtx()
		navRes := slots.ResolveSlot(pluginui.SlotWelcomeSidebarNav, []pluginui.BuiltinItem{
			{ID: NavHome, AnchorID: pluginui.AnchorWelcomeSidebarHome, Label: i18n.T("welcome.nav.home")},
			{ID: NavRecents, AnchorID: "builtin:welcome.sidebar.recents", Label: i18n.T("welcome.nav.recents")},
			{ID: NavAllMedia, AnchorID: pluginui.AnchorWelcomeSidebarLibrary, Label: i18n.T("welcome.group.library")},
			{ID: NavDownloads, AnchorID: pluginui.AnchorWelcomeSidebarDownloads, Label: i18n.T("welcome.nav.downloads")},
		}, evalCtx)

		var (
			downloadsItem *pluginui.ResolvedItem
			groupOrder    []string
			groupedItems  = make(map[string][]pluginui.ResolvedItem)
		)

		// 1. Top ungrouped items (built-ins except Downloads, plus ungrouped plugin items)
		for _, it := range navRes.Items {
			if it.IsBuiltin() {
				if it.ID == NavDownloads {
					cp := it
					downloadsItem = &cp
					continue
				}
				var trailing func()
				if len(it.Augments) > 0 {
					augs := append([]pluginui.SlotMutation(nil), it.Augments...)
					id := it.ID
					trailing = func() { renderPluginAugmentBadges(id, augs, colors) }
				}
				w.renderNavItem(it.ID, it.Builtin.Label, trailing, colors)
				continue
			}
			if it.Mutation == nil {
				continue
			}
			grp := firstNonEmptyStr(it.Group, it.Mutation.Surface.Group)
			if grp == "" {
				w.renderPluginSidebarNavItem(it, colors)
				continue
			}
			if _, exists := groupedItems[grp]; !exists {
				groupOrder = append(groupOrder, grp)
			}
			groupedItems[grp] = append(groupedItems[grp], it)
		}

		// 2. Sidebar groups (Sources, Activity, and plugin-contributed groups)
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

		for _, gIt := range groupRes.Items {
			if gIt.IsBuiltin() {
				switch gIt.ID {
				case "sources":
					renderSourcesSection()
				case "activity":
					actItems := takeGroupItems("activity", "Activity", gIt.Builtin.Label)
					if downloadsItem != nil || len(actItems) > 0 {
						studio.SidebarGroupHeader(i18n.T("welcome.group.activity"), false, colors, nil)
						if downloadsItem != nil {
							renderDownloadsNav(downloadsItem.Augments)
						}
						for _, navIt := range actItems {
							w.renderPluginSidebarNavItem(navIt, colors)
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
			studio.SidebarGroupHeader(groupTitle, false, colors, nil)
			for _, navIt := range items {
				w.renderPluginSidebarNavItem(navIt, colors)
			}
		}

		// Render any remaining grouped nav items whose group wasn't registered in SlotWelcomeSidebarGroups.
		for _, grpKey := range groupOrder {
			if renderedGroups[grpKey] {
				continue
			}
			items := groupedItems[grpKey]
			if len(items) == 0 {
				continue
			}
			studio.SidebarGroupHeader(grpKey, false, colors, nil)
			for _, navIt := range items {
				w.renderPluginSidebarNavItem(navIt, colors)
			}
		}
	})
}

func (w *WelcomeWindow) renderNavItem(navID, title string, trailing func(), colors func() studio.Colors) {
	studio.SidebarNavRow(studio.NavRowOptions{
		ID:       navID,
		Label:    title,
		Title:    title,
		Selected: func() bool { return w.detailID.Get() == "" && w.selectedNav.Get() == navID },
		OnClick:  func() { w.SelectNav(navID) },
		RenderIcon: func(hovered func() bool) ui.Element {
			return navLayeredIcon(navID, studio.SidebarIconBoxSize, hovered)
		},
		Trailing: trailing,
	}, colors)
}

func (w *WelcomeWindow) renderSidebarFooter(colors func() studio.Colors) {
	footerBtn := func(id, title, shortcut, iconName string, onClick func()) {
		ui.ButtonBase().
			Label(title).
			OnClick(onClick).
			Style(
				s.Width(s.Fill),
				s.Height(31),
				s.Padding(0, studio.SidebarInnerPadX),
				s.Radius(10),
				s.Align(s.Center),
				s.Justify(s.Start),
				s.Gap(studio.SidebarIconGap),
				s.Cursor(s.CursorPointer),
				ui.Animate(studio.NavTransition),
				s.Dynamic(func() s.Attr {
					sc := colors()
					return s.Of(
						s.Background(s.Transparent),
						s.TextColor(sc.TextSecondary),
						s.Hover(s.Background(sc.HoverBg), s.TextColor(sc.TextPrimary)),
						s.Pressed(s.Background(sc.PressedBg)),
					)
				}),
			).Children(func() {
			ui.Box().
				Role(ui.RoleNone).
				Label("Footer Icon "+id).
				Style(
					s.Width(studio.SidebarIconBoxSize),
					s.Height(studio.SidebarIconBoxSize),
					s.Align(s.Center),
					s.Justify(s.Center),
					s.NoShrink(true),
				).Children(func() {
				welcomeLineIcon(iconName, 15, 1.65, studio.MutedIconColor)
			})
			ui.Text(title).
				Role(ui.RoleNone).
				Label("Footer Label " + id).
				Style(
					s.Grow(1),
					s.MinWidth(0),
					s.FontSize(12.5),
					s.FontWeight(s.Medium),
					s.SingleLine(true),
					s.Ellipsis("…"),
					s.TextAlign(s.Start),
				)
			ui.Text(shortcut).Style(
				s.FontSize(11),
				s.FontWeight(s.Regular),
				s.NoShrink(true),
				s.Dynamic(func() s.Attr {
					return s.TextColor(colors().TextMuted)
				}),
			)
		})
	}

	footerBtn("open-file", i18n.T("welcome.footer.openFile"), "⌘O", "folder-open", w.triggerOpenFile)
	footerBtn("open-url", i18n.T("welcome.footer.openURL"), "⇧⌘O", "link", w.triggerOpenURL)
	footerBtn("settings", i18n.T("welcome.footer.settings"), "⌘,", "settings", w.triggerSettings)
}

func (w *WelcomeWindow) renderHeaderBar(titleBar ui.Reader[ui.TitleBar], colors func() studio.Colors) {
	studio.HeaderBar(titleBar, colors, studio.HeaderBarOptions{
		Label:      "Welcome Header",
		TitleLabel: "Welcome Page Title",
		FlushLeft:  true,
		Leading: func() {
			ui.Show(func() bool {
				if w.detailID.Get() != "" {
					return true
				}
				if len(w.pluginRouteStack.Get()) > 1 {
					return true
				}
				if _, ok := ParseSourceNavID(w.selectedNav.Get()); ok && cleanBrowserPath(w.browserPath.Get()) != "" {
					return true
				}
				return false
			}, func() {
				ui.ButtonBase().
					Label(i18n.T("welcome.action.back")).
					Tooltip(i18n.T("welcome.action.back")).
					OnClick(func() { _ = w.NavigateBack() }).
					Style(
						s.Width(28),
						s.Height(28),
						s.Radius(8),
						s.BorderWidth(1),
						s.Align(s.Center),
						s.Justify(s.Center),
						s.NoShrink(true),
						s.Cursor(s.CursorPointer),
						ui.Animate(studio.RowTransition),
						s.Dynamic(func() s.Attr {
							sc := colors()
							return s.Of(
								s.Background(sc.RaisedBg),
								s.BorderColor(sc.RaisedBorder),
								s.TextColor(sc.TextPrimary),
								s.Hover(s.Background(sc.RaisedHover)),
							)
						}),
					).Children(func() {
					welcomeLineIcon("chevron-left", 15, 1.8, studio.PrimaryIconColor)
				})
			})
		},
		Title: func() string {
			_ = w.dataRev.Get()
			_ = w.pluginRev.Get()
			if q := strings.TrimSpace(w.searchQuery.Get()); q != "" {
				return i18n.Tf("welcome.search.resultsFor", map[string]any{"query": q})
			}
			if did := w.detailID.Get(); did != "" {
				if w.deps.Library != nil {
					if det, ok := w.deps.Library.GetDetail(did); ok && det != nil {
						return det.Title
					}
				}
				return i18n.T("welcome.detail.title")
			}
			nav := w.selectedNav.Get()
			if route, ok := ParsePluginNavID(nav); ok {
				return w.resolvePluginRouteTitle(route)
			}
			if srcID, ok := ParseSourceNavID(nav); ok {
				for _, src := range w.sources() {
					if src.ID == srcID {
						return src.Name
					}
				}
				return i18n.T("welcome.group.sources")
			}
			switch nav {
			case NavRecents:
				return i18n.T("welcome.nav.recents")
			case NavAllMedia, NavMovies, NavSeries, NavVideos, NavFavorites:
				return i18n.T("welcome.group.library")
			case NavDownloads:
				return i18n.T("welcome.nav.downloads")
			default:
				return i18n.T("welcome.nav.home")
			}
		},
		Trailing: func() {
			w.renderWorkspaceModeSwitcher(colors)
			ui.Dynamic(func() {
				_ = w.pluginRev.Get()
				if strings.TrimSpace(w.searchQuery.Get()) != "" {
					return
				}
				if w.detailID.Get() != "" {
					return
				}
				nav := w.selectedNav.Get()
				if _, ok := ParsePluginNavID(nav); ok {
					w.renderPluginHeaderActions(colors)
					return
				}
				w.renderPluginHeaderActions(colors)
				if srcID, ok := ParseSourceNavID(nav); ok {
					_ = w.dataRev.Get()
					src, hasSrc := w.findSource(srcID)
					if hasSrc && src.Status == SourceScanning {
						prog := effectiveScanProgress(src)
						busyLabel := i18n.T("welcome.action.scanning")
						if prog.Phase == "scraping" {
							busyLabel = i18n.T("welcome.action.scraping")
						}
						ui.ButtonBase().
							Label(busyLabel).
							Tooltip(formatScanProgressText(prog)).
							OnClick(func() {}).
							Style(
								s.Height(28),
								s.MinHeight(28),
								s.Padding(0, 10),
								s.Radius(8),
								s.BorderWidth(1),
								s.Gap(6),
								s.Align(s.Center),
								s.Justify(s.Center),
								s.Cursor(s.CursorDefault),
								ui.Animate(studio.RowTransition),
								s.Dynamic(func() s.Attr {
									sc := colors()
									return s.Of(
										s.Background(sc.Brand.Alpha(0.12)),
										s.BorderColor(sc.Brand.Alpha(0.32)),
										s.TextColor(sc.Brand),
									)
								}),
							).Children(func() {
							renderPulsingDot(6, func() s.Color { return colors().Brand })
							ui.Text(busyLabel).Style(s.FontSize(12), s.FontWeight(s.Medium), s.SingleLine(true))
						})
					} else {
						w.headerActionBtn(i18n.T("welcome.action.rescan"), "refresh", func() {
							w.triggerRescanSource(srcID)
						}, colors)
					}
					w.headerActionBtn(i18n.T("welcome.action.addSource"), "plus", func() {
						w.openAddSourceModal()
					}, colors)
					return
				}
				switch nav {
				case NavAllMedia, NavMovies, NavSeries, NavVideos, NavFavorites:
					w.headerActionBtn(i18n.T("welcome.action.addSource"), "plus", func() {
						w.openAddSourceModal()
					}, colors)
				default:
					w.headerActionBtn(i18n.T("welcome.action.openFile"), "folder-open", w.triggerOpenFile, colors)
					w.headerActionBtn(i18n.T("welcome.action.openURL"), "link", w.triggerOpenURL, colors)
				}
			})
		},
	})
}

func (w *WelcomeWindow) headerActionBtn(label, iconName string, onClick func(), colors func() studio.Colors) {
	ui.ButtonBase().
		Label(label).
		OnClick(onClick).
		Style(
			studio.SecondaryBtnStyle(colors),
			s.Height(28),
			s.MinHeight(28),
			s.Padding(0, 10),
			s.Gap(6),
			s.Align(s.Center),
			s.Justify(s.Center),
		).Children(func() {
		welcomeLineIcon(iconName, 13, 1.75, studio.MutedIconColor)
		ui.Text(label).Style(s.FontSize(12), s.FontWeight(s.Medium), s.SingleLine(true))
	})
}

func (w *WelcomeWindow) renderDragOverlay(colors func() studio.Colors) {
	ui.Show(func() bool { return w.dragOver.Get() }, func() {
		ui.Box().
			Role(ui.RoleNone).
			Label("Welcome Drop Overlay").
			PassThrough(true).
			Style(
				s.Position(s.Absolute),
				s.Insets(0),
				s.ZIndex(30),
				s.BorderWidth(2),
				ui.Animate(studio.BackdropTransition),
				s.Enter(s.Opacity(0)),
				s.Exit(s.Opacity(0)),
				s.Dynamic(func() s.Attr {
					sc := colors()
					return s.Of(
						s.Background(sc.Canvas.Alpha(0.84)),
						s.BorderColor(sc.Brand),
					)
				}),
			)
		ui.Box().
			Role(ui.RoleNone).
			Label("Welcome Drop Overlay Card").
			PassThrough(true).
			Style(
				s.Position(s.Absolute),
				s.Insets(0),
				s.ZIndex(31),
				s.Align(s.Center),
				s.Justify(s.Center),
				ui.Animate(studio.OverlayTransition),
				s.Enter(s.Opacity(0), s.Scale(0.96)),
				s.Exit(s.Opacity(0), s.Scale(0.97)),
			).Children(func() {
			ui.Column().Style(
				s.Padding(24, 32),
				s.Radius(14),
				s.BorderWidth(1),
				s.Align(s.Center),
				s.Gap(8),
				s.Dynamic(func() s.Attr {
					sc := colors()
					return s.Of(
						s.Background(sc.CardBg),
						s.BorderColor(sc.CardBorder),
						s.Shadow(s.BoxShadow{Y: 16, Blur: 40, Color: sc.Shadow}),
					)
				}),
			).Children(func() {
				welcomeLineIcon("film", 28, 1.65, studio.PrimaryIconColor)
				ui.Text(i18n.T("welcome.drop.title")).Style(
					s.FontSize(15),
					s.FontWeight(s.Semibold),
					s.Dynamic(func() s.Attr { return s.TextColor(colors().TextPrimary) }),
				)
				ui.Text(i18n.T("welcome.drop.subtitle")).Style(
					s.FontSize(12.5),
					s.Dynamic(func() s.Attr { return s.TextColor(colors().TextSecondary) }),
				)
			})
		})
	})
}

func (w *WelcomeWindow) renderSearchResultsView(viewCtx context.Context, query string, colors func() studio.Colors) {
	ui.ScrollView().Label("Welcome Search Results").Style(
		s.Grow(1),
		s.MinHeight(0),
		s.Width(s.Fill),
		s.Padding(6, studio.ContentPadX, 32, studio.ContentPadX),
		s.Gap(18),
	).Children(func() {
		ui.Dynamic(func() {
			_ = w.dataRev.Get()
			_ = w.pluginRev.Get()
			res := w.Search(query)
			if res.Total() == 0 {
				studio.StudioCard("Welcome Search Empty Card", colors, s.Of(s.Padding(40, 20), s.Align(s.Center), s.Gap(8)), func() {
					welcomeLineIcon("search", 26, 1.65, studio.SubtleIconColor)
					ui.Text(i18n.T("welcome.search.emptyTitle")).Style(
						s.FontSize(14),
						s.FontWeight(s.Semibold),
						s.Dynamic(func() s.Attr { return s.TextColor(colors().TextPrimary) }),
					)
					ui.Text(i18n.T("welcome.search.emptyHint")).Style(
						s.FontSize(12),
						s.Dynamic(func() s.Attr { return s.TextColor(colors().TextSecondary) }),
					)
				})
				return
			}

			ui.Box().Style(s.Width(s.Fill)).Children(func() {
				ui.Text(i18n.Tf("welcome.search.totalCount", map[string]any{"count": res.Total()})).
					Label("Welcome Search Results Count").
					Style(
						s.FontSize(12),
						s.FontWeight(s.Medium),
						s.FontFeatures("tnum"),
						s.TextAlign(s.Start),
						s.Dynamic(func() s.Attr { return s.TextColor(colors().TextSecondary) }),
					)
			})

			// Group 1: Media Library (2:3 Posters & 16:9 Web Videos cleanly separated)
			if len(res.Media) > 0 {
				var posters, videos []MediaCard
				for _, m := range res.Media {
					if m.Kind == MediaVideo {
						videos = append(videos, m)
					} else {
						posters = append(posters, m)
					}
				}
				ui.Column().Style(s.Width(s.Fill), s.Gap(10)).Children(func() {
					w.sectionHeader(i18n.T("welcome.search.groupMedia"), len(res.Media), "", nil, colors)
					if len(posters) > 0 {
						ui.Box().
							Label("Search Media Grid").
							Style(
								s.Width(s.Fill),
								s.Columns(s.RepeatAutoFill(s.Fr(1).Min(138))),
								s.GapX(14),
								s.GapY(16),
								s.Align(s.Start),
							).Children(func() {
							for _, m := range posters {
								w.posterCard(viewCtx, m, colors)
							}
						})
					}
					if len(videos) > 0 {
						ui.Box().
							Label("Search Video Grid").
							Style(
								s.Width(s.Fill),
								s.Columns(s.RepeatAutoFill(s.Fr(1).Min(236))),
								s.GapX(16),
								s.GapY(18),
								s.Align(s.Start),
							).Children(func() {
							for _, m := range videos {
								w.videoWideCard(viewCtx, m, colors)
							}
						})
					}
				})
			}

			// Group 2: Recent History
			if len(res.Recents) > 0 {
				ui.Column().Style(s.Width(s.Fill), s.Gap(10)).Children(func() {
					w.sectionHeader(i18n.T("welcome.search.groupRecents"), len(res.Recents), "", nil, colors)
					studio.StudioCard("Search Recents Card", colors, s.Attr{}, func() {
						for i, entry := range res.Recents {
							if i > 0 {
								w.cardDivider(colors)
							}
							w.recentListRow(entry, colors)
						}
					})
				})
			}

			// Group 3: Source Index Files
			if len(res.Files) > 0 {
				ui.Column().Style(s.Width(s.Fill), s.Gap(10)).Children(func() {
					w.sectionHeader(i18n.T("welcome.search.groupFiles"), len(res.Files), "", nil, colors)
					studio.StudioCard("Search Files Card", colors, s.Attr{}, func() {
						for i, f := range res.Files {
							if i > 0 {
								w.cardDivider(colors)
							}
							entry := f
							ui.ButtonBase().
								Label(entry.Name).
								OnClick(func() {
									if entry.IsDir {
										w.selectedNav.Set(SourceNavID(entry.SourceID))
										w.searchQuery.Set("")
										w.openSourceDir(entry.SourceID, entry.Path)
									} else if entry.PlayURL != "" {
										w.playURL(entry.PlayURL)
									} else {
										w.playURL(entry.Path)
									}
								}).
								Style(
									s.Width(s.Fill),
									s.Padding(10, studio.CardPadX),
									s.Align(s.Center),
									s.Justify(s.Start),
									s.Gap(studio.CardIconGap),
									s.Cursor(s.CursorPointer),
									ui.Animate(studio.RowTransition),
									s.Dynamic(func() s.Attr {
										return s.Hover(s.Background(colors().HoverBg))
									}),
								).Children(func() {
								icon := "video"
								if entry.IsDir {
									icon = "folder"
								} else if entry.MediaKind == MediaAudio {
									icon = "music"
								} else if entry.MediaKind == MediaSubtitle {
									icon = "subtitles"
								}
								ui.Box().Style(
									s.Width(studio.CardIconBoxSize),
									s.Height(studio.CardIconBoxSize),
									s.Align(s.Center),
									s.Justify(s.Center),
									s.NoShrink(true),
								).Children(func() {
									welcomeLineIcon(icon, 16, 1.65, studio.MutedIconColor)
								})
								ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Align(s.Start), s.Gap(2)).Children(func() {
									ui.Text(entry.Name).
										Role(ui.RoleNone).
										Label("Search File Title " + entry.Name).
										Style(
											s.FontSize(13),
											s.FontWeight(s.Medium),
											s.SingleLine(true),
											s.Ellipsis("…"),
											s.TextAlign(s.Start),
											s.Dynamic(func() s.Attr { return s.TextColor(colors().TextPrimary) }),
										)
									ui.Text(entry.Path).Style(
										s.FontSize(11.5),
										s.SingleLine(true),
										s.Ellipsis("…"),
										s.TextAlign(s.Start),
										s.Dynamic(func() s.Attr { return s.TextColor(colors().TextSecondary) }),
									)
								})
								if !entry.IsDir && entry.Size > 0 {
									ui.Text(formatBytes(entry.Size)).Style(
										s.FontSize(11.5),
										s.FontFeatures("tnum"),
										s.NoShrink(true),
										s.Dynamic(func() s.Attr { return s.TextColor(colors().TextMuted) }),
									)
								}
							})
						}
					})
				})
			}

			// Group 4+: Plugin Instant Search Providers
			for _, pGrp := range res.PluginGroups {
				grp := pGrp
				if len(grp.Items) == 0 {
					continue
				}
				ui.Column().Style(s.Width(s.Fill), s.Gap(10)).Children(func() {
					groupTitle := firstNonEmptyStr(grp.Title, grp.PluginID, welcomeText("Plugin Results", "插件结果"))
					w.sectionHeader(groupTitle, len(grp.Items), "", nil, colors)
					studio.StudioCard("Search Plugin Card "+groupTitle, colors, s.Attr{}, func() {
						for i, item := range grp.Items {
							if i > 0 {
								w.cardDivider(colors)
							}
							it := item
							ui.ButtonBase().
								Label(it.Title).
								OnClick(func() {
									if it.OnClick != nil {
										it.OnClick()
									}
									if it.MediaID != "" {
										w.OpenDetail(it.MediaID)
										return
									}
									if it.PlayURL != "" {
										w.playURL(it.PlayURL)
										return
									}
									if it.Route != "" {
										w.NavigatePluginRoute(it.Route)
										return
									}
									if it.Action != "" {
										w.emitPluginAction(grp.PluginID, pluginui.SlotWelcomeSearchProviders, it.Action, it.Payload)
									}
								}).
								Style(
									s.Width(s.Fill),
									s.Padding(10, studio.CardPadX),
									s.Align(s.Center),
									s.Justify(s.Start),
									s.Gap(studio.CardIconGap),
									s.Cursor(s.CursorPointer),
									ui.Animate(studio.RowTransition),
									s.Dynamic(func() s.Attr {
										return s.Hover(s.Background(colors().HoverBg))
									}),
								).Children(func() {
								iconName := firstNonEmptyStr(it.Icon, "sparkles")
								ui.Box().Style(
									s.Width(studio.CardIconBoxSize),
									s.Height(studio.CardIconBoxSize),
									s.Align(s.Center),
									s.Justify(s.Center),
									s.NoShrink(true),
								).Children(func() {
									welcomeLineIcon(iconName, 16, 1.65, studio.MutedIconColor)
								})
								ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Align(s.Start), s.Gap(2)).Children(func() {
									ui.Text(it.Title).
										Role(ui.RoleNone).
										Label("Search Plugin Title " + it.Title).
										Style(
											s.FontSize(13),
											s.FontWeight(s.Medium),
											s.SingleLine(true),
											s.Ellipsis("…"),
											s.TextAlign(s.Start),
											s.Dynamic(func() s.Attr { return s.TextColor(colors().TextPrimary) }),
										)
									if it.Subtitle != "" {
										ui.Text(it.Subtitle).Style(
											s.FontSize(11.5),
											s.SingleLine(true),
											s.Ellipsis("…"),
											s.TextAlign(s.Start),
											s.Dynamic(func() s.Attr { return s.TextColor(colors().TextSecondary) }),
										)
									}
								})
								if it.Badge != "" {
									ui.Badge(it.Badge).Style(studio.BadgeStyle(colors, "brand"), s.Height(18), s.FontSize(10), s.NoShrink(true))
								}
							})
						}
					})
				})
			}
		})
	})
}

// --- Shared Thumbnail / Artwork Loading & Formatting Helpers ---

func (w *WelcomeWindow) peekPoster(key string) (*ui.Bitmap, bool) {
	if key == "" {
		return nil, true
	}
	w.thumbMu.Lock()
	defer w.thumbMu.Unlock()
	entry, ok := w.posters[key]
	if !ok {
		return nil, false
	}
	return entry.bmp, entry.bmp != nil || entry.failed
}

func (w *WelcomeWindow) dropPoster(key string) {
	w.thumbMu.Lock()
	delete(w.posters, key)
	w.thumbMu.Unlock()
}

func (w *WelcomeWindow) clearPosters() {
	w.thumbMu.Lock()
	clear(w.posters)
	w.thumbMu.Unlock()
}

func (w *WelcomeWindow) canLoadHistoryPoster(e model.HistoryEntry) bool {
	if w.deps.PosterLoader != nil {
		return true
	}
	if e.IsNetwork {
		return false
	}
	if _, ok := localHistoryPath(e.URL); !ok {
		return false
	}
	w.thumbMu.Lock()
	hasProvider := w.ff != nil || w.thumbCache != nil
	w.thumbMu.Unlock()
	return hasProvider
}

func (w *WelcomeWindow) requestHistoryPoster(ctx context.Context, entry model.HistoryEntry, done func(*ui.Bitmap)) {
	key := "hist:" + entry.URL
	w.requestBitmap(ctx, key, func(ctx context.Context) (*ui.Bitmap, bool) {
		thumb, ok := w.loadHistoryPoster(ctx, entry)
		if !ok {
			return nil, false
		}
		bmp := components.ThumbnailToBitmap(&thumb)
		return bmp, bmp != nil
	}, done)
}

func (w *WelcomeWindow) requestArtwork(ctx context.Context, artKey string, done func(*ui.Bitmap)) {
	if artKey == "" || w.deps.ArtworkLoader == nil {
		return
	}
	key := "art:" + artKey
	w.requestBitmap(ctx, key, func(ctx context.Context) (*ui.Bitmap, bool) {
		return w.deps.ArtworkLoader(ctx, artKey)
	}, done)
}

func (w *WelcomeWindow) requestBitmap(ctx context.Context, key string, loader func(context.Context) (*ui.Bitmap, bool), done func(*ui.Bitmap)) {
	w.thumbMu.Lock()
	if cached, ok := w.posters[key]; ok {
		w.thumbMu.Unlock()
		if cached.bmp != nil {
			done(cached.bmp)
		}
		return
	}
	if waiters, pending := w.inFlight[key]; pending {
		w.inFlight[key] = append(waiters, done)
		w.thumbMu.Unlock()
		return
	}
	w.inFlight[key] = []func(*ui.Bitmap){done}
	w.thumbMu.Unlock()

	go func() {
		var bmp *ui.Bitmap
		cancelled := false

		select {
		case w.posterSem <- struct{}{}:
			defer func() { <-w.posterSem }()
			loaded, ok := loader(ctx)
			if ctx.Err() != nil {
				cancelled = true
			} else if ok {
				bmp = loaded
			}
		case <-ctx.Done():
			cancelled = true
		}

		w.thumbMu.Lock()
		waiters := w.inFlight[key]
		delete(w.inFlight, key)
		if !cancelled {
			if len(w.posters) >= recentPosterMaxMemory {
				clear(w.posters)
			}
			w.posters[key] = posterCacheEntry{bmp: bmp, failed: bmp == nil}
		}
		w.thumbMu.Unlock()

		if !cancelled && bmp != nil {
			for _, cb := range waiters {
				cb(bmp)
			}
		}
	}()
}

func (w *WelcomeWindow) loadHistoryPoster(ctx context.Context, entry model.HistoryEntry) (model.Thumbnail, bool) {
	if w.deps.PosterLoader != nil {
		return w.deps.PosterLoader(ctx, entry)
	}
	if entry.IsNetwork {
		return model.Thumbnail{}, false
	}
	path, ok := localHistoryPath(entry.URL)
	if !ok {
		return model.Thumbnail{}, false
	}
	w.thumbMu.Lock()
	ff := w.ff
	cache := w.thumbCache
	w.thumbMu.Unlock()

	posterKey, err := ffmpeg.NewCacheKey(path, recentPosterWidth)
	if err != nil {
		return model.Thumbnail{}, false
	}
	if cache != nil {
		if thumb, hit, err := cache.LookupFrame(ctx, posterKey, 0); err == nil && hit {
			return thumb, true
		}
		if ctx.Err() != nil {
			return model.Thumbnail{}, false
		}
		if timelineKey, err := ffmpeg.NewCacheKey(path, ffmpeg.TimelineThumbnailPixelWidth); err == nil {
			if thumb, hit, err := cache.LookupFrame(ctx, timelineKey, entry.Progress.Seconds()); err == nil && hit {
				return thumb, true
			}
		}
		if ctx.Err() != nil {
			return model.Thumbnail{}, false
		}
	}
	if ff == nil {
		return model.Thumbnail{}, false
	}
	seekSec := posterSeekSeconds(entry)
	thumb, batch, err := ff.ExtractPoster(ctx, path, recentPosterWidth, seekSec)
	if err != nil {
		return model.Thumbnail{}, false
	}
	if cache != nil {
		_ = cache.StoreBatch(posterKey, batch)
	}
	return thumb, true
}

func posterSeekSeconds(entry model.HistoryEntry) float64 {
	if isAudioFilename(entry.URL) {
		return 0
	}
	dur := entry.Duration.Seconds()
	prog := entry.Progress.Seconds()
	if prog >= 1 && (dur <= 0 || prog < dur-1) {
		return prog
	}
	if dur >= 10 {
		return min(dur*0.15, 30)
	}
	if dur > 1 {
		return dur * 0.2
	}
	return 0
}

func localHistoryPath(raw string) (string, bool) {
	if raw == "" {
		return "", false
	}
	if !strings.Contains(raw, "://") {
		return raw, true
	}
	u, err := url.Parse(raw)
	if err != nil || !strings.EqualFold(u.Scheme, "file") {
		return "", false
	}
	p := u.Path
	if runtime.GOOS == "windows" && len(p) >= 3 && p[0] == '/' && p[2] == ':' {
		p = p[1:]
	}
	if p == "" {
		return "", false
	}
	return filepath.FromSlash(p), true
}

func isAudioFilename(raw string) bool {
	ext := strings.TrimPrefix(strings.ToLower(filepath.Ext(raw)), ".")
	return ext != "" && slices.Contains(model.AudioExtensions, ext)
}

func formatRecentHint(e model.HistoryEntry) string {
	if e.IsNetwork {
		if parsed, err := url.Parse(e.URL); err == nil && parsed.Host != "" {
			return parsed.Host
		}
		return e.URL
	}
	path := e.URL
	if local, ok := localHistoryPath(e.URL); ok {
		path = local
	}
	dir := filepath.Dir(path)
	if dir == "." || dir == "" {
		return ""
	}
	base := filepath.Base(dir)
	if base == "" || base == "." || base == string(filepath.Separator) {
		return dir
	}
	return base
}

func formatBytes(b int64) string {
	if b <= 0 {
		return "—"
	}
	const unit = 1024
	if b < unit {
		return fmt.Sprintf("%d B", b)
	}
	div, exp := int64(unit), 0
	for n := b / unit; n >= unit; n /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %ciB", float64(b)/float64(div), "KMGTPE"[exp])
}

func formatRemaining(rem time.Duration) string {
	if rem <= 0 {
		return ""
	}
	mins := int(rem.Minutes())
	if mins < 1 {
		return i18n.T("welcome.time.lessThanMin")
	}
	if mins < 60 {
		return i18n.Tf("welcome.time.minsLeft", map[string]any{"mins": mins})
	}
	hrs := mins / 60
	m := mins % 60
	return i18n.Tf("welcome.time.hoursMinsLeft", map[string]any{"hours": hrs, "mins": m})
}

func (w *WelcomeWindow) cardDivider(colors func() studio.Colors) {
	ui.Box().Style(s.Width(s.Fill), s.Padding(0, studio.CardPadX)).Children(func() {
		ui.Divider().Role(ui.RoleNone).Style(s.Dynamic(func() s.Attr {
			return s.Background(colors().Hairline)
		}))
	})
}

func effectiveScanProgress(src SourceItem) ScanProgressView {
	if src.ScanProgress != nil {
		p := *src.ScanProgress
		if p.Phase == "" {
			p.Phase = "scanning"
		}
		return p
	}
	return ScanProgressView{Phase: "scanning"}
}

func formatSidebarScanBadgeText(p ScanProgressView) string {
	if p.Phase == "scraping" {
		if p.ScrapeTotal > 0 {
			return fmt.Sprintf("%d/%d", p.ScrapeDone, p.ScrapeTotal)
		}
		return i18n.T("welcome.sources.statusScrapingShort")
	}
	if p.Visited > 0 {
		return fmt.Sprintf("%d", p.Visited)
	}
	return i18n.T("welcome.sources.statusScanningShort")
}

func sourceRowTooltip(item SourceItem) string {
	base := sourceKindBadgeLabel(item.Kind)
	if ep := strings.TrimSpace(item.Endpoint); ep != "" {
		base += " · " + ep
	}
	switch item.Status {
	case SourceScanning:
		return base + " · " + formatScanProgressText(effectiveScanProgress(item))
	case SourceError:
		errText := strings.TrimSpace(item.LastError)
		if errText == "" {
			errText = i18n.T("welcome.sources.statusError")
		}
		return base + " · " + errText
	default:
		return base
	}
}

func formatRelativeScanTime(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	d := time.Since(t)
	if d < time.Minute {
		return i18n.T("welcome.sources.lastScanJustNow")
	}
	if d < time.Hour {
		return i18n.Tf("welcome.sources.lastScanMinsAgo", map[string]any{"mins": int(d.Minutes())})
	}
	if d < 24*time.Hour {
		return i18n.Tf("welcome.sources.lastScanHoursAgo", map[string]any{"hours": int(d.Hours())})
	}
	return i18n.Tf("welcome.sources.lastScanDate", map[string]any{"date": t.Format("2006-01-02")})
}

func scrapeProgressPercent(p ScanProgressView) float32 {
	if p.ScrapeTotal <= 0 {
		return 0
	}
	pct := float32(p.ScrapeDone) / float32(p.ScrapeTotal) * 100
	if pct < 0 {
		pct = 0
	} else if pct > 100 {
		pct = 100
	}
	if p.ScrapeDone > 0 && pct < 3 {
		pct = 3
	}
	return pct
}

func (w *WelcomeWindow) watchSourceScan(sourceID string) {
	if sourceID == "" {
		return
	}
	src, ok := w.findSource(sourceID)
	w.scanWatchMu.Lock()
	defer w.scanWatchMu.Unlock()
	w.watchedScans[sourceID] = scanWatchEntry{
		startedAt:   time.Now(),
		prevScanAt:  src.LastScanAt,
		sawScanning: ok && src.Status == SourceScanning,
	}
	if ok {
		w.lastSourceStatus[sourceID] = src.Status
	}
	w.clearScanDoneLocked(sourceID)
}

func (w *WelcomeWindow) watchSourceScanIfScanning(sourceID string) {
	if sourceID == "" {
		return
	}
	if src, ok := w.findSource(sourceID); ok && src.Status == SourceScanning {
		w.watchSourceScan(sourceID)
	}
}

func (w *WelcomeWindow) clearSourceScanWatch(sourceID string) {
	w.scanWatchMu.Lock()
	delete(w.watchedScans, sourceID)
	w.scanWatchMu.Unlock()
}

func (w *WelcomeWindow) triggerRescanSource(sourceID string) {
	if w.deps.Sources == nil || sourceID == "" {
		return
	}
	if src, ok := w.findSource(sourceID); ok && src.Status == SourceScanning {
		w.watchSourceScan(sourceID)
		return
	}
	w.watchSourceScan(sourceID)
	if err := w.deps.Sources.RescanSource(sourceID); err != nil {
		w.clearSourceScanWatch(sourceID)
		return
	}
	w.Refresh()
}

func (w *WelcomeWindow) reconcileSourceStatuses() {
	srcs := w.sources()
	w.scanWatchMu.Lock()
	defer w.scanWatchMu.Unlock()

	seen := make(map[string]struct{}, len(srcs))
	for _, src := range srcs {
		seen[src.ID] = struct{}{}
		prev, hadPrev := w.lastSourceStatus[src.ID]
		w.lastSourceStatus[src.ID] = src.Status

		switch src.Status {
		case SourceScanning:
			if entry, watched := w.watchedScans[src.ID]; watched {
				entry.sawScanning = true
				w.watchedScans[src.ID] = entry
			} else if hadPrev && prev != SourceScanning {
				w.watchedScans[src.ID] = scanWatchEntry{
					startedAt:   time.Now(),
					prevScanAt:  src.LastScanAt,
					sawScanning: true,
				}
			}
			w.clearScanDoneLocked(src.ID)

		case SourceOnline:
			watch, watched := w.watchedScans[src.ID]
			transitionedFromScan := hadPrev && prev == SourceScanning
			fastFinished := watched && !src.LastScanAt.IsZero() && src.LastScanAt.After(watch.prevScanAt)
			if watched && (transitionedFromScan || watch.sawScanning || fastFinished) {
				delete(w.watchedScans, src.ID)
				w.recordScanDoneLocked(src.ID, src.ItemCount)
			}

		case SourceError:
			delete(w.watchedScans, src.ID)
			w.clearScanDoneLocked(src.ID)
		}
	}

	for id := range w.lastSourceStatus {
		if _, ok := seen[id]; !ok {
			delete(w.lastSourceStatus, id)
			delete(w.watchedScans, id)
			w.clearScanDoneLocked(id)
		}
	}
}

func (w *WelcomeWindow) recordScanDoneLocked(sourceID string, itemCount int) {
	w.clearScanDoneLocked(sourceID)
	w.scanDoneSeq++
	seq := w.scanDoneSeq
	w.recentScanDone[sourceID] = scanDoneNotice{
		itemCount: itemCount,
		doneAt:    time.Now(),
		seq:       seq,
	}
	dur := w.scanDoneDuration
	if dur <= 0 {
		dur = 5 * time.Second
	}
	w.scanDoneTimers[sourceID] = time.AfterFunc(dur, func() {
		w.scanWatchMu.Lock()
		cur, ok := w.recentScanDone[sourceID]
		if !ok || cur.seq != seq {
			w.scanWatchMu.Unlock()
			return
		}
		delete(w.recentScanDone, sourceID)
		delete(w.scanDoneTimers, sourceID)
		w.scanWatchMu.Unlock()
		w.Refresh()
	})
}

func (w *WelcomeWindow) clearScanDoneLocked(sourceID string) {
	delete(w.recentScanDone, sourceID)
	if t, ok := w.scanDoneTimers[sourceID]; ok {
		t.Stop()
		delete(w.scanDoneTimers, sourceID)
	}
}

func (w *WelcomeWindow) dismissScanDone(sourceID string) {
	w.scanWatchMu.Lock()
	w.clearScanDoneLocked(sourceID)
	w.scanWatchMu.Unlock()
	w.Refresh()
}

func (w *WelcomeWindow) scanDoneFor(sourceID string) (scanDoneNotice, bool) {
	w.scanWatchMu.Lock()
	defer w.scanWatchMu.Unlock()
	n, ok := w.recentScanDone[sourceID]
	return n, ok
}

func (w *WelcomeWindow) clearScanDoneTimers() {
	w.scanWatchMu.Lock()
	for id, t := range w.scanDoneTimers {
		t.Stop()
		delete(w.scanDoneTimers, id)
	}
	w.scanWatchMu.Unlock()
}

func (w *WelcomeWindow) activeScanProgress() (string, ScanProgressView, bool) {
	for _, src := range w.sources() {
		if src.Status == SourceScanning {
			return src.Name, effectiveScanProgress(src), true
		}
	}
	if w.deps.Library != nil {
		if prog, ok := w.deps.Library.ScrapeProgress(); ok {
			return "", prog, true
		}
	}
	return "", ScanProgressView{}, false
}

func formatScanProgressText(p ScanProgressView) string {
	if p.Phase == "scraping" {
		title := strings.TrimSpace(p.CurrentTitle)
		if p.ScrapeTotal > 0 {
			if title != "" {
				return i18n.Tf("welcome.progress.scrapingTitle", map[string]any{
					"done":  p.ScrapeDone,
					"total": p.ScrapeTotal,
					"title": title,
				})
			}
			return i18n.Tf("welcome.progress.scraping", map[string]any{
				"done":  p.ScrapeDone,
				"total": p.ScrapeTotal,
			})
		}
		if title != "" {
			return i18n.Tf("welcome.progress.scrapingTitleNoTotal", map[string]any{
				"title": title,
			})
		}
		return i18n.T("welcome.progress.scrapingGeneric")
	}
	if p.Visited > 0 || p.Updated > 0 {
		return i18n.Tf("welcome.progress.scanningStats", map[string]any{
			"visited": p.Visited,
			"updated": p.Updated,
		})
	}
	return i18n.T("welcome.progress.scanning")
}

func renderPulsingDot(size float32, colorFn func() s.Color) {
	pulse := ui.Loop(1200*time.Millisecond, ui.EaseInOut)
	ui.Box().
		Role(ui.RoleNone).
		Style(
			s.Width(size),
			s.Height(size),
			s.Radius(size/2),
			s.NoShrink(true),
			s.Dynamic(func() s.Attr {
				// Cosine wave over [0, 1]: starts at 1.0, smoothly pulses down to 0.35 at 0.5,
				// returns to 1.0 at 1.0 (and rests at 1.0 under reduced motion).
				wave := float32(0.5 + 0.5*math.Cos(2*math.Pi*float64(pulse.Get())))
				op := float32(0.35) + 0.65*wave
				return s.Of(
					s.Background(colorFn()),
					s.Opacity(op),
				)
			}),
		)
}

func renderIndeterminateBar(height float32, colors func() studio.Colors) {
	shimmer := ui.Loop(1400*time.Millisecond, ui.EaseInOut)
	ui.Box().
		Role(ui.RoleNone).
		Style(
			s.Position(s.Absolute),
			s.Top(0),
			s.Bottom(0),
			s.Height(height),
			s.Radius(height/2),
			s.Dynamic(func() s.Attr {
				t := shimmer.Get()
				sc := colors()
				if t >= 1 {
					return s.Of(
						s.Left(s.Percent(0)),
						s.Width(s.Percent(100)),
						s.Background(sc.Brand.Alpha(0.45)),
					)
				}
				return s.Of(
					s.Left(s.Percent(-35+135*t)),
					s.Width(s.Percent(35)),
					s.Background(sc.Brand),
				)
			}),
		)
}

func (w *WelcomeWindow) renderProgressBannerSlot(label string, query func() (string, ScanProgressView, bool), colors func() studio.Colors) {
	ui.Show(func() bool {
		_ = w.dataRev.Get()
		_, _, ok := query()
		return ok
	}, func() {
		studio.StudioCard(label, colors, s.Of(
			s.Padding(10, studio.CardPadX),
			s.Gap(8),
			ui.Animate(studio.OverlayTransition),
			s.Enter(s.Opacity(0), s.Y(-4)),
			s.Exit(s.Opacity(0), s.Y(-4)),
		), func() {
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.Start), s.Gap(8)).Children(func() {
				renderPulsingDot(6, func() s.Color { return colors().Brand })
				ui.Box().
					Role(ui.RoleNone).
					Style(
						s.Height(18),
						s.Padding(0, 6),
						s.Radius(9),
						s.Align(s.Center),
						s.Justify(s.Center),
						s.NoShrink(true),
						s.Dynamic(func() s.Attr {
							sc := colors()
							return s.Of(
								s.Background(sc.Brand.Alpha(0.14)),
								s.TextColor(sc.Brand),
							)
						}),
					).Children(func() {
					ui.Text(func() string {
						_ = w.dataRev.Get()
						_, p, ok := query()
						if ok && p.Phase == "scraping" {
							return i18n.T("welcome.sources.statusScrapingShort")
						}
						return i18n.T("welcome.sources.statusScanningShort")
					}).Style(
						s.FontSize(10.5),
						s.FontWeight(s.Semibold),
						s.SingleLine(true),
					)
				})
				ui.Text(func() string {
					_ = w.dataRev.Get()
					_, p, ok := query()
					if !ok {
						return ""
					}
					return formatScanProgressText(p)
				}).Style(
					s.Grow(1),
					s.MinWidth(0),
					s.FontSize(12.5),
					s.FontWeight(s.Medium),
					s.FontFeatures("tnum"),
					s.SingleLine(true),
					s.Ellipsis("…"),
					s.TextAlign(s.Start),
					s.Dynamic(func() s.Attr { return s.TextColor(colors().TextPrimary) }),
				)
				ui.Show(func() bool {
					_ = w.dataRev.Get()
					name, _, ok := query()
					return ok && name != ""
				}, func() {
					ui.Text(func() string {
						_ = w.dataRev.Get()
						name, _, _ := query()
						return name
					}).Style(
						s.FontSize(11.5),
						s.NoShrink(true),
						s.SingleLine(true),
						s.Dynamic(func() s.Attr { return s.TextColor(colors().TextMuted) }),
					)
				})
			})
			ui.Box().
				Role(ui.RoleNone).
				Label(label + " Bar").
				Style(
					s.Position(s.Relative),
					s.Width(s.Fill),
					s.Height(3),
					s.Radius(2),
					s.Overflow(s.Clip),
					s.Dynamic(func() s.Attr { return s.Background(colors().MutedBg) }),
				).Children(func() {
				ui.Show(func() bool {
					_ = w.dataRev.Get()
					_, p, ok := query()
					return ok && p.ScrapeTotal > 0
				}, func() {
					ui.Box().
						Role(ui.RoleNone).
						Style(
							s.Height(3),
							s.Radius(2),
							ui.Animate(studio.RowTransition),
							s.Dynamic(func() s.Attr {
								_ = w.dataRev.Get()
								_, p, _ := query()
								return s.Of(
									s.Width(s.Percent(scrapeProgressPercent(p))),
									s.Background(colors().Brand),
								)
							}),
						)
				}, func() {
					renderIndeterminateBar(3, colors)
				})
			})
		})
	})
}

func (w *WelcomeWindow) shouldShowTMDBSetupHint() (int, bool) {
	if w.deps.Library == nil || w.tmdbHintDismissed.Get() {
		return 0, false
	}
	st := w.deps.Library.ScraperStatus()
	if st.HasMovieSeriesScraper || st.PendingMovieSeries <= 0 {
		return 0, false
	}
	return st.PendingMovieSeries, true
}

func (w *WelcomeWindow) renderTMDBSetupHintSlot(label string, allow func() bool, colors func() studio.Colors) {
	ui.Show(func() bool {
		_ = w.dataRev.Get()
		if allow != nil && !allow() {
			return false
		}
		_, show := w.shouldShowTMDBSetupHint()
		return show
	}, func() {
		count := 0
		if w.deps.Library != nil {
			count = w.deps.Library.ScraperStatus().PendingMovieSeries
		}
		w.renderTMDBSetupHint(label, count, true, colors)
	})
}

func (w *WelcomeWindow) renderTMDBSetupHint(label string, pendingCount int, showDismiss bool, colors func() studio.Colors) {
	studio.StudioCard(label, colors, s.Of(
		s.Padding(12, studio.CardPadX),
		ui.Animate(studio.OverlayTransition),
		s.Enter(s.Opacity(0), s.Y(-4)),
		s.Exit(s.Opacity(0), s.Y(-4)),
		s.Dynamic(func() s.Attr {
			sc := colors()
			bgAlpha := float32(0.06)
			borderAlpha := float32(0.24)
			if sc.Dark {
				bgAlpha = 0.08
				borderAlpha = 0.26
			}
			return s.Of(
				s.Background(sc.Brand.Alpha(bgAlpha)),
				s.BorderColor(sc.Brand.Alpha(borderAlpha)),
			)
		}),
	), func() {
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.Start), s.Gap(12)).Children(func() {
			ui.Box().
				Role(ui.RoleNone).
				Style(
					s.Width(28),
					s.Height(28),
					s.Radius(8),
					s.Align(s.Center),
					s.Justify(s.Center),
					s.NoShrink(true),
					s.Dynamic(func() s.Attr {
						return s.Background(colors().Brand.Alpha(0.14))
					}),
				).Children(func() {
				welcomeLineIcon("sparkles", 15, 1.75, func(dark bool) s.Color {
					if dark {
						return studio.DarkColors.Brand
					}
					return studio.LightColors.Brand
				})
			})

			ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Align(s.Start), s.Gap(2)).Children(func() {
				titleStyle := s.Of(
					s.Width(s.Fill),
					s.FontSize(13),
					s.FontWeight(s.Semibold),
					s.TextAlign(s.Start),
					s.Dynamic(func() s.Attr { return s.TextColor(colors().TextPrimary) }),
				)
				if pendingCount > 0 {
					ui.Text(func() string {
						_ = w.dataRev.Get()
						n := pendingCount
						if w.deps.Library != nil {
							if live := w.deps.Library.ScraperStatus().PendingMovieSeries; live > 0 {
								n = live
							}
						}
						return i18n.Tf("welcome.tmdbHint.title", map[string]any{"count": n})
					}).Style(titleStyle)
				} else {
					ui.Text(i18n.T("welcome.tmdbHint.detailTitle")).Style(titleStyle)
				}
				ui.Text(i18n.T("welcome.tmdbHint.desc")).Style(
					s.Width(s.Fill),
					s.FontSize(12),
					s.LineHeight(1.4),
					s.TextAlign(s.Start),
					s.Dynamic(func() s.Attr { return s.TextColor(colors().TextSecondary) }),
				)
			})

			ui.Row().Style(s.Align(s.Center), s.Justify(s.Start), s.Gap(6), s.NoShrink(true)).Children(func() {
				ui.ButtonBase().
					Label(i18n.T("welcome.tmdbHint.action")).
					OnClick(func() {
						if w.deps.Actions.OpenSettingsWindow != nil {
							w.deps.Actions.OpenSettingsWindow("library")
						}
					}).
					Style(
						studio.PrimaryBtnStyle(colors),
						s.Height(28),
						s.MinHeight(28),
						s.Padding(0, 12),
						s.Align(s.Center),
						s.Justify(s.Center),
						s.NoShrink(true),
					).Children(func() {
					ui.Text(i18n.T("welcome.tmdbHint.action")).Style(
						s.FontSize(12),
						s.FontWeight(s.Medium),
						s.SingleLine(true),
					)
				})

				if showDismiss {
					ui.ButtonBase().
						Label(i18n.T("welcome.tmdbHint.dismiss")).
						Tooltip(i18n.T("welcome.tmdbHint.dismiss")).
						OnClick(func() { w.tmdbHintDismissed.Set(true) }).
						Style(
							s.Width(26),
							s.Height(26),
							s.Radius(7),
							s.Align(s.Center),
							s.Justify(s.Center),
							s.NoShrink(true),
							s.Cursor(s.CursorPointer),
							ui.Animate(studio.RowTransition),
							s.Dynamic(func() s.Attr {
								return s.Hover(s.Background(colors().HoverBg))
							}),
						).Children(func() {
						welcomeLineIcon("x", 13, 1.75, studio.SubtleIconColor)
					})
				}
			})
		})
	})
}

func (w *WelcomeWindow) sectionHeader(title string, count int, actionLabel string, onAction func(), colors func() studio.Colors) {
	ui.Row().
		Role(ui.RoleNone).
		Label("Section Header "+title).
		Style(
			s.Width(s.Fill),
			s.Align(s.Center),
			s.Justify(s.Start),
			s.Gap(8),
		).Children(func() {
		ui.Text(title).
			Role(ui.RoleNone).
			Label("Section Title " + title).
			Style(
				s.FontSize(13.5),
				s.FontWeight(s.Semibold),
				s.LetterSpacing(-0.1),
				s.SingleLine(true),
				s.TextAlign(s.Start),
				s.Dynamic(func() s.Attr { return s.TextColor(colors().TextPrimary) }),
			)
		if count > 0 {
			ui.Text(fmt.Sprintf("%d", count)).Style(
				s.FontSize(11.5),
				s.FontWeight(s.Medium),
				s.FontFeatures("tnum"),
				s.Dynamic(func() s.Attr { return s.TextColor(colors().TextMuted) }),
			)
		}
		ui.Box().Style(s.Grow(1))
		if actionLabel != "" && onAction != nil {
			ui.ButtonBase().
				Label(actionLabel + " " + title).
				OnClick(onAction).
				Style(
					s.Padding(3, 8),
					s.Radius(6),
					s.Align(s.Center),
					s.Justify(s.Center),
					s.Gap(3),
					s.Cursor(s.CursorPointer),
					ui.Animate(studio.RowTransition),
					s.Dynamic(func() s.Attr {
						sc := colors()
						return s.Of(
							s.TextColor(sc.TextSecondary),
							s.Hover(s.Background(sc.HoverBg), s.TextColor(sc.TextPrimary)),
						)
					}),
				).Children(func() {
				ui.Text(actionLabel).Style(s.FontSize(12), s.FontWeight(s.Medium), s.SingleLine(true))
				welcomeLineIcon("chevron-right", 12, 1.8, studio.SubtleIconColor)
			})
		}
	})
}
