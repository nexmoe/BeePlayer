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

func TestPIPHUDHoverLayoutClearSubtitlesAndFadeOut(t *testing.T) {
	const (
		winW = 400
		winH = 225
	)
	slideBg := color.RGBA{R: 246, G: 245, B: 240, A: 255}
	paused := ui.NewSignal(false)

	tt := ui.NewTester(func() {
		RenderPIPHUD(PIPHUDProps{
			Content: func() {
				ui.Box().IgnoreInput(true).Style(
					s.Width(s.Fill),
					s.Height(s.Fill),
					s.Background(s.RGB(slideBg.R, slideBg.G, slideBg.B)),
				)
			},
			Paused: paused.Get,
		})
	}, winW, winH)
	t.Cleanup(tt.Close)

	// Hover inside PiP window (empty spot away from buttons).
	tt.MoveTo(ui.Point{X: 100, Y: 100})
	if !tt.Animating() {
		t.Fatalf("expected smooth fade-in animation to start on hover enter")
	}

	// Settle fade-in (180ms EaseOut) -> zero idle animation ticks once settled.
	tt.Advance(240 * time.Millisecond)
	if tt.Animating() {
		t.Fatalf("expected zero idle animation ticks after fade-in settled")
	}

	// Verify the 3 Apple-positioned icon buttons are revealed.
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

	// Spatial placement:
	// - Close: Top-Left (10px inset, 28x28)
	// - Return to Window: Top-Right (10px inset, 28x28)
	// - Play/Pause: Dead Center (44x44)
	assertRectNear(t, closeRect, 10, 10, 28, 28, 1.5, "Close button")
	assertRectNear(t, returnRect, winW-10-28, 10, 28, 28, 1.5, "Return to Window button")
	assertRectNear(t, playPauseRect, (winW-44)/2, (winH-44)/2, 44, 44, 1.5, "Play/Pause center button")

	// Verify icon-only circular geometry (perfect 1:1 circles — zero wide text pills).
	for name, r := range map[string]ui.Rect{
		"Close":            closeRect,
		"Return to Window": returnRect,
		"Play/Pause":       playPauseRect,
	} {
		if math.Abs(float64(r.W-r.H)) > 1.0 || r.W > 48 {
			t.Fatalf("%s button should be a compact circular icon button, got wide pill %+v", name, r)
		}
	}

	// Bottom third (subtitle band, y >= 2*H/3) must be 100% clear of ALL buttons and scrim!
	bottomThirdTop := float32(winH) * 2 / 3
	for name, r := range map[string]ui.Rect{
		"Close":            closeRect,
		"Return to Window": returnRect,
		"Play/Pause":       playPauseRect,
	} {
		if r.Y+r.H > bottomThirdTop {
			t.Fatalf("%s button (bottom=%.1f) intrudes into bottom-third subtitle band (y>=%.1f)", name, r.Y+r.H, bottomThirdTop)
		}
	}

	// Check rendered pixels on hover:
	// 1) Top scrim subtly darkens top edge over bright slide,
	// 2) Frosted circular buttons visibly paint over bright slide,
	// 3) Bottom third subtitle band stays 100% pure untouched slide color!
	hoveredImg := tt.Image()
	topScrimPx := hoveredImg.RGBAAt(winW/2, 4)
	if topScrimPx.R >= slideBg.R-20 {
		t.Fatalf("expected subtle top scrim darkening near top edge, got %+v vs bg %+v", topScrimPx, slideBg)
	}
	centerBtnEdgePx := hoveredImg.RGBAAt(winW/2-14, winH/2)
	if centerBtnEdgePx.R >= slideBg.R-80 {
		t.Fatalf("expected dark frosted center Play/Pause button over bright slide, got %+v", centerBtnEdgePx)
	}
	for _, sx := range []int{24, 100, winW / 2, winW - 100, winW - 24} {
		for _, sy := range []int{int(bottomThirdTop) + 8, winH - 24, winH - 10} {
			assertPixelNear(t, hoveredImg, sx, sy, slideBg, 2, "bottom subtitle band on hover")
		}
	}

	// Clicking any button must NEVER start a window drag, while empty PiP background remains draggable.
	if !tt.DragRegionAt(ui.Point{X: 100, Y: winH - 30}) {
		t.Fatalf("expected empty PiP background to remain draggable on hover")
	}
	if tt.DragRegionAt(ui.Point{X: closeRect.X + closeRect.W/2, Y: closeRect.Y + closeRect.H/2}) {
		t.Fatalf("Close button must NOT be a window drag region")
	}
	if tt.DragRegionAt(ui.Point{X: returnRect.X + returnRect.W/2, Y: returnRect.Y + returnRect.H/2}) {
		t.Fatalf("Return to Window button must NOT be a window drag region")
	}
	if tt.DragRegionAt(ui.Point{X: playPauseRect.X + playPauseRect.W/2, Y: playPauseRect.Y + playPauseRect.H/2}) {
		t.Fatalf("Play/Pause button must NOT be a window drag region")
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

	tt := ui.NewTester(func() {
		RenderPIPHUD(PIPHUDProps{
			Paused: paused.Get,
			Muted:  muted.Get,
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
			WakeDuration: 500 * time.Millisecond,
		})
	}, winW, winH)
	t.Cleanup(tt.Close)

	// Reveal HUD via hover.
	tt.MoveTo(ui.Point{X: 120, Y: 120})
	tt.Advance(240 * time.Millisecond)

	// 1. Click center Play/Pause button -> toggles playback and updates accessible label Pause -> Play.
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

	// 2. Click optional top-right Mute toggle button.
	muteRect, ok := tt.Find("Mute")
	if !ok {
		t.Fatalf("expected Mute button when OnToggleMute is provided")
	}
	if muteRect.Y+muteRect.H > float32(winH)/3 {
		t.Fatalf("Mute button should sit cleanly in the top bar, got %+v", muteRect)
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

	// 3. Click Top-Right Return-to-Window button.
	if err := tt.Click("Return to Window"); err != nil {
		t.Fatalf("click Return to Window: %v", err)
	}
	if returns != 1 {
		t.Fatalf("expected returns=1, got %d", returns)
	}

	// 4. Click Top-Left Close button.
	if err := tt.Click("Close Picture-in-Picture"); err != nil {
		t.Fatalf("click Close Picture-in-Picture: %v", err)
	}
	if closes != 1 {
		t.Fatalf("expected closes=1, got %d", closes)
	}

	// Leave hover and settle back to hidden before testing keyboard wake & shortcuts.
	tt.MoveTo(ui.Point{X: -20, Y: -20})
	tt.Advance(220 * time.Millisecond)

	// 5. Space shortcut toggles playback and briefly wakes HUD, then auto-hides with zero idle ticks.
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

	// 6. Esc shortcut exits PiP (invokes OnReturn).
	tt.Key(0, ui.KeyEscape)
	if returns != 2 {
		t.Fatalf("Esc key did not exit PiP: returns=%d", returns)
	}

	// 7. Double-clicking empty PiP background exits PiP (returns to main window).
	tt.ClickCount(ui.Point{X: 120, Y: 160}, 2)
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
