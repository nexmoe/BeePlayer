package mainwin

import (
	"math"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/platform"
	"github.com/nexmoe/BeePlayer/internal/player"
	"github.com/nexmoe/BeePlayer/internal/ui/sidebar"
)

const (
	minVideoStageWidth = 240
	aspectRatioEpsilon = 1e-4
	resizeSettleDelay  = 120 * time.Millisecond
)

// aspectWindow abstracts native window geometry operations so sidebar/window
// transition coordination can be exercised headlessly without opening GUI windows.
type aspectWindow interface {
	Bounds() mygo.Rectangle
	Size() (int, int)
	ContentSize() (int, int)
	IsDestroyed() bool
	IsFullScreen() bool
	IsMinimized() bool
	IsMaximized() bool
	SetMinimumSize(width, height int)
	SetAspectRatio(float64)
	LiveResize() (active, known bool)
	ApplyBounds(r mygo.Rectangle)
	AnimateBounds(r mygo.Rectangle, duration time.Duration)
	WorkArea(bounds mygo.Rectangle) mygo.Rectangle
}

type mygoAspectWindow struct {
	win  *mygo.Window
	pos  *platform.WindowPositioner
	lock *platform.AspectLock
}

func (m *mygoAspectWindow) Bounds() mygo.Rectangle       { return m.win.Bounds() }
func (m *mygoAspectWindow) Size() (int, int)             { return m.win.Size() }
func (m *mygoAspectWindow) ContentSize() (int, int)      { return m.win.ContentSize() }
func (m *mygoAspectWindow) IsDestroyed() bool            { return m.win.IsDestroyed() }
func (m *mygoAspectWindow) IsFullScreen() bool           { return m.win.IsFullScreen() }
func (m *mygoAspectWindow) IsMinimized() bool            { return m.win.IsMinimized() }
func (m *mygoAspectWindow) IsMaximized() bool            { return m.win.IsMaximized() }
func (m *mygoAspectWindow) SetMinimumSize(w, h int)      { m.win.SetMinimumSize(w, h) }
func (m *mygoAspectWindow) ApplyBounds(r mygo.Rectangle) { m.pos.ApplyBounds(m.win, r) }
func (m *mygoAspectWindow) SetAspectRatio(ratio float64) { m.lock.Set(ratio, 0) }
func (m *mygoAspectWindow) LiveResize() (bool, bool)     { return platform.WindowLiveResize(m.win) }
func (m *mygoAspectWindow) WorkArea(b mygo.Rectangle) mygo.Rectangle {
	return displayWorkArea(b)
}

func (m *mygoAspectWindow) AnimateBounds(r mygo.Rectangle, duration time.Duration) {
	if m.pos.Wayland {
		m.ApplyBounds(r)
		return
	}
	platform.AnimateWindowBounds(m.win, r.X, r.Y, r.Width, r.Height, duration)
}

type sidebarCoordinatorHost interface {
	SetTransitionCoordinator(sidebar.TransitionCoordinator)
}

var _ sidebar.TransitionCoordinator = (*MainWindow)(nil)

// windowAspect is owned by the UI thread.
type windowAspect struct {
	hostWin                aspectWindow
	suspended, applying    bool
	ratio, nativeRatio     float64
	sidebarWidth           int
	drawerVideoWidth       int
	sidebarRestore         SidebarToggleState
	resizeFrame            mygo.Rectangle
	lastSnapInput          mygo.Rectangle
	resizePending          bool
	syncPending            bool
	settleTimer            *time.Timer
	settleAt               time.Time
	sidebarWidthAtMinimum  int
	minWidth, minHeight    int
	lastVideoW, lastVideoH int
	lastURL, lockedURL     string
	resizedForVideo        bool
}

func playbackAspect(snap player.Snapshot, enabled, fullscreen bool) float64 {
	if !enabled || fullscreen {
		return 0
	}
	w, h := playbackVideoSize(snap)
	if w > 0 && h > 0 {
		return float64(w) / float64(h)
	}
	return 0
}

func playbackVideoSize(snap player.Snapshot) (int, int) {
	if snap.IsAudioOnly == model.MediaIsAudio ||
		(snap.State != model.StatePlaying && snap.State != model.StatePaused) {
		return 0, 0
	}
	return snap.VideoDisplaySize()
}

// effectiveWindowAspectLock computes the native window content aspect ratio constraint and
// minimum window width for the current playback and docked right-sidebar state:
//   - Sidebar closed (sidebarWidth <= 0): lock window content aspect ratio to video's effective aspect.
//   - Sidebar open (sidebarWidth > 0): the video stage is constrained after the drag.
func effectiveWindowAspectLock(snap player.Snapshot, enabled, fullscreen bool, sidebarWidth int) (ratio float64, minW int) {
	if sidebarWidth > 0 {
		return 0, max(minWindowWidth, sidebarWidth+minVideoStageWidth)
	}
	return playbackAspect(snap, enabled, fullscreen), minWindowWidth
}

func (w *MainWindow) bindAspectLock(win *mygo.Window) {
	w.dispatch(func() {
		a := &w.aspect
		host := &mygoAspectWindow{win: win, pos: w.positioner, lock: platform.NewAspectLock(win)}
		a.hostWin = host
		a.resizeFrame = host.Bounds()
		a.minWidth, a.minHeight = minWindowWidth, minWindowHeight

		stopEntry := platform.OnAspectLockFullScreenEntry(win, w.suspendAspectLock)
		offPreference := w.cfg.Subscribe(config.KeyLockViewportToVideoSize, func(config.Key, any) {
			w.dispatch(w.syncAspectLock)
		})
		win.OnClosed(func() {
			stopEntry()
			offPreference()
			if a.settleTimer != nil {
				a.settleTimer.Stop()
			}
			*a = windowAspect{}
		})
		// On macOS the windowed frame is available again only after AppKit's
		// exit animation. A failed entry also sends MyGo's leave callback.
		win.OnEnterFullScreen(func() {
			a.suspended = false
			w.syncAspectLock()
		})
		win.OnLeaveFullScreen(func() {
			a.suspended = false
			w.syncAspectLock()
		})
		win.OnUnmaximize(w.syncAspectLock)
		win.OnRestore(w.syncAspectLock)
		win.OnResize(func() { w.handleWindowResize(host) })
		win.OnMove(func() {
			if a.drawerVideoWidth == 0 && w.canAdjustAspectWindow(host) {
				bounds := win.Bounds()
				a.sidebarRestore.observe(bounds)
				if bounds.Width == a.resizeFrame.Width && bounds.Height == a.resizeFrame.Height {
					a.resizeFrame.X, a.resizeFrame.Y = bounds.X, bounds.Y
				}
			}
		})
		w.syncAspectLock()
	})
}

func (w *MainWindow) setAspectAwareFullScreen(full bool) {
	w.dispatch(func() {
		if win := w.Window(); win != nil && !win.IsDestroyed() {
			if full && !win.IsFullScreen() {
				w.suspendAspectLock()
			}
			win.SetFullScreen(full)
		}
	})
}

func (w *MainWindow) suspendAspectLock() {
	if w.aspect.hostWin != nil {
		w.aspect.suspended = true
		w.syncAspectLock()
	}
}

func (w *MainWindow) hasSidebarCoordinator() bool {
	_, ok := w.sidebars.(sidebarCoordinatorHost)
	return ok
}

func (w *MainWindow) bindSidebarCoordinator() {
	if host, ok := w.sidebars.(sidebarCoordinatorHost); ok {
		host.SetTransitionCoordinator(w)
	}
}

func (w *MainWindow) unbindSidebarCoordinator() {
	if host, ok := w.sidebars.(sidebarCoordinatorHost); ok {
		host.SetTransitionCoordinator(nil)
	}
}

// Observe the dock itself as a fallback only for SidebarHost implementations
// that do not support sidebar.TransitionCoordinator.
func (w *MainWindow) trackDockedSidebar(c *ui.Context, dockSize ui.Reader[ui.Size]) {
	ui.Watch(func() int {
		return int(math.Round(float64(dockSize.Get().Width)))
	}, func(_, _ int) {
		c.Post(func() {
			width := int(math.Round(float64(dockSize.Peek().Width)))
			if !w.sidebars.IsAnyShowing() {
				width = 0
			} else if width == 0 {
				return
			}
			w.updateDockedSidebar(width)
		})
	})
}

func (w *MainWindow) canAdjustAspectWindow(win aspectWindow) bool {
	a := &w.aspect
	return win != nil && !win.IsDestroyed() && !a.applying && !a.suspended &&
		!win.IsFullScreen() && !win.IsMinimized() && !win.IsMaximized()
}

func (w *MainWindow) canChangeAspectWindow(win aspectWindow) bool {
	if !w.canAdjustAspectWindow(win) {
		return false
	}
	live, known := win.LiveResize()
	return !live && (known || !w.aspect.resizePending)
}

func aspectRatioChanged(previous, next float64) bool {
	return (previous == 0) != (next == 0) || math.Abs(previous-next) > aspectRatioEpsilon
}

func (w *MainWindow) setNativeAspectRatio(win aspectWindow, ratio float64) {
	a := &w.aspect
	if platform.IsWayland() {
		ratio = 0
	}
	if aspectRatioChanged(a.nativeRatio, ratio) {
		a.nativeRatio = ratio
		win.SetAspectRatio(ratio)
	}
}

func aspectWindowFrameInsets(win aspectWindow) (int, int) {
	w, h := win.Size()
	cw, ch := win.ContentSize()
	return max(0, w-cw), max(0, h-ch)
}

func (w *MainWindow) setAspectWindowMinimum(win aspectWindow, width, height int) {
	a := &w.aspect
	if a.minWidth != width || a.minHeight != height {
		a.minWidth, a.minHeight = width, height
		win.SetMinimumSize(width, height)
	}
}

func (w *MainWindow) applyAspectWindowBounds(win aspectWindow, current, target mygo.Rectangle) {
	a := &w.aspect
	a.resizeFrame = target
	a.resizePending = false
	a.lastSnapInput = mygo.Rectangle{}
	if target != current {
		win.ApplyBounds(target)
	}
}

func (w *MainWindow) applySidebarOpenFrame(
	win aspectWindow,
	bounds, target mygo.Rectangle,
	saved SidebarToggleState,
	width int,
	snap player.Snapshot,
) mygo.Rectangle {
	a := &w.aspect
	a.applying = true
	defer func() { a.applying = false }()

	w.setNativeAspectRatio(win, 0)

	a.ratio = playbackAspect(snap, w.cfg.Bool(config.KeyLockViewportToVideoSize), false)
	a.lockedURL = snap.CurrentURL
	a.sidebarWidthAtMinimum = width
	_, minW := effectiveWindowAspectLock(snap, false, false, width)
	minH := minWindowHeight
	// Lower the previous mode's minimum before applying the new frame. Install
	// any larger minimum afterward so it cannot resize or move the window first.
	w.setAspectWindowMinimum(win, min(minW, bounds.Width, target.Width), min(minH, bounds.Height, target.Height))
	w.applyAspectWindowBounds(win, bounds, target)
	applied := win.Bounds()
	a.resizeFrame = applied
	saved.opened = applied
	a.sidebarRestore = saved
	w.setAspectWindowMinimum(win, min(minW, applied.Width), min(minH, applied.Height))
	return applied
}

func (w *MainWindow) applySidebarCloseFrame(
	win aspectWindow,
	bounds, area, target mygo.Rectangle,
	saved SidebarToggleState,
	frameW, frameH int,
	ratio float64,
	snap player.Snapshot,
) {
	a := &w.aspect
	a.applying = true
	defer func() { a.applying = false }()

	w.setNativeAspectRatio(win, 0)

	_, minW := effectiveWindowAspectLock(snap, false, false, 0)
	minH := minWindowHeight
	if ratio > 0 {
		minimum := fitVideoBounds(mygo.Rectangle{Width: minWindowWidth}, area, frameW, frameH, 0, ratio, false)
		minW, minH = minimum.Width, minimum.Height
	}
	w.setAspectWindowMinimum(win, min(minW, bounds.Width, target.Width), min(minH, bounds.Height, target.Height))
	w.applyAspectWindowBounds(win, bounds, target)
	applied := win.Bounds()
	a.resizeFrame = applied
	a.sidebarRestore = saved
	w.setAspectWindowMinimum(win, min(minW, applied.Width), min(minH, applied.Height))
	a.sidebarWidthAtMinimum = 0
	a.ratio, a.lockedURL = ratio, snap.CurrentURL
	w.setNativeAspectRatio(win, ratio)
	if playbackAspect(snap, true, false) > 0 {
		// The close frame already resolved resizing for this video.
		a.resizedForVideo = true
		a.lastVideoW, a.lastVideoH = snap.VideoDisplaySize()
		a.lastURL = snap.CurrentURL
	}
}

// PrepareSidebarOpen pairs the drawer with a native frame change when the
// entire panel fits beside the current video stage.
func (w *MainWindow) PrepareSidebarOpen(preferred float32) sidebar.TransitionPlan {
	a := &w.aspect
	if preferred <= 0 {
		preferred = w.preferredSidebarWidth()
	}
	if preferred <= 0 {
		preferred = sidebar.SidebarDefaultWidth
	}
	win := a.hostWin
	if win == nil || win.IsDestroyed() {
		return sidebar.TransitionPlan{TargetSidebarWidth: preferred}
	}

	bounds := win.Bounds()
	frameW, _ := aspectWindowFrameInsets(win)
	contentW := max(1, bounds.Width-frameW)
	area := win.WorkArea(bounds)
	canExpand := w.canChangeAspectWindow(win)
	if a.drawerVideoWidth > 0 && canExpand {
		// Reverse a close in flight using the same divider and expanded frame.
		return w.animateSidebarFrame(win, bounds, a.sidebarRestore.opened, a.drawerVideoWidth, a.sidebarWidth, 220*time.Millisecond)
	}

	sidebarW := openingSidebarWidth(preferred, contentW, 0)
	if canExpand && (area.Width <= 0 || bounds.Width+sidebarW <= area.Width) {
		target, saved := PlanSidebarToggleFrame(bounds, area, frameW, 0, 0, sidebarW, 0, false, SidebarToggleState{})
		a.sidebarRestore = saved
		return w.animateSidebarFrame(win, bounds, target, contentW, sidebarW, 220*time.Millisecond)
	}

	width := float32(dockedSidebarWidth(preferred, contentW))
	w.FinishSidebarTransition(true, false, width)
	return sidebar.TransitionPlan{TargetSidebarWidth: width}
}

// PrepareSidebarClose starts contracting the window from its current frame.
// The sidebar remains mounted while the window exposes any part of the slot.
func (w *MainWindow) PrepareSidebarClose() sidebar.TransitionPlan {
	a := &w.aspect
	win := a.hostWin
	if a.sidebarRestore.before.Width == 0 || a.sidebarWidth <= 0 || !w.canChangeAspectWindow(win) {
		a.drawerVideoWidth = 0
		return sidebar.TransitionPlan{}
	}

	bounds := win.Bounds()
	frameW, _ := aspectWindowFrameInsets(win)
	sidebarW := a.sidebarWidth
	target := bounds
	target.Width = max(minWindowWidth, bounds.Width-sidebarW)
	if a.drawerVideoWidth > 0 {
		// The viewport has only revealed part of the drawer so far.
		target.Width = a.drawerVideoWidth + frameW
	}
	if saved := a.sidebarRestore; !saved.edited && saved.before.Width == target.Width && saved.before.Height == target.Height {
		target = saved.before
	}
	// Keep the current expanded frame for a possible reversal, including any
	// window move or edge resize the user made after opening the sidebar.
	if a.drawerVideoWidth == 0 {
		a.sidebarRestore.opened = bounds
	}
	return w.animateSidebarFrame(win, bounds, target, target.Width-frameW, sidebarW, 200*time.Millisecond)
}

func (w *MainWindow) animateSidebarFrame(win aspectWindow, bounds, target mygo.Rectangle, videoW, sidebarW int, duration time.Duration) sidebar.TransitionPlan {
	a := &w.aspect
	a.drawerVideoWidth, a.sidebarWidth = videoW, sidebarW
	a.resizePending = false
	a.lastSnapInput = mygo.Rectangle{}
	w.setNativeAspectRatio(win, 0)
	w.setAspectWindowMinimum(win, min(minWindowWidth, bounds.Width, target.Width), min(minWindowHeight, bounds.Height, target.Height))
	if w.cfg.Bool(config.KeyDisableAnimations) {
		duration = 0
	}
	win.AnimateBounds(target, duration)
	return sidebar.TransitionPlan{PinnedVideoWidth: float32(videoW), TargetSidebarWidth: float32(sidebarW)}
}

// FinishSidebarTransition restores the steady-state resize constraints after
// the layout has consumed the final viewport size.
func (w *MainWindow) FinishSidebarTransition(open, frameReached bool, width float32) {
	a := &w.aspect
	a.drawerVideoWidth = 0
	win := a.hostWin
	if win == nil || win.IsDestroyed() {
		return
	}
	bounds := win.Bounds()
	if !open || !frameReached {
		a.sidebarRestore = SidebarToggleState{}
	}
	if open {
		a.sidebarWidth = int(math.Round(float64(width)))
	} else {
		a.sidebarWidth = 0
	}
	if !w.canChangeAspectWindow(win) {
		w.syncAspectLock()
		return
	}
	snap := w.snapSig.Peek()
	if open {
		w.applySidebarOpenFrame(win, bounds, bounds, a.sidebarRestore, a.sidebarWidth, snap)
		return
	}
	frameW, frameH := aspectWindowFrameInsets(win)
	ratio := playbackAspect(snap, w.cfg.Bool(config.KeyLockViewportToVideoSize), false)
	w.applySidebarCloseFrame(win, bounds, win.WorkArea(bounds), bounds, SidebarToggleState{}, frameW, frameH, ratio, snap)
}

// SidebarWidthChanged keeps aspect-lock minimums synchronized during live drag-resize.
func (w *MainWindow) SidebarWidthChanged(width float32) {
	a := &w.aspect
	win := a.hostWin
	if win == nil || win.IsDestroyed() || a.applying || a.sidebarWidth <= 0 {
		return
	}
	next := int(math.Round(float64(width)))
	if next <= 0 || next == a.sidebarWidth {
		return
	}
	a.sidebarWidth = next
	w.syncAspectLock()
}

func (w *MainWindow) updateDockedSidebar(width int) {
	a := &w.aspect
	prev := a.sidebarWidth
	win := a.hostWin
	if width == prev || a.applying || win == nil || win.IsDestroyed() {
		return
	}
	a.sidebarWidth = width
	if (prev > 0) == (width > 0) {
		w.syncAspectLock()
		return
	}
	if !w.canChangeAspectWindow(win) {
		a.sidebarRestore = SidebarToggleState{}
		w.syncAspectLock()
		return
	}

	bounds := win.Bounds()
	area := win.WorkArea(bounds)
	frameW, frameH := aspectWindowFrameInsets(win)
	snap := w.snapSig.Peek()
	ratio := playbackAspect(snap, w.cfg.Bool(config.KeyLockViewportToVideoSize), false)
	if width > 0 {
		if preferred := w.preferredSidebarWidth(); preferred > 0 {
			width = openingSidebarWidth(preferred, bounds.Width-frameW, area.Width-frameW)
			a.sidebarWidth = width
		}
		target, saved := PlanSidebarToggleFrame(bounds, area, frameW, frameH, prev, width, ratio, false, a.sidebarRestore)
		w.applySidebarOpenFrame(win, bounds, target, saved, width, snap)
		return
	}
	target, saved := PlanSidebarToggleFrame(bounds, area, frameW, frameH, prev, 0, ratio, false, a.sidebarRestore)
	w.applySidebarCloseFrame(win, bounds, area, target, saved, frameW, frameH, ratio, snap)
}

func (w *MainWindow) preferredSidebarWidth() float32 {
	if host, ok := w.sidebars.(interface{ TrailingWidth() float32 }); ok {
		return host.TrailingWidth()
	}
	return 0
}

func openingSidebarWidth(preferred float32, contentW, workW int) int {
	// At the layout cap, sidebarW = (contentW + sidebarW) * SidebarMaxWindowRatio.
	r := float64(sidebar.SidebarMaxWindowRatio)
	capW := max(float64(sidebar.SidebarMinWidth), float64(contentW)*r/(1-r))
	width := min(float64(preferred), capW)
	expandedW := contentW + int(math.Round(width))
	if workW > 0 {
		expandedW = min(expandedW, workW)
	}
	return max(1, dockedSidebarWidth(preferred, expandedW))
}

func dockedSidebarWidth(preferred float32, contentW int) int {
	capW := max(sidebar.SidebarMinWidth, float32(contentW)*sidebar.SidebarMaxWindowRatio)
	width := int(math.Round(float64(min(preferred, capW))))
	return min(width, max(0, contentW-minVideoStageWidth))
}

func (w *MainWindow) handleWindowResize(win aspectWindow) {
	a := &w.aspect
	// With a native hint installed, AppKit, WM_SIZING, or X11 owns the drag.
	if a.drawerVideoWidth > 0 || a.applying || a.suspended || a.ratio == 0 || (a.sidebarWidth == 0 && a.nativeRatio > 0) {
		return
	}
	if !a.resizePending {
		if !w.canAdjustAspectWindow(win) {
			return
		}
		live, known := win.LiveResize()
		if known && !live {
			// Programmatic resize notifications do not start a native drag.
			a.resizeFrame = win.Bounds()
			return
		}
		if live {
			a.lastSnapInput = mygo.Rectangle{}
		}
		a.resizePending = true
	}
	w.queueResizeSettle(win)
}

func (w *MainWindow) queueResizeSettle(win aspectWindow) {
	a := &w.aspect
	a.settleAt = time.Now().Add(resizeSettleDelay)
	if a.settleTimer == nil {
		w.armResizeSettle(win, resizeSettleDelay)
	}
}

func (w *MainWindow) armResizeSettle(win aspectWindow, delay time.Duration) {
	w.aspect.settleTimer = time.AfterFunc(delay, func() {
		w.dispatch(func() {
			a := &w.aspect
			if a.hostWin != win || win.IsDestroyed() {
				return
			}
			a.settleTimer = nil
			if remaining := time.Until(a.settleAt); remaining > 0 {
				w.armResizeSettle(win, remaining)
				return
			}
			// An idle pointer can still hold a native resize open.
			if live, _ := win.LiveResize(); live {
				w.queueResizeSettle(win)
				return
			}
			w.settleWindowResize(win)
		})
	})
}

func (w *MainWindow) settleWindowResize(win aspectWindow) {
	a := &w.aspect
	resized, syncPending := a.resizePending, a.syncPending
	a.resizePending, a.syncPending = false, false
	if syncPending {
		previousRatio, previousURL := a.ratio, a.lockedURL
		w.syncAspectLock()
		if previousRatio != a.ratio || previousURL != a.lockedURL {
			// The playback geometry change already fit the new aspect.
			return
		}
	}
	if !resized || !w.canAdjustAspectWindow(win) {
		return
	}
	bounds := win.Bounds()
	a.sidebarRestore.observe(bounds)
	prev := a.resizeFrame
	a.resizeFrame = bounds
	if a.ratio == 0 || (a.sidebarWidth == 0 && a.nativeRatio > 0) || bounds == a.lastSnapInput {
		return
	}
	if bounds == prev {
		a.lastSnapInput = mygo.Rectangle{}
		return
	}

	frameW, frameH := aspectWindowFrameInsets(win)
	preferred := float32(0)
	if a.sidebarWidth > 0 {
		preferred = w.preferredSidebarWidth()
	}
	target := fitSidebarResize(prev, bounds, frameW, frameH, a.sidebarWidth, preferred, a.minWidth, a.minHeight, a.ratio)
	if target == bounds {
		a.lastSnapInput = mygo.Rectangle{}
		return
	}
	a.applying = true
	defer func() { a.applying = false }()
	w.applyAspectWindowBounds(win, bounds, target)
	// A compositor can echo the original frame if it declines the correction.
	a.lastSnapInput = bounds
}

func fitSidebarResize(prev, bounds mygo.Rectangle, frameW, frameH, sidebarW int, preferred float32, minW, minH int, ratio float64) mygo.Rectangle {
	minSidebarW := sidebarW
	if preferred > 0 {
		sidebarW = dockedSidebarWidth(preferred, bounds.Width-frameW)
		minSidebarW = dockedSidebarWidth(preferred, minW-frameW)
	}
	extraW := frameW + sidebarW
	videoW, videoH := bounds.Width-extraW, bounds.Height-frameH
	if prev.Width == 0 {
		prev = bounds
	}
	if bounds.Width >= minW && bounds.Height >= minH && platform.WithinAspectResizeDeadband(videoW, videoH, ratio) {
		return bounds
	}
	width, height := platform.ComputeAspectLockedSize(prev.Width-extraW, prev.Height-frameH, videoW, videoH,
		minW-frameW-minSidebarW, minH-frameH, ratio)
	if preferred > 0 && width != videoW {
		extraW = frameW + openingSidebarWidth(preferred, width, 0)
	}
	width, height = width+extraW, height+frameH
	// Preserve the opposite edge for drags from the left or top.
	if bounds.X != prev.X && bounds.X+bounds.Width == prev.X+prev.Width {
		bounds.X += bounds.Width - width
	}
	if bounds.Y != prev.Y && bounds.Y+bounds.Height == prev.Y+prev.Height {
		bounds.Y += bounds.Height - height
	}
	bounds.Width, bounds.Height = width, height
	return bounds
}

func (w *MainWindow) syncAspectLock() {
	a := &w.aspect
	win := a.hostWin
	if a.drawerVideoWidth > 0 || a.applying || win == nil || win.IsDestroyed() {
		return
	}
	snap := w.snapSig.Peek()
	full := a.suspended || win.IsFullScreen()
	sidebarW := a.sidebarWidth
	enabled := w.cfg.Bool(config.KeyLockViewportToVideoSize)
	videoW, videoH := playbackVideoSize(snap)
	hasVideo := videoW > 0 && videoH > 0
	var ratio float64
	if hasVideo && enabled && !full {
		ratio = float64(videoW) / float64(videoH)
	}
	_, baseMinW := effectiveWindowAspectLock(snap, false, full, sidebarW)
	nativeRatio := ratio
	if sidebarW > 0 || platform.IsWayland() {
		nativeRatio = 0
	}

	timing := readEnum[config.ResizeWindowTiming](w.cfg, config.KeyResizeWindowTiming, config.ResizeWindowTimingOnlyWhenOpen)
	auto := hasVideo && sidebarW == 0 && w.cfg.String(config.KeyInitialWindowSizePosition) == "" &&
		((timing == config.ResizeWindowTimingOnlyWhenOpen && !a.resizedForVideo) ||
			(timing == config.ResizeWindowTimingAlways &&
				(videoW != a.lastVideoW || videoH != a.lastVideoH || snap.CurrentURL != a.lastURL)))
	changed := aspectRatioChanged(a.ratio, ratio) || (ratio > 0 && snap.CurrentURL != a.lockedURL)
	nativeChanged := aspectRatioChanged(a.nativeRatio, nativeRatio)
	minimumChanged := a.sidebarWidthAtMinimum != sidebarW || changed || nativeChanged
	if !hasVideo {
		a.lastVideoW, a.lastVideoH, a.lastURL = 0, 0, ""
	}
	if full {
		w.setNativeAspectRatio(win, 0)
		a.ratio = 0
		a.resizePending = false
		return
	}
	if !auto && !minimumChanged {
		return
	}
	if live, _ := win.LiveResize(); live || a.resizePending {
		if !a.syncPending {
			a.syncPending = true
			w.queueResizeSettle(win)
		}
		return
	}

	a.applying = true
	defer func() { a.applying = false }()
	w.setNativeAspectRatio(win, nativeRatio)
	if win.IsMinimized() || win.IsMaximized() {
		a.ratio = 0
		return
	}
	if changed {
		a.ratio, a.lockedURL = ratio, snap.CurrentURL
	}

	current := win.Bounds()
	bounds := current
	if sidebarW > 0 {
		w.setAspectWindowMinimum(win, min(baseMinW, current.Width), min(minWindowHeight, current.Height))
		a.sidebarWidthAtMinimum = sidebarW
		if changed && ratio > 0 {
			frameW, frameH := aspectWindowFrameInsets(win)
			area := win.WorkArea(current)
			preferred := w.preferredSidebarWidth()
			if preferred > 0 {
				sidebarW = dockedSidebarWidth(preferred, current.Width-frameW)
			}
			extraW := frameW + sidebarW
			target := fitVideoBounds(current, area, extraW, frameH, 0, ratio, false)
			if preferred > 0 && target.Width < current.Width {
				// A narrower frame can also reduce the sidebar's layout cap.
				videoW := target.Width - extraW
				target.Width = frameW + videoW + openingSidebarWidth(preferred, videoW, 0)
			}
			w.applyAspectWindowBounds(win, current, target)
		}
		return
	}

	a.sidebarWidthAtMinimum = 0
	if ratio == 0 {
		w.setAspectWindowMinimum(win, min(minWindowWidth, current.Width), min(minWindowHeight, current.Height))
		if !auto {
			return
		}
	}

	area := win.WorkArea(bounds)
	frameW, frameH := aspectWindowFrameInsets(win)
	if auto {
		opt := readEnum[config.ResizeWindowOption](w.cfg, config.KeyResizeWindowOption, config.ResizeWindowOptionVideoSize10)
		videoArea := area
		videoArea.Width, videoArea.Height = area.Width-frameW, area.Height-frameH
		if target, ok := ComputeInitialVideoBounds(videoW, videoH, videoArea, opt); ok {
			bounds.Width, bounds.Height = target.Width+frameW, target.Height+frameH
		}
		a.resizedForVideo = true
		a.lastVideoW, a.lastVideoH, a.lastURL = videoW, videoH, snap.CurrentURL
	}

	videoRatio := float64(videoW) / float64(videoH)
	bounds = fitVideoBounds(bounds, area, frameW, frameH, 0, videoRatio, auto)
	if minimumChanged && ratio > 0 {
		// Give the window manager a minimum that preserves the video ratio.
		minimum := fitVideoBounds(mygo.Rectangle{Width: minWindowWidth}, area, frameW, frameH, 0, ratio, false)
		w.setAspectWindowMinimum(win, min(minimum.Width, current.Width, bounds.Width), min(minimum.Height, current.Height, bounds.Height))
		w.applyAspectWindowBounds(win, current, bounds)
		applied := win.Bounds()
		w.setAspectWindowMinimum(win, min(minimum.Width, applied.Width), min(minimum.Height, applied.Height))
		return
	}
	w.applyAspectWindowBounds(win, current, bounds)
}

func (w *MainWindow) scaleVideoWindow(scale float64) {
	w.resizeVideoWindow(func(_, _ int) float64 { return scale })
}

func (w *MainWindow) restoreVideoWindowSize() {
	w.resizeVideoWindow(func(videoWidth, stageWidth int) float64 {
		return float64(videoWidth) / float64(stageWidth)
	})
}

func (w *MainWindow) resizeVideoWindow(scale func(videoWidth, stageWidth int) float64) {
	w.dispatch(func() {
		a := &w.aspect
		win := a.hostWin
		if !w.canChangeAspectWindow(win) {
			return
		}
		bounds := win.Bounds()
		frameW, frameH := aspectWindowFrameInsets(win)
		snap := w.snapSig.Peek()
		videoWidth, _ := snap.VideoDisplaySize()
		factor := scale(videoWidth, bounds.Width-frameW-a.sidebarWidth)
		if factor <= 0 || math.IsNaN(factor) || math.IsInf(factor, 0) {
			return
		}
		ratio := playbackAspect(snap, w.cfg.Bool(config.KeyLockViewportToVideoSize), false)
		origin := bounds
		if w.pinch.resizing {
			if w.pinch.startBounds.Width == 0 {
				w.pinch.startBounds = bounds
			}
			origin, factor = w.pinch.startBounds, w.pinch.scale
		}
		target, appliedScale := scaledVideoBounds(origin, displayWorkArea(origin), frameW, frameH, a.sidebarWidth, ratio, factor)
		if w.pinch.resizing {
			w.pinch.scale = appliedScale
		}
		if target == bounds {
			return
		}
		a.applying = true
		defer func() { a.applying = false }()
		w.applyAspectWindowBounds(win, bounds, target)
	})
}

func scaledVideoBounds(bounds, area mygo.Rectangle, frameW, frameH, sidebar int, ratio, scale float64) (mygo.Rectangle, float64) {
	fixedW := frameW + sidebar
	minW := minWindowWidth
	if sidebar > 0 {
		minW = max(minW, sidebar+minVideoStageWidth)
	}
	videoW, videoH := float64(max(1, bounds.Width-fixedW)), float64(max(1, bounds.Height-frameH))
	if ratio > 0 {
		videoH = videoW / ratio
	}
	minScale := max(float64(minW-fixedW)/videoW, float64(minWindowHeight-frameH)/videoH)
	maxScale := math.Inf(1)
	if area.Width > fixedW && area.Height > frameH {
		maxScale = min(float64(area.Width-fixedW)/videoW, float64(area.Height-frameH)/videoH)
	}
	scale = min(maxScale, max(minScale, scale))
	width := fixedW + int(math.Round(videoW*scale))
	height := frameH + int(math.Round(videoH*scale))
	x, y := bounds.X+(bounds.Width-width)/2, bounds.Y+(bounds.Height-height)/2
	if area.Width >= width && area.Height >= height {
		x = max(area.X, min(x, area.X+area.Width-width))
		y = max(area.Y, min(y, area.Y+area.Height-height))
	}
	return mygo.Rectangle{X: x, Y: y, Width: width, Height: height}, scale
}

func displayWorkArea(bounds mygo.Rectangle) mygo.Rectangle {
	display := mygo.Screen.DisplayNearestPoint(mygo.Point{
		X: bounds.X + bounds.Width/2,
		Y: bounds.Y + bounds.Height/2,
	})
	if display.WorkArea.Width > 0 && display.WorkArea.Height > 0 {
		return display.WorkArea
	}
	return display.Bounds
}

func fitVideoBounds(bounds, area mygo.Rectangle, frameW, frameH, barHeight int, ratio float64, center bool) mygo.Rectangle {
	extraH := frameH + barHeight
	width, height := platform.ComputeAspectLockedSize(0, 0, bounds.Width-frameW, 0,
		minWindowWidth-frameW, minWindowHeight-extraH, ratio)
	maxW, maxH := area.Width-frameW, area.Height-extraH
	if maxW > 0 && maxH > 0 && (width > maxW || height > maxH) {
		// When an extreme aspect cannot fit both constraints, prioritize fitting
		// the display and preserving the picture.
		if float64(maxW)/ratio <= float64(maxH) {
			width, height = platform.ComputeAspectLockedSize(0, 0, maxW, 0, 1, 1, ratio)
		} else {
			width, height = platform.ComputeAspectLockedSize(0, 0, 0, maxH, 1, 1, ratio)
		}
	}
	bounds.Width, bounds.Height = width+frameW, height+extraH
	if area.Width > 0 && area.Height > 0 {
		if center {
			bounds.X = area.X + (area.Width-bounds.Width)/2
			bounds.Y = area.Y + (area.Height-bounds.Height)/2
		}
		bounds.X = max(area.X, min(bounds.X, area.X+area.Width-bounds.Width))
		bounds.Y = max(area.Y, min(bounds.Y, area.Y+area.Height-bounds.Height))
	}
	return bounds
}

// SidebarToggleState records the frames before and after a sidebar expansion.
type SidebarToggleState struct {
	before, opened mygo.Rectangle
	edited         bool
}

func (s *SidebarToggleState) observe(bounds mygo.Rectangle) {
	if s.before.Width > 0 && bounds != s.opened {
		s.edited = true
	}
}

// PlanSidebarToggleFrame plans a sidebar transition in window DIPs. The ratio
// is for the video inside the window frame and is zero when aspect lock is off.
func PlanSidebarToggleFrame(bounds, area mygo.Rectangle, frameW, frameH, prevSidebar, sidebar int, ratio float64, fullscreen bool, saved SidebarToggleState) (mygo.Rectangle, SidebarToggleState) {
	if (prevSidebar > 0) == (sidebar > 0) {
		return bounds, saved
	}
	if fullscreen {
		return bounds, SidebarToggleState{}
	}

	target := bounds
	hasWorkArea := area.Width > 0 && area.Height > 0
	if sidebar > 0 {
		target.Width += sidebar
		if hasWorkArea {
			if target.Width <= area.Width {
				target.X = min(bounds.X, area.X+area.Width-target.Width)
			} else {
				target.X, target.Width = area.X, area.Width
				if ratio > 0 {
					videoW := max(1, target.Width-frameW-sidebar)
					height := frameH + int(math.Round(float64(videoW)/ratio))
					if height < bounds.Height {
						target.Height = min(area.Height, max(minWindowHeight, height))
						target.Y = area.Y + (area.Height-target.Height)/2
					}
				}
			}
		}
		return target, SidebarToggleState{before: bounds, opened: target}
	}

	if saved.before.Width > 0 && !saved.edited && bounds == saved.opened {
		return saved.before, SidebarToggleState{}
	}
	target.Width = max(minWindowWidth, bounds.Width-prevSidebar)
	if ratio > 0 {
		target = fitVideoBounds(target, area, frameW, frameH, 0, ratio, false)
	} else if hasWorkArea {
		target.Width, target.Height = min(target.Width, area.Width), min(target.Height, area.Height)
		target.X = max(area.X, min(target.X, area.X+area.Width-target.Width))
		target.Y = max(area.Y, min(target.Y, area.Y+area.Height-target.Height))
	}
	return target, SidebarToggleState{}
}
