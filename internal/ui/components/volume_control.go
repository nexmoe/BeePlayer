package components

import (
	"fmt"
	"math"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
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
		sliderW = 72
	}

	return ui.Row().
		BaseStyle(s.Of(s.Align(s.Center), s.Gap(4))).
		Children(func() {
			IconButton(IconButtonOptions{
				Label: "Toggle Mute",
				TooltipFunc: func() string {
					if getMuted() {
						return "Unmute"
					}
					return fmt.Sprintf("Mute (%.0f%%)", getVol())
				},
				IconFunc: func() *ui.SVG {
					return theme.Icon(VolumeIconName(getVol(), getMuted()))
				},
				SizeFunc: func() float32 {
					if props.Compact != nil && props.Compact() {
						return 22
					}
					return 26
				},
				IconSizeFunc: func() float32 {
					if props.Compact != nil && props.Compact() {
						return 14
					}
					return 16
				},
				ActiveFunc: getMuted,
				Palette:    props.Palette,
				HitSlop:    3,
				OnClick:    props.OnToggleMute,
			})

			var track ui.Element
			track = ui.SliderBase(sliderVal, 0.0, getMax).
				Label("Volume").
				Style(s.Of(
					s.Width(sliderW),
					s.Height(20),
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
				maxV := ui.Untrack(getMax)
				muted := ui.Untrack(getMuted)
				vol := sliderVal.Peek()
				if muted {
					vol = 0
				}
				ratio := float32(max(0, min(1, vol/max(1, maxV))))

				const (
					barH  = float32(3.5)
					knobD = float32(11)
				)
				barY := r.Y + (r.H-barH)/2
				barRect := ui.Rect{X: r.X, Y: barY, W: r.W, H: barH}
				p.Fill(barRect, pal.SliderTrack, barH/2)

				// 100% unity marker when maxVolume > 100
				if maxV > 100 {
					unityX := r.X + r.W*float32(100.0/maxV)
					p.Fill(ui.Rect{X: unityX - 0.75, Y: barY - 2, W: 1.5, H: barH + 4}, pal.TextMuted, 0.5)
				}

				usable := max(0, r.W-knobD)
				knobX := r.X + ratio*usable
				fillW := knobX - r.X + knobD/2
				fillColor := pal.SliderFill
				if vol > 100 && !muted {
					fillColor = pal.Accent
				}
				p.Fill(ui.Rect{X: r.X, Y: barY, W: min(r.W, fillW), H: barH}, fillColor, barH/2)

				knobRect := ui.Rect{X: knobX, Y: r.Y + (r.H-knobD)/2, W: knobD, H: knobD}
				if !p.Theme().Dark {
					p.Shadow(knobRect, knobD/2, 0, 0.5, 2, 0, s.RGBA(0, 0, 0, 0.3))
				}
				p.Fill(knobRect, pal.SliderFill, knobD/2)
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
