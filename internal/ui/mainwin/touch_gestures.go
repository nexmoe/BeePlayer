package mainwin

import (
	"context"
	"fmt"
	"math"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/mobilebridge"
	"github.com/nexmoe/BeePlayer/internal/platform"
	"github.com/nexmoe/BeePlayer/internal/ui/theme"
)

const (
	touchDragThresholdDIP float32 = 12
	touchSideZoneFraction float32 = 0.35
	touchSeekSecPerDIP    float64 = 0.25
)

type touchGestureKind uint8

const (
	touchGestureNone touchGestureKind = iota
	touchGestureSeek
	touchGestureBrightness
	touchGestureVolume
	touchGestureIgnored
)

// TouchHUDState holds the reactive state for mobile touch drag preview pills.
type TouchHUDState struct {
	Active    bool
	Kind      touchGestureKind
	TargetSec float64
	DeltaSec  float64
	Level     float64 // Normalized 0..1 for brightness or volume.
}

type touchDragState struct {
	tracking     bool
	engaged      bool
	kind         touchGestureKind
	start        ui.Point
	stageBounds  ui.Rect
	startPosSec  float64
	durationSec  float64
	canSeek      bool
	startLevel   float64
	currentDelta float64
	currentLevel float64

	brightnessLevel float64
	brightnessInit  bool

	// Optional hooks for tests; nil defaults to mobilebridge.
	getBrightness func(context.Context) (float64, error)
	setBrightness func(context.Context, float64) error
	getVolume     func(context.Context) (float64, error)
	setVolume     func(context.Context, float64) error
}

func (w *MainWindow) isTouchGestureEnabled() bool {
	return w.IsEmbedded() || platform.IsMobile()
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

func (w *MainWindow) stageBoundsForTouch() ui.Rect {
	if w.videoStage.Valid() {
		b := w.videoStage.Bounds()
		if b.W > 0 && b.H > 0 {
			return b
		}
	}
	w.mu.Lock()
	ctx := w.viewCtx
	w.mu.Unlock()
	if ctx != nil {
		sz := ctx.Size().Peek()
		if sz.Width > 0 && sz.Height > 0 {
			return ui.Rect{W: sz.Width, H: sz.Height}
		}
	}
	return ui.Rect{}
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
			return clamp01(v)
		}
	}
	snap := w.CurrentSnapshot()
	if snap.Muted {
		return 0
	}
	return clamp01(snap.Volume / 100.0)
}

func (w *MainWindow) applyTouchVolume(level float64) {
	level = clamp01(level)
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

func (w *MainWindow) beginTouchGestureTrack(ev ui.PointerEvent) {
	if !w.isTouchGestureEnabled() || ev.Button != 0 {
		w.touchDrag.tracking = false
		w.touchDrag.engaged = false
		w.touchDrag.kind = touchGestureNone
		return
	}
	snap := w.CurrentSnapshot()
	w.touchDrag.tracking = true
	w.touchDrag.engaged = false
	w.touchDrag.kind = touchGestureNone
	w.touchDrag.start = ev.Window
	w.touchDrag.stageBounds = w.stageBoundsForTouch()
	w.touchDrag.startPosSec = max(0, snap.Position)
	w.touchDrag.durationSec = max(0, snap.Duration)
	w.touchDrag.canSeek = snap.CanSeek()
	w.touchDrag.currentDelta = 0
}

// handleTouchGestureMove tracks pointer movement during a primary press in mobile/embedded mode.
// It returns true once a drag gesture passes the 12 DIP threshold and locks an axis.
func (w *MainWindow) handleTouchGestureMove(ev ui.PointerEvent) bool {
	if !w.touchDrag.tracking {
		return false
	}
	dx := ev.Window.X - w.touchDrag.start.X
	dy := ev.Window.Y - w.touchDrag.start.Y

	if !w.touchDrag.engaged {
		dist := float32(math.Hypot(float64(dx), float64(dy)))
		if dist < touchDragThresholdDIP {
			return false
		}
		w.touchDrag.engaged = true
		w.cancelPendingSingleClick()
		w.clearRecentSingleClick()
		w.stagePressConsumed = true
		w.forcePress = nil

		if math.Abs(float64(dx)) >= math.Abs(float64(dy)) {
			if w.touchDrag.canSeek {
				w.touchDrag.kind = touchGestureSeek
			} else {
				w.touchDrag.kind = touchGestureIgnored
			}
		} else {
			bounds := w.touchDrag.stageBounds
			relX := float32(0.5)
			if bounds.W > 0 {
				relX = (w.touchDrag.start.X - bounds.X) / bounds.W
			}
			switch {
			case relX < touchSideZoneFraction:
				w.touchDrag.kind = touchGestureBrightness
				w.touchDrag.startLevel = w.readTouchBrightness()
				w.touchDrag.currentLevel = w.touchDrag.startLevel
			case relX > 1-touchSideZoneFraction:
				w.touchDrag.kind = touchGestureVolume
				w.touchDrag.startLevel = w.readTouchVolume()
				w.touchDrag.currentLevel = w.touchDrag.startLevel
			default:
				w.touchDrag.kind = touchGestureIgnored
			}
		}
	}

	switch w.touchDrag.kind {
	case touchGestureSeek:
		rawDelta := float64(dx) * touchSeekSecPerDIP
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
				Active:    true,
				Kind:      touchGestureSeek,
				TargetSec: target,
				DeltaSec:  delta,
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
	}
	return true
}

// finishTouchGesture completes an active touch drag on PointerRelease.
// Returns true if a drag gesture consumed the pointer sequence.
func (w *MainWindow) finishTouchGesture(ev ui.PointerEvent) bool {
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

// cancelTouchGesture aborts any active touch drag safely without committing a seek.
func (w *MainWindow) cancelTouchGesture() {
	w.resetTouchGesture()
}

func (w *MainWindow) resetTouchGesture() {
	w.touchDrag.tracking = false
	w.touchDrag.engaged = false
	w.touchDrag.kind = touchGestureNone
	w.touchDrag.currentDelta = 0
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

func (w *MainWindow) renderTouchGestureHUD() {
	if w.touchHUDSig == nil {
		return
	}
	ui.Show(func() bool {
		return w.touchHUDSig.Get().Active && !w.cropActiveSig.Get()
	}, func() {
		ui.Box().
			PassThrough(true).
			Style(s.Of(
				s.Position(s.Absolute),
				s.Top(0), s.Right(0), s.Bottom(0), s.Left(0),
				s.Align(s.Center),
				s.Justify(s.Center),
			)).
			Children(func() {
				ui.Dynamic(func() {
					st := w.touchHUDSig.Get()
					if !st.Active {
						return
					}
					dim := w.hdrSurfaceDimFactor()
					pillStyle := s.Of(
						s.Padding(14, 22),
						s.Radius(16),
						s.BorderWidth(1),
						s.Align(s.Center),
						s.Justify(s.Center),
						s.Gap(6),
						s.Background(s.RGBA(14, 14, 18, 0.84*dim)),
						s.BorderColor(s.RGBA(255, 255, 255, 0.18*dim)),
						s.Shadow(s.BoxShadow{Y: 8, Blur: 22, Color: s.RGBA(0, 0, 0, 0.45)}),
					)

					switch st.Kind {
					case touchGestureSeek:
						ui.Column().
							Label("Touch Seek Preview HUD").
							PassThrough(true).
							Style(pillStyle, s.MinWidth(156)).
							Children(func() {
								ui.Text(FormatTouchSeekOffset(st.DeltaSec)).
									PassThrough(true).
									Style(
										s.Font("monospace"),
										s.FontSize(22),
										s.FontWeight(s.Bold),
										s.FontFeatures("tnum"),
										s.TextColor(s.RGBA(255, 255, 255, 0.96*dim)),
									)
								ui.Text(FormatTouchSeekTarget(st.TargetSec)).
									PassThrough(true).
									Style(
										s.Font("monospace"),
										s.FontSize(13),
										s.FontWeight(s.Medium),
										s.FontFeatures("tnum"),
										s.TextColor(s.RGBA(255, 255, 255, 0.72*dim)),
									)
							})

					case touchGestureBrightness, touchGestureVolume:
						label := "Touch Brightness HUD"
						title := "Brightness"
						iconName := "sun"
						if st.Kind == touchGestureVolume {
							label = "Touch Volume HUD"
							title = "Volume"
							iconName = cinemaVolumeIconName(st.Level*100, st.Level <= 0.001)
						}
						pct := int(math.Round(clamp01(st.Level) * 100))
						ui.Column().
							Label(label).
							PassThrough(true).
							Style(pillStyle, s.MinWidth(180), s.Gap(10)).
							Children(func() {
								ui.Row().PassThrough(true).Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(8)).Children(func() {
									ui.Row().PassThrough(true).Style(s.Align(s.Center), s.Gap(6)).Children(func() {
										if ic := theme.Icon(iconName); ic != nil {
											ui.Icon(ic).PassThrough(true).Style(
												s.Width(16), s.Height(16), s.NoShrink(true),
												s.TextColor(s.RGBA(255, 255, 255, 0.92*dim)),
											)
										}
										ui.Text(title).PassThrough(true).Style(
											s.FontSize(13),
											s.FontWeight(s.Semibold),
											s.TextColor(s.RGBA(255, 255, 255, 0.92*dim)),
										)
									})
									ui.Text(fmt.Sprintf("%d%%", pct)).PassThrough(true).Style(
										s.Font("monospace"),
										s.FontSize(13),
										s.FontWeight(s.Semibold),
										s.FontFeatures("tnum"),
										s.TextColor(s.RGBA(255, 255, 255, 0.96*dim)),
									)
								})
								// Percentage progress bar
								ui.Box().PassThrough(true).Style(
									s.Width(140),
									s.Height(5),
									s.Radius(2.5),
									s.Overflow(s.Clip),
									s.Background(s.RGBA(255, 255, 255, 0.22*dim)),
								).Children(func() {
									ui.Box().PassThrough(true).Style(
										s.Width(float32(140)*float32(clamp01(st.Level))),
										s.Height(5),
										s.Radius(2.5),
										s.Background(s.RGBA(255, 255, 255, 0.94*dim)),
									)
								})
							})
					}
				})
			})
	})
}
