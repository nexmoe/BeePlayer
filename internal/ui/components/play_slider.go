package components

import (
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"math"
	"slices"
	"time"
	"unsafe"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/pluginui"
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

// ChapterSegment describes the layout geometry of one chapter slice along PlaySlider's track.
type ChapterSegment struct {
	Index     int
	StartTime float64
	EndTime   float64
	X         float32
	Width     float32
	Title     string
}

// PlaySliderProps configures the playback timeline slider.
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
	DeferArrowKeys   func() bool
	Compact          func() bool
	TouchMode        func() bool
	Palette          func() theme.Palette
	StageState       *pluginui.StageState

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
	playSliderKnobW           = 12.0
	playSliderKnobHoverW      = 14.0
	playSliderKnobTouchHoverW = 16.0
	playSliderKnobH           = 12.0
	playSliderKnobHoverH      = 14.0
	playSliderKnobTouchHoverH = 16.0
	playSliderLoopKnobW       = 3.0
	playSliderLoopKnobH       = 11.0
	playSliderBarH            = 3.5
	playSliderTouchBarH       = 4.5
	playSliderSingleHoverH    = 5.0
	playSliderChapterHoverH   = 6.0
	playSliderTouchHoverH     = 7.0
	playSliderChapterGap      = 3.0
	playSliderMinSegW         = 2.0
	playSliderHitMargin       = 9.0
	playSliderTouchHitMargin  = 14.0
)

// ChapterSegments splits a horizontal track [0, trackW] into discrete chapter segments
// separated by gap. When len(chapters) <= 1 or duration <= 0, it returns a single
// continuous segment spanning [0, trackW]. Ultra-narrow tracks or short chapters collapse
// gaps gracefully so every segment retains positive width without overlapping.
func ChapterSegments(chapters []model.Chapter, duration float64, trackW float32, gap float32) []ChapterSegment {
	if trackW <= 0 || math.IsNaN(float64(trackW)) || math.IsInf(float64(trackW), 0) {
		return nil
	}
	single := func(title string) []ChapterSegment {
		endT := duration
		if endT < 0 || math.IsNaN(endT) || math.IsInf(endT, 0) {
			endT = 0
		}
		return []ChapterSegment{{
			Index:     0,
			StartTime: 0,
			EndTime:   endT,
			X:         0,
			Width:     trackW,
			Title:     title,
		}}
	}
	if duration <= 0 || math.IsNaN(duration) || math.IsInf(duration, 0) || len(chapters) <= 1 {
		title := ""
		if len(chapters) == 1 {
			title = chapters[0].Title
		}
		return single(title)
	}

	type chapterBoundary struct {
		time  float64
		title string
	}
	normalized := make([]chapterBoundary, 0, len(chapters))
	for _, ch := range chapters {
		if math.IsNaN(ch.Time) || math.IsInf(ch.Time, 0) {
			continue
		}
		t := ch.Time
		if t < 0 {
			t = 0
		}
		if t >= duration {
			continue
		}
		normalized = append(normalized, chapterBoundary{time: t, title: ch.Title})
	}
	if len(normalized) == 0 {
		return single("")
	}
	slices.SortStableFunc(normalized, func(a, b chapterBoundary) int {
		if a.time < b.time {
			return -1
		}
		if a.time > b.time {
			return 1
		}
		return 0
	})

	const eps = 1e-6
	deduped := make([]chapterBoundary, 0, len(normalized)+1)
	for _, b := range normalized {
		if len(deduped) > 0 && b.time-deduped[len(deduped)-1].time <= eps {
			deduped[len(deduped)-1].title = b.title
			continue
		}
		deduped = append(deduped, b)
	}
	if deduped[0].time > eps {
		deduped = append([]chapterBoundary{{time: 0}}, deduped...)
	} else {
		deduped[0].time = 0
	}
	if len(deduped) <= 1 {
		return single(deduped[0].title)
	}

	n := len(deduped)
	rawGap := max(float32(0), gap)
	if math.IsNaN(float64(rawGap)) || math.IsInf(float64(rawGap), 0) {
		rawGap = 0
	}
	minSegW := min(float32(playSliderMinSegW), trackW/float32(n))
	maxTotalGap := max(float32(0), trackW-float32(n)*minSegW)
	effectiveGap := min(rawGap, maxTotalGap/float32(n-1))
	availW := trackW - float32(n-1)*effectiveGap

	widths := make([]float32, n)
	for i := range n {
		startT := deduped[i].time
		endT := duration
		if i+1 < n {
			endT = deduped[i+1].time
		}
		widths[i] = float32((endT-startT)/duration) * availW
	}

	// Ensure ultra-short chapters stay visible (>= minSegW) by trimming surplus proportionally.
	for range 3 {
		var deficit, surplus float32
		for i := range n {
			if widths[i] < minSegW {
				deficit += minSegW - widths[i]
				widths[i] = minSegW
			} else {
				surplus += widths[i] - minSegW
			}
		}
		if deficit <= 1e-4 || surplus <= 1e-4 {
			break
		}
		scale := max(float32(0), (surplus-deficit)/surplus)
		for i := range n {
			if widths[i] > minSegW {
				widths[i] = minSegW + (widths[i]-minSegW)*scale
			}
		}
	}

	segs := make([]ChapterSegment, n)
	curX := float32(0)
	for i := range n {
		startT := deduped[i].time
		endT := duration
		if i+1 < n {
			endT = deduped[i+1].time
		}
		w := widths[i]
		if i == n-1 {
			w = max(minSegW, trackW-curX)
		}
		segs[i] = ChapterSegment{
			Index:     i,
			StartTime: startT,
			EndTime:   endT,
			X:         curX,
			Width:     w,
			Title:     deduped[i].title,
		}
		curX += w + effectiveGap
	}
	return segs
}

// HoveredChapterSegmentIndex returns the chapter segment index under localX,
// snapping cleanly to the nearest segment when localX falls in an inter-chapter gap.
func HoveredChapterSegmentIndex(segs []ChapterSegment, localX float32) int {
	if len(segs) == 0 || math.IsNaN(float64(localX)) {
		return -1
	}
	if localX <= segs[0].X {
		return 0
	}
	for i, seg := range segs {
		endX := seg.X + seg.Width
		if localX >= seg.X && localX <= endX {
			return i
		}
		if i+1 < len(segs) && localX > endX && localX < segs[i+1].X {
			if localX-endX <= segs[i+1].X-localX {
				return i
			}
			return i + 1
		}
	}
	return len(segs) - 1
}

// ChapterSegmentHeight computes the vertical height of segment idx during hover/scrub,
// expanding the hovered chapter segment (~6px) while keeping non-hovered segments slim (~3.5px).
func ChapterSegmentHeight(idx, total, activeIdx, prevIdx int, expand, switchT float32) float32 {
	return chapterSegmentHeightForMode(idx, total, activeIdx, prevIdx, expand, switchT, false)
}

func chapterSegmentHeightForMode(idx, total, activeIdx, prevIdx int, expand, switchT float32, touchMode bool) float32 {
	baseH := float32(playSliderBarH)
	singleHoverH := float32(playSliderSingleHoverH)
	chapterHoverH := float32(playSliderChapterHoverH)
	if touchMode {
		baseH = float32(playSliderTouchBarH)
		singleHoverH = float32(playSliderTouchHoverH)
		chapterHoverH = float32(playSliderTouchHoverH)
	}
	e := max(float32(0), min(float32(1), expand))
	if e <= 0 {
		return baseH
	}
	if total <= 1 {
		return baseH + (singleHoverH-baseH)*e
	}
	st := max(float32(0), min(float32(1), switchT))
	var factor float32
	if idx == activeIdx {
		factor = e * st
	} else if idx == prevIdx && prevIdx >= 0 {
		factor = e * (1 - st)
	}
	return baseH + (chapterHoverH-baseH)*factor
}

func segmentTimeFillWidth(seg ChapterSegment, t float64) float32 {
	if t <= seg.StartTime || seg.Width <= 0 {
		return 0
	}
	if t >= seg.EndTime {
		return seg.Width
	}
	span := seg.EndTime - seg.StartTime
	if span <= 0 {
		return seg.Width
	}
	return float32((t-seg.StartTime)/span) * seg.Width
}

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

// HitTestSliderKnob uses the following knob priority when knobs overlap:
// 1. Primary play knob
// 2. Loop B knob (when LoopBSet)
// 3. Loop A knob (when LoopASet or LoopBSet)
// Otherwise defaults to SliderDragPlay (track click-to-seek).
func HitTestSliderKnob(x, width, duration, pos, loopA, loopB float64, loopStatus model.LoopStatus) SliderDragTarget {
	return hitTestSliderKnobWithMargin(x, width, duration, pos, loopA, loopB, loopStatus, playSliderHitMargin)
}

func hitTestSliderKnobWithMargin(x, width, duration, pos, loopA, loopB float64, loopStatus model.LoopStatus, margin float64) SliderDragTarget {
	if width <= 0 || duration <= 0 {
		return SliderDragPlay
	}
	playX := SliderXForValue(pos, duration, width)
	if math.Abs(x-playX) <= margin {
		return SliderDragPlay
	}
	if loopStatus == model.LoopBSet {
		bX := SliderXForValue(loopB, duration, width)
		if math.Abs(x-bX) <= margin {
			return SliderDragLoopB
		}
	}
	if loopStatus == model.LoopASet || loopStatus == model.LoopBSet {
		aX := SliderXForValue(loopA, duration, width)
		if math.Abs(x-aX) <= margin {
			return SliderDragLoopA
		}
	}
	return SliderDragPlay
}

// PlaySlider renders a YouTube-grade chapter-segmented playback timeline with
// buffered range, hover preview fill, hovered-chapter vertical pop-up, draggable
// A-B loop knobs + highlighted segment, hover preview callbacks, and smooth
// hover-expanded white circular play knob.
func PlaySlider(props PlaySliderProps) ui.Element {
	hovered := ui.NewSignal(false)
	dragging := ui.NewSignal(SliderDragNone)
	dragValue := ui.NewSignal(0.0)
	hoverX := ui.NewSignal(float32(-1))
	hoverScale := ui.NewAnimated(0, ui.Animation{Duration: 140 * time.Millisecond, Ease: ui.EaseOut})
	segSwitch := ui.NewAnimated(1, ui.Animation{Duration: 120 * time.Millisecond, Ease: ui.EaseOut})
	activeSegIdx := -1
	prevSegIdx := -1
	var (
		cachedSegs     []ChapterSegment
		cachedChapPtr  *model.Chapter
		cachedChapLen  int
		cachedSegDur   float64
		cachedSegWidth float32
		hasCachedSegs  bool
	)
	getChapterSegments := func(chapters []model.Chapter, dur float64, trackW float32) []ChapterSegment {
		ptr := unsafe.SliceData(chapters)
		if hasCachedSegs && cachedChapPtr == ptr && cachedChapLen == len(chapters) && cachedSegDur == dur && cachedSegWidth == trackW {
			return cachedSegs
		}
		cachedSegs = ChapterSegments(chapters, dur, trackW, playSliderChapterGap)
		cachedChapPtr = ptr
		cachedChapLen = len(chapters)
		cachedSegDur = dur
		cachedSegWidth = trackW
		hasCachedSegs = true
		return cachedSegs
	}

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
	getChapters := func() []model.Chapter {
		if props.ShowChapters != nil && !props.ShowChapters() {
			return nil
		}
		if props.Chapters != nil {
			return props.Chapters()
		}
		return nil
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
	getTouchMode := func() bool {
		return props.TouchMode != nil && props.TouchMode()
	}

	var el ui.Element
	updateHoverSegment := func(localX float32) {
		hoverX.Set(localX)
		bounds := el.Bounds()
		dur := ui.Untrack(getDur)
		if bounds.W <= 0 || dur <= 0 {
			return
		}
		chapters := ui.Untrack(getChapters)
		segs := getChapterSegments(chapters, dur, bounds.W)
		nextIdx := HoveredChapterSegmentIndex(segs, localX)
		if nextIdx != activeSegIdx {
			if activeSegIdx >= 0 && nextIdx >= 0 {
				prevSegIdx = activeSegIdx
				segSwitch.Jump(0)
				segSwitch.Set(1)
			} else {
				prevSegIdx = -1
				segSwitch.Jump(1)
			}
			activeSegIdx = nextIdx
		}
	}

	el = ui.Box().
		Focusable().
		Role(ui.RoleSlider).
		Label(i18n.T("osc.playbackPosition")).
		Style(s.Of(
			s.Grow(1),
			s.MinWidth(60),
			s.Cursor(s.CursorPointer),
		)).
		Style(s.Dynamic(func() s.Attr {
			h := float32(22)
			if getTouchMode() {
				h = 32
			} else if props.Compact != nil && props.Compact() {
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
				hoverX.Set(-1)
			}
			if !in && props.OnHoverExit != nil {
				props.OnHoverExit()
			}
			el.Repaint()
		}).
		OnPointerMove(func(x, _ float32) {
			updateHoverSegment(x)
			bounds := el.Bounds()
			dur := ui.Untrack(getDur)
			if bounds.W <= 0 || dur <= 0 {
				return
			}
			sec := SliderValueAtX(float64(x), float64(bounds.W), dur)
			if props.OnHover != nil {
				props.OnHover(sec, x)
			}
			el.Repaint()
		}).
		OnPointer(func(ev ui.PointerEvent) {
			bounds := el.Bounds()
			dur := ui.Untrack(getDur)
			w := float64(bounds.W)
			switch ev.Kind {
			case ui.PointerPress:
				if ev.Button != 0 || dur <= 0 || w <= 0 {
					return
				}
				hitMargin := playSliderHitMargin
				if ui.Untrack(getTouchMode) {
					hitMargin = playSliderTouchHitMargin
				}
				target := hitTestSliderKnobWithMargin(
					float64(ev.X), w, dur,
					ui.Untrack(getPos), ui.Untrack(getLoopA), ui.Untrack(getLoopB), ui.Untrack(getLoopStatus),
					hitMargin,
				)
				dragging.Set(target)
				hoverScale.Set(1)
				updateHoverSegment(ev.X)
				sec := SliderValueAtX(float64(ev.X), w, dur)
				dragValue.Set(sec)
				if target == SliderDragPlay {
					if props.OnScrubStart != nil {
						props.OnScrubStart()
					}
					if props.OnSeek != nil {
						props.OnSeek(sec, ui.Untrack(getExact))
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
				updateHoverSegment(ev.X)
				sec := SliderValueAtX(float64(ev.X), w, dur)
				dragValue.Set(sec)
				switch target {
				case SliderDragPlay:
					if props.OnSeek != nil {
						props.OnSeek(sec, ui.Untrack(getExact))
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
					hoverX.Set(-1)
				}
				if target == SliderDragPlay && props.OnScrubEnd != nil {
					props.OnScrubEnd()
				}
				el.Repaint()
			}
		}).
		OnScroll(func(ev ui.ScrollEvent) bool {
			if props.DisableScrolling != nil && ui.Untrack(props.DisableScrolling) {
				return true // swallow without seeking
			}
			if props.OnScroll != nil {
				return props.OnScroll(ev)
			}
			dur := ui.Untrack(getDur)
			if dur <= 0 || props.OnSeek == nil {
				return false
			}
			dx, dy := ev.Distance()
			delta := float64(dx)
			if math.Abs(float64(dy)) > math.Abs(delta) {
				delta = float64(-dy)
			}
			next := max(0, min(dur, ui.Untrack(getPos)+delta*0.15))
			props.OnSeek(next, ui.Untrack(getExact))
			return true
		}).
		OnKey(func(ev ui.KeyEvent) bool {
			dur := ui.Untrack(getDur)
			if dur <= 0 || props.OnSeek == nil {
				return false
			}
			pos := ui.Untrack(getPos)
			switch ev.Key {
			case ui.KeyLeft:
				if ev.Mods == 0 && props.DeferArrowKeys != nil && props.DeferArrowKeys() {
					return false
				}
				props.OnSeek(max(0, pos-5), ui.Untrack(getExact))
				return true
			case ui.KeyRight:
				if ev.Mods == 0 && props.DeferArrowKeys != nil && props.DeferArrowKeys() {
					return false
				}
				props.OnSeek(min(dur, pos+5), ui.Untrack(getExact))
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
		chapters := ui.Untrack(getChapters)

		dragTarget := dragging.Peek()
		if dragTarget == SliderDragPlay {
			pos = dragValue.Peek()
		} else if dragTarget == SliderDragLoopA {
			loopA = dragValue.Peek()
		} else if dragTarget == SliderDragLoopB {
			loopB = dragValue.Peek()
		}

		expand := max(float32(0), min(float32(1), hoverScale.Peek()))
		switchT := max(float32(0), min(float32(1), segSwitch.Peek()))
		touchMode := ui.Untrack(getTouchMode)
		dark := isDarkPalette(pal)

		unfilledCol := s.RGBA(255, 255, 255, 0.24)
		bufferCol := s.RGBA(255, 255, 255, 0.42)
		hoverCol := s.RGBA(255, 255, 255, 0.55)
		filledCol := s.RGB(255, 255, 255)
		if !dark {
			unfilledCol = s.RGBA(0, 0, 0, 0.20)
			bufferCol = s.RGBA(0, 0, 0, 0.34)
			hoverCol = s.RGBA(0, 0, 0, 0.46)
			filledCol = s.RGBA(0, 0, 0, 0.78)
		}

		if dur <= 0 {
			barH := float32(playSliderBarH)
			if touchMode {
				barH = float32(playSliderTouchBarH)
			}
			barY := r.Y + (r.H-barH)/2
			p.Fill(ui.Rect{X: r.X, Y: barY, W: r.W, H: barH}, unfilledCol, barH/2)
			return
		}

		segs := getChapterSegments(chapters, dur, r.W)
		hx := hoverX.Peek()
		curActive := activeSegIdx
		curPrev := prevSegIdx
		if hx >= 0 && (curActive < 0 || curActive >= len(segs)) {
			curActive = HoveredChapterSegmentIndex(segs, hx)
			curPrev = -1
		}
		if curActive >= len(segs) {
			curActive = -1
		}
		if curPrev >= len(segs) {
			curPrev = -1
		}

		// 1–4. Render each chapter segment with clipped translucent track, buffer,
		// hover preview, played white fill, and A-B loop highlight.
		for i, seg := range segs {
			if seg.Width <= 0 {
				continue
			}
			segH := chapterSegmentHeightForMode(i, len(segs), curActive, curPrev, expand, switchT, touchMode)
			segY := r.Y + (r.H-segH)/2
			segRect := ui.Rect{X: r.X + seg.X, Y: segY, W: seg.Width, H: segH}
			segRadius := min(segH/2, seg.Width/2)

			p.Clip(segRect, segRadius, func() {
				// Base translucent track
				p.Fill(segRect, unfilledCol, 0)

				// Buffered range fill clipped to segment
				if buf > 0 {
					if bufW := segmentTimeFillWidth(seg, min(dur, buf)); bufW > 0 {
						p.Fill(ui.Rect{X: segRect.X, Y: segY, W: bufW, H: segH}, bufferCol, 0)
					}
				}

				// Subtle hover preview fill up to hovered X
				if hx >= 0 {
					if hoverW := max(float32(0), min(seg.Width, hx-seg.X)); hoverW > 0 {
						p.Fill(ui.Rect{X: segRect.X, Y: segY, W: hoverW, H: segH}, hoverCol, 0)
					}
				}

				// Played solid white fill clipped accurately to segment
				if playW := segmentTimeFillWidth(seg, pos); playW > 0 {
					p.Fill(ui.Rect{X: segRect.X, Y: segY, W: playW, H: segH}, filledCol, 0)
				}

				// A-B loop highlighted segment
				if loopStatus == model.LoopBSet {
					loT, hiT := min(loopA, loopB), max(loopA, loopB)
					if hiT > loT {
						loW := segmentTimeFillWidth(seg, loT)
						hiW := segmentTimeFillWidth(seg, hiT)
						if hiW-loW > 0.5 {
							p.Fill(ui.Rect{X: segRect.X + loW, Y: segY, W: hiW - loW, H: segH}, pal.SliderABLoop, 0)
						}
					}
				}
			})
		}

		// 4b. Mode C plugin timeline segments & markers overlaid natively on the track.
		if props.StageState != nil {
			barH := float32(playSliderBarH) + float32(playSliderSingleHoverH-playSliderBarH)*expand
			barY := r.Y + (r.H-barH)/2
			trackRect := ui.Rect{X: r.X, Y: barY, W: r.W, H: barH}
			props.StageState.DrawTimelineSegments(p, trackRect, dur)
			props.StageState.DrawTimelineMarkers(p, trackRect, dur)
		}

		// 5. A-B loop knobs
		loopKnobW := float32(playSliderLoopKnobW)
		loopKnobH := float32(playSliderLoopKnobH)
		loopKnobY := r.Y + (r.H-loopKnobH)/2
		if loopStatus == model.LoopASet || loopStatus == model.LoopBSet {
			aX := r.X + float32(SliderXForValue(loopA, dur, float64(r.W))) - loopKnobW/2
			p.Fill(ui.Rect{X: aX, Y: loopKnobY, W: loopKnobW, H: loopKnobH}, pal.Accent, loopKnobW/2)
		}
		if loopStatus == model.LoopBSet {
			bX := r.X + float32(SliderXForValue(loopB, dur, float64(r.W))) - loopKnobW/2
			p.Fill(ui.Rect{X: bX, Y: loopKnobY, W: loopKnobW, H: loopKnobH}, pal.Accent, loopKnobW/2)
		}

		// 6. Primary play knob: pure white circular thumb (12x12 resting, 14x14 desktop / 16x16 touch hovered/dragged)
		knobHoverW := float32(playSliderKnobHoverW)
		knobHoverH := float32(playSliderKnobHoverH)
		if touchMode {
			knobHoverW = float32(playSliderKnobTouchHoverW)
			knobHoverH = float32(playSliderKnobTouchHoverH)
		}
		knobW := float32(playSliderKnobW) + (knobHoverW-float32(playSliderKnobW))*expand
		knobH := float32(playSliderKnobH) + (knobHoverH-float32(playSliderKnobH))*expand
		playCenterX := float32(SliderXForValue(pos, dur, float64(r.W)))
		knobX := r.X + playCenterX - knobW/2
		knobY := r.Y + (r.H-knobH)/2
		knobRect := ui.Rect{X: knobX, Y: knobY, W: knobW, H: knobH}
		if expand > 0.01 {
			p.Shadow(knobRect, knobH/2, 0, 0, 6*expand, 1.5*expand, s.RGBA(255, 255, 255, 0.30*expand))
		}
		p.Shadow(knobRect, knobH/2, 0, 1, 4, 0, s.RGBA(0, 0, 0, 0.38))
		p.Fill(knobRect, s.RGB(255, 255, 255), knobH/2)
	})

	// Subscribe reactively to all tracked values so the custom painter repaints on changes.
	// Quantize playhead position to 0.5 DIP so long videos do not repaint 10x/sec
	// while the progress bar moves by less than half a pixel.
	quantizedPos := ui.NewMemo(func() int64 {
		pos := getPos()
		dur := getDur()
		if dur <= 0 {
			return 0
		}
		w := float64(el.Bounds().W)
		if w <= 0 {
			return int64(math.Round(pos * 10))
		}
		return int64(math.Round((pos / dur) * w * 2))
	})
	ui.Effect(func() {
		_ = quantizedPos.Get()
		_ = getDur()
		_ = getBuf()
		_ = getLoopStatus()
		_ = getLoopA()
		_ = getLoopB()
		_ = getChapters()
		_ = getTouchMode()
		if props.Palette != nil {
			_ = props.Palette()
		}
		if props.StageState != nil {
			_ = props.StageState.VersionSignal().Get()
		}
		_ = hoverScale.Get()
		_ = segSwitch.Get()
		_ = hoverX.Get()
		el.Repaint()
	})

	return el
}
