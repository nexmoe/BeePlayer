package welcome

import (
	"bytes"
	"container/list"
	"context"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"maps"
	"math"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/ffmpeg"
	"github.com/nexmoe/BeePlayer/internal/gamepad"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/platform"
	"github.com/nexmoe/BeePlayer/internal/pluginui"
	"github.com/nexmoe/BeePlayer/internal/review"
	"github.com/nexmoe/BeePlayer/internal/subtitle"
	"github.com/nexmoe/BeePlayer/internal/tvcontrol"
	"github.com/nexmoe/BeePlayer/internal/ui/components"
	"github.com/nexmoe/BeePlayer/internal/ui/streaminfo"
	"github.com/nexmoe/BeePlayer/internal/ui/studio"
	_ "golang.org/x/image/bmp"
	xdraw "golang.org/x/image/draw"
	_ "golang.org/x/image/webp"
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

type bitmapJob struct {
	key    string
	loader func(context.Context) (*ui.Bitmap, bool)
}

type welcomeCardSlotCache struct {
	registry    *pluginui.SlotRegistry
	rev         uint64
	badges      bool
	contextMenu bool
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

	mu   sync.Mutex
	win  *mygo.Window
	goos string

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
	posterJobs []bitmapJob

	catalogCtx      context.Context
	catalogCancel   context.CancelFunc
	catalogOrigins  []MediaCard
	episodeRoute    *ui.Signal[string]
	catalogWall     catalogWall
	catalogScope    *ui.Signal[string]
	catalogOrder    *ui.Signal[LibrarySort]
	libCache        libraryQueryCache
	refreshPending  atomic.Bool
	progressPending atomic.Bool

	pluginSearchRev      *ui.Signal[uint64]
	pluginSearchDebounce time.Duration
	pluginGroups         debouncedSearch[PluginSearchGroup]
	pluginFiles          debouncedSearch[BrowserEntry]
	syncPluginSearch     searchEntry[PluginSearchGroup]

	// UI-thread snapshots, shared by the page, sidebar and card renderers.
	sourceRev      uint64
	sourceProvider SourceBrowserProvider
	sourceItems    []SourceItem
	cardSlots      welcomeCardSlotCache

	poster         uiPoster
	pageScrolls    map[string]*ui.ScrollState
	playbackLaunch *ui.Signal[*playbackLaunch]

	selectedNav            *ui.Signal[string]
	searchQuery            *ui.Signal[string]
	searchSort             *ui.Signal[LibrarySort]
	searchInput            *ui.TextInputElement
	pendingSearchFocus     atomic.Bool
	detailID               *ui.Signal[string]
	detailCoverTag         *ui.Signal[string]
	detailSeason           *ui.Signal[int]
	detailEpisodeView      *ui.Signal[string]
	detailEpisodeDesc      *ui.Signal[bool]
	detailEpisodePage      *ui.Signal[int]
	detailEpisodeQuery     *ui.Signal[string]
	detailVersion          *ui.Signal[string]
	detailOverviewExpanded *ui.Signal[bool]
	spotlightIdx           *ui.Signal[int]
	recentsFilter          *ui.Signal[RecentsFilter]
	libraryCategory        *ui.Signal[LibraryCategory]
	libraryGridLimit       *ui.Signal[int]
	libraryFacets          *ui.Signal[map[string]string]
	libraryGenre           *ui.Signal[string]
	libraryRegion          *ui.Signal[string]
	libraryYear            *ui.Signal[int]
	librarySort            *ui.Signal[LibrarySort]
	libraryFilter          *ui.Signal[LibraryFilter]
	libraryFacetExpanded   *ui.Signal[map[string]bool]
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
	fileDragOver           bool
	dataDragOver           bool
	dataRev                *ui.Signal[uint64]
	progressRev            *ui.Signal[uint64]
	pluginRev              *ui.Signal[uint64]
	pluginRouteStack       *ui.Signal[[]string]
	statusBanner           *ui.Signal[string]

	sourceModalOpen    *ui.Signal[bool]
	sourceForm         *sourceFormState
	sourceSetup        *sourceSetupState
	sourcesSearchQuery *ui.Signal[string]
	sourcesFilter      *ui.Signal[SourcesFilter]
	deleteSourceOpen   *ui.Signal[bool]
	deleteSourceTarget *ui.Signal[SourceItem]
	deleteSourceErr    *ui.Signal[string]
	aboutState         *welcomeAboutState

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
	OnOpenFiles        func(paths []string)
	OnOpenURL          func(rawURL string)
	OnToggleBigScreen  func()
	OnLANPairCallbacks func() tvcontrol.LANPairCallbacks

	// Dual-mode Cinema Library | Studio Culling Workbench state.
	studio studioModeState

	// Embedded inline Settings route host (Layer 2 sidebar + content canvas).
	settingsMu  sync.RWMutex
	settings    SettingsHost
	settingsRev *ui.Signal[uint64]

	// Single-window embedded Player Route + MiniPlayer Bar + Inline Open URL modal.
	playerMu         sync.RWMutex
	playerHost       PlayerRouteHost
	playerRev        *ui.Signal[uint64]
	playerOpen       *ui.Signal[bool]
	playerMinimized  *ui.Signal[bool]
	openURLModalOpen *ui.Signal[bool]
	openURLInput     *ui.Signal[string]
	openURLCallback  func(rawURL string, enqueue bool)

	// Single-window Auxiliary Sheet Host (Layer 4 modal/bottom-sheet for desktop aux windows).
	auxSheetMu    sync.RWMutex
	auxSheetView  func()
	auxSheetOpen  *ui.Signal[bool]
	auxSheetTitle *ui.Signal[string]
	auxSheetRev   *ui.Signal[uint64]

	// LAN Phone QR Pairing Modal state.
	lanPairMu            sync.Mutex
	lanPairCallbacks     tvcontrol.LANPairCallbacks
	lanPairServer        *tvcontrol.LANPairServer
	lanPairServerFactory func(tvcontrol.LANPairCallbacks) *tvcontrol.LANPairServer
	lanPairOpen          *ui.Signal[bool]
	lanPairInfo          *ui.Signal[tvcontrol.PairingInfo]
	lanPairErr           *ui.Signal[string]
	lanPairStatus        *ui.Signal[string]
	lanPairEvents        *ui.Signal[[]string]

	// 10-foot TV / Big Screen state, spatial focus memory, long-press context menu, and input glyphs.
	bigScreen      *ui.Signal[bool]
	reducedGlass   *ui.Signal[bool]
	inputDevice    *ui.Signal[gamepad.InputDeviceKind]
	focusMemory    *tvcontrol.FocusMemory
	focusElMu      sync.Mutex
	focusEls       map[string]gamepadTarget
	focusedCard    CardContextTarget
	hasFocusedCard bool
	cardMenuOpen   *ui.Signal[bool]
	cardMenuTarget *ui.Signal[CardContextTarget]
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
		pluginSearchRev:        ui.NewSignal(uint64(0)),
		pluginSearchDebounce:   200 * time.Millisecond,
		pageScrolls:            make(map[string]*ui.ScrollState),
		playbackLaunch:         ui.NewSignal((*playbackLaunch)(nil)),
		selectedNav:            ui.NewSignal(NavHome),
		searchQuery:            ui.NewSignal(""),
		searchSort:             ui.NewSignal(SortRelevance),
		detailID:               ui.NewSignal(""),
		detailCoverTag:         ui.NewSignal(""),
		detailSeason:           ui.NewSignal(1),
		detailEpisodeView:      ui.NewSignal(episodeViewAuto),
		detailEpisodeDesc:      ui.NewSignal(false),
		detailEpisodePage:      ui.NewSignal(0),
		detailEpisodeQuery:     ui.NewSignal(""),
		detailVersion:          ui.NewSignal(""),
		detailOverviewExpanded: ui.NewSignal(false),
		spotlightIdx:           ui.NewSignal(0),
		recentsFilter:          ui.NewSignal(RecentsAll),
		libraryCategory:        ui.NewSignal(CategoryAll),
		episodeRoute:           ui.NewSignal(""),
		catalogScope:           ui.NewSignal(""), catalogOrder: ui.NewSignal(LibrarySort("")), catalogWall: catalogWall{rev: ui.NewSignal(uint64(0))},
		libraryGridLimit:       ui.NewSignal(libraryGridPageSize),
		libraryFacets:          ui.NewSignalFunc(map[string]string(nil), maps.Equal[map[string]string, map[string]string]),
		libraryGenre:           ui.NewSignal(""),
		libraryRegion:          ui.NewSignal(""),
		libraryYear:            ui.NewSignal(0),
		librarySort:            ui.NewSignal(SortRecentlyAdded),
		libraryFilter:          ui.NewSignal(FilterAll),
		libraryFacetExpanded:   ui.NewSignalFunc(map[string]bool(nil), maps.Equal[map[string]bool, map[string]bool]),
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
		progressRev:            ui.NewSignal(uint64(1)),
		pluginRev:              ui.NewSignal(uint64(1)),
		pluginRouteStack:       ui.NewSignalFunc([]string(nil), slices.Equal),
		statusBanner:           ui.NewSignal(""),
		sourceModalOpen:        ui.NewSignal(false),
		sourceForm:             newSourceFormState(),
		sourceSetup:            newSourceSetupState(),
		sourcesSearchQuery:     ui.NewSignal(""),
		sourcesFilter:          ui.NewSignal(SourcesFilterAll),
		deleteSourceOpen:       ui.NewSignal(false),
		deleteSourceTarget:     ui.NewSignalFunc(SourceItem{}, nil),
		deleteSourceErr:        ui.NewSignal(""),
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
		settings:               deps.Settings,
		settingsRev:            ui.NewSignal(uint64(0)),
		playerRev:              ui.NewSignal(uint64(0)),
		playerOpen:             ui.NewSignal(false),
		playerMinimized:        ui.NewSignal(false),
		openURLModalOpen:       ui.NewSignal(false),
		openURLInput:           ui.NewSignal(""),
		auxSheetOpen:           ui.NewSignal(false),
		auxSheetTitle:          ui.NewSignal(""),
		auxSheetRev:            ui.NewSignal(uint64(0)),
		lanPairOpen:            ui.NewSignal(false),
		lanPairInfo:            ui.NewSignalFunc(tvcontrol.PairingInfo{}, nil),
		lanPairErr:             ui.NewSignal(""),
		lanPairStatus:          ui.NewSignal(""),
		lanPairEvents:          ui.NewSignalFunc([]string(nil), slices.Equal),
		bigScreen:              ui.NewSignal(platform.IsTVOrBigScreen()),
		reducedGlass:           ui.NewSignal(false),
		inputDevice:            ui.NewSignal(gamepad.DeviceKeyboard),
		focusMemory:            tvcontrol.NewFocusMemory(128),
		focusEls:               make(map[string]gamepadTarget),
		cardMenuOpen:           ui.NewSignal(false),
		cardMenuTarget:         ui.NewSignalFunc(CardContextTarget{}, nil),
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

// Refresh shares one pending UI post across all providers. Clear the flag
// before reading so that a change during the refresh gets another turn.
func (w *WelcomeWindow) Refresh() {
	if !w.refreshPending.CompareAndSwap(false, true) {
		return
	}
	w.poster.post(func() {
		w.refreshPending.Store(false)
		w.progressPending.Store(false)
		nextData := w.dataRev.Peek() + 1
		nextProg := w.progressRev.Peek() + 1
		w.libCache.invalidate()
		previousCount := len(w.sourceItems)
		sources := w.sourcesForRev(nextProg)
		w.reconcileSourceStatuses(sources)
		// A removal handler may still see the previous revision's snapshot.
		// Clear a stale query/filter before publishing the smaller source list.
		if len(sources) < previousCount {
			if len(sources) == 0 {
				w.sourcesSearchQuery.Set("")
			}
			if filter := w.sourcesFilter.Peek(); filter != SourcesFilterAll && countSourcesForFilter(sources, filter) == 0 {
				w.sourcesFilter.Set(SourcesFilterAll)
			}
		}
		w.progressRev.Set(nextProg)
		w.dataRev.Set(nextData)
	})
}

// RefreshProgress updates lightweight scan/scrape progress indicators without
// invalidating libCache or triggering a full Library Grid / Home rebuild.
func (w *WelcomeWindow) RefreshProgress() {
	if !w.progressPending.CompareAndSwap(false, true) {
		return
	}
	w.poster.post(func() {
		w.progressPending.Store(false)
		nextProg := w.progressRev.Peek() + 1
		sources := w.sourcesForRev(nextProg)
		w.reconcileSourceStatuses(sources)
		w.progressRev.Set(nextProg)
	})
}

// SetSettingsHost attaches (or replaces) the embedded Settings host rendered
// when WelcomeWindow navigates to NavSettings.
func (w *WelcomeWindow) SetSettingsHost(host SettingsHost) {
	w.settingsMu.Lock()
	w.settings = host
	w.settingsMu.Unlock()
	if w.settingsRev != nil {
		w.poster.post(func() {
			w.settingsRev.Set(w.settingsRev.Peek() + 1)
		})
	}
}

func (w *WelcomeWindow) settingsHost() SettingsHost {
	w.settingsMu.RLock()
	defer w.settingsMu.RUnlock()
	return w.settings
}

// OpenSettings navigates inline to the main window's Settings route (NavSettings),
// optionally selecting pageID. When running in Studio Mode, it exits Studio Mode
// back to the Cinema shell so the two-layer Settings sidebar is immediately visible.
func (w *WelcomeWindow) OpenSettings(pageID string) {
	if w.isStudioModePeek() {
		w.SetWorkspaceMode(review.ModeCinema)
	}
	if host := w.settingsHost(); host != nil {
		alreadyInSettings := w.selectedNav.Peek() == NavSettings && w.detailID.Peek() == ""
		if pageID != "" {
			host.SelectPage(pageID)
		} else if alreadyInSettings {
			host.ResetCompactRoot()
		} else {
			host.OnEnterSettings()
		}
		w.selectNavInternal(NavSettings, true)
		return
	}
	if w.deps.Actions.OpenSettingsWindow != nil {
		w.deps.Actions.OpenSettingsWindow(pageID)
		return
	}
	w.selectNavInternal(NavSettings, false)
}

// Show creates (if needed) and focuses the WelcomeWindow.
func (w *WelcomeWindow) Show() *mygo.Window {
	w.Refresh()
	w.refreshDefaultPlayerStatus()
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
		BackgroundColor:      welcomeWindowBgHex(pref),
		TitleBarStyle:        mygo.TitleBarHiddenInset,
		HideWindowButtons:    w.useCustomWindowControls(),
		TrafficLightPosition: &mygo.Point{X: 14, Y: 10},
		StateKey:             "beeplayer.welcome",
		Content:              ui.View(w.View()),
	})
	w.mu.Lock()
	w.win = win
	w.mu.Unlock()

	win.OnFileDrop(func(e *mygo.FileDropEvent) {
		if e == nil || len(e.Paths) == 0 || w.IsPlayerFullScreen() {
			return
		}
		w.handleDroppedPaths(e.Paths)
	})
	win.OnClosed(func() {
		w.stopLANPairServer()
		w.cancelCatalogQueries()
		w.cancelPluginSearch()
		w.clearScanDoneTimers()
		w.clearDefaultPlayerTimer()
		w.sourceForm.cancelMediaAuth()
		if host := w.settingsHost(); host != nil {
			host.Close()
		}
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
	w.stopLANPairServer()
	w.closeSourceSetup()
	w.cancelCatalogQueries()
	w.cancelPluginSearch()
	w.clearScanDoneTimers()
	w.clearDefaultPlayerTimer()
	w.sourceForm.cancelMediaAuth()
	if host := w.settingsHost(); host != nil {
		host.Close()
	}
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
	if id, ok := ParseSourceNavID(navID); ok {
		if src, ok := w.findSource(id); ok && w.prepareSavedSource(src, func() { w.selectNavInternal(navID, false) }) {
			return
		}
	}
	w.selectNavInternal(navID, false)
}

func (w *WelcomeWindow) selectNavInternal(navID string, settingsPrepared bool) {
	if navID == "" {
		navID = NavHome
	}
	if route, ok := ParsePluginNavID(navID); ok {
		w.NavigatePluginRoute(route)
		return
	}
	switch navID {
	case NavSources:
		// A provider can finish restoring before the window subscribes to
		// source changes. Revalidate once on entry, not for every card.
		w.sourceProvider = nil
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
	prev := w.selectedNav.Peek()
	if navID == NavSettings && !settingsPrepared && prev != NavSettings {
		if host := w.settingsHost(); host != nil {
			host.OnEnterSettings()
		}
	}
	w.pluginRouteStack.Set(nil)
	w.detailID.Set("")
	w.closeRematchDialog()
	w.searchQuery.Set("")
	w.searchSort.Set(SortRelevance)
	w.selectedNav.Set(navID)
	if srcID, ok := ParseSourceNavID(navID); ok {
		w.openSourceDir(srcID, "")
	}
}

func isLibraryNav(nav string) bool {
	switch nav {
	case NavAllMedia, NavRecents, NavMovies, NavSeries, NavVideos, NavFavorites:
		return true
	default:
		return false
	}
}

func (w *WelcomeWindow) effectiveBrowseNav() string {
	nav := w.selectedNav.Get()
	// Once in Library, typing changes the results, not the mounted route.
	if !isLibraryNav(nav) && strings.TrimSpace(w.searchQuery.Get()) != "" {
		return NavAllMedia
	}
	return nav
}

// OpenLibrarySearch navigates directly to the Media Library page and focuses
// the Library search input so queries run natively against the Library.
// When on the inline Settings route, it focuses the Settings search input instead.
func (w *WelcomeWindow) OpenLibrarySearch() {
	if w.isStudioModePeek() {
		return
	}
	if w.detailID.Peek() == "" && w.selectedNav.Peek() == NavSettings {
		if host := w.settingsHost(); host != nil {
			host.FocusSearch()
			return
		}
	}
	if w.detailID.Peek() != "" {
		w.PopDetail()
	}
	w.closeRematchDialog()
	if !isLibraryNav(w.selectedNav.Peek()) {
		w.libraryCategory.Set(CategoryAll)
		w.resetLibraryFilters()
		w.pluginRouteStack.Set(nil)
		w.selectedNav.Set(NavAllMedia)
	}
	w.requestLibrarySearchFocus()
}

func (w *WelcomeWindow) requestLibrarySearchFocus() {
	w.pendingSearchFocus.Store(true)
	if inp := w.searchInput; inp != nil {
		w.pendingSearchFocus.Store(false)
		inp.Focus()
		return
	}
	if c := ui.Current(); c != nil {
		c.Post(func() {
			if inp := w.searchInput; inp != nil && w.pendingSearchFocus.Swap(false) {
				inp.Focus()
			}
		})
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
	if w.detailID.Peek() == "" || !slices.ContainsFunc(w.catalogOrigins, func(c MediaCard) bool { return c.ID == mediaID }) {
		w.catalogOrigins = w.catalogWall.origins[mediaID]
	}
	w.episodeRoute.Set("")
	w.detailCoverTag.Set(coverTag)
	w.detailOverviewExpanded.Set(false)
	w.detailEpisodeView.Set(episodeViewAuto)
	w.detailEpisodeDesc.Set(false)
	w.detailEpisodeQuery.Set("")
	w.detailEpisodePage.Set(0)
	w.closeRematchDialog()
	if w.deps.Library != nil {
		if det, ok := w.deps.Library.GetDetail(mediaID); ok && det != nil {
			if enricher, ok := w.deps.Library.(interface{ EnrichOnOpen(*MediaDetail) }); ok && !catalogMediaID(mediaID) {
				enricher.EnrichOnOpen(det)
			}
			if len(det.Seasons) > 0 {
				selectedSeason := det.Seasons[0].Number
				if ep, ok := detailSmartTargetEpisode(det); ok {
					selectedSeason = ep.SeasonNum
				}
				w.detailSeason.Set(selectedSeason)
				if activeSeason := detailSeasonByNumber(det, selectedSeason); activeSeason != nil {
					w.detailEpisodePage.Set(initialEpisodePageForSeason(activeSeason, false))
				}
			} else {
				w.detailSeason.Set(1)
			}
			if len(det.Versions) > 0 && !catalogMediaID(mediaID) {
				w.detailVersion.Set(det.Versions[0].ID)
			} else {
				w.detailVersion.Set("")
			}
		}
	}
	// Publish navigation once the first frame can show the active scrape.
	w.detailID.Set(mediaID)
}

// PopDetail returns from the detail view to the underlying navigation page, restoring scroll position.
func (w *WelcomeWindow) PopDetail() {
	w.detailID.Set("")
	w.detailOverviewExpanded.Set(false)
	w.closeRematchDialog()
	w.restoreRememberedFocus()
}

// NavigateBack handles Back button / Esc / Cmd+[ navigation.
func (w *WelcomeWindow) NavigateBack() bool {
	if w.HasCardContextMenu() {
		w.CloseCardContextMenu()
		return true
	}
	if w.IsLANPairModalOpen() {
		w.CloseLANPairModal()
		return true
	}
	if w.HasAuxSheet() {
		w.CloseAuxSheet()
		return true
	}
	if w.openURLModalOpen != nil && w.openURLModalOpen.Peek() {
		w.closeInlineURLDialog()
		return true
	}
	if w.IsPlayerFullScreen() {
		w.ClosePlayer()
		return true
	}
	if w.deleteSourceOpen.Peek() {
		w.closeDeleteSourceDialog()
		return true
	}
	if w.sourceSetup.open.Peek() {
		w.closeSourceSetup()
		return true
	}
	if w.sourceModalOpen.Peek() {
		w.closeSourceModal()
		return true
	}
	if w.rematchOpen.Peek() {
		w.closeRematchDialog()
		return true
	}
	if w.detailID.Peek() != "" {
		w.PopDetail()
		return true
	}
	if w.selectedNav.Peek() == NavSettings {
		if host := w.settingsHost(); host != nil && host.NavigateBack() {
			return true
		}
	}
	if strings.TrimSpace(w.searchQuery.Peek()) != "" {
		w.searchQuery.Set("")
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

// Search retains the synchronous API for callers that need all groups at once.
// The grid uses searchLocal and schedules live providers separately.
func (w *WelcomeWindow) Search(query string) SearchResults {
	q := strings.TrimSpace(query)
	if q == "" {
		return SearchResults{}
	}
	out := w.searchMediaAndRecents(q)
	if w.deps.Sources != nil {
		out.Files = w.deps.Sources.SearchFiles(q)
	}
	if fn := w.pluginSearchProvidersFn(); fn != nil {
		out.PluginGroups = fn(q)
	}
	return out
}

func (w *WelcomeWindow) searchMediaAndRecents(q string) SearchResults {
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

	return out
}

type searchKey struct {
	query     string
	pluginRev uint64
	dataRev   uint64 // Only file results depend on the local catalog.
}

type searchEntry[T any] struct {
	key   searchKey
	items []T
}

// Slot providers and live VFS sources publish independently. A slow source
// cannot hold up another group, and media refreshes don't restart slot queries.
type debouncedSearch[T any] struct {
	mu     sync.Mutex
	key    searchKey
	timer  *time.Timer
	cancel context.CancelFunc
	cache  []searchEntry[T]
}

func (s *debouncedSearch[T]) stopLocked() {
	if s.cancel != nil {
		s.timer.Stop()
		s.cancel()
		s.timer, s.cancel = nil, nil
	}
}

func (s *debouncedSearch[T]) stop() {
	s.mu.Lock()
	s.stopLocked()
	s.mu.Unlock()
}

func (w *WelcomeWindow) cancelPluginSearch() {
	w.pluginGroups.stop()
	w.pluginFiles.stop()
}

func (s *debouncedSearch[T]) lookup(w *WelcomeWindow, key searchKey, run func(context.Context) []T) ([]T, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.cancel != nil && s.key == key {
		return nil, true
	}
	s.stopLocked()
	for _, entry := range s.cache {
		if entry.key == key {
			return entry.items, false
		}
	}

	ctx, cancel := context.WithCancel(context.Background())
	s.key, s.cancel = key, cancel
	s.timer = time.AfterFunc(w.pluginSearchDebounce, func() {
		if ctx.Err() != nil {
			return
		}
		items := run(ctx)
		if ctx.Err() != nil {
			return
		}
		w.poster.postIfBound(func() {
			// A newer query (even a second visit to the same string) or a
			// closed view can supersede this reply while it waits in the UI queue.
			s.mu.Lock()
			if ctx.Err() != nil {
				s.mu.Unlock()
				return
			}
			s.stopLocked()
			if w.libraryCategory.Peek() != CategoryAll || strings.TrimSpace(w.searchQuery.Peek()) != key.query ||
				w.pluginRev.Peek() != key.pluginRev || key.dataRev != 0 && w.dataRev.Peek() != key.dataRev {
				s.mu.Unlock()
				return
			}
			if len(s.cache) == 32 {
				s.cache = slices.Delete(s.cache, 0, 1)
			}
			s.cache = append(s.cache, searchEntry[T]{key: key, items: items})
			s.mu.Unlock()
			w.pluginSearchRev.Set(w.pluginSearchRev.Peek() + 1)
		})
	})
	return nil, true
}

func (w *WelcomeWindow) searchPlugins(rev, pluginRev uint64, query string, res *SearchResults) bool {
	w.pluginSearchRev.Get()
	key := searchKey{query: query, pluginRev: pluginRev}
	loading := false
	if fn := w.deps.PluginSearchProvidersCtx; fn != nil {
		res.PluginGroups, loading = w.pluginGroups.lookup(w, key, func(ctx context.Context) []PluginSearchGroup {
			return fn(ctx, query)
		})
	} else if fn := w.pluginSearchProvidersFn(); fn != nil {
		// Legacy embedders expose only the synchronous provider.
		if w.syncPluginSearch.key != key {
			w.syncPluginSearch = searchEntry[PluginSearchGroup]{key: key, items: fn(query)}
		}
		res.PluginGroups = w.syncPluginSearch.items
	}
	if source, ok := w.deps.Sources.(splitFileSearcher); ok {
		key.dataRev = rev
		local := res.Files
		extra, pending := w.pluginFiles.lookup(w, key, func(ctx context.Context) []BrowserEntry {
			return source.SearchPluginFiles(ctx, query, local)
		})
		if len(extra) > 0 {
			res.Files = append(slices.Clip(local), extra...)
		}
		loading = loading || pending
	}
	return loading
}

func (w *WelcomeWindow) readThemePref() config.Theme {
	if w.deps.Config == nil {
		return config.ThemeDark
	}
	return config.Theme(w.deps.Config.Int(config.KeyThemeMaterial))
}

func welcomeWindowBgHex(pref config.Theme) string {
	switch pref {
	case config.ThemeLight:
		return "#FFFFFF"
	case config.ThemeDark:
		return "#0A0A0A"
	default:
		if mygo.Theme.IsDark() {
			return "#0A0A0A"
		}
		return "#FFFFFF"
	}
}

func (w *WelcomeWindow) applyWindowTheme(pref config.Theme, forceDark bool) {
	w.mu.Lock()
	win := w.win
	w.mu.Unlock()
	if win != nil && !win.IsDestroyed() {
		if forceDark {
			win.SetWindowButtonsTheme(mygo.ThemeDark)
			_ = win.SetBackgroundColor("#0B0C10")
			return
		}
		win.SetWindowButtonsTheme(studio.WindowButtonsTheme(pref))
		_ = win.SetBackgroundColor(welcomeWindowBgHex(pref))
	}
}

func (w *WelcomeWindow) recentEntries() []model.HistoryEntry {
	if w.deps.History == nil {
		return nil
	}
	return w.deps.History.Entries()
}

func (w *WelcomeWindow) sources() []SourceItem {
	return w.sourcesForRev(w.progressRev.Peek())
}

// Prepare the next snapshot before publishing dataRev so scan notices and
// the first render of the revision use the same source list.
func (w *WelcomeWindow) sourcesForRev(rev uint64) []SourceItem {
	provider := w.deps.Sources
	if w.sourceRev != rev || !sameProvider(w.sourceProvider, provider) {
		w.sourceItems = nil
		if provider != nil {
			w.sourceItems = provider.ListSources()
		}
		w.sourceRev, w.sourceProvider = rev, provider
	}
	return w.sourceItems
}

func (w *WelcomeWindow) hasConfiguredSources() bool {
	return len(w.sources()) > 0
}

// Home and Library already track pluginRev on their enclosing dynamic views.
// Check both card slots in one snapshot, including conditional mutations.
func (w *WelcomeWindow) welcomeCardSlots() welcomeCardSlotCache {
	slots, rev := w.pluginSlots(), w.pluginRev.Peek()
	if w.cardSlots.registry == slots && w.cardSlots.rev == rev {
		return w.cardSlots
	}
	cache := welcomeCardSlotCache{registry: slots, rev: rev}
	if slots != nil {
		for _, mut := range slots.Snapshot().Mutations {
			switch mut.SlotID {
			case pluginui.SlotWelcomeCardBadges:
				cache.badges = true
			case pluginui.SlotWelcomeCardContextMenu:
				cache.contextMenu = true
			}
		}
	}
	w.cardSlots = cache
	return cache
}

func (w *WelcomeWindow) hasWelcomeCardBadgeSlots() bool {
	return w.welcomeCardSlots().badges
}

func (w *WelcomeWindow) scrollFor(key string) *ui.ScrollState {
	if sc, ok := w.pageScrolls[key]; ok {
		return sc
	}
	sc := ui.NewScrollState()
	w.pageScrolls[key] = sc
	return sc
}

func (w *WelcomeWindow) syncDragOver() {
	if w.dragOver == nil {
		return
	}
	w.dragOver.Set((w.fileDragOver || w.dataDragOver) && !w.IsPlayerFullScreen())
}

func (w *WelcomeWindow) setFileDragOver(over bool) {
	w.fileDragOver = over
	w.syncDragOver()
}

func (w *WelcomeWindow) setDataDragOver(over bool) {
	w.dataDragOver = over
	w.syncDragOver()
}

func (w *WelcomeWindow) clearDragOver() {
	w.fileDragOver = false
	w.dataDragOver = false
	if w.dragOver != nil {
		w.dragOver.Set(false)
	}
}

func normalizeDroppedPaths(paths []string) []string {
	if len(paths) == 0 {
		return nil
	}
	out := make([]string, 0, len(paths))
	seen := make(map[string]struct{}, len(paths))
	for _, raw := range paths {
		p := strings.TrimSpace(raw)
		if p == "" {
			continue
		}
		if u, err := url.Parse(p); err == nil && strings.EqualFold(u.Scheme, "file") {
			if u.Host == "" || strings.EqualFold(u.Host, "localhost") {
				decoded := u.Path
				if unescaped, err := url.PathUnescape(decoded); err == nil && unescaped != "" {
					decoded = unescaped
				}
				if decoded != "" {
					local := filepath.FromSlash(decoded)
					if runtime.GOOS == "windows" && len(local) > 2 && local[0] == '\\' && local[2] == ':' {
						local = local[1:]
					}
					p = local
				}
			}
		}
		if _, dup := seen[p]; dup {
			continue
		}
		seen[p] = struct{}{}
		out = append(out, p)
	}
	return out
}

func (w *WelcomeWindow) handleDroppedPaths(paths []string) {
	w.clearDragOver()
	clean := normalizeDroppedPaths(paths)
	if len(clean) == 0 {
		return
	}
	w.playFiles(clean)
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
	if w.deps.Actions.LaunchPlayback != nil {
		w.launchPlayback(raw)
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
	w.OpenSettings("")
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
		w.refreshDefaultPlayerStatus()
		w.bindPluginSubscriptions()
		w.watchLibraryGridLimit()
		viewCtx, viewCancel := context.WithCancel(context.Background())
		if curBig := platform.IsTVOrBigScreen(); w.bigScreen.Peek() != curBig {
			w.poster.post(func() {
				w.bigScreen.Set(curBig)
			})
		}
		unsubBigScreen := platform.WatchTVOrBigScreen(func() {
			on := platform.IsTVOrBigScreen()
			w.poster.post(func() {
				w.bigScreen.Set(on)
			})
		})
		ui.OnCleanup(func() {
			unsubBigScreen()
			w.stopLANPairServer()
			viewCancel()
			w.cancelPluginSearch()
			// A post queued on the old view may never run after teardown.
			w.refreshPending.Store(false)
			w.progressPending.Store(false)
			w.cardSlots = welcomeCardSlotCache{}
			w.clearDragOver()
			w.clearScanDoneTimers()
			w.clearDefaultPlayerTimer()
			w.sourceForm.cancelMediaAuth()
			w.unbindPluginSubscriptions()
		})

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

		// Show may have cached an empty registry before startup restoration.
		// Subscribe before taking the initial snapshot so a change cannot slip
		// between the first read and the subscription.
		w.sourceProvider = nil
		w.reconcileSourceStatuses(w.sources())

		c := ui.Current()
		var titleBar ui.Reader[ui.TitleBar]
		var sysDark ui.Reader[bool]
		if c != nil {
			titleBar = c.TitleBar()
			// Subscribe to locale changes so switching language refreshes Welcome in place.
			_ = c.Locale()
			sysDark = ui.NewMemo(func() bool { return c.Theme().Dark })
			ui.Effect(func() {
				c.SetSpatialFocus(w.isBigScreen())
			})
			ui.OnCleanup(func() {
				if !platform.IsTVOrBigScreen() {
					c.SetSpatialFocus(false)
				}
			})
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
			w.applyWindowTheme(pref, w.isStudioModeTracked())
			if pool := w.pluginSurfaces(); pool != nil {
				osDark := true
				if sysDark != nil {
					osDark = sysDark.Get()
				}
				pool.SyncThemeAll(w.effectiveThemeSnapshot(pref, osDark, pluginui.SurfaceStyleStudio))
			}
		})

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
		})

		// Global Welcome keyboard shortcuts.
		ui.Shortcut(ui.Cmd, ui.KeyK, w.OpenLibrarySearch)
		ui.Shortcut(ui.Cmd, ui.KeyF, w.OpenLibrarySearch)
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

		dropOpts := transfer.DropOptions{Formats: []transfer.Format{transfer.URIList, transfer.FileList}}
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
			OnFileDragOver(w.setFileDragOver).
			OnFileDrop(func(files []string) {
				if w.IsPlayerFullScreen() {
					w.clearDragOver()
					return
				}
				w.handleDroppedPaths(files)
			}).
			OnDataDragOver(func(_ transfer.Offer, over bool) {
				w.setDataDragOver(over)
			}).
			OnDataDrop(dropOpts, func(drop transfer.Drop) {
				w.clearDragOver()
				if w.IsPlayerFullScreen() {
					return
				}
				if files, err := drop.Data.Files(); err == nil && len(files) > 0 {
					w.handleDroppedPaths(files)
					return
				}
				if urls, err := drop.Data.URLs(); err == nil && len(urls) > 0 {
					w.handleDroppedPaths(urls)
				}
			}).
			Children(func() {
				// Cinema Mode: VidBee desktop 80 DIP icon-rail sidebar + Media Library views.
				ui.Show(func() bool { return !w.isStudioModeTracked() }, func() {
					isImmersiveDetail := func() bool {
						return w.detailID.Get() != ""
					}
					isImmersiveHome := func() bool {
						if w.detailID.Get() != "" {
							return false
						}
						nav := w.effectiveBrowseNav()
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

					// Persistent 80 DIP icon-rail sidebar on desktop (>= 680 DIP) or iPhone Duo vertical bar (left side).
					ui.Show(func() bool { return !isCompactLayout() && !isRightAlignedRail() }, func() {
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
								// Persistent single-row minimalist header bar (hidden on NavSettings, which
								// renders its own two-layer sidebar header + page title bar).
								ui.Show(func() bool { return w.effectiveBrowseNav() != NavSettings }, func() {
									w.renderHeaderBar(titleBar, colors, isImmersiveHome)
								})

								ui.Dynamic(func() {
									nav := w.effectiveBrowseNav()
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
									case NavSettings:
										w.renderSettingsView(colors)
									case NavAbout:
										w.renderAboutView(viewCtx, colors)
									default:
										w.renderHomeView(viewCtx, colors)
									}
								})
							})
						})
					})

					// Right-aligned 80 DIP Cinema icon rail when iPhone Duo reports VerticalBar == SideRight.
					ui.Show(isRightAlignedRail, func() {
						w.renderWelcomeSidebarRail(titleBar, colors, isImmersiveAny)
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
										s.Left(currentRailLeftOffset()),
										s.Right(currentRailRightOffset()),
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

				// Safe Delete Source confirmation dialog
				w.renderDeleteSourceDialog(colors)
				w.renderSourceSetup(colors)

				// Interactive Rematch metadata dialog
				w.renderRematchDialog(viewCtx, colors)

				// Full-window drag-and-drop overlay
				w.renderDragOverlay(colors)

				// Persistent Cupertino MiniPlayer bar when playback is minimized in single-window mode
				w.renderMiniPlayerBar(colors)

				w.renderPlaybackLaunchStatus(colors)

				// Full-screen embedded Player Route (single-window mobile/TV)
				w.renderPlayerRouteOverlay()

				// Inline Open URL modal dialog (single-window mobile/TV)
				w.renderInlineOpenURLModal(colors)

				// Adaptive input glyph legend bar in Big Screen / TV mode
				w.renderInputGlyphLegendBar(colors)

				// Single-window auxiliary tool sheet overlay (ZIndex 26, above PlayerRoute)
				w.renderAuxSheetOverlay(colors)

				// LAN Phone QR pairing modal (ZIndex 27)
				w.renderLANPairModal(colors)

				// Inline TV long-press card context menu (ZIndex 28)
				w.renderCardContextMenuOverlay(colors)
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

		findIdx := func(id string) int {
			for i, opt := range options {
				if opt.id == id {
					return i
				}
			}
			return 0
		}
		idxSig := ui.NewSignal(findIdx(ui.Untrack(activeID)))
		ui.Watch(activeID, func(cur, _ string) {
			if i := findIdx(cur); i != idxSig.Peek() {
				idxSig.Set(i)
			}
		})
		ui.Watch(idxSig.Get, func(cur, prev int) {
			if cur != prev && cur >= 0 && cur < len(options) && onSelect != nil {
				if ui.Untrack(activeID) != options[cur].id {
					onSelect(options[cur].id)
				}
			}
		})
		tabs := ui.TabsBase(idxSig)

		platterStyle := tvTabBarPlatterStyle(colors)
		borderOffset := float32(1)
		pillTop := float32(3)
		pillH := float32(30)
		pillR := float32(15)
		padH := float32(14)
		fontSize := float32(13)
		if compact {
			// Compact mode: borderless iOS-style category pills that bleed smoothly to the
			// screen edge inside the horizontal scroll strip without a hard outer box slicing text.
			platterStyle = s.Of(
				s.Height(36),
				s.Gap(4),
				s.BorderWidth(0),
				s.Background(s.Transparent),
				s.Align(s.Center),
				s.NoShrink(true),
				s.Dynamic(func() s.Attr {
					px := currentPagePadX()
					return s.Padding(2, px, 2, px)
				}),
			)
			borderOffset = 0
			pillTop = 2
			pillH = 32
			pillR = 16
			padH = 11
			fontSize = 12.5
		}
		platter := tabs.List.
			Label(label).
			Style(
				s.Position(s.Relative),
				s.Direction(s.Horizontal),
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
			// Position relative to the platter's inner content box (accounting for 1 DIP border on desktop).
			relX := er.X - (pr.X + borderOffset)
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
						s.Top(pillTop),
						s.Left(0),
						s.Height(pillH),
						s.Radius(pillR),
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

			// Layer 1: Interactive TabsBase tabs (full Left/Right/Home/End keyboard & tvOS focus).
			for _, opt := range options {
				o := opt
				isActive := func() bool { return activeID() == o.id }
				btn := tabs.Tab().
					Label(o.label).
					Style(
						s.Position(s.Relative),
						s.ZIndex(1),
						s.Height(pillH),
						s.MinHeight(pillH),
						s.Padding(0, padH),
						s.Radius(pillR),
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
							s.FontSize(fontSize),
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

	renderStrip := func(compact bool) {
		ui.Box().
			Role(ui.RoleNone).
			Scrollbars(false).
			Style(
				s.Width(s.Fill),
				s.MinWidth(0),
				s.Overflow(s.ScrollX),
			).Children(func() {
			renderPlatter(compact)
		})
	}
	ui.Show(isCompactLayout, func() { renderStrip(true) }, func() {
		if len(options) > 6 {
			renderStrip(false)
			return
		}
		renderPlatter(false)
	})
}

// renderUnderlineSlidingTabBar renders a clean, borderless editorial tab bar
// with a spring-animated horizontal underline indicator beneath the active tab.
// Using an underline indicator instead of a filled capsule visually distinguishes
// Tier-1 page category tabs from the pill-active expanded filter rows below.
func renderUnderlineSlidingTabBar(
	label string,
	options []tvTabOption,
	activeID func() string,
	onSelect func(id string),
	colors func() studio.Colors,
	surfaces ...tabSurface,
) {
	renderRow := func(compact bool) {
		barX := ui.NewAnimated(float32(0), tvTabPillSpring)
		barW := ui.NewAnimated(float32(0), tvTabPillSpring)
		placed := ui.NewSignal(false)
		tabEls := make(map[string]ui.Element, len(options))

		findIdx := func(id string) int {
			for i, opt := range options {
				if opt.id == id {
					return i
				}
			}
			return 0
		}
		idxSig := ui.NewSignal(findIdx(ui.Untrack(activeID)))
		ui.Watch(activeID, func(cur, _ string) {
			if i := findIdx(cur); i != idxSig.Peek() {
				idxSig.Set(i)
			}
		})
		ui.Watch(idxSig.Get, func(cur, prev int) {
			if cur != prev && cur >= 0 && cur < len(options) && onSelect != nil {
				if ui.Untrack(activeID) != options[cur].id {
					onSelect(options[cur].id)
				}
			}
		})
		tabs := ui.TabsBase(idxSig)

		rowH := float32(40)
		rowPad := s.Padding(0)
		if compact {
			rowH = 38
			rowPad = s.Dynamic(func() s.Attr {
				px := currentPagePadX()
				return s.Padding(0, px, 0, px)
			})
		}

		strip := tabs.List.
			Label(label).
			Style(
				s.Position(s.Relative),
				s.Direction(s.Horizontal),
				s.Height(rowH),
				s.Align(s.Center),
				s.Justify(s.Start),
				s.NoShrink(true),
				rowPad,
				s.Dynamic(func() s.Attr {
					if compact {
						return s.Gap(20)
					}
					if vw := viewportWidth(); vw > 0 && vw < 1200 {
						return s.Gap(15)
					}
					return s.Gap(24)
				}),
			)

		syncBar := func(id string, animate bool) bool {
			if !strip.Valid() {
				return false
			}
			el, ok := tabEls[id]
			if !ok || !el.Valid() {
				return false
			}
			sr, er := strip.Bounds(), el.Bounds()
			if sr.W <= 0 || er.W <= 0 {
				return false
			}
			relX := er.X - sr.X
			if relX < 0 {
				relX = 0
			}
			if animate && placed.Peek() {
				barX.Set(relX)
				barW.Set(er.W)
			} else {
				barX.Jump(relX)
				barW.Jump(er.W)
			}
			if !placed.Peek() {
				placed.Set(true)
			}
			return true
		}

		revealActive := func(id string) {
			if el, ok := tabEls[id]; ok && (compact || len(options) > 7) {
				el.ScrollIntoView(ui.ScrollIntoViewOptions{NearestContainer: true})
			}
		}
		stripSize := strip.Size()
		ui.Watch(stripSize.Get, func(_, _ ui.Size) {
			id := ui.Untrack(activeID)
			syncBar(id, false)
			revealActive(id)
		})
		ui.Watch(activeID, func(cur, prev string) {
			if cur == prev {
				return
			}
			syncBar(cur, true)
			revealActive(cur)
		})

		strip.Children(func() {
			// Spring-animated bottom horizontal bar tracking the active tab.
			ui.Show(placed.Get, func() {
				ui.Box().
					Role(ui.RoleNone).
					Label(label+" Active Bar").
					PassThrough(true).
					Style(
						s.Position(s.Absolute),
						s.Bottom(1),
						s.Left(0),
						s.Height(3),
						s.Radius(1.5),
						s.ZIndex(2),
						s.Dynamic(func() s.Attr {
							sc := colors()
							return s.Of(
								s.X(barX.Get()),
								s.Width(barW.Get()),
								s.Background(sc.TextPrimary),
							)
						}),
					)
			})

			for _, opt := range options {
				o := opt
				isActive := func() bool { return activeID() == o.id }
				btn := tabs.Tab().
					Label(o.label).
					Style(
						s.Position(s.Relative),
						s.ZIndex(1),
						s.Height(rowH),
						s.MinHeight(rowH),
						s.Padding(0, 0, 2, 0),
						s.Align(s.Center),
						s.Justify(s.Center),
						s.NoShrink(true),
						s.Cursor(s.CursorPointer),
						s.Background(s.Transparent),
						ui.Animate(studio.NavTransition),
						s.Dynamic(func() s.Attr {
							sc := colors()
							if isActive() {
								return s.TextColor(sc.TextPrimary)
							}
							return s.Of(
								s.TextColor(sc.TextSecondary),
								s.Hover(s.TextColor(sc.TextPrimary)),
								s.Focused(s.TextColor(sc.TextPrimary)),
							)
						}),
					)
				btn.Children(func() {
					native := func() {
						ui.Text(o.label).
							Role(ui.RoleNone).
							Style(
								s.SingleLine(true),
								s.Dynamic(func() s.Attr {
									fs := float32(15.5)
									if compact {
										fs = 14.5
									} else if vw := viewportWidth(); vw > 0 && vw < 1200 {
										fs = 14
									}
									if isActive() {
										return s.Of(s.FontSize(fs), s.FontWeight(s.Semibold))
									}
									return s.Of(s.FontSize(fs), s.FontWeight(s.Medium))
								}),
							)
					}
					if len(surfaces) > 0 {
						surfaces[0](o, colors, native)
					} else {
						native()
					}
					// Frame-0 fallback underline before strip bounds are measured.
					ui.Show(func() bool { return !placed.Get() && isActive() }, func() {
						ui.Box().
							Role(ui.RoleNone).
							PassThrough(true).
							Style(
								s.Position(s.Absolute),
								s.Left(0),
								s.Right(0),
								s.Bottom(1),
								s.Height(3),
								s.Radius(1.5),
								s.Dynamic(func() s.Attr { return s.Background(colors().TextPrimary) }),
							)
					})
				})
				tabEls[o.id] = btn
			}
		})
	}

	renderScroll := func(compact bool) {
		scroll := ui.NewScrollState()
		ui.Row().Style(s.Width(s.Fill), s.MinWidth(0), s.Align(s.Center), s.Gap(6)).Children(func() {
			ui.Box().
				Scrollbars(false).
				TrackScroll(scroll).
				Style(s.Grow(1), s.Basis(0), s.MinWidth(0), s.Overflow(s.ScrollX)).
				Children(func() { renderRow(compact) })

			// A mouse without a horizontal wheel must still reach every tab.
			ui.Show(func() bool { return scroll.MaxX() > 1 }, func() {
				btnStyle := minimalHeaderIconBtnStyle(colors, nil)
				if compact {
					btnStyle = s.Of(btnStyle, s.Dynamic(func() s.Attr { return s.Margin(0, currentPagePadX(), 0, 0) }))
				}
				button := ui.ButtonBase().
					Label(label + " More").
					Tooltip(welcomeText("All categories", "全部分类")).
					Style(btnStyle).
					Children(func() { welcomeLineIcon("chevron-down", 15, 1.9, studio.PrimaryIconColor) })
				studio.AttachMenu(button, ui.NewSignal(false), label+" Menu", 216, colors, func(m *studio.MenuBuilder) {
					selected := ui.Untrack(activeID)
					for _, option := range options {
						m.CheckItem(option.label, ui.NewSignal(option.id == selected), func() { onSelect(option.id) })
					}
				})
			})
		})
	}
	ui.Show(isCompactLayout, func() { renderScroll(true) }, func() {
		if len(options) > 7 {
			renderScroll(false)
			return
		}
		renderRow(false)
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

// tvFilterSelectStyle styles a borderless, tvOS-grade frosted pill Select control
// matching the unified 36px toolbar pill surface and focus-scale feedback.
func tvFilterSelectStyle(colors func() studio.Colors, active func() bool) s.Attr {
	return s.Of(
		s.Height(36),
		s.MinHeight(36),
		s.Padding(0, 14, 0, 36),
		s.Radius(18),
		s.BorderWidth(0),
		s.FontSize(13),
		s.FontWeight(s.Medium),
		s.Cursor(s.CursorPointer),
		ui.Animate(studio.RowTransition),
		s.Dynamic(func() s.Attr {
			sc := colors()
			if active != nil && active() {
				bgAlpha := float32(0.16)
				hoverAlpha := float32(0.22)
				if !sc.Dark {
					bgAlpha = 0.12
					hoverAlpha = 0.18
				}
				return s.Of(
					s.Background(sc.Brand.Alpha(bgAlpha)),
					s.TextColor(sc.Brand),
					s.Hover(s.Background(sc.Brand.Alpha(hoverAlpha))),
					s.Focused(s.Background(sc.Brand.Alpha(hoverAlpha)), s.Scale(1.03)),
				)
			}
			bg, hover, activeBg := studio.PillSurfaceColors(sc)
			return s.Of(
				s.Background(bg),
				s.TextColor(sc.TextPrimary),
				s.Hover(s.Background(hover)),
				s.Focused(s.Background(activeBg), s.Scale(1.03)),
			)
		}),
	)
}

// renderTVSelectPopover delegates to the project-wide studio.SelectNamed tvOS popover
// with Welcome's responsive 40px header sizing and optional leading icon.
func renderTVSelectPopover(
	label string,
	leadingIcon string,
	options []tvTabOption,
	activeID func() string,
	onSelect func(id string),
	isHighlighted func() bool,
	minWidth float32,
	colors func() studio.Colors,
	extra ...studio.SelectOpt,
) *studio.SelectElement {
	vals := make([]string, len(options))
	lbls := make(map[string]string, len(options))
	for i, opt := range options {
		vals[i] = opt.id
		lbls[opt.id] = opt.label
	}
	sig := ui.NewSignal(ui.Untrack(activeID))
	ui.Watch(activeID, func(next, _ string) {
		if next != sig.Peek() {
			sig.Set(next)
		}
	})
	var selectOpts []studio.SelectOpt
	if leadingIcon != "" {
		selectOpts = append(selectOpts, studio.WithSelectLeadingIcon(func(active bool) ui.Element {
			return welcomeLineIcon(leadingIcon, 14.5, 1.85, func(dark bool) s.Color {
				if active {
					return colors().Brand
				}
				return studio.MutedIconColor(dark)
			})
		}))
	}
	if isHighlighted != nil {
		selectOpts = append(selectOpts, studio.WithSelectHighlighted(isHighlighted))
	}
	selectOpts = append(selectOpts, studio.WithSelectMenuMinWidth(max(minWidth+32, float32(184))))

	return studio.SelectNamed(sig, vals, func(v string) string {
		if l, ok := lbls[v]; ok {
			return l
		}
		return v
	}, colors, append(selectOpts, extra...)...).
		Label(label).
		OnChange(func() {
			if onSelect != nil {
				onSelect(sig.Peek())
			}
		}).
		Style(
			s.Height(36),
			s.MinHeight(36),
			s.Radius(18),
			s.Dynamic(func() s.Attr {
				vw := viewportWidth()
				mw := minWidth
				pad := s.Padding(0, 14)
				if !isCompactLayout() && vw > 0 && vw < 1200 {
					mw = 0
					pad = s.Padding(0, 12)
				}
				if isCompactLayout() {
					return s.Of(s.Grow(1), s.MinWidth(0), pad)
				}
				return s.Of(s.NoShrink(true), s.MinWidth(mw), pad)
			}),
		)
}

// tvTactileIconBtnStyle styles a borderless 36x36 circular toolbar button
// matching the unified capsule surface of adjacent search and select controls.
func tvTactileIconBtnStyle(colors func() studio.Colors) s.Attr {
	return s.Of(
		s.Width(36),
		s.Height(36),
		s.Radius(18),
		s.BorderWidth(0),
		s.Align(s.Center),
		s.Justify(s.Center),
		s.NoShrink(true),
		s.Cursor(s.CursorPointer),
		ui.Animate(studio.RowTransition),
		s.Dynamic(func() s.Attr {
			sc := colors()
			bg, hover, activeBg := studio.PillSurfaceColors(sc)
			return s.Of(
				s.Background(bg),
				s.TextColor(sc.TextPrimary),
				s.Hover(s.Background(hover)),
				s.Focused(s.Background(activeBg), s.Scale(1.05)),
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
			bg, hover, activeBg := studio.PillSurfaceColors(sc)
			return s.Of(
				s.Background(bg),
				s.TextColor(sc.TextPrimary),
				s.Hover(s.Background(hover)),
				s.Focused(s.Background(activeBg), s.Scale(1.05)),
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
	return studio.PopoverPanelStyle(colors, width)
}

func minimalPopoverItemStyle(colors func() studio.Colors, danger bool) s.Attr {
	return studio.PopoverItemStyle(colors, danger)
}

func (w *WelcomeWindow) renderHomeSearchTrigger(colors func() studio.Colors, isImmersive func() bool) {
	searchShortcut := studio.FormatShortcut(true, false, "K")
	ui.ButtonBase().
		Label(i18n.T("welcome.searchLabel")).
		Tooltip(i18n.T("welcome.searchPlaceholder")+" ("+searchShortcut+")").
		OnClick(w.OpenLibrarySearch).
		Style(
			s.Height(36),
			s.MinHeight(36),
			s.Padding(0, 12, 0, 11),
			s.Radius(18),
			s.BorderWidth(0),
			s.Align(s.Center),
			s.Justify(s.Start),
			s.Gap(7),
			s.Cursor(s.CursorPointer),
			ui.Animate(studio.RowTransition),
			s.Dynamic(func() s.Attr {
				sizeAttr := s.Of(s.Width(256), s.NoShrink(true))
				if isCompactLayout() {
					sizeAttr = s.Of(s.Grow(1), s.MinWidth(0))
				}
				sc := colors()
				if isImmersive != nil && isImmersive() {
					if sc.Dark {
						return s.Of(
							sizeAttr,
							s.Background(s.RGBA(255, 255, 255, 0.12)),
							s.Hover(s.Background(s.RGBA(255, 255, 255, 0.19))),
						)
					}
					return s.Of(
						sizeAttr,
						s.Background(s.RGBA(255, 255, 255, 0.84)),
						s.Shadow(s.BoxShadow{Y: 1, Blur: 6, Color: s.RGBA(15, 23, 42, 0.08)}),
						s.Hover(s.Background(s.RGBA(255, 255, 255, 0.95))),
					)
				}
				bg, hover, _ := studio.PillSurfaceColors(sc)
				return s.Of(
					sizeAttr,
					s.Background(bg),
					s.Hover(s.Background(hover)),
				)
			}),
		).Children(func() {
		ui.Box().
			Role(ui.RoleNone).
			Label("Welcome Search Icon").
			Style(
				s.Width(16),
				s.Height(16),
				s.Align(s.Center),
				s.Justify(s.Center),
				s.NoShrink(true),
			).Children(func() {
			welcomeLineIcon("search", 13.5, 1.8, func(dark bool) s.Color {
				if isImmersive != nil && isImmersive() && dark {
					return s.RGBA(255, 255, 255, 0.66)
				}
				return studio.SubtleIconColor(dark)
			})
		})

		ui.Text(i18n.T("welcome.searchPlaceholder")).
			Role(ui.RoleNone).
			Style(
				s.Grow(1),
				s.MinWidth(0),
				s.FontSize(12.5),
				s.SingleLine(true),
				s.Ellipsis("…"),
				s.TextAlign(s.Start),
				s.Dynamic(func() s.Attr {
					sc := colors()
					if isImmersive != nil && isImmersive() && sc.Dark {
						return s.TextColor(s.RGBA(255, 255, 255, 0.62))
					}
					return s.TextColor(sc.TextMuted)
				}),
			)

		ui.Show(func() bool { return !isCompactLayout() }, func() {
			ui.Text(searchShortcut).
				Role(ui.RoleNone).
				Style(
					s.FontSize(10.5),
					s.FontWeight(s.Medium),
					s.NoShrink(true),
					s.Dynamic(func() s.Attr {
						sc := colors()
						if isImmersive != nil && isImmersive() && sc.Dark {
							return s.TextColor(s.RGBA(255, 255, 255, 0.48))
						}
						return s.TextColor(sc.TextMuted)
					}),
				)
		})
	})
}

func (w *WelcomeWindow) renderLibrarySearchField(colors func() studio.Colors) *ui.TextInputElement {
	inp := studio.PillSearchField(w.searchQuery, colors, studio.PillSearchFieldOptions{
		Label:       i18n.T("welcome.searchLabel"),
		Placeholder: i18n.T("welcome.searchPlaceholder"),
		IconLabel:   "Welcome Search Icon",
		ClearLabel:  i18n.T("welcome.clearSearch"),
		ExtraStyle: s.Dynamic(func() s.Attr {
			vw := viewportWidth()
			switch layoutModeForWidth(vw) {
			case layoutCompact:
				return s.Of(s.Width(s.Fill), s.MinWidth(0))
			case layoutMedium:
				return s.Of(s.Width(148), s.NoShrink(true))
			default:
				wPx := float32(256)
				if vw > 0 && vw < 1200 {
					wPx = 200
				}
				return s.Of(s.Width(wPx), s.NoShrink(true))
			}
		}),
	})

	w.searchInput = inp
	ui.OnCleanup(func() {
		if w.searchInput == inp {
			w.searchInput = nil
		}
	})
	if w.pendingSearchFocus.Swap(false) {
		if c := ui.Current(); c != nil {
			c.Post(func() {
				if w.searchInput == inp {
					inp.Focus()
				}
			})
		} else {
			inp.Focus()
		}
	}

	return inp
}

func (w *WelcomeWindow) renderHomeQuickOpenButton(colors func() studio.Colors, isImmersive func() bool) {
	open := ui.NewSignal(false)
	tip := welcomeText("Open or Add…", "打开或添加…")
	btn := ui.ButtonBase().
		Label("Quick Open").
		Tooltip(tip).
		Style(minimalHeaderIconBtnStyle(colors, isImmersive)).
		Children(func() {
			welcomeLineIcon("plus", 15, 1.9, func(dark bool) s.Color {
				if isImmersive != nil && isImmersive() && dark {
					return s.RGBA(255, 255, 255, 0.88)
				}
				return studio.PrimaryIconColor(dark)
			})
		})

	studio.AttachMenu(btn, open, "Quick Open Menu", 216, colors, func(m *studio.MenuBuilder) {
		menuBtn := func(label, iconName, shortcut string, onClick func()) {
			m.Item(label, false, onClick, func() {
				welcomeLineIcon(iconName, 14.5, 1.75, studio.MutedIconColor)
				ui.Text(label).Role(ui.RoleNone).Style(
					s.Grow(1),
					s.MinWidth(0),
					s.FontSize(13.5),
					s.FontWeight(s.Medium),
					s.SingleLine(true),
					s.TextAlign(s.Start),
				)
				if shortcut != "" {
					ui.Text(shortcut).Role(ui.RoleNone).Style(
						s.FontSize(11.5),
						s.NoShrink(true),
						s.Dynamic(func() s.Attr { return s.TextColor(colors().TextMuted) }),
					)
				}
			})
		}

		menuBtn(i18n.T("welcome.action.openFile"), "folder-open", studio.FormatShortcut(true, false, "O"), w.triggerOpenFile)
		menuBtn(i18n.T("welcome.action.openURL"), "link", studio.FormatShortcut(true, true, "O"), w.triggerOpenURL)
		m.Separator()
		menuBtn(i18n.T("welcome.action.addSource"), "plus", "", func() { w.openAddSourceModal() })
		if isCompactLayout() {
			aboutLabel := i18n.T("settings.about.title")
			if aboutLabel == "" || aboutLabel == "settings.about.title" {
				aboutLabel = welcomeText("About", "关于")
			}
			menuBtn(aboutLabel, "info", "", func() { w.SelectNav(NavAbout) })
		}
	})
}

func (w *WelcomeWindow) useCustomWindowControls() bool {
	goos := w.goos
	if goos == "" {
		goos = runtime.GOOS
	}
	return studio.UseCustomWindowControlsForOS(goos)
}

func (w *WelcomeWindow) renderWindowControls(colors func() studio.Colors, immersive func() bool, showDivider bool) {
	if !w.useCustomWindowControls() {
		return
	}
	studio.WindowControls(studio.WindowControlsOptions{
		Window:      w.Window,
		Colors:      colors,
		Immersive:   immersive,
		ShowDivider: showDivider,
		ForceShow:   true,
	})
}

func (w *WelcomeWindow) renderHeaderBar(
	titleBar ui.Reader[ui.TitleBar],
	colors func() studio.Colors,
	isImmersiveHome func() bool,
) {
	readTB := func() ui.TitleBar {
		if titleBar == nil {
			return ui.TitleBar{}
		}
		return titleBar.Get()
	}

	showHomeSearch := func() bool {
		if w.detailID.Get() != "" {
			return false
		}
		nav := w.effectiveBrowseNav()
		return nav == "" || nav == NavHome
	}

	hasDownloads := func() bool {
		_ = w.dataRev.Get()
		return w.deps.Downloads != nil && len(w.deps.Downloads.ListTasks()) > 0
	}

	isCompactStackedHeader := func() bool {
		if !isCompactLayout() {
			return false
		}
		if w.detailID.Get() != "" {
			return false
		}
		nav := w.effectiveBrowseNav()
		switch nav {
		case NavAllMedia, NavRecents, NavMovies, NavSeries, NavVideos, NavFavorites:
			return true
		case NavDownloads:
			return hasDownloads()
		case NavSources:
			_ = w.dataRev.Get()
			return len(w.sources()) > 0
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
				customCtrl := w.useCustomWindowControls()
				if !customCtrl && w.detailID.Get() == "" {
					nav := w.effectiveBrowseNav()
					collapseEmptyDownloads := nav == NavDownloads && !compact && !hasDownloads() && func() bool {
						_ = w.progressRev.Get()
						_, _, scanning := w.activeScanProgress()
						return !scanning
					}()
					if nav == NavAbout || (nav == NavSources && !compact && func() bool { _ = w.dataRev.Get(); return len(w.sources()) == 0 }()) || collapseEmptyDownloads {
						h := max(padX, b.Bottom)
						if compact {
							h = max(compactHeaderTopPad(b), padX)
						}
						return s.Of(
							s.Direction(s.Horizontal),
							s.Align(s.Center),
							s.Height(h),
							s.Padding(0, padX, 0, padX),
							s.Position(s.Relative),
							s.ZIndex(2),
						)
					}
				}
				if compact {
					topPad := compactHeaderTopPad(b)
					rightPad := compactHeaderRightPad(b, topPad, padX)
					if customCtrl {
						topPad = 10
						rightPad = 12
					}
					stacked := isCompactStackedHeader()
					dir := s.Horizontal
					align := s.Center
					gap := float32(8)
					bottomPad := float32(14)
					padAttr := s.Padding(topPad, rightPad, bottomPad, padX)
					if stacked {
						dir = s.Vertical
						align = s.Stretch
						gap = 12
						bottomPad = 12
						if customCtrl {
							gap = 8
						}
						// Stacked compact headers (Library / Downloads) bleed the top category
						// tab strip edge-to-edge while the bottom control row applies padX.
						padAttr = s.Padding(topPad, 0, bottomPad, 0)
					}
					base := s.Of(
						s.Direction(dir),
						s.Align(align),
						s.Gap(gap),
						padAttr,
					)
					if !stacked {
						base = s.Of(base, s.MinHeight(topPad+HeaderRowH+bottomPad))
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

				topPad, rightPad := studio.HeaderChromeInsets(b, customCtrl, PagePadX, PagePadX)
				headerH := topPad + HeaderRowH + HeaderBarGap
				base := s.Of(
					s.Direction(s.Horizontal),
					s.Align(s.Center),
					s.Gap(10),
					s.Height(headerH),
					s.Padding(topPad, rightPad, HeaderBarGap, PagePadX),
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
		// Compact stacked headers on Windows place a slim draggable window-controls row
		// above the full-bleed tab strip so Minimize / Maximize / Close stay reachable.
		ui.Show(func() bool { return w.useCustomWindowControls() && isCompactStackedHeader() }, func() {
			ui.Row().
				DragWindow().
				Style(
					s.Width(s.Fill),
					s.NoShrink(true),
					s.Align(s.Center),
					s.Justify(s.End),
					s.Padding(0, 12, 0, 12),
				).Children(func() {
				w.renderWindowControls(colors, nil, false)
			})
		})

		// Left slot: page-specific minimal controls (NO redundant page name labels like Home/Library/Recents/Sources/Downloads/About).
		showLeftSlot := func() bool {
			if !isCompactLayout() {
				return true
			}
			if w.detailID.Get() != "" {
				return false
			}
			nav := w.effectiveBrowseNav()
			if nav == "" || nav == NavHome {
				return false
			}
			if nav == NavAbout {
				return w.useCustomWindowControls()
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
					if w.detailID.Get() != "" {
						return
					}
					nav := w.effectiveBrowseNav()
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
					case NavSources:
						w.renderSourcesHeaderLeft(colors)
					default:
						// Home, About: pure empty draggable space on the left.
					}
				})
			})
		})

		// Right slot: scan/scrape status pill + Home search trigger pill + minimal page-specific controls.
		ui.Row().Style(
			s.Align(s.Center),
			s.Gap(6),
			s.Dynamic(func() s.Attr {
				if isCompactLayout() {
					if isCompactStackedHeader() {
						padX := currentPagePadX()
						return s.Of(
							s.Width(s.Fill),
							s.MinWidth(0),
							s.Padding(0, padX, 0, padX),
						)
					}
					if showHomeSearch() {
						return s.Of(s.Grow(1), s.MinWidth(0))
					}
				}
				return s.NoShrink(true)
			}),
		).Children(func() {
			w.renderHeaderScanProgressPill(colors, isImmersiveHome)

			ui.Show(showHomeSearch, func() {
				w.renderHomeSearchTrigger(colors, isImmersiveHome)
			})

			w.renderWorkspaceModeSwitcher(colors)

			ui.Dynamic(func() {
				_ = w.pluginRev.Get()
				if w.detailID.Get() != "" {
					return
				}
				nav := w.effectiveBrowseNav()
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
					w.renderSourcesHeaderRight(colors)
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

			ui.Show(func() bool { return w.useCustomWindowControls() && !isCompactStackedHeader() }, func() {
				ui.Dynamic(func() {
					_ = w.dataRev.Get()
					nav := w.effectiveBrowseNav()
					showDivider := nav != NavAbout &&
						!(nav == NavSources && len(w.sources()) == 0) &&
						!(nav == NavDownloads && !hasDownloads())
					w.renderWindowControls(colors, isImmersiveHome, showDivider)
				})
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
	res, _ := w.homeSections()
	if res.ReplacedBy != nil {
		return false
	}
	hasContinue := len(w.cachedContinueItems(rev)) > 0
	for _, item := range res.Items {
		if !item.IsBuiltin() {
			return false
		}
		switch item.AnchorID {
		case pluginui.AnchorWelcomeHomeContinueWatching:
			if hasContinue {
				return true
			}
		case "builtin:welcome.home.spotlight":
			if !hasContinue {
				return w.deps.Library != nil && len(w.cachedCategoryMedia(rev, CategoryAll)) > 0
			}
		default:
			return false
		}
	}
	return false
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
				if backdropKey == "" && posterKey == "" {
					if posterURL := continuePosterSourceURL(ci); posterURL != "" {
						he := model.HistoryEntry{
							URL:       posterURL,
							Name:      ci.Title,
							Progress:  ci.Position,
							Duration:  ci.Duration,
							IsNetwork: ci.IsNetwork && strings.TrimSpace(ci.LocalPath) == "",
						}
						if w.canLoadHistoryPoster(he) {
							histEntry = &he
						}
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
				customCtrl := w.useCustomWindowControls()
				if isCompactLayout() {
					topPad := compactHeaderTopPad(b)
					padX := currentPagePadX()
					rightPad := compactHeaderRightPad(b, topPad, padX)
					if customCtrl {
						topPad = 10
						rightPad = 12
					}
					return s.Of(
						s.Left(left),
						s.Height(topPad+36+14),
						s.Padding(topPad, rightPad, 14, padX),
					)
				}
				topPad, rightPad := studio.HeaderChromeInsets(b, customCtrl, PagePadX, PagePadX)
				rowH := float32(36)
				if customCtrl {
					rowH = HeaderRowH
				}
				headerH := topPad + rowH + HeaderBarGap
				return s.Of(
					s.Left(left),
					s.Height(headerH),
					s.Padding(topPad, rightPad, HeaderBarGap, PagePadX),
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
		w.renderWindowControls(colors, func() bool { return true }, false)
	})
}

func (w *WelcomeWindow) headerActionBtn(label, iconName string, onClick func(), colors func() studio.Colors) {
	ui.ButtonBase().
		Label(label).
		OnClick(onClick).
		Style(
			s.Height(36),
			s.MinHeight(36),
			s.Padding(0, 12),
			s.Radius(18),
			s.BorderWidth(0),
			s.Gap(6),
			s.Align(s.Center),
			s.Justify(s.Center),
			s.NoShrink(true),
			s.Cursor(s.CursorPointer),
			ui.Animate(studio.RowTransition),
			s.Dynamic(func() s.Attr {
				sc := colors()
				bg, hover, activeBg := studio.PillSurfaceColors(sc)
				return s.Of(
					s.Background(bg),
					s.TextColor(sc.TextPrimary),
					s.Hover(s.Background(hover)),
					s.Focused(s.Background(activeBg), s.Scale(1.03)),
				)
			}),
		).Children(func() {
		welcomeLineIcon(iconName, 13.5, 1.8, studio.PrimaryIconColor)
		ui.Text(label).Style(s.FontSize(12.5), s.FontWeight(s.Medium), s.SingleLine(true))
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
			ui.Column().PassThrough(true).Style(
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

func (w *WelcomeWindow) renderSearchSupplementalGroups(
	recents []model.HistoryEntry,
	files []BrowserEntry,
	pluginGroups []PluginSearchGroup,
	colors func() studio.Colors,
) {
	// Group 2: Recent History
	if len(recents) > 0 {
		ui.Column().Style(s.Width(s.Fill), s.Gap(10)).Children(func() {
			w.sectionHeader(i18n.T("welcome.search.groupRecents"), len(recents), "", nil, colors)
			studio.StudioCard("Search Recents Card", colors, s.Attr{}, func() {
				for i, entry := range recents {
					if i > 0 {
						w.cardDivider(colors)
					}
					w.recentListRow(entry, colors)
				}
			})
		})
	}

	// Group 3: Source Index Files
	if len(files) > 0 {
		ui.Column().Style(s.Width(s.Fill), s.Gap(10)).Children(func() {
			w.sectionHeader(i18n.T("welcome.search.groupFiles"), len(files), "", nil, colors)
			studio.StudioCard("Search Files Card", colors, s.Attr{}, func() {
				for i, f := range files {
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
	for _, pGrp := range pluginGroups {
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
	path, ok := localHistoryPath(e.URL)
	if !ok {
		return false
	}
	if isAudioFilename(path) {
		return true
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

// A completed load calls done with nil when artwork is unavailable.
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
		if ctx.Err() == nil {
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
	w.posterJobs = append(w.posterJobs, bitmapJob{key: key, loader: loader})
	select {
	case w.posterSem <- struct{}{}:
		go w.runBitmapLoad()
	default:
		// All workers are busy. One will pick up this job on its next turn.
	}
	w.thumbMu.Unlock()
}

// Enqueue and retire under the same lock so a job cannot land between an
// empty-queue check and the last worker exiting. No goroutine waits for a slot.
func (w *WelcomeWindow) runBitmapLoad() {
	for {
		w.thumbMu.Lock()
		if len(w.posterJobs) == 0 {
			w.posterJobs = nil
			<-w.posterSem
			w.thumbMu.Unlock()
			return
		}
		job := w.posterJobs[0]
		w.posterJobs[0] = bitmapJob{}
		w.posterJobs = w.posterJobs[1:]
		waiters := w.inFlight[job.key]
		for len(waiters) > 0 && waiters[0].ctx.Err() != nil {
			waiters[0] = inFlightBitmapWaiter{}
			waiters = waiters[1:]
		}
		if len(waiters) == 0 {
			delete(w.inFlight, job.key)
			w.thumbMu.Unlock()
			continue
		}
		w.inFlight[job.key] = waiters
		ctx := waiters[0].ctx
		w.thumbMu.Unlock()

		bmp, ok := job.loader(ctx)
		if !ok {
			bmp = nil
		}
		w.thumbMu.Lock()
		waiters = w.inFlight[job.key]
		if ctx.Err() != nil {
			// A second view may have joined the load while the first closed.
			// Retry with a surviving context, never cache a cancellation.
			if len(waiters) > 1 {
				w.posterJobs = append(w.posterJobs, job)
			} else {
				delete(w.inFlight, job.key)
			}
			w.thumbMu.Unlock()
			continue
		}
		delete(w.inFlight, job.key)
		w.putPosterLocked(job.key, bmp)
		w.thumbMu.Unlock()

		for _, wt := range waiters {
			if wt.ctx.Err() == nil {
				wt.done(bmp)
			}
		}
	}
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

	if isAudioFilename(path) {
		return loadAudioFilePoster(ctx, ff, path)
	}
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

func loadAudioFilePoster(ctx context.Context, ff *ffmpeg.Controller, path string) (model.Thumbnail, bool) {
	if ctx.Err() != nil {
		return model.Thumbnail{}, false
	}
	var raw []byte
	if ff != nil {
		if art, _, err := ff.ReadArtwork(ctx, path); err == nil && len(art) > 0 {
			raw = art
		}
	}
	if len(raw) == 0 {
		raw = readLocalAudioSidecarArtwork(path)
	}
	if len(raw) == 0 || ctx.Err() != nil {
		return model.Thumbnail{}, false
	}
	return decodeWelcomeArtworkThumbnail(raw, 720)
}

func readLocalAudioSidecarArtwork(mediaPath string) []byte {
	const maxBytes = 12 << 20
	dir := filepath.Dir(mediaPath)
	base := filepath.Base(mediaPath)
	stem := strings.TrimSuffix(base, filepath.Ext(base))
	stems := []string{stem}
	if stripped := subtitle.StripDownloaderFormatSuffix(stem); stripped != "" && stripped != stem {
		stems = append(stems, stripped)
	}
	exts := []string{".jpg", ".jpeg", ".webp", ".png"}
	var candidates []string
	for _, st := range stems {
		for _, ext := range exts {
			candidates = append(candidates, filepath.Join(dir, st+ext))
		}
	}
	for _, name := range []string{"cover", "folder", "front", "album", "artwork"} {
		for _, ext := range exts {
			candidates = append(candidates, filepath.Join(dir, name+ext))
		}
	}
	for _, cand := range candidates {
		info, err := os.Stat(cand)
		if err != nil || !info.Mode().IsRegular() || info.Size() <= 0 || info.Size() > maxBytes {
			continue
		}
		data, err := os.ReadFile(cand)
		if err == nil && len(data) > 0 {
			return data
		}
	}
	return nil
}

func decodeWelcomeArtworkThumbnail(raw []byte, maxEdge int) (model.Thumbnail, bool) {
	img, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		return model.Thumbnail{}, false
	}
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	if w <= 0 || h <= 0 {
		return model.Thumbnail{}, false
	}
	dstW, dstH := w, h
	if maxEdge > 0 && max(w, h) > maxEdge {
		if w >= h {
			dstW = maxEdge
			dstH = max(1, h*maxEdge/w)
		} else {
			dstH = maxEdge
			dstW = max(1, w*maxEdge/h)
		}
	}
	dst := image.NewRGBA(image.Rect(0, 0, dstW, dstH))
	if dstW == w && dstH == h {
		xdraw.Copy(dst, image.Point{}, img, b, xdraw.Src, nil)
	} else {
		xdraw.BiLinear.Scale(dst, dst.Bounds(), img, b, xdraw.Src, nil)
	}
	return model.Thumbnail{Width: dstW, Height: dstH, RGBA: dst.Pix}, true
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

func formatBytes(b int64) string { return streaminfo.Bytes(b) }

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
	case SourceNeedsPlugin:
		return base + " · " + i18n.T("welcome.sources.pluginOnUse")
	case SourceMissingPlugin:
		return base + " · " + i18n.T("welcome.sources.pluginMissingShort")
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

func (w *WelcomeWindow) reconcileSourceStatuses(srcs []SourceItem) {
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

const (
	welcomePulsePeriod         = 1200 * time.Millisecond
	welcomeIndeterminatePeriod = 1350 * time.Millisecond
)

var (
	welcomeAnimClockMu    sync.Mutex
	welcomeAnimClockEpoch time.Time
)

// welcomeAnimClockSince returns elapsed time on a shared monotonic animation
// clock so all pulsing dots and indeterminate bars stay smoothly in phase and
// never snap back to zero if an ancestor view remounts.
func welcomeAnimClockSince(now time.Time) time.Duration {
	welcomeAnimClockMu.Lock()
	defer welcomeAnimClockMu.Unlock()
	if welcomeAnimClockEpoch.IsZero() || now.Before(welcomeAnimClockEpoch) {
		welcomeAnimClockEpoch = now
	}
	return now.Sub(welcomeAnimClockEpoch)
}

func easeInOutSine01(t float32) float32 {
	if t <= 0 {
		return 0
	}
	if t >= 1 {
		return 1
	}
	return float32(0.5 - 0.5*math.Cos(math.Pi*float64(t)))
}

// indeterminateBarSpan computes the [x0, x1] pixel span of a smooth
// indeterminate progress sweep at normalized phase u in [0, 1) across width w.
func indeterminateBarSpan(u, w float32) (x0, x1 float32) {
	if w <= 0 {
		return 0, 0
	}
	if u < 0 {
		u = 0
	} else if u > 1 {
		u = 1
	}
	const leadSpan = float32(0.82)
	const tailDelay = float32(0.18)
	head := easeInOutSine01(u / leadSpan)
	tail := easeInOutSine01((u - tailDelay) / leadSpan)
	return tail * w, head * w
}

func renderPulsingDot(size float32, colorFn func() s.Color) {
	var curColor s.Color
	var box ui.Element
	box = ui.Box().
		Role(ui.RoleNone).
		Style(
			s.Width(size),
			s.Height(size),
			s.NoShrink(true),
		).
		Draw(func(pt *ui.Painter, r ui.Rect) {
			if r.W <= 0 || r.H <= 0 {
				return
			}
			op := float32(1)
			if !pt.ReduceMotion() {
				pt.AnimationFrameRate(30)
				phase := float64(welcomeAnimClockSince(pt.Now())%welcomePulsePeriod) / float64(welcomePulsePeriod)
				// Cosine wave over [0, 1]: starts at 1.0, smoothly pulses down to 0.35 at 0.5,
				// returns to 1.0 at 1.0 (and rests at 1.0 under reduced motion).
				wave := float32(0.5 + 0.5*math.Cos(2*math.Pi*phase))
				op = float32(0.35) + 0.65*wave
			}
			rad := min(r.W, r.H) / 2
			pt.Fill(r, curColor.Alpha(op), rad)
		})
	ui.Watch(colorFn, func(col, _ s.Color) {
		curColor = col
		box.Repaint()
	})
}

func renderIndeterminateBar(height float32, colors func() studio.Colors) {
	var brandColor s.Color
	var box ui.Element
	box = ui.Box().
		Role(ui.RoleNone).
		Style(
			s.Position(s.Absolute),
			s.Insets(0),
			s.Height(height),
		).
		Draw(func(pt *ui.Painter, r ui.Rect) {
			if r.W <= 0 || r.H <= 0 {
				return
			}
			rad := min(height, r.H) / 2
			if pt.ReduceMotion() {
				pt.Fill(r, brandColor.Alpha(0.45), rad)
				return
			}
			pt.AnimationFrame()
			elapsed := welcomeAnimClockSince(pt.Now()) % welcomeIndeterminatePeriod
			u := float32(elapsed) / float32(welcomeIndeterminatePeriod)
			x0, x1 := indeterminateBarSpan(u, r.W)
			spanW := x1 - x0
			if spanW <= 0.25 {
				return
			}
			barRad := min(rad, spanW/2)
			pt.Clip(r, rad, func() {
				pt.Fill(ui.Rect{X: r.X + x0, Y: r.Y, W: spanW, H: r.H}, brandColor, barRad)
			})
		})
	ui.Watch(func() s.Color { return colors().Brand }, func(col, _ s.Color) {
		brandColor = col
		box.Repaint()
	})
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
		_ = w.progressRev.Get()
		nav := w.selectedNav.Get()
		if w.detailID.Get() != "" || nav == NavAbout || nav == NavSettings {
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
					bg, hover, activeBg := studio.PillSurfaceColors(sc)
					return s.Of(
						s.MaxWidth(maxW),
						s.Background(bg),
						s.TextColor(sc.TextPrimary),
						s.Hover(s.Background(hover)),
						s.Focused(s.Background(activeBg)),
					)
				}),
			).Children(func() {
			renderPulsingDot(6, func() s.Color { return colors().Brand })
			ui.Text(func() string {
				_ = w.progressRev.Get()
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
					_ = w.progressRev.Get()
					_, p, ok := w.activeScanProgress()
					return ok && p.ScrapeTotal > 0
				}, func() {
					ui.Box().
						Role(ui.RoleNone).
						Style(
							s.Height(2),
							ui.Animate(studio.RowTransition),
							s.Dynamic(func() s.Attr {
								_ = w.progressRev.Get()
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
							_ = w.progressRev.Get()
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
						_ = w.progressRev.Get()
						name, _, ok := w.activeScanProgress()
						return ok && name != ""
					}, func() {
						ui.Text(func() string {
							_ = w.progressRev.Get()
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
					_ = w.progressRev.Get()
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
						_ = w.progressRev.Get()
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
									_ = w.progressRev.Get()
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
						w.OpenSettings("library")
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
	w.renderSectionHeader(title, count, count > 0, actionLabel, onAction, colors)
}

func (w *WelcomeWindow) renderSectionHeader(title string, count int, showCount bool, actionLabel string, onAction func(), colors func() studio.Colors) {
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
				s.FontWeight(s.Semibold),
				s.LetterSpacing(-0.1),
				s.SingleLine(true),
				s.TextAlign(s.Start),
				s.Dynamic(func() s.Attr {
					fs := float32(13.5)
					if w.isBigScreen() {
						fs = w.scaleTokens().SectionTitleSize
					}
					return s.Of(s.FontSize(fs), s.TextColor(colors().TextPrimary))
				}),
			)
		if showCount {
			ui.Text(fmt.Sprintf("%d", count)).Label("Section Count "+title).Style(
				s.FontWeight(s.Medium),
				s.FontFeatures("tnum"),
				s.Dynamic(func() s.Attr {
					fs := float32(11.5)
					if w.isBigScreen() {
						fs = w.scaleTokens().SecondaryFontSize
					}
					return s.Of(s.FontSize(fs), s.TextColor(colors().TextMuted))
				}),
			)
		}
		ui.Box().Style(s.Grow(1))
		if actionLabel != "" && onAction != nil {
			ui.ButtonBase().
				Label(actionLabel+" "+title).
				OnClick(onAction).
				Style(
					s.Radius(6),
					s.Align(s.Center),
					s.Justify(s.Center),
					s.Gap(3),
					s.Cursor(s.CursorPointer),
					ui.Animate(studio.RowTransition),
					s.Dynamic(func() s.Attr {
						sc := colors()
						if w.isBigScreen() {
							tk := w.scaleTokens()
							return s.Of(
								s.MinHeight(tk.RowMinHeight),
								s.Padding(0, 16),
								s.Radius(12),
								s.TextColor(sc.TextSecondary),
								s.Hover(s.Background(sc.HoverBg), s.TextColor(sc.TextPrimary)),
								bigScreenFocusAttr(sc, tk),
							)
						}
						return s.Of(
							s.Padding(3, 8),
							s.TextColor(sc.TextSecondary),
							s.Hover(s.Background(sc.HoverBg), s.TextColor(sc.TextPrimary)),
						)
					}),
				).Children(func() {
				ui.Text(actionLabel).Style(
					s.FontWeight(s.Medium),
					s.SingleLine(true),
					s.Dynamic(func() s.Attr {
						fs := float32(12)
						if w.isBigScreen() {
							fs = w.scaleTokens().SecondaryFontSize
						}
						return s.FontSize(fs)
					}),
				)
				welcomeLineIcon("chevron-right", 12, 1.8, studio.SubtleIconColor)
			})
		}
	})
}
