// Package mainwin implements BeePlayer's 1:1 IINA-faithful main player window.
package mainwin

import (
	"math"
	"path/filepath"
	"runtime"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/platform"
	"github.com/nexmoe/BeePlayer/internal/player"
	appuib "github.com/nexmoe/BeePlayer/internal/ui"
	"github.com/nexmoe/BeePlayer/internal/ui/components"
	"github.com/nexmoe/BeePlayer/internal/ui/theme"
)

const (
	defaultWindowWidth  = 800
	defaultWindowHeight = 450
	minWindowWidth      = 320
	minWindowHeight     = 200
)

// ComputeInitialVideoBounds computes a centered, aspect-preserving window rectangle
// for a video of size videoW×videoH inside workArea, clamped to ~75% of workArea
// (or 100% for ResizeWindowOptionFitScreen) matching real IINA's clean proportions.
func ComputeInitialVideoBounds(videoW, videoH int, workArea mygo.Rectangle, option config.ResizeWindowOption) (mygo.Rectangle, bool) {
	if videoW <= 0 || videoH <= 0 {
		return mygo.Rectangle{}, false
	}
	aspect := float64(videoW) / float64(videoH)
	if aspect <= 0 || math.IsNaN(aspect) || math.IsInf(aspect, 0) {
		return mygo.Rectangle{}, false
	}

	targetW := float64(videoW)
	targetH := float64(videoH)
	clampFrac := 0.75

	switch option {
	case config.ResizeWindowOptionFitScreen:
		clampFrac = 1.0
		if workArea.Width > 0 && workArea.Height > 0 {
			targetW = float64(workArea.Width)
			targetH = targetW / aspect
		}
	case config.ResizeWindowOptionVideoSize05:
		targetW *= 0.5
		targetH *= 0.5
	case config.ResizeWindowOptionVideoSize15:
		targetW *= 1.5
		targetH *= 1.5
	case config.ResizeWindowOptionVideoSize20:
		targetW *= 2.0
		targetH *= 2.0
	default: // ResizeWindowOptionVideoSize10
	}

	maxW := float64(defaultWindowWidth)
	maxH := float64(defaultWindowHeight)
	if workArea.Width > 0 && workArea.Height > 0 {
		maxW = max(float64(minWindowWidth), float64(workArea.Width)*clampFrac)
		maxH = max(float64(minWindowHeight), float64(workArea.Height)*clampFrac)
	}

	// Clamp down to maxW×maxH while preserving exact aspect ratio.
	if targetW > maxW || targetH > maxH {
		scale := min(maxW/targetW, maxH/targetH)
		targetW *= scale
		targetH *= scale
	}

	// Ensure at least minWindowWidth/minWindowHeight while keeping aspect ratio.
	if targetW < minWindowWidth {
		targetW = minWindowWidth
		targetH = targetW / aspect
	}
	if targetH < minWindowHeight {
		targetH = minWindowHeight
		targetW = targetH * aspect
	}
	// Re-clamp inside workArea if minimum bump exceeded bounds.
	if workArea.Width > 0 && workArea.Height > 0 && (targetW > float64(workArea.Width) || targetH > float64(workArea.Height)) {
		scale := min(float64(workArea.Width)/targetW, float64(workArea.Height)/targetH)
		targetW *= scale
		targetH *= scale
	}

	w := max(minWindowWidth, int(math.Round(targetW)))
	h := max(minWindowHeight, int(math.Round(targetH)))
	x, y := 0, 0
	if workArea.Width > 0 && workArea.Height > 0 {
		x = workArea.X + (workArea.Width-w)/2
		y = workArea.Y + (workArea.Height-h)/2
	}
	return mygo.Rectangle{X: x, Y: y, Width: w, Height: h}, true
}

// MainWindow is BeePlayer's 1:1 IINA MainWindowController equivalent built with MyGo native UI.
type MainWindow struct {
	core       *player.Core
	cfg        *config.Store
	sidebars   appuib.SidebarHost
	actions    appuib.AppActions
	positioner *platform.WindowPositioner
	pip        platform.PIPController
	extras     platform.PlatformExtras

	mu              sync.Mutex
	win             *mygo.Window
	blackouts       []*mygo.Window
	unsubs          []func()
	viewCtx         *ui.Context
	closed          atomic.Bool
	fadeCancel      func()
	osdCancel       func()
	resizedForVideo bool
	lastVideoW      int
	lastVideoH      int

	// Platform flag (defaults to runtime.GOOS, overridable in tests)
	goos string

	// Reactive playback state
	snapSig *ui.Signal[player.Snapshot]

	// Reactive preference signals
	themePrefSig       *ui.Signal[config.Theme]
	liquidGlassOSCSig  *ui.Signal[bool]
	liquidGlassOSDSig  *ui.Signal[bool]
	liquidGlassSideSig *ui.Signal[bool]
	compactUISig       *ui.Signal[bool]
	oscPosSig          *ui.Signal[config.OSCPosition]
	toolbarBtnsSig     *ui.Signal[[]config.ToolBarButton]
	showRemainingSig   *ui.Signal[bool]
	scaleRemainingSig  *ui.Signal[bool]
	alwaysOnTopSig     *ui.Signal[bool]
	alwaysShowPinSig   *ui.Signal[bool]
	osdTimeoutSig      *ui.Signal[float64]
	osdTextSizeSig     *ui.Signal[float64]
	oscAutoHideSig     *ui.Signal[bool]
	oscTimeoutSig      *ui.Signal[float64]
	floatPosXSig       *ui.Signal[float64]
	floatPosYSig       *ui.Signal[float64]
	stickToCenterSig   *ui.Signal[bool]
	arrowActionSig     *ui.Signal[config.ArrowButtonAction]
	edgeToEdgeSig      *ui.Signal[bool]
	dockedBarsSig      *ui.Signal[bool]
	showFSInfoSig      *ui.Signal[bool]
	showThumbPeekSig   *ui.Signal[bool]
	thumbWidthSig      *ui.Signal[float64]
	showChaptersSig    *ui.Signal[bool]
	maxVolumeSig       *ui.Signal[float64]
	exactSeekSig       *ui.Signal[config.SeekOption]
	disablePlayScrSig  *ui.Signal[bool]
	disableVolScrSig   *ui.Signal[bool]
	blackOutMonSig     *ui.Signal[bool]
	liveTextEnabledSig *ui.Signal[bool]
	disableAnimSig     *ui.Signal[bool]

	// Reactive UI interaction state
	systemDarkSig     *ui.Signal[bool]
	isFullScreenSig   *ui.Signal[bool]
	isOnTopSig        *ui.Signal[bool]
	controlsVisible   *ui.Signal[bool]
	controlsHovered   *ui.Signal[bool]
	osdVisibleSig     *ui.Signal[bool]
	osdMsgSig         *ui.Signal[model.OSDMessage]
	osdPosSig         *ui.Signal[components.OSDPosition]
	peekStateSig      *ui.Signal[components.ThumbnailPeekState]
	fileDragOverSig   *ui.Signal[bool]
	rootDataDragOver  bool
	edgeDataDragOver  bool
	cropActiveSig     *ui.Signal[bool]
	cropStateSig      *ui.Signal[CropState]
	wasPausedBeforeOp bool
	scrubWasPaused    bool
	pipStatusSig      *ui.Signal[platform.PIPStatus]
}

// New creates a MainWindow controller wired to the given player core, config store,
// sidebar host, and application actions.
func New(core *player.Core, cfg *config.Store, sidebars appuib.SidebarHost, actions appuib.AppActions) *MainWindow {
	if cfg == nil {
		cfg, _ = config.OpenStore("")
	}
	extras := platform.NewPlatformExtras()

	initialSnap := player.Snapshot{Speed: 1, Volume: 100}
	if core != nil && core.Info != nil {
		initialSnap = core.Info.Snapshot()
	}

	w := &MainWindow{
		core:       core,
		cfg:        cfg,
		sidebars:   sidebars,
		actions:    actions,
		positioner: platform.NewWindowPositioner(),
		extras:     extras,
		goos:       runtime.GOOS,

		snapSig: ui.NewSignalFunc(initialSnap, nil),

		themePrefSig:       ui.NewSignal(readEnum[config.Theme](cfg, config.KeyThemeMaterial, config.ThemeDark)),
		liquidGlassOSCSig:  ui.NewSignal(cfg.Bool(config.KeyUseLiquidGlassOSC)),
		liquidGlassOSDSig:  ui.NewSignal(cfg.Bool(config.KeyUseLiquidGlassOSD)),
		liquidGlassSideSig: ui.NewSignal(cfg.Bool(config.KeyUseLiquidGlassSidebar)),
		compactUISig:       ui.NewSignal(cfg.Bool(config.KeyCompactUI)),
		oscPosSig:          ui.NewSignal(readEnum[config.OSCPosition](cfg, config.KeyOscPosition, config.OSCPositionFloating)),
		toolbarBtnsSig:     ui.NewSignalFunc(readToolbarButtons(cfg), slices.Equal),
		showRemainingSig:   ui.NewSignal(cfg.Bool(config.KeyShowRemainingTime)),
		scaleRemainingSig:  ui.NewSignal(cfg.Bool(config.KeyScaleRemainingTime)),
		alwaysOnTopSig:     ui.NewSignal(cfg.Bool(config.KeyAlwaysFloatOnTop)),
		alwaysShowPinSig:   ui.NewSignal(cfg.Bool(config.KeyAlwaysShowOnTopIcon)),
		osdTimeoutSig:      ui.NewSignal(cfg.Float(config.KeyOsdAutoHideTimeout)),
		osdTextSizeSig:     ui.NewSignal(cfg.Float(config.KeyOsdTextSize)),
		oscAutoHideSig:     ui.NewSignal(cfg.Bool(config.KeyEnableControlBarAutoHide)),
		oscTimeoutSig:      ui.NewSignal(cfg.Float(config.KeyControlBarAutoHideTimeout)),
		floatPosXSig:       ui.NewSignal(clamp01(cfg.Float(config.KeyControlBarPositionHorizontal))),
		floatPosYSig:       ui.NewSignal(clamp01(cfg.Float(config.KeyControlBarPositionVertical))),
		stickToCenterSig:   ui.NewSignal(cfg.Bool(config.KeyControlBarStickToCenter)),
		arrowActionSig:     ui.NewSignal(readEnum[config.ArrowButtonAction](cfg, config.KeyArrowButtonAction, config.ArrowButtonActionSpeed)),
		edgeToEdgeSig:      ui.NewSignal(cfg.Bool(config.KeyEdgeToEdgeVideo)),
		dockedBarsSig:      ui.NewSignal(cfg.Bool(config.KeyDockedControlBarAndTitlebar)),
		showFSInfoSig:      ui.NewSignal(cfg.Bool(config.KeyDisplayTimeAndBatteryInFullScreen)),
		showThumbPeekSig:   ui.NewSignal(cfg.Bool(config.KeyEnableThumbnailPreview)),
		thumbWidthSig:      ui.NewSignal(cfg.Float(config.KeyThumbnailWidth)),
		showChaptersSig:    ui.NewSignal(cfg.Bool(config.KeyShowChapterPos)),
		maxVolumeSig:       ui.NewSignal(float64(max(100, cfg.Int(config.KeyMaxVolume)))),
		exactSeekSig:       ui.NewSignal(readEnum[config.SeekOption](cfg, config.KeyUseExactSeek, config.SeekOptionRelative)),
		disablePlayScrSig:  ui.NewSignal(cfg.Bool(config.KeyDisablePlaySliderScrolling)),
		disableVolScrSig:   ui.NewSignal(cfg.Bool(config.KeyDisableVolumeSliderScrolling)),
		blackOutMonSig:     ui.NewSignal(cfg.Bool(config.KeyBlackOutMonitor)),
		liveTextEnabledSig: ui.NewSignal(cfg.Bool(config.KeyEnableLiveText)),
		disableAnimSig:     ui.NewSignal(cfg.Bool(config.KeyDisableAnimations)),

		systemDarkSig:   ui.NewSignal(extras.IsDarkSystemTheme()),
		isFullScreenSig: ui.NewSignal(initialSnap.IsFullScreen),
		isOnTopSig:      ui.NewSignal(initialSnap.IsOnTop || cfg.Bool(config.KeyAlwaysFloatOnTop)),
		controlsVisible: ui.NewSignal(true),
		controlsHovered: ui.NewSignal(false),
		osdVisibleSig:   ui.NewSignal(false),
		osdMsgSig:       ui.NewSignalFunc(model.OSDMessage{}, nil),
		osdPosSig:       ui.NewSignal(components.OSDTopLeft),
		peekStateSig:    ui.NewSignalFunc(components.ThumbnailPeekState{}, nil),
		fileDragOverSig: ui.NewSignal(false),
		cropActiveSig:   ui.NewSignal(false),
		cropStateSig:    ui.NewSignal(defaultCropState(initialSnap.VideoWidth, initialSnap.VideoHeight)),
		pipStatusSig:    ui.NewSignal(initialSnap.PIPStatus),
	}

	w.bindSubscriptions()
	w.wireCoreHandlers()
	return w
}

// Open creates and displays the native MyGo window for this MainWindow.
func (w *MainWindow) Open() {
	w.mu.Lock()
	if w.win != nil && !w.win.IsDestroyed() {
		win := w.win
		w.mu.Unlock()
		win.Show()
		return
	}
	w.mu.Unlock()

	onTop := w.isOnTopSig.Peek()
	win := mygo.NewWindow(mygo.WindowOptions{
		Title:           w.windowTitle(),
		Width:           defaultWindowWidth,
		Height:          defaultWindowHeight,
		MinWidth:        minWindowWidth,
		MinHeight:       minWindowHeight,
		TitleBarStyle:   mygo.TitleBarHiddenInset,
		TitleBarHeight:  38,
		BackgroundColor: "#000000",
		AlwaysOnTop:     onTop,
		FullScreen:      w.cfg.Bool(config.KeyFullScreenWhenOpen),
		Content:         ui.View(w.view),
	})

	w.mu.Lock()
	w.win = win
	w.mu.Unlock()

	win.OnEnterFullScreen(func() {
		w.onFullScreenChanged(true)
	})
	win.OnLeaveFullScreen(func() {
		w.onFullScreenChanged(false)
	})
	win.OnMove(func() {
		w.rememberWindowPosition()
	})
	win.OnResize(func() {
		w.rememberWindowPosition()
	})
	win.OnBlur(func() {
		if w.cfg.Bool(config.KeyPauseWhenInactive) && w.core != nil && w.core.Info.Snapshot().State == model.StatePlaying {
			_ = w.core.Pause()
		}
	})
	win.OnMinimize(func() {
		if w.cfg.Bool(config.KeyPauseWhenMinimized) && w.core != nil && w.core.Info.Snapshot().State == model.StatePlaying {
			_ = w.core.Pause()
		}
	})
	win.OnClosed(func() {
		w.cleanup()
	})

	// Apply saved initial window geometry if configured; otherwise fit initial video aspect cleanly.
	if rawGeom := w.cfg.String(config.KeyInitialWindowSizePosition); rawGeom != "" {
		if g, ok := model.ParseGeometry(rawGeom); ok {
			w.positioner.Apply(win, g)
		}
	} else {
		w.maybeResizeWindowForVideo(w.snapSig.Peek())
	}
}

// Window returns the underlying *mygo.Window (nil if not yet opened).
func (w *MainWindow) Window() *mygo.Window {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.win
}

// Show displays and focuses the main window (opening it first if needed).
func (w *MainWindow) Show() {
	if win := w.Window(); win != nil && !win.IsDestroyed() {
		win.Show()
		return
	}
	w.Open()
}

// Close closes the main window and tears down blackout windows, PiP, and subscriptions.
func (w *MainWindow) Close() {
	w.closeBlackoutWindows()
	w.mu.Lock()
	pip := w.pip
	win := w.win
	w.mu.Unlock()
	if pip != nil && pip.Status() != platform.PIPNotInPIP {
		pip.Exit()
	}
	if win != nil && !win.IsDestroyed() {
		win.Close()
	} else {
		w.cleanup()
	}
}

// SetFullScreen enters or exits fullscreen mode, managing multi-monitor blackout windows.
func (w *MainWindow) SetFullScreen(full bool) {
	if win := w.Window(); win != nil && !win.IsDestroyed() {
		win.SetFullScreen(full)
	}
	w.onFullScreenChanged(full)
}

// ToggleFullScreen toggles fullscreen mode.
func (w *MainWindow) ToggleFullScreen() {
	w.SetFullScreen(!w.isFullScreenSig.Peek())
}

// SetOnTop sets the window always-on-top floating state.
func (w *MainWindow) SetOnTop(onTop bool) {
	w.dispatch(func() {
		w.isOnTopSig.Set(onTop)
	})
	if win := w.Window(); win != nil && !win.IsDestroyed() {
		win.SetAlwaysOnTop(onTop)
	}
	if w.core != nil && w.core.Info != nil {
		w.core.Info.Update(func(s *player.Snapshot) {
			s.IsOnTop = onTop
		})
	}
}

// ToggleOnTop toggles the window always-on-top state.
func (w *MainWindow) ToggleOnTop() {
	w.SetOnTop(!w.isOnTopSig.Peek())
}

// TogglePIP toggles Picture-in-Picture mode via actions or built-in platform.PIPController.
func (w *MainWindow) TogglePIP() {
	if w.actions.TogglePIP != nil {
		w.actions.TogglePIP(w.core)
		return
	}
	w.mu.Lock()
	pip := w.pip
	if pip == nil && w.core != nil {
		snap := w.snapSig.Peek()
		aspect := 16.0 / 9.0
		if snap.VideoWidth > 0 && snap.VideoHeight > 0 {
			aspect = float64(snap.VideoWidth) / float64(snap.VideoHeight)
		}
		behavior := platform.PIPHideMainWindow
		switch readEnum[config.WindowBehaviorWhenPip](w.cfg, config.KeyWindowBehaviorWhenPip, config.WindowBehaviorWhenPipHide) {
		case config.WindowBehaviorWhenPipDoNothing:
			behavior = platform.PIPKeepMainWindow
		case config.WindowBehaviorWhenPipMinimize:
			behavior = platform.PIPMinimizeMainWindow
		}
		vp := w.core.VideoPlayer()
		pip = platform.NewPIPController(platform.PIPOptions{
			MainWindow:         w.win,
			MainWindowBehavior: behavior,
			Aspect:             aspect,
			PauseOnEnter:       w.cfg.Bool(config.KeyPauseWhenPip),
			SetPaused: func(paused bool) {
				if paused {
					_ = w.core.Pause()
				} else {
					_ = w.core.Play()
				}
			},
			OnStatus: func(st platform.PIPStatus) {
				w.dispatch(func() { w.pipStatusSig.Set(st) })
				if w.core != nil && w.core.Info != nil {
					w.core.Info.Update(func(s *player.Snapshot) { s.PIPStatus = st })
				}
			},
			Window: mygo.WindowOptions{
				Title: w.windowTitle(),
				Content: ui.View(func() {
					ui.Video(vp).Fit(ui.Contain).Style(s.Width(s.Fill), s.Height(s.Fill))
				}),
			},
		})
		w.pip = pip
	}
	w.mu.Unlock()
	if pip == nil {
		return
	}
	if pip.Status() == platform.PIPInPIP {
		pip.Exit()
	} else {
		_ = pip.Enter()
	}
}

// ShowOSD displays an OSD notification message and arms the auto-fade timer.
func (w *MainWindow) ShowOSD(msg model.OSDMessage) {
	if !w.shouldDisplayOSD(msg) {
		return
	}
	w.dispatch(func() {
		w.osdMsgSig.Set(msg)
		w.osdVisibleSig.Set(true)
		w.scheduleOSDFade(msg.Duration)
	})
}

// HideOSD immediately hides the active OSD notification.
func (w *MainWindow) HideOSD() {
	w.dispatch(func() {
		w.cancelOSDFade()
		w.osdVisibleSig.Set(false)
	})
}

// FadeInControls reveals the titlebar & OSC and resets the auto-hide timer.
func (w *MainWindow) FadeInControls() {
	w.dispatch(func() {
		if w.cropActiveSig.Peek() {
			return
		}
		w.controlsVisible.Set(true)
		w.scheduleControlsAutoHide()
	})
}

// FadeOutControls hides the titlebar & OSC unless the pointer is hovering a control surface
// or a docked outside bar is active.
func (w *MainWindow) FadeOutControls() {
	w.dispatch(func() {
		w.cancelControlsAutoHide()
		if w.controlsHovered.Peek() {
			return
		}
		w.controlsVisible.Set(false)
		w.clearThumbnailPeek()
	})
}

// View returns the root MyGo view function (exposed for headless ui.NewTester testing).
func (w *MainWindow) View() {
	w.view()
}

// BlackoutDisplayTargets returns the non-active displays that should be blacked out
// when entering fullscreen with blackOutMonitor enabled.
func BlackoutDisplayTargets(displays []mygo.Display, activeID int64) []mygo.Display {
	if len(displays) <= 1 {
		return nil
	}
	targets := make([]mygo.Display, 0, len(displays)-1)
	for _, d := range displays {
		if d.ID != activeID && d.Bounds.Width > 0 && d.Bounds.Height > 0 {
			targets = append(targets, d)
		}
	}
	return targets
}

// BlackoutWindowCount reports how many blackout monitor windows are currently open.
func (w *MainWindow) BlackoutWindowCount() int {
	w.mu.Lock()
	defer w.mu.Unlock()
	return len(w.blackouts)
}

func (w *MainWindow) onFullScreenChanged(full bool) {
	w.dispatch(func() {
		w.isFullScreenSig.Set(full)
	})
	if w.core != nil && w.core.Info != nil {
		w.core.Info.Update(func(s *player.Snapshot) {
			s.IsFullScreen = full
		})
	}
	if full {
		if w.cfg.Bool(config.KeyPlayWhenEnteringFullScreen) && w.core != nil && w.core.Info.Snapshot().State == model.StatePaused {
			_ = w.core.Play()
		}
		if w.blackOutMonSig.Peek() {
			w.openBlackoutWindows()
		}
	} else {
		if w.cfg.Bool(config.KeyPauseWhenLeavingFullScreen) && w.core != nil && w.core.Info.Snapshot().State == model.StatePlaying {
			_ = w.core.Pause()
		}
		w.closeBlackoutWindows()
	}
}

func (w *MainWindow) openBlackoutWindows() {
	if !mygo.App.IsReady() {
		return
	}
	w.closeBlackoutWindows()

	var activeID int64
	if win := w.Window(); win != nil && !win.IsDestroyed() {
		activeID = mygo.Screen.DisplayMatching(win.Bounds()).ID
	} else {
		activeID = mygo.Screen.PrimaryDisplay().ID
	}

	targets := BlackoutDisplayTargets(mygo.Screen.Displays(), activeID)
	if len(targets) == 0 {
		return
	}
	created := make([]*mygo.Window, 0, len(targets))
	for _, d := range targets {
		bw := mygo.NewWindow(mygo.WindowOptions{
			Title:           "BeePlayer Blackout",
			Frameless:       true,
			BackgroundColor: "#000000",
			AlwaysOnTop:     true,
			DisableFocus:    true,
			DisableResize:   true,
			DisableMove:     true,
			SkipTaskbar:     true,
			Position:        &mygo.Point{X: d.Bounds.X, Y: d.Bounds.Y},
			Width:           d.Bounds.Width,
			Height:          d.Bounds.Height,
			Content: ui.View(func() {
				ui.Box().Style(s.Of(s.Width(s.Fill), s.Height(s.Fill), s.Background(s.RGB(0, 0, 0))))
			}),
		})
		created = append(created, bw)
	}
	w.mu.Lock()
	w.blackouts = created
	w.mu.Unlock()
}

func (w *MainWindow) closeBlackoutWindows() {
	w.mu.Lock()
	bws := w.blackouts
	w.blackouts = nil
	w.mu.Unlock()
	for _, bw := range bws {
		if bw != nil && !bw.IsDestroyed() {
			bw.Destroy()
		}
	}
}

func (w *MainWindow) rememberWindowPosition() {
	if !mygo.App.IsReady() {
		return
	}
	win := w.Window()
	if win == nil || win.IsDestroyed() || win.IsFullScreen() || win.IsMinimized() {
		return
	}
	bounds := win.Bounds()
	w.positioner.Remember(mygo.Screen.DisplayMatching(bounds), bounds)
}

// maybeResizeWindowForVideo resizes and centers the window to match arriving video
// dimensions (clamped cleanly to ~75% of WorkArea while preserving exact aspect ratio),
// respecting KeyResizeWindowTiming and KeyResizeWindowOption.
func (w *MainWindow) maybeResizeWindowForVideo(snap player.Snapshot) {
	if snap.VideoWidth <= 0 || snap.VideoHeight <= 0 || !mygo.App.IsReady() {
		return
	}
	win := w.Window()
	if win == nil || win.IsDestroyed() || win.IsFullScreen() || win.IsMinimized() {
		return
	}
	if w.cfg.String(config.KeyInitialWindowSizePosition) != "" {
		return
	}
	timing := readEnum[config.ResizeWindowTiming](w.cfg, config.KeyResizeWindowTiming, config.ResizeWindowTimingOnlyWhenOpen)
	if timing == config.ResizeWindowTimingNever {
		return
	}

	w.mu.Lock()
	alreadyResized := w.resizedForVideo
	sameDims := w.lastVideoW == snap.VideoWidth && w.lastVideoH == snap.VideoHeight
	if timing == config.ResizeWindowTimingOnlyWhenOpen && alreadyResized {
		w.mu.Unlock()
		return
	}
	if timing == config.ResizeWindowTimingAlways && alreadyResized && sameDims {
		w.mu.Unlock()
		return
	}
	w.resizedForVideo = true
	w.lastVideoW = snap.VideoWidth
	w.lastVideoH = snap.VideoHeight
	w.mu.Unlock()

	opt := readEnum[config.ResizeWindowOption](w.cfg, config.KeyResizeWindowOption, config.ResizeWindowOptionVideoSize10)
	disp := mygo.Screen.DisplayMatching(win.Bounds())
	workArea := disp.WorkArea
	if workArea.Width <= 0 || workArea.Height <= 0 {
		workArea = disp.Bounds
	}
	if rect, ok := ComputeInitialVideoBounds(snap.VideoWidth, snap.VideoHeight, workArea, opt); ok {
		w.positioner.ApplyBounds(win, rect)
	}
}

func (w *MainWindow) cleanup() {
	if !w.closed.CompareAndSwap(false, true) {
		return
	}
	w.closeBlackoutWindows()
	w.cancelControlsAutoHide()
	w.cancelOSDFade()

	w.mu.Lock()
	unsubs := w.unsubs
	w.unsubs = nil
	w.viewCtx = nil
	w.mu.Unlock()

	for _, fn := range unsubs {
		if fn != nil {
			fn()
		}
	}
}

func (w *MainWindow) dispatch(fn func()) {
	if fn == nil {
		return
	}
	w.mu.Lock()
	ctx := w.viewCtx
	w.mu.Unlock()
	if ctx != nil && !mygo.App.IsReady() {
		// Inside ui.NewTester (no running desktop loop): if called directly on
		// test goroutine, run inline so synchronous assertions see the state,
		// and Post also triggers repaint if needed.
		fn()
		return
	}
	if mygo.App.IsReady() {
		mygo.RunOnMain(fn)
		return
	}
	fn()
}

func (w *MainWindow) bindSubscriptions() {
	add := func(off func()) {
		if off != nil {
			w.mu.Lock()
			w.unsubs = append(w.unsubs, off)
			w.mu.Unlock()
		}
	}

	if w.core != nil && w.core.Info != nil {
		add(w.core.Info.OnChange(func() {
			snap := w.core.Info.Snapshot()
			w.dispatch(func() {
				w.snapSig.Set(snap)
				if snap.IsFullScreen != w.isFullScreenSig.Peek() {
					w.isFullScreenSig.Set(snap.IsFullScreen)
				}
				if snap.IsOnTop != w.isOnTopSig.Peek() {
					w.isOnTopSig.Set(snap.IsOnTop)
				}
				if win := w.Window(); win != nil && !win.IsDestroyed() {
					title := titleFromSnapshot(snap)
					if title != win.Title() {
						win.SetTitle(title)
					}
					w.maybeResizeWindowForVideo(snap)
				}
			})
		}))
		add(w.core.Info.OnOSD(func(msg model.OSDMessage) {
			w.ShowOSD(msg)
		}))
	}

	sub := func(key config.Key, fn func()) {
		add(w.cfg.Subscribe(key, func(config.Key, any) {
			w.dispatch(fn)
		}))
	}

	sub(config.KeyThemeMaterial, func() {
		w.themePrefSig.Set(readEnum[config.Theme](w.cfg, config.KeyThemeMaterial, config.ThemeDark))
	})
	sub(config.KeyUseLiquidGlassOSC, func() { w.liquidGlassOSCSig.Set(w.cfg.Bool(config.KeyUseLiquidGlassOSC)) })
	sub(config.KeyUseLiquidGlassOSD, func() { w.liquidGlassOSDSig.Set(w.cfg.Bool(config.KeyUseLiquidGlassOSD)) })
	sub(config.KeyUseLiquidGlassSidebar, func() { w.liquidGlassSideSig.Set(w.cfg.Bool(config.KeyUseLiquidGlassSidebar)) })
	sub(config.KeyCompactUI, func() { w.compactUISig.Set(w.cfg.Bool(config.KeyCompactUI)) })
	sub(config.KeyOscPosition, func() {
		w.oscPosSig.Set(readEnum[config.OSCPosition](w.cfg, config.KeyOscPosition, config.OSCPositionFloating))
	})
	sub(config.KeyControlBarToolbarButtons, func() { w.toolbarBtnsSig.Set(readToolbarButtons(w.cfg)) })
	sub(config.KeyShowRemainingTime, func() { w.showRemainingSig.Set(w.cfg.Bool(config.KeyShowRemainingTime)) })
	sub(config.KeyScaleRemainingTime, func() { w.scaleRemainingSig.Set(w.cfg.Bool(config.KeyScaleRemainingTime)) })
	sub(config.KeyAlwaysFloatOnTop, func() {
		onTop := w.cfg.Bool(config.KeyAlwaysFloatOnTop)
		w.alwaysOnTopSig.Set(onTop)
		w.SetOnTop(onTop)
	})
	sub(config.KeyAlwaysShowOnTopIcon, func() { w.alwaysShowPinSig.Set(w.cfg.Bool(config.KeyAlwaysShowOnTopIcon)) })
	sub(config.KeyOsdAutoHideTimeout, func() { w.osdTimeoutSig.Set(w.cfg.Float(config.KeyOsdAutoHideTimeout)) })
	sub(config.KeyOsdTextSize, func() { w.osdTextSizeSig.Set(w.cfg.Float(config.KeyOsdTextSize)) })
	sub(config.KeyEnableControlBarAutoHide, func() { w.oscAutoHideSig.Set(w.cfg.Bool(config.KeyEnableControlBarAutoHide)) })
	sub(config.KeyControlBarAutoHideTimeout, func() { w.oscTimeoutSig.Set(w.cfg.Float(config.KeyControlBarAutoHideTimeout)) })
	sub(config.KeyControlBarPositionHorizontal, func() { w.floatPosXSig.Set(clamp01(w.cfg.Float(config.KeyControlBarPositionHorizontal))) })
	sub(config.KeyControlBarPositionVertical, func() { w.floatPosYSig.Set(clamp01(w.cfg.Float(config.KeyControlBarPositionVertical))) })
	sub(config.KeyControlBarStickToCenter, func() { w.stickToCenterSig.Set(w.cfg.Bool(config.KeyControlBarStickToCenter)) })
	sub(config.KeyArrowButtonAction, func() {
		w.arrowActionSig.Set(readEnum[config.ArrowButtonAction](w.cfg, config.KeyArrowButtonAction, config.ArrowButtonActionSpeed))
	})
	sub(config.KeyEdgeToEdgeVideo, func() { w.edgeToEdgeSig.Set(w.cfg.Bool(config.KeyEdgeToEdgeVideo)) })
	sub(config.KeyDockedControlBarAndTitlebar, func() { w.dockedBarsSig.Set(w.cfg.Bool(config.KeyDockedControlBarAndTitlebar)) })
	sub(config.KeyDisplayTimeAndBatteryInFullScreen, func() { w.showFSInfoSig.Set(w.cfg.Bool(config.KeyDisplayTimeAndBatteryInFullScreen)) })
	sub(config.KeyEnableThumbnailPreview, func() { w.showThumbPeekSig.Set(w.cfg.Bool(config.KeyEnableThumbnailPreview)) })
	sub(config.KeyThumbnailWidth, func() { w.thumbWidthSig.Set(w.cfg.Float(config.KeyThumbnailWidth)) })
	sub(config.KeyShowChapterPos, func() { w.showChaptersSig.Set(w.cfg.Bool(config.KeyShowChapterPos)) })
	sub(config.KeyMaxVolume, func() { w.maxVolumeSig.Set(float64(max(100, w.cfg.Int(config.KeyMaxVolume)))) })
	sub(config.KeyUseExactSeek, func() {
		w.exactSeekSig.Set(readEnum[config.SeekOption](w.cfg, config.KeyUseExactSeek, config.SeekOptionRelative))
	})
	sub(config.KeyDisablePlaySliderScrolling, func() { w.disablePlayScrSig.Set(w.cfg.Bool(config.KeyDisablePlaySliderScrolling)) })
	sub(config.KeyDisableVolumeSliderScrolling, func() { w.disableVolScrSig.Set(w.cfg.Bool(config.KeyDisableVolumeSliderScrolling)) })
	sub(config.KeyBlackOutMonitor, func() { w.blackOutMonSig.Set(w.cfg.Bool(config.KeyBlackOutMonitor)) })
	sub(config.KeyEnableLiveText, func() { w.liveTextEnabledSig.Set(w.cfg.Bool(config.KeyEnableLiveText)) })
	sub(config.KeyDisableAnimations, func() { w.disableAnimSig.Set(w.cfg.Bool(config.KeyDisableAnimations)) })
}

func (w *MainWindow) wireCoreHandlers() {
	if w.core == nil {
		return
	}
	w.core.UIVisibility = func(visible bool) error {
		if visible {
			w.FadeInControls()
		} else {
			w.FadeOutControls()
		}
		return nil
	}
	w.core.Input.Fullscreen = func() {
		if w.actions.ToggleFullScreen != nil {
			w.actions.ToggleFullScreen(w.core)
		} else {
			w.ToggleFullScreen()
		}
	}
	w.core.Input.PIP = func() {
		w.TogglePIP()
	}
	w.core.Input.HideOSC = func() {
		if w.controlsVisible.Peek() {
			w.FadeOutControls()
		} else {
			w.FadeInControls()
		}
	}
	w.core.Input.WindowScale = func(scale float64) {
		win := w.Window()
		if win == nil || win.IsDestroyed() || win.IsFullScreen() || scale <= 0 {
			return
		}
		curW, curH := win.Size()
		nextW := max(minWindowWidth, int(float64(curW)*scale))
		nextH := max(minWindowHeight, int(float64(curH)*scale))
		win.SetSize(nextW, nextH)
	}
	w.core.Input.IINACommand = func(cmd string) bool {
		switch cmd {
		case "toggle-fullscreen":
			w.ToggleFullScreen()
			return true
		case "toggle-ontop":
			w.ToggleOnTop()
			return true
		case "toggle-music-mode":
			if w.actions.ToggleMusicMode != nil {
				w.actions.ToggleMusicMode(w.core)
				return true
			}
		case "video-panel":
			w.toggleSidebarTab(appuib.SidebarVideo)
			return true
		case "audio-panel":
			w.toggleSidebarTab(appuib.SidebarAudio)
			return true
		case "sub-panel":
			w.toggleSidebarTab(appuib.SidebarSubtitles)
			return true
		case "playlist-panel":
			w.toggleSidebarTab(appuib.SidebarPlaylist)
			return true
		case "chapter-panel":
			w.toggleSidebarTab(appuib.SidebarChapters)
			return true
		case "interactive-crop":
			w.EnterInteractiveCrop()
			return true
		case "screenshot":
			if w.core != nil {
				_ = w.core.Screenshot(w.cfg.Bool(config.KeyScreenshotIncludeSubtitle))
				return true
			}
		}
		return false
	}
}

func (w *MainWindow) palette() theme.Palette {
	dark := w.systemDarkSig.Get()
	w.mu.Lock()
	ctx := w.viewCtx
	w.mu.Unlock()
	if ctx != nil {
		dark = ctx.Theme().Dark
	}
	return theme.ResolvePalette(w.themePrefSig.Get(), dark)
}

func (w *MainWindow) metrics() theme.Metrics {
	return theme.ResolveMetrics(w.compactUISig.Get())
}

func (w *MainWindow) isBottomOutside() bool {
	return w.oscPosSig.Get() == config.OSCPositionBottom &&
		(!w.edgeToEdgeSig.Get() || w.dockedBarsSig.Get()) &&
		!w.isFullScreenSig.Get()
}

func (w *MainWindow) shouldShowFadeableControls() bool {
	if w.cropActiveSig.Get() {
		return false
	}
	if w.sidebars != nil && w.sidebars.IsAnyShowing() {
		return true
	}
	return w.controlsVisible.Get() || w.controlsHovered.Get()
}

func (w *MainWindow) shouldDisplayOSD(msg model.OSDMessage) bool {
	if !w.cfg.Bool(config.KeyEnableOSD) {
		return false
	}
	switch msg.Type {
	case model.OSDPause, model.OSDResume:
		return !w.cfg.Bool(config.KeyDisableOSDPauseResumeMsgs)
	case model.OSDSeek:
		return !w.cfg.Bool(config.KeyDisableOSDSeekMsg)
	case model.OSDSpeed:
		return !w.cfg.Bool(config.KeyDisableOSDSpeedMsg)
	}
	return true
}

func (w *MainWindow) scheduleControlsAutoHide() {
	w.cancelControlsAutoHide()
	if !w.oscAutoHideSig.Peek() || w.controlsHovered.Peek() || w.cropActiveSig.Peek() {
		return
	}
	timeout := w.oscTimeoutSig.Peek()
	if timeout <= 0 {
		timeout = 2.5
	}
	w.mu.Lock()
	ctx := w.viewCtx
	w.mu.Unlock()
	if ctx == nil {
		return
	}
	cancel := ctx.After(time.Duration(timeout*float64(time.Second)), func() {
		if !w.controlsHovered.Peek() && !w.cropActiveSig.Peek() {
			if w.sidebars == nil || !w.sidebars.IsAnyShowing() {
				w.controlsVisible.Set(false)
				w.clearThumbnailPeek()
			}
		}
	})
	w.mu.Lock()
	w.fadeCancel = cancel
	w.mu.Unlock()
}

func (w *MainWindow) cancelControlsAutoHide() {
	w.mu.Lock()
	cancel := w.fadeCancel
	w.fadeCancel = nil
	w.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

func (w *MainWindow) scheduleOSDFade(override time.Duration) {
	w.cancelOSDFade()
	dur := override
	if dur <= 0 {
		sec := w.osdTimeoutSig.Peek()
		if sec <= 0 {
			sec = 1.0
		}
		if w.osdMsgSig.Peek().Type == model.OSDScreenshot {
			sec = max(sec, 3.0)
		}
		dur = time.Duration(sec * float64(time.Second))
	}
	w.mu.Lock()
	ctx := w.viewCtx
	w.mu.Unlock()
	if ctx == nil {
		return
	}
	cancel := ctx.After(dur, func() {
		w.osdVisibleSig.Set(false)
	})
	w.mu.Lock()
	w.osdCancel = cancel
	w.mu.Unlock()
}

func (w *MainWindow) cancelOSDFade() {
	w.mu.Lock()
	cancel := w.osdCancel
	w.osdCancel = nil
	w.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

func (w *MainWindow) setControlsHovered(in bool) {
	w.controlsHovered.Set(in)
	if in {
		w.controlsVisible.Set(true)
		w.cancelControlsAutoHide()
	} else {
		w.scheduleControlsAutoHide()
	}
}

func (w *MainWindow) clearThumbnailPeek() {
	st := w.peekStateSig.Peek()
	if st.Visible {
		st.Visible = false
		w.peekStateSig.Set(st)
	}
}

func (w *MainWindow) windowTitle() string {
	return titleFromSnapshot(w.snapSig.Peek())
}

func titleFromSnapshot(snap player.Snapshot) string {
	if snap.MediaTitle != "" {
		return snap.MediaTitle
	}
	if snap.Title != "" {
		return snap.Title
	}
	if snap.CurrentURL != "" {
		return filepath.Base(snap.CurrentURL)
	}
	return "BeePlayer"
}

// view builds the 5-layer IINA main player window hierarchy inside MyGo's native scene graph:
//  1. Video layer (ui.Video(core.VideoPlayer()).Fit(ui.Contain), or split above Bottom-outside OSC)
//  2. Plugin overlay hook (actions.RenderPluginOverlay)
//  3. Interactive Crop overlay (when active)
//  4. Titlebar + OSC + ThumbnailPeek + OSDView + BufferIndicator + AdditionalInfo
//  5. Unified Trailing (right-side) Sidebar (sidebars.RenderTrailing) + right-edge playlist drop reveal
func (w *MainWindow) view() {
	c := ui.Current()
	w.mu.Lock()
	w.viewCtx = c
	w.mu.Unlock()

	ui.OnCleanup(func() {
		w.cancelControlsAutoHide()
		w.cancelOSDFade()
		w.mu.Lock()
		if w.viewCtx == c {
			w.viewCtx = nil
		}
		w.mu.Unlock()
	})

	// Follow animations preference reactively.
	ui.Effect(func() {
		if w.disableAnimSig.Get() {
			c.SetMotion(ui.MotionReduced)
		} else {
			c.SetMotion(ui.MotionSystem)
		}
	})

	// Sync MyGo's context theme with BeePlayer's theme preference so Liquid Glass
	// shaders render authentic dark glass in Dark mode even if macOS is in Light mode.
	ui.Effect(func() {
		switch w.themePrefSig.Get() {
		case config.ThemeDark:
			c.SetTheme(ui.DarkTheme())
		case config.ThemeLight:
			c.SetTheme(ui.LightTheme())
		default:
			c.SetTheme(nil)
		}
	})

	winSize := c.Size()
	titleBar := c.TitleBar()

	root := ui.Box().
		Focusable().
		Label("BeePlayer Main Window").
		Style(s.Dynamic(func() s.Attr {
			cursor := s.CursorDefault
			if !w.shouldShowFadeableControls() && !w.cropActiveSig.Get() {
				cursor = s.CursorNone
			}
			attrs := []s.Attr{
				s.Width(s.Fill),
				s.Height(s.Fill),
				s.Background(s.RGB(0, 0, 0)),
				s.Overflow(s.Clip),
				s.Cursor(cursor),
			}
			if w.fileDragOverSig.Get() {
				pal := w.palette()
				attrs = append(attrs, s.BorderWidth(2), s.BorderColor(pal.Accent))
			}
			return s.Of(attrs...)
		}))

	w.attachRootInputHandlers(root, c)

	root.Children(func() {
		// Layer 1: Video layer (+ optional docked Bottom-outside OSC split)
		ui.Column().
			Style(s.Of(s.Width(s.Fill), s.Height(s.Fill))).
			Children(func() {
				// Video surface fills remaining height cleanly
				videoContainer := ui.Box().
					Style(s.Of(s.Grow(1), s.Width(s.Fill), s.Background(s.RGB(0, 0, 0))))
				videoContainer.Children(func() {
					if w.core != nil {
						if vp := w.core.VideoPlayer(); vp != nil {
							ui.Video(vp).
								Fit(ui.Contain).
								Style(s.Of(s.Width(s.Fill), s.Height(s.Fill)))
						}
					}
				})

				// Bottom OSC placed cleanly OUTSIDE video when docked/non-edge-to-edge
				ui.Show(w.isBottomOutside, func() {
					w.renderBottomOSC(false)
				})
			})

		// Layer 2: Plugin WebView / custom overlay hook
		if w.actions.RenderPluginOverlay != nil {
			ui.Box().
				PassThrough(true).
				Style(s.Of(
					s.Position(s.Absolute),
					s.Top(0), s.Right(0), s.Bottom(0), s.Left(0),
				)).
				Children(func() {
					w.actions.RenderPluginOverlay(w.core, c)
				})
		}

		// Layer 3: Interactive Crop overlay (when active)
		ui.Show(w.cropActiveSig.Get, func() {
			w.renderInteractiveCropOverlay(winSize)
		})

		// Layer 4: Titlebar + OSC (Floating / Top / Bottom-overlaid / Minimal) + ThumbnailPeek + OSD + BufferIndicator + AdditionalInfo
		ui.Box().
			PassThrough(true).
			Style(s.Of(
				s.Position(s.Absolute),
				s.Top(0), s.Right(0), s.Bottom(0), s.Left(0),
			)).
			Children(func() {
				// 4a. Titlebar (also integrates Top OSC when oscPosition == Top)
				w.renderTitlebar(titleBar, winSize)

				// 4b. Floating / Bottom-overlaid / Minimal OSC
				w.renderOverlayOSC(winSize)

				// 4c. ThumbnailPeek + TimePreview above PlaySlider
				components.ThumbnailPeekView(components.ThumbnailPeekProps{
					State:          w.peekStateSig.Get,
					ContainerWidth: func() float32 { return winSize.Get().Width },
					ThumbWidth:     func() float32 { return float32(w.thumbWidthSig.Get()) },
					ShowThumbnail:  w.showThumbPeekSig.Get,
					UseLiquidGlass: w.liquidGlassOSCSig.Get,
					Palette:        w.palette,
				})

				// 4d. OSDView + ScreenshotOSDView
				components.OSDView(components.OSDProps{
					Message:        w.osdMsgSig.Get,
					Visible:        w.osdVisibleSig.Get,
					Position:       w.osdPosSig.Get,
					TextSize:       func() float32 { return float32(w.osdTextSizeSig.Get()) },
					UseLiquidGlass: w.liquidGlassOSDSig.Get,
					Palette:        w.palette,
					TopInset: func() float32 {
						tb := titleBar.Get()
						base := max(tb.Height, float32(38))
						if w.oscPosSig.Get() == config.OSCPositionTop {
							base += 34
						}
						return base + 14
					},
					OnRevealFile: func(path string) {
						if w.actions.ShowExternalFile != nil {
							w.actions.ShowExternalFile(path)
						} else {
							_ = w.extras.OpenInFileManager(path)
						}
					},
					OnDeleteFile: func(path string) {
						_ = w.extras.MoveToTrash(path)
					},
					OnDismiss: w.HideOSD,
				})

				// 4e. BufferIndicatorView
				components.BufferIndicatorView(components.BufferIndicatorProps{
					Visible: func() bool {
						snap := w.snapSig.Get()
						if snap.PausedForCache && w.cfg.Bool(config.KeyShowBufferingThrobber) {
							return true
						}
						if snap.State == model.StateLoading && snap.IsNetworkResource {
							return true
						}
						return snap.Buffering
					},
					PausedForCache: func() bool { return w.snapSig.Get().PausedForCache },
					IsNetwork:      func() bool { return w.snapSig.Get().IsNetworkResource },
					CacheUsed:      func() float64 { return w.snapSig.Get().CacheUsed },
					CacheDuration:  func() float64 { return w.snapSig.Get().CacheDuration },
					BufferPercent: func() int {
						snap := w.snapSig.Get()
						if !snap.PausedForCache {
							return -1
						}
						if snap.CacheDuration <= 0 {
							return -1
						}
						return min(100, max(0, int(snap.CacheDuration*20)))
					},
					UseLiquidGlass: w.liquidGlassOSDSig.Get,
					Palette:        w.palette,
				})

				// 4f. AdditionalInfoView (fullscreen top-right clock, battery, title)
				components.AdditionalInfoView(components.AdditionalInfoProps{
					Visible: func() bool {
						return w.isFullScreenSig.Get() && w.showFSInfoSig.Get() && !w.cropActiveSig.Get()
					},
					Title:          func() string { return titleFromSnapshot(w.snapSig.Get()) },
					UseLiquidGlass: w.liquidGlassOSDSig.Get,
					Palette:        w.palette,
					TopInset: func() float32 {
						if w.oscPosSig.Get() == config.OSCPositionTop {
							return 56
						}
						return 18
					},
				})
			})

		// Layer 5: Unified right-side sidebar only (no left-side sidebar) + right-edge media drag reveal
		if w.sidebars != nil {
			// Right-edge drop-reveal target: PassThrough during normal playback so it never
			// intercepts clicks/scrolls, and active while dragging transfer data across the window
			// so dragging media files toward the right edge opens the unified right-side playlist panel.
			// (OS file drags are also handled immediately via root.OnFileDragMove.)
			edgeHovered := ui.NewSignal(false)
			urlOpts := transfer.DropOptions{Formats: []transfer.Format{transfer.URIList, transfer.FileList}}
			ui.Box().
				Label("Right Edge Playlist Drop Zone").
				PassThrough(func() bool {
					return !w.fileDragOverSig.Get() || w.cropActiveSig.Get() || w.isSidebarShowing(appuib.SidebarPlaylist)
				}).
				Style(s.Dynamic(func() s.Attr {
					pal := w.palette()
					zoneW := RightEdgeDropZoneWidth(winSize.Get().Width)
					attrs := []s.Attr{
						s.Position(s.Absolute),
						s.Top(0), s.Right(0), s.Bottom(0),
						s.Width(zoneW),
					}
					if edgeHovered.Get() && !w.isSidebarShowing(appuib.SidebarPlaylist) {
						attrs = append(attrs,
							s.Background(pal.Accent.Alpha(0.10)),
							s.BorderWidth(0, 0, 0, 2),
							s.BorderColor(pal.Accent.Alpha(0.55)),
						)
					}
					return s.Of(attrs...)
				})).
				OnDataDragOver(func(offer transfer.Offer, over bool) {
					edgeHovered.Set(over)
					w.edgeDataDragOver = over
					w.fileDragOverSig.Set(w.rootDataDragOver || w.edgeDataDragOver)
					if over {
						w.openRightPlaylistForDrag(offer.Files)
					}
				}).
				OnDataDrop(urlOpts, func(drop transfer.Drop) {
					edgeHovered.Set(false)
					w.rootDataDragOver = false
					w.edgeDataDragOver = false
					w.fileDragOverSig.Set(false)
					if files, err := drop.Data.Files(); err == nil && len(files) > 0 {
						w.openRightPlaylistForDrag(files)
						w.HandleDroppedPaths(files)
						return
					}
					if urls, err := drop.Data.URLs(); err == nil && len(urls) > 0 {
						w.openRightPlaylistForDrag(urls)
						w.HandleDroppedPaths(urls)
					}
				})

			ui.Box().
				PassThrough(true).
				Style(s.Of(
					s.Position(s.Absolute),
					s.Top(0), s.Right(0), s.Bottom(0), s.Left(0),
				)).
				Children(func() {
					w.sidebars.RenderTrailing()
				})
		}
	})
}

func (w *MainWindow) showSidebarTab(tab appuib.SidebarTab) {
	if w.isSidebarShowing(tab) {
		return
	}
	if w.sidebars != nil {
		w.sidebars.Show(tab)
		return
	}
	if w.actions.ToggleSidebar != nil {
		w.actions.ToggleSidebar(w.core, tab)
	}
}

func (w *MainWindow) toggleSidebarTab(tab appuib.SidebarTab) {
	if w.actions.ToggleSidebar != nil {
		w.actions.ToggleSidebar(w.core, tab)
		return
	}
	if w.sidebars != nil {
		w.sidebars.Toggle(tab)
	}
}

func (w *MainWindow) isSidebarShowing(tab appuib.SidebarTab) bool {
	return w.sidebars != nil && w.sidebars.IsShowing(tab)
}

func readEnum[T ~int](cfg *config.Store, key config.Key, fallback T) T {
	if cfg == nil {
		return fallback
	}
	var v T
	if err := cfg.JSON(key, &v); err != nil {
		return fallback
	}
	return v
}

func readToolbarButtons(cfg *config.Store) []config.ToolBarButton {
	if cfg == nil {
		return nil
	}
	var btns []config.ToolBarButton
	if err := cfg.JSON(config.KeyControlBarToolbarButtons, &btns); err != nil {
		return []config.ToolBarButton{
			config.ToolBarButtonPlugins,
			config.ToolBarButtonPip,
			config.ToolBarButtonPlaylist,
			config.ToolBarButtonSettings,
		}
	}
	return btns
}

func clamp01(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}
