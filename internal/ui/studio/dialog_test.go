package studio

import (
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func TestDialogMotionTokens(t *testing.T) {
	if DialogTransition.Animation.Duration != 200*time.Millisecond {
		t.Errorf("DialogTransition.Duration = %v, want 200ms", DialogTransition.Animation.Duration)
	}
	if DialogTransition.ExitDuration != 130*time.Millisecond {
		t.Errorf("DialogTransition.ExitDuration = %v, want 130ms", DialogTransition.ExitDuration)
	}
	if !DialogTransition.Opacity || !DialogTransition.Pose || !DialogTransition.Colors || !DialogTransition.Shadow {
		t.Errorf("DialogTransition flags = %+v, want Opacity, Pose, Colors, Shadow", DialogTransition)
	}
	if BackdropTransition.Animation.Duration != 180*time.Millisecond || BackdropTransition.ExitDuration != 130*time.Millisecond {
		t.Errorf("BackdropTransition durations = (%v, %v), want (180ms, 130ms)",
			BackdropTransition.Animation.Duration, BackdropTransition.ExitDuration)
	}
	if !BackdropTransition.Opacity {
		t.Error("BackdropTransition.Opacity should be true")
	}
	if OverlayTransition.Animation.Duration != 180*time.Millisecond || OverlayTransition.ExitDuration != 130*time.Millisecond {
		t.Errorf("OverlayTransition durations = (%v, %v), want (180ms, 130ms)",
			OverlayTransition.Animation.Duration, OverlayTransition.ExitDuration)
	}
	if !OverlayTransition.Opacity || !OverlayTransition.Pose {
		t.Errorf("OverlayTransition flags = %+v, want Opacity and Pose", OverlayTransition)
	}

	lightScrim := DialogScrimColor(false)
	darkScrim := DialogScrimColor(true)
	if lightScrim == darkScrim {
		t.Error("DialogScrimColor(false) and DialogScrimColor(true) should differ")
	}
}

func TestStudioDialogLifecycleAndAnimation(t *testing.T) {
	open := ui.NewSignal(false)
	clicks := 0
	colors := func() Colors { return LightColors }

	view := func() {
		ui.Themed(LightUITheme).Style(
			s.Width(s.Fill),
			s.Height(s.Fill),
			s.Background(s.RGB(255, 255, 255)),
		).Children(func() {
			ui.Text("Background Content")
			Dialog(open, colors, func(panel ui.Element) {
				// Caller Style() overrides width/padding/gap and must preserve DialogMotion().
				panel.Label("Sample Studio Dialog").Style(
					s.Width(280),
					s.Padding(20),
					s.Gap(10),
				)
				ui.Text("Studio Dialog Title").Style(s.FontSize(15), s.FontWeight(s.Semibold))
				ui.Button("Confirm Action").OnClick(func() {
					clicks++
					open.Set(false)
				})
			})
		})
	}

	tt := ui.NewTester(view, 420, 320)
	t.Cleanup(tt.Close)
	tt.Frame()

	scrimSample := func() uint8 {
		return tt.Image().RGBAAt(8, 8).G
	}

	if _, ok := tt.Find("Sample Studio Dialog"); ok {
		t.Fatal("dialog should not be mounted while open=false")
	}
	if got := scrimSample(); got != 255 {
		t.Fatalf("closed canvas corner G = %d, want 255", got)
	}

	// Open dialog and verify enter animation interpolates across frames.
	open.Set(true)
	tt.Frame()
	if _, ok := tt.Find("Sample Studio Dialog"); !ok {
		t.Fatal("Sample Studio Dialog not mounted when open=true")
	}
	if !tt.HasText("Studio Dialog Title") {
		t.Fatal("dialog title not rendered")
	}

	tt.Advance(40 * time.Millisecond)
	if !tt.Animating() {
		t.Error("expected dialog enter transition to be animating at 40ms")
	}
	midEnterG := scrimSample()

	tt.Advance(260 * time.Millisecond)
	if tt.Animating() {
		t.Error("expected dialog enter transition to settle after 300ms")
	}
	settledG := scrimSample()
	if !(midEnterG < 255 && midEnterG > settledG) {
		t.Errorf("expected backdrop scrim to fade smoothly on enter: midEnterG=%d settledG=%d (want 255 > mid > settled)", midEnterG, settledG)
	}

	// Escape key dismisses cleanly and animates out.
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if open.Peek() {
		t.Fatal("Escape key should set open=false")
	}
	tt.Advance(50 * time.Millisecond)
	if !tt.Animating() {
		t.Error("expected dialog exit transition to be animating at 50ms")
	}
	midExitG := scrimSample()
	if !(midExitG > settledG && midExitG < 255) {
		t.Errorf("expected backdrop scrim to fade smoothly on exit: settledG=%d midExitG=%d (want settled < mid < 255)", settledG, midExitG)
	}

	tt.Advance(220 * time.Millisecond)
	if tt.Animating() {
		t.Error("expected dialog exit transition to finish after 270ms")
	}
	if got := scrimSample(); got != 255 {
		t.Errorf("after exit settled, corner G = %d, want 255", got)
	}

	// Outside click on backdrop closes dialog cleanly.
	open.Set(true)
	tt.Frame()
	tt.Advance(260 * time.Millisecond)
	tt.ClickAt(ui.Point{X: 8, Y: 8})
	tt.Frame()
	if open.Peek() {
		t.Fatal("clicking backdrop should close dialog")
	}
	tt.Advance(260 * time.Millisecond)

	// Rapid close-then-reopen on consecutive frames (while exit animation is active).
	open.Set(true)
	tt.Frame()
	tt.Advance(260 * time.Millisecond)
	open.Set(false)
	tt.Frame()
	// Immediately reopen on the very next frame without waiting for exit to finish.
	open.Set(true)
	tt.Frame()
	if _, ok := tt.Find("Sample Studio Dialog"); !ok {
		t.Fatal("reopened dialog not found immediately after close")
	}
	if err := tt.Click("Confirm Action"); err != nil {
		t.Fatalf("click Confirm Action on rapidly reopened dialog: %v", err)
	}
	tt.Frame()
	if clicks != 1 {
		t.Errorf("clicks = %d, want 1", clicks)
	}
	if open.Peek() {
		t.Error("Confirm Action should close dialog")
	}
	tt.Advance(300 * time.Millisecond)
	if tt.Animating() {
		t.Error("expected all animations to settle after rapid close-reopen-close")
	}

	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("unexpected untracked reads: %s", strings.Join(u, "\n"))
	}
	if ow := tt.OwnedWrites(); len(ow) > 0 {
		t.Errorf("unexpected owned writes: %s", strings.Join(ow, "\n"))
	}
	if se := tt.StaticEffects(); len(se) > 0 {
		t.Errorf("unexpected static effects: %s", strings.Join(se, "\n"))
	}
}

func TestDialogMotionOnStandardUIDialog(t *testing.T) {
	open := ui.NewSignal(false)

	view := func() {
		ui.Themed(LightUITheme).Style(
			s.Width(s.Fill),
			s.Height(s.Fill),
			s.Background(s.RGB(255, 255, 255)),
		).Children(func() {
			ui.Dialog(open, func(panel ui.Element) {
				panel.Label("Preset Dialog").Style(s.Width(280), s.Gap(8), DialogMotion())
				ui.Text("Filter Preset")
			})
		})
	}

	tt := ui.NewTester(view, 400, 300)
	t.Cleanup(tt.Close)
	tt.Frame()

	scrimSample := func() uint8 {
		return tt.Image().RGBAAt(8, 8).G
	}

	open.Set(true)
	tt.Frame()
	tt.Advance(40 * time.Millisecond)
	if !tt.Animating() {
		t.Error("expected ui.Dialog with DialogMotion() to animate on enter")
	}
	midEnterG := scrimSample()

	tt.Advance(260 * time.Millisecond)
	if tt.Animating() {
		t.Error("expected ui.Dialog enter to settle")
	}
	settledG := scrimSample()
	if !(midEnterG < 255 && midEnterG > settledG) {
		t.Errorf("expected MyGo fadeWith backdrop fade on ui.Dialog: midEnterG=%d settledG=%d", midEnterG, settledG)
	}

	open.Set(false)
	tt.Frame()
	tt.Advance(50 * time.Millisecond)
	if !tt.Animating() {
		t.Error("expected ui.Dialog with DialogMotion() to animate on exit")
	}
	tt.Advance(260 * time.Millisecond)
	if tt.Animating() {
		t.Error("expected ui.Dialog exit to settle")
	}
}

func TestOverlayMotionAnimation(t *testing.T) {
	open := ui.NewSignal(false)

	view := func() {
		ui.Themed(LightUITheme).Style(
			s.Width(s.Fill),
			s.Height(s.Fill),
			s.Background(s.RGB(255, 255, 255)),
			s.Align(s.Start),
		).Children(func() {
			ui.Show(open, func() {
				ui.Box().
					Label("Overlay Strip").
					Style(
						s.Width(160),
						s.Height(40),
						s.Background(s.RGB(20, 20, 20)),
						OverlayMotion(),
					)
			})
		})
	}

	tt := ui.NewTester(view, 300, 200)
	t.Cleanup(tt.Close)
	tt.Frame()

	open.Set(true)
	tt.Frame()
	tt.Advance(40 * time.Millisecond)
	if !tt.Animating() {
		t.Error("expected OverlayMotion() to animate on enter")
	}
	tt.Advance(240 * time.Millisecond)
	if tt.Animating() {
		t.Error("expected OverlayMotion() enter to settle")
	}

	open.Set(false)
	tt.Frame()
	tt.Advance(50 * time.Millisecond)
	if !tt.Animating() {
		t.Error("expected OverlayMotion() to animate on exit")
	}
	tt.Advance(240 * time.Millisecond)
	if tt.Animating() {
		t.Error("expected OverlayMotion() exit to settle")
	}
}

func TestStudioDialogPanelInterpolationAndDarkScrim(t *testing.T) {
	open := ui.NewSignal(false)
	dark := ui.NewSignal(false)
	colors := func() Colors {
		if dark.Get() {
			return DarkColors
		}
		return LightColors
	}

	view := func() {
		ui.Themed(LightUITheme).Style(
			s.Width(s.Fill),
			s.Height(s.Fill),
			s.Background(s.RGB(255, 255, 255)),
		).Children(func() {
			Dialog(open, colors, func(panel ui.Element) {
				panel.Label("Interpolated Panel").Style(s.Width(200), s.Height(120))
				ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(s.RGB(255, 0, 0)))
			})
		})
	}

	tt := ui.NewTester(view, 400, 300)
	t.Cleanup(tt.Close)
	tt.Frame()

	scrimG := func() uint8 { return tt.Image().RGBAAt(8, 8).G }
	// Center of the 400x300 window lands right in the middle of the red panel fill.
	panelG := func() uint8 { return tt.Image().RGBAAt(200, 150).G }

	open.Set(true)
	tt.Frame()
	tt.Advance(30 * time.Millisecond)
	midPanelG := panelG()
	tt.Advance(260 * time.Millisecond)
	settledPanelG := panelG()
	settledLightScrimG := scrimG()

	// Red panel (G=0) fades in over white/scrim (G>0): mid-transition G must be strictly between 0 and background.
	if !(midPanelG > settledPanelG && settledPanelG == 0) {
		t.Errorf("expected panel opacity/pose to interpolate on enter: midPanelG=%d settledPanelG=%d", midPanelG, settledPanelG)
	}

	// Switching to dark palette darkens the adaptive scrim (0.56 alpha vs 0.42 alpha).
	dark.Set(true)
	tt.Frame()
	tt.Advance(260 * time.Millisecond)
	settledDarkScrimG := scrimG()
	if !(settledDarkScrimG < settledLightScrimG) {
		t.Errorf("expected dark scrim (%d) to be darker than light scrim (%d)", settledDarkScrimG, settledLightScrimG)
	}

	// Closing animates panel back toward background smoothly.
	open.Set(false)
	tt.Frame()
	tt.Advance(50 * time.Millisecond)
	midExitPanelG := panelG()
	tt.Advance(240 * time.Millisecond)
	afterExitPanelG := panelG()
	if !(midExitPanelG > 0 && midExitPanelG < afterExitPanelG && afterExitPanelG == 255) {
		t.Errorf("expected panel to interpolate on exit: midExitPanelG=%d afterExitPanelG=%d", midExitPanelG, afterExitPanelG)
	}
}

func TestStudioModalDialogAndConfirmDialogBaseComponents(t *testing.T) {
	for _, tc := range []struct {
		name  string
		dark  bool
		theme *ui.Theme
		col   Colors
	}{
		{"light", false, LightUITheme, LightColors},
		{"dark", true, DarkUITheme, DarkColors},
	} {
		t.Run(tc.name, func(t *testing.T) {
			modalOpen := ui.NewSignal(false)
			confirmOpen := ui.NewSignal(false)
			draft := ui.NewSignal("Cloudflare R2")
			errMsg := ui.NewSignal("Endpoint is required.")
			saved := 0
			confirmed := 0
			colors := func() Colors { return tc.col }

			view := func() {
				ui.Themed(tc.theme).Style(
					s.Width(s.Fill),
					s.Height(s.Fill),
					s.Background(tc.col.Canvas),
				).Children(func() {
					ui.Text("Main Canvas")
					ModalDialog(modalOpen, colors, DialogOptions{
						Label:      "Edit Source Modal",
						Title:      "Edit Media Source",
						Subtitle:   "Update connection settings for your remote media source.",
						ShowClose:  true,
						CloseLabel: "Close Modal",
						Width:      440,
						Body: func() {
							TextInput(draft, colors).
								Label("Source Name").
								Placeholder("My Media Source").
								Style(s.Width(s.Fill))
							DialogErrorBanner(errMsg.Get, colors, "Modal Error Banner")
						},
						Footer: func() {
							Button("Cancel", ButtonSecondary, colors, func() { modalOpen.Set(false) })
							Button("Save Changes", ButtonPrimary, colors, func() {
								saved++
								modalOpen.Set(false)
							})
						},
					})

					ConfirmDialog(confirmOpen, colors, ConfirmDialogOptions{
						Label:        "Confirm Delete Modal",
						Title:        "Remove Media Source",
						Description:  "Original files on disk will not be deleted.",
						ShowClose:    true,
						CloseLabel:   "Close Confirm",
						Width:        420,
						CancelText:   "Cancel",
						ConfirmText:  "Remove Source",
						ConfirmLabel: "Confirm Delete Action",
						Danger:       true,
						OnConfirm: func() {
							confirmed++
							confirmOpen.Set(false)
						},
					})
				})
			}

			tt := ui.NewTester(view, 720, 480)
			t.Cleanup(tt.Close)
			tt.SetDark(tc.dark)
			tt.Frame()

			// 1. Open ModalDialog, verify structure, preview snapshot, and Save button.
			modalOpen.Set(true)
			tt.Frame()
			tt.Advance(260 * time.Millisecond)
			tt.Frame()

			if _, ok := tt.Find("Edit Source Modal"); !ok {
				t.Fatal("Edit Source Modal not found")
			}
			if _, ok := tt.Find("Modal Error Banner"); !ok {
				t.Fatal("Modal Error Banner not found")
			}
			if _, ok := tt.Find("Close Modal"); !ok {
				t.Fatal("circular close button not found")
			}
			if outDir := os.Getenv("BEEPLAYER_DUMP_DIALOG_DIR"); outDir != "" {
				_ = os.MkdirAll(outDir, 0o755)
				if img := tt.Image(); img != nil {
					if f, err := os.Create(filepath.Join(outDir, "modal-"+tc.name+".png")); err == nil {
						_ = png.Encode(f, img)
						_ = f.Close()
					}
				}
			}
			if err := tt.Click("Save Changes"); err != nil {
				t.Fatalf("click Save Changes: %v", err)
			}
			tt.Frame()
			tt.Advance(200 * time.Millisecond)
			if saved != 1 || modalOpen.Peek() {
				t.Fatalf("after Save Changes: saved=%d open=%v, want 1, false", saved, modalOpen.Peek())
			}

			// 2. Open ConfirmDialog, capture preview snapshot, and confirm destructive action.
			confirmOpen.Set(true)
			tt.Frame()
			tt.Advance(260 * time.Millisecond)
			tt.Frame()

			if _, ok := tt.Find("Confirm Delete Modal"); !ok {
				t.Fatal("Confirm Delete Modal not found")
			}
			if outDir := os.Getenv("BEEPLAYER_DUMP_DIALOG_DIR"); outDir != "" {
				_ = os.MkdirAll(outDir, 0o755)
				if img := tt.Image(); img != nil {
					if f, err := os.Create(filepath.Join(outDir, "confirm-"+tc.name+".png")); err == nil {
						_ = png.Encode(f, img)
						_ = f.Close()
					}
				}
			}
			if err := tt.Click("Confirm Delete Action"); err != nil {
				t.Fatalf("click Confirm Delete Action: %v", err)
			}
			tt.Frame()
			tt.Advance(200 * time.Millisecond)
			if confirmed != 1 || confirmOpen.Peek() {
				t.Fatalf("after Confirm: confirmed=%d open=%v, want 1, false", confirmed, confirmOpen.Peek())
			}

			if u := tt.Untracked(); len(u) > 0 {
				t.Errorf("unexpected untracked reads: %s", strings.Join(u, "\n"))
			}
			if ow := tt.OwnedWrites(); len(ow) > 0 {
				t.Errorf("unexpected owned writes: %s", strings.Join(ow, "\n"))
			}
			if se := tt.StaticEffects(); len(se) > 0 {
				t.Errorf("unexpected static effects: %s", strings.Join(se, "\n"))
			}
		})
	}
}
