package welcome

import (
	"container/list"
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
	MinWindowWidth      = 360
	MinWindowHeight     = 480

	PagePadX      float32 = studio.ContentPadX // 28 DIP uniform outer margin (top, right, bottom, left)
	PagePadTop    float32 = 0                  // Header owns the 28 DIP top margin + 16 DIP gap below controls
	PagePadBottom float32 = studio.ContentPadX // 28 DIP bottom scroll margin matching left/right/top
	HeaderBarGap  float32 = 16                 // Breathing room between header controls and page body
	HeaderRowH    float32 = 40                 // Uniform 40 DIP tvOS-ergonomic header row height (40px tab platter / 36px tactile pills)

	recentPosterWidth      = 360
	recentPosterMaxMemory  = 160
	recentPosterConcurrent = 3
)

var (
	// Non-linear critically-damped physics spring for Detail View entry (rapid effortless
	// launch with silky asymptotic settle; preserves velocity when interrupted by Esc/Back).
	detailStageTransition = &ui.Transition{
		Animation: ui.Animation{
			Spring: ui.SpringOptions{
				Duration: 380 * time.Millisecond,
				Bounce:   0,
			},
			Oklab: true,
		},
		ExitDuration: 180 * time.Millisecond,
		ExitEase:     ui.CubicBezier(0.32, 0.72, 0, 1),
		Opacity:      true,
		Pose:         true,
	}

	// Choreographed Detail Stage entrance when arriving from a card cover expansion:
	// glides in on Apple's fluid non-linear curve (0.32, 0.72, 0, 1) once the
	// expanding cover has opened past ~45%, so typography feels carried by the cover.
	detailStageAfterMorphTransition = &ui.Transition{
		Animation: ui.Animation{
			Duration: 360 * time.Millisecond,
			Delay:    110 * time.Millisecond,
			Ease:     ui.CubicBezier(0.32, 0.72, 0, 1),
			Oklab:    true,
		},
		ExitDuration: 180 * time.Millisecond,
		ExitEase:     ui.CubicBezier(0.32, 0.72, 0, 1),
		ExitDelay:    -1,
		Opacity:      true,
		Pose:         true,
	}

	// Non-linear depth recede/return for the underlying Home/Library browse plane.
	browseStageTransition = &ui.Transition{
		Animation: ui.Animation{
			Duration: 360 * time.Millisecond,
			Ease:     ui.CubicBezier(0.32, 0.72, 0, 1),
			Oklab:    true,
		},
		ExitDuration: 180 * time.Millisecond,
		ExitEase:     ui.CubicBezier(0.32, 0.72, 0, 1),
		ExitDelay:    -1,
		Opacity:      true,
		Pose:         true,
	}

	// Staggered non-linear glide for the floating Detail Back header bar.
	detailHeaderTransition = &ui.Transition{
		Animation: ui.Animation{
			Duration: 320 * time.Millisecond,
			Delay:    55 * time.Millisecond,
			Ease:     ui.CubicBezier(0.32, 0.72, 0, 1),
			Oklab:    true,
		},
		ExitDuration: 160 * time.Millisecond,
		ExitEase:     ui.CubicBezier(0.32, 0.72, 0, 1),
		ExitDelay:    -1,
		Opacity:      true,
		Pose:         true,
	}

	// Floating Back header reveal flowing on the same fluid non-linear curve as the cover.
	detailHeaderAfterMorphTransition = &ui.Transition{
		Animation: ui.Animation{
			Duration: 320 * time.Millisecond,
			Delay:    100 * time.Millisecond,
			Ease:     ui.CubicBezier(0.32, 0.72, 0, 1),
			Oklab:    true,
		},
		ExitDuration: 160 * time.Millisecond,
		ExitEase:     ui.CubicBezier(0.32, 0.72, 0, 1),
		ExitDelay:    -1,
		Opacity:      true,
		Pose:         true,
	}

	// Continuous cinema artwork crossfade & gentle zoom-settle on the full-window cover backdrop.
	backdropStageTransition = &ui.Transition{
		Animation: ui.Animation{
			Duration: 420 * time.Millisecond,
			Ease:     ui.CubicBezier(0.32, 0.72, 0, 1),
			Oklab:    true,
		},
		ExitDuration: 220 * time.Millisecond,
		ExitEase:     ui.CubicBezier(0.32, 0.72, 0, 1),
		Opacity:      true,
		Pose:         true,
	}
)

type heroCoverMatch struct{ tag string }
type heroTitleMatch struct{ mediaID string }

type backdropArtTarget struct {
	artKey   string
	histURL  string
	histName string
	histNet  bool
}

// heroCoverMatchTransition drives an in-layer shared-element cover expansion on
// Apple's signature fluid non-linear curve CubicBezier(0.32, 0.72, 0, 1) — smooth
// acceleration out of the card slot without a harsh first-frame jump, followed by
// a long silky deceleration into the full-width 620 DIP cover stage.
func heroCoverMatchTransition(tag string) *ui.Transition {
	return &ui.Transition{
		Animation: ui.Animation{
			Duration: 420 * time.Millisecond,
			Ease:     ui.CubicBezier(0.32, 0.72, 0, 1),
			Oklab:    true,
		},
		ExitDuration: 200 * time.Millisecond,
		ExitEase:     ui.CubicBezier(0.32, 0.72, 0, 1),
		Match:        heroCoverMatch{tag: tag},
		Opacity:      true,
		Size:         true,
		Position:     true,
	}
}

// heroTitleMatchTransition glides the Home Hero title seamlessly into the Detail Hero title.
func heroTitleMatchTransition(mediaID string) *ui.Transition {
	return &ui.Transition{
		Animation: ui.Animation{
			Spring: ui.SpringOptions{
				Duration: 440 * time.Millisecond,
				Bounce:   0,
			},
			Oklab: true,
		},
		Match:        heroTitleMatch{mediaID: mediaID},
		Fly:          true,
		ScaleContent: true,
		Opacity:      true,
		Pose:         true,
		Position:     true,
	}
}

type posterCacheEntry struct {
	bmp    *ui.Bitmap
	failed bool
	lruEl  *list.Element
}

type inFlightBitmapWaiter struct {
	ctx  context.Context
	done func(*ui.Bitmap)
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

func (p *uiPoster) postIfBound(fn func()) bool {
	p.mu.RLock()
	post := p.fn
	p.mu.RUnlock()
	if post != nil {
		post(fn)
		return true
	}
	return false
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
	posterLRU  *list.List
	posterCap  int
	inFlight   map[string][]inFlightBitmapWaiter
	posterSem  chan struct{}

	libCache libraryQueryCache

	poster      uiPoster
	pageScrolls map[string]*ui.ScrollState

	selectedNav            *ui.Signal[string]
	searchQuery            *ui.Signal[string]
	detailID               *ui.Signal[string]
	detailCoverTag         *ui.Signal[string]
	detailSeason           *ui.Signal[int]
	detailVersion          *ui.Signal[string]
	detailOverviewExpanded *ui.Signal[bool]
	spotlightIdx           *ui.Signal[int]
	recentsFilter          *ui.Signal[RecentsFilter]
	libraryCategory        *ui.Signal[LibraryCategory]
	libraryGenre           *ui.Signal[string]
	librarySort            *ui.Signal[LibrarySort]
	libraryFilter          *ui.Signal[LibraryFilter]
	downloadsFilter        *ui.Signal[DownloadsFilter]
	browserSourceID        *ui.Signal[string]
	browserPath            *ui.Signal[string]
	browserEntries         *ui.Signal[[]BrowserEntry]
	browserLoading         *ui.Signal[bool]
	browserError           *ui.Signal[string]
	quickOpenDismissed     *ui.Signal[bool]
	tmdbHintDismissed      *ui.Signal[bool]
	defaultPlayerChecked   *ui.Signal[bool]
	defaultPlayerIsDefault *ui.Signal[bool]
	defaultPlayerDismissed *ui.Signal[bool]
	defaultPlayerBusy      *ui.Signal[bool]
	defaultPlayerFeedback  *ui.Signal[string]
	defaultPlayerTone      *ui.Signal[string]
	defaultPlayerCheckSeq  atomic.Uint64
	defaultPlayerTimerMu   sync.Mutex
	defaultPlayerHideTimer *time.Timer
	dragOver               *ui.Signal[bool]
	dataRev                *ui.Signal[uint64]
	pluginRev              *ui.Signal[uint64]
	pluginRouteStack       *ui.Signal[[]string]
	statusBanner           *ui.Signal[string]

	sourceModalOpen *ui.Signal[bool]
	sourceForm      *sourceFormState
	aboutState      *welcomeAboutState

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
	if deps.Actions.OpenAboutWindow == nil {
		deps.Actions.OpenAboutWindow = deps.AppActions.OpenAboutWindow
	}
	if deps.Actions.RevealFile == nil {
		deps.Actions.RevealFile = deps.AppActions.ShowExternalFile
	}

	defaultPlayerDismissed := false
	if deps.Config != nil {
		defaultPlayerDismissed = deps.Config.Bool(config.KeyDismissDefaultPlayerPrompt)
	}

	w := &WelcomeWindow{
		deps:                   deps,
		ff:                     deps.FFmpeg,
		thumbCache:             deps.ThumbCache,
		posters:                make(map[string]posterCacheEntry),
		posterLRU:              list.New(),
		posterCap:              recentPosterMaxMemory,
		inFlight:               make(map[string][]inFlightBitmapWaiter),
		posterSem:              make(chan struct{}, recentPosterConcurrent),
		libCache:               newLibraryQueryCache(),
		pageScrolls:            make(map[string]*ui.ScrollState),
		selectedNav:            ui.NewSignal(NavHome),
		searchQuery:            ui.NewSignal(""),
		detailID:               ui.NewSignal(""),
		detailCoverTag:         ui.NewSignal(""),
		detailSeason:           ui.NewSignal(1),
		detailVersion:          ui.NewSignal(""),
		detailOverviewExpanded: ui.NewSignal(false),
		spotlightIdx:           ui.NewSignal(0),
		recentsFilter:          ui.NewSignal(RecentsAll),
		libraryCategory:        ui.NewSignal(CategoryAll),
		libraryGenre:           ui.NewSignal(""),
		librarySort:            ui.NewSignal(SortRecentlyAdded),
		libraryFilter:          ui.NewSignal(FilterAll),
		downloadsFilter:        ui.NewSignal(DownloadsFilterAll),
		browserSourceID:        ui.NewSignal(""),
		browserPath:            ui.NewSignal(""),
		browserEntries:         ui.NewSignalFunc([]BrowserEntry(nil), nil),
		browserLoading:         ui.NewSignal(false),
		browserError:           ui.NewSignal(""),
		quickOpenDismissed:     ui.NewSignal(false),
		tmdbHintDismissed:      ui.NewSignal(false),
		defaultPlayerChecked:   ui.NewSignal(false),
		defaultPlayerIsDefault: ui.NewSignal(false),
		defaultPlayerDismissed: ui.NewSignal(defaultPlayerDismissed),
		defaultPlayerBusy:      ui.NewSignal(false),
		defaultPlayerFeedback:  ui.NewSignal(""),
		defaultPlayerTone:      ui.NewSignal(""),
		dragOver:               ui.NewSignal(false),
		dataRev:                ui.NewSignal(uint64(1)),
		pluginRev:              ui.NewSignal(uint64(1)),
		pluginRouteStack:       ui.NewSignalFunc([]string(nil), slices.Equal),
		statusBanner:           ui.NewSignal(""),
		sourceModalOpen:        ui.NewSignal(false),
		sourceForm:             newSourceFormState(),
		aboutState:             newWelcomeAboutState(),
		rematchOpen:            ui.NewSignal(false),
		rematchMediaID:         ui.NewSignal(""),
		rematchQuery:           ui.NewSignal(""),
		rematchLock:            ui.NewSignal(true),
		rematchLoading:         ui.NewSignal(false),
		rematchApplying:        ui.NewSignal(""),
		rematchNoScrapers:      ui.NewSignal(false),
		rematchError:           ui.NewSignal(""),
		rematchSearched:        ui.NewSignal(false),
		rematchCandidates:      ui.NewSignalFunc([]RematchCandidate(nil), nil),
		watchedScans:           make(map[string]scanWatchEntry),
		lastSourceStatus:       make(map[string]SourceStatus),
		recentScanDone:         make(map[string]scanDoneNotice),
		scanDoneTimers:         make(map[string]*time.Timer),
		scanDoneDuration:       5 * time.Second,
	}
	for _, id := range []string{
		NavHome, NavRecents, NavAllMedia, NavMovies, NavSeries, NavVideos, NavFavorites, NavSources, NavDownloads, NavAbout,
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
	w.libCache.invalidate()
	w.reconcileSourceStatuses()
	w.refreshDefaultPlayerStatus()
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
		Title:                i18n.T("welcome.windowTitle"),
		Width:                DefaultWindowWidth,
		Height:               DefaultWindowHeight,
		MinWidth:             MinWindowWidth,
		MinHeight:            MinWindowHeight,
		TitleBarStyle:        mygo.TitleBarHiddenInset,
		TrafficLightPosition: &mygo.Point{X: 14, Y: 10},
		StateKey:             "beeplayer.welcome",
		Content:              ui.View(w.View()),
	})
	w.mu.Lock()
	w.win = win
	w.mu.Unlock()

	win.OnClosed(func() {
		w.clearScanDoneTimers()
		w.clearDefaultPlayerTimer()
		w.sourceForm.cancelMediaAuth()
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
	w.clearScanDoneTimers()
	w.clearDefaultPlayerTimer()
	w.sourceForm.cancelMediaAuth()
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
// Legacy category nav IDs (NavRecents, NavMovies, NavSeries, NavVideos, NavFavorites)
// route to the unified Media Library view with the corresponding in-page category selected.
func (w *WelcomeWindow) SelectNav(navID string) {
	if navID == "" {
		navID = NavHome
	}
	if route, ok := ParsePluginNavID(navID); ok {
		w.NavigatePluginRoute(route)
		return
	}
	switch navID {
	case NavAllMedia:
		if w.libraryCategory.Peek() == CategoryRecents {
			w.libraryCategory.Set(CategoryAll)
		}
	case NavRecents:
		w.libraryCategory.Set(CategoryRecents)
		navID = NavAllMedia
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
	w.openDetailFrom(mediaID, "")
}

// openDetailFrom opens Detail View with an optional stable shared-element cover tag
// identifying the clicked card so its cover smoothly expands into the Detail backdrop
// and folds back into that exact card on Back/Esc.
func (w *WelcomeWindow) openDetailFrom(mediaID, coverTag string) {
	if mediaID == "" {
		return
	}
	w.detailCoverTag.Set(coverTag)
	w.detailID.Set(mediaID)
	w.detailOverviewExpanded.Set(false)
	w.closeRematchDialog()
	if w.deps.Library != nil {
		if det, ok := w.deps.Library.GetDetail(mediaID); ok && det != nil {
			if len(det.Seasons) > 0 {
				if ep, ok := detailSmartTargetEpisode(det); ok {
					w.detailSeason.Set(ep.SeasonNum)
				} else {
					w.detailSeason.Set(det.Seasons[0].Number)
				}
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
		w.refreshDefaultPlayerStatus()
		w.bindPluginSubscriptions()
		viewCtx, viewCancel := context.WithCancel(context.Background())
		ui.OnCleanup(func() {
			viewCancel()
			w.clearScanDoneTimers()
			w.clearDefaultPlayerTimer()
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
		focusHeaderSearch := func() {
			if w.isStudioModePeek() {
				return
			}
			if w.detailID.Peek() != "" {
				w.PopDetail()
			}
			if nav := w.selectedNav.Peek(); nav != "" && nav != NavHome && strings.TrimSpace(w.searchQuery.Peek()) == "" {
				w.selectedNav.Set(NavHome)
			}
			if searchInput != nil {
				searchInput.Focus()
			} else if c != nil {
				c.Post(func() {
					if searchInput != nil {
						searchInput.Focus()
					}
				})
			}
		}

		// Global Welcome keyboard shortcuts.
		ui.Shortcut(ui.Cmd, ui.KeyK, focusHeaderSearch)
		ui.Shortcut(ui.Cmd, ui.KeyF, focusHeaderSearch)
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
				s.Align(s.Stretch),
				s.Dynamic(func() s.Attr {
					sc := colors()
					dir := s.Horizontal
					if isCompactLayout() {
						dir = s.Vertical
					}
					return s.Of(
						s.Direction(dir),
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
				// Cinema Mode: VidBee desktop 80 DIP icon-rail sidebar + Media Library views.
				ui.Show(func() bool { return !w.isStudioModeTracked() }, func() {
					isImmersiveDetail := func() bool {
						return strings.TrimSpace(w.searchQuery.Get()) == "" && w.detailID.Get() != ""
					}
					isImmersiveHome := func() bool {
						if strings.TrimSpace(w.searchQuery.Get()) != "" || w.detailID.Get() != "" {
							return false
						}
						nav := w.selectedNav.Get()
						if nav != "" && nav != NavHome {
							return false
						}
						return w.hasHomeSpotlight()
					}
					isImmersiveAny := func() bool {
						return isImmersiveDetail() || isImmersiveHome()
					}

					// Full-Window Cinema Cover Backdrop spanning X=0..W with crisp original cover art
					// fading smoothly into the active Light/Dark theme canvas (zero blur).
					ui.Show(isImmersiveAny, func() {
						w.renderFullWindowBackdrop(viewCtx, isImmersiveHome, isImmersiveDetail, colors)
					})

					// Persistent 80 DIP icon-rail sidebar on desktop (>= 680 DIP); replaced by Cupertino bottom bar in compact mode.
					ui.Show(func() bool { return !isCompactLayout() }, func() {
						w.renderWelcomeSidebarRail(titleBar, colors, isImmersiveAny)
					})

					// Content Canvas (ZIndex 2): Primary Browse Plane (Home / Library / Sources / Downloads / Search).
					// Placed below the ZIndex 3 Detail Cover Morph Layer so clicked poster cards expand cleanly
					// above the receding browse grid without ever occluding Detail typography (ZIndex 4) or Sidebar/BottomNav (ZIndex 5).
					ui.Box().Style(
						s.Position(s.Relative),
						s.ZIndex(2),
						s.Grow(1),
						s.MinWidth(0),
						s.MinHeight(0),
						s.Overflow(s.Clip),
						s.Dynamic(func() s.Attr {
							bg := colors().Canvas
							if isImmersiveAny() {
								bg = s.Transparent
							}
							if isCompactLayout() {
								return s.Of(s.Width(s.Fill), s.Background(bg))
							}
							return s.Of(s.Height(s.Fill), s.Background(bg))
						}),
					).Children(func() {
						// Layer 1: Primary Browse Plane
						ui.Show(func() bool { return !isImmersiveDetail() }, func() {
							ui.Column().
								Role(ui.RoleNone).
								Label("Welcome Browse Stage").
								Style(
									s.Position(s.Absolute),
									s.Insets(0),
									s.ZIndex(1),
									ui.Animate(browseStageTransition),
									s.Enter(s.Opacity(0), s.Y(-14)),
									s.Exit(s.Opacity(0), s.Y(-14)),
								).Children(func() {
								// Persistent single-row minimalist header bar (adapts between solid canvas and
								// floating chrome over immersive Home Hero Stage; search pill stays mounted
								// across Home <-> Search Results so typing never loses focus).
								w.renderHeaderBar(titleBar, colors, isImmersiveHome, func(inp *ui.TextInputElement) {
									searchInput = inp
								})

								ui.Dynamic(func() {
									// Read dataRev inside the outer dynamic switch only for search results;
									// individual views subscribe cleanly to dataRev as needed.
									q := strings.TrimSpace(w.searchQuery.Get())
									if q != "" {
										w.renderSearchResultsView(viewCtx, q, colors)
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
									case NavAllMedia, NavRecents, NavMovies, NavSeries, NavVideos, NavFavorites:
										w.renderLibraryGridView(viewCtx, colors)
									case NavSources:
										w.renderSourcesView(viewCtx, colors)
									case NavDownloads:
										w.renderDownloadsView(viewCtx, colors)
									case NavAbout:
										w.renderAboutView(viewCtx, colors)
									default:
										w.renderHomeView(viewCtx, colors)
									}
								})
							})
						})
					})

					// Compact/phone Cupertino + Kubai bottom 5-item navigation bar (< 680 DIP).
					ui.Show(isCompactLayout, func() {
						w.renderWelcomeBottomNavBar(colors, isImmersiveAny)
					})

					// ZIndex 3: Shared-Element Detail Cover Expansion Layer (above receding Browse Plane ZIndex 2,
					// below Detail Typography ZIndex 4 and persistent Sidebar Rail / Bottom Nav ZIndex 5).
					w.renderDetailCoverMorphLayer(viewCtx, isImmersiveDetail, colors)

					// ZIndex 4: Video Detail Stage (direct child of ui.Show so Enter/Exit animations always fire).
					// Positioned above the ZIndex 3 Detail Cover Expansion Layer and below the ZIndex 5 Sidebar Rail.
					ui.Show(isImmersiveDetail, func() {
						stageTr := detailStageTransition
						enterY := float32(36)
						if w.detailCoverTag.Peek() != "" {
							stageTr = detailStageAfterMorphTransition
							enterY = 26
						}
						ui.Column().
							Role(ui.RoleNone).
							Label("Welcome Detail Stage").
							Style(
								s.Position(s.Absolute),
								s.Top(0),
								s.Right(0),
								s.ZIndex(4),
								s.Overflow(s.Clip),
								ui.Animate(stageTr),
								s.Enter(s.Opacity(0), s.Y(enterY)),
								s.Exit(s.Opacity(0), s.Y(16)),
								s.Dynamic(func() s.Attr {
									return s.Of(
										s.Left(currentRailWidth()),
										s.Bottom(bottomNavTotalHeight()),
									)
								}),
							).Children(func() {
							ui.Dynamic(func() {
								if did := w.detailID.Get(); did != "" {
									w.renderDetailView(viewCtx, did, colors)
								}
							})
						})
					})

					// ZIndex 12: Staggered floating translucent Back header over Detail Hero Stage.
					ui.Show(isImmersiveDetail, func() {
						w.renderDetailFloatingHeader(titleBar, colors)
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

var tvTabPillSpring = ui.Animation{
	Spring: ui.SpringOptions{
		Duration: 220 * time.Millisecond,
		Bounce:   0.06,
	},
	Oklab: true,
}

type tvTabOption struct {
	id    string
	label string
}

// renderTVSlidingTabBar renders a tvOS HIG floating capsule tab bar with a
// spring-animated sliding active pill (X + Width animate smoothly on switch)
// and zero focus blue border artifacts.
func renderTVSlidingTabBar(
	label string,
	options []tvTabOption,
	activeID func() string,
	onSelect func(id string),
	colors func() studio.Colors,
) {
	renderPlatter := func(compact bool) {
		pillX := ui.NewAnimated(float32(0), tvTabPillSpring)
		pillW := ui.NewAnimated(float32(0), tvTabPillSpring)
		placed := ui.NewSignal(false)
		tabEls := make(map[string]ui.Element, len(options))

		platterStyle := tvTabBarPlatterStyle(colors)
		if compact {
			platterStyle = s.Of(platterStyle, s.Margin(0))
		}
		platter := ui.Row().
			Role(ui.RoleNone).
			Label(label).
			Style(
				s.Position(s.Relative),
				platterStyle,
			)

		syncPill := func(id string, animate bool) bool {
			if !platter.Valid() {
				return false
			}
			el, ok := tabEls[id]
			if !ok || !el.Valid() {
				return false
			}
			pr, er := platter.Bounds(), el.Bounds()
			if pr.W <= 0 || er.W <= 0 {
				return false
			}
			// Position relative to the platter's inner content box (accounting for 1 DIP border).
			relX := er.X - (pr.X + 1)
			if relX < 0 {
				relX = 0
			}
			if animate && placed.Peek() {
				pillX.Set(relX)
				pillW.Set(er.W)
			} else {
				pillX.Jump(relX)
				pillW.Jump(er.W)
			}
			if !placed.Peek() {
				placed.Set(true)
			}
			return true
		}

		platterSize := platter.Size()
		ui.Watch(platterSize.Get, func(_, _ ui.Size) {
			syncPill(ui.Untrack(activeID), false)
		})
		ui.Watch(activeID, func(cur, prev string) {
			if cur == prev {
				return
			}
			syncPill(cur, true)
		})

		platter.Children(func() {
			// Layer 0: Spring-animated sliding active pill behind the tab labels.
			ui.Show(placed.Get, func() {
				ui.Box().
					Role(ui.RoleNone).
					Label(label+" Active Pill").
					PassThrough(true).
					Style(
						s.Position(s.Absolute),
						s.Top(3),
						s.Left(0),
						s.Height(30),
						s.Radius(15),
						s.ZIndex(0),
						s.Dynamic(func() s.Attr {
							sc := colors()
							return s.Of(
								s.X(pillX.Get()),
								s.Width(pillW.Get()),
								s.Background(sc.PrimaryBg),
								s.Shadow(s.BoxShadow{Y: 2, Blur: 8, Color: sc.Shadow}),
							)
						}),
					)
			})

			// Layer 1: Interactive tab buttons.
			padH := float32(14)
			if compact {
				padH = 12
			}
			for _, opt := range options {
				o := opt
				isActive := func() bool { return activeID() == o.id }
				btn := ui.ButtonBase().
					Label(o.label).
					OnClick(func() {
						if onSelect != nil {
							onSelect(o.id)
						}
					}).
					Style(
						s.Position(s.Relative),
						s.ZIndex(1),
						s.Height(30),
						s.MinHeight(30),
						s.Padding(0, padH),
						s.Radius(15),
						s.Align(s.Center),
						s.Justify(s.Center),
						s.NoShrink(true),
						s.Cursor(s.CursorPointer),
						ui.Animate(studio.NavTransition),
						s.Dynamic(func() s.Attr {
							sc := colors()
							if isActive() {
								// Fallback solid background only on frame 0 before pill bounds are measured.
								if !placed.Get() {
									return s.Of(
										s.Background(sc.PrimaryBg),
										s.TextColor(sc.PrimaryText),
										s.Shadow(s.BoxShadow{Y: 2, Blur: 8, Color: sc.Shadow}),
									)
								}
								return s.Of(
									s.Background(s.Transparent),
									s.TextColor(sc.PrimaryText),
								)
							}
							return s.Of(
								s.Background(s.Transparent),
								s.TextColor(sc.TextSecondary),
								s.Hover(s.Background(sc.HoverBg), s.TextColor(sc.TextPrimary)),
								s.Focused(s.TextColor(sc.TextPrimary)),
							)
						}),
					)
				btn.Children(func() {
					ui.Text(o.label).
						Role(ui.RoleNone).
						Style(
							s.FontSize(13),
							s.SingleLine(true),
							s.Dynamic(func() s.Attr {
								if isActive() {
									return s.FontWeight(s.Semibold)
								}
								return s.FontWeight(s.Medium)
							}),
						)
				})
				tabEls[o.id] = btn
			}
		})
	}

	ui.Show(isCompactLayout, func() {
		ui.Box().
			Role(ui.RoleNone).
			Scrollbars(false).
			Style(
				s.Width(s.Fill),
				s.MinWidth(0),
				s.Overflow(s.ScrollX),
			).Children(func() {
			renderPlatter(true)
		})
	}, func() {
		renderPlatter(false)
	})
}

// tvTabBarPlatterStyle styles a tvOS HIG floating capsule tab bar container
// that clearly elevates primary page categories above secondary filters and content.
// A -4 DIP optical left margin offsets the platter's 1 DIP border + 3 DIP padding
// so the bright active pill inside aligns dead-flush with the 28 DIP content rail.
func tvTabBarPlatterStyle(colors func() studio.Colors) s.Attr {
	return s.Of(
		s.Height(38),
		s.Padding(3),
		s.Margin(0, 0, 0, -4),
		s.Gap(2),
		s.Radius(19),
		s.BorderWidth(1),
		s.Align(s.Center),
		s.NoShrink(true),
		s.Dynamic(func() s.Attr {
			sc := colors()
			if sc.Dark {
				return s.Of(
					s.Background(s.RGBA(255, 255, 255, 0.065)),
					s.BorderColor(s.RGBA(255, 255, 255, 0.09)),
				)
			}
			return s.Of(
				s.Background(s.RGBA(15, 23, 42, 0.055)),
				s.BorderColor(s.RGBA(15, 23, 42, 0.075)),
			)
		}),
	)
}

// tvTabBarItemStyle styles an individual primary tab inside the tvOS capsule platter.
func tvTabBarItemStyle(colors func() studio.Colors, active func() bool) s.Attr {
	return s.Of(
		s.Height(30),
		s.MinHeight(30),
		s.Padding(0, 14),
		s.Radius(15),
		s.Align(s.Center),
		s.Justify(s.Center),
		s.Gap(5),
		s.NoShrink(true),
		s.Cursor(s.CursorPointer),
		ui.Animate(studio.NavTransition),
		s.Dynamic(func() s.Attr {
			sc := colors()
			if active != nil && active() {
				return s.Of(
					s.Background(sc.PrimaryBg),
					s.TextColor(sc.PrimaryText),
					s.Shadow(s.BoxShadow{Y: 2, Blur: 8, Color: sc.Shadow}),
				)
			}
			return s.Of(
				s.Background(s.Transparent),
				s.TextColor(sc.TextSecondary),
				s.Hover(s.Background(sc.HoverBg), s.TextColor(sc.TextPrimary)),
				s.Focused(s.TextColor(sc.TextPrimary)),
			)
		}),
	)
}

// tvSecondaryChipStyle styles subordinate Tier-3 filter chips (genre strip / recents scope)
// so they never visually compete with the bold Tier-1 tvOS capsule tab bar.
func tvSecondaryChipStyle(colors func() studio.Colors, active func() bool) s.Attr {
	return s.Of(
		s.Height(28),
		s.MinHeight(28),
		s.Padding(0, 11),
		s.Radius(14),
		s.Align(s.Center),
		s.Justify(s.Center),
		s.NoShrink(true),
		s.Cursor(s.CursorPointer),
		ui.Animate(studio.NavTransition),
		s.Dynamic(func() s.Attr {
			sc := colors()
			if active != nil && active() {
				return s.Of(
					s.Background(sc.MutedBg),
					s.TextColor(sc.TextPrimary),
				)
			}
			return s.Of(
				s.Background(s.Transparent),
				s.TextColor(sc.TextSecondary),
				s.Hover(s.Background(sc.HoverBg), s.TextColor(sc.TextPrimary)),
			)
		}),
	)
}

// tvFilterSelectStyle styles a clearly visible, tactile tvOS-grade pill Select control
// with leading icon padding, clear surface contrast, and active-filter tint.
func tvFilterSelectStyle(colors func() studio.Colors, active func() bool) s.Attr {
	return s.Of(
		s.Height(36),
		s.MinHeight(36),
		s.Padding(0, 12, 0, 32),
		s.Radius(18),
		s.BorderWidth(1),
		s.FontSize(12.5),
		s.FontWeight(s.Medium),
		s.Cursor(s.CursorPointer),
		ui.Animate(studio.RowTransition),
		s.Dynamic(func() s.Attr {
			sc := colors()
			if active != nil && active() {
				return s.Of(
					s.Background(sc.Brand.Alpha(0.15)),
					s.BorderColor(sc.Brand.Alpha(0.45)),
					s.TextColor(sc.Brand),
					s.Hover(s.Background(sc.Brand.Alpha(0.22)), s.BorderColor(sc.Brand.Alpha(0.65))),
				)
			}
			return s.Of(
				s.Background(sc.CardBg),
				s.BorderColor(sc.CardBorder),
				s.TextColor(sc.TextPrimary),
				s.Shadow(s.BoxShadow{Y: 1, Blur: 3, Color: sc.Shadow}),
				s.Hover(s.Background(sc.RaisedHover), s.BorderColor(sc.WellHoverBorder)),
			)
		}),
	)
}

// tvTactileIconBtnStyle styles a 36x36 circular tactile toolbar button matching the
// visual weight of tvOS filter/sort pills without harsh focus ring borders.
func tvTactileIconBtnStyle(colors func() studio.Colors) s.Attr {
	return s.Of(
		s.Width(36),
		s.Height(36),
		s.Radius(18),
		s.BorderWidth(1),
		s.Align(s.Center),
		s.Justify(s.Center),
		s.NoShrink(true),
		s.Cursor(s.CursorPointer),
		ui.Animate(studio.RowTransition),
		s.Dynamic(func() s.Attr {
			sc := colors()
			return s.Of(
				s.Background(sc.CardBg),
				s.BorderColor(sc.CardBorder),
				s.TextColor(sc.TextPrimary),
				s.Shadow(s.BoxShadow{Y: 1, Blur: 3, Color: sc.Shadow}),
				s.Hover(s.Background(sc.RaisedHover), s.BorderColor(sc.WellHoverBorder)),
			)
		}),
	)
}

func minimalHeaderPillStyle(colors func() studio.Colors, active func() bool) s.Attr {
	return tvTabBarItemStyle(colors, active)
}

func minimalHeaderIconBtnStyle(colors func() studio.Colors, immersive func() bool) s.Attr {
	return s.Of(
		s.Width(36),
		s.Height(36),
		s.Radius(18),
		s.Align(s.Center),
		s.Justify(s.Center),
		s.NoShrink(true),
		s.Cursor(s.CursorPointer),
		ui.Animate(studio.RowTransition),
		s.Dynamic(func() s.Attr {
			sc := colors()
			if immersive != nil && immersive() {
				if sc.Dark {
					return s.Of(
						s.Background(s.RGBA(255, 255, 255, 0.12)),
						s.TextColor(s.RGBA(255, 255, 255, 0.90)),
						s.Hover(s.Background(s.RGBA(255, 255, 255, 0.22))),
						s.Focused(s.Background(s.RGBA(255, 255, 255, 0.26)), s.Scale(1.05)),
					)
				}
				return s.Of(
					s.Background(s.RGBA(255, 255, 255, 0.84)),
					s.TextColor(s.Hex("#111827")),
					s.Shadow(s.BoxShadow{Y: 1, Blur: 6, Color: s.RGBA(15, 23, 42, 0.08)}),
					s.Hover(s.Background(s.Hex("#FFFFFF"))),
					s.Focused(s.Background(s.Hex("#FFFFFF")), s.Scale(1.05)),
				)
			}
			return s.Of(
				s.Background(s.Transparent),
				s.TextColor(sc.TextSecondary),
				s.Hover(s.Background(sc.HoverBg), s.TextColor(sc.TextPrimary)),
				s.Focused(s.Background(sc.HoverBg), s.TextColor(sc.TextPrimary), s.Scale(1.05)),
			)
		}),
	)
}

func minimalGhostSelectStyle(colors func() studio.Colors) s.Attr {
	return s.Of(
		s.Height(28),
		s.MinHeight(28),
		s.Padding(0, 8),
		s.Radius(8),
		s.BorderWidth(0),
		s.FontSize(12),
		s.FontWeight(s.Medium),
		s.Cursor(s.CursorPointer),
		ui.Animate(studio.RowTransition),
		s.Dynamic(func() s.Attr {
			sc := colors()
			return s.Of(
				s.Background(s.Transparent),
				s.BorderColor(s.Transparent),
				s.TextColor(sc.TextSecondary),
				s.Hover(s.Background(sc.HoverBg), s.TextColor(sc.TextPrimary)),
			)
		}),
	)
}

func minimalPopoverPanelStyle(colors func() studio.Colors, width float32) s.Attr {
	return s.Of(
		s.Width(width),
		s.Padding(5),
		s.Radius(12),
		s.BorderWidth(1),
		ui.Animate(studio.OverlayTransition),
		s.Enter(s.Opacity(0), s.Y(-4), s.Scale(0.97)),
		s.Exit(s.Opacity(0), s.Y(-4), s.Scale(0.97)),
		s.Dynamic(func() s.Attr {
			sc := colors()
			return s.Of(
				s.Background(sc.CardBg),
				s.BorderColor(sc.CardBorder),
				s.Shadow(s.BoxShadow{Y: 10, Blur: 28, Color: sc.Shadow}),
			)
		}),
	)
}

func minimalPopoverItemStyle(colors func() studio.Colors, danger bool) s.Attr {
	return s.Of(
		s.Width(s.Fill),
		s.Height(30),
		s.Padding(0, 10),
		s.Radius(7),
		s.Align(s.Center),
		s.Justify(s.Start),
		s.Gap(8),
		s.Cursor(s.CursorPointer),
		ui.Animate(studio.RowTransition),
		s.Dynamic(func() s.Attr {
			sc := colors()
			if danger {
				return s.Of(
					s.Background(s.Transparent),
					s.TextColor(sc.Danger),
					s.Hover(s.Background(sc.Danger.Alpha(0.10))),
				)
			}
			return s.Of(
				s.Background(s.Transparent),
				s.TextColor(sc.TextPrimary),
				s.Hover(s.Background(sc.HoverBg)),
			)
		}),
	)
}

func (w *WelcomeWindow) renderHeaderSearchField(colors func() studio.Colors, isImmersive func() bool) *ui.TextInputElement {
	inp := ui.TextInput(w.searchQuery).
		Search().
		Placeholder(i18n.T("welcome.searchPlaceholder")).
		OnTextKey(func(k ui.TextKey) bool {
			if k.Key != ui.KeyEscape || k.Mods != 0 || k.Text() == "" {
				return false
			}
			k.SetText("")
			return true
		})
	inp.Label(i18n.T("welcome.searchLabel"))

	inp.Style(
		s.Height(36),
		s.MinHeight(36),
		s.Padding(4, 28, 4, 34),
		s.Radius(18),
		s.BorderWidth(0),
		s.FontSize(12.5),
		ui.Animate(studio.RowTransition),
		s.Dynamic(func() s.Attr {
			sizeAttr := s.Of(s.Width(224), s.NoShrink(true))
			if isCompactLayout() {
				sizeAttr = s.Of(s.Grow(1), s.MinWidth(0))
			}
			sc := colors()
			if isImmersive != nil && isImmersive() {
				if sc.Dark {
					return s.Of(
						sizeAttr,
						s.Background(s.RGBA(255, 255, 255, 0.12)),
						s.BorderColor(s.Transparent),
						s.TextColor(s.RGBA(255, 255, 255, 0.94)),
						s.Hover(s.Background(s.RGBA(255, 255, 255, 0.19))),
						s.Focused(s.Background(s.RGBA(14, 18, 26, 0.78))),
					)
				}
				return s.Of(
					sizeAttr,
					s.Background(s.RGBA(255, 255, 255, 0.84)),
					s.BorderColor(s.Transparent),
					s.TextColor(s.Hex("#111827")),
					s.Shadow(s.BoxShadow{Y: 1, Blur: 6, Color: s.RGBA(15, 23, 42, 0.08)}),
					s.Hover(s.Background(s.RGBA(255, 255, 255, 0.95))),
					s.Focused(s.Background(s.Hex("#FFFFFF"))),
				)
			}
			return s.Of(
				sizeAttr,
				s.Background(sc.MutedBg),
				s.BorderColor(s.Transparent),
				s.TextColor(sc.TextPrimary),
				s.Hover(s.Background(sc.HoverBg)),
				s.Focused(s.Background(sc.WellFocusBg)),
			)
		}),
	)

	inp.Children(func() {
		ui.Box().
			Role(ui.RoleNone).
			Label("Welcome Search Icon").
			PassThrough(true).
			Style(
				s.Position(s.Absolute),
				s.Top(0),
				s.Bottom(0),
				s.Left(10),
				s.Width(16),
				s.Align(s.Center),
				s.Justify(s.Center),
			).Children(func() {
			welcomeLineIcon("search", 13.5, 1.8, func(dark bool) s.Color {
				if isImmersive != nil && isImmersive() && dark {
					return s.RGBA(255, 255, 255, 0.66)
				}
				return studio.SubtleIconColor(dark)
			})
		})

		ui.Show(func() bool { return w.searchQuery.Get() != "" }, func() {
			ui.Box().Style(
				s.Position(s.Absolute),
				s.Top(0),
				s.Bottom(0),
				s.Right(6),
				s.Justify(s.Center),
			).Children(func() {
				ui.ButtonBase().
					Label(i18n.T("welcome.clearSearch")).
					OnClick(func() {
						w.searchQuery.Set("")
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
							sc := colors()
							if isImmersive != nil && isImmersive() && sc.Dark {
								return s.Hover(s.Background(s.RGBA(255, 255, 255, 0.18)))
							}
							return s.Hover(s.Background(sc.HoverBg))
						}),
					).Children(func() {
					welcomeLineIcon("x", 12, 1.85, func(dark bool) s.Color {
						if isImmersive != nil && isImmersive() && dark {
							return s.RGBA(255, 255, 255, 0.84)
						}
						return studio.SubtleIconColor(dark)
					})
				})
			})
		})
	})

	return inp
}

func (w *WelcomeWindow) renderHomeQuickOpenButton(colors func() studio.Colors, isImmersive func() bool) {
	open := ui.NewSignal(false)
	tip := welcomeText("Open or Add…", "打开或添加…")
	btn := ui.ButtonBase().
		Label("Quick Open").
		Tooltip(tip).
		OnClick(func() { open.Set(!open.Peek()) }).
		Style(minimalHeaderIconBtnStyle(colors, isImmersive)).
		Children(func() {
			welcomeLineIcon("plus", 15, 1.9, func(dark bool) s.Color {
				if isImmersive != nil && isImmersive() && dark {
					return s.RGBA(255, 255, 255, 0.88)
				}
				return studio.MutedIconColor(dark)
			})
		})

	ui.PopoverBase(btn, open, func(panel ui.Element) {
		panel.Label("Quick Open Menu")
		panel.Style(minimalPopoverPanelStyle(colors, 192))
		panel.Children(func() {
			menuBtn := func(label, iconName, shortcut string, onClick func()) {
				ui.ButtonBase().
					Label(label).
					OnClick(func() {
						open.Set(false)
						onClick()
					}).
					Style(minimalPopoverItemStyle(colors, false)).
					Children(func() {
						welcomeLineIcon(iconName, 14, 1.7, studio.MutedIconColor)
						ui.Text(label).Style(
							s.Grow(1),
							s.MinWidth(0),
							s.FontSize(12.5),
							s.FontWeight(s.Medium),
							s.SingleLine(true),
							s.TextAlign(s.Start),
						)
						if shortcut != "" {
							ui.Text(shortcut).Style(
								s.FontSize(11),
								s.NoShrink(true),
								s.Dynamic(func() s.Attr { return s.TextColor(colors().TextMuted) }),
							)
						}
					})
			}

			menuBtn(i18n.T("welcome.action.openFile"), "folder-open", "⌘O", w.triggerOpenFile)
			menuBtn(i18n.T("welcome.action.openURL"), "link", "⇧⌘O", w.triggerOpenURL)
			ui.Box().Role(ui.RoleNone).Style(
				s.Width(s.Fill),
				s.Height(1),
				s.Margin(4, 6),
				s.Dynamic(func() s.Attr { return s.Background(colors().Hairline) }),
			)
			menuBtn(i18n.T("welcome.action.addSource"), "plus", "", func() { w.openAddSourceModal() })
			ui.Show(isCompactLayout, func() {
				aboutLabel := i18n.T("settings.about.title")
				if aboutLabel == "" || aboutLabel == "settings.about.title" {
					aboutLabel = welcomeText("About", "关于")
				}
				menuBtn(aboutLabel, "info", "", func() { w.SelectNav(NavAbout) })
			})
		})
	})
}

func (w *WelcomeWindow) renderHeaderBar(
	titleBar ui.Reader[ui.TitleBar],
	colors func() studio.Colors,
	isImmersiveHome func() bool,
	setSearchInput func(*ui.TextInputElement),
) {
	readTB := func() ui.TitleBar {
		if titleBar == nil {
			return ui.TitleBar{}
		}
		return titleBar.Get()
	}

	showSearch := func() bool {
		if strings.TrimSpace(w.searchQuery.Get()) != "" {
			return true
		}
		if w.detailID.Get() != "" {
			return false
		}
		nav := w.selectedNav.Get()
		return nav == "" || nav == NavHome
	}

	isCompactStackedHeader := func() bool {
		if !isCompactLayout() {
			return false
		}
		if strings.TrimSpace(w.searchQuery.Get()) != "" || w.detailID.Get() != "" {
			return false
		}
		nav := w.selectedNav.Get()
		switch nav {
		case NavAllMedia, NavRecents, NavMovies, NavSeries, NavVideos, NavFavorites, NavDownloads:
			return true
		default:
			return false
		}
	}

	ui.Row().
		Label("Welcome Header").
		DragWindow().
		Style(
			s.Width(s.Fill),
			s.NoShrink(true),
			s.Dynamic(func() s.Attr {
				b := readTB()
				compact := isCompactLayout()
				padX := currentPagePadX()
				if strings.TrimSpace(w.searchQuery.Get()) == "" && w.detailID.Get() == "" && w.selectedNav.Get() == NavAbout {
					h := padX
					if compact {
						safe := viewportSafeArea()
						h = max(safe.Top+8, padX)
					}
					return s.Of(
						s.Direction(s.Horizontal),
						s.Align(s.Center),
						s.Height(h),
						s.Padding(0, b.Right+padX, 0, padX),
						s.Position(s.Relative),
						s.ZIndex(2),
					)
				}
				if compact {
					safe := viewportSafeArea()
					topPad := max(b.Bottom, safe.Top, float32(12))
					rightPad := max(b.Right, padX)
					stacked := isCompactStackedHeader()
					dir := s.Horizontal
					align := s.Center
					gap := float32(8)
					if stacked {
						dir = s.Vertical
						align = s.Stretch
						gap = 8
					}
					base := s.Of(
						s.Direction(dir),
						s.Align(align),
						s.Gap(gap),
						s.Padding(topPad, rightPad, 12, padX),
					)
					if !stacked {
						base = s.Of(base, s.MinHeight(topPad+HeaderRowH+12))
					}
					if isImmersiveHome != nil && isImmersiveHome() {
						return s.Of(
							base,
							s.Position(s.Absolute),
							s.Top(0),
							s.Left(0),
							s.Right(0),
							s.ZIndex(12),
						)
					}
					return s.Of(
						base,
						s.Position(s.Relative),
						s.ZIndex(2),
					)
				}

				headerH := PagePadX + HeaderRowH + HeaderBarGap
				base := s.Of(
					s.Direction(s.Horizontal),
					s.Align(s.Center),
					s.Gap(10),
					s.Height(headerH),
					s.Padding(PagePadX, b.Right+PagePadX, HeaderBarGap, PagePadX),
				)
				if isImmersiveHome != nil && isImmersiveHome() {
					return s.Of(
						base,
						s.Position(s.Absolute),
						s.Top(0),
						s.Left(0),
						s.Right(0),
						s.ZIndex(12),
					)
				}
				return s.Of(
					base,
					s.Position(s.Relative),
					s.ZIndex(2),
				)
			}),
		).Children(func() {
		// Left slot: page-specific minimal controls (NO redundant page name labels like Home/Library/Recents/Sources/Downloads/About).
		showLeftSlot := func() bool {
			if !isCompactLayout() {
				return true
			}
			if strings.TrimSpace(w.searchQuery.Get()) != "" || w.detailID.Get() != "" {
				return false
			}
			nav := w.selectedNav.Get()
			if nav == "" || nav == NavHome || nav == NavAbout {
				return false
			}
			return true
		}
		ui.Show(showLeftSlot, func() {
			ui.Row().Style(
				s.MinWidth(0),
				s.Align(s.Center),
				s.Justify(s.Start),
				s.Gap(6),
				s.Dynamic(func() s.Attr {
					if isCompactStackedHeader() {
						return s.Width(s.Fill)
					}
					return s.Grow(1)
				}),
			).Children(func() {
				ui.Dynamic(func() {
					if strings.TrimSpace(w.searchQuery.Get()) != "" {
						return
					}
					if w.detailID.Get() != "" {
						return
					}
					nav := w.selectedNav.Get()
					if route, ok := ParsePluginNavID(nav); ok {
						_ = w.pluginRev.Get()
						if len(w.pluginRouteStack.Get()) > 1 {
							w.renderMinimalBackButton(colors)
						}
						ui.Text(w.resolvePluginRouteTitle(route)).
							Label("Welcome Page Title").
							Style(
								s.MinWidth(0),
								s.FontSize(15),
								s.FontWeight(s.Semibold),
								s.LetterSpacing(-0.2),
								s.SingleLine(true),
								s.Ellipsis("…"),
								s.Dynamic(func() s.Attr { return s.TextColor(colors().TextPrimary) }),
							)
						return
					}
					if srcID, ok := ParseSourceNavID(nav); ok {
						w.renderBrowserHeaderLeft(srcID, colors)
						return
					}
					switch nav {
					case NavAllMedia, NavRecents, NavMovies, NavSeries, NavVideos, NavFavorites:
						w.renderLibraryHeaderLeft(colors)
					case NavDownloads:
						w.renderDownloadsHeaderLeft(colors)
					default:
						// Home, Sources, About: pure empty draggable space on the left.
					}
				})
			})
		})

		// Right slot: scan/scrape status pill + Search pill (Home & Search Results) + minimal page-specific controls.
		ui.Row().Style(
			s.Align(s.Center),
			s.Gap(6),
			s.Dynamic(func() s.Attr {
				if isCompactLayout() {
					if isCompactStackedHeader() {
						return s.Of(s.Width(s.Fill), s.MinWidth(0))
					}
					if showSearch() {
						return s.Of(s.Grow(1), s.MinWidth(0))
					}
				}
				return s.NoShrink(true)
			}),
		).Children(func() {
			w.renderHeaderScanProgressPill(colors, isImmersiveHome)

			ui.Show(showSearch, func() {
				inp := w.renderHeaderSearchField(colors, isImmersiveHome)
				if setSearchInput != nil {
					setSearchInput(inp)
					ui.OnCleanup(func() { setSearchInput(nil) })
				}
			})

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
				if nav == NavAbout {
					return
				}
				if _, ok := ParsePluginNavID(nav); ok {
					w.renderPluginHeaderActions(colors)
					return
				}
				w.renderPluginHeaderActions(colors)
				if srcID, ok := ParseSourceNavID(nav); ok {
					w.renderBrowserHeaderRight(srcID, colors)
					return
				}
				switch nav {
				case NavAllMedia, NavRecents, NavMovies, NavSeries, NavVideos, NavFavorites:
					w.renderLibraryHeaderRight(colors)
				case NavSources:
					w.renderMinimalAddSourceIconBtn(colors)
					ui.Show(isCompactLayout, func() {
						w.renderCompactAboutHeaderBtn(colors, nil)
					})
				case NavDownloads:
					w.renderDownloadsHeaderRight(colors)
				default:
					// Home: single quiet circular + popover (Open File / Open URL / Add Source).
					w.renderHomeQuickOpenButton(colors, isImmersiveHome)
					ui.Show(isCompactLayout, func() {
						w.renderCompactAboutHeaderBtn(colors, isImmersiveHome)
					})
				}
			})
		})
	})
}

func (w *WelcomeWindow) renderMinimalBackButton(colors func() studio.Colors) {
	ui.ButtonBase().
		Label(i18n.T("welcome.action.back")).
		Tooltip(i18n.T("welcome.action.back")).
		OnClick(func() { _ = w.NavigateBack() }).
		Style(
			s.Width(28),
			s.Height(28),
			s.Radius(14),
			s.Align(s.Center),
			s.Justify(s.Center),
			s.NoShrink(true),
			s.Cursor(s.CursorPointer),
			ui.Animate(studio.RowTransition),
			s.Dynamic(func() s.Attr {
				sc := colors()
				return s.Of(
					s.Background(s.Transparent),
					s.TextColor(sc.TextPrimary),
					s.Hover(s.Background(sc.HoverBg)),
				)
			}),
		).Children(func() {
		welcomeLineIcon("chevron-left", 16, 1.9, studio.PrimaryIconColor)
	})
}

func (w *WelcomeWindow) renderMinimalAddSourceIconBtn(colors func() studio.Colors) {
	label := i18n.T("welcome.action.addSource")
	ui.ButtonBase().
		Label(label).
		Tooltip(label).
		OnClick(func() { w.openAddSourceModal() }).
		Style(tvTactileIconBtnStyle(colors)).
		Children(func() {
			welcomeLineIcon("plus", 15, 1.9, studio.PrimaryIconColor)
		})
}

func (w *WelcomeWindow) hasHomeSpotlight() bool {
	rev := w.dataRev.Get()
	_ = w.pluginRev.Get()
	if slots := w.pluginSlots(); slots != nil {
		res := slots.ResolveSlot(pluginui.SlotWelcomeHomeSections, []pluginui.BuiltinItem{
			{ID: "continueWatching", AnchorID: pluginui.AnchorWelcomeHomeContinueWatching},
			{ID: "spotlight", AnchorID: "builtin:welcome.home.spotlight"},
		}, w.slotEvalCtx())
		if res.ReplacedBy != nil {
			return false
		}
		if len(res.Items) > 0 {
			first := res.Items[0]
			if first.IsBuiltin() && first.AnchorID != pluginui.AnchorWelcomeHomeContinueWatching && first.AnchorID != "builtin:welcome.home.spotlight" {
				return false
			}
		}
	}
	if len(w.cachedContinueItems(rev)) > 0 {
		return true
	}
	if w.deps.Library == nil {
		return false
	}
	return len(w.cachedCategoryMedia(rev, CategoryAll)) > 0
}

// renderBackdropScrims renders the 3-layer Oklab gradient scrims that dissolve
// the top 620 DIP cover artwork seamlessly into the active Light/Dark canvas.
func (w *WelcomeWindow) renderBackdropScrims(colors func() studio.Colors) {
	ui.Box().
		Role(ui.RoleNone).
		PassThrough(true).
		Style(s.Position(s.Absolute), s.Insets(0)).
		Children(func() {
			// 1. Top soft gradient into sc.Canvas for floating header clarity.
			ui.Box().
				Role(ui.RoleNone).
				PassThrough(true).
				Style(
					s.Position(s.Absolute),
					s.Top(0),
					s.Left(0),
					s.Right(0),
					s.Height(104),
					s.Dynamic(func() s.Attr {
						sc := colors()
						topAlpha := float32(0.46)
						if !sc.Dark {
							topAlpha = 0.56
						}
						return ui.GradientFill(ui.LinearGradient{
							Angle: 180,
							Oklab: true,
							Stops: []ui.GradientStop{
								{Color: sc.Canvas.Alpha(topAlpha), At: 0.0},
								{Color: sc.Canvas.Alpha(0.0), At: 1.0},
							},
						})
					}),
				)

			// 2. Left-to-right editorial fade directly into sc.Canvas (obsidian in Dark, crisp white in Light).
			ui.Box().
				Role(ui.RoleNone).
				PassThrough(true).
				Style(
					s.Position(s.Absolute),
					s.Insets(0),
					s.Dynamic(func() s.Attr {
						sc := colors()
						c := sc.Canvas
						if sc.Dark {
							return ui.GradientFill(ui.LinearGradient{
								Angle: 90,
								Oklab: true,
								Stops: []ui.GradientStop{
									{Color: c.Alpha(0.98), At: 0.0},
									{Color: c.Alpha(0.88), At: 0.24},
									{Color: c.Alpha(0.44), At: 0.48},
									{Color: c.Alpha(0.08), At: 0.72},
									{Color: c.Alpha(0.0), At: 1.0},
								},
							})
						}
						return ui.GradientFill(ui.LinearGradient{
							Angle: 90,
							Oklab: true,
							Stops: []ui.GradientStop{
								{Color: c.Alpha(0.99), At: 0.0},
								{Color: c.Alpha(0.93), At: 0.26},
								{Color: c.Alpha(0.58), At: 0.48},
								{Color: c.Alpha(0.12), At: 0.70},
								{Color: c.Alpha(0.0), At: 1.0},
							},
						})
					}),
				)

			// 3. Bottom gradient smoothly dissolving to 100% sc.Canvas so there is ZERO cutoff seam.
			ui.Box().
				Role(ui.RoleNone).
				PassThrough(true).
				Style(
					s.Position(s.Absolute),
					s.Top(s.Percent(26)),
					s.Left(0),
					s.Right(0),
					s.Bottom(0),
					s.Dynamic(func() s.Attr {
						c := colors().Canvas
						return ui.GradientFill(ui.LinearGradient{
							Angle: 180,
							Oklab: true,
							Stops: []ui.GradientStop{
								{Color: c.Alpha(0.0), At: 0.0},
								{Color: c.Alpha(0.26), At: 0.36},
								{Color: c.Alpha(0.76), At: 0.68},
								{Color: c, At: 1.0},
							},
						})
					}),
				)
		})
}

// renderFullWindowBackdrop paints a crisp, unblurred full-width cover image (X=0..W)
// across the upper cinema stage that fades smoothly into the active Light or Dark
// theme canvas via Oklab gradients, with continuous artwork crossfade for Home and
// non-card Detail transitions.
func (w *WelcomeWindow) renderFullWindowBackdrop(
	viewCtx context.Context,
	isImmersiveHome func() bool,
	isImmersiveDetail func() bool,
	colors func() studio.Colors,
) {

	resolveBackdropTarget := func() backdropArtTarget {
		rev := w.dataRev.Get()
		var (
			backdropKey string
			posterKey   string
			histEntry   *model.HistoryEntry
		)
		if isImmersiveDetail() {
			if w.deps.Library != nil {
				if did := w.detailID.Get(); did != "" {
					if det, ok := w.deps.Library.GetDetail(did); ok && det != nil {
						view, _ := effectiveDetailForSeason(det, w.detailSeason.Get())
						backdropKey = view.BackdropKey
						posterKey = view.PosterKey
					}
				}
			}
		} else if isImmersiveHome() {
			if cont := w.cachedContinueItems(rev); len(cont) > 0 {
				rawIdx := w.spotlightIdx.Get()
				idx := ((rawIdx % len(cont)) + len(cont)) % len(cont)
				ci := cont[idx]
				backdropKey = ci.BackdropKey
				posterKey = ci.PosterKey
				if (backdropKey == "" || posterKey == "") && ci.MediaID != "" && w.deps.Library != nil {
					if d, ok := w.deps.Library.GetDetail(ci.MediaID); ok && d != nil {
						if backdropKey == "" {
							backdropKey = d.BackdropKey
						}
						if posterKey == "" {
							posterKey = d.PosterKey
						}
					}
				}
				if backdropKey == "" && posterKey == "" && ci.URL != "" {
					he := model.HistoryEntry{URL: ci.URL, Name: ci.Title, IsNetwork: ci.IsNetwork}
					if w.canLoadHistoryPoster(he) {
						histEntry = &he
					}
				}
			} else if w.deps.Library != nil {
				items := w.cachedSpotlightItems(rev)
				if len(items) > 0 {
					rawIdx := w.spotlightIdx.Get()
					idx := ((rawIdx % len(items)) + len(items)) % len(items)
					card := items[idx]
					backdropKey = card.BackdropKey
					posterKey = card.PosterKey
					if backdropKey == "" {
						if d, ok := w.deps.Library.GetDetail(card.ID); ok && d != nil {
							if d.BackdropKey != "" {
								backdropKey = d.BackdropKey
							}
							if posterKey == "" {
								posterKey = d.PosterKey
							}
						}
					}
				}
			}
		}

		artKey := backdropKey
		if artKey == "" {
			artKey = posterKey
		}
		target := backdropArtTarget{artKey: artKey}
		if artKey == "" && histEntry != nil {
			target.histURL = histEntry.URL
			target.histName = histEntry.Name
			target.histNet = histEntry.IsNetwork
		}
		return target
	}

	useCardHeroMorph := func() bool {
		return isImmersiveDetail() && w.detailCoverTag.Get() != ""
	}

	ui.Box().
		Role(ui.RoleNone).
		Label("Welcome Ambient Backdrop").
		PassThrough(true).
		Style(
			s.Position(s.Absolute),
			s.Insets(0),
			s.ZIndex(0),
			s.Overflow(s.Clip),
			s.Dynamic(func() s.Attr {
				return s.Background(colors().Canvas)
			}),
		).Children(func() {
		// Plane 1: Continuous 620 DIP cover stage for Home & non-card Detail navigation.
		ui.Show(func() bool { return !useCardHeroMorph() }, func() {
			ui.Box().
				Role(ui.RoleNone).
				PassThrough(true).
				Style(
					s.Position(s.Absolute),
					s.Top(0),
					s.Left(0),
					s.Right(0),
					s.Height(620),
					s.Overflow(s.Clip),
					ui.Animate(backdropStageTransition),
					s.Enter(s.Opacity(0)),
					s.Exit(s.Opacity(0)),
					s.Dynamic(func() s.Attr {
						var scrollY float32
						if isImmersiveDetail() {
							scrollY = w.scrollFor("detail").Y()
						} else if isImmersiveHome() {
							scrollY = w.scrollFor(NavHome).Y()
						}
						if scrollY <= 0 {
							return s.Y(0)
						}
						return s.Y(-scrollY * 0.55)
					}),
				).Children(func() {
				// Ambient radial glow fallback beneath artwork crossfades so transitions never flash flat.
				ui.Box().
					Role(ui.RoleNone).
					PassThrough(true).
					Style(
						s.Position(s.Absolute),
						s.Insets(0),
						s.ZIndex(0),
						s.Dynamic(func() s.Attr {
							sc := colors()
							glowA := s.Hex("#D97706").Alpha(0.18)
							glowB := studio.AccentBlue.Alpha(0.12)
							if !sc.Dark {
								glowA = s.Hex("#F59E0B").Alpha(0.10)
								glowB = studio.AccentBlue.Alpha(0.08)
							}
							return ui.GradientFill(ui.RadialGradient{
								Center: ui.Point{X: 0.76, Y: 0.28},
								Oklab:  true,
								Stops: []ui.GradientStop{
									{Color: glowA, At: 0.0},
									{Color: glowB, At: 0.45},
									{Color: sc.Canvas, At: 1.0},
								},
							})
						}),
					)

				// Keyed artwork crossfade layer: old cover exits smoothly while new cover enters
				// with a subtle zoom-settle; identical artwork stays mounted seamlessly.
				ui.DynamicOn(resolveBackdropTarget, func(target backdropArtTarget) {
					var artBmp *ui.Bitmap
					var artResolved bool
					if target.artKey != "" {
						artBmp, artResolved = w.peekHeroPoster(target.artKey)
					} else if target.histURL != "" {
						artBmp, artResolved = w.peekPoster("hist:" + target.histURL)
					} else {
						artResolved = true
					}
					artSig := ui.NewSignal(artBmp)
					if !artResolved {
						disposed := false
						ui.OnCleanup(func() { disposed = true })
						if target.artKey != "" {
							w.requestHeroArtwork(viewCtx, target.artKey, func(bmp *ui.Bitmap) {
								w.poster.post(func() {
									if !disposed && bmp != nil {
										artSig.Set(bmp)
									}
								})
							})
						} else if target.histURL != "" {
							he := model.HistoryEntry{
								URL:       target.histURL,
								Name:      target.histName,
								IsNetwork: target.histNet,
							}
							w.requestHistoryPoster(viewCtx, he, func(bmp *ui.Bitmap) {
								w.poster.post(func() {
									if !disposed && bmp != nil {
										artSig.Set(bmp)
									}
								})
							})
						}
					}

					ui.Show(func() bool { return artSig.Get() != nil }, func() {
						ui.Image(func() ui.ImageSource { return artSig.Get() }).
							Fit(ui.Cover).
							Style(
								s.Position(s.Absolute),
								s.Insets(0),
								s.ZIndex(1),
								ui.Animate(backdropStageTransition),
								s.Enter(s.Opacity(0), s.Scale(1.06)),
								s.Exit(s.Opacity(0), s.Scale(0.985)),
							)
					})
				})

				// Pinned full-width Oklab canvas-blending scrims over the cover stage.
				ui.Box().
					Role(ui.RoleNone).
					PassThrough(true).
					Style(
						s.Position(s.Absolute),
						s.Insets(0),
						s.ZIndex(2),
					).Children(func() {
					w.renderBackdropScrims(colors)
				})
			})
		})
	})
}

// renderDetailCoverMorphLayer renders the ZIndex(3) shared-element cover expansion
// layer when entering Detail from a poster card. Positioned above the receding Browse
// Stage (ZIndex 2) and below Detail typography (ZIndex 4) & Sidebar Rail (ZIndex 5),
// the clicked card's poster smoothly expands from its exact screen rect (r=11 -> r=0)
// while crossfading into the widescreen backdrop and blending seamlessly with scrims
// and rising Detail text in one continuous spring motion.
func (w *WelcomeWindow) renderDetailCoverMorphLayer(
	viewCtx context.Context,
	isImmersiveDetail func() bool,
	colors func() studio.Colors,
) {
	useCardHeroMorph := func() bool {
		return isImmersiveDetail() && w.detailCoverTag.Get() != ""
	}

	ui.Show(useCardHeroMorph, func() {
		tag := w.detailCoverTag.Peek()
		did := w.detailID.Peek()
		resolveMorphKeys := func(seasonNum int) (backdropKey, posterKey string) {
			if did != "" && w.deps.Library != nil {
				if det, ok := w.deps.Library.GetDetail(did); ok && det != nil {
					view, _ := effectiveDetailForSeason(det, seasonNum)
					return view.BackdropKey, view.PosterKey
				}
			}
			return "", ""
		}
		initialBackdropKey, posterKey := resolveMorphKeys(w.detailSeason.Peek())

		// Base poster bitmap matches the clicked card pixel-for-pixel at t=0.
		var posterBmp *ui.Bitmap
		if posterKey != "" {
			posterBmp, _ = w.peekPoster("art:" + posterKey)
		}

		initialArtKey := initialBackdropKey
		if initialArtKey == "" {
			initialArtKey = posterKey
		}
		initialArtBmp, _ := w.peekHeroPoster(initialArtKey)

		// Animate corner radius (14 -> 0) with a slight hold early in the expansion
		// so the rising card keeps soft rounded corners while detached from the window edges.
		morphRadius := ui.NewAnimated(float32(14), ui.Animation{
			Duration: 360 * time.Millisecond,
			Delay:    80 * time.Millisecond,
			Ease:     ui.CubicBezier(0.32, 0.72, 0, 1),
		})
		morphRadius.Set(0)

		// Fade the widescreen backdrop in over the source poster on the same fluid non-linear curve.
		backdropAlpha := ui.NewAnimated(float32(0), ui.Animation{
			Duration: 340 * time.Millisecond,
			Delay:    60 * time.Millisecond,
			Ease:     ui.CubicBezier(0.32, 0.72, 0, 1),
		})
		if posterBmp == nil || initialArtKey == posterKey {
			backdropAlpha.Jump(1)
		} else if initialArtBmp != nil {
			backdropAlpha.Set(1)
		}

		// Start canvas-blending scrims immediately (0.22 -> 1.0) so the expanding cover's
		// left and bottom edges softly dissolve into the canvas from the very first frame
		// instead of floating as a sharp-edged rectangle over the dark background.
		scrimAlpha := ui.NewAnimated(float32(0.22), ui.Animation{
			Duration: 380 * time.Millisecond,
			Ease:     ui.CubicBezier(0.32, 0.72, 0, 1),
		})
		scrimAlpha.Set(1)

		// Subtle elevation shadow while detached from the edges, fading out as it settles full-bleed.
		shadowAlpha := ui.NewAnimated(float32(0.42), ui.Animation{
			Duration: 360 * time.Millisecond,
			Delay:    60 * time.Millisecond,
			Ease:     ui.CubicBezier(0.32, 0.72, 0, 1),
		})
		shadowAlpha.Set(0)

		resolveActiveArtKey := func() string {
			_ = w.dataRev.Get()
			bk, pk := resolveMorphKeys(w.detailSeason.Get())
			if bk != "" {
				return bk
			}
			return pk
		}

		// Direct child of ui.Show so Match expansion and Exit fade fire reliably.
		ui.Box().
			Role(ui.RoleNone).
			Label("Detail Cover Hero Morph").
			PassThrough(true).
			Style(
				s.Position(s.Absolute),
				s.Top(0),
				s.Left(0),
				s.Right(0),
				s.Height(620),
				s.ZIndex(3),
				s.Overflow(s.Clip),
				ui.Animate(heroCoverMatchTransition(tag)),
				s.Exit(s.Opacity(0)),
				s.Dynamic(func() s.Attr {
					r := morphRadius.Get()
					sh := shadowAlpha.Get()
					scrollY := w.scrollFor("detail").Y()
					y := float32(0)
					if scrollY > 0 {
						y = -scrollY * 0.55
					}
					if sh > 0.01 {
						return s.Of(
							s.Radius(r),
							s.Y(y),
							s.Shadow(s.BoxShadow{Y: 18, Blur: 48, Color: s.RGBA(0, 0, 0, sh)}),
						)
					}
					return s.Of(s.Radius(r), s.Y(y))
				}),
			).Children(func() {
			// Base layer: immediate clicked poster so t=0 matches the card without flash.
			if posterBmp != nil {
				ui.Image(posterBmp).
					Fit(ui.Cover).
					Style(s.Position(s.Absolute), s.Insets(0), s.ZIndex(0))
			}
			// Top layer: crisp widescreen backdrop smoothly crossfading in as the cover widens
			// and crossfading again whenever the active season changes.
			ui.DynamicOn(resolveActiveArtKey, func(artKey string) {
				if artKey == "" {
					return
				}
				artBmp, artResolved := w.peekHeroPoster(artKey)
				artSig := ui.NewSignal(artBmp)
				if artBmp != nil {
					backdropAlpha.Set(1)
				}
				if !artResolved {
					disposed := false
					ui.OnCleanup(func() { disposed = true })
					w.requestHeroArtwork(viewCtx, artKey, func(bmp *ui.Bitmap) {
						w.poster.post(func() {
							if !disposed && bmp != nil {
								artSig.Set(bmp)
								backdropAlpha.Set(1)
							}
						})
					})
				}
				ui.Show(func() bool { return artSig.Get() != nil }, func() {
					ui.Image(func() ui.ImageSource { return artSig.Get() }).
						Fit(ui.Cover).
						Style(
							s.Position(s.Absolute),
							s.Insets(0),
							s.ZIndex(1),
							ui.Animate(backdropStageTransition),
							s.Enter(s.Opacity(0), s.Scale(1.04)),
							s.Exit(s.Opacity(0), s.Scale(0.985)),
							s.Dynamic(func() s.Attr {
								return s.Opacity(backdropAlpha.Get())
							}),
						)
				})
			})
			// In-box Oklab scrims: dissolve the cover edges into the canvas without ever
			// cutting across the rising card with an external Y=620 horizontal seam.
			ui.Box().
				Role(ui.RoleNone).
				PassThrough(true).
				Style(
					s.Position(s.Absolute),
					s.Insets(0),
					s.ZIndex(2),
					s.Dynamic(func() s.Attr {
						return s.Opacity(scrimAlpha.Get())
					}),
				).Children(func() {
				w.renderBackdropScrims(colors)
			})
		})
	})
}

func (w *WelcomeWindow) renderDetailFloatingHeader(titleBar ui.Reader[ui.TitleBar], colors func() studio.Colors) {
	readTB := func() ui.TitleBar {
		if titleBar == nil {
			return ui.TitleBar{}
		}
		return titleBar.Get()
	}

	headerTr := detailHeaderTransition
	if w.detailCoverTag.Peek() != "" {
		headerTr = detailHeaderAfterMorphTransition
	}

	ui.Row().
		Label("Detail Floating Header").
		DragWindow().
		Style(
			s.Position(s.Absolute),
			s.Top(0),
			s.Right(0),
			s.ZIndex(12),
			s.Align(s.Center),
			s.Gap(10),
			ui.Animate(headerTr),
			s.Enter(s.Opacity(0), s.Y(-8)),
			s.Exit(s.Opacity(0), s.Y(-6)),
			s.Dynamic(func() s.Attr {
				b := readTB()
				left := currentRailWidth()
				if isCompactLayout() {
					safe := viewportSafeArea()
					topPad := max(b.Bottom, safe.Top, float32(12))
					padX := CompactPagePadX
					return s.Of(
						s.Left(left),
						s.Height(topPad+36+12),
						s.Padding(topPad, max(b.Right, padX), 12, padX),
					)
				}
				headerH := PagePadX + 36 + HeaderBarGap
				return s.Of(
					s.Left(left),
					s.Height(headerH),
					s.Padding(PagePadX, b.Right+PagePadX, HeaderBarGap, PagePadX),
				)
			}),
		).Children(func() {
		ui.ButtonBase().
			Label(i18n.T("welcome.action.back")).
			Tooltip(i18n.T("welcome.action.back")).
			OnClick(func() { _ = w.NavigateBack() }).
			Style(
				s.Width(36),
				s.Height(36),
				s.Radius(18),
				s.BorderWidth(1),
				s.Align(s.Center),
				s.Justify(s.Center),
				s.NoShrink(true),
				s.Cursor(s.CursorPointer),
				ui.Animate(studio.RowTransition),
				s.Pressed(s.Scale(0.94)),
				s.Dynamic(func() s.Attr {
					scrolled := w.scrollFor("detail").Y() > 36
					if colors().Dark {
						bg := s.RGBA(255, 255, 255, 0.12)
						if scrolled {
							bg = s.RGBA(18, 20, 26, 0.88)
						}
						return s.Of(
							s.Background(bg),
							s.BorderColor(s.RGBA(255, 255, 255, 0.22)),
							s.Shadow(s.BoxShadow{Y: 2, Blur: 12, Color: s.RGBA(0, 0, 0, 0.36)}),
							s.Hover(s.Background(s.RGBA(32, 36, 46, 0.92)), s.BorderColor(s.RGBA(255, 255, 255, 0.36))),
						)
					}
					bg := s.RGBA(255, 255, 255, 0.84)
					if scrolled {
						bg = s.RGBA(255, 255, 255, 0.96)
					}
					return s.Of(
						s.Background(bg),
						s.BorderColor(s.RGBA(15, 23, 42, 0.14)),
						s.Shadow(s.BoxShadow{Y: 2, Blur: 10, Color: s.RGBA(15, 23, 42, 0.10)}),
						s.Hover(s.Background(s.Hex("#FFFFFF")), s.BorderColor(s.RGBA(15, 23, 42, 0.24))),
					)
				}),
			).Children(func() {
			welcomeLineIcon("chevron-left", 17, 2.0, func(dark bool) s.Color {
				if dark {
					return s.Hex("#FFFFFF")
				}
				return s.Hex("#111827")
			})
		})

		ui.Box().Style(s.Grow(1))

		w.renderWorkspaceModeSwitcher(colors)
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
						s.MaxWidth(clampedModalWidth(420)),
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
		s.Gap(18),
		s.Dynamic(func() s.Attr {
			px := currentPagePadX()
			return s.Padding(PagePadTop, px, PagePadBottom, px)
		}),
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
								s.Align(s.Start),
								s.Dynamic(func() s.Attr {
									if isCompactLayout() {
										return s.Of(
											s.Columns(s.RepeatAutoFill(s.Fr(1).Min(140))),
											s.GapX(12),
											s.GapY(14),
										)
									}
									return s.Of(
										s.Columns(s.RepeatAutoFill(s.Fr(1).Min(138))),
										s.GapX(14),
										s.GapY(16),
									)
								}),
							).Children(func() {
							for _, m := range posters {
								w.posterCard(viewCtx, "search", m, colors)
							}
						})
					}
					if len(videos) > 0 {
						ui.Box().
							Label("Search Video Grid").
							Style(
								s.Width(s.Fill),
								s.Align(s.Start),
								s.Dynamic(func() s.Attr {
									if isCompactLayout() {
										return s.Of(
											s.Columns(s.RepeatAutoFill(s.Fr(1).Min(260))),
											s.GapX(12),
											s.GapY(14),
										)
									}
									return s.Of(
										s.Columns(s.RepeatAutoFill(s.Fr(1).Min(236))),
										s.GapX(16),
										s.GapY(18),
									)
								}),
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
										Label("Search File Title "+entry.Name).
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
										Label("Search Plugin Title "+it.Title).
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

func (w *WelcomeWindow) touchPosterLocked(key string, entry posterCacheEntry) {
	if w.posterLRU == nil {
		w.posterLRU = list.New()
	}
	if entry.lruEl != nil {
		w.posterLRU.MoveToFront(entry.lruEl)
		return
	}
	entry.lruEl = w.posterLRU.PushFront(key)
	w.posters[key] = entry
}

func (w *WelcomeWindow) putPosterLocked(key string, bmp *ui.Bitmap) {
	if w.posterLRU == nil {
		w.posterLRU = list.New()
	}
	capLimit := w.posterCap
	if capLimit <= 0 {
		capLimit = recentPosterMaxMemory
	}
	if existing, ok := w.posters[key]; ok {
		existing.bmp = bmp
		existing.failed = bmp == nil
		if existing.lruEl != nil {
			w.posterLRU.MoveToFront(existing.lruEl)
		} else {
			existing.lruEl = w.posterLRU.PushFront(key)
		}
		w.posters[key] = existing
		return
	}
	for len(w.posters) >= capLimit && w.posterLRU.Len() > 0 {
		back := w.posterLRU.Back()
		if back == nil {
			break
		}
		evictKey := w.posterLRU.Remove(back).(string)
		delete(w.posters, evictKey)
	}
	for len(w.posters) >= capLimit {
		for k := range w.posters {
			delete(w.posters, k)
			break
		}
	}
	el := w.posterLRU.PushFront(key)
	w.posters[key] = posterCacheEntry{bmp: bmp, failed: bmp == nil, lruEl: el}
}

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
	w.touchPosterLocked(key, entry)
	return entry.bmp, entry.bmp != nil || entry.failed
}

func (w *WelcomeWindow) dropPoster(key string) {
	w.thumbMu.Lock()
	if entry, ok := w.posters[key]; ok {
		if entry.lruEl != nil && w.posterLRU != nil {
			w.posterLRU.Remove(entry.lruEl)
		}
		delete(w.posters, key)
	}
	w.thumbMu.Unlock()
}

func (w *WelcomeWindow) clearPosters() {
	w.thumbMu.Lock()
	clear(w.posters)
	if w.posterLRU != nil {
		w.posterLRU.Init()
	}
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

func (w *WelcomeWindow) peekHeroPoster(artKey string) (*ui.Bitmap, bool) {
	if artKey == "" {
		return nil, true
	}
	if bmp, resolved := w.peekPoster("hero:" + artKey); resolved {
		return bmp, true
	}
	if w.deps.HeroArtworkLoader == nil {
		return w.peekPoster("art:" + artKey)
	}
	// Return card-level cached bitmap immediately as non-final preview if available, while still loading full original.
	bmp, _ := w.peekPoster("art:" + artKey)
	return bmp, false
}

func (w *WelcomeWindow) requestHeroArtwork(ctx context.Context, artKey string, done func(*ui.Bitmap)) {
	if artKey == "" {
		return
	}
	if w.deps.HeroArtworkLoader != nil {
		key := "hero:" + artKey
		w.requestBitmap(ctx, key, func(ctx context.Context) (*ui.Bitmap, bool) {
			return w.deps.HeroArtworkLoader(ctx, artKey)
		}, done)
		return
	}
	w.requestArtwork(ctx, artKey, done)
}

func (w *WelcomeWindow) requestBitmap(ctx context.Context, key string, loader func(context.Context) (*ui.Bitmap, bool), done func(*ui.Bitmap)) {
	if key == "" || loader == nil || done == nil {
		return
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if ctx.Err() != nil {
		return
	}

	w.thumbMu.Lock()
	if cached, ok := w.posters[key]; ok {
		w.touchPosterLocked(key, cached)
		w.thumbMu.Unlock()
		if cached.bmp != nil {
			done(cached.bmp)
		}
		return
	}
	waiter := inFlightBitmapWaiter{ctx: ctx, done: done}
	if waiters, pending := w.inFlight[key]; pending {
		w.inFlight[key] = append(waiters, waiter)
		w.thumbMu.Unlock()
		return
	}
	w.inFlight[key] = []inFlightBitmapWaiter{waiter}
	w.thumbMu.Unlock()

	w.runBitmapLoad(ctx, key, loader)
}

func (w *WelcomeWindow) runBitmapLoad(ctx context.Context, key string, loader func(context.Context) (*ui.Bitmap, bool)) {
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
		if cancelled {
			// If other coalesced waiters still have active contexts, re-dispatch using
			// the first surviving context instead of dropping them.
			var surviving []inFlightBitmapWaiter
			for _, wt := range waiters {
				if wt.ctx.Err() == nil {
					surviving = append(surviving, wt)
				}
			}
			if len(surviving) > 0 {
				w.inFlight[key] = surviving
				nextCtx := surviving[0].ctx
				w.thumbMu.Unlock()
				w.runBitmapLoad(nextCtx, key, loader)
				return
			}
			delete(w.inFlight, key)
			w.thumbMu.Unlock()
			return
		}
		delete(w.inFlight, key)
		w.putPosterLocked(key, bmp)
		w.thumbMu.Unlock()

		if bmp != nil {
			for _, wt := range waiters {
				if wt.ctx.Err() == nil && wt.done != nil {
					wt.done(bmp)
				}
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

func formatHeaderScanProgressText(p ScanProgressView) string {
	if p.Phase == "scraping" {
		if p.ScrapeTotal > 0 {
			return fmt.Sprintf("%s %d/%d", i18n.T("welcome.sources.statusScrapingShort"), p.ScrapeDone, p.ScrapeTotal)
		}
		return i18n.T("welcome.action.scraping")
	}
	if p.Visited > 0 {
		return fmt.Sprintf("%s · %d", i18n.T("welcome.sources.statusScanningShort"), p.Visited)
	}
	return i18n.T("welcome.action.scanning")
}

func (w *WelcomeWindow) renderHeaderScanProgressPill(colors func() studio.Colors, isImmersive func() bool) {
	open := ui.NewSignal(false)
	showPill := func() bool {
		_ = w.dataRev.Get()
		if w.detailID.Get() != "" || w.selectedNav.Get() == NavAbout {
			return false
		}
		_, _, ok := w.activeScanProgress()
		return ok
	}

	ui.Show(showPill, func() {
		ui.OnCleanup(func() { open.Set(false) })

		btn := ui.ButtonBase().
			Label("Header Scan Progress Pill").
			OnClick(func() { open.Set(!open.Peek()) }).
			Style(
				s.Position(s.Relative),
				s.Height(36),
				s.MinHeight(36),
				s.Padding(0, 12),
				s.Radius(18),
				s.Gap(7),
				s.Align(s.Center),
				s.Justify(s.Center),
				s.Overflow(s.Clip),
				s.NoShrink(true),
				s.Cursor(s.CursorPointer),
				ui.Animate(studio.OverlayTransition),
				s.Enter(s.Opacity(0), s.Scale(0.95)),
				s.Exit(s.Opacity(0), s.Scale(0.95)),
				s.Dynamic(func() s.Attr {
					maxW := float32(210)
					if isCompactLayout() {
						maxW = 112
					}
					sc := colors()
					if isImmersive != nil && isImmersive() {
						if sc.Dark {
							return s.Of(
								s.MaxWidth(maxW),
								s.Background(s.RGBA(255, 255, 255, 0.12)),
								s.TextColor(s.RGBA(255, 255, 255, 0.92)),
								s.Hover(s.Background(s.RGBA(255, 255, 255, 0.20))),
								s.Focused(s.Background(s.RGBA(255, 255, 255, 0.24))),
							)
						}
						return s.Of(
							s.MaxWidth(maxW),
							s.Background(s.RGBA(255, 255, 255, 0.84)),
							s.TextColor(s.Hex("#111827")),
							s.Shadow(s.BoxShadow{Y: 1, Blur: 6, Color: s.RGBA(15, 23, 42, 0.08)}),
							s.Hover(s.Background(s.RGBA(255, 255, 255, 0.96))),
							s.Focused(s.Background(s.Hex("#FFFFFF"))),
						)
					}
					return s.Of(
						s.MaxWidth(maxW),
						s.Background(sc.MutedBg),
						s.TextColor(sc.TextPrimary),
						s.Hover(s.Background(sc.HoverBg)),
						s.Focused(s.Background(sc.HoverBg)),
					)
				}),
			).Children(func() {
			renderPulsingDot(6, func() s.Color { return colors().Brand })
			ui.Text(func() string {
				_ = w.dataRev.Get()
				_, p, ok := w.activeScanProgress()
				if !ok {
					return ""
				}
				return formatHeaderScanProgressText(p)
			}).Style(
				s.MinWidth(0),
				s.FontSize(12),
				s.FontWeight(s.Medium),
				s.FontFeatures("tnum"),
				s.SingleLine(true),
				s.Ellipsis("…"),
			)

			// Subtle 2px progress track embedded along the bottom edge of the pill.
			ui.Box().
				Role(ui.RoleNone).
				Label("Header Scan Progress Pill Bar").
				PassThrough(true).
				Style(
					s.Position(s.Absolute),
					s.Left(0),
					s.Right(0),
					s.Bottom(0),
					s.Height(2),
					s.Overflow(s.Clip),
				).Children(func() {
				ui.Show(func() bool {
					_ = w.dataRev.Get()
					_, p, ok := w.activeScanProgress()
					return ok && p.ScrapeTotal > 0
				}, func() {
					ui.Box().
						Role(ui.RoleNone).
						Style(
							s.Height(2),
							ui.Animate(studio.RowTransition),
							s.Dynamic(func() s.Attr {
								_ = w.dataRev.Get()
								_, p, _ := w.activeScanProgress()
								return s.Of(
									s.Width(s.Percent(scrapeProgressPercent(p))),
									s.Background(colors().Brand),
								)
							}),
						)
				}, func() {
					renderIndeterminateBar(2, colors)
				})
			})
		})

		ui.PopoverBase(btn, open, func(panel ui.Element) {
			panel.Label("Header Scan Progress Popover")
			panel.Style(
				minimalPopoverPanelStyle(colors, 280),
				s.Padding(12, 14),
				s.Gap(8),
			)
			panel.Children(func() {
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
							_, p, ok := w.activeScanProgress()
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
					ui.Box().Role(ui.RoleNone).Style(s.Grow(1))
					ui.Show(func() bool {
						_ = w.dataRev.Get()
						name, _, ok := w.activeScanProgress()
						return ok && name != ""
					}, func() {
						ui.Text(func() string {
							_ = w.dataRev.Get()
							name, _, _ := w.activeScanProgress()
							return name
						}).Style(
							s.FontSize(11.5),
							s.NoShrink(true),
							s.SingleLine(true),
							s.Dynamic(func() s.Attr { return s.TextColor(colors().TextMuted) }),
						)
					})
				})

				ui.Text(func() string {
					_ = w.dataRev.Get()
					_, p, ok := w.activeScanProgress()
					if !ok {
						return ""
					}
					return formatScanProgressText(p)
				}).Style(
					s.Width(s.Fill),
					s.FontSize(12.5),
					s.FontWeight(s.Medium),
					s.FontFeatures("tnum"),
					s.LineHeight(1.35),
					s.MaxLines(2),
					s.Ellipsis("…"),
					s.TextAlign(s.Start),
					s.Dynamic(func() s.Attr { return s.TextColor(colors().TextPrimary) }),
				)

				ui.Box().
					Role(ui.RoleNone).
					Label("Header Scan Progress Popover Bar").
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
						_, p, ok := w.activeScanProgress()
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
									_, p, _ := w.activeScanProgress()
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
		ui.Row().Style(
			s.Width(s.Fill),
			s.Align(s.Center),
			s.Justify(s.Start),
			s.Gap(12),
			s.Dynamic(func() s.Attr {
				if isCompactLayout() {
					return s.Wrap(true)
				}
				return s.Attr{}
			}),
		).Children(func() {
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

			ui.Column().Style(
				s.Grow(1),
				s.Align(s.Start),
				s.Gap(2),
				s.Dynamic(func() s.Attr {
					if isCompactLayout() {
						return s.MinWidth(180)
					}
					return s.MinWidth(0)
				}),
			).Children(func() {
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
			Label("Section Title "+title).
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
				Label(actionLabel+" "+title).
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
