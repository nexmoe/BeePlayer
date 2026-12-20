package sidebar

import (
	"fmt"
	"math"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/plugins/glass"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/model"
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

	resizeHandleHitWidth float32 = 8

	sidebarExpandSlideOffset float32 = 28
	sidebarCloseSlideOffset  float32 = 24
	sidebarNarrowSlideOffset float32 = 20
	sidebarExpandWaitTimeout         = 120 * time.Millisecond
)

var (
	sidebarOpenWidthAnim = ui.Animation{
		Duration: 220 * time.Millisecond,
		Ease:     ui.EaseOut,
	}
	sidebarCloseWidthAnim = ui.Animation{
		Duration: 170 * time.Millisecond,
		Ease:     ui.EaseIn,
	}
	sidebarOpenSlideAnim = ui.Animation{
		Duration: 220 * time.Millisecond,
		Ease:     ui.EaseOut,
	}
	sidebarCloseSlideAnim = ui.Animation{
		Duration: 160 * time.Millisecond,
		Ease:     ui.EaseIn,
	}
	sidebarOpenOpacityAnim = ui.Animation{
		Duration:  220 * time.Millisecond,
		Ease:      ui.EaseOut,
		NonMotion: true,
	}
	sidebarCloseOpacityAnim = ui.Animation{
		Duration:  160 * time.Millisecond,
		Ease:      ui.EaseIn,
		NonMotion: true,
	}
	sidebarCloseNarrowOpacityAnim = ui.Animation{
		Duration:  170 * time.Millisecond,
		Ease:      ui.EaseIn,
		NonMotion: true,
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
		Width:  true,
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
	GroupQuickSettings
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
	case beeui.SidebarVideo, beeui.SidebarAudio, beeui.SidebarSubtitles:
		return GroupQuickSettings
	case beeui.SidebarPlaylist, beeui.SidebarChapters:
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
	panelBg:          s.RGB(20, 20, 24),
	panelEdgeBorder:  s.RGBA(255, 255, 255, 0.12),
	dividerHover:     s.RGBA(10, 132, 255, 0.55),
	dividerActive:    s.RGBA(10, 132, 255, 0.90),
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

// TransitionPlan describes how the host window coordinates a sidebar open
// transition with native window resizing so the video stage never jumps.
type TransitionPlan struct {
	// WindowExpanded is true when the host window expanded by the full sidebar
	// width (Case A: winW + S <= workW) to keep the video stage at PreOpenVideoWidth.
	// When false (Case B: narrow display, fullscreen, maximized, or headless),
	// the sidebar slot smoothly animates its layout width 0 <-> S with slide + fade.
	WindowExpanded bool
	// TargetSidebarWidth is the planned docked sidebar width in DIPs (> 0).
	TargetSidebarWidth float32
	// PreOpenVideoWidth is the Video Stage content width before expanding (> 0 in Case A).
	// While an async native resize propagates to layout, the sidebar slot takes
	// clamp(curWinW - PreOpenVideoWidth, 0, TargetSidebarWidth) so the Video Stage
	// stays at PreOpenVideoWidth on every single frame without shrinking.
	PreOpenVideoWidth float32
}

// TransitionCoordinator coordinates native window bounds expansion/shrinking
// with the right sidebar's open and close animations.
type TransitionCoordinator interface {
	// PrepareSidebarOpen is invoked before revealing the sidebar slot on open.
	// The coordinator may expand the native window immediately and return a plan.
	PrepareSidebarOpen(preferredWidth float32) TransitionPlan
	// PrepareSidebarClose reports whether closing the sidebar will shrink or
	// restore the native window bounds. When true, the sidebar keeps its layout
	// slot width steady while playing its paint-time slide-out + fade-out, then
	// invokes FinishSidebarClose atomically upon completion.
	PrepareSidebarClose() bool
	// CancelSidebarClose is invoked if the user re-opens the sidebar mid-close.
	CancelSidebarClose()
	// FinishSidebarClose is invoked once the close animation settles (or
	// immediately when animations are disabled) to shrink/restore window bounds.
	FinishSidebarClose()
	// SidebarWidthChanged notifies the host window of live width updates while open.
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
	SlideX         float32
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
	quickTab          *ui.Signal[beeui.SidebarTab]
	playlistTab       *ui.Signal[beeui.SidebarTab]
	activePlugin      *ui.Signal[string]
	disableAnimations *ui.Signal[bool]

	// Resizable widths persisted to preferences.
	leadingWidth  *ui.Signal[float32]
	trailingWidth *ui.Signal[float32]

	// Per-tab scroll state for quick-settings panes.
	quickScrolls map[beeui.SidebarTab]*ui.ScrollState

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
	transMu      sync.RWMutex
	transSnapFn  func() TransitionSnapshot

	// UI thread post callback when mounted in a view.
	postMu sync.RWMutex
	postFn func(func())

	cleanups []func()
	closeMu  sync.Mutex
	closed   bool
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
		lastGroup:         ui.NewSignal(GroupQuickSettings),
		quickTab:          ui.NewSignal(beeui.SidebarVideo),
		playlistTab:       ui.NewSignal(beeui.SidebarPlaylist),
		activePlugin:      ui.NewSignal(""),
		disableAnimations: ui.NewSignal(initDisableAnim),
		leadingWidth:      ui.NewSignal(initLeadingW),
		trailingWidth:     ui.NewSignal(initTrailingW),
		quickScrolls: map[beeui.SidebarTab]*ui.ScrollState{
			beeui.SidebarVideo:     ui.NewScrollState(),
			beeui.SidebarAudio:     ui.NewScrollState(),
			beeui.SidebarSubtitles: ui.NewScrollState(),
		},
		snap:       ui.NewSignalFunc(initSnap, nil),
		webViews:   make(map[string]ui.NativeWebView),
		webViewRev: ui.NewSignal(0),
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
// Deprecated SidebarLayout requests safely redirect to SidebarVideo.
func (c *Controller) Show(tab beeui.SidebarTab) {
	tab = normalizeTab(tab)
	group := TabGroup(tab)
	if group == GroupNone {
		return
	}
	switch group {
	case GroupQuickSettings:
		c.quickTab.Set(tab)
	case GroupPlaylist:
		c.playlistTab.Set(tab)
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
	if tab == beeui.SidebarLayout {
		return false
	}
	group := TabGroup(tab)
	if group == GroupNone || c.trailingGroup.Peek() != group {
		return false
	}
	switch group {
	case GroupQuickSettings:
		return c.quickTab.Peek() == tab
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
	case GroupQuickSettings:
		return c.quickTab.Get()
	case GroupPlaylist:
		return c.playlistTab.Get()
	case GroupPlugins:
		return beeui.SidebarPlugins
	default:
		return beeui.SidebarVideo
	}
}

func (c *Controller) renderTrailingPanel() {
	tk := cinemaSidebarTokens
	ctx := ui.Current()
	var winSize ui.Reader[ui.Size]
	if ctx != nil {
		winSize = ctx.Size()
	}
	currentWinW := func() float32 {
		if winSize == nil {
			return 0
		}
		return winSize.Peek().Width
	}
	targetOpenWidth := func() float32 {
		return clampSidebarWidth(c.trailingWidth.Peek(), currentWinW())
	}

	initOpen := c.trailingGroup.Peek() != GroupNone
	initW := float32(0)
	initOp := float32(0)
	if initOpen {
		initW = targetOpenWidth()
		initOp = 1
	}

	animW := ui.NewAnimated(initW, sidebarOpenWidthAnim)
	animOp := ui.NewAnimated(initOp, sidebarOpenOpacityAnim)
	animSlideX := ui.NewAnimated(0, sidebarOpenSlideAnim)

	closingSig := ui.NewSignal(false)
	waitingExpandSig := ui.NewSignal(false)
	expandedModeSig := ui.NewSignal(false)
	draggingSig := ui.NewSignal(false)

	var lockedVideoW float32
	var expandTargetW float32
	var expandCancel func()

	cancelExpandWait := func() {
		if expandCancel != nil {
			expandCancel()
			expandCancel = nil
		}
	}

	computeSlotWidthPeek := func() float32 {
		open := c.trailingGroup.Peek() != GroupNone
		closing := closingSig.Peek()
		w := max(animW.Peek(), float32(0))
		if !open && !closing && w <= 0.5 {
			return 0
		}
		if waitingExpandSig.Peek() {
			curWinW := currentWinW()
			if curWinW <= 0 {
				return 0
			}
			avail := max(float32(0), curWinW-lockedVideoW)
			return min(w, avail)
		}
		return w
	}

	c.setTransitionSnapshotReader(func() TransitionSnapshot {
		settled := ui.Untrack(func() bool {
			return animW.Settled() && animOp.Settled() && animSlideX.Settled()
		})
		return TransitionSnapshot{
			Open:           c.trailingGroup.Peek() != GroupNone,
			Closing:        closingSig.Peek(),
			WindowExpanded: expandedModeSig.Peek(),
			WaitingExpand:  waitingExpandSig.Peek(),
			DraggingResize: draggingSig.Peek(),
			SlotWidth:      computeSlotWidthPeek(),
			Opacity:        animOp.Peek(),
			SlideX:         animSlideX.Peek(),
			Settled:        settled && !waitingExpandSig.Peek() && !closingSig.Peek(),
		}
	})

	ui.OnCleanup(func() {
		cancelExpandWait()
		c.setTransitionSnapshotReader(nil)
	})

	startCaseAOpenSlide := func(targetW float32) {
		animW.Jump(targetW)
		if c.disableAnimations.Peek() {
			animSlideX.Jump(0)
			animOp.Jump(1)
			return
		}
		animSlideX.Jump(sidebarExpandSlideOffset)
		animSlideX.Animate(0, sidebarOpenSlideAnim)
		animOp.Jump(0)
		animOp.Animate(1, sidebarOpenOpacityAnim)
	}

	startCaseBOpen := func(targetW float32, fromClosed bool) {
		if c.disableAnimations.Peek() {
			animW.Jump(targetW)
			animSlideX.Jump(0)
			animOp.Jump(1)
			return
		}
		animW.Animate(targetW, sidebarOpenWidthAnim)
		if fromClosed {
			animSlideX.Jump(sidebarNarrowSlideOffset)
			animOp.Jump(0)
		}
		animSlideX.Animate(0, sidebarOpenSlideAnim)
		animOp.Animate(1, sidebarOpenOpacityAnim)
	}

	// Coordinate open / close transitions with the host window so Video Stage
	// never suffers a sudden shrink-then-expand jump and animations always play cleanly.
	ui.Watch(func() bool {
		return c.trailingGroup.Get() != GroupNone
	}, func(open, prev bool) {
		if open == prev {
			return
		}
		cancelExpandWait()
		coord := c.transitionCoordinator()

		if open {
			wasClosing := closingSig.Peek()
			closingSig.Set(false)

			// Re-opening mid-close in Case A: window is still expanded, reverse smoothly.
			if wasClosing && expandedModeSig.Peek() {
				if coord != nil {
					coord.CancelSidebarClose()
				}
				if c.disableAnimations.Peek() {
					animSlideX.Jump(0)
					animOp.Jump(1)
				} else {
					animSlideX.Animate(0, sidebarOpenSlideAnim)
					animOp.Animate(1, sidebarOpenOpacityAnim)
				}
				return
			}

			// Re-opening mid-close in Case B: reverse width + slide + opacity from mid-flight.
			if wasClosing {
				if coord != nil {
					coord.CancelSidebarClose()
				}
				startCaseBOpen(targetOpenWidth(), false)
				return
			}

			// Fresh open from closed state: plan/expand native window BEFORE revealing slot.
			var plan TransitionPlan
			if coord != nil {
				plan = coord.PrepareSidebarOpen(c.trailingWidth.Peek())
			}
			w := plan.TargetSidebarWidth
			if w <= 0 {
				w = targetOpenWidth()
			}

			if plan.WindowExpanded && plan.PreOpenVideoWidth > 0 {
				expandedModeSig.Set(true)
				lockedVideoW = plan.PreOpenVideoWidth
				expandTargetW = w
				curWinW := currentWinW()
				if curWinW <= 0 || curWinW >= lockedVideoW+expandTargetW-1 {
					waitingExpandSig.Set(false)
					startCaseAOpenSlide(w)
				} else {
					// Lock Video Stage at PreOpenVideoWidth until the expanded window size arrives.
					waitingExpandSig.Set(true)
					animW.Jump(w)
					animSlideX.Jump(sidebarExpandSlideOffset)
					animOp.Jump(0)
					if ctx != nil {
						expandCancel = ctx.After(sidebarExpandWaitTimeout, func() {
							expandCancel = nil
							if !waitingExpandSig.Peek() || c.trailingGroup.Peek() == GroupNone {
								return
							}
							// Safety fallback if the WM refused to expand the window (e.g. tiling WM).
							waitingExpandSig.Set(false)
							expandedModeSig.Set(false)
							animW.Jump(0)
							startCaseBOpen(targetOpenWidth(), true)
						})
					}
				}
				return
			}

			// Case B (narrow display, fullscreen, maximized, or headless):
			expandedModeSig.Set(false)
			waitingExpandSig.Set(false)
			startCaseBOpen(w, animW.Peek() <= 0.5)
			return
		}

		// Closing (open == false):
		wasWaitingExpand := waitingExpandSig.Peek()
		waitingExpandSig.Set(false)

		if wasWaitingExpand {
			closingSig.Set(false)
			expandedModeSig.Set(false)
			animW.Jump(0)
			animSlideX.Jump(0)
			animOp.Jump(0)
			if coord != nil {
				coord.FinishSidebarClose()
			}
			return
		}

		keepSlotForWindowShrink := false
		if coord != nil {
			keepSlotForWindowShrink = coord.PrepareSidebarClose()
		}
		expandedModeSig.Set(keepSlotForWindowShrink)

		if c.disableAnimations.Peek() {
			closingSig.Set(false)
			expandedModeSig.Set(false)
			animW.Jump(0)
			animSlideX.Jump(0)
			animOp.Jump(0)
			if coord != nil {
				coord.FinishSidebarClose()
			}
			return
		}

		closingSig.Set(true)
		if keepSlotForWindowShrink {
			// Case A close: keep window expanded and slot width fixed while playing
			// smooth slide-out + fade-out, then shrink window atomically when settled.
			animSlideX.Animate(sidebarCloseSlideOffset, sidebarCloseSlideAnim)
			animOp.Animate(0, sidebarCloseOpacityAnim)
			return
		}

		// Case B close: smoothly collapse slot width 0 <- S with slide + fade.
		animW.Animate(0, sidebarCloseWidthAnim)
		animSlideX.Animate(sidebarNarrowSlideOffset, sidebarCloseWidthAnim)
		animOp.Animate(0, sidebarCloseNarrowOpacityAnim)
	})

	// Release the Case A pre-open video width lock as soon as the expanded viewport arrives.
	if winSize != nil {
		ui.Watch(func() float32 {
			if !waitingExpandSig.Get() {
				return 0
			}
			return winSize.Get().Width
		}, func(curW, _ float32) {
			if !waitingExpandSig.Peek() || c.trailingGroup.Peek() == GroupNone {
				return
			}
			if curW >= lockedVideoW+expandTargetW-1 {
				cancelExpandWait()
				waitingExpandSig.Set(false)
				startCaseAOpenSlide(expandTargetW)
			}
		})
	}

	// Complete close transition atomically once all close animations have settled.
	ui.Watch(func() bool {
		if !closingSig.Get() {
			return false
		}
		return animW.Settled() && animSlideX.Settled() && animOp.Settled()
	}, func(done, _ bool) {
		if !done || !closingSig.Peek() || c.trailingGroup.Peek() != GroupNone {
			return
		}
		closingSig.Set(false)
		expandedModeSig.Set(false)
		animW.Jump(0)
		animSlideX.Jump(0)
		animOp.Jump(0)
		if coord := c.transitionCoordinator(); coord != nil {
			coord.FinishSidebarClose()
		}
	})

	// Keep live edge-dragging and steady-state window resizing instant (0ms)
	// without aborting an in-progress open/close transition.
	ui.Watch(func() float32 {
		var winW float32
		if winSize != nil {
			winW = winSize.Get().Width
		}
		return clampSidebarWidth(c.trailingWidth.Get(), winW)
	}, func(w, prev float32) {
		if w == prev || c.trailingGroup.Peek() == GroupNone || closingSig.Peek() || waitingExpandSig.Peek() {
			return
		}
		if draggingSig.Peek() || ui.Untrack(animW.Settled) {
			animW.Jump(w)
		} else {
			animW.Animate(w, sidebarOpenWidthAnim)
		}
		if coord := c.transitionCoordinator(); coord != nil {
			coord.SidebarWidthChanged(w)
		}
	})

	slotStyle := s.Dynamic(func() s.Attr {
		open := c.trailingGroup.Get() != GroupNone
		closing := closingSig.Get()
		w := max(animW.Get(), float32(0))
		if !open && !closing && w <= 0.5 {
			w = 0
		} else if waitingExpandSig.Get() {
			var curWinW float32
			if winSize != nil {
				curWinW = winSize.Get().Width
			}
			if curWinW > 0 {
				avail := max(float32(0), curWinW-lockedVideoW)
				w = min(w, avail)
			} else {
				w = 0
			}
		}
		return s.Of(
			s.Position(s.Relative),
			s.Width(w),
			s.Height(s.Fill),
			s.NoShrink(true),
			s.Overflow(s.Clip),
		)
	})

	// Permanently mounted right-sidebar slot inside the Row:
	// Width(0) + PassThrough(true) when closed; cleanly clips open/close transitions.
	ui.Box().
		Label("Sidebar Slot").
		PassThrough(func() bool {
			return c.trailingGroup.Get() == GroupNone
		}).
		Style(slotStyle).
		Children(func() {
			ui.Show(func() bool {
				return c.trailingGroup.Get() != GroupNone || closingSig.Get() || animW.Get() > 0.5
			}, func() {
				surfaceStyle := s.Dynamic(func() s.Attr {
					var winW float32
					if winSize != nil {
						winW = winSize.Get().Width
					}
					w := clampSidebarWidth(c.trailingWidth.Get(), winW)
					return s.Of(
						s.Position(s.Relative),
						s.Width(w),
						s.Height(s.Fill),
						s.NoShrink(true),
						s.Background(tk.panelBg),
						s.TextColor(tk.textPrimary),
						s.Overflow(s.Clip),
					)
				})
				contentStyle := s.Of(
					s.Width(s.Fill),
					s.Height(s.Fill),
					s.MinHeight(0),
					s.Padding(0, 0, 0, 1),
					s.Align(s.Stretch),
				)

				ui.Box().
					Label("Trailing Sidebar").
					Style(
						s.Position(s.Relative),
						s.Width(s.Fill),
						s.Height(s.Fill),
						s.Overflow(s.Clip),
					).
					Children(func() {
						ui.Box().
							Label("Trailing Sidebar Surface").
							Style(
								surfaceStyle,
								ui.LiveOpacity(animOp),
								ui.LivePose(ui.AnimatedPose{X: animSlideX}),
							).
							Children(func() {
								ui.Column().
									Style(contentStyle).
									Children(func() {
										c.renderTopHeaderBar()
										ui.Dynamic(func() {
											grp := c.trailingGroup.Get()
											if grp == GroupNone {
												grp = c.lastGroup.Get()
											}
											switch grp {
											case GroupQuickSettings:
												c.renderQuickSettingsBody()
											case GroupPlaylist:
												c.renderPlaylistBody()
											case GroupPlugins:
												c.renderPluginsPane()
											}
										})
									})

								c.renderResizeHandle(winSize, draggingSig)
							})
					})
			})
		})
}

func (c *Controller) renderResizeHandle(winSize ui.Reader[ui.Size], draggingSig *ui.Signal[bool]) {
	tk := cinemaSidebarTokens
	hovered := ui.NewSignal(false)

	var dragging bool
	var startWindowX float32
	var startWidth float32

	currentWinW := func() float32 {
		if winSize == nil {
			return 0
		}
		return winSize.Peek().Width
	}

	ui.Box().
		Label("Resize Trailing Sidebar").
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
				if ev.Button != 0 {
					return
				}
				dragging = true
				draggingSig.Set(true)
				startWindowX = ev.Window.X
				startWidth = clampSidebarWidth(c.trailingWidth.Peek(), currentWinW())
			case ui.PointerMove:
				if !dragging || ev.Button != 0 {
					return
				}
				delta := ev.Window.X - startWindowX
				next := clampSidebarWidth(startWidth-delta, currentWinW())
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
				c.setTrailingWidthBounded(c.trailingWidth.Peek(), currentWinW())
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
					ui.Animate(dividerGlowTransition),
					s.Dynamic(func() s.Attr {
						active := draggingSig.Get()
						over := hovered.Get()
						switch {
						case active:
							return s.Of(
								s.Width(2),
								s.Background(tk.dividerActive),
							)
						case over:
							return s.Of(
								s.Width(2),
								s.Background(tk.dividerHover),
							)
						default:
							return s.Of(
								s.Width(1),
								s.Background(tk.panelEdgeBorder),
							)
						}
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
// Circular 32x32 collapse button (>) on left + single unified glass pill segmented switcher on right
// spanning Video, Audio, Subtitles, Playlist, Chapters (and Plugins when plugin sidebar tabs exist).
// ONLY the active tab displays its icon + text inside an inner highlighted capsule; inactive tabs show icons only.
func (c *Controller) renderTopHeaderBar() {
	tk := cinemaSidebarTokens
	ui.Row().
		Style(
			s.Width(s.Fill),
			s.NoShrink(true),
			s.Padding(10, 12, 8, 10),
			s.Align(s.Center),
			s.Gap(8),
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

			ui.Box().Style(s.Grow(1))

			// Right: Unified glass segmented pill switcher across functional sidebar tabs
			ui.Dynamic(func() {
				_ = c.webViewRev.Get()
				tabs := []headerTabItem{
					{tab: beeui.SidebarVideo, label: "Video", icon: "video-frame"},
					{tab: beeui.SidebarAudio, label: "Audio", icon: "waveform"},
					{tab: beeui.SidebarSubtitles, label: "Subtitles", icon: "captions-bubble"},
					{tab: beeui.SidebarPlaylist, label: "Playlist", icon: "playlist", dividerBefore: true},
					{tab: beeui.SidebarChapters, label: "Chapters", icon: "chapters"},
				}
				if len(c.sidebarPluginsSorted()) > 0 || c.trailingGroup.Get() == GroupPlugins {
					tabs = append(tabs, headerTabItem{
						tab:           beeui.SidebarPlugins,
						label:         "Plugins",
						icon:          "plugins",
						dividerBefore: true,
					})
				}
				c.renderUnifiedGlassTabPill(tabs)
			})
		})
}

func (c *Controller) renderUnifiedGlassTabPill(items []headerTabItem) {
	tk := cinemaSidebarTokens
	ui.Row().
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

func (c *Controller) scrollStateForQuickTab(tab beeui.SidebarTab) *ui.ScrollState {
	if st, ok := c.quickScrolls[tab]; ok && st != nil {
		return st
	}
	return c.quickScrolls[beeui.SidebarVideo]
}

func (c *Controller) renderQuickSettingsBody() {
	ui.Dynamic(func() {
		tab := c.quickTab.Get()
		scroll := c.scrollStateForQuickTab(tab)
		ui.ScrollView().
			Label("Sidebar Quick Settings Scroll").
			TrackScroll(scroll).
			Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill)).
			Children(func() {
				ui.Column().
					Style(
						s.Width(s.Fill),
						s.Padding(4, 12, 16, 12),
						s.Gap(12),
						s.Align(s.Stretch),
					).
					Children(func() {
						switch tab {
						case beeui.SidebarAudio:
							c.renderAudioPane()
						case beeui.SidebarSubtitles:
							c.renderSubtitlesPane()
						default:
							c.renderVideoPane()
						}
					})
			})
	})
}

// sectionCard draws a translucent grouped card inside sidebar panes.
func (c *Controller) sectionCard(title string, iconName string, body func()) {
	tk := cinemaSidebarTokens
	ui.Column().
		Style(
			s.Padding(12),
			s.Gap(10),
			s.Radius(10),
			s.Background(tk.cardBg),
			s.BorderWidth(1),
			s.BorderColor(tk.cardBorder),
			s.Align(s.Stretch),
			s.Overflow(s.Clip),
		).
		Children(func() {
			if title != "" {
				c.sectionHeader(title, iconName)
			}
			body()
		})
}

func (c *Controller) sectionHeader(title, iconName string) {
	ui.Row().Style(s.Align(s.Center), s.Gap(7)).Children(func() {
		if iconName != "" {
			ui.Icon(sbIcon(iconName)).Style(s.Width(14), s.Height(14), s.Dynamic(func() s.Attr {
				return s.TextColor(c.tokensTracked().textSecondary)
			}))
		}
		ui.Text(title).Style(
			s.FontSize(13),
			s.FontWeight(s.Bold),
			s.SingleLine(true),
			s.Dynamic(func() s.Attr {
				return s.TextColor(c.tokensTracked().textPrimary)
			}),
		)
	})
}

func (c *Controller) cardHairline() {
	ui.Box().Style(s.Width(s.Fill), s.Height(1), s.Dynamic(func() s.Attr {
		return s.Background(c.tokensTracked().hairline)
	}))
}

// formatTrackRow formats a track identically to real IINA's SidebarTrackSelector:
// e.g. "No Title (h264, 1280×720, 30fps, Default)".
func formatTrackRow(t model.Track) string {
	name := strings.TrimSpace(t.Title)
	if name == "" {
		name = "No Title"
	}
	details := make([]string, 0, 5)
	if t.Codec != "" {
		details = append(details, t.Codec)
	}
	if t.DemuxW > 0 && t.DemuxH > 0 {
		details = append(details, fmt.Sprintf("%d×%d", t.DemuxW, t.DemuxH))
	}
	if t.DemuxFPS > 0 {
		if t.DemuxFPS == float64(int(t.DemuxFPS)) {
			details = append(details, fmt.Sprintf("%.0ffps", t.DemuxFPS))
		} else {
			details = append(details, fmt.Sprintf("%.2ffps", t.DemuxFPS))
		}
	}
	if t.DemuxChannels != "" {
		details = append(details, t.DemuxChannels)
	}
	if t.DemuxSampleRate > 0 {
		details = append(details, fmt.Sprintf("%.1fkHz", float64(t.DemuxSampleRate)/1000))
	}
	if t.Default {
		details = append(details, "Default")
	}
	if t.Forced {
		details = append(details, "Forced")
	}
	if t.External {
		details = append(details, "External")
	}
	if len(details) > 0 {
		return fmt.Sprintf("%s (%s)", name, strings.Join(details, ", "))
	}
	return name
}

// trackSelectorCard renders IINA 1.5+'s signature track list card (seen at top of /tmp/iina_sidebar.png):
// Clean rows separated by 1px horizontal hairlines with a 3px x 14px rounded macOS blue
// vertical indicator bar (#0A84FF) on the left of the selected track.
func (c *Controller) trackSelectorCard(
	label string,
	tracksFn func() []model.Track,
	selectedIDFn func() int,
	onSelect func(trackID int),
	minRows int,
) {
	ui.Column().
		Label(label).
		Style(s.Dynamic(func() s.Attr {
			tk := c.tokensTracked()
			return s.Of(
				s.Width(s.Fill),
				s.Radius(10),
				s.Background(tk.cardBg),
				s.BorderWidth(1),
				s.BorderColor(tk.cardBorder),
				s.Align(s.Stretch),
				s.Overflow(s.Clip),
			)
		})).
		Children(func() {
			ui.Dynamic(func() {
				tracks := tracksFn()
				selectedID := selectedIDFn()
				tk := c.tokensTracked()

				renderRow := func(id int, title string, lang string, isNone bool, isFirst bool) {
					if !isFirst {
						ui.Box().Style(s.Width(s.Fill), s.Height(1), s.Background(tk.hairline))
					}
					chosen := (isNone && selectedID <= 0) || (!isNone && selectedID == id)
					textColor := tk.textPrimary
					if isNone {
						textColor = tk.textSecondary
					}
					ui.ButtonBase().
						Label(title).
						Style(s.Of(
							s.Width(s.Fill),
							s.Height(28),
							s.Padding(0, 10, 0, 8),
							s.Gap(8),
							s.Align(s.Center),
							s.Justify(s.Start),
							s.Cursor(s.CursorPointer),
							ui.Animate(rowHoverTransition),
							s.Hover(s.Background(tk.pillHoverBg)),
							s.Pressed(s.Scale(0.985)),
						)).
						OnClick(func() {
							if onSelect != nil {
								onSelect(id)
							}
						}).
						Children(func() {
							// 3px x 14px rounded macOS blue vertical indicator bar
							indicatorBg := s.Color{}
							indicatorScaleY := float32(0.35)
							if chosen {
								indicatorBg = tk.accent
								indicatorScaleY = 1
							}
							ui.Box().Style(
								s.Width(3),
								s.Height(14),
								s.Radius(1.5),
								s.NoShrink(true),
								s.Background(indicatorBg),
								s.ScaleY(indicatorScaleY),
								ui.Animate(activeBarTransition),
							)

							ui.Text(title).Style(
								s.Grow(1),
								s.FontSize(12.5),
								s.SingleLine(true),
								s.TextColor(textColor),
							)

							if lang != "" {
								ui.Box().Style(
									s.Padding(1, 5),
									s.Radius(4),
									s.Background(tk.langBadgeBg),
									s.NoShrink(true),
								).Children(func() {
									ui.Text(lang).Style(
										s.FontSize(10.5),
										s.FontWeight(s.Medium),
										s.TextColor(tk.textSecondary),
									)
								})
							}
						})
				}

				renderRow(0, "<None>", "", true, true)
				for _, tr := range tracks {
					t := tr
					renderRow(t.ID, formatTrackRow(t), t.Lang, false, false)
				}

				// Pad empty hairline rows to match IINA's minimum 4-row table aesthetic.
				totalRows := len(tracks) + 1
				for i := totalRows; i < minRows; i++ {
					ui.Box().Style(s.Width(s.Fill), s.Height(1), s.Background(tk.hairline))
					ui.Box().Style(s.Width(s.Fill), s.Height(26))
				}
			})
		})
}

// connectedSegmented renders IINA 1.5+'s connected translucent pill segmented bar
// (exact match to Aspect Ratio / Crop / Rotation in /tmp/iina_sidebar.png):
// Single translucent pill bar with 1px subtle vertical dividers and vibrant macOS blue (#0A84FF) fill on selected.
func (c *Controller) connectedSegmented(
	groupLabel string,
	labels []string,
	activeIdxFn func() int,
	onSelect func(idx int),
	showChevron bool,
) {
	ui.Row().
		Label(groupLabel).
		Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(4)).
		Children(func() {
			ui.Row().
				Style(s.Dynamic(func() s.Attr {
					tk := c.tokensTracked()
					return s.Of(
						s.Grow(1),
						s.Height(26),
						s.Radius(7),
						s.Background(tk.segBg),
						s.Align(s.Stretch),
						s.Overflow(s.Clip),
					)
				})).
				Children(func() {
					for i, raw := range labels {
						idx := i
						lbl := raw
						if idx > 0 {
							ui.Box().Style(s.Dynamic(func() s.Attr {
								tk := c.tokensTracked()
								active := activeIdxFn()
								if active == idx || active == idx-1 {
									return s.Of(s.Width(1), s.Height(14), s.AlignSelf(s.Center))
								}
								return s.Of(
									s.Width(1),
									s.Height(14),
									s.AlignSelf(s.Center),
									s.Background(tk.segDivider),
								)
							}))
						}
						ui.ButtonBase().
							Label(lbl).
							Style(
								s.Grow(1),
								s.Padding(0, 6),
								s.Radius(6),
								s.Align(s.Center),
								s.Justify(s.Center),
								s.Cursor(s.CursorPointer),
								ui.Animate(controlPressTransition),
								s.Pressed(s.Scale(0.96)),
								s.Dynamic(func() s.Attr {
									tk := c.tokensTracked()
									selected := activeIdxFn() == idx
									if selected {
										return s.Of(
											s.Background(tk.accent),
											s.TextColor(tk.accentText),
										)
									}
									return s.Of(
										s.TextColor(tk.textPrimary),
										s.Hover(s.Background(tk.segHoverBg)),
									)
								}),
							).
							OnClick(func() {
								if onSelect != nil {
									onSelect(idx)
								}
							}).
							Children(func() {
								ui.Text(lbl).Style(
									s.FontSize(12),
									s.FontWeight(s.Medium),
									s.SingleLine(true),
									s.NoWrap(true),
								)
							})
					}
				})

			if showChevron {
				ui.Icon(sbIcon("chevron-right")).Style(
					s.Width(12),
					s.Height(12),
					s.NoShrink(true),
					s.Dynamic(func() s.Attr {
						return s.TextColor(c.tokensTracked().textSecondary)
					}),
				)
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

func (c *Controller) switchRow(label, iconName string, sig *ui.Signal[bool], onChange func()) {
	tk := cinemaSidebarTokens
	ui.Row().
		Style(
			s.Width(s.Fill),
			s.Align(s.Center),
			s.Gap(8),
			s.Padding(3, 4),
			s.Radius(6),
			ui.Animate(rowHoverTransition),
			s.Hover(s.Background(tk.pillHoverBg)),
		).
		Children(func() {
			if iconName != "" {
				ui.Icon(sbIcon(iconName)).Style(s.Width(14), s.Height(14), s.TextColor(tk.textSecondary))
			}
			ui.Text(label).Style(
				s.Grow(1),
				s.FontSize(12.5),
				s.TextColor(tk.textPrimary),
			)
			ui.Switch(sig, "").Label(label).OnChange(onChange)
		})
}
