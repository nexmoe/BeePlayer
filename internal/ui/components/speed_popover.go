package components

import (
	"math"
	"strconv"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/ui/theme"
)

const (
	SpeedMin            = 0.5
	SpeedMax            = 3.0
	SpeedStep           = 0.05
	SpeedMagneticRadius = 0.015 // 1.5% track width soft magnetic pull around landmarks

	// CinemaPopoverRadius is the unified corner radius shared across BeePlayer's
	// cinema popovers (Speed, Volume, Aspect Ratio).
	CinemaPopoverRadius = float32(16)

	speedPopoverWidth        = float32(332)
	speedPopoverPad          = float32(18)
	speedScrubberH           = float32(36)
	speedScrubberPadV        = float32(4)
	speedScrubberTicks       = 37 // 36 uniform intervals across the track
	speedScrubberTickW       = float32(3.0)
	speedScrubberTickH       = float32(28.0)
	speedScrubberTickGap     = float32(4.0)
	speedScrubberMinW        = float32(22)
	speedScrubberPillRadius  = float32(10)
	speedScrubberHandleW     = float32(2.5)
	speedScrubberHandleH     = float32(14.0)
	speedScrubberHandleInset = float32(9.0)
	speedPresetGridCols      = 3

	speedWheelPreciseThreshold  = 28.0
	speedWheelDiscreteThreshold = 24.0
	speedWheelNotchDIPs         = 40.0
	speedWheelMaxStepsPerEvent  = 2
	speedWheelResetIdleGap      = 350 * time.Millisecond
)

// SpeedPresets lists the 3x3 playback speed presets shown in SpeedPopover.
var SpeedPresets = []float64{
	0.5, 0.75, 1.0,
	1.25, 1.5, 1.75,
	2.0, 2.5, 3.0,
}

// SpeedScaleMarks lists the 5 labeled scale anchors aligned to 0%, 25%, 50%, 75%, 100%.
var SpeedScaleMarks = []struct {
	Speed float64
	Pos   float64
	Label string
}{
	{0.5, 0.00, "0.5x"},
	{1.0, 0.25, "1x"},
	{1.5, 0.50, "1.5x"},
	{2.0, 0.75, "2x"},
	{3.0, 1.00, "3x"},
}

var (
	// Cohesive BeePlayer macOS Apple Cinema palette tokens.
	cinemaPopoverGlassTint   = s.RGBA(20, 20, 24, 0.62)
	cinemaPopoverGlassFill   = s.RGBA(20, 20, 24, 0.56)
	cinemaPopoverSolidFill   = s.RGBA(24, 24, 28, 0.90)
	cinemaPopoverBorder      = s.RGBA(255, 255, 255, 0.14)
	cinemaPopoverInnerSheen  = s.RGBA(255, 255, 255, 0.12)
	cinemaPopoverShadowColor = s.RGBA(0, 0, 0, 0.50)

	// MyGo linear gradients follow CSS angles: 180deg points downward (At 0 = top, At 1 = bottom).
	cinemaPopoverTopSheen = ui.LinearGradient{
		Angle: 180,
		Stops: []ui.GradientStop{
			{Color: s.RGBA(255, 255, 255, 0.065), At: 0},
			{Color: s.Transparent, At: 1},
		},
	}

	// CinemaPopoverAnim provides the shared critically-damped spring lift enter (~220ms)
	// and fast clean exit (120ms EaseIn) across Speed, Volume, and Aspect popovers.
	CinemaPopoverAnim = s.Of(
		ui.Animate(&ui.Transition{
			Animation: ui.Animation{
				Spring: ui.SpringOptions{
					Duration: 220 * time.Millisecond,
					Bounce:   0,
				},
			},
			ExitDuration: 120 * time.Millisecond,
			ExitEase:     ui.EaseIn,
			Opacity:      true,
			Pose:         true,
		}),
		s.Enter(s.Opacity(0), s.Scale(0.95), s.Y(6)),
		s.Exit(s.Opacity(0), s.Scale(0.97), s.Y(4)),
	)

	// Kubai Brand Blue pill gradient (#5393FF -> #3B82F6).
	speedAccentBlue        = theme.BrandBlue
	speedAccentBlueDeep    = theme.BrandBlueDeep
	speedActiveTextBlue    = theme.BrandBlueLight
	speedPresetRestingBg   = s.RGBA(255, 255, 255, 0.07)
	speedPresetHoverBg     = s.RGBA(255, 255, 255, 0.14)
	speedPresetPressedBg   = s.RGBA(255, 255, 255, 0.19)
	speedPresetBorder      = s.RGBA(255, 255, 255, 0.13)
	speedPresetHoverBorder = s.RGBA(255, 255, 255, 0.24)
	speedPresetActiveBg    = theme.BrandBlue.Alpha(0.22)
	speedPresetActiveHover = theme.BrandBlue.Alpha(0.30)
	speedPresetActiveRim   = theme.BrandBlue.Alpha(0.55)
	speedPresetActiveRimHv = theme.BrandBlue.Alpha(0.72)

	speedBtnTransition = &ui.Transition{
		Animation: ui.Animation{Duration: 125 * time.Millisecond, Ease: ui.EaseOut},
		Colors:    true,
		Pose:      true,
	}
	speedPillGlideAnim = ui.Animation{
		Spring: ui.SpringOptions{
			Duration: 220 * time.Millisecond,
			Bounce:   0, // critically damped smooth glide
		},
	}
)

// StyleCinemaPopoverSurface applies BeePlayer's unified dark frosted glass surface,
// hairline border, soft inner top sheen, drop shadow, and spring enter/exit animation
// to a floating cinema popover panel.
func StyleCinemaPopoverSurface(panel ui.Element, radius float32, useLiquidGlass func() bool) {
	if radius <= 0 {
		radius = CinemaPopoverRadius
	}
	panel.
		Style(CinemaPopoverAnim).
		Style(s.Of(
			s.Radius(radius),
			s.BorderWidth(1),
			s.BorderColor(cinemaPopoverBorder),
			s.Shadow(s.BoxShadow{Y: 8, Blur: 26, Color: cinemaPopoverShadowColor}),
		)).
		MaterialFunc(func() ui.Material {
			return theme.SurfaceMaterial(resolveLiquidGlass(useLiquidGlass), false, cinemaPopoverGlassTint)
		}).
		Draw(func(p *ui.Painter, r ui.Rect) {
			if r.W <= 0 || r.H <= 0 {
				return
			}
			useGlass := ui.Untrack(func() bool { return resolveLiquidGlass(useLiquidGlass) })
			fill := cinemaPopoverSolidFill
			if useGlass {
				fill = cinemaPopoverGlassFill
			}
			p.Fill(r, fill, radius)

			// Soft inner top sheen + 1px inner top highlight matching macOS cinema cards.
			sheenH := min(float32(34), r.H*0.35)
			if sheenH > 2 {
				p.Clip(r, radius, func() {
					p.FillGradient(
						ui.Rect{X: r.X, Y: r.Y, W: r.W, H: sheenH},
						cinemaPopoverTopSheen,
						0,
					)
				})
			}
			p.InsetShadow(r, radius, 0, 1, 0.5, 0, cinemaPopoverInnerSheen)
		})
}

// SpeedToTrackPos maps a playback speed in [0.5, 3.0] to a normalized track position in [0, 1]
// using the 4-segment piecewise scale:
//   - [0.5, 1.0] -> [0.00, 0.25]
//   - [1.0, 1.5] -> [0.25, 0.50]
//   - [1.5, 2.0] -> [0.50, 0.75]
//   - [2.0, 3.0] -> [0.75, 1.00]
func SpeedToTrackPos(speed float64) float64 {
	if math.IsNaN(speed) || math.IsInf(speed, 0) {
		return 0.25
	}
	if speed <= 0.5 {
		return 0
	}
	if speed >= 3.0 {
		return 1
	}
	switch {
	case speed <= 1.0:
		return (speed - 0.5) / 0.5 * 0.25
	case speed <= 1.5:
		return 0.25 + (speed-1.0)/0.5*0.25
	case speed <= 2.0:
		return 0.50 + (speed-1.5)/0.5*0.25
	default:
		return 0.75 + (speed-2.0)/1.0*0.25
	}
}

// TrackPosToSpeed maps a normalized track position in [0, 1] back to a playback speed
// snapped to 0.05 increments and clamped to [0.5, 3.0].
func TrackPosToSpeed(pos float64) float64 {
	if math.IsNaN(pos) || math.IsInf(pos, 0) {
		return 1.0
	}
	pos = max(0, min(1, pos))
	var raw float64
	switch {
	case pos <= 0.25:
		raw = 0.5 + (pos/0.25)*0.5
	case pos <= 0.50:
		raw = 1.0 + ((pos-0.25)/0.25)*0.5
	case pos <= 0.75:
		raw = 1.5 + ((pos-0.50)/0.25)*0.5
	default:
		raw = 2.0 + ((pos-0.75)/0.25)*1.0
	}
	snapped := math.Round(raw/SpeedStep) * SpeedStep
	snapped = math.Round(snapped*100) / 100
	return max(SpeedMin, min(SpeedMax, snapped))
}

// TrackPosToSpeedMagnetic maps a continuous normalized pointer position in [0, 1] to:
//   - speed: applied playback speed (softly snapped to a SpeedPresets landmark when within
//     SpeedMagneticRadius = 1.5% of track width, otherwise gently snapped to 0.05x)
//   - visualPos: continuous visual pill position with a C0-smooth magnetic pull toward
//     nearby landmarks so pointer dragging feels silky and landing on 1x/1.5x is effortless
//   - snapped: true when inside a landmark's magnetic zone
func TrackPosToSpeedMagnetic(pos float64) (speed float64, visualPos float64, snapped bool) {
	if math.IsNaN(pos) || math.IsInf(pos, 0) {
		return 1.0, 0.25, true
	}
	pos = max(0, min(1, pos))

	bestDist := math.Inf(1)
	bestLM := 1.0
	bestLMPos := 0.25
	for _, lm := range SpeedPresets {
		lmPos := SpeedToTrackPos(lm)
		d := math.Abs(pos - lmPos)
		if d < bestDist {
			bestDist = d
			bestLM = lm
			bestLMPos = lmPos
		}
	}
	if bestDist <= SpeedMagneticRadius+1e-9 {
		t := min(1.0, bestDist/SpeedMagneticRadius)
		// Quadratic pull: settles smoothly at lmPos when centered and meets pos cleanly at radius boundary.
		visualPos = bestLMPos + (pos-bestLMPos)*(t*t)
		return bestLM, max(0, min(1, visualPos)), true
	}
	return TrackPosToSpeed(pos), pos, false
}

// ClampSpeed rounds and clamps a playback speed into [SpeedMin, SpeedMax].
func ClampSpeed(speed float64) float64 {
	if math.IsNaN(speed) || math.IsInf(speed, 0) {
		return 1.0
	}
	rounded := math.Round(speed*100) / 100
	return max(SpeedMin, min(SpeedMax, rounded))
}

// FormatSpeedValue formats a playback speed number without trailing ".0"
// (e.g. 1.0 -> "1", 1.5 -> "1.5", 1.25 -> "1.25", 0.5 -> "0.5").
func FormatSpeedValue(speed float64) string {
	if speed <= 0 || math.IsNaN(speed) || math.IsInf(speed, 0) {
		speed = 1.0
	}
	rounded := math.Round(speed*100) / 100
	return strconv.FormatFloat(rounded, 'f', -1, 64)
}

// SpeedWheelAccumulator turns fine trackpad scroll events and discrete mouse wheel notches
// into smooth, predictable ±0.05x / ±0.10x playback speed nudges without runaway jumps.
type SpeedWheelAccumulator struct {
	accum  float64
	lastAt time.Time
}

// Reset clears any accumulated sub-step scroll delta.
func (a *SpeedWheelAccumulator) Reset() {
	a.accum = 0
	a.lastAt = time.Time{}
}

// Apply processes one ScrollEvent against currentSpeed and returns the next clamped speed
// and whether the speed changed.
func (a *SpeedWheelAccumulator) Apply(ev ui.ScrollEvent, currentSpeed float64, now time.Time) (nextSpeed float64, changed bool) {
	cur := ClampSpeed(currentSpeed)
	if ev.Phase == ui.ScrollBegan {
		a.accum = 0
	}
	if ev.Phase == ui.ScrollEnded || ev.Phase == ui.ScrollCanceled {
		a.accum = 0
		return cur, false
	}
	// Ignore trackpad kinetic momentum tails so a gentle flick never flies to 3.0x.
	if ev.Precise && ev.Momentum {
		return cur, false
	}

	dx, dy := ev.Distance()
	delta := float64(-dy)
	if math.Abs(float64(dx)) > math.Abs(delta) {
		delta = float64(dx)
	}
	if delta == 0 || math.IsNaN(delta) || math.IsInf(delta, 0) {
		return cur, false
	}

	// Reset residual delta on direction reversal or after an idle pause between gestures.
	if (a.accum > 0 && delta < 0) || (a.accum < 0 && delta > 0) {
		a.accum = 0
	}
	if !now.IsZero() {
		if !a.lastAt.IsZero() && now.Sub(a.lastAt) > speedWheelResetIdleGap {
			a.accum = 0
		}
		a.lastAt = now
	}

	var steps int
	if ev.Precise {
		a.accum += delta
		steps = int(math.Trunc(a.accum / speedWheelPreciseThreshold))
		if steps == 0 {
			return cur, false
		}
		a.accum -= float64(steps) * speedWheelPreciseThreshold
	} else {
		if math.Abs(delta) >= 30.0 {
			steps = int(math.Round(delta / speedWheelNotchDIPs))
			if steps == 0 {
				if delta > 0 {
					steps = 1
				} else {
					steps = -1
				}
			}
			a.accum = 0
		} else {
			a.accum += delta
			steps = int(math.Trunc(a.accum / speedWheelDiscreteThreshold))
			if steps == 0 {
				return cur, false
			}
			a.accum -= float64(steps) * speedWheelDiscreteThreshold
		}
	}

	if steps > speedWheelMaxStepsPerEvent {
		steps = speedWheelMaxStepsPerEvent
	} else if steps < -speedWheelMaxStepsPerEvent {
		steps = -speedWheelMaxStepsPerEvent
	}

	stepSize := SpeedStep
	if ev.Mods&ui.Shift != 0 {
		stepSize = SpeedStep * 2 // ±0.10x with Shift
	}
	raw := cur + float64(steps)*stepSize
	snapped := math.Round(raw/SpeedStep) * SpeedStep
	next := ClampSpeed(snapped)
	if math.Abs(next-cur) < 0.001 {
		return cur, false
	}
	return next, true
}

// SpeedPopoverProps configures the floating playback speed popover card.
type SpeedPopoverProps struct {
	Speed          func() float64
	Step           func() float64
	MaxWidth       func() float32
	UseLiquidGlass func() bool
	Palette        func() theme.Palette
	OnSpeedChange  func(speed float64)
	OnHover        func(in bool)
}

// SpeedPopoverContent renders the speed adjustment popover panel contents into panel.
// Intended to be hosted inside ui.PopoverBase anchored above the OSC speed button.
func SpeedPopoverContent(panel ui.Element, props SpeedPopoverProps) {
	speedMemo := ui.NewMemo(func() float64 {
		if props.Speed != nil {
			v := props.Speed()
			if v > 0 && !math.IsNaN(v) && !math.IsInf(v, 0) {
				return ClampSpeed(v)
			}
		}
		return 1.0
	})
	getSpeed := speedMemo.Get

	getAccent := func() s.Color {
		if props.Palette != nil {
			acc := props.Palette().Accent
			if acc.A > 0 {
				return acc
			}
		}
		return speedAccentBlue
	}

	dragging := ui.NewSignal(false)
	dragSpeed := ui.NewSignal(ui.Untrack(getSpeed))
	pillPos := ui.NewAnimated(float32(SpeedToTrackPos(ui.Untrack(getSpeed))), speedPillGlideAnim)

	lastEmitted := ui.Untrack(getSpeed)
	var wheelAccum SpeedWheelAccumulator

	getDisplaySpeed := func() float64 {
		if dragging.Get() {
			return dragSpeed.Get()
		}
		return getSpeed()
	}

	// Coalesce/deduplicate OnSpeedChange so core.SetSpeed is only called when
	// the effective playback speed actually changes.
	emitSpeed := func(next float64) {
		clamped := ClampSpeed(next)
		if math.Abs(clamped-lastEmitted) < 0.001 {
			return
		}
		lastEmitted = clamped
		if props.OnSpeedChange != nil {
			props.OnSpeedChange(clamped)
		}
	}

	selectSpeedSmooth := func(next float64) {
		clamped := ClampSpeed(next)
		dragging.Set(false)
		dragSpeed.Set(clamped)
		pillPos.Set(float32(SpeedToTrackPos(clamped)))
		emitSpeed(clamped)
	}

	// Keep lastEmitted and smooth pill glide in sync with external playback speed updates.
	ui.Watch(getSpeed, func(next, _ float64) {
		if !dragging.Peek() {
			lastEmitted = next
			pillPos.Set(float32(SpeedToTrackPos(next)))
		}
	})

	resolvedWidth := func() float32 {
		w := speedPopoverWidth
		if props.MaxWidth != nil {
			if mw := props.MaxWidth(); mw > 0 && mw < w {
				w = mw
			}
		}
		return w
	}

	StyleCinemaPopoverSurface(panel, CinemaPopoverRadius, props.UseLiquidGlass)
	panel.
		Label("Speed Menu").
		Style(s.Dynamic(func() s.Attr {
			w := resolvedWidth()
			padX := speedPopoverPad
			if w < 310 {
				padX = 14
			}
			return s.Of(
				s.Width(w),
				s.MaxWidth(w),
				s.Padding(speedPopoverPad, padX),
				s.Overflow(s.Clip),
			)
		})).
		OnScroll(func(ev ui.ScrollEvent) bool {
			if dragging.Peek() {
				return true
			}
			if next, ok := wheelAccum.Apply(ev, lastEmitted, time.Now()); ok {
				selectSpeedSmooth(next)
			}
			return true
		})

	if props.OnHover != nil {
		panel.OnHover(props.OnHover)
	}

	panel.Children(func() {
		ui.Column().
			Style(s.Of(s.Width(s.Fill), s.Gap(14))).
			Children(func() {
				// 1. Header Row: Title + Range subtitle on left | Click-to-reset 1x readout on right
				ui.Row().
					Style(s.Of(
						s.Width(s.Fill),
						s.Align(s.Center),
						s.Justify(s.SpaceBetween),
						s.Gap(8),
					)).
					Children(func() {
						ui.Column().Style(s.Of(s.Grow(1), s.Shrink(1), s.MinWidth(0), s.Gap(3))).Children(func() {
							ui.Text(i18n.T("osc.speed.title")).Style(s.Of(
								s.FontSize(16),
								s.FontWeight(s.Semibold),
								s.TextColor(s.RGBA(255, 255, 255, 0.95)),
								s.SingleLine(true),
								s.Ellipsis("…"),
							))
							ui.Text("0.5x – 3x").Style(s.Of(
								s.FontSize(12.5),
								s.TextColor(s.RGBA(255, 255, 255, 0.58)),
								s.NoWrap(true),
							))
						})

						ui.ButtonBase().
							Label(i18n.T("osc.speed.resetLabel")).
							Tooltip(func() string {
								if math.Abs(getDisplaySpeed()-1.0) < 0.001 {
									return i18n.T("osc.speed.normalTooltip")
								}
								return i18n.T("osc.speed.resetTooltip")
							}).
							Style(s.Of(
								s.NoShrink(true),
								s.Cursor(s.CursorPointer),
								s.Padding(2, 8),
								s.Radius(10),
								s.Background(s.Transparent),
								s.Hover(s.Background(s.RGBA(255, 255, 255, 0.08))),
								s.Pressed(s.Scale(0.95), s.Background(s.RGBA(255, 255, 255, 0.14))),
								ui.Animate(speedBtnTransition),
							)).
							OnClick(func() {
								selectSpeedSmooth(1.0)
							}).
							Children(func() {
								ui.Row().
									Style(s.Of(s.Align(s.End), s.Gap(3))).
									Children(func() {
										ui.Text(func() string {
											return FormatSpeedValue(getDisplaySpeed())
										}).Style(s.Of(
											s.FontSize(32),
											s.FontWeight(s.Bold),
											s.FontFeatures("tnum"),
											s.TextColor(s.RGBA(255, 255, 255, 0.96)),
											s.NoWrap(true),
										))
										ui.Text("x").Style(s.Of(
											s.FontSize(17),
											s.FontWeight(s.Medium),
											s.TextColor(s.RGBA(255, 255, 255, 0.62)),
											s.Padding(0, 0, 5, 0),
											s.NoWrap(true),
										))
									})
							})
					})

				// 2. Tick-Bar Scrubber + Scale Labels group
				ui.Column().
					Style(s.Of(s.Width(s.Fill), s.Gap(6))).
					Children(func() {
						renderSpeedTickScrubber(
							func() float64 { return lastEmitted },
							getAccent,
							dragging,
							dragSpeed,
							pillPos,
							emitSpeed,
							selectSpeedSmooth,
							props.Step,
						)
						renderSpeedScaleLabels(getDisplaySpeed)
					})

				// 3. 3x3 Preset Pill Grid
				ui.Column().
					Style(s.Of(s.Width(s.Fill), s.Gap(8), s.Padding(2, 0, 0, 0))).
					Children(func() {
						for row := 0; row < 3; row++ {
							ui.Row().
								Style(s.Of(s.Width(s.Fill), s.Gap(8))).
								Children(func() {
									for col := 0; col < speedPresetGridCols; col++ {
										preset := SpeedPresets[row*speedPresetGridCols+col]
										label := FormatSpeedValue(preset) + "x"
										renderSpeedPresetPill(preset, label, getDisplaySpeed, selectSpeedSmooth)
									}
								})
						}
					})
			})
	})
}

// speedPillGeometry computes the filled pill width and the X center of its white
// vertical indicator capsule relative to the track's left edge (x = 0) so that
// interior anchor speeds (1x, 1.5x, 2x) place the white indicator squarely at
// 25%, 50%, 75%, while 0.5x rests cleanly at speedScrubberMinW and 3x fills trackW.
func speedPillGeometry(trackW, pos float32) (pillW, handleCenterX float32) {
	if trackW <= 0 {
		return 0, 0
	}
	pos = max(float32(0), min(float32(1), pos))
	handleOffset := speedScrubberHandleInset + speedScrubberHandleW/2
	minW := min(trackW, speedScrubberMinW)
	pillW = max(minW, min(trackW, trackW*pos+handleOffset))
	handleX := pillW - speedScrubberHandleInset - speedScrubberHandleW
	if handleX < 4 {
		handleX = (pillW - speedScrubberHandleW) / 2
	}
	return pillW, handleX + speedScrubberHandleW/2
}

func renderSpeedTickScrubber(
	getDisplaySpeed func() float64,
	getAccent func() s.Color,
	dragging *ui.Signal[bool],
	dragSpeed *ui.Signal[float64],
	pillPos *ui.Animated,
	emitSpeed func(float64),
	selectSpeedSmooth func(float64),
	stepSize func() float64,
) {
	hovered := ui.NewSignal(false)
	scrubberHover := ui.NewAnimated(0, ui.Animation{Duration: 150 * time.Millisecond, Ease: ui.EaseOut})
	dragGlow := ui.NewAnimated(0, ui.Animation{Duration: 140 * time.Millisecond, Ease: ui.EaseOut})

	var hoverX float32
	hasHoverX := false

	var scrubber ui.Element
	scrubber = ui.Box().
		Focusable().
		Role(ui.RoleSlider).
		Label(i18n.T("osc.speed.scrubber")).
		Style(s.Of(
			s.Width(s.Fill),
			s.Height(speedScrubberH+speedScrubberPadV*2),
			s.Cursor(s.CursorPointer),
		)).
		OnHover(func(in bool) {
			hovered.Set(in)
			if !in && !dragging.Peek() {
				scrubberHover.Set(0)
			} else if in {
				scrubberHover.Set(1)
			}
			scrubber.Repaint()
		}).
		OnPointerMove(func(x, _ float32) {
			hoverX = x
			hasHoverX = true
			if !hovered.Peek() {
				hovered.Set(true)
			}
			scrubberHover.Set(1)
			scrubber.Repaint()
		}).
		OnPointer(func(ev ui.PointerEvent) {
			bounds := scrubber.Bounds()
			if bounds.W <= 0 {
				return
			}
			updateAt := func(x float32) float64 {
				hoverX = x
				hasHoverX = true
				rawPos := float64(x) / float64(bounds.W)
				next, visualPos, _ := TrackPosToSpeedMagnetic(rawPos)
				pillPos.Jump(float32(visualPos))
				dragSpeed.Set(next)
				emitSpeed(next)
				scrubber.Repaint()
				return next
			}
			switch ev.Kind {
			case ui.PointerPress:
				if ev.Button != 0 {
					return
				}
				// Double-click on the tick bar smoothly glides speed back to 1x.
				if ev.Clicks >= 2 {
					dragGlow.Set(0)
					selectSpeedSmooth(1.0)
					scrubber.Repaint()
					return
				}
				dragging.Set(true)
				scrubberHover.Set(1)
				dragGlow.Set(1)
				updateAt(ev.X)

			case ui.PointerMove:
				if !dragging.Peek() {
					hoverX = ev.X
					hasHoverX = true
					scrubber.Repaint()
					return
				}
				updateAt(ev.X)

			case ui.PointerRelease, ui.PointerCancel:
				if !dragging.Peek() {
					return
				}
				finalSpeed := dragSpeed.Peek()
				if ev.Kind == ui.PointerRelease {
					rawPos := float64(ev.X) / float64(bounds.W)
					finalSpeed, _, _ = TrackPosToSpeedMagnetic(rawPos)
				}
				dragging.Set(false)
				dragGlow.Set(0)
				if !hovered.Peek() {
					scrubberHover.Set(0)
				}
				// Commit final speed cleanly and settle the visual pill onto the exact speed mark.
				dragSpeed.Set(finalSpeed)
				emitSpeed(finalSpeed)
				pillPos.Set(float32(SpeedToTrackPos(finalSpeed)))
				scrubber.Repaint()
			}
		}).
		OnKey(func(ev ui.KeyEvent) bool {
			cur := ui.Untrack(getDisplaySpeed)
			step := SpeedStep
			if stepSize != nil {
				step = ui.Untrack(stepSize)
			}
			switch ev.Key {
			case ui.KeyLeft, ui.KeyMinus:
				selectSpeedSmooth(cur - step)
				return true
			case ui.KeyRight, ui.KeyEqual:
				selectSpeedSmooth(cur + step)
				return true
			case ui.KeyHome:
				selectSpeedSmooth(SpeedMin)
				return true
			case ui.KeyEnd:
				selectSpeedSmooth(SpeedMax)
				return true
			}
			return false
		})

	scrubber.Draw(func(p *ui.Painter, r ui.Rect) {
		if r.W <= 0 || r.H <= 0 {
			return
		}
		hoverAmt := max(float32(0), min(float32(1), scrubberHover.Peek()))
		dragAmt := max(float32(0), min(float32(1), dragGlow.Peek()))

		trackY := r.Y + (r.H-speedScrubberH)/2

		// Compute pill rect first so ticks are strictly clipped to x > pillRightX + gap
		// and NEVER poke out above or below the pill's rounded left or right corners.
		pos := max(float32(0), min(float32(1), pillPos.Peek()))
		pillW, handleCenterRelX := speedPillGeometry(r.W, pos)
		pillRect := ui.Rect{X: r.X, Y: trackY, W: pillW, H: speedScrubberH}
		pillRightX := pillRect.X + pillRect.W

		// 1. Uniform-height rounded vertical ticks strictly to the right of the filled pill
		if speedScrubberTicks > 1 && r.W > speedScrubberTickW {
			span := r.W - speedScrubberTickW
			tickY := r.Y + (r.H-speedScrubberTickH)/2
			minVisibleX := pillRightX + speedScrubberTickGap
			for i := 0; i < speedScrubberTicks; i++ {
				tx := r.X + span*float32(i)/float32(speedScrubberTicks-1)
				if tx < minVisibleX {
					continue
				}
				prox := float32(0)
				if hasHoverX && hoverAmt > 0.001 {
					dist := (tx + speedScrubberTickW/2) - (r.X + hoverX)
					prox = float32(math.Exp(-float64(dist*dist)/(2.0*24.0*24.0))) * hoverAmt
				}
				alpha := min(float32(0.36), float32(0.16)+0.03*hoverAmt+0.16*prox)
				p.Fill(
					ui.Rect{X: tx, Y: tickY, W: speedScrubberTickW, H: speedScrubberTickH},
					s.RGBA(255, 255, 255, alpha),
					speedScrubberTickW/2,
				)
			}
		}

		// 2. Refined Kubai Brand Blue pill (clean fill, subtle shadow, zero harsh border)
		accent := ui.Untrack(getAccent)
		pillGrad := ui.LinearGradient{From: accent, To: speedAccentBlueDeep, Angle: 180}
		p.Shadow(
			pillRect,
			speedScrubberPillRadius,
			0, 2, 6+3*dragAmt, 0,
			s.RGBA(accent.R, accent.G, accent.B, 0.16+0.10*dragAmt),
		)
		p.FillGradient(pillRect, pillGrad, speedScrubberPillRadius)

		// 3. Crisp white vertical capsule indicator inset cleanly from the pill's right edge
		handleH := speedScrubberHandleH + 2.0*dragAmt
		handleRect := ui.Rect{
			X: r.X + handleCenterRelX - speedScrubberHandleW/2,
			Y: pillRect.Y + (pillRect.H-handleH)/2,
			W: speedScrubberHandleW,
			H: handleH,
		}
		p.Fill(handleRect, s.RGB(255, 255, 255), speedScrubberHandleW/2)
	})

	ui.Effect(func() {
		_ = pillPos.Get()
		_ = scrubberHover.Get()
		_ = dragGlow.Get()
		scrubber.Repaint()
	})
}

func renderSpeedScaleLabels(getDisplaySpeed func() float64) {
	// Align 0.5x flush left, 3x flush right, and center 1x / 1.5x / 2x mathematically
	// at exact 25% / 50% / 75% of the live track width so the white pill indicator
	// lands squarely above each scale mark.
	fallbackW := speedPopoverWidth - 2*speedPopoverPad - 2
	const labelBoxW = float32(44)

	row := ui.Box().Style(s.Of(s.Width(s.Fill), s.Height(18)))
	rowSize := row.Size()

	row.Children(func() {
		for i, mark := range SpeedScaleMarks {
			m := mark
			idx := i

			renderText := func() {
				ui.Text(m.Label).
					Style(s.Of(
						s.FontSize(12),
						s.FontFeatures("tnum"),
						s.NoWrap(true),
					)).
					Style(s.Dynamic(func() s.Attr {
						if math.Abs(getDisplaySpeed()-m.Speed) < 0.01 {
							return s.Of(s.TextColor(s.RGBA(255, 255, 255, 0.94)), s.FontWeight(s.Medium))
						}
						return s.TextColor(s.RGBA(255, 255, 255, 0.56))
					}))
			}

			switch idx {
			case 0:
				ui.Box().
					Label("Speed Scale " + m.Label).
					Style(s.Of(s.Position(s.Absolute), s.Top(0), s.Left(0))).
					Children(renderText)
			case len(SpeedScaleMarks) - 1:
				ui.Box().
					Label("Speed Scale " + m.Label).
					Style(s.Of(s.Position(s.Absolute), s.Top(0), s.Right(0))).
					Children(renderText)
			default:
				ui.Box().
					Label("Speed Scale " + m.Label).
					Style(s.Dynamic(func() s.Attr {
						w := rowSize.Get().Width
						if w <= 0 {
							w = fallbackW
						}
						centerX := w * float32(m.Pos)
						left := max(float32(0), min(max(float32(0), w-labelBoxW), centerX-labelBoxW/2))
						return s.Of(
							s.Position(s.Absolute),
							s.Top(0),
							s.Left(left),
							s.Width(labelBoxW),
							s.Align(s.Center),
							s.Justify(s.Center),
						)
					})).
					Children(renderText)
			}
		}
	})
}

func renderSpeedPresetPill(preset float64, label string, getDisplaySpeed func() float64, onSelect func(float64)) {
	isActive := func() bool {
		return math.Abs(getDisplaySpeed()-preset) < 0.01
	}

	ui.ButtonBase().
		Label(label).
		Style(s.Of(
			s.Grow(1),
			s.Basis(0),
			s.Height(34),
			s.Radius(17),
			s.Align(s.Center),
			s.Justify(s.Center),
			s.Cursor(s.CursorPointer),
			ui.Animate(speedBtnTransition),
		)).
		Style(s.Dynamic(func() s.Attr {
			if isActive() {
				return s.Of(
					s.Background(speedPresetActiveBg),
					s.BorderWidth(1),
					s.BorderColor(speedPresetActiveRim),
					s.Hover(s.Background(speedPresetActiveHover), s.BorderColor(speedPresetActiveRimHv)),
					s.Pressed(s.Scale(0.95), s.Background(speedPresetActiveHover)),
				)
			}
			return s.Of(
				s.Background(speedPresetRestingBg),
				s.BorderWidth(1),
				s.BorderColor(speedPresetBorder),
				s.Hover(s.Background(speedPresetHoverBg), s.BorderColor(speedPresetHoverBorder)),
				s.Pressed(s.Scale(0.95), s.Background(speedPresetPressedBg)),
			)
		})).
		OnClick(func() {
			onSelect(preset)
		}).
		Children(func() {
			ui.Text(label).Style(s.Dynamic(func() s.Attr {
				if isActive() {
					return s.Of(
						s.FontSize(13.5),
						s.FontWeight(s.Bold),
						s.FontFeatures("tnum"),
						s.TextColor(speedActiveTextBlue),
						s.NoWrap(true),
					)
				}
				return s.Of(
					s.FontSize(13.5),
					s.FontWeight(s.Semibold),
					s.FontFeatures("tnum"),
					s.TextColor(s.RGBA(255, 255, 255, 0.92)),
					s.NoWrap(true),
				)
			}))
		})
}
