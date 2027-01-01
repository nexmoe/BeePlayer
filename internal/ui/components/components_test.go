package components

import (
	"image/color"
	"math"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/ui/theme"
)

func TestIconButtonClickActiveAndGlass(t *testing.T) {
	clicked := 0
	active := ui.NewSignal(false)
	useGlass := ui.NewSignal(true)

	tt := ui.NewTester(func() {
		ui.Row().Style(s.Padding(16), s.Gap(8)).Children(func() {
			IconButton(IconButtonOptions{
				Icon:           theme.Icon("play"),
				Label:          "Play Media",
				Tooltip:        "Play",
				ActiveFunc:     active.Get,
				Glass:          true,
				UseLiquidGlass: useGlass.Get,
				OnClick: func() {
					clicked++
					active.Set(!active.Peek())
				},
			})
		})
	}, 240, 120)
	t.Cleanup(tt.Close)

	if err := tt.Click("Play Media"); err != nil {
		t.Fatalf("click Play Media: %v", err)
	}
	if clicked != 1 || !active.Peek() {
		t.Fatalf("expected clicked=1 active=true, got clicked=%d active=%v", clicked, active.Peek())
	}

	// Switch to frosted blur fallback and re-render cleanly.
	useGlass.Set(false)
	tt.Frame()
	if err := tt.Click("Play Media"); err != nil {
		t.Fatalf("second click: %v", err)
	}
	if clicked != 2 || active.Peek() {
		t.Fatalf("expected clicked=2 active=false, got clicked=%d active=%v", clicked, active.Peek())
	}

	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("untracked reads: %v", u)
	}
	if ow := tt.OwnedWrites(); len(ow) > 0 {
		t.Errorf("owned writes: %v", ow)
	}
}

func TestPlaySliderMathAndLoopKnobPriority(t *testing.T) {
	// SliderValueAtX <-> SliderXForValue roundtrip
	for _, sec := range []float64{0, 25, 50, 100} {
		x := SliderXForValue(sec, 100, 200)
		got := SliderValueAtX(x, 200, 100)
		if math.Abs(got-sec) > 0.01 {
			t.Errorf("roundtrip sec=%v -> x=%v -> got=%v", sec, x, got)
		}
	}

	// Chapter lookup
	chapters := []model.Chapter{
		{Index: 0, Title: "Intro", Time: 0},
		{Index: 1, Title: "Act I", Time: 30},
		{Index: 2, Title: "Finale", Time: 90},
	}
	if ch, ok := ChapterAtTime(chapters, 45); !ok || ch.Title != "Act I" {
		t.Fatalf("expected Act I at 45s, got %+v ok=%v", ch, ok)
	}
	if ch, ok := ChapterAtTime(chapters, 95); !ok || ch.Title != "Finale" {
		t.Fatalf("expected Finale at 95s, got %+v ok=%v", ch, ok)
	}

	// Overlapping knob priority: Play > LoopB > LoopA
	xAt50 := SliderXForValue(50, 100, 300)
	if target := HitTestSliderKnob(xAt50, 300, 100, 50, 50, 50, model.LoopBSet); target != SliderDragPlay {
		t.Errorf("expected SliderDragPlay when all 3 overlap, got %v", target)
	}
	if target := HitTestSliderKnob(xAt50, 300, 100, 10, 50, 50, model.LoopBSet); target != SliderDragLoopB {
		t.Errorf("expected SliderDragLoopB over LoopA when overlapping, got %v", target)
	}
	xAt30 := SliderXForValue(30, 100, 300)
	if target := HitTestSliderKnob(xAt30, 300, 100, 80, 30, 60, model.LoopBSet); target != SliderDragLoopA {
		t.Errorf("expected SliderDragLoopA at 30s, got %v", target)
	}
}

func TestPlaySliderInteractionSeekHoverAndLoopDrag(t *testing.T) {
	pos := ui.NewSignal(20.0)
	dur := ui.NewSignal(100.0)
	buf := ui.NewSignal(65.0)
	loopStatus := ui.NewSignal(model.LoopBSet)
	loopA := ui.NewSignal(30.0)
	loopB := ui.NewSignal(75.0)
	exactSeek := ui.NewSignal(true)

	var soughtSec float64
	var soughtExact bool
	var hoverSec float64
	hoverCount := 0
	hoverExited := false
	scrubStarts, scrubEnds := 0, 0
	var movedLoopB float64

	tt := ui.NewTester(func() {
		ui.Row().Style(s.Width(s.Fill), s.Padding(12)).Children(func() {
			PlaySlider(PlaySliderProps{
				Position:     pos.Get,
				Duration:     dur.Get,
				Buffered:     buf.Get,
				ShowChapters: func() bool { return true },
				Chapters: func() []model.Chapter {
					return []model.Chapter{
						{Index: 0, Title: "Start", Time: 0},
						{Index: 1, Title: "Middle", Time: 50},
					}
				},
				LoopStatus:    loopStatus.Get,
				ABLoopA:       loopA.Get,
				ABLoopB:       loopB.Get,
				ExactSeek:     exactSeek.Get,
				OnScrubStart:  func() { scrubStarts++ },
				OnScrubEnd:    func() { scrubEnds++ },
				OnSeek:        func(sec float64, exact bool) { soughtSec = sec; soughtExact = exact; pos.Set(sec) },
				OnLoopAChange: func(sec float64) { loopA.Set(sec) },
				OnLoopBChange: func(sec float64) { movedLoopB = sec; loopB.Set(sec) },
				OnHover:       func(sec float64, _ float32) { hoverSec = sec; hoverCount++ },
				OnHoverExit:   func() { hoverExited = true },
			})
		})
	}, 360, 80)
	t.Cleanup(tt.Close)

	box, ok := tt.Find("Playback Position")
	if !ok {
		t.Fatal("Playback Position slider not found")
	}

	// Hover midpoint -> emits OnHover near 50s
	mid := ui.Point{X: box.X + box.W*0.5, Y: box.Y + box.H/2}
	tt.MoveTo(mid)
	if hoverCount == 0 || math.Abs(hoverSec-50) > 3 {
		t.Fatalf("expected hover near 50s, got count=%d sec=%.2f", hoverCount, hoverSec)
	}

	// Click at 50% -> emits exact seek
	tt.ClickAt(mid)
	if !soughtExact || math.Abs(soughtSec-50) > 3 || scrubStarts != 1 || scrubEnds != 1 {
		t.Fatalf("expected exact seek ~50s (scrubs 1/1), got sec=%.2f exact=%v scrubs=%d/%d", soughtSec, soughtExact, scrubStarts, scrubEnds)
	}

	// Drag Loop B knob from 75% to 85%
	bStart := ui.Point{X: box.X + float32(SliderXForValue(75, 100, float64(box.W))), Y: box.Y + box.H/2}
	bEnd := ui.Point{X: box.X + float32(SliderXForValue(85, 100, float64(box.W))), Y: box.Y + box.H/2}
	tt.Drag(bStart, bEnd)
	if math.Abs(movedLoopB-85) > 3 {
		t.Fatalf("expected Loop B dragged to ~85s, got %.2f", movedLoopB)
	}

	// Move pointer away -> emits OnHoverExit
	tt.MoveTo(ui.Point{X: 1, Y: 79})
	if !hoverExited {
		t.Error("expected OnHoverExit when moving pointer off slider")
	}

	// Verify image paints cleanly without panicking
	if img := tt.Image(); img == nil {
		t.Fatal("expected non-nil rendered frame")
	}
	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("untracked reads: %v", u)
	}
	if ow := tt.OwnedWrites(); len(ow) > 0 {
		t.Errorf("owned writes: %v", ow)
	}
}

func TestPlaySliderTouchModeErgonomics(t *testing.T) {
	touchMode := ui.NewSignal(true)
	pos := ui.NewSignal(40.0)
	var sought float64

	tt := ui.NewTester(func() {
		ui.Row().Style(s.Width(s.Fill), s.Padding(12), s.Background(s.RGB(0, 0, 0))).Children(func() {
			PlaySlider(PlaySliderProps{
				Position:  pos.Get,
				Duration:  func() float64 { return 100 },
				TouchMode: touchMode.Get,
				Palette:   func() theme.Palette { return theme.Dark },
				OnSeek:    func(sec float64, _ bool) { sought = sec; pos.Set(sec) },
			})
		})
	}, 360, 80)
	t.Cleanup(tt.Close)
	tt.Frame()

	box, ok := tt.Find("Playback Position")
	if !ok {
		t.Fatal("Playback Position slider not found")
	}
	if math.Abs(float64(box.H-32)) > 0.5 {
		t.Fatalf("TouchMode PlaySlider height = %.1f, want 32 DIP", box.H)
	}

	// Idle and scrubbing segment heights follow 4.5px -> 7px touch ergonomics.
	if got := chapterSegmentHeightForMode(0, 1, -1, -1, 0, 1, true); math.Abs(float64(got-4.5)) > 0.01 {
		t.Fatalf("touch idle track height = %.2f, want 4.5", got)
	}
	if got := chapterSegmentHeightForMode(0, 1, 0, -1, 1, 1, true); math.Abs(float64(got-7.0)) > 0.01 {
		t.Fatalf("touch scrubbing track height = %.2f, want 7.0", got)
	}

	// Dragging in TouchMode seeks accurately and renders cleanly without panics.
	tt.Drag(
		ui.Point{X: box.X + box.W*0.3, Y: box.Y + box.H/2},
		ui.Point{X: box.X + box.W*0.7, Y: box.Y + box.H/2},
	)
	tt.Frame()
	if math.Abs(sought-70) > 4 {
		t.Fatalf("TouchMode drag seek = %.2f, want ~70", sought)
	}
	if img := tt.Image(); img == nil {
		t.Fatal("expected non-nil rendered frame in TouchMode")
	}

	// Turning TouchMode off restores standard 22 DIP desktop height.
	touchMode.Set(false)
	tt.Frame()
	deskBox, ok := tt.Find("Playback Position")
	if !ok || math.Abs(float64(deskBox.H-22)) > 0.5 {
		t.Fatalf("desktop PlaySlider height = %+v (ok=%v), want 22 DIP", deskBox, ok)
	}

	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("untracked reads: %v", u)
	}
	if ow := tt.OwnedWrites(); len(ow) > 0 {
		t.Errorf("owned writes: %v", ow)
	}
}

func TestPlaySliderChapterSegmentsGeometryAndHoverPopUp(t *testing.T) {
	// 1. 0 or 1 chapter, or duration <= 0 -> single continuous segment [0, trackW]
	for _, tc := range []struct {
		name     string
		chapters []model.Chapter
		dur      float64
	}{
		{"nil chapters", nil, 120},
		{"single chapter", []model.Chapter{{Index: 0, Title: "Only", Time: 0}}, 120},
		{"zero duration", []model.Chapter{{Index: 0, Time: 0}, {Index: 1, Time: 30}}, 0},
	} {
		segs := ChapterSegments(tc.chapters, tc.dur, 400, 3)
		if len(segs) != 1 || segs[0].X != 0 || math.Abs(float64(segs[0].Width-400)) > 0.01 {
			t.Fatalf("%s: expected single [0, 400] segment, got %+v", tc.name, segs)
		}
	}

	// 2. Multiple chapters (unsorted + duplicate + out-of-range) -> crisp non-overlapping segments
	chapters := []model.Chapter{
		{Index: 2, Title: "Act II", Time: 60},
		{Index: 0, Title: "Intro", Time: 0},
		{Index: 1, Title: "Act I (old)", Time: 25},
		{Index: 1, Title: "Act I", Time: 25},
		{Index: 3, Title: "Past End", Time: 120},
	}
	segs := ChapterSegments(chapters, 100, 400, 3)
	if len(segs) != 3 {
		t.Fatalf("expected 3 deduplicated segments, got %d: %+v", len(segs), segs)
	}
	if segs[0].StartTime != 0 || segs[0].EndTime != 25 || segs[0].Title != "Intro" ||
		segs[1].StartTime != 25 || segs[1].EndTime != 60 || segs[1].Title != "Act I" ||
		segs[2].StartTime != 60 || segs[2].EndTime != 100 || segs[2].Title != "Act II" {
		t.Fatalf("unexpected segment times/titles: %+v", segs)
	}
	if segs[0].X != 0 {
		t.Fatalf("expected first segment X=0, got %v", segs[0].X)
	}
	last := segs[len(segs)-1]
	if math.Abs(float64(last.X+last.Width-400)) > 0.05 {
		t.Fatalf("expected last segment to reach trackW=400, got %.3f", last.X+last.Width)
	}
	for i := 0; i < len(segs)-1; i++ {
		if segs[i].Width <= 0 {
			t.Fatalf("segment %d has non-positive width: %+v", i, segs[i])
		}
		if segs[i].X+segs[i].Width+3 > segs[i+1].X+0.01 {
			t.Fatalf("segments %d and %d overlap or violate gap=3: %+v vs %+v", i, i+1, segs[i], segs[i+1])
		}
	}

	// 3. Ultra-short chapter & dense narrow track safety: no negative or zero-width segments
	ultraShort := []model.Chapter{
		{Index: 0, Title: "Tiny", Time: 0},
		{Index: 1, Title: "Main", Time: 0.01},
		{Index: 2, Title: "Outro", Time: 500},
	}
	shortSegs := ChapterSegments(ultraShort, 1000, 400, 3)
	if len(shortSegs) != 3 {
		t.Fatalf("expected 3 segments for ultra-short test, got %d", len(shortSegs))
	}
	for i, seg := range shortSegs {
		if seg.Width <= 0 {
			t.Fatalf("ultra-short segment %d disappeared: %+v", i, seg)
		}
		if i+1 < len(shortSegs) && seg.X+seg.Width+3 > shortSegs[i+1].X+0.01 {
			t.Fatalf("ultra-short gap violated between %d and %d: %+v vs %+v", i, i+1, seg, shortSegs[i+1])
		}
	}

	many := make([]model.Chapter, 40)
	for i := range many {
		many[i] = model.Chapter{Index: i, Time: float64(i) * 10}
	}
	narrowSegs := ChapterSegments(many, 400, 60, 3)
	if len(narrowSegs) != 40 {
		t.Fatalf("expected 40 segments on narrow track, got %d", len(narrowSegs))
	}
	for i, seg := range narrowSegs {
		if seg.Width <= 0 {
			t.Fatalf("narrow segment %d has non-positive width: %+v", i, seg)
		}
		if i+1 < len(narrowSegs) && seg.X+seg.Width > narrowSegs[i+1].X+0.01 {
			t.Fatalf("narrow segments %d and %d overlap: %+v vs %+v", i, i+1, seg, narrowSegs[i+1])
		}
	}

	// 4. Hovered chapter index detection + segment height expansion math
	if got := HoveredChapterSegmentIndex(segs, segs[1].X+segs[1].Width/2); got != 1 {
		t.Fatalf("expected hovered index 1, got %d", got)
	}
	if got := HoveredChapterSegmentIndex(segs, segs[2].X+1); got != 2 {
		t.Fatalf("expected hovered index 2, got %d", got)
	}
	hoveredH := ChapterSegmentHeight(1, 3, 1, -1, 1, 1)
	unhoveredH := ChapterSegmentHeight(2, 3, 1, -1, 1, 1)
	if hoveredH <= unhoveredH+1.5 {
		t.Fatalf("expected hovered chapter taller than non-hovered: hovered=%.2f unhovered=%.2f", hoveredH, unhoveredH)
	}

	// 5. Rendered verification: transparent chapter gap + taller pixel height on hovered segment
	renderChapters := []model.Chapter{
		{Index: 0, Title: "Part 1", Time: 0},
		{Index: 1, Title: "Part 2", Time: 30},
		{Index: 2, Title: "Part 3", Time: 70},
	}
	showChapters := ui.NewSignal(true)
	tt := ui.NewTester(func() {
		ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(s.RGB(0, 0, 0)), s.Padding(12)).Children(func() {
			PlaySlider(PlaySliderProps{
				Position:     func() float64 { return 80 },
				Duration:     func() float64 { return 100 },
				Buffered:     func() float64 { return 90 },
				Chapters:     func() []model.Chapter { return renderChapters },
				ShowChapters: showChapters.Get,
				Palette:      func() theme.Palette { return theme.Dark },
			})
		})
	}, 424, 64)
	t.Cleanup(tt.Close)

	box, ok := tt.Find("Playback Position")
	if !ok {
		t.Fatal("Playback Position slider not found")
	}
	rSegs := ChapterSegments(renderChapters, 100, box.W, playSliderChapterGap)
	if len(rSegs) != 3 {
		t.Fatalf("expected 3 rendered segments, got %d", len(rSegs))
	}

	// Hover Chapter 1 (middle segment) and let animation settle
	ch1MidX := box.X + rSegs[1].X + rSegs[1].Width/2
	ch0MidX := box.X + rSegs[0].X + rSegs[0].Width/2
	gap01X := box.X + rSegs[0].X + rSegs[0].Width + (rSegs[1].X-(rSegs[0].X+rSegs[0].Width))/2
	tt.MoveTo(ui.Point{X: ch1MidX, Y: box.Y + box.H/2})
	tt.Advance(250 * time.Millisecond)
	if tt.Animating() {
		t.Fatal("expected zero idle animation ticks after PlaySlider hover settles")
	}

	img := tt.Image()
	if img == nil {
		t.Fatal("expected rendered slider frame")
	}
	countBrightRows := func(px int) int {
		rows := 0
		for y := int(box.Y); y < int(box.Y+box.H); y++ {
			c := img.RGBAAt(px, y)
			if c.R > 40 || c.G > 40 || c.B > 40 {
				rows++
			}
		}
		return rows
	}

	// Inter-chapter gap between Chapter 0 and Chapter 1 must remain transparent (pure black bg)
	if gapRows := countBrightRows(int(math.Round(float64(gap01X)))); gapRows != 0 {
		t.Fatalf("expected transparent gap at x=%.1f, got %d lit rows", gap01X, gapRows)
	}
	// Hovered Chapter 1 must render noticeably taller than non-hovered Chapter 0
	ch0Rows := countBrightRows(int(math.Round(float64(ch0MidX))))
	ch1Rows := countBrightRows(int(math.Round(float64(ch1MidX))))
	if ch1Rows <= ch0Rows+1 {
		t.Fatalf("expected hovered chapter 1 taller than non-hovered chapter 0: ch0=%dpx ch1=%dpx", ch0Rows, ch1Rows)
	}

	// Move hover to Chapter 0 -> Chapter 0 pops up while Chapter 1 shrinks back
	tt.MoveTo(ui.Point{X: ch0MidX, Y: box.Y + box.H/2})
	tt.Advance(250 * time.Millisecond)
	img = tt.Image()
	ch0RowsAfter := countBrightRows(int(math.Round(float64(ch0MidX))))
	ch1RowsAfter := countBrightRows(int(math.Round(float64(ch1MidX))))
	if ch0RowsAfter <= ch1RowsAfter+1 {
		t.Fatalf("expected hovered chapter 0 taller after hover move: ch0=%dpx ch1=%dpx", ch0RowsAfter, ch1RowsAfter)
	}

	showChapters.Set(false)
	tt.Frame()
	img = tt.Image()
	if gapRows := countBrightRows(int(math.Round(float64(gap01X)))); gapRows == 0 {
		t.Fatal("hidden chapters left a gap in the timeline")
	}

	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("untracked reads: %v", u)
	}
	if ow := tt.OwnedWrites(); len(ow) > 0 {
		t.Errorf("owned writes: %v", ow)
	}
}

func TestVolumeControlIconsAndMaxVolume1000(t *testing.T) {
	if got := VolumeIconName(0, false); got != "volume-mute" {
		t.Errorf("vol 0: got %q", got)
	}
	if got := VolumeIconName(80, true); got != "volume-mute" {
		t.Errorf("muted: got %q", got)
	}
	if got := VolumeIconName(30, false); got != "volume-low" {
		t.Errorf("vol 30: got %q", got)
	}
	if got := VolumeIconName(80, false); got != "volume" {
		t.Errorf("vol 80: got %q", got)
	}
	if got := ClampVolume(1200, 1000); got != 1000 {
		t.Errorf("clamp 1200: got %v", got)
	}

	vol := ui.NewSignal(100.0)
	maxVol := ui.NewSignal(500.0)
	muted := ui.NewSignal(false)

	tt := ui.NewTester(func() {
		ui.Row().Style(s.Padding(12)).Children(func() {
			VolumeControl(VolumeControlProps{
				Volume:         vol.Get,
				MaxVolume:      maxVol.Get,
				Muted:          muted.Get,
				OnToggleMute:   func() { muted.Set(!muted.Peek()) },
				OnVolumeChange: func(v float64) { vol.Set(v) },
			})
		})
	}, 220, 80)
	t.Cleanup(tt.Close)

	if err := tt.Click("Toggle Mute"); err != nil {
		t.Fatalf("click mute: %v", err)
	}
	if !muted.Peek() {
		t.Fatal("expected muted=true after toggle")
	}

	// Drag volume slider to right edge -> respects maxVolume=500
	muteBox, ok := tt.Find("Toggle Mute")
	if !ok {
		t.Fatal("Toggle Mute button not found")
	}
	box, ok := tt.Find("Volume")
	if !ok {
		t.Fatal("Volume slider not found")
	}
	// Verify horizontal single-row layout (mute icon left of slider, vertically centered)
	if box.X <= muteBox.X {
		t.Fatalf("expected Volume slider to the right of Toggle Mute button, got mute=%+v slider=%+v", muteBox, box)
	}
	muteCenterY := muteBox.Y + muteBox.H/2
	sliderCenterY := box.Y + box.H/2
	if math.Abs(float64(muteCenterY-sliderCenterY)) > 2.5 {
		t.Fatalf("expected Toggle Mute and Volume slider vertically aligned on one row, got muteY=%.1f sliderY=%.1f", muteCenterY, sliderCenterY)
	}
	tt.ClickAt(ui.Point{X: box.X + box.W - 2, Y: box.Y + box.H/2})
	if vol.Peek() < 400 {
		t.Fatalf("expected volume boosted near 500%%, got %.1f", vol.Peek())
	}
	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("untracked reads: %v", u)
	}
	if ow := tt.OwnedWrites(); len(ow) > 0 {
		t.Errorf("owned writes: %v", ow)
	}
}

func TestThumbnailPeekClampAndRender(t *testing.T) {
	// Clamping near left, right, center, and narrow containers
	if got := ClampPeekX(10, 140, 800, 10); got != 10 {
		t.Errorf("left clamp: expected 10, got %v", got)
	}
	if got := ClampPeekX(795, 140, 800, 10); got != 650 {
		t.Errorf("right clamp: expected 650, got %v", got)
	}
	if got := ClampPeekX(400, 140, 800, 10); got != 330 {
		t.Errorf("center: expected 330, got %v", got)
	}
	if got := ClampPeekX(50, 200, 180, 10); got != 0 {
		t.Errorf("narrow container clamp: expected 0, got %v", got)
	}

	// Build a decoded 16x9 RGBA thumbnail (warm teal frame)
	rgba := make([]byte, 16*9*4)
	for i := 0; i < len(rgba); i += 4 {
		rgba[i], rgba[i+1], rgba[i+2], rgba[i+3] = 40, 120, 150, 255
	}
	thumb := &model.Thumbnail{RealTime: 2193, Width: 16, Height: 9, RGBA: rgba}

	showThumb := ui.NewSignal(true)
	state := ui.NewSignalFunc(ThumbnailPeekState{
		Visible:      true,
		TimeSec:      36*60 + 33, // 36:33
		AnchorX:      260,
		AnchorY:      240,
		Thumbnail:    thumb,
		ChapterTitle: "Scaling to thousands of PRs",
	}, nil)

	tt := ui.NewTester(func() {
		ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(s.RGB(12, 12, 14))).Children(func() {
			ThumbnailPeekView(ThumbnailPeekProps{
				State:          state.Get,
				ContainerWidth: func() float32 { return 520 },
				ThumbWidth:     func() float32 { return 160 },
				ShowThumbnail:  showThumb.Get,
			})
		})
	}, 520, 280)
	t.Cleanup(tt.Close)

	// Settle entrance animation and verify zero idle ticks
	tt.Advance(400 * time.Millisecond)
	if tt.Animating() {
		t.Fatal("expected zero idle animation ticks after ThumbnailPeek entrance settles")
	}

	// 1. Chapter title above the thumbnail and timestamp below it
	if !tt.HasText("36:33") || !tt.HasText("Scaling to thousands of PRs") {
		t.Fatalf("expected timestamp 36:33 and chapter title, got texts=%v", tt.Texts())
	}
	if tt.HasText("Pull up for precise seeking") {
		t.Fatal("expected mobile-only seeking hint omitted on desktop")
	}
	frameBox, okF := tt.Find("Thumbnail Preview Frame")
	pillBox, okP := tt.Find("Time Preview Pill")
	if !okF || !okP {
		t.Fatalf("missing Thumbnail Preview Frame (%v) or Time Preview Pill (%v)", okF, okP)
	}
	gap := pillBox.Y - (frameBox.Y + frameBox.H)
	if math.Abs(float64(gap-thumbnailPeekStackGap)) > 1.5 {
		t.Fatalf("expected detached pill ~%.1fpx below thumbnail, got gap=%.2f (frame=%+v pill=%+v)",
			thumbnailPeekStackGap, gap, frameBox, pillBox)
	}
	frameCenterX := frameBox.X + frameBox.W/2
	pillCenterX := pillBox.X + pillBox.W/2
	if math.Abs(float64(frameCenterX-pillCenterX)) > 1.5 {
		t.Fatalf("expected pill horizontally centered beneath thumbnail: frameCenter=%.1f pillCenter=%.1f",
			frameCenterX, pillCenterX)
	}
	if chapBox, ok := tt.Find("Chapter Preview Pill"); !ok || chapBox.Y+chapBox.H > frameBox.Y {
		t.Fatalf("expected chapter title above the thumbnail: chapter=%+v frame=%+v", chapBox, frameBox)
	}

	img := tt.Image()
	if img == nil {
		t.Fatal("expected rendered frame")
	}
	if pixel := img.RGBAAt(int(frameCenterX), int(frameBox.Y+frameBox.H/2)); pixel.G < 100 || pixel.B < 130 {
		t.Fatalf("decoded image did not draw inside the preview, center pixel=%+v", pixel)
	}

	// 2. Timestamp-only pill (no chapter title): compact pill centered beneath thumbnail
	state.Set(ThumbnailPeekState{
		Visible:   true,
		TimeSec:   125, // 02:05
		AnchorX:   260,
		AnchorY:   240,
		Thumbnail: thumb,
	})
	tt.Frame()
	if !tt.HasText("02:05") || tt.HasText("Scaling to thousands of PRs") {
		t.Fatalf("expected timestamp-only 02:05, got texts=%v", tt.Texts())
	}
	compactPill, okP := tt.Find("Time Preview Pill")
	frameBox, okF = tt.Find("Thumbnail Preview Frame")
	if !okP || !okF {
		t.Fatalf("missing pill (%v) or frame (%v) in timestamp-only state", okP, okF)
	}

	if math.Abs(float64((frameBox.X+frameBox.W/2)-(compactPill.X+compactPill.W/2))) > 1.5 {
		t.Fatalf("expected compact pill centered under thumbnail: frame=%+v pill=%+v", frameBox, compactPill)
	}

	// Loading and failure keep the portrait frame and timeline labels in place.
	state.Set(ThumbnailPeekState{
		Visible:      true,
		TimeSec:      3725, // 01:02:05
		AnchorX:      260,
		AnchorY:      240,
		Thumbnail:    nil,
		Status:       ThumbnailPreviewLoading,
		VideoWidth:   9,
		VideoHeight:  16,
		ChapterTitle: "Act II",
	})
	tt.Frame()
	if _, ok := tt.Find("Thumbnail Placeholder"); !ok {
		t.Fatal("expected Thumbnail Placeholder while thumbnail frame is decoding")
	}
	loadingFrame, _ := tt.Find("Thumbnail Preview Frame")
	if !tt.HasText("Loading preview…") || math.Abs(float64(loadingFrame.W/loadingFrame.H)-9.0/16) > 0.02 {
		t.Fatalf("expected a loading portrait preview, frame=%+v texts=%q", loadingFrame, tt.Texts())
	}
	failed := state.Peek()
	failed.Status = ThumbnailPreviewFailed
	state.Set(failed)
	tt.Frame()
	failedFrame, _ := tt.Find("Thumbnail Preview Frame")
	if !tt.HasText("Couldn't load preview") || tt.HasText("Loading preview…") || failedFrame != loadingFrame {
		t.Fatalf("expected failure in the same frame, loading=%+v failure=%+v texts=%q", loadingFrame, failedFrame, tt.Texts())
	}
	if !tt.HasText("1:02:05") || !tt.HasText("Act II") {
		t.Fatalf("expected 1:02:05 and Act II during placeholder state, got texts=%v", tt.Texts())
	}
	tt.Advance(300 * time.Millisecond)
	if tt.Animating() {
		t.Fatal("expected zero idle animation ticks after the preview fails")
	}

	// 4. Thumbnails disabled (ShowThumbnail=false): renders detached TimePreviewView pill only
	showThumb.Set(false)
	tt.Frame()
	if _, ok := tt.Find("Thumbnail Preview Frame"); ok {
		t.Fatal("expected no Thumbnail Preview Frame when ShowThumbnail is false")
	}
	if _, ok := tt.Find("Time Preview Pill"); !ok {
		t.Fatal("expected standalone Time Preview Pill when ShowThumbnail is false")
	}

	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("untracked reads: %v", u)
	}
	if ow := tt.OwnedWrites(); len(ow) > 0 {
		t.Errorf("owned writes: %v", ow)
	}
}

func TestThumbnailPeekSizingLandscapePortraitAndNarrow(t *testing.T) {
	makeThumb := func(w, h int) *model.Thumbnail {
		rgba := make([]byte, w*h*4)
		for i := 0; i < len(rgba); i += 4 {
			rgba[i], rgba[i+1], rgba[i+2], rgba[i+3] = 50, 140, 200, 255
		}
		return &model.Thumbnail{RealTime: 42, Width: w, Height: h, RGBA: rgba}
	}
	landscape := makeThumb(16, 9)
	portrait := makeThumb(9, 16)

	// 1. Pure sizing math: legacy config (120/160) upgraded to ~280x158 for 16:9
	lw, lh := ThumbnailPeekSize(120, 1280, 16, 9)
	if math.Abs(float64(lw-280)) > 0.5 || math.Abs(float64(lh-157.5)) > 0.5 {
		t.Fatalf("expected legacy landscape ~280x157.5, got %.1fx%.1f", lw, lh)
	}
	// Default 320px config -> 320x180
	dw, dh := ThumbnailPeekSize(320, 1280, 16, 9)
	if math.Abs(float64(dw-320)) > 0.5 || math.Abs(float64(dh-180)) > 0.5 {
		t.Fatalf("expected 320px landscape 320x180, got %.1fx%.1f", dw, dh)
	}
	// Portrait 9:16 -> height capped at <= 210 while preserving portrait aspect ratio
	pw, ph := ThumbnailPeekSize(320, 1280, 9, 16)
	if ph > 210.01 || ph < 209 || pw >= ph {
		t.Fatalf("expected portrait height capped at 210 with portrait aspect, got %.1fx%.1f", pw, ph)
	}
	// Narrow stage -> width clamped cleanly to <= stageW - 24
	nw, nh := ThumbnailPeekSize(320, 240, 16, 9)
	if nw > 240-24+0.01 || nw < 215 || math.Abs(float64(nh-nw*9/16)) > 0.5 {
		t.Fatalf("expected narrow stage width <= 216 (stageW-24), got %.1fx%.1f", nw, nh)
	}

	// Rendered portrait previews keep their proportions in a tall window.
	stageW := ui.NewSignal(float32(520))
	state := ui.NewSignalFunc(ThumbnailPeekState{
		Visible:      true,
		TimeSec:      524, // 08:44
		AnchorX:      260,
		AnchorY:      320,
		Thumbnail:    landscape,
		ChapterTitle: "Intro: three demos",
	}, nil)

	tt := ui.NewTester(func() {
		ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(s.RGB(10, 10, 12))).Children(func() {
			ThumbnailPeekView(ThumbnailPeekProps{
				State:          state.Get,
				ContainerWidth: stageW.Get,
				ThumbWidth:     func() float32 { return 160 }, // legacy preference
				ShowThumbnail:  func() bool { return true },
			})
		})
	}, 520, 360)
	t.Cleanup(tt.Close)

	tt.Advance(400 * time.Millisecond)
	frameBox, okF := tt.Find("Thumbnail Preview Frame")
	pillBox, okP := tt.Find("Time Preview Pill")
	if !okF || !okP {
		t.Fatalf("missing frame (%v) or pill (%v)", okF, okP)
	}
	if math.Abs(float64(frameBox.W-280)) > 1.5 || math.Abs(float64(frameBox.H-157.5)) > 1.5 {
		t.Fatalf("expected rendered landscape frame ~280x157.5, got %.1fx%.1f", frameBox.W, frameBox.H)
	}
	if math.Abs(float64(pillBox.Y-(frameBox.Y+frameBox.H)-thumbnailPeekStackGap)) > 1.5 {
		t.Fatalf("expected 8px gap between frame and pill, got frame=%+v pill=%+v", frameBox, pillBox)
	}

	// Switch to portrait thumbnail -> height capped <= 210 and stays well-proportioned
	state.Set(ThumbnailPeekState{
		Visible:      true,
		TimeSec:      524,
		AnchorX:      260,
		AnchorY:      320,
		Thumbnail:    portrait,
		ChapterTitle: "Portrait Clip",
	})
	tt.Frame()
	pFrame, ok := tt.Find("Thumbnail Preview Frame")
	if !ok {
		t.Fatal("missing portrait Thumbnail Preview Frame")
	}
	if pFrame.H > 210.5 || pFrame.W >= pFrame.H {
		t.Fatalf("expected portrait frame height <= 210 and W < H, got %.1fx%.1f", pFrame.W, pFrame.H)
	}

	// Switch to narrow stage width (240px) with landscape thumbnail -> clamped <= 216px
	stageW.Set(240)
	state.Set(ThumbnailPeekState{
		Visible:      true,
		TimeSec:      524,
		AnchorX:      120,
		AnchorY:      320,
		Thumbnail:    landscape,
		ChapterTitle: "Narrow",
	})
	tt.Frame()
	nFrame, ok := tt.Find("Thumbnail Preview Frame")
	if !ok {
		t.Fatal("missing narrow Thumbnail Preview Frame")
	}
	if nFrame.W > 240-24+0.5 {
		t.Fatalf("expected narrow frame width <= 216, got %.1f", nFrame.W)
	}

	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("untracked reads: %v", u)
	}
	if ow := tt.OwnedWrites(); len(ow) > 0 {
		t.Errorf("owned writes: %v", ow)
	}
}

func TestTimePreviewViewStandalonePill(t *testing.T) {
	sec := ui.NewSignal(95.0)
	chapter := ui.NewSignal("")

	tt := ui.NewTester(func() {
		ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
			TimePreviewView(TimePreviewProps{
				TimeSec:      sec.Get,
				ChapterTitle: chapter.Get,
			})
		})
	}, 360, 100)
	t.Cleanup(tt.Close)

	if !tt.HasText("01:35") {
		t.Fatalf("expected 01:35, got texts=%v", tt.Texts())
	}
	pillOnly, ok := tt.Find("Time Preview Pill")
	if !ok {
		t.Fatal("Time Preview Pill not found")
	}

	chapter.Set("Opening Credits")
	tt.Frame()
	if !tt.HasText("01:35") || !tt.HasText("Opening Credits") {
		t.Fatalf("expected 01:35 + Opening Credits, got texts=%v", tt.Texts())
	}
	pillWithChap, _ := tt.Find("Time Preview Pill")
	if pillWithChap.W <= pillOnly.W+20 {
		t.Fatalf("expected chapter pill wider than timestamp-only pill: only=%.1f withChapter=%.1f",
			pillOnly.W, pillWithChap.W)
	}

	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("untracked reads: %v", u)
	}
	if ow := tt.OwnedWrites(); len(ow) > 0 {
		t.Errorf("owned writes: %v", ow)
	}
}

func TestOSDViewAndScreenshotReveal(t *testing.T) {
	rgba := make([]byte, 8*4*4)
	for i := 0; i < len(rgba); i += 4 {
		rgba[i], rgba[i+1], rgba[i+2], rgba[i+3] = 50, 150, 240, 255
	}
	visible := ui.NewSignal(true)
	msg := ui.NewSignalFunc(model.OSDMessage{
		Type:        model.OSDVolume,
		Text:        "75",
		Detail:      "Audio Boost",
		Progress:    0.75,
		HasProgress: true,
	}, nil)
	revealedPath := ""

	tt := ui.NewTester(func() {
		ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			OSDView(OSDProps{
				Message:        msg.Get,
				Visible:        visible.Get,
				Position:       func() OSDPosition { return OSDTopLeft },
				TextSize:       func() float32 { return 18 },
				UseLiquidGlass: func() bool { return true },
				OnRevealFile:   func(p string) { revealedPath = p },
				OnDismiss:      func() { visible.Set(false) },
			})
		})
	}, 520, 360)
	t.Cleanup(tt.Close)

	if !tt.HasText("Volume: 75%") {
		t.Fatalf("expected OSD text Volume: 75%%, got %v", tt.Texts())
	}

	// Switch to Screenshot OSD with thumbnail & click Reveal
	msg.Set(model.OSDMessage{
		Type:           model.OSDScreenshot,
		ScreenshotPath: "/tmp/shot-001.png",
		ScreenshotRGBA: rgba,
		ScreenshotW:    8,
		ScreenshotH:    4,
	})
	tt.Frame()
	if !tt.HasText("shot-001.png") {
		t.Fatalf("expected screenshot filename in OSD, got %v", tt.Texts())
	}
	if err := tt.Click("Reveal in File Manager"); err != nil {
		t.Fatalf("click reveal: %v", err)
	}
	if revealedPath != "/tmp/shot-001.png" || visible.Peek() {
		t.Fatalf("expected revealedPath=/tmp/shot-001.png visible=false, got %q visible=%v", revealedPath, visible.Peek())
	}
	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("untracked reads: %v", u)
	}
}

func TestBufferIndicatorAndAdditionalInfo(t *testing.T) {
	if got := FormatByteSize(2 * 1024 * 1024); got != "2.0 MB" {
		t.Errorf("FormatByteSize 2MB: got %q", got)
	}

	buffering := ui.NewSignal(true)
	fsInfo := ui.NewSignal(true)

	tt := ui.NewTesterWith(func() {
		ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			BufferIndicatorView(BufferIndicatorProps{
				Visible:        buffering.Get,
				PausedForCache: func() bool { return true },
				IsNetwork:      func() bool { return true },
				CacheUsed:      func() float64 { return 1536 * 1024 },
				CacheDuration:  func() float64 { return 3.2 },
				BufferPercent:  func() int { return 64 },
			})
			AdditionalInfoView(AdditionalInfoProps{
				Visible:   fsInfo.Get,
				Title:     func() string { return "Interstellar.mkv" },
				OnBattery: func() bool { return true },
			})
		})
	}, 640, 360, ui.TesterOptions{
		Dark: true,
		Now:  time.Date(2026, 6, 15, 21, 45, 0, 0, time.UTC),
	})
	t.Cleanup(tt.Close)

	if !tt.HasText("Buffering… 64%") {
		t.Errorf("expected buffering percentage, got %v", tt.Texts())
	}
	if !tt.HasText("1.5 MB (3.2s)") {
		t.Errorf("expected cache detail, got %v", tt.Texts())
	}
	if !tt.HasText("Interstellar.mkv") || !tt.HasText("21:45") || !tt.HasText("Battery") {
		t.Errorf("expected fullscreen info card texts, got %v", tt.Texts())
	}

	// Advance virtual clock to verify spinner animates and clock updates cleanly
	tt.Advance(200 * time.Millisecond)
	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("untracked reads: %v", u)
	}
}

func TestBufferIndicatorAndAdditionalInfoLightModeContrast(t *testing.T) {
	maxLumaInRect := func(img interface{ RGBAAt(x, y int) color.RGBA }, r ui.Rect) float64 {
		var best float64
		for y := int(r.Y); y < int(r.Y+r.H); y++ {
			for x := int(r.X); x < int(r.X+r.W); x++ {
				if l := pixelLuma(img.RGBAAt(x, y)); l > best {
					best = l
				}
			}
		}
		return best
	}

	for _, tc := range []struct {
		name     string
		useGlass bool
	}{
		{name: "fallback", useGlass: false},
		{name: "liquid_glass", useGlass: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tt := ui.NewTesterWith(func() {
				// Video backdrop behind the dark cinema HUD cards.
				ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(s.RGB(28, 72, 138))).Children(func() {
					BufferIndicatorView(BufferIndicatorProps{
						Visible:        func() bool { return true },
						PausedForCache: func() bool { return true },
						IsNetwork:      func() bool { return true },
						CacheUsed:      func() float64 { return 987 * 1024 },
						CacheDuration:  func() float64 { return 3.0 },
						BufferPercent:  func() int { return 37 },
						UseLiquidGlass: func() bool { return tc.useGlass },
						Palette:        func() theme.Palette { return theme.Light },
					})
					AdditionalInfoView(AdditionalInfoProps{
						Visible:        func() bool { return true },
						Title:          func() string { return "Interstellar.mkv" },
						OnBattery:      func() bool { return true },
						UseLiquidGlass: func() bool { return tc.useGlass },
						Palette:        func() theme.Palette { return theme.Light },
					})
				})
			}, 640, 360, ui.TesterOptions{
				Dark: false,
				Now:  time.Date(2026, 6, 15, 21, 45, 0, 0, time.UTC),
			})
			t.Cleanup(tt.Close)
			tt.Advance(100 * time.Millisecond)

			img := tt.Image()
			if img == nil {
				t.Fatal("expected rendered image")
			}

			primaryRect, ok := tt.Find("Buffering… 37%")
			if !ok {
				t.Fatalf("buffer primary label not found: %v", tt.Texts())
			}
			if got := maxLumaInRect(img, primaryRect); got < 180 {
				t.Errorf("buffer primary label must stay crisp white in Light mode: max luma %.1f < 180 (rect %+v)", got, primaryRect)
			}

			detailRect, ok := tt.Find("987 KB (3.0s)")
			if !ok {
				t.Fatalf("buffer detail label not found: %v", tt.Texts())
			}
			if got := maxLumaInRect(img, detailRect); got < 120 {
				t.Errorf("buffer detail label must stay legible light gray in Light mode: max luma %.1f < 120 (rect %+v)", got, detailRect)
			}

			// Spinner is centered directly above the primary label (24x24 with 6px gap).
			spinnerRect := ui.Rect{
				X: primaryRect.X + primaryRect.W/2 - 14,
				Y: primaryRect.Y - 34,
				W: 28,
				H: 28,
			}
			if got := maxLumaInRect(img, spinnerRect); got < 180 {
				t.Errorf("buffer spinner must stay crisp white in Light mode: max luma %.1f < 180 (rect %+v)", got, spinnerRect)
			}

			for _, check := range []struct {
				text    string
				minLuma float64
			}{
				{text: "Interstellar.mkv", minLuma: 180},
				{text: "21:45", minLuma: 180},
				{text: "Battery", minLuma: 120},
			} {
				r, ok := tt.Find(check.text)
				if !ok {
					t.Fatalf("additional info label %q not found: %v", check.text, tt.Texts())
				}
				if got := maxLumaInRect(img, r); got < check.minLuma {
					t.Errorf("additional info %q must stay light on dark HUD in Light mode: max luma %.1f < %.1f (rect %+v)", check.text, got, check.minLuma, r)
				}
			}

			if u := tt.Untracked(); len(u) > 0 {
				t.Errorf("untracked reads: %v", u)
			}
		})
	}
}

func TestQuickSettingsPopoverLocalizesSubtitleLanguageTags(t *testing.T) {
	tt := ui.NewTester(func() {
		QuickSettingsPopoverContent(ui.Column(), QuickSettingsPopoverProps{
			Page: ui.NewSignal(QuickSettingsPagePrimarySub),
			SubTracks: func() []model.Track {
				return []model.Track{
					{ID: 1, Type: model.TrackSub, Lang: "zh-Hans"},
					{ID: 2, Type: model.TrackSub, Lang: "en-US"},
				}
			},
		})
	}, 360, 460)
	t.Cleanup(tt.Close)
	for _, name := range []string{"Chinese", "English"} {
		if _, ok := tt.Find(name); !ok {
			t.Fatalf("subtitle language %q missing from %v", name, tt.Texts())
		}
	}
}

func TestQuickSettingsPopoverCascadingSubtitles(t *testing.T) {
	page := ui.NewSignal(QuickSettingsPageRoot)
	snap := ui.NewSignalFunc(struct {
		Pos    float64
		SID    int
		SecSID int
		SubVis bool
		SecVis bool
	}{
		Pos:    1.0,
		SID:    1,
		SecSID: 0,
		SubVis: true,
		SecVis: false,
	}, nil)

	tracks := []model.Track{
		{ID: 1, Type: model.TrackSub, Title: "English", Lang: "en"},
		{ID: 2, Type: model.TrackSub, Title: "Chinese", Lang: "zh"},
	}

	var loadExternalCalled, searchOnlineCalled bool

	tt := ui.NewTester(func() {
		panel := ui.Column()
		QuickSettingsPopoverContent(panel, QuickSettingsPopoverProps{
			Page:           page,
			UseLiquidGlass: func() bool { return true },
			AudioSummary:   func() string { return "English" },
			PrimarySubSummary: func() string {
				st := snap.Get()
				if !st.SubVis || st.SID <= 0 {
					return "Off"
				}
				for _, tr := range tracks {
					if tr.ID == st.SID {
						return tr.Title
					}
				}
				return "Off"
			},
			SecondarySubSummary: func() string {
				st := snap.Get()
				if !st.SecVis || st.SecSID <= 0 {
					return "Off"
				}
				for _, tr := range tracks {
					if tr.ID == st.SecSID {
						return tr.Title
					}
				}
				return "Off"
			},
			SubTracks: func() []model.Track {
				_ = snap.Get()
				return tracks
			},
			SecondSubTracks: func() []model.Track {
				_ = snap.Get()
				return tracks
			},
			SID:              func() int { return snap.Get().SID },
			SecondSID:        func() int { return snap.Get().SecSID },
			SubVisible:       func() bool { return snap.Get().SubVis },
			SecondSubVisible: func() bool { return snap.Get().SecVis },
			OnSelectPrimarySub: func(id int) {
				st := snap.Peek()
				if id <= 0 {
					st.SubVis = false
					st.SID = 0
				} else {
					st.SubVis = true
					st.SID = id
				}
				snap.Set(st)
			},
			OnSelectSecondarySub: func(id int) {
				st := snap.Peek()
				if id <= 0 {
					st.SecVis = false
					st.SecSID = 0
				} else {
					st.SecVis = true
					st.SecSID = id
				}
				snap.Set(st)
			},
			OnLoadExternalSub: func() { loadExternalCalled = true },
			OnSearchOnlineSub: func() { searchOnlineCalled = true },
		})
	}, 360, 460)
	t.Cleanup(tt.Close)

	// Root level displays Primary Subtitle & Secondary Subtitle, and omits Always on Top / PiP / Playback Speed.
	if !tt.HasText("Primary Subtitle") || !tt.HasText("Secondary Subtitle") || !tt.HasText("English") {
		t.Fatalf("expected Root subtitle entries, got %v", tt.Texts())
	}
	for _, forbidden := range []string{"Always on Top", "Picture in Picture", "Playback Speed"} {
		if tt.HasText(forbidden) {
			t.Fatalf("did not expect %q inside Quick Settings Popover, texts=%v", forbidden, tt.Texts())
		}
	}

	// Drill down into Primary Subtitle submenu.
	if err := tt.Click("Primary Subtitle"); err != nil {
		t.Fatalf("click Primary Subtitle: %v", err)
	}
	if page.Peek() != QuickSettingsPagePrimarySub {
		t.Fatalf("page = %v, want QuickSettingsPagePrimarySub", page.Peek())
	}
	if !tt.HasText("Off") || !tt.HasText("Chinese") || !tt.HasText("Load External Subtitle…") || !tt.HasText("Search Online Subtitles…") {
		t.Fatalf("missing Primary Subtitle submenu items: %v", tt.Texts())
	}

	// Hover Chinese row and fire 10 consecutive playback Position ticks while hovering & between Press and Release.
	chBox, ok := tt.Find("Chinese")
	if !ok {
		t.Fatal("Chinese subtitle row not found")
	}
	chPt := ui.Point{X: chBox.X + chBox.W/2, Y: chBox.Y + chBox.H/2}
	tt.MoveTo(chPt)
	tt.Frame()
	remakeMark := len(tt.Remakes())
	for i := 1; i <= 5; i++ {
		st := snap.Peek()
		st.Pos = 1.0 + float64(i)*0.1
		snap.Set(st)
		tt.Frame()
	}
	tt.Press(chPt, 0)
	for i := 6; i <= 10; i++ {
		st := snap.Peek()
		st.Pos = 1.0 + float64(i)*0.1
		snap.Set(st)
		tt.Frame()
	}
	tt.Release(chPt)
	tt.Frame()
	for _, r := range tt.Remakes()[remakeMark:] {
		if r.Remade() {
			t.Fatalf("subtitle rows remade during 10Hz playback ticks / click: %s made %d nodes (%s)", r.At, r.Made, r.Cause)
		}
	}
	if st := snap.Peek(); st.SID != 2 || !st.SubVis {
		t.Fatalf("expected primary SID=2 visible=true after click across ticks, got SID=%d vis=%v", st.SID, st.SubVis)
	}

	if err := tt.Click("Off"); err != nil {
		t.Fatalf("click Off: %v", err)
	}
	if st := snap.Peek(); st.SID != 0 || st.SubVis {
		t.Fatalf("expected primary off, got SID=%d vis=%v", st.SID, st.SubVis)
	}
	if err := tt.Click("Load External Subtitle…"); err != nil {
		t.Fatalf("click Load External Subtitle: %v", err)
	}
	if !loadExternalCalled {
		t.Fatal("expected OnLoadExternalSub callback to fire")
	}
	if err := tt.Click("Search Online Subtitles…"); err != nil {
		t.Fatalf("click Search Online Subtitles: %v", err)
	}
	if !searchOnlineCalled {
		t.Fatal("expected OnSearchOnlineSub callback to fire")
	}

	// Click Back -> return to Root.
	if err := tt.Click("Back"); err != nil {
		t.Fatalf("click Back from Primary Subtitle: %v", err)
	}
	if page.Peek() != QuickSettingsPageRoot {
		t.Fatalf("expected return to Root, got %v", page.Peek())
	}

	// Drill down into Secondary Subtitle submenu and click Chinese across 10 playback ticks.
	if err := tt.Click("Secondary Subtitle"); err != nil {
		t.Fatalf("click Secondary Subtitle: %v", err)
	}
	if page.Peek() != QuickSettingsPageSecondarySub {
		t.Fatalf("page = %v, want QuickSettingsPageSecondarySub", page.Peek())
	}
	secBox, ok := tt.Find("Chinese")
	if !ok {
		t.Fatal("Secondary Chinese subtitle row not found")
	}
	secPt := ui.Point{X: secBox.X + secBox.W/2, Y: secBox.Y + secBox.H/2}
	tt.MoveTo(secPt)
	tt.Frame()
	secRemakeMark := len(tt.Remakes())
	tt.Press(secPt, 0)
	for i := 1; i <= 10; i++ {
		st := snap.Peek()
		st.Pos = 2.0 + float64(i)*0.1
		snap.Set(st)
		tt.Frame()
	}
	tt.Release(secPt)
	tt.Frame()
	for _, r := range tt.Remakes()[secRemakeMark:] {
		if r.Remade() {
			t.Fatalf("secondary subtitle rows remade during playback ticks / click: %s made %d nodes (%s)", r.At, r.Made, r.Cause)
		}
	}
	if st := snap.Peek(); st.SecSID != 2 || !st.SecVis {
		t.Fatalf("expected secondary SID=2 visible=true, got SID=%d vis=%v", st.SecSID, st.SecVis)
	}
	if err := tt.Click("Back"); err != nil {
		t.Fatalf("click Back from Secondary Subtitle: %v", err)
	}
	if !tt.HasText("Chinese") {
		t.Fatalf("expected Root to reflect Secondary Subtitle summary Chinese, texts=%v", tt.Texts())
	}

	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("untracked reads: %v", u)
	}
	if ow := tt.OwnedWrites(); len(ow) > 0 {
		t.Errorf("owned writes: %v", ow)
	}
}

func TestQuickSettingsPopoverCascadingTransitionAnimation(t *testing.T) {
	open := ui.NewSignal(false)
	page := ui.NewSignal(QuickSettingsPageRoot)
	tracks := []model.Track{
		{ID: 1, Type: model.TrackSub, Title: "English", Lang: "en"},
	}
	selectedPrimary := -1

	tt := ui.NewTester(func() {
		ui.Box().Style(
			s.Width(s.Fill),
			s.Height(s.Fill),
			s.Background(s.RGB(10, 12, 16)),
		).Children(func() {
			gear := ui.ButtonBase().
				Label("Quick Settings").
				Style(s.Of(
					s.Position(s.Absolute),
					s.Right(24),
					s.Bottom(18),
					s.Width(32),
					s.Height(32),
				)).
				OnClick(func() {
					page.Set(QuickSettingsPageRoot)
					open.Set(!open.Peek())
				})

			ui.PopoverBase(gear, open, func(panel ui.Element) {
				QuickSettingsPopoverContent(panel, QuickSettingsPopoverProps{
					Page:                page,
					UseLiquidGlass:      func() bool { return false },
					AudioSummary:        func() string { return "English" },
					PrimarySubSummary:   func() string { return "English" },
					SecondarySubSummary: func() string { return "Off" },
					SubTracks:           func() []model.Track { return tracks },
					SecondSubTracks:     func() []model.Track { return tracks },
					SID:                 func() int { return 1 },
					SubVisible:          func() bool { return true },
					OnSelectPrimarySub:  func(id int) { selectedPrimary = id },
				})
			}, ui.Placement{Side: ui.SideTop, Align: s.End, Offset: 12, EdgeMargin: 10})
		})
	}, 420, 480)
	t.Cleanup(tt.Close)

	// Open popover on Root and settle its initial entrance animation.
	if err := tt.Click("Quick Settings"); err != nil {
		t.Fatalf("open Quick Settings popover: %v", err)
	}
	tt.Advance(500 * time.Millisecond)
	if tt.Animating() || tt.FrameRequested() {
		t.Fatalf("expected settled idle state after open: animating=%v frameReq=%v", tt.Animating(), tt.FrameRequested())
	}

	rootPanel, ok := tt.Find("Quick Settings Popover")
	if !ok {
		t.Fatal("Quick Settings Popover not found when open")
	}
	rootBottom := rootPanel.Y + rootPanel.H
	rootRowSettled, ok := tt.Find("Primary Subtitle")
	if !ok {
		t.Fatal("Primary Subtitle row not found on Root")
	}

	// Capture pure background sample outside left/right edges of popover to verify Overflow(Clip).
	outsideLeftX := int(rootPanel.X) - 6
	outsideRightX := int(rootPanel.X+rootPanel.W) + 6
	if outsideLeftX < 2 || outsideRightX >= 418 {
		t.Fatalf("unexpected popover X bounds for clip check: %+v", rootPanel)
	}
	sampleRowY := int(rootPanel.Y + rootPanel.H - 40)

	// 1. Drill forward: Root -> Primary Subtitle (shorter height: no extra actions + 1 track).
	beforeImg := tt.Image()
	page.Set(QuickSettingsPagePrimarySub)
	tt.Frame()

	var fwdHeights []float32
	var fwdBackXs []float32
	var fwdMidImgChanged bool
	var exitPeakLumaEarly, exitPeakLumaMid, exitPeakLumaLate int
	var exitRightXEarly, exitRightXMid int
	var enterPeakLumaEarly, enterPeakLumaMid, enterPeakLumaSettled int
	for step := 0; step < 16; step++ {
		pBox, ok := tt.Find("Quick Settings Popover")
		if !ok {
			t.Fatalf("step %d: popover missing during forward transition", step)
		}
		if math.Abs(float64((pBox.Y+pBox.H)-rootBottom)) > 1.0 {
			t.Fatalf("step %d: bottom edge drifted during forward height morph: got %.2f, want %.2f (box=%+v)",
				step, pBox.Y+pBox.H, rootBottom, pBox)
		}
		bBox, ok := tt.Find("Back")
		if !ok {
			t.Fatalf("step %d: incoming Back row missing during forward transition", step)
		}
		fwdHeights = append(fwdHeights, pBox.H)
		fwdBackXs = append(fwdBackXs, bBox.X)

		// Sample peak luminance and rightmost bright pixel (outgoing row chevron/summary) in the
		// upper strip strictly above incoming Back row, where ONLY the outgoing Root page paints.
		measureExitStrip := func() (peak int, maxX int) {
			img := tt.Image()
			if img == nil {
				return 0, 0
			}
			y0 := int(pBox.Y) + 12
			y1 := int(bBox.Y) - 4
			if y1 <= y0+2 {
				return 0, 0
			}
			for y := y0; y < y1; y++ {
				for x := int(pBox.X) + 8; x < int(pBox.X+pBox.W)-8; x++ {
					c := img.RGBAAt(x, y)
					luma := int(c.R) + int(c.G) + int(c.B)
					if luma > peak {
						peak = luma
					}
					if luma > 130 && x > maxX {
						maxX = x
					}
				}
			}
			return peak, maxX
		}
		// Sample peak luminance inside incoming Back header row to verify smooth fade-in opacity.
		measureBackRowPeak := func() int {
			img := tt.Image()
			if img == nil {
				return 0
			}
			peak := 0
			x0 := max(int(pBox.X)+8, int(bBox.X))
			x1 := min(int(pBox.X+pBox.W)-8, int(bBox.X+bBox.W))
			for y := int(bBox.Y) + 4; y < int(bBox.Y+bBox.H)-4; y++ {
				for x := x0; x < x1; x++ {
					c := img.RGBAAt(x, y)
					if luma := int(c.R) + int(c.G) + int(c.B); luma > peak {
						peak = luma
					}
				}
			}
			return peak
		}
		switch step {
		case 0:
			exitPeakLumaEarly, exitRightXEarly = measureExitStrip()
			enterPeakLumaEarly = measureBackRowPeak()
		case 3:
			exitPeakLumaMid, exitRightXMid = measureExitStrip()
			enterPeakLumaMid = measureBackRowPeak()
		case 11:
			exitPeakLumaLate, _ = measureExitStrip()
		}

		if step == 2 || step == 3 {
			midImg := tt.Image()
			if midImg != nil && beforeImg != nil {
				leftPx := midImg.RGBAAt(outsideLeftX, sampleRowY)
				rightPx := midImg.RGBAAt(outsideRightX, sampleRowY)
				// Background is RGB(10, 12, 16) plus faint popover shadow; bright row text/fill must never bleed out.
				if leftPx.R > 40 || rightPx.R > 40 {
					t.Fatalf("step %d: sliding page bled outside clipped popover bounds: left=%+v right=%+v", step, leftPx, rightPx)
				}
				diff := 0
				for y := int(pBox.Y) + 12; y < int(pBox.Y+pBox.H)-12; y += 4 {
					for x := int(pBox.X) + 12; x < int(pBox.X+pBox.W)-12; x += 4 {
						if midImg.RGBAAt(x, y) != beforeImg.RGBAAt(x, y) {
							diff++
						}
					}
				}
				if diff > 0 {
					fwdMidImgChanged = true
				}
			}
		}
		tt.Frame()
	}

	tt.Advance(300 * time.Millisecond)
	if tt.Animating() || tt.FrameRequested() {
		t.Fatalf("expected zero idle animation ticks after forward transition settles: animating=%v frameReq=%v",
			tt.Animating(), tt.FrameRequested())
	}

	subPanel, ok := tt.Find("Quick Settings Popover")
	if !ok {
		t.Fatal("Quick Settings Popover missing after forward transition")
	}
	subBackSettled, ok := tt.Find("Back")
	if !ok {
		t.Fatal("Back row missing after forward transition")
	}
	if img := tt.Image(); img != nil {
		for y := int(subBackSettled.Y) + 4; y < int(subBackSettled.Y+subBackSettled.H)-4; y++ {
			for x := int(subBackSettled.X); x < int(subBackSettled.X+subBackSettled.W); x++ {
				c := img.RGBAAt(x, y)
				if luma := int(c.R) + int(c.G) + int(c.B); luma > enterPeakLumaSettled {
					enterPeakLumaSettled = luma
				}
			}
		}
	}
	if rootPanel.H-subPanel.H < 40 {
		t.Fatalf("expected noticeable height delta between Root (%.1f) and PrimarySub (%.1f)", rootPanel.H, subPanel.H)
	}
	if !fwdMidImgChanged {
		t.Fatal("expected mid-transition rendered pixels to update smoothly during forward cross-slide")
	}
	// Verify outgoing Root page stays mounted, glides LEFT, and fades out smoothly.
	if exitPeakLumaEarly < 350 || exitPeakLumaMid >= exitPeakLumaEarly || exitPeakLumaMid <= 90 {
		t.Fatalf("expected outgoing Root page to fade smoothly over exit frames: earlyLuma=%d midLuma=%d lateLuma=%d",
			exitPeakLumaEarly, exitPeakLumaMid, exitPeakLumaLate)
	}
	if exitRightXMid >= exitRightXEarly-2 {
		t.Fatalf("expected outgoing Root page to glide LEFT while exiting: earlyMaxX=%d midMaxX=%d",
			exitRightXEarly, exitRightXMid)
	}
	// Verify incoming PrimarySub page fades in smoothly rather than snapping opaque on frame 0.
	if enterPeakLumaEarly >= enterPeakLumaSettled-40 || enterPeakLumaMid <= enterPeakLumaEarly {
		t.Fatalf("expected incoming PrimarySub opacity to ramp smoothly: early=%d mid=%d settled=%d",
			enterPeakLumaEarly, enterPeakLumaMid, enterPeakLumaSettled)
	}

	// Verify smooth intermediate heights (never instant jump, zero overshoot below subPanel.H).
	fwdMidHeights := 0
	for i, h := range fwdHeights {
		if h < subPanel.H-0.5 || h > rootPanel.H+0.5 {
			t.Fatalf("forward height overshoot at step %d: h=%.2f outside [%.2f, %.2f] (all=%v)",
				i, h, subPanel.H, rootPanel.H, fwdHeights)
		}
		if h < rootPanel.H-2 && h > subPanel.H+2 {
			fwdMidHeights++
		}
		if i > 0 && h > fwdHeights[i-1]+0.5 {
			t.Fatalf("forward height not monotonically decreasing at step %d: %.2f -> %.2f", i, fwdHeights[i-1], h)
		}
	}
	if fwdMidHeights < 3 {
		t.Fatalf("expected smooth multi-frame forward height interpolation, got only %d intermediate frames: %v",
			fwdMidHeights, fwdHeights)
	}

	// Verify incoming PrimarySub slides smoothly from right (X > settled) to settled X with zero overshoot.
	fwdMidXs := 0
	for i, x := range fwdBackXs {
		if x < subBackSettled.X-0.5 {
			t.Fatalf("forward slide X overshot left of settled X at step %d: x=%.2f settled=%.2f (all=%v)",
				i, x, subBackSettled.X, fwdBackXs)
		}
		if x > subBackSettled.X+1.5 {
			fwdMidXs++
		}
		if i > 0 && x > fwdBackXs[i-1]+0.5 {
			t.Fatalf("forward slide X not monotonically moving left at step %d: %.2f -> %.2f", i, fwdBackXs[i-1], x)
		}
	}
	if fwdMidXs < 3 {
		t.Fatalf("expected smooth multi-frame forward X-slide from right, got only %d intermediate frames: settled=%.2f xs=%v",
			fwdMidXs, subBackSettled.X, fwdBackXs)
	}

	// Verify clicks on incoming page work cleanly while outgoing page never intercepts input.
	if err := tt.Click("Off"); err != nil {
		t.Fatalf("click Off on PrimarySub: %v", err)
	}
	if selectedPrimary != 0 {
		t.Fatalf("expected OnSelectPrimarySub(0), got %d", selectedPrimary)
	}

	// 2. Navigate back: Primary Subtitle -> Root (exact mirror reverse).
	page.Set(QuickSettingsPageRoot)
	tt.Frame()

	var backHeights []float32
	var backRootXs []float32
	for step := 0; step < 16; step++ {
		pBox, ok := tt.Find("Quick Settings Popover")
		if !ok {
			t.Fatalf("back step %d: popover missing", step)
		}
		if math.Abs(float64((pBox.Y+pBox.H)-rootBottom)) > 1.0 {
			t.Fatalf("back step %d: bottom edge drifted during backward height morph: got %.2f, want %.2f (box=%+v)",
				step, pBox.Y+pBox.H, rootBottom, pBox)
		}
		rBox, ok := tt.Find("Primary Subtitle")
		if !ok {
			t.Fatalf("back step %d: incoming Root row missing", step)
		}
		backHeights = append(backHeights, pBox.H)
		backRootXs = append(backRootXs, rBox.X)
		tt.Frame()
	}

	tt.Advance(300 * time.Millisecond)
	if tt.Animating() || tt.FrameRequested() {
		t.Fatalf("expected zero idle animation ticks after backward transition settles: animating=%v frameReq=%v",
			tt.Animating(), tt.FrameRequested())
	}

	rootPanelBack, ok := tt.Find("Quick Settings Popover")
	if !ok {
		t.Fatal("Quick Settings Popover missing after back transition")
	}
	if math.Abs(float64(rootPanelBack.H-rootPanel.H)) > 0.5 {
		t.Fatalf("expected Root height restored to %.1f, got %.1f", rootPanel.H, rootPanelBack.H)
	}

	// Verify smooth backward height growth (never instant jump, zero overshoot above rootPanel.H).
	backMidHeights := 0
	for i, h := range backHeights {
		if h < subPanel.H-0.5 || h > rootPanel.H+0.5 {
			t.Fatalf("backward height overshoot at step %d: h=%.2f outside [%.2f, %.2f] (all=%v)",
				i, h, subPanel.H, rootPanel.H, backHeights)
		}
		if h > subPanel.H+2 && h < rootPanel.H-2 {
			backMidHeights++
		}
		if i > 0 && h < backHeights[i-1]-0.5 {
			t.Fatalf("backward height not monotonically increasing at step %d: %.2f -> %.2f", i, backHeights[i-1], h)
		}
	}
	if backMidHeights < 3 {
		t.Fatalf("expected smooth multi-frame backward height interpolation, got only %d intermediate frames: %v",
			backMidHeights, backHeights)
	}

	// Verify incoming Root slides smoothly from left (X < settled) to settled X with zero overshoot.
	backMidXs := 0
	for i, x := range backRootXs {
		if x > rootRowSettled.X+0.5 {
			t.Fatalf("backward slide X overshot right of settled X at step %d: x=%.2f settled=%.2f (all=%v)",
				i, x, rootRowSettled.X, backRootXs)
		}
		if x < rootRowSettled.X-1.5 {
			backMidXs++
		}
		if i > 0 && x < backRootXs[i-1]-0.5 {
			t.Fatalf("backward slide X not monotonically moving right at step %d: %.2f -> %.2f", i, backRootXs[i-1], x)
		}
	}
	if backMidXs < 3 {
		t.Fatalf("expected smooth multi-frame backward X-slide from left, got only %d intermediate frames: settled=%.2f xs=%v",
			backMidXs, rootRowSettled.X, backRootXs)
	}

	// 3. Rapid mid-flight reversal: Root -> PrimarySub -> back to Root after 48ms must stay anchored and settle cleanly.
	page.Set(QuickSettingsPagePrimarySub)
	tt.Advance(48 * time.Millisecond)
	page.Set(QuickSettingsPageRoot)
	for step := 0; step < 6; step++ {
		tt.Frame()
		if pBox, ok := tt.Find("Quick Settings Popover"); ok {
			if math.Abs(float64((pBox.Y+pBox.H)-rootBottom)) > 1.0 {
				t.Fatalf("reversal step %d: bottom edge drifted: got %.2f, want %.2f", step, pBox.Y+pBox.H, rootBottom)
			}
		}
	}
	tt.Advance(400 * time.Millisecond)
	if tt.Animating() || tt.FrameRequested() {
		t.Fatalf("expected zero idle ticks after rapid reversal settles: animating=%v frameReq=%v",
			tt.Animating(), tt.FrameRequested())
	}
	if pBox, ok := tt.Find("Quick Settings Popover"); !ok || math.Abs(float64(pBox.H-rootPanel.H)) > 0.5 {
		t.Fatalf("expected Root height restored after rapid reversal: ok=%v box=%+v wantH=%.1f", ok, pBox, rootPanel.H)
	}

	// Closing the popover settles with zero lingering animations.
	open.Set(false)
	tt.Advance(300 * time.Millisecond)
	if tt.Animating() || tt.FrameRequested() {
		t.Fatalf("expected zero idle ticks after popover closes: animating=%v frameReq=%v",
			tt.Animating(), tt.FrameRequested())
	}

	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("untracked reads: %v", u)
	}
	if ow := tt.OwnedWrites(); len(ow) > 0 {
		t.Errorf("owned writes: %v", ow)
	}
}

func TestQuickSettingsPopoverDirectOpenPrimaryNoSidewaysSlide(t *testing.T) {
	open := ui.NewSignal(false)
	page := ui.NewSignal(QuickSettingsPagePrimarySub)
	tracks := []model.Track{
		{ID: 1, Type: model.TrackSub, Title: "English", Lang: "en"},
		{ID: 2, Type: model.TrackSub, Title: "Japanese", Lang: "ja"},
	}

	tt := ui.NewTester(func() {
		ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			ccBtn := ui.ButtonBase().
				Label("Subtitles").
				Style(s.Of(
					s.Position(s.Absolute),
					s.Right(24),
					s.Bottom(18),
					s.Width(32),
					s.Height(32),
				)).
				OnClick(func() {
					page.Set(QuickSettingsPagePrimarySub)
					open.Set(true)
				})

			ui.PopoverBase(ccBtn, open, func(panel ui.Element) {
				QuickSettingsPopoverContent(panel, QuickSettingsPopoverProps{
					Page:           page,
					UseLiquidGlass: func() bool { return false },
					SubTracks:      func() []model.Track { return tracks },
					SID:            func() int { return 1 },
					SubVisible:     func() bool { return true },
				})
			}, ui.Placement{Side: ui.SideTop, Align: s.End, Offset: 12, EdgeMargin: 10})
		})
	}, 420, 480)
	t.Cleanup(tt.Close)

	// Open directly on Primary Subtitle (simulating clicking the CC button).
	if err := tt.Click("Subtitles"); err != nil {
		t.Fatalf("click Subtitles: %v", err)
	}

	// Capture center-X of the Back row relative to the popover panel center-X on opening frames.
	// CinemaPopoverAnim scales the panel symmetrically, so any sideways page enter slide (+24px)
	// would show up immediately as a large positive delta between row center and panel center.
	var openDeltas []float32
	for step := 0; step < 6; step++ {
		pBox, okP := tt.Find("Quick Settings Popover")
		bBox, okB := tt.Find("Back")
		if !okP || !okB {
			t.Fatalf("step %d: missing popover (%v) or Back (%v) on direct open", step, okP, okB)
		}
		pCenterX := pBox.X + pBox.W/2
		bCenterX := bBox.X + bBox.W/2
		openDeltas = append(openDeltas, bCenterX-pCenterX)
		tt.Frame()
	}

	tt.Advance(500 * time.Millisecond)
	if tt.Animating() || tt.FrameRequested() {
		t.Fatalf("expected idle after direct open settles: animating=%v frameReq=%v", tt.Animating(), tt.FrameRequested())
	}

	pSettled, _ := tt.Find("Quick Settings Popover")
	bSettled, _ := tt.Find("Back")
	settledDelta := (bSettled.X + bSettled.W/2) - (pSettled.X + pSettled.W/2)
	for i, d := range openDeltas {
		if math.Abs(float64(d-settledDelta)) > 1.5 {
			t.Fatalf("direct open on Primary Subtitle exhibited sideways slide at step %d: centerDelta=%.2f settled=%.2f (all=%v)",
				i, d, settledDelta, openDeltas)
		}
	}

	// Navigating Back from a directly-opened Primary Subtitle MUST still slide Root in from the left.
	if err := tt.Click("Back"); err != nil {
		t.Fatalf("click Back from directly-opened PrimarySub: %v", err)
	}
	earlyRoot, ok := tt.Find("Primary Subtitle")
	if !ok {
		t.Fatal("Primary Subtitle row missing right after clicking Back")
	}
	tt.Advance(400 * time.Millisecond)
	settledRoot, ok := tt.Find("Primary Subtitle")
	if !ok {
		t.Fatal("Primary Subtitle row missing after Back settles")
	}
	if earlyRoot.X >= settledRoot.X-2.0 {
		t.Fatalf("expected Root to slide in from the left when clicking Back after direct CC open: earlyX=%.2f settledX=%.2f",
			earlyRoot.X, settledRoot.X)
	}
	if tt.Animating() || tt.FrameRequested() {
		t.Fatalf("expected zero idle ticks after Back settles: animating=%v frameReq=%v", tt.Animating(), tt.FrameRequested())
	}

	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("untracked reads: %v", u)
	}
	if ow := tt.OwnedWrites(); len(ow) > 0 {
		t.Errorf("owned writes: %v", ow)
	}
}

func TestQuickSettingsPopoverCascadingAudioTrackSubmenu(t *testing.T) {
	open := ui.NewSignal(false)
	page := ui.NewSignal(QuickSettingsPageRoot)
	snap := ui.NewSignalFunc(struct {
		Pos float64
		AID int
	}{
		Pos: 10.0,
		AID: 1,
	}, nil)

	audioTracks := []model.Track{
		{ID: 1, Type: model.TrackAudio, Title: "English 5.1", Lang: "eng"},
		{ID: 2, Type: model.TrackAudio, Lang: "jpn"},
		{ID: 3, Type: model.TrackAudio},
	}

	loadExternalAudioCalled := false
	selectedAudioID := -1

	tt := ui.NewTester(func() {
		ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			gear := ui.ButtonBase().
				Label("Quick Settings").
				Style(s.Of(
					s.Position(s.Absolute),
					s.Right(24),
					s.Bottom(18),
					s.Width(32),
					s.Height(32),
				)).
				OnClick(func() {
					page.Set(QuickSettingsPageRoot)
					open.Set(!open.Peek())
				})

			ui.PopoverBase(gear, open, func(panel ui.Element) {
				QuickSettingsPopoverContent(panel, QuickSettingsPopoverProps{
					Page:           page,
					UseLiquidGlass: func() bool { return false },
					AudioSummary: func() string {
						aid := snap.Get().AID
						if aid <= 0 {
							return "Off"
						}
						for _, tr := range audioTracks {
							if tr.ID == aid {
								return formatQuickTrackTitle(tr)
							}
						}
						return "Off"
					},
					AudioTracks: func() []model.Track {
						_ = snap.Get()
						return audioTracks
					},
					ActiveAudioID: func() int { return snap.Get().AID },
					OnSelectAudio: func(id int) {
						selectedAudioID = id
						st := snap.Peek()
						st.AID = id
						snap.Set(st)
					},
					OnLoadExternalAudio: func() { loadExternalAudioCalled = true },
				})
			}, ui.Placement{Side: ui.SideTop, Align: s.End, Offset: 12, EdgeMargin: 10})
		})
	}, 420, 480)
	t.Cleanup(tt.Close)

	// Open popover on Root and settle entrance.
	if err := tt.Click("Quick Settings"); err != nil {
		t.Fatalf("open Quick Settings: %v", err)
	}
	tt.Advance(500 * time.Millisecond)
	rootPanel, ok := tt.Find("Quick Settings Popover")
	if !ok {
		t.Fatal("Quick Settings Popover not found")
	}
	rootBottom := rootPanel.Y + rootPanel.H
	rootRowSettled, ok := tt.Find("Audio Track")
	if !ok {
		t.Fatal("Audio Track row not found on Root")
	}

	// 1. Click Audio Track -> drills forward into QuickSettingsPageAudio with smooth X-slide + bottom-anchored height morph.
	if err := tt.Click("Audio Track"); err != nil {
		t.Fatalf("click Audio Track: %v", err)
	}
	if page.Peek() != QuickSettingsPageAudio {
		t.Fatalf("expected QuickSettingsPageAudio, got %v", page.Peek())
	}

	var fwdHeights []float32
	var fwdBackXs []float32
	for step := 0; step < 14; step++ {
		pBox, okP := tt.Find("Quick Settings Popover")
		bBox, okB := tt.Find("Back")
		if !okP || !okB {
			t.Fatalf("audio forward step %d: missing popover (%v) or Back (%v)", step, okP, okB)
		}
		if math.Abs(float64((pBox.Y+pBox.H)-rootBottom)) > 1.0 {
			t.Fatalf("audio forward step %d: bottom edge drifted: got %.2f, want %.2f", step, pBox.Y+pBox.H, rootBottom)
		}
		fwdHeights = append(fwdHeights, pBox.H)
		fwdBackXs = append(fwdBackXs, bBox.X)
		tt.Frame()
	}
	tt.Advance(300 * time.Millisecond)
	if tt.Animating() || tt.FrameRequested() {
		t.Fatalf("expected idle after Audio Track push settles: animating=%v frameReq=%v", tt.Animating(), tt.FrameRequested())
	}

	audioPanel, _ := tt.Find("Quick Settings Popover")
	audioBackSettled, _ := tt.Find("Back")
	fwdMidXs := 0
	for _, x := range fwdBackXs {
		if x < audioBackSettled.X-0.5 {
			t.Fatalf("audio forward X overshot left: x=%.2f settled=%.2f", x, audioBackSettled.X)
		}
		if x > audioBackSettled.X+1.5 {
			fwdMidXs++
		}
	}
	if fwdMidXs < 3 {
		t.Fatalf("expected smooth multi-frame push X-slide into Audio Track, got %d mid frames: %v", fwdMidXs, fwdBackXs)
	}
	if math.Abs(float64(rootPanel.H-audioPanel.H)) > 6 {
		midHeights := 0
		lo, hi := min(rootPanel.H, audioPanel.H), max(rootPanel.H, audioPanel.H)
		for _, h := range fwdHeights {
			if h > lo+1.5 && h < hi-1.5 {
				midHeights++
			}
		}
		if midHeights < 2 {
			t.Fatalf("expected smooth height morph into Audio Track (root=%.1f audio=%.1f), got heights=%v",
				rootPanel.H, audioPanel.H, fwdHeights)
		}
	}

	// Verify crisp labels, language pill badges, Off row, and Load External Audio… footer action.
	for _, want := range []string{"Audio Track", "Off", "English 5.1", "ENG", "Japanese", "JPN", "Track 3", "Load External Audio…"} {
		if !tt.HasText(want) {
			t.Fatalf("expected %q in Audio Track submenu, texts=%v", want, tt.Texts())
		}
	}

	// 2. Hover Japanese row & click across 10 live Position ticks with ZERO row remakes!
	jpBox, ok := tt.Find("Japanese")
	if !ok {
		t.Fatal("Japanese audio track row not found")
	}
	jpPt := ui.Point{X: jpBox.X + jpBox.W/2, Y: jpBox.Y + jpBox.H/2}
	tt.MoveTo(jpPt)
	tt.Frame()
	if got := tt.Cursor(); got != s.CursorPointer {
		t.Fatalf("expected pointer cursor hovering Japanese audio row, got %v", got)
	}

	remakeMark := len(tt.Remakes())
	for i := 1; i <= 5; i++ {
		st := snap.Peek()
		st.Pos = 10.0 + float64(i)*0.1
		snap.Set(st)
		tt.Frame()
		if got := tt.Cursor(); got != s.CursorPointer {
			t.Fatalf("tick %d: audio row hover lost during live Position tick (cursor=%v)", i, got)
		}
	}
	tt.Press(jpPt, 0)
	for i := 6; i <= 10; i++ {
		st := snap.Peek()
		st.Pos = 10.0 + float64(i)*0.1
		snap.Set(st)
		tt.Frame()
	}
	tt.Release(jpPt)
	tt.Frame()
	for _, r := range tt.Remakes()[remakeMark:] {
		if r.Remade() {
			t.Fatalf("audio track rows remade during 10Hz playback ticks / click: %s made %d nodes (%s)", r.At, r.Made, r.Cause)
		}
	}
	if selectedAudioID != 2 || snap.Peek().AID != 2 {
		t.Fatalf("expected audio track 2 selected after click across ticks, got selected=%d aid=%d", selectedAudioID, snap.Peek().AID)
	}

	// Select Off -> OnSelectAudio(0), and click Load External Audio…
	if err := tt.Click("Off"); err != nil {
		t.Fatalf("click Off in Audio Track submenu: %v", err)
	}
	if selectedAudioID != 0 || snap.Peek().AID != 0 {
		t.Fatalf("expected audio Off (id=0), got selected=%d aid=%d", selectedAudioID, snap.Peek().AID)
	}
	if err := tt.Click("Load External Audio…"); err != nil {
		t.Fatalf("click Load External Audio: %v", err)
	}
	if !loadExternalAudioCalled {
		t.Fatal("expected OnLoadExternalAudio callback to fire")
	}

	// 3. Click Back -> pops smoothly back to Root (mirror X-slide from left + bottom-anchored height morph).
	if err := tt.Click("Back"); err != nil {
		t.Fatalf("click Back from Audio Track: %v", err)
	}
	if page.Peek() != QuickSettingsPageRoot {
		t.Fatalf("expected return to Root, got %v", page.Peek())
	}
	var backXs []float32
	for step := 0; step < 14; step++ {
		pBox, okP := tt.Find("Quick Settings Popover")
		rBox, okR := tt.Find("Audio Track")
		if !okP || !okR {
			t.Fatalf("audio back step %d: missing popover (%v) or Audio Track (%v)", step, okP, okR)
		}
		if math.Abs(float64((pBox.Y+pBox.H)-rootBottom)) > 1.0 {
			t.Fatalf("audio back step %d: bottom edge drifted: got %.2f, want %.2f", step, pBox.Y+pBox.H, rootBottom)
		}
		backXs = append(backXs, rBox.X)
		tt.Frame()
	}
	tt.Advance(300 * time.Millisecond)
	if tt.Animating() || tt.FrameRequested() {
		t.Fatalf("expected idle after Audio Track pop settles: animating=%v frameReq=%v", tt.Animating(), tt.FrameRequested())
	}
	backMidXs := 0
	for _, x := range backXs {
		if x > rootRowSettled.X+0.5 {
			t.Fatalf("audio back X overshot right: x=%.2f settled=%.2f", x, rootRowSettled.X)
		}
		if x < rootRowSettled.X-1.5 {
			backMidXs++
		}
	}
	if backMidXs < 3 {
		t.Fatalf("expected smooth multi-frame pop X-slide from left back to Root, got %d mid frames: %v", backMidXs, backXs)
	}

	// 4. Backward compatibility: when AudioTracks and OnSelectAudio are nil, clicking Audio Track calls OnOpenAudio
	// and omits Load External Audio… when OnLoadExternalAudio is nil.
	legacyOpenAudioCalled := false
	legacyPage := ui.NewSignal(QuickSettingsPageRoot)
	ttLegacy := ui.NewTester(func() {
		panel := ui.Column()
		QuickSettingsPopoverContent(panel, QuickSettingsPopoverProps{
			Page:         legacyPage,
			AudioSummary: func() string { return "English" },
			OnOpenAudio:  func() { legacyOpenAudioCalled = true },
		})
	}, 360, 460)
	t.Cleanup(ttLegacy.Close)
	if err := ttLegacy.Click("Audio Track"); err != nil {
		t.Fatalf("legacy click Audio Track: %v", err)
	}
	if !legacyOpenAudioCalled || legacyPage.Peek() != QuickSettingsPageRoot {
		t.Fatalf("expected legacy OnOpenAudio called on Root, called=%v page=%v", legacyOpenAudioCalled, legacyPage.Peek())
	}

	// Also verify Load External Audio… is omitted when OnLoadExternalAudio is nil.
	legacyPage.Set(QuickSettingsPageAudio)
	ttLegacy.Frame()
	if ttLegacy.HasText("Load External Audio…") {
		t.Fatalf("did not expect Load External Audio… when OnLoadExternalAudio is nil, texts=%v", ttLegacy.Texts())
	}

	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("untracked reads: %v", u)
	}
	if ow := tt.OwnedWrites(); len(ow) > 0 {
		t.Errorf("owned writes: %v", ow)
	}
}

func TestThumbnailPeekHonorsPlaybackPreferences(t *testing.T) {
	thumbnail, chapter, timestamp, hoverTime, milliseconds := ui.NewSignal(true), ui.NewSignal(true), ui.NewSignal(true), ui.NewSignal(true), ui.NewSignal(false)
	tester := ui.NewTester(func() {
		ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			ThumbnailPeekView(ThumbnailPeekProps{
				State: func() ThumbnailPeekState {
					return ThumbnailPeekState{Visible: true, TimeSec: 65.125, AnchorX: 260, AnchorY: 270, ChapterTitle: "Opening"}
				},
				ContainerWidth:   func() float32 { return 520 },
				ShowThumbnail:    thumbnail.Get,
				ShowChapterTitle: chapter.Get,
				ShowTimestamp:    timestamp.Get,
				ShowHoverTime:    hoverTime.Get,
				ShowMilliseconds: milliseconds.Get,
			})
		})
	}, 520, 320)
	t.Cleanup(tester.Close)

	tester.Advance(400 * time.Millisecond)
	if !tester.HasText("Opening") || !tester.HasText("01:05") {
		t.Fatalf("initial preview texts = %v", tester.Texts())
	}
	chapter.Set(false)
	milliseconds.Set(true)
	tester.Frame()
	if tester.HasText("Opening") || !tester.HasText("01:05.125") {
		t.Fatalf("preview after changing chapter and ms options = %v", tester.Texts())
	}
	timestamp.Set(false)
	tester.Frame()
	if tester.HasText("01:05.125") {
		t.Fatal("thumbnail time was visible with its preference off")
	}
	chapter.Set(true)
	thumbnail.Set(false)
	tester.Frame()
	if !tester.HasText("01:05.125") || tester.HasText("Opening") {
		t.Fatalf("timestamp-only hover = %v", tester.Texts())
	}
	hoverTime.Set(false)
	tester.Advance(400 * time.Millisecond)
	if tester.HasText("01:05.125") {
		t.Fatal("disabled hover timestamp remained visible")
	}
}
