package platform

import (
	"math"

	"github.com/egoist/mygo"
)

// WithinAspectResizeDeadband accepts up to two DIPs of rounding on either
// axis, so native size notifications do not trigger pixel-sized corrections.
func WithinAspectResizeDeadband(w, h int, ratio float64) bool {
	const tolerance = 2
	return math.Abs(float64(w)-math.Round(float64(h)*ratio)) <= tolerance ||
		math.Abs(float64(h)-math.Round(float64(w)/ratio)) <= tolerance
}

// ComputeAspectLockedSize adjusts the axis that moved least, then grows the
// result if either minimum would be violated. A tied drag keeps the width.
func ComputeAspectLockedSize(prevW, prevH, nextW, nextH, minW, minH int, ratio float64) (int, int) {
	if !positive(ratio) {
		return max(nextW, minW), max(nextH, minH)
	}
	minW, minH = max(1, minW), max(1, minH)
	dw := math.Abs(float64(nextW) - float64(prevW))
	dh := math.Abs(float64(nextH) - float64(prevH))
	if dw >= dh {
		w := max(nextW, minW, roundedDimension(float64(minH)*ratio))
		return w, max(minH, roundedDimension(float64(w)/ratio))
	}
	h := max(nextH, minH, roundedDimension(float64(minW)/ratio))
	return max(minW, roundedDimension(float64(h)*ratio)), h
}

func roundedDimension(n float64) int {
	if n >= float64(math.MaxInt) {
		return math.MaxInt
	}
	return max(1, int(math.Round(n)))
}

type aspectResize struct {
	prevW, prevH int
	lastW, lastH int
	applying     bool
}

func (r *aspectResize) reset(w, h int) {
	r.prevW, r.prevH = w, h
	r.lastW, r.lastH = 0, 0
}

func (r *aspectResize) adjust(w, h, minW, minH int, ratio float64) (int, int, bool) {
	if r.applying || (w == r.lastW && h == r.lastH) {
		return w, h, false
	}
	// Accept compositor rounding on either axis without writing another frame.
	if w >= minW && h >= minH && WithinAspectResizeDeadband(w, h, ratio) {
		r.reset(w, h)
		return w, h, false
	}
	r.lastW, r.lastH = w, h
	w, h = ComputeAspectLockedSize(r.prevW, r.prevH, w, h, minW, minH, ratio)
	r.prevW, r.prevH = w, h
	r.applying = true
	return w, h, true
}

// AspectLock constrains a MyGo window on the UI thread. MyGo uses AppKit
// contentAspectRatio, WM_SIZING, and X11 size hints respectively. A fixed
// strip outside the video needs a width-to-(height minus strip) constraint,
// and Wayland has no aspect ratio hint, so both use a resize callback.
type AspectLock struct {
	window        *mygo.Window
	drag          aspectResize
	ratio         float64
	outsideHeight int
	fallback      bool
}

func NewAspectLock(window *mygo.Window) *AspectLock {
	return &AspectLock{window: window}
}

// Set updates the constraint, where zero allows free resizing.
func (l *AspectLock) Set(ratio float64, outsideHeight int) {
	l.ratio, l.outsideHeight = ratio, outsideHeight
	l.fallback = ratio > 0 && (outsideHeight > 0 || IsWayland())
	if l.fallback {
		l.window.SetAspectRatio(0)
	} else {
		l.window.SetAspectRatio(ratio)
	}
	w, h := l.window.ContentSize()
	l.ResetSize(w, h)
}

// ResetSize records a programmatic target in content DIPs before it is applied.
func (l *AspectLock) ResetSize(w, h int) { l.drag.reset(w, h-l.outsideHeight) }

// Resize corrects an interactive resize when the native ratio hint cannot apply.
// Minimums are supplied in window DIPs, including the frame and outside bar.
func (l *AspectLock) Resize(minW, minH int) {
	if !l.fallback || l.drag.applying || l.window.IsFullScreen() || l.window.IsMaximized() || l.window.IsMinimized() {
		return
	}
	windowW, windowH := l.window.Size()
	w, h := l.window.ContentSize()
	if w <= 0 || h <= l.outsideHeight {
		return
	}
	minW -= max(0, windowW-w)
	minH -= max(0, windowH-h) + l.outsideHeight
	w, h, apply := l.drag.adjust(w, h-l.outsideHeight, max(1, minW), max(1, minH), l.ratio)
	if apply {
		defer func() { l.drag.applying = false }()
		l.window.SetContentSize(w, h+l.outsideHeight)
	}
}
