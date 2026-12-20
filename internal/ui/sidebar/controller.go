package sidebar

import (
	"math"
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/plugins/glass"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/player"
	"github.com/nexmoe/BeePlayer/internal/plugin"
	beeui "github.com/nexmoe/BeePlayer/internal/ui"
)

const (
	// SidebarDefaultWidth is the default width of the docked right sidebar in DIPs.
	SidebarDefaultWidth float32 = 360
	// SidebarMinWidth is the minimum allowed width of the docked right sidebar in DIPs.
	SidebarMinWidth float32 = 240
	// SidebarMaxWidth is the maximum allowed width of the docked right sidebar in DIPs.
	SidebarMaxWidth float32 = 560
	// SidebarMaxWindowRatio caps the docked sidebar to at most 55% of the window width when known.
	SidebarMaxWindowRatio float32 = 0.55

	resizeHandleHitWidth    float32 = 8
	sidebarHeaderTopPadding float32 = 10

	// Allow the native animation and the window manager to deliver the final viewport.
	sidebarFrameTimeout = 450 * time.Millisecond
)

var (
	sidebarOpenWidthAnim = ui.Animation{
		Duration: 220 * time.Millisecond,
		Ease:     ui.EaseOut,
	}
	sidebarCloseWidthAnim = ui.Animation{
		Duration: 180 * time.Millisecond,
		Ease:     ui.EaseIn,
	}
	tabPillTransition = &ui.Transition{
		Animation: ui.Animation{
			Spring: ui.SpringOptions{
				Duration: 220 * time.Millisecond,
				Bounce:   0.08,
			},
			Oklab: true,
		},
		Colors: true,
		Pose:   true,
		Width:  true,
	}
	tabLabelTransition = &ui.Transition{
		Animation: ui.Animation{
			Duration: 150 * time.Millisecond,
			Ease:     ui.EaseOut,
		},
		Opacity: true,
		Pose:    true,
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
	GroupPlaylist
	GroupPlugins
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
	case beeui.SidebarPlaylist:
		return GroupPlaylist
	case beeui.SidebarPlugins:
		return GroupPlugins
	default:
		return GroupNone
	}
}

// sidebarVisualTokens holds BeePlayer's cohesive dark cinema docked-sidebar tokens.
type sidebarVisualTokens struct {
	panelBg          s.Color
	panelEdgeBorder  s.Color
	dividerHover     s.Color
	dividerActive    s.Color
	pillTint         s.Color
	pillBorder       s.Color
	pillActiveBg     s.Color
	pillHoverBg      s.Color
	cardBg           s.Color
	cardBorder       s.Color
	hairline         s.Color
	segBg            s.Color
	segDivider       s.Color
	segHoverBg       s.Color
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
	textPrimary      s.Color
	textSecondary    s.Color
	textMuted        s.Color
	langBadgeBg      s.Color
}

var cinemaSidebarTokens = sidebarVisualTokens{
	panelBg:          s.RGB(22, 22, 24),
	panelEdgeBorder:  s.RGBA(255, 255, 255, 0.08),
	dividerHover:     s.RGBA(255, 255, 255, 0.20),
	dividerActive:    s.RGBA(10, 132, 255, 0.48),
	pillTint:         s.RGBA(255, 255, 255, 0.08),
	pillBorder:       s.RGBA(255, 255, 255, 0.18),
	pillActiveBg:     s.RGBA(255, 255, 255, 0.22),
	pillHoverBg:      s.RGBA(255, 255, 255, 0.12),
	cardBg:           s.RGBA(255, 255, 255, 0.055),
	cardBorder:       s.RGBA(255, 255, 255, 0.10),
	hairline:         s.RGBA(255, 255, 255, 0.08),
	segBg:            s.RGBA(255, 255, 255, 0.09),
	segDivider:       s.RGBA(255, 255, 255, 0.15),
	segHoverBg:       s.RGBA(255, 255, 255, 0.14),
	inputBg:          s.RGBA(255, 255, 255, 0.08),
	inputHoverBg:     s.RGBA(255, 255, 255, 0.14),
	inputPressedBg:   s.RGBA(255, 255, 255, 0.19),
	inputFocusBg:     s.RGBA(255, 255, 255, 0.12),
	inputBorder:      s.RGBA(255, 255, 255, 0.14),
	inputHoverBorder: s.RGBA(255, 255, 255, 0.24),
	popupBg:          s.RGBA(30, 30, 36, 0.97),
	popupBorder:      s.RGBA(255, 255, 255, 0.16),
	accent:           s.RGB(10, 132, 255),
	accentText:       s.RGB(255, 255, 255),
	textPrimary:      s.RGBA(255, 255, 255, 0.95),
	textSecondary:    s.RGBA(255, 255, 255, 0.70),
	textMuted:        s.RGBA(255, 255, 255, 0.46),
	langBadgeBg:      s.RGBA(255, 255, 255, 0.12),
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

// Controller manages BeePlayer's unified right-side (trailing) cinema glass sidebar.
type Controller struct {
	core    *player.Core
	cfg     *config.Store
	plugins *plugin.Manager
	actions beeui.AppActions

	// Reactive unified right sidebar visibility & active tab state.
	trailingGroup     *ui.Signal[PanelGroup]
	lastGroup         *ui.Signal[PanelGroup]
	playlistTab       *ui.Signal[beeui.SidebarTab]
	activePlugin      *ui.Signal[string]
	disableAnimations *ui.Signal[bool]

	// Resizable widths persisted to preferences.
	leadingWidth  *ui.Signal[float32]
	trailingWidth *ui.Signal[float32]

	// Mirrored playback snapshot signal (updated via ctx.Post once mounted).
	snap      *ui.Signal[player.Snapshot]
	snapDirty atomic.Bool

	// Attached plugin webviews.
	wvMu       sync.RWMutex
	webViews   map[string]ui.NativeWebView
	webViewRev *ui.Signal[int]

	// Host window transition coordinator (optional; nil in standalone/headless tests).
	coordMu sync.RWMutex
	coord   TransitionCoordinator

	// Snapshot reader bound by the mounted trailing panel view.
	transMu     sync.RWMutex
	transSnapFn func() TransitionSnapshot

	// Optional callback for deprecated SidebarSubtitles callers to open the
	// Quick Settings popover's Primary Subtitle submenu instead.
	subReqMu             sync.RWMutex
	onSubtitlesRequested func()

	// Optional callback for retired SidebarChapters callers to open the
	// bottom cinema Chapters popover instead.
	chapReqMu           sync.RWMutex
	onChaptersRequested func()

	// Optional callback for retired SidebarAudio callers to open the
	// Quick Settings popover's Audio Track submenu instead.
	audioReqMu       sync.RWMutex
	onAudioRequested func()

	// Optional callback for retired SidebarVideo / SidebarLayout callers to open
	// the global Settings → Video page instead.
	videoReqMu       sync.RWMutex
	onVideoRequested func()

	// UI thread post callback when mounted in a view.
	postMu sync.RWMutex
	postFn func(func())

	cleanups []func()
	closeMu  sync.Mutex
	closed   bool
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
		core:              core,
		cfg:               cfg,
		plugins:           plugins,
		actions:           actions,
		trailingGroup:     ui.NewSignal(GroupNone),
		lastGroup:         ui.NewSignal(GroupPlaylist),
		playlistTab:       ui.NewSignal(beeui.SidebarPlaylist),
		activePlugin:      ui.NewSignal(""),
		disableAnimations: ui.NewSignal(initDisableAnim),
		leadingWidth:      ui.NewSignal(initLeadingW),
		trailingWidth:     ui.NewSignal(initTrailingW),
		snap:              ui.NewSignalFunc(initSnap, nil),
		webViews:          make(map[string]ui.NativeWebView),
		webViewRev:        ui.NewSignal(0),
	}

	if cfg != nil {
		c.subscribeConfig()
	}
	if core != nil && core.Info != nil {
		off := core.Info.OnChange(func() {
			next := core.Info.Snapshot()
			c.postMu.RLock()
			post := c.postFn
			c.postMu.RUnlock()
			if post != nil {
				post(func() { c.snap.Set(next) })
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

// Close releases preference and playback subscriptions.
func (c *Controller) Close() {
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

func (c *Controller) dispatch(fn func()) {
	c.postMu.RLock()
	post := c.postFn
	c.postMu.RUnlock()
	if post != nil {
		post(fn)
		return
	}
	if mygo.App.IsReady() {
		mygo.RunOnMain(fn)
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
	}
	c.lastGroup.Set(group)
	c.trailingGroup.Set(group)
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
		c.trailingGroup.Set(GroupNone)
		return
	}
	c.Show(tab)
}

// HideAll closes the unified right sidebar.
func (c *Controller) HideAll() {
	c.trailingGroup.Set(GroupNone)
}

// HideSide closes the unified right sidebar.
func (c *Controller) HideSide(Side) {
	c.trailingGroup.Set(GroupNone)
}

// IsShowing reports whether tab is currently displayed in the unified right sidebar.
func (c *Controller) IsShowing(tab beeui.SidebarTab) bool {
	group := TabGroup(tab)
	if group == GroupNone || c.trailingGroup.Peek() != group {
		return false
	}
	switch group {
	case GroupPlaylist:
		return c.playlistTab.Peek() == tab
	case GroupPlugins:
		return true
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

// RenderTrailing renders the unified right-side cinema glass sidebar into the current MyGo view.
func (c *Controller) RenderTrailing() {
	c.bindContextPost()
	c.renderTrailingPanel()
}

func (c *Controller) tokensTracked() sidebarVisualTokens {
	return cinemaSidebarTokens
}

func (c *Controller) currentActiveTabTracked() beeui.SidebarTab {
	grp := c.trailingGroup.Get()
	if grp == GroupNone {
		grp = c.lastGroup.Get()
	}
	switch grp {
	case GroupPlugins:
		return beeui.SidebarPlugins
	default:
		return beeui.SidebarPlaylist
	}
}

func (c *Controller) renderTrailingPanel() {
	tk := cinemaSidebarTokens
	ctx := ui.Current()
	winSize := ctx.Size()
	titleBar := ctx.TitleBar()

	initWidth := clampSidebarWidth(c.trailingWidth.Peek(), winSize.Peek().Width)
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
	// of the divider, even when a display frame skips an intermediate size.
	slotWidth := ui.NewMemo(func() float32 {
		if pin := pinnedVideo.Get(); pin > 0 {
			return min(max(0, winSize.Get().Width-pin), panelWidth.Get())
		}
		return animWidth.Get()
	})
	opacity := ui.NewMemo(func() float32 {
		return 0.88 + 0.12*min(1, slotWidth.Get()/max(1, panelWidth.Get()))
	})
	canResize := func() bool {
		return c.trailingGroup.Get() != GroupNone && pinnedVideo.Get() == 0
	}
	c.setTransitionSnapshotReader(func() TransitionSnapshot {
		open := c.trailingGroup.Peek() != GroupNone
		native := pinnedVideo.Peek() > 0
		width := slotWidth.Peek()
		alpha := opacity.Peek()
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
		if open && plan.TargetSidebarWidth <= 0 {
			plan.TargetSidebarWidth = clampSidebarWidth(c.trailingWidth.Peek(), winSize.Peek().Width)
		}
		if plan.TargetSidebarWidth > 0 {
			panelWidth.Set(plan.TargetSidebarWidth)
		}
		pinnedVideo.Set(plan.PinnedVideoWidth)
		if plan.PinnedVideoWidth > 0 {
			// Stop any previous split animation while the native viewport owns the width.
			animWidth.Jump(currentSlot)
			cancelDeadline = ctx.After(sidebarFrameTimeout, func() {
				// A tiling WM can refuse or clamp the frame. Continue from the
				// width actually exposed, after releasing the native pin.
				visible := slotWidth.Peek()
				animWidth.Jump(visible)
				if open {
					panelWidth.Set(clampSidebarWidth(c.trailingWidth.Peek(), winSize.Peek().Width))
					finish(true, false)
					setSlot(panelWidth.Peek(), sidebarOpenWidthAnim)
				} else {
					pinnedVideo.Set(0)
					setSlot(0, sidebarCloseWidthAnim)
				}
			})
			return
		}

		animWidth.Jump(currentSlot)
		if open {
			setSlot(panelWidth.Peek(), sidebarOpenWidthAnim)
		} else {
			setSlot(0, sidebarCloseWidthAnim)
		}
	})

	// Complete on the frame that reaches the endpoint, with no recurring
	// timer or independent easing function in the native path.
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

	// Dragging the divider and changing the width cap during live window
	// resize update the settled slot immediately.
	ui.Watch(func() float32 {
		return clampSidebarWidth(c.trailingWidth.Get(), winSize.Get().Width)
	}, func(width, previous float32) {
		if width == previous || !ui.Untrack(canResize) {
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
			return s.Of(s.Width(slotWidth.Get()), s.Height(s.Fill), s.NoShrink(true), s.Overflow(s.Clip))
		})).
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
									s.Opacity(opacity.Get()),
									s.Overflow(s.Clip),
								)
							})).
							Children(func() {
								ui.Column().
									Style(
										s.Width(s.Fill), s.Height(s.Fill), s.MinHeight(0), s.Align(s.Stretch),
										s.Dynamic(func() s.Attr { return s.Padding(max(0, titleBar.Get().Height-sidebarHeaderTopPadding), 0, 0, 1) }),
									).
									Children(func() {
										c.renderTopHeaderBar()
										ui.Dynamic(func() {
											grp := c.trailingGroup.Get()
											if grp == GroupNone {
												grp = c.lastGroup.Get()
											}
											switch grp {
											case GroupPlugins:
												c.renderPluginsPane()
											default:
												c.renderPlaylistBody()
											}
										})
									})
								c.renderResizeHandle(winSize, dragging, panelWidth.Peek, canResize)
							})
					})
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
		Label("Resize Trailing Sidebar").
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

type headerTabItem struct {
	tab           beeui.SidebarTab
	label         string
	icon          string
	dividerBefore bool
}

// renderTopHeaderBar renders the unified right sidebar top header:
// Circular 32x32 collapse button (>) on left + adaptive right header:
//   - When no plugin sidebar tabs exist, renders a calm minimal "Playlist" header row.
//   - When plugin sidebar tabs exist, renders a glass 2-tab switcher (Playlist | Plugins)
//     where only the active tab displays its icon + text inside an inner highlighted capsule.
func (c *Controller) renderTopHeaderBar() {
	tk := cinemaSidebarTokens
	ui.Row().
		Style(
			s.Width(s.Fill),
			s.NoShrink(true),
			s.Padding(sidebarHeaderTopPadding, 12, 8, 10),
			s.Align(s.Center),
			s.Gap(10),
		).
		Children(func() {
			// Left: Circular 32x32 glass collapse button (>)
			ui.ButtonBase().
				Label("Close Sidebar").
				Tooltip("Close Sidebar").
				Material(glass.Glass{
					Style:       glass.Regular,
					Tint:        tk.pillTint,
					Interactive: true,
				}).
				Style(
					s.Width(32),
					s.Height(32),
					s.Radius(16),
					s.NoShrink(true),
					s.BorderWidth(1),
					s.BorderColor(tk.pillBorder),
					s.Align(s.Center),
					s.Justify(s.Center),
					s.TextColor(tk.textPrimary),
					s.Cursor(s.CursorPointer),
					ui.Animate(controlPressTransition),
					s.Hover(s.Background(tk.pillHoverBg)),
					s.Pressed(s.Scale(0.93)),
				).
				OnClick(func() { c.HideAll() }).
				Children(func() {
					ui.Icon(sbIcon("chevron-right")).Style(s.Width(14), s.Height(14))
				})

			// Adaptive header: calm Playlist title when no plugin tabs exist; 2-tab glass switcher otherwise.
			ui.Dynamic(func() {
				_ = c.webViewRev.Get()
				if len(c.sidebarPluginsSorted()) == 0 && c.trailingGroup.Get() != GroupPlugins {
					ui.Row().
						Label("Sidebar Playlist Header").
						Style(s.Grow(1), s.Align(s.Center), s.Gap(7)).
						Children(func() {
							ui.Icon(sbIcon("playlist")).Style(s.Width(15), s.Height(15), s.TextColor(tk.textSecondary))
							ui.Text("Playlist").Style(
								s.FontSize(13.5),
								s.FontWeight(s.Semibold),
								s.SingleLine(true),
								s.TextColor(tk.textPrimary),
							)
						})
					return
				}
				ui.Row().
					Style(s.Grow(1), s.Align(s.Center), s.Justify(s.End)).
					Children(func() {
						tabs := []headerTabItem{
							{tab: beeui.SidebarPlaylist, label: "Playlist", icon: "playlist"},
							{tab: beeui.SidebarPlugins, label: "Plugins", icon: "plugins", dividerBefore: true},
						}
						c.renderUnifiedGlassTabPill(tabs)
					})
			})
		})
}

func (c *Controller) renderUnifiedGlassTabPill(items []headerTabItem) {
	tk := cinemaSidebarTokens
	ui.Row().
		Label("Sidebar Tab Switcher").
		Material(glass.Glass{
			Style:       glass.Regular,
			Tint:        tk.pillTint,
			Interactive: true,
		}).
		Style(
			s.Radius(18),
			s.Padding(3, 3),
			s.Gap(2),
			s.Align(s.Center),
			s.BorderWidth(1),
			s.BorderColor(tk.pillBorder),
		).
		Children(func() {
			for _, item := range items {
				t := item
				if t.dividerBefore {
					ui.Box().Style(
						s.Width(1),
						s.Height(14),
						s.Margin(0, 2),
						s.Background(tk.segDivider),
					)
				}
				ui.ButtonBase().
					Label(t.label).
					Tooltip(t.label).
					Style(
						s.Height(28),
						s.Radius(14),
						s.TextColor(tk.textPrimary),
						s.Align(s.Center),
						s.Justify(s.Center),
						s.Cursor(s.CursorPointer),
						ui.Animate(tabPillTransition),
						s.Pressed(s.Scale(0.95)),
						s.Dynamic(func() s.Attr {
							active := c.currentActiveTabTracked() == t.tab
							if active {
								return s.Of(
									s.Padding(0, 9),
									s.Background(tk.pillActiveBg),
									s.Gap(5),
								)
							}
							return s.Of(
								s.Padding(0, 7),
								s.Hover(s.Background(tk.pillHoverBg)),
							)
						}),
					).
					OnClick(func() { c.Show(t.tab) }).
					Children(func() {
						ui.Icon(sbIcon(t.icon)).Style(s.Width(15), s.Height(15))
						ui.Show(func() bool { return c.currentActiveTabTracked() == t.tab }, func() {
							ui.Text(t.label).Style(
								s.FontSize(12),
								s.FontWeight(s.Semibold),
								s.SingleLine(true),
								ui.Animate(tabLabelTransition),
								s.Enter(s.Opacity(0), s.Scale(0.92)),
							)
						})
					})
			}
		})
}

func (c *Controller) pillActionButton(label string, onClick func()) ui.Element {
	tk := cinemaSidebarTokens
	return ui.ButtonBase().
		Label(label).
		Style(
			s.Grow(1),
			s.Height(28),
			s.Padding(0, 10),
			s.Radius(7),
			s.Background(tk.segBg),
			s.BorderWidth(1),
			s.BorderColor(tk.cardBorder),
			s.TextColor(tk.textPrimary),
			s.Align(s.Center),
			s.Justify(s.Center),
			s.Cursor(s.CursorPointer),
			ui.Animate(controlPressTransition),
			s.Hover(s.Background(tk.segHoverBg), s.BorderColor(tk.pillBorder)),
			s.Pressed(s.Scale(0.96)),
		).
		OnClick(onClick).
		Children(func() {
			ui.Text(label).Style(s.FontSize(12), s.FontWeight(s.Medium), s.SingleLine(true))
		})
}
