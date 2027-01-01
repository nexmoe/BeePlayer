package sidebar

import (
	"math"
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/agent"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/ffmpeg"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/platform"
	"github.com/nexmoe/BeePlayer/internal/player"
	"github.com/nexmoe/BeePlayer/internal/plugin"
	"github.com/nexmoe/BeePlayer/internal/pluginui"
	beeui "github.com/nexmoe/BeePlayer/internal/ui"
	"github.com/nexmoe/BeePlayer/internal/ui/theme"
)

const (
	// SidebarDefaultWidth is the default width of the docked right sidebar in DIPs.
	SidebarDefaultWidth float32 = 420
	// SidebarMinWidth is the minimum allowed width of the docked right sidebar in DIPs.
	SidebarMinWidth float32 = 420
	// SidebarMaxWidth is the maximum allowed width of the docked right sidebar in DIPs.
	SidebarMaxWidth float32 = 1440
	// SidebarMaxWindowRatio caps the docked sidebar to at most 72% of the window width
	// when known (mirroring VidBee's 28% minimum media stage width).
	SidebarMaxWindowRatio float32 = 0.72
	// SidebarOverlayBreakpoint is the window width threshold below which the sidebar
	// presents as a clamped overlay drawer rather than squeezing the video stage.
	SidebarOverlayBreakpoint float32 = 480
	sidebarCompactBreakpoint float32 = 380

	resizeHandleHitWidth float32 = 8
	collapseTabWidth     float32 = 22
	collapseTabHeight    float32 = 54
	collapseTabDragSlop  float32 = 4
	sidebarTabBarHeight  float32 = 42
	sidebarIconTabWidth  float32 = 34

	// Allow the native animation and the window manager to deliver the final viewport.
	sidebarFrameTimeout = 450 * time.Millisecond
)

var (
	sidebarOpenWidthAnim = ui.Animation{
		Spring: ui.SpringOptions{
			Duration:  210 * time.Millisecond,
			Bounce:    0,
			Precision: 0.5,
		},
	}
	sidebarCloseWidthAnim = ui.Animation{
		Spring: ui.SpringOptions{
			Duration:  175 * time.Millisecond,
			Bounce:    0,
			Precision: 0.5,
		},
	}
	// Mirrors VidBee's TabUnderline (agent-tab-underline.css):
	// 200ms cubic-bezier(0.77, 0, 0.175, 1) sliding left & right clip edges.
	vidbeeTabUnderlineAnim = ui.Animation{
		Duration: 200 * time.Millisecond,
		Ease:     ui.CubicBezier(0.77, 0, 0.175, 1),
	}
	// Mirrors VidBee's AgentWorkspaceTabs label transition-colors duration-200.
	tabLabelTransition = &ui.Transition{
		Animation: ui.Animation{
			Duration: 200 * time.Millisecond,
			Ease:     ui.EaseOut,
			Oklab:    true,
		},
		Colors: true,
	}
	// Mirrors VidBee's transcript-tab View Transition (view-transitions.css):
	// 180ms cubic-bezier(0.22, 1, 0.36, 1) fade-in on tab switch.
	vidbeeTabBodyFadeAnim = ui.Animation{
		Duration:  180 * time.Millisecond,
		Ease:      ui.CubicBezier(0.22, 1, 0.36, 1),
		NonMotion: true,
	}
	controlPressTransition = &ui.Transition{
		Animation: ui.Animation{
			Duration: 130 * time.Millisecond,
			Ease:     ui.EaseOut,
			Oklab:    true,
		},
		Colors: true,
		Pose:   true,
	}
	rowHoverTransition = &ui.Transition{
		Animation: ui.Animation{
			Duration: 120 * time.Millisecond,
			Ease:     ui.EaseOut,
			Oklab:    true,
		},
		Colors: true,
		Pose:   true,
	}
	activeBarTransition = &ui.Transition{
		Animation: ui.Animation{
			Spring: ui.SpringOptions{
				Duration: 200 * time.Millisecond,
				Bounce:   0.1,
			},
			Oklab: true,
		},
		Colors: true,
		Pose:   true,
	}
	dividerGlowTransition = &ui.Transition{
		Animation: ui.Animation{
			Duration: 140 * time.Millisecond,
			Ease:     ui.EaseOut,
			Oklab:    true,
		},
		Colors: true,
	}
	// Mirrors VidBee's ResizableHandle autoHide thumb (duration-200).
	resizeThumbTransition = &ui.Transition{
		Animation: ui.Animation{
			Duration: 200 * time.Millisecond,
			Ease:     ui.EaseOut,
			Oklab:    true,
		},
		Colors:  true,
		Opacity: true,
		Pose:    true,
	}
)

// Side identifies the left (leading) or right (trailing) edge of the player window.
type Side uint8

const (
	SideLeading Side = iota
	SideTrailing
)

// PanelGroup groups related sidebar tabs that share a dock-side preference.
type PanelGroup uint8

const (
	GroupNone PanelGroup = iota
	GroupTranscript
	GroupPlaylist
	GroupPlugins
	GroupPluginTab
	GroupAgent
	GroupReviewMarkers
)

// normalizeTab maps deprecated sidebar tabs (such as SidebarLayout) to their replacement.
func normalizeTab(tab beeui.SidebarTab) beeui.SidebarTab {
	if tab == beeui.SidebarLayout {
		return beeui.SidebarVideo
	}
	return tab
}

// TabGroup returns the PanelGroup owning tab.
func TabGroup(tab beeui.SidebarTab) PanelGroup {
	switch normalizeTab(tab) {
	case beeui.SidebarTranscript:
		return GroupTranscript
	case beeui.SidebarPlaylist:
		return GroupPlaylist
	case beeui.SidebarPlugins:
		return GroupPlugins
	case beeui.SidebarAgent:
		return GroupAgent
	default:
		return GroupNone
	}
}

// sidebarVisualTokens holds BeePlayer's clean flat dark sidebar tokens modeled
// after VidBee's video detail sidebar (TranscriptSidePanel + AgentWorkspaceTabs).
type sidebarVisualTokens struct {
	panelBg          s.Color
	panelEdgeBorder  s.Color
	dividerHover     s.Color
	dividerActive    s.Color
	border           s.Color
	hairline         s.Color
	hoverBg          s.Color
	mutedBg          s.Color
	inputBg          s.Color
	inputHoverBg     s.Color
	inputPressedBg   s.Color
	inputFocusBg     s.Color
	inputBorder      s.Color
	inputHoverBorder s.Color
	popupBg          s.Color
	popupBorder      s.Color
	accent           s.Color
	accentText       s.Color
	danger           s.Color
	textPrimary      s.Color
	textSecondary    s.Color
	textMuted        s.Color
}

var cinemaSidebarTokens = sidebarVisualTokens{
	panelBg:          s.Hex("#0A0A0B"),
	panelEdgeBorder:  s.RGBA(255, 255, 255, 0.11),
	dividerHover:     s.RGBA(255, 255, 255, 0.24),
	dividerActive:    s.RGBA(255, 255, 255, 0.42),
	border:           s.RGBA(255, 255, 255, 0.14),
	hairline:         s.RGBA(255, 255, 255, 0.09),
	hoverBg:          s.RGBA(255, 255, 255, 0.06),
	mutedBg:          s.RGBA(255, 255, 255, 0.12),
	inputBg:          s.RGBA(255, 255, 255, 0.02),
	inputHoverBg:     s.RGBA(255, 255, 255, 0.05),
	inputPressedBg:   s.RGBA(255, 255, 255, 0.08),
	inputFocusBg:     s.RGBA(255, 255, 255, 0.03),
	inputBorder:      s.RGBA(255, 255, 255, 0.15),
	inputHoverBorder: s.RGBA(255, 255, 255, 0.26),
	popupBg:          s.Hex("#111113"),
	popupBorder:      s.RGBA(255, 255, 255, 0.15),
	accent:           theme.BrandBlue,
	accentText:       s.RGB(255, 255, 255),
	danger:           s.Hex("#FF6568"),
	textPrimary:      s.Hex("#E7E9EA"),
	textSecondary:    s.Hex("#888E96"),
	textMuted:        s.RGBA(231, 233, 234, 0.44),
}

// TransitionPlan describes the panel's full width and, for a native frame
// transition, the video width to preserve until that frame arrives.
type TransitionPlan struct {
	TargetSidebarWidth float32
	PinnedVideoWidth   float32
}

// TransitionCoordinator coordinates native window bounds with the right drawer.
type TransitionCoordinator interface {
	PrepareSidebarOpen(preferredWidth float32) TransitionPlan
	PrepareSidebarClose() TransitionPlan
	FinishSidebarTransition(open, frameReached bool, width float32)
	SidebarWidthChanged(width float32)
}

// TransitionSnapshot reports the live sidebar transition state for diagnostics
// and headless regression testing without subscribing to reactive signals.
type TransitionSnapshot struct {
	Open           bool
	Closing        bool
	WindowExpanded bool
	WaitingExpand  bool
	DraggingResize bool
	SlotWidth      float32
	Opacity        float32
	Settled        bool
}

// Controller manages BeePlayer's unified right-side (trailing) sidebar.
type Controller struct {
	core    *player.Core
	cfg     *config.Store
	plugins *plugin.Manager
	actions beeui.AppActions

	// Reactive unified right sidebar visibility & active tab state.
	trailingGroup       *ui.Signal[PanelGroup]
	lastGroup           *ui.Signal[PanelGroup]
	playlistTab         *ui.Signal[beeui.SidebarTab]
	activePlugin        *ui.Signal[string]
	disableAnimations   *ui.Signal[bool]
	collapsedEdgeNear   *ui.Signal[bool]
	collapsedTabHovered *ui.Signal[bool]
	stageHovered        atomic.Bool

	// Resizable widths persisted to preferences.
	leadingWidth  *ui.Signal[float32]
	trailingWidth *ui.Signal[float32]

	// Mirrored playback snapshot signal (updated via ctx.Post once mounted & visible).
	snap           *ui.Signal[player.Snapshot]
	snapDirty      atomic.Bool
	snapPostQueued atomic.Bool
	trailingOpen   atomic.Bool

	// Transcript loader, playlist cover loader & per-media bilingual preferences.
	ffmpegMu         sync.RWMutex
	ffmpegCtrl       *ffmpeg.Controller
	transcriptLoader *transcriptLoader
	posterLoader     *playlistPosterLoader
	bilingualMu      sync.RWMutex
	bilingualPrefs   map[string]bilingualPreference

	// VidBee Agent workspace shell state (lazy-initialized on first Agent interaction).
	agentShell *agentShellState

	// Optional Studio Review markers & transcript-to-subclip wiring.
	review reviewMarkersState

	// Attached plugin webviews.
	wvMu       sync.RWMutex
	webViews   map[string]ui.NativeWebView
	webViewRev *ui.Signal[int]

	// Optional PluginUI subsystems (safe when nil).
	pluginUIMu       sync.RWMutex
	pluginReg        *pluginui.SlotRegistry
	pluginSDUI       *pluginui.SDUISurfaceStore
	onPluginAction   func(pluginui.ActionEvent)
	pluginRegUnsub   func()
	closedPluginTabs map[string]bool
	pluginUISig      *ui.Signal[uint64]
	pluginRegRev     *ui.Signal[uint64]
	pluginClosedRev  *ui.Signal[uint64]
	activeCustomTab  *ui.Signal[string]

	// Host window transition coordinator (optional; nil in standalone/headless tests).
	coordMu sync.RWMutex
	coord   TransitionCoordinator

	// Snapshot & live slot width readers bound by the mounted trailing panel view.
	transMu     sync.RWMutex
	transSnapFn func() TransitionSnapshot
	slotWidthFn func() float32

	// True when hosted below MainWindow's full-width top header bar (so OS window
	// buttons live in the header above rather than intruding into the tab bar).
	belowHeader atomic.Bool

	// Optional mobile overlay mode provider (returns true on embedded mobile/iOS/Android
	// players where the sidebar always runs as a SafeArea-aware right overlay drawer).
	mobileOverlayMu sync.RWMutex
	mobileOverlayFn func() bool

	// Optional callbacks for retired sidebar tabs.
	subReqMu             sync.RWMutex
	onSubtitlesRequested func()

	chapReqMu           sync.RWMutex
	onChaptersRequested func()

	audioReqMu       sync.RWMutex
	onAudioRequested func()

	videoReqMu       sync.RWMutex
	onVideoRequested func()

	// UI thread post callback when mounted in a view.
	postMu sync.RWMutex
	postFn func(func())

	cleanups []func()
	closeMu  sync.Mutex
	closed   bool
}

// SetFFmpeg configures the FFmpeg controller used to extract embedded text subtitles
// and playlist cover thumbnails.
func (c *Controller) SetFFmpeg(ff *ffmpeg.Controller) {
	c.ffmpegMu.Lock()
	c.ffmpegCtrl = ff
	c.ffmpegMu.Unlock()
	if c.transcriptLoader != nil {
		c.transcriptLoader.setFFmpeg(ff)
	}
	if c.posterLoader != nil {
		c.posterLoader.setFFmpeg(ff)
	}
}

// SetThumbnailProvider configures FFmpeg and the shared disk thumbnail cache
// used to load and cache playlist item cover previews.
func (c *Controller) SetThumbnailProvider(ff *ffmpeg.Controller, cache *ffmpeg.ThumbnailCache) {
	if ff != nil {
		c.ffmpegMu.Lock()
		c.ffmpegCtrl = ff
		c.ffmpegMu.Unlock()
	}
	if c.transcriptLoader != nil && ff != nil {
		c.transcriptLoader.setFFmpeg(ff)
	}
	if c.posterLoader != nil {
		c.posterLoader.setProvider(ff, cache)
	}
}

func (c *Controller) currentFFmpeg() *ffmpeg.Controller {
	c.ffmpegMu.RLock()
	defer c.ffmpegMu.RUnlock()
	return c.ffmpegCtrl
}

// SetAgentProvider registers a lazy factory for the in-process Agent service.
// Opening Transcript, Playlist, or Plugins will NOT invoke ensure; only
// interacting with Agent tabs/actions initializes the service once.
func (c *Controller) SetAgentProvider(ensure func() (*agent.Service, error)) {
	if c.agentShell != nil {
		c.agentShell.setProvider(ensure)
	}
}

// SetAgentService directly attaches an initialized Agent service (for wiring or tests).
func (c *Controller) SetAgentService(svc *agent.Service) {
	if c.agentShell != nil {
		c.agentShell.setService(svc)
	}
}

// HasActiveOverlay reports whether any Agent popover, sheet, or dialog is open
// inside the sidebar so root player shortcuts do not intercept keystrokes.
func (c *Controller) HasActiveOverlay() bool {
	if c.agentShell == nil {
		return false
	}
	return c.agentShell.hasActiveOverlay()
}

// SetPlaylistPosterLoader overrides playlist cover extraction (primarily for tests).
func (c *Controller) SetPlaylistPosterLoader(fn PlaylistPosterLoaderFunc) {
	if c.posterLoader != nil {
		c.posterLoader.setCustom(fn)
	}
}

// SetPlaylistArtworkLoader configures scraped library artwork loading for playlist covers.
func (c *Controller) SetPlaylistArtworkLoader(fn PlaylistArtworkLoaderFunc) {
	if c.posterLoader != nil {
		c.posterLoader.setArtworkLoader(fn)
	}
}

// PosterLoader returns the sidebar's shared playlist poster loader so companion
// windows (such as MiniPlayerWindow) reuse the exact same cover cache and providers.
func (c *Controller) PosterLoader() *PlaylistPosterLoader {
	return c.posterLoader
}

// SetOnSubtitlesRequested registers an optional delegate invoked when legacy callers
// request the retired SidebarSubtitles tab (e.g., to open the Primary Subtitle popover submenu).
func (c *Controller) SetOnSubtitlesRequested(fn func()) {
	c.subReqMu.Lock()
	c.onSubtitlesRequested = fn
	c.subReqMu.Unlock()
}

func (c *Controller) invokeSubtitlesRequested() {
	c.subReqMu.RLock()
	fn := c.onSubtitlesRequested
	c.subReqMu.RUnlock()
	if fn != nil {
		fn()
	}
}

// SetOnChaptersRequested registers an optional delegate invoked when legacy callers
// request the retired SidebarChapters tab (e.g., to open the bottom Chapters popover).
func (c *Controller) SetOnChaptersRequested(fn func()) {
	c.chapReqMu.Lock()
	c.onChaptersRequested = fn
	c.chapReqMu.Unlock()
}

func (c *Controller) invokeChaptersRequested() {
	c.chapReqMu.RLock()
	fn := c.onChaptersRequested
	c.chapReqMu.RUnlock()
	if fn != nil {
		fn()
	}
}

// SetOnAudioRequested registers an optional delegate invoked when legacy callers
// request the retired SidebarAudio tab (e.g., to open the Audio Track popover submenu).
func (c *Controller) SetOnAudioRequested(fn func()) {
	c.audioReqMu.Lock()
	c.onAudioRequested = fn
	c.audioReqMu.Unlock()
}

func (c *Controller) invokeAudioRequested() {
	c.audioReqMu.RLock()
	fn := c.onAudioRequested
	c.audioReqMu.RUnlock()
	if fn != nil {
		fn()
	}
}

// SetOnVideoRequested registers an optional delegate invoked when legacy callers
// request the retired SidebarVideo or SidebarLayout tab (e.g., to open Settings → Video).
func (c *Controller) SetOnVideoRequested(fn func()) {
	c.videoReqMu.Lock()
	c.onVideoRequested = fn
	c.videoReqMu.Unlock()
}

func (c *Controller) invokeVideoRequested() {
	c.videoReqMu.RLock()
	fn := c.onVideoRequested
	c.videoReqMu.RUnlock()
	if fn != nil {
		fn()
	}
}

// SetBelowWindowHeader configures whether the sidebar sits below a full-width
// window header bar so its top tab bar does not reserve OS window-button insets.
func (c *Controller) SetBelowWindowHeader(below bool) {
	c.belowHeader.Store(below)
}

// SetMobileOverlayFunc configures a reactive predicate reporting whether the sidebar
// is hosted inside a mobile touch player (forcing overlay drawer mode with SafeArea insets).
func (c *Controller) SetMobileOverlayFunc(fn func() bool) {
	c.mobileOverlayMu.Lock()
	c.mobileOverlayFn = fn
	c.mobileOverlayMu.Unlock()
}

func (c *Controller) isMobileOverlayTracked() bool {
	c.mobileOverlayMu.RLock()
	fn := c.mobileOverlayFn
	c.mobileOverlayMu.RUnlock()
	if fn != nil {
		return fn()
	}
	return platform.IsMobile()
}

func (c *Controller) isMobileOverlayPeek() bool {
	c.mobileOverlayMu.RLock()
	fn := c.mobileOverlayFn
	c.mobileOverlayMu.RUnlock()
	if fn != nil {
		return ui.Untrack(fn)
	}
	return platform.IsMobile()
}

// ComputeMobileOverlaySidebarWidth computes the clamped right-drawer width for
// mobile touch players: min(360, winW * 0.84) in portrait and min(360, winW * 0.46) in landscape.
func ComputeMobileOverlaySidebarWidth(winW, winH float32) float32 {
	if winW <= 0 {
		return 360
	}
	ratio := float32(0.84)
	if winW > winH && winH > 0 {
		ratio = 0.46
	}
	w := min(float32(360), winW*ratio)
	if w > winW {
		return winW
	}
	return w
}

// SetCollapsedEdgeHover updates whether the pointer is hovering near the right edge
// of the video stage while the sidebar is collapsed. When inStage is false (pointer
// leaving the video stage to enter the expand tab itself or leaving the window),
// clearing is deferred by one UI post tick so a same-tick hover handoff onto the
// expand tab never flickers or toggles PassThrough mid-transition.
func (c *Controller) SetCollapsedEdgeHover(near, inStage bool) {
	c.stageHovered.Store(inStage)
	if inStage {
		if c.trailingGroup.Peek() != GroupNone {
			near = false
		}
		if c.collapsedEdgeNear.Peek() != near {
			c.collapsedEdgeNear.Set(near)
		}
		return
	}
	if !c.collapsedEdgeNear.Peek() {
		return
	}
	c.scheduleClearCollapsedEdgeIfAway()
}

// ResetCollapsedEdgeHover immediately hides the collapsed expand handle (for example
// when entering interactive crop mode or opening an overlay popover).
func (c *Controller) ResetCollapsedEdgeHover() {
	c.stageHovered.Store(false)
	if c.collapsedEdgeNear.Peek() {
		c.collapsedEdgeNear.Set(false)
	}
	if c.collapsedTabHovered.Peek() {
		c.collapsedTabHovered.Set(false)
	}
}

func (c *Controller) clearCollapsedEdgeIfAway() {
	if !c.stageHovered.Load() && !c.collapsedTabHovered.Peek() && c.collapsedEdgeNear.Peek() {
		c.collapsedEdgeNear.Set(false)
	}
}

func (c *Controller) scheduleClearCollapsedEdgeIfAway() {
	c.postMu.RLock()
	post := c.postFn
	c.postMu.RUnlock()
	if post != nil {
		post(c.clearCollapsedEdgeIfAway)
		return
	}
	c.clearCollapsedEdgeIfAway()
}

// SetTransitionCoordinator attaches (or clears with nil) the host window coordinator.
func (c *Controller) SetTransitionCoordinator(coord TransitionCoordinator) {
	c.coordMu.Lock()
	c.coord = coord
	c.coordMu.Unlock()
}

func (c *Controller) transitionCoordinator() TransitionCoordinator {
	c.coordMu.RLock()
	defer c.coordMu.RUnlock()
	return c.coord
}

func (c *Controller) setTransitionSnapshotReader(fn func() TransitionSnapshot) {
	c.transMu.Lock()
	c.transSnapFn = fn
	c.transMu.Unlock()
}

func (c *Controller) setSlotWidthReader(fn func() float32) {
	c.transMu.Lock()
	c.slotWidthFn = fn
	c.transMu.Unlock()
}

// SlotWidthTracked reactively returns the live animated sidebar slot width in DIPs.
func (c *Controller) SlotWidthTracked() float32 {
	c.transMu.RLock()
	fn := c.slotWidthFn
	c.transMu.RUnlock()
	if fn != nil {
		return fn()
	}
	// Before RenderTrailing mounts later in the same view pass, subscribe to
	// trailingGroup (and trailingWidth when already open) so readers re-evaluate
	// on open/close/resize and immediately bind to the live slotWidth memo.
	if c.trailingGroup.Get() != GroupNone {
		return c.trailingWidth.Get()
	}
	return 0
}

// TransitionSnapshot returns the current sidebar animation & slot state.
func (c *Controller) TransitionSnapshot() TransitionSnapshot {
	c.transMu.RLock()
	fn := c.transSnapFn
	c.transMu.RUnlock()
	if fn != nil {
		return fn()
	}
	open := c.trailingGroup.Peek() != GroupNone
	var w, op float32
	if open {
		w = c.trailingWidth.Peek()
		op = 1
	}
	return TransitionSnapshot{
		Open:      open,
		SlotWidth: w,
		Opacity:   op,
		Settled:   true,
	}
}

var _ beeui.SidebarHost = (*Controller)(nil)

// New creates a unified right-sidebar controller wired to core, cfg, plugins, and app actions.
func New(core *player.Core, cfg *config.Store, plugins *plugin.Manager, actions beeui.AppActions) *Controller {
	initDisableAnim := false
	initLeadingW := SidebarDefaultWidth
	initTrailingW := SidebarDefaultWidth
	if cfg != nil {
		initDisableAnim = cfg.Bool(config.KeyDisableAnimations)
		initLeadingW = clampSidebarWidth(float32(cfg.Int(config.KeyLeadingSidebarWidth)), 0)
		initTrailingW = clampSidebarWidth(float32(cfg.Int(config.KeyTrailingSidebarWidth)), 0)
	}
	var initSnap player.Snapshot
	if core != nil && core.Info != nil {
		initSnap = core.Info.Snapshot()
	}

	c := &Controller{
		core:                core,
		cfg:                 cfg,
		plugins:             plugins,
		actions:             actions,
		trailingGroup:       ui.NewSignal(GroupNone),
		lastGroup:           ui.NewSignal(GroupTranscript),
		playlistTab:         ui.NewSignal(beeui.SidebarPlaylist),
		activePlugin:        ui.NewSignal(""),
		disableAnimations:   ui.NewSignal(initDisableAnim),
		collapsedEdgeNear:   ui.NewSignal(false),
		collapsedTabHovered: ui.NewSignal(false),
		leadingWidth:        ui.NewSignal(initLeadingW),
		trailingWidth:       ui.NewSignal(initTrailingW),
		snap:                ui.NewSignalFunc(initSnap, nil),
		transcriptLoader:    newTranscriptLoader(ffmpeg.NewController()),
		posterLoader:        newPlaylistPosterLoader(nil, nil),
		bilingualPrefs:      make(map[string]bilingualPreference),
		webViews:            make(map[string]ui.NativeWebView),
		webViewRev:          ui.NewSignal(0),
		closedPluginTabs:    make(map[string]bool),
		pluginUISig:         ui.NewSignal[uint64](0),
		pluginRegRev:        ui.NewSignal[uint64](0),
		pluginClosedRev:     ui.NewSignal[uint64](0),
		activeCustomTab:     ui.NewSignal(""),
	}
	c.agentShell = newAgentShellState(c)
	c.initReviewMarkers()

	if cfg != nil {
		c.subscribeConfig()
	}
	if core != nil && core.Info != nil {
		off := core.Info.OnChange(func() {
			// Skip cloning snapshots and waking the UI thread when the sidebar is collapsed;
			// syncSnapIfDirty flushes immediately upon opening.
			if !c.trailingOpen.Load() {
				c.snapDirty.Store(true)
				return
			}
			c.postMu.RLock()
			post := c.postFn
			c.postMu.RUnlock()
			if post != nil {
				// Coalesce bursty OnChange notifications into a single UI frame snapshot read.
				if !c.snapPostQueued.CompareAndSwap(false, true) {
					return
				}
				post(func() {
					c.snapPostQueued.Store(false)
					if !c.trailingOpen.Load() {
						c.snapDirty.Store(true)
						return
					}
					c.snap.Set(core.Info.Snapshot())
				})
				return
			}
			// Defer syncing until the sidebar view mounts so background/render-time
			// snapshot notifications never write a signal during another view's render.
			c.snapDirty.Store(true)
		})
		c.cleanups = append(c.cleanups, off)
	}
	return c
}

func (c *Controller) syncSnapIfDirty() {
	if c.snapDirty.Swap(false) && c.core != nil && c.core.Info != nil {
		c.snap.Set(c.core.Info.Snapshot())
	}
}

func (c *Controller) setTrailingGroup(g PanelGroup) {
	open := g != GroupNone
	c.trailingOpen.Store(open)
	if open {
		c.syncSnapIfDirty()
	}
	c.trailingGroup.Set(g)
}

// Close releases preference and playback subscriptions.
func (c *Controller) Close() {
	c.cleanupPluginUI()
	if c.agentShell != nil {
		c.agentShell.close()
	}
	c.closeMu.Lock()
	if c.closed {
		c.closeMu.Unlock()
		return
	}
	c.closed = true
	cleanups := c.cleanups
	c.cleanups = nil
	c.closeMu.Unlock()
	for _, fn := range cleanups {
		if fn != nil {
			fn()
		}
	}
}

func (c *Controller) dispatchAsync(fn func()) bool {
	c.postMu.RLock()
	post := c.postFn
	c.postMu.RUnlock()
	if post != nil {
		post(fn)
		return true
	}
	if mygo.App.IsReady() {
		mygo.RunOnMain(fn)
		return true
	}
	return false
}

func (c *Controller) dispatch(fn func()) {
	if c.dispatchAsync(fn) {
		return
	}
	fn()
}

func (c *Controller) bindContextPost() {
	ctx := ui.Current()
	if ctx == nil {
		return
	}
	if c.snapDirty.Swap(false) && c.core != nil && c.core.Info != nil {
		c.snap = ui.NewSignalFunc(c.core.Info.Snapshot(), nil)
	}
	c.postMu.Lock()
	c.postFn = ctx.Post
	c.postMu.Unlock()
	if c.agentShell != nil && c.agentShell.providersDirty.Swap(false) {
		ctx.Post(func() {
			if svc := c.agentShell.service(); svc != nil {
				c.agentShell.refreshProvidersFromService(svc)
				c.agentShell.scanningCLIs.Set(false)
			}
		})
	}
	ui.OnCleanup(func() {
		c.postMu.Lock()
		c.postFn = nil
		c.postMu.Unlock()
	})
}

func (c *Controller) subscribeConfig() {
	sub := func(key config.Key, fn func()) {
		off := c.cfg.Subscribe(key, func(config.Key, any) {
			c.dispatch(fn)
		})
		c.cleanups = append(c.cleanups, off)
	}
	sub(config.KeyDisableAnimations, func() {
		c.disableAnimations.Set(c.cfg.Bool(config.KeyDisableAnimations))
	})
	sub(config.KeyLeadingSidebarWidth, func() {
		c.leadingWidth.Set(clampSidebarWidth(float32(c.cfg.Int(config.KeyLeadingSidebarWidth)), 0))
	})
	sub(config.KeyTrailingSidebarWidth, func() {
		c.trailingWidth.Set(clampSidebarWidth(float32(c.cfg.Int(config.KeyTrailingSidebarWidth)), 0))
	})
}

func clampSidebarWidth(w, windowWidth float32) float32 {
	if w <= 0 {
		w = SidebarDefaultWidth
	}
	maxW := SidebarMaxWidth
	if windowWidth > 0 {
		ratioMax := windowWidth * SidebarMaxWindowRatio
		if ratioMax < maxW {
			maxW = ratioMax
		}
		if stageCap := windowWidth - 240; stageCap < maxW {
			maxW = stageCap
		}
	}
	if maxW < SidebarMinWidth {
		maxW = SidebarMinWidth
	}
	if w < SidebarMinWidth {
		return SidebarMinWidth
	}
	if w > maxW {
		return maxW
	}
	return w
}

// resolvedPanelWidth computes the actual rendered width for the sidebar inside
// windowWidth DIPs. When hosted beside a video stage (TransitionCoordinator is
// attached), it also honors the 240px video stage floor on ultra-narrow
// viewports where the host window could not widen, while preserving the user's
// stored trailingWidth preference so the panel recovers automatically once the
// window widens.
func (c *Controller) resolvedPanelWidthForSize(preferred float32, sz ui.Size, mobileOverlay bool) float32 {
	if mobileOverlay && sz.Width > 0 {
		return ComputeMobileOverlaySidebarWidth(sz.Width, sz.Height)
	}
	return c.resolvedPanelWidth(preferred, sz.Width)
}

func (c *Controller) resolvedPanelWidth(preferred, windowWidth float32) float32 {
	if windowWidth > 0 && windowWidth < SidebarOverlayBreakpoint {
		p := preferred
		if p <= 0 {
			p = SidebarDefaultWidth
		}
		return min(p, windowWidth)
	}
	w := clampSidebarWidth(preferred, windowWidth)
	if windowWidth > 0 && c.transitionCoordinator() != nil {
		if stageCap := max(float32(0), windowWidth-240); stageCap < w {
			return stageCap
		}
	}
	if windowWidth > 0 && w > windowWidth {
		return windowWidth
	}
	return w
}

// SideForGroup returns SideTrailing for all panel groups in the unified right-sidebar layout.
func (c *Controller) SideForGroup(PanelGroup) Side {
	return SideTrailing
}

// Show displays the requested sidebar tab in the unified right sidebar.
// Retired SidebarVideo, SidebarLayout, SidebarAudio, SidebarSubtitles, and SidebarChapters
// requests safely delegate to their respective callbacks (or no-op) without opening the sidebar.
func (c *Controller) Show(tab beeui.SidebarTab) {
	tab = normalizeTab(tab)
	if tab == beeui.SidebarVideo {
		c.invokeVideoRequested()
		return
	}
	if tab == beeui.SidebarAudio {
		c.invokeAudioRequested()
		return
	}
	if tab == beeui.SidebarSubtitles {
		c.invokeSubtitlesRequested()
		return
	}
	if tab == beeui.SidebarChapters {
		c.invokeChaptersRequested()
		return
	}
	group := TabGroup(tab)
	if group == GroupNone {
		return
	}
	switch group {
	case GroupPlaylist:
		c.playlistTab.Set(beeui.SidebarPlaylist)
	case GroupPlugins:
		if c.activePlugin.Peek() == "" && c.plugins != nil {
			if list := c.plugins.SidebarTabPlugins(); len(list) > 0 {
				c.activePlugin.Set(list[0].Manifest.Identifier)
			}
		}
	case GroupAgent:
		if c.agentShell != nil {
			c.agentShell.activateCurrentOrOverview()
		}
	}
	if group != GroupAgent && c.agentShell != nil && mygo.App.IsReady() {
		c.agentShell.warmUpInBackground()
	}
	c.collapsedEdgeNear.Set(false)
	c.collapsedTabHovered.Set(false)
	c.lastGroup.Set(group)
	c.setTrailingGroup(group)
}

// ShowLast opens the sidebar on the most recently active tab (defaulting to Transcript).
func (c *Controller) ShowLast() {
	switch c.lastGroup.Peek() {
	case GroupPlaylist:
		c.Show(beeui.SidebarPlaylist)
	case GroupAgent:
		c.Show(beeui.SidebarAgent)
	case GroupPlugins:
		if len(c.sidebarPluginsSorted()) > 0 {
			c.Show(beeui.SidebarPlugins)
			return
		}
		c.Show(beeui.SidebarTranscript)
	case GroupReviewMarkers:
		if c.hasReviewMarkersConfigured() {
			c.ShowReviewMarkersTab()
			return
		}
		c.Show(beeui.SidebarTranscript)
	default:
		c.Show(beeui.SidebarTranscript)
	}
}

// Toggle hides the unified right sidebar if tab is currently showing, otherwise switches to tab.
func (c *Controller) Toggle(tab beeui.SidebarTab) {
	tab = normalizeTab(tab)
	if tab == beeui.SidebarVideo {
		c.invokeVideoRequested()
		return
	}
	if tab == beeui.SidebarAudio {
		c.invokeAudioRequested()
		return
	}
	if tab == beeui.SidebarSubtitles {
		c.invokeSubtitlesRequested()
		return
	}
	if tab == beeui.SidebarChapters {
		c.invokeChaptersRequested()
		return
	}
	if c.IsShowing(tab) {
		c.setTrailingGroup(GroupNone)
		return
	}
	c.Show(tab)
}

// HideAll closes the unified right sidebar.
func (c *Controller) HideAll() {
	c.setTrailingGroup(GroupNone)
}

// HideSide closes the unified right sidebar.
func (c *Controller) HideSide(Side) {
	c.setTrailingGroup(GroupNone)
}

// IsShowing reports whether tab is currently displayed in the unified right sidebar.
func (c *Controller) IsShowing(tab beeui.SidebarTab) bool {
	group := TabGroup(tab)
	if group == GroupNone || c.trailingGroup.Peek() != group {
		return false
	}
	switch group {
	case GroupTranscript:
		return tab == beeui.SidebarTranscript
	case GroupPlaylist:
		return c.playlistTab.Peek() == tab
	case GroupPlugins:
		return true
	case GroupAgent:
		return tab == beeui.SidebarAgent
	default:
		return false
	}
}

// IsShowingTracked reactively reports whether tab is currently displayed in the unified right sidebar.
func (c *Controller) IsShowingTracked(tab beeui.SidebarTab) bool {
	group := TabGroup(tab)
	if group == GroupNone || c.trailingGroup.Get() != group {
		return false
	}
	switch group {
	case GroupTranscript:
		return tab == beeui.SidebarTranscript
	case GroupPlaylist:
		return c.playlistTab.Get() == tab
	case GroupPlugins:
		return true
	case GroupAgent:
		return tab == beeui.SidebarAgent
	default:
		return false
	}
}

// IsAnyShowing reports whether the unified right sidebar is open.
func (c *Controller) IsAnyShowing() bool {
	return c.trailingGroup.Peek() != GroupNone
}

// IsAnyShowingTracked reactively reports whether the unified right sidebar is open.
func (c *Controller) IsAnyShowingTracked() bool {
	return c.trailingGroup.Get() != GroupNone
}

// LeadingWidth returns the current Leading sidebar width in DIPs.
func (c *Controller) LeadingWidth() float32 { return c.leadingWidth.Peek() }

// TrailingWidth returns the current Trailing sidebar width in DIPs.
func (c *Controller) TrailingWidth() float32 { return c.trailingWidth.Peek() }

// SetLeadingWidth updates and persists the Leading sidebar width.
func (c *Controller) SetLeadingWidth(w float32) {
	clamped := clampSidebarWidth(w, 0)
	c.leadingWidth.Set(clamped)
	if c.cfg != nil {
		_ = c.cfg.Set(config.KeyLeadingSidebarWidth, int(math.Round(float64(clamped))))
	}
}

// SetTrailingWidth updates and persists the Trailing sidebar width.
func (c *Controller) SetTrailingWidth(w float32) {
	c.setTrailingWidthBounded(w, 0)
}

func (c *Controller) setTrailingWidthBounded(w, windowWidth float32) {
	clamped := clampSidebarWidth(w, windowWidth)
	c.trailingWidth.Set(clamped)
	if c.cfg != nil {
		_ = c.cfg.Set(config.KeyTrailingSidebarWidth, int(math.Round(float64(clamped))))
	}
}

// AttachWebView binds a *mygo.WebView for a plugin sidebar tab.
func (c *Controller) AttachWebView(pluginID string, wv *mygo.WebView) {
	if wv == nil {
		c.AttachNativeWebView(pluginID, nil)
		return
	}
	c.AttachNativeWebView(pluginID, wv)
}

// AttachNativeWebView binds any ui.NativeWebView (including *mygo.WebView or *ui.TestWebView) for pluginID.
func (c *Controller) AttachNativeWebView(pluginID string, wv ui.NativeWebView) {
	if pluginID == "" {
		return
	}
	c.wvMu.Lock()
	if wv == nil {
		delete(c.webViews, pluginID)
	} else {
		c.webViews[pluginID] = wv
	}
	c.wvMu.Unlock()
	c.dispatch(func() {
		c.webViewRev.Update(func(v int) int { return v + 1 })
	})
}

func (c *Controller) getWebView(pluginID string) ui.NativeWebView {
	c.wvMu.RLock()
	defer c.wvMu.RUnlock()
	return c.webViews[pluginID]
}

// RenderLeading is a no-op because all sidebar panels are unified on the right (trailing) edge.
func (c *Controller) RenderLeading() {}

// RenderTrailing renders the unified right-side sidebar into the current MyGo view.
func (c *Controller) RenderTrailing() {
	c.bindContextPost()
	c.renderTrailingPanel()
}

func (c *Controller) tokensTracked() sidebarVisualTokens {
	return cinemaSidebarTokens
}

func (c *Controller) currentActiveTabKeyTracked() string {
	grp := c.trailingGroup.Get()
	if grp == GroupNone {
		grp = c.lastGroup.Get()
	}
	switch grp {
	case GroupPlaylist:
		return string(beeui.SidebarPlaylist)
	case GroupPlugins:
		return string(beeui.SidebarPlugins)
	case GroupPluginTab:
		if k := c.activeCustomTab.Get(); k != "" {
			return "plugin:" + k
		}
		return string(beeui.SidebarTranscript)
	case GroupAgent:
		if c.agentShell != nil {
			if k := c.agentShell.activeTabKeyTracked(); k != "" {
				return k
			}
		}
		return agentOverviewTabKey
	case GroupReviewMarkers:
		return reviewMarkersTabKey
	default:
		return string(beeui.SidebarTranscript)
	}
}

func (c *Controller) renderTrailingPanel() {
	tk := cinemaSidebarTokens
	ctx := ui.Current()
	winSize := ctx.Size()
	titleBar := ctx.TitleBar()
	safeArea := ctx.SafeArea()
	isMobileOverlay := ui.NewMemo(c.isMobileOverlayTracked)
	isOverlay := ui.NewMemo(func() bool {
		if isMobileOverlay.Get() {
			return true
		}
		w := winSize.Get().Width
		return w > 0 && w < SidebarOverlayBreakpoint
	})

	initWidth := c.resolvedPanelWidthForSize(c.trailingWidth.Peek(), winSize.Peek(), c.isMobileOverlayPeek())
	initSlot := float32(0)
	if c.trailingGroup.Peek() != GroupNone {
		initSlot = initWidth
	}
	animWidth := ui.NewAnimated(initSlot, sidebarOpenWidthAnim)
	panelWidth := ui.NewSignal(initWidth)
	pinnedVideo := ui.NewSignal(float32(0))
	closing := ui.NewSignal(false)
	dragging := ui.NewSignal(false)

	// The main window's video stage takes the remaining width. During a
	// native resize this leaves exactly the pinned video width on its side
	// of the divider; for in-window transitions the GPU spring drives the
	// slot directly without resizing the OS window.
	slotWidth := ui.NewMemo(func() float32 {
		if pin := pinnedVideo.Get(); pin > 0 {
			return min(max(0, winSize.Get().Width-pin), panelWidth.Get())
		}
		return min(max(0, animWidth.Get()), panelWidth.Get())
	})
	canResize := func() bool {
		return c.trailingGroup.Get() != GroupNone && pinnedVideo.Get() == 0 && !isOverlay.Get()
	}
	c.setSlotWidthReader(slotWidth.Get)
	c.setTransitionSnapshotReader(func() TransitionSnapshot {
		open := c.trailingGroup.Peek() != GroupNone
		native := pinnedVideo.Peek() > 0
		width := slotWidth.Peek()
		alpha := float32(1)
		if width == 0 && !open {
			alpha = 0
		}
		return TransitionSnapshot{
			Open:           open,
			Closing:        closing.Peek(),
			WindowExpanded: native,
			WaitingExpand:  native && open,
			DraggingResize: dragging.Peek(),
			SlotWidth:      width,
			Opacity:        alpha,
			Settled:        !native && !closing.Peek() && ui.Untrack(animWidth.Settled),
		}
	})

	var cancelDeadline func()
	stopDeadline := func() {
		if cancelDeadline != nil {
			cancelDeadline()
			cancelDeadline = nil
		}
	}
	ui.OnCleanup(func() {
		stopDeadline()
		c.setSlotWidthReader(nil)
		c.setTransitionSnapshotReader(nil)
	})

	setSlot := func(width float32, animation ui.Animation) {
		if c.disableAnimations.Peek() {
			animWidth.Jump(width)
		} else {
			animWidth.Animate(width, animation)
		}
	}
	finish := func(open, reached bool) {
		stopDeadline()
		pinnedVideo.Set(0)
		closing.Set(false)
		if coord := c.transitionCoordinator(); coord != nil {
			coord.FinishSidebarTransition(open, reached, panelWidth.Peek())
		}
	}

	ui.Watch(func() bool {
		return c.trailingGroup.Get() != GroupNone
	}, func(open, previous bool) {
		if open == previous {
			return
		}
		stopDeadline()
		prevPinned := pinnedVideo.Peek()
		currentSlot := slotWidth.Peek()
		closing.Set(!open)
		var plan TransitionPlan
		if coord := c.transitionCoordinator(); coord != nil {
			if open {
				plan = coord.PrepareSidebarOpen(c.trailingWidth.Peek())
			} else {
				plan = coord.PrepareSidebarClose()
			}
		}
		if open {
			mobileOv := c.isMobileOverlayPeek()
			if plan.TargetSidebarWidth <= 0 {
				plan.TargetSidebarWidth = c.resolvedPanelWidthForSize(c.trailingWidth.Peek(), winSize.Peek(), mobileOv)
			} else if plan.PinnedVideoWidth == 0 {
				if mobileOv {
					plan.TargetSidebarWidth = c.resolvedPanelWidthForSize(c.trailingWidth.Peek(), winSize.Peek(), true)
				} else if ww := winSize.Peek().Width; ww > 0 && ww < SidebarOverlayBreakpoint && plan.TargetSidebarWidth > ww {
					plan.TargetSidebarWidth = ww
				}
			}
		}
		if plan.TargetSidebarWidth > 0 {
			panelWidth.Set(plan.TargetSidebarWidth)
		}
		pinnedVideo.Set(plan.PinnedVideoWidth)
		if plan.PinnedVideoWidth > 0 {
			animWidth.Jump(currentSlot)
			cancelDeadline = ctx.After(sidebarFrameTimeout, func() {
				visible := slotWidth.Peek()
				animWidth.Jump(visible)
				if open {
					panelWidth.Set(c.resolvedPanelWidthForSize(c.trailingWidth.Peek(), winSize.Peek(), c.isMobileOverlayPeek()))
					finish(true, false)
					setSlot(panelWidth.Peek(), sidebarOpenWidthAnim)
				} else {
					pinnedVideo.Set(0)
					setSlot(0, sidebarCloseWidthAnim)
				}
			})
			return
		}

		// Preserve live spring velocity when reversing an in-window transition mid-flight.
		if prevPinned > 0 {
			animWidth.Jump(currentSlot)
		}
		if open {
			setSlot(panelWidth.Peek(), sidebarOpenWidthAnim)
		} else {
			setSlot(0, sidebarCloseWidthAnim)
		}
	})

	ui.Watch(func() bool {
		pin := pinnedVideo.Get()
		if pin <= 0 {
			return false
		}
		width := winSize.Get().Width
		if closing.Get() {
			return width <= pin
		}
		return width >= pin+panelWidth.Get()
	}, func(reached, _ bool) {
		if !reached || pinnedVideo.Peek() <= 0 {
			return
		}
		open := !closing.Peek()
		width := float32(0)
		if open {
			width = panelWidth.Peek()
		}
		animWidth.Jump(width)
		finish(open, true)
	})
	ui.Watch(func() bool {
		return closing.Get() && pinnedVideo.Get() == 0 && animWidth.Settled()
	}, func(done, _ bool) {
		if done && closing.Peek() {
			finish(false, false)
		}
	})

	ui.Watch(func() float32 {
		return c.resolvedPanelWidthForSize(c.trailingWidth.Get(), winSize.Get(), isMobileOverlay.Get())
	}, func(width, _ float32) {
		if c.trailingGroup.Peek() == GroupNone || pinnedVideo.Peek() != 0 || width == panelWidth.Peek() {
			return
		}
		panelWidth.Set(width)
		if dragging.Peek() || ui.Untrack(animWidth.Settled) {
			animWidth.Jump(width)
		} else {
			setSlot(width, sidebarOpenWidthAnim)
		}
		if coord := c.transitionCoordinator(); coord != nil {
			coord.SidebarWidthChanged(width)
		}
	})

	ui.Box().
		Label("Sidebar Slot").
		PassThrough(func() bool { return c.trailingGroup.Get() == GroupNone }).
		Style(s.Dynamic(func() s.Attr {
			return s.Of(s.Position(s.Relative), s.Width(slotWidth.Get()), s.Height(s.Fill), s.NoShrink(true))
		})).
		Children(func() {
			ui.Box().
				Style(s.Width(s.Fill), s.Height(s.Fill), s.Overflow(s.Clip)).
				Children(func() {
					ui.Show(func() bool {
						return c.trailingGroup.Get() != GroupNone || slotWidth.Get() > 0
					}, func() {
						ui.Box().
							Label("Trailing Sidebar").
							Style(s.Width(s.Fill), s.Height(s.Fill), s.Overflow(s.Clip)).
							Children(func() {
								ui.Box().
									Label("Trailing Sidebar Surface").
									Style(s.Dynamic(func() s.Attr {
										return s.Of(
											s.Position(s.Relative),
											s.Width(panelWidth.Get()),
											s.Height(s.Fill),
											s.NoShrink(true),
											s.Background(tk.panelBg),
											s.TextColor(tk.textPrimary),
											s.Overflow(s.Clip),
										)
									})).
									Children(func() {
										ui.Column().
											Style(
												s.Width(s.Fill), s.Height(s.Fill), s.MinHeight(0), s.Align(s.Stretch),
												s.Dynamic(func() s.Attr {
													safe := safeArea.Get()
													topSafe := float32(0)
													rightSafe := float32(0)
													bottomSafe := max(float32(0), safe.Bottom)
													if isMobileOverlay.Get() {
														topSafe = max(float32(0), safe.Top)
														rightSafe = max(float32(0), safe.Right)
													}
													leftBorder := float32(1)
													if isOverlay.Get() && panelWidth.Get() >= winSize.Get().Width-1 {
														leftBorder = 0
													}
													return s.Padding(topSafe, rightSafe, bottomSafe, leftBorder)
												}),
											).
											Children(func() {
												c.renderTopTabBar(titleBar, panelWidth, isOverlay)

												paneOpacity := ui.NewAnimated(1, vidbeeTabBodyFadeAnim)
												ui.Watch(func() PanelGroup {
													return c.trailingGroup.Get()
												}, func(cur, prev PanelGroup) {
													if prev == GroupNone || cur == GroupNone || cur == prev {
														return
													}
													if c.disableAnimations.Peek() {
														paneOpacity.Jump(1)
														return
													}
													paneOpacity.Jump(0)
													paneOpacity.Animate(1, vidbeeTabBodyFadeAnim)
												})

												ui.Column().
													Label("Sidebar Tab Panel").
													Style(
														s.Grow(1),
														s.MinHeight(0),
														s.Width(s.Fill),
														s.Align(s.Stretch),
														ui.LiveOpacity(paneOpacity),
													).
													Children(func() {
														ui.Dynamic(func() {
															grp := c.trailingGroup.Get()
															if grp == GroupNone {
																grp = c.lastGroup.Get()
															}
															switch grp {
															case GroupPlaylist:
																c.renderPlaylistBody(panelWidth)
															case GroupPlugins:
																c.renderPluginsPane(panelWidth)
															case GroupPluginTab:
																c.renderCustomPluginTabPane()
															case GroupAgent:
																c.renderAgentPane(panelWidth)
															case GroupReviewMarkers:
																c.renderReviewMarkersPane()
															default:
																c.renderTranscriptPane(panelWidth)
															}
														})
													})
											})
										c.renderAgentOverlays(panelWidth)
										c.renderResizeHandle(winSize, dragging, panelWidth.Peek, canResize)
									})
							})
					})
				})

			// Protruding left-rounded edge tabs flush with the sidebar boundary
			// (rendered outside the clipped slot so they sit cleanly over the Video Stage edge):
			//   - Expanded: Kubai chevron-right (>) to collapse / drag-resize
			//   - Collapsed: Kubai chevron-left (<) revealed when the cursor hovers near the right edge
			// Hidden in narrow phone overlay mode where the drawer fills the viewport and uses a header close button.
			ui.Show(func() bool {
				return !isOverlay.Get() && c.trailingGroup.Get() != GroupNone && slotWidth.Get() > 0
			}, func() {
				c.renderCollapseTabHandle(winSize, dragging, panelWidth.Peek, canResize)
			})
			ui.Show(func() bool {
				return !isOverlay.Get() && c.trailingGroup.Get() == GroupNone && slotWidth.Get() == 0
			}, func() {
				c.renderExpandTabHandle()
			})
		})
}

func (c *Controller) renderResizeHandle(winSize ui.Reader[ui.Size], draggingSig *ui.Signal[bool], panelWidth func() float32, canResize func() bool) {
	tk := cinemaSidebarTokens
	hovered := ui.NewSignal(false)

	var dragging bool
	var startWindowX float32
	var startWidth float32

	ui.Box().
		Label(i18n.T("sidebar.resize")).
		PassThrough(func() bool { return !canResize() }).
		Style(
			s.Position(s.Absolute),
			s.Left(0),
			s.Top(0),
			s.Bottom(0),
			s.Width(resizeHandleHitWidth),
			s.Cursor(s.CursorResizeColumn),
		).
		OnHover(func(in bool) {
			hovered.Set(in)
		}).
		OnPointer(func(ev ui.PointerEvent) {
			switch ev.Kind {
			case ui.PointerPress:
				if ev.Button != 0 || !ui.Untrack(canResize) {
					return
				}
				dragging = true
				draggingSig.Set(true)
				startWindowX = ev.Window.X
				startWidth = panelWidth()
			case ui.PointerMove:
				if !dragging || ev.Button != 0 {
					return
				}
				delta := ev.Window.X - startWindowX
				next := clampSidebarWidth(startWidth-delta, winSize.Peek().Width)
				c.trailingWidth.Set(next)
			case ui.PointerRelease, ui.PointerCancel:
				if !dragging {
					return
				}
				if ev.Kind == ui.PointerRelease && ev.Button != 0 {
					return
				}
				dragging = false
				draggingSig.Set(false)
				c.setTrailingWidthBounded(c.trailingWidth.Peek(), winSize.Peek().Width)
			}
		}).
		Children(func() {
			// Crisp 1px vertical panel border hairline at left edge.
			ui.Box().
				PassThrough(true).
				Style(
					s.Position(s.Absolute),
					s.Left(0),
					s.Top(0),
					s.Bottom(0),
					s.Width(1),
					ui.Animate(dividerGlowTransition),
					s.Dynamic(func() s.Attr {
						if draggingSig.Get() {
							return s.Background(tk.dividerActive)
						}
						if hovered.Get() {
							return s.Background(tk.dividerHover)
						}
						return s.Background(tk.panelEdgeBorder)
					}),
				)
		})
}

// renderCollapseTabHandle renders the sleek left-rounded translucent edge tab with a
// crisp chevron protruding onto the Video Stage flush against the sidebar's left border.
// Clicking the tab collapses the sidebar; dragging it horizontally resizes the sidebar
// smoothly while clamping at SidebarMinWidth without auto-collapsing.
func (c *Controller) renderCollapseTabHandle(winSize ui.Reader[ui.Size], draggingSig *ui.Signal[bool], panelWidth func() float32, canResize func() bool) {
	hovered := ui.NewSignal(false)
	pressed := ui.NewSignal(false)

	var active bool
	var moved bool
	var startWindowX float32
	var startWidth float32

	ui.Box().
		PassThrough(true).
		Style(
			s.Position(s.Absolute),
			s.Left(-collapseTabWidth),
			s.Top(0),
			s.Bottom(0),
			s.Width(collapseTabWidth),
			s.Align(s.Center),
			s.Justify(s.Center),
		).
		Children(func() {
			ui.Box().
				Label("Sidebar Resize Indicator").
				Tooltip(i18n.T("sidebar.close")).
				Style(
					s.Width(collapseTabWidth),
					s.Height(collapseTabHeight),
					s.Radius(8, 0, 0, 8),
					s.BorderWidth(1, 0, 1, 1),
					s.Align(s.Center),
					s.Justify(s.Center),
					s.Shadow(s.BoxShadow{X: -2, Y: 2, Blur: 10, Color: s.RGBA(0, 0, 0, 0.28)}),
					ui.Animate(resizeThumbTransition),
					s.Dynamic(func() s.Attr {
						if draggingSig.Get() {
							return s.Of(
								s.Cursor(s.CursorResizeColumn),
								s.Background(s.RGBA(56, 56, 64, 0.92)),
								s.BorderColor(s.RGBA(255, 255, 255, 0.26)),
								s.TextColor(s.RGB(255, 255, 255)),
							)
						}
						if pressed.Get() {
							return s.Of(
								s.Cursor(s.CursorPointer),
								s.Background(s.RGBA(48, 48, 56, 0.90)),
								s.BorderColor(s.RGBA(255, 255, 255, 0.24)),
								s.TextColor(s.RGB(255, 255, 255)),
							)
						}
						if hovered.Get() {
							return s.Of(
								s.Cursor(s.CursorPointer),
								s.Background(s.RGBA(44, 44, 50, 0.84)),
								s.BorderColor(s.RGBA(255, 255, 255, 0.22)),
								s.TextColor(s.RGB(255, 255, 255)),
							)
						}
						return s.Of(
							s.Cursor(s.CursorPointer),
							s.Background(s.RGBA(32, 32, 36, 0.68)),
							s.BorderColor(s.RGBA(255, 255, 255, 0.14)),
							s.TextColor(s.RGBA(255, 255, 255, 0.90)),
						)
					}),
				).
				OnHover(func(in bool) {
					hovered.Set(in)
				}).
				OnPointer(func(ev ui.PointerEvent) {
					switch ev.Kind {
					case ui.PointerPress:
						if ev.Button != 0 {
							return
						}
						active = true
						moved = false
						pressed.Set(true)
						startWindowX = ev.Window.X
						startWidth = panelWidth()
					case ui.PointerMove:
						if !active || ev.Button != 0 {
							return
						}
						delta := ev.Window.X - startWindowX
						if !moved {
							if math.Abs(float64(delta)) < float64(collapseTabDragSlop) || !ui.Untrack(canResize) {
								return
							}
							moved = true
							draggingSig.Set(true)
						}
						next := clampSidebarWidth(startWidth-delta, winSize.Peek().Width)
						c.trailingWidth.Set(next)
					case ui.PointerRelease:
						if !active || ev.Button != 0 {
							return
						}
						wasDrag := moved
						active = false
						moved = false
						pressed.Set(false)
						if wasDrag {
							draggingSig.Set(false)
							c.setTrailingWidthBounded(c.trailingWidth.Peek(), winSize.Peek().Width)
							return
						}
						c.HideAll()
					case ui.PointerCancel:
						if !active {
							return
						}
						wasDrag := moved
						active = false
						moved = false
						pressed.Set(false)
						if wasDrag {
							draggingSig.Set(false)
							c.setTrailingWidthBounded(c.trailingWidth.Peek(), winSize.Peek().Width)
						}
					}
				}).
				Children(func() {
					ui.Icon(sbIcon("chevron-right")).Style(
						s.Width(15),
						s.Height(15),
						s.NoShrink(true),
					)
				})
		})
}

// renderExpandTabHandle renders the matching collapsed-state edge tab with Kubai Icons'
// chevron-left (<) flush against the right edge of the Video Stage. It stays completely
// hidden and pass-through during unobstructed playback and glides smoothly into view
// when the cursor approaches the right edge, expanding the sidebar on click.
func (c *Controller) renderExpandTabHandle() {
	pressed := ui.NewSignal(false)
	var active bool

	revealed := func() bool {
		return c.collapsedEdgeNear.Get() || c.collapsedTabHovered.Get()
	}

	ui.Box().
		PassThrough(true).
		Style(
			s.Position(s.Absolute),
			s.Left(-collapseTabWidth),
			s.Top(0),
			s.Bottom(0),
			s.Width(collapseTabWidth),
			s.Align(s.Center),
			s.Justify(s.Center),
		).
		Children(func() {
			ui.Box().
				Label("Sidebar Expand Indicator").
				Tooltip(i18n.T("osc.toggleSidebar")).
				PassThrough(func() bool { return !revealed() }).
				Style(
					s.Width(collapseTabWidth),
					s.Height(collapseTabHeight),
					s.Radius(8, 0, 0, 8),
					s.BorderWidth(1, 0, 1, 1),
					s.Align(s.Center),
					s.Justify(s.Center),
					s.Shadow(s.BoxShadow{X: -2, Y: 2, Blur: 10, Color: s.RGBA(0, 0, 0, 0.28)}),
					ui.Animate(resizeThumbTransition),
					s.Dynamic(func() s.Attr {
						if !revealed() {
							return s.Of(
								s.Opacity(0),
								s.Translate(6, 0),
								s.Background(s.RGBA(32, 32, 36, 0.68)),
								s.BorderColor(s.RGBA(255, 255, 255, 0.14)),
								s.TextColor(s.RGBA(255, 255, 255, 0.90)),
							)
						}
						if pressed.Get() {
							return s.Of(
								s.Opacity(1),
								s.Translate(0, 0),
								s.Cursor(s.CursorPointer),
								s.Background(s.RGBA(48, 48, 56, 0.90)),
								s.BorderColor(s.RGBA(255, 255, 255, 0.24)),
								s.TextColor(s.RGB(255, 255, 255)),
							)
						}
						if c.collapsedTabHovered.Get() {
							return s.Of(
								s.Opacity(1),
								s.Translate(0, 0),
								s.Cursor(s.CursorPointer),
								s.Background(s.RGBA(44, 44, 50, 0.84)),
								s.BorderColor(s.RGBA(255, 255, 255, 0.22)),
								s.TextColor(s.RGB(255, 255, 255)),
							)
						}
						return s.Of(
							s.Opacity(1),
							s.Translate(0, 0),
							s.Cursor(s.CursorPointer),
							s.Background(s.RGBA(32, 32, 36, 0.68)),
							s.BorderColor(s.RGBA(255, 255, 255, 0.14)),
							s.TextColor(s.RGBA(255, 255, 255, 0.90)),
						)
					}),
				).
				OnHover(func(in bool) {
					c.collapsedTabHovered.Set(in)
					if !in {
						pressed.Set(false)
						active = false
						c.scheduleClearCollapsedEdgeIfAway()
					}
				}).
				OnPointer(func(ev ui.PointerEvent) {
					switch ev.Kind {
					case ui.PointerPress:
						if ev.Button != 0 {
							return
						}
						active = true
						pressed.Set(true)
					case ui.PointerRelease:
						if !active || ev.Button != 0 {
							return
						}
						active = false
						pressed.Set(false)
						c.collapsedEdgeNear.Set(false)
						c.collapsedTabHovered.Set(false)
						c.ShowLast()
					case ui.PointerCancel:
						if !active {
							return
						}
						active = false
						pressed.Set(false)
					}
				}).
				Children(func() {
					ui.Icon(sbIcon("chevron-left")).Style(
						s.Width(15),
						s.Height(15),
						s.NoShrink(true),
					)
				})
		})
}

type headerTabItem struct {
	key           string
	tab           beeui.SidebarTab
	labelKey      string
	label         string
	icon          string
	iconOnly      bool
	dividerBefore bool
	badge         string
	statusDot     bool
	statusColor   string
	statusPulse   bool
	closable      bool
	pluginTabKey  string
	agentTabKind  string // "overview", "skill", "chat"
	agentSkill    string
	agentThreadID string
}

// renderTopTabBar renders VidBee's video-detail underline tab bar flush at the top
// of the sidebar: leftmost icon-only core group (Transcript, Overview, Playlist)
// followed by skill/chat/plugin tabs with a crisp 2px bottom accent underline flush
// with the hairline border.
func (c *Controller) renderTopTabBar(titleBar ui.Reader[ui.TitleBar], panelWidth ui.Reader[float32], isOverlay ui.Reader[bool]) {
	tk := cinemaSidebarTokens
	belowHeader := c.belowHeader.Load()
	bar := ui.Row().
		Label("Sidebar Tab Bar")
	if belowHeader {
		bar.Style(
			s.Width(s.Fill),
			s.Height(sidebarTabBarHeight),
			s.NoShrink(true),
			s.BorderWidth(0, 0, 1, 0),
			s.BorderColor(tk.hairline),
			s.Align(s.Stretch),
		)
	} else {
		bar.DragWindow().Style(
			s.Width(s.Fill),
			s.NoShrink(true),
			s.BorderWidth(0, 0, 1, 0),
			s.BorderColor(tk.hairline),
			s.Align(s.Stretch),
			s.Dynamic(func() s.Attr {
				tb := titleBar.Get()
				h := max(sidebarTabBarHeight, tb.Height)
				return s.Of(
					s.Height(h),
					s.Padding(0, max(float32(0), tb.Right), 0, 0),
				)
			}),
		)
	}
	bar.Children(func() {
		ctx := ui.Current()
		tabEls := make(map[string]ui.Element, 12)

		underlineLeft := ui.NewAnimated(0, vidbeeTabUnderlineAnim)
		underlineEnd := ui.NewAnimated(0, vidbeeTabUnderlineAnim)
		placed := false
		targetLeft := float32(-1)
		targetEnd := float32(-1)
		pendingSync := false
		pendingAnimate := false
		var cancelSyncTimer func()
		ui.OnCleanup(func() {
			if cancelSyncTimer != nil {
				cancelSyncTimer()
				cancelSyncTimer = nil
			}
		})

		// Sync active playback media identity changes to the Agent workspace (no-op while lazy).
		ui.Watch(func() string {
			return agent.MediaKeyForSnapshot(c.snap.Get())
		}, func(key, _ string) {
			if c.agentShell != nil {
				c.agentShell.onMediaKeyChanged(key)
			}
		})

		scrollState := ui.NewScrollState()
		var scrollEl ui.Element
		var tabsTrackEl ui.Element

		abs32 := func(v float32) float32 {
			if v < 0 {
				return -v
			}
			return v
		}

		syncUnderline := func(animate bool) bool {
			if !tabsTrackEl.Valid() {
				return false
			}
			active := ui.Untrack(c.currentActiveTabKeyTracked)
			el, ok := tabEls[active]
			if !ok || !el.Valid() {
				return false
			}
			trackRect := tabsTrackEl.Bounds()
			tabRect := el.Bounds()
			if trackRect.W <= 0 || tabRect.W <= 0 || tabRect.X < trackRect.X-1 {
				return false
			}
			nextLeft := max(float32(0), tabRect.X-trackRect.X)
			nextEnd := nextLeft + tabRect.W
			if placed && abs32(nextLeft-targetLeft) < 0.5 && abs32(nextEnd-targetEnd) < 0.5 {
				return true
			}
			targetLeft = nextLeft
			targetEnd = nextEnd
			shouldAnimate := animate && placed && !c.disableAnimations.Peek()
			placed = true
			if shouldAnimate {
				underlineLeft.Animate(nextLeft, vidbeeTabUnderlineAnim)
				underlineEnd.Animate(nextEnd, vidbeeTabUnderlineAnim)
			} else {
				underlineLeft.Jump(nextLeft)
				underlineEnd.Jump(nextEnd)
			}
			return true
		}

		scrollTabIntoView := func(key string) {
			if !scrollEl.Valid() || !tabsTrackEl.Valid() {
				return
			}
			el, ok := tabEls[key]
			if !ok || !el.Valid() {
				return
			}
			viewRect := scrollEl.Bounds()
			tabRect := el.Bounds()
			if viewRect.W <= 0 || tabRect.W <= 0 {
				return
			}
			rightReserve := float32(0)
			if c.agentShell != nil && c.agentShell.configured.Peek() {
				rightReserve = 136
				if pw := panelWidth.Peek(); pw > 0 && pw < 390 {
					rightReserve = 120
				}
			}
			visibleLeft := viewRect.X + 8
			visibleRight := viewRect.X + viewRect.W - rightReserve
			if visibleRight <= visibleLeft {
				visibleRight = viewRect.X + viewRect.W
			}
			curX := ui.Untrack(scrollState.X)
			maxX := ui.Untrack(scrollState.MaxX)
			var nextX float32
			needScroll := false
			if tabRect.X < visibleLeft {
				nextX = max(float32(0), curX-(visibleLeft-tabRect.X))
				needScroll = true
			} else if tabRect.X+tabRect.W > visibleRight {
				nextX = min(maxX, curX+(tabRect.X+tabRect.W-visibleRight))
				needScroll = true
			}
			if needScroll {
				if c.disableAnimations.Peek() {
					scrollState.ScrollTo(nextX, 0)
				} else {
					scrollState.ScrollTo(nextX, 0, vidbeeTabUnderlineAnim)
				}
			}
		}

		var scheduleDeferredSyncAttempt func(animate bool, delay time.Duration, retriesLeft int)
		scheduleDeferredSyncAttempt = func(animate bool, delay time.Duration, retriesLeft int) {
			pendingSync = true
			if animate {
				pendingAnimate = true
			}
			if cancelSyncTimer != nil {
				cancelSyncTimer()
			}
			cancelSyncTimer = ctx.After(delay, func() {
				cancelSyncTimer = nil
				if !pendingSync {
					return
				}
				anim := pendingAnimate
				pendingSync = false
				pendingAnimate = false
				if syncUnderline(anim) {
					scrollTabIntoView(ui.Untrack(c.currentActiveTabKeyTracked))
					return
				}
				if retriesLeft > 0 {
					scheduleDeferredSyncAttempt(anim, 16*time.Millisecond, retriesLeft-1)
				}
			})
		}
		scheduleDeferredSync := func(animate bool) {
			scheduleDeferredSyncAttempt(animate, time.Millisecond, 4)
		}

		// Relative wrapper housing the horizontal scroll viewport and absolute right utility bar.
		ui.Box().
			Style(
				s.Position(s.Relative),
				s.Grow(1),
				s.MinWidth(0),
				s.Height(s.Fill),
				s.Overflow(s.Clip),
			).
			Children(func() {
				// Outer horizontal scroll viewport (separate from inner content track so underline is scroll-invariant).
				scrollEl = ui.Row().
					Label("Sidebar Tab Scroll").
					TrackScroll(scrollState).
					Scrollbars(false).
					Style(
						s.Width(s.Fill),
						s.Height(s.Fill),
						s.Overflow(s.ScrollX),
						s.Align(s.Stretch),
					)

				scrollEl.Children(func() {
					// Inner non-shrinking content track owning all tab items AND the sliding underline.
					tabsTrackEl = ui.Row().
						Label("Sidebar Tab Track").
						Style(
							s.Position(s.Relative),
							s.Height(s.Fill),
							s.NoShrink(true),
							s.Align(s.Stretch),
							s.Dynamic(func() s.Attr {
								if c.agentShell != nil && c.agentShell.isConfiguredTracked() {
									if pw := panelWidth.Get(); pw > 0 && pw < 390 {
										return s.Padding(0, 120, 0, 8)
									}
									return s.Padding(0, 136, 0, 8)
								}
								return s.Padding(0, 8)
							}),
						)

					// Snap underline on initial layout and on track/sidebar resize (always Jump, never Animate).
					trackSize := tabsTrackEl.Size()
					ui.Watch(trackSize.Get, func(_, _ ui.Size) {
						if pendingSync {
							anim := pendingAnimate
							pendingSync = false
							pendingAnimate = false
							if cancelSyncTimer != nil {
								cancelSyncTimer()
								cancelSyncTimer = nil
							}
							if syncUnderline(anim) {
								scrollTabIntoView(ui.Untrack(c.currentActiveTabKeyTracked))
							}
							return
						}
						syncUnderline(false)
					})
					scrollSize := scrollEl.Size()
					ui.Watch(scrollSize.Get, func(_, _ ui.Size) {
						syncUnderline(false)
					})

					// Glide underline smoothly over 200ms cubic-bezier(0.77, 0, 0.175, 1) when switching tabs.
					activeTab := ui.NewMemo(c.currentActiveTabKeyTracked)
					ui.Watch(activeTab.Get, func(cur, prev string) {
						if cur == prev {
							return
						}
						if !placed && tabsTrackEl.Valid() {
							if prevEl, ok := tabEls[prev]; ok && prevEl.Valid() {
								tr, pb := tabsTrackEl.Bounds(), prevEl.Bounds()
								if tr.W > 0 && pb.W > 0 && pb.X >= tr.X-1 {
									pLeft := max(float32(0), pb.X-tr.X)
									pEnd := pLeft + pb.W
									targetLeft = pLeft
									targetEnd = pEnd
									underlineLeft.Jump(pLeft)
									underlineEnd.Jump(pEnd)
									placed = true
								}
							}
						}
						if syncUnderline(true) {
							pendingSync = false
							pendingAnimate = false
							scrollTabIntoView(cur)
							return
						}
						scheduleDeferredSync(true)
					})

					hasPluginsTab := ui.NewMemo(func() bool {
						_ = c.webViewRev.Get()
						return len(c.sidebarPluginsSorted()) > 0 || c.trailingGroup.Get() == GroupPlugins
					})
					hasReviewMarkersTab := ui.NewMemo(c.hasReviewMarkersTabTracked)

					tabsTrackEl.Children(func() {
						ui.Dynamic(func() {
							showPlugins := hasPluginsTab.Get()
							showReviewMarkers := hasReviewMarkersTab.Get()
							pluginTabs := c.resolveTopLevelPluginTabsTracked()
							agentOn := c.agentShell != nil && c.agentShell.isConfiguredTracked()
							clear(tabEls)

							tabs := make([]headerTabItem, 0, 12)
							// Leftmost icon-only core group: Transcript, Overview (when Agent enabled), Playlist.
							tabs = append(tabs, headerTabItem{
								key:      string(beeui.SidebarTranscript),
								tab:      beeui.SidebarTranscript,
								labelKey: "sidebar.transcript",
								icon:     "transcript",
								iconOnly: true,
							})
							if agentOn {
								tabs = append(tabs, headerTabItem{
									key:          agentOverviewTabKey,
									label:        agentT("sidebar.agent.overview", "Overview"),
									icon:         "sparkles",
									iconOnly:     true,
									agentTabKind: "overview",
								})
							}
							tabs = append(tabs, headerTabItem{
								key:      string(beeui.SidebarPlaylist),
								tab:      beeui.SidebarPlaylist,
								labelKey: "sidebar.playlist",
								icon:     "playlist",
								iconOnly: true,
							})

							if agentOn {
								skillTabs := c.agentShell.pinnedSkillTabsTracked()
								for idx, sk := range skillTabs {
									tabKey := agentSkillTabKey(sk.Name)
									tabs = append(tabs, headerTabItem{
										key:           tabKey,
										label:         sk.Label,
										dividerBefore: idx == 0,
										agentTabKind:  "skill",
										agentSkill:    sk.Name,
									})
								}

								chatTabs := c.agentShell.openChatTabsTracked()
								for idx, ct := range chatTabs {
									tabKey := agentChatTabKey(ct.ID)
									tabs = append(tabs, headerTabItem{
										key:           tabKey,
										label:         ct.Title,
										dividerBefore: idx == 0 && len(skillTabs) == 0,
										closable:      true,
										agentTabKind:  "chat",
										agentThreadID: ct.ID,
									})
								}
							}

							for idx, mut := range pluginTabs {
								tabKey := mut.PluginID + ":" + mut.ID
								title := mut.Surface.Title
								if title == "" {
									title = mut.ID
								}
								statusDot := false
								statusColor := ""
								closable := false
								if mut.Surface.Meta != nil {
									if b, ok := mut.Surface.Meta["statusDot"].(bool); ok {
										statusDot = b
									} else if col, ok := mut.Surface.Meta["statusDot"].(string); ok && col != "" {
										statusDot = true
										statusColor = col
									}
									if cl, ok := mut.Surface.Meta["closable"].(bool); ok {
										closable = cl
									}
								}
								tabs = append(tabs, headerTabItem{
									key:           "plugin:" + tabKey,
									label:         title,
									icon:          mut.Surface.Icon,
									dividerBefore: idx == 0,
									badge:         mut.Surface.Badge,
									statusDot:     statusDot,
									statusColor:   statusColor,
									closable:      closable,
									pluginTabKey:  tabKey,
								})
							}
							if showReviewMarkers {
								tabs = append(tabs, headerTabItem{
									key:           reviewMarkersTabKey,
									label:         reviewMarkersTabLabel(),
									icon:          "bookmark",
									dividerBefore: len(pluginTabs) == 0,
								})
							}
							if showPlugins {
								tabs = append(tabs, headerTabItem{
									key:           string(beeui.SidebarPlugins),
									tab:           beeui.SidebarPlugins,
									labelKey:      "sidebar.plugins",
									icon:          "plugins",
									dividerBefore: true,
								})
							}
							for _, item := range tabs {
								el := c.renderUnderlineTabItem(item)
								tabEls[item.key] = el
							}
							// Re-sync underline cleanly after dynamic rebuild without registering per-tab watchers.
							if placed && !pendingSync {
								scheduleDeferredSync(false)
							}
						})

						// Single continuous 2px bottom underline bar inside tabsTrackEl (scroll-invariant VidBee TabUnderline).
						underlineEl := ui.Box().
							Label("Sidebar Tab Underline").
							PassThrough(true).
							Style(
								s.Position(s.Absolute),
								s.Left(0),
								s.Right(0),
								s.Bottom(0),
								s.Height(2),
							)
						underlineEl.Draw(func(p *ui.Painter, r ui.Rect) {
							left := ui.Untrack(underlineLeft.Get)
							end := ui.Untrack(underlineEnd.Get)
							if !placed && end-left <= 0.5 {
								active := ui.Untrack(c.currentActiveTabKeyTracked)
								if el, ok := tabEls[active]; ok && el.Valid() && tabsTrackEl.Valid() {
									tr, tb := tabsTrackEl.Bounds(), el.Bounds()
									if tr.W > 0 && tb.W > 0 && tb.X >= tr.X-1 {
										left = max(float32(0), tb.X-tr.X)
										end = left + tb.W
									}
								}
							}
							if left < 0 {
								left = 0
							}
							if w := end - left; w > 0.5 {
								p.Fill(ui.Rect{X: r.X + left, Y: r.Y, W: w, H: r.H}, tk.accent, 0)
							}
						})
						ui.Effect(func() {
							_ = underlineLeft.Get()
							_ = underlineEnd.Get()
							underlineEl.Repaint()
						})
					})
				})

				// VidBee right utility bar (+ New Chat, History sheet, ▾ Skill switcher) anchored flush right with soft left fade.
				ui.Show(func() bool {
					return c.agentShell != nil && c.agentShell.isConfiguredTracked()
				}, func() {
					c.renderAgentTabUtilityBar(panelWidth)
				})
			})

		// Clean overlay close button shown on narrow mobile widths (< 480 DIP) where the
		// drawer covers the viewport and the left protruding collapse handle is hidden.
		ui.Show(func() bool {
			return isOverlay != nil && isOverlay.Get()
		}, func() {
			ui.ButtonBase().
				Label(i18n.T("sidebar.close")).
				Tooltip(i18n.T("sidebar.close")).
				Style(
					s.Width(36),
					s.Height(s.Fill),
					s.NoShrink(true),
					s.Align(s.Center),
					s.Justify(s.Center),
					s.BorderWidth(0, 0, 0, 1),
					s.BorderColor(tk.hairline),
					s.Background(tk.panelBg),
					s.TextColor(tk.textSecondary),
					s.Cursor(s.CursorPointer),
					ui.Animate(controlPressTransition),
					s.Hover(s.Background(s.RGBA(255, 255, 255, 0.08)), s.TextColor(tk.textPrimary)),
				).
				OnClick(func() {
					c.HideAll()
				}).
				Children(func() {
					ui.Icon(sbIcon("x")).Style(s.Width(15), s.Height(15), s.NoShrink(true))
				})
		})
	})
}

// renderAgentTabUtilityBar renders VidBee's right utility bar (+ / History / ▾)
// anchored flush right on the tab bar with a 24px soft left gradient fade over scrollable tabs.
func (c *Controller) renderAgentTabUtilityBar(panelWidth ui.Reader[float32]) {
	tk := cinemaSidebarTokens
	ctx := ui.Current()
	a := c.agentShell

	var (
		closeTimerCancel func()
		triggerHovered   bool
		panelHovered     bool
		openedByHover    bool
	)
	cancelCloseTimer := func() {
		if closeTimerCancel != nil {
			closeTimerCancel()
			closeTimerCancel = nil
		}
	}
	scheduleCloseTimer := func() {
		cancelCloseTimer()
		closeTimerCancel = ctx.After(160*time.Millisecond, func() {
			closeTimerCancel = nil
			if !triggerHovered && !panelHovered && a.skillMenuOpen.Peek() {
				a.skillMenuOpen.Set(false)
			}
		})
	}
	ui.OnCleanup(func() {
		cancelCloseTimer()
	})

	type workspaceDropdownRow struct {
		key            string
		label          string
		icon           string
		hasAgentStatus bool
		dividerBefore  bool
		onSelect       func()
	}

	ui.Row().
		Label("Agent Tab Utility Bar").
		Style(
			s.Position(s.Absolute),
			s.Top(0),
			s.Bottom(0),
			s.Right(0),
			s.Height(s.Fill),
			s.Align(s.Stretch),
		).
		Children(func() {
			// 24px soft left fade gradient (pl-6 bg-gradient-to-l from-40% from-background to-transparent).
			ui.Box().
				PassThrough(true).
				Style(
					s.Width(24),
					s.Height(s.Fill),
					s.NoShrink(true),
				).
				Draw(func(p *ui.Painter, r ui.Rect) {
					const steps = 10
					sw := r.W / float32(steps)
					for i := 0; i < steps; i++ {
						alpha := float32(i+1) / float32(steps)
						p.Fill(ui.Rect{
							X: r.X + float32(i)*sw,
							Y: r.Y,
							W: sw + 0.5,
							H: r.H,
						}, tk.panelBg.Alpha(alpha), 0)
					}
				})

			ui.Row().
				Style(
					s.Height(s.Fill),
					s.NoShrink(true),
					s.Align(s.Stretch),
					s.Background(tk.panelBg),
				).
				Children(func() {
					utilBtn := func(label, iconName string, activeFn func() bool, onClick func()) ui.Element {
						return ui.ButtonBase().
							Label(label).
							Tooltip(label).
							Style(
								s.Height(s.Fill),
								s.NoShrink(true),
								s.Align(s.Center),
								s.Justify(s.Center),
								s.Cursor(s.CursorPointer),
								ui.Animate(controlPressTransition),
								s.Dynamic(func() s.Attr {
									btnW := float32(36)
									if pw := panelWidth.Get(); pw > 0 && pw < 390 {
										btnW = 32
									}
									if activeFn != nil && activeFn() {
										return s.Of(
											s.Width(btnW),
											s.Background(s.RGBA(255, 255, 255, 0.08)),
											s.TextColor(tk.textPrimary),
										)
									}
									return s.Of(
										s.Width(btnW),
										s.Background(s.Transparent),
										s.TextColor(tk.textSecondary),
										s.Hover(s.Background(s.RGBA(255, 255, 255, 0.08)), s.TextColor(tk.textPrimary)),
									)
								}),
							).
							OnClick(onClick).
							Children(func() {
								ui.Icon(sbIcon(iconName)).Style(s.Width(16), s.Height(16), s.NoShrink(true))
							})
					}

					// + New Free Chat
					utilBtn(agentT("sidebar.agent.newChat", "New chat"), "plus", nil, func() {
						c.NewAgentFreeChat()
					})

					// History Sheet toggle
					utilBtn(agentT("sidebar.agent.history", "History"), "history", func() bool {
						return a.historyOpen.Get()
					}, func() {
						a.toggleHistorySheet()
					})

					// ▾ Workspace Tabs / Skills Dropdown (shared 160ms hover-leave timer + click toggle)
					switcherBtn := utilBtn(agentT("sidebar.agent.skillSwitcher", "Skills & tabs"), "chevron-down", func() bool {
						return a.skillMenuOpen.Get()
					}, func() {
						cancelCloseTimer()
						if openedByHover && a.skillMenuOpen.Peek() {
							openedByHover = false
							return
						}
						openedByHover = false
						a.toggleSkillMenu()
					})
					switcherBtn.OnHover(func(inside bool) {
						triggerHovered = inside
						if inside {
							cancelCloseTimer()
							if !a.skillMenuOpen.Peek() {
								openedByHover = true
								a.openSkillMenu()
							}
							return
						}
						openedByHover = false
						if a.skillMenuOpen.Peek() {
							scheduleCloseTimer()
						}
					})

					ui.PopoverBase(switcherBtn, a.skillMenuOpen, func(panel ui.Element) {
						ui.OnCleanup(func() {
							panelHovered = false
							openedByHover = false
							cancelCloseTimer()
						})

						panel.
							Label("Agent Skill Switcher Menu").
							Style(
								s.MaxHeight(320),
								s.Padding(6),
								s.Radius(10),
								s.Background(s.Hex("#18181B")),
								s.BorderWidth(1),
								s.BorderColor(s.RGBA(255, 255, 255, 0.14)),
								s.Shadow(s.BoxShadow{Y: 8, Blur: 24, Color: s.RGBA(0, 0, 0, 0.55)}),
								s.Overflow(s.Clip),
								s.Dynamic(func() s.Attr {
									w := min(float32(256), max(float32(180), panelWidth.Get()-16))
									return s.Width(w)
								}),
							).
							OnHover(func(inside bool) {
								panelHovered = inside
								if inside {
									openedByHover = false
									cancelCloseTimer()
									return
								}
								if a.skillMenuOpen.Peek() {
									scheduleCloseTimer()
								}
							}).
							OnKey(func(ev ui.KeyEvent) bool {
								switch ev.Key {
								case ui.KeyEscape:
									cancelCloseTimer()
									a.skillMenuOpen.Set(false)
									return true
								case ui.KeySpace, ui.KeyLeft, ui.KeyRight, ui.KeyUp, ui.KeyDown:
									return true
								}
								return false
							}).
							Children(func() {
								ui.ScrollView().
									Style(s.Width(s.Fill), s.MaxHeight(306)).
									Children(func() {
										ui.Column().
											Style(s.Width(s.Fill), s.Gap(2)).
											Children(func() {
												ui.Dynamic(func() {
													_ = c.webViewRev.Get()
													activeKey := c.currentActiveTabKeyTracked()
													enabledSkills := a.enabledSkillTabsTracked()
													openChats := a.openChatTabsTracked()
													pluginTabs := c.resolveTopLevelPluginTabsTracked()
													showPlugins := len(c.sidebarPluginsSorted()) > 0 || c.trailingGroup.Get() == GroupPlugins

													rows := make([]workspaceDropdownRow, 0, 8+len(enabledSkills)+len(openChats))
													rows = append(rows,
														workspaceDropdownRow{
															key:      string(beeui.SidebarTranscript),
															label:    i18n.T("sidebar.transcript"),
															icon:     "transcript",
															onSelect: func() { c.Show(beeui.SidebarTranscript) },
														},
														workspaceDropdownRow{
															key:            agentOverviewTabKey,
															label:          agentT("sidebar.agent.overview", "Overview"),
															icon:           "sparkles",
															hasAgentStatus: true,
															onSelect:       func() { c.OpenAgentOverview() },
														},
														workspaceDropdownRow{
															key:      string(beeui.SidebarPlaylist),
															label:    i18n.T("sidebar.playlist"),
															icon:     "playlist",
															onSelect: func() { c.Show(beeui.SidebarPlaylist) },
														},
													)

													for idx, sk := range enabledSkills {
														skName := sk.Name
														rows = append(rows, workspaceDropdownRow{
															key:            agentSkillTabKey(skName),
															label:          sk.Label,
															hasAgentStatus: true,
															dividerBefore:  idx == 0,
															onSelect:       func() { c.OpenAgentSkill(skName) },
														})
													}
													for idx, ct := range openChats {
														tid := ct.ID
														rows = append(rows, workspaceDropdownRow{
															key:            agentChatTabKey(tid),
															label:          ct.Title,
															hasAgentStatus: true,
															dividerBefore:  idx == 0 && len(enabledSkills) == 0,
															onSelect:       func() { c.OpenAgentFreeChat(tid) },
														})
													}

													for idx, mut := range pluginTabs {
														tabKey := mut.PluginID + ":" + mut.ID
														title := mut.Surface.Title
														if title == "" {
															title = mut.ID
														}
														k := tabKey
														rows = append(rows, workspaceDropdownRow{
															key:           "plugin:" + k,
															label:         title,
															icon:          mut.Surface.Icon,
															dividerBefore: idx == 0,
															onSelect:      func() { c.ShowPluginTab(k) },
														})
													}

													showReviewMarkers := c.hasReviewMarkersTabTracked()
													if showReviewMarkers {
														rows = append(rows, workspaceDropdownRow{
															key:           reviewMarkersTabKey,
															label:         reviewMarkersTabLabel(),
															icon:          "bookmark",
															dividerBefore: len(pluginTabs) == 0,
															onSelect:      func() { c.ShowReviewMarkersTab() },
														})
													}

													if showPlugins {
														rows = append(rows, workspaceDropdownRow{
															key:           string(beeui.SidebarPlugins),
															label:         i18n.T("sidebar.plugins"),
															icon:          "plugins",
															dividerBefore: len(pluginTabs) == 0 && !showReviewMarkers,
															onSelect:      func() { c.Show(beeui.SidebarPlugins) },
														})
													}

													for _, item := range rows {
														row := item
														if row.dividerBefore {
															ui.Box().Style(
																s.Width(s.Fill),
																s.Height(1),
																s.Margin(4, 6),
																s.Background(tk.hairline),
															)
														}
														isActive := activeKey == row.key
														ui.ButtonBase().
															Label(row.label).
															Style(
																s.Width(s.Fill),
																s.Height(32),
																s.Padding(0, 8),
																s.Gap(8),
																s.Align(s.Center),
																s.Justify(s.Start),
																s.Radius(6),
																s.Background(s.Transparent),
																s.TextColor(tk.textPrimary),
																s.Cursor(s.CursorPointer),
																s.Hover(s.Background(s.RGBA(255, 255, 255, 0.08))),
															).
															OnClick(func() {
																cancelCloseTimer()
																openedByHover = false
																a.skillMenuOpen.Set(false)
																row.onSelect()
															}).
															Children(func() {
																// 16px aligned icon slot (icon for Transcript/Overview/Playlist/Plugins; blank aligned slot for skills/chats).
																ui.Box().Style(
																	s.Width(16),
																	s.Height(16),
																	s.Align(s.Center),
																	s.Justify(s.Center),
																	s.NoShrink(true),
																).Children(func() {
																	if row.icon != "" {
																		ui.Icon(resolveSidebarPluginIcon(row.icon)).Style(
																			s.Width(14),
																			s.Height(14),
																			s.TextColor(tk.textSecondary),
																			s.NoShrink(true),
																		)
																	}
																})
																ui.Text(row.label).Style(
																	s.Grow(1),
																	s.MinWidth(0),
																	s.FontSize(13.5),
																	s.TextAlign(s.Start),
																	s.SingleLine(true),
																	s.MaxLines(1),
																	s.Ellipsis("…"),
																)
																if row.hasAgentStatus {
																	tabKey := row.key
																	ui.Show(func() bool {
																		show, _, _ := a.tabStatusDotTracked(tabKey)
																		return show
																	}, func() {
																		ui.Box().
																			Style(
																				s.Width(6),
																				s.Height(6),
																				s.Radius(3),
																				s.NoShrink(true),
																				s.Dynamic(func() s.Attr {
																					_, colHex, _ := a.tabStatusDotTracked(tabKey)
																					dotCol := tk.accent
																					if colHex != "" {
																						if parsed, err := s.ParseHex(colHex); err == nil {
																							dotCol = parsed
																						}
																					}
																					return s.Background(dotCol)
																				}),
																			)
																	})
																}
																if isActive {
																	ui.Icon(sbIcon("check")).Style(
																		s.Width(14),
																		s.Height(14),
																		s.TextColor(tk.textPrimary),
																		s.NoShrink(true),
																	)
																}
															})
													}
												})
											})
									})
							})
					}, ui.Placement{
						Side:           ui.SideBottom,
						Align:          s.End,
						Offset:         4,
						EdgeMargin:     8,
						SwallowOutside: true,
					})
				})
		})
}

func (c *Controller) renderUnderlineTabItem(item headerTabItem) ui.Element {
	tk := cinemaSidebarTokens
	t := item
	label := t.label
	if label == "" && t.labelKey != "" {
		label = i18n.T(t.labelKey)
	}
	if t.dividerBefore {
		ui.Box().
			Style(
				s.Align(s.Center),
				s.Justify(s.Center),
				s.Margin(0, 6),
				s.NoShrink(true),
			).
			Children(func() {
				ui.Box().Style(
					s.Width(1),
					s.Height(14),
					s.Background(tk.border),
				)
			})
	}

	hasClose := !t.iconOnly && t.closable && (t.pluginTabKey != "" || t.agentThreadID != "")
	btnSizeAttr := s.Of(s.Padding(0, 8), s.Gap(6))
	if t.iconOnly {
		btnSizeAttr = s.Width(sidebarIconTabWidth)
	} else if hasClose {
		btnSizeAttr = s.Of(s.Padding(0, 24, 0, 8), s.Gap(6))
	}

	return ui.Box().
		Style(
			s.Position(s.Relative),
			s.Height(s.Fill),
			s.NoShrink(true),
			s.Align(s.Stretch),
		).
		Children(func() {
			ui.ButtonBase().
				Label(label).
				Tooltip(label).
				Style(
					s.Height(s.Fill),
					btnSizeAttr,
					s.Align(s.Center),
					s.Justify(s.Center),
					s.Background(s.Transparent),
					s.Cursor(s.CursorPointer),
					ui.Animate(tabLabelTransition),
					s.Dynamic(func() s.Attr {
						if c.currentActiveTabKeyTracked() == t.key {
							return s.TextColor(tk.textPrimary)
						}
						return s.Of(
							s.TextColor(tk.textSecondary),
							s.Hover(s.TextColor(tk.textPrimary)),
						)
					}),
				).
				OnClick(func() {
					switch t.agentTabKind {
					case "overview":
						c.OpenAgentOverview()
						return
					case "skill":
						c.OpenAgentSkill(t.agentSkill)
						return
					case "chat":
						c.OpenAgentFreeChat(t.agentThreadID)
						return
					}
					if t.key == reviewMarkersTabKey {
						c.ShowReviewMarkersTab()
						return
					}
					if t.pluginTabKey != "" {
						c.ShowPluginTab(t.pluginTabKey)
						return
					}
					c.Show(t.tab)
				}).
				Children(func() {
					if t.iconOnly {
						ui.Box().
							Style(
								s.Position(s.Relative),
								s.Width(22),
								s.Height(22),
								s.Align(s.Center),
								s.Justify(s.Center),
								s.NoShrink(true),
							).
							Children(func() {
								if t.icon != "" {
									ui.Icon(resolveSidebarPluginIcon(t.icon)).Style(s.Width(16), s.Height(16), s.NoShrink(true))
								}
								if t.agentTabKind != "" && c.agentShell != nil {
									tabKey := t.key
									ui.Show(func() bool {
										show, _, _ := c.agentShell.tabStatusDotTracked(tabKey)
										return show
									}, func() {
										ui.Box().
											Label("Tab status " + tabKey).
											Style(
												s.Position(s.Absolute),
												s.Top(0),
												s.Right(0),
												s.Width(7),
												s.Height(7),
												s.Radius(3.5),
												s.BorderWidth(1),
												s.BorderColor(tk.panelBg),
												s.NoShrink(true),
												s.Dynamic(func() s.Attr {
													_, colHex, _ := c.agentShell.tabStatusDotTracked(tabKey)
													dotCol := tk.accent
													if colHex != "" {
														if parsed, err := s.ParseHex(colHex); err == nil {
															dotCol = parsed
														}
													}
													return s.Background(dotCol)
												}),
											)
									})
								} else if t.statusDot {
									dotCol := tk.accent
									if t.statusColor != "" {
										if parsed, err := s.ParseHex(t.statusColor); err == nil {
											dotCol = parsed
										}
									}
									ui.Box().
										Label("Tab status " + t.key).
										Style(
											s.Position(s.Absolute),
											s.Top(0),
											s.Right(0),
											s.Width(7),
											s.Height(7),
											s.Radius(3.5),
											s.BorderWidth(1),
											s.BorderColor(tk.panelBg),
											s.NoShrink(true),
											s.Background(dotCol),
										)
								}
							})
						return
					}
					if t.icon != "" {
						ui.Icon(resolveSidebarPluginIcon(t.icon)).Style(s.Width(16), s.Height(16), s.NoShrink(true))
					}
					ui.Text(label).Style(
						s.MaxWidth(160),
						s.FontSize(14),
						s.FontWeight(s.Medium),
						s.SingleLine(true),
						s.MaxLines(1),
						s.Ellipsis("…"),
					)
					if t.agentTabKind != "" && c.agentShell != nil {
						tabKey := t.key
						ui.Show(func() bool {
							show, _, _ := c.agentShell.tabStatusDotTracked(tabKey)
							return show
						}, func() {
							ui.Box().
								Label("Tab status " + tabKey).
								Style(
									s.Width(6),
									s.Height(6),
									s.Radius(3),
									s.NoShrink(true),
									s.Dynamic(func() s.Attr {
										_, colHex, _ := c.agentShell.tabStatusDotTracked(tabKey)
										dotCol := tk.accent
										if colHex != "" {
											if parsed, err := s.ParseHex(colHex); err == nil {
												dotCol = parsed
											}
										}
										return s.Background(dotCol)
									}),
								)
						})
					} else if t.statusDot {
						dotCol := tk.accent
						if t.statusColor != "" {
							if parsed, err := s.ParseHex(t.statusColor); err == nil {
								dotCol = parsed
							}
						}
						dotLabel := "Tab status " + t.key
						ui.Box().
							Label(dotLabel).
							Style(
								s.Width(6),
								s.Height(6),
								s.Radius(3),
								s.NoShrink(true),
								s.Background(dotCol),
							)
					}
					if t.badge != "" {
						ui.Box().Style(
							s.Padding(1, 5),
							s.Radius(999),
							s.NoShrink(true),
							s.Background(tk.accent.Alpha(0.20)),
						).Children(func() {
							ui.Text(t.badge).Style(
								s.FontSize(10),
								s.FontWeight(s.Semibold),
								s.TextColor(tk.textPrimary),
								s.NoWrap(true),
							)
						})
					}
				})
			if hasClose {
				tabKey := t.pluginTabKey
				threadID := t.agentThreadID
				ui.Box().
					PassThrough(true).
					Style(
						s.Position(s.Absolute),
						s.Top(0),
						s.Bottom(0),
						s.Right(2),
						s.Align(s.Center),
						s.Justify(s.Center),
					).
					Children(func() {
						ui.ButtonBase().
							Label("Close " + label).
							Tooltip("Close " + label).
							Style(
								s.Width(20),
								s.Height(20),
								s.Radius(4),
								s.NoShrink(true),
								s.Align(s.Center),
								s.Justify(s.Center),
								s.Background(s.Transparent),
								s.TextColor(tk.textSecondary),
								s.Cursor(s.CursorPointer),
								s.Hover(s.Background(s.RGBA(255, 255, 255, 0.10)), s.TextColor(tk.textPrimary)),
							).
							OnClick(func() {
								if threadID != "" {
									c.agentShell.closeChatTab(threadID)
									return
								}
								c.closePluginTab(tabKey)
							}).
							Children(func() {
								ui.Icon(sbIcon("x")).Style(s.Width(12), s.Height(12))
							})
					})
			}
		})
}

// outlineActionButton renders a crisp flat outline button matching VidBee's Button variant="outline".
func (c *Controller) outlineActionButton(label string, onClick func()) ui.Element {
	tk := cinemaSidebarTokens
	return ui.ButtonBase().
		Label(label).
		Style(
			s.Height(30),
			s.Padding(0, 12),
			s.Radius(6),
			s.Background(s.Transparent),
			s.BorderWidth(1),
			s.BorderColor(tk.border),
			s.TextColor(tk.textPrimary),
			s.Align(s.Center),
			s.Justify(s.Center),
			s.Cursor(s.CursorPointer),
			ui.Animate(controlPressTransition),
			s.Hover(s.Background(tk.hoverBg), s.BorderColor(tk.inputHoverBorder)),
			s.Pressed(s.Scale(0.97), s.Background(tk.mutedBg)),
		).
		OnClick(onClick).
		Children(func() {
			ui.Text(label).Style(s.FontSize(12.5), s.FontWeight(s.Medium), s.SingleLine(true))
		})
}
