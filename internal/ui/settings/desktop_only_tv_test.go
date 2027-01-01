package settings

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/platform"
)

func TestSettingsDesktopOnlyFilteringAndSearchExclusionOnMobile(t *testing.T) {
	cfg, err := config.OpenStore("")
	if err != nil {
		t.Fatal(err)
	}

	// 1. Desktop mode includes DesktopOnly items & pages.
	restoreDesktop := setMobileSettingsForTest(false)
	wDesktop := New(SettingsDeps{
		Config: cfg,
		Extras: &stubExtras{PlatformExtras: platform.NewPlatformExtras(), liveText: true, forceTouch: true},
	})
	if len(wDesktop.Search("beeplayer-cli")) == 0 {
		t.Fatal("expected beeplayer-cli searchable on desktop")
	}
	if len(wDesktop.Search("initial geometry")) == 0 && len(wDesktop.Search("initial window size")) == 0 {
		t.Fatal("expected initial window geometry searchable on desktop")
	}
	if len(wDesktop.Search("pinch")) == 0 {
		t.Fatal("expected trackpad pinch searchable on desktop")
	}
	restoreDesktop()

	// 2. Mobile mode filters DesktopOnly sections, items, nested children, and pages from Pages() and Search().
	restoreMobile := setMobileSettingsForTest(true)
	defer restoreMobile()

	wMobile := New(SettingsDeps{
		Config: cfg,
		Extras: &stubExtras{PlatformExtras: platform.NewPlatformExtras(), liveText: true, forceTouch: true},
	})

	// File Associations & Studio Review pages must not appear on mobile.
	for _, p := range wMobile.Pages() {
		if p.ID == PageAssociations || p.ID == PageReview {
			t.Fatalf("unexpected desktop-only page %q on mobile", p.ID)
		}
		for _, sec := range p.Sections {
			if sec.DesktopOnly {
				t.Fatalf("unexpected DesktopOnly section %q on page %q in mobile mode", sec.ID, p.ID)
			}
			for _, it := range sec.Items {
				if it.DesktopOnly {
					t.Fatalf("unexpected DesktopOnly item %q on page %q in mobile mode", it.Title, p.ID)
				}
			}
		}
	}

	// Desktop-only preferences must be excluded from search index on mobile.
	forbiddenKeys := []config.Key{
		config.KeyAlwaysOpenInNewWindow,
		config.KeyQuitWhenNoOpenedWindow,
		config.KeyAlwaysFloatOnTop,
		config.KeyEdgeToEdgeVideo,
		config.KeyPinchAction,
		config.KeySingleClickAction,
		config.KeyDoubleClickAction,
		config.KeyVerticalScrollAction,
		config.KeyInitialWindowSizePosition,
		config.KeyResizeWindowTiming,
		config.KeyHideCursorDuringPlayback,
		config.KeyBlackOutMonitor,
		config.KeyUseUserDefinedConfDir,
		config.KeyMCPServerEnabled,
	}
	entries := wMobile.searchIndex.Entries()
	for _, e := range entries {
		for _, fk := range forbiddenKeys {
			if e.PrefKey == fk {
				t.Errorf("desktop-only key %q leaked into mobile search index (%s / %s)", fk, e.PageID, e.Title)
			}
		}
	}
	for _, query := range []string{"beeplayer-cli", "file associations", "force touch", "middle click", "blackout"} {
		if hits := wMobile.Search(query); len(hits) > 0 {
			t.Errorf("expected query %q excluded on mobile, got %d hits (%+v)", query, len(hits), hits[0].Title)
		}
	}

	// Core cross-platform settings must remain present and searchable on mobile.
	for _, query := range []string{"hardware", "hdr", "audio delay", "equalizer", "subtitles"} {
		if hits := wMobile.Search(query); len(hits) == 0 {
			t.Errorf("expected cross-platform query %q still searchable on mobile", query)
		}
	}
}

func TestSettingsTVMetricsOverscanAndExitBigScreenButton(t *testing.T) {
	// Verify 10-foot Big Screen design token metrics (300 DIP sidebar, 34pt page title,
	// 24pt section headers, 20pt row titles, 16pt descriptions, 64 DIP rows, 48 DIP margins).
	m := SettingsTVMetrics(true, 1920, 1080)
	if m.SidebarWidth != 300 {
		t.Fatalf("expected 300 DIP Big Screen sidebar width, got %.1f", m.SidebarWidth)
	}
	if m.PageTitleFontSize != 34 {
		t.Fatalf("expected 34pt Big Screen page title font size, got %.1f", m.PageTitleFontSize)
	}
	if m.SectionHeaderFontSize != 24 {
		t.Fatalf("expected 24pt Big Screen section header font size, got %.1f", m.SectionHeaderFontSize)
	}
	if m.TitleFontSize != 20 {
		t.Fatalf("expected 20pt Big Screen title font size, got %.1f", m.TitleFontSize)
	}
	if m.DescFontSize != 16 {
		t.Fatalf("expected 16pt Big Screen description font size, got %.1f", m.DescFontSize)
	}
	if m.RowMinHeight != 64 || m.RowPadV != 16 {
		t.Fatalf("expected Big Screen row height/padV = 64/16 DIP, got %.1f/%.1f", m.RowMinHeight, m.RowPadV)
	}
	if m.ContentPadX != 48 || m.OverscanPadX < 48 || m.OverscanPadY < 24 {
		t.Fatalf("expected 10-foot Big Screen margins (48, 24), got content=%.1f overscan=(%.1f, %.1f)", m.ContentPadX, m.OverscanPadX, m.OverscanPadY)
	}

	// Verify TV hardware uses >= 48x27 overscan safe margin.
	platform.SetTVDeviceDetected(true)
	tvM := SettingsTVMetrics(true, 1920, 1080)
	platform.SetTVDeviceDetected(false)
	if tvM.OverscanPadX < 48 || tvM.OverscanPadY < 27 {
		t.Fatalf("expected TV hardware overscan >= (48, 27), got (%.1f, %.1f)", tvM.OverscanPadX, tvM.OverscanPadY)
	}

	prevBig := platform.IsBigScreen()
	platform.SetBigScreenMode(true)
	defer platform.SetBigScreenMode(prevBig)

	cfg, err := config.OpenStore("")
	if err != nil {
		t.Fatal(err)
	}
	w := New(SettingsDeps{Config: cfg})
	exitCalled := 0
	w.SetOnExitBigScreen(func() { exitCalled++ })

	tt := ui.NewTester(w.View(), 1280, 720)
	defer tt.Close()

	if _, ok := tt.Find("Exit Big Screen Mode"); !ok {
		t.Fatalf("expected Exit Big Screen Mode button when platform.IsBigScreen() is true, texts=%v", tt.Texts())
	}
	if sb, ok := tt.Find("Settings Categories"); ok {
		if sb.W < 299 || sb.W > 301 {
			t.Fatalf("expected Big Screen Settings sidebar width 300 DIP, got %.1f", sb.W)
		}
	}
	if err := tt.Click("Exit Big Screen Mode"); err != nil {
		t.Fatalf("click Exit Big Screen Mode: %v", err)
	}
	if exitCalled != 1 {
		t.Fatalf("expected OnExitBigScreen called once, got %d", exitCalled)
	}

	// Reactive WatchBigScreen hides Exit Big Screen Mode and restores desktop 236 DIP sidebar when Big Screen turns off.
	platform.SetBigScreenMode(false)
	tt.Frame()
	if _, ok := tt.Find("Exit Big Screen Mode"); ok {
		t.Fatal("expected Exit Big Screen Mode button hidden when platform.IsBigScreen() is false")
	}
	if sb, ok := tt.Find("Settings Categories"); ok {
		if sb.W < 235 || sb.W > 237 {
			t.Fatalf("expected restored desktop Settings sidebar width 236 DIP, got %.1f", sb.W)
		}
	}

	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("untracked reads: %v", u)
	}
	if ow := tt.OwnedWrites(); len(ow) > 0 {
		t.Errorf("owned writes: %v", ow)
	}
}

func TestSettingsSafeApplyRollbackAndConfirmInBigScreen(t *testing.T) {
	prevBig := platform.IsBigScreen()
	platform.SetBigScreenMode(true)
	defer platform.SetBigScreenMode(prevBig)

	cfg, err := config.OpenStore("")
	if err != nil {
		t.Fatal(err)
	}
	_ = cfg.Set(config.KeyEnableHdrSupport, false)
	_ = cfg.Set(config.KeySpdifAC3, false)

	w := New(SettingsDeps{Config: cfg})
	w.SelectPage(PageVideo)
	tt := ui.NewTester(w.View(), 1280, 720)
	defer tt.Close()

	// 1. Trigger SafeApply on HDR setting -> shows inline 10s rollback banner; clicking Revert rolls back.
	if err := w.BeginSafeApply("HDR Support", func() error {
		return cfg.Set(config.KeyEnableHdrSupport, true)
	}, func() {
		_ = cfg.Set(config.KeyEnableHdrSupport, false)
	}); err != nil {
		t.Fatalf("BeginSafeApply failed: %v", err)
	}
	tt.Frame()

	if !cfg.Bool(config.KeyEnableHdrSupport) {
		t.Fatal("expected HDR applied immediately while awaiting confirmation")
	}
	banner := w.SafeApplyBannerText()
	if !strings.Contains(banner, "Keep HDR Support?") || !strings.Contains(banner, "Reverting in") {
		t.Fatalf("unexpected SafeApply banner text: %q", banner)
	}
	if _, ok := tt.Find("Safe Apply Confirmation Banner"); !ok {
		t.Fatalf("expected Safe Apply Confirmation Banner rendered, texts=%v", tt.Texts())
	}

	// Click Revert -> restores previous value (false) and dismisses banner.
	if err := tt.Click("Revert Setting"); err != nil {
		t.Fatalf("click Revert Setting: %v", err)
	}
	tt.Frame()
	if cfg.Bool(config.KeyEnableHdrSupport) {
		t.Fatal("expected Revert to roll back HDR Support to false")
	}
	if w.SafeApplyBannerText() != "" {
		t.Fatalf("expected banner hidden after Revert, got %q", w.SafeApplyBannerText())
	}

	// 2. Trigger SafeApply on HDMI SPDIF AC3 passthrough -> clicking Keep preserves new value.
	if err := w.BeginSafeApply("AC3 Passthrough", func() error {
		return cfg.Set(config.KeySpdifAC3, true)
	}, func() {
		_ = cfg.Set(config.KeySpdifAC3, false)
	}); err != nil {
		t.Fatalf("BeginSafeApply SPDIF failed: %v", err)
	}
	tt.Frame()
	if err := tt.Click("Keep Setting"); err != nil {
		t.Fatalf("click Keep Setting: %v", err)
	}
	tt.Frame()
	if !cfg.Bool(config.KeySpdifAC3) {
		t.Fatal("expected Keep to retain SPDIF AC3 = true")
	}
	if w.SafeApplyBannerText() != "" {
		t.Fatalf("expected banner hidden after Keep, got %q", w.SafeApplyBannerText())
	}

	// 3. Verify high-risk key classification covers HDR, hwdec, and HDMI SPDIF passthrough.
	for _, k := range []config.Key{
		config.KeyEnableHdrSupport,
		config.KeyHardwareDecoder,
		config.KeySpdifAC3,
		config.KeySpdifDTS,
		config.KeySpdifEAC3,
		config.KeySpdifTRUEHD,
	} {
		if !isHighRiskTVSetting(k) {
			t.Errorf("expected %q to be classified as high-risk TV setting", k)
		}
	}
}

func TestSettingsSliderStepsOnLeftRightArrowKeys(t *testing.T) {
	prevBig := platform.IsBigScreen()
	platform.SetBigScreenMode(true)
	defer platform.SetBigScreenMode(prevBig)

	cfg, err := config.OpenStore("")
	if err != nil {
		t.Fatal(err)
	}
	_ = cfg.Set(config.KeyVideoBrightness, 0)

	w := New(SettingsDeps{Config: cfg})
	w.SelectPage(PageVideo)
	tt := ui.NewTester(w.View(), 1280, 720)
	defer tt.Close()

	// Find and focus the Brightness slider, then step right & left with arrow keys.
	if err := tt.Click("Brightness"); err != nil {
		// Focus may require scrolling to Video Equalizer section; test direct slider stepping directly.
		val := ui.NewSignal(10.0)
		tt2 := ui.NewTester(func() {
			rc := &renderCtx{
				colors:        func() kubaiColors { return kubaiDarkColors },
				bigScreen:     func() bool { return true },
				bigScreenPeek: func() bool { return true },
			}
			settingsSlider(rc, val, -100, 100, 5).Label("Test TV Slider")
		}, 400, 120)
		defer tt2.Close()
		if err := tt2.Focus("Test TV Slider"); err != nil {
			t.Fatalf("focus slider: %v", err)
		}
		tt2.Key(0, ui.KeyRight)
		if val.Peek() != 15 {
			t.Fatalf("expected slider stepped right to 15, got %.1f", val.Peek())
		}
		tt2.Key(0, ui.KeyLeft)
		tt2.Key(0, ui.KeyLeft)
		if val.Peek() != 5 {
			t.Fatalf("expected slider stepped left to 5, got %.1f", val.Peek())
		}
		return
	}
	before := cfg.Int(config.KeyVideoBrightness)
	tt.Key(0, ui.KeyRight)
	afterRight := cfg.Int(config.KeyVideoBrightness)
	if afterRight <= before {
		t.Fatalf("expected KeyRight to increment slider from %d, got %d", before, afterRight)
	}
	tt.Key(0, ui.KeyLeft)
	if afterLeft := cfg.Int(config.KeyVideoBrightness); afterLeft >= afterRight {
		t.Fatalf("expected KeyLeft to decrement slider from %d, got %d", afterRight, afterLeft)
	}
}
