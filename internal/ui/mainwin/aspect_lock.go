package mainwin

import (
	"math"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/platform"
	"github.com/nexmoe/BeePlayer/internal/player"
)

const minVideoStageWidth = 240

// windowAspect is owned by the UI thread.
type windowAspect struct {
	lock                   *platform.AspectLock
	suspended, applying    bool
	ratio                  float64
	sidebarWidth           int
	wasSidebarOpen         bool
	minWidth, minHeight    int
	lastVideoW, lastVideoH int
	lastURL, lockedURL     string
	lockedVideoRatio       float64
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
//   - Sidebar open (sidebarWidth > 0): suspend native contentAspectRatio lock so opening/resizing
//     the docked right sidebar never jumps the window or fights the fixed-width sidebar, while
//     ensuring the window stays at least sidebarWidth + minVideoStageWidth wide.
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
		win.OnResize(func() {
			if a.lock != nil && !a.applying {
				a.lock.Resize(a.minWidth, a.minHeight)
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

// trackDockedSidebar observes the live docked right sidebar width (windowWidth - stageWidth)
// so aspect locking smoothly suspends while the sidebar is open and re-engages without jumping
// the window when the sidebar closes.
func (w *MainWindow) trackDockedSidebar(c *ui.Context, stageSize ui.Reader[ui.Size]) {
	winSize := c.Size()
	ui.Watch(func() int {
		ww := winSize.Get().Width
		sw := stageSize.Get().Width
		if ww <= 0 || sw <= 0 {
			return 0
		}
		diff := int(math.Round(float64(ww - sw)))
		if diff <= 1 {
			return 0
		}
		return diff
	}, func(width, _ int) {
		c.Post(func() {
			if w.aspect.sidebarWidth != width {
				w.aspect.sidebarWidth = width
				w.syncAspectLock()
			}
		})
	})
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

	// When the docked right sidebar is open, suspend native contentAspectRatio without
	// jumping the window size, and keep a sensible minimum window width for the split view.
	if sidebarW > 0 {
		a.wasSidebarOpen = true
		if a.ratio != 0 {
			a.ratio = 0
			a.lock.Set(0, 0)
		}
		if a.minWidth != baseMinW || a.minHeight != minWindowHeight {
			a.minWidth, a.minHeight = baseMinW, minWindowHeight
			win.SetMinimumSize(a.minWidth, a.minHeight)
		}
		return
	}

	if ratio == 0 && a.ratio != 0 {
		a.ratio = 0
		a.lock.Set(0, 0)
		a.minWidth, a.minHeight = minWindowWidth, minWindowHeight
		win.SetMinimumSize(a.minWidth, a.minHeight)
	}
	if full || win.IsMinimized() || win.IsMaximized() {
		return
	}

	videoW, videoH := snap.VideoDisplaySize()
	if playbackAspect(snap, true, false) == 0 {
		a.lastVideoW, a.lastVideoH, a.lastURL = 0, 0, ""
		a.wasSidebarOpen = false
		return
	}

	timing := readEnum[config.ResizeWindowTiming](w.cfg, config.KeyResizeWindowTiming, config.ResizeWindowTimingOnlyWhenOpen)
	auto := w.cfg.String(config.KeyInitialWindowSizePosition) == "" &&
		((timing == config.ResizeWindowTimingOnlyWhenOpen && !a.resizedForVideo) ||
			(timing == config.ResizeWindowTimingAlways &&
				(videoW != a.lastVideoW || videoH != a.lastVideoH || snap.CurrentURL != a.lastURL)))
	videoChanged := ratio > 0 && (ratio != a.lockedVideoRatio || snap.CurrentURL != a.lockedURL)
	reengageOnly := ratio > 0 && a.ratio == 0 && a.wasSidebarOpen && !auto && !videoChanged
	changed := ratio > 0 && (ratio != a.ratio || snap.CurrentURL != a.lockedURL)
	a.wasSidebarOpen = false

	if !auto && !changed {
		return
	}
	a.applying = true
	defer func() { a.applying = false }()

	bounds := win.Bounds()
	area := displayWorkArea(bounds)
	frameW, frameH := windowFrameInsets(win)

	// Re-engaging lock after closing the docked right sidebar should NOT abruptly jump/resize
	// the window; simply restore the native constraint for future manual resizes.
	if reengageOnly {
		a.ratio, a.lockedVideoRatio, a.lockedURL = ratio, ratio, snap.CurrentURL
		a.lock.Set(ratio, 0)
		minimum := fitVideoBounds(mygo.Rectangle{Width: minWindowWidth}, area, frameW, frameH, 0, ratio, false)
		a.minWidth, a.minHeight = minimum.Width, minimum.Height
		win.SetMinimumSize(a.minWidth, a.minHeight)
		a.lock.ResetSize(bounds.Width-frameW, bounds.Height-frameH)
		return
	}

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
		a.ratio, a.lockedVideoRatio, a.lockedURL = ratio, ratio, snap.CurrentURL
		a.lock.Set(ratio, 0)
		// Give the window manager a minimum that preserves the video ratio.
		minimum := fitVideoBounds(mygo.Rectangle{Width: minWindowWidth}, area, frameW, frameH, 0, ratio, false)
		a.minWidth, a.minHeight = minimum.Width, minimum.Height
		win.SetMinimumSize(a.minWidth, a.minHeight)
	}
	a.lock.ResetSize(bounds.Width-frameW, bounds.Height-frameH)
	if bounds != win.Bounds() {
		w.positioner.ApplyBounds(win, bounds)
	}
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
		if a.lock != nil {
			a.lock.ResetSize(target.Width-frameW, target.Height-frameH)
		}
		a.applying = true
		defer func() { a.applying = false }()
		w.positioner.ApplyBounds(win, target)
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
	display := mygo.Screen.DisplayMatching(bounds)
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
