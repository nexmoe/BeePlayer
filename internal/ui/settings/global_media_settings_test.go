package settings

import (
	"math"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/keybind"
	"github.com/nexmoe/BeePlayer/internal/platform"
	"github.com/nexmoe/BeePlayer/internal/subtitle"
)

func scrollUntilVisible(tt *ui.Tester, name string, maxScrolls int) (ui.Rect, bool) {
	tt.Frame()
	for i := 0; i <= maxScrolls; i++ {
		if r, ok := tt.Find(name); ok && r.H > 0 && r.Y >= 56 && r.Y+r.H <= 640 {
			return r, true
		}
		if i < maxScrolls {
			tt.Scroll(ui.Point{X: 600, Y: 360}, 0, 220)
			tt.Frame()
		}
	}
	return tt.Find(name)
}

func scrollSliderIntoView(t *testing.T, tt *ui.Tester, name string, maxScrolls int) ui.Rect {
	t.Helper()
	tt.Frame()
	for i := 0; i <= maxScrolls; i++ {
		if info, ok := tt.AccessByRole(ui.RoleSlider, name); ok {
			r := info.UnclippedBounds
			if r.H > 0 && r.Y >= 56 && r.Y+r.H <= 700 {
				return r
			}
		}
		if i < maxScrolls {
			tt.Scroll(ui.Point{X: 600, Y: 360}, 0, 220)
			tt.Frame()
		}
	}
	info, ok := tt.AccessByRole(ui.RoleSlider, name)
	if !ok {
		t.Fatalf("slider %q not found", name)
	}
	return info.UnclippedBounds
}

func clickSelectOption(t *testing.T, tt *ui.Tester, selectName, optionName string) {
	t.Helper()
	if _, ok := scrollUntilVisible(tt, selectName, 12); !ok {
		t.Fatalf("select %q not found", selectName)
	}
	if err := tt.Click(selectName); err != nil {
		t.Fatalf("open select %q: %v", selectName, err)
	}
	tt.Frame()
	if err := tt.Click(optionName); err != nil {
		t.Fatalf("choose option %q in %q: %v", optionName, selectName, err)
	}
	tt.Frame()
}

func TestGlobalMediaSettingsIndexedAndSearchable(t *testing.T) {
	cfg, err := config.OpenStore("")
	if err != nil {
		t.Fatal(err)
	}
	w := New(SettingsDeps{
		Config: cfg,
		Extras: &stubExtras{PlatformExtras: platform.NewPlatformExtras(), liveText: true, forceTouch: true},
	})

	wantKeys := map[config.Key]string{
		config.KeyVideoAspect:                           PageVideo,
		config.KeyVideoCrop:                             PageVideo,
		config.KeyVideoRotate:                           PageVideo,
		config.KeyVideoFlipHorizontal:                   PageVideo,
		config.KeyVideoFlipVertical:                     PageVideo,
		config.KeyVideoDeinterlace:                      PageVideo,
		config.KeyVideoContrast:                         PageVideo,
		config.KeyVideoBrightness:                       PageVideo,
		config.KeyVideoSaturation:                       PageVideo,
		config.KeyVideoGamma:                            PageVideo,
		config.KeyVideoHue:                              PageVideo,
		config.KeyUsePhysicalResolution:                 PageVideo,
		config.KeyBlackOutMonitor:                       PageVideo,
		config.KeyAudioDelay:                            PageAudio,
		config.KeyAudioEQPreset:                         PageAudio,
		config.KeySubVisible:                            PageSubtitles,
		config.KeySecondSubVisible:                      PageSubtitles,
		config.KeySubScale:                              PageSubtitles,
		config.KeySubDelay:                              PageSubtitles,
		config.KeyPauseWhileSeeking:                     PagePlayback,
		config.KeyWindowBehaviorWhenPip:                 PagePlayback,
		config.KeyPauseWhenPip:                          PagePlayback,
		config.KeyTogglePipByMinimizingWindow:           PagePlayback,
		config.KeyTogglePipByMinimizingWindowForVideoOnly: PagePlayback,
		config.KeyEnableOSD:                             PageControl,
		config.KeyOsdAutoHideTimeout:                    PageControl,
		config.KeyOsdTextSize:                           PageControl,
		config.KeyDisplayTimeAndBatteryInFullScreen:     PageControl,
		config.KeyScreenshotSaveToFile:                  PageStorage,
		config.KeyScreenshotFormat:                      PageStorage,
		config.KeyScreenshotTemplate:                    PageStorage,
		config.KeyScreenshotIncludeSubtitle:             PageStorage,
		config.KeyScreenshotCopyToClipboard:             PageStorage,
		config.KeyScreenshotShowPreview:                 PageStorage,
		config.KeyRecordPlaybackHistory:                 PageStorage,
		config.KeyRecordRecentFiles:                     PageStorage,
		config.KeyTrackAllFilesInRecentOpenMenu:         PageStorage,
		config.KeyAutoCheckUpdates:                      PageAbout,
	}

	entries := w.searchIndex.Entries()
	foundKeyPage := make(map[config.Key]string, len(entries))
	for _, e := range entries {
		if e.PrefKey != "" {
			foundKeyPage[e.PrefKey] = e.PageID
		}
	}
	for k, wantPage := range wantKeys {
		gotPage, ok := foundKeyPage[k]
		if !ok {
			t.Errorf("preference key %q is not indexed in Settings search", k)
		} else if gotPage != wantPage {
			t.Errorf("preference key %q indexed on page %q, want %q", k, gotPage, wantPage)
		}
	}
	for _, key := range deprecatedSeekPreviewKeys {
		if page, ok := foundKeyPage[key]; ok {
			t.Errorf("deprecated preview preference %q remains indexed on %q", key, page)
		}
	}
	if page, ok := foundKeyPage["receiveBetaUpdate"]; ok {
		t.Errorf("deprecated beta update preference remains indexed on %q", page)
	}

	// Verify natural user search queries discover all retired sidebar controls.
	queries := []struct {
		query  string
		pageID string
	}{
		{"deinterlace", PageVideo},
		{"aspect", PageVideo},
		{"crop", PageVideo},
		{"rotation", PageVideo},
		{"flip", PageVideo},
		{"equalizer", PageVideo},
		{"contrast", PageVideo},
		{"brightness", PageVideo},
		{"saturation", PageVideo},
		{"gamma", PageVideo},
		{"hue", PageVideo},
		{"audio delay", PageAudio},
		{"equalizer", PageAudio},
		{"audioEQGains", PageAudio},
		{"10-band", PageAudio},
		{"show primary subtitles", PageSubtitles},
		{"show secondary subtitles", PageSubtitles},
		{"subtitle scale", PageSubtitles},
		{"subtitle delay", PageSubtitles},
		{"swatch", PageSubtitles},
	}
	for _, tc := range queries {
		res := w.Search(tc.query)
		if len(res) == 0 {
			t.Errorf("Search(%q) returned 0 results", tc.query)
			continue
		}
		matched := false
		for _, r := range res {
			if r.PageID == tc.pageID {
				matched = true
				break
			}
		}
		if !matched {
			t.Errorf("Search(%q) did not match page %q (got %+v)", tc.query, tc.pageID, res)
		}
	}
}

func TestGlobalVideoSettingsInteractivePersistence(t *testing.T) {
	storePath := filepath.Join(t.TempDir(), "prefs.json")
	cfg, err := config.OpenStore(storePath)
	if err != nil {
		t.Fatal(err)
	}
	w := New(SettingsDeps{
		Config: cfg,
		Extras: &stubExtras{PlatformExtras: platform.NewPlatformExtras(), liveText: true},
	})
	w.SelectPage(PageVideo)

	tt := ui.NewTester(w.View(), 960, 720)
	t.Cleanup(tt.Close)
	tt.Frame()

	// 1. Deinterlace toggle in Decoding.
	if err := tt.Click("Deinterlace"); err != nil {
		t.Fatalf("click Deinterlace: %v", err)
	}
	tt.Frame()
	if !cfg.Bool(config.KeyVideoDeinterlace) {
		t.Fatalf("expected KeyVideoDeinterlace=true")
	}

	// 2. Aspect ratio: preset -> Custom (invalid rejected, valid applied) -> Default.
	clickSelectOption(t, tt, "Aspect ratio", "16:9")
	if got := cfg.String(config.KeyVideoAspect); got != "16:9" {
		t.Fatalf("KeyVideoAspect after selecting 16:9 = %q, want 16:9", got)
	}

	clickSelectOption(t, tt, "Aspect ratio", "Custom")
	if _, ok := scrollUntilVisible(tt, "Custom aspect ratio", 4); !ok {
		t.Fatalf("Custom aspect ratio input did not appear")
	}
	if err := tt.Click("Custom aspect ratio"); err != nil {
		t.Fatalf("focus Custom aspect ratio: %v", err)
	}
	tt.Type("bad-ratio")
	tt.Frame()
	if err := tt.Click("Apply Custom Aspect Ratio"); err != nil {
		t.Fatalf("click Apply Custom Aspect Ratio: %v", err)
	}
	tt.Frame()
	if got := cfg.String(config.KeyVideoAspect); got != "16:9" {
		t.Fatalf("invalid aspect overwrote KeyVideoAspect: got %q, want 16:9", got)
	}
	if !tt.HasText("Enter a valid aspect ratio") {
		t.Fatalf("expected validation error message for invalid custom aspect")
	}

	// Replace with valid custom aspect "2.35:1".
	if err := tt.Click("Custom aspect ratio"); err != nil {
		t.Fatalf("focus Custom aspect ratio: %v", err)
	}
	for range 12 {
		tt.KeyPress(0, ui.KeyBackspace)
	}
	tt.Type("2.35:1")
	tt.Frame()
	if err := tt.Click("Apply Custom Aspect Ratio"); err != nil {
		t.Fatalf("click Apply Custom Aspect Ratio for 2.35:1: %v", err)
	}
	tt.Frame()
	if got := cfg.String(config.KeyVideoAspect); got != "2.35:1" {
		t.Fatalf("KeyVideoAspect = %q, want 2.35:1", got)
	}

	// 3. Crop preset.
	clickSelectOption(t, tt, "Crop", "21:9")
	if got := cfg.String(config.KeyVideoCrop); got != "21:9" {
		t.Fatalf("KeyVideoCrop = %q, want 21:9", got)
	}

	// 4. Rotation segmented control.
	if _, ok := scrollUntilVisible(tt, "90°", 6); !ok {
		t.Fatalf("90° rotation segment not found")
	}
	if err := tt.Click("90°"); err != nil {
		t.Fatalf("click 90°: %v", err)
	}
	tt.Frame()
	if got := cfg.Int(config.KeyVideoRotate); got != 90 {
		t.Fatalf("KeyVideoRotate = %d, want 90", got)
	}
	if err := tt.Click("270°"); err != nil {
		t.Fatalf("click 270°: %v", err)
	}
	tt.Frame()
	if got := cfg.Int(config.KeyVideoRotate); got != 270 {
		t.Fatalf("KeyVideoRotate = %d, want 270", got)
	}

	// 5. Flip horizontal & vertical.
	for _, tc := range []struct {
		label string
		key   config.Key
	}{
		{"Flip horizontal", config.KeyVideoFlipHorizontal},
		{"Flip vertical", config.KeyVideoFlipVertical},
	} {
		if _, ok := scrollUntilVisible(tt, tc.label, 6); !ok {
			t.Fatalf("%q not found", tc.label)
		}
		if err := tt.Click(tc.label); err != nil {
			t.Fatalf("click %q: %v", tc.label, err)
		}
		tt.Frame()
		if !cfg.Bool(tc.key) {
			t.Fatalf("expected %s=true", tc.key)
		}
	}

	// 6. Video Equalizer sliders store exact integers and Reset restores all 5 to 0.
	eqControls := []struct {
		label string
		key   config.Key
		steps int
	}{
		{"Contrast", config.KeyVideoContrast, 3},
		{"Brightness", config.KeyVideoBrightness, 2},
		{"Saturation", config.KeyVideoSaturation, 4},
		{"Gamma", config.KeyVideoGamma, 1},
		{"Hue", config.KeyVideoHue, 5},
	}
	for _, eq := range eqControls {
		r := scrollSliderIntoView(t, tt, eq.label, 8)
		// Click the center of the -100..100 slider (value 0) to focus it, then step with KeyRight.
		tt.ClickAt(ui.Point{X: r.X + r.W/2, Y: r.Y + r.H/2})
		tt.Frame()
		for range eq.steps {
			tt.KeyPress(0, ui.KeyRight)
		}
		tt.Frame()
		if got := cfg.Int(eq.key); got != eq.steps {
			t.Fatalf("%s = %d, want %d", eq.key, got, eq.steps)
		}
	}

	// Reload from disk before resetting to confirm all video settings persisted cleanly.
	reloaded, err := config.OpenStore(storePath)
	if err != nil {
		t.Fatal(err)
	}
	if !reloaded.Bool(config.KeyVideoDeinterlace) ||
		reloaded.String(config.KeyVideoAspect) != "2.35:1" ||
		reloaded.String(config.KeyVideoCrop) != "21:9" ||
		reloaded.Int(config.KeyVideoRotate) != 270 ||
		!reloaded.Bool(config.KeyVideoFlipHorizontal) ||
		!reloaded.Bool(config.KeyVideoFlipVertical) ||
		reloaded.Int(config.KeyVideoContrast) != 3 ||
		reloaded.Int(config.KeyVideoHue) != 5 {
		t.Fatalf("video settings did not persist cleanly on reload")
	}

	// Reset Video Equalizer button clears all 5 sliders back to 0.
	if _, ok := scrollUntilVisible(tt, "Reset Equalizer", 6); !ok {
		t.Fatalf("Reset Equalizer button not found")
	}
	if err := tt.Click("Reset Equalizer"); err != nil {
		t.Fatalf("click Reset Equalizer: %v", err)
	}
	tt.Frame()
	for _, eq := range eqControls {
		if got := cfg.Int(eq.key); got != 0 {
			t.Fatalf("after Reset Equalizer, %s = %d, want 0", eq.key, got)
		}
	}

	assertReactiveClean(t, tt)
}

func TestGlobalAudioSettingsInteractivePersistence(t *testing.T) {
	storePath := filepath.Join(t.TempDir(), "prefs.json")
	cfg, err := config.OpenStore(storePath)
	if err != nil {
		t.Fatal(err)
	}
	w := New(SettingsDeps{Config: cfg})
	w.SelectPage(PageAudio)

	tt := ui.NewTester(w.View(), 960, 720)
	t.Cleanup(tt.Close)
	tt.Frame()

	// Existing Preferred audio output device row must remain intact.
	if !tt.HasText("Preferred audio output device") {
		t.Fatalf("expected existing Preferred audio output device row on Audio page")
	}

	// 1. Audio delay nudge & reset.
	if _, ok := scrollUntilVisible(tt, "Increase audio delay", 8); !ok {
		t.Fatalf("Increase audio delay button not found")
	}
	if err := tt.Click("Increase audio delay"); err != nil {
		t.Fatalf("click Increase audio delay: %v", err)
	}
	if err := tt.Click("Increase audio delay"); err != nil {
		t.Fatalf("click Increase audio delay (2): %v", err)
	}
	tt.Frame()
	if got := cfg.Float(config.KeyAudioDelay); math.Abs(got-0.10) > 1e-6 {
		t.Fatalf("KeyAudioDelay after +0.05s x2 = %v, want 0.10", got)
	}
	if !tt.HasText("+0.10s") {
		t.Fatalf("expected +0.10s readout on Audio delay")
	}

	if err := tt.Click("Decrease audio delay"); err != nil {
		t.Fatalf("click Decrease audio delay: %v", err)
	}
	tt.Frame()
	if got := cfg.Float(config.KeyAudioDelay); math.Abs(got-0.05) > 1e-6 {
		t.Fatalf("KeyAudioDelay after -0.05s = %v, want 0.05", got)
	}

	if err := tt.Click("Reset Audio Delay"); err != nil {
		t.Fatalf("click Reset Audio Delay: %v", err)
	}
	tt.Frame()
	if got := cfg.Float(config.KeyAudioDelay); got != 0 {
		t.Fatalf("KeyAudioDelay after Reset = %v, want 0", got)
	}

	// 2. 10-Band Audio Equalizer preset switch -> Rock.
	clickSelectOption(t, tt, "Audio Equalizer Preset", "Rock")
	if got := cfg.String(config.KeyAudioEQPreset); got != "Rock" {
		t.Fatalf("KeyAudioEQPreset = %q, want Rock", got)
	}
	var wantRock [10]float64
	for _, p := range config.AudioEQPresets {
		if p.Name == "Rock" {
			wantRock = p.Gains
			break
		}
	}
	if got := config.ReadAudioEQGains(cfg); got != wantRock {
		t.Fatalf("KeyAudioEQGains for Rock = %v, want %v", got, wantRock)
	}

	// 3. Adjust first vertical band slider -> switches preset to Custom and updates gains.
	if _, ok := scrollUntilVisible(tt, "EQ Band 32 Hz", 6); !ok {
		t.Fatalf("EQ Band 32 Hz slider not found")
	}
	if err := tt.Focus("EQ Band 32 Hz"); err != nil {
		t.Fatalf("focus EQ Band 32 Hz: %v", err)
	}
	tt.Frame()
	tt.KeyPress(0, ui.KeyUp)
	tt.Frame()
	if got := cfg.String(config.KeyAudioEQPreset); got != "Custom" {
		t.Fatalf("KeyAudioEQPreset after band adjustment = %q, want Custom", got)
	}
	gains := config.ReadAudioEQGains(cfg)
	if math.Abs(gains[0]-(wantRock[0]+0.5)) > 1e-6 {
		t.Fatalf("band 0 gain = %v, want %v", gains[0], wantRock[0]+0.5)
	}

	// Verify persistence on reload.
	reloaded, err := config.OpenStore(storePath)
	if err != nil {
		t.Fatal(err)
	}
	if reloaded.String(config.KeyAudioEQPreset) != "Custom" || config.ReadAudioEQGains(reloaded) != gains {
		t.Fatalf("audio EQ state did not persist cleanly on reload")
	}

	// 4. Reset Audio Equalizer -> Flat + all zeros.
	if _, ok := scrollUntilVisible(tt, "Reset Audio Equalizer", 4); !ok {
		t.Fatalf("Reset Audio Equalizer button not found")
	}
	if err := tt.Click("Reset Audio Equalizer"); err != nil {
		t.Fatalf("click Reset Audio Equalizer: %v", err)
	}
	tt.Frame()
	if got := cfg.String(config.KeyAudioEQPreset); got != "Flat" {
		t.Fatalf("KeyAudioEQPreset after Reset = %q, want Flat", got)
	}
	if got := config.ReadAudioEQGains(cfg); got != ([10]float64{}) {
		t.Fatalf("KeyAudioEQGains after Reset = %v, want all zeros", got)
	}

	assertReactiveClean(t, tt)
}

func TestGlobalSubtitlesSettingsInteractivePersistence(t *testing.T) {
	storePath := filepath.Join(t.TempDir(), "prefs.json")
	cfg, err := config.OpenStore(storePath)
	if err != nil {
		t.Fatal(err)
	}
	w := New(SettingsDeps{Config: cfg})
	w.SelectPage(PageSubtitles)

	tt := ui.NewTester(w.View(), 960, 720)
	t.Cleanup(tt.Close)
	tt.Frame()

	// 1. Primary & secondary subtitle visibility switches.
	if _, ok := scrollUntilVisible(tt, "Show primary subtitles", 6); !ok {
		t.Fatalf("Show primary subtitles not found")
	}
	if err := tt.Click("Show primary subtitles"); err != nil {
		t.Fatalf("click Show primary subtitles: %v", err)
	}
	if err := tt.Click("Show secondary subtitles"); err != nil {
		t.Fatalf("click Show secondary subtitles: %v", err)
	}
	tt.Frame()
	if cfg.Bool(config.KeySubVisible) {
		t.Fatalf("expected KeySubVisible=false")
	}
	if cfg.Bool(config.KeySecondSubVisible) {
		t.Fatalf("expected KeySecondSubVisible=false")
	}

	// 2. Subtitle scale slider + Reset.
	scaleRect := scrollSliderIntoView(t, tt, "Subtitle scale", 6)
	tt.ClickAt(ui.Point{X: scaleRect.X + scaleRect.W*0.5, Y: scaleRect.Y + scaleRect.H/2})
	tt.Frame()
	midScale := cfg.Float(config.KeySubScale)
	if midScale <= 1.5 || midScale >= 3.0 {
		t.Fatalf("KeySubScale at midpoint = %v, want near 2.10–2.15", midScale)
	}
	tt.KeyPress(0, ui.KeyRight)
	tt.KeyPress(0, ui.KeyRight)
	tt.Frame()
	wantScale := clampRoundSubScale(midScale + 0.10)
	if got := cfg.Float(config.KeySubScale); math.Abs(got-wantScale) > 1e-6 {
		t.Fatalf("KeySubScale after +2 steps = %v, want %v", got, wantScale)
	}
	if err := tt.Click("Reset Subtitle Scale"); err != nil {
		t.Fatalf("click Reset Subtitle Scale: %v", err)
	}
	tt.Frame()
	if got := cfg.Float(config.KeySubScale); math.Abs(got-1.0) > 1e-6 {
		t.Fatalf("KeySubScale after Reset = %v, want 1.0", got)
	}
	if !tt.HasText("1.00x") {
		t.Fatalf("expected 1.00x readout after Reset Subtitle Scale")
	}

	// 3. Subtitle delay nudge + Reset.
	if _, ok := scrollUntilVisible(tt, "Increase subtitle delay", 6); !ok {
		t.Fatalf("Increase subtitle delay not found")
	}
	if err := tt.Click("Decrease subtitle delay"); err != nil {
		t.Fatalf("click Decrease subtitle delay: %v", err)
	}
	tt.Frame()
	if got := cfg.Float(config.KeySubDelay); math.Abs(got-(-0.05)) > 1e-6 {
		t.Fatalf("KeySubDelay = %v, want -0.05", got)
	}
	if !tt.HasText("-0.05s") {
		t.Fatalf("expected -0.05s readout on Subtitle delay")
	}
	if err := tt.Click("Reset Subtitle Delay"); err != nil {
		t.Fatalf("click Reset Subtitle Delay: %v", err)
	}
	tt.Frame()
	if got := cfg.Float(config.KeySubDelay); got != 0 {
		t.Fatalf("KeySubDelay after Reset = %v, want 0", got)
	}

	// 4. Online subtitle provider remains intact.
	if _, ok := scrollUntilVisible(tt, "Online subtitle provider", 8); !ok {
		t.Fatalf("expected existing Online subtitle provider row on Subtitles page")
	}

	// 5. Quick subtitle text color swatches update KeySubTextColorString two-way.
	if _, ok := scrollUntilVisible(tt, "Subtitle Color Yellow", 10); !ok {
		t.Fatalf("Subtitle Color Yellow swatch not found")
	}
	for _, tc := range []struct {
		label string
		want  string
	}{
		{"Subtitle Color Yellow", "1.0/0.92/0.23/1.0"},
		{"Subtitle Color Cyan", "0.0/0.9/1.0/1.0"},
		{"Subtitle Color Green", "0.4/1.0/0.5/1.0"},
		{"Subtitle Color White", "1.0/1.0/1.0/1.0"},
	} {
		if err := tt.Click(tc.label); err != nil {
			t.Fatalf("click %q: %v", tc.label, err)
		}
		tt.Frame()
		if got := cfg.String(config.KeySubTextColorString); got != tc.want {
			t.Fatalf("KeySubTextColorString after %q = %q, want %q", tc.label, got, tc.want)
		}
	}

	// Leave Yellow selected and verify disk persistence.
	if err := tt.Click("Subtitle Color Yellow"); err != nil {
		t.Fatalf("click Subtitle Color Yellow: %v", err)
	}
	tt.Frame()
	reloaded, err := config.OpenStore(storePath)
	if err != nil {
		t.Fatal(err)
	}
	if reloaded.Bool(config.KeySubVisible) ||
		reloaded.Bool(config.KeySecondSubVisible) ||
		reloaded.String(config.KeySubTextColorString) != "1.0/0.92/0.23/1.0" {
		t.Fatalf("subtitle settings did not persist cleanly on reload")
	}

	assertReactiveClean(t, tt)
}

func TestGlobalMediaSettingsLightDarkAndAlignment(t *testing.T) {
	const tol float32 = 0.5
	cfg, err := config.OpenStore("")
	if err != nil {
		t.Fatal(err)
	}
	_ = config.WriteAudioEQ(cfg, "Rock", config.AudioEQPresets[1].Gains)
	_ = cfg.Set(config.KeyVideoContrast, 20)
	_ = cfg.Set(config.KeyAudioDelay, -0.25)
	_ = cfg.Set(config.KeySubScale, 1.5)
	_ = cfg.Set(config.KeySubDelay, 0.35)

	w := New(SettingsDeps{
		Config: cfg,
		Extras: &stubExtras{PlatformExtras: platform.NewPlatformExtras(), liveText: true},
	})

	for _, tc := range []struct {
		name  string
		theme config.Theme
	}{
		{"light", config.ThemeLight},
		{"dark", config.ThemeDark},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := cfg.Set(config.KeyThemeMaterial, tc.theme); err != nil {
				t.Fatal(err)
			}
			tt := ui.NewTester(w.View(), 960, 760)
			defer tt.Close()
			tt.SetScale(2)
			tt.SetTitleBar(ui.TitleBar{Height: 52, Left: 78, Bottom: 30, ControlsLeft: 20})

			wantContentLeft := settingsSidebarWidth + settingsContentPadX
			wantTitleX := wantContentLeft + settingsCardBorderWidth + settingsCardIconInset

			// Video page: Geometry & Orientation + Video Equalizer rails.
			w.SelectPage(PageVideo)
			tt.Frame()
			tt.Advance(200 * time.Millisecond)
			tt.Frame()
			for _, label := range []string{"Row Text Deinterlace", "Row Text Aspect ratio", "Row Text Contrast"} {
				r, ok := tt.Find(label)
				if !ok {
					t.Fatalf("[%s] %q not found on Video page", tc.name, label)
				}
				assertDIPNear(t, tc.name+".video."+label+".Left", r.X, wantTitleX, tol)
			}
			if img := tt.Image(); img == nil || img.Bounds().Dx() == 0 {
				t.Fatalf("[%s] Video page rendered empty image", tc.name)
			}

			// Audio page: Delay & Equalizer rails + 10-band faders render cleanly.
			w.SelectPage(PageAudio)
			tt.Frame()
			tt.Scroll(ui.Point{X: 600, Y: 380}, 0, 360)
			tt.Frame()
			tt.Advance(200 * time.Millisecond)
			tt.Frame()
			for _, label := range []string{"Row Text Audio delay", "Row Text 10-Band Audio Equalizer"} {
				r, ok := tt.Find(label)
				if !ok {
					t.Fatalf("[%s] %q not found on Audio page", tc.name, label)
				}
				assertDIPNear(t, tc.name+".audio."+label+".Left", r.X, wantTitleX, tol)
			}
			if img := tt.Image(); img == nil || img.Bounds().Dx() == 0 {
				t.Fatalf("[%s] Audio page rendered empty image", tc.name)
			}

			// Subtitles page: Display & Sync rails + quick swatches render cleanly.
			w.SelectPage(PageSubtitles)
			tt.Frame()
			tt.Scroll(ui.Point{X: 600, Y: 380}, 0, 260)
			tt.Frame()
			tt.Advance(200 * time.Millisecond)
			tt.Frame()
			for _, label := range []string{"Row Text Show primary subtitles", "Row Text Subtitle scale", "Row Text Subtitle delay"} {
				r, ok := tt.Find(label)
				if !ok {
					t.Fatalf("[%s] %q not found on Subtitles page", tc.name, label)
				}
				assertDIPNear(t, tc.name+".subtitles."+label+".Left", r.X, wantTitleX, tol)
			}
			if img := tt.Image(); img == nil || img.Bounds().Dx() == 0 {
				t.Fatalf("[%s] Subtitles page rendered empty image", tc.name)
			}

			assertReactiveClean(t, tt)
		})
	}
}

func containsUserFacingIINA(s string) bool {
	// Strip technical package extension .iinaplgz before checking for leftover IINA branding.
	cleaned := strings.ReplaceAll(strings.ToLower(s), ".iinaplgz", "")
	cleaned = strings.ReplaceAll(cleaned, "iinaplgz", "")
	return strings.Contains(cleaned, "iina")
}

func TestSettingsBrandingZeroUserFacingIINA(t *testing.T) {
	// 1. Config enum display label is rebranded while JSON code remains "iina".
	if got := config.IINAAutoLoadActionIina.Label(); got != "BeePlayer Matching" {
		t.Fatalf("IINAAutoLoadActionIina.Label() = %q, want %q", got, "BeePlayer Matching")
	}
	if got := config.IINAAutoLoadActionIina.String(); got != "iina" {
		t.Fatalf("IINAAutoLoadActionIina.String() = %q, want %q", got, "iina")
	}

	cfg, err := config.OpenStore("")
	if err != nil {
		t.Fatal(err)
	}
	kbDir := t.TempDir()
	w := New(SettingsDeps{
		Config:      cfg,
		Keybinds:    keybind.NewManager(kbDir),
		KeybindsDir: kbDir,
		YTDLP:       &subtitle.YTDLPManager{ManagedByPlugin: true},
		Extras:      &stubExtras{PlatformExtras: platform.NewPlatformExtras(), liveText: true, forceTouch: true},
	})

	// 2. Search index user-facing metadata across all 11 pages contains zero IINA branding or iina.io URLs.
	for _, e := range w.searchIndex.Entries() {
		for _, field := range []struct {
			name string
			val  string
		}{
			{"PageTitle", e.PageTitle},
			{"Section", e.Section},
			{"Title", e.Title},
			{"Description", e.Description},
		} {
			if containsUserFacingIINA(field.val) {
				t.Errorf("SearchEntry %s.%s contains user-facing IINA text: %q", e.PageID, field.name, field.val)
			}
		}
	}

	// 3. Render all 11 pages headlessly (without third-party plugin catalog entries) and verify zero
	//    user-facing "IINA" or "iina.io" text appears anywhere in rendered texts or accessibility labels.
	tt := ui.NewTester(w.View(), 960, 760)
	t.Cleanup(tt.Close)

	for _, p := range w.Pages() {
		w.SelectPage(p.ID)
		tt.Frame()
		for _, txt := range tt.Texts() {
			if containsUserFacingIINA(txt) {
				t.Errorf("page %q rendered user-facing IINA text: %q", p.ID, txt)
			}
		}
		for _, acc := range tt.AccessAll() {
			if containsUserFacingIINA(acc.Name) {
				t.Errorf("page %q exposed user-facing IINA accessibility name: %q", p.ID, acc.Name)
			}
		}
	}

	// 4. Verify specific rebranded UI strings and backward-compatible internal values.
	w.SelectPage(PageKeyBindings)
	tt.Frame()
	if !tt.HasText("BeePlayer Default") {
		t.Errorf("Key Bindings page should display 'BeePlayer Default' for built-in default profile")
	}
	if got := w.KeyBindings().ActiveProfile(); got != keybind.IINADefault {
		t.Errorf("underlying ActiveProfile() = %q, want backward-compatible %q", got, keybind.IINADefault)
	}
	// Open the Add/Edit Key Binding dialog and check checkbox label.
	w.KeyBindings().openEditor(-1)
	tt.Frame()
	if !tt.HasText("BeePlayer command") {
		t.Errorf("Key Binding editor dialog should label checkbox 'BeePlayer command'")
	}
	for _, txt := range tt.Texts() {
		if containsUserFacingIINA(txt) {
			t.Errorf("Key Binding editor dialog rendered user-facing IINA text: %q", txt)
		}
	}
	w.KeyBindings().editorOpen.Set(false)
	tt.Frame()

	w.SelectPage(PageNetwork)
	tt.Frame()
	if !tt.HasText("Online Media plugin is active. Built-in yt-dlp settings are disabled to avoid conflicts.") {
		t.Errorf("Network page missing rebranded Online Media plugin warning")
	}
	if !tt.HasText("Handled by Online Media plugin") {
		t.Errorf("Network page missing rebranded 'Handled by Online Media plugin' text")
	}

	w.SelectPage(PagePlugin)
	tt.Frame()
	if !tt.HasText("Browse the BeePlayer Plugin Store") {
		t.Errorf("Plugin page missing rebranded 'Browse the BeePlayer Plugin Store' empty state")
	}
	if !tt.HasText("Install the Open in BeePlayer browser extension for Safari, Chrome, or Firefox.") {
		t.Errorf("Plugin page missing rebranded browser extension description")
	}
	w.Plugins().githubOpen.Set(true)
	tt.Frame()
	for _, txt := range tt.Texts() {
		if containsUserFacingIINA(txt) {
			t.Errorf("Install from GitHub dialog rendered user-facing IINA text: %q", txt)
		}
	}
	w.Plugins().githubOpen.Set(false)
	tt.Frame()

	w.SelectPage(PageUtilities)
	tt.Frame()
	if got := w.selectedPage.Peek(); got != PageAdvanced {
		t.Errorf("SelectPage(PageUtilities) selected %q, want %q", got, PageAdvanced)
	}
	if !tt.HasText("beeplayer-cli helper") {
		t.Errorf("Advanced page missing CLI helper row after PageUtilities redirect")
	}

	assertReactiveClean(t, tt)
}

func TestGeneralAtLaunchRemovedAndControlDefaults(t *testing.T) {
	storePath := filepath.Join(t.TempDir(), "prefs.json")
	cfg, err := config.OpenStore(storePath)
	if err != nil {
		t.Fatal(err)
	}

	w := New(SettingsDeps{
		Config: cfg,
		Extras: &stubExtras{PlatformExtras: platform.NewPlatformExtras()},
	})
	w.SelectPage(PageGeneral)

	tt := ui.NewTester(w.View(), 960, 720)
	t.Cleanup(tt.Close)
	tt.Frame()

	// General exposes "When BeePlayer launches" cleanly (replacing legacy "At launch") under App & Windows.
	if tt.HasText("At launch") {
		t.Errorf("General page should not render legacy 'At launch' label")
	}
	if !tt.HasText("When BeePlayer launches") {
		t.Errorf("General page should render 'When BeePlayer launches' startup selector")
	}
	if res := w.Search("When BeePlayer launches"); len(res) == 0 || res[0].PageID != PageGeneral {
		t.Errorf("expected 'When BeePlayer launches' indexed on General, got %+v", res)
	}
	if !tt.HasText("App & Windows") {
		t.Errorf("General page should render 'App & Windows' section")
	}
	w.SelectPage(PagePlayback)
	tt.Frame()
	if !tt.HasText("Window & Speed") {
		t.Errorf("Playback page should render 'Window & Speed' section")
	}

	// Verify Control page shows Show Context Menu as default for Right click, plus Control Bar, OSD & slider scroll settings.
	w.SelectPage(PageControl)
	tt.Frame()
	if !tt.HasText("Show Context Menu") {
		t.Errorf("Control page should display 'Show Context Menu' for default Right click action")
	}
	if _, ok := scrollUntilVisible(tt, "Control Bar", 12); !ok {
		t.Errorf("Control page should render 'Control Bar' section")
	}
	if _, ok := scrollUntilVisible(tt, "On-Screen Display", 12); !ok {
		t.Errorf("Control page should render 'On-Screen Display' section")
	}
	tt.Scroll(ui.Point{X: 600, Y: 360}, 0, -2000)
	tt.Frame()
	if _, ok := scrollUntilVisible(tt, "Disable scroll wheel over progress slider", 12); !ok {
		t.Errorf("Control page should render slider scrolling toggles in Scroll section")
	}

	assertReactiveClean(t, tt)
}
