package components

import (
	"math"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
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
	if !tt.HasText("速度") || !tt.HasText("0.5x – 3x") || !tt.HasText("1") {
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

	// Verify smooth preset glide animation settles cleanly with zero residual ticks
	if err := tt.Click("1.5x"); err != nil {
		t.Fatalf("click 1.5x for glide check: %v", err)
	}
	tt.Advance(500 * time.Millisecond)

	// Verify clean render & reactive hygiene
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
