package studio

import (
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/kubai087/kubai-icons/packages/mygo/line"
	"github.com/nexmoe/BeePlayer/internal/platform"
)

const (
	bottomDrawerBreakpoint  float32 = 680
	drawerNarrowMaxWidth    float32 = 600
	drawerWideMinWidth      float32 = 540
	drawerKeyboardThreshold float32 = 120
	drawerDismissThreshold  float32 = 84
	drawerDismissVelocity   float32 = 380
	drawerMinFlickDrag      float32 = 24
	drawerDragSlop          float32 = 4
	drawerRubberBandMax     float32 = 14
)

// Shared Kubai Studio dialog, drawer, backdrop, and overlay transitions.
var (
	// DialogTransition drives modal dialog panel enter (200ms decelerating) and
	// brisk exit (130ms EaseIn) across opacity, pose, colors, and shadow.
	DialogTransition = &ui.Transition{
		Animation: ui.Animation{
			Duration: 200 * time.Millisecond,
			Ease:     ui.CubicBezier(0.22, 1, 0.36, 1),
			Oklab:    true,
		},
		ExitDuration: 130 * time.Millisecond,
		ExitEase:     ui.EaseIn,
		Opacity:      true,
		Pose:         true,
		Colors:       true,
		Shadow:       true,
	}

	// DialogEnter defines the subtle lift, scale-up, and fade-in start state for dialogs.
	DialogEnter = s.Enter(s.Opacity(0), s.Scale(0.96), s.Y(10))

	// DialogExit defines the crisp settle-out end state for closing dialogs.
	DialogExit = s.Exit(s.Opacity(0), s.Scale(0.97), s.Y(6))

	// DrawerTransition drives bottom-drawer sheet enter (250ms iOS sheet curve)
	// and brisk exit (170ms EaseIn) across opacity, pose, colors, and shadow.
	DrawerTransition = &ui.Transition{
		Animation: ui.Animation{
			Duration: 250 * time.Millisecond,
			Ease:     ui.CubicBezier(0.32, 0.72, 0, 1),
			Oklab:    true,
		},
		ExitDuration: 170 * time.Millisecond,
		ExitEase:     ui.EaseIn,
		Opacity:      true,
		Pose:         true,
		Colors:       true,
		Shadow:       true,
	}

	// DrawerEnter defines the bottom-up slide and fade-in start state for mobile drawers.
	DrawerEnter = s.Enter(s.Opacity(0), s.Y(96))

	// DrawerExit defines the downward settle-out end state for closing mobile drawers.
	DrawerExit = s.Exit(s.Opacity(0), s.Y(140))

	// BackdropTransition fades modal and overlay scrims in and out in lockstep with panels.
	BackdropTransition = &ui.Transition{
		Animation: ui.Animation{
			Duration: 180 * time.Millisecond,
			Ease:     ui.EaseOut,
		},
		ExitDuration: 130 * time.Millisecond,
		ExitEase:     ui.EaseIn,
		Opacity:      true,
	}

	// OverlayTransition animates drag-and-drop cards and inline reveal strips smoothly.
	OverlayTransition = &ui.Transition{
		Animation: ui.Animation{
			Duration: 180 * time.Millisecond,
			Ease:     ui.CubicBezier(0.22, 1, 0.36, 1),
		},
		ExitDuration: 130 * time.Millisecond,
		ExitEase:     ui.EaseIn,
		Opacity:      true,
		Pose:         true,
	}
)

// DialogMotion returns the reusable style attribute bundle attaching DialogTransition,
// DialogEnter, and DialogExit to any modal dialog panel.
func DialogMotion() s.Attr {
	return s.Of(
		ui.Animate(DialogTransition),
		DialogEnter,
		DialogExit,
	)
}

// DrawerMotion returns the reusable style attribute bundle attaching DrawerTransition,
// DrawerEnter, and DrawerExit to any bottom-drawer sheet panel.
func DrawerMotion() s.Attr {
	return s.Of(
		ui.Animate(DrawerTransition),
		DrawerEnter,
		DrawerExit,
	)
}

// UseBottomDrawer reports whether a dialog should present as an iOS/Cupertino
// bottom drawer sheet instead of a centered desktop modal.
//
// Right-pane sidebar modals (scopedRight == true) and 10-foot TV / Big Screen
// mode always keep centered modal presentation. Mobile platforms (iOS/Android
// across portrait, landscape, and foldable postures) and compact viewports
// narrower than 680 DIP automatically present as bottom drawer sheets.
func UseBottomDrawer(vw, vh float32, scopedRight bool) bool {
	return useBottomDrawer(vw, vh, scopedRight, platform.IsMobile(), platform.IsTVOrBigScreen())
}

func useBottomDrawer(vw, vh float32, scopedRight, mobile, tvOrBigScreen bool) bool {
	if scopedRight || tvOrBigScreen {
		return false
	}
	if mobile {
		return true
	}
	return vw > 0 && vw < bottomDrawerBreakpoint
}

func currentViewportSize() (vw, vh float32) {
	if c := ui.Current(); c != nil {
		sz := c.Size().Get()
		return sz.Width, sz.Height
	}
	return 0, 0
}

func currentViewportSizePeek() (vw, vh float32) {
	if c := ui.Current(); c != nil {
		sz := c.Size().Peek()
		return sz.Width, sz.Height
	}
	return 0, 0
}

func currentSafeArea() ui.Insets {
	if c := ui.Current(); c != nil {
		return c.SafeArea().Get()
	}
	return ui.Insets{}
}

func drawerKeyboardInset(safe ui.Insets) float32 {
	if safe.Bottom > drawerKeyboardThreshold {
		return safe.Bottom
	}
	return 0
}

func drawerBottomPadding(safe ui.Insets) float32 {
	if safe.Bottom > drawerKeyboardThreshold {
		return 16
	}
	return max(safe.Bottom+12, 20)
}

func drawerMaxHeight(vh float32, safe ui.Insets) float32 {
	if vh <= 0 {
		return 0
	}
	topClearance := max(safe.Top+28, 56)
	return max(240, vh-topClearance-drawerKeyboardInset(safe))
}

func drawerWideWidth(vw, preferred float32) float32 {
	if preferred <= 0 {
		preferred = 440
	}
	target := max(preferred, drawerWideMinWidth)
	if vw > 0 && target > vw {
		return vw
	}
	return target
}

func drawerTopHairlineColor(dark bool) s.Color {
	if dark {
		return s.RGBA(255, 255, 255, 0.12)
	}
	return s.RGBA(15, 23, 42, 0.08)
}

func drawerGrabberColor(dark bool) s.Color {
	if dark {
		return s.RGBA(255, 255, 255, 0.28)
	}
	return s.RGBA(15, 23, 42, 0.18)
}

func drawerBackdropAttr(vw, vh float32, safe ui.Insets, dark bool, dragY float32) s.Attr {
	align := s.Stretch
	if vw >= drawerNarrowMaxWidth {
		align = s.Center
	}
	scrim := DialogScrimColor(dark)
	if dragY > 0 {
		denom := max(vh*0.45, float32(220))
		progress := min(float32(1), dragY/denom)
		// Fade scrim smoothly as the user pulls the drawer down toward dismissal.
		baseAlpha := float32(0.38)
		if dark {
			baseAlpha = 0.62
		}
		alpha := baseAlpha * (1 - 0.55*progress)
		if dark {
			scrim = s.RGBA(0, 0, 0, alpha)
		} else {
			scrim = s.RGBA(15, 23, 42, alpha)
		}
	}
	return s.Of(
		s.Justify(s.End),
		s.Align(align),
		s.Padding(0, 0, drawerKeyboardInset(safe), 0),
		s.Background(scrim),
	)
}

type drawerDragSample struct {
	t time.Time
	y float32
}

type drawerDragController struct {
	active        bool
	engaged       bool
	startY        float32
	crossed       bool
	samples       [4]drawerDragSample
	sampleN       int
	clock         func() time.Time
	dragging      *ui.Signal[bool]
	dragY         *ui.Signal[float32]
	canDrag       func() bool
	scrollState   *ui.ScrollState
	allowUpRubber bool
	onDismiss     func()
	stillOpen     func() bool
}

func (d *drawerDragController) now() time.Time {
	if d.clock != nil {
		return d.clock()
	}
	if c := ui.Current(); c != nil {
		return c.Now()
	}
	return time.Now()
}

func (d *drawerDragController) record(t time.Time, y float32) {
	copy(d.samples[1:], d.samples[:len(d.samples)-1])
	d.samples[0] = drawerDragSample{t: t, y: y}
	if d.sampleN < len(d.samples) {
		d.sampleN++
	}
}

func (d *drawerDragController) velocity(now time.Time) float32 {
	if d.sampleN < 2 {
		return 0
	}
	last := d.samples[0]
	first := last
	for i := 1; i < d.sampleN; i++ {
		if now.Sub(d.samples[i].t) > 120*time.Millisecond {
			break
		}
		first = d.samples[i]
	}
	dt := float32(last.t.Sub(first.t).Seconds())
	if dt < 0.008 {
		return 0
	}
	return (last.y - first.y) / dt
}

func drawerRubberBand(dy float32) float32 {
	if dy >= 0 {
		return dy
	}
	neg := -dy
	// Soft asymptotic resistance capped at drawerRubberBandMax DIP.
	return -drawerRubberBandMax * (neg / (neg + 42))
}

func (d *drawerDragController) reset() {
	d.active = false
	d.engaged = false
	d.crossed = false
	d.sampleN = 0
}

func (d *drawerDragController) handlePointer(ev ui.PointerEvent) {
	now := d.now()
	switch ev.Kind {
	case ui.PointerPress:
		if ev.Button != 0 {
			return
		}
		if d.canDrag != nil && !d.canDrag() {
			return
		}
		if d.scrollState != nil && d.scrollState.Y() > 1 {
			return
		}
		d.active = true
		d.engaged = false
		d.startY = ev.Window.Y
		d.crossed = false
		d.sampleN = 0
		d.record(now, ev.Window.Y)
	case ui.PointerMove:
		if !d.active {
			return
		}
		d.record(now, ev.Window.Y)
		rawDY := ev.Window.Y - d.startY
		if !d.engaged {
			if d.scrollState != nil {
				// Inside scrollable body: upward scroll cancels drawer drag immediately;
				// downward drag at scroll top engages pull-to-dismiss.
				if rawDY < -drawerDragSlop || d.scrollState.Y() > 1 {
					d.reset()
					return
				}
				if rawDY < drawerDragSlop {
					return
				}
			} else if rawDY > -drawerDragSlop && rawDY < drawerDragSlop {
				return
			}
			d.engaged = true
			if !d.dragging.Peek() {
				d.dragging.Set(true)
			}
		}
		visualDY := rawDY
		if visualDY < 0 {
			if d.allowUpRubber && d.scrollState == nil {
				visualDY = drawerRubberBand(visualDY)
			} else {
				visualDY = 0
			}
		}
		d.dragY.Set(visualDY)
		if rawDY >= drawerDismissThreshold {
			if !d.crossed {
				d.crossed = true
				mygo.Haptics.Light()
			}
		} else {
			d.crossed = false
		}
	case ui.PointerRelease:
		if !d.active {
			return
		}
		rawDY := ev.Window.Y - d.startY
		vy := float32(0)
		if d.sampleN >= 3 && now.Sub(d.samples[0].t) <= 80*time.Millisecond {
			vy = d.velocity(d.samples[0].t)
		}
		wasEngaged := d.engaged
		wasDragging := d.dragging.Peek()
		d.reset()
		if wasDragging {
			d.dragging.Set(false)
		}
		shouldDismiss := wasEngaged && (rawDY >= drawerDismissThreshold || (rawDY >= drawerMinFlickDrag && vy >= drawerDismissVelocity))
		if shouldDismiss && d.onDismiss != nil {
			if !d.crossed {
				mygo.Haptics.Light()
			}
			d.onDismiss()
			if d.stillOpen == nil || d.stillOpen() {
				d.dragY.Set(0)
			}
			return
		}
		if wasDragging || d.dragY.Peek() != 0 {
			d.dragY.Set(0)
		}
	case ui.PointerCancel:
		if !d.active {
			return
		}
		d.reset()
		if d.dragging.Peek() {
			d.dragging.Set(false)
		}
		if d.dragY.Peek() != 0 {
			d.dragY.Set(0)
		}
	}
}

// OverlayMotion returns the reusable style attribute bundle for floating overlays
// and inline revealed panels with smooth opacity and subtle scale/lift motion.
func OverlayMotion() s.Attr {
	return s.Of(
		ui.Animate(OverlayTransition),
		s.Enter(s.Opacity(0), s.Scale(0.97), s.Y(6)),
		s.Exit(s.Opacity(0), s.Scale(0.98), s.Y(4)),
	)
}

// DialogScrimColor returns the adaptive modal backdrop scrim color.
func DialogScrimColor(dark bool) s.Color {
	if dark {
		return s.RGBA(0, 0, 0, 0.62)
	}
	return s.RGBA(15, 23, 42, 0.38)
}

// DialogSurfaceColors returns the elevated borderless dialog panel fill and shadow
// so dialogs float distinctly above both the canvas and soft tonal cards.
func DialogSurfaceColors(sc Colors) (bg, shadow s.Color) {
	if sc.Dark {
		return sc.Appearance.Background("dialog", s.Hex("#1C1C1E")), s.RGBA(0, 0, 0, 0.56)
	}
	return sc.Appearance.Background("dialog", s.Hex("#FFFFFF")), s.RGBA(15, 23, 42, 0.18)
}

func dialogInsets(colors func() Colors, top, side, bottom float32) s.Attr {
	a := colors().Appearance
	x := a.Padding("dialog", side)
	return s.Padding(a.Spacing(top), x, a.Spacing(bottom), x)
}

func dialogText(colors func() Colors, size float32, secondary bool) s.Attr {
	return s.Dynamic(func() s.Attr {
		sc := colors()
		text := sc.TextPrimary
		if secondary {
			text = sc.TextSecondary
		}
		return s.Of(s.TextColor(sc.Appearance.Foreground("dialog", text)), sc.Appearance.Typography(size))
	})
}

// ClampedDialogWidth clamps a preferred desktop modal width to the current viewport
// with comfortable horizontal margin so dialogs never overflow on compact/narrow windows.
func ClampedDialogWidth(preferred float32) float32 {
	if preferred <= 0 {
		preferred = 440
	}
	c := ui.Current()
	if c == nil {
		return preferred
	}
	vw := c.Size().Get().Width
	if vw <= 0 {
		return preferred
	}
	maxW := vw - 24
	if maxW < preferred {
		if maxW < 240 {
			return max(vw-16, 200)
		}
		return maxW
	}
	return preferred
}

// ClampedDialogMaxHeight clamps a preferred desktop modal max-height to the viewport.
func ClampedDialogMaxHeight(preferred float32) float32 {
	if preferred <= 0 {
		return 0
	}
	c := ui.Current()
	if c == nil {
		return preferred
	}
	vh := c.Size().Get().Height
	if vh <= 0 {
		return preferred
	}
	maxH := vh - 32
	if maxH < preferred {
		if maxH < 240 {
			return max(vh-16, 200)
		}
		return maxH
	}
	return preferred
}

// Dialog renders BeePlayer's base borderless modal dialog backed by MyGo's ui.DialogBase
// with adaptive scrim fade, elevated 20px-radius floating surface (or iOS/Cupertino
// bottom drawer sheet on mobile / compact viewports), smooth enter/exit transitions,
// Escape & outside-click dismissal, and keyboard focus trapping.
//
// Callers receive panel inside fn to configure Label, Width, MaxHeight, Padding,
// Gap, and children; panel.Style(...) merges over the base surface and preserves
// DialogMotion() / DrawerMotion(). For structured dialogs with header/body/footer
// chrome, prefer ModalDialog.
func Dialog(open *ui.Signal[bool], colors func() Colors, fn func(panel ui.Element)) {
	colors = ensureStudioColors(colors)
	ui.DialogBase(open, func(backdrop, panel ui.Element) {
		isDrawer := func() bool {
			vw, vh := currentViewportSize()
			return UseBottomDrawer(vw, vh, false)
		}
		isDrawerPeek := func() bool {
			vw, vh := currentViewportSizePeek()
			return UseBottomDrawer(vw, vh, false)
		}
		var clockFn func() time.Time
		if c := ui.Current(); c != nil {
			clockFn = c.Now
		}
		dragging := ui.NewSignal(false)
		dragY := ui.NewSignal(float32(0))
		drag := &drawerDragController{
			clock:         clockFn,
			dragging:      dragging,
			dragY:         dragY,
			canDrag:       isDrawerPeek,
			allowUpRubber: true,
			onDismiss: func() {
				if open != nil {
					open.Set(false)
				}
			},
			stillOpen: func() bool {
				return open == nil || open.Peek()
			},
		}

		backdrop.Style(
			s.Dynamic(func() s.Attr { return ui.Animate(colors().Appearance.Transition(BackdropTransition)) }),
			s.Enter(s.Opacity(0)),
			s.Exit(s.Opacity(0)),
			s.Dynamic(func() s.Attr {
				vw, vh := currentViewportSize()
				if UseBottomDrawer(vw, vh, false) {
					return drawerBackdropAttr(vw, vh, currentSafeArea(), colors().Dark, dragY.Get())
				}
				pad := float32(24)
				if vw > 0 && vw < 520 {
					pad = 12
				}
				return s.Of(
					s.Align(s.Center),
					s.Justify(s.Center),
					s.Padding(pad),
					s.Background(DialogScrimColor(colors().Dark)),
				)
			}),
		)
		panel.Style(
			s.Direction(s.Vertical),
			s.Align(s.Stretch),
			s.Overflow(s.Clip),
			s.Dynamic(func() s.Attr {
				vw, vh := currentViewportSize()
				sc := colors()
				bg, shadow := DialogSurfaceColors(sc)
				if UseBottomDrawer(vw, vh, false) {
					safe := currentSafeArea()
					dy := dragY.Get()
					attrs := []s.Attr{
						s.Radius(sc.Appearance.Radius("dialog", 22), sc.Appearance.Radius("dialog", 22), 0, 0),
						s.BorderWidth(1, 0, 0, 0),
						s.BorderColor(drawerTopHairlineColor(sc.Dark)),
						s.Background(bg),
						s.TextColor(sc.Appearance.Foreground("dialog", sc.TextPrimary)),
						sc.Appearance.Typography(0),
						s.Shadow(s.BoxShadow{Y: -10, Blur: 36, Color: shadow}),
						s.PaddingBottom(drawerBottomPadding(safe)),
						s.Y(dy),
					}
					if dragging.Get() {
						attrs = append(attrs, ui.Animate(nil), DrawerEnter, DrawerExit)
					} else {
						attrs = append(attrs, ui.Animate(sc.Appearance.Transition(DrawerTransition)), DrawerEnter, DrawerExit)
					}
					if vw >= drawerNarrowMaxWidth {
						attrs = append(attrs, s.Width(drawerWideWidth(vw, 440)))
					} else {
						attrs = append(attrs, s.Width(s.Fill))
					}
					if maxH := drawerMaxHeight(vh, safe); maxH > 0 {
						attrs = append(attrs, s.MaxHeight(maxH))
					}
					return s.Of(attrs...)
				}
				return s.Of(
					s.Radius(sc.Appearance.Radius("dialog", 20)),
					s.BorderWidth(0),
					s.Background(bg),
					s.TextColor(sc.Appearance.Foreground("dialog", sc.TextPrimary)),
					sc.Appearance.Typography(0),
					s.Shadow(s.BoxShadow{Y: 22, Blur: 52, Color: shadow}),
					ui.Animate(sc.Appearance.Transition(DialogTransition)), DialogEnter, DialogExit,
				)
			}),
		)
		ui.Show(isDrawer, func() {
			ui.Box().
				Label("Drawer Grabber").
				DragAxis(s.Vertical).
				OnPointer(drag.handlePointer).
				Style(
					s.Width(s.Fill),
					s.NoShrink(true),
					s.Align(s.Center),
					s.Justify(s.Center),
					s.Padding(10, 0, 6, 0),
					s.HitSlop(10, 0, 10, 0),
				).Children(func() {
				ui.Box().
					Role(ui.RoleNone).
					PassThrough(true).
					Style(
						s.Width(36),
						s.Height(4),
						s.Radius(2),
						s.Dynamic(func() s.Attr {
							return s.Background(drawerGrabberColor(colors().Dark))
						}),
					)
			})
		})
		if fn != nil {
			fn(panel)
		}
		// Ensure home-indicator safe bottom inset survives caller panel.Style(s.Padding(...)) in drawer mode.
		panel.Style(s.Dynamic(func() s.Attr {
			vw, vh := currentViewportSize()
			if !UseBottomDrawer(vw, vh, false) {
				return s.Attr{}
			}
			safe := currentSafeArea()
			if safe.Bottom > 0 && safe.Bottom <= drawerKeyboardThreshold {
				return s.PaddingBottom(drawerBottomPadding(safe))
			}
			return s.Attr{}
		}))
	})
}

// DialogOptions configures ModalDialog, BeePlayer's standardized project-wide modal dialog
// built on ui.DialogBase, ui.ButtonBase, and borderless tvOS/Cupertino spacing.
type DialogOptions struct {
	Label          string          // Accessible label for the dialog panel
	BackdropLabel  string          // Optional accessible label for the scrim backdrop
	Title          string          // Static title text
	TitleFn        func() string   // Reactive title text (takes precedence over Title)
	Subtitle       string          // Optional static subtitle below the title
	SubtitleFn     func() string   // Optional reactive subtitle below the title
	Leading        func()          // Optional icon/mark placed before the title
	HeaderTrailing func()          // Optional trailing element (e.g. badge/keycap preview) before close button
	ShowClose      bool            // Renders a 32x32 circular frosted close button in the top-right header
	CloseLabel     string          // Accessible label for the close button (defaults to "Close")
	OnClose        func()          // Custom close callback (defaults to open.Set(false))
	Width          float32         // Preferred desktop width (auto-clamped to viewport; defaults to 440)
	MaxHeight      float32         // Optional preferred max-height (auto-clamped to viewport; 0 = unconstrained)
	ScrollBody     bool            // Wraps Body inside a flexible ui.ScrollView when true
	ScrollState    *ui.ScrollState // Optional scroll state when ScrollBody is true
	FlexBody       bool            // Renders Body in a bounded flexible ui.Column (for self-scrolling children like ui.List) instead of ui.ScrollView
	BodyLabel      string          // Optional accessible label on the Body/ScrollView container
	BodyGap        float32         // Vertical gap between Body children (defaults to 14)
	HeaderExtra    func()          // Optional pinned strip directly beneath the header (e.g. search bar)
	Body           func()          // Main dialog body content
	FooterLeading  func()          // Optional left-aligned footer controls (e.g. checkbox or remove button)
	Footer         func()          // Right-aligned footer action buttons (studio.Button pills)
	// ScopeRightWidth optionally confines the dialog backdrop and centering box to a
	// right-docked pane of the given width (e.g. the player's AI sidebar), leaving
	// the live video stage on the left unobstructed while keeping ui.DialogBase focus trapping.
	ScopeRightWidth ui.Reader[float32]
	ScopeTopInset   float32
	BindClose       func(ui.Element) // Optional controller navigation for the close button
}

// ModalDialog renders a structured, borderless, responsive BeePlayer modal dialog
// backed by MyGo's ui.DialogBase with unified typography, circular close button,
// airy padding, optional scrollable body, and full-pill footer actions.
//
// On mobile devices and compact viewports (< 680 DIP), ModalDialog automatically
// presents as a native-feeling iOS / Cupertino Bottom Drawer Sheet with grabber
// handle, swipe-down-to-dismiss, scrollable body, and safe-area & keyboard awareness.
func ModalDialog(open *ui.Signal[bool], colors func() Colors, opts DialogOptions) {
	colors = ensureStudioColors(colors)
	closeAction := opts.OnClose
	if closeAction == nil && open != nil {
		closeAction = func() { open.Set(false) }
	}
	closeLabel := opts.CloseLabel
	if closeLabel == "" {
		closeLabel = "Close"
	}
	bodyGap := opts.BodyGap
	if bodyGap <= 0 {
		bodyGap = 14
	}
	width := opts.Width
	if width <= 0 {
		width = 440
	}
	scopedRight := opts.ScopeRightWidth != nil

	ui.DialogBase(open, func(backdrop, panel ui.Element) {
		isDrawer := func() bool {
			vw, vh := currentViewportSize()
			return UseBottomDrawer(vw, vh, scopedRight)
		}
		isDrawerPeek := func() bool {
			vw, vh := currentViewportSizePeek()
			return UseBottomDrawer(vw, vh, scopedRight)
		}
		initialDrawer := isDrawerPeek()

		var clockFn func() time.Time
		if c := ui.Current(); c != nil {
			clockFn = c.Now
		}
		dragging := ui.NewSignal(false)
		dragY := ui.NewSignal(float32(0))
		bodyScroll := opts.ScrollState
		if bodyScroll == nil {
			bodyScroll = ui.NewScrollState()
		}
		drag := &drawerDragController{
			clock:         clockFn,
			dragging:      dragging,
			dragY:         dragY,
			canDrag:       isDrawerPeek,
			allowUpRubber: true,
			onDismiss:     closeAction,
			stillOpen: func() bool {
				return open == nil || open.Peek()
			},
		}
		bodyDrag := &drawerDragController{
			clock:       clockFn,
			dragging:    dragging,
			dragY:       dragY,
			canDrag:     isDrawerPeek,
			scrollState: bodyScroll,
			onDismiss:   closeAction,
			stillOpen: func() bool {
				return open == nil || open.Peek()
			},
		}

		if opts.BackdropLabel != "" {
			backdrop.Label(opts.BackdropLabel)
		}
		backdrop.Style(
			s.Dynamic(func() s.Attr { return ui.Animate(colors().Appearance.Transition(BackdropTransition)) }),
			s.Enter(s.Opacity(0)),
			s.Exit(s.Opacity(0)),
			s.Dynamic(func() s.Attr {
				vw, vh := currentViewportSize()
				if UseBottomDrawer(vw, vh, scopedRight) {
					return drawerBackdropAttr(vw, vh, currentSafeArea(), colors().Dark, dragY.Get())
				}
				pad := float32(24)
				if opts.ScopeRightWidth != nil {
					pw := opts.ScopeRightWidth.Get()
					pad = 16
					if pw > 0 && pw < 380 {
						pad = 12
					}
					left := float32(0)
					if vw > 0 && pw > 0 && vw > pw {
						left = vw - pw
					}
					return s.Of(
						s.Align(s.Center),
						s.Justify(s.Center),
						s.Padding(opts.ScopeTopInset+pad, pad, pad, left+pad),
						s.Background(DialogScrimColor(colors().Dark)),
					)
				}
				if vw > 0 && vw < 520 {
					pad = 12
				}
				return s.Of(
					s.Align(s.Center),
					s.Justify(s.Center),
					s.Padding(pad),
					s.Background(DialogScrimColor(colors().Dark)),
				)
			}),
		)

		if opts.Label != "" {
			panel.Label(opts.Label)
		}
		panel.Style(
			s.Direction(s.Vertical),
			s.Align(s.Stretch),
			s.Overflow(s.Clip),
			s.Dynamic(func() s.Attr {
				vw, vh := currentViewportSize()
				sc := colors()
				bg, shadow := DialogSurfaceColors(sc)
				if UseBottomDrawer(vw, vh, scopedRight) {
					safe := currentSafeArea()
					dy := dragY.Get()
					isDragging := dragging.Get()
					attrs := []s.Attr{
						s.Radius(sc.Appearance.Radius("dialog", 22), sc.Appearance.Radius("dialog", 22), 0, 0),
						s.BorderWidth(1, 0, 0, 0),
						s.BorderColor(drawerTopHairlineColor(sc.Dark)),
						s.Background(bg),
						s.TextColor(sc.Appearance.Foreground("dialog", sc.TextPrimary)),
						sc.Appearance.Typography(0),
						s.Shadow(s.BoxShadow{Y: -10, Blur: 36, Color: shadow}),
						s.Y(dy),
					}
					if isDragging {
						attrs = append(attrs, ui.Animate(nil), DrawerEnter, DrawerExit)
					} else {
						attrs = append(attrs, ui.Animate(sc.Appearance.Transition(DrawerTransition)), DrawerEnter, DrawerExit)
					}
					if vw >= drawerNarrowMaxWidth {
						attrs = append(attrs, s.Width(drawerWideWidth(vw, width)))
					} else {
						attrs = append(attrs, s.Width(s.Fill))
					}
					if maxH := drawerMaxHeight(vh, safe); maxH > 0 {
						attrs = append(attrs, s.MaxHeight(maxH))
					}
					return s.Of(attrs...)
				}

				w := ClampedDialogWidth(width)
				if opts.ScopeRightWidth != nil {
					if pw := opts.ScopeRightWidth.Get(); pw > 0 {
						maxW := pw - 24
						if maxW < 200 {
							maxW = max(pw-16, 180)
						}
						if w > maxW {
							w = maxW
						}
					}
				}
				attrs := []s.Attr{
					s.Radius(sc.Appearance.Radius("dialog", 20)),
					s.BorderWidth(0),
					s.Width(w),
					s.Background(bg),
					s.TextColor(sc.Appearance.Foreground("dialog", sc.TextPrimary)),
					sc.Appearance.Typography(0),
					s.Shadow(s.BoxShadow{Y: 22, Blur: 52, Color: shadow}),
					ui.Animate(sc.Appearance.Transition(DialogTransition)), DialogEnter, DialogExit,
				}
				if opts.MaxHeight > 0 {
					attrs = append(attrs, s.MaxHeight(ClampedDialogMaxHeight(opts.MaxHeight)))
				}
				return s.Of(attrs...)
			}),
		)

		// Centered top grabber pill + swipe-down handle zone (mobile/compact drawers only).
		ui.Show(isDrawer, func() {
			ui.Box().
				Label("Drawer Grabber").
				DragAxis(s.Vertical).
				OnPointer(drag.handlePointer).
				Style(
					s.Width(s.Fill),
					s.NoShrink(true),
					s.Align(s.Center),
					s.Justify(s.Center),
					s.Padding(10, 0, 6, 0),
					s.HitSlop(8, 0, 8, 0),
				).Children(func() {
				ui.Box().
					Role(ui.RoleNone).
					PassThrough(true).
					Style(
						s.Width(36),
						s.Height(4),
						s.Radius(2),
						s.Dynamic(func() s.Attr {
							return s.Background(drawerGrabberColor(colors().Dark))
						}),
					)
			})
		})

		hasHeader := opts.Title != "" || opts.TitleFn != nil || opts.Leading != nil || opts.HeaderTrailing != nil || opts.ShowClose
		hasBody := opts.Body != nil
		hasFooter := opts.Footer != nil || opts.FooterLeading != nil

		if hasHeader {
			bottomPad := float32(14)
			if opts.HeaderExtra != nil {
				bottomPad = 12
			}
			headerRow := ui.Row().
				DragAxis(s.Vertical).
				OnPointer(drag.handlePointer).
				Style(
					s.Width(s.Fill),
					s.NoShrink(true),
					s.Align(s.Center),
					s.Justify(s.Start),
					s.Gap(12),
					s.Dynamic(func() s.Attr {
						if isDrawer() {
							bp := bottomPad
							if !hasBody && !hasFooter && opts.HeaderExtra == nil {
								bp = drawerBottomPadding(currentSafeArea())
							}
							return s.Padding(6, 20, bp, 20)
						}
						return dialogInsets(colors, 22, 24, bottomPad)
					}),
				)
			headerRow.Children(func() {
				if opts.Leading != nil {
					opts.Leading()
				}
				ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Align(s.Start), s.Gap(3)).Children(func() {
					if opts.TitleFn != nil {
						ui.Text(opts.TitleFn).Style(
							s.Width(s.Fill),
							s.FontSize(17),
							s.FontWeight(s.Bold),
							s.LetterSpacing(-0.3),
							s.SingleLine(true),
							s.Ellipsis("…"),
							s.TextAlign(s.Start),
							dialogText(colors, 17, false),
						)
					} else if opts.Title != "" {
						ui.Text(opts.Title).Style(
							s.Width(s.Fill),
							s.FontSize(17),
							s.FontWeight(s.Bold),
							s.LetterSpacing(-0.3),
							s.SingleLine(true),
							s.Ellipsis("…"),
							s.TextAlign(s.Start),
							dialogText(colors, 17, false),
						)
					}
					if opts.SubtitleFn != nil {
						ui.Show(func() bool { return opts.SubtitleFn() != "" }, func() {
							ui.Text(opts.SubtitleFn).Style(
								s.Width(s.Fill),
								s.FontSize(12.5),
								s.LineHeight(1.45),
								s.TextAlign(s.Start),
								dialogText(colors, 12.5, true),
							)
						})
					} else if opts.Subtitle != "" {
						ui.Text(opts.Subtitle).Style(
							s.Width(s.Fill),
							s.FontSize(12.5),
							s.LineHeight(1.45),
							s.TextAlign(s.Start),
							dialogText(colors, 12.5, true),
						)
					}
				})
				if opts.HeaderTrailing != nil {
					opts.HeaderTrailing()
				}
				if opts.ShowClose && closeAction != nil {
					closeBtn := IconButton(closeLabel, 30, colors, closeAction, func() {
						themeLineIcon(colors, line.X(), 14, 1.9, MutedIconColor)
					})
					if opts.BindClose != nil {
						opts.BindClose(closeBtn)
					}
					closeBtn.Style(s.Dynamic(func() s.Attr {
						if isDrawer() {
							// 30 DIP icon circle + 7 DIP HitSlop on each side = 44x44 DIP touch target.
							return s.HitSlop(7)
						}
						return s.Attr{}
					}))
				}
			})
		}

		if opts.HeaderExtra != nil {
			ui.Box().Style(
				s.Width(s.Fill),
				s.NoShrink(true),
				s.Dynamic(func() s.Attr {
					if isDrawer() {
						bp := float32(12)
						if !hasBody && !hasFooter {
							bp = drawerBottomPadding(currentSafeArea())
						}
						return s.Padding(0, 20, bp, 20)
					}
					return dialogInsets(colors, 0, 24, 14)
				}),
			).Children(opts.HeaderExtra)
		}

		useScrollBody := opts.ScrollBody || (initialDrawer && !opts.FlexBody)
		if hasBody {
			bodyPadTop := float32(2)
			if !hasHeader {
				bodyPadTop = 22
			}
			bodyPadBottom := float32(20)
			if hasFooter {
				bodyPadBottom = 16
			}
			bodyPaddingAttr := s.Dynamic(func() s.Attr {
				if isDrawer() {
					top := float32(2)
					if !hasHeader {
						top = 8
					}
					bottom := float32(16)
					if !hasFooter {
						bottom = drawerBottomPadding(currentSafeArea())
					}
					return s.Padding(top, 20, bottom, 20)
				}
				return dialogInsets(colors, bodyPadTop, 24, bodyPadBottom)
			})
			if useScrollBody {
				svAttrs := []s.Attr{
					s.Shrink(1),
					s.MinHeight(0),
					s.Width(s.Fill),
					s.Align(s.Stretch),
					s.Dynamic(func() s.Attr { return s.Gap(colors().Appearance.Spacing(bodyGap)) }),
					bodyPaddingAttr,
				}
				if opts.ScrollBody {
					svAttrs = append([]s.Attr{s.Grow(1)}, svAttrs...)
				}
				sv := ui.ScrollView().
					TrackScroll(bodyScroll).
					OnPointer(bodyDrag.handlePointer).
					Style(svAttrs...)
				if opts.BodyLabel != "" {
					sv.Label(opts.BodyLabel)
				}
				sv.Children(opts.Body)
			} else {
				colAttrs := []s.Attr{
					s.Width(s.Fill),
					s.Align(s.Stretch),
					s.Dynamic(func() s.Attr { return s.Gap(colors().Appearance.Spacing(bodyGap)) }),
					bodyPaddingAttr,
				}
				if opts.FlexBody {
					colAttrs = append(colAttrs, s.Grow(1), s.Shrink(1), s.MinHeight(0))
				}
				col := ui.Column().Style(colAttrs...)
				if !opts.FlexBody {
					col.OnPointer(drag.handlePointer)
				}
				if opts.BodyLabel != "" {
					col.Label(opts.BodyLabel)
				}
				col.Children(opts.Body)
			}
		}

		if hasFooter {
			footerStyle := []s.Attr{
				s.Width(s.Fill),
				s.NoShrink(true),
				s.Align(s.Center),
				s.Justify(s.End),
				s.Gap(10),
				s.Dynamic(func() s.Attr {
					vw, vh := currentViewportSize()
					drawer := UseBottomDrawer(vw, vh, scopedRight)
					var attrs []s.Attr
					if drawer {
						attrs = append(attrs, s.Padding(12, 20, drawerBottomPadding(currentSafeArea()), 20))
					} else {
						attrs = append(attrs, dialogInsets(colors, 12, 24, 22))
					}
					if vw > 0 && vw < 520 {
						attrs = append(attrs, s.Wrap(true))
					}
					if opts.ScrollBody || opts.FlexBody || drawer {
						sc := colors()
						div := s.RGBA(0, 0, 0, 0.055)
						if sc.Dark {
							div = s.RGBA(255, 255, 255, 0.06)
						}
						attrs = append(attrs, s.BorderWidth(1, 0, 0, 0), s.BorderColor(div))
					}
					return s.Of(attrs...)
				}),
			}
			ui.Row().Style(footerStyle...).Children(func() {
				if opts.FooterLeading != nil {
					opts.FooterLeading()
					ui.Box().Style(s.Grow(1))
				}
				if opts.Footer != nil {
					opts.Footer()
				}
			})
		}
	})
}

// ConfirmDialogOptions configures ConfirmDialog for standard confirmation/destructive prompts.
type ConfirmDialogOptions struct {
	Label           string
	BackdropLabel   string
	Title           string
	TitleFn         func() string
	Description     string
	Body            func()
	CancelText      string
	CancelLabel     string
	ConfirmText     string
	ConfirmBusyText string
	ConfirmLabel    string
	Danger          bool
	ShowClose       bool
	CloseLabel      string
	Width           float32
	ScopeRightWidth ui.Reader[float32]
	ScopeTopInset   float32
	Busy            func() bool
	OnCancel        func()
	OnConfirm       func()
	BindActions     func(cancel, confirm ui.Element)
}

// ConfirmDialog renders a standardized confirmation dialog backed by ModalDialog (ui.DialogBase)
// with borderless full-pill Cancel and Confirm/Delete buttons.
func ConfirmDialog(open *ui.Signal[bool], colors func() Colors, opts ConfirmDialogOptions) {
	cancelAction := opts.OnCancel
	if cancelAction == nil && open != nil {
		cancelAction = func() { open.Set(false) }
	}
	closeAction := cancelAction
	if opts.Busy != nil && cancelAction != nil {
		closeAction = func() {
			if opts.Busy() {
				return
			}
			cancelAction()
		}
	}
	cancelText := opts.CancelText
	if cancelText == "" {
		cancelText = "Cancel"
	}
	confirmText := opts.ConfirmText
	if confirmText == "" {
		confirmText = "Confirm"
	}
	variant := ButtonPrimary
	if opts.Danger {
		// A plugin must not be able to visually disguise destructive actions.
		original := ensureStudioColors(colors)
		colors = func() Colors {
			if original().Dark {
				return DarkColors
			}
			return LightColors
		}
		variant = ButtonDangerSolid
	}
	width := opts.Width
	if width <= 0 {
		width = 420
	}
	scopedRight := opts.ScopeRightWidth != nil
	confirmDrawerBtnStyle := func() s.Attr {
		return s.Dynamic(func() s.Attr {
			vw, vh := currentViewportSize()
			if UseBottomDrawer(vw, vh, scopedRight) {
				return s.Of(
					s.Height(44),
					s.MinHeight(44),
					s.Grow(1),
					s.Padding(0, 18),
				)
			}
			return s.Attr{}
		})
	}

	ModalDialog(open, colors, DialogOptions{
		Label:           opts.Label,
		BackdropLabel:   opts.BackdropLabel,
		Title:           opts.Title,
		TitleFn:         opts.TitleFn,
		ShowClose:       opts.ShowClose,
		CloseLabel:      opts.CloseLabel,
		OnClose:         closeAction,
		Width:           width,
		ScopeRightWidth: opts.ScopeRightWidth,
		ScopeTopInset:   opts.ScopeTopInset,
		Body: func() {
			if opts.Description != "" {
				ui.Text(opts.Description).Style(
					s.Width(s.Fill),
					s.FontSize(13),
					s.LineHeight(1.5),
					s.TextAlign(s.Start),
					s.Dynamic(func() s.Attr { return s.TextColor(colors().TextSecondary) }),
				)
			}
			if opts.Body != nil {
				opts.Body()
			}
		},
		Footer: func() {
			cancelBtn := Button(cancelText, ButtonSecondary, colors, closeAction)
			cancelBtn.Style(confirmDrawerBtnStyle())
			if opts.CancelLabel != "" {
				cancelBtn.Label(opts.CancelLabel)
			}
			if opts.Busy != nil {
				cancelBtn.Disabled(opts.Busy)
			}
			var confirmBtn ui.Element
			if opts.Busy != nil && opts.ConfirmBusyText != "" {
				colorsFn := ensureStudioColors(colors)
				styleAttr := PrimaryBtnStyle(colorsFn)
				if opts.Danger {
					styleAttr = DangerSolidBtnStyle(colorsFn)
				}
				btn := ui.ButtonBase().
					Label(confirmText).
					Style(
						styleAttr,
						confirmDrawerBtnStyle(),
						s.Direction(s.Horizontal),
						s.Align(s.Center),
						s.Justify(s.Center),
						s.Gap(6),
					)
				if opts.OnConfirm != nil {
					btn.OnClick(opts.OnConfirm)
				}
				btn.Disabled(opts.Busy)
				btn.Children(func() {
					ui.Text(func() string {
						if opts.Busy() {
							return opts.ConfirmBusyText
						}
						return confirmText
					}).
						Role(ui.RoleNone).
						Style(
							s.FontSize(13),
							s.FontWeight(s.Semibold),
							s.SingleLine(true),
						)
				})
				confirmBtn = btn
			} else {
				confirmBtn = Button(confirmText, variant, colors, opts.OnConfirm)
				confirmBtn.Style(confirmDrawerBtnStyle())
				if opts.Busy != nil {
					confirmBtn.Disabled(opts.Busy)
				}
			}
			if opts.ConfirmLabel != "" {
				confirmBtn.Label(opts.ConfirmLabel)
			}
			if opts.BindActions != nil {
				opts.BindActions(cancelBtn, confirmBtn)
			}
		},
	})
}

// DialogErrorBanner renders a calm borderless danger-tinted alert banner inside dialogs.
func DialogErrorBanner(msg func() string, colors func() Colors, label string) {
	colors = ensureStudioColors(colors)
	if msg == nil {
		return
	}
	ui.Show(func() bool { return msg() != "" }, func() {
		row := ui.Row().
			Role(ui.RoleAlert).
			Style(
				s.Width(s.Fill),
				s.Padding(10, 14),
				s.Radius(12),
				s.BorderWidth(0),
				s.Align(s.Center),
				s.Justify(s.Start),
				s.Dynamic(func() s.Attr {
					return s.Background(colors().Danger.Alpha(0.12))
				}),
			)
		if label != "" {
			row.Label(label)
		}
		row.Children(func() {
			ui.Text(msg).Style(
				s.Grow(1),
				s.MinWidth(0),
				s.FontSize(12.5),
				s.FontWeight(s.Medium),
				s.LineHeight(1.4),
				s.TextAlign(s.Start),
				s.Dynamic(func() s.Attr { return s.TextColor(colors().Danger) }),
			)
		})
	})
}
