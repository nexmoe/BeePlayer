package studio

import (
	"math"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/platform"
)

const (
	// TabSwipeEdgeMargin excludes physical left/right screen edge zones reserved
	// for OS back-swipe and detail edge-swipe gestures.
	TabSwipeEdgeMargin float32 = 24
	// TabSwipeActivationSlop avoids jitter during ordinary taps.
	TabSwipeActivationSlop float32 = 10
	// TabSwipeMinCommitDistance is the minimum drag distance (DIP) to commit a slow swipe.
	TabSwipeMinCommitDistance float32 = 56
	// TabSwipeMaxCommitDistance caps the distance threshold on wide landscape / foldable screens.
	TabSwipeMaxCommitDistance float32 = 110
	// TabSwipeCommitFraction is the fraction of container width required to commit a slow swipe.
	TabSwipeCommitFraction float32 = 0.22
	// TabSwipeCommitVelocity is the flick speed (DIP/s) that commits a swipe early.
	TabSwipeCommitVelocity float32 = 420
	// TabSwipeMinVelocityDrag is the minimum distance (DIP) required for a velocity flick.
	TabSwipeMinVelocityDrag float32 = 24
	// TabSwipeMaxVisualOffset bounds the live elastic translation while swiping toward an existing tab.
	TabSwipeMaxVisualOffset float32 = 44
	// TabSwipeBoundaryMaxOffset bounds the rubber-band translation at the first or last tab.
	TabSwipeBoundaryMaxOffset float32 = 16
)

var tabSwipeSettleSpring = &ui.Transition{
	Animation: ui.Animation{
		Spring: ui.SpringOptions{
			Duration: 240 * time.Millisecond,
			Bounce:   0,
		},
	},
	Pose: true,
}

type tabSwipeSample struct {
	t time.Time
	x float32
}

// TabSwipeState tracks a horizontal left/right swipe gesture to switch between
// adjacent tabs (swipe left -> +1 next tab, swipe right -> -1 previous tab).
type TabSwipeState struct {
	active     bool
	engaged    bool
	startX     float32
	dragX      float32
	containerW float32
	canPrev    bool
	canNext    bool
	samples    [4]tabSwipeSample
	nSamples   int
}

// TabSwipeCommitThreshold returns the horizontal drag distance (in DIPs) needed
// to commit a tab switch without a high-velocity flick.
func TabSwipeCommitThreshold(containerW float32) float32 {
	if containerW <= 0 {
		return TabSwipeMinCommitDistance
	}
	return max(TabSwipeMinCommitDistance, min(TabSwipeMaxCommitDistance, containerW*TabSwipeCommitFraction))
}

func (st *TabSwipeState) record(t time.Time, x float32) {
	copy(st.samples[1:], st.samples[:len(st.samples)-1])
	st.samples[0] = tabSwipeSample{t: t, x: x}
	if st.nSamples < len(st.samples) {
		st.nSamples++
	}
}

func (st *TabSwipeState) velocity(now time.Time) float32 {
	if st.nSamples < 2 {
		return 0
	}
	last := st.samples[0]
	first := last
	for i := 1; i < st.nSamples; i++ {
		if now.Sub(st.samples[i].t) > 100*time.Millisecond {
			break
		}
		first = st.samples[i]
	}
	dt := float32(last.t.Sub(first.t).Seconds())
	if dt <= 0 {
		return 0
	}
	return (last.x - first.x) / dt
}

// Begin arms horizontal tab-swipe tracking unless the press lies inside the
// left/right system edge exclusion margin or no adjacent tab exists.
func (st *TabSwipeState) Begin(windowX, localX, containerW float32, canPrev, canNext bool, now time.Time) bool {
	if !canPrev && !canNext {
		st.Reset()
		return false
	}
	if containerW > TabSwipeEdgeMargin*2 && (localX < TabSwipeEdgeMargin || localX > containerW-TabSwipeEdgeMargin) {
		st.Reset()
		return false
	}
	st.active = true
	st.engaged = false
	st.startX = windowX
	st.dragX = 0
	st.containerW = containerW
	st.canPrev = canPrev
	st.canNext = canNext
	st.nSamples = 0
	st.record(now, windowX)
	return true
}

// Update advances an active swipe and returns the damped visual X offset and
// whether the drag has passed activation slop.
func (st *TabSwipeState) Update(windowX float32, now time.Time) (visualX float32, engaged bool) {
	if !st.active {
		return 0, false
	}
	st.record(now, windowX)
	raw := windowX - st.startX
	if !st.engaged {
		if float32(math.Abs(float64(raw))) < TabSwipeActivationSlop {
			return 0, false
		}
		st.engaged = true
	}
	st.dragX = dampTabSwipeOffset(raw, st.canPrev, st.canNext)
	return st.dragX, true
}

func dampTabSwipeOffset(raw float32, canPrev, canNext bool) float32 {
	if raw > 0 {
		// Dragging right -> previous tab
		if !canPrev {
			return min(TabSwipeBoundaryMaxOffset, raw*0.18)
		}
		if raw <= TabSwipeMaxVisualOffset {
			return raw * 0.55
		}
		return TabSwipeMaxVisualOffset*0.55 + (raw-TabSwipeMaxVisualOffset)*0.15
	}
	if raw < 0 {
		// Dragging left -> next tab
		absRaw := -raw
		if !canNext {
			return -min(TabSwipeBoundaryMaxOffset, absRaw*0.18)
		}
		if absRaw <= TabSwipeMaxVisualOffset {
			return -absRaw * 0.55
		}
		return -(TabSwipeMaxVisualOffset*0.55 + (absRaw-TabSwipeMaxVisualOffset)*0.15)
	}
	return 0
}

// End finalizes the gesture and returns:
//   - +1 when swiped left (advance to next tab)
//   - -1 when swiped right (go back to previous tab)
//   - 0 when cancelled, below threshold, or blocked at the first/last tab
func (st *TabSwipeState) End(windowX float32, now time.Time, canceled bool) int {
	if !st.active {
		return 0
	}
	st.record(now, windowX)
	raw := windowX - st.startX
	vx := st.velocity(now)
	engaged := st.engaged
	canPrev := st.canPrev
	canNext := st.canNext
	threshold := TabSwipeCommitThreshold(st.containerW)
	st.Reset()

	if canceled || !engaged {
		return 0
	}
	if raw < 0 && canNext {
		if -raw >= threshold || (-raw >= TabSwipeMinVelocityDrag && vx <= -TabSwipeCommitVelocity) {
			return +1
		}
	} else if raw > 0 && canPrev {
		if raw >= threshold || (raw >= TabSwipeMinVelocityDrag && vx >= TabSwipeCommitVelocity) {
			return -1
		}
	}
	return 0
}

// Reset clears any active swipe state.
func (st *TabSwipeState) Reset() {
	st.active = false
	st.engaged = false
	st.startX = 0
	st.dragX = 0
	st.containerW = 0
	st.canPrev = false
	st.canNext = false
	st.nSamples = 0
}

// Active reports whether a horizontal swipe sequence is currently tracked.
func (st *TabSwipeState) Active() bool { return st.active }

// Engaged reports whether the swipe has passed the activation deadzone.
func (st *TabSwipeState) Engaged() bool { return st.engaged }

// TabSwipeOptions configures AttachTabSwipe on a tabbed page or content container.
type TabSwipeOptions struct {
	// Enabled dynamically toggles swipe handling (defaults to platform.IsMobile()).
	Enabled func() bool
	// CanStep reports whether moving by delta (-1 previous, +1 next) is valid.
	CanStep func(delta int) bool
	// OnStep commits a tab switch by delta (-1 previous, +1 next).
	OnStep func(delta int)
}

func tabSwipeNow(c *ui.Context) time.Time {
	if c != nil {
		return c.Now()
	}
	return time.Now()
}

// AttachTabSwipe binds a mobile-friendly horizontal swipe gesture (via MyGo's
// directional DragAxis(s.Horizontal)) onto a tab content container without
// interfering with vertical ScrollView scrolling or nested horizontal shelves.
func AttachTabSwipe(el ui.Element, opts TabSwipeOptions) ui.Element {
	if !el.Valid() || opts.OnStep == nil {
		return el
	}
	ctx := ui.Current()
	dragX := ui.NewSignal(float32(0))
	dragging := ui.NewSignal(false)
	var state TabSwipeState

	isEnabled := func() bool {
		if opts.Enabled != nil {
			return ui.Untrack(opts.Enabled)
		}
		return platform.IsMobile()
	}
	canStep := func(delta int) bool {
		if opts.CanStep == nil {
			return true
		}
		return ui.Untrack(func() bool { return opts.CanStep(delta) })
	}

	el.DragAxis(s.Horizontal).
		OnPointer(func(ev ui.PointerEvent) {
			now := tabSwipeNow(ctx)
			switch ev.Kind {
			case ui.PointerPress:
				if ev.Button != 0 || !isEnabled() {
					state.Reset()
					return
				}
				w := el.Bounds().W
				if w <= 0 && ctx != nil {
					w = ctx.Size().Peek().Width
				}
				if state.Begin(ev.Window.X, ev.X, w, canStep(-1), canStep(+1), now) {
					dragging.Set(false)
					dragX.Set(0)
				}
			case ui.PointerMove:
				if !state.Active() {
					return
				}
				dx, engaged := state.Update(ev.Window.X, now)
				if engaged {
					if !dragging.Peek() {
						dragging.Set(true)
					}
					dragX.Set(dx)
				}
			case ui.PointerRelease, ui.PointerCancel:
				if !state.Active() {
					return
				}
				delta := state.End(ev.Window.X, now, ev.Kind == ui.PointerCancel)
				dragging.Set(false)
				dragX.Set(0)
				if delta != 0 {
					if platform.IsMobile() {
						mygo.Haptics.Selection()
					}
					opts.OnStep(delta)
				}
			}
		}).
		Style(s.Dynamic(func() s.Attr {
			dx := dragX.Get()
			if dragging.Get() {
				return s.Of(s.X(dx), ui.Animate(nil))
			}
			return s.Of(s.X(dx), ui.Animate(tabSwipeSettleSpring))
		}))

	return el
}

// AttachTabIndexSwipe attaches horizontal swipe-to-switch directly to an integer
// tab index signal (such as one shared with studio.Tabs).
func AttachTabIndexSwipe(el ui.Element, selected *ui.Signal[int], count func() int, enabled func() bool, onSwitch func(next int)) ui.Element {
	if selected == nil || count == nil {
		return el
	}
	return AttachTabSwipe(el, TabSwipeOptions{
		Enabled: enabled,
		CanStep: func(delta int) bool {
			n := count()
			if n <= 1 {
				return false
			}
			next := selected.Peek() + delta
			return next >= 0 && next < n
		},
		OnStep: func(delta int) {
			n := count()
			if n <= 1 {
				return
			}
			cur := selected.Peek()
			next := max(0, min(n-1, cur+delta))
			if next == cur {
				return
			}
			selected.Set(next)
			if onSwitch != nil {
				onSwitch(next)
			}
		},
	})
}

// attachTabBarScrub binds a direct horizontal finger-scrub gesture onto a tab bar
// container (such as a segmented TabPill bar or non-overflowing tab strip): sliding
// a finger across the tabs selects the tab beneath the pointer with haptic feedback.
func attachTabBarScrub(
	bar ui.Element,
	tabCount func() int,
	tabRect func(idx int) (ui.Rect, bool),
	activeIdx func() int,
	selectIdx func(idx int),
	canScrub func() bool,
) ui.Element {
	if !bar.Valid() || tabCount == nil || tabRect == nil || selectIdx == nil {
		return bar
	}
	var (
		tracking bool
		scrubbed bool
		startX   float32
	)
	hitIndex := func(winX float32) int {
		n := ui.Untrack(tabCount)
		if n <= 1 {
			return -1
		}
		best := -1
		bestDist := float32(math.MaxFloat32)
		for i := 0; i < n; i++ {
			r, ok := tabRect(i)
			if !ok || r.W <= 0 {
				continue
			}
			if winX >= r.X && winX <= r.X+r.W {
				return i
			}
			cx := r.X + r.W/2
			d := float32(math.Abs(float64(winX - cx)))
			if d < bestDist {
				bestDist = d
				best = i
			}
		}
		return best
	}

	return bar.DragAxis(s.Horizontal).OnPointer(func(ev ui.PointerEvent) {
		switch ev.Kind {
		case ui.PointerPress:
			if ev.Button != 0 {
				tracking = false
				return
			}
			if canScrub != nil && !ui.Untrack(canScrub) {
				tracking = false
				return
			}
			if ui.Untrack(tabCount) <= 1 {
				tracking = false
				return
			}
			tracking = true
			scrubbed = false
			startX = ev.Window.X
		case ui.PointerMove:
			if !tracking {
				return
			}
			if !scrubbed {
				if float32(math.Abs(float64(ev.Window.X-startX))) < TabSwipeActivationSlop {
					return
				}
				scrubbed = true
			}
			if idx := hitIndex(ev.Window.X); idx >= 0 {
				if activeIdx == nil || ui.Untrack(activeIdx) != idx {
					if platform.IsMobile() {
						mygo.Haptics.Selection()
					}
					selectIdx(idx)
				}
			}
		case ui.PointerRelease, ui.PointerCancel:
			if !tracking {
				return
			}
			if ev.Kind == ui.PointerRelease && scrubbed {
				if idx := hitIndex(ev.Window.X); idx >= 0 {
					if activeIdx == nil || ui.Untrack(activeIdx) != idx {
						if platform.IsMobile() {
							mygo.Haptics.Selection()
						}
						selectIdx(idx)
					}
				}
			}
			tracking = false
			scrubbed = false
		}
	})
}

// AttachTabBarScrub exports direct horizontal finger-scrub selection for custom tab bars
// (e.g. Welcome underline/pill tab bars and compact bottom nav bars).
func AttachTabBarScrub(
	bar ui.Element,
	tabCount func() int,
	tabRect func(idx int) (ui.Rect, bool),
	activeIdx func() int,
	selectIdx func(idx int),
	canScrub func() bool,
) ui.Element {
	return attachTabBarScrub(bar, tabCount, tabRect, activeIdx, selectIdx, canScrub)
}
