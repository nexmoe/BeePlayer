// Package mainwin implements the BeePlayer main window.
package mainwin

import (
	"context"
	"math"
	"runtime"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/ffmpeg"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/mobilebridge"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/platform"
	"github.com/nexmoe/BeePlayer/internal/player"
	"github.com/nexmoe/BeePlayer/internal/pluginui"
	appuib "github.com/nexmoe/BeePlayer/internal/ui"
	"github.com/nexmoe/BeePlayer/internal/ui/appearance"
	"github.com/nexmoe/BeePlayer/internal/ui/components"
	"github.com/nexmoe/BeePlayer/internal/ui/sidebar"
	"github.com/nexmoe/BeePlayer/internal/ui/studio"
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
// (or 100% for ResizeWindowOptionFitScreen).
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

// MainWindow manages native player controls and surfaces.
type MainWindow struct {
	core       *player.Core
	cfg        *config.Store
	sidebars   appuib.SidebarHost
	actions    appuib.AppActions
	positioner *platform.WindowPositioner
	pip        platform.PIPController
	extras     platform.PlatformExtras

	mu                      sync.Mutex
	win                     *mygo.Window
	desktopMounted          *ui.Signal[bool]
	embedded                bool
	embeddedHostWin         func() *mygo.Window
	embeddedOnClose         func()
	embeddedOnMin           func()
	embeddedLandscape       atomic.Bool
	blackouts               []*mygo.Window
	unsubs                  []func()
	viewCtx                 *ui.Context
	closed                  atomic.Bool
	fadeCancel              func()
	lastFadeReset           time.Time
	lastEdgeHoverNear       bool
	lastEdgeHoverInStage    bool
	hasEdgeHover            bool
	osdCancel               func()
	hdrBadgeCancel          func()
	hdrBadgeLastKey         string
	singleClickCancel       func()
	singleClickGen          uint64
	recentSingleClickAction config.MouseClickAction
	recentSingleClickCancel func()
	recentSingleClickGen    uint64
	arrowHold               arrowHoldState

	aspect                windowAspect
	pinch                 stagePinch
	videoStage            ui.Element
	oscIconEls            map[string]ui.Element
	castPickerAnchor      ui.Rect
	forcePress            *ui.PointerEvent
	forceFired            bool
	stagePressConsumed    bool
	stagePressBlocked     bool
	stagePressSuppressed  bool
	stageSuppressedClicks int

	// Platform flag (defaults to runtime.GOOS, overridable in tests)
	goos          string
	titleSyncHook func(string)

	// Reactive playback state
	snapSig             *ui.Signal[player.Snapshot]
	structSnapSig       *ui.Signal[player.Snapshot]
	posSig              *ui.Signal[float64]
	cacheSig            *ui.Signal[playbackTelemetry]
	snapPostQueued      atomic.Bool
	playbackPreparation *ui.Signal[*playbackPreparation]
	underlayActive      *ui.Signal[bool]

	// Reactive preference signals
	themePrefSig        *ui.Signal[config.Theme]
	showRemainingSig    *ui.Signal[bool]
	scaleRemainingSig   *ui.Signal[bool]
	alwaysOnTopSig      *ui.Signal[bool]
	alwaysShowPinSig    *ui.Signal[bool]
	osdTimeoutSig       *ui.Signal[float64]
	osdTextSizeSig      *ui.Signal[float64]
	oscAutoHideSig      *ui.Signal[bool]
	oscTimeoutSig       *ui.Signal[float64]
	showFSInfoSig       *ui.Signal[bool]
	timeMillisecondsSig *ui.Signal[bool]
	hideCursorSig       *ui.Signal[bool]
	cursorIdleSig       *ui.Signal[bool]
	cursorMovedOnStage  bool
	useMediaTitleSig    *ui.Signal[bool]
	maxVolumeSig        *ui.Signal[float64]
	exactSeekSig        *ui.Signal[config.SeekOption]
	disablePlayScrSig   *ui.Signal[bool]
	disableVolScrSig    *ui.Signal[bool]
	blackOutMonSig      *ui.Signal[bool]
	disableAnimSig      *ui.Signal[bool]
	showHdrBadgeSig     *ui.Signal[bool]
	hdrBadgeVisibleSig  *ui.Signal[bool]
	hdrBadgeTextSig     *ui.Signal[string]

	// Reactive UI interaction state
	systemDarkSig       *ui.Signal[bool]
	isFullScreenSig     *ui.Signal[bool]
	isOnTopSig          *ui.Signal[bool]
	controlsVisible     *ui.Signal[bool]
	controlsHovered     *ui.Signal[bool]
	volumePopoverOpen   *ui.Signal[bool]
	sourcePopoverOpen   *ui.Signal[bool]
	sourceProvider      playbackSourceProvider
	agentLauncher       ui.Element
	speedPopoverOpen    *ui.Signal[bool]
	networkPopoverOpen  *ui.Signal[bool]
	settingsPopoverOpen *ui.Signal[bool]
	chaptersPopoverOpen *ui.Signal[bool]
	settingsPopoverPage *ui.Signal[components.QuickSettingsPage]
	osdVisibleSig       *ui.Signal[bool]
	osdMsgSig           *ui.Signal[model.OSDMessage]
	osdPosSig           *ui.Signal[components.OSDPosition]
	peekStateSig        *ui.Signal[components.ThumbnailPeekState]
	timelinePreview     *timelinePreviewRequest
	fileDragOverSig     *ui.Signal[bool]
	rootDataDragOver    bool
	edgeDataDragOver    bool
	cropActiveSig       *ui.Signal[bool]
	cropStateSig        *ui.Signal[CropState]
	wasPausedBeforeOp   bool
	pausedForScrub      bool
	scrubbingTimeline   bool
	scrubGeneration     uint64
	pipStatusSig        *ui.Signal[platform.PIPStatus]

	// Optional PluginUI subsystems (safe when nil).
	pluginReg              *pluginui.SlotRegistry
	pluginSDUI             *pluginui.SDUISurfaceStore
	pluginStage            *pluginui.StageState
	pluginThemes           *pluginui.ThemeManager
	onPluginAction         func(pluginui.ActionEvent)
	pluginUnsubs           []func()
	pluginOverlays         []*pluginui.WebViewSurfaceHost
	pluginPopWVs           map[string]ui.NativeWebView
	pluginUISig            *ui.Signal[uint64]
	pluginRegRev           *ui.Signal[uint64]
	pluginThemeRev         *ui.Signal[uint64]
	pluginOverlayRev       *ui.Signal[uint64]
	pluginStageSig         *ui.Signal[*pluginui.StageState]
	pluginOverflowOpen     *ui.Signal[bool]
	pluginActivePopoverKey *ui.Signal[string]
	pluginQuickSubpage     *ui.Signal[string]

	// Optional Pro Review Studio HUD, overlays, drag-drop, and auto-suggest banner state.
	review reviewStudioState

	// Mobile touch drag gestures, screen lock & 10-foot TV / Big Screen player state.
	embeddedLandscapeSig   *ui.Signal[bool]
	videoFillSig           *ui.Signal[bool]
	touchDrag              touchDragState
	touchHUDSig            *ui.Signal[TouchHUDState]
	touchDoubleTapSig      *ui.Signal[TouchDoubleTapState]
	touchTempSpeed2xSig    *ui.Signal[bool]
	touchTempSpeedValSig   *ui.Signal[float64]
	suppressTempSpeedOSD   atomic.Bool
	touchLockedSig         *ui.Signal[bool]
	unlockPromptVisibleSig *ui.Signal[bool]
	unlockPromptCancel     func()
	unlockPromptGen        uint64
	bigScreen              bigScreenPlayerState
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
		initialSnap = core.PlaybackView()
	}

	w := &MainWindow{
		core:       core,
		cfg:        cfg,
		sidebars:   sidebars,
		actions:    actions,
		positioner: platform.NewWindowPositioner(),
		extras:     extras,
		goos:       runtime.GOOS,

		desktopMounted:      ui.NewSignal(true),
		snapSig:             ui.NewSignalFunc(initialSnap, nil),
		structSnapSig:       ui.NewSignalFunc(initialSnap, nil),
		posSig:              ui.NewSignal(initialSnap.Position),
		cacheSig:            ui.NewSignal(telemetryFromSnapshot(initialSnap)),
		playbackPreparation: ui.NewSignal((*playbackPreparation)(nil)),
		underlayActive:      ui.NewSignal(false),

		themePrefSig:        ui.NewSignal(readEnum[config.Theme](cfg, config.KeyThemeMaterial, config.ThemeDark)),
		showRemainingSig:    ui.NewSignal(cfg.Bool(config.KeyShowRemainingTime)),
		scaleRemainingSig:   ui.NewSignal(cfg.Bool(config.KeyScaleRemainingTime)),
		alwaysOnTopSig:      ui.NewSignal(cfg.Bool(config.KeyAlwaysFloatOnTop)),
		alwaysShowPinSig:    ui.NewSignal(cfg.Bool(config.KeyAlwaysShowOnTopIcon)),
		osdTimeoutSig:       ui.NewSignal(cfg.Float(config.KeyOsdAutoHideTimeout)),
		osdTextSizeSig:      ui.NewSignal(cfg.Float(config.KeyOsdTextSize)),
		oscAutoHideSig:      ui.NewSignal(cfg.Bool(config.KeyEnableControlBarAutoHide)),
		oscTimeoutSig:       ui.NewSignal(cfg.Float(config.KeyControlBarAutoHideTimeout)),
		showFSInfoSig:       ui.NewSignal(cfg.Bool(config.KeyDisplayTimeAndBatteryInFullScreen)),
		timeMillisecondsSig: ui.NewSignal(cfg.Bool(config.KeyShowTimeMilliseconds)),
		hideCursorSig:       ui.NewSignal(cfg.Bool(config.KeyHideCursorDuringPlayback)),
		cursorIdleSig:       ui.NewSignal(false),
		useMediaTitleSig:    ui.NewSignal(cfg.Bool(config.KeyUseMediaTitle)),
		maxVolumeSig:        ui.NewSignal(float64(max(100, cfg.Int(config.KeyMaxVolume)))),
		exactSeekSig:        ui.NewSignal(readEnum[config.SeekOption](cfg, config.KeyUseExactSeek, config.SeekOptionRelative)),
		disablePlayScrSig:   ui.NewSignal(cfg.Bool(config.KeyDisablePlaySliderScrolling)),
		disableVolScrSig:    ui.NewSignal(cfg.Bool(config.KeyDisableVolumeSliderScrolling)),
		blackOutMonSig:      ui.NewSignal(cfg.Bool(config.KeyBlackOutMonitor)),
		disableAnimSig:      ui.NewSignal(cfg.Bool(config.KeyDisableAnimations)),
		showHdrBadgeSig:     ui.NewSignal(cfg.Bool(config.KeyShowHdrBadge)),
		hdrBadgeVisibleSig:  ui.NewSignal(false),
		hdrBadgeTextSig:     ui.NewSignal(""),

		systemDarkSig:       ui.NewSignal(extras.IsDarkSystemTheme()),
		isFullScreenSig:     ui.NewSignal(initialSnap.IsFullScreen),
		isOnTopSig:          ui.NewSignal(initialSnap.IsOnTop || cfg.Bool(config.KeyAlwaysFloatOnTop)),
		controlsVisible:     ui.NewSignal(true),
		controlsHovered:     ui.NewSignal(false),
		volumePopoverOpen:   ui.NewSignal(false),
		sourcePopoverOpen:   ui.NewSignal(false),
		speedPopoverOpen:    ui.NewSignal(false),
		networkPopoverOpen:  ui.NewSignal(false),
		settingsPopoverOpen: ui.NewSignal(false),
		chaptersPopoverOpen: ui.NewSignal(false),
		settingsPopoverPage: ui.NewSignal(components.QuickSettingsPageRoot),
		osdVisibleSig:       ui.NewSignal(false),
		osdMsgSig:           ui.NewSignalFunc(model.OSDMessage{}, nil),
		osdPosSig:           ui.NewSignal(components.OSDTopCenter),
		peekStateSig:        ui.NewSignalFunc(components.ThumbnailPeekState{}, nil),
		fileDragOverSig:     ui.NewSignal(false),
		cropActiveSig:       ui.NewSignal(false),
		cropStateSig:        ui.NewSignal(defaultCropState(initialSnap.VideoWidth, initialSnap.VideoHeight)),
		pipStatusSig:        ui.NewSignal(initialSnap.PIPStatus),

		pluginUISig:            ui.NewSignal[uint64](0),
		pluginRegRev:           ui.NewSignal[uint64](0),
		pluginThemeRev:         ui.NewSignal[uint64](0),
		pluginOverlayRev:       ui.NewSignal[uint64](0),
		pluginStageSig:         ui.NewSignal[*pluginui.StageState](nil),
		pluginOverflowOpen:     ui.NewSignal(false),
		pluginActivePopoverKey: ui.NewSignal(""),
		pluginQuickSubpage:     ui.NewSignal(""),

		embeddedLandscapeSig:   ui.NewSignal(false),
		videoFillSig:           ui.NewSignal(false),
		touchHUDSig:            ui.NewSignal(TouchHUDState{}),
		touchDoubleTapSig:      ui.NewSignal(TouchDoubleTapState{}),
		touchTempSpeed2xSig:    ui.NewSignal(false),
		touchTempSpeedValSig:   ui.NewSignal(config.ArrowHoldSpeedForward(cfg)),
		touchLockedSig:         ui.NewSignal(false),
		unlockPromptVisibleSig: ui.NewSignal(false),
	}

	w.initBigScreenState()
	w.initReviewStudio()
	w.bindSubscriptions()
	w.wireCoreHandlers()
	w.bindSidebarCoordinator()
	w.bindAgentWindowControl()
	if host, ok := w.sidebars.(interface {
		SetTVPlaylistRow(func() bool, func(ui.Element, func(), bool))
	}); ok {
		host.SetTVPlaylistRow(w.isBigScreen, w.bindTVPlaylistRow)
	}
	if host, ok := w.sidebars.(interface {
		SetTVOnlineSubtitleControl(func(ui.Element, func(), bool))
	}); ok {
		host.SetTVOnlineSubtitleControl(w.bindTVOnlineSubtitleControl)
	}
	if subHost, ok := w.sidebars.(interface{ SetOnSubtitlesRequested(func()) }); ok {
		subHost.SetOnSubtitlesRequested(w.togglePrimarySubtitlePopover)
	}
	if audioHost, ok := w.sidebars.(interface{ SetOnAudioRequested(func()) }); ok {
		audioHost.SetOnAudioRequested(w.toggleAudioTrackPopover)
	}
	if chapHost, ok := w.sidebars.(interface{ SetOnChaptersRequested(func()) }); ok {
		chapHost.SetOnChaptersRequested(w.toggleChaptersPopover)
	}
	if videoHost, ok := w.sidebars.(interface{ SetOnVideoRequested(func()) }); ok {
		videoHost.SetOnVideoRequested(w.openVideoSettings)
	}
	if belowHost, ok := w.sidebars.(interface{ SetBelowWindowHeader(bool) }); ok {
		belowHost.SetBelowWindowHeader(true)
	}
	if ctrl, ok := w.sidebars.(*sidebar.Controller); ok {
		ctrl.BindPlayerAppearance(w.leftPlayerSidebar, w.palette)
	}
	if mobileHost, ok := w.sidebars.(interface{ SetMobileOverlayFunc(func() bool) }); ok {
		mobileHost.SetMobileOverlayFunc(w.isMobileChrome)
	}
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
		Title:                  w.windowTitle(),
		Width:                  defaultWindowWidth,
		Height:                 defaultWindowHeight,
		MinWidth:               minWindowWidth,
		MinHeight:              minWindowHeight,
		TitleBarStyle:          mygo.TitleBarHiddenInset,
		TitleBarHeight:         38,
		HideWindowButtons:      studio.UseCustomWindowControlsForOS(w.goos),
		BackgroundColor:        "#000000",
		AlwaysOnTop:            onTop,
		FullScreen:             w.cfg.Bool(config.KeyFullScreenWhenOpen),
		ConsumeActivationClick: true,
		Content:                ui.View(func() { ui.Show(w.desktopMounted.Get, w.view) }),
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
		w.review.altHeld.Store(false)
		w.cancelArrowHold(false)
		w.cancelTouchGesture()
		w.endTempSpeed2x()
		if !w.IsEmbedded() && w.cfg.Bool(config.KeyPauseWhenInactive) && w.core != nil && w.core.Info.Snapshot().State == model.StatePlaying {
			_ = w.core.Pause()
		}
	})
	win.OnMinimize(w.onMinimize)
	win.OnClosed(func() {
		w.cleanup()
	})

	// The first show can synchronously mount the view and query the window controls.
	win.SetWindowButtonsTheme(mygo.ThemeDark)

	// Apply saved initial window geometry if configured; otherwise fit initial video aspect cleanly.
	if rawGeom := w.cfg.String(config.KeyInitialWindowSizePosition); rawGeom != "" {
		if g, ok := model.ParseGeometry(rawGeom); ok {
			w.positioner.Apply(win, g)
		}
	}
	w.bindAspectLock(win)
	w.bindTrackpad(win)
}

// Window returns the underlying *mygo.Window (nil if not yet opened).
// When mounted in single-window embedded mode, returns the host root window.
func (w *MainWindow) Window() *mygo.Window {
	w.mu.Lock()
	win := w.win
	embedded := w.embedded
	hostWin := w.embeddedHostWin
	w.mu.Unlock()
	if embedded && hostWin != nil {
		return hostWin()
	}
	return win
}

// Show displays and focuses the main window (opening it first if needed).
func (w *MainWindow) Show() {
	if w.IsEmbedded() {
		return
	}
	if win := w.Window(); win != nil && !win.IsDestroyed() {
		win.Show()
		return
	}
	w.Open()
}

// Close closes the main window and tears down blackout windows, PiP, and subscriptions.
func (w *MainWindow) Close() {
	if w.IsEmbedded() {
		w.cleanup()
		w.requestEmbeddedClose()
		// Release the parked desktop window if playback ended in Big Screen.
		w.mu.Lock()
		win := w.win
		w.mu.Unlock()
		if win != nil && !win.IsDestroyed() {
			win.Close()
		}
		return
	}
	w.closeBlackoutWindows()
	w.ExitPIP()
	w.mu.Lock()
	win := w.win
	w.mu.Unlock()
	if win != nil && !win.IsDestroyed() {
		win.Close()
	} else {
		w.cleanup()
	}
}

// SetFullScreen enters or exits fullscreen mode, managing multi-monitor blackout windows.
func (w *MainWindow) SetFullScreen(full bool) {
	w.setAspectAwareFullScreen(full)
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

// ExitPIP closes a desktop picture-in-picture window before handing playback
// to the single-window TV route.
func (w *MainWindow) ExitPIP() {
	w.mu.Lock()
	pip := w.pip
	w.mu.Unlock()
	if pip != nil && pip.Status() != platform.PIPNotInPIP {
		pip.Exit()
	}
}

// TogglePIP toggles Picture-in-Picture mode via actions or built-in platform.PIPController.
func (w *MainWindow) TogglePIP() { w.togglePIP(false) }

func (w *MainWindow) togglePIP(fromMinimize bool) {
	if platform.IsTVOrBigScreen() && !platform.IsMobile() {
		// Keep explicit PiP requests inside Welcome. A parked desktop
		// window's minimize event must never minimize the current route.
		if !fromMinimize && w.IsEmbedded() && !w.closed.Load() && w.actions.ToggleMusicMode != nil {
			w.actions.ToggleMusicMode(w.core)
		}
		return
	}
	if w.actions.TogglePIP != nil {
		w.actions.TogglePIP(w.core)
		return
	}
	if platform.IsMobile() && mobilebridge.Available() && w.core != nil && !w.closed.Load() {
		snap := w.core.Info.Snapshot()
		vw, vh := snap.VideoWidth, snap.VideoHeight
		if vw <= 0 || vh <= 0 {
			vw, vh = 16, 9
		}
		go func(width, height int) {
			_ = mobilebridge.EnterPiP(context.Background(), width, height)
		}(vw, vh)
		return
	}
	if !mygo.App.IsReady() || w.core == nil || w.closed.Load() {
		return
	}
	w.dispatch(func() {
		if platform.IsTVOrBigScreen() && !platform.IsMobile() {
			return
		}
		w.mu.Lock()
		active := w.pip
		w.mu.Unlock()
		if active != nil {
			if !fromMinimize {
				active.Exit()
			}
			return
		}

		snap := w.core.Info.Snapshot()
		aspect := playbackAspect(snap, true, false)
		if aspect <= 0 {
			if snap.IsAudioOnly != model.MediaIsAudio || !fromMinimize {
				return
			}
			aspect = 16.0 / 9
		}
		behavior := platform.PIPHideMainWindow
		switch readEnum[config.WindowBehaviorWhenPip](w.cfg, config.KeyWindowBehaviorWhenPip, config.WindowBehaviorWhenPipHide) {
		case config.WindowBehaviorWhenPipDoNothing:
			behavior = platform.PIPKeepMainWindow
		case config.WindowBehaviorWhenPipMinimize:
			behavior = platform.PIPMinimizeMainWindow
		}
		vp := w.core.VideoPlayer()
		var pip platform.PIPController
		pip = platform.NewPIPController(platform.PIPOptions{
			MainWindow:         w.Window(),
			MainWindowBehavior: behavior,
			Aspect:             aspect,
			DisableAnimations:  w.cfg.Bool(config.KeyDisableAnimations),
			PauseOnEnter:       w.cfg.Bool(config.KeyPauseWhenPip),
			PauseOnMinimize:    w.cfg.Bool(config.KeyPauseWhenMinimized),
			SetPaused: func(paused bool) {
				if paused {
					_ = w.core.Pause()
				} else {
					_ = w.core.Play()
				}
			},
			OnStatus: func(st platform.PIPStatus) {
				if st == platform.PIPNotInPIP {
					w.mu.Lock()
					w.pip = nil
					w.mu.Unlock()
					if fromMinimize && !w.closed.Load() {
						if main := w.Window(); main != nil && !main.IsDestroyed() && main.IsMinimized() {
							main.Restore()
						}
					}
				}
				w.pipStatusSig.Set(st)
				w.core.Info.Update(func(s *player.Snapshot) { s.PIPStatus = st })
			},
			Window: mygo.WindowOptions{
				Title:     w.windowTitle(),
				MinWidth:  160,
				MinHeight: 90,
				Content:   ui.View(func() { w.renderPIP(vp, pip) }),
			},
		})
		w.mu.Lock()
		w.pip = pip
		w.mu.Unlock()
		if err := pip.Enter(); err != nil {
			w.mu.Lock()
			w.pip = nil
			w.mu.Unlock()
		}
	})
}

func (w *MainWindow) renderVideoPicture() {
	if w.core == nil {
		return
	}
	// Creating the video surface can initialize mpv. Mount it when playback
	// starts so an empty player can show while its media is being prepared.
	ui.Show(func() bool {
		snap := w.structSnapSig.Get()
		return snap.PlaybackGeneration != 0 || (snap.State >= model.StateLoading && snap.State <= model.StatePaused)
	}, func() {
		ui.Video(w.core.VideoPlayer()).
			Fit(ui.Contain).
			Style(s.Width(s.Fill), s.Height(s.Fill))
	})
}

func (w *MainWindow) renderPIP(vp *ui.VideoPlayer, pip platform.PIPController) {
	audioOnly := ui.NewMemo(func() bool {
		snap := w.snapSig.Get()
		return snap.IsAudioOnly == model.MediaIsAudio && len(snap.VideoTracks) == 0
	})
	paused := ui.NewMemo(func() bool {
		return w.snapSig.Get().State == model.StatePaused
	})
	muted := ui.NewMemo(func() bool {
		return w.snapSig.Get().Muted
	})
	volume := ui.NewMemo(func() float64 {
		return w.snapSig.Get().Volume
	})
	position := ui.NewMemo(func() float64 {
		return w.snapSig.Get().Position
	})
	duration := ui.NewMemo(func() float64 {
		return w.snapSig.Get().Duration
	})
	progress := ui.NewMemo(func() float64 {
		snap := w.snapSig.Get()
		if snap.Duration <= 0 || math.IsNaN(snap.Position) || math.IsNaN(snap.Duration) {
			return 0
		}
		r := snap.Position / snap.Duration
		if r < 0 {
			return 0
		}
		if r > 1 {
			return 1
		}
		return math.Round(r*400) / 400
	})

	var onToggleMute func()
	var onSeek func(float64)
	if w.core != nil {
		onToggleMute = func() { _ = w.core.ToggleMute() }
		onSeek = func(ratio float64) {
			dur := duration.Peek()
			if dur <= 0 || math.IsNaN(dur) || math.IsInf(dur, 0) {
				return
			}
			_ = w.core.SeekTo(clamp01(ratio) * dur)
		}
	}

	platform.RenderPIPHUD(platform.PIPHUDProps{
		Video:     vp,
		Title:     w.windowTitle,
		AudioOnly: audioOnly.Get,
		Paused:    paused.Get,
		Muted:     muted.Get,
		Volume:    volume.Get,
		Progress:  progress.Get,
		Position:  position.Get,
		Duration:  duration.Get,
		StreamStatus: func() string {
			snap := w.snapSig.Get()
			if snap.CanSeek() {
				return ""
			}
			if snap.Live {
				return i18n.T("welcome.card.live")
			}
			return i18n.T("osc.network.title")
		},
		DisableAnimations: w.cfg != nil && w.cfg.Bool(config.KeyDisableAnimations),
		OnTogglePlay: func() {
			nextPaused := !paused.Peek()
			if pip != nil {
				pip.SetPaused(nextPaused)
				return
			}
			if w.core != nil {
				_ = w.core.TogglePause()
			}
		},
		OnToggleMute: onToggleMute,
		OnSeek:       onSeek,
		OnReturn: func() {
			if pip != nil {
				pip.Exit()
			}
		},
		OnClose: func() {
			if pip != nil {
				pip.SetPaused(true)
				pip.Exit()
				return
			}
			if w.core != nil {
				_ = w.core.Pause()
			}
		},
	})
}

// ShowOSD displays an OSD notification message and arms the auto-fade timer.
func (w *MainWindow) ShowOSD(msg model.OSDMessage) {
	if !w.shouldDisplayOSD(msg) {
		return
	}
	w.dispatch(func() {
		w.osdMsgSig.Set(msg)
		w.osdVisibleSig.Set(true)
		if msg.Duration < 0 {
			w.cancelOSDFade()
		} else {
			w.scheduleOSDFade(msg.Duration)
		}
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
		if w.cropActiveSig.Peek() || w.IsTouchLocked() {
			return
		}
		w.controlsVisible.Set(true)
		w.scheduleControlsAutoHide()
	})
}

// fadeInControlsFromPointerMove runs inline on the UI thread and throttles
// auto-hide timer resets to 250ms while controls are already visible so 120Hz
// mouse movement over the video stage does not churn timers on every pixel.
func (w *MainWindow) fadeInControlsFromPointerMove() {
	if w.cropActiveSig.Peek() || w.IsTouchLocked() {
		return
	}
	w.mu.Lock()
	ctx := w.viewCtx
	hasTimer := w.fadeCancel != nil
	lastReset := w.lastFadeReset
	w.mu.Unlock()
	if w.controlsVisible.Peek() && !w.cursorIdleSig.Peek() && hasTimer && ctx != nil {
		now := ctx.Now()
		if !lastReset.IsZero() && now.Sub(lastReset) < 250*time.Millisecond {
			return
		}
	}
	w.controlsVisible.Set(true)
	w.scheduleControlsAutoHide()
}

// FadeOutControls hides the titlebar & OSC unless an OSC popover is open or
// the user is actively scrubbing the timeline.
func (w *MainWindow) FadeOutControls() {
	w.dispatch(func() {
		w.cancelControlsAutoHide()
		if w.anyOSCPopoverOpenPeek() || w.scrubbingTimeline {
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
			Title:           i18n.T("window.blackout"),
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

func (w *MainWindow) cleanup() {
	w.CancelPlaybackPreparation()
	if !w.closed.CompareAndSwap(false, true) {
		return
	}
	w.closeBlackoutWindows()
	w.cancelControlsAutoHide()
	w.cancelOSDFade()
	w.cancelHDRBadgeFade()
	w.cancelPendingSingleClick()
	w.clearRecentSingleClick()
	w.cancelArrowHold(false)
	w.cancelTouchGesture()
	w.cancelTouchDoubleTap()
	w.cancelUnlockPrompt()
	w.cleanupBigScreenState()
	w.unbindSidebarCoordinator()
	w.cleanupPluginUI()

	w.mu.Lock()
	unsubs := w.unsubs
	pip := w.pip
	w.unsubs = nil
	w.viewCtx = nil
	w.mu.Unlock()

	if pip != nil {
		pip.Exit()
	}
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

// PostToView queues an update on the mounted view's host, which can exist
// even when there is no desktop event loop. It reports whether it was queued.
func (w *MainWindow) PostToView(fn func()) bool {
	w.mu.Lock()
	ctx := w.viewCtx
	w.mu.Unlock()
	if ctx == nil {
		return false
	}
	ctx.Post(fn)
	return true
}

// Player observers can run on mpv's event goroutine. Post their writes to
// the view's host so they cannot mutate MyGo's reactive graph during a frame.
func (w *MainWindow) postPlayerUpdate(fn func()) {
	if !w.PostToView(fn) {
		w.dispatch(fn)
	}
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
			if !w.snapPostQueued.CompareAndSwap(false, true) {
				return
			}
			w.postPlayerUpdate(func() {
				w.snapPostQueued.Store(false)
				snap := w.core.PlaybackView()
				previous := w.snapSig.Peek()
				w.refreshTimelinePreview(previous, snap)
				w.snapSig.Set(snap)
				w.syncSplitSnapshot(snap)
				w.updateHDRBadgeForSnapshot(previous, snap)
				if snap.CurrentURL != previous.CurrentURL && w.bigScreen.backGuard != nil {
					w.bigScreen.backGuard.Reset()
				}
				if snap.State == model.StatePlaying && previous.State != model.StatePlaying {
					if !w.isMobileChromePeek() || w.controlsVisible.Peek() {
						w.scheduleControlsAutoHide()
					}
					w.WakeOLEDDimmer()
				} else if snap.State != previous.State || snap.IsAudioOnly != previous.IsAudioOnly {
					if w.isMobileChromePeek() && snap.State != model.StatePlaying {
						w.cancelControlsAutoHide()
					}
					w.rescheduleOLEDDimmer()
				}
				if snap.PIPStatus == platform.PIPInPIP {
					w.mu.Lock()
					pip := w.pip
					w.mu.Unlock()
					if pip != nil {
						pip.SetAspect(playbackAspect(snap, true, false))
					}
				}
				if snap.IsFullScreen != w.isFullScreenSig.Peek() {
					w.isFullScreenSig.Set(snap.IsFullScreen)
				}
				if snap.IsOnTop != w.isOnTopSig.Peek() {
					w.isOnTopSig.Set(snap.IsOnTop)
				}
				if titleInputsChanged(previous, snap) {
					w.syncWindowTitle(titleFromSnapshot(snap, w.useMediaTitleSig.Peek()))
				}
				if win := w.Window(); win != nil && !win.IsDestroyed() {
					if aspectLockInputsChanged(previous, snap) {
						w.syncAspectLock()
					}
				}
			})
		}))
		add(w.core.Info.OnOSD(func(msg model.OSDMessage) {
			w.postPlayerUpdate(func() { w.ShowOSD(msg) })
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
	sub(config.KeyEnableControlBarAutoHide, func() {
		w.oscAutoHideSig.Set(w.cfg.Bool(config.KeyEnableControlBarAutoHide))
		w.scheduleControlsAutoHide()
	})
	sub(config.KeyControlBarAutoHideTimeout, func() {
		w.oscTimeoutSig.Set(w.cfg.Float(config.KeyControlBarAutoHideTimeout))
		w.scheduleControlsAutoHide()
	})
	sub(config.KeyDisplayTimeAndBatteryInFullScreen, func() { w.showFSInfoSig.Set(w.cfg.Bool(config.KeyDisplayTimeAndBatteryInFullScreen)) })
	sub(config.KeyShowTimeMilliseconds, func() { w.timeMillisecondsSig.Set(w.cfg.Bool(config.KeyShowTimeMilliseconds)) })
	sub(config.KeyHideCursorDuringPlayback, func() {
		w.hideCursorSig.Set(w.cfg.Bool(config.KeyHideCursorDuringPlayback))
		w.scheduleControlsAutoHide()
	})
	sub(config.KeyUseMediaTitle, func() {
		w.useMediaTitleSig.Set(w.cfg.Bool(config.KeyUseMediaTitle))
		w.syncWindowTitle(w.windowTitle())
	})
	sub(config.KeyAppLanguage, func() {
		w.syncWindowTitle(w.windowTitle())
	})
	sub(config.KeyMaxVolume, func() { w.maxVolumeSig.Set(float64(max(100, w.cfg.Int(config.KeyMaxVolume)))) })
	sub(config.KeyUseExactSeek, func() {
		w.exactSeekSig.Set(readEnum[config.SeekOption](w.cfg, config.KeyUseExactSeek, config.SeekOptionRelative))
	})
	sub(config.KeyDisablePlaySliderScrolling, func() { w.disablePlayScrSig.Set(w.cfg.Bool(config.KeyDisablePlaySliderScrolling)) })
	sub(config.KeyDisableVolumeSliderScrolling, func() { w.disableVolScrSig.Set(w.cfg.Bool(config.KeyDisableVolumeSliderScrolling)) })
	sub(config.KeyBlackOutMonitor, func() { w.blackOutMonSig.Set(w.cfg.Bool(config.KeyBlackOutMonitor)) })
	sub(config.KeyDisableAnimations, func() { w.disableAnimSig.Set(w.cfg.Bool(config.KeyDisableAnimations)) })
	sub(config.KeyShowHdrBadge, func() {
		show := w.cfg.Bool(config.KeyShowHdrBadge)
		w.showHdrBadgeSig.Set(show)
		if !show {
			w.hideHDRBadge()
		}
	})
	sub(config.KeySubHdrPeak, func() {
		if w.bigScreen.subHdrPeak != nil {
			w.bigScreen.subHdrPeak.Set(w.cfg.Float(config.KeySubHdrPeak))
		}
	})
	add(platform.WatchTVOrBigScreen(func() {
		w.dispatch(w.syncBigScreenState)
	}))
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
	w.core.Input.WindowScale = w.scaleVideoWindow
	w.core.Input.AppCommand = func(cmd string) bool {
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
			w.openVideoSettings()
			return true
		case "audio-panel":
			w.toggleAudioTrackPopover()
			return true
		case "sub-panel":
			w.togglePrimarySubtitlePopover()
			return true
		case "playlist-panel":
			w.toggleSidebarTab(appuib.SidebarPlaylist)
			return true
		case "transcript-panel":
			w.toggleSidebarTab(appuib.SidebarTranscript)
			return true
		case "chapter-panel", "chapters-panel":
			w.toggleChaptersPopover()
			return true
		case "interactive-crop":
			w.EnterInteractiveCrop()
			return true
		case "screenshot":
			if w.core != nil {
				w.takeScreenshot()
				return true
			}
		}
		return false
	}
}

func (w *MainWindow) takeScreenshot() {
	if w.core == nil {
		return
	}
	includeSub := w.cfg != nil && w.cfg.Bool(config.KeyScreenshotIncludeSubtitle)
	_ = w.core.Screenshot(includeSub)
}

// Keep the native narrow overlay and remote-control focus order. Reverse only
// the docked row so the video surface survives a live layout change.
func (w *MainWindow) leftPlayerSidebar() bool {
	_ = w.pluginThemeRev.Get()
	w.mu.Lock()
	tm, ctx := w.pluginThemes, w.viewCtx
	w.mu.Unlock()
	if tm == nil || tm.Layout().PlayerSidebar != "left" || w.isMobileChrome() || w.isBigScreen() {
		return false
	}
	return ctx != nil && ctx.Size().Get().Width >= sidebar.SidebarOverlayBreakpoint
}

func (w *MainWindow) palette() theme.Palette {
	dark := w.systemDarkSig.Get()
	w.mu.Lock()
	ctx := w.viewCtx
	tm := w.pluginThemes
	w.mu.Unlock()
	if ctx != nil {
		dark = ctx.Theme().Dark
	}
	if tm != nil {
		_ = w.pluginThemeRev.Get()
		return tm.ResolveCinemaPalette(w.themePrefSig.Get(), dark)
	}
	return theme.ResolvePalette(w.themePrefSig.Get(), dark)
}

func (w *MainWindow) anyOSCPopoverOpen() bool {
	return (w.volumePopoverOpen != nil && w.volumePopoverOpen.Get()) ||
		(w.sourcePopoverOpen != nil && w.sourcePopoverOpen.Get()) ||
		(w.speedPopoverOpen != nil && w.speedPopoverOpen.Get()) ||
		(w.networkPopoverOpen != nil && w.networkPopoverOpen.Get()) ||
		(w.settingsPopoverOpen != nil && w.settingsPopoverOpen.Get()) ||
		(w.chaptersPopoverOpen != nil && w.chaptersPopoverOpen.Get()) ||
		(w.pluginOverflowOpen != nil && w.pluginOverflowOpen.Get()) ||
		(w.pluginActivePopoverKey != nil && w.pluginActivePopoverKey.Get() != "")
}

func (w *MainWindow) anyOSCPopoverOpenPeek() bool {
	return (w.volumePopoverOpen != nil && w.volumePopoverOpen.Peek()) ||
		(w.sourcePopoverOpen != nil && w.sourcePopoverOpen.Peek()) ||
		(w.speedPopoverOpen != nil && w.speedPopoverOpen.Peek()) ||
		(w.networkPopoverOpen != nil && w.networkPopoverOpen.Peek()) ||
		(w.settingsPopoverOpen != nil && w.settingsPopoverOpen.Peek()) ||
		(w.chaptersPopoverOpen != nil && w.chaptersPopoverOpen.Peek()) ||
		(w.pluginOverflowOpen != nil && w.pluginOverflowOpen.Peek()) ||
		(w.pluginActivePopoverKey != nil && w.pluginActivePopoverKey.Peek() != "")
}

func (w *MainWindow) closeOSCPopovers() {
	if w.volumePopoverOpen != nil && w.volumePopoverOpen.Peek() {
		w.volumePopoverOpen.Set(false)
	}
	if w.sourcePopoverOpen != nil && w.sourcePopoverOpen.Peek() {
		w.sourcePopoverOpen.Set(false)
	}
	if w.speedPopoverOpen != nil && w.speedPopoverOpen.Peek() {
		w.speedPopoverOpen.Set(false)
	}
	if w.networkPopoverOpen != nil && w.networkPopoverOpen.Peek() {
		w.networkPopoverOpen.Set(false)
	}
	if w.settingsPopoverOpen != nil && w.settingsPopoverOpen.Peek() {
		w.settingsPopoverOpen.Set(false)
	}
	if w.chaptersPopoverOpen != nil && w.chaptersPopoverOpen.Peek() {
		w.chaptersPopoverOpen.Set(false)
	}
	if w.pluginOverflowOpen != nil && w.pluginOverflowOpen.Peek() {
		w.pluginOverflowOpen.Set(false)
	}
	if w.pluginActivePopoverKey != nil && w.pluginActivePopoverKey.Peek() != "" {
		w.pluginActivePopoverKey.Set("")
	}
}

func (w *MainWindow) openVideoSettings() {
	if w.settingsPopoverPage != nil {
		w.closeSettingsPopover()
	}
	w.closeOSCPopovers()
	if w.actions.OpenSettingsWindow != nil {
		w.actions.OpenSettingsWindow("video")
	}
}

func (w *MainWindow) isAnySidebarOpenTracked() bool {
	if w.sidebars == nil {
		return false
	}
	type trackedSidebarHost interface {
		IsAnyShowingTracked() bool
	}
	if th, ok := w.sidebars.(trackedSidebarHost); ok {
		return th.IsAnyShowingTracked()
	}
	return w.sidebars.IsAnyShowing()
}

func (w *MainWindow) isSidebarShowingTracked(tab appuib.SidebarTab) bool {
	if w.sidebars == nil {
		return false
	}
	type trackedTabSidebarHost interface {
		IsShowingTracked(appuib.SidebarTab) bool
	}
	if th, ok := w.sidebars.(trackedTabSidebarHost); ok {
		return th.IsShowingTracked(tab)
	}
	if !w.isAnySidebarOpenTracked() {
		return false
	}
	return w.sidebars.IsShowing(tab)
}

func (w *MainWindow) isSidebarOccupyingStageTracked() bool {
	if w.isAnySidebarOpenTracked() {
		return true
	}
	type trackedSlotSidebarHost interface {
		SlotWidthTracked() float32
	}
	if slotHost, ok := w.sidebars.(trackedSlotSidebarHost); ok {
		return slotHost.SlotWidthTracked() > 0
	}
	return false
}

func (w *MainWindow) shouldShowFadeableControls() bool {
	if w.cropActiveSig.Get() {
		return false
	}
	if w.touchLockedSig != nil && w.touchLockedSig.Get() {
		return false
	}
	if w.anyOSCPopoverOpen() {
		return true
	}
	return w.controlsVisible.Get()
}

func (w *MainWindow) shouldDisplayOSD(msg model.OSDMessage) bool {
	if !w.cfg.Bool(config.KeyEnableOSD) {
		return false
	}
	if msg.Type == model.OSDSpeed && (w.suppressTempSpeedOSD.Load() || w.IsTouchTempSpeed2xActive() || w.IsTempSpeed2xActive()) {
		return false
	}
	if msg.Type == model.OSDVolume && w.TouchHUD().Active && w.TouchHUD().Kind == touchGestureVolume {
		return false
	}
	switch msg.Type {
	case model.OSDFileStart:
		return !w.cfg.Bool(config.KeyDisableOSDFileStartMsg)
	case model.OSDPause, model.OSDResume:
		return !w.cfg.Bool(config.KeyDisableOSDPauseResumeMsgs)
	case model.OSDSeek:
		return !w.cfg.Bool(config.KeyDisableOSDSeekMsg)
	case model.OSDSpeed:
		return !w.cfg.Bool(config.KeyDisableOSDSpeedMsg)
	}
	return true
}

const mobileControlsAutoHideMinTimeoutSec = 4.5

func (w *MainWindow) isAnySidebarOpenPeek() bool {
	return w.sidebars != nil && w.sidebars.IsAnyShowing()
}

func (w *MainWindow) scheduleControlsAutoHide() {
	w.cancelControlsAutoHide()
	if w.cursorIdleSig.Peek() {
		w.cursorIdleSig.Set(false)
	}
	if w.isMobileChromePeek() {
		// On mobile, never auto-hide while paused/loading/buffering, or while any
		// mobile sheet/popover, sidebar drawer, or timeline scrub is active.
		if !w.oscAutoHideSig.Peek() ||
			w.snapSig.Peek().State != model.StatePlaying ||
			w.cropActiveSig.Peek() ||
			w.anyOSCPopoverOpenPeek() ||
			w.isAnySidebarOpenPeek() ||
			w.scrubbingTimeline {
			return
		}
		timeout := w.oscTimeoutSig.Peek()
		if timeout < mobileControlsAutoHideMinTimeoutSec {
			timeout = mobileControlsAutoHideMinTimeoutSec
		}
		w.mu.Lock()
		ctx := w.viewCtx
		w.mu.Unlock()
		if ctx == nil {
			return
		}
		cancel := ctx.After(time.Duration(timeout*float64(time.Second)), func() {
			if w.isMobileChromePeek() &&
				w.oscAutoHideSig.Peek() &&
				w.snapSig.Peek().State == model.StatePlaying &&
				!w.cropActiveSig.Peek() &&
				!w.anyOSCPopoverOpenPeek() &&
				!w.isAnySidebarOpenPeek() &&
				!w.scrubbingTimeline {
				w.controlsVisible.Set(false)
				w.clearThumbnailPeek()
			}
		})
		w.mu.Lock()
		w.fadeCancel = cancel
		w.lastFadeReset = ctx.Now()
		w.mu.Unlock()
		return
	}
	cursorCanHide := w.cursorMovedOnStage && w.hideCursorSig.Peek() && w.snapSig.Peek().State == model.StatePlaying
	if (!w.oscAutoHideSig.Peek() && !cursorCanHide) || w.cropActiveSig.Peek() || w.anyOSCPopoverOpenPeek() || w.scrubbingTimeline {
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
		if !w.cropActiveSig.Peek() && !w.anyOSCPopoverOpenPeek() && !w.scrubbingTimeline {
			if w.cursorMovedOnStage && w.hideCursorSig.Peek() && w.snapSig.Peek().State == model.StatePlaying {
				w.cursorIdleSig.Set(true)
			}
			w.updateCollapsedSidebarEdgeHover(0, 0, false)
			if w.oscAutoHideSig.Peek() {
				w.controlsVisible.Set(false)
				w.clearThumbnailPeek()
			}
		}
	})
	w.mu.Lock()
	w.fadeCancel = cancel
	w.lastFadeReset = ctx.Now()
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
	if w.isTouchGestureEnabled() || w.isMobileChromePeek() {
		return
	}
	w.controlsHovered.Set(in)
	if in {
		w.FadeInControls()
	} else if w.controlsVisible.Peek() {
		w.scheduleControlsAutoHide()
	}
}

func (w *MainWindow) clearThumbnailPeek() {
	w.cancelTimelinePreview()
	st := w.peekStateSig.Peek()
	if st.Visible {
		st.Visible = false
		st.Thumbnail = nil
		w.peekStateSig.Set(st)
	}
}

func (w *MainWindow) windowTitle() string {
	return titleFromSnapshot(w.snapSig.Peek(), w.useMediaTitleSig.Peek())
}

func (w *MainWindow) isMobileOS() bool {
	if w == nil {
		return platform.IsMobile()
	}
	if w.goos != "" {
		return w.goos == "ios" || w.goos == "android"
	}
	return platform.IsMobile()
}

func (w *MainWindow) isIOSPlatform() bool {
	if w == nil {
		return runtime.GOOS == "ios"
	}
	if w.goos != "" {
		return w.goos == "ios"
	}
	return runtime.GOOS == "ios"
}

func (w *MainWindow) topCenterOverlayInset(titleBar ui.Reader[ui.TitleBar], safeArea ui.Reader[ui.Insets], reserved ui.Reader[ui.Reserved], headerDocked ui.Reader[bool], stageSize ui.Reader[ui.Size]) float32 {
	if headerDocked != nil && headerDocked.Get() {
		return 14
	}
	var stageW, stageH float32
	if stageSize != nil {
		sz := stageSize.Get()
		stageW, stageH = sz.Width, sz.Height
	}
	var safe ui.Insets
	if safeArea != nil {
		safe = safeArea.Get()
	}
	if w.isBigScreen() {
		_, padY := ComputeTVOverscanPadding(stageW, stageH)
		return padY
	}
	titlebarShown := !w.cropActiveSig.Get() && !w.isFullScreenSig.Get() &&
		(w.touchLockedSig == nil || !w.touchLockedSig.Get()) &&
		w.shouldShowFadeableControls()
	if w.isMobileChrome() {
		mobileTop, _, _, _ := ComputeMobilePlayerOuterInsets(stageW, stageH, safe)
		top := max(float32(16), mobileTop)
		if titlebarShown && !w.isAnySidebarOpenTracked() {
			top = mobileTop + titlebarMobileButtonSize + 10
		}
		if reserved != nil && stageW > 0 {
			for _, occ := range reserved.Get().Occlusions {
				if occ.W > 0 && occ.H > 0 && occ.X+occ.W > stageW*0.30 && occ.X < stageW*0.70 && occ.Y < 96 {
					top = max(top, occ.Y+occ.H+8)
				}
			}
		}
		return top
	}
	if w.isFullScreenSig.Get() {
		return max(float32(16), safe.Top+12)
	}
	var tb ui.TitleBar
	if titleBar != nil {
		tb = titleBar.Get()
	}
	lay := ComputeTitlebarLayoutWithSafeArea(tb, safe, false, w.goos)
	if titlebarShown {
		return lay.Height + lay.TopOffset + 10
	}
	return max(float32(16), lay.TopOffset+14)
}

// shouldSyncWindowTitle reports whether MainWindow owns a desktop OS title bar
// whose title should mirror active playback media/filename. Mobile embedded
// routes (e.g. iOS native UITabBarController tabs) never have a desktop title
// bar, and calling win.SetTitle on a UIKit tab window overwrites tabBarItem.title.
func (w *MainWindow) shouldSyncWindowTitle() bool {
	return !(w.IsEmbedded() && w.isMobileOS())
}

func (w *MainWindow) syncWindowTitle(title string) {
	if !w.shouldSyncWindowTitle() {
		return
	}
	if w.titleSyncHook != nil {
		w.titleSyncHook(title)
		return
	}
	if win := w.Window(); win != nil && !win.IsDestroyed() {
		if title != win.Title() {
			win.SetTitle(title)
		}
	}
}

func titleFromSnapshot(snap player.Snapshot, useMediaTitle bool) string {
	if title := snap.DisplayTitle(useMediaTitle); title != "" {
		return title
	}
	return "BeePlayer"
}

func titleInputsChanged(prev, next player.Snapshot) bool {
	return prev.PlaybackGeneration != next.PlaybackGeneration ||
		prev.CurrentURL != next.CurrentURL ||
		prev.Title != next.Title ||
		prev.MediaTitle != next.MediaTitle ||
		prev.CurrentPlaylistIndex != next.CurrentPlaylistIndex ||
		prev.State != next.State
}

func aspectLockInputsChanged(prev, next player.Snapshot) bool {
	if prev.PlaybackGeneration != next.PlaybackGeneration ||
		prev.CurrentURL != next.CurrentURL ||
		prev.State != next.State ||
		prev.IsFullScreen != next.IsFullScreen ||
		prev.VideoWidth != next.VideoWidth ||
		prev.VideoHeight != next.VideoHeight ||
		prev.DisplayWidth != next.DisplayWidth ||
		prev.DisplayHeight != next.DisplayHeight ||
		prev.VideoAspect != next.VideoAspect ||
		prev.VideoRotation != next.VideoRotation ||
		prev.DisplayRotation != next.DisplayRotation ||
		prev.Rotation != next.Rotation ||
		prev.Aspect != next.Aspect ||
		prev.Crop != next.Crop {
		return true
	}
	pw, ph := playbackVideoSize(prev)
	nw, nh := playbackVideoSize(next)
	return pw != nw || ph != nh
}

// view builds BeePlayer's side-by-side HStack main window layout inside MyGo's native scene graph:
//   - Left (Flex 1) — Video Stage (ZStack):
//     1. Edge-to-edge video layer (ui.Video(core.VideoPlayer()).Fit(ui.Contain))
//     2. Plugin overlay hook (actions.RenderPluginOverlay)
//     3. Interactive Crop overlay (when active)
//     4. Dark-gradient Header + Cinema Bottom Control Bar + ThumbnailPeek + OSD + BufferIndicator + AdditionalInfo
//     5. Right-edge playlist drag-reveal drop zone (when sidebar is closed)
//   - Right (docked sibling, width = sidebarWidth when open) — Unified Right Sidebar (sidebars.RenderTrailing)
//     The sidebar can expand the window to preserve the video stage size.
func (w *MainWindow) view() {
	c := ui.Current()
	w.mu.Lock()
	w.viewCtx = c
	w.mu.Unlock()

	// Propagate direct snapSig.Set writes (e.g. tests) into the split reactive signals
	// so structural UI subscribers stay insulated from 10Hz Position/telemetry updates.
	ui.Effect(func() {
		w.syncSplitSnapshot(w.snapSig.Get())
	})

	ui.OnCleanup(func() {
		w.clearThumbnailPeek()
		w.cancelControlsAutoHide()
		w.cancelOSDFade()
		w.cancelHDRBadgeFade()
		w.cancelPendingSingleClick()
		w.clearRecentSingleClick()
		w.cancelTouchGesture()
		w.cancelTouchDoubleTap()
		w.cancelUnlockPrompt()
		w.cancelBackGuardToast()
		w.cancelOLEDDimmerTimers()
		w.mu.Lock()
		if w.viewCtx == c {
			w.viewCtx = nil
		}
		w.mu.Unlock()
	})

	w.bindMobileSystemBars()

	// Schedule initial controls auto-hide once the view context is active so
	// idle playback controls fade out even before the first pointer event.
	c.Post(func() {
		if w.controlsVisible.Peek() {
			w.scheduleControlsAutoHide()
		}
		w.updateHDRBadgeForSnapshot(player.Snapshot{}, w.snapSig.Peek())
	})

	// Pause OSC auto-hide while any OSC popover is open, and resume when closed.
	ui.Watch(w.anyOSCPopoverOpen, func(open, _ bool) {
		if open {
			w.controlsVisible.Set(true)
			w.cursorIdleSig.Set(false)
			w.cancelControlsAutoHide()
			w.resetCollapsedSidebarEdgeHover()
		} else {
			w.scheduleControlsAutoHide()
		}
	})

	// On mobile, keep controls alive while a sidebar drawer is open and
	// resume auto-hide (if playing and visible) once it closes.
	if th, ok := w.sidebars.(interface{ IsAnyShowingTracked() bool }); ok {
		ui.Watch(th.IsAnyShowingTracked, func(open, _ bool) {
			if !w.isMobileChromePeek() {
				return
			}
			if open {
				w.cancelControlsAutoHide()
			} else if w.controlsVisible.Peek() {
				w.scheduleControlsAutoHide()
			}
		})
	}

	// Reset cascading Quick Settings submenu back to Root whenever it closes (Esc, backdrop tap, etc.).
	ui.Watch(w.settingsPopoverOpen.Get, func(open, prev bool) {
		if !open && prev {
			w.bigScreen.settingsFromRoot = false
			if w.settingsPopoverPage.Peek() != components.QuickSettingsPageRoot {
				w.settingsPopoverPage.Set(components.QuickSettingsPageRoot)
			}
		}
	})

	// Close OSC popovers when entering interactive crop mode.
	ui.Watch(w.cropActiveSig.Get, func(active, _ bool) {
		if active {
			w.closeOSCPopovers()
			w.resetCollapsedSidebarEdgeHover()
		}
	})

	// Follow animations preference reactively.
	ui.Effect(func() {
		if w.disableAnimSig.Get() {
			c.SetMotion(ui.MotionReduced)
		} else {
			c.SetMotion(ui.MotionSystem)
		}
	})

	if !w.IsEmbedded() {
		studio.BindTVZoom(w.isBigScreen)
	}
	// Enable spatial D-pad / gamepad focus navigation whenever TV or Big Screen mode is active.
	ui.Effect(func() {
		c.SetSpatialFocus(w.isBigScreen())
	})

	// Sync MyGo's context theme with BeePlayer's theme preference so Liquid Glass
	// shaders render authentic dark glass in Dark mode even if macOS is in Light mode.
	// In Big Screen mode, clear Focus to Transparent so MyGo never paints a default
	// square focus ring on top of custom 10-foot focus visuals.
	ui.Effect(func() {
		bigScreen := w.isBigScreen()
		pref := w.themePrefSig.Get()
		_ = w.pluginThemeRev.Get()
		w.mu.Lock()
		tm := w.pluginThemes
		w.mu.Unlock()
		var style appearance.Style
		if tm != nil {
			pref = tm.EffectiveBase(pref)
			style = tm.ResolveCinemaPalette(pref, w.systemDarkSig.Get()).Appearance
		}
		light := func() *ui.Theme { return style.Theme(studio.SuppressFocusRingTheme(ui.LightTheme(), bigScreen)) }
		dark := func() *ui.Theme { return style.Theme(studio.SuppressFocusRingTheme(ui.DarkTheme(), bigScreen)) }
		switch pref {
		case config.ThemeDark:
			c.SetTheme(dark())
		case config.ThemeLight:
			c.SetTheme(light())
		default:
			if bigScreen || style != (appearance.Style{}) {
				c.SetThemes(light(), dark())
			} else {
				c.SetThemes(nil, nil)
			}
		}
	})

	winSize := c.Size()
	titleBar := c.TitleBar()
	safeArea := c.SafeArea()
	reserved := c.Reserved()
	foldMetrics := ui.NewMemo(func() TabletopFoldMetrics {
		sz := winSize.Get()
		return ComputeTabletopFoldMetrics(reserved.Get(), sz.Width, sz.Height, w.IsEmbedded() || platform.IsMobile())
	})
	foldReserveBottom := ui.NewMemo(func() float32 {
		return foldMetrics.Get().BottomReserve
	})
	sidebarOverlay := ui.NewMemo(func() bool {
		if w.isMobileChrome() {
			return true
		}
		ww := winSize.Get().Width
		return ww > 0 && ww < sidebar.SidebarOverlayBreakpoint
	})
	sidebarActive := ui.NewMemo(w.isSidebarOccupyingStageTracked)
	headerDocked := ui.NewMemo(func() bool {
		if w.isMobileChrome() {
			return false
		}
		return !w.isFullScreenSig.Get() && !w.cropActiveSig.Get() && (sidebarActive.Get() || w.isStudioMode())
	})
	dockedHeaderHeight := ui.NewMemo(func() float32 {
		if !headerDocked.Get() {
			return 0
		}
		lay := ComputeTitlebarLayoutWithSafeArea(titleBar.Get(), safeArea.Get(), false, w.goos)
		return lay.Height + lay.TopOffset
	})

	// Full-bleed edge-to-edge theater root:
	// Using Position(Absolute) + Insets(0) places root in its parent's padding box so standalone
	// windows bleed directly under MyGo's root SafeArea (status bar, Dynamic Island, notch, Home
	// Indicator) with zero top/bottom black bars, while embedded mode fills 100% of PlayerRoute.
	root := ui.Box().
		Focusable().
		FocusRing(false).
		AutoFocus(ui.FocusOptions{PreventScroll: true, NoRing: true}).
		Label("BeePlayer Main Window").
		Style(s.Dynamic(func() s.Attr {
			attrs := []s.Attr{
				s.Position(s.Absolute),
				s.Top(0), s.Right(0), s.Bottom(0), s.Left(0),
				s.Background(s.RGB(0, 0, 0)),
				s.Overflow(s.Clip),
			}
			if w.fileDragOverSig.Get() {
				pal := w.palette()
				attrs = append(attrs, s.BorderWidth(2), s.BorderColor(pal.Accent))
			}
			return s.Of(attrs...)
		}))

	// Keep keyboard shortcuts (arrows, space, etc.) reachable whenever focus
	// is lost (e.g. initial open or after an auto-hiding OSC control unmounts),
	// without stealing focus from overlays or focused controls inside root.
	ui.Effect(func() {
		if !root.FocusWithin() && !c.FocusInOverlay() {
			root.Focus(ui.FocusOptions{PreventScroll: true, NoRing: true})
		}
	})

	w.attachRootInputHandlers(root, c)
	ui.Watch(w.controlsVisible.Get, func(on, _ bool) {
		if !on && w.isBigScreenPeek() && root.FocusWithin() && !w.tvPlaylistShowing() {
			root.Focus(ui.FocusOptions{PreventScroll: true, NoRing: true})
		}
	})
	root.OnKey(func(ev ui.KeyEvent) bool {
		if w.isBigScreenPeek() && !c.FocusTakesText() && !w.cropActiveSig.Peek() && w.tvKey(ev) {
			return true
		}
		if ev.Key == ui.KeyEscape {
			if w.backFloatingAgent() {
				return true
			}
			if w.isBigScreenPeek() {
				return w.handleBigScreenBack()
			}
			if w.anyOSCPopoverOpenPeek() {
				w.closeOSCPopovers()
				return true
			}
			if w.IsEmbedded() {
				w.requestEmbeddedClose()
				return true
			}
		}
		return false
	})

	root.Children(func() {
		w.renderFloatingAgent()
		// Workspace Column reserves the full-width top header band above BOTH Video Stage
		// and Right Sidebar whenever the sidebar is open (windowed), while collapsing to 0
		// for edge-to-edge cinema playback when the sidebar is closed or in fullscreen.
		ui.Column().
			Style(s.Of(
				s.Width(s.Fill),
				s.Height(s.Fill),
				s.MinHeight(0),
				s.Align(s.Stretch),
			)).
			Children(func() {
				ui.Box().
					PassThrough(true).
					Style(s.Dynamic(func() s.Attr {
						return s.Of(
							s.Width(s.Fill),
							s.Height(dockedHeaderHeight.Get()),
							s.NoShrink(true),
						)
					}))

				ui.Row().
					Style(s.Of(
						s.Position(s.Relative),
						s.Dynamic(func() s.Attr { return s.Reverse(w.leftPlayerSidebar()) }),
						s.Width(s.Fill),
						s.Grow(1),
						s.Basis(0),
						s.MinHeight(0),
						s.Align(s.Stretch),
					)).
					Children(func() {
						// The stage fills the space up to the divider. A native drawer frame
						// grows the window and slot by the same amount, keeping that edge fixed.
						videoStage := ui.Box().
							Label("Video Stage").
							Style(s.Dynamic(func() s.Attr {
								cursor := s.CursorDefault
								if w.hideCursorSig.Get() && w.structSnapSig.Get().State == model.StatePlaying &&
									w.cursorIdleSig.Get() && !w.cropActiveSig.Get() {
									cursor = s.CursorNone
								}
								return s.Of(
									s.Grow(1),
									s.Basis(0),
									s.MinWidth(0),
									s.Height(s.Fill),
									s.Background(s.RGB(0, 0, 0)),
									s.Overflow(s.Clip),
									s.Cursor(cursor),
								)
							}))

						w.attachStagePointerHandlers(videoStage, c)

						stageBounds := videoStage.Size()
						type trackedSlotSidebarHost interface {
							SlotWidthTracked() float32
						}
						stageSize := ui.NewMemo(func() ui.Size {
							topInset := dockedHeaderHeight.Get()
							if sidebarOverlay.Get() {
								win := winSize.Get()
								if win.Width > 0 && win.Height > 0 {
									return ui.Size{
										Width:  win.Width,
										Height: max(float32(0), win.Height-topInset),
									}
								}
							}
							if slotHost, ok := w.sidebars.(trackedSlotSidebarHost); ok {
								win := winSize.Get()
								if win.Width > 0 && win.Height > 0 {
									maxSide := max(float32(0), win.Width-minVideoStageWidth)
									slotW := min(maxSide, max(float32(0), slotHost.SlotWidthTracked()))
									return ui.Size{
										Width:  max(float32(0), win.Width-slotW),
										Height: max(float32(0), win.Height-topInset),
									}
								}
							}
							sz := stageBounds.Get()
							if sz.Width <= 0 || sz.Height <= 0 {
								win := winSize.Get()
								return ui.Size{Width: win.Width, Height: max(float32(0), win.Height-topInset)}
							}
							return sz
						})

						videoStage.Children(func() {
							// Keep video above the horizontal hinge when iPhone Duo is half-open in tabletop mode,
							// leaving the lower pane clean for touch playback controls.
							videoBox := ui.Box().
								PassThrough(true).
								Style(s.Dynamic(func() s.Attr {
									return s.Of(
										s.Position(s.Absolute),
										s.Top(0),
										s.Left(0),
										s.Right(0),
										s.Bottom(foldReserveBottom.Get()),
									)
								}))
							videoBox.Children(func() {
								w.renderStageVideo(c, stageSize)
							})

							// Layer 2: Plugin WebView / custom overlay hook + Mode C StageState (Danmaku / HUD / SkipPrompt)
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
							w.renderPluginStageLayer(stageSize)

							w.renderLiveText(c, stageSize)

							// Layer 3: Interactive Crop overlay (when active)
							ui.Show(w.cropActiveSig.Get, func() {
								w.renderInteractiveCropOverlay(stageSize)
							})

							// Layer 3.5: Studio Review viewport overlays (Guides, Passive Drawings,
							// A/B Wipe, Zoom/Pan & Loupe, Draw Canvas, Audio Meters, Scopes Panel).
							// Renders nothing when in Cinema mode.
							w.renderStudioOverlays()

							// Layer 4: Cinema Bottom Control Bar (or Studio HUD) + ThumbnailPeek + OSD + BufferIndicator + AdditionalInfo
							ui.Box().
								PassThrough(true).
								Style(s.Of(
									s.Position(s.Absolute),
									s.Top(0), s.Right(0), s.Bottom(0), s.Left(0),
								)).
								Children(func() {
									// 4a. Signature cinema bottom-scrim playback control bar (Cinema mode only;
									// hidden when iPhone Duo Tabletop Flex Deck owns the lower half below the fold).
									ui.Show(func() bool {
										return !w.cropActiveSig.Get() && !w.isStudioMode() && !foldMetrics.Get().Active
									}, func() {
										w.renderCinemaBottomOSC(stageSize)
									})

									// 4a-mobile. Mobile center floating transport cluster (-10s | Play/Pause | +10s)
									w.renderMobileCenterTransport(foldMetrics)

									// 4a-studio. Studio Pro Review Top Bar + Bottom Transport HUD (Studio mode only)
									w.renderStudioHUDLayer()

									// 4b. ThumbnailPeek + TimePreview above PlaySlider
									components.ThumbnailPeekView(components.ThumbnailPeekProps{
										State:            w.peekStateSig.Get,
										ContainerWidth:   func() float32 { return stageSize.Get().Width },
										ThumbWidth:       func() float32 { return ffmpeg.TimelineThumbnailLogicalWidth },
										ShowMilliseconds: w.timeMillisecondsSig.Get,
										UseLiquidGlass:   w.useVideoGlass,
										Palette:          w.palette,
									})

									// 4c. Unified Top-Center Player HUD Stack:
									// Consolidates playback OSD, temporary hold-speed capsule, HDR/Dolby Vision badge,
									// and Studio auto-suggest pill into a single centered top stack with zero overlap.
									isOSDTopCenter := func() bool {
										return w.osdPosSig.Get() == components.OSDTopCenter
									}
									osdVisibleNormal := func() bool {
										if !w.osdVisibleSig.Get() {
											return false
										}
										msg := w.osdMsgSig.Get()
										if msg.Type == model.OSDScreenshot {
											return false
										}
										if msg.Type == model.OSDSpeed &&
											((w.touchTempSpeed2xSig != nil && w.touchTempSpeed2xSig.Get()) ||
												(w.bigScreen.tempSpeed2xSig != nil && w.bigScreen.tempSpeed2xSig.Get())) {
											return false
										}
										return true
									}
									renderPlaybackOSD := func(inline bool) {
										ui.Dynamic(func() {
											_ = w.pluginUISig.Get()
											reg, sduiStore, _, onAction := w.pluginDeps()
											components.OSDView(components.OSDProps{
												Message: w.osdMsgSig.Get,
												Visible: func() bool {
													return osdVisibleNormal() && (inline == isOSDTopCenter())
												},
												Position:       w.osdPosSig.Get,
												Inline:         inline,
												TextSize:       w.effectiveOSDTextSize,
												ContainerWidth: func() float32 { return stageSize.Get().Width },
												UseLiquidGlass: w.useVideoGlass,
												IOS:            w.isIOSPlatform,
												Palette:        w.palette,
												TopInset: func() float32 {
													return w.topCenterOverlayInset(titleBar, safeArea, reserved, headerDocked, stageSize)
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
												OnDismiss:      w.HideOSD,
												PluginRegistry: reg,
												SDUIStore:      sduiStore,
												OnPluginAction: onAction,
												PluginRevision: w.pluginRegRev.Get,
												EvalContext:    w.pluginEvalContext,
											})
										})
									}

									ui.Column().
										Label("Top Center HUD Stack").
										PassThrough(true).
										Style(s.Dynamic(func() s.Attr {
											leftPad, rightPad := float32(16), float32(16)
											if w.isMobileChrome() {
												sz := stageSize.Get()
												_, r, _, l := ComputeMobilePlayerOuterInsets(sz.Width, sz.Height, safeArea.Get())
												leftPad, rightPad = l, r
											}
											return s.Of(
												s.Position(s.Absolute),
												s.Top(w.topCenterOverlayInset(titleBar, safeArea, reserved, headerDocked, stageSize)),
												s.Left(leftPad),
												s.Right(rightPad),
												s.Align(s.Center),
												s.Gap(8),
											)
										})).
										Children(func() {
											w.renderTempSpeedHUDInline()
											renderPlaybackOSD(true)
											w.renderHDRBadgeInline(stageSize)
											w.renderStudioSuggestBannerInline()
										})

									// Non-centered OSD fallback when osdPosSig is explicitly overridden to a corner.
									renderPlaybackOSD(false)

									// 4d. BufferIndicatorView
									showBuffering, offBuffering := config.Signal[bool](w.cfg, config.KeyShowBufferingThrobber, c.Post)
									showSeeking, offSeeking := config.Signal[bool](w.cfg, config.KeyShowSeekingThrobber, c.Post)
									ui.OnCleanup(offBuffering)
									ui.OnCleanup(offSeeking)
									components.BufferIndicatorView(components.BufferIndicatorProps{
										Visible: func() bool {
											if preparation := w.playbackPreparation.Get(); preparation != nil {
												return preparation.cancel != nil
											}
											return showTransferIndicator(w.structSnapSig.Get(), showBuffering.Get(), showSeeking.Get())
										},
										Preparing:      w.isPreparingPlayback,
										PausedForCache: func() bool { return showBuffering.Get() && w.structSnapSig.Get().PausedForCache },
										Seeking:        func() bool { return showSeeking.Get() && w.structSnapSig.Get().Seeking },
										IsNetwork:      func() bool { return w.structSnapSig.Get().IsNetworkResource },
										CacheUsed:      func() float64 { return float64(w.cacheSig.Get().CacheForwardBytes) },
										CacheDuration:  func() float64 { return w.cacheSig.Get().CacheDuration },
										BufferPercent: func() int {
											tel := w.cacheSig.Get()
											if !tel.PausedForCache {
												return -1
											}
											if tel.CacheBufferingState <= 0 {
												return -1
											}
											return min(100, tel.CacheBufferingState)
										},
										UseLiquidGlass: w.useVideoGlass,
										Palette:        w.palette,
									})

									w.renderPlaybackFailure(stageSize)

									// 4e. AdditionalInfoView (fullscreen top-right clock, battery, title)
									components.AdditionalInfoView(components.AdditionalInfoProps{
										Visible: func() bool {
											return w.isFullScreenSig.Get() && w.showFSInfoSig.Get() && !w.cropActiveSig.Get()
										},
										Title:          func() string { return titleFromSnapshot(w.structSnapSig.Get(), w.useMediaTitleSig.Get()) },
										UseLiquidGlass: w.useVideoGlass,
										Palette:        w.palette,
										TopInset:       func() float32 { return 18 },
									})

									// 4g. Floating bottom-right Skip Intro / Credits / Recap segment pill
									w.renderSkipSegmentPill(stageSize, foldMetrics)

									// 4i. Mobile touch drag HUD pills (Seek Preview / Brightness / Volume)
									// and right-center Lock/Unlock icon.
									w.renderTouchGestureHUD(foldMetrics)
									w.renderMobileSideLockControl(stageSize, foldMetrics)

									// 4j. 10-foot TV / Big Screen overlays (Progressive Seek, Minimal Adjustment Bar, Next Episode, Back Guard, OLED Dimmer)
									w.renderBigScreenOverlays(stageSize)
								})

							// Layer 4.2: Mobile Cinema Frosted Glass Sheets (Quick Settings / Speed / Chapters) above OSC.
							w.renderMobileSheetsOverlay(stageSize, foldMetrics)

							// Layer 4.5: iPhone Duo Tabletop Flex Deck mounted below the horizontal fold crease.
							w.renderTabletopFlexDeck(foldMetrics, stageSize)

							// Right-edge drop-reveal target inside Video Stage (when sidebar is closed)
							if w.sidebars != nil {
								edgeHovered := ui.NewSignal(false)
								urlOpts := transfer.DropOptions{Formats: []transfer.Format{transfer.URIList, transfer.FileList}}
								ui.Box().
									Label("Right Edge Playlist Drop Zone").
									PassThrough(func() bool {
										return !w.fileDragOverSig.Get() || w.cropActiveSig.Get() || w.isSidebarShowing(appuib.SidebarPlaylist)
									}).
									Style(s.Dynamic(func() s.Attr {
										pal := w.palette()
										zoneW := RightEdgeDropZoneWidth(stageSize.Get().Width)
										edge, border := s.Right(0), s.BorderWidth(0, 0, 0, 2)
										if w.leftPlayerSidebar() {
											edge, border = s.Left(0), s.BorderWidth(0, 2, 0, 0)
										}
										attrs := []s.Attr{
											s.Position(s.Absolute),
											s.Top(0), edge, s.Bottom(0),
											s.Width(zoneW),
										}
										if edgeHovered.Get() && !w.isSidebarShowing(appuib.SidebarPlaylist) {
											attrs = append(attrs,
												s.Background(pal.Accent.Alpha(0.10)),
												border,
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
										if paths := appuib.DroppedPaths(drop.Data); len(paths) > 0 {
											w.openRightPlaylistForDrag(paths)
											w.HandleDroppedPaths(paths)
										}
									})
							}
						})

						// Right (docked sibling on desktop/tablet, or full-height overlay drawer on narrow < 480 DIP & mobile widths).
						if w.sidebars != nil {
							ui.Show(func() bool {
								return sidebarOverlay.Get() && w.isAnySidebarOpenTracked()
							}, func() {
								ui.Box().
									Label("Sidebar Overlay Backdrop").
									Style(s.Of(
										s.Position(s.Absolute),
										s.Insets(0),
										s.ZIndex(40),
										s.Background(s.RGBA(0, 0, 0, 0.48)),
									)).
									OnClick(func() {
										w.sidebars.HideAll()
									})
							})

							// The coordinated sidebar drives its slot width from this same viewport.
							dock := ui.Box().
								Label("Docked Right Sidebar").
								PassThrough(func() bool {
									return sidebarOverlay.Get() && !w.isSidebarOccupyingStageTracked()
								}).
								Style(s.Dynamic(func() s.Attr {
									ww := winSize.Get().Width
									if sidebarOverlay.Get() {
										return s.Of(
											s.Position(s.Absolute),
											s.Top(0),
											s.Right(0),
											s.Bottom(0),
											s.ZIndex(45),
											s.MaxWidth(ww),
										)
									}
									// Keep at least 240px for the Video Stage even on narrow desktop/tablet windows
									maxSide := max(float32(0), ww-minVideoStageWidth)
									return s.Of(
										s.Height(s.Fill),
										s.Shrink(0),
										s.MinWidth(0),
										s.MaxWidth(maxSide),
									)
								}))
							if !w.hasSidebarCoordinator() {
								w.trackDockedSidebar(c, dock.Size())
							}
							dock.Children(func() {
								w.sidebars.RenderTrailing()
							})
						}
					})
			})

		// Full-width Window Titlebar anchored across the entire window top edge [0, winWidth]:
		//   - Sidebar closed (Cinema): translucent dark-gradient overlay floating over edge-to-edge video.
		//   - Sidebar open or Studio windowed: solid dark docked top bar spanning above BOTH Video Stage
		//     and Right Sidebar, keeping trailing buttons anchored at the far top-right corner.
		//   - Studio fullscreen: hidden so Studio Top Bar cleanly owns the top edge.
		mobileSheetOpen := ui.NewMemo(func() bool {
			return w.isMobileChrome() && !w.cropActiveSig.Get() && !w.isStudioMode() && !foldMetrics.Get().Active && w.activeMobileSheet() != mobileSheetNone
		})
		ui.Show(func() bool { return !w.isStudioMode() || !w.isFullScreenSig.Get() }, func() {
			w.renderTitlebar(titleBar, winSize, headerDocked, mobileSheetOpen)
		})

		// Screenshot captured OSD & preview card anchored at the far top-right corner of the
		// window, directly beneath the top-right Screenshot header button (even when sidebar is open).
		components.OSDView(components.OSDProps{
			Message: w.osdMsgSig.Get,
			Visible: func() bool {
				return w.osdVisibleSig.Get() && w.osdMsgSig.Get().Type == model.OSDScreenshot
			},
			Position:       func() components.OSDPosition { return components.OSDTopRight },
			TextSize:       func() float32 { return float32(w.osdTextSizeSig.Get()) },
			ContainerWidth: func() float32 { return winSize.Get().Width },
			UseLiquidGlass: w.useVideoGlass,
			Palette:        w.palette,
			TopInset: func() float32 {
				if w.isFullScreenSig.Get() {
					return 16 + max(float32(0), safeArea.Get().Top)
				}
				lay := ComputeTitlebarLayoutWithSafeArea(titleBar.Get(), safeArea.Get(), false, w.goos)
				return lay.Height + lay.TopOffset + 12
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

func clamp01(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

type playbackTelemetry struct {
	CacheUsed           float64
	CacheDuration       float64
	DemuxCacheDuration  float64
	CacheForwardBytes   int64
	CacheSpeed          int64
	CacheBufferingState int
	PausedForCache      bool
	Buffering           bool
	Quality             player.StreamQuality
}

func telemetryFromSnapshot(s player.Snapshot) playbackTelemetry {
	return playbackTelemetry{
		CacheUsed:           s.CacheUsed,
		CacheDuration:       s.CacheDuration,
		DemuxCacheDuration:  s.DemuxCacheDuration,
		CacheForwardBytes:   s.CacheForwardBytes,
		CacheSpeed:          s.CacheSpeed,
		CacheBufferingState: s.CacheBufferingState,
		PausedForCache:      s.PausedForCache,
		Buffering:           s.Buffering,
		Quality:             s.Quality,
	}
}

func (w *MainWindow) syncSplitSnapshot(snap player.Snapshot) {
	if w.structSnapSig != nil && structuralSnapshotChanged(w.structSnapSig.Peek(), snap) {
		w.structSnapSig.Set(snap)
	}
	if w.posSig != nil && w.posSig.Peek() != snap.Position {
		w.posSig.Set(snap.Position)
	}
	if w.cacheSig != nil {
		tel := telemetryFromSnapshot(snap)
		if w.cacheSig.Peek() != tel {
			w.cacheSig.Set(tel)
		}
	}
}

func sliceHeaderChanged[S ~[]E, E any](a, b S) bool {
	return len(a) != len(b) || (len(a) > 0 && unsafe.SliceData(a) != unsafe.SliceData(b))
}

func structuralSnapshotChanged(a, b player.Snapshot) bool {
	if a.RecordingKind != b.RecordingKind ||
		a.PlaybackGeneration != b.PlaybackGeneration ||
		a.SourceRevision != b.SourceRevision ||
		a.State != b.State ||
		a.PlaybackFailure != b.PlaybackFailure ||
		a.CurrentURL != b.CurrentURL ||
		a.MediaKey != b.MediaKey ||
		a.Title != b.Title ||
		a.MediaTitle != b.MediaTitle ||
		a.Artist != b.Artist ||
		a.Album != b.Album ||
		a.EmbeddedLyrics != b.EmbeddedLyrics ||
		a.SeriesID != b.SeriesID ||
		a.EpisodeID != b.EpisodeID ||
		a.Duration != b.Duration ||
		a.Buffering != b.Buffering ||
		a.PausedForCache != b.PausedForCache ||
		a.Seeking != b.Seeking ||
		a.ExternalPlayback != b.ExternalPlayback ||
		a.Volume != b.Volume ||
		a.Muted != b.Muted ||
		a.Speed != b.Speed ||
		a.VideoWidth != b.VideoWidth ||
		a.VideoHeight != b.VideoHeight ||
		a.DisplayWidth != b.DisplayWidth ||
		a.DisplayHeight != b.DisplayHeight ||
		a.VideoHDR != b.VideoHDR ||
		a.VideoOutput != b.VideoOutput ||
		a.DoviProfile != b.DoviProfile ||
		a.DoviEL != b.DoviEL ||
		a.HDRFormat != b.HDRFormat ||
		a.VideoAspect != b.VideoAspect ||
		a.VideoRotation != b.VideoRotation ||
		a.DisplayRotation != b.DisplayRotation ||
		a.FPS != b.FPS ||
		a.Rotation != b.Rotation ||
		a.Aspect != b.Aspect ||
		a.Crop != b.Crop ||
		a.Deinterlace != b.Deinterlace ||
		a.HWDec != b.HWDec ||
		a.VideoEQ != b.VideoEQ ||
		a.AudioEQ != b.AudioEQ ||
		a.LoopStatus != b.LoopStatus ||
		a.ABLoopA != b.ABLoopA ||
		a.ABLoopB != b.ABLoopB ||
		a.FileLoop != b.FileLoop ||
		a.PlaylistLoop != b.PlaylistLoop ||
		a.Shuffle != b.Shuffle ||
		a.AudioDelay != b.AudioDelay ||
		a.SubDelay != b.SubDelay ||
		a.SubScale != b.SubScale ||
		a.SubPos != b.SubPos ||
		a.SubVisible != b.SubVisible ||
		a.SecondSubDelay != b.SecondSubDelay ||
		a.SecondSubPos != b.SecondSubPos ||
		a.SecondSubScale != b.SecondSubScale ||
		a.SecondSubVisible != b.SecondSubVisible ||
		a.VID != b.VID ||
		a.AID != b.AID ||
		a.SID != b.SID ||
		a.SecondSID != b.SecondSID ||
		a.CurrentPlaylistIndex != b.CurrentPlaylistIndex ||
		a.CurrentChapterIndex != b.CurrentChapterIndex ||
		a.ActiveSegment != b.ActiveSegment ||
		a.CurrentAudioDevice != b.CurrentAudioDevice ||
		a.IsNetworkResource != b.IsNetworkResource ||
		a.Live != b.Live ||
		a.SeekDisabled != b.SeekDisabled ||
		a.IsAudioOnly != b.IsAudioOnly ||
		a.InMiniPlayer != b.InMiniPlayer ||
		a.IsFullScreen != b.IsFullScreen ||
		a.IsOnTop != b.IsOnTop ||
		a.PIPStatus != b.PIPStatus ||
		a.VideoCodec != b.VideoCodec ||
		a.AudioCodec != b.AudioCodec ||
		a.HWDecCurrent != b.HWDecCurrent ||
		a.FileFormat != b.FileFormat ||
		a.FileSize != b.FileSize ||
		a.SampleRate != b.SampleRate ||
		a.Channels != b.Channels ||
		a.WatchLaterHash != b.WatchLaterHash {
		return true
	}
	return sliceHeaderChanged(a.Artwork, b.Artwork) ||
		sliceHeaderChanged(a.VideoTracks, b.VideoTracks) ||
		sliceHeaderChanged(a.AudioTracks, b.AudioTracks) ||
		sliceHeaderChanged(a.SubTracks, b.SubTracks) ||
		sliceHeaderChanged(a.SecondSubTracks, b.SecondSubTracks) ||
		sliceHeaderChanged(a.Playlist, b.Playlist) ||
		sliceHeaderChanged(a.Chapters, b.Chapters) ||
		sliceHeaderChanged(a.Segments, b.Segments) ||
		sliceHeaderChanged(a.AudioDevices, b.AudioDevices) ||
		sliceHeaderChanged(a.VideoFilters, b.VideoFilters) ||
		sliceHeaderChanged(a.AudioFilters, b.AudioFilters)
}
