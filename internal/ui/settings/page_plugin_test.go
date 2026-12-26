package settings

import (
	"context"
	"encoding/json"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/plugin"
)

func TestPluginStoreGridCardsAndGitHubStars(t *testing.T) {
	if unsup := githubMarkSVG.Unsupported(); len(unsup) != 0 {
		t.Fatalf("githubMarkSVG has unsupported SVG features: %v", unsup)
	}
	if unsup := starFilledSVG.Unsupported(); len(unsup) != 0 {
		t.Fatalf("starFilledSVG has unsupported SVG features: %v", unsup)
	}

	// Mock catalog + GitHub Search API server.
	catalog := []plugin.StoreEntry{
		{
			Name:        "Online Media",
			ID:          "io.iina.ytdl",
			URL:         "https://github.com/iina/plugin-online-media",
			Description: "Play online media using yt-dlp.",
		},
		{
			Name:        "Jellyfin",
			ID:          "dev.mhajder.iina-jellyfin",
			URL:         "https://github.com/mhajder/iina-jellyfin",
			Description: "Browse and stream your Jellyfin media library with synced watch progress and subtitle tracks.",
		},
		{
			Name:        "AirPlay",
			ID:          "dev.faruk.iina-airplay",
			URL:         "https://github.com/ozykhan/iina-airplay",
			Description: "Cast the current file to an Apple TV over AirPlay; IINA stays the remote.",
		},
		{
			Name:        "Danmaku Cosmos",
			ID:          "com.karappo-yu.danmaku-cosmos",
			URL:         "https://github.com/karappo-yu/iina-plugin-danmaku-cosmos",
			Description: "Niconico/Bilibili danmaku with CSS/Canvas dual rendering, Comment Art support.",
		},
		{
			Name:        "ListenBrainz",
			ID:          "cc.notfire.listenbrainz",
			URL:         "https://git.notfire.cc/notfire/iina-listenbrainz",
			Description: "Scrobble your music playback directly to ListenBrainz.",
		},
		{
			Name:        "Userscript",
			ID:          "io.iina.user-script",
			URL:         "https://github.com/iina/plugin-userscript",
			Description: "Run user scripts in IINA.",
		},
	}
	starCounts := map[string]int{
		"iina/plugin-online-media":             51,
		"mhajder/iina-jellyfin":                1240,
		"ozykhan/iina-airplay":                 50,
		"karappo-yu/iina-plugin-danmaku-cosmos": 22,
		"iina/plugin-userscript":               62,
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/catalog.json":
			_ = json.NewEncoder(w).Encode(catalog)
		case "/search/repositories":
			q := r.URL.Query().Get("q")
			type item struct {
				FullName        string `json:"full_name"`
				StargazersCount int    `json:"stargazers_count"`
			}
			var items []item
			for _, f := range strings.Fields(q) {
				if slug, ok := strings.CutPrefix(f, "repo:"); ok {
					if cnt, exists := starCounts[strings.ToLower(slug)]; exists {
						items = append(items, item{FullName: slug, StargazersCount: cnt})
					}
				}
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"items": items})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	// Create one installed plugin bundle on disk so installed grid cards are tested too.
	pluginsDir := t.TempDir()
	bundleDir := filepath.Join(pluginsDir, "io.iina.ytdl.iinaplugin")
	if err := os.MkdirAll(bundleDir, 0o700); err != nil {
		t.Fatal(err)
	}
	manifestJSON := `{
		"name": "Online Media",
		"identifier": "io.iina.ytdl",
		"version": "1.2.0",
		"author": {"name": "IINA Team"},
		"description": "Play online media using yt-dlp.",
		"entry": "index.js",
		"ghRepo": "iina/plugin-online-media",
		"permissions": ["network-request", "show-osd"]
	}`
	if err := os.WriteFile(filepath.Join(bundleDir, "Info.json"), []byte(manifestJSON), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bundleDir, "index.js"), []byte("// noop\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	mgr, err := plugin.NewManager(pluginsDir, plugin.InstanceOptions{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = mgr.Close() })

	cfg, err := config.OpenStore("")
	if err != nil {
		t.Fatal(err)
	}
	if err := cfg.Set(config.KeyThemeMaterial, config.ThemeLight); err != nil {
		t.Fatal(err)
	}

	w := New(SettingsDeps{
		Config:     cfg,
		Plugins:    mgr,
		PluginsDir: pluginsDir,
		PluginStore: &plugin.StoreClient{
			URL:           srv.URL + "/catalog.json",
			GitHubAPIBase: srv.URL,
			Client:        srv.Client(),
		},
	})
	w.SelectPage(PagePlugin)

	if _, err := w.Plugins().FetchStore(context.Background()); err != nil {
		t.Fatalf("FetchStore: %v", err)
	}
	if _, err := w.Plugins().FetchStars(context.Background()); err != nil {
		t.Fatalf("FetchStars: %v", err)
	}

	tt := ui.NewTester(w.View(), 900, 960)
	t.Cleanup(tt.Close)
	tt.Frame()

	// Verify the 4 unified sections appear in exact Kubai Studio order:
	// [Installed Plugins, Plugin Store, Extensions, Browser Extensions].
	pluginPage := w.pagesByID[PagePlugin]
	wantSectionIDs := []string{
		sectionID(PagePlugin, "Installed Plugins"),
		sectionID(PagePlugin, "Plugin Store"),
		sectionID(PagePlugin, "Extensions"),
		sectionID(PagePlugin, "Browser Extensions"),
	}
	if len(pluginPage.Sections) != len(wantSectionIDs) {
		t.Fatalf("expected %d sections on PagePlugin, got %d (%+v)", len(wantSectionIDs), len(pluginPage.Sections), pluginPage.Sections)
	}
	for i, wantID := range wantSectionIDs {
		if pluginPage.Sections[i].ID != wantID {
			t.Fatalf("PagePlugin.Sections[%d].ID = %q, want %q", i, pluginPage.Sections[i].ID, wantID)
		}
	}
	for _, want := range []string{"Browser Extensions", "Safari Extension", "Chrome Web Store", "Firefox Add-ons"} {
		if !tt.HasText(want) {
			t.Errorf("expected Plugins page to display %q, texts=%v", want, tt.Texts())
		}
	}

	wantLeft := settingsSidebarWidth + settingsContentPadX
	wantRight := float32(900) - settingsContentPadX

	// Verify Installed Plugins Card and Installed Card row span full content width (NOT half-width).
	installedCardBox, ok := tt.Find("Installed Plugins Card")
	if !ok {
		t.Fatalf("missing Installed Plugins Card, texts=%v", tt.Texts())
	}
	assertDIPNear(t, "installedCardBox.Left", installedCardBox.X, wantLeft, 1.0)
	assertDIPNear(t, "installedCardBox.Right", installedCardBox.X+installedCardBox.W, wantRight, 1.0)

	installedCard, ok := tt.Find("Installed Card io.iina.ytdl")
	if !ok {
		t.Fatal("missing Installed Card io.iina.ytdl")
	}
	assertDIPNear(t, "installedCard.Left", installedCard.X, wantLeft+settingsCardBorderWidth, 1.0)
	assertDIPNear(t, "installedCard.Right", installedCard.X+installedCard.W, wantRight-settingsCardBorderWidth, 1.0)

	// Verify single-row unified Store toolbar (search + filter + sort on one horizontal row).
	searchRect, ok := tt.Find("Search Plugin Store")
	if !ok {
		t.Fatal("missing Search Plugin Store input")
	}
	filterRect, ok := tt.Find("Filter Plugins")
	if !ok {
		t.Fatal("missing Filter Plugins segmented control")
	}
	sortRect, ok := tt.Find("Sort Plugins")
	if !ok {
		t.Fatal("missing Sort Plugins select")
	}
	assertDIPNear(t, "storeToolbar.searchVsFilter.Y", searchRect.Y, filterRect.Y, 2.0)
	assertDIPNear(t, "storeToolbar.searchVsSort.Y", searchRect.Y, sortRect.Y, 2.0)

	// Verify store grid renders 2 equal-width columns side-by-side with equal row height.
	card0, ok := tt.Find("Store Card io.iina.ytdl")
	if !ok {
		t.Fatalf("missing Store Card io.iina.ytdl, texts=%v", tt.Texts())
	}
	card1, ok := tt.Find("Store Card dev.mhajder.iina-jellyfin")
	if !ok {
		t.Fatal("missing Store Card dev.mhajder.iina-jellyfin")
	}
	card2, ok := tt.Find("Store Card dev.faruk.iina-airplay")
	if !ok {
		t.Fatal("missing Store Card dev.faruk.iina-airplay")
	}

	assertDIPNear(t, "card0.Left", card0.X, wantLeft, 1.0)
	assertDIPNear(t, "card1.Right", card1.X+card1.W, wantRight, 1.0)
	assertDIPNear(t, "card0.Y vs card1.Y", card0.Y, card1.Y, 0.5)
	assertDIPNear(t, "card0.W vs card1.W", card0.W, card1.W, 1.0)
	assertDIPNear(t, "card0.H vs card1.H", card0.H, card1.H, 1.0)
	if card1.X <= card0.X+card0.W {
		t.Fatalf("expected card1 to sit to the right of card0: card0=%+v card1=%+v", card0, card1)
	}
	if card2.Y <= card0.Y+card0.H {
		t.Fatalf("expected card2 on row 2 below card0: card0=%+v card2=%+v", card0, card2)
	}

	// Verify GitHub repo addresses and formatted star counts are shown, while raw reverse-DNS IDs are omitted from card footers.
	for _, want := range []string{
		"github.com/iina/plugin-online-media",
		"github.com/mhajder/iina-jellyfin",
		"github.com/ozykhan/iina-airplay",
		"git.notfire.cc/notfire/iina-listenbrainz",
		"51",
		"1.2k",
		"50",
		"Official",
		"Installed",
	} {
		if !tt.HasText(want) {
			t.Errorf("expected Plugins page to display %q, texts=%v", want, tt.Texts())
		}
	}
	if slices.Contains(tt.Texts(), "dev.mhajder.iina-jellyfin") {
		t.Error("store card footer should not clutter UI with raw reverse-DNS bundle ID")
	}

	// Non-GitHub repo must not display a bogus star pill.
	if _, ok := tt.Find("Stars notfire/iina-listenbrainz"); ok {
		t.Error("non-GitHub repo should not render a GitHub star pill")
	}

	// Verify installed plugin row renders GitHub stars cleanly inside its bounds.
	installedStars, ok := tt.Find("Stars iina/plugin-online-media")
	if !ok {
		t.Fatal("missing Stars pill on Installed Card io.iina.ytdl")
	}
	if installedStars.X+installedStars.W > installedCard.X+installedCard.W-10 {
		t.Fatalf("installed card star pill overflowed card right edge: stars=%+v card=%+v", installedStars, installedCard)
	}

	// Clicking a GitHub repository chip opens the canonical HTTPS GitHub URL.
	if _, ok := scrollUntilVisible(tt, "Open github.com/mhajder/iina-jellyfin", 16); !ok {
		t.Fatal("Open github.com/mhajder/iina-jellyfin not found on Plugins page")
	}
	if err := tt.Click("Open github.com/mhajder/iina-jellyfin"); err != nil {
		t.Fatalf("click repo chip: %v", err)
	}
	if !slices.Contains(tt.OpenedURLs(), "https://github.com/mhajder/iina-jellyfin") {
		t.Fatalf("expected https://github.com/mhajder/iina-jellyfin in OpenedURLs, got %v", tt.OpenedURLs())
	}

	// Sorting by Most Stars puts Jellyfin (1,240 stars) first in row 1, col 1.
	w.Plugins().storeSort.Set(pluginSortStars)
	tt.Frame()
	jellySorted, ok := tt.Find("Store Card dev.mhajder.iina-jellyfin")
	if !ok {
		t.Fatal("missing Jellyfin card after Most Stars sort")
	}
	userscriptSorted, ok := tt.Find("Store Card io.iina.user-script")
	if !ok {
		t.Fatal("missing Userscript card after Most Stars sort")
	}
	if jellySorted.X >= userscriptSorted.X || jellySorted.Y > userscriptSorted.Y {
		t.Fatalf("expected Jellyfin (1240★) before Userscript (62★): jelly=%+v userscript=%+v", jellySorted, userscriptSorted)
	}

	// Filtering to Official keeps only iina/* entries.
	w.Plugins().storeFilter.Set(1)
	tt.Frame()
	if _, ok := tt.Find("Store Card dev.mhajder.iina-jellyfin"); ok {
		t.Fatal("community plugin should be hidden when Official filter is active")
	}
	if _, ok := tt.Find("Store Card io.iina.ytdl"); !ok {
		t.Fatal("official plugin Online Media should remain visible under Official filter")
	}

	// Search filters by repo slug as well as name/description.
	w.Plugins().storeFilter.Set(0)
	w.Plugins().storeQuery.Set("ozykhan")
	tt.Frame()
	if _, ok := tt.Find("Store Card dev.faruk.iina-airplay"); !ok {
		t.Fatal("expected AirPlay to match repo owner search query")
	}
	if _, ok := tt.Find("Store Card io.iina.ytdl"); ok {
		t.Fatal("expected Online Media to be filtered out by query 'ozykhan'")
	}
	w.Plugins().storeQuery.Set("")
	w.Plugins().storeSort.Set(pluginSortDefault)
	tt.Frame()

	assertReactiveClean(t, tt)

	// Optional PNG visual dump for manual inspection during development.
	if dumpDir := os.Getenv("BEEPLAYER_DUMP_PLUGIN_DIR"); dumpDir != "" {
		if err := os.MkdirAll(dumpDir, 0o755); err != nil {
			t.Fatal(err)
		}
		for _, mode := range []struct {
			name  string
			theme config.Theme
		}{
			{"light", config.ThemeLight},
			{"dark", config.ThemeDark},
		} {
			if err := cfg.Set(config.KeyThemeMaterial, mode.theme); err != nil {
				t.Fatal(err)
			}
			img := ui.Render(w.View(), 900, 980, 2)
			out := filepath.Join(dumpDir, "plugins_"+mode.name+".png")
			f, err := os.Create(out)
			if err != nil {
				t.Fatal(err)
			}
			if err := png.Encode(f, img); err != nil {
				_ = f.Close()
				t.Fatal(err)
			}
			_ = f.Close()
		}
	}

	// Verify single-row unified Store toolbar also fits on one line at minimum Settings window width (760px).
	minW := ui.NewTester(w.View(), 760, 960)
	t.Cleanup(minW.Close)
	minW.Frame()
	if sR, ok1 := minW.Find("Search Plugin Store"); !ok1 {
		t.Fatal("missing Search Plugin Store at 760px")
	} else if fR, ok2 := minW.Find("Filter Plugins"); !ok2 {
		t.Fatal("missing Filter Plugins at 760px")
	} else if oR, ok3 := minW.Find("Sort Plugins"); !ok3 {
		t.Fatal("missing Sort Plugins at 760px")
	} else {
		assertDIPNear(t, "storeToolbar760.searchVsFilter.Y", sR.Y, fR.Y, 2.0)
		assertDIPNear(t, "storeToolbar760.searchVsSort.Y", sR.Y, oR.Y, 2.0)
	}
	assertReactiveClean(t, minW)

	// Verify responsive collapse to 1 column at 720px width.
	narrow := ui.NewTester(w.View(), 720, 960)
	t.Cleanup(narrow.Close)
	narrow.Frame()
	n0, ok := narrow.Find("Store Card io.iina.ytdl")
	if !ok {
		t.Fatal("missing narrow Store Card io.iina.ytdl")
	}
	n1, ok := narrow.Find("Store Card dev.mhajder.iina-jellyfin")
	if !ok {
		t.Fatal("missing narrow Store Card dev.mhajder.iina-jellyfin")
	}
	assertDIPNear(t, "narrow.card0.X vs card1.X", n0.X, n1.X, 0.5)
	if n1.Y <= n0.Y+n0.H {
		t.Fatalf("expected 1-column stack at 720px width: n0=%+v n1=%+v", n0, n1)
	}
	assertReactiveClean(t, narrow)
}

func TestFormatStarCount(t *testing.T) {
	cases := map[int]string{
		0:       "0",
		1:       "1",
		51:      "51",
		999:     "999",
		1000:    "1k",
		1240:    "1.2k",
		12500:   "12.5k",
		1000000: "1m",
	}
	for n, want := range cases {
		if got := formatStarCount(n); got != want {
			t.Errorf("formatStarCount(%d) = %q, want %q", n, got, want)
		}
	}
	if got := formatExactInt(1240); got != "1,240" {
		t.Errorf("formatExactInt(1240) = %q, want 1,240", got)
	}
}

func TestPluginStoreConcurrentInstalls(t *testing.T) {
	// Build two valid .iinaplgz archives on disk.
	makeArchive := func(id, name string) []byte {
		src := t.TempDir()
		manifest := `{"name":"` + name + `","identifier":"` + id + `","version":"1.0.0","author":{"name":"Test"},"entry":"index.js"}`
		if err := os.WriteFile(filepath.Join(src, "Info.json"), []byte(manifest), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(src, "index.js"), []byte("// ok\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		out := filepath.Join(t.TempDir(), id+".iinaplgz")
		if err := plugin.PackPlugin(src, out); err != nil {
			t.Fatal(err)
		}
		data, err := os.ReadFile(out)
		if err != nil {
			t.Fatal(err)
		}
		return data
	}

	arcA := makeArchive("org.test.alpha", "Alpha")
	arcB := makeArchive("org.test.beta", "Beta")

	startedA := make(chan struct{})
	startedB := make(chan struct{})
	release := make(chan struct{})
	var onceA, onceB sync.Once

	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/catalog.json":
			_ = json.NewEncoder(w).Encode([]plugin.StoreEntry{
				{Name: "Alpha", ID: "org.test.alpha", URL: srv.URL + "/alpha.iinaplgz", Description: "First plugin"},
				{Name: "Beta", ID: "org.test.beta", URL: srv.URL + "/beta.iinaplgz", Description: "Second plugin"},
			})
		case "/alpha.iinaplgz":
			onceA.Do(func() { close(startedA) })
			<-release
			_, _ = w.Write(arcA)
		case "/beta.iinaplgz":
			onceB.Do(func() { close(startedB) })
			<-release
			_, _ = w.Write(arcB)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	pluginsDir := t.TempDir()
	mgr, err := plugin.NewManager(pluginsDir, plugin.InstanceOptions{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = mgr.Close() })

	cfg, err := config.OpenStore("")
	if err != nil {
		t.Fatal(err)
	}
	w := New(SettingsDeps{
		Config:      cfg,
		Plugins:     mgr,
		PluginsDir:  pluginsDir,
		PluginStore: &plugin.StoreClient{URL: srv.URL + "/catalog.json", Client: srv.Client()},
	})
	w.SelectPage(PagePlugin)
	if _, err := w.Plugins().FetchStore(context.Background()); err != nil {
		t.Fatalf("FetchStore: %v", err)
	}

	tt := ui.NewTester(w.View(), 900, 760)
	t.Cleanup(tt.Close)
	tt.Frame()

	// Start installing Alpha.
	if _, ok := scrollUntilVisible(tt, "Install Alpha", 10); !ok {
		t.Fatal("Install Alpha button not found")
	}
	if err := tt.Click("Install Alpha"); err != nil {
		t.Fatalf("click Install Alpha: %v", err)
	}
	select {
	case <-startedA:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for Alpha download to start")
	}
	tt.Frame()

	// While Alpha is still installing, Beta's Install button must remain enabled and start concurrently.
	if _, ok := scrollUntilVisible(tt, "Install Beta", 6); !ok {
		t.Fatal("Install Beta button not found")
	}
	if err := tt.Click("Install Beta"); err != nil {
		t.Fatalf("click Install Beta while Alpha is installing: %v", err)
	}
	select {
	case <-startedB:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for Beta download to start concurrently")
	}
	tt.Frame()

	if !w.Plugins().installingIDs.Peek()["org.test.alpha"] || !w.Plugins().installingIDs.Peek()["org.test.beta"] {
		t.Fatalf("expected both Alpha and Beta to be installing concurrently, got %v", w.Plugins().installingIDs.Peek())
	}

	// Release both downloads and verify both complete and clear installing state.
	close(release)
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		tt.Frame()
		if len(w.Plugins().installingIDs.Peek()) == 0 && len(mgr.Plugins()) == 2 {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	tt.Frame()
	if got := len(mgr.Plugins()); got != 2 {
		t.Fatalf("expected 2 installed plugins after concurrent install, got %d", got)
	}
	if got := len(w.Plugins().installingIDs.Peek()); got != 0 {
		t.Fatalf("expected installingIDs to be empty after completion, got %v", w.Plugins().installingIDs.Peek())
	}
	assertReactiveClean(t, tt)
}
