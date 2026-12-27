package components

import (
	"fmt"
	"math"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/ui/theme"
)

// VolumeControlProps configures the mute button + volume slider group.
type VolumeControlProps struct {
	Volume           func() float64
	MaxVolume        func() float64
	Muted            func() bool
	DisableScrolling func() bool
	Compact          func() bool
	Palette          func() theme.Palette
	SliderWidth      float32

	OnToggleMute   func()
	OnVolumeChange func(volume float64)
}

// VolumeIconName selects IINA's volume icon based on volume level and mute state.
func VolumeIconName(volume float64, muted bool) string {
	if muted || volume <= 0 {
		return "volume-mute"
	}
	if volume < 50 {
		return "volume-low"
	}
	return "volume"
}

// ClampVolume clamps volume into [0, maxVol] where maxVol is clamped to [100, 1000].
func ClampVolume(volume, maxVol float64) float64 {
	if maxVol < 100 {
		maxVol = 100
	}
	if maxVol > 1000 {
		maxVol = 1000
	}
	if math.IsNaN(volume) || volume < 0 {
		return 0
	}
	if volume > maxVol {
		return maxVol
	}
	return volume
}

// VolumeControl renders IINA's mute toggle button paired with a smooth volume slider
// supporting boosted maxVolume up to 1000% (with a subtle 100% marker when > 100%).
func VolumeControl(props VolumeControlProps) ui.Element {
	getVol := func() float64 {
		if props.Volume != nil {
			return props.Volume()
		}
		return 100
	}
	getMax := func() float64 {
		if props.MaxVolume != nil {
			v := props.MaxVolume()
			if v >= 100 {
				return min(1000, v)
			}
		}
		return 100
	}
	getMuted := func() bool {
		if props.Muted != nil {
			return props.Muted()
		}
		return false
	}

	sliderVal := ui.NewSignal(ui.Untrack(func() float64 {
		return ClampVolume(getVol(), getMax())
	}))
	dragging := ui.NewSignal(false)

	// Keep slider synced with external volume changes when not actively dragging.
	ui.Watch(func() float64 {
		return ClampVolume(getVol(), getMax())
	}, func(v, _ float64) {
		if !dragging.Peek() && math.Abs(sliderVal.Peek()-v) > 0.01 {
			sliderVal.Set(v)
		}
	})

	sliderW := props.SliderWidth
	if sliderW <= 0 {
		sliderW = 70
	}

	return ui.Row().
		Style(s.Of(
			s.Direction(s.Horizontal),
			s.Align(s.Center),
			s.Gap(4),
		)).
		Children(func() {
			IconButton(IconButtonOptions{
				Label: i18n.T("osc.toggleMute"),
				TooltipFunc: func() string {
					if getMuted() {
						return i18n.T("osc.unmute")
					}
					return i18n.Tf("osc.muteWithVol", map[string]any{"volume": fmt.Sprintf("%.0f", getVol())})
				},
				IconFunc: func() *ui.SVG {
					return theme.Icon(VolumeIconName(getVol(), getMuted()))
				},
				SizeFunc: func() float32 {
					if props.Compact != nil && props.Compact() {
						return 18
					}
					return 20
				},
				IconSizeFunc: func() float32 {
					if props.Compact != nil && props.Compact() {
						return 14
					}
					return 16
				},
				Borderless: true,
				Palette:    props.Palette,
				HitSlop:    3,
				OnClick:    props.OnToggleMute,
			})

			var track ui.Element
			track = ui.SliderBase(sliderVal, 0.0, getMax).
				Label(i18n.T("osc.volume")).
				Style(s.Of(
					s.Width(sliderW),
					s.MinWidth(min(sliderW, float32(36))),
					s.Shrink(1),
					s.Height(18),
					s.Cursor(s.CursorPointer),
				)).
				OnPointer(func(ev ui.PointerEvent) {
					switch ev.Kind {
					case ui.PointerPress:
						if ev.Button == 0 {
							dragging.Set(true)
						}
					case ui.PointerRelease, ui.PointerCancel:
						dragging.Set(false)
					}
				}).
				OnScroll(func(ev ui.ScrollEvent) bool {
					if props.DisableScrolling != nil && props.DisableScrolling() {
						return true
					}
					_, dy := ev.Distance()
					maxV := getMax()
					next := ClampVolume(getVol()-float64(dy)*0.15, maxV)
					sliderVal.Set(next)
					if props.OnVolumeChange != nil {
						props.OnVolumeChange(next)
					}
					return true
				})

			// Watch user-driven slider changes and forward to OnVolumeChange.
			ui.Watch(sliderVal.Get, func(next, _ float64) {
				if props.OnVolumeChange != nil {
					cur := ui.Untrack(func() float64 { return ClampVolume(getVol(), getMax()) })
					if dragging.Peek() || math.Abs(next-cur) > 0.5 {
						props.OnVolumeChange(ClampVolume(next, ui.Untrack(getMax)))
					}
				}
			})

			track.Draw(func(p *ui.Painter, r ui.Rect) {
				if r.W <= 0 || r.H <= 0 {
					return
				}
				pal := ui.Untrack(func() theme.Palette { return resolvePalette(props.Palette) })
				dark := isDarkPalette(pal)
				maxV := ui.Untrack(getMax)
				muted := ui.Untrack(getMuted)
				vol := sliderVal.Peek()
				if muted {
					vol = 0
				}
				ratio := float32(max(0, min(1, vol/max(1, maxV))))

				const (
					barH  = float32(3.0)
					knobW = float32(14.0)
					knobH = float32(9.0)
				)
				barY := r.Y + (r.H-barH)/2
				barRadius := barH / 2

				unfilledCol := s.RGBA(255, 255, 255, 0.25)
				filledCol := s.RGBA(255, 255, 255, 0.78)
				if !dark {
					unfilledCol = s.RGBA(0, 0, 0, 0.20)
					filledCol = s.RGBA(0, 0, 0, 0.70)
				}
				if vol > 100 && !muted {
					filledCol = pal.Accent
				}

				usable := max(0, r.W-knobW)
				knobX := r.X + ratio*usable
				knobCenterX := knobX + knobW/2
				fillW := max(0, min(r.W, knobCenterX-r.X))

				// Crisp 3px track with optional 2px unity gap at 100% when maxVolume > 100
				if maxV > 100 {
					unityX := r.X + r.W*float32(100.0/maxV)
					gapHalf := float32(1.0)
					leftEnd := max(r.X, unityX-gapHalf)
					rightStart := min(r.X+r.W, unityX+gapHalf)
					if leftEnd > r.X {
						p.Fill(ui.Rect{X: r.X, Y: barY, W: leftEnd - r.X, H: barH}, unfilledCol, barRadius)
					}
					if rightStart < r.X+r.W {
						p.Fill(ui.Rect{X: rightStart, Y: barY, W: (r.X + r.W) - rightStart, H: barH}, unfilledCol, barRadius)
					}
					if fillW > 0 {
						fLeft := min(fillW, leftEnd-r.X)
						if fLeft > 0 {
							p.Fill(ui.Rect{X: r.X, Y: barY, W: fLeft, H: barH}, filledCol, barRadius)
						}
						if r.X+fillW > rightStart {
							p.Fill(ui.Rect{X: rightStart, Y: barY, W: (r.X + fillW) - rightStart, H: barH}, filledCol, barRadius)
						}
					}
				} else {
					p.Fill(ui.Rect{X: r.X, Y: barY, W: r.W, H: barH}, unfilledCol, barRadius)
					if fillW > 0 {
						p.Fill(ui.Rect{X: r.X, Y: barY, W: fillW, H: barH}, filledCol, barRadius)
					}
				}

				// Authentic IINA / macOS 26 white horizontal capsule knob (14x9)
				knobRect := ui.Rect{X: knobX, Y: r.Y + (r.H-knobH)/2, W: knobW, H: knobH}
				p.Shadow(knobRect, knobH/2, 0, 0.5, 2.5, 0, s.RGBA(0, 0, 0, 0.30))
				p.Fill(knobRect, s.RGB(255, 255, 255), knobH/2)
			})

			ui.Effect(func() {
				_ = sliderVal.Get()
				_ = getMax()
				_ = getMuted()
				if props.Palette != nil {
					_ = props.Palette()
				}
				track.Repaint()
			})
		})
}
