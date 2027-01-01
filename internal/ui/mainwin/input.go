package mainwin

import (
	"math"
	"path/filepath"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/keybind"
	"github.com/nexmoe/BeePlayer/internal/platform"
	"github.com/nexmoe/BeePlayer/internal/plugin"
	"github.com/nexmoe/BeePlayer/internal/tvcontrol"
	appuib "github.com/nexmoe/BeePlayer/internal/ui"
)

var subtitleExtensions = map[string]bool{
	".srt": true,
	".ass": true,
	".ssa": true,
	".vtt": true,
	".sub": true,
	".sup": true,
	".idx": true,
	".smi": true,
	".lrc": true,
}

// IsSubtitleFile reports whether path has a recognized external subtitle extension.
func IsSubtitleFile(path string) bool {
	ext := strings.ToLower(filepath.Ext(strings.TrimSpace(path)))
	return subtitleExtensions[ext]
}

// SplitDroppedPaths separates dropped paths into subtitle files and media files/URLs.
func SplitDroppedPaths(paths []string) (subtitles []string, media []string) {
	for _, p := range paths {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		if IsSubtitleFile(p) {
			subtitles = append(subtitles, p)
		} else {
			media = append(media, p)
		}
	}
	return subtitles, media
}

// ScrollSensitivityMultiplier maps the four scroll sensitivity settings (1..4) to a multiplier.
func ScrollSensitivityMultiplier(level int) float64 {
	switch {
	case level <= 1:
		return 0.25
	case level == 2:
		return 0.5
	case level == 3:
		return 1.0
	default:
		return 2.0
	}
}

// ComputeScrollDelta converts a wheel/trackpad scroll distance and sensitivity level into
// the action-specific delta (volume units, seek seconds, or speed increment).
func ComputeScrollDelta(action config.ScrollAction, rawDelta float64, sensitivityLevel int) float64 {
	if math.IsNaN(rawDelta) || math.IsInf(rawDelta, 0) || rawDelta == 0 {
		return 0
	}
	mult := ScrollSensitivityMultiplier(sensitivityLevel)
	switch action {
	case config.ScrollActionVolume:
		// 40 DIPs (1 wheel notch) -> ~5% at level 3
		return (rawDelta / 40.0) * 5.0 * mult
	case config.ScrollActionSeek:
		// 40 DIPs (1 wheel notch) -> ~5s at level 3
		return (rawDelta / 40.0) * 5.0 * mult
	case config.ScrollActionPlaybackSpeed:
		// 40 DIPs (1 wheel notch) -> ~0.1x at level 3
		return (rawDelta / 40.0) * 0.1 * mult
	default:
		return 0
	}
}

// KeyEventToMPVKey translates a MyGo ui.KeyEvent into an normalized mpv key binding string.
func KeyEventToMPVKey(ev ui.KeyEvent) string {
	base := uiKeyToMPVName(ev.Key)
	if base == "" {
		return ""
	}
	var parts []string
	if ev.Mods&ui.Ctrl != 0 {
		parts = append(parts, "Ctrl")
	}
	if ev.Mods&ui.Alt != 0 {
		parts = append(parts, "Alt")
	}
	if ev.Mods&ui.Shift != 0 {
		parts = append(parts, "Shift")
	}
	if ev.Mods&ui.Super != 0 {
		parts = append(parts, "Meta")
	}
	parts = append(parts, base)
	return keybind.NormalizeKey(strings.Join(parts, "+"))
}

func uiKeyToMPVName(k ui.Key) string {
	switch k {
	case ui.KeySpace:
		return "SPACE"
	case ui.KeyEnter:
		return "ENTER"
	case ui.KeyEscape:
		return "ESC"
	case ui.KeyBackspace:
		return "BS"
	case ui.KeyTab:
		return "TAB"
	case ui.KeyDelete:
		return "DEL"
	case ui.KeyInsert:
		return "INS"
	case ui.KeyHome:
		return "HOME"
	case ui.KeyEnd:
		return "END"
	case ui.KeyPageUp:
		return "PGUP"
	case ui.KeyPageDown:
		return "PGDWN"
	case ui.KeyLeft:
		return "LEFT"
	case ui.KeyRight:
		return "RIGHT"
	case ui.KeyUp:
		return "UP"
	case ui.KeyDown:
		return "DOWN"
	case ui.KeyF1:
		return "F1"
	case ui.KeyF2:
		return "F2"
	case ui.KeyF3:
		return "F3"
	case ui.KeyF4:
		return "F4"
	case ui.KeyF5:
		return "F5"
	case ui.KeyF6:
		return "F6"
	case ui.KeyF7:
		return "F7"
	case ui.KeyF8:
		return "F8"
	case ui.KeyF9:
		return "F9"
	case ui.KeyF10:
		return "F10"
	case ui.KeyF11:
		return "F11"
	case ui.KeyF12:
		return "F12"
	case ui.KeyMinus:
		return "-"
	case ui.KeyEqual:
		return "="
	case ui.KeyComma:
		return ","
	case ui.KeyPeriod:
		return "."
	case ui.KeySlash:
		return "/"
	case ui.KeySemicolon:
		return ";"
	case ui.KeyQuote:
		return "'"
	case ui.KeyBracketLeft:
		return "["
	case ui.KeyBracketRight:
		return "]"
	case ui.KeyBackslash:
		return "\\"
	case ui.KeyBackquote:
		return "`"
	}
	if k >= ui.Key0 && k <= ui.Key9 {
		return string(rune('0' + (k - ui.Key0)))
	}
	if k >= ui.KeyA && k <= ui.KeyZ {
		return string(rune('a' + (k - ui.KeyA)))
	}
	return ""
}

func keyboardSeekStep(cfg *config.Store, ev ui.KeyEvent) (float64, bool) {
	if ev.Key != ui.KeyLeft && ev.Key != ui.KeyRight {
		return 0, false
	}
	// Command and Control are interchangeable for these shortcuts.
	mods := ev.Mods
	if mods&ui.Super != 0 {
		mods = (mods &^ ui.Super) | ui.Ctrl
	}
	var key config.Key
	switch mods {
	case 0:
		key = config.KeySeekStepNormal
	case ui.Ctrl:
		key = config.KeySeekStepMedium
	case ui.Shift:
		key = config.KeySeekStepLarge
	case ui.Ctrl | ui.Alt:
		key = config.KeySeekStepExtraLarge
	default:
		return 0, false
	}
	step := config.SeekStep(cfg, key)
	if ev.Key == ui.KeyLeft {
		step = -step
	}
	return step, true
}

type overlaySidebarHost interface {
	HasActiveOverlay() bool
}

func (w *MainWindow) sidebarHasActiveOverlay() bool {
	if host, ok := w.sidebars.(overlaySidebarHost); ok {
		return host.HasActiveOverlay()
	}
	return false
}

// attachRootInputHandlers binds window-wide keyboard shortcuts and file/data drag-and-drop
// to the root HStack container without intercepting pointer/scroll events inside the docked sidebar.
func (w *MainWindow) attachRootInputHandlers(root ui.Element, c *ui.Context) {
	// Keyboard events normalized & forwarded to core.HandleKeyEvent
	root.OnKey(func(ev ui.KeyEvent) bool {
		w.WakeOLEDDimmer()
		w.trackAltModifier(ev, true)
		if c.FocusTakesText() || w.sidebarHasActiveOverlay() {
			return false
		}
		return w.handleKeyEvent(ev)
	})

	root.OnKeyUp(func(ev ui.KeyEvent) bool {
		w.trackAltModifier(ev, false)
		inStage := !c.FocusTakesText() && !w.sidebarHasActiveOverlay()
		if w.handleArrowHoldKeyUp(ev, inStage) {
			return true
		}
		return inStage && w.handleKeyUp(ev)
	})

	// File drag-and-drop (media files open/enqueue; subtitle files load immediately).
	// Dragging media files toward the right edge opens the unified right-side playlist panel.
	root.OnFileDragOver(func(over bool) {
		w.fileDragOverSig.Set(over)
	})
	root.OnFileDragMove(func(at ui.Point) {
		if IsInRightEdgeDropZone(at.X, c.Size().Peek().Width) {
			w.openRightPlaylistForDrag(nil)
		}
	})
	root.OnFileDrop(func(files []string) {
		w.fileDragOverSig.Set(false)
		w.HandleDroppedPaths(files)
	})

	// URL / transfer data drag-and-drop via MyGo transfer.Data
	urlOpts := transfer.DropOptions{Formats: []transfer.Format{transfer.URIList, transfer.FileList}}
	root.OnDataDragOver(func(offer transfer.Offer, in bool) {
		w.rootDataDragOver = in
		w.fileDragOverSig.Set(w.rootDataDragOver || w.edgeDataDragOver)
		if !in {
			return
		}
		if len(offer.Files) > 0 && !HasMediaPath(offer.Files) {
			return
		}
	})
	root.OnDataDrop(urlOpts, func(drop transfer.Drop) {
		w.rootDataDragOver = false
		w.edgeDataDragOver = false
		w.fileDragOverSig.Set(false)
		if files, err := drop.Data.Files(); err == nil && len(files) > 0 {
			w.HandleDroppedPaths(files)
			return
		}
		if urls, err := drop.Data.URLs(); err == nil && len(urls) > 0 {
			w.HandleDroppedPaths(urls)
		}
	})
}

const (
	collapsedSidebarRevealEdgeWidth   float32 = 96
	collapsedSidebarRevealMinHalfH    float32 = 120
	collapsedSidebarRevealTopClear    float32 = 52
	collapsedSidebarRevealBottomClear float32 = 84
)

// IsInCollapsedSidebarRevealZone reports whether a stage-local pointer position (x, y)
// is near the middle-right edge of the video stage where the collapsed sidebar expand
// tab (<) should smoothly reveal, staying clear of the top titlebar and bottom OSC.
func IsInCollapsedSidebarRevealZone(x, y, stageW, stageH float32) bool {
	if stageW <= 0 || stageH <= 0 {
		return false
	}
	if x < stageW-collapsedSidebarRevealEdgeWidth || x > stageW {
		return false
	}
	cy := stageH / 2
	halfH := max(collapsedSidebarRevealMinHalfH, stageH*0.26)
	minY := max(collapsedSidebarRevealTopClear, cy-halfH)
	maxY := min(stageH-collapsedSidebarRevealBottomClear, cy+halfH)
	if maxY < minY {
		minY = max(0, cy-40)
		maxY = min(stageH, cy+40)
	}
	return y >= minY && y <= maxY
}

type collapsedEdgeHoverHost interface {
	SetCollapsedEdgeHover(near, inStage bool)
	ResetCollapsedEdgeHover()
}

func (w *MainWindow) updateCollapsedSidebarEdgeHover(x, y float32, inStage bool) {
	host, ok := w.sidebars.(collapsedEdgeHoverHost)
	if !ok {
		return
	}
	if !inStage {
		host.SetCollapsedEdgeHover(false, false)
		return
	}
	if w.cropActiveSig.Peek() || w.anyOSCPopoverOpenPeek() || w.sidebars.IsAnyShowing() {
		host.SetCollapsedEdgeHover(false, true)
		return
	}
	b := w.videoStage.Bounds()
	stageW, stageH := b.W, b.H
	if stageW <= 0 || stageH <= 0 {
		w.mu.Lock()
		ctx := w.viewCtx
		w.mu.Unlock()
		if ctx != nil {
			sz := ctx.Size().Peek()
			stageW, stageH = sz.Width, sz.Height
		}
	}
	host.SetCollapsedEdgeHover(IsInCollapsedSidebarRevealZone(x, y, stageW, stageH), true)
}

func (w *MainWindow) resetCollapsedSidebarEdgeHover() {
	if host, ok := w.sidebars.(collapsedEdgeHoverHost); ok {
		host.ResetCollapsedEdgeHover()
	}
}

// shouldSuppressStagePointerDown reports whether a pointer press on the video stage
// should only dismiss transient overlays or restore focus to the stage instead of
// invoking a stage mouse action (such as click-to-pause).
//
// It runs during ObserveInput (MyGo's capture phase), before pressOutside dismisses
// popovers and before setFocus moves keyboard focus onto the stage.
func (w *MainWindow) shouldSuppressStagePointerDown(c *ui.Context) bool {
	if w.anyOSCPopoverOpenPeek() || w.anyStudioPopoverOpenPeek() || w.sidebarHasActiveOverlay() {
		return true
	}
	if c != nil {
		if !c.WindowActive().Peek() {
			return true
		}
		if c.PopoverMenuOpen() || c.FocusInOverlay() || c.FocusTakesText() || c.FocusSelectsText() {
			return true
		}
	}
	return false
}

func (w *MainWindow) effectiveStageClicks(ev ui.PointerEvent) int {
	if ev.Button != 0 || w.stageSuppressedClicks <= 0 || ev.Clicks <= w.stageSuppressedClicks {
		return ev.Clicks
	}
	return ev.Clicks - w.stageSuppressedClicks
}

// attachStagePointerHandlers binds video-area mouse, scroll, and pinch gestures strictly
// to the left Video Stage so clicking, scrolling, or drag-resizing the docked right sidebar
// is never swallowed or misinterpreted as a video click/scroll.
func (w *MainWindow) attachStagePointerHandlers(stage ui.Element, c *ui.Context) {
	// Capture whether a popover/menu was open or another control (e.g. text input)
	// held focus before MyGo's pressOutside/setFocus run on PointerDown.
	stage.ObserveInput(func(ev ui.InputEvent) {
		switch ev.Kind {
		case ui.InputPointerDown:
			w.stagePressBlocked = w.shouldSuppressStagePointerDown(c)
		case ui.InputPointerUp:
			w.stagePressBlocked = false
		}
	})

	// Pointer movement reveals controls and starts the stage cursor's idle timer.
	// Disabled on mobile/touchscreens so finger touches/drags never splash the OSC or
	// trigger desktop edge-hover sidebar reveals.
	stage.OnPointerMove(func(x, y float32) {
		w.WakeOLEDDimmer()
		if w.isTouchGestureEnabled() || w.isMobileChromePeek() {
			return
		}
		if !w.cropActiveSig.Peek() && !w.IsTouchLocked() {
			w.cursorMovedOnStage = true
			w.FadeInControls()
		}
		w.updateCollapsedSidebarEdgeHover(x, y, true)
	})
	stage.OnHover(func(inside bool) {
		if w.isTouchGestureEnabled() || w.isMobileChromePeek() {
			return
		}
		if !inside {
			w.cursorMovedOnStage = false
			w.cursorIdleSig.Set(false)
			w.updateCollapsedSidebarEdgeHover(0, 0, false)
			if w.controlsVisible.Peek() {
				w.scheduleControlsAutoHide()
			}
		}
	})

	// Single / Double / Right / Middle mouse clicks on the video stage
	w.videoStage = stage
	stage.OnPointer(w.handleStagePointer)

	// Vertical & horizontal scroll wheel with 4-level sensitivity and inertia filtering
	stage.OnScroll(func(ev ui.ScrollEvent) bool {
		if w.cropActiveSig.Peek() || w.IsTouchLocked() {
			return false
		}
		return w.handleScrollEvent(ev)
	})

	// Trackpad / touchscreen pinch gesture
	stage.OnPinch(func(pn ui.Pinch) {
		if w.cropActiveSig.Peek() || w.IsTouchLocked() {
			return
		}
		w.handlePinchEvent(pn)
	})
}

const (
	// singleClickActionDelay waits briefly before firing a single-click action when a
	// distinct double-click action is also configured, so double-clicking to toggle
	// fullscreen does not accidentally pause playback on the first click.
	singleClickActionDelay       = 250 * time.Millisecond
	mobileSingleClickActionDelay = 180 * time.Millisecond
	// slowDoubleClickUndoWindow covers the tail of the OS double-click interval (~500ms
	// on macOS/Windows) so a slightly slower double-click reverses an already-fired
	// reversible single-click toggle instead of leaving playback paused.
	slowDoubleClickUndoWindow = 300 * time.Millisecond
)

func isReversibleClickToggle(action config.MouseClickAction) bool {
	return action == config.MouseClickActionPause || action == config.MouseClickActionHideOSC
}

func (w *MainWindow) executeMouseClickAction(action config.MouseClickAction) {
	if w.core == nil || action == config.MouseClickActionNone {
		return
	}
	if action == config.MouseClickActionContextMenu {
		if w.actions.ShowAppContextMenu != nil {
			w.actions.ShowAppContextMenu(w.Window())
		}
		return
	}
	w.core.HandleMouseAction(action)
}

func (w *MainWindow) cancelPendingSingleClick() {
	w.mu.Lock()
	w.singleClickGen++
	cancel := w.singleClickCancel
	w.singleClickCancel = nil
	w.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

func (w *MainWindow) clearRecentSingleClick() {
	w.mu.Lock()
	w.recentSingleClickGen++
	w.recentSingleClickAction = config.MouseClickActionNone
	cancel := w.recentSingleClickCancel
	w.recentSingleClickCancel = nil
	w.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

func (w *MainWindow) takeRecentSingleClick() config.MouseClickAction {
	w.mu.Lock()
	w.recentSingleClickGen++
	action := w.recentSingleClickAction
	w.recentSingleClickAction = config.MouseClickActionNone
	cancel := w.recentSingleClickCancel
	w.recentSingleClickCancel = nil
	w.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	return action
}

func (w *MainWindow) recordRecentSingleClick(action config.MouseClickAction) {
	w.clearRecentSingleClick()
	if !isReversibleClickToggle(action) {
		return
	}
	w.mu.Lock()
	ctx := w.viewCtx
	w.recentSingleClickGen++
	gen := w.recentSingleClickGen
	w.recentSingleClickAction = action
	w.mu.Unlock()
	if ctx == nil {
		return
	}
	cancel := ctx.After(slowDoubleClickUndoWindow, func() {
		w.mu.Lock()
		if w.recentSingleClickGen != gen {
			w.mu.Unlock()
			return
		}
		w.recentSingleClickAction = config.MouseClickActionNone
		w.recentSingleClickCancel = nil
		w.mu.Unlock()
	})
	w.mu.Lock()
	if w.recentSingleClickGen == gen {
		w.recentSingleClickCancel = cancel
	} else if cancel != nil {
		cancel()
	}
	w.mu.Unlock()
}

func (w *MainWindow) scheduleSingleClickAction(action config.MouseClickAction) {
	w.cancelPendingSingleClick()
	w.clearRecentSingleClick()
	if action == config.MouseClickActionNone {
		return
	}
	w.mu.Lock()
	ctx := w.viewCtx
	w.singleClickGen++
	gen := w.singleClickGen
	w.mu.Unlock()
	if ctx == nil {
		w.executeMouseClickAction(action)
		return
	}
	delay := singleClickActionDelay
	if w.isTouchGestureEnabled() {
		delay = mobileSingleClickActionDelay
	}
	cancel := ctx.After(delay, func() {
		w.mu.Lock()
		if w.singleClickGen != gen {
			w.mu.Unlock()
			return
		}
		w.singleClickCancel = nil
		w.mu.Unlock()
		if w.closed.Load() || w.cropActiveSig.Peek() {
			return
		}
		w.executeMouseClickAction(action)
		w.recordRecentSingleClick(action)
	})
	w.mu.Lock()
	if w.singleClickGen == gen {
		w.singleClickCancel = cancel
	} else if cancel != nil {
		cancel()
	}
	w.mu.Unlock()
}

func (w *MainWindow) handleMousePress(ev ui.PointerEvent) {
	if w.core == nil {
		return
	}
	switch {
	case ev.Button == 1 || (w.goos == "darwin" && ev.Button == 0 && ev.Mods == ui.Ctrl && ev.Clicks == 1):
		// Secondary (right) button, or macOS Control+Left-Click.
		w.cancelPendingSingleClick()
		w.clearRecentSingleClick()
		action := readEnum[config.MouseClickAction](w.cfg, config.KeyRightClickAction, config.MouseClickActionContextMenu)
		w.executeMouseClickAction(action)
	case ev.Button == 0: // Primary button
		if w.isTouchGestureEnabled() {
			w.handleMobileStageTap(ev)
			return
		}
		singleAction := readEnum[config.MouseClickAction](w.cfg, config.KeySingleClickAction, config.MouseClickActionPause)
		doubleAction := readEnum[config.MouseClickAction](w.cfg, config.KeyDoubleClickAction, config.MouseClickActionFullscreen)
		if doubleAction == config.MouseClickActionNone || doubleAction == singleAction {
			w.cancelPendingSingleClick()
			w.clearRecentSingleClick()
			w.executeMouseClickAction(singleAction)
			return
		}
		if ev.Clicks >= 2 && ev.Clicks%2 == 0 {
			w.cancelPendingSingleClick()
			if recent := w.takeRecentSingleClick(); recent != config.MouseClickActionNone && recent != doubleAction {
				w.executeMouseClickAction(recent)
			}
			w.executeMouseClickAction(doubleAction)
			return
		}
		if singleAction == config.MouseClickActionNone {
			w.cancelPendingSingleClick()
			w.clearRecentSingleClick()
			return
		}
		w.scheduleSingleClickAction(singleAction)
	case ev.Button == 2: // Middle button
		w.cancelPendingSingleClick()
		w.clearRecentSingleClick()
		action := readEnum[config.MouseClickAction](w.cfg, config.KeyMiddleClickAction, config.MouseClickActionNone)
		w.executeMouseClickAction(action)
	}
}

func (w *MainWindow) handleScrollEvent(ev ui.ScrollEvent) bool {
	if w.core == nil {
		return false
	}
	dx, dy := ev.Distance()
	if w.core.DispatchPluginInput(plugin.InputEvent{Type: "wheel", Args: []any{map[string]any{
		"x": ev.X, "y": ev.Y, "deltaX": dx, "deltaY": dy,
		"precise": ev.Precise, "momentum": ev.Momentum, "phase": int(ev.Phase), "modifiers": int(ev.Mods),
	}}}) {
		return true
	}
	// Filter trackpad momentum/inertia scroll to avoid accidental seeks/volume jumps.
	if ev.Momentum {
		return true
	}
	if dx == 0 && dy == 0 {
		return false
	}

	var action config.ScrollAction
	var raw float64
	if math.Abs(float64(dy)) >= math.Abs(float64(dx)) {
		action = readEnum[config.ScrollAction](w.cfg, config.KeyVerticalScrollAction, config.ScrollActionVolume)
		raw = float64(-dy) // Scroll up -> positive (louder / forward / faster)
	} else {
		action = readEnum[config.ScrollAction](w.cfg, config.KeyHorizontalScrollAction, config.ScrollActionSeek)
		raw = float64(dx)
	}

	if action == config.ScrollActionNone {
		return false
	}

	level := 3
	switch action {
	case config.ScrollActionVolume:
		level = w.cfg.Int(config.KeyVolumeScrollAmount)
	case config.ScrollActionSeek:
		level = w.cfg.Int(config.KeyRelativeSeekAmount)
	case config.ScrollActionPlaybackSpeed:
		level = w.cfg.Int(config.KeyPlaybackSpeedScrollAmount)
	}

	delta := ComputeScrollDelta(action, raw, level)
	if delta == 0 {
		return false
	}
	w.core.HandleScrollAction(action, delta)
	return true
}

type stagePinch struct {
	last          time.Time
	native, fired bool
	ignored       bool
	resizing      bool
	startBounds   mygo.Rectangle
	action        config.PinchAction
	scale         float64
}

func (w *MainWindow) bindTrackpad(win *mygo.Window) {
	mygo.RunOnMain(func() {
		stop := platform.WatchTrackpad(win, func(active bool, x, y float32) {
			if active {
				w.pinch = stagePinch{
					native: true, scale: 1,
					ignored: w.cropActiveSig.Peek() || !w.videoStage.Bounds().Contains(ui.Point{X: x, Y: y}),
				}
			} else {
				w.pinch.native = false
				w.pinch.last = time.Now()
			}
		}, func(stage int, x, y float32) {
			if stage >= 2 && w.forcePress != nil && !w.forceFired && !w.cropActiveSig.Peek() &&
				w.videoStage.Bounds().Contains(ui.Point{X: x, Y: y}) {
				w.forceFired = true
				w.handleForceTouch(w.forceTouchAction())
			}
		})
		win.OnClosed(stop)
		win.OnBlur(func() {
			w.forcePress = nil
			w.stagePressBlocked = false
			w.stagePressSuppressed = false
			w.stageSuppressedClicks = 0
			w.cancelPendingSingleClick()
			w.clearRecentSingleClick()
		})
	})
}

func (w *MainWindow) handleStagePointer(ev ui.PointerEvent) {
	if ev.Kind == ui.PointerPress {
		w.WakeOLEDDimmer()
	}
	if ev.Kind == ui.PointerCancel || w.cropActiveSig.Peek() {
		w.cancelTouchGesture()
		w.forcePress = nil
		w.stagePressConsumed = false
		w.stagePressSuppressed = false
		w.stagePressBlocked = false
		w.stageSuppressedClicks = 0
		w.cancelPendingSingleClick()
		w.clearRecentSingleClick()
		return
	}
	// When mobile Screen Lock is enabled, block all taps, drags, double-taps, and
	// long-presses on the stage; a tap briefly reveals only the frosted Unlock capsule.
	if w.IsTouchLocked() {
		if ev.Kind == ui.PointerRelease && ev.Button == 0 {
			bounds := w.stageBoundsForTouch()
			if bounds.W <= 0 || bounds.H <= 0 || bounds.Contains(ev.Window) {
				w.revealUnlockPrompt()
			}
		}
		return
	}
	switch ev.Kind {
	case ui.PointerPress:
		// On mobile touch screens, tapping the video stage while any sheet/popover is open
		// must dismiss the sheet first without toggling playback, OSC, or starting a drag.
		if w.isTouchGestureEnabled() && w.anyOSCPopoverOpenPeek() {
			w.closeOSCPopovers()
			w.scheduleControlsAutoHide()
			w.cancelPendingSingleClick()
			w.clearRecentSingleClick()
			w.cancelTouchGesture()
			w.forcePress, w.forceFired = nil, false
			w.stagePressConsumed = false
			w.stagePressBlocked = false
			w.stagePressSuppressed = true
			if ev.Button == 0 {
				w.stageSuppressedClicks = ev.Clicks
			} else {
				w.stageSuppressedClicks = 0
			}
			return
		}
		suppressed := w.stagePressBlocked
		w.stagePressBlocked = false
		if suppressed {
			w.cancelPendingSingleClick()
			w.clearRecentSingleClick()
			w.forcePress, w.forceFired = nil, false
			w.stagePressConsumed = false
			w.stagePressSuppressed = true
			if ev.Button == 0 {
				w.stageSuppressedClicks = ev.Clicks
			} else {
				w.stageSuppressedClicks = 0
			}
			return
		}
		w.stagePressSuppressed = false
		if ev.Button != 0 || ev.Clicks <= 1 || ev.Clicks <= w.stageSuppressedClicks {
			w.stageSuppressedClicks = 0
		}
		effectiveEv := ev
		effectiveEv.Clicks = w.effectiveStageClicks(ev)
		isMacCtrlClick := w.goos == "darwin" && effectiveEv.Button == 0 && effectiveEv.Mods == ui.Ctrl && effectiveEv.Clicks == 1
		switch {
		case effectiveEv.Button != 0 || isMacCtrlClick:
			w.cancelPendingSingleClick()
			w.clearRecentSingleClick()
		case effectiveEv.Clicks >= 2 && effectiveEv.Clicks%2 == 0:
			w.cancelPendingSingleClick()
		default:
			w.clearRecentSingleClick()
		}
		w.forcePress, w.forceFired = nil, false
		w.stagePressConsumed = w.dispatchStageMouse("mouseDown", effectiveEv)
		if w.stagePressConsumed {
			return
		}
		if effectiveEv.Button == 0 && w.goos == "darwin" && w.forceTouchAction() != forceTouchNone && w.extras.SupportsForceTouch() {
			w.forcePress = &effectiveEv
		}
		w.beginTouchGestureTrack(effectiveEv)
		if !w.isTouchGestureEnabled() {
			w.FadeInControls()
		}
	case ui.PointerMove:
		if w.stagePressSuppressed {
			return
		}
		if w.handleTouchGestureMove(ev) {
			return
		}
		// MyGo only sends PointerMove to OnPointer during a captured press.
		if w.dispatchStageMouse("mouseDrag", ev) {
			w.stagePressConsumed = true
			w.forcePress = nil
		}
	case ui.PointerRelease:
		if w.stagePressSuppressed {
			w.cancelTouchGesture()
			w.forcePress = nil
			w.stagePressConsumed = false
			w.stagePressSuppressed = false
			w.forceFired = false
			return
		}
		if w.finishTouchGesture(ev) {
			w.forcePress = nil
			w.stagePressConsumed = false
			w.forceFired = false
			return
		}
		effectiveEv := ev
		effectiveEv.Clicks = w.effectiveStageClicks(ev)
		handled := w.dispatchStageMouse("mouseUp", effectiveEv)
		click := !handled && !w.stagePressConsumed && !w.forceFired && w.videoStage.Bounds().Contains(ev.Window)
		w.forcePress = nil
		w.stagePressConsumed = false
		w.forceFired = false
		if click {
			if !w.isTouchGestureEnabled() {
				w.FadeInControls()
			}
			w.handleMousePress(effectiveEv)
		}
	}
}

func (w *MainWindow) dispatchStageMouse(event string, ev ui.PointerEvent) bool {
	if w.core == nil {
		return false
	}
	key := "*otherMouse"
	switch ev.Button {
	case 0:
		key = "*mouse"
	case 1:
		key = "*rightMouse"
	}
	return w.core.DispatchPluginInput(plugin.InputEvent{Type: event, Key: key, Args: []any{map[string]any{
		"x": ev.Window.X, "y": ev.Window.Y, "clickCount": ev.Clicks, "pressure": ev.Pressure,
		"button": ev.Button, "modifiers": int(ev.Mods),
	}}})
}

func (w *MainWindow) handleKeyUp(ev ui.KeyEvent) bool {
	if w.isBigScreenPeek() && (ev.Key == ui.KeyLeft || ev.Key == ui.KeyRight) && w.bigScreen.progressiveSeeker != nil {
		if _, active := w.ProgressiveSeekPreview(); active || (!w.controlsVisible.Peek() && !w.anyOSCPopoverOpenPeek()) {
			dir := tvcontrol.SeekRight
			if ev.Key == ui.KeyLeft {
				dir = tvcontrol.SeekLeft
			}
			w.bigScreen.progressiveSeeker.Release(dir)
			return true
		}
	}
	if w.handleArrowHoldKeyUp(ev, !w.cropActiveSig.Peek()) {
		return true
	}
	if w.core == nil || w.cropActiveSig.Peek() {
		return false
	}
	key := KeyEventToMPVKey(ev)
	return key != "" && w.core.DispatchPluginInput(plugin.InputEvent{Type: "keyUp", Key: key, Args: []any{map[string]any{
		"isRepeat": ev.Repeat, "modifiers": int(ev.Mods),
	}}})
}

const arrowHoldDelay = 250 * time.Millisecond

type arrowHoldState struct {
	key           ui.Key
	seekSec       float64
	pending       bool
	active        bool
	suppressedKey ui.Key
	gen           uint64
	cancel        func()
}

func (w *MainWindow) arrowHoldTargetSpeed(key ui.Key) float64 {
	if key == ui.KeyLeft {
		return config.ArrowHoldSpeedBackward(w.cfg)
	}
	return config.ArrowHoldSpeedForward(w.cfg)
}

func (w *MainWindow) cancelArrowHold(suppressKey bool) (wasActive bool) {
	w.mu.Lock()
	wasActive = w.arrowHold.active
	cancel := w.arrowHold.cancel
	if suppressKey && (w.arrowHold.pending || w.arrowHold.active) {
		w.arrowHold.suppressedKey = w.arrowHold.key
	} else if !suppressKey {
		w.arrowHold.suppressedKey = 0
	}
	w.arrowHold.key = 0
	w.arrowHold.seekSec = 0
	w.arrowHold.pending = false
	w.arrowHold.active = false
	w.arrowHold.cancel = nil
	w.arrowHold.gen++
	w.mu.Unlock()

	if cancel != nil {
		cancel()
	}
	if wasActive && w.core != nil {
		_ = w.core.EndTemporarySpeed()
	}
	return wasActive
}

func (w *MainWindow) activateArrowHold(gen uint64) {
	w.mu.Lock()
	if w.closed.Load() || w.cropActiveSig.Peek() || !w.arrowHold.pending || w.arrowHold.gen != gen {
		w.mu.Unlock()
		return
	}
	key := w.arrowHold.key
	w.arrowHold.pending = false
	w.arrowHold.active = true
	w.arrowHold.cancel = nil
	w.mu.Unlock()

	if w.core != nil {
		_ = w.core.BeginTemporarySpeed(w.arrowHoldTargetSpeed(key))
	}
}

func (w *MainWindow) beginArrowHold(key ui.Key, seekSec float64) {
	var prevSeek float64
	var hasPrevSeek bool
	var prevCancel func()

	w.mu.Lock()
	w.arrowHold.suppressedKey = 0
	if w.arrowHold.active {
		w.arrowHold.key = key
		w.arrowHold.seekSec = seekSec
		w.mu.Unlock()
		if w.core != nil {
			_ = w.core.BeginTemporarySpeed(w.arrowHoldTargetSpeed(key))
		}
		return
	}
	if w.arrowHold.pending {
		if w.arrowHold.key != key {
			prevSeek = w.arrowHold.seekSec
			hasPrevSeek = true
		}
		prevCancel = w.arrowHold.cancel
		w.arrowHold.cancel = nil
		w.arrowHold.pending = false
		w.arrowHold.key = 0
		w.arrowHold.seekSec = 0
		w.arrowHold.gen++
	}
	ctx := w.viewCtx
	if ctx == nil {
		w.mu.Unlock()
		if prevCancel != nil {
			prevCancel()
		}
		if hasPrevSeek && w.core != nil {
			_ = w.core.SeekBy(prevSeek)
		}
		if w.core != nil {
			_ = w.core.SeekBy(seekSec)
		}
		return
	}
	w.arrowHold.key = key
	w.arrowHold.seekSec = seekSec
	w.arrowHold.pending = true
	w.arrowHold.active = false
	w.arrowHold.gen++
	gen := w.arrowHold.gen
	w.mu.Unlock()

	if prevCancel != nil {
		prevCancel()
	}
	if hasPrevSeek && w.core != nil {
		_ = w.core.SeekBy(prevSeek)
	}

	cancel := ctx.After(arrowHoldDelay, func() {
		w.activateArrowHold(gen)
	})
	w.mu.Lock()
	if w.arrowHold.gen == gen && w.arrowHold.pending {
		w.arrowHold.cancel = cancel
	} else if cancel != nil {
		cancel()
	}
	w.mu.Unlock()
}

func (w *MainWindow) handleArrowHoldKeyDown(ev ui.KeyEvent, keyStr string, seekSec float64) bool {
	if ev.Repeat {
		w.mu.Lock()
		if w.arrowHold.suppressedKey == ev.Key {
			w.mu.Unlock()
			return true
		}
		if w.arrowHold.active && w.arrowHold.key == ev.Key {
			w.mu.Unlock()
			return true
		}
		if w.arrowHold.pending && w.arrowHold.key == ev.Key {
			cancel := w.arrowHold.cancel
			w.arrowHold.pending = false
			w.arrowHold.active = true
			w.arrowHold.cancel = nil
			w.arrowHold.gen++
			w.mu.Unlock()
			if cancel != nil {
				cancel()
			}
			if w.core != nil {
				_ = w.core.BeginTemporarySpeed(w.arrowHoldTargetSpeed(ev.Key))
			}
			return true
		}
		w.mu.Unlock()
		return w.core.HandleKeyEventWithDefault(keyStr, func() { _ = w.core.SeekBy(seekSec) })
	}

	w.mu.Lock()
	alreadyActive := w.arrowHold.active && w.arrowHold.key == ev.Key
	w.mu.Unlock()
	if alreadyActive {
		return true
	}
	return w.core.HandleKeyEventWithDefault(keyStr, func() { w.beginArrowHold(ev.Key, seekSec) })
}

func (w *MainWindow) handleArrowHoldKeyUp(ev ui.KeyEvent, allowSeek bool) bool {
	if ev.Key != ui.KeyLeft && ev.Key != ui.KeyRight {
		return false
	}
	w.mu.Lock()
	if w.arrowHold.suppressedKey == ev.Key {
		w.arrowHold.suppressedKey = 0
		w.mu.Unlock()
		return true
	}
	if w.arrowHold.key != ev.Key || (!w.arrowHold.pending && !w.arrowHold.active) {
		w.mu.Unlock()
		return false
	}
	wasPending := w.arrowHold.pending
	wasActive := w.arrowHold.active
	seekSec := w.arrowHold.seekSec
	cancel := w.arrowHold.cancel
	w.arrowHold.key = 0
	w.arrowHold.seekSec = 0
	w.arrowHold.pending = false
	w.arrowHold.active = false
	w.arrowHold.cancel = nil
	w.arrowHold.gen++
	w.mu.Unlock()

	if cancel != nil {
		cancel()
	}
	if wasActive {
		if w.core != nil {
			_ = w.core.EndTemporarySpeed()
		}
		return true
	}
	if wasPending && allowSeek && !w.closed.Load() && !w.cropActiveSig.Peek() && w.core != nil {
		_ = w.core.SeekBy(seekSec)
		w.clearRecentSingleClick()
	}
	return true
}

type forceTouchAction int

const (
	forceTouchNone forceTouchAction = iota
	forceTouchFullscreen
	forceTouchPause
	forceTouchHideOSC
	// The legacy mouse-action enum reserves values 4 through 6.
	forceTouchWindowSize forceTouchAction = 7
)

func (w *MainWindow) forceTouchAction() forceTouchAction {
	if w.cfg.String(config.KeyForceTouchAction) == "windowSize" ||
		w.cfg.Int(config.KeyForceTouchAction) == int(forceTouchWindowSize) {
		return forceTouchWindowSize
	}
	return forceTouchAction(readEnum(w.cfg, config.KeyForceTouchAction, config.MouseClickActionNone))
}

func (w *MainWindow) handleForceTouch(action forceTouchAction) {
	if w.core == nil {
		return
	}
	switch action {
	case forceTouchFullscreen, forceTouchPause, forceTouchHideOSC:
		w.core.HandleMouseAction(config.MouseClickAction(action))
	case forceTouchWindowSize:
		w.SetVideoSize(1)
	}
}

func (w *MainWindow) handlePinchEvent(pn ui.Pinch) {
	w.handlePinchAt(pn, time.Now())
}

func (w *MainWindow) handlePinchAt(pn ui.Pinch, now time.Time) {
	scale := float64(pn.Scale)
	if w.core == nil || scale <= 0 || scale == 1 || math.IsNaN(scale) || math.IsInf(scale, 0) {
		return
	}
	action := readEnum[config.PinchAction](w.cfg, config.KeyPinchAction, config.PinchActionWindowSize)
	pinch := &w.pinch
	if pinch.ignored && (pinch.native || now.Sub(pinch.last) <= 220*time.Millisecond) {
		return
	}
	if pinch.scale == 0 || pinch.action != action || (!pinch.native && now.Sub(pinch.last) > 220*time.Millisecond) {
		*pinch = stagePinch{native: pinch.native, action: action, scale: 1}
	}
	pinch.last = now
	const fullscreenThreshold = 1.15
	switch action {
	case config.PinchActionWindowSize:
		pinch.scale *= scale
		pinch.resizing = true
		w.core.HandlePinchAction(action, scale)
		pinch.resizing = false
	case config.PinchActionFullscreen:
		pinch.scale *= scale
		// Separate entry and exit thresholds, and latch until the next gesture.
		full := w.isFullScreenSig.Peek()
		if !pinch.fired && ((!full && pinch.scale >= fullscreenThreshold) || (full && pinch.scale <= 1/fullscreenThreshold)) {
			pinch.fired = true
			w.core.HandlePinchAction(action, scale)
		}
	}
}

func (w *MainWindow) handleKeyEvent(ev ui.KeyEvent) bool {
	if ev.Key == ui.KeyEscape {
		w.cancelPendingSingleClick()
		w.clearRecentSingleClick()
		if w.cancelArrowHold(true) {
			return true
		}
		if w.cropActiveSig.Peek() {
			w.ExitInteractiveCrop(false)
			return true
		}
		if w.handleReviewEscape() {
			return true
		}
		if w.isBigScreenPeek() {
			return w.handleBigScreenBack()
		}
		if w.isFullScreenSig.Peek() {
			w.SetFullScreen(false)
			return true
		}
	}
	if ev.Key == ui.KeyEnter && w.cropActiveSig.Peek() {
		w.ExitInteractiveCrop(true)
		return true
	}
	if w.cropActiveSig.Peek() {
		return false
	}
	if w.isBigScreenPeek() && ev.Mods == 0 {
		if _, active := w.ActiveMinimalAdjustment(); active {
			switch ev.Key {
			case ui.KeyLeft:
				return w.StepMinimalAdjustment(-1)
			case ui.KeyRight:
				return w.StepMinimalAdjustment(+1)
			}
		}
		if !w.controlsVisible.Peek() && !w.anyOSCPopoverOpenPeek() {
			switch ev.Key {
			case ui.KeyLeft, ui.KeyRight:
				if w.bigScreen.progressiveSeeker != nil && w.CurrentSnapshot().CanSeek() {
					if !ev.Repeat {
						dir := tvcontrol.SeekRight
						if ev.Key == ui.KeyLeft {
							dir = tvcontrol.SeekLeft
						}
						w.bigScreen.progressiveSeeker.Press(dir, w.CurrentSnapshot().Position)
					}
					return true
				}
			case ui.KeyEnter:
				snap := w.CurrentSnapshot()
				if snap.ActiveSegment != nil && !snap.InMiniPlayer {
					if w.core != nil {
						w.core.SkipActiveSegment()
					}
					return true
				}
				if w.IsNextEpisodeCountdownVisible() {
					if w.core != nil {
						_ = w.core.PlaylistNext()
					}
					w.dismissNextEpisodeCountdown()
					return true
				}
			}
		}
	}
	if w.handleReviewKeyEvent(ev) {
		return true
	}
	if w.core == nil {
		return false
	}
	keyStr := KeyEventToMPVKey(ev)
	if keyStr == "" {
		return false
	}
	var handled bool
	if seconds, ok := keyboardSeekStep(w.cfg, ev); ok {
		if ev.Mods == 0 && w.cfg.Bool(config.KeyArrowHoldSpeedEnabled) && w.snapSig.Peek().CanSeek() {
			handled = w.handleArrowHoldKeyDown(ev, keyStr, seconds)
		} else {
			handled = w.core.HandleKeyEventWithDefault(keyStr, func() { _ = w.core.SeekBy(seconds) })
		}
	} else {
		handled = w.core.HandleKeyEvent(keyStr)
	}
	if handled {
		w.clearRecentSingleClick()
	}
	return handled
}

// RightEdgeDropZoneWidth returns the right-edge reveal strip width in DIPs.
func RightEdgeDropZoneWidth(winW float32) float32 {
	if winW <= 0 {
		return 96
	}
	return max(float32(80), min(float32(140), winW*0.22))
}

// IsInRightEdgeDropZone reports whether x lies inside the right-edge playlist reveal zone.
func IsInRightEdgeDropZone(x, winW float32) bool {
	if winW <= 0 {
		return false
	}
	return x >= winW-RightEdgeDropZoneWidth(winW)
}

// HasMediaPath reports whether paths contains at least one non-subtitle, non-LUT media file or URL.
func HasMediaPath(paths []string) bool {
	_, _, media := SplitDroppedPathsWithLUTs(paths)
	return len(media) > 0
}

// openRightPlaylistForDrag reveals the unified right-side playlist panel when
// media files are dragged toward the right edge of the window (skipping pure subtitle drags).
func (w *MainWindow) openRightPlaylistForDrag(paths []string) {
	if w.cropActiveSig.Peek() {
		return
	}
	if len(paths) > 0 && !HasMediaPath(paths) {
		return
	}
	w.showSidebarTab(appuib.SidebarPlaylist)
}

// HandleDroppedPaths loads any dropped LUT (.cube/.3dl) or subtitle files immediately
// and opens/enqueues any remaining media files or URLs (or routes to Compare B when
// Alt/Option is held in Studio mode).
func (w *MainWindow) HandleDroppedPaths(paths []string) {
	w.HandleDroppedPathsWithMods(paths, w.review.altHeld.Load())
}
