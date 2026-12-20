package components

import (
	"math"
	"strconv"
	"time"

	"github.com/egoist/mygo/plugins/glass"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/ui/theme"
)

const (
	SpeedMin  = 0.5
	SpeedMax  = 3.0
	SpeedStep = 0.05

	speedPopoverWidth   = float32(332)
	speedPopoverPad     = float32(20)
	speedPopoverRadius  = float32(22)
	speedScrubberH      = float32(40)
	speedScrubberPadV   = float32(4)
	speedScrubberTicks  = 40
	speedScrubberMinW   = float32(28)
	speedPresetGridCols = 3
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
	speedAccentViolet    = s.RGB(139, 123, 255) // #8B7BFF
	speedPillGradient    = ui.LinearGradient{From: s.RGB(146, 134, 255), To: s.RGB(128, 112, 255), Angle: 90}
	speedBtnTransition   = &ui.Transition{Animation: ui.Animation{Duration: 130 * time.Millisecond, Ease: ui.EaseOut}, Colors: true, Pose: true}
	speedPresetBorder    = s.RGBA(255, 255, 255, 0.15)
	speedPresetHoverRim  = s.RGBA(255, 255, 255, 0.28)
	speedPresetActiveRim = s.RGBA(139, 123, 255, 0.36)
	speedPillGlideAnim   = ui.Animation{Spring: ui.SpringOptions{Duration: 280 * time.Millisecond, Bounce: 0.08}}
	speedPopoverAnim     = s.Of(
		ui.Animate(&ui.Transition{
			Animation:    ui.Animation{Spring: ui.SpringOptions{Duration: 260 * time.Millisecond, Bounce: 0.12}},
			ExitDuration: 140 * time.Millisecond,
			ExitEase:     ui.EaseIn,
			Opacity:      true,
			Pose:         true,
			Flip:         true,
		}),
		s.Enter(s.Opacity(0), s.Scale(0.94), s.Y(8)),
		s.Exit(s.Opacity(0), s.Scale(0.96), s.Y(4)),
	)
)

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

// FormatSpeedValue formats a playback speed number without trailing ".0"
// (e.g. 1.0 -> "1", 1.5 -> "1.5", 1.25 -> "1.25", 0.5 -> "0.5").
func FormatSpeedValue(speed float64) string {
	if speed <= 0 || math.IsNaN(speed) || math.IsInf(speed, 0) {
		speed = 1.0
	}
	rounded := math.Round(speed*100) / 100
	return strconv.FormatFloat(rounded, 'f', -1, 64)
}

// SpeedPopoverProps configures the floating playback speed popover card.
type SpeedPopoverProps struct {
	Speed          func() float64
	UseLiquidGlass func() bool
	Palette        func() theme.Palette
	OnSpeedChange  func(speed float64)
	OnHover        func(in bool)
}

// SpeedPopoverContent renders the speed adjustment popover panel contents into panel.
// Intended to be hosted inside ui.PopoverBase anchored above the OSC speed button.
func SpeedPopoverContent(panel ui.Element, props SpeedPopoverProps) {
	getSpeed := func() float64 {
		if props.Speed != nil {
			v := props.Speed()
			if v > 0 && !math.IsNaN(v) && !math.IsInf(v, 0) {
				return v
			}
		}
		return 1.0
	}

	applySpeed := func(next float64) {
		clamped := max(SpeedMin, min(SpeedMax, math.Round(next*100)/100))
		if props.OnSpeedChange != nil {
			props.OnSpeedChange(clamped)
		}
	}

	panel.
		Label("Speed Menu").
		Style(speedPopoverAnim).
		Style(s.Of(
			s.Width(speedPopoverWidth),
			s.Padding(speedPopoverPad),
			s.Radius(speedPopoverRadius),
			s.BorderWidth(1),
			s.BorderColor(s.RGBA(255, 255, 255, 0.12)),
			s.Shadow(s.BoxShadow{Y: 10, Blur: 28, Color: s.RGBA(0, 0, 0, 0.55)}),
		)).
		MaterialFunc(func() ui.Material {
			if resolveLiquidGlass(props.UseLiquidGlass) {
				return glass.Glass{
					Style:   glass.Regular,
					Tint:    s.RGBA(22, 22, 24, 0.72),
					Clarity: 0.12,
				}
			}
			return glass.Blur{Radius: 22}
		}).
		Draw(func(p *ui.Painter, r ui.Rect) {
			if ui.Untrack(func() bool { return resolveLiquidGlass(props.UseLiquidGlass) }) {
				p.Fill(r, s.RGBA(20, 20, 22, 0.62), speedPopoverRadius)
				return
			}
			p.Fill(r, s.RGBA(22, 22, 24, 0.92), speedPopoverRadius)
		})

	if props.OnHover != nil {
		panel.OnHover(props.OnHover)
	}

	panel.Children(func() {
		ui.Column().
			Style(s.Of(s.Width(s.Fill), s.Gap(14))).
			Children(func() {
				// 1. Header Row: Title + Range subtitle on left | Large numeric readout + "x" on right
				ui.Row().
					Style(s.Of(
						s.Width(s.Fill),
						s.Align(s.Center),
						s.Justify(s.SpaceBetween),
					)).
					Children(func() {
						ui.Column().Style(s.Of(s.Gap(3))).Children(func() {
							ui.Text("速度").Style(s.Of(
								s.FontSize(17),
								s.FontWeight(s.Semibold),
								s.TextColor(s.RGB(255, 255, 255)),
								s.NoWrap(true),
							))
							ui.Text("0.5x – 3x").Style(s.Of(
								s.FontSize(13),
								s.TextColor(s.RGBA(255, 255, 255, 0.62)),
								s.NoWrap(true),
							))
						})

						ui.Row().
							Style(s.Of(s.Align(s.End), s.Gap(4))).
							Children(func() {
								ui.Text(func() string {
									return FormatSpeedValue(getSpeed())
								}).Style(s.Of(
									s.FontSize(34),
									s.FontWeight(s.Bold),
									s.FontFeatures("tnum"),
									s.TextColor(s.RGB(255, 255, 255)),
									s.NoWrap(true),
								))
								ui.Text("x").Style(s.Of(
									s.FontSize(18),
									s.FontWeight(s.Medium),
									s.TextColor(s.RGBA(255, 255, 255, 0.65)),
									s.Padding(0, 0, 5, 0),
									s.NoWrap(true),
								))
							})
					})

				// 2. Scrubber + Scale Labels group
				ui.Column().
					Style(s.Of(s.Width(s.Fill), s.Gap(6))).
					Children(func() {
						renderSpeedTickScrubber(getSpeed, applySpeed)
						renderSpeedScaleLabels()
					})

				// 3. 3x3 Preset Pill Grid
				ui.Column().
					Style(s.Of(s.Width(s.Fill), s.Gap(10), s.Padding(4, 0, 0, 0))).
					Children(func() {
						for row := 0; row < 3; row++ {
							ui.Row().
								Style(s.Of(s.Width(s.Fill), s.Gap(10))).
								Children(func() {
									for col := 0; col < speedPresetGridCols; col++ {
										preset := SpeedPresets[row*speedPresetGridCols+col]
										label := FormatSpeedValue(preset) + "x"
										renderSpeedPresetPill(preset, label, getSpeed, applySpeed)
									}
								})
						}
					})
			})
	})
}

func renderSpeedTickScrubber(getSpeed func() float64, onChange func(float64)) {
	hovered := ui.NewSignal(false)
	dragging := ui.NewSignal(false)
	pillPos := ui.NewAnimated(float32(SpeedToTrackPos(ui.Untrack(getSpeed))), speedPillGlideAnim)
	scrubberHover := ui.NewAnimated(0, ui.Animation{Duration: 140 * time.Millisecond, Ease: ui.EaseOut})

	// Smoothly glide the violet pill when speed changes via preset pills, scroll, or keyboard.
	// Direct pointer drags call pillPos.Jump for zero-latency tracking.
	ui.Watch(getSpeed, func(next, _ float64) {
		if !dragging.Peek() {
			pillPos.Set(float32(SpeedToTrackPos(next)))
		}
	})

	var scrubber ui.Element
	scrubber = ui.Box().
		Focusable().
		Role(ui.RoleSlider).
		Label("Playback Speed Scrubber").
		Style(s.Of(
			s.Width(s.Fill),
			s.Height(speedScrubberH+speedScrubberPadV*2),
			s.Cursor(s.CursorPointer),
		)).
		OnHover(func(in bool) {
			hovered.Set(in)
			if in || dragging.Peek() {
				scrubberHover.Set(1)
			} else {
				scrubberHover.Set(0)
			}
		}).
		OnPointer(func(ev ui.PointerEvent) {
			bounds := scrubber.Bounds()
			if bounds.W <= 0 {
				return
			}
			updateAt := func(x float32) {
				pos := float64(x) / float64(bounds.W)
				next := TrackPosToSpeed(pos)
				pillPos.Jump(float32(SpeedToTrackPos(next)))
				onChange(next)
				scrubber.Repaint()
			}
			switch ev.Kind {
			case ui.PointerPress:
				if ev.Button != 0 {
					return
				}
				dragging.Set(true)
				scrubberHover.Set(1)
				updateAt(ev.X)
			case ui.PointerMove:
				if !dragging.Peek() {
					return
				}
				updateAt(ev.X)
			case ui.PointerRelease, ui.PointerCancel:
				if !dragging.Peek() {
					return
				}
				dragging.Set(false)
				if !hovered.Peek() {
					scrubberHover.Set(0)
				}
				scrubber.Repaint()
			}
		}).
		OnScroll(func(ev ui.ScrollEvent) bool {
			dx, dy := ev.Distance()
			delta := float64(-dy)
			if math.Abs(float64(dx)) > math.Abs(delta) {
				delta = float64(dx)
			}
			if delta == 0 {
				return false
			}
			step := SpeedStep
			if delta < 0 {
				step = -SpeedStep
			}
			cur := getSpeed()
			next := math.Round((cur+step)/SpeedStep) * SpeedStep
			onChange(next)
			return true
		}).
		OnKey(func(ev ui.KeyEvent) bool {
			cur := getSpeed()
			switch ev.Key {
			case ui.KeyLeft:
				onChange(cur - SpeedStep)
				return true
			case ui.KeyRight:
				onChange(cur + SpeedStep)
				return true
			case ui.KeyHome:
				onChange(SpeedMin)
				return true
			case ui.KeyEnd:
				onChange(SpeedMax)
				return true
			}
			return false
		})

	scrubber.Draw(func(p *ui.Painter, r ui.Rect) {
		if r.W <= 0 || r.H <= 0 {
			return
		}
		glowBoost := max(0, min(1, scrubberHover.Peek()))

		trackY := r.Y + (r.H-speedScrubberH)/2
		const (
			tickW = float32(3.0)
			tickH = float32(36.0)
		)
		tickY := r.Y + (r.H-tickH)/2
		tickColor := s.RGBA(255, 255, 255, 0.16+0.04*glowBoost)

		// 1. Evenly spaced vertical rounded tick bars across the full track width
		if speedScrubberTicks > 1 && r.W > tickW {
			span := r.W - tickW
			for i := 0; i < speedScrubberTicks; i++ {
				tx := r.X + span*float32(i)/float32(speedScrubberTicks-1)
				p.Fill(ui.Rect{X: tx, Y: tickY, W: tickW, H: tickH}, tickColor, tickW/2)
			}
		}

		// 2. Glowing vibrant periwinkle/violet pill smoothly gliding from left edge to current speed position
		pos := max(float32(0), min(float32(1), pillPos.Peek()))
		pillW := max(speedScrubberMinW, min(r.W, r.W*pos))
		pillRect := ui.Rect{X: r.X, Y: trackY, W: pillW, H: speedScrubberH}
		const pillRadius = float32(12)

		p.Shadow(pillRect, pillRadius, 0, 4, 16+4*glowBoost, 0, s.RGBA(134, 120, 255, 0.48+0.12*glowBoost))
		p.Shadow(pillRect, pillRadius, 0, 0, 6+2*glowBoost, 0, s.RGBA(139, 123, 255, 0.28+0.10*glowBoost))
		p.FillGradient(pillRect, speedPillGradient, pillRadius)

		// 3. Crisp vertical white capsule handle inset ~10px from the pill's right edge
		const (
			handleW     = float32(3.0)
			handleH     = float32(16.0)
			handleInset = float32(10.0)
		)
		handleX := pillRect.X + pillRect.W - handleInset - handleW
		if handleX < pillRect.X+4 {
			handleX = pillRect.X + (pillRect.W-handleW)/2
		}
		handleRect := ui.Rect{
			X: handleX,
			Y: pillRect.Y + (pillRect.H-handleH)/2,
			W: handleW,
			H: handleH,
		}
		p.Fill(handleRect, s.RGB(255, 255, 255), handleW/2)
	})

	ui.Effect(func() {
		_ = pillPos.Get()
		_ = scrubberHover.Get()
		scrubber.Repaint()
	})
}

func renderSpeedScaleLabels() {
	// Inner content width is speedPopoverWidth - 2*speedPopoverPad = 292px.
	// Place the 5 scale labels aligned directly to 0%, 25%, 50%, 75%, 100%.
	innerW := speedPopoverWidth - 2*speedPopoverPad
	ui.Box().
		Style(s.Of(s.Width(s.Fill), s.Height(18))).
		Children(func() {
			for i, mark := range SpeedScaleMarks {
				attrs := []s.Attr{
					s.Position(s.Absolute),
					s.Top(0),
					s.FontSize(12.5),
					s.FontFeatures("tnum"),
					s.TextColor(s.RGBA(255, 255, 255, 0.65)),
					s.NoWrap(true),
				}
				switch i {
				case 0:
					attrs = append(attrs, s.Left(0))
				case len(SpeedScaleMarks) - 1:
					attrs = append(attrs, s.Right(0))
				default:
					centerX := innerW * float32(mark.Pos)
					estHalfW := float32(len(mark.Label)) * 3.5
					attrs = append(attrs, s.Left(max(0, centerX-estHalfW)))
				}
				ui.Text(mark.Label).Style(s.Of(attrs...))
			}
		})
}

func renderSpeedPresetPill(preset float64, label string, getSpeed func() float64, onSelect func(float64)) {
	isActive := func() bool {
		return math.Abs(getSpeed()-preset) < 0.01
	}

	ui.ButtonBase().
		Label(label).
		Style(s.Of(
			s.Grow(1),
			s.Basis(0),
			s.Height(36),
			s.Radius(18),
			s.Align(s.Center),
			s.Justify(s.Center),
			s.Cursor(s.CursorPointer),
			s.Hover(s.Background(s.RGBA(255, 255, 255, 0.11)), s.BorderColor(speedPresetHoverRim)),
			s.Pressed(s.Scale(0.96), s.Background(s.RGBA(255, 255, 255, 0.16))),
			ui.Animate(speedBtnTransition),
		)).
		Style(s.Dynamic(func() s.Attr {
			bg := s.RGBA(255, 255, 255, 0.05)
			border := speedPresetBorder
			if isActive() {
				bg = s.RGBA(139, 123, 255, 0.09)
				border = speedPresetActiveRim
			}
			return s.Of(
				s.Background(bg),
				s.BorderWidth(1),
				s.BorderColor(border),
			)
		})).
		OnClick(func() {
			onSelect(preset)
		}).
		Children(func() {
			ui.Text(label).Style(s.Dynamic(func() s.Attr {
				col := s.RGB(255, 255, 255)
				if isActive() {
					col = speedAccentViolet
				}
				return s.Of(
					s.FontSize(14),
					s.FontWeight(s.Semibold),
					s.FontFeatures("tnum"),
					s.TextColor(col),
					s.NoWrap(true),
				)
			}))
		})
}
