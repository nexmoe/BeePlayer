package settings

import (
	"image/png"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/platform"
)

var deprecatedSeekPreviewKeys = []config.Key{
	config.KeyEnableThumbnailPreview,
	config.KeyThumbnailShowChapterTitle,
	config.KeyThumbnailShowTimestamp,
	config.KeyThumbnailWidth,
	config.KeyMaxThumbnailPreviewCacheSize,
	config.KeyEnableThumbnailForRemoteFiles,
	config.KeyShowChapterPos,
	config.KeySliderShowHoverTime,
}

func TestPlaybackPageIndexedNoDuplicatesWithGeneral(t *testing.T) {
	cfg, err := config.OpenStore("")
	if err != nil {
		t.Fatal(err)
	}
	w := New(SettingsDeps{
		Config: cfg,
		Extras: &stubExtras{PlatformExtras: platform.NewPlatformExtras(), liveText: true, forceTouch: true},
	})

	wantNewKeys := []config.Key{
		config.KeyResizeWindowOnceOnVideo,
		config.KeyCenterWindowOnStart,
		config.KeySpeedAudioPitchCorrection,
		config.KeySpeedStep,
		config.KeyArrowHoldSpeedEnabled,
		config.KeyArrowHoldSpeedForward,
		config.KeyArrowHoldSpeedBackward,
		config.KeyOnPlaybackError,
		config.KeyVideoRepeatMode,
		config.KeyVideoShuffle,
		config.KeyAudioRepeatMode,
		config.KeyAudioShuffle,
		config.KeyAudioAutoLoadExternal,
		config.KeyAutoRotateVideo,
		config.KeyUseMediaTitle,
		config.KeyShowTimeMilliseconds,
		config.KeyResumeAudioPosition,
		config.KeyHideCursorDuringPlayback,
		config.KeyTrashFileOnFinish,
		config.KeyPauseWhileSeeking,
		config.KeySeekStepNormal,
		config.KeySeekStepMedium,
		config.KeySeekStepLarge,
		config.KeySeekStepExtraLarge,
		config.KeySeekUseKeyframes,
		config.KeyWindowBehaviorWhenPip,
		config.KeyPauseWhenPip,
		config.KeyTogglePipByMinimizingWindow,
		config.KeyTogglePipByMinimizingWindowForVideoOnly,
	}

	generalKeys := make(map[config.Key]bool)
	playbackKeys := make(map[config.Key]bool)
	for _, e := range w.searchIndex.Entries() {
		if e.PrefKey == "" {
			continue
		}
		switch e.PageID {
		case PageGeneral:
			generalKeys[e.PrefKey] = true
		case PagePlayback:
			playbackKeys[e.PrefKey] = true
		}
	}

	for _, k := range wantNewKeys {
		if !playbackKeys[k] {
			t.Errorf("new playback key %q is not indexed on PagePlayback", k)
		}
	}

	// Zero duplicate preference keys between General and Playback.
	for k := range generalKeys {
		if playbackKeys[k] {
			t.Errorf("duplicate preference key %q appears on both General and Playback", k)
		}
	}
	if generalKeys[config.KeyUnlockWindowAspectRatio] && playbackKeys[config.KeyLockViewportToVideoSize] {
		t.Errorf("aspect ratio lock alias appears on both General and Playback")
	}

	// Verify natural user search queries discover Playback sections and controls.
	for _, q := range []string{
		"only resize once",
		"center window",
		"speed control mode",
		"speed adjustment step",
		"temporary speed",
		"right arrow hold speed",
		"left arrow hold speed",
		"on playback failure",
		"video repeat",
		"shuffle audio",
		"remember audio playback position",
		"auto-load external audio",
		"milliseconds",
		"hide mouse cursor",
		"trash",
		"dragging seek bar",
		"seek intervals",
		"keyframes",
		"picture in picture",
	} {
		res := w.Search(q)
		found := false
		for _, r := range res {
			if r.PageID == PagePlayback {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("Search(%q) did not match PagePlayback (got %+v)", q, res)
		}
	}
}

func TestPlaybackPageBindingsAndDefaultResets(t *testing.T) {
	storePath := filepath.Join(t.TempDir(), "prefs.json")
	cfg, err := config.OpenStore(storePath)
	if err != nil {
		t.Fatal(err)
	}
	w := New(SettingsDeps{
		Config: cfg,
		Extras: &stubExtras{PlatformExtras: platform.NewPlatformExtras()},
	})
	w.SelectPage(PagePlayback)

	tt := ui.NewTester(w.View(), 960, 720)
	t.Cleanup(tt.Close)
	tt.Frame()

	scrollPlayback := func(name string) {
		t.Helper()
		if _, ok := scrollUntilVisible(tt, name, 24); !ok {
			// Scroll back up to top and retry in case item is above current scroll position.
			tt.Scroll(ui.Point{X: 600, Y: 360}, 0, -4000)
			tt.Frame()
			if _, ok := scrollUntilVisible(tt, name, 28); !ok {
				t.Fatalf("control %q not found on Playback page", name)
			}
		}
	}

	clickPlaybackSelect := func(selectName, optionName string) {
		t.Helper()
		scrollPlayback(selectName)
		if err := tt.Click(selectName); err != nil {
			t.Fatalf("open select %q: %v", selectName, err)
		}
		tt.Frame()
		if err := tt.Click(optionName); err != nil {
			t.Fatalf("choose option %q in %q: %v", optionName, selectName, err)
		}
		tt.Frame()
	}

	clickPlaybackSwitch := func(label string, key config.Key) {
		t.Helper()
		before := cfg.Bool(key)
		scrollPlayback(label)
		if err := tt.Click(label); err != nil {
			t.Fatalf("click switch %q: %v", label, err)
		}
		tt.Frame()
		if got := cfg.Bool(key); got == before {
			t.Fatalf("key %q did not toggle after clicking %q (remained %v)", key, label, got)
		}
	}

	// Section 1: Window & Speed
	clickPlaybackSwitch("Only resize once when playing video", config.KeyResizeWindowOnceOnVideo)
	clickPlaybackSwitch("Center window when playback starts", config.KeyCenterWindowOnStart)
	clickPlaybackSelect("Speed control mode", "Fast (no pitch correction)")
	if cfg.Bool(config.KeySpeedAudioPitchCorrection) {
		t.Fatalf("expected KeySpeedAudioPitchCorrection=false after selecting Fast")
	}

	// Speed step: mutate via config, confirm UI sync, click Default reset button -> 0.1.
	if err := cfg.Set(config.KeySpeedStep, 0.25); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	scrollPlayback("Reset Speed adjustment step to default")
	if err := tt.Click("Reset Speed adjustment step to default"); err != nil {
		t.Fatalf("click Speed adjustment step Default: %v", err)
	}
	tt.Frame()
	if got := cfg.Float(config.KeySpeedStep); math.Abs(got-0.1) > 1e-6 {
		t.Fatalf("KeySpeedStep after Default reset = %v, want 0.1", got)
	}

	// Arrow hold speed: custom values reset to defaults (2.0x / 0.5x), and toggle collapses/persists.
	if err := cfg.Set(config.KeyArrowHoldSpeedForward, 3.0); err != nil {
		t.Fatal(err)
	}
	if err := cfg.Set(config.KeyArrowHoldSpeedBackward, 0.25); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	scrollPlayback("Reset Right arrow hold speed to default")
	if err := tt.Click("Reset Right arrow hold speed to default"); err != nil {
		t.Fatalf("click Right arrow hold speed Default: %v", err)
	}
	tt.Frame()
	if got := cfg.Float(config.KeyArrowHoldSpeedForward); math.Abs(got-2.0) > 1e-6 {
		t.Fatalf("KeyArrowHoldSpeedForward after Default reset = %v, want 2.0", got)
	}
	scrollPlayback("Reset Left arrow hold speed to default")
	if err := tt.Click("Reset Left arrow hold speed to default"); err != nil {
		t.Fatalf("click Left arrow hold speed Default: %v", err)
	}
	tt.Frame()
	if got := cfg.Float(config.KeyArrowHoldSpeedBackward); math.Abs(got-0.5) > 1e-6 {
		t.Fatalf("KeyArrowHoldSpeedBackward after Default reset = %v, want 0.5", got)
	}
	clickPlaybackSwitch("Hold Left / Right arrow for temporary speed", config.KeyArrowHoldSpeedEnabled)

	clickPlaybackSelect("On playback failure", "Skip to next")
	if got := cfg.String(config.KeyOnPlaybackError); got != config.PlaybackErrorSkip {
		t.Fatalf("KeyOnPlaybackError = %q, want %q", got, config.PlaybackErrorSkip)
	}

	// Section 2: Repeat & Shuffle
	clickPlaybackSelect("Video repeat", "Repeat Playlist")
	if got := cfg.String(config.KeyVideoRepeatMode); got != config.RepeatPlaylist {
		t.Fatalf("KeyVideoRepeatMode = %q, want %q", got, config.RepeatPlaylist)
	}
	clickPlaybackSwitch("Shuffle videos", config.KeyVideoShuffle)

	clickPlaybackSelect("Audio repeat", "Repeat File")
	if got := cfg.String(config.KeyAudioRepeatMode); got != config.RepeatFile {
		t.Fatalf("KeyAudioRepeatMode = %q, want %q", got, config.RepeatFile)
	}
	clickPlaybackSwitch("Shuffle audio", config.KeyAudioShuffle)

	// Section 3: Playback Behavior
	clickPlaybackSwitch("Remember audio playback position", config.KeyResumeAudioPosition)
	clickPlaybackSwitch("Auto-load external audio", config.KeyAudioAutoLoadExternal)
	clickPlaybackSwitch("Auto-rotate using media metadata", config.KeyAutoRotateVideo)
	clickPlaybackSwitch("Use embedded media title", config.KeyUseMediaTitle)
	clickPlaybackSwitch("Show playback time in milliseconds", config.KeyShowTimeMilliseconds)
	clickPlaybackSwitch("Hide mouse cursor during playback", config.KeyHideCursorDuringPlayback)
	clickPlaybackSwitch("Move finished file to Trash", config.KeyTrashFileOnFinish)

	// Section 4: Seek Intervals
	clickPlaybackSwitch("Pause while dragging seek bar", config.KeyPauseWhileSeeking)

	mediumName := "Ctrl + Left / Right"
	extraName := "Ctrl + Alt + Left / Right"
	if runtime.GOOS == "darwin" {
		mediumName = "Cmd + Left / Right"
		extraName = "Cmd + Opt + Left / Right"
	}
	seekRows := []struct {
		key     config.Key
		name    string
		custom  float64
		wantDef float64
	}{
		{config.KeySeekStepNormal, "Left / Right Arrow", 12, 5},
		{config.KeySeekStepMedium, mediumName, 45, 30},
		{config.KeySeekStepLarge, "Shift + Left / Right", 90, 60},
		{config.KeySeekStepExtraLarge, extraName, 420, 300},
	}
	for _, row := range seekRows {
		if err := cfg.Set(row.key, row.custom); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		if got := cfg.Float(row.key); math.Abs(got-row.custom) > 1e-6 {
			t.Fatalf("%s = %v, want %v", row.key, got, row.custom)
		}
		resetLabel := "Reset " + row.name + " to default"
		scrollPlayback(resetLabel)
		if err := tt.Click(resetLabel); err != nil {
			t.Fatalf("click %q: %v", resetLabel, err)
		}
		tt.Frame()
		if got := cfg.Float(row.key); math.Abs(got-row.wantDef) > 1e-6 {
			t.Fatalf("%s after Default reset = %v, want %v", row.key, got, row.wantDef)
		}
	}

	// Verify stepping a seek interval via the NumberInput updates config and persists on disk.
	scrollPlayback("Left / Right Arrow")
	var numRect ui.Rect
	foundNum := false
	for _, info := range tt.AccessAll() {
		if info.Name == "Left / Right Arrow" && info.UnclippedBounds.X > 450 {
			numRect = info.UnclippedBounds
			foundNum = true
			break
		}
	}
	if !foundNum {
		t.Fatalf("NumberInput for Left / Right Arrow not found")
	}
	// Click the '+' stepper button at the right end of the NumberInput control.
	tt.ClickAt(ui.Point{X: numRect.X + numRect.W - 14, Y: numRect.Y + numRect.H/2})
	tt.Frame()
	if got := cfg.Float(config.KeySeekStepNormal); math.Abs(got-6) > 1e-6 {
		t.Fatalf("KeySeekStepNormal after '+' click = %v, want 6", got)
	}

	clickPlaybackSwitch("Seek by keyframes when available", config.KeySeekUseKeyframes)

	// Reload persisted store from disk and verify values survived.
	reloaded, err := config.OpenStore(storePath)
	if err != nil {
		t.Fatal(err)
	}
	if !reloaded.Bool(config.KeyResizeWindowOnceOnVideo) ||
		!reloaded.Bool(config.KeyCenterWindowOnStart) ||
		reloaded.Bool(config.KeySpeedAudioPitchCorrection) ||
		reloaded.Bool(config.KeyArrowHoldSpeedEnabled) ||
		reloaded.String(config.KeyOnPlaybackError) != config.PlaybackErrorSkip ||
		reloaded.String(config.KeyVideoRepeatMode) != config.RepeatPlaylist ||
		!reloaded.Bool(config.KeyVideoShuffle) ||
		reloaded.String(config.KeyAudioRepeatMode) != config.RepeatFile ||
		!reloaded.Bool(config.KeyAudioShuffle) ||
		!reloaded.Bool(config.KeyResumeAudioPosition) ||
		!reloaded.Bool(config.KeyAudioAutoLoadExternal) ||
		reloaded.Bool(config.KeyAutoRotateVideo) ||
		reloaded.Bool(config.KeyUseMediaTitle) ||
		!reloaded.Bool(config.KeyShowTimeMilliseconds) ||
		reloaded.Bool(config.KeyHideCursorDuringPlayback) ||
		!reloaded.Bool(config.KeyTrashFileOnFinish) ||
		!reloaded.Bool(config.KeyPauseWhileSeeking) ||
		math.Abs(reloaded.Float(config.KeySeekStepNormal)-6) > 1e-6 ||
		reloaded.Bool(config.KeySeekUseKeyframes) {
		t.Fatalf("one or more Playback preferences did not persist on reload")
	}

	assertReactiveClean(t, tt)
}

func TestPlaybackPageOmitsDeprecatedSeekPreviewRows(t *testing.T) {
	cfg, err := config.OpenStore("")
	if err != nil {
		t.Fatal(err)
	}
	w := New(SettingsDeps{Config: cfg})
	var inspectItems func([]*Item)
	inspectItems = func(items []*Item) {
		for _, item := range items {
			if slices.Contains(deprecatedSeekPreviewKeys, item.PrefKey) {
				t.Errorf("deprecated preview row %q remains on Playback", item.Title)
			}
			inspectItems(item.Children)
		}
	}
	for _, page := range w.Pages() {
		if page.ID != PagePlayback {
			continue
		}
		for _, section := range page.Sections {
			if section.ID == sectionID(PagePlayback, "Progress Bar & Preview") {
				t.Error("deprecated Progress Bar & Preview section remains on Playback")
			}
			inspectItems(section.Items)
		}
	}
}

func TestPlaybackPageLocalesAndAlignment(t *testing.T) {
	const tol float32 = 0.5
	cfg, err := config.OpenStore("")
	if err != nil {
		t.Fatal(err)
	}
	w := New(SettingsDeps{
		Config: cfg,
		Extras: &stubExtras{PlatformExtras: platform.NewPlatformExtras()},
	})
	w.SelectPage(PagePlayback)

	tt := ui.NewTester(w.View(), 960, 760)
	t.Cleanup(tt.Close)
	t.Cleanup(func() { tt.SetLocale("") })
	tt.SetTitleBar(ui.TitleBar{Height: 52, Left: 78, Bottom: 30, ControlsLeft: 20})

	// Live 4-locale switching on PagePlayback + localized search.
	locales := []struct {
		tag        string
		title      string
		secWindow  string
		secSeek    string
		searchTerm string
	}{
		{i18n.LangEnglish, "Playback", "Window & Speed", "Seek Intervals", "Seek Intervals"},
		{i18n.LangChineseSimplified, "播放", "窗口与速度", "定位时间设置", "定位时间设置"},
		{i18n.LangJapanese, "再生", "ウインドウと速度", "シーク間隔", "シーク間隔"},
		{i18n.LangKorean, "재생", "창 및 속도", "탐색 간격", "탐색 간격"},
	}

	wantContentLeft := settingsSidebarWidth + settingsContentPadX
	wantInnerRailLeft := wantContentLeft + settingsCardInnerRailX
	wantTitleX := wantContentLeft + settingsCardBorderWidth + settingsCardIconInset

	for _, tc := range locales {
		tt.SetLocale(tc.tag)
		w.SelectPage(PagePlayback)
		tt.Frame()

		if !tt.HasText(tc.title) || !tt.HasText(tc.secWindow) {
			t.Fatalf("locale %s: Playback page did not render %q / %q", tc.tag, tc.title, tc.secWindow)
		}

		// Verify 45 DIP inner rail and 48 DIP nested inset on Playback page.
		pt, ok := tt.Find("Settings Page Title")
		if !ok {
			t.Fatalf("locale %s: missing Settings Page Title", tc.tag)
		}
		assertDIPNear(t, tc.tag+".pageTitle.Left", pt.X, wantInnerRailLeft, 0.01)

		sh, ok := tt.Find(tc.secWindow)
		if !ok {
			t.Fatalf("locale %s: missing section header %q", tc.tag, tc.secWindow)
		}
		assertDIPNear(t, tc.tag+".secWindow.Left", sh.X, wantInnerRailLeft, 0.01)

		// Localized search finds Seek Intervals on PagePlayback.
		w.searchQuery.Set(tc.searchTerm)
		tt.Frame()
		if !tt.HasText(tc.secSeek) {
			t.Fatalf("locale %s: search %q did not match %q", tc.tag, tc.searchTerm, tc.secSeek)
		}
		w.searchQuery.Set("")
		tt.Frame()
	}

	// Verify nested alignment inside Repeat & Shuffle and Seek Intervals in English.
	tt.SetLocale(i18n.LangEnglish)
	w.SelectPage(PagePlayback)
	tt.Frame()
	if _, ok := scrollUntilVisible(tt, "Row Text Shuffle videos", 12); !ok {
		t.Fatal("Row Text Shuffle videos not found")
	}
	shuffleText, _ := tt.Find("Row Text Shuffle videos")
	assertDIPNear(t, "playback.nestedShuffle.Left", shuffleText.X, wantTitleX, 0.01)

	if _, ok := scrollUntilVisible(tt, "Row Text Left / Right Arrow", 24); !ok {
		t.Fatal("Row Text Left / Right Arrow not found")
	}
	seekText, _ := tt.Find("Row Text Left / Right Arrow")
	assertDIPNear(t, "playback.nestedSeekNormal.Left", seekText.X, wantTitleX, tol)

	assertReactiveClean(t, tt)
}

func TestPlaybackPageHeadlessPreviewDump(t *testing.T) {
	dumpDir := os.Getenv("BEEPLAYER_DUMP_PLAYBACK_PREVIEW_DIR")
	if dumpDir == "" {
		return
	}
	if err := os.MkdirAll(dumpDir, 0o755); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.OpenStore("")
	if err != nil {
		t.Fatal(err)
	}
	w := New(SettingsDeps{
		Config: cfg,
		Extras: &stubExtras{PlatformExtras: platform.NewPlatformExtras()},
	})

	for _, tc := range []struct {
		name  string
		theme config.Theme
	}{
		{"light", config.ThemeLight},
		{"dark", config.ThemeDark},
	} {
		if err := cfg.Set(config.KeyThemeMaterial, tc.theme); err != nil {
			t.Fatal(err)
		}
		w.pageScrolls[PagePlayback] = ui.NewScrollState()
		tt := ui.NewTester(w.View(), 920, 760)
		tt.SetScale(2)
		tt.SetTitleBar(ui.TitleBar{Height: 52, Left: 78, Bottom: 30, ControlsLeft: 20})
		tt.SetLocale(i18n.LangChineseSimplified)
		w.SelectPage(PagePlayback)
		tt.Frame()
		tt.Advance(250 * time.Millisecond)
		tt.Frame()

		snapshots := []struct {
			suffix string
			scroll float32
		}{
			{"top", 0},
			{"mid", 680},
			{"bottom", 1450},
		}
		for _, snap := range snapshots {
			if snap.scroll > 0 {
				tt.Scroll(ui.Point{X: 600, Y: 400}, 0, snap.scroll)
				tt.Frame()
				tt.Advance(200 * time.Millisecond)
				tt.Frame()
			}
			img := tt.Image()
			outPath := filepath.Join(dumpDir, "playback_zh_"+tc.name+"_"+snap.suffix+".png")
			f, err := os.Create(outPath)
			if err != nil {
				tt.Close()
				t.Fatal(err)
			}
			_ = png.Encode(f, img)
			_ = f.Close()
		}
		tt.SetLocale("")
		tt.Close()
	}
}
