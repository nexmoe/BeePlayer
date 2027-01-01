package studio

import (
	"fmt"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/platform"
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

	tt := ui.NewTester(view, 720, 480)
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

	tt := ui.NewTester(view, 720, 480)
	t.Cleanup(tt.Close)
	tt.Frame()

	scrimG := func() uint8 { return tt.Image().RGBAAt(8, 8).G }
	// Center of the 720x480 desktop window lands right in the middle of the red panel fill.
	panelG := func() uint8 { return tt.Image().RGBAAt(360, 240).G }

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


func assertNoDialogHorizontalOverflow(t *testing.T, tt *ui.Tester, width float32, context string) {
	t.Helper()
	const tol float32 = 2.0
	for _, info := range tt.AccessAll() {
		r := info.Bounds
		if r.W <= 0 || r.H <= 0 {
			continue
		}
		if r.X < -tol || r.X+r.W > width+tol {
			t.Errorf("%s: element %q (role=%v) overflows viewport width %.0f: rect={X:%.1f, Y:%.1f, W:%.1f, H:%.1f}",
				context, info.Name, info.Role, width, r.X, r.Y, r.W, r.H)
		}
	}
}

func TestUseBottomDrawerRules(t *testing.T) {
	// Verify DrawerTransition motion tokens.
	if DrawerTransition.Animation.Duration != 250*time.Millisecond {
		t.Errorf("DrawerTransition.Duration = %v, want 250ms", DrawerTransition.Animation.Duration)
	}
	if DrawerTransition.ExitDuration != 170*time.Millisecond {
		t.Errorf("DrawerTransition.ExitDuration = %v, want 170ms", DrawerTransition.ExitDuration)
	}
	if !DrawerTransition.Opacity || !DrawerTransition.Pose || !DrawerTransition.Colors || !DrawerTransition.Shadow {
		t.Errorf("DrawerTransition flags = %+v, want Opacity, Pose, Colors, Shadow", DrawerTransition)
	}

	// Ensure clean platform flags before & after.
	prevBig := platform.IsBigScreen()
	prevTV := platform.IsTVOrBigScreen() && !prevBig
	platform.SetBigScreenMode(false)
	platform.SetTVDeviceDetected(false)
	t.Cleanup(func() {
		platform.SetBigScreenMode(prevBig)
		platform.SetTVDeviceDetected(prevTV)
	})

	// Host UseBottomDrawer checks across key viewports.
	cases := []struct {
		name        string
		vw, vh      float32
		scopedRight bool
		want        bool
	}{
		{"iPhone17_402x874", 402, 874, false, true},
		{"iPhoneDuoCover_466x678", 466, 678, false, true},
		{"JustBelowBreakpoint_679x800", 679, 800, false, true},
		{"AtBreakpoint_680x800", 680, 800, false, platform.IsMobile()},
		{"Desktop_1280x800", 1280, 800, false, platform.IsMobile()},
		{"ZeroViewport", 0, 0, false, platform.IsMobile()},
		{"RightScopedOnPhone_402x874", 402, 874, true, false},
		{"RightScopedOnDesktop_1280x800", 1280, 800, true, false},
	}
	for _, tc := range cases {
		if got := UseBottomDrawer(tc.vw, tc.vh, tc.scopedRight); got != tc.want {
			t.Errorf("%s: UseBottomDrawer(%.0f, %.0f, %v) = %v, want %v",
				tc.name, tc.vw, tc.vh, tc.scopedRight, got, tc.want)
		}
	}

	// TV / Big Screen always stays centered modal, even at compact phone widths.
	platform.SetBigScreenMode(true)
	if UseBottomDrawer(402, 874, false) {
		t.Error("UseBottomDrawer(402, 874, false) should be false in BigScreen mode")
	}
	platform.SetBigScreenMode(false)
	platform.SetTVDeviceDetected(true)
	if UseBottomDrawer(402, 874, false) {
		t.Error("UseBottomDrawer(402, 874, false) should be false on TV device")
	}
	platform.SetTVDeviceDetected(false)

	// Pure matrix covering mobile (iOS/Android including wide foldables) & TV overrides.
	matrix := []struct {
		name          string
		vw, vh        float32
		scopedRight   bool
		mobile        bool
		tvOrBigScreen bool
		want          bool
	}{
		{"MobilePhonePortrait_402x874", 402, 874, false, true, false, true},
		{"MobileDuoCover_466x678", 466, 678, false, true, false, true},
		{"MobileDuoUnfoldedLandscape_951x669", 951, 669, false, true, false, true},
		{"MobileDuoUnfoldedPortrait_669x951", 669, 951, false, true, false, true},
		{"MobilePhoneLandscape_874x402", 874, 402, false, true, false, true},
		{"MobileRightScoped_951x669", 951, 669, true, true, false, false},
		{"AndroidTV_1920x1080", 1920, 1080, false, true, true, false},
		{"DesktopCompact_500x700", 500, 700, false, false, false, true},
		{"DesktopStandard_1280x800", 1280, 800, false, false, false, false},
		{"DesktopZeroViewport", 0, 0, false, false, false, false},
	}
	for _, tc := range matrix {
		if got := useBottomDrawer(tc.vw, tc.vh, tc.scopedRight, tc.mobile, tc.tvOrBigScreen); got != tc.want {
			t.Errorf("%s: useBottomDrawer = %v, want %v", tc.name, got, tc.want)
		}
	}

	// Verify wide mobile drawer width capping (e.g. iPhone Duo unfolded 951px).
	if w := drawerWideWidth(951, 440); w != 540 {
		t.Errorf("drawerWideWidth(951, 440) = %.1f, want 540", w)
	}
	if w := drawerWideWidth(951, 640); w != 640 {
		t.Errorf("drawerWideWidth(951, 640) = %.1f, want 640", w)
	}
	if w := drawerWideWidth(620, 700); w != 620 {
		t.Errorf("drawerWideWidth(620, 700) = %.1f, want 620", w)
	}
}

func TestModalDialogBottomDrawerModeAndSwipeDismiss(t *testing.T) {
	const (
		vw         float32 = 402
		vh         float32 = 874
		safeTop    float32 = 59
		safeBottom float32 = 34
	)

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
			open := ui.NewSignal(false)
			draft := ui.NewSignal("Home NAS")
			onCloseCalls := 0
			colors := func() Colors { return tc.col }

			view := func() {
				ui.Themed(tc.theme).Style(
					s.Width(s.Fill),
					s.Height(s.Fill),
					s.Background(tc.col.Canvas),
				).Children(func() {
					ui.Text("Background Page")
					ModalDialog(open, colors, DialogOptions{
						Label:      "Add Source Drawer",
						Title:      "Add Media Source",
						Subtitle:   "Connect SMB, WebDAV, or cloud storage.",
						ShowClose:  true,
						CloseLabel: "Close Drawer",
						Width:      440,
						OnClose: func() {
							onCloseCalls++
							open.Set(false)
						},
						Body: func() {
							TextInput(draft, colors).
								Label("Source Name").
								Style(s.Width(s.Fill))
						},
						Footer: func() {
							Button("Cancel", ButtonSecondary, colors, func() { open.Set(false) })
							Button("Save", ButtonPrimary, colors, func() { open.Set(false) })
						},
					})
				})
			}

			tt := ui.NewTester(view, vw, vh)
			t.Cleanup(tt.Close)
			tt.SetDark(tc.dark)
			tt.SetInsets(safeTop, 0, safeBottom, 0)
			tt.Frame()

			open.Set(true)
			tt.Frame()
			tt.Advance(300 * time.Millisecond)
			tt.Frame()

			panelRect, ok := tt.Find("Add Source Drawer")
			if !ok {
				t.Fatal("Add Source Drawer not found")
			}
			grabberRect, ok := tt.Find("Drawer Grabber")
			if !ok {
				t.Fatal("Drawer Grabber not found in mobile drawer mode")
			}

			// Flush to bottom edge and edge-to-edge horizontally on 402 DIP phone.
			if math.Abs(float64((panelRect.Y+panelRect.H)-vh)) > 2.0 {
				t.Errorf("drawer bottom = %.1f, want flush to viewport bottom %.1f (rect=%+v)",
					panelRect.Y+panelRect.H, vh, panelRect)
			}
			if math.Abs(float64(panelRect.X)) > 1.5 || math.Abs(float64(panelRect.W-vw)) > 2.0 {
				t.Errorf("drawer horizontal bounds = [%.1f, %.1f], want [0, %.1f]",
					panelRect.X, panelRect.X+panelRect.W, vw)
			}
			if panelRect.Y < safeTop+28-2 {
				t.Errorf("drawer top Y=%.1f encroaches top clearance %.1f", panelRect.Y, safeTop+28)
			}
			if grabberRect.Y < panelRect.Y-1 || grabberRect.Y > panelRect.Y+16 {
				t.Errorf("grabber Y=%.1f should sit at top of drawer panel Y=%.1f", grabberRect.Y, panelRect.Y)
			}

			// Footer actions stay clear of the bottom home indicator (safeBottom=34).
			saveRect, ok := tt.Find("Save")
			if !ok {
				t.Fatal("Save button not found")
			}
			if saveRect.Y+saveRect.H > vh-safeBottom+1 {
				t.Errorf("Save button bottom=%.1f overlaps home indicator inset (max %.1f)",
					saveRect.Y+saveRect.H, vh-safeBottom)
			}
			assertNoDialogHorizontalOverflow(t, tt, vw, tc.name+"/modal-drawer")

			// Live mid-drag tracking + short drag (< 84 DIP) springs back and does NOT dismiss.
			grabCenter := ui.Point{X: grabberRect.X + grabberRect.W/2, Y: grabberRect.Y + grabberRect.H/2}
			tt.Press(grabCenter, 0)
			tt.MoveTo(ui.Point{X: grabCenter.X, Y: grabCenter.Y + 42})
			tt.Frame()
			midDragRect, ok := tt.Find("Add Source Drawer")
			if !ok {
				t.Fatal("drawer missing during active drag")
			}
			if midDragRect.Y < panelRect.Y+30 {
				t.Errorf("drawer should translate downward live with finger: restingY=%.1f midDragY=%.1f",
					panelRect.Y, midDragRect.Y)
			}
			tt.Release(ui.Point{X: grabCenter.X, Y: grabCenter.Y + 42})
			tt.Advance(300 * time.Millisecond)
			tt.Frame()
			if !open.Peek() || onCloseCalls != 0 {
				t.Fatalf("short drag (42 DIP) should not dismiss: open=%v onCloseCalls=%d", open.Peek(), onCloseCalls)
			}
			afterCancelRect, ok := tt.Find("Add Source Drawer")
			if !ok {
				t.Fatal("drawer missing after cancelled drag")
			}
			if math.Abs(float64((afterCancelRect.Y+afterCancelRect.H)-vh)) > 2.0 {
				t.Errorf("drawer did not spring back flush to bottom after cancel: bottom=%.1f want %.1f",
					afterCancelRect.Y+afterCancelRect.H, vh)
			}

			// Full swipe-down drag (> 84 DIP) on Drawer Grabber triggers OnClose and closes signal.
			tt.Drag(grabCenter, ui.Point{X: grabCenter.X, Y: grabCenter.Y + 120})
			tt.Frame()
			if open.Peek() || onCloseCalls != 1 {
				t.Fatalf("swipe-down past 84 DIP should dismiss via OnClose: open=%v onCloseCalls=%d", open.Peek(), onCloseCalls)
			}
			tt.Advance(260 * time.Millisecond)
			tt.Frame()
			if _, ok := tt.Find("Add Source Drawer"); ok {
				t.Fatal("drawer should unmount after exit animation settles")
			}

			// Reopen and verify swipe-down from the header region also dismisses.
			open.Set(true)
			tt.Frame()
			tt.Advance(300 * time.Millisecond)
			tt.Frame()
			reopenedRect, ok := tt.Find("Add Source Drawer")
			if !ok {
				t.Fatal("reopened drawer not found")
			}
			headerStart := ui.Point{X: reopenedRect.X + 80, Y: reopenedRect.Y + 34}
			tt.Drag(headerStart, ui.Point{X: headerStart.X, Y: headerStart.Y + 110})
			tt.Frame()
			if open.Peek() || onCloseCalls != 2 {
				t.Fatalf("header swipe-down should dismiss via OnClose: open=%v onCloseCalls=%d", open.Peek(), onCloseCalls)
			}
			tt.Advance(260 * time.Millisecond)

			// Reopen and verify software keyboard awareness (safe.Bottom > 120 lifts drawer above keyboard).
			open.Set(true)
			tt.Frame()
			tt.Advance(300 * time.Millisecond)
			tt.SetInsets(safeTop, 0, 336, 0)
			tt.Frame()
			tt.Advance(260 * time.Millisecond)
			tt.Frame()
			kbRect, ok := tt.Find("Add Source Drawer")
			if !ok {
				t.Fatal("drawer not found with keyboard open")
			}
			if kbRect.Y+kbRect.H > vh-336+2 {
				t.Errorf("drawer bottom=%.1f did not lift above 336 DIP keyboard (max %.1f)",
					kbRect.Y+kbRect.H, vh-336)
			}
			if kbRect.Y < safeTop+28-2 {
				t.Errorf("drawer top=%.1f encroached status bar with keyboard open", kbRect.Y)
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

func TestModalDialogBottomDrawerTallScrollableBody(t *testing.T) {
	const (
		vw         float32 = 402
		vh         float32 = 874
		safeTop    float32 = 59
		safeBottom float32 = 34
	)
	open := ui.NewSignal(true)
	submitted := 0
	colors := func() Colors { return DarkColors }

	view := func() {
		ui.Themed(DarkUITheme).Style(
			s.Width(s.Fill),
			s.Height(s.Fill),
			s.Background(DarkColors.Canvas),
		).Children(func() {
			// ScrollBody is intentionally false: drawer mode must automatically make Body scrollable
			// so tall forms never push footer action buttons off-screen.
			ModalDialog(open, colors, DialogOptions{
				Label:      "Tall Form Drawer",
				Title:      "Configure WebDAV Source",
				ShowClose:  true,
				ScrollBody: false,
				BodyLabel:  "Tall Form Body",
				Body: func() {
					for i := 1; i <= 24; i++ {
						ui.Box().Style(s.Width(s.Fill), s.Height(48), s.NoShrink(true)).Children(func() {
							ui.Text(fmt.Sprintf("Field Row %d", i))
						})
					}
				},
				Footer: func() {
					Button("Submit Form", ButtonPrimary, colors, func() {
						submitted++
						open.Set(false)
					})
				},
			})
		})
	}

	tt := ui.NewTester(view, vw, vh)
	t.Cleanup(tt.Close)
	tt.SetDark(true)
	tt.SetInsets(safeTop, 0, safeBottom, 0)
	tt.Frame()
	tt.Advance(300 * time.Millisecond)
	tt.Frame()

	panelRect, ok := tt.Find("Tall Form Drawer")
	if !ok {
		t.Fatal("Tall Form Drawer not found")
	}
	wantMaxH := vh - (safeTop + 28)
	if panelRect.H > wantMaxH+2 {
		t.Errorf("tall drawer height=%.1f exceeds maxHeight %.1f", panelRect.H, wantMaxH)
	}
	if panelRect.Y < safeTop+28-2 {
		t.Errorf("tall drawer top=%.1f overlaps status bar clearance %.1f", panelRect.Y, safeTop+28)
	}
	if math.Abs(float64((panelRect.Y+panelRect.H)-vh)) > 2.0 {
		t.Errorf("tall drawer bottom=%.1f, want flush to %.1f", panelRect.Y+panelRect.H, vh)
	}

	submitRect, ok := tt.Find("Submit Form")
	if !ok {
		t.Fatal("Submit Form button not found")
	}
	if submitRect.Y+submitRect.H > vh-safeBottom+1 {
		t.Errorf("Submit Form button pushed into/past home indicator: bottom=%.1f max=%.1f",
			submitRect.Y+submitRect.H, vh-safeBottom)
	}
	assertNoDialogHorizontalOverflow(t, tt, vw, "tall-scrollable-drawer")

	if err := tt.Click("Submit Form"); err != nil {
		t.Fatalf("click Submit Form in tall drawer: %v", err)
	}
	tt.Frame()
	if submitted != 1 || open.Peek() {
		t.Fatalf("after Submit Form: submitted=%d open=%v, want 1, false", submitted, open.Peek())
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

func TestConfirmDialogBottomDrawerTouchTargetsAndDismiss(t *testing.T) {
	const (
		vw         float32 = 402
		vh         float32 = 874
		safeTop    float32 = 59
		safeBottom float32 = 34
	)

	open := ui.NewSignal(true)
	busy := ui.NewSignal(false)
	confirmed := 0
	colors := func() Colors { return DarkColors }

	view := func() {
		ui.Themed(DarkUITheme).Style(
			s.Width(s.Fill),
			s.Height(s.Fill),
			s.Background(DarkColors.Canvas),
		).Children(func() {
			ConfirmDialog(open, colors, ConfirmDialogOptions{
				Label:        "Confirm Delete Drawer",
				Title:        "Remove Media Source",
				Description:  "Original files on disk will not be deleted.",
				ShowClose:    true,
				CloseLabel:   "Close Confirm",
				CancelText:   "Cancel",
				ConfirmText:  "Remove Source",
				ConfirmLabel: "Confirm Delete Pill",
				Danger:       true,
				Busy:         busy.Get,
				OnConfirm: func() {
					confirmed++
					open.Set(false)
				},
			})
		})
	}

	tt := ui.NewTester(view, vw, vh)
	t.Cleanup(tt.Close)
	tt.SetDark(true)
	tt.SetInsets(safeTop, 0, safeBottom, 0)
	tt.Frame()
	tt.Advance(300 * time.Millisecond)
	tt.Frame()

	panelRect, ok := tt.Find("Confirm Delete Drawer")
	if !ok {
		t.Fatal("Confirm Delete Drawer not found")
	}
	grabberRect, ok := tt.Find("Drawer Grabber")
	if !ok {
		t.Fatal("Drawer Grabber not found on ConfirmDialog")
	}
	if math.Abs(float64((panelRect.Y+panelRect.H)-vh)) > 2.0 {
		t.Errorf("ConfirmDialog drawer bottom=%.1f, want flush to %.1f", panelRect.Y+panelRect.H, vh)
	}
	// Short confirmation sheet should hug its content rather than stretching full screen.
	if panelRect.H > 420 {
		t.Errorf("ConfirmDialog drawer height=%.1f unexpectedly tall for short content", panelRect.H)
	}

	cancelRect, ok := tt.Find("Cancel")
	if !ok {
		t.Fatal("Cancel button not found")
	}
	confirmRect, ok := tt.Find("Confirm Delete Pill")
	if !ok {
		t.Fatal("Confirm Delete Pill not found")
	}
	if cancelRect.H < 42 {
		t.Errorf("Cancel pill height=%.1f, want >= 42 DIP touch target in drawer mode", cancelRect.H)
	}
	if confirmRect.H < 42 {
		t.Errorf("Confirm pill height=%.1f, want >= 42 DIP touch target in drawer mode", confirmRect.H)
	}
	if confirmRect.Y+confirmRect.H > vh-safeBottom+1 {
		t.Errorf("Confirm pill bottom=%.1f overlaps home indicator (max %.1f)",
			confirmRect.Y+confirmRect.H, vh-safeBottom)
	}
	assertNoDialogHorizontalOverflow(t, tt, vw, "confirm-drawer")

	// When Busy() is true, swipe-down must not dismiss and springs cleanly back.
	busy.Set(true)
	tt.Frame()
	grabCenter := ui.Point{X: grabberRect.X + grabberRect.W/2, Y: grabberRect.Y + grabberRect.H/2}
	tt.Drag(grabCenter, ui.Point{X: grabCenter.X, Y: grabCenter.Y + 120})
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	if !open.Peek() {
		t.Fatal("ConfirmDialog should refuse swipe-down dismissal while Busy() == true")
	}

	// When not busy, swipe-down closes open signal cleanly.
	busy.Set(false)
	tt.Frame()
	tt.Drag(grabCenter, ui.Point{X: grabCenter.X, Y: grabCenter.Y + 120})
	tt.Frame()
	if open.Peek() {
		t.Fatal("ConfirmDialog swipe-down past 84 DIP should set open=false")
	}
	tt.Advance(260 * time.Millisecond)

	// Reopen and tap destructive confirm pill.
	open.Set(true)
	tt.Frame()
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	if err := tt.Click("Confirm Delete Pill"); err != nil {
		t.Fatalf("click Confirm Delete Pill: %v", err)
	}
	tt.Frame()
	if confirmed != 1 || open.Peek() {
		t.Fatalf("after Confirm click: confirmed=%d open=%v, want 1, false", confirmed, open.Peek())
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

func TestStudioDialogLowLevelDrawerMode(t *testing.T) {
	const (
		vw         float32 = 402
		vh         float32 = 874
		safeTop    float32 = 59
		safeBottom float32 = 34
	)

	open := ui.NewSignal(true)
	clicks := 0
	colors := func() Colors { return DarkColors }

	view := func() {
		ui.Themed(DarkUITheme).Style(
			s.Width(s.Fill),
			s.Height(s.Fill),
			s.Background(DarkColors.Canvas),
		).Children(func() {
			Dialog(open, colors, func(panel ui.Element) {
				panel.Label("Raw Drawer Dialog").Style(s.Padding(20), s.Gap(12))
				ui.Text("Quick Sheet")
				Button("Got It", ButtonPrimary, colors, func() {
					clicks++
					open.Set(false)
				})
			})
		})
	}

	tt := ui.NewTester(view, vw, vh)
	t.Cleanup(tt.Close)
	tt.SetDark(true)
	tt.SetInsets(safeTop, 0, safeBottom, 0)
	tt.Frame()
	tt.Advance(300 * time.Millisecond)
	tt.Frame()

	panelRect, ok := tt.Find("Raw Drawer Dialog")
	if !ok {
		t.Fatal("Raw Drawer Dialog not found")
	}
	if math.Abs(float64((panelRect.Y+panelRect.H)-vh)) > 2.0 {
		t.Errorf("low-level Dialog drawer bottom=%.1f, want flush to %.1f", panelRect.Y+panelRect.H, vh)
	}
	if math.Abs(float64(panelRect.W-vw)) > 2.0 {
		t.Errorf("low-level Dialog drawer width=%.1f, want full phone width %.1f", panelRect.W, vw)
	}
	btnRect, ok := tt.Find("Got It")
	if !ok {
		t.Fatal("Got It button not found")
	}
	if btnRect.Y+btnRect.H > vh-safeBottom+1 {
		t.Errorf("low-level Dialog content bottom=%.1f overlaps home indicator (max %.1f)",
			btnRect.Y+btnRect.H, vh-safeBottom)
	}
	if err := tt.Click("Got It"); err != nil {
		t.Fatalf("click Got It: %v", err)
	}
	tt.Frame()
	if clicks != 1 || open.Peek() {
		t.Fatalf("after Got It click: clicks=%d open=%v, want 1, false", clicks, open.Peek())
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

func TestModalDialogRightScopedAndDesktopStayCentered(t *testing.T) {
	t.Run("desktop_1280x800_centered", func(t *testing.T) {
		open := ui.NewSignal(true)
		view := func() {
			ui.Themed(DarkUITheme).Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
				ModalDialog(open, func() Colors { return DarkColors }, DialogOptions{
					Label: "Desktop Centered Modal",
					Title: "Desktop Dialog",
					Width: 440,
					Body:  func() { ui.Text("Centered body") },
				})
			})
		}
		tt := ui.NewTester(view, 1280, 800)
		t.Cleanup(tt.Close)
		tt.Frame()
		tt.Advance(300 * time.Millisecond)
		tt.Frame()

		if _, ok := tt.Find("Drawer Grabber"); ok {
			t.Fatal("desktop dialog should NOT render Drawer Grabber")
		}
		r, ok := tt.Find("Desktop Centered Modal")
		if !ok {
			t.Fatal("Desktop Centered Modal not found")
		}
		if r.Y+r.H >= 800-40 {
			t.Errorf("desktop dialog should be vertically centered, not bottom-anchored: rect=%+v", r)
		}
		if math.Abs(float64(r.W-440)) > 2.0 {
			t.Errorf("desktop dialog width=%.1f, want 440", r.W)
		}
	})

	t.Run("right_scoped_sidebar_stays_centered_on_narrow_viewport", func(t *testing.T) {
		open := ui.NewSignal(true)
		paneW := ui.NewSignal[float32](360)
		view := func() {
			ui.Themed(DarkUITheme).Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
				ModalDialog(open, func() Colors { return DarkColors }, DialogOptions{
					Label:           "Sidebar Scoped Modal",
					Title:           "Rename Chat",
					Width:           320,
					ScopeRightWidth: paneW,
					Body:            func() { ui.Text("Sidebar modal body") },
				})
			})
		}
		tt := ui.NewTester(view, 466, 678)
		t.Cleanup(tt.Close)
		tt.Frame()
		tt.Advance(300 * time.Millisecond)
		tt.Frame()

		if _, ok := tt.Find("Drawer Grabber"); ok {
			t.Fatal("right-scoped sidebar modal should NOT render Drawer Grabber")
		}
		r, ok := tt.Find("Sidebar Scoped Modal")
		if !ok {
			t.Fatal("Sidebar Scoped Modal not found")
		}
		if r.Y+r.H >= 678-40 {
			t.Errorf("right-scoped sidebar modal should stay vertically centered, not bottom-anchored: rect=%+v", r)
		}
	})
}

func TestModalDialogWideAndFooterlessDrawer(t *testing.T) {
	t.Run("wide_mobile_640x800_centers_at_540", func(t *testing.T) {
		open := ui.NewSignal(true)
		view := func() {
			ui.Themed(DarkUITheme).Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
				ModalDialog(open, func() Colors { return DarkColors }, DialogOptions{
					Label: "Wide Drawer",
					Title: "Unfolded Sheet",
					Width: 440,
					Body:  func() { ui.Text("Centered bottom sheet on wide mobile screens") },
				})
			})
		}
		tt := ui.NewTester(view, 640, 800)
		t.Cleanup(tt.Close)
		tt.Frame()
		tt.Advance(300 * time.Millisecond)
		tt.Frame()

		r, ok := tt.Find("Wide Drawer")
		if !ok {
			t.Fatal("Wide Drawer not found")
		}
		if math.Abs(float64(r.W-540)) > 2.0 {
			t.Errorf("wide drawer width=%.1f, want 540", r.W)
		}
		if math.Abs(float64(r.X-50)) > 2.0 {
			t.Errorf("wide drawer X=%.1f, want centered at 50", r.X)
		}
		if math.Abs(float64((r.Y+r.H)-800)) > 2.0 {
			t.Errorf("wide drawer bottom=%.1f, want flush to 800", r.Y+r.H)
		}
	})

	t.Run("footerless_drawer_clears_home_indicator", func(t *testing.T) {
		const (
			vw         float32 = 402
			vh         float32 = 874
			safeTop    float32 = 59
			safeBottom float32 = 34
		)
		open := ui.NewSignal(true)
		view := func() {
			ui.Themed(DarkUITheme).Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
				ModalDialog(open, func() Colors { return DarkColors }, DialogOptions{
					Label: "Footerless Drawer",
					Title: "Details",
					Body: func() {
						Button("Primary Action", ButtonPrimary, func() Colors { return DarkColors }, func() {})
					},
				})
			})
		}
		tt := ui.NewTester(view, vw, vh)
		t.Cleanup(tt.Close)
		tt.SetInsets(safeTop, 0, safeBottom, 0)
		tt.Frame()
		tt.Advance(300 * time.Millisecond)
		tt.Frame()

		btnRect, ok := tt.Find("Primary Action")
		if !ok {
			t.Fatal("Primary Action not found")
		}
		if btnRect.Y+btnRect.H > vh-safeBottom+1 {
			t.Errorf("footerless drawer body bottom=%.1f overlaps home indicator (max %.1f)",
				btnRect.Y+btnRect.H, vh-safeBottom)
		}
	})
}

func TestDrawerGesturesFlickRubberBandAndBodyPull(t *testing.T) {
	const (
		vw float32 = 402
		vh float32 = 874
	)
	colors := func() Colors { return DarkColors }

	t.Run("fast_flick_dismisses_under_distance_threshold", func(t *testing.T) {
		open := ui.NewSignal(true)
		view := func() {
			ui.Themed(DarkUITheme).Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
				ModalDialog(open, colors, DialogOptions{
					Label: "Flick Drawer",
					Title: "Edit Setting",
					Body: func() {
						ui.Text("Body content")
					},
				})
			})
		}
		tt := ui.NewTester(view, vw, vh)
		t.Cleanup(tt.Close)
		tt.Frame()
		tt.Advance(300 * time.Millisecond)
		tt.Frame()

		grab, ok := tt.Find("Drawer Grabber")
		if !ok {
			t.Fatal("Drawer Grabber not found")
		}
		start := ui.Point{X: grab.X + grab.W/2, Y: grab.Y + grab.H/2}
		tt.Press(start, 0)
		tt.Advance(16 * time.Millisecond)
		tt.MoveTo(ui.Point{X: start.X, Y: start.Y + 22})
		tt.Advance(16 * time.Millisecond)
		tt.MoveTo(ui.Point{X: start.X, Y: start.Y + 46})
		tt.Release(ui.Point{X: start.X, Y: start.Y + 46})
		tt.Frame()

		if open.Peek() {
			t.Fatal("expected fast downward flick (46 DIP in 32ms) to dismiss drawer")
		}
	})

	t.Run("upward_drag_applies_rubber_band_resistance", func(t *testing.T) {
		open := ui.NewSignal(true)
		view := func() {
			ui.Themed(DarkUITheme).Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
				ModalDialog(open, colors, DialogOptions{
					Label: "Rubber Drawer",
					Title: "Rubber Test",
					Body:  func() { ui.Text("Hello") },
				})
			})
		}
		tt := ui.NewTester(view, vw, vh)
		t.Cleanup(tt.Close)
		tt.Frame()
		tt.Advance(300 * time.Millisecond)
		tt.Frame()

		restRect, ok := tt.Find("Rubber Drawer")
		if !ok {
			t.Fatal("Rubber Drawer not found")
		}
		grab, ok := tt.Find("Drawer Grabber")
		if !ok {
			t.Fatal("Drawer Grabber not found")
		}
		start := ui.Point{X: grab.X + grab.W/2, Y: grab.Y + grab.H/2}
		tt.Press(start, 0)
		tt.MoveTo(ui.Point{X: start.X, Y: start.Y - 60})
		tt.Frame()

		pulledRect, ok := tt.Find("Rubber Drawer")
		if !ok {
			t.Fatal("Rubber Drawer missing during upward drag")
		}
		upShift := restRect.Y - pulledRect.Y
		if upShift <= 1 || upShift > drawerRubberBandMax+1 {
			t.Errorf("upward rubber-band shift = %.1f, want in (1, %.1f]", upShift, drawerRubberBandMax+1)
		}
		tt.Release(ui.Point{X: start.X, Y: start.Y - 60})
		tt.Advance(300 * time.Millisecond)
		tt.Frame()
		if !open.Peek() {
			t.Fatal("upward drag should not dismiss drawer")
		}
	})

	t.Run("scroll_body_top_pull_dismisses_drawer", func(t *testing.T) {
		open := ui.NewSignal(true)
		view := func() {
			ui.Themed(DarkUITheme).Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
				ModalDialog(open, colors, DialogOptions{
					Label:      "Body Pull Drawer",
					Title:      "Scrollable Sheet",
					BodyLabel:  "Sheet Body",
					ScrollBody: true,
					Body: func() {
						ui.Box().Style(s.Width(s.Fill), s.Height(160))
					},
				})
			})
		}
		tt := ui.NewTester(view, vw, vh)
		t.Cleanup(tt.Close)
		tt.Frame()
		tt.Advance(300 * time.Millisecond)
		tt.Frame()

		bodyRect, ok := tt.Find("Sheet Body")
		if !ok {
			t.Fatal("Sheet Body not found")
		}
		start := ui.Point{X: bodyRect.X + bodyRect.W/2, Y: bodyRect.Y + 40}
		tt.Drag(start, ui.Point{X: start.X, Y: start.Y + 120})
		tt.Frame()
		if open.Peek() {
			t.Fatal("expected downward drag from scroll-at-top body to dismiss drawer")
		}
	})

	t.Run("raw_dialog_drawer_supports_swipe_dismiss", func(t *testing.T) {
		open := ui.NewSignal(true)
		view := func() {
			ui.Themed(DarkUITheme).Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
				Dialog(open, colors, func(panel ui.Element) {
					panel.Label("Raw Drawer").Style(s.Padding(16), s.Gap(8))
					ui.Text("Raw Drawer Content")
				})
			})
		}
		tt := ui.NewTester(view, vw, vh)
		t.Cleanup(tt.Close)
		tt.Frame()
		tt.Advance(300 * time.Millisecond)
		tt.Frame()

		grab, ok := tt.Find("Drawer Grabber")
		if !ok {
			t.Fatal("expected Drawer Grabber on raw studio.Dialog in drawer mode")
		}
		start := ui.Point{X: grab.X + grab.W/2, Y: grab.Y + grab.H/2}
		tt.Drag(start, ui.Point{X: start.X, Y: start.Y + 120})
		tt.Frame()
		if open.Peek() {
			t.Fatal("expected swipe-down on raw studio.Dialog drawer to dismiss")
		}
	})
}
