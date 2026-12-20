package theme

import (
	"bytes"
	"image/color"
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/kubai087/kubai-icons/packages/mygo/line"
)

func TestKubaiLineIconsRenderCrisply(t *testing.T) {
	names := IconNames()
	if len(names) < 40 {
		t.Fatalf("expected at least 40 playback icon keys, got %d", len(names))
	}

	required := []string{
		"play", "pause", "cinema-play", "cinema-pause",
		"volume", "volume-low", "volume-mute",
		"cinema-volume", "cinema-volume-low", "cinema-volume-mute",
		"subtitles", "cinema-subtitles",
		"settings", "cinema-settings",
		"pip", "cinema-pip",
		"fullscreen", "exit-fs", "cinema-fullscreen", "cinema-exit-fs",
		"cinema-sidebar-right", "sidebar-right", "sidebar",
		"pin", "menu", "chevron-right", "chevron-left", "chevron-up", "chevron-down",
		"loop", "speed", "check", "folder", "search",
		"audio", "cinema-audio", "video", "cpu", "close", "music",
		"playlist", "chapters", "plugins", "livetext", "screenshot",
	}
	for _, key := range required {
		if !HasIcon(key) {
			t.Errorf("missing required playback icon key %q (would fall back to circle)", key)
		}
	}

	// Enter/Exit fullscreen must form a matched Maximize / Minimize pair in kubaicompat/line.
	if got := LineIcon("cinema-fullscreen").Name(); got != "maximize" {
		t.Errorf("cinema-fullscreen icon = %q, want %q", got, "maximize")
	}
	if got := LineIcon("cinema-exit-fs").Name(); got != "minimize" {
		t.Errorf("cinema-exit-fs icon = %q, want %q", got, "minimize")
	}

	for _, name := range names {
		lic := LineIcon(name)
		if lic == nil {
			t.Errorf("LineIcon(%q) returned nil", name)
			continue
		}
		svg := Icon(name)
		if svg == nil {
			t.Errorf("Icon(%q) returned nil", name)
			continue
		}
		if w, h := svg.Size(); w != 24 || h != 24 {
			t.Errorf("Icon(%q).Size() = (%.1f, %.1f), want uniform (24, 24)", name, w, h)
		}
		if u := svg.Unsupported(); len(u) > 0 {
			t.Errorf("Icon(%q) has unsupported SVG features: %v", name, u)
		}

		// Verify every icon renders through kubaicompat/line with identical Outline variant and LineStrokeWidth.
		wantSVG := lic.SVG(line.Options{
			Variant:     line.Outline,
			StrokeWidth: LineStrokeWidth,
		}, false)
		img := svg.Image(32, 32, color.White)
		wantImg := wantSVG.Image(32, 32, color.White)
		if img == nil || wantImg == nil {
			t.Errorf("Icon(%q).Image returned nil", name)
			continue
		}
		if !bytes.Equal(img.Pix, wantImg.Pix) {
			t.Errorf("Icon(%q) pixels differ from uniform kubaicompat/line Outline stroke=%.2f", name, LineStrokeWidth)
		}
		nonZero := 0
		for i := 3; i < len(img.Pix); i += 4 {
			if img.Pix[i] > 0 {
				nonZero++
			}
		}
		if nonZero == 0 {
			t.Errorf("Icon(%q) rasterized with zero visible alpha pixels", name)
		}
	}

	// Headless smoke render of playback HUD icon bar with dynamic tinting
	tt := ui.NewTester(func() {
		ui.Row().Style(
			s.Width(s.Fill),
			s.Height(s.Fill),
			s.Background(s.RGB(18, 18, 20)),
			s.Align(s.Center),
			s.Gap(12),
			s.Padding(12),
		).Children(func() {
			for _, name := range []string{"cinema-play", "cinema-pause", "cinema-volume", "cinema-subtitles", "cinema-settings", "cinema-pip", "cinema-fullscreen", "cinema-exit-fs", "cinema-sidebar-right", "pin"} {
				ui.Icon(Icon(name)).Style(s.Width(18), s.Height(18), s.TextColor(s.RGB(255, 255, 255)))
			}
		})
	}, 420, 64)
	defer tt.Close()
	tt.Frame()
	if img := tt.Image(); img == nil || img.Bounds().Empty() {
		t.Fatalf("headless playback icon bar failed to paint")
	}
}

func TestBrandBlueTokensUnified(t *testing.T) {
	wantBrand := s.Hex("#5393FF")
	wantLight := s.Hex("#6BA4FF")
	wantDeep := s.Hex("#3B82F6")
	wantPressed := s.Hex("#2563EB")

	if BrandBlue != wantBrand || BrandBlue != s.RGB(83, 147, 255) {
		t.Fatalf("BrandBlue = %+v, want %+v (#5393FF)", BrandBlue, wantBrand)
	}
	if BrandBlueLight != wantLight || BrandBlueLight != s.RGB(107, 164, 255) {
		t.Fatalf("BrandBlueLight = %+v, want %+v (#6BA4FF)", BrandBlueLight, wantLight)
	}
	if BrandBlueDeep != wantDeep || BrandBlueDeep != s.RGB(59, 130, 246) {
		t.Fatalf("BrandBlueDeep = %+v, want %+v (#3B82F6)", BrandBlueDeep, wantDeep)
	}
	if BrandBluePressed != wantPressed || BrandBluePressed != s.RGB(37, 99, 235) {
		t.Fatalf("BrandBluePressed = %+v, want %+v (#2563EB)", BrandBluePressed, wantPressed)
	}
	if Dark.Accent != BrandBlue || Light.Accent != BrandBlue {
		t.Fatalf("Dark.Accent=%+v Light.Accent=%+v, want both == BrandBlue (%+v)", Dark.Accent, Light.Accent, BrandBlue)
	}
	if Dark.SliderABLoop != BrandBlue.Alpha(0.80) {
		t.Fatalf("Dark.SliderABLoop = %+v, want BrandBlue.Alpha(0.80) (%+v)", Dark.SliderABLoop, BrandBlue.Alpha(0.80))
	}
	if Light.SliderABLoop != BrandBlue.Alpha(0.75) {
		t.Fatalf("Light.SliderABLoop = %+v, want BrandBlue.Alpha(0.75) (%+v)", Light.SliderABLoop, BrandBlue.Alpha(0.75))
	}
}
