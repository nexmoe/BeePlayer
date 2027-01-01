package settings

import (
	"bytes"
	"context"
	"errors"
	"image/png"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/extman"
	"github.com/nexmoe/BeePlayer/internal/library"
	"github.com/nexmoe/BeePlayer/internal/plugin"
	"github.com/nexmoe/BeePlayer/internal/sourceplugin"
	"github.com/nexmoe/BeePlayer/internal/sourceplugin/ytdlp"
	syncpkg "github.com/nexmoe/BeePlayer/internal/sync"
	"github.com/nexmoe/BeePlayer/internal/vfs"
)

func TestV2SettingsControlsSearchAndAlignment(t *testing.T) {
	const tol float32 = 0.5
	cfg, err := config.OpenStore("")
	if err != nil {
		t.Fatal(err)
	}
	w := New(SettingsDeps{Config: cfg})

	// All v0.2 preference keys must be indexed on their dedicated pages with zero duplicates.
	wantKeys := map[config.Key]string{
		config.KeyLibraryAutoScan:             PageLibrary,
		config.KeyTmdbMirrorURL:               PageLibrary,
		config.KeyTmdbImageMirrorURL:          PageLibrary,
		config.KeyScraperBangumiEnabled:       PageLibrary,
		config.KeyScraperTVmazeEnabled:        PageLibrary,
		config.KeyScraperITunesEnabled:        PageLibrary,
		config.KeyBangumiMirrorURL:            PageLibrary,
		config.KeySkipIntroMode:               PagePlayback,
		config.KeySkipOutroMode:               PagePlayback,
		config.KeyMediaServerMaxBitrateMbps:   PagePlayback,
		config.KeyDownloadDir:                 PageLibrary,
		config.KeyDownloadConcurrency:         PageLibrary,
		config.KeyDownloadSpeedLimitKB:        PageLibrary,
		config.KeyDownloadPauseDuringPlayback: PageLibrary,
		config.KeyDownloadDeleteOnWatched:     PageLibrary,
		config.KeyCloudSyncEnabled:            PageGeneral,
		config.KeyRenderMode:                  PageVideo,
		config.KeyShowHdrBadge:                PageVideo,
		config.KeyHdrScopesEnabled:            PageVideo,
		config.KeyHdrScopesMode:               PageVideo,
		config.KeyEnableToneMapping:           PageVideo,
		config.KeyToneMappingAlgorithm:        PageVideo,
		config.KeySubHdrPeak:                  PageSubtitles,
		config.KeyImageSubsHdrPeak:            PageSubtitles,
		config.KeyProtectBitmapSubPos:         PageSubtitles,
	}
	indexed := make(map[config.Key]string)
	for _, e := range w.searchIndex.Entries() {
		if e.PrefKey == "" {
			continue
		}
		if prev, dup := indexed[e.PrefKey]; dup {
			t.Fatalf("duplicate preference key %q on %q and %q", e.PrefKey, prev, e.PageID)
		}
		indexed[e.PrefKey] = e.PageID
	}
	for k, wantPage := range wantKeys {
		gotPage, ok := indexed[k]
		if !ok {
			t.Errorf("v0.2 key %q not indexed in Settings search", k)
		} else if gotPage != wantPage {
			t.Errorf("v0.2 key %q indexed on %q, want %q", k, gotPage, wantPage)
		}
	}

	tt := ui.NewTester(w.View(), 960, 760)
	t.Cleanup(tt.Close)
	tt.SetTitleBar(ui.TitleBar{Height: 52, Left: 78, Bottom: 30, ControlsLeft: 20})
	tt.Frame()

	wantContentLeft := settingsSidebarWidth + settingsContentPadX

	// 1. LibraryAutoScan belongs on the Library page.
	w.SelectPage(PageGeneral)
	tt.Frame()
	if tt.HasText("Auto-scan media library sources") {
		t.Fatal("Auto-scan media library sources should be on Library, not General")
	}

	// 2. Video page: Render Mode, Show HDR Badge, HDR Scopes + nested Analysis Mode,
	//    and Tone Mapping in its own card with collapsible 5 nested rows at 0px delta.
	w.SelectPage(PageVideo)
	tt.Frame()
	if _, ok := scrollUntilVisible(tt, "Render mode", 24); !ok {
		t.Fatal("Render mode not found on Video page")
	}
	clickSelectOption(t, tt, "Render mode", "Native Underlay")
	if got := config.RenderMode(cfg.Int(config.KeyRenderMode)); got != config.RenderModeNativeUnderlay {
		t.Fatalf("KeyRenderMode = %v, want NativeUnderlay", got)
	}

	if _, ok := scrollUntilVisible(tt, "Show HDR / Dolby Vision format badge", 10); !ok {
		t.Fatal("Show HDR / Dolby Vision format badge not found")
	}
	if err := tt.Click("Show HDR / Dolby Vision format badge"); err != nil {
		t.Fatalf("click Show HDR badge: %v", err)
	}
	tt.Frame()
	if cfg.Bool(config.KeyShowHdrBadge) {
		t.Fatal("expected KeyShowHdrBadge=false after toggle")
	}

	if _, ok := scrollUntilVisible(tt, "HDR real-time analysis scopes", 10); !ok {
		t.Fatal("HDR real-time analysis scopes not found")
	}
	scopesParent, ok := tt.Find("Row Text HDR real-time analysis scopes")
	if !ok {
		t.Fatal("Row Text HDR real-time analysis scopes not found")
	}
	scopesChild, ok := tt.Find("Row Text Analysis mode")
	if !ok {
		t.Fatal("Row Text Analysis mode not found")
	}
	scopesHL, ok := tt.Find("Hairline before Analysis mode")
	if !ok {
		t.Fatal("Hairline before Analysis mode not found")
	}
	assertDIPNear(t, "video.hdrScopesNestedText.Left", scopesChild.X, scopesParent.X, 0.01)
	assertDIPNear(t, "video.hdrScopesNestedHairline.Left", scopesHL.X, scopesParent.X, 0.01)

	if err := tt.Click("HDR real-time analysis scopes"); err != nil {
		t.Fatalf("click HDR real-time analysis scopes: %v", err)
	}
	tt.Frame()
	if !cfg.Bool(config.KeyHdrScopesEnabled) {
		t.Fatal("expected KeyHdrScopesEnabled=true")
	}
	clickSelectOption(t, tt, "Analysis mode", "Color Gamut")
	if got := cfg.String(config.KeyHdrScopesMode); got != "gamut" {
		t.Fatalf("KeyHdrScopesMode = %q, want gamut", got)
	}

	// Verify Tone Mapping card (CardBreak -> card 1) and its 5 collapsible nested rows.
	if _, ok := scrollUntilVisible(tt, "Enable tone mapping", 14); !ok {
		t.Fatal("Enable tone mapping not found on Video page")
	}
	tmCard, ok := tt.Find("Settings Card " + sectionID(PageVideo, "Color & HDR") + " 1")
	if !ok {
		t.Fatal("expected dedicated Kubai card for Tone Mapping via CardBreak()")
	}
	assertDIPNear(t, "video.toneMappingCard.Left", tmCard.X, wantContentLeft, tol)

	tmParent, ok := tt.Find("Row Text Enable tone mapping")
	if !ok {
		t.Fatal("Row Text Enable tone mapping not found")
	}
	tmAlgo, ok := tt.Find("Row Text Tone mapping algorithm")
	if !ok {
		t.Fatal("nested Row Text Tone mapping algorithm not found when Tone Mapping is enabled")
	}
	tmAlgoHL, ok := tt.Find("Hairline before Tone mapping algorithm")
	if !ok {
		t.Fatal("Hairline before Tone mapping algorithm not found")
	}
	assertDIPNear(t, "video.toneMappingNestedText.Left", tmAlgo.X, tmParent.X, 0.01)
	assertDIPNear(t, "video.toneMappingNestedHairline.Left", tmAlgoHL.X, tmParent.X, 0.01)

	// Toggle Tone Mapping OFF -> all 5 nested sub-options collapse tidily.
	if err := tt.Click("Enable tone mapping"); err != nil {
		t.Fatalf("click Enable tone mapping off: %v", err)
	}
	tt.Frame()
	if cfg.Bool(config.KeyEnableToneMapping) {
		t.Fatal("expected KeyEnableToneMapping=false after toggle")
	}
	if _, ok := tt.Find("Row Text Tone mapping algorithm"); ok {
		t.Fatal("expected tone mapping sub-options to collapse when KeyEnableToneMapping is off")
	}

	// Toggle Tone Mapping back ON -> nested rows reappear.
	if err := tt.Click("Enable tone mapping"); err != nil {
		t.Fatalf("click Enable tone mapping on: %v", err)
	}
	tt.Frame()
	if !cfg.Bool(config.KeyEnableToneMapping) {
		t.Fatal("expected KeyEnableToneMapping=true after second toggle")
	}
	if _, ok := tt.Find("Row Text Tone mapping algorithm"); !ok {
		t.Fatal("expected tone mapping sub-options to reappear when KeyEnableToneMapping is on")
	}

	// 3. Subtitles page: Text HDR Peak, Graphic HDR Peak, Protect Bitmap Subtitle Position grouped in one card.
	w.SelectPage(PageSubtitles)
	tt.Frame()
	if _, ok := scrollUntilVisible(tt, "Text subtitle HDR peak", 16); !ok {
		t.Fatal("Text subtitle HDR peak not found on Subtitles page")
	}
	if _, ok := scrollUntilVisible(tt, "Graphic subtitle HDR peak", 6); !ok {
		t.Fatal("Graphic subtitle HDR peak not found on Subtitles page")
	}
	if _, ok := scrollUntilVisible(tt, "Protect bitmap subtitle position", 6); !ok {
		t.Fatal("Protect bitmap subtitle position not found in HDR & Bitmap card on Subtitles page")
	}
	if err := tt.Click("Protect bitmap subtitle position"); err != nil {
		t.Fatalf("click Protect bitmap subtitle position: %v", err)
	}
	tt.Frame()
	if !cfg.Bool(config.KeyProtectBitmapSubPos) {
		t.Fatal("expected KeyProtectBitmapSubPos=true after toggle")
	}

	// 4. Library page: Built-in Zero-Key Scrapers card (CardBreak -> card 1) with
	//    Bangumi collapsible nested Mirror URL at 0px alignment delta + TVmaze & Apple TV toggles.
	w.SelectPage(PageLibrary)
	tt.Frame()
	if _, ok := scrollUntilVisible(tt, "Bangumi (Anime)", 16); !ok {
		t.Fatal("Bangumi (Anime) switch not found on Library page")
	}
	scraperCard, ok := tt.Find("Settings Card " + sectionID(PageLibrary, "Metadata Scraping") + " 1")
	if !ok {
		t.Fatal("expected dedicated Kubai card for Built-in Zero-Key Scrapers via CardBreak()")
	}
	assertDIPNear(t, "library.zeroKeyScrapersCard.Left", scraperCard.X, wantContentLeft, tol)

	bgmParent, ok := tt.Find("Row Text Bangumi (Anime)")
	if !ok {
		t.Fatal("Row Text Bangumi (Anime) not found")
	}
	bgmMirror, ok := tt.Find("Row Text Bangumi mirror URL")
	if !ok {
		t.Fatal("nested Row Text Bangumi mirror URL not found when Bangumi is enabled")
	}
	bgmHL, ok := tt.Find("Hairline before Bangumi mirror URL")
	if !ok {
		t.Fatal("Hairline before Bangumi mirror URL not found")
	}
	assertDIPNear(t, "library.bangumiNestedText.Left", bgmMirror.X, bgmParent.X, 0.01)
	assertDIPNear(t, "library.bangumiNestedHairline.Left", bgmHL.X, bgmParent.X, 0.01)

	// Toggle Bangumi OFF -> nested Bangumi mirror URL collapses cleanly.
	if err := tt.Click("Bangumi (Anime)"); err != nil {
		t.Fatalf("click Bangumi (Anime) off: %v", err)
	}
	tt.Frame()
	if cfg.Bool(config.KeyScraperBangumiEnabled) {
		t.Fatal("expected KeyScraperBangumiEnabled=false after toggle")
	}
	if _, ok := tt.Find("Row Text Bangumi mirror URL"); ok {
		t.Fatal("expected Bangumi mirror URL to collapse when Bangumi is disabled")
	}

	// Toggle Bangumi back ON -> nested Bangumi mirror URL reappears at exact 0px delta.
	if err := tt.Click("Bangumi (Anime)"); err != nil {
		t.Fatalf("click Bangumi (Anime) on: %v", err)
	}
	tt.Frame()
	if !cfg.Bool(config.KeyScraperBangumiEnabled) {
		t.Fatal("expected KeyScraperBangumiEnabled=true after second toggle")
	}
	bgmMirrorAgain, ok := tt.Find("Row Text Bangumi mirror URL")
	if !ok {
		t.Fatal("expected Bangumi mirror URL to reappear when Bangumi is enabled")
	}
	assertDIPNear(t, "library.bangumiNestedTextReopen.Left", bgmMirrorAgain.X, bgmParent.X, 0.01)

	if _, ok := scrollUntilVisible(tt, "TVmaze (TV Series)", 10); !ok {
		t.Fatal("TVmaze (TV Series) not found on Library page")
	}
	if err := tt.Click("TVmaze (TV Series)"); err != nil {
		t.Fatalf("click TVmaze (TV Series): %v", err)
	}
	tt.Frame()
	if cfg.Bool(config.KeyScraperTVmazeEnabled) {
		t.Fatal("expected KeyScraperTVmazeEnabled=false after toggle")
	}
	if _, ok := scrollUntilVisible(tt, "Apple TV / iTunes (Movies)", 10); !ok {
		t.Fatal("Apple TV / iTunes (Movies) not found on Library page")
	}
	if err := tt.Click("Apple TV / iTunes (Movies)"); err != nil {
		t.Fatalf("click Apple TV / iTunes (Movies): %v", err)
	}
	tt.Frame()
	if cfg.Bool(config.KeyScraperITunesEnabled) {
		t.Fatal("expected KeyScraperITunesEnabled=false after toggle")
	}

	// 5. Playback page: Intro & Media Servers section (Skip intro, Skip credits, Media server bitrate).
	w.SelectPage(PagePlayback)
	tt.Frame()
	if _, ok := scrollUntilVisible(tt, "Skip intro", 36); !ok {
		t.Fatal("Skip intro selector not found on Playback page")
	}
	clickSelectOption(t, tt, "Skip intro", "Auto Skip")
	if got := cfg.String(config.KeySkipIntroMode); got != "auto" {
		t.Fatalf("KeySkipIntroMode = %q, want auto", got)
	}
	clickSelectOption(t, tt, "Skip intro", "Off")
	if got := cfg.String(config.KeySkipIntroMode); got != "off" {
		t.Fatalf("KeySkipIntroMode = %q, want off", got)
	}

	if _, ok := scrollUntilVisible(tt, "Skip credits / outro", 10); !ok {
		t.Fatal("Skip credits / outro selector not found on Playback page")
	}
	clickSelectOption(t, tt, "Skip credits / outro", "Auto Skip")
	if got := cfg.String(config.KeySkipOutroMode); got != "auto" {
		t.Fatalf("KeySkipOutroMode = %q, want auto", got)
	}

	if _, ok := scrollUntilVisible(tt, "Media server streaming quality", 10); !ok {
		t.Fatal("Media server streaming quality selector not found on Playback page")
	}
	clickSelectOption(t, tt, "Media server streaming quality", "10 Mbps")
	if got := cfg.Int(config.KeyMediaServerMaxBitrateMbps); got != 10 {
		t.Fatalf("KeyMediaServerMaxBitrateMbps = %d, want 10", got)
	}
	clickSelectOption(t, tt, "Media server streaming quality", "Original (Direct Play)")
	if got := cfg.Int(config.KeyMediaServerMaxBitrateMbps); got != 0 {
		t.Fatalf("KeyMediaServerMaxBitrateMbps = %d, want 0", got)
	}

	assertReactiveClean(t, tt)
}

func TestV2Wave2SettingsPreviewPNG(t *testing.T) {
	outDir := os.Getenv("BEEPLAYER_DUMP_WAVE2_PREVIEW_DIR")
	if outDir == "" {
		t.Skip("set BEEPLAYER_DUMP_WAVE2_PREVIEW_DIR to render Settings Wave 2 PNG previews")
	}
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		t.Fatal(err)
	}

	cfg, err := config.OpenStore("")
	if err != nil {
		t.Fatal(err)
	}
	_ = cfg.Set(config.KeyThemeMaterial, config.ThemeDark)
	secrets := config.NewMemorySecretsStore()
	_ = secrets.Set(config.TMDBAPIKeySecret, []byte("demo-tmdb-key"))

	w := New(SettingsDeps{Config: cfg, Secrets: secrets})
	tt := ui.NewTester(w.View(), 980, 860)
	t.Cleanup(tt.Close)
	tt.SetTitleBar(ui.TitleBar{Height: 52, Left: 78, Bottom: 30, ControlsLeft: 20})

	savePNG := func(name string) {
		t.Helper()
		f, err := os.Create(filepath.Join(outDir, name))
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		if err := png.Encode(f, tt.Image()); err != nil {
			t.Fatal(err)
		}
	}

	w.SelectPage(PageLibrary)
	tt.Frame()
	if _, ok := scrollUntilVisible(tt, "Scrape Pending", 16); !ok {
		t.Fatal("Scrape Pending not visible on Library preview")
	}
	tt.Frame()
	savePNG("settings-library-scrapers.png")

	w.SelectPage(PagePlayback)
	tt.Frame()
	if _, ok := scrollUntilVisible(tt, "Media server streaming quality", 36); !ok {
		t.Fatal("Media server streaming quality not visible on Playback preview")
	}
	tt.Frame()
	savePNG("settings-playback-mediaservers.png")
}

func TestV2LibraryPageOverviewTMDBAndArtworkCache(t *testing.T) {
	storePath := filepath.Join(t.TempDir(), "prefs.json")
	cfg, err := config.OpenStore(storePath)
	if err != nil {
		t.Fatal(err)
	}
	secrets := config.NewMemorySecretsStore()

	db, err := library.Open(t.Context(), filepath.Join(t.TempDir(), "library.sqlite"), library.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := db.PutSource(t.Context(), library.Source{ID: "src-1", Name: "NAS Movies", Kind: "local", Endpoint: t.TempDir(), ScanEnabled: true}); err != nil {
		t.Fatal(err)
	}
	if err := db.PutMediaItem(t.Context(), library.MediaItem{ID: "m1", Kind: "movie", Title: "Dune"}); err != nil {
		t.Fatal(err)
	}
	if err := db.PutMediaItem(t.Context(), library.MediaItem{ID: "s1", Kind: "series", Title: "Severance"}); err != nil {
		t.Fatal(err)
	}

	artDir := filepath.Join(t.TempDir(), "artwork")
	artCache, err := library.OpenArtworkCache(library.ArtworkOptions{Directory: artDir})
	if err != nil {
		t.Fatal(err)
	}
	sampleFile := filepath.Join(artDir, string(library.ArtworkOriginal), strings.Repeat("a", 64))
	if err := os.WriteFile(sampleFile, bytes.Repeat([]byte("x"), 256*1024), 0o600); err != nil {
		t.Fatal(err)
	}

	// Setup an enabled JS scraper plugin to verify active scraper summary row.
	plugDir := t.TempDir()
	scraperRoot := filepath.Join(plugDir, "bangumi.beeplugin")
	if err := os.MkdirAll(scraperRoot, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(plugDir, ".enabled.json"), []byte(`{"io.test.bangumi":true}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(scraperRoot, "Info.json"), []byte(`{
		"name":"Bangumi Scraper","identifier":"io.test.bangumi","version":"1.0.0",
		"author":{"name":"Tests"},"entry":"main.js","beeplayerApiVersion":1,
		"permissions":["beeplayer-scraper"]
	}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(scraperRoot, "main.js"), []byte(`// noop`), 0o600); err != nil {
		t.Fatal(err)
	}
	plugMgr, err := plugin.NewManager(plugDir, plugin.InstanceOptions{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = plugMgr.Close() })

	var tmdbReloads atomic.Int32
	var openedSources atomic.Int32
	var scanCalls atomic.Int32
	var scrapeCalls atomic.Int32
	var scrapeErr atomic.Pointer[error]
	w := New(SettingsDeps{
		Config:               cfg,
		Secrets:              secrets,
		Library:              &library.Service{DB: db, Artwork: artCache},
		Plugins:              plugMgr,
		OnTMDBKeyChanged:     func() { tmdbReloads.Add(1) },
		OnOpenWelcomeSources: func() { openedSources.Add(1) },
		OnScanLibraryNow: func(context.Context) error {
			scanCalls.Add(1)
			return nil
		},
		OnScrapePendingNow: func(context.Context) error {
			scrapeCalls.Add(1)
			if p := scrapeErr.Load(); p != nil {
				return *p
			}
			return nil
		},
	})
	w.SelectPage(PageLibrary)

	tt := ui.NewTester(w.View(), 960, 760)
	t.Cleanup(tt.Close)
	tt.Frame()

	// 1. Live Library Overview counts + Manage Sources + Scan All Now + Auto-scan toggle.
	for _, want := range []string{"1 source", "1 movie", "1 TV show", "Manage Sources…", "Scan All Now"} {
		if !tt.HasText(want) {
			t.Fatalf("Library page missing overview text %q, texts=%v", want, tt.Texts())
		}
	}
	if err := tt.Click("Manage Sources…"); err != nil {
		t.Fatalf("click Manage Sources…: %v", err)
	}
	if openedSources.Load() != 1 {
		t.Fatalf("OnOpenWelcomeSources calls = %d, want 1", openedSources.Load())
	}
	if err := tt.Click("Scan All Now"); err != nil {
		t.Fatalf("click Scan All Now: %v", err)
	}
	tt.Frame()
	if scanCalls.Load() != 1 {
		t.Fatalf("OnScanLibraryNow calls = %d, want 1", scanCalls.Load())
	}
	if !strings.Contains(w.Library().scanStatus.Peek(), "Library scan completed at") {
		t.Fatalf("unexpected scan status: %q", w.Library().scanStatus.Peek())
	}
	if err := tt.Click("Auto-scan media library sources"); err != nil {
		t.Fatalf("click Auto-scan media library sources: %v", err)
	}
	tt.Frame()
	if !cfg.Bool(config.KeyLibraryAutoScan) {
		t.Fatal("expected KeyLibraryAutoScan=true after toggle")
	}

	// 2. Metadata Scraping: TMDB API key strictly stored in SecretsStore (never prefs.json) + active JS scraper plugin readout.
	if _, ok := scrollUntilVisible(tt, "TMDB API key", 12); !ok {
		t.Fatal("TMDB API key row not found on Library page")
	}
	if err := tt.Click("TMDB API key"); err != nil {
		t.Fatalf("open TMDB API key modal: %v", err)
	}
	tt.Frame()
	tt.Advance(250 * time.Millisecond)
	tt.Frame()
	if err := tt.Click("TMDB API key Input"); err != nil {
		t.Fatalf("focus TMDB API key input: %v", err)
	}
	tt.Type("secret-tmdb-token-123")
	tt.Frame()
	if err := tt.Click("Save TMDB API Key"); err != nil {
		t.Fatalf("click Save TMDB API Key: %v", err)
	}
	tt.Frame()
	gotSecret, err := secrets.Get(config.TMDBAPIKeySecret)
	if err != nil || string(gotSecret) != "secret-tmdb-token-123" {
		t.Fatalf("Secrets.Get(%q) = %q, err=%v", config.TMDBAPIKeySecret, string(gotSecret), err)
	}
	if tmdbReloads.Load() != 1 {
		t.Fatalf("OnTMDBKeyChanged calls = %d, want 1", tmdbReloads.Load())
	}
	if rawPrefs, err := os.ReadFile(storePath); err == nil && strings.Contains(string(rawPrefs), "secret-tmdb-token-123") {
		t.Fatal("TMDB API key leaked into plaintext preferences file!")
	}
	if err := tt.Click("Clear TMDB API Key"); err != nil {
		t.Fatalf("click Clear TMDB API Key: %v", err)
	}
	tt.Frame()
	if _, err := secrets.Get(config.TMDBAPIKeySecret); !errors.Is(err, mygo.ErrSecretNotFound) {
		t.Fatalf("expected ErrSecretNotFound after Clear, got %v", err)
	}
	if err := tt.Click("Close"); err != nil {
		t.Fatalf("close TMDB API key modal: %v", err)
	}
	tt.Frame()

	if _, ok := scrollUntilVisible(tt, "TMDB image mirror URL", 10); !ok {
		t.Fatal("TMDB image mirror URL row not found on Library page")
	}
	if err := tt.Click("TMDB image mirror URL"); err != nil {
		t.Fatalf("open TMDB image mirror URL modal: %v", err)
	}
	tt.Frame()
	tt.Advance(250 * time.Millisecond)
	tt.Frame()
	if err := tt.Click("TMDB image mirror URL Input"); err != nil {
		t.Fatalf("focus TMDB image mirror URL input: %v", err)
	}
	tt.Type("https://img.mirror.example/t/p")
	tt.Frame()
	if err := tt.Click("Save"); err != nil {
		t.Fatalf("save TMDB image mirror URL: %v", err)
	}
	tt.Frame()
	if got := cfg.String(config.KeyTmdbImageMirrorURL); got != "https://img.mirror.example/t/p" {
		t.Fatalf("KeyTmdbImageMirrorURL = %q, want https://img.mirror.example/t/p", got)
	}

	if _, ok := scrollUntilVisible(tt, "Metadata scrapers", 10); !ok {
		t.Fatal("Metadata scrapers row not found on Library page")
	}
	if !tt.HasText("Bangumi Scraper") || !tt.HasText("+1 scraper plugin") {
		t.Fatalf("expected active scraper plugin summary on Library page, texts=%v", tt.Texts())
	}

	// Scrape Pending action: success feedback and friendly ErrNoScrapers notice.
	if _, ok := scrollUntilVisible(tt, "Scrape Pending", 10); !ok {
		t.Fatal("Scrape Pending button not found on Library page")
	}
	if err := tt.Click("Scrape Pending"); err != nil {
		t.Fatalf("click Scrape Pending: %v", err)
	}
	tt.Frame()
	if scrapeCalls.Load() != 1 {
		t.Fatalf("OnScrapePendingNow calls = %d, want 1", scrapeCalls.Load())
	}
	if !strings.Contains(w.Library().scrapeStatus.Peek(), "Metadata scrape completed at") {
		t.Fatalf("unexpected scrape status: %q", w.Library().scrapeStatus.Peek())
	}

	noScrapersErr := library.ErrNoScrapers
	scrapeErr.Store(&noScrapersErr)
	if err := tt.Click("Scrape Pending"); err != nil {
		t.Fatalf("click Scrape Pending (no scrapers): %v", err)
	}
	tt.Frame()
	if !w.Library().scrapeIsErr.Peek() || !strings.Contains(w.Library().scrapeStatus.Peek(), "No metadata scrapers configured") {
		t.Fatalf("expected friendly no-scrapers notice, got err=%v status=%q", w.Library().scrapeIsErr.Peek(), w.Library().scrapeStatus.Peek())
	}

	// Verify Media & Sync no longer renders Artwork Cache (relocated to Storage).
	if tt.HasText("Clear Artwork Cache") {
		t.Fatal("Library page should no longer contain Clear Artwork Cache")
	}

	// 3. Artwork & Poster Cache now lives on Storage: badge shows non-zero MB and clears cleanly.
	w.SelectPage(PageStorage)
	tt.Frame()
	if _, ok := scrollUntilVisible(tt, "Clear Artwork Cache", 14); !ok {
		t.Fatal("Clear Artwork Cache button not found on Storage page")
	}
	if got := w.utilitiesState.artworkCacheMB.Peek(); got == "0.00 MB" {
		t.Fatalf("expected non-zero artwork cache size before clear, got %q", got)
	}
	if err := tt.Click("Clear Artwork Cache"); err != nil {
		t.Fatalf("click Clear Artwork Cache: %v", err)
	}
	tt.Frame()
	if _, err := os.Stat(sampleFile); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("expected artwork cache file removed, stat err = %v", err)
	}
	if got := w.utilitiesState.artworkCacheMB.Peek(); got != "0.00 MB" {
		t.Fatalf("expected artwork cache 0.00 MB after clear, got %q", got)
	}

	assertReactiveClean(t, tt)
}

func TestV2DownloadsPageSettingsAndStorageCleanliness(t *testing.T) {
	storePath := filepath.Join(t.TempDir(), "prefs.json")
	cfg, err := config.OpenStore(storePath)
	if err != nil {
		t.Fatal(err)
	}
	w := New(SettingsDeps{Config: cfg})

	tt := ui.NewTester(w.View(), 960, 760)
	t.Cleanup(tt.Close)

	// Storage must not contain Offline Downloads, while hosting consolidated Caches (Artwork & Streaming).
	w.SelectPage(PageStorage)
	tt.Frame()
	if tt.HasText("Offline Downloads") || tt.HasText("Download directory") {
		t.Fatal("Storage page should not contain Offline Downloads")
	}
	if !tt.HasText("Artwork & poster cache") || !tt.HasText("Streaming Playback Cache") {
		t.Fatal("Storage page should host Artwork & poster cache and Streaming Playback Cache")
	}

	// Unified Media & Sync page hosts all 5 Offline Download settings cleanly (and PageDownloads redirects to it).
	w.SelectPage(PageDownloads)
	tt.Frame()
	if got := w.selectedPage.Peek(); got != PageLibrary {
		t.Fatalf("SelectPage(PageDownloads) selectedPage = %q, want %q", got, PageLibrary)
	}
	for _, title := range []string{
		"Offline Downloads",
		"Download directory",
		"Concurrent downloads",
		"Download speed limit",
		"Pause downloads during playback",
		"Delete offline copy when watched",
	} {
		if _, ok := scrollUntilVisible(tt, title, 36); !ok {
			t.Fatalf("Media & Sync page missing %q", title)
		}
	}

	if err := tt.Click("Delete offline copy when watched"); err != nil {
		t.Fatalf("click Delete offline copy when watched: %v", err)
	}
	tt.Frame()
	if !cfg.Bool(config.KeyDownloadDeleteOnWatched) {
		t.Fatal("expected KeyDownloadDeleteOnWatched=true")
	}

	assertReactiveClean(t, tt)
}

func TestV2CloudSyncPageAndNetworkCleanliness(t *testing.T) {
	storePath := filepath.Join(t.TempDir(), "prefs.json")
	cfg, err := config.OpenStore(storePath)
	if err != nil {
		t.Fatal(err)
	}

	syncRoot := t.TempDir()
	if err := os.MkdirAll(filepath.Join(syncRoot, "beeplayer-sync"), 0o700); err != nil {
		t.Fatal(err)
	}
	localSrc, err := vfs.NewLocal("nas-local", syncRoot)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = localSrc.Close() })

	var reg vfs.Registry
	db, err := library.Open(t.Context(), filepath.Join(t.TempDir(), "library.sqlite"), library.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	cloudSvc := syncpkg.NewService(db, &reg, "0123456789abcdef0123456789abcdef")

	var openedSources atomic.Int32
	w := New(SettingsDeps{
		Config:               cfg,
		VFSRegistry:          &reg,
		Library:              &library.Service{DB: db},
		CloudSync:            cloudSvc,
		OnOpenWelcomeSources: func() { openedSources.Add(1) },
	})

	tt := ui.NewTester(w.View(), 960, 760)
	t.Cleanup(tt.Close)

	// Network section moved to Advanced (PageNetwork redirects to PageAdvanced), keeping LAN proxy bypass without TMDB or Cloud Sync.
	w.SelectPage(PageNetwork)
	tt.Frame()
	if got := w.selectedPage.Peek(); got != PageAdvanced {
		t.Fatalf("SelectPage(PageNetwork) selectedPage = %q, want %q", got, PageAdvanced)
	}
	if _, ok := scrollUntilVisible(tt, "Local network direct connection", 24); !ok {
		t.Fatal("LAN proxy bypass informational row not found on Advanced page")
	}
	if tt.HasText("TMDB API key") || tt.HasText("Enable cloud sync") {
		t.Fatal("Advanced page should not contain TMDB or Cloud Sync settings")
	}

	// Sync v2 lives on General (PageGeneral), and PageSync redirects cleanly to PageGeneral's Cloud Sync section.
	w.SelectPage(PageSync)
	tt.Frame()
	if got := w.selectedPage.Peek(); got != PageGeneral {
		t.Fatalf("SelectPage(PageSync) selectedPage = %q, want %q", got, PageGeneral)
	}
	if got := w.selectedSec.Peek(); got != sectionID(PageGeneral, "Cloud Sync") {
		t.Fatalf("SelectPage(PageSync) selectedSec = %q, want %q", got, sectionID(PageGeneral, "Cloud Sync"))
	}
	// Legacy BYOS target source picker and snapshot path must be completely removed.
	if tt.HasText("Target sync source") || tt.HasText("Snapshot path") {
		t.Fatal("legacy BYOS source-picker / snapshot-path controls should be removed in Sync v2")
	}
	if _, ok := tt.Find("Cloud Sync Empty Sources Hint"); ok {
		t.Fatal("legacy Cloud Sync Empty Sources Hint should be removed in Sync v2")
	}
	for _, want := range []string{
		"Cloud Sync",
		"iCloud Cloud Sync",
		"Synced Devices",
		"Local Encrypted Backup (.beebackup)",
	} {
		if _, ok := scrollUntilVisible(tt, want, 48); !ok {
			t.Fatalf("Sync v2 UI missing %q", want)
		}
	}
	for _, removed := range []string{
		"Watch Progress & Favorites",
		"Media Sources & Scraped Index",
		"General Settings & Shortcuts",
		"Plugin Manifest & Review Markers",
		"Encrypted Credentials Vault",
		"End-to-End Encryption (E2EE)",
		"Set Up Encryption",
	} {
		if tt.HasText(removed) {
			t.Fatalf("Sync v2 UI should not render removed control %q", removed)
		}
	}
	if got := w.Search("iCloud Cloud Sync"); len(got) == 0 || got[0].PageID != PageGeneral {
		t.Fatalf("expected Sync v2 search hit on PageGeneral, got %+v", got)
	}

	assertReactiveClean(t, tt)
}

func TestPlaybackPluginStore(t *testing.T) {
	for _, item := range []struct {
		id, name string
		category int
	}{
		{extman.YTDLP, "yt-dlp Resolver", storeCategorySource},
		{extman.HDRScopes, "HDR Analysis Scopes", storeCategoryPlayback},
	} {
		t.Run("user installs and removes "+item.name+" from the official store", func(t *testing.T) {
			// Given a fresh profile with the normal plugin store and no extension downloader.
			mgr, err := plugin.NewManager(t.TempDir(), plugin.InstanceOptions{})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = mgr.Close() })
			cfg, _ := config.OpenStore("")
			w := New(SettingsDeps{Config: cfg, Plugins: mgr, PluginStore: sourceplugin.Store()})
			t.Cleanup(w.Close)
			w.SelectPage(PagePlugin)
			tt := ui.NewTester(w.View(), 1100, 1100)
			t.Cleanup(tt.Close)
			tt.Frame()
			if tt.HasText("On-Demand Extensions") || tt.HasText("Check Updates") {
				t.Fatal("the store still offers separate extension management")
			}
			// When searching the official catalog and installing the matching plugin.
			w.Plugins().storeCategory.Set(item.category)
			w.Plugins().storeFilter.Set(1)
			w.Plugins().storeQuery.Set(item.name)
			tt.Frame()
			if _, ok := tt.Find("Store Card " + item.id); !ok {
				t.Fatalf("missing official plugin %s", item.name)
			}
			openInstalledPluginDetails(t, tt, item.name)
			if err := tt.Click("Install " + item.name); err != nil {
				t.Fatal(err)
			}
			waitForInstalled := func(present bool) {
				t.Helper()
				deadline := time.Now().Add(3 * time.Second)
				for time.Now().Before(deadline) {
					tt.Frame()
					if (mgr.Plugin(item.id) != nil) == present && !w.Plugins().installingIDs.Peek()[item.id] {
						return
					}
				}
				t.Fatalf("expected installed=%t for %s, page shows %v", present, item.id, tt.Texts())
			}
			waitForInstalled(true)
			w.ClosePluginDialog()
			w.Plugins().storeCategory.Set(storeTabInstalled)
			tt.Frame()
			if _, ok := tt.Find("Installed Card " + item.id); !ok {
				t.Fatalf("missing installed card %s on Installed tab, texts=%v", item.id, tt.Texts())
			}
			// Then the standard installed card offers reload and uninstall, and removal restores Install.
			openInstalledPluginDetails(t, tt, "Installed Card "+item.id)
			if _, ok := tt.Find("Reload " + item.name); !ok {
				t.Fatal("missing standard plugin actions")
			}
			if err := tt.Click("Uninstall " + item.name); err != nil {
				t.Fatal(err)
			}
			waitForInstalled(false)
			w.Plugins().storeCategory.Set(item.category)
			tt.Frame()
			if _, ok := tt.Find("Store Card " + item.id); !ok || mgr.Plugin(item.id) != nil {
				t.Fatal("uninstalled plugin did not return to the catalog")
			}
			assertReactiveClean(t, tt)
		})
	}
}

func TestV2LibraryTMDBKeyTest(t *testing.T) {
	cfg, err := config.OpenStore(filepath.Join(t.TempDir(), "prefs.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := cfg.Set(config.KeyTmdbMirrorURL, "https://tmdb-mirror.example/3"); err != nil {
		t.Fatal(err)
	}
	secrets := config.NewMemorySecretsStore()

	var testCalls atomic.Int32
	var gotKey, gotMirror string
	var testRes library.TMDBTestResult
	var testErr error

	w := New(SettingsDeps{
		Config:  cfg,
		Secrets: secrets,
		OnTestTMDBKey: func(_ context.Context, rawKey, mirrorURL string) (library.TMDBTestResult, error) {
			testCalls.Add(1)
			gotKey = rawKey
			gotMirror = mirrorURL
			return testRes, testErr
		},
	})
	w.SelectPage(PageLibrary)

	tt := ui.NewTester(w.View(), 960, 760)
	t.Cleanup(tt.Close)
	tt.Frame()

	if _, ok := scrollUntilVisible(tt, "TMDB API key", 12); !ok {
		t.Fatal("TMDB API key row not found on Library page")
	}
	if err := tt.Click("TMDB API key"); err != nil {
		t.Fatalf("open TMDB API key modal: %v", err)
	}
	tt.Frame()
	tt.Advance(250 * time.Millisecond)
	tt.Frame()
	if _, ok := tt.Find("Test"); !ok {
		t.Fatal("Test button not found in TMDB API key modal")
	}

	// 1. Clicking "Test" with an empty key shows empty-key warning without calling OnTestTMDBKey.
	if err := tt.Click("Test"); err != nil {
		t.Fatalf("click Test (empty): %v", err)
	}
	tt.Frame()
	if testCalls.Load() != 0 {
		t.Fatalf("OnTestTMDBKey calls = %d, want 0 for empty key", testCalls.Load())
	}
	if !w.Library().tmdbIsErr.Peek() {
		t.Fatal("expected tmdbIsErr=true for empty key")
	}
	if !strings.Contains(w.Library().tmdbStatus.Peek(), "Enter a TMDB API key") {
		t.Fatalf("unexpected empty-key status: %q", w.Library().tmdbStatus.Peek())
	}

	// 2. Clicking "Test" with a typed key invokes OnTestTMDBKey with typed key + mirror URL and shows green success status.
	testRes = library.TMDBTestResult{AuthKind: "v4", Latency: 42 * time.Millisecond}
	testErr = nil
	if err := tt.Click("TMDB API key Input"); err != nil {
		t.Fatalf("focus TMDB API key input: %v", err)
	}
	tt.Type("eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiJ0ZXN0In0.sig")
	tt.Frame()
	if err := tt.Click("Test"); err != nil {
		t.Fatalf("click Test (valid): %v", err)
	}
	tt.Frame()
	if testCalls.Load() != 1 {
		t.Fatalf("OnTestTMDBKey calls = %d, want 1", testCalls.Load())
	}
	if gotKey != "eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiJ0ZXN0In0.sig" {
		t.Fatalf("OnTestTMDBKey key = %q, want typed key", gotKey)
	}
	if gotMirror != "https://tmdb-mirror.example/3" {
		t.Fatalf("OnTestTMDBKey mirror = %q, want https://tmdb-mirror.example/3", gotMirror)
	}
	if w.Library().tmdbIsErr.Peek() {
		t.Fatalf("expected tmdbIsErr=false on success, status=%q", w.Library().tmdbStatus.Peek())
	}
	status := w.Library().tmdbStatus.Peek()
	if !strings.Contains(status, "v4 Token") || !strings.Contains(status, "42 ms") {
		t.Fatalf("unexpected success status: %q", status)
	}

	// 3. Clicking "Test" when OnTestTMDBKey returns ErrTMDBUnauthorized displays 401 unauthorized error status.
	testRes = library.TMDBTestResult{}
	testErr = library.ErrTMDBUnauthorized
	if err := tt.Click("Test"); err != nil {
		t.Fatalf("click Test (401): %v", err)
	}
	tt.Frame()
	if testCalls.Load() != 2 {
		t.Fatalf("OnTestTMDBKey calls = %d, want 2", testCalls.Load())
	}
	if !w.Library().tmdbIsErr.Peek() {
		t.Fatal("expected tmdbIsErr=true on 401 unauthorized")
	}
	if !strings.Contains(w.Library().tmdbStatus.Peek(), "HTTP 401") {
		t.Fatalf("unexpected unauthorized status: %q", w.Library().tmdbStatus.Peek())
	}

	assertReactiveClean(t, tt)
}

func TestMergedControlsAndShortcutsTabsAndSearch(t *testing.T) {
	cfg, err := config.OpenStore("")
	if err != nil {
		t.Fatal(err)
	}
	w := New(SettingsDeps{Config: cfg})
	tt := ui.NewTester(w.View(), 960, 760)
	t.Cleanup(tt.Close)
	tt.Frame()

	// 1. Sidebar has ONE combined "Controls & Shortcuts" entry under Playback, no separate Key Bindings row or orphan Controls group.
	if _, ok := tt.Find("Sidebar Group Label Controls"); ok {
		t.Fatal("orphan Controls sidebar group should not exist")
	}
	var foundMerged, foundSeparateKB bool
	for _, info := range tt.AccessAll() {
		if info.Role == ui.RoleButton && info.UnclippedBounds.X < 224 {
			if info.Name == "Controls & Shortcuts" {
				foundMerged = true
			}
			if info.Name == "Key Bindings" || info.Name == "Control" {
				foundSeparateKB = true
			}
		}
	}
	if !foundMerged {
		t.Fatal("expected merged Controls & Shortcuts button in sidebar")
	}
	if foundSeparateKB {
		t.Fatal("did not expect separate Control or Key Bindings button in sidebar")
	}

	// 2. Navigate to Controls & Shortcuts -> renders BOTH Mouse/Trackpad and Key Bindings sections together on one scroll page with no tab switcher.
	w.SelectPage(PageControl)
	tt.Frame()
	if _, ok := tt.Find("Controls Tab Switcher"); ok {
		t.Fatal("Controls & Shortcuts page should not render a segmented tab switcher")
	}
	if !tt.HasText("Trackpad") || !tt.HasText("Pinch gesture") {
		t.Fatalf("expected Mouse & Trackpad content on unified Controls & Shortcuts page, texts=%v", tt.Texts())
	}
	if !tt.HasText("System Media Keys") || !tt.HasText("Profiles & Shortcuts") {
		t.Fatalf("expected Key Bindings sections directly on unified Controls & Shortcuts page, texts=%v", tt.Texts())
	}

	// 3. Backwards-compatible SelectPage(PageKeyBindings) lands on PageControl and targets the Key Bindings section.
	w.SelectPage(PageGeneral)
	w.SelectPage(PageKeyBindings)
	tt.Frame()
	if got := w.selectedPage.Peek(); got != PageControl {
		t.Fatalf("SelectPage(PageKeyBindings) selectedPage = %q, want %q", got, PageControl)
	}
	if !tt.HasText("Profiles & Shortcuts") {
		t.Fatal("expected Key Bindings editor rendered after SelectPage(PageKeyBindings)")
	}

	// 4. Global search routes both mouse/trackpad hits and keybinding hits to PageControl cleanly.
	w.searchQuery.Set("pinch")
	tt.Frame()
	if err := tt.Click("Pinch gesture — Controls & Shortcuts"); err != nil {
		t.Fatalf("click Pinch gesture search result: %v", err)
	}
	tt.Frame()
	if w.selectedPage.Peek() != PageControl {
		t.Fatalf("pinch search hit landed on page=%q, want control", w.selectedPage.Peek())
	}

	w.searchQuery.Set("media keys")
	tt.Frame()
	if err := tt.Click("Use system media keys — Controls & Shortcuts"); err != nil {
		t.Fatalf("click Use system media keys search result: %v", err)
	}
	tt.Frame()
	if w.selectedPage.Peek() != PageControl {
		t.Fatalf("media keys search hit landed on page=%q, want control", w.selectedPage.Peek())
	}

	assertReactiveClean(t, tt)
}

func TestMergedMediaAndSyncPageRedirectsAndSearch(t *testing.T) {
	cfg, err := config.OpenStore("")
	if err != nil {
		t.Fatal(err)
	}
	w := New(SettingsDeps{Config: cfg})
	tt := ui.NewTester(w.View(), 960, 760)
	t.Cleanup(tt.Close)
	tt.Frame()

	// 1. Sidebar has ONE "Library" entry (no "Media & Sync" or separate Downloads/Cloud Sync items).
	if _, ok := tt.Find("Sidebar Group Label Media & Sync"); ok {
		t.Fatal("orphan Media & Sync sidebar group header should not exist")
	}
	var foundLibrary, foundUnexpected bool
	for _, info := range tt.AccessAll() {
		if info.Role == ui.RoleButton && info.UnclippedBounds.X < 224 {
			switch info.Name {
			case "Library":
				foundLibrary = true
			case "Media & Sync", "Downloads", "Cloud Sync":
				foundUnexpected = true
			}
		}
	}
	if !foundLibrary {
		t.Fatal("expected Library button in sidebar")
	}
	if foundUnexpected {
		t.Fatal("did not expect Media & Sync, Downloads, or Cloud Sync buttons in sidebar")
	}

	// 2. Navigate to Library -> renders Library and Offline Downloads (Cloud Sync moved to General).
	w.SelectPage(PageLibrary)
	tt.Frame()
	for _, want := range []string{
		"Scanning & Sources",
		"Metadata Scraping",
		"Offline Downloads",
	} {
		if !tt.HasText(want) {
			t.Fatalf("Library page missing section %q", want)
		}
	}
	if tt.HasText("Cloud Sync") {
		t.Fatal("Library page should not contain Cloud Sync (relocated to General)")
	}
	if tt.HasText("Artwork & Poster Cache") {
		t.Fatal("Library page should not contain Artwork & Poster Cache (relocated to Storage)")
	}

	// Verify hidden status banners do NOT create phantom double gaps between adjacent sections.
	metaCard, okMeta := tt.Find("Settings Card " + sectionID(PageLibrary, "Metadata Scraping") + " 2")
	dlCard, okDL := tt.Find("Settings Card " + sectionID(PageLibrary, "Offline Downloads") + " 0")
	_, okDL2 := tt.Find("Settings Card " + sectionID(PageLibrary, "Offline Downloads") + " 1")
	if !okMeta || !okDL || !okDL2 {
		t.Fatalf("missing expected cards on Library page (meta=%v dl0=%v dl1=%v)", okMeta, okDL, okDL2)
	}
	// Normal section gap is settingsSectionGap (32 DIP) + ~14-18 DIP section title + settingsSectionTitleGap (12 DIP) (~60 DIP total).
	// A phantom empty Frameless section would inflate this by an extra +32 DIP (~92+ DIP).
	maxNormalGap := settingsSectionGap + settingsSectionTitleGap + 28
	metaToDL := dlCard.Y - (metaCard.Y + metaCard.H)
	if metaToDL > maxNormalGap {
		t.Errorf("gap from Metadata Scraping card to Offline Downloads card = %.1f DIP, want <= %.1f DIP (no phantom banner gap)", metaToDL, maxNormalGap)
	}

	// 3. Backwards-compatible SelectPage redirects target Library and General cleanly.
	w.SelectPage(PageGeneral)
	w.SelectPage(PageDownloads)
	tt.Frame()
	if got := w.selectedPage.Peek(); got != PageLibrary {
		t.Fatalf("SelectPage(PageDownloads) selectedPage = %q, want %q", got, PageLibrary)
	}
	if got := w.selectedSec.Peek(); got != sectionID(PageLibrary, "Offline Downloads") {
		t.Fatalf("SelectPage(PageDownloads) selectedSec = %q, want %q", got, sectionID(PageLibrary, "Offline Downloads"))
	}

	w.SelectPage(PageLibrary)
	w.SelectPage(PageSync)
	tt.Frame()
	if got := w.selectedPage.Peek(); got != PageGeneral {
		t.Fatalf("SelectPage(PageSync) selectedPage = %q, want %q", got, PageGeneral)
	}
	if got := w.selectedSec.Peek(); got != sectionID(PageGeneral, "Cloud Sync") {
		t.Fatalf("SelectPage(PageSync) selectedSec = %q, want %q", got, sectionID(PageGeneral, "Cloud Sync"))
	}

	w.SelectPage(PageLibrary)
	w.SelectPage("cloud-sync")
	tt.Frame()
	if got := w.selectedPage.Peek(); got != PageGeneral {
		t.Fatalf("SelectPage(\"cloud-sync\") selectedPage = %q, want %q", got, PageGeneral)
	}
	if got := w.selectedSec.Peek(); got != sectionID(PageGeneral, "Cloud Sync") {
		t.Fatalf("SelectPage(\"cloud-sync\") selectedSec = %q, want %q", got, sectionID(PageGeneral, "Cloud Sync"))
	}

	// 4. Global search routes library/download hits to PageLibrary ("Library") and sync hits to PageGeneral ("General").
	for _, tc := range []struct {
		query    string
		label    string
		wantPage string
	}{
		{"download directory", "Download directory — Library", PageLibrary},
		{"auto-scan media library", "Auto-scan media library sources — Library", PageLibrary},
		{"icloud cloud sync", "iCloud Cloud Sync — General", PageGeneral},
		{"beebackup", "Local Encrypted Backup (.beebackup) — General", PageGeneral},
	} {
		w.SelectPage(PageVideo)
		w.searchQuery.Set(tc.query)
		tt.Frame()
		if err := tt.Click(tc.label); err != nil {
			t.Fatalf("click search result %q: %v", tc.label, err)
		}
		tt.Frame()
		if got := w.selectedPage.Peek(); got != tc.wantPage {
			t.Fatalf("search %q landed on page=%q, want %q", tc.query, got, tc.wantPage)
		}
	}

	assertReactiveClean(t, tt)
}

func TestResolverPluginPage(t *testing.T) {
	t.Run("user manages the resolver only from its installed plugin page", func(t *testing.T) {
		// Given a fresh profile, Network contains no resolver controls.
		dir := t.TempDir()
		t.Setenv("PATH", dir)
		mgr, err := plugin.NewManager(filepath.Join(dir, "plugins"), plugin.InstanceOptions{})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = mgr.Close() })
		cfg, _ := config.OpenStore("")
		tool := ytdlp.New(mgr, dir, sourceplugin.Store())
		w := New(SettingsDeps{Config: cfg, Plugins: mgr, PluginStore: sourceplugin.Store(), PluginTools: map[string]plugin.ExecutableTool{extman.YTDLP: tool}, OnPluginSettingChanged: mgr.SetSetting})
		t.Cleanup(w.Close)
		w.SelectPage(PageNetwork)
		tt := ui.NewTester(w.View(), 1100, 1100)
		t.Cleanup(tt.Close)
		tt.Frame()
		if tt.HasText("yt-dlp") || w.schemaPageID(extman.YTDLP) != "" {
			t.Fatal("resolver controls visible before installation")
		}
		// When the user installs and opens the package's settings.
		if _, err := sourceplugin.Store().InstallBundled(t.Context(), extman.YTDLP, mgr); err != nil {
			t.Fatal(err)
		}
		tool.Refresh()
		w.Plugins().RefreshInstalled()
		w.SelectPage(w.schemaPageID(extman.YTDLP))
		tt.Frame()
		for _, label := range []string{"Download yt-dlp", "Custom yt-dlp search path", "Extra yt-dlp options"} {
			if !tt.HasText(label) {
				t.Fatalf("missing %s, got %v", label, tt.Texts())
			}
		}
		// Then disabling the plugin also removes its settings page.
		if err := mgr.Disable(extman.YTDLP); err != nil {
			t.Fatal(err)
		}
		tool.Refresh()
		w.Plugins().RefreshInstalled()
		tt.Frame()
		if w.schemaPageID(extman.YTDLP) != "" {
			t.Fatal("disabled resolver kept its page")
		}
	})
}
