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

// ScrollSensitivityMultiplier maps IINA's 4-level sensitivity setting (1..4) to a multiplier.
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

// KeyEventToMPVKey translates a MyGo ui.KeyEvent into an mpv/IINA normalized key binding string.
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

func (w *MainWindow) seekStepAmount() float64 {
	level := w.cfg.Int(config.KeyRelativeSeekAmount)
	return 5.0 * ScrollSensitivityMultiplier(level)
}

// attachRootInputHandlers binds window-wide keyboard shortcuts and file/data drag-and-drop
// to the root HStack container without intercepting pointer/scroll events inside the docked sidebar.
func (w *MainWindow) attachRootInputHandlers(root ui.Element, c *ui.Context) {
	// Keyboard events normalized & forwarded to core.HandleKeyEvent
	root.OnKey(func(ev ui.KeyEvent) bool {
		if c.FocusTakesText() {
			return false
		}
		return w.handleKeyEvent(ev)
	})

	root.OnKeyUp(func(ev ui.KeyEvent) bool {
		return !c.FocusTakesText() && w.handleKeyUp(ev)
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

// attachStagePointerHandlers binds video-area mouse, scroll, and pinch gestures strictly
// to the left Video Stage so clicking, scrolling, or drag-resizing the docked right sidebar
// is never swallowed or misinterpreted as a video click/scroll.
func (w *MainWindow) attachStagePointerHandlers(stage ui.Element) {
	// Pointer movement reveals fadeable controls and resets auto-hide timer.
	stage.OnPointerMove(func(_, _ float32) {
		if !w.cropActiveSig.Peek() {
			w.FadeInControls()
		}
	})

	// Single / Double / Right / Middle mouse clicks on the video stage
	w.videoStage = stage
	stage.OnPointer(w.handleStagePointer)

	// Vertical & horizontal scroll wheel with 4-level sensitivity and inertia filtering
	stage.OnScroll(func(ev ui.ScrollEvent) bool {
		if w.cropActiveSig.Peek() {
			return false
		}
		return w.handleScrollEvent(ev)
	})

	// Trackpad / touchscreen pinch gesture
	stage.OnPinch(func(pn ui.Pinch) {
		if w.cropActiveSig.Peek() {
			return
		}
		w.handlePinchEvent(pn)
	})
}

func (w *MainWindow) handleMousePress(ev ui.PointerEvent) {
	if w.core == nil {
		return
	}
	var action config.MouseClickAction
	switch ev.Button {
	case 0: // Primary button
		if ev.Clicks >= 2 {
			action = readEnum[config.MouseClickAction](w.cfg, config.KeyDoubleClickAction, config.MouseClickActionFullscreen)
		} else {
			action = readEnum[config.MouseClickAction](w.cfg, config.KeySingleClickAction, config.MouseClickActionHideOSC)
		}
	case 1: // Secondary (right) button
		action = readEnum[config.MouseClickAction](w.cfg, config.KeyRightClickAction, config.MouseClickActionPause)
		if action == config.MouseClickActionNone && w.actions.ShowAppContextMenu != nil {
			w.actions.ShowAppContextMenu(w.Window())
			return
		}
	case 2: // Middle button
		action = readEnum[config.MouseClickAction](w.cfg, config.KeyMiddleClickAction, config.MouseClickActionNone)
	default:
		return
	}
	if action != config.MouseClickActionNone {
		w.core.HandleMouseAction(action)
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
	// Filter trackpad momentum/inertia scroll to avoid accidental seeks/volume jumps (IINA parity).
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
		win.OnBlur(func() { w.forcePress = nil })
	})
}

func (w *MainWindow) handleStagePointer(ev ui.PointerEvent) {
	if ev.Kind == ui.PointerCancel || w.cropActiveSig.Peek() {
		w.forcePress = nil
		w.stagePressConsumed = false
		return
	}
	switch ev.Kind {
	case ui.PointerPress:
		w.forcePress, w.forceFired = nil, false
		w.stagePressConsumed = w.dispatchStageMouse("mouseDown", ev)
		if w.stagePressConsumed {
			return
		}
		if ev.Button == 0 && w.goos == "darwin" && w.forceTouchAction() != forceTouchNone && w.extras.SupportsForceTouch() {
			w.forcePress = &ev
		}
		w.FadeInControls()
	case ui.PointerMove:
		// MyGo only sends PointerMove to OnPointer during a captured press.
		if w.dispatchStageMouse("mouseDrag", ev) {
			w.stagePressConsumed = true
			w.forcePress = nil
		}
	case ui.PointerRelease:
		handled := w.dispatchStageMouse("mouseUp", ev)
		click := !handled && !w.stagePressConsumed && !w.forceFired && w.videoStage.Bounds().Contains(ev.Window)
		w.forcePress = nil
		w.stagePressConsumed = false
		w.forceFired = false
		if click {
			w.FadeInControls()
			w.handleMousePress(ev)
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
	if w.core == nil || w.cropActiveSig.Peek() {
		return false
	}
	key := KeyEventToMPVKey(ev)
	return key != "" && w.core.DispatchPluginInput(plugin.InputEvent{Type: "keyUp", Key: key, Args: []any{map[string]any{
		"isRepeat": ev.Repeat, "modifiers": int(ev.Mods),
	}}})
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
		w.restoreVideoWindowSize()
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
		if w.cropActiveSig.Peek() {
			w.ExitInteractiveCrop(false)
			return true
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
	if w.core == nil {
		return false
	}
	keyStr := KeyEventToMPVKey(ev)
	if keyStr == "" {
		return false
	}
	return w.core.HandleKeyEvent(keyStr)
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

// HasMediaPath reports whether paths contains at least one non-subtitle media file or URL.
func HasMediaPath(paths []string) bool {
	_, media := SplitDroppedPaths(paths)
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

// HandleDroppedPaths loads any dropped subtitle files immediately via LoadExternalSubtitle
// and opens/enqueues any remaining media files or URLs.
func (w *MainWindow) HandleDroppedPaths(paths []string) {
	if w.core == nil || len(paths) == 0 {
		return
	}
	subs, media := SplitDroppedPaths(paths)
	for _, sub := range subs {
		_ = w.core.LoadExternalSubtitle(sub)
	}
	if len(media) > 0 {
		w.core.OpenURLs(media)
	}
}
