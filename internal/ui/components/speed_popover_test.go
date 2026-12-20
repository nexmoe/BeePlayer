package components

import (
	"math"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/model"
)

func TestSpeedPopoverMathAndFormatting(t *testing.T) {
	// Piecewise anchor mapping verification
	anchors := []struct {
		speed float64
		pos   float64
	}{
		{0.5, 0.00},
		{0.75, 0.125},
		{1.0, 0.25},
		{1.25, 0.375},
		{1.5, 0.50},
		{1.75, 0.625},
		{2.0, 0.75},
		{2.5, 0.875},
		{3.0, 1.00},
	}
	for _, a := range anchors {
		gotPos := SpeedToTrackPos(a.speed)
		if math.Abs(gotPos-a.pos) > 1e-6 {
			t.Errorf("SpeedToTrackPos(%v) = %v, want %v", a.speed, gotPos, a.pos)
		}
		gotSpeed := TrackPosToSpeed(a.pos)
		if math.Abs(gotSpeed-a.speed) > 1e-6 {
			t.Errorf("TrackPosToSpeed(%v) = %v, want %v", a.pos, gotSpeed, a.speed)
		}
	}

	// Round-trip every 0.05 step across all 4 piecewise segments
	for steps := 10; steps <= 60; steps++ {
		sp := float64(steps) * 0.05
		pos := SpeedToTrackPos(sp)
		back := TrackPosToSpeed(pos)
		if math.Abs(back-sp) > 1e-6 {
			t.Errorf("round-trip speed=%.2f -> pos=%.4f -> back=%.2f", sp, pos, back)
		}
	}

	// Clamping out-of-range inputs
	if got := SpeedToTrackPos(0.1); got != 0 {
		t.Errorf("SpeedToTrackPos(0.1) = %v, want 0", got)
	}
	if got := SpeedToTrackPos(5.0); got != 1 {
		t.Errorf("SpeedToTrackPos(5.0) = %v, want 1", got)
	}
	if got := TrackPosToSpeed(-0.5); got != 0.5 {
		t.Errorf("TrackPosToSpeed(-0.5) = %v, want 0.5", got)
	}
	if got := TrackPosToSpeed(1.5); got != 3.0 {
		t.Errorf("TrackPosToSpeed(1.5) = %v, want 3.0", got)
	}

	// Soft magnetic pull within ~1.5% of every landmark + continuous tracking outside magnetic zones
	for _, lm := range SpeedPresets {
		lmPos := SpeedToTrackPos(lm)
		// Slightly off landmark inside SpeedMagneticRadius -> snaps cleanly to lm
		probe := min(1.0, max(0.0, lmPos+0.008))
		if lm == SpeedMax {
			probe = lmPos - 0.008
		}
		gotSpeed, visPos, snapped := TrackPosToSpeedMagnetic(probe)
		if !snapped || math.Abs(gotSpeed-lm) > 1e-6 {
			t.Errorf("TrackPosToSpeedMagnetic(%.4f near %v) = (%.2f, %.4f, %v), want snapped to %v",
				probe, lm, gotSpeed, visPos, snapped, lm)
		}
		// Visual position should be gently pulled closer to lmPos than raw probe
		if math.Abs(visPos-lmPos) >= math.Abs(probe-lmPos) {
			t.Errorf("expected magnetic pull closer to %.4f: probe=%.4f visPos=%.4f", lmPos, probe, visPos)
		}
	}

	// Continuity at magnetic zone boundary (zero jump when leaving magnetic zone)
	boundary := 0.25 + SpeedMagneticRadius
	_, visAtBoundary, snappedAtBoundary := TrackPosToSpeedMagnetic(boundary)
	if !snappedAtBoundary || math.Abs(visAtBoundary-boundary) > 1e-6 {
		t.Errorf("expected C0 continuity at magnetic boundary: boundary=%.5f vis=%.5f snapped=%v",
			boundary, visAtBoundary, snappedAtBoundary)
	}

	// Outside magnetic zone: visualPos tracks pointer continuously with zero discrete stepping
	freePos := 0.303
	gotSpeed, visPos, snapped := TrackPosToSpeedMagnetic(freePos)
	if snapped || math.Abs(visPos-freePos) > 1e-6 || math.Abs(gotSpeed-1.10) > 1e-6 {
		t.Errorf("TrackPosToSpeedMagnetic(%.3f) = (%.2f, %.4f, %v), want (1.10, 0.303, false)",
			freePos, gotSpeed, visPos, snapped)
	}

	// FormatSpeedValue strips trailing .0 while keeping meaningful decimals
	formatCases := []struct {
		in   float64
		want string
	}{
		{0.5, "0.5"},
		{0.75, "0.75"},
		{1.0, "1"},
		{1.25, "1.25"},
		{1.5, "1.5"},
		{1.75, "1.75"},
		{2.0, "2"},
		{2.5, "2.5"},
		{3.0, "3"},
	}
	for _, tc := range formatCases {
		if got := FormatSpeedValue(tc.in); got != tc.want {
			t.Errorf("FormatSpeedValue(%v) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestSpeedWheelAccumulator(t *testing.T) {
	var acc SpeedWheelAccumulator
	now := time.Unix(1000, 0)
	speed := 1.0

	// Fine trackpad micro-deltas below threshold accumulate without premature stepping.
	for i := 0; i < 3; i++ {
		now = now.Add(16 * time.Millisecond)
		next, ok := acc.Apply(ui.ScrollEvent{DY: -8, Precise: true}, speed, now)
		if ok || next != 1.0 {
			t.Fatalf("micro-scroll #%d should accumulate silently: got (%v, %v)", i, next, ok)
		}
	}
	// 4th micro-delta crosses 28 DIP threshold -> +0.05x
	now = now.Add(16 * time.Millisecond)
	next, ok := acc.Apply(ui.ScrollEvent{DY: -8, Precise: true}, speed, now)
	if !ok || math.Abs(next-1.05) > 1e-6 {
		t.Fatalf("expected +0.05x after crossing trackpad threshold, got (%v, %v)", next, ok)
	}
	speed = next

	// Kinetic momentum events from trackpad flicks must not cause runaway speed jumps.
	now = now.Add(16 * time.Millisecond)
	if mNext, mOK := acc.Apply(ui.ScrollEvent{DY: -200, Precise: true, Momentum: true}, speed, now); mOK || mNext != speed {
		t.Fatalf("expected momentum event ignored, got (%v, %v)", mNext, mOK)
	}

	// Direction reversal clears positive residual immediately.
	now = now.Add(16 * time.Millisecond)
	acc.Apply(ui.ScrollEvent{DY: -15, Precise: true}, speed, now)
	now = now.Add(16 * time.Millisecond)
	if rNext, rOK := acc.Apply(ui.ScrollEvent{DY: 20, Precise: true}, speed, now); rOK || rNext != speed {
		t.Fatalf("expected residual cleared on direction reversal, got (%v, %v)", rNext, rOK)
	}
	now = now.Add(16 * time.Millisecond)
	next, ok = acc.Apply(ui.ScrollEvent{DY: 12, Precise: true}, speed, now)
	if !ok || math.Abs(next-1.0) > 1e-6 {
		t.Fatalf("expected -0.05x after continued downward scroll, got (%v, %v)", next, ok)
	}
	speed = next

	// Idle gap > 350ms clears residual delta cleanly.
	now = now.Add(16 * time.Millisecond)
	acc.Apply(ui.ScrollEvent{DY: -20, Precise: true}, speed, now)
	now = now.Add(500 * time.Millisecond)
	if gNext, gOK := acc.Apply(ui.ScrollEvent{DY: -10, Precise: true}, speed, now); gOK || gNext != speed {
		t.Fatalf("expected stale residual cleared after idle gap, got (%v, %v)", gNext, gOK)
	}

	// Discrete mouse wheel notch (40 DIPs) nudges cleanly by +0.05x, and Shift nudges by +0.10x.
	now = now.Add(20 * time.Millisecond)
	next, ok = acc.Apply(ui.ScrollEvent{DY: -40, Precise: false}, speed, now)
	if !ok || math.Abs(next-1.05) > 1e-6 {
		t.Fatalf("expected discrete mouse wheel notch +0.05x, got (%v, %v)", next, ok)
	}
	speed = next

	now = now.Add(20 * time.Millisecond)
	next, ok = acc.Apply(ui.ScrollEvent{DY: -40, Precise: false, Mods: ui.Shift}, speed, now)
	if !ok || math.Abs(next-1.15) > 1e-6 {
		t.Fatalf("expected Shift+wheel notch +0.10x, got (%v, %v)", next, ok)
	}

	// Clamps at bounds without spurious change reports.
	if cNext, cOK := acc.Apply(ui.ScrollEvent{DY: -40, Precise: false}, SpeedMax, now.Add(20*time.Millisecond)); cOK || cNext != SpeedMax {
		t.Fatalf("expected clamp at SpeedMax without change, got (%v, %v)", cNext, cOK)
	}
	if cNext, cOK := acc.Apply(ui.ScrollEvent{DY: 40, Precise: false}, SpeedMin, now.Add(40*time.Millisecond)); cOK || cNext != SpeedMin {
		t.Fatalf("expected clamp at SpeedMin without change, got (%v, %v)", cNext, cOK)
	}
}

func TestSpeedPopoverRenderScrubAndAllNinePresets(t *testing.T) {
	speed := ui.NewSignal(1.0)
	open := ui.NewSignal(true)
	hovered := false

	tt := ui.NewTester(func() {
		ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Center), s.Justify(s.End), s.Padding(20)).Children(func() {
			anchor := ui.ButtonBase().Label("Speed Trigger").OnClick(func() {
				open.Set(!open.Peek())
			})
			anchor.Children(func() { ui.Text("1.0x") })

			ui.PopoverBase(anchor, open, func(panel ui.Element) {
				SpeedPopoverContent(panel, SpeedPopoverProps{
					Speed: speed.Get,
					OnSpeedChange: func(v float64) {
						speed.Set(v)
					},
					OnHover: func(in bool) {
						hovered = in
					},
				})
			}, ui.Placement{Side: ui.SideTop, Align: s.Center, Offset: 10})
		})
	}, 420, 420)
	t.Cleanup(tt.Close)

	// Verify header, scale labels, and readout
	if !tt.HasText("Speed") || !tt.HasText("0.5x – 3x") || !tt.HasText("1") {
		t.Fatalf("missing header texts, got %v", tt.Texts())
	}

	// Click every one of the 9 presets and verify speed updates cleanly
	for _, want := range SpeedPresets {
		label := FormatSpeedValue(want) + "x"
		if err := tt.Click(label); err != nil {
			t.Fatalf("click preset %q: %v", label, err)
		}
		if math.Abs(speed.Peek()-want) > 0.001 {
			t.Fatalf("after clicking %q: speed=%v, want %v", label, speed.Peek(), want)
		}
	}

	// Scrub to 50% of the tick bar -> should set speed to 1.5x
	scrubber, ok := tt.Find("Playback Speed Scrubber")
	if !ok {
		t.Fatal("Playback Speed Scrubber not found")
	}
	tt.ClickAt(ui.Point{X: scrubber.X + scrubber.W*0.5, Y: scrubber.Y + scrubber.H/2})
	if math.Abs(speed.Peek()-1.5) > 0.05 {
		t.Fatalf("clicking 50%% of scrubber: got speed=%v, want ~1.5", speed.Peek())
	}
	if !hovered {
		t.Error("expected OnHover(true) fired when interacting inside SpeedPopover")
	}

	// Drag to right edge -> 3.0x
	tt.Drag(
		ui.Point{X: scrubber.X + scrubber.W*0.25, Y: scrubber.Y + scrubber.H/2},
		ui.Point{X: scrubber.X + scrubber.W - 1, Y: scrubber.Y + scrubber.H/2},
	)
	if math.Abs(speed.Peek()-3.0) > 0.01 {
		t.Fatalf("dragging to right edge: got speed=%v, want 3.0", speed.Peek())
	}

	// Verify smooth preset glide animation settles cleanly with zero idle animation ticks
	if err := tt.Click("1.5x"); err != nil {
		t.Fatalf("click 1.5x for glide check: %v", err)
	}
	tt.Advance(600 * time.Millisecond)
	if tt.Animating() {
		t.Fatal("expected zero idle animation ticks after popover and pill glide settle")
	}

	// Verify rendered frame uses Kubai Brand Blue (#5393FF) palette (no clashing violet/purple pixels)
	img := tt.Image()
	if img == nil {
		t.Fatal("expected non-nil rendered frame")
	}
	bluePixels := 0
	violetPixels := 0
	b := img.Bounds()
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			c := img.RGBAAt(x, y)
			if c.B > 180 && c.G > 100 && c.R < 110 {
				bluePixels++
			}
			if c.R > 125 && c.B > 200 && c.G < 130 {
				violetPixels++
			}
		}
	}
	if bluePixels == 0 {
		t.Fatal("expected Kubai Brand Blue (#5393FF) accent pixels in rendered SpeedPopover")
	}
	if violetPixels > 0 {
		t.Fatalf("expected zero legacy violet pixels in rendered SpeedPopover, found %d", violetPixels)
	}

	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("untracked reads: %v", u)
	}
	if ow := tt.OwnedWrites(); len(ow) > 0 {
		t.Errorf("owned writes: %v", ow)
	}
}

func TestSpeedPopoverContinuousDragDeduplicationResetAndWheel(t *testing.T) {
	speed := ui.NewSignal(1.0)
	open := ui.NewSignal(true)
	var emitted []float64

	tt := ui.NewTester(func() {
		ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Center), s.Justify(s.End), s.Padding(20)).Children(func() {
			anchor := ui.ButtonBase().Label("Speed Trigger").OnClick(func() {
				open.Set(!open.Peek())
			})
			anchor.Children(func() { ui.Text("1.0x") })

			ui.PopoverBase(anchor, open, func(panel ui.Element) {
				SpeedPopoverContent(panel, SpeedPopoverProps{
					Speed: speed.Get,
					OnSpeedChange: func(v float64) {
						emitted = append(emitted, v)
						speed.Set(v)
					},
				})
			}, ui.Placement{Side: ui.SideTop, Align: s.Center, Offset: 10})
		})
	}, 420, 420)
	t.Cleanup(tt.Close)

	scrubber, ok := tt.Find("Playback Speed Scrubber")
	if !ok {
		t.Fatal("Playback Speed Scrubber not found")
	}
	midY := scrubber.Y + scrubber.H/2

	// 1. Continuous drag with sub-step movements within the same 0.05x bucket must deduplicate OnSpeedChange.
	emitted = nil
	tt.Press(ui.Point{X: scrubber.X + scrubber.W*0.295, Y: midY}, 0) // 1.10x
	tt.MoveTo(ui.Point{X: scrubber.X + scrubber.W*0.300, Y: midY})   // still 1.10x
	tt.MoveTo(ui.Point{X: scrubber.X + scrubber.W*0.304, Y: midY})   // still 1.10x
	tt.MoveTo(ui.Point{X: scrubber.X + scrubber.W*0.325, Y: midY})   // 1.15x
	tt.MoveTo(ui.Point{X: scrubber.X + scrubber.W*0.328, Y: midY})   // still 1.15x
	// Drag into magnetic zone of 1.5x (0.50 + 0.008 -> snaps cleanly to 1.5)
	tt.MoveTo(ui.Point{X: scrubber.X + scrubber.W*0.508, Y: midY}) // 1.50x (magnetic)
	tt.Release(ui.Point{X: scrubber.X + scrubber.W*0.508, Y: midY})

	wantEmitted := []float64{1.10, 1.15, 1.50}
	if len(emitted) != len(wantEmitted) {
		t.Fatalf("expected deduplicated emissions %v, got %v", wantEmitted, emitted)
	}
	for i, w := range wantEmitted {
		if math.Abs(emitted[i]-w) > 1e-6 {
			t.Fatalf("emitted[%d] = %v, want %v (all=%v)", i, emitted[i], w, emitted)
		}
	}

	// 2. Clicking the big numeric speed readout smoothly resets speed back to 1.0x.
	if err := tt.Click("Reset Speed to 1x"); err != nil {
		t.Fatalf("click Reset Speed to 1x: %v", err)
	}
	if math.Abs(speed.Peek()-1.0) > 1e-6 {
		t.Fatalf("expected click on numeric readout to reset speed to 1.0, got %v", speed.Peek())
	}
	tt.Advance(500 * time.Millisecond)
	if tt.Animating() {
		t.Fatal("expected zero idle ticks after click-to-reset glide settles")
	}

	// 3. Double-clicking the tick bar while at 2.0x smoothly glides back to 1.0x.
	if err := tt.Click("2x"); err != nil {
		t.Fatalf("click 2x: %v", err)
	}
	if math.Abs(speed.Peek()-2.0) > 1e-6 {
		t.Fatalf("expected 2.0x before double-click, got %v", speed.Peek())
	}
	scrubberPt := ui.Point{X: scrubber.X + scrubber.W*0.75, Y: midY}
	tt.ClickCount(scrubberPt, 1)
	tt.ClickCount(scrubberPt, 2)
	if math.Abs(speed.Peek()-1.0) > 1e-6 {
		t.Fatalf("expected double-clicking scrubber to reset speed to 1.0, got %v", speed.Peek())
	}
	tt.Advance(500 * time.Millisecond)
	if tt.Animating() {
		t.Fatal("expected zero idle ticks after double-click reset settles")
	}

	// 4. Trackpad/mouse-wheel scrolling anywhere over the Speed Popover nudges speed smoothly.
	menuRect, ok := tt.Find("Speed Menu")
	if !ok {
		t.Fatal("Speed Menu not found")
	}
	menuPt := ui.Point{X: menuRect.X + 24, Y: menuRect.Y + 24} // header area outside scrubber
	// Small precise trackpad deltas accumulate before stepping
	tt.Wheel(menuPt, 0, -10, true, 0)
	tt.Wheel(menuPt, 0, -10, true, 0)
	if math.Abs(speed.Peek()-1.0) > 1e-6 {
		t.Fatalf("expected sub-threshold trackpad scroll not to jump prematurely, got %v", speed.Peek())
	}
	tt.Wheel(menuPt, 0, -10, true, 0) // total 30 >= 28 -> +0.05x
	if math.Abs(speed.Peek()-1.05) > 1e-6 {
		t.Fatalf("expected accumulated trackpad scroll over popover to nudge to 1.05x, got %v", speed.Peek())
	}
	// Discrete wheel notch down -> back to 1.00x
	tt.Wheel(menuPt, 0, 40, false, 0)
	if math.Abs(speed.Peek()-1.0) > 1e-6 {
		t.Fatalf("expected discrete wheel down over popover to nudge to 1.0x, got %v", speed.Peek())
	}

	// Hover off scrubber and settle: zero idle animations & clean reactivity.
	tt.MoveTo(ui.Point{X: 5, Y: 5})
	tt.Advance(500 * time.Millisecond)
	if tt.Animating() {
		t.Fatal("expected zero idle animation ticks after pointer leaves popover")
	}
	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("untracked reads: %v", u)
	}
	if ow := tt.OwnedWrites(); len(ow) > 0 {
		t.Errorf("owned writes: %v", ow)
	}
}

func TestSpeedScrubberAlignmentUniformTicksAndCleanPillCorners(t *testing.T) {
	// 1. Verify mathematical alignment between pill white indicator and anchor marks.
	const trackW = float32(296)
	for _, tc := range []struct {
		speed      float64
		wantHandle float32
		wantMinW   bool
		wantFullW  bool
	}{
		{0.5, 11.75, true, false},
		{1.0, trackW * 0.25, false, false},
		{1.5, trackW * 0.50, false, false},
		{2.0, trackW * 0.75, false, false},
		{3.0, trackW - speedScrubberHandleInset - speedScrubberHandleW/2, false, true},
	} {
		pillW, handleX := speedPillGeometry(trackW, float32(SpeedToTrackPos(tc.speed)))
		if math.Abs(float64(handleX-tc.wantHandle)) > 0.05 {
			t.Fatalf("speed=%.1f: handleCenterX=%.2f, want %.2f (pillW=%.2f)", tc.speed, handleX, tc.wantHandle, pillW)
		}
		if tc.wantMinW && math.Abs(float64(pillW-speedScrubberMinW)) > 0.05 {
			t.Fatalf("speed=0.5: pillW=%.2f, want minW=%.2f", pillW, speedScrubberMinW)
		}
		if tc.wantFullW && math.Abs(float64(pillW-trackW)) > 0.05 {
			t.Fatalf("speed=3.0: pillW=%.2f, want trackW=%.2f", pillW, trackW)
		}
	}

	// 2. Render SpeedPopover headlessly at 1.0x and 0.5x and inspect label alignment + rendered pixels.
	speed := ui.NewSignal(1.0)
	open := ui.NewSignal(true)
	tt := ui.NewTester(func() {
		ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Center), s.Justify(s.End), s.Padding(20), s.Background(s.RGB(0, 0, 0))).Children(func() {
			anchor := ui.ButtonBase().Label("Speed Trigger")
			anchor.Children(func() { ui.Text("1.0x") })
			ui.PopoverBase(anchor, open, func(panel ui.Element) {
				SpeedPopoverContent(panel, SpeedPopoverProps{
					Speed: speed.Get,
					OnSpeedChange: func(v float64) {
						speed.Set(v)
					},
				})
			}, ui.Placement{Side: ui.SideTop, Align: s.Center, Offset: 10})
		})
	}, 420, 420)
	t.Cleanup(tt.Close)
	tt.Advance(400 * time.Millisecond)

	scrubber, ok := tt.Find("Playback Speed Scrubber")
	if !ok {
		t.Fatal("Playback Speed Scrubber not found")
	}

	// Verify 1x, 1.5x, 2x label centers align squarely with 25%, 50%, 75% (where the white indicator lands).
	for _, mark := range SpeedScaleMarks[1:4] {
		lbl, ok := tt.Find("Speed Scale " + mark.Label)
		if !ok {
			t.Fatalf("scale label %q not found", mark.Label)
		}
		_, handleRelX := speedPillGeometry(scrubber.W, float32(mark.Pos))
		wantCenterX := scrubber.X + handleRelX
		gotCenterX := lbl.X + lbl.W/2
		if math.Abs(float64(gotCenterX-wantCenterX)) > 1.0 {
			t.Fatalf("scale label %q center=%.2f, want %.2f (scrubber=%+v lbl=%+v)",
				mark.Label, gotCenterX, wantCenterX, scrubber, lbl)
		}
	}

	// Pixel verification at both 1.0x and 0.5x:
	// - No gray ticks poking out above/below the pill's rounded left corners.
	// - Ticks in the unfilled right region stay strictly inside the centered 28px band (no tall ragged major ticks).
	for _, sp := range []float64{1.0, 0.5} {
		speed.Set(sp)
		tt.Advance(500 * time.Millisecond)

		img := tt.Image()
		if img == nil {
			t.Fatalf("speed=%v: expected rendered image", sp)
		}
		pillTopY := int(math.Round(float64(scrubber.Y + (scrubber.H-speedScrubberH)/2)))
		pillMidY := int(math.Round(float64(scrubber.Y + scrubber.H/2)))
		pillW, _ := speedPillGeometry(scrubber.W, float32(SpeedToTrackPos(sp)))
		pillRightX := int(math.Round(float64(scrubber.X + pillW)))

		// Sample background reference right above the scrubber inside the popover card.
		bgRef := img.RGBAAt(int(scrubber.X)+4, pillTopY-3)

		// Top-left corner outside the 10px rounded arc (x = scrubber.X+1, y = pillTopY+1):
		// previously a gray major tick poked out here! Must stay close to card background (not gray tick).
		tl := img.RGBAAt(int(math.Round(float64(scrubber.X)))+1, pillTopY+1)
		if int(tl.R)-int(bgRef.R) > 18 && int(tl.G)-int(bgRef.G) > 18 && int(tl.B)-int(bgRef.B) > 18 {
			t.Fatalf("speed=%v: detected gray tick poking out at top-left pill corner: pixel=%+v bg=%+v", sp, tl, bgRef)
		}

		// Check across the unfilled track to the right of pillRightX+6:
		// Row y = pillTopY+1 is outside the centered 28px tick band (margin = 4px), so ZERO tall major ticks may appear there.
		// Row y = pillMidY MUST contain visible gray ticks.
		visibleTicksAtMid := 0
		for x := pillRightX + 6; x < int(scrubber.X+scrubber.W)-2; x++ {
			topPx := img.RGBAAt(x, pillTopY+1)
			if int(topPx.R)-int(bgRef.R) > 20 && int(topPx.G)-int(bgRef.G) > 20 && int(topPx.B)-int(bgRef.B) > 20 {
				t.Fatalf("speed=%v: detected uneven tall tick sticking into top margin at x=%d: pixel=%+v bg=%+v", sp, x, topPx, bgRef)
			}
			midPx := img.RGBAAt(x, pillMidY)
			if int(midPx.R)-int(bgRef.R) > 15 && int(midPx.G)-int(bgRef.G) > 15 && int(midPx.B)-int(bgRef.B) > 15 {
				visibleTicksAtMid++
			}
		}
		if visibleTicksAtMid < 20 {
			t.Fatalf("speed=%v: expected visible uniform ticks along unfilled track centerline, got %d tick pixels", sp, visibleTicksAtMid)
		}
	}

	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("untracked reads: %v", u)
	}
	if ow := tt.OwnedWrites(); len(ow) > 0 {
		t.Errorf("owned writes: %v", ow)
	}
}

func TestSpeedPopoverAndOSDLiveLocaleSwitching(t *testing.T) {
	speed := ui.NewSignal(1.0)
	open := ui.NewSignal(true)

	tt := ui.NewTester(func() {
		ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Center), s.Justify(s.End), s.Padding(20)).Children(func() {
			anchor := ui.ButtonBase().Label("Speed Trigger")
			anchor.Children(func() { ui.Text("1.0x") })
			ui.PopoverBase(anchor, open, func(panel ui.Element) {
				SpeedPopoverContent(panel, SpeedPopoverProps{
					Speed: speed.Get,
					OnSpeedChange: func(v float64) {
						speed.Set(v)
					},
				})
			}, ui.Placement{Side: ui.SideTop, Align: s.Center, Offset: 10})
		})
	}, 420, 420)
	t.Cleanup(tt.Close)

	for _, tc := range []struct {
		locale string
		title  string
	}{
		{"en", "Speed"},
		{"zh-Hans", "速度"},
		{"ja", "再生速度"},
		{"ko", "재생 속도"},
		{"en", "Speed"},
	} {
		tt.SetLocale(tc.locale)
		tt.Frame()
		if !tt.HasText(tc.title) {
			t.Fatalf("locale %s: expected speed popover title %q, got %v", tc.locale, tc.title, tt.Texts())
		}
	}

	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("untracked reads: %v", u)
	}
	if ow := tt.OwnedWrites(); len(ow) > 0 {
		t.Errorf("owned writes: %v", ow)
	}

	// Verify live OSDView + OSDDisplayTitle updates across all 4 locales.
	osdMsg := ui.NewSignalFunc(model.OSDMessage{Type: model.OSDPause}, nil)
	ttOSD := ui.NewTester(func() {
		OSDView(OSDProps{
			Message: osdMsg.Get,
			Visible: func() bool { return true },
		})
	}, 420, 220)
	t.Cleanup(ttOSD.Close)

	for _, tc := range []struct {
		locale string
		pause  string
		vol    string
	}{
		{"en", "Pause", "Volume: 80%"},
		{"zh-Hans", "暂停", "音量：80%"},
		{"ja", "一時停止", "音量: 80%"},
		{"ko", "일시 정지", "음량: 80%"},
		{"en", "Pause", "Volume: 80%"},
	} {
		ttOSD.SetLocale(tc.locale)
		osdMsg.Set(model.OSDMessage{Type: model.OSDPause})
		ttOSD.Frame()
		if !ttOSD.HasText(tc.pause) {
			t.Fatalf("OSDView locale %s pause: want %q, got %v", tc.locale, tc.pause, ttOSD.Texts())
		}
		osdMsg.Set(model.OSDMessage{Type: model.OSDVolume, Text: "80"})
		ttOSD.Frame()
		if !ttOSD.HasText(tc.vol) {
			t.Fatalf("OSDView locale %s volume: want %q, got %v", tc.locale, tc.vol, ttOSD.Texts())
		}
	}
	if u := ttOSD.Untracked(); len(u) > 0 {
		t.Errorf("OSDView untracked reads: %v", u)
	}
	if ow := ttOSD.OwnedWrites(); len(ow) > 0 {
		t.Errorf("OSDView owned writes: %v", ow)
	}
}
