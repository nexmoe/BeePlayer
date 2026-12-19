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

// windowAspect is owned by the UI thread.
type windowAspect struct {
	lock                   *platform.AspectLock
	suspended, applying    bool
	ratio                  float64
	barHeight, lockedBar   int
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

// Measure the actual docked bar so compact mode and layout changes use the
// same height as the video renderer.
func (w *MainWindow) trackOutsideBar(c *ui.Context, video ui.Element) {
	columnSize, videoSize := c.Size(), video.Size()
	ui.Watch(func() int {
		if !w.isBottomOutside() {
			return 0
		}
		return max(0, int(math.Round(float64(columnSize.Get().Height-videoSize.Get().Height))))
	}, func(height, _ int) {
		c.Post(func() {
			w.aspect.barHeight = height
			w.syncAspectLock()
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
	ratio := playbackAspect(snap, w.cfg.Bool(config.KeyLockViewportToVideoSize), full)
	barHeight := 0
	if w.isBottomOutside() {
		barHeight = a.barHeight
		if ratio > 0 && barHeight == 0 {
			return // wait for the docked layout's first measurement
		}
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
		return
	}

	timing := readEnum[config.ResizeWindowTiming](w.cfg, config.KeyResizeWindowTiming, config.ResizeWindowTimingOnlyWhenOpen)
	auto := w.cfg.String(config.KeyInitialWindowSizePosition) == "" &&
		((timing == config.ResizeWindowTimingOnlyWhenOpen && !a.resizedForVideo) ||
			(timing == config.ResizeWindowTimingAlways &&
				(videoW != a.lastVideoW || videoH != a.lastVideoH || snap.CurrentURL != a.lastURL)))
	changed := ratio > 0 && (ratio != a.ratio || barHeight != a.lockedBar || snap.CurrentURL != a.lockedURL)
	if !auto && !changed {
		return
	}
	a.applying = true
	defer func() { a.applying = false }()

	bounds := win.Bounds()
	area := displayWorkArea(bounds)
	frameW, frameH := windowFrameInsets(win)
	if auto {
		opt := readEnum[config.ResizeWindowOption](w.cfg, config.KeyResizeWindowOption, config.ResizeWindowOptionVideoSize10)
		videoArea := area
		videoArea.Width, videoArea.Height = area.Width-frameW, area.Height-frameH-barHeight
		if target, ok := ComputeInitialVideoBounds(videoW, videoH, videoArea, opt); ok {
			bounds.Width, bounds.Height = target.Width+frameW, target.Height+frameH+barHeight
		}
		a.resizedForVideo = true
		a.lastVideoW, a.lastVideoH, a.lastURL = videoW, videoH, snap.CurrentURL
	}

	videoRatio := float64(videoW) / float64(videoH)
	bounds = fitVideoBounds(bounds, area, frameW, frameH, barHeight, videoRatio, auto)
	if changed {
		a.ratio, a.lockedBar, a.lockedURL = ratio, barHeight, snap.CurrentURL
		a.lock.Set(ratio, barHeight)
		// Give the window manager a minimum that preserves the video ratio.
		minimum := fitVideoBounds(mygo.Rectangle{Width: minWindowWidth}, area, frameW, frameH, barHeight, ratio, false)
		a.minWidth, a.minHeight = minimum.Width, minimum.Height
		win.SetMinimumSize(a.minWidth, a.minHeight)
	}
	a.lock.ResetSize(bounds.Width-frameW, bounds.Height-frameH)
	if bounds != win.Bounds() {
		w.positioner.ApplyBounds(win, bounds)
	}
}

func (w *MainWindow) scaleVideoWindow(scale float64) {
	w.dispatch(func() {
		win := w.Window()
		if win == nil || win.IsDestroyed() || win.IsFullScreen() || scale <= 0 {
			return
		}
		bounds := win.Bounds()
		a := &w.aspect
		if a.ratio == 0 {
			win.SetSize(max(minWindowWidth, int(float64(bounds.Width)*scale)), max(minWindowHeight, int(float64(bounds.Height)*scale)))
			return
		}
		frameW, frameH := windowFrameInsets(win)
		bounds.Width = frameW + int(math.Round(float64(bounds.Width-frameW)*scale))
		bounds = fitVideoBounds(bounds, displayWorkArea(win.Bounds()), frameW, frameH, a.lockedBar, a.ratio, false)
		a.lock.ResetSize(bounds.Width-frameW, bounds.Height-frameH)
		w.positioner.ApplyBounds(win, bounds)
	})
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
