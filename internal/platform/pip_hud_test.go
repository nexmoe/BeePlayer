package platform

import (
	"image"
	"image/color"
	"math"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func absDiffU8(a, b uint8) uint8 {
	if a > b {
		return a - b
	}
	return b - a
}

func assertPixelNear(t *testing.T, img *image.RGBA, x, y int, want color.RGBA, tol uint8, label string) {
	t.Helper()
	got := img.RGBAAt(x, y)
	if absDiffU8(got.R, want.R) > tol || absDiffU8(got.G, want.G) > tol || absDiffU8(got.B, want.B) > tol {
		t.Fatalf("%s pixel at (%d,%d) = %+v, want near %+v (tol %d)", label, x, y, got, want, tol)
	}
}

func assertRectNear(t *testing.T, got ui.Rect, wantX, wantY, wantW, wantH, tol float32, name string) {
	t.Helper()
	if math.Abs(float64(got.X-wantX)) > float64(tol) ||
		math.Abs(float64(got.Y-wantY)) > float64(tol) ||
		math.Abs(float64(got.W-wantW)) > float64(tol) ||
		math.Abs(float64(got.H-wantH)) > float64(tol) {
		t.Fatalf("%s rect = %+v, want ~(X:%.1f Y:%.1f W:%.1f H:%.1f ±%.1f)", name, got, wantX, wantY, wantW, wantH, tol)
	}
}

func TestPIPHUDHiddenWhenNotHovered(t *testing.T) {
	const (
		winW = 400
		winH = 225
	)
	// Bright slide-like backdrop (matching the user's screenshot) so any stray
	// scrim, shadow, or button pixel immediately stands out.
	slideBg := color.RGBA{R: 246, G: 245, B: 240, A: 255}
	paused := ui.NewSignal(true) // Even when paused, unhovered video must stay 100% unobstructed.
	hudStates := []bool{}

	tt := ui.NewTester(func() {
		RenderPIPHUD(PIPHUDProps{
			Content: func() {
				ui.Box().IgnoreInput(true).Style(
					s.Width(s.Fill),
					s.Height(s.Fill),
					s.Background(s.RGB(slideBg.R, slideBg.G, slideBg.B)),
				)
			},
			Paused:     paused.Get,
			OnHUDState: func(v bool) { hudStates = append(hudStates, v) },
		})
	}, winW, winH)
	t.Cleanup(tt.Close)

	// Zero idle animation ticks at rest when not hovered.
	if tt.Animating() {
		t.Fatalf("expected zero idle animation ticks at rest, got Animating()=true")
	}
	if len(hudStates) == 0 || hudStates[len(hudStates)-1] {
		t.Fatalf("expected initial HUD state false, got %v", hudStates)
	}

	// Controls are non-interactive and hidden from hit-testing when not hovered.
	if !tt.DragRegionAt(ui.Point{X: winW / 2, Y: winH / 2}) {
		t.Fatalf("expected center of unhovered PiP to remain a window drag region")
	}
	if !tt.DragRegionAt(ui.Point{X: 24, Y: 24}) {
		t.Fatalf("expected top-left of unhovered PiP to remain a window drag region")
	}
	if !tt.DragRegionAt(ui.Point{X: winW - 24, Y: 24}) {
		t.Fatalf("expected top-right of unhovered PiP to remain a window drag region")
	}

	// Verify rendered frame has ZERO controls and ZERO scrim painted anywhere.
	img := tt.Image()
	assertPixelNear(t, img, 24, 24, slideBg, 2, "unhovered top-left close spot")
	assertPixelNear(t, img, winW-24, 24, slideBg, 2, "unhovered top-right return spot")
	assertPixelNear(t, img, winW/2, winH/2, slideBg, 2, "unhovered dead-center play/pause spot")
	assertPixelNear(t, img, winW/2, 8, slideBg, 2, "unhovered top scrim strip")
	assertPixelNear(t, img, winW/2, winH-20, slideBg, 2, "unhovered bottom subtitle band")

	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("untracked reads: %v", u)
	}
	if ow := tt.OwnedWrites(); len(ow) > 0 {
		t.Errorf("owned writes: %v", ow)
	}
	if se := tt.StaticEffects(); len(se) > 0 {
		t.Errorf("static effects: %v", se)
	}
}

func TestPIPHUDCinemaHoverLayoutAndFadeOut(t *testing.T) {
	const (
		winW = 400
		winH = 225
	)
	slideBg := color.RGBA{R: 246, G: 245, B: 240, A: 255}
	paused := ui.NewSignal(false)
	muted := ui.NewSignal(false)

	tt := ui.NewTester(func() {
		RenderPIPHUD(PIPHUDProps{
			Content: func() {
				ui.Box().IgnoreInput(true).Style(
					s.Width(s.Fill),
					s.Height(s.Fill),
					s.Background(s.RGB(slideBg.R, slideBg.G, slideBg.B)),
				)
			},
			Title:        func() string { return "Interstellar.mkv" },
			Paused:       paused.Get,
			Muted:        muted.Get,
			Position:     func() float64 { return 30 },
			Duration:     func() float64 { return 120 },
			OnToggleMute: func() { muted.Set(!muted.Peek()) },
			OnSeek:       func(float64) {},
		})
	}, winW, winH)
	t.Cleanup(tt.Close)

	// Hover inside PiP window (open middle area away from buttons).
	tt.MoveTo(ui.Point{X: 200, Y: 112})
	if !tt.Animating() {
		t.Fatalf("expected smooth fade-in animation to start on hover enter")
	}

	// Settle fade-in (180ms EaseOut) -> zero idle animation ticks once settled.
	tt.Advance(240 * time.Millisecond)
	if tt.Animating() {
		t.Fatalf("expected zero idle animation ticks after fade-in settled")
	}

	// Verify cinema top bar & bottom bar controls are revealed.
	closeRect, ok := tt.Find("Close Picture-in-Picture")
	if !ok {
		t.Fatalf("Close Picture-in-Picture button not found on hover")
	}
	returnRect, ok := tt.Find("Return to Window")
	if !ok {
		t.Fatalf("Return to Window button not found on hover")
	}
	playPauseRect, ok := tt.Find("Pause")
	if !ok {
		t.Fatalf("Pause button not found on hover")
	}
	muteRect, ok := tt.Find("Mute")
	if !ok {
		t.Fatalf("Mute button not found on hover")
	}
	seekRect, ok := tt.Find("PiP Controls Timeline")
	if !ok {
		t.Fatalf("PiP Controls Timeline seek bar not found on hover")
	}

	// Top bar matches main window header button geometry: 28x28 at top-left & top-right.
	assertRectNear(t, closeRect, 10, 6, 28, 28, 1.5, "Close button")
	assertRectNear(t, returnRect, winW-10-28, 6, 28, 28, 1.5, "Return to Window button")
	if !tt.HasText("Interstellar.mkv") {
		t.Fatalf("expected title in top bar at 400px width, texts=%v", tt.Texts())
	}

	// Bottom bar matches main window cinema OSC: Seek bar directly above Play/Pause + Mute + Time.
	if seekRect.Y+seekRect.H > playPauseRect.Y+1 {
		t.Fatalf("expected seek bar above bottom controls row: seek=%+v play=%+v", seekRect, playPauseRect)
	}
	assertRectNear(t, playPauseRect, 10, winH-8-28, 28, 28, 1.5, "Bottom Play/Pause button")
	assertRectNear(t, muteRect, 10+28+4, winH-8-28, 28, 28, 1.5, "Bottom Mute button")
	if !tt.HasText("0:30") || !tt.HasText("2:00") {
		t.Fatalf("expected cinema time readout 0:30 / 2:00 in bottom bar, texts=%v", tt.Texts())
	}

	// Check rendered pixels on hover:
	// 1) Top scrim subtly darkens top edge over bright slide,
	// 2) Bottom cinema scrim darkens bottom bar over bright slide,
	// 3) Center of the video frame remains 100% open & untouched!
	hoveredImg := tt.Image()
	topScrimPx := hoveredImg.RGBAAt(winW/2, 4)
	if topScrimPx.R >= slideBg.R-20 {
		t.Fatalf("expected top cinema scrim darkening near top edge, got %+v vs bg %+v", topScrimPx, slideBg)
	}
	bottomScrimPx := hoveredImg.RGBAAt(winW-20, winH-10)
	if bottomScrimPx.R >= slideBg.R-40 {
		t.Fatalf("expected bottom cinema scrim darkening near bottom edge, got %+v vs bg %+v", bottomScrimPx, slideBg)
	}
	assertPixelNear(t, hoveredImg, winW/2, winH/2, slideBg, 2, "open video center on hover")

	// Clicking any button or seek bar must NEVER start a window drag, while center video remains draggable.
	if !tt.DragRegionAt(ui.Point{X: winW / 2, Y: winH / 2}) {
		t.Fatalf("expected open PiP center to remain draggable on hover")
	}
	for name, r := range map[string]ui.Rect{
		"Close":            closeRect,
		"Return to Window": returnRect,
		"Play/Pause":       playPauseRect,
		"Mute":             muteRect,
		"Timeline":         seekRect,
	} {
		if tt.DragRegionAt(ui.Point{X: r.X + r.W/2, Y: r.Y + r.H/2}) {
			t.Fatalf("%s must NOT be a window drag region", name)
		}
	}

	// Leave PiP window -> smooth fade-out (150ms EaseIn) back to 100% pure unobstructed video.
	tt.MoveTo(ui.Point{X: -20, Y: -20})
	if !tt.Animating() {
		t.Fatalf("expected smooth fade-out animation on hover leave")
	}
	tt.Advance(220 * time.Millisecond)
	if tt.Animating() {
		t.Fatalf("expected zero idle animation ticks after fade-out settled")
	}

	afterLeaveImg := tt.Image()
	assertPixelNear(t, afterLeaveImg, 24, 24, slideBg, 2, "after-leave top-left")
	assertPixelNear(t, afterLeaveImg, winW-24, 24, slideBg, 2, "after-leave top-right")
	assertPixelNear(t, afterLeaveImg, winW/2, winH/2, slideBg, 2, "after-leave center")
	assertPixelNear(t, afterLeaveImg, winW/2, 4, slideBg, 2, "after-leave top scrim")
	assertPixelNear(t, afterLeaveImg, winW/2, winH-10, slideBg, 2, "after-leave bottom scrim")
}

func TestPIPHUDButtonCallbacksAndShortcuts(t *testing.T) {
	const (
		winW = 400
		winH = 225
	)
	paused := ui.NewSignal(false)
	muted := ui.NewSignal(false)
	playToggles := 0
	returns := 0
	closes := 0
	muteToggles := 0
	var seekRatios []float64

	tt := ui.NewTester(func() {
		RenderPIPHUD(PIPHUDProps{
			Paused:   paused.Get,
			Muted:    muted.Get,
			Position: func() float64 { return 25 },
			Duration: func() float64 { return 100 },
			OnTogglePlay: func() {
				playToggles++
				paused.Set(!paused.Peek())
			},
			OnReturn: func() { returns++ },
			OnClose:  func() { closes++ },
			OnToggleMute: func() {
				muteToggles++
				muted.Set(!muted.Peek())
			},
			OnSeek: func(r float64) {
				seekRatios = append(seekRatios, r)
			},
			WakeDuration: 500 * time.Millisecond,
		})
	}, winW, winH)
	t.Cleanup(tt.Close)

	// Reveal HUD via hover.
	tt.MoveTo(ui.Point{X: 120, Y: 120})
	tt.Advance(240 * time.Millisecond)

	// 1. Click bottom Play/Pause button -> toggles playback and updates accessible label Pause -> Play.
	if err := tt.Click("Pause"); err != nil {
		t.Fatalf("click Pause: %v", err)
	}
	if playToggles != 1 || !paused.Peek() {
		t.Fatalf("expected playToggles=1 paused=true, got %d %v", playToggles, paused.Peek())
	}
	if _, ok := tt.Find("Play"); !ok {
		t.Fatalf("expected Play label after pausing")
	}
	if err := tt.Click("Play"); err != nil {
		t.Fatalf("click Play: %v", err)
	}
	if playToggles != 2 || paused.Peek() {
		t.Fatalf("expected playToggles=2 paused=false, got %d %v", playToggles, paused.Peek())
	}

	// 2. Click bottom cinema Mute toggle button beside Play/Pause.
	muteRect, ok := tt.Find("Mute")
	if !ok {
		t.Fatalf("expected Mute button when OnToggleMute is provided")
	}
	if muteRect.Y < float32(winH)/2 {
		t.Fatalf("Mute button should sit cleanly in the bottom cinema bar, got %+v", muteRect)
	}
	if err := tt.Click("Mute"); err != nil {
		t.Fatalf("click Mute: %v", err)
	}
	if muteToggles != 1 || !muted.Peek() {
		t.Fatalf("expected muteToggles=1 muted=true, got %d %v", muteToggles, muted.Peek())
	}
	if _, ok := tt.Find("Unmute"); !ok {
		t.Fatalf("expected Unmute label after muting")
	}

	// 3. Click/drag interactive bottom cinema seek slider.
	seekRect, ok := tt.Find("PiP Controls Timeline")
	if !ok {
		t.Fatalf("expected PiP Controls Timeline seek bar")
	}
	targetPt := ui.Point{X: seekRect.X + seekRect.W*0.75, Y: seekRect.Y + seekRect.H/2}
	tt.PressButton(targetPt, 0, 1)
	tt.ReleaseButton(targetPt, 0)
	tt.Frame()
	if len(seekRatios) == 0 || math.Abs(seekRatios[len(seekRatios)-1]-0.75) > 0.03 {
		t.Fatalf("expected OnSeek(~0.75), got %v", seekRatios)
	}

	// 4. Click Top-Right Return-to-Window button.
	if err := tt.Click("Return to Window"); err != nil {
		t.Fatalf("click Return to Window: %v", err)
	}
	if returns != 1 {
		t.Fatalf("expected returns=1, got %d", returns)
	}

	// 5. Click Top-Left Close button.
	if err := tt.Click("Close Picture-in-Picture"); err != nil {
		t.Fatalf("click Close Picture-in-Picture: %v", err)
	}
	if closes != 1 {
		t.Fatalf("expected closes=1, got %d", closes)
	}

	// Leave hover and settle back to hidden before testing keyboard wake & shortcuts.
	tt.MoveTo(ui.Point{X: -20, Y: -20})
	tt.Advance(220 * time.Millisecond)

	// 6. Space shortcut toggles playback and briefly wakes HUD, then auto-hides with zero idle ticks.
	tt.Key(0, ui.KeySpace)
	if playToggles != 3 || !paused.Peek() {
		t.Fatalf("Space key did not toggle playback: toggles=%d paused=%v", playToggles, paused.Peek())
	}
	tt.Advance(220 * time.Millisecond)
	if _, ok := tt.Find("Play"); !ok {
		t.Fatalf("expected Space key wake to briefly reveal HUD")
	}
	// After WakeDuration (500ms) + fade-out (150ms), HUD auto-hides and settles.
	tt.Advance(600 * time.Millisecond)
	if tt.Animating() {
		t.Fatalf("expected zero idle animation ticks after key wake auto-hide")
	}

	// 7. Esc shortcut exits PiP (invokes OnReturn).
	tt.Key(0, ui.KeyEscape)
	if returns != 2 {
		t.Fatalf("Esc key did not exit PiP: returns=%d", returns)
	}

	// 8. Double-clicking empty PiP background exits PiP (returns to main window).
	tt.ClickCount(ui.Point{X: 200, Y: 112}, 2)
	if returns != 3 {
		t.Fatalf("double-click on PiP background did not invoke OnReturn: returns=%d", returns)
	}

	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("untracked reads: %v", u)
	}
	if ow := tt.OwnedWrites(); len(ow) > 0 {
		t.Errorf("owned writes: %v", ow)
	}
}

func TestPIPHUDResponsiveTimeAndCinemaSeekSlider(t *testing.T) {
	const (
		winW = 400
		winH = 225
	)
	progress := ui.NewSignal(0.5)
	muted := ui.NewSignal(false)
	paused := ui.NewSignal(true)

	tt := ui.NewTester(func() {
		RenderPIPHUD(PIPHUDProps{
			Content: func() {
				ui.Box().IgnoreInput(true).Style(
					s.Width(s.Fill),
					s.Height(s.Fill),
					s.Background(s.RGB(18, 22, 30)),
				)
			},
			Title:        func() string { return "Demo.mp4" },
			Paused:       paused.Get,
			Muted:        muted.Get,
			Progress:     progress.Get,
			Position:     func() float64 { return 30 },
			Duration:     func() float64 { return 60 },
			OnToggleMute: func() { muted.Set(!muted.Peek()) },
			OnSeek:       func(r float64) { progress.Set(r) },
		})
	}, winW, winH)
	t.Cleanup(tt.Close)

	// Unhovered: seek slider and scrims are completely invisible.
	restImg := tt.Image()
	assertPixelNear(t, restImg, 40, winH-44, color.RGBA{R: 18, G: 22, B: 30, A: 255}, 4, "unhovered bottom area")

	// Hovered at 400px: full time readout (0:30 / 1:00) and white-played cinema seek bar render.
	tt.MoveTo(ui.Point{X: 200, Y: 112})
	tt.Advance(240 * time.Millisecond)

	if !tt.HasText("0:30") || !tt.HasText("1:00") {
		t.Fatalf("expected 0:30 / 1:00 at 400px width, texts=%v", tt.Texts())
	}
	seekRect, ok := tt.Find("PiP Controls Timeline")
	if !ok {
		t.Fatalf("expected PiP Controls Timeline seek bar")
	}
	hoverImg := tt.Image()
	cy := int(seekRect.Y + seekRect.H/2)
	playedPx := hoverImg.RGBAAt(int(seekRect.X+40), cy)
	unplayedPx := hoverImg.RGBAAt(int(seekRect.X+seekRect.W-40), cy)
	if playedPx.R < 200 || playedPx.G < 200 || playedPx.B < 200 {
		t.Fatalf("expected bright white played cinema track at (%d,%d), got %+v", int(seekRect.X+40), cy, playedPx)
	}
	if unplayedPx.R >= playedPx.R-100 {
		t.Fatalf("expected unplayed cinema track dimmer than played half: played=%+v unplayed=%+v", playedPx, unplayedPx)
	}

	// Compact width (280px): keeps elapsed time (0:30) and hides total duration (1:00).
	tt.Resize(280, 158)
	tt.Frame()
	if !tt.HasText("0:30") || tt.HasText("1:00") {
		t.Fatalf("expected elapsed-only time at 280px width, texts=%v", tt.Texts())
	}

	// Ultra-compact width (200px): hides title & time while preserving core icon controls.
	tt.Resize(200, 112)
	tt.Frame()
	if tt.HasText("0:30") || tt.HasText("Demo.mp4") {
		t.Fatalf("expected title & time hidden at ultra-compact 200px width, texts=%v", tt.Texts())
	}
	if _, ok := tt.Find("Play"); !ok {
		t.Fatalf("expected Play button still accessible at 200px width")
	}

	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("untracked reads: %v", u)
	}
	if ow := tt.OwnedWrites(); len(ow) > 0 {
		t.Errorf("owned writes: %v", ow)
	}
}
