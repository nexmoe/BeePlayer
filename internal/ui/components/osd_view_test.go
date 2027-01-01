package components

import (
	"image"
	"image/color"
	"image/png"
	"math"
	"os"
	"testing"
	"time"

	"github.com/egoist/mygo/plugins/glass"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/ui/theme"
)

func pixelLuma(c color.RGBA) float64 {
	return 0.2126*float64(c.R) + 0.7152*float64(c.G) + 0.0722*float64(c.B)
}

func makeSyntheticThumbRGBA(w, h int) []byte {
	rgba := make([]byte, w*h*4)
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			idx := (y*w + x) * 4
			// Subtle cinema gradient (deep teal to warm amber horizon)
			r := uint8(24 + (x*160)/max(1, w))
			g := uint8(58 + (y*90)/max(1, h))
			b := uint8(110 + ((w-x)*110)/max(1, w))
			rgba[idx+0] = r
			rgba[idx+1] = g
			rgba[idx+2] = b
			rgba[idx+3] = 255
		}
	}
	return rgba
}

func TestOSDSemanticIconsAndFontScaling(t *testing.T) {
	// 1. Seek OSD must use crisp clock icon, never generic "info".
	if got := OSDIconName(model.OSDSeek); got != "clock" {
		t.Fatalf("OSDIconName(OSDSeek) = %q, want %q", got, "clock")
	}
	if !theme.HasIcon("clock") {
		t.Fatalf("theme registry missing \"clock\" icon")
	}
	if got := theme.LineIcon("clock").Name(); got != "clock" {
		t.Fatalf("theme.LineIcon(\"clock\").Name() = %q, want %q", got, "clock")
	}

	// 2. Every OSDType must resolve to a registered Kubai Line icon with clean SVG output.
	allTypes := []model.OSDType{
		model.OSDFileStart, model.OSDPause, model.OSDResume, model.OSDVolume,
		model.OSDSpeed, model.OSDAspect, model.OSDCrop, model.OSDRotate,
		model.OSDDeinterlace, model.OSDHwdec, model.OSDAudioDelay,
		model.OSDSubDelay, model.OSDSubScale, model.OSDSubPos, model.OSDSubVisible,
		model.OSDMute, model.OSDUnmute, model.OSDScreenshot, model.OSDABLoop,
		model.OSDFileLoop, model.OSDPlaylistLoop, model.OSDChapter, model.OSDTrack,
		model.OSDContrast, model.OSDBrightness, model.OSDGamma, model.OSDHue,
		model.OSDSaturation, model.OSDFindOnlineSub, model.OSDDownloadedSub,
		model.OSDNoSubFound, model.OSDNetworkError, model.OSDAddToPlaylist,
		model.OSDClearPlaylist, model.OSDSeek, model.OSDCustom,
	}
	for _, typ := range allTypes {
		name := OSDIconName(typ)
		if !theme.HasIcon(name) {
			t.Errorf("OSDIconName(%q) = %q is not registered in theme", typ, name)
			continue
		}
		svg := theme.Icon(name)
		if svg == nil {
			t.Errorf("theme.Icon(%q) returned nil for OSDType %q", name, typ)
			continue
		}
		if w, h := svg.Size(); w != 24 || h != 24 {
			t.Errorf("theme.Icon(%q).Size() = (%.1f, %.1f), want (24, 24)", name, w, h)
		}
		if u := svg.Unsupported(); len(u) > 0 {
			t.Errorf("theme.Icon(%q) has unsupported SVG features: %v", name, u)
		}
	}

	// 3. Graceful typography scaling: clamp(raw * 0.68, 12.5, 24).
	fontCases := []struct {
		raw  float32
		want float32
	}{
		{0, 13.6},   // invalid -> default 20 * 0.68
		{11, 12.5},  // clamped to min
		{18, 12.5},  // clamped to min
		{20, 13.6},  // default crisp ~13.5px
		{28, 19.04}, // proportional scaling
		{40, 24.0},  // clamped to max
		{48, 24.0},  // clamped to max
	}
	for _, tc := range fontCases {
		got := OSDEffectiveFontSize(tc.raw)
		if math.Abs(float64(got-tc.want)) > 0.01 {
			t.Errorf("OSDEffectiveFontSize(%v) = %.3f, want %.3f", tc.raw, got, tc.want)
		}
	}

	// 4. Compact stadium pill vs multi-line / progress / screenshot card classification.
	if !OSDIsCompact(model.OSDMessage{Type: model.OSDSeek, Text: "11:44"}) {
		t.Error("expected single-line seek toast to be compact")
	}
	if !OSDIsCompact(model.OSDMessage{Type: model.OSDPause}) {
		t.Error("expected pause toast to be compact")
	}
	if OSDIsCompact(model.OSDMessage{Type: model.OSDVolume, Text: "75", HasProgress: true, Progress: 0.75}) {
		t.Error("expected progress-bar toast to use card layout")
	}
	if OSDIsCompact(model.OSDMessage{Type: model.OSDChapter, Text: "Chapter 2", Detail: "04:12"}) {
		t.Error("expected detail toast to use card layout")
	}
	if OSDIsCompact(model.OSDMessage{Type: model.OSDScreenshot, ScreenshotPath: "/tmp/shot.png"}) {
		t.Error("expected screenshot toast with path to use card layout")
	}
}

func TestOSDViewDarkCinemaUnderLightOSMode(t *testing.T) {
	for _, useGlass := range []bool{true, false} {
		modeName := "blur-fallback"
		if useGlass {
			modeName = "liquid-glass"
		}
		t.Run(modeName, func(t *testing.T) {
			msg := ui.NewSignalFunc(model.OSDMessage{
				Type: model.OSDSeek,
				Text: "11:44",
			}, nil)
			visible := ui.NewSignal(true)

			tt := ui.NewTesterWith(func() {
				// Simulate a bright light-mode presentation frame behind the OSD toast.
				ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(s.RGB(246, 245, 238))).Children(func() {
					OSDView(OSDProps{
						Message:        msg.Get,
						Visible:        visible.Get,
						Position:       func() OSDPosition { return OSDTopLeft },
						TextSize:       func() float32 { return 20 },
						UseLiquidGlass: func() bool { return useGlass },
						Palette:        func() theme.Palette { return theme.Light },
						TopInset:       func() float32 { return 24 },
					})
				})
			}, 320, 120, ui.TesterOptions{
				Dark:         false,
				ReduceMotion: true,
			})
			t.Cleanup(tt.Close)
			tt.Advance(300 * time.Millisecond)

			if !tt.HasText("11:44") {
				t.Fatalf("expected seek timestamp 11:44, got %v", tt.Texts())
			}

			toastRect, ok := tt.Find("OSD Toast")
			if !ok {
				t.Fatal("OSD Toast element not found")
			}
			// Compact stadium pill: no bloated MinWidth(100), sleek height around ~30-34 DIPs.
			if toastRect.W >= 100 {
				t.Errorf("compact seek pill too wide: got %.1f DIPs (expected < 100, no MinWidth(100) bloat)", toastRect.W)
			}
			if toastRect.H < 24 || toastRect.H > 42 {
				t.Errorf("compact seek pill height out of sleek range [24, 42]: got %.1f DIPs", toastRect.H)
			}

			img := tt.Image()
			if img == nil {
				t.Fatal("expected non-nil rendered image")
			}

			// Sample top-inner background band of the pill (avoiding the white text/icon centerline)
			// to confirm dark obsidian frosted surface even under Light OS mode & bright backdrop.
			sampleY := int(toastRect.Y + 4)
			var sumLuma float64
			var samples int
			for x := int(toastRect.X + toastRect.H/2); x <= int(toastRect.X+toastRect.W-toastRect.H/2); x++ {
				if x >= 0 && x < img.Bounds().Dx() && sampleY >= 0 && sampleY < img.Bounds().Dy() {
					sumLuma += pixelLuma(img.RGBAAt(x, sampleY))
					samples++
				}
			}
			if samples == 0 {
				t.Fatalf("no background pixels sampled in rect %+v", toastRect)
			}
			avgBgLuma := sumLuma / float64(samples)
			if avgBgLuma > 105 {
				t.Errorf("OSD toast background too bright under Light OS mode: avg luma %.1f (want dark obsidian <= 105)", avgBgLuma)
			}

			// Confirm crisp white icon/text pixels exist inside the pill.
			var maxFgLuma float64
			for y := int(toastRect.Y + 5); y < int(toastRect.Y+toastRect.H-5); y++ {
				for x := int(toastRect.X + 8); x < int(toastRect.X+toastRect.W-8); x++ {
					if l := pixelLuma(img.RGBAAt(x, y)); l > maxFgLuma {
						maxFgLuma = l
					}
				}
			}
			if maxFgLuma < 190 {
				t.Errorf("expected crisp bright white text/icon pixels inside dark pill, got max luma %.1f", maxFgLuma)
			}

			// Outside top-left corner of the rounded pill should still show bright backdrop (stadium pill corners).
			cornerLuma := pixelLuma(img.RGBAAt(int(toastRect.X+1), int(toastRect.Y+1)))
			if cornerLuma < 180 {
				t.Errorf("expected rounded stadium pill corner to reveal bright backdrop, got corner luma %.1f", cornerLuma)
			}

			if u := tt.Untracked(); len(u) > 0 {
				t.Errorf("untracked reads: %v", u)
			}
			if ow := tt.OwnedWrites(); len(ow) > 0 {
				t.Errorf("owned writes: %v", ow)
			}
			if se := tt.StaticEffects(); len(se) > 0 {
				t.Errorf("static effects: %v", se)
			}
		})
	}
}

func TestOSDViewProgressBarAndDetailCard(t *testing.T) {
	msg := ui.NewSignalFunc(model.OSDMessage{
		Type:        model.OSDVolume,
		Text:        "75",
		Detail:      "Audio Boost",
		HasProgress: true,
		Progress:    0.75,
	}, nil)
	visible := ui.NewSignal(true)

	tt := ui.NewTesterWith(func() {
		ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(s.RGB(240, 240, 245))).Children(func() {
			OSDView(OSDProps{
				Message:        msg.Get,
				Visible:        visible.Get,
				Position:       func() OSDPosition { return OSDTopLeft },
				TextSize:       func() float32 { return 20 },
				UseLiquidGlass: func() bool { return true },
				Palette:        func() theme.Palette { return theme.Light },
				TopInset:       func() float32 { return 20 },
			})
		})
	}, 360, 160, ui.TesterOptions{
		Dark:         false,
		ReduceMotion: true,
	})
	t.Cleanup(tt.Close)
	tt.Advance(300 * time.Millisecond)

	if !tt.HasText("Volume: 75%") || !tt.HasText("Audio Boost") {
		t.Fatalf("missing volume/detail texts, got %v", tt.Texts())
	}

	barRect, ok := tt.Find("OSD Progress Bar")
	if !ok {
		t.Fatal("OSD Progress Bar not found")
	}
	if math.Abs(float64(barRect.H-osdProgressH)) > 0.6 {
		t.Errorf("progress bar height = %.2f, want ~%.1f", barRect.H, osdProgressH)
	}
	if barRect.W < 159 {
		t.Errorf("progress bar width = %.1f, want >= 160", barRect.W)
	}

	img := tt.Image()
	midY := int(barRect.Y + barRect.H/2)
	filledX := int(barRect.X + barRect.W*0.30)
	unfilledX := int(barRect.X + barRect.W*0.90)
	filledLuma := pixelLuma(img.RGBAAt(filledX, midY))
	unfilledLuma := pixelLuma(img.RGBAAt(unfilledX, midY))
	if filledLuma < 210 {
		t.Errorf("expected crisp white progress fill at 30%%, got luma %.1f", filledLuma)
	}
	if unfilledLuma >= filledLuma-70 {
		t.Errorf("expected translucent track contrast at 90%%: filled=%.1f unfilled=%.1f", filledLuma, unfilledLuma)
	}

	// Update progress dynamically to 25% -> 50% sample should now become unfilled track.
	msg.Set(model.OSDMessage{
		Type:        model.OSDVolume,
		Text:        "25",
		Detail:      "Audio Boost",
		HasProgress: true,
		Progress:    0.25,
	})
	tt.Frame()
	img2 := tt.Image()
	midX := int(barRect.X + barRect.W*0.50)
	if l := pixelLuma(img2.RGBAAt(midX, midY)); l > 160 {
		t.Errorf("expected 50%% bar point to become unfilled track after Progress=0.25, got luma %.1f", l)
	}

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

func TestScreenshotOSDViewDarkCinemaRevealAndDelete(t *testing.T) {
	thumb := makeSyntheticThumbRGBA(160, 90)
	visible := ui.NewSignal(true)
	msg := ui.NewSignalFunc(model.OSDMessage{
		Type:           model.OSDScreenshot,
		ScreenshotPath: "/tmp/BeePlayer-2026-12-20.png",
		ScreenshotRGBA: thumb,
		ScreenshotW:    160,
		ScreenshotH:    90,
	}, nil)

	var revealedPath, deletedPath string
	dismissCount := 0

	tt := ui.NewTesterWith(func() {
		ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(s.RGB(246, 245, 238))).Children(func() {
			OSDView(OSDProps{
				Message:        msg.Get,
				Visible:        visible.Get,
				Position:       func() OSDPosition { return OSDTopLeft },
				TextSize:       func() float32 { return 20 },
				UseLiquidGlass: func() bool { return true },
				Palette:        func() theme.Palette { return theme.Light },
				TopInset:       func() float32 { return 16 },
				OnRevealFile:   func(p string) { revealedPath = p },
				OnDeleteFile:   func(p string) { deletedPath = p },
				OnDismiss: func() {
					dismissCount++
					visible.Set(false)
				},
			})
		})
	}, 360, 280, ui.TesterOptions{
		Dark:         false,
		ReduceMotion: true,
	})
	t.Cleanup(tt.Close)
	tt.Advance(300 * time.Millisecond)

	if !tt.HasText("BeePlayer-2026-12-20.png") || !tt.HasText("Reveal") || !tt.HasText("Delete") {
		t.Fatalf("missing screenshot OSD texts, got %v", tt.Texts())
	}

	toastRect, ok := tt.Find("OSD Toast")
	if !ok {
		t.Fatal("OSD Toast card not found for screenshot")
	}
	// Verify dark cinema card surface even under Light OS mode.
	img := tt.Image()
	bgLuma := pixelLuma(img.RGBAAt(int(toastRect.X+toastRect.W-10), int(toastRect.Y+6)))
	if bgLuma > 105 {
		t.Errorf("screenshot OSD card background too bright under Light OS mode: luma %.1f (want <= 105)", bgLuma)
	}

	// Click Delete action
	if err := tt.Click("Delete Screenshot"); err != nil {
		t.Fatalf("click Delete Screenshot: %v", err)
	}
	if deletedPath != "/tmp/BeePlayer-2026-12-20.png" || dismissCount != 1 || visible.Peek() {
		t.Fatalf("after Delete: deletedPath=%q dismissCount=%d visible=%v", deletedPath, dismissCount, visible.Peek())
	}

	// Show again and click Reveal action
	visible.Set(true)
	tt.Advance(300 * time.Millisecond)
	if err := tt.Click("Reveal in File Manager"); err != nil {
		t.Fatalf("click Reveal in File Manager: %v", err)
	}
	if revealedPath != "/tmp/BeePlayer-2026-12-20.png" || dismissCount != 2 || visible.Peek() {
		t.Fatalf("after Reveal: revealedPath=%q dismissCount=%d visible=%v", revealedPath, dismissCount, visible.Peek())
	}

	// Show again and click thumbnail itself to reveal
	revealedPath = ""
	visible.Set(true)
	tt.Advance(300 * time.Millisecond)
	if err := tt.Click("Reveal Screenshot"); err != nil {
		t.Fatalf("click Reveal Screenshot thumbnail: %v", err)
	}
	if revealedPath != "/tmp/BeePlayer-2026-12-20.png" || dismissCount != 3 {
		t.Fatalf("after Thumbnail click: revealedPath=%q dismissCount=%d", revealedPath, dismissCount)
	}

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

// TestOSDViewRenderPreviewPNG renders a 2x Retina showcase PNG of compact seek, volume progress,
// and screenshot preview toasts under Light OS mode when BEEPLAYER_OSD_PREVIEW_OUT is set.
func TestOSDViewRenderPreviewPNG(t *testing.T) {
	outPath := os.Getenv("BEEPLAYER_OSD_PREVIEW_OUT")
	if outPath == "" {
		t.Skip("set BEEPLAYER_OSD_PREVIEW_OUT to render 2x headless preview PNG")
	}

	thumb := makeSyntheticThumbRGBA(220, 124)
	lightPal := func() theme.Palette { return theme.Light }
	alwaysTrue := func() bool { return true }

	tt := ui.NewTesterWith(func() {
		// Top half: bright slide backdrop (matching user's Light Mode screenshot)
		// Bottom half: dark cinema frame backdrop
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			// Row 1: Bright presentation backdrop (Light OS mode stress test)
			ui.Row().Style(s.Width(s.Fill), s.Height(300), s.Background(s.RGB(246, 245, 238))).Children(func() {
				// Panel A: Compact Seek Pill ("11:44")
				ui.Box().Style(s.Width(190), s.Height(s.Fill)).Children(func() {
					ui.Text("第一部分 · 分段").Style(s.Of(
						s.Position(s.Absolute), s.Top(16), s.Left(46),
						s.FontSize(18), s.FontWeight(s.Semibold), s.TextColor(s.RGB(38, 122, 108)),
					))
					OSDView(OSDProps{
						Message:        func() model.OSDMessage { return model.OSDMessage{Type: model.OSDSeek, Text: "11:44"} },
						Visible:        alwaysTrue,
						Position:       func() OSDPosition { return OSDTopLeft },
						TextSize:       func() float32 { return 20 },
						UseLiquidGlass: alwaysTrue,
						Palette:        lightPal,
						TopInset:       func() float32 { return 46 },
					})
				})

				// Panel B: Volume Progress Card ("Volume: 75%")
				ui.Box().Style(s.Width(250), s.Height(s.Fill)).Children(func() {
					OSDView(OSDProps{
						Message: func() model.OSDMessage {
							return model.OSDMessage{
								Type:        model.OSDVolume,
								Text:        "75",
								HasProgress: true,
								Progress:    0.75,
							}
						},
						Visible:        alwaysTrue,
						Position:       func() OSDPosition { return OSDTopLeft },
						TextSize:       func() float32 { return 20 },
						UseLiquidGlass: alwaysTrue,
						Palette:        lightPal,
						TopInset:       func() float32 { return 46 },
					})
				})

				// Panel C: Screenshot Preview Card
				ui.Box().Style(s.Width(300), s.Height(s.Fill)).Children(func() {
					OSDView(OSDProps{
						Message: func() model.OSDMessage {
							return model.OSDMessage{
								Type:           model.OSDScreenshot,
								ScreenshotPath: "/tmp/BeePlayer-11-44.png",
								ScreenshotRGBA: thumb,
								ScreenshotW:    220,
								ScreenshotH:    124,
							}
						},
						Visible:        alwaysTrue,
						Position:       func() OSDPosition { return OSDTopLeft },
						TextSize:       func() float32 { return 20 },
						UseLiquidGlass: alwaysTrue,
						Palette:        lightPal,
						TopInset:       func() float32 { return 20 },
						OnRevealFile:   func(string) {},
						OnDeleteFile:   func(string) {},
					})
				})
			})

			// Row 2: Dark cinema backdrop
			ui.Row().Style(s.Width(s.Fill), s.Height(140), s.Background(s.RGB(20, 24, 32))).Children(func() {
				ui.Box().Style(s.Width(190), s.Height(s.Fill)).Children(func() {
					OSDView(OSDProps{
						Message:        func() model.OSDMessage { return model.OSDMessage{Type: model.OSDSeek, Text: "11:44"} },
						Visible:        alwaysTrue,
						Position:       func() OSDPosition { return OSDTopLeft },
						TextSize:       func() float32 { return 20 },
						UseLiquidGlass: alwaysTrue,
						Palette:        lightPal,
						TopInset:       func() float32 { return 36 },
					})
				})
				ui.Box().Style(s.Width(190), s.Height(s.Fill)).Children(func() {
					OSDView(OSDProps{
						Message:        func() model.OSDMessage { return model.OSDMessage{Type: model.OSDPause} },
						Visible:        alwaysTrue,
						Position:       func() OSDPosition { return OSDTopLeft },
						TextSize:       func() float32 { return 20 },
						UseLiquidGlass: alwaysTrue,
						Palette:        lightPal,
						TopInset:       func() float32 { return 36 },
					})
				})
				ui.Box().Style(s.Width(250), s.Height(s.Fill)).Children(func() {
					OSDView(OSDProps{
						Message: func() model.OSDMessage {
							return model.OSDMessage{
								Type:        model.OSDVolume,
								Text:        "75",
								HasProgress: true,
								Progress:    0.75,
							}
						},
						Visible:        alwaysTrue,
						Position:       func() OSDPosition { return OSDTopLeft },
						TextSize:       func() float32 { return 20 },
						UseLiquidGlass: func() bool { return false },
						Palette:        lightPal,
						TopInset:       func() float32 { return 36 },
					})
				})
			})
		})
	}, 740, 440, ui.TesterOptions{
		Dark:         false,
		ReduceMotion: true,
	})
	t.Cleanup(tt.Close)
	tt.SetScale(2)
	tt.Advance(300 * time.Millisecond)

	img := tt.Image()
	if img == nil || img.Bounds().Empty() {
		t.Fatal("failed to render 2x OSD preview image")
	}

	f, err := os.Create(outPath)
	if err != nil {
		t.Fatalf("create %s: %v", outPath, err)
	}
	defer f.Close()
	if err := png.Encode(f, image.Image(img)); err != nil {
		t.Fatalf("encode png: %v", err)
	}
}

func TestOSDRecordingNoticeUpdatesWithLocale(t *testing.T) {
	message := ui.NewSignalFunc(model.OSDMessage{Type: model.OSDRecordingStarted, Text: "Recording started"}, nil)
	tt := ui.NewTester(func() {
		OSDView(OSDProps{Visible: func() bool { return true }, Message: message.Get})
	}, 520, 360)
	t.Cleanup(tt.Close)
	t.Cleanup(func() { tt.SetLocale("") })
	for _, locale := range i18n.SupportedLanguages {
		tt.SetLocale(locale)
		tt.Frame()
		if want := i18n.In(locale, "osd.recordingStarted"); !tt.HasText(want) {
			t.Errorf("locale %s: OSD missing %q", locale, want)
		}
	}
	if untracked, owned, static := tt.Untracked(), tt.OwnedWrites(), tt.StaticEffects(); len(untracked)+len(owned)+len(static) != 0 {
		t.Errorf("OSD diagnostics: untracked %v, owned writes %v, static effects %v", untracked, owned, static)
	}
}

func TestOSDViewTopCenterAndCinemaGlassSurface(t *testing.T) {
	// 1. Platform material selection: iOS controls use Clear interactive Liquid Glass;
	// non-iOS controls use Regular interactive Liquid Glass; disabled glass falls back to Blur.
	iosCtrl := ResolveCinemaGlassMaterial(CinemaSurfaceOptions{
		Kind:           CinemaSurfaceControl,
		UseLiquidGlass: func() bool { return true },
		IOS:            func() bool { return true },
		Interactive:    true,
	})
	gIOS, ok := iosCtrl.(glass.Glass)
	if !ok || gIOS.Style != glass.Clear || !gIOS.Interactive {
		t.Fatalf("expected iOS control material to be Clear Interactive glass.Glass, got %#v", iosCtrl)
	}

	deskCtrl := ResolveCinemaGlassMaterial(CinemaSurfaceOptions{
		Kind:           CinemaSurfaceControl,
		UseLiquidGlass: func() bool { return true },
		IOS:            func() bool { return false },
		Interactive:    true,
	})
	gDesk, ok := deskCtrl.(glass.Glass)
	if !ok || gDesk.Style != glass.Regular || !gDesk.Interactive {
		t.Fatalf("expected desktop control material to be Regular Interactive glass.Glass, got %#v", deskCtrl)
	}

	fallback := ResolveCinemaGlassMaterial(CinemaSurfaceOptions{
		Kind:           CinemaSurfaceHUD,
		UseLiquidGlass: func() bool { return false },
		IOS:            func() bool { return true },
	})
	if _, ok := fallback.(glass.Blur); !ok {
		t.Fatalf("expected non-glass fallback to use glass.Blur, got %#v", fallback)
	}

	// 2. OSDTopCenter horizontally centers the OSD pill inside the container and
	// CinemaGlassButton renders cleanly with zero reactive diagnostics.
	msg := ui.NewSignalFunc(model.OSDMessage{Type: model.OSDPause}, nil)
	clicked := 0
	tt := ui.NewTester(func() {
		ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			OSDView(OSDProps{
				Message:        msg.Get,
				Visible:        func() bool { return true },
				Position:       func() OSDPosition { return OSDTopCenter },
				UseLiquidGlass: func() bool { return true },
				IOS:            func() bool { return true },
				TopInset:       func() float32 { return 20 },
			})
			CinemaGlassButton(CinemaGlassButtonOptions{
				Label:          "Glass Play",
				Icon:           theme.Icon("play"),
				Width:          44,
				Height:         44,
				UseLiquidGlass: func() bool { return true },
				IOS:            func() bool { return true },
				OnClick:        func() { clicked++ },
			})
		})
	}, 400, 200)
	t.Cleanup(tt.Close)
	tt.Advance(300 * time.Millisecond)

	toastRect, ok := tt.Find("OSD Toast")
	if !ok {
		t.Fatal("OSD Toast not found")
	}
	if math.Abs(float64((toastRect.X+toastRect.W/2)-200)) > 2.0 {
		t.Fatalf("OSDTopCenter not horizontally centered at 200: rect=%+v", toastRect)
	}
	if err := tt.Click("Glass Play"); err != nil {
		t.Fatalf("click Glass Play: %v", err)
	}
	if clicked != 1 {
		t.Fatalf("expected Glass Play click count 1, got %d", clicked)
	}

	if untracked, owned, static := tt.Untracked(), tt.OwnedWrites(), tt.StaticEffects(); len(untracked)+len(owned)+len(static) != 0 {
		t.Errorf("diagnostics: untracked %v, owned writes %v, static effects %v", untracked, owned, static)
	}
}
