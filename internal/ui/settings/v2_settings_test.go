package settings

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"image/png"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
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
	syncpkg "github.com/nexmoe/BeePlayer/internal/sync"
	"github.com/nexmoe/BeePlayer/internal/vfs"
)

func makeTestExtZip(t *testing.T, name, body string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	hdr := &zip.FileHeader{Name: name, Method: zip.Deflate}
	hdr.SetMode(0700)
	f, err := zw.CreateHeader(hdr)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.WriteString(f, body); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestV2SettingsControlsSearchAndAlignment(t *testing.T) {
	const tol float32 = 0.5
	cfg, err := config.OpenStore("")
	if err != nil {
		t.Fatal(err)
	}
	w := New(SettingsDeps{Config: cfg})

	// All v0.2 preference keys must be indexed on their dedicated pages with zero duplicates.
	wantKeys := map[config.Key]string{
		config.KeyActionAfterLaunch:             PageGeneral,
		config.KeyLibraryAutoScan:               PageLibrary,
		config.KeyTmdbMirrorURL:                 PageLibrary,
		config.KeyTmdbImageMirrorURL:            PageLibrary,
		config.KeyScraperBangumiEnabled:         PageLibrary,
		config.KeyScraperTVmazeEnabled:          PageLibrary,
		config.KeyScraperITunesEnabled:          PageLibrary,
		config.KeyBangumiMirrorURL:              PageLibrary,
		config.KeySkipIntroMode:                 PagePlayback,
		config.KeySkipOutroMode:                 PagePlayback,
		config.KeyMediaServerMaxBitrateMbps:     PagePlayback,
		config.KeyDownloadDir:                   PageLibrary,
		config.KeyDownloadConcurrency:           PageLibrary,
		config.KeyDownloadSpeedLimitKB:          PageLibrary,
		config.KeyDownloadPauseDuringPlayback:   PageLibrary,
		config.KeyDownloadDeleteOnWatched:       PageLibrary,
		config.KeyCloudSyncEnabled:              PageLibrary,
		config.KeyCloudSyncSourceID:             PageLibrary,
		config.KeyCloudSyncPath:                 PageLibrary,
		config.KeyRenderMode:                    PageVideo,
		config.KeyShowHdrBadge:                  PageVideo,
		config.KeyHdrScopesEnabled:              PageVideo,
		config.KeyHdrScopesMode:                 PageVideo,
		config.KeyEnableToneMapping:             PageVideo,
		config.KeyToneMappingAlgorithm:          PageVideo,
		config.KeySubHdrPeak:                    PageSubtitles,
		config.KeyImageSubsHdrPeak:              PageSubtitles,
		config.KeyProtectBitmapSubPos:           PageSubtitles,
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
	wantTitleX := wantContentLeft + 1 + settingsCardIconInset

	// 1. General page: When BeePlayer launches selector aligns to exact Kubai rails; LibraryAutoScan moved out.
	w.SelectPage(PageGeneral)
	tt.Frame()
	if tt.HasText("Auto-scan media library sources") {
		t.Fatal("Auto-scan media library sources should be on Library, not General")
	}
	launchText, ok := tt.Find("Row Text When BeePlayer launches")
	if !ok {
		t.Fatal("Row Text When BeePlayer launches not found on General")
	}
	assertDIPNear(t, "general.afterLaunchText.Left", launchText.X, wantTitleX, 0.01)
	clickSelectOption(t, tt, "When BeePlayer launches", "Open File Dialog")
	if got := config.ActionAfterLaunch(cfg.Int(config.KeyActionAfterLaunch)); got != config.ActionAfterLaunchOpenPanel {
		t.Fatalf("KeyActionAfterLaunch = %v, want ActionAfterLaunchOpenPanel", got)
	}
	clickSelectOption(t, tt, "When BeePlayer launches", "None")
	if got := config.ActionAfterLaunch(cfg.Int(config.KeyActionAfterLaunch)); got != config.ActionAfterLaunchNone {
		t.Fatalf("KeyActionAfterLaunch = %v, want ActionAfterLaunchNone", got)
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
	scraperRoot := filepath.Join(plugDir, "bangumi.iinaplugin")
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
	if _, ok := scrollUntilVisible(tt, "Save TMDB API Key", 12); !ok {
		t.Fatal("Save TMDB API Key button not found on Library page")
	}
	if err := tt.Click("TMDB API key"); err != nil {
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

	if _, ok := scrollUntilVisible(tt, "TMDB image mirror URL", 10); !ok {
		t.Fatal("TMDB image mirror URL row not found on Library page")
	}
	if err := tt.Click("TMDB image mirror URL"); err != nil {
		t.Fatalf("focus TMDB image mirror URL input: %v", err)
	}
	tt.Type("https://img.mirror.example/t/p")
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

	// 3. Artwork & Poster Cache badge shows non-zero MB and clears cleanly.
	if _, ok := scrollUntilVisible(tt, "Clear Artwork Cache", 14); !ok {
		t.Fatal("Clear Artwork Cache button not found on Library page")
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

	// Storage must no longer contain Offline Downloads or Artwork Cache.
	w.SelectPage(PageStorage)
	tt.Frame()
	if tt.HasText("Offline Downloads") || tt.HasText("Download directory") || tt.HasText("Artwork & poster cache") {
		t.Fatal("Storage page should not contain Offline Downloads or Artwork Cache")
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

	// Network page keeps LAN proxy bypass and yt-dlp, without TMDB or Cloud Sync.
	w.SelectPage(PageNetwork)
	tt.Frame()
	if _, ok := scrollUntilVisible(tt, "Local network direct connection", 14); !ok {
		t.Fatal("LAN proxy bypass informational row not found on Network page")
	}
	if tt.HasText("TMDB API key") || tt.HasText("Enable cloud sync") {
		t.Fatal("Network page should not contain TMDB or Cloud Sync settings")
	}

	// Unified Media & Sync page hosts Cloud Sync (and PageSync redirects to it).
	w.SelectPage(PageSync)
	tt.Frame()
	if got := w.selectedPage.Peek(); got != PageLibrary {
		t.Fatalf("SelectPage(PageSync) selectedPage = %q, want %q", got, PageLibrary)
	}
	if _, ok := scrollUntilVisible(tt, "Cloud Sync", 48); !ok {
		t.Fatal("Cloud Sync section not found on Media & Sync page")
	}
	if _, ok := scrollUntilVisible(tt, "What gets synced", 16); !ok {
		t.Fatal("Cloud Sync scope row not found on Media & Sync page")
	}
	if !tt.HasText("What gets synced") || !tt.HasText("Keychain Local") {
		t.Fatal("Cloud Sync section missing sync scope privacy row")
	}
	if _, ok := tt.Find("Cloud Sync Empty Sources Hint"); !ok {
		t.Fatal("expected Cloud Sync Empty Sources Hint when no writable source exists")
	}
	// Scroll back slightly so the Cloud Sync source hint Manage Sources button is visible in viewport.
	if _, ok := scrollUntilVisible(tt, "Cloud Sync Empty Sources Hint", 16); !ok {
		t.Fatal("Cloud Sync Empty Sources Hint not visible")
	}
	hintRect, _ := tt.Find("Cloud Sync Empty Sources Hint")
	// Click the Manage Sources… button inside the Cloud Sync Empty Sources Hint row.
	var clickedHintManage bool
	for _, info := range tt.AccessAll() {
		if info.Role == ui.RoleButton && info.Name == "Manage Sources…" && info.UnclippedBounds.Y >= hintRect.Y-2 && info.UnclippedBounds.Y <= hintRect.Y+hintRect.H+2 {
			tt.ClickAt(ui.Point{X: info.UnclippedBounds.X + info.UnclippedBounds.W/2, Y: info.UnclippedBounds.Y + info.UnclippedBounds.H/2})
			clickedHintManage = true
			break
		}
	}
	if !clickedHintManage {
		t.Fatal("Manage Sources… button inside Cloud Sync Empty Sources Hint not found")
	}
	if openedSources.Load() != 1 {
		t.Fatalf("OnOpenWelcomeSources calls = %d, want 1", openedSources.Load())
	}

	// Register writable source and click Refresh Sync Sources button -> source shows up and hint disappears!
	if err := reg.Register(localSrc); err != nil {
		t.Fatal(err)
	}
	if err := db.PutSource(t.Context(), library.Source{ID: "nas-local", Name: "Home NAS", Kind: "local", Endpoint: syncRoot, ScanEnabled: true}); err != nil {
		t.Fatal(err)
	}
	if _, ok := scrollUntilVisible(tt, "Refresh Sync Sources", 12); !ok {
		t.Fatal("Refresh Sync Sources button not visible")
	}
	if err := tt.Click("Refresh Sync Sources"); err != nil {
		t.Fatalf("click Refresh Sync Sources: %v", err)
	}
	tt.Frame()
	if _, ok := tt.Find("Cloud Sync Empty Sources Hint"); ok {
		t.Fatal("expected Cloud Sync Empty Sources Hint to disappear once writable source exists")
	}

	if _, ok := scrollUntilVisible(tt, "Enable cloud sync", 12); !ok {
		t.Fatal("Enable cloud sync not visible")
	}
	if err := tt.Click("Enable cloud sync"); err != nil {
		t.Fatalf("click Enable cloud sync: %v", err)
	}
	tt.Frame()
	if !cfg.Bool(config.KeyCloudSyncEnabled) {
		t.Fatal("expected KeyCloudSyncEnabled=true")
	}

	clickSelectOption(t, tt, "Target sync source", "Home NAS (LOCAL)")
	if got := cfg.String(config.KeyCloudSyncSourceID); got != "nas-local" {
		t.Fatalf("KeyCloudSyncSourceID = %q, want nas-local", got)
	}

	if _, ok := scrollUntilVisible(tt, "Sync Now", 16); !ok {
		t.Fatal("Sync Now button not found on Media & Sync page")
	}
	if err := tt.Click("Sync Now"); err != nil {
		t.Fatalf("click Sync Now: %v", err)
	}
	tt.Frame()
	if w.Sync().syncIsErr.Peek() {
		t.Fatalf("Sync Now reported error: %s", w.Sync().syncStatus.Peek())
	}
	if !strings.Contains(w.Sync().syncStatus.Peek(), "Synced at") {
		t.Fatalf("unexpected sync status: %q", w.Sync().syncStatus.Peek())
	}

	assertReactiveClean(t, tt)
}

func TestV2PluginPageManagedExtensionsLifecycle(t *testing.T) {
	v1Zip := makeTestExtZip(t, "yt-dlp", "binary-v1")
	v2Zip := makeTestExtZip(t, "yt-dlp", "binary-v2")
	hdrZip := makeTestExtZip(t, "hdr-scopes.glsl", "// shader v1")

	var serveV2 atomic.Bool
	var srvURL string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/catalog.json":
			ytBytes, ytVer, ytPath := v1Zip, "1.0.0", "/yt-v1.zip"
			if serveV2.Load() {
				ytBytes, ytVer, ytPath = v2Zip, "1.1.0", "/yt-v2.zip"
			}
			cat := extman.Catalog{
				Extensions: []extman.Descriptor{
					{
						ID:       extman.YTDLP,
						Version:  ytVer,
						ABI:      1,
						Platform: "any",
						Size:     int64(len(ytBytes)),
						SHA256:   fmt.Sprintf("%x", sha256.Sum256(ytBytes)),
						URL:      srvURL + ytPath,
						MinApp:   "0.2.0",
					},
					{
						ID:       extman.HDRScopes,
						Version:  "1.0.0",
						ABI:      1,
						Platform: "any",
						Size:     int64(len(hdrZip)),
						SHA256:   fmt.Sprintf("%x", sha256.Sum256(hdrZip)),
						URL:      srvURL + "/hdr.zip",
						MinApp:   "0.2.0",
					},
				},
			}
			_ = json.NewEncoder(w).Encode(cat)
		case "/yt-v1.zip":
			_, _ = w.Write(v1Zip)
		case "/yt-v2.zip":
			_, _ = w.Write(v2Zip)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	srvURL = srv.URL

	extMgr, err := extman.NewManager(extman.Options{
		Directory:  t.TempDir(),
		CatalogURL: srv.URL + "/catalog.json",
		Client:     srv.Client(),
	})
	if err != nil {
		t.Fatal(err)
	}

	var extChanges atomic.Int32
	cfg, _ := config.OpenStore("")
	w := New(SettingsDeps{
		Config:              cfg,
		ExtMan:              extMgr,
		OnExtensionsChanged: func() { extChanges.Add(1) },
	})
	w.SelectPage(PagePlugin)

	tt := ui.NewTester(w.View(), 940, 760)
	t.Cleanup(tt.Close)
	tt.Frame()

	// Both managed extensions and the offline import button render.
	for _, want := range []string{
		"Managed Extensions",
		"Install from .zip…",
		"yt-dlp Resolver",
		"HDR Analysis Scopes",
	} {
		if !tt.HasText(want) {
			t.Fatalf("Plugins page missing managed extension UI text %q", want)
		}
	}

	// Verify single-column full-width Kubai Studio rows flush to the outer card rails (NO double-border inset).
	wantCardLeft := settingsSidebarWidth + settingsContentPadX
	wantCardRight := float32(940) - settingsContentPadX
	listCard, ok := tt.Find("Managed Extensions List")
	if !ok {
		t.Fatal("missing Managed Extensions List StudioCard")
	}
	assertDIPNear(t, "extListCard.Left", listCard.X, wantCardLeft, 1.0)
	assertDIPNear(t, "extListCard.Right", listCard.X+listCard.W, wantCardRight, 1.0)

	// No noisy ABI pill or internal ID suffix should clutter the visible row copy.
	if tt.HasText("ABI 1") {
		t.Fatal("Managed Extensions rows should not display noisy ABI 1 badge text")
	}
	if tt.HasText("(beeplayer.ext.ytdlp)") || tt.HasText("(beeplayer.ext.hdr-scopes)") {
		t.Fatal("Managed Extensions descriptions should not display raw internal IDs")
	}

	var prevY float32 = -1
	var firstX, firstW float32
	for i, id := range managedExtensionIDs {
		rowRect, ok := tt.Find("Extension Row " + id)
		if !ok {
			t.Fatalf("missing single-column Extension Row %q", id)
		}
		assertDIPNear(t, "extRow("+id+").FlushLeft", rowRect.X, wantCardLeft+settingsCardBorderWidth, 1.0)
		assertDIPNear(t, "extRow("+id+").FlushRight", rowRect.X+rowRect.W, wantCardRight-settingsCardBorderWidth, 1.0)
		if i == 0 {
			firstX, firstW = rowRect.X, rowRect.W
			if rowRect.W < 500 {
				t.Fatalf("Extension Row %q width = %.1f DIP, expected full-width single column (>= 500 DIP)", id, rowRect.W)
			}
		} else {
			assertDIPNear(t, "extRow("+id+").Left", rowRect.X, firstX, 0.5)
			assertDIPNear(t, "extRow("+id+").Width", rowRect.W, firstW, 0.5)
			if rowRect.Y <= prevY {
				t.Fatalf("Extension Row %q Y=%.1f not stacked below previous row Y=%.1f", id, rowRect.Y, prevY)
			}
			if _, ok := tt.Find("Extension Hairline " + id); !ok {
				t.Fatalf("missing hairline divider before Extension Row %q", id)
			}
		}
		iconRect, ok := tt.Find("Extension Icon " + id)
		if !ok {
			t.Fatalf("missing 32x32 Extension Icon %q", id)
		}
		assertDIPNear(t, "extIcon("+id+").W", iconRect.W, 32, 0.5)
		assertDIPNear(t, "extIcon("+id+").H", iconRect.H, 32, 0.5)
		prevY = rowRect.Y
	}

	// Check Updates -> Install yt-dlp v1.0.0 via UI button.
	if _, ok := scrollUntilVisible(tt, "Check Updates", 16); !ok {
		t.Fatal("Check Updates button not found on Plugins page")
	}
	if err := tt.Click("Check Updates"); err != nil {
		t.Fatalf("click Check Updates: %v", err)
	}
	tt.Frame()

	if _, ok := scrollUntilVisible(tt, "Install yt-dlp Resolver", 16); !ok {
		t.Fatal("Install yt-dlp Resolver button not found on Plugins page")
	}
	if err := tt.Click("Install yt-dlp Resolver"); err != nil {
		t.Fatalf("click Install yt-dlp Resolver: %v", err)
	}
	tt.Frame()

	inst, err := extMgr.Installed(extman.YTDLP)
	if err != nil || inst.Descriptor.Version != "1.0.0" {
		t.Fatalf("expected yt-dlp v1.0.0 installed, got %+v err=%v", inst, err)
	}

	// Publish v1.1.0 -> Check Updates -> Update button appears and upgrades to v1.1.0.
	serveV2.Store(true)
	if _, ok := scrollUntilVisible(tt, "Check Updates", 16); !ok {
		t.Fatal("Check Updates button not found for v2")
	}
	if err := tt.Click("Check Updates"); err != nil {
		t.Fatalf("click Check Updates for v2: %v", err)
	}
	tt.Frame()
	if _, ok := scrollUntilVisible(tt, "Update yt-dlp Resolver", 16); !ok {
		t.Fatal("Update yt-dlp Resolver button not found")
	}
	if err := tt.Click("Update yt-dlp Resolver"); err != nil {
		t.Fatalf("click Update yt-dlp Resolver: %v", err)
	}
	tt.Frame()
	inst, err = extMgr.Installed(extman.YTDLP)
	if err != nil || inst.Descriptor.Version != "1.1.0" {
		t.Fatalf("expected yt-dlp v1.1.0 after update, got %+v err=%v", inst, err)
	}

	// Offline .zip import for HDR Scopes matches catalog descriptor and installs cleanly.
	zipPath := filepath.Join(t.TempDir(), "hdr-scopes.zip")
	if err := os.WriteFile(zipPath, hdrZip, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := w.Plugins().ImportExtensionZip(context.Background(), zipPath); err != nil {
		t.Fatalf("ImportExtensionZip: %v", err)
	}
	tt.Frame()
	if _, err := extMgr.Installed(extman.HDRScopes); err != nil {
		t.Fatalf("expected HDR Scopes installed via .zip import, err=%v", err)
	}

	// Remove yt-dlp via UI Remove button.
	if _, ok := scrollUntilVisible(tt, "Remove yt-dlp Resolver", 16); !ok {
		t.Fatal("Remove yt-dlp Resolver button not found")
	}
	if err := tt.Click("Remove yt-dlp Resolver"); err != nil {
		t.Fatalf("click Remove yt-dlp Resolver: %v", err)
	}
	tt.Frame()
	if _, err := extMgr.Installed(extman.YTDLP); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("expected yt-dlp removed, err=%v", err)
	}
	if extChanges.Load() < 3 {
		t.Fatalf("expected OnExtensionsChanged invoked for install/update/import/remove, got %d", extChanges.Load())
	}

	assertReactiveClean(t, tt)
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

	if _, ok := scrollUntilVisible(tt, "Test", 12); !ok {
		t.Fatal("Test button not found on Library page")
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
	if err := tt.Click("TMDB API key"); err != nil {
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

	// 1. Sidebar has ONE combined "Media & Sync" entry and NO orphan "Media & Sync" group header or separate Library/Downloads/Cloud Sync items.
	if _, ok := tt.Find("Sidebar Group Label Media & Sync"); ok {
		t.Fatal("orphan Media & Sync sidebar group header should not exist")
	}
	var foundMerged, foundSeparate bool
	for _, info := range tt.AccessAll() {
		if info.Role == ui.RoleButton && info.UnclippedBounds.X < 224 {
			switch info.Name {
			case "Media & Sync":
				foundMerged = true
			case "Library", "Downloads", "Cloud Sync":
				foundSeparate = true
			}
		}
	}
	if !foundMerged {
		t.Fatal("expected merged Media & Sync button in sidebar")
	}
	if foundSeparate {
		t.Fatal("did not expect separate Library, Downloads, or Cloud Sync buttons in sidebar")
	}

	// 2. Navigate to Media & Sync -> renders Library, Offline Downloads, and Cloud Sync together on one scroll page.
	w.SelectPage(PageLibrary)
	tt.Frame()
	for _, want := range []string{
		"Scanning & Sources",
		"Metadata Scraping",
		"Artwork & Poster Cache",
		"Offline Downloads",
		"Cloud Sync",
	} {
		if !tt.HasText(want) {
			t.Fatalf("unified Media & Sync page missing section %q", want)
		}
	}

	// Verify hidden status banners do NOT create phantom double gaps between adjacent sections.
	artCard, okArt := tt.Find("Settings Card " + sectionID(PageLibrary, "Artwork & Poster Cache") + " 0")
	dlCard, okDL := tt.Find("Settings Card " + sectionID(PageLibrary, "Offline Downloads") + " 0")
	dlCard2, okDL2 := tt.Find("Settings Card " + sectionID(PageLibrary, "Offline Downloads") + " 1")
	syncCard, okSync := tt.Find("Settings Card " + sectionID(PageLibrary, "Cloud Sync") + " 0")
	if !okArt || !okDL || !okDL2 || !okSync {
		t.Fatalf("missing expected cards on Media & Sync page (art=%v dl0=%v dl1=%v sync=%v)", okArt, okDL, okDL2, okSync)
	}
	// Normal section gap is 20 DIP + ~14-18 DIP section title + 10 DIP title-to-card gap (~46 DIP total).
	// A phantom empty Frameless section would inflate this by an extra +20 DIP (~66+ DIP).
	artToDL := dlCard.Y - (artCard.Y + artCard.H)
	dlToSync := syncCard.Y - (dlCard2.Y + dlCard2.H)
	if artToDL > 56 {
		t.Errorf("gap from Artwork card to Offline Downloads card = %.1f DIP, want <= 56 DIP (no phantom banner gap)", artToDL)
	}
	if dlToSync > 56 {
		t.Errorf("gap from Offline Downloads card to Cloud Sync card = %.1f DIP, want <= 56 DIP (no phantom banner gap)", dlToSync)
	}

	// 3. Backwards-compatible SelectPage redirects target the matching section on PageLibrary.
	w.SelectPage(PageGeneral)
	w.SelectPage(PageDownloads)
	tt.Frame()
	if got := w.selectedPage.Peek(); got != PageLibrary {
		t.Fatalf("SelectPage(PageDownloads) selectedPage = %q, want %q", got, PageLibrary)
	}
	if got := w.selectedSec.Peek(); got != sectionID(PageLibrary, "Offline Downloads") {
		t.Fatalf("SelectPage(PageDownloads) selectedSec = %q, want %q", got, sectionID(PageLibrary, "Offline Downloads"))
	}

	w.SelectPage(PageGeneral)
	w.SelectPage(PageSync)
	tt.Frame()
	if got := w.selectedPage.Peek(); got != PageLibrary {
		t.Fatalf("SelectPage(PageSync) selectedPage = %q, want %q", got, PageLibrary)
	}
	if got := w.selectedSec.Peek(); got != sectionID(PageLibrary, "Cloud Sync") {
		t.Fatalf("SelectPage(PageSync) selectedSec = %q, want %q", got, sectionID(PageLibrary, "Cloud Sync"))
	}

	w.SelectPage(PageGeneral)
	w.SelectPage("cloud-sync")
	tt.Frame()
	if got := w.selectedPage.Peek(); got != PageLibrary {
		t.Fatalf("SelectPage(\"cloud-sync\") selectedPage = %q, want %q", got, PageLibrary)
	}
	if got := w.selectedSec.Peek(); got != sectionID(PageLibrary, "Cloud Sync") {
		t.Fatalf("SelectPage(\"cloud-sync\") selectedSec = %q, want %q", got, sectionID(PageLibrary, "Cloud Sync"))
	}

	// 4. Global search routes library, download, and cloud sync hits cleanly to PageLibrary ("Media & Sync").
	for _, tc := range []struct {
		query string
		label string
	}{
		{"download directory", "Download directory — Media & Sync"},
		{"enable cloud sync", "Enable cloud sync — Media & Sync"},
		{"auto-scan media library", "Auto-scan media library sources — Media & Sync"},
	} {
		w.SelectPage(PageGeneral)
		w.searchQuery.Set(tc.query)
		tt.Frame()
		if err := tt.Click(tc.label); err != nil {
			t.Fatalf("click search result %q: %v", tc.label, err)
		}
		tt.Frame()
		if got := w.selectedPage.Peek(); got != PageLibrary {
			t.Fatalf("search %q landed on page=%q, want %q", tc.query, got, PageLibrary)
		}
	}

	assertReactiveClean(t, tt)
}
