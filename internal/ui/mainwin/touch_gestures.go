package mainwin

import (
	"context"
	"fmt"
	"math"
	"sync"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/kubai087/kubai-icons/packages/mygo/line"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/mobilebridge"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/platform"
	"github.com/nexmoe/BeePlayer/internal/ui/components"
	"github.com/nexmoe/BeePlayer/internal/ui/theme"
)

const (
	touchDragThresholdDIP           float32 = 10
	touchSideZoneFraction           float32 = 0.35
	touchSeekSecPerDIPFallback      float64 = 0.25
	touchSeekFullWidthSec           float64 = 90.0
	touchEdgeExclusionHorizontalDIP float32 = 20
	touchEdgeExclusionVerticalDIP   float32 = 32
	touchSwipeMinimizeMaxStartY     float32 = 88
	touchSwipeMinimizeTriggerDY     float32 = 84
	touchDoubleTapSeekStepSec       float64 = 10.0
	touchDoubleTapAccumWindow               = 650 * time.Millisecond
	touchLongPressDelay                     = 420 * time.Millisecond
	touchLongPressMaxMoveDIP        float32 = 10
	touchUnlockPromptDuration               = 3 * time.Second
)

var (
	mobileIconsOnce    sync.Once
	cachedSunSVG       *ui.SVG
	cachedLockSVG      *ui.SVG
	cachedUnlockSVG    *ui.SVG
	cachedMaximize2SVG *ui.SVG
	cachedMinimize2SVG *ui.SVG
)

const (
	lockSVGMarkup      = `<svg xmlns="http://www.w3.org/2000/svg" width="24" height="24" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><rect width="18" height="11" x="3" y="11" rx="2" ry="2"/><path d="M7 11V7a5 5 0 0 1 10 0v4"/></svg>`
	unlockSVGMarkup    = `<svg xmlns="http://www.w3.org/2000/svg" width="24" height="24" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><rect width="18" height="11" x="3" y="11" rx="2" ry="2"/><path d="M7 11V7a5 5 0 0 1 9.9-1"/></svg>`
	maximize2SVGMarkup = `<svg xmlns="http://www.w3.org/2000/svg" width="24" height="24" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><polyline points="15 3 21 3 21 9"/><polyline points="9 21 3 21 3 15"/><line x1="21" x2="14" y1="3" y2="10"/><line x1="3" x2="10" y1="21" y2="14"/></svg>`
	minimize2SVGMarkup = `<svg xmlns="http://www.w3.org/2000/svg" width="24" height="24" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><polyline points="4 14 10 14 10 20"/><polyline points="20 10 14 10 14 4"/><line x1="14" x2="21" y1="10" y2="3"/><line x1="3" x2="10" y1="21" y2="14"/></svg>`
)

func initMobileIcons() {
	mobileIconsOnce.Do(func() {
		cachedSunSVG = line.Sun().SVG(line.Options{
			Variant:     line.Outline,
			StrokeWidth: theme.LineStrokeWidth,
		}, false)
		if parsed, err := ui.ParseSVG([]byte(lockSVGMarkup)); err == nil {
			cachedLockSVG = parsed
		}
		if parsed, err := ui.ParseSVG([]byte(unlockSVGMarkup)); err == nil {
			cachedUnlockSVG = parsed
		}
		if parsed, err := ui.ParseSVG([]byte(maximize2SVGMarkup)); err == nil {
			cachedMaximize2SVG = parsed
		}
		if parsed, err := ui.ParseSVG([]byte(minimize2SVGMarkup)); err == nil {
			cachedMinimize2SVG = parsed
		}
	})
}

func mobileSunIcon() *ui.SVG {
	initMobileIcons()
	return cachedSunSVG
}

func mobileLockIcon() *ui.SVG {
	initMobileIcons()
	return cachedLockSVG
}

func mobileUnlockIcon() *ui.SVG {
	initMobileIcons()
	return cachedUnlockSVG
}

func mobileMaximize2Icon() *ui.SVG {
	initMobileIcons()
	return cachedMaximize2SVG
}

func mobileMinimize2Icon() *ui.SVG {
	initMobileIcons()
	return cachedMinimize2SVG
}

type touchGestureKind uint8

const (
	touchGestureNone touchGestureKind = iota
	touchGestureSeek
	touchGestureBrightness
	touchGestureVolume
	touchGestureMinimize
	touchGestureIgnored
)

// TouchHUDState holds the reactive state for mobile touch drag preview pills.
type TouchHUDState struct {
	Active      bool
	Kind        touchGestureKind
	TargetSec   float64
	DeltaSec    float64
	DurationSec float64
	Level       float64 // Normalized 0..1 for brightness or volume.
}

// TouchDoubleTapState holds the reactive state for cumulative side ±10s double-tap pills.
type TouchDoubleTapState struct {
	Active   bool
	Side     int     // -1 = left, +1 = right
	AccumSec float64 // e.g. -10, -20, -30 or +10, +20, +30
	TapCount int
}

type touchDragState struct {
	tracking      bool
	engaged       bool
	kind          touchGestureKind
	start         ui.Point
	stageBounds   ui.Rect
	startPosSec   float64
	durationSec   float64
	canSeek       bool
	startLevel    float64
	currentDelta  float64
	currentLevel  float64
	minimizeFired bool

	brightnessLevel float64
	brightnessInit  bool
	volumeLevel     float64
	volumeInit      bool

	// Cumulative double-tap ±10s seek state.
	doubleTapActive   bool
	doubleTapSide     int
	doubleTapAccumSec float64
	doubleTapCount    int
	doubleTapGen      uint64
	doubleTapCancel   func()

	// Long-press temporary 2x speed state.
	longPressPending bool
	longPressActive  bool
	longPressStart   ui.Point
	longPressGen     uint64
	longPressCancel  func()

	// Optional hooks for tests; nil defaults to mobilebridge.
	getBrightness func(context.Context) (float64, error)
	setBrightness func(context.Context, float64) error
	getVolume     func(context.Context) (float64, error)
	setVolume     func(context.Context, float64) error
}

func (w *MainWindow) isTouchGestureEnabled() bool {
	return w.IsEmbedded() || platform.IsMobile()
}

// IsInTouchEdgeSafeZone reports whether a pointer down position lies inside the
// iOS/Android system edge gesture safe zone (within 20 DIP of left/right edges
// for back-swipe, or within 32 DIP of top/bottom edges for Control Center / Home).
func IsInTouchEdgeSafeZone(pt ui.Point, bounds ui.Rect) bool {
	if bounds.W <= 0 || bounds.H <= 0 {
		return false
	}
	relX := pt.X - bounds.X
	relY := pt.Y - bounds.Y
	if relX < touchEdgeExclusionHorizontalDIP || relX > bounds.W-touchEdgeExclusionHorizontalDIP {
		return true
	}
	if relY < touchEdgeExclusionVerticalDIP || relY > bounds.H-touchEdgeExclusionVerticalDIP {
		return true
	}
	return false
}

// TouchSeekSecPerDIP computes proportional horizontal seek sensitivity for a
// stage width so a full-width swipe maps cleanly to ±90s (clamped to a comfortable
// range across phones and unfolded tablets).
func TouchSeekSecPerDIP(stageW float32) float64 {
	if stageW <= 0 {
		return touchSeekSecPerDIPFallback
	}
	v := touchSeekFullWidthSec / float64(stageW)
	if v < 0.08 {
		return 0.08
	}
	if v > 0.35 {
		return 0.35
	}
	return v
}

// FormatTouchSeekOffset formats a signed seek preview delta such as "+0:24" or "-1:05".
func FormatTouchSeekOffset(deltaSec float64) string {
	if math.IsNaN(deltaSec) || math.IsInf(deltaSec, 0) {
		return "+0:00"
	}
	sign := "+"
	if deltaSec < 0 {
		sign = "-"
	}
	total := int(math.Round(math.Abs(deltaSec)))
	h := total / 3600
	m := (total % 3600) / 60
	sec := total % 60
	if h > 0 {
		return fmt.Sprintf("%s%d:%02d:%02d", sign, h, m, sec)
	}
	return fmt.Sprintf("%s%d:%02d", sign, m, sec)
}

// FormatTouchSeekTarget formats an absolute target timestamp in HH:MM:SS (e.g. "00:14:32").
func FormatTouchSeekTarget(targetSec float64) string {
	if math.IsNaN(targetSec) || math.IsInf(targetSec, 0) || targetSec < 0 {
		targetSec = 0
	}
	total := int(math.Round(targetSec))
	h := total / 3600
	m := (total % 3600) / 60
	sec := total % 60
	return fmt.Sprintf("%02d:%02d:%02d", h, m, sec)
}

// FormatTouchDoubleTapDelta formats cumulative double-tap seek deltas such as "-20s" or "+30s".
func FormatTouchDoubleTapDelta(deltaSec float64) string {
	n := int(math.Round(math.Abs(deltaSec)))
	if deltaSec < 0 {
		return fmt.Sprintf("-%ds", n)
	}
	return fmt.Sprintf("+%ds", n)
}

func (w *MainWindow) stageBoundsForTouch() ui.Rect {
	var b ui.Rect
	if w.videoStage.Valid() {
		b = w.videoStage.Bounds()
	}
	w.mu.Lock()
	ctx := w.viewCtx
	w.mu.Unlock()
	if (b.W <= 0 || b.H <= 0) && ctx != nil {
		sz := ctx.Size().Peek()
		if sz.Width > 0 && sz.Height > 0 {
			b = ui.Rect{W: sz.Width, H: sz.Height}
		}
	}
	// When iPhone Duo Tabletop Flex Deck is active, restrict touch gesture bounds
	// strictly to the upper video pane above the fold crease.
	if ctx != nil && b.W > 0 && b.H > 0 {
		sz := ctx.Size().Peek()
		fm := ComputeTabletopFoldMetrics(ctx.Reserved().Peek(), sz.Width, sz.Height, w.isTouchGestureEnabled())
		if fm.Active && fm.TopHeight > 0 && fm.TopHeight < b.H {
			b.H = fm.TopHeight
		}
	}
	return b
}

func (w *MainWindow) readTouchBrightness() float64 {
	if w.touchDrag.getBrightness != nil {
		if v, err := w.touchDrag.getBrightness(context.Background()); err == nil && !math.IsNaN(v) {
			v = clamp01(v)
			w.touchDrag.brightnessLevel = v
			w.touchDrag.brightnessInit = true
			return v
		}
	}
	if !w.touchDrag.brightnessInit {
		w.touchDrag.brightnessLevel = 0.5
		w.touchDrag.brightnessInit = true
		if mobilebridge.Available() {
			go func() {
				if v, err := mobilebridge.Brightness(context.Background()); err == nil && !math.IsNaN(v) {
					w.dispatch(func() {
						if !w.touchDrag.engaged {
							w.touchDrag.brightnessLevel = clamp01(v)
						}
					})
				}
			}()
		}
	}
	return clamp01(w.touchDrag.brightnessLevel)
}

func (w *MainWindow) applyTouchBrightness(level float64) {
	level = clamp01(level)
	w.touchDrag.brightnessLevel = level
	w.touchDrag.brightnessInit = true
	if w.touchDrag.setBrightness != nil {
		_ = w.touchDrag.setBrightness(context.Background(), level)
		return
	}
	if mobilebridge.Available() {
		go func(v float64) {
			_ = mobilebridge.SetBrightness(context.Background(), v)
		}(level)
	}
}

func (w *MainWindow) readTouchVolume() float64 {
	if w.touchDrag.getVolume != nil {
		if v, err := w.touchDrag.getVolume(context.Background()); err == nil && !math.IsNaN(v) {
			v = clamp01(v)
			w.touchDrag.volumeLevel = v
			w.touchDrag.volumeInit = true
			return v
		}
	}
	if mobilebridge.Available() && !w.touchDrag.volumeInit {
		w.touchDrag.volumeInit = true
		snap := w.CurrentSnapshot()
		if snap.Muted {
			w.touchDrag.volumeLevel = 0
		} else {
			w.touchDrag.volumeLevel = clamp01(snap.Volume / 100.0)
		}
		go func() {
			if v, err := mobilebridge.Volume(context.Background()); err == nil && !math.IsNaN(v) {
				w.dispatch(func() {
					if !w.touchDrag.engaged {
						w.touchDrag.volumeLevel = clamp01(v)
					}
				})
			}
		}()
		return clamp01(w.touchDrag.volumeLevel)
	}
	snap := w.CurrentSnapshot()
	if snap.Muted {
		return 0
	}
	return clamp01(snap.Volume / 100.0)
}

func (w *MainWindow) applyTouchVolume(level float64) {
	level = clamp01(level)
	w.touchDrag.volumeLevel = level
	w.touchDrag.volumeInit = true
	if w.touchDrag.setVolume != nil {
		_ = w.touchDrag.setVolume(context.Background(), level)
		return
	}
	if mobilebridge.Available() {
		go func(v float64) {
			_ = mobilebridge.SetVolume(context.Background(), v)
		}(level)
		return
	}
	if w.core != nil {
		_ = w.core.SetVolume(math.Round(level * 100))
	}
}

// IsTouchLocked reports whether mobile screen touch lock is currently active.
func (w *MainWindow) IsTouchLocked() bool {
	return w.touchLockedSig != nil && w.touchLockedSig.Peek()
}

// IsUnlockPromptVisible reports whether the temporary "Unlock" capsule is currently visible.
func (w *MainWindow) IsUnlockPromptVisible() bool {
	return w.unlockPromptVisibleSig != nil && w.unlockPromptVisibleSig.Peek()
}

// SetTouchLocked enables or disables mobile screen lock.
// When locked, all taps/drags/double-taps/long-presses on the stage are ignored and
// the OSC/titlebar stay hidden; tapping the locked stage briefly reveals ONLY a
// frosted "Unlock" capsule for 3s.
func (w *MainWindow) SetTouchLocked(locked bool) {
	if w.touchLockedSig == nil {
		return
	}
	if w.touchLockedSig.Peek() == locked {
		if locked {
			w.revealUnlockPrompt()
		}
		return
	}
	w.touchLockedSig.Set(locked)
	mygo.Haptics.Light()
	if locked {
		w.cancelTouchGesture()
		w.cancelTouchDoubleTap()
		w.cancelPendingSingleClick()
		w.clearRecentSingleClick()
		w.closeOSCPopovers()
		w.cancelControlsAutoHide()
		w.controlsVisible.Set(false)
		w.clearThumbnailPeek()
		w.revealUnlockPrompt()
	} else {
		w.cancelUnlockPrompt()
		w.FadeInControls()
	}
}

// ToggleTouchLock toggles mobile screen lock mode.
func (w *MainWindow) ToggleTouchLock() {
	w.SetTouchLocked(!w.IsTouchLocked())
}

func (w *MainWindow) revealUnlockPrompt() {
	if !w.IsTouchLocked() || w.unlockPromptVisibleSig == nil {
		return
	}
	w.cancelUnlockPromptTimerOnly()
	w.unlockPromptVisibleSig.Set(true)

	w.mu.Lock()
	ctx := w.viewCtx
	w.unlockPromptGen++
	gen := w.unlockPromptGen
	w.mu.Unlock()
	if ctx == nil {
		return
	}
	cancel := ctx.After(touchUnlockPromptDuration, func() {
		w.mu.Lock()
		if w.unlockPromptGen != gen {
			w.mu.Unlock()
			return
		}
		w.unlockPromptCancel = nil
		w.mu.Unlock()
		if w.unlockPromptVisibleSig != nil {
			w.unlockPromptVisibleSig.Set(false)
		}
	})
	w.mu.Lock()
	if w.unlockPromptGen == gen {
		w.unlockPromptCancel = cancel
	} else if cancel != nil {
		cancel()
	}
	w.mu.Unlock()
}

func (w *MainWindow) cancelUnlockPromptTimerOnly() {
	w.mu.Lock()
	w.unlockPromptGen++
	cancel := w.unlockPromptCancel
	w.unlockPromptCancel = nil
	w.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

func (w *MainWindow) cancelUnlockPrompt() {
	w.cancelUnlockPromptTimerOnly()
	if w.unlockPromptVisibleSig != nil && w.unlockPromptVisibleSig.Peek() {
		w.unlockPromptVisibleSig.Set(false)
	}
}

// FormatTempSpeedLabel formats the temporary hold-speed indicator text (e.g. "2x >>", "1.5x >>", "3x >>").
func FormatTempSpeedLabel(speed float64) string {
	return components.FormatSpeedValue(speed) + "x >>"
}

// mobileLongPressSpeed resolves the mobile long-press temporary speed synchronized with
// desktop's Right-Arrow hold speed configuration (KeyArrowHoldSpeedEnabled / KeyArrowHoldSpeedForward).
func (w *MainWindow) mobileLongPressSpeed() (float64, bool) {
	if w.cfg != nil && !w.cfg.Bool(config.KeyArrowHoldSpeedEnabled) {
		return 0, false
	}
	return config.ArrowHoldSpeedForward(w.cfg), true
}

// IsTouchTempSpeed2xActive reports whether mobile long-press temporary speed is active.
func (w *MainWindow) IsTouchTempSpeed2xActive() bool {
	return w.touchDrag.longPressActive || (w.touchTempSpeed2xSig != nil && w.touchTempSpeed2xSig.Peek())
}

func (w *MainWindow) armTouchLongPress(start ui.Point) {
	w.cancelTouchLongPressTimer()
	w.mu.Lock()
	ctx := w.viewCtx
	w.mu.Unlock()
	if ctx == nil || w.core == nil || w.IsTouchLocked() {
		return
	}
	if _, enabled := w.mobileLongPressSpeed(); !enabled {
		return
	}
	w.touchDrag.longPressPending = true
	w.touchDrag.longPressActive = false
	w.touchDrag.longPressStart = start
	w.touchDrag.longPressGen++
	gen := w.touchDrag.longPressGen

	cancel := ctx.After(touchLongPressDelay, func() {
		if w.closed.Load() || w.cropActiveSig.Peek() || w.IsTouchLocked() {
			return
		}
		if !w.touchDrag.longPressPending || w.touchDrag.longPressGen != gen || w.touchDrag.engaged {
			return
		}
		speed, enabled := w.mobileLongPressSpeed()
		if !enabled {
			w.touchDrag.longPressPending = false
			w.touchDrag.longPressCancel = nil
			return
		}
		w.touchDrag.longPressPending = false
		w.touchDrag.longPressCancel = nil
		w.touchDrag.longPressActive = true
		w.touchDrag.tracking = false
		w.stagePressConsumed = true
		w.cancelPendingSingleClick()
		w.clearRecentSingleClick()
		w.cancelTouchDoubleTap()
		if w.touchTempSpeedValSig != nil {
			w.touchTempSpeedValSig.Set(speed)
		}
		if w.touchTempSpeed2xSig != nil {
			w.touchTempSpeed2xSig.Set(true)
		}
		// Clear any visible speed OSD so temporary hold never shows two indicators.
		if w.osdVisibleSig != nil && w.osdVisibleSig.Peek() && w.osdMsgSig != nil && w.osdMsgSig.Peek().Type == model.OSDSpeed {
			w.cancelOSDFade()
			w.osdVisibleSig.Set(false)
		}
		if w.core != nil {
			_ = w.core.BeginTemporarySpeed(speed)
		}
		mygo.Haptics.Light()
	})
	if w.touchDrag.longPressGen == gen && w.touchDrag.longPressPending {
		w.touchDrag.longPressCancel = cancel
	} else if cancel != nil {
		cancel()
	}
}

func (w *MainWindow) cancelTouchLongPressTimer() {
	w.touchDrag.longPressGen++
	w.touchDrag.longPressPending = false
	cancel := w.touchDrag.longPressCancel
	w.touchDrag.longPressCancel = nil
	if cancel != nil {
		cancel()
	}
}

func (w *MainWindow) endTouchLongPress2x() bool {
	w.cancelTouchLongPressTimer()
	if !w.touchDrag.longPressActive {
		return false
	}
	w.touchDrag.longPressActive = false
	if w.touchTempSpeed2xSig != nil && w.touchTempSpeed2xSig.Peek() {
		w.touchTempSpeed2xSig.Set(false)
	}
	if w.core != nil {
		// Suppress the transient restore-speed OSD emitted synchronously by EndTemporarySpeed
		// so releasing mobile long-press dismisses cleanly without flashing a second indicator.
		w.suppressTempSpeedOSD.Store(true)
		_ = w.core.EndTemporarySpeed()
		w.postPlayerUpdate(func() {
			w.suppressTempSpeedOSD.Store(false)
		})
	}
	return true
}

// TouchDoubleTapHUD returns the current cumulative double-tap seek capsule state (for UI & tests).
func (w *MainWindow) TouchDoubleTapHUD() TouchDoubleTapState {
	if w.touchDoubleTapSig == nil {
		return TouchDoubleTapState{}
	}
	return w.touchDoubleTapSig.Peek()
}

func (w *MainWindow) cancelTouchDoubleTap() {
	w.touchDrag.doubleTapGen++
	w.touchDrag.doubleTapActive = false
	w.touchDrag.doubleTapSide = 0
	w.touchDrag.doubleTapAccumSec = 0
	w.touchDrag.doubleTapCount = 0
	cancel := w.touchDrag.doubleTapCancel
	w.touchDrag.doubleTapCancel = nil
	if cancel != nil {
		cancel()
	}
	if w.touchDoubleTapSig != nil && w.touchDoubleTapSig.Peek().Active {
		w.touchDoubleTapSig.Set(TouchDoubleTapState{})
	}
}

func (w *MainWindow) triggerDoubleTapSideSeek(side int) {
	if side != -1 && side != +1 {
		return
	}
	delta := float64(side) * touchDoubleTapSeekStepSec
	if w.touchDrag.doubleTapActive && w.touchDrag.doubleTapSide == side {
		w.touchDrag.doubleTapAccumSec += delta
		w.touchDrag.doubleTapCount++
	} else {
		w.touchDrag.doubleTapActive = true
		w.touchDrag.doubleTapSide = side
		w.touchDrag.doubleTapAccumSec = delta
		w.touchDrag.doubleTapCount = 1
	}

	if w.core != nil {
		exact := w.exactSeekSig != nil && w.exactSeekSig.Peek() == config.SeekOptionExact
		_ = w.core.Seek(delta, exact)
	}
	mygo.Haptics.Light()

	if w.touchDoubleTapSig != nil {
		w.touchDoubleTapSig.Set(TouchDoubleTapState{
			Active:   true,
			Side:     side,
			AccumSec: w.touchDrag.doubleTapAccumSec,
			TapCount: w.touchDrag.doubleTapCount,
		})
	}

	// Arm / reset the 650ms accumulation & auto-fade window.
	if prev := w.touchDrag.doubleTapCancel; prev != nil {
		prev()
		w.touchDrag.doubleTapCancel = nil
	}
	w.touchDrag.doubleTapGen++
	gen := w.touchDrag.doubleTapGen
	w.mu.Lock()
	ctx := w.viewCtx
	w.mu.Unlock()
	if ctx == nil {
		return
	}
	cancel := ctx.After(touchDoubleTapAccumWindow, func() {
		if w.touchDrag.doubleTapGen != gen {
			return
		}
		w.touchDrag.doubleTapCancel = nil
		w.touchDrag.doubleTapActive = false
		w.touchDrag.doubleTapSide = 0
		w.touchDrag.doubleTapAccumSec = 0
		w.touchDrag.doubleTapCount = 0
		if w.touchDoubleTapSig != nil {
			w.touchDoubleTapSig.Set(TouchDoubleTapState{})
		}
	})
	if w.touchDrag.doubleTapGen == gen {
		w.touchDrag.doubleTapCancel = cancel
	} else if cancel != nil {
		cancel()
	}
}

// handleMobileStageTap processes primary taps on the mobile/embedded video stage:
// - Cumulative left (<30%) / right (>70%) double-tap ±10s seek with 650ms accumulation window;
// - Center double-tap to play/pause;
// - Single tap to toggle OSC visibility.
func (w *MainWindow) handleMobileStageTap(ev ui.PointerEvent) {
	if w.IsTouchLocked() {
		w.revealUnlockPrompt()
		return
	}
	if w.anyOSCPopoverOpenPeek() {
		w.cancelPendingSingleClick()
		w.clearRecentSingleClick()
		w.closeOSCPopovers()
		w.scheduleControlsAutoHide()
		return
	}
	bounds := w.stageBoundsForTouch()
	side := 0
	if bounds.W > 0 {
		relX := (ev.Window.X - bounds.X) / bounds.W
		if relX < 0.30 {
			side = -1
		} else if relX > 0.70 {
			side = +1
		}
	}

	// Rapid consecutive taps on the same side within 650ms accumulate (-10s -> -20s -> -30s)
	// regardless of whether the OS reports Clicks=3, 4, or resets to Clicks=1.
	if side != 0 && w.touchDrag.doubleTapActive && w.touchDrag.doubleTapSide == side {
		w.cancelPendingSingleClick()
		w.clearRecentSingleClick()
		w.triggerDoubleTapSideSeek(side)
		return
	}

	if ev.Clicks >= 2 && ev.Clicks%2 == 0 {
		w.cancelPendingSingleClick()
		if side != 0 {
			if recent := w.takeRecentSingleClick(); recent == config.MouseClickActionHideOSC {
				w.executeMouseClickAction(recent)
			}
			w.triggerDoubleTapSideSeek(side)
			return
		}
		if recent := w.takeRecentSingleClick(); recent != config.MouseClickActionNone && recent != config.MouseClickActionPause {
			w.executeMouseClickAction(recent)
		}
		w.cancelTouchDoubleTap()
		w.executeMouseClickAction(config.MouseClickActionPause)
		return
	}

	// Single tap outside an active same-side accumulation sequence.
	if w.touchDrag.doubleTapActive {
		w.cancelTouchDoubleTap()
	}
	w.scheduleSingleClickAction(config.MouseClickActionHideOSC)
}

func (w *MainWindow) beginTouchGestureTrack(ev ui.PointerEvent) {
	if !w.isTouchGestureEnabled() || ev.Button != 0 || w.IsTouchLocked() || w.anyOSCPopoverOpenPeek() {
		w.touchDrag.tracking = false
		w.touchDrag.engaged = false
		w.touchDrag.kind = touchGestureNone
		w.cancelTouchLongPressTimer()
		return
	}
	bounds := w.stageBoundsForTouch()
	if IsInTouchEdgeSafeZone(ev.Window, bounds) {
		w.touchDrag.tracking = false
		w.touchDrag.engaged = false
		w.touchDrag.kind = touchGestureNone
		w.cancelTouchLongPressTimer()
		return
	}
	snap := w.CurrentSnapshot()
	w.touchDrag.tracking = true
	w.touchDrag.engaged = false
	w.touchDrag.kind = touchGestureNone
	w.touchDrag.start = ev.Window
	w.touchDrag.stageBounds = bounds
	w.touchDrag.startPosSec = max(0, snap.Position)
	w.touchDrag.durationSec = max(0, snap.Duration)
	w.touchDrag.canSeek = snap.CanSeek()
	w.touchDrag.currentDelta = 0
	w.touchDrag.minimizeFired = false

	// Arm long-press temporary 2x speed only on initial touch press (not rapid double-tap).
	if ev.Clicks <= 1 && !w.touchDrag.doubleTapActive {
		w.armTouchLongPress(ev.Window)
	} else {
		w.cancelTouchLongPressTimer()
	}
}

// handleTouchGestureMove tracks pointer movement during a primary press in mobile/embedded mode.
// It returns true once long-press 2x is active or a drag gesture passes the 12 DIP threshold.
func (w *MainWindow) handleTouchGestureMove(ev ui.PointerEvent) bool {
	if w.IsTouchLocked() {
		return true
	}
	// Mutually exclusive: once temporary 2x speed engages, ignore all drag until release.
	if w.touchDrag.longPressActive {
		return true
	}
	if !w.touchDrag.tracking {
		return false
	}
	dx := ev.Window.X - w.touchDrag.start.X
	dy := ev.Window.Y - w.touchDrag.start.Y
	dist := float32(math.Hypot(float64(dx), float64(dy)))

	// Cancel pending long-press as soon as movement exceeds 10 DIP.
	if w.touchDrag.longPressPending && dist >= touchLongPressMaxMoveDIP {
		w.cancelTouchLongPressTimer()
	}

	if !w.touchDrag.engaged {
		if dist < touchDragThresholdDIP {
			return false
		}
		w.touchDrag.engaged = true
		w.cancelTouchLongPressTimer()
		w.cancelPendingSingleClick()
		w.clearRecentSingleClick()
		w.stagePressConsumed = true
		w.forcePress = nil

		bounds := w.touchDrag.stageBounds

		if math.Abs(float64(dx)) >= math.Abs(float64(dy)) {
			if w.touchDrag.canSeek {
				w.touchDrag.kind = touchGestureSeek
				mygo.Haptics.Selection()
			} else {
				w.touchDrag.kind = touchGestureIgnored
			}
		} else {
			relX := float32(0.5)
			if bounds.W > 0 {
				relX = (w.touchDrag.start.X - bounds.X) / bounds.W
			}
			switch {
			case relX < touchSideZoneFraction:
				w.touchDrag.kind = touchGestureBrightness
				w.touchDrag.startLevel = w.readTouchBrightness()
				w.touchDrag.currentLevel = w.touchDrag.startLevel
				mygo.Haptics.Selection()
			case relX > 1-touchSideZoneFraction:
				w.touchDrag.kind = touchGestureVolume
				w.touchDrag.startLevel = w.readTouchVolume()
				w.touchDrag.currentLevel = w.touchDrag.startLevel
				mygo.Haptics.Selection()
			default:
				w.touchDrag.kind = touchGestureIgnored
			}
		}
	}

	switch w.touchDrag.kind {
	case touchGestureSeek:
		secPerDIP := TouchSeekSecPerDIP(w.touchDrag.stageBounds.W)
		rawDelta := float64(dx) * secPerDIP
		target := w.touchDrag.startPosSec + rawDelta
		if target < 0 {
			target = 0
		}
		if w.touchDrag.durationSec > 0 && target > w.touchDrag.durationSec {
			target = w.touchDrag.durationSec
		}
		delta := target - w.touchDrag.startPosSec
		w.touchDrag.currentDelta = delta
		if w.touchHUDSig != nil {
			w.touchHUDSig.Set(TouchHUDState{
				Active:      true,
				Kind:        touchGestureSeek,
				TargetSec:   target,
				DeltaSec:    delta,
				DurationSec: w.touchDrag.durationSec,
			})
		}
	case touchGestureBrightness:
		span := max(float32(180), w.touchDrag.stageBounds.H*0.65)
		next := clamp01(w.touchDrag.startLevel + float64(-dy)/float64(span))
		w.touchDrag.currentLevel = next
		w.applyTouchBrightness(next)
		if w.touchHUDSig != nil {
			w.touchHUDSig.Set(TouchHUDState{
				Active: true,
				Kind:   touchGestureBrightness,
				Level:  next,
			})
		}
	case touchGestureVolume:
		span := max(float32(180), w.touchDrag.stageBounds.H*0.65)
		next := clamp01(w.touchDrag.startLevel + float64(-dy)/float64(span))
		w.touchDrag.currentLevel = next
		w.applyTouchVolume(next)
		if w.touchHUDSig != nil {
			w.touchHUDSig.Set(TouchHUDState{
				Active: true,
				Kind:   touchGestureVolume,
				Level:  next,
			})
		}
	case touchGestureMinimize:
		// Deprecated: mobile player collapse/minimize-to-MiniPlayer is disabled.
	}
	return true
}

// finishTouchGesture completes an active touch drag or long-press 2x on PointerRelease.
// Returns true if the gesture consumed the pointer sequence.
func (w *MainWindow) finishTouchGesture(ev ui.PointerEvent) bool {
	if w.endTouchLongPress2x() {
		w.resetTouchGesture()
		return true
	}
	if !w.touchDrag.tracking {
		return false
	}
	engaged := w.touchDrag.engaged
	kind := w.touchDrag.kind
	delta := w.touchDrag.currentDelta
	bounds := w.touchDrag.stageBounds
	w.resetTouchGesture()

	if !engaged {
		return false
	}
	// Cancel safely without committing seek if pointer released outside the video stage.
	inBounds := bounds.W <= 0 || bounds.H <= 0 || bounds.Contains(ev.Window)
	if kind == touchGestureSeek && inBounds && math.Abs(delta) >= 0.05 && w.core != nil {
		exact := w.exactSeekSig != nil && w.exactSeekSig.Peek() == config.SeekOptionExact
		_ = w.core.Seek(delta, exact)
	}
	return true
}

// cancelTouchGesture aborts any active touch drag or temporary 2x hold safely without committing a seek.
func (w *MainWindow) cancelTouchGesture() {
	w.endTouchLongPress2x()
	w.resetTouchGesture()
}

func (w *MainWindow) resetTouchGesture() {
	w.cancelTouchLongPressTimer()
	w.touchDrag.tracking = false
	w.touchDrag.engaged = false
	w.touchDrag.kind = touchGestureNone
	w.touchDrag.currentDelta = 0
	w.touchDrag.minimizeFired = false
	if w.touchHUDSig != nil && w.touchHUDSig.Peek().Active {
		w.touchHUDSig.Set(TouchHUDState{})
	}
}

// TouchHUD returns the current touch drag HUD preview state (for UI & tests).
func (w *MainWindow) TouchHUD() TouchHUDState {
	if w.touchHUDSig == nil {
		return TouchHUDState{}
	}
	return w.touchHUDSig.Peek()
}

func (w *MainWindow) renderTouchGestureHUD(foldMetrics ui.Reader[TabletopFoldMetrics]) {
	if w.touchHUDSig == nil {
		return
	}
	ui.Show(func() bool {
		return w.touchHUDSig.Get().Active && !w.cropActiveSig.Get()
	}, func() {
		ui.Box().
			PassThrough(true).
			Style(s.Dynamic(func() s.Attr {
				var bottom float32
				if foldMetrics != nil && foldMetrics.Get().Active {
					bottom = foldMetrics.Get().BottomReserve
				}
				return s.Of(
					s.Position(s.Absolute),
					s.Top(0), s.Right(0), s.Bottom(bottom), s.Left(0),
					s.Align(s.Center),
					s.Justify(s.Center),
				)
			})).
			Children(func() {
				ui.Dynamic(func() {
					st := w.touchHUDSig.Get()
					if !st.Active {
						return
					}
					dim := w.hdrSurfaceDimFactor()
					pillStyle := s.Of(
						s.Padding(8, 15),
						s.Radius(999),
						s.Align(s.Center),
						s.Justify(s.Center),
						s.Gap(10),
						s.Overflow(s.Clip),
					)
					hudSurfaceOpts := components.CinemaSurfaceOptions{
						Kind:           components.CinemaSurfaceHUD,
						Radius:         999,
						UseLiquidGlass: w.useVideoGlass,
						IOS:            w.isIOSPlatform,
						DimFactor:      w.hdrSurfaceDimFactor,
					}

					switch st.Kind {
					case touchGestureSeek:
						seekCard := ui.Row().
							Label("Touch Seek Preview HUD").
							PassThrough(true).
							Style(pillStyle, s.Gap(8))
						components.ApplyCinemaGlassSurface(seekCard, hudSurfaceOpts)
						seekCard.Children(func() {
							ui.Text(FormatTouchSeekOffset(st.DeltaSec)).
								PassThrough(true).
								Style(
									s.Font("monospace"),
									s.FontSize(15),
									s.FontWeight(s.Semibold),
									s.FontFeatures("tnum"),
									s.NoWrap(true),
									s.TextColor(s.RGBA(255, 255, 255, 0.96*dim)),
								)
							ui.Text(FormatTouchSeekTarget(st.TargetSec)).
								PassThrough(true).
								Style(
									s.Font("monospace"),
									s.FontSize(13),
									s.FontWeight(s.Medium),
									s.FontFeatures("tnum"),
									s.NoWrap(true),
									s.TextColor(s.RGBA(255, 255, 255, 0.66*dim)),
								)
						})

					case touchGestureBrightness, touchGestureVolume:
						label := "Touch Brightness HUD"
						var icon *ui.SVG
						if st.Kind == touchGestureVolume {
							label = "Touch Volume HUD"
							icon = theme.Icon(cinemaVolumeIconName(st.Level*100, st.Level <= 0.001))
						} else {
							icon = mobileSunIcon()
						}
						const barW float32 = 96
						levelCard := ui.Row().
							Label(label).
							PassThrough(true).
							Style(pillStyle)
						components.ApplyCinemaGlassSurface(levelCard, hudSurfaceOpts)
						levelCard.Children(func() {
							if icon != nil {
								ui.Icon(icon).PassThrough(true).Style(
									s.Width(16), s.Height(16), s.NoShrink(true),
									s.TextColor(s.RGBA(255, 255, 255, 0.94*dim)),
								)
							}
							ui.Box().PassThrough(true).Style(
								s.Width(barW),
								s.Height(4),
								s.Radius(2),
								s.Overflow(s.Clip),
								s.Background(s.RGBA(255, 255, 255, 0.22*dim)),
							).Children(func() {
								ui.Box().PassThrough(true).Style(
									s.Width(barW*float32(clamp01(st.Level))),
									s.Height(4),
									s.Radius(2),
									s.Background(s.RGBA(255, 255, 255, 0.94*dim)),
								)
							})
						})
					}
				})
			})
	})
}

// renderTempSpeedHUDInline renders the single unified top-center temporary speed capsule
// for both mobile touch long-press and Big Screen Confirm long-press, synced with
// desktop's KeyArrowHoldSpeedForward setting.
func (w *MainWindow) renderTempSpeedHUDInline() {
	if w.touchTempSpeed2xSig == nil && w.bigScreen.tempSpeed2xSig == nil {
		return
	}
	isActive := func() bool {
		if w.cropActiveSig.Get() {
			return false
		}
		if w.touchTempSpeed2xSig != nil && w.touchTempSpeed2xSig.Get() {
			return true
		}
		return w.bigScreen.tempSpeed2xSig != nil && w.bigScreen.tempSpeed2xSig.Get()
	}
	ui.Show(isActive, func() {
		pill := ui.Row().
			Label("Touch Temporary 2x Speed Capsule").
			PassThrough(true).
			Style(
				s.Radius(999),
				s.Align(s.Center),
				s.Justify(s.Center),
				s.Gap(6),
				s.Overflow(s.Clip),
				s.Enter(s.Opacity(0), s.Y(-6)),
				s.Exit(s.Opacity(0), s.Y(-6)),
				s.Dynamic(func() s.Attr {
					if w.isBigScreen() {
						return s.Padding(8, 18)
					}
					return s.Padding(7, 16)
				}),
			)
		components.ApplyCinemaGlassSurface(pill, components.CinemaSurfaceOptions{
			Kind:           components.CinemaSurfaceHUD,
			Radius:         999,
			UseLiquidGlass: w.useVideoGlass,
			IOS:            w.isIOSPlatform,
			DimFactor:      w.hdrSurfaceDimFactor,
		})
		if !w.disableAnimSig.Peek() {
			pill.Style(ui.Animate(hdrBadgeTransition))
		}
		pill.Children(func() {
			ui.Text(func() string {
				sp := config.ArrowHoldSpeedForward(w.cfg)
				if w.touchTempSpeedValSig != nil {
					if v := w.touchTempSpeedValSig.Get(); v > 0 {
						sp = v
					}
				}
				return FormatTempSpeedLabel(sp)
			}).PassThrough(true).Style(
				s.Font("monospace"),
				s.FontWeight(s.Bold),
				s.FontFeatures("tnum"),
				s.Dynamic(func() s.Attr {
					dim := w.hdrSurfaceDimFactor()
					fs := float32(14)
					if w.isBigScreen() {
						fs = 19
					}
					return s.Of(
						s.FontSize(fs),
						s.TextColor(s.RGBA(255, 255, 255, 0.96*dim)),
					)
				}),
			)
		})
	})
}

// renderMobileSideLockControl renders the mobile screen Lock / Unlock icon button
// vertically centered on the right edge of the Video Stage:
//   - Unlocked: shown alongside playback controls (Lock icon).
//   - Locked: hidden by default after locking; tapping the screen briefly reveals
//     an Unlock icon at the exact same right-center position for a few seconds.
func (w *MainWindow) renderMobileSideLockControl(stageSize ui.Reader[ui.Size], foldMetrics ui.Reader[TabletopFoldMetrics]) {
	if w.touchLockedSig == nil || w.unlockPromptVisibleSig == nil {
		return
	}
	c := ui.Current()
	winSize := c.Size()
	safeArea := c.SafeArea()

	visible := ui.NewMemo(func() bool {
		if !w.isMobileChrome() || w.isBigScreen() || w.cropActiveSig.Get() || w.isStudioMode() {
			return false
		}
		if foldMetrics != nil && foldMetrics.Get().Active {
			return false
		}
		if w.touchLockedSig.Get() {
			return w.unlockPromptVisibleSig.Get()
		}
		if !w.shouldShowFadeableControls() || w.anyOSCPopoverOpen() || w.isAnySidebarOpenTracked() {
			return false
		}
		if w.touchHUDSig != nil && w.touchHUDSig.Get().Active {
			return false
		}
		return true
	})

	ui.Show(visible.Get, func() {
		ui.Box().
			PassThrough(true).
			Style(s.Dynamic(func() s.Attr {
				var sz ui.Size
				if stageSize != nil {
					sz = stageSize.Get()
				}
				if sz.Width <= 0 || sz.Height <= 0 {
					sz = winSize.Get()
				}
				_, rightInset, _, _ := ComputeMobilePlayerOuterInsets(sz.Width, sz.Height, safeArea.Get())
				return s.Of(
					s.Position(s.Absolute),
					s.Top(0),
					s.Bottom(0),
					s.Right(rightInset),
					s.Align(s.End),
					s.Justify(s.Center),
				)
			})).
			Children(func() {
				ui.DynamicOn(w.touchLockedSig.Get, func(locked bool) {
					label := i18n.T("player.lockScreen")
					iconFn := mobileLockIcon
					if locked {
						label = i18n.T("player.unlockScreen")
						iconFn = mobileUnlockIcon
					}
					btn := components.CinemaGlassButton(components.CinemaGlassButtonOptions{
						Label:          label,
						Tooltip:        label,
						IconFunc:       iconFn,
						IconSize:       18,
						Width:          titlebarMobileButtonSize,
						Height:         titlebarMobileButtonSize,
						Radius:         titlebarMobileButtonSize / 2,
						UseLiquidGlass: w.useVideoGlass,
						IOS:            w.isIOSPlatform,
						Active:         func() bool { return locked },
						OnClick: func() {
							w.SetTouchLocked(!locked)
						},
					})
					if !w.disableAnimSig.Peek() {
						btn.Style(
							ui.Animate(hdrBadgeTransition),
							s.Enter(s.Opacity(0), s.Scale(0.92)),
							s.Exit(s.Opacity(0), s.Scale(0.92)),
						)
					}
				})
			})
	})
}
