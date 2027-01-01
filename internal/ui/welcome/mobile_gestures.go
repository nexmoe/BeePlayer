package welcome

import (
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/platform"
	"github.com/nexmoe/BeePlayer/internal/ui/studio"
)

const (
	// Left-edge interactive swipe-back gesture constants (in DIPs / DIPs per second).
	EdgeSwipeZoneWidth       float32 = 28
	EdgeSwipeCommitDistance  float32 = 88
	EdgeSwipeDismissFraction float32 = 0.30
	EdgeSwipeCommitVelocity  float32 = 520
	EdgeSwipeMinVelocityDrag float32 = 28

	// Bottom sheet vertical swipe-down dismiss constants.
	SheetDismissDistance        float32 = 80
	SheetDismissVelocity        float32 = 520
	SheetDismissMinVelocityDrag float32 = 28

	// MiniPlayer vertical swipe constants (up -> restore full-screen, down -> close).
	MiniPlayerSwipeDistance        float32 = 44
	MiniPlayerSwipeVelocity        float32 = 420
	MiniPlayerSwipeMinVelocityDrag float32 = 20
	MiniPlayerSwipeMaxVisualOffset float32 = 64
)

var mobileGestureSpring = &ui.Transition{
	Animation: ui.Animation{
		Spring: ui.SpringOptions{
			Duration: 260 * time.Millisecond,
			Bounce:   0,
		},
		Oklab: true,
	},
	Pose: true,
}

// ResolveSystemBarStyle selects the iOS/Android status bar icon style:
// light icons on dark themes, immersive dark hero artwork, or fullscreen video;
// dark icons on Light theme non-immersive pages.
func ResolveSystemBarStyle(darkTheme, immersiveHero, fullscreenPlayer bool) mygo.BarStyle {
	if fullscreenPlayer || darkTheme || immersiveHero {
		return mygo.BarStyleLight
	}
	return mygo.BarStyleDark
}

func mobileHapticSelection() {
	if platform.IsMobile() {
		mygo.Haptics.Selection()
	}
}

func mobileHapticLight() {
	if platform.IsMobile() {
		mygo.Haptics.Light()
	}
}

type gestureSample struct {
	t time.Time
	v float32
}

type gestureVelocityTracker struct {
	samples [4]gestureSample
	n       int
}

func (vt *gestureVelocityTracker) reset() {
	vt.n = 0
}

func (vt *gestureVelocityTracker) record(t time.Time, v float32) {
	copy(vt.samples[1:], vt.samples[:len(vt.samples)-1])
	vt.samples[0] = gestureSample{t: t, v: v}
	if vt.n < len(vt.samples) {
		vt.n++
	}
}

func (vt *gestureVelocityTracker) velocity(now time.Time) float32 {
	if vt.n < 2 {
		return 0
	}
	last := vt.samples[0]
	first := last
	for i := 1; i < vt.n; i++ {
		if now.Sub(vt.samples[i].t) > 100*time.Millisecond {
			break
		}
		first = vt.samples[i]
	}
	dt := float32(last.t.Sub(first.t).Seconds())
	if dt <= 0 {
		return 0
	}
	return (last.v - first.v) / dt
}

// EdgeSwipeDismissThreshold returns the horizontal drag distance (in DIPs) at
// which an interactive left-edge swipe-back crosses the dismiss threshold
// (30% of the viewport width, floored at EdgeSwipeCommitDistance).
func EdgeSwipeDismissThreshold(viewportW float32) float32 {
	if viewportW <= 0 {
		return EdgeSwipeCommitDistance
	}
	return max(EdgeSwipeCommitDistance, viewportW*EdgeSwipeDismissFraction)
}

// EdgeSwipeBackState tracks an interactive left-edge horizontal swipe-back gesture.
// Starting within the left EdgeSwipeZoneWidth (28 DIP) tracks finger translation live
// and commits back navigation when dragged past the 30% dismiss threshold (or 88 DIP
// default) or flung rightward at velocity.
type EdgeSwipeBackState struct {
	active           bool
	startX           float32
	dragX            float32
	thresholdCrossed bool
	vel              gestureVelocityTracker
}

// Begin starts tracking if localX falls within the left EdgeSwipeZoneWidth (28 DIP).
func (st *EdgeSwipeBackState) Begin(windowX, localX float32, now time.Time) bool {
	if localX < 0 || localX > EdgeSwipeZoneWidth {
		st.Reset()
		return false
	}
	st.active = true
	st.startX = windowX
	st.dragX = 0
	st.thresholdCrossed = false
	st.vel.reset()
	st.vel.record(now, windowX)
	return true
}

// Update advances the active drag and returns the clamped non-negative horizontal offset.
func (st *EdgeSwipeBackState) Update(windowX float32, now time.Time) float32 {
	dx, _ := st.UpdateWithThreshold(windowX, EdgeSwipeCommitDistance, now)
	return dx
}

// UpdateWithThreshold advances the active drag and reports whether this update
// just crossed the given dismiss threshold (for triggering a one-shot haptic).
func (st *EdgeSwipeBackState) UpdateWithThreshold(windowX, threshold float32, now time.Time) (dragX float32, justCrossed bool) {
	if !st.active {
		return 0, false
	}
	st.vel.record(now, windowX)
	dx := windowX - st.startX
	if dx < 0 {
		dx = 0
	}
	st.dragX = dx
	if threshold <= 0 {
		threshold = EdgeSwipeCommitDistance
	}
	if !st.thresholdCrossed && dx >= threshold {
		st.thresholdCrossed = true
		justCrossed = true
	} else if st.thresholdCrossed && dx < threshold*0.85 {
		st.thresholdCrossed = false
	}
	return dx, justCrossed
}

// End finalizes the gesture and reports whether back navigation should commit.
func (st *EdgeSwipeBackState) End(windowX float32, now time.Time, canceled bool) bool {
	committed, _ := st.EndWithThreshold(windowX, EdgeSwipeCommitDistance, now, canceled)
	return committed
}

// EndWithThreshold finalizes the gesture against threshold and also reports
// whether the threshold haptic already fired during the drag.
func (st *EdgeSwipeBackState) EndWithThreshold(windowX, threshold float32, now time.Time, canceled bool) (committed, alreadyHapticked bool) {
	if !st.active {
		return false, false
	}
	st.vel.record(now, windowX)
	dx := windowX - st.startX
	if dx < 0 {
		dx = 0
	}
	vx := st.vel.velocity(now)
	alreadyHapticked = st.thresholdCrossed
	st.Reset()
	if canceled {
		return false, alreadyHapticked
	}
	if threshold <= 0 {
		threshold = EdgeSwipeCommitDistance
	}
	if dx > threshold {
		return true, alreadyHapticked
	}
	return dx >= EdgeSwipeMinVelocityDrag && vx >= EdgeSwipeCommitVelocity, alreadyHapticked
}

// Reset cancels any in-progress gesture.
func (st *EdgeSwipeBackState) Reset() {
	st.active = false
	st.startX = 0
	st.dragX = 0
	st.thresholdCrossed = false
	st.vel.reset()
}

// Active reports whether an edge swipe gesture is currently in progress.
func (st *EdgeSwipeBackState) Active() bool { return st.active }

// DragX returns the current horizontal translation in DIPs.
func (st *EdgeSwipeBackState) DragX() float32 { return st.dragX }

// SheetSwipeDismissState tracks vertical swipe-down dismissal on mobile bottom sheets.
type SheetSwipeDismissState struct {
	active bool
	startY float32
	dragY  float32
	vel    gestureVelocityTracker
}

func (st *SheetSwipeDismissState) Begin(windowY float32, now time.Time) {
	st.active = true
	st.startY = windowY
	st.dragY = 0
	st.vel.reset()
	st.vel.record(now, windowY)
}

func (st *SheetSwipeDismissState) Update(windowY float32, now time.Time) float32 {
	if !st.active {
		return 0
	}
	st.vel.record(now, windowY)
	dy := windowY - st.startY
	if dy < 0 {
		// Subtle upward rubber-band resistance.
		dy = dy / 4
		if dy < -18 {
			dy = -18
		}
	}
	st.dragY = dy
	return dy
}

func (st *SheetSwipeDismissState) End(windowY float32, now time.Time, canceled bool) bool {
	if !st.active {
		return false
	}
	st.vel.record(now, windowY)
	dy := windowY - st.startY
	vy := st.vel.velocity(now)
	st.Reset()
	if canceled || dy < 0 {
		return false
	}
	if dy > SheetDismissDistance {
		return true
	}
	return dy >= SheetDismissMinVelocityDrag && vy >= SheetDismissVelocity
}

func (st *SheetSwipeDismissState) Reset() {
	st.active = false
	st.startY = 0
	st.dragY = 0
	st.vel.reset()
}

func (st *SheetSwipeDismissState) Active() bool   { return st.active }
func (st *SheetSwipeDismissState) DragY() float32 { return st.dragY }

// MiniPlayerSwipeOutcome identifies the action committed by a MiniPlayer vertical swipe.
type MiniPlayerSwipeOutcome int

const (
	MiniPlayerSwipeNone MiniPlayerSwipeOutcome = iota
	MiniPlayerSwipeRestore
	MiniPlayerSwipeClose
)

// MiniPlayerSwipeState tracks vertical swipe-up (restore full-screen) and swipe-down (close)
// gestures on the floating Cupertino MiniPlayer pill.
type MiniPlayerSwipeState struct {
	active bool
	startY float32
	dragY  float32
	vel    gestureVelocityTracker
}

func (st *MiniPlayerSwipeState) Begin(windowY float32, now time.Time) {
	st.active = true
	st.startY = windowY
	st.dragY = 0
	st.vel.reset()
	st.vel.record(now, windowY)
}

func (st *MiniPlayerSwipeState) Update(windowY float32, now time.Time) float32 {
	if !st.active {
		return 0
	}
	st.vel.record(now, windowY)
	dy := windowY - st.startY
	if dy > MiniPlayerSwipeMaxVisualOffset {
		dy = MiniPlayerSwipeMaxVisualOffset + (dy-MiniPlayerSwipeMaxVisualOffset)/3
	} else if dy < -MiniPlayerSwipeMaxVisualOffset {
		dy = -MiniPlayerSwipeMaxVisualOffset + (dy+MiniPlayerSwipeMaxVisualOffset)/3
	}
	st.dragY = dy
	return dy
}

func (st *MiniPlayerSwipeState) End(windowY float32, now time.Time, canceled bool) MiniPlayerSwipeOutcome {
	if !st.active {
		return MiniPlayerSwipeNone
	}
	st.vel.record(now, windowY)
	dy := windowY - st.startY
	vy := st.vel.velocity(now)
	st.Reset()
	if canceled {
		return MiniPlayerSwipeNone
	}
	if dy <= -MiniPlayerSwipeDistance || (dy <= -MiniPlayerSwipeMinVelocityDrag && vy <= -MiniPlayerSwipeVelocity) {
		return MiniPlayerSwipeRestore
	}
	if dy >= MiniPlayerSwipeDistance || (dy >= MiniPlayerSwipeMinVelocityDrag && vy >= MiniPlayerSwipeVelocity) {
		return MiniPlayerSwipeClose
	}
	return MiniPlayerSwipeNone
}

func (st *MiniPlayerSwipeState) Reset() {
	st.active = false
	st.startY = 0
	st.dragY = 0
	st.vel.reset()
}

func (st *MiniPlayerSwipeState) Active() bool   { return st.active }
func (st *MiniPlayerSwipeState) DragY() float32 { return st.dragY }

func gestureNow() time.Time {
	if c := currentUIContextSafe(); c != nil {
		return c.Now()
	}
	return time.Now()
}

// renderEdgeSwipeBackZone mounts a transparent 28 DIP left-edge interactive gesture strip
// that translates a layer live via dragX, fires light haptic feedback when crossing the
// 30% dismiss threshold, and invokes onCommit on release past threshold (or springs back to 0).
func renderEdgeSwipeBackZone(
	label string,
	topOffset func() float32,
	dragX *ui.Signal[float32],
	dragging *ui.Signal[bool],
	onCommit func(),
) {
	var state EdgeSwipeBackState
	ctx := currentUIContextSafe()
	ui.Box().
		Role(ui.RoleNone).
		Label(label).
		DragAxis(s.Horizontal).
		OnPointer(func(ev ui.PointerEvent) {
			now := gestureNow()
			vw := viewportWidthPeek()
			if ctx != nil {
				now = ctx.Now()
				vw = ctx.Size().Peek().Width
			}
			threshold := EdgeSwipeDismissThreshold(vw)
			switch ev.Kind {
			case ui.PointerPress:
				if ev.Button != 0 {
					return
				}
				if state.Begin(ev.Window.X, ev.X, now) {
					dragging.Set(true)
					dragX.Set(0)
				}
			case ui.PointerMove:
				if !state.Active() {
					return
				}
				dx, justCrossed := state.UpdateWithThreshold(ev.Window.X, threshold, now)
				dragX.Set(dx)
				if justCrossed {
					mobileHapticLight()
				}
			case ui.PointerRelease, ui.PointerCancel:
				if !state.Active() {
					return
				}
				committed, alreadyHapticked := state.EndWithThreshold(ev.Window.X, threshold, now, ev.Kind == ui.PointerCancel)
				dragging.Set(false)
				if committed {
					if !alreadyHapticked {
						mobileHapticLight()
					}
					if onCommit != nil {
						onCommit()
					}
				} else {
					// Spring back smoothly to X=0 via the detail/sheet transition.
					dragX.Set(0)
				}
			}
		}).
		Style(
			s.Position(s.Absolute),
			s.Bottom(0),
			s.Left(0),
			s.Width(EdgeSwipeZoneWidth),
			s.ZIndex(18),
			s.Background(s.Transparent),
			s.Dynamic(func() s.Attr {
				top := float32(0)
				if topOffset != nil {
					top = topOffset()
				}
				return s.Top(top)
			}),
		)
}

// attachSheetSwipeDown wires vertical drag-to-dismiss onto a bottom sheet's grabber/header element.
func attachSheetSwipeDown(
	el ui.Element,
	dragY *ui.Signal[float32],
	dragging *ui.Signal[bool],
	onDismiss func(),
) ui.Element {
	var state SheetSwipeDismissState
	return el.DragAxis(s.Vertical).OnPointer(func(ev ui.PointerEvent) {
		now := gestureNow()
		switch ev.Kind {
		case ui.PointerPress:
			if ev.Button != 0 {
				return
			}
			state.Begin(ev.Window.Y, now)
			dragging.Set(true)
			dragY.Set(0)
		case ui.PointerMove:
			if !state.Active() {
				return
			}
			dragY.Set(state.Update(ev.Window.Y, now))
		case ui.PointerRelease, ui.PointerCancel:
			if !state.Active() {
				return
			}
			dismissed := state.End(ev.Window.Y, now, ev.Kind == ui.PointerCancel)
			dragging.Set(false)
			dragY.Set(0)
			if dismissed {
				mobileHapticLight()
				if onDismiss != nil {
					onDismiss()
				}
			}
		}
	})
}

// renderSheetGrabber renders an authentic Cupertino 36×5 DIP rounded capsule grabber
// at the top of mobile bottom sheets (AuxSheet, OpenURL) and binds swipe-down to dismiss.
func renderSheetGrabber(
	label string,
	colors func() studio.Colors,
	dragY *ui.Signal[float32],
	dragging *ui.Signal[bool],
	onDismiss func(),
) {
	zone := ui.Box().
		Role(ui.RoleNone).
		Label(label).
		Style(
			s.Width(s.Fill),
			s.Height(22),
			s.NoShrink(true),
			s.Align(s.Center),
			s.Justify(s.Center),
			s.Padding(6, 0, 2, 0),
		)
	attachSheetSwipeDown(zone, dragY, dragging, onDismiss)
	zone.Children(func() {
		ui.Box().
			Role(ui.RoleNone).
			Style(
				s.Width(36),
				s.Height(5),
				s.Radius(2.5),
				s.NoShrink(true),
				s.Dynamic(func() s.Attr {
					return s.Background(colors().TextMuted.Alpha(0.38))
				}),
			)
	})
}

// attachMiniPlayerSwipe attaches vertical swipe-up (restore) and swipe-down (close)
// tracking to the floating Cupertino MiniPlayer pill.
func attachMiniPlayerSwipe(
	el ui.Element,
	dragY *ui.Signal[float32],
	dragging *ui.Signal[bool],
	onRestore func(),
	onClose func(),
) ui.Element {
	var state MiniPlayerSwipeState
	return el.DragAxis(s.Vertical).OnPointer(func(ev ui.PointerEvent) {
		now := gestureNow()
		switch ev.Kind {
		case ui.PointerPress:
			if ev.Button != 0 {
				return
			}
			state.Begin(ev.Window.Y, now)
			dragging.Set(true)
			dragY.Set(0)
		case ui.PointerMove:
			if !state.Active() {
				return
			}
			dragY.Set(state.Update(ev.Window.Y, now))
		case ui.PointerRelease, ui.PointerCancel:
			if !state.Active() {
				return
			}
			outcome := state.End(ev.Window.Y, now, ev.Kind == ui.PointerCancel)
			dragging.Set(false)
			dragY.Set(0)
			switch outcome {
			case MiniPlayerSwipeRestore:
				mobileHapticLight()
				if onRestore != nil {
					onRestore()
				}
			case MiniPlayerSwipeClose:
				mobileHapticLight()
				if onClose != nil {
					onClose()
				}
			}
		}
	})
}
