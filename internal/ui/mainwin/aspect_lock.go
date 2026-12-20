package mainwin

import (
	"math"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/platform"
	"github.com/nexmoe/BeePlayer/internal/player"
	"github.com/nexmoe/BeePlayer/internal/ui/sidebar"
)

const minVideoStageWidth = 240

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
	ApplyBounds(r mygo.Rectangle)
	WorkArea(bounds mygo.Rectangle) mygo.Rectangle
}

type mygoAspectWindow struct {
	win *mygo.Window
	pos *platform.WindowPositioner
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
func (m *mygoAspectWindow) WorkArea(b mygo.Rectangle) mygo.Rectangle {
	return displayWorkArea(b)
}

type sidebarCoordinatorHost interface {
	SetTransitionCoordinator(sidebar.TransitionCoordinator)
}

var _ sidebar.TransitionCoordinator = (*MainWindow)(nil)

// windowAspect is owned by the UI thread.
type windowAspect struct {
	lock                   *platform.AspectLock
	hostWin                aspectWindow
	suspended, applying    bool
	ratio                  float64
	sidebarWidth           int
	sidebarExpanded        bool
	sidebarRestore         SidebarToggleState
	resizeFrame            mygo.Rectangle
	minWidth, minHeight    int
	lastVideoW, lastVideoH int
	lastURL, lockedURL     string
	resizedForVideo        bool
}

func playbackAspect(snap player.Snapshot, enabled, fullscreen bool) float64 {
	if !enabled || fullscreen || snap.IsAudioOnly == model.MediaIsAudio ||
		(snap.State != model.StatePlaying && snap.State != model.StatePaused) {
		return 0
	}
	w, h := snap.VideoDisplaySize()
	if w <= 0 || h <= 0 {
		return 0
	}
	return float64(w) / float64(h)
}

// effectiveWindowAspectLock computes the native window content aspect ratio constraint and
// minimum window width for the current playback and docked right-sidebar state:
//   - Sidebar closed (sidebarWidth <= 0): lock window content aspect ratio to video's effective aspect.
//   - Sidebar open (sidebarWidth > 0): the resize callback locks the video stage
//     because the native constraint cannot account for the fixed sidebar width.
func effectiveWindowAspectLock(snap player.Snapshot, enabled, fullscreen bool, sidebarWidth int) (ratio float64, minW int) {
	if sidebarWidth > 0 {
		return 0, max(minWindowWidth, sidebarWidth+minVideoStageWidth)
	}
	return playbackAspect(snap, enabled, fullscreen), minWindowWidth
}

func (w *MainWindow) bindAspectLock(win *mygo.Window) {
	w.dispatch(func() {
		a := &w.aspect
		a.lock = platform.NewAspectLock(win)
		a.hostWin = &mygoAspectWindow{win: win, pos: w.positioner}
		a.minWidth, a.minHeight = minWindowWidth, minWindowHeight

		stopEntry := platform.OnAspectLockFullScreenEntry(win, w.suspendAspectLock)
		offPreference := w.cfg.Subscribe(config.KeyLockViewportToVideoSize, func(config.Key, any) {
			w.dispatch(w.syncAspectLock)
		})
		win.OnClosed(func() {
			stopEntry()
			offPreference()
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
		win.OnResize(func() { w.handleWindowResize(win) })
		win.OnMove(func() {
			if w.canAdjustWindow(win) {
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
	if w.aspect.lock != nil {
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

func (w *MainWindow) canAdjustWindow(win *mygo.Window) bool {
	a := &w.aspect
	return a.lock != nil && !a.applying && !a.suspended && win != nil && !win.IsDestroyed() &&
		!win.IsFullScreen() && !win.IsMinimized() && !win.IsMaximized()
}

func (w *MainWindow) canAdjustAspectWindow(win aspectWindow) bool {
	a := &w.aspect
	if win == nil || win.IsDestroyed() || a.applying || a.suspended {
		return false
	}
	if _, isNative := win.(*mygoAspectWindow); isNative && a.lock == nil {
		return false
	}
	return !win.IsFullScreen() && !win.IsMinimized() && !win.IsMaximized()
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

func (w *MainWindow) applyAspectWindowBounds(win aspectWindow, current, target mygo.Rectangle, frameW, frameH int) {
	a := &w.aspect
	a.resizeFrame = target
	if a.lock != nil {
		a.lock.ResetSize(target.Width-frameW, target.Height-frameH)
	}
	if target != current {
		win.ApplyBounds(target)
	}
}

func (w *MainWindow) applySidebarOpenFrame(
	win aspectWindow,
	bounds, target mygo.Rectangle,
	saved SidebarToggleState,
	frameW, frameH, width int,
	snap player.Snapshot,
) mygo.Rectangle {
	a := &w.aspect
	a.applying = true
	defer func() { a.applying = false }()

	if a.ratio != 0 {
		a.ratio = 0
		if a.lock != nil {
			a.lock.Set(0, 0)
		}
	}

	_, minW := effectiveWindowAspectLock(snap, false, false, width)
	minH := minWindowHeight
	// Lower the previous mode's minimum before applying the new frame. Install
	// any larger minimum afterward so it cannot resize or move the window first.
	w.setAspectWindowMinimum(win, min(minW, bounds.Width, target.Width), min(minH, bounds.Height, target.Height))
	w.applyAspectWindowBounds(win, bounds, target, frameW, frameH)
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

	if a.ratio != 0 {
		a.ratio = 0
		if a.lock != nil {
			a.lock.Set(0, 0)
		}
	}

	_, minW := effectiveWindowAspectLock(snap, false, false, 0)
	minH := minWindowHeight
	if ratio > 0 {
		minimum := fitVideoBounds(mygo.Rectangle{Width: minWindowWidth}, area, frameW, frameH, 0, ratio, false)
		minW, minH = minimum.Width, minimum.Height
	}
	w.setAspectWindowMinimum(win, min(minW, bounds.Width, target.Width), min(minH, bounds.Height, target.Height))
	w.applyAspectWindowBounds(win, bounds, target, frameW, frameH)
	applied := win.Bounds()
	a.resizeFrame = applied
	a.sidebarRestore = saved
	w.setAspectWindowMinimum(win, min(minW, applied.Width), min(minH, applied.Height))
	a.ratio, a.lockedURL = ratio, snap.CurrentURL
	if a.lock != nil {
		a.lock.Set(ratio, 0)
	}
	if playbackAspect(snap, true, false) > 0 {
		// The close frame already resolved resizing for this video.
		a.resizedForVideo = true
		a.lastVideoW, a.lastVideoH = snap.VideoDisplaySize()
		a.lastURL = snap.CurrentURL
	}
}

// PrepareSidebarOpen expands the native window BEFORE revealing the sidebar slot
// when the display has enough room (Case A: winW + S <= workW), keeping the Video
// Stage at its exact pre-open pixel width across every frame.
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
		return sidebar.TransitionPlan{
			WindowExpanded:     false,
			TargetSidebarWidth: preferred,
		}
	}

	bounds := win.Bounds()
	frameW, frameH := aspectWindowFrameInsets(win)
	contentW := max(1, bounds.Width-frameW)

	if !w.canAdjustAspectWindow(win) {
		a.sidebarRestore = SidebarToggleState{}
		a.sidebarExpanded = false
		targetW := dockedSidebarWidth(preferred, contentW)
		a.sidebarWidth = targetW
		w.syncAspectLock()
		return sidebar.TransitionPlan{
			WindowExpanded:     false,
			TargetSidebarWidth: float32(targetW),
		}
	}

	area := win.WorkArea(bounds)
	workContentW := 0
	if area.Width > 0 {
		workContentW = max(1, area.Width-frameW)
	}
	sidebarW := openingSidebarWidth(preferred, contentW, workContentW)
	snap := w.snapSig.Peek()
	ratio := playbackAspect(snap, w.cfg.Bool(config.KeyLockViewportToVideoSize), false)
	target, saved := PlanSidebarToggleFrame(bounds, area, frameW, frameH, 0, sidebarW, ratio, false, a.sidebarRestore)

	fullExpand := target.Width-bounds.Width >= sidebarW && target.Height == bounds.Height
	a.sidebarWidth = sidebarW
	a.sidebarExpanded = target != bounds

	applied := w.applySidebarOpenFrame(win, bounds, target, saved, frameW, frameH, sidebarW, snap)
	if fullExpand && applied.Width > bounds.Width && applied.Width-bounds.Width < sidebarW {
		// Native window manager synchronously clamped below requested expansion -> Case B.
		fullExpand = false
	}

	if fullExpand {
		return sidebar.TransitionPlan{
			WindowExpanded:     true,
			TargetSidebarWidth: float32(sidebarW),
			PreOpenVideoWidth:  float32(contentW),
		}
	}
	return sidebar.TransitionPlan{
		WindowExpanded:     false,
		TargetSidebarWidth: float32(sidebarW),
	}
}

// PrepareSidebarClose reports whether closing the sidebar will shrink or restore
// the host window bounds so the sidebar keeps its layout slot steady during its
// close transition and avoids compressing the Video Stage mid-close.
func (w *MainWindow) PrepareSidebarClose() bool {
	a := &w.aspect
	win := a.hostWin
	if win == nil || win.IsDestroyed() || a.sidebarWidth <= 0 || !w.canAdjustAspectWindow(win) {
		return false
	}
	bounds := win.Bounds()
	area := win.WorkArea(bounds)
	frameW, frameH := aspectWindowFrameInsets(win)
	snap := w.snapSig.Peek()
	ratio := playbackAspect(snap, w.cfg.Bool(config.KeyLockViewportToVideoSize), false)
	target, _ := PlanSidebarToggleFrame(bounds, area, frameW, frameH, a.sidebarWidth, 0, ratio, false, a.sidebarRestore)
	return target.Width < bounds.Width || target.Height != bounds.Height
}

// CancelSidebarClose keeps the window expanded when the user interrupts a close animation.
func (w *MainWindow) CancelSidebarClose() {}

// FinishSidebarClose shrinks/restores the native window atomically after the
// sidebar's close transition settles.
func (w *MainWindow) FinishSidebarClose() {
	a := &w.aspect
	prev := a.sidebarWidth
	win := a.hostWin
	a.sidebarWidth = 0
	a.sidebarExpanded = false
	if prev <= 0 || a.applying || win == nil || win.IsDestroyed() {
		return
	}
	if !w.canAdjustAspectWindow(win) {
		a.sidebarRestore = SidebarToggleState{}
		w.syncAspectLock()
		return
	}

	bounds := win.Bounds()
	area := win.WorkArea(bounds)
	frameW, frameH := aspectWindowFrameInsets(win)
	snap := w.snapSig.Peek()
	ratio := playbackAspect(snap, w.cfg.Bool(config.KeyLockViewportToVideoSize), false)
	target, saved := PlanSidebarToggleFrame(bounds, area, frameW, frameH, prev, 0, ratio, false, a.sidebarRestore)
	w.applySidebarCloseFrame(win, bounds, area, target, saved, frameW, frameH, ratio, snap)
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
	if win == nil {
		if native := w.Window(); native != nil && !native.IsDestroyed() {
			win = &mygoAspectWindow{win: native, pos: w.positioner}
		}
	}
	if width == prev || a.applying || win == nil || win.IsDestroyed() {
		return
	}
	a.sidebarWidth = width
	if (prev > 0) == (width > 0) {
		w.syncAspectLock()
		return
	}
	if !w.canAdjustAspectWindow(win) {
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
		w.applySidebarOpenFrame(win, bounds, target, saved, frameW, frameH, width, snap)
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

func (w *MainWindow) setAspectMinimum(win *mygo.Window, width, height int) {
	a := &w.aspect
	if a.minWidth != width || a.minHeight != height {
		a.minWidth, a.minHeight = width, height
		win.SetMinimumSize(width, height)
	}
}

func (w *MainWindow) applyAspectBounds(win *mygo.Window, current, target mygo.Rectangle, frameW, frameH int) {
	a := &w.aspect
	a.resizeFrame = target
	if a.lock != nil {
		a.lock.ResetSize(target.Width-frameW, target.Height-frameH)
	}
	if target != current {
		w.positioner.ApplyBounds(win, target)
	}
}

func (w *MainWindow) handleWindowResize(win *mygo.Window) {
	if !w.canAdjustWindow(win) {
		return
	}
	a := &w.aspect
	bounds := win.Bounds()
	a.sidebarRestore.observe(bounds)
	prev := a.resizeFrame
	if bounds.Width == prev.Width && bounds.Height == prev.Height {
		return
	}
	if a.sidebarWidth == 0 {
		a.lock.Resize(a.minWidth, a.minHeight)
		return
	}
	a.resizeFrame = bounds
	ratio := playbackAspect(w.snapSig.Peek(), w.cfg.Bool(config.KeyLockViewportToVideoSize), false)
	if ratio == 0 {
		return
	}
	frameW, frameH := windowFrameInsets(win)
	target := fitSidebarResize(prev, bounds, frameW, frameH, a.sidebarWidth, w.preferredSidebarWidth(), a.minWidth, a.minHeight, ratio)
	a.applying = true
	defer func() { a.applying = false }()
	w.applyAspectBounds(win, bounds, target, frameW, frameH)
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
	if bounds.Width >= minW && bounds.Height >= minH &&
		(videoW == int(math.Round(float64(videoH)*ratio)) || videoH == int(math.Round(float64(videoW)/ratio))) {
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
	win := w.Window()
	if a.lock == nil || a.applying || win == nil || win.IsDestroyed() {
		return
	}
	snap := w.snapSig.Peek()
	full := a.suspended || win.IsFullScreen()
	sidebarW := a.sidebarWidth
	ratio, baseMinW := effectiveWindowAspectLock(snap, w.cfg.Bool(config.KeyLockViewportToVideoSize), full, sidebarW)

	if ratio == 0 && a.ratio != 0 {
		a.ratio = 0
		a.lock.Set(0, 0)
	}
	if full || win.IsMinimized() || win.IsMaximized() {
		return
	}
	if sidebarW > 0 {
		bounds := win.Bounds()
		w.setAspectMinimum(win, min(baseMinW, bounds.Width), min(minWindowHeight, bounds.Height))
		return
	}
	if ratio == 0 {
		bounds := win.Bounds()
		w.setAspectMinimum(win, min(minWindowWidth, bounds.Width), min(minWindowHeight, bounds.Height))
	}

	videoW, videoH := snap.VideoDisplaySize()
	if playbackAspect(snap, true, false) == 0 {
		a.lastVideoW, a.lastVideoH, a.lastURL = 0, 0, ""
		return
	}

	timing := readEnum[config.ResizeWindowTiming](w.cfg, config.KeyResizeWindowTiming, config.ResizeWindowTimingOnlyWhenOpen)
	auto := w.cfg.String(config.KeyInitialWindowSizePosition) == "" &&
		((timing == config.ResizeWindowTimingOnlyWhenOpen && !a.resizedForVideo) ||
			(timing == config.ResizeWindowTimingAlways &&
				(videoW != a.lastVideoW || videoH != a.lastVideoH || snap.CurrentURL != a.lastURL)))
	changed := ratio > 0 && (ratio != a.ratio || snap.CurrentURL != a.lockedURL)

	if !auto && !changed {
		return
	}
	a.applying = true
	defer func() { a.applying = false }()

	current := win.Bounds()
	bounds := current
	area := displayWorkArea(bounds)
	frameW, frameH := windowFrameInsets(win)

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
	if changed {
		a.ratio, a.lockedURL = ratio, snap.CurrentURL
		a.lock.Set(ratio, 0)
		// Give the window manager a minimum that preserves the video ratio.
		minimum := fitVideoBounds(mygo.Rectangle{Width: minWindowWidth}, area, frameW, frameH, 0, ratio, false)
		a.minWidth, a.minHeight = minimum.Width, minimum.Height
		win.SetMinimumSize(a.minWidth, a.minHeight)
	}
	w.applyAspectBounds(win, current, bounds, frameW, frameH)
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
		win := w.Window()
		if win == nil || win.IsDestroyed() || win.IsFullScreen() || win.IsMinimized() || win.IsMaximized() {
			return
		}
		bounds := win.Bounds()
		a := &w.aspect
		frameW, frameH := windowFrameInsets(win)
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
		w.applyAspectBounds(win, bounds, target, frameW, frameH)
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

func windowFrameInsets(win *mygo.Window) (int, int) {
	w, h := win.Size()
	cw, ch := win.ContentSize()
	return max(0, w-cw), max(0, h-ch)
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
