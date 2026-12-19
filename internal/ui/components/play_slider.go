package components

import (
	"math"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/ui/theme"
)

// SliderDragTarget identifies which interactive handle on PlaySlider is being dragged.
type SliderDragTarget uint8

const (
	SliderDragNone SliderDragTarget = iota
	SliderDragPlay
	SliderDragLoopA
	SliderDragLoopB
)

// PlaySliderProps configures the IINA-faithful timeline progress slider.
type PlaySliderProps struct {
	Position         func() float64
	Duration         func() float64
	Buffered         func() float64
	Chapters         func() []model.Chapter
	ShowChapters     func() bool
	LoopStatus       func() model.LoopStatus
	ABLoopA          func() float64
	ABLoopB          func() float64
	ExactSeek        func() bool
	DisableScrolling func() bool
	Compact          func() bool
	Palette          func() theme.Palette

	OnSeek        func(sec float64, exact bool)
	OnScrubStart  func()
	OnScrubEnd    func()
	OnLoopAChange func(sec float64)
	OnLoopBChange func(sec float64)
	OnHover       func(sec float64, relX float32)
	OnHoverExit   func()
	OnScroll      func(ev ui.ScrollEvent) bool
}

const (
	playSliderKnobW      = 3.0
	playSliderKnobHoverW = 4.0
	playSliderKnobH      = 15.0
	playSliderKnobHoverH = 16.0
	playSliderLoopHFrac  = 0.75
	playSliderBarH       = 3.0
	playSliderHitMargin  = 7.0
)

// SliderValueAtX maps a local X coordinate in [0, width] to a timestamp in [0, duration].
func SliderValueAtX(x, width, duration float64) float64 {
	if width <= 0 || duration <= 0 || math.IsNaN(x) || math.IsNaN(duration) {
		return 0
	}
	usable := width - playSliderKnobW
	if usable <= 0 {
		usable = width
	}
	ratio := (x - playSliderKnobW/2) / usable
	ratio = max(0, min(1, ratio))
	return ratio * duration
}

// SliderXForValue maps a timestamp in [0, duration] to its center X coordinate within [0, width].
func SliderXForValue(sec, duration, width float64) float64 {
	if width <= 0 || duration <= 0 || math.IsNaN(sec) || math.IsNaN(duration) {
		return playSliderKnobW / 2
	}
	ratio := max(0, min(1, sec/duration))
	usable := max(0, width-playSliderKnobW)
	return playSliderKnobW/2 + ratio*usable
}

// ChapterAtTime returns the chapter active at sec (if any).
func ChapterAtTime(chapters []model.Chapter, sec float64) (model.Chapter, bool) {
	if len(chapters) == 0 || math.IsNaN(sec) {
		return model.Chapter{}, false
	}
	var current model.Chapter
	found := false
	for _, ch := range chapters {
		if ch.Time <= sec+0.001 {
			if !found || ch.Time >= current.Time {
				current = ch
				found = true
			}
		}
	}
	return current, found
}

// HitTestSliderKnob mirrors IINA's PlaySliderLoopKnob priority order when knobs overlap:
// 1. Primary play knob
// 2. Loop B knob (when LoopBSet)
// 3. Loop A knob (when LoopASet or LoopBSet)
// Otherwise defaults to SliderDragPlay (track click-to-seek).
func HitTestSliderKnob(x, width, duration, pos, loopA, loopB float64, loopStatus model.LoopStatus) SliderDragTarget {
	if width <= 0 || duration <= 0 {
		return SliderDragPlay
	}
	playX := SliderXForValue(pos, duration, width)
	if math.Abs(x-playX) <= playSliderHitMargin {
		return SliderDragPlay
	}
	if loopStatus == model.LoopBSet {
		bX := SliderXForValue(loopB, duration, width)
		if math.Abs(x-bX) <= playSliderHitMargin {
			return SliderDragLoopB
		}
	}
	if loopStatus == model.LoopASet || loopStatus == model.LoopBSet {
		aX := SliderXForValue(loopA, duration, width)
		if math.Abs(x-aX) <= playSliderHitMargin {
			return SliderDragLoopA
		}
	}
	return SliderDragPlay
}

// PlaySlider renders an IINA-faithful playback timeline with buffered range,
// chapter tick markers, draggable A-B loop knobs + highlighted segment, hover
// preview callbacks, and smooth hover-expanded knob.
func PlaySlider(props PlaySliderProps) ui.Element {
	hovered := ui.NewSignal(false)
	dragging := ui.NewSignal(SliderDragNone)
	dragValue := ui.NewSignal(0.0)
	hoverScale := ui.NewAnimated(0, ui.Animation{Duration: 120 * time.Millisecond, Ease: ui.EaseOut})

	getPos := func() float64 {
		if props.Position != nil {
			return max(0, props.Position())
		}
		return 0
	}
	getDur := func() float64 {
		if props.Duration != nil {
			return max(0, props.Duration())
		}
		return 0
	}
	getBuf := func() float64 {
		if props.Buffered != nil {
			return max(0, props.Buffered())
		}
		return 0
	}
	getLoopStatus := func() model.LoopStatus {
		if props.LoopStatus != nil {
			return props.LoopStatus()
		}
		return model.LoopCleared
	}
	getLoopA := func() float64 {
		if props.ABLoopA != nil {
			return max(0, props.ABLoopA())
		}
		return 0
	}
	getLoopB := func() float64 {
		if props.ABLoopB != nil {
			return max(0, props.ABLoopB())
		}
		return 0
	}
	getExact := func() bool {
		if props.ExactSeek != nil {
			return props.ExactSeek()
		}
		return false
	}

	var el ui.Element
	el = ui.Box().
		Focusable().
		Role(ui.RoleSlider).
		Label("Playback Position").
		Style(s.Of(
			s.Grow(1),
			s.MinWidth(80),
			s.Cursor(s.CursorPointer),
		)).
		Style(s.Dynamic(func() s.Attr {
			h := float32(20)
			if props.Compact != nil && props.Compact() {
				h = 18
			}
			return s.Height(h)
		})).
		OnHover(func(in bool) {
			hovered.Set(in)
			if in || dragging.Peek() != SliderDragNone {
				hoverScale.Set(1)
			} else {
				hoverScale.Set(0)
			}
			if !in && props.OnHoverExit != nil {
				props.OnHoverExit()
			}
			el.Repaint()
		}).
		OnPointerMove(func(x, _ float32) {
			bounds := el.Bounds()
			dur := getDur()
			if bounds.W <= 0 || dur <= 0 {
				return
			}
			sec := SliderValueAtX(float64(x), float64(bounds.W), dur)
			if props.OnHover != nil {
				props.OnHover(sec, x)
			}
		}).
		OnPointer(func(ev ui.PointerEvent) {
			bounds := el.Bounds()
			dur := getDur()
			w := float64(bounds.W)
			switch ev.Kind {
			case ui.PointerPress:
				if ev.Button != 0 || dur <= 0 || w <= 0 {
					return
				}
				target := HitTestSliderKnob(
					float64(ev.X), w, dur,
					getPos(), getLoopA(), getLoopB(), getLoopStatus(),
				)
				dragging.Set(target)
				hoverScale.Set(1)
				sec := SliderValueAtX(float64(ev.X), w, dur)
				dragValue.Set(sec)
				if target == SliderDragPlay {
					if props.OnScrubStart != nil {
						props.OnScrubStart()
					}
					if props.OnSeek != nil {
						props.OnSeek(sec, getExact())
					}
				} else if target == SliderDragLoopA && props.OnLoopAChange != nil {
					props.OnLoopAChange(sec)
				} else if target == SliderDragLoopB && props.OnLoopBChange != nil {
					props.OnLoopBChange(sec)
				}
				el.Repaint()

			case ui.PointerMove:
				target := dragging.Peek()
				if target == SliderDragNone || dur <= 0 || w <= 0 {
					return
				}
				sec := SliderValueAtX(float64(ev.X), w, dur)
				dragValue.Set(sec)
				switch target {
				case SliderDragPlay:
					if props.OnSeek != nil {
						props.OnSeek(sec, getExact())
					}
				case SliderDragLoopA:
					if props.OnLoopAChange != nil {
						props.OnLoopAChange(sec)
					}
				case SliderDragLoopB:
					if props.OnLoopBChange != nil {
						props.OnLoopBChange(sec)
					}
				}
				el.Repaint()

			case ui.PointerRelease, ui.PointerCancel:
				target := dragging.Peek()
				if target == SliderDragNone {
					return
				}
				dragging.Set(SliderDragNone)
				if !hovered.Peek() {
					hoverScale.Set(0)
				}
				if target == SliderDragPlay && props.OnScrubEnd != nil {
					props.OnScrubEnd()
				}
				el.Repaint()
			}
		}).
		OnScroll(func(ev ui.ScrollEvent) bool {
			if props.DisableScrolling != nil && props.DisableScrolling() {
				return true // swallow without seeking, matching IINA
			}
			if props.OnScroll != nil {
				return props.OnScroll(ev)
			}
			dur := getDur()
			if dur <= 0 || props.OnSeek == nil {
				return false
			}
			dx, dy := ev.Distance()
			delta := float64(dx)
			if math.Abs(float64(dy)) > math.Abs(delta) {
				delta = float64(-dy)
			}
			next := max(0, min(dur, getPos()+delta*0.15))
			props.OnSeek(next, getExact())
			return true
		}).
		OnKey(func(ev ui.KeyEvent) bool {
			dur := getDur()
			if dur <= 0 || props.OnSeek == nil {
				return false
			}
			pos := getPos()
			switch ev.Key {
			case ui.KeyLeft:
				props.OnSeek(max(0, pos-5), getExact())
				return true
			case ui.KeyRight:
				props.OnSeek(min(dur, pos+5), getExact())
				return true
			case ui.KeyHome:
				props.OnSeek(0, true)
				return true
			case ui.KeyEnd:
				props.OnSeek(dur, true)
				return true
			}
			return false
		})

	el.Draw(func(p *ui.Painter, r ui.Rect) {
		if r.W <= 0 || r.H <= 0 {
			return
		}
		pal := ui.Untrack(func() theme.Palette { return resolvePalette(props.Palette) })
		dur := ui.Untrack(getDur)
		pos := ui.Untrack(getPos)
		buf := ui.Untrack(getBuf)
		loopStatus := ui.Untrack(getLoopStatus)
		loopA := ui.Untrack(getLoopA)
		loopB := ui.Untrack(getLoopB)
		showChapters := ui.Untrack(func() bool {
			return props.ShowChapters != nil && props.ShowChapters()
		})
		chapters := ui.Untrack(func() []model.Chapter {
			if props.Chapters != nil {
				return props.Chapters()
			}
			return nil
		})

		dragTarget := dragging.Peek()
		if dragTarget == SliderDragPlay {
			pos = dragValue.Peek()
		} else if dragTarget == SliderDragLoopA {
			loopA = dragValue.Peek()
		} else if dragTarget == SliderDragLoopB {
			loopB = dragValue.Peek()
		}

		expand := hoverScale.Peek()
		dark := isDarkPalette(pal)
		barH := float32(playSliderBarH)
		barY := r.Y + (r.H-barH)/2
		barRect := ui.Rect{X: r.X, Y: barY, W: r.W, H: barH}
		barRadius := barH / 2

		unfilledCol := s.RGBA(255, 255, 255, 0.25)
		filledCol := s.RGBA(255, 255, 255, 0.75)
		bufferCol := s.RGBA(255, 255, 255, 0.40)
		if !dark {
			unfilledCol = s.RGBA(0, 0, 0, 0.20)
			filledCol = s.RGBA(0, 0, 0, 0.70)
			bufferCol = s.RGBA(0, 0, 0, 0.32)
		}

		if dur <= 0 {
			p.Fill(barRect, unfilledCol, barRadius)
			return
		}

		knobW := float32(playSliderKnobW) + float32(playSliderKnobHoverW-playSliderKnobW)*expand
		knobH := float32(playSliderKnobH) + float32(playSliderKnobHoverH-playSliderKnobH)*expand
		playCenterX := float32(SliderXForValue(pos, dur, float64(r.W)))
		knobX := r.X + playCenterX - knobW/2
		knobY := r.Y + (r.H-knobH)/2

		// 1. Base track (leaving a crisp 1px clearance around the vertical pill thumb in dark mode per PlaySliderCell.swift)
		if dark {
			leftTrackEnd := max(r.X, knobX-1)
			rightTrackStart := min(r.X+r.W, knobX+knobW+1)
			if leftTrackEnd > r.X {
				p.Fill(ui.Rect{X: r.X, Y: barY, W: leftTrackEnd - r.X, H: barH}, filledCol, barRadius)
			}
			if rightTrackStart < r.X+r.W {
				p.Fill(ui.Rect{X: rightTrackStart, Y: barY, W: (r.X + r.W) - rightTrackStart, H: barH}, unfilledCol, barRadius)
			}
			// 2. Buffered range bar (to the right of the play knob)
			if buf > pos {
				bufEnd := r.X + min(r.W, float32(SliderXForValue(min(dur, buf), dur, float64(r.W))))
				if bufEnd > rightTrackStart {
					p.Fill(ui.Rect{X: rightTrackStart, Y: barY, W: bufEnd - rightTrackStart, H: barH}, bufferCol, barRadius)
				}
			}
		} else {
			p.Fill(barRect, unfilledCol, barRadius)
			if buf > 0 {
				bufX := float32(SliderXForValue(min(dur, buf), dur, float64(r.W)))
				if bufX > 0 {
					p.Fill(ui.Rect{X: r.X, Y: barY, W: min(r.W, bufX), H: barH}, bufferCol, barRadius)
				}
			}
			if playCenterX > 0 {
				p.Fill(ui.Rect{X: r.X, Y: barY, W: min(r.W, playCenterX), H: barH}, filledCol, barRadius)
			}
		}

		// 4. A-B loop highlighted segment
		if loopStatus == model.LoopBSet {
			aX := float32(SliderXForValue(loopA, dur, float64(r.W)))
			bX := float32(SliderXForValue(loopB, dur, float64(r.W)))
			loX, hiX := min(aX, bX), max(aX, bX)
			if hiX-loX > 1 {
				p.Fill(ui.Rect{X: r.X + loX, Y: barY, W: hiX - loX, H: barH}, pal.SliderABLoop, barRadius)
			}
		}

		// 5. Chapter tick markers
		if showChapters && len(chapters) > 1 {
			tickColor := pal.WindowBg.Alpha(0.75)
			for _, ch := range chapters[1:] {
				if ch.Time <= 0 || ch.Time >= dur {
					continue
				}
				tx := r.X + float32(SliderXForValue(ch.Time, dur, float64(r.W)))
				p.Fill(ui.Rect{X: tx - 0.5, Y: barY, W: 1, H: barH}, tickColor, 0)
			}
		}

		// 6. A-B loop knobs (shorter than primary knob per IINA PlaySliderLoopKnob)
		loopKnobW := float32(playSliderKnobW)
		loopKnobH := float32(playSliderKnobH * playSliderLoopHFrac)
		loopKnobY := r.Y + (r.H-loopKnobH)/2
		if loopStatus == model.LoopASet || loopStatus == model.LoopBSet {
			aX := r.X + float32(SliderXForValue(loopA, dur, float64(r.W))) - loopKnobW/2
			p.Fill(ui.Rect{X: aX, Y: loopKnobY, W: loopKnobW, H: loopKnobH}, pal.Accent, loopKnobW/2)
		}
		if loopStatus == model.LoopBSet {
			bX := r.X + float32(SliderXForValue(loopB, dur, float64(r.W))) - loopKnobW/2
			p.Fill(ui.Rect{X: bX, Y: loopKnobY, W: loopKnobW, H: loopKnobH}, pal.Accent, loopKnobW/2)
		}

		// 7. Primary play knob: iconic IINA slim white vertical capsule (3x15px, 4x16px hovered/dragged)
		knobRect := ui.Rect{X: knobX, Y: knobY, W: knobW, H: knobH}
		p.Shadow(knobRect, knobW/2, 0, 0.5, 2, 0, s.RGBA(0, 0, 0, 0.35))
		p.Fill(knobRect, s.RGB(255, 255, 255), knobW/2)
	})

	// Subscribe reactively to all tracked values so the custom painter repaints on changes.
	ui.Effect(func() {
		_ = getPos()
		_ = getDur()
		_ = getBuf()
		_ = getLoopStatus()
		_ = getLoopA()
		_ = getLoopB()
		if props.ShowChapters != nil {
			_ = props.ShowChapters()
		}
		if props.Chapters != nil {
			_ = props.Chapters()
		}
		if props.Palette != nil {
			_ = props.Palette()
		}
		_ = hoverScale.Get()
		el.Repaint()
	})

	return el
}
