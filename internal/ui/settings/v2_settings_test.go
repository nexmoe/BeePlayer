package settings

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/extman"
	"github.com/nexmoe/BeePlayer/internal/library"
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

	// All new v0.2 preference keys must be indexed on their respective pages with zero duplicates.
	wantKeys := map[config.Key]string{
		config.KeyLibraryAutoScan:             PageGeneral,
		config.KeyRenderMode:                  PageVideo,
		config.KeyShowHdrBadge:                PageVideo,
		config.KeyHdrScopesEnabled:            PageVideo,
		config.KeyHdrScopesMode:               PageVideo,
		config.KeySubHdrPeak:                  PageSubtitles,
		config.KeyImageSubsHdrPeak:            PageSubtitles,
		config.KeyProtectBitmapSubPos:         PageSubtitles,
		config.KeyDownloadDir:                 PageStorage,
		config.KeyDownloadConcurrency:         PageStorage,
		config.KeyDownloadSpeedLimitKB:        PageStorage,
		config.KeyDownloadPauseDuringPlayback: PageStorage,
		config.KeyDownloadDeleteOnWatched:     PageStorage,
		config.KeyTmdbMirrorURL:               PageNetwork,
		config.KeyCloudSyncEnabled:            PageNetwork,
		config.KeyCloudSyncSourceID:           PageNetwork,
		config.KeyCloudSyncPath:               PageNetwork,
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

	// 1. General page: Media Library Auto-Scan card aligns to exact Kubai rails and toggles cleanly.
	w.SelectPage(PageGeneral)
	tt.Frame()
	if _, ok := scrollUntilVisible(tt, "Auto-scan media library sources", 6); !ok {
		t.Fatal("Auto-scan media library sources not found on General")
	}
	autoScanCard, ok := tt.Find("Settings Card " + sectionID(PageGeneral, "App & Windows") + " 1")
	if !ok {
		t.Fatal("expected separate Kubai card for Media Library Auto-Scan")
	}
	assertDIPNear(t, "general.autoScanCard.Left", autoScanCard.X, wantContentLeft, tol)
	autoScanText, ok := tt.Find("Row Text Auto-scan media library sources")
	if !ok {
		t.Fatal("Row Text Auto-scan media library sources not found")
	}
	assertDIPNear(t, "general.autoScanText.Left", autoScanText.X, wantTitleX, 0.01)

	if err := tt.Click("Auto-scan media library sources"); err != nil {
		t.Fatalf("click Auto-scan media library sources: %v", err)
	}
	tt.Frame()
	if !cfg.Bool(config.KeyLibraryAutoScan) {
		t.Fatal("expected KeyLibraryAutoScan=true after toggle")
	}

	// 2. Video page: Render Mode, Show HDR Badge, HDR Scopes + nested Analysis Mode align at 0px delta.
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

	// 3. Subtitles page: Text HDR Peak, Graphic HDR Peak, Protect Bitmap Subtitle Position.
	w.SelectPage(PageSubtitles)
	tt.Frame()
	if _, ok := scrollUntilVisible(tt, "Text subtitle HDR peak", 16); !ok {
		t.Fatal("Text subtitle HDR peak not found on Subtitles page")
	}
	if _, ok := scrollUntilVisible(tt, "Graphic subtitle HDR peak", 6); !ok {
		t.Fatal("Graphic subtitle HDR peak not found on Subtitles page")
	}
	if _, ok := scrollUntilVisible(tt, "Protect bitmap subtitle position", 28); !ok {
		t.Fatal("Protect bitmap subtitle position not found on Subtitles page")
	}
	if err := tt.Click("Protect bitmap subtitle position"); err != nil {
		t.Fatalf("click Protect bitmap subtitle position: %v", err)
	}
	tt.Frame()
	if !cfg.Bool(config.KeyProtectBitmapSubPos) {
		t.Fatal("expected KeyProtectBitmapSubPos=true after toggle")
	}

	assertReactiveClean(t, tt)
}

func TestV2StorageOfflineDownloadsAndArtworkCache(t *testing.T) {
	storePath := filepath.Join(t.TempDir(), "prefs.json")
	cfg, err := config.OpenStore(storePath)
	if err != nil {
		t.Fatal(err)
	}
	artDir := filepath.Join(t.TempDir(), "artwork")
	artCache, err := library.OpenArtworkCache(library.ArtworkOptions{Directory: artDir})
	if err != nil {
		t.Fatal(err)
	}
	// Seed cached artwork files to verify size readout and clearing.
	sampleFile := filepath.Join(artDir, string(library.ArtworkOriginal), strings.Repeat("a", 64))
	if err := os.WriteFile(sampleFile, bytes.Repeat([]byte("x"), 256*1024), 0o600); err != nil {
		t.Fatal(err)
	}
	libSvc := &library.Service{Artwork: artCache}

	w := New(SettingsDeps{
		Config:  cfg,
		Library: libSvc,
	})
	w.SelectPage(PageStorage)

	tt := ui.NewTester(w.View(), 960, 760)
	t.Cleanup(tt.Close)
	tt.Frame()

	for _, title := range []string{
		"Offline Downloads",
		"Download directory",
		"Concurrent downloads",
		"Download speed limit",
		"Pause downloads during playback",
		"Delete offline copy when watched",
	} {
		if _, ok := scrollUntilVisible(tt, title, 36); !ok {
			t.Fatalf("Storage page missing %q", title)
		}
	}

	if err := tt.Click("Delete offline copy when watched"); err != nil {
		t.Fatalf("click Delete offline copy when watched: %v", err)
	}
	tt.Frame()
	if !cfg.Bool(config.KeyDownloadDeleteOnWatched) {
		t.Fatal("expected KeyDownloadDeleteOnWatched=true")
	}

	// Verify Artwork cache badge shows non-zero MB, then click Clear Artwork Cache.
	if _, ok := scrollUntilVisible(tt, "Clear Artwork Cache", 16); !ok {
		t.Fatal("Clear Artwork Cache button not found")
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

func TestV2NetworkTMDBSecretAndCloudSync(t *testing.T) {
	storePath := filepath.Join(t.TempDir(), "prefs.json")
	cfg, err := config.OpenStore(storePath)
	if err != nil {
		t.Fatal(err)
	}
	secrets := config.NewMemorySecretsStore()

	// Setup a real writable Local VFS source + CloudSync service.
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
	if err := reg.Register(localSrc); err != nil {
		t.Fatal(err)
	}

	db, err := library.Open(t.Context(), filepath.Join(t.TempDir(), "library.sqlite"), library.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := db.PutSource(t.Context(), library.Source{ID: "nas-local", Name: "Home NAS", Kind: "local", Endpoint: syncRoot, ScanEnabled: true}); err != nil {
		t.Fatal(err)
	}
	cloudSvc := syncpkg.NewService(db, &reg, "0123456789abcdef0123456789abcdef")

	var tmdbReloads atomic.Int32
	w := New(SettingsDeps{
		Config:           cfg,
		Secrets:          secrets,
		VFSRegistry:      &reg,
		Library:          &library.Service{DB: db},
		CloudSync:        cloudSvc,
		OnTMDBKeyChanged: func() { tmdbReloads.Add(1) },
	})
	w.SelectPage(PageNetwork)

	tt := ui.NewTester(w.View(), 960, 760)
	t.Cleanup(tt.Close)
	tt.Frame()

	// Verify LAN proxy bypass informational row is visible.
	if _, ok := scrollUntilVisible(tt, "Local network direct connection", 14); !ok {
		t.Fatal("LAN proxy bypass informational row not found")
	}

	// Verify TMDB API Key saves strictly into SecretsStore (NOT plaintext prefs.json!) and clears cleanly.
	if _, ok := scrollUntilVisible(tt, "Save TMDB API Key", 18); !ok {
		t.Fatal("Save TMDB API Key button not found")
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

	// Verify Cloud Sync controls: enable, pick writable source, Sync Now -> writes snapshot & shows status.
	if _, ok := scrollUntilVisible(tt, "Enable cloud sync", 16); !ok {
		t.Fatal("Enable cloud sync not found")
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

	if _, ok := scrollUntilVisible(tt, "Sync Now", 10); !ok {
		t.Fatal("Sync Now button not found")
	}
	if err := tt.Click("Sync Now"); err != nil {
		t.Fatalf("click Sync Now: %v", err)
	}
	tt.Frame()
	if w.Network().syncIsErr.Peek() {
		t.Fatalf("Sync Now reported error: %s", w.Network().syncStatus.Peek())
	}
	if !strings.Contains(w.Network().syncStatus.Peek(), "Synced at") {
		t.Fatalf("unexpected sync status: %q", w.Network().syncStatus.Peek())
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

	tt := ui.NewTester(w.View(), 960, 760)
	t.Cleanup(tt.Close)
	tt.Frame()

	// All 3 managed extensions + offline .zip import button must render cleanly.
	for _, want := range []string{
		"Managed Extensions",
		"Install from .zip…",
		"yt-dlp Resolver",
		"Cloud Drives Proxy",
		"HDR Analysis Scopes",
	} {
		if !tt.HasText(want) {
			t.Fatalf("Plugins page missing managed extension UI text %q", want)
		}
	}

	// Check Updates -> Install yt-dlp v1.0.0 via UI button.
	if err := tt.Click("Check Updates"); err != nil {
		t.Fatalf("click Check Updates: %v", err)
	}
	tt.Frame()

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
	if err := tt.Click("Check Updates"); err != nil {
		t.Fatalf("click Check Updates for v2: %v", err)
	}
	tt.Frame()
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
