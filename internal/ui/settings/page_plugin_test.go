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

func openInstalledPluginDetails(t *testing.T, tt *ui.Tester, name string) {
	t.Helper()
	if err := tt.Click(name); err != nil {
		t.Fatalf("open plugin details by clicking card %q: %v", name, err)
	}
	tt.Advance(200 * time.Millisecond)
}

func TestPluginBrowserTabs(t *testing.T) {
	chooseFilter := func(t *testing.T, tt *ui.Tester, name string) {
		t.Helper()
		clickSelectOption(t, tt, "Filter Plugins", name)
		tt.Advance(200 * time.Millisecond)
	}
	checkToolbar := func(t *testing.T, tt *ui.Tester) {
		t.Helper()
		search, haveSearch := tt.Find("Search Plugin Store")
		filter, haveFilter := tt.Find("Filter Plugins")
		tabs, haveTabs := tt.Find("Plugin category")
		if !haveSearch || !haveFilter || !haveTabs || search.X+search.W > filter.X || search.Y+search.H > tabs.Y {
			t.Fatalf("expected search and filter above categories, got search=%v filter=%v tabs=%v", search, filter, tabs)
		}
		assertDIPNear(t, "filter beside search", search.Y, filter.Y, 1)
	}
	clickTab := func(t *testing.T, tt *ui.Tester, name string) {
		t.Helper()
		tab, ok := tt.AccessByRole(ui.RoleTab, name)
		if !ok || tab.Offscreen {
			t.Fatalf("missing visible tab %q", name)
		}
		tt.ClickAt(tab.Bounds.Center())
		tt.Frame()
	}

	t.Run("user sees only populated tabs after installing the first local package", func(t *testing.T) {
		// Given an empty plugin directory and no store listings.
		w, _, tt, pack, open, click := pluginCompatibilityFixture(t)
		if _, ok := tt.AccessByRole(ui.RoleTabList, "Plugin category"); ok {
			t.Error("empty plugin page shows a category bar")
		}
		click("Install…")
		for _, action := range []string{"Install package…", "Load dev folder…"} {
			if button, ok := tt.AccessByRole(ui.RoleButton, action); !ok || button.Disabled {
				t.Fatalf("empty page does not offer %q", action)
			}
		}
		click("Install…")

		// When the user installs a package and opens Local.
		open(pack("1.0.0", "api.example.com"))
		click("Install Cinema")
		waitForPluginText(t, tt, "Uninstall")
		w.ClosePluginDialog()
		tt.Advance(250 * time.Millisecond)
		checkToolbar(t, tt)

		// Then only populated functional categories are tabs. Status and origin live in the menu.
		for _, name := range []string{"All", "Playback"} {
			if _, ok := tt.AccessByRole(ui.RoleTab, name); !ok {
				t.Errorf("missing tab %q", name)
			}
		}
		for _, name := range []string{"Installed", "Enabled", "Disabled", "Development", "Local", "Other Sources", "Scrapers"} {
			if _, ok := tt.AccessByRole(ui.RoleTab, name); ok {
				t.Errorf("unexpected tab %q", name)
			}
		}
		click("Filter Plugins")
		for _, name := range []string{"Installed", "Local"} {
			if _, ok := tt.AccessByRole(ui.RoleListItem, name); !ok {
				t.Errorf("missing filter %q", name)
			}
		}
		for _, name := range []string{"All", "Official", "Enabled", "Disabled", "Development"} {
			if _, ok := tt.AccessByRole(ui.RoleListItem, name); ok {
				t.Errorf("unexpected filter %q", name)
			}
		}
		click("Local")
		tt.Advance(200 * time.Millisecond)
		if _, ok := tt.Find("Installed Card " + dialogPluginID); !ok {
			t.Fatal("missing local package")
		}

		// A search miss keeps the user in Local so clearing the query restores the package.
		click("Search Plugin Store")
		tt.Type("absent")
		tt.Frame()
		if !tt.HasText("Local") || !tt.HasText("No matching plugins found") {
			t.Fatal("search should show an empty result inside Local")
		}
		click("Clear Store Search")
		if _, ok := tt.Find("Installed Card " + dialogPluginID); !ok {
			t.Fatal("clearing the search did not restore the local package")
		}

		// On a narrow screen, a swipe goes directly to the next populated category.
		tt.Resize(360, 800)
		tt.Advance(250 * time.Millisecond)
		checkToolbar(t, tt)
		content, ok := tt.Find("Plugins Browser Content")
		if !ok {
			t.Fatal("missing compact plugin list")
		}
		from := content.Center()
		to := ui.Point{X: from.X - content.W/3, Y: from.Y}
		tt.FingerDown(from)
		tt.FingerMove(ui.Point{X: (from.X + to.X) / 2, Y: from.Y})
		tt.FingerMove(to)
		tt.FingerUp(to)
		tt.Advance(250 * time.Millisecond)
		if tab, ok := tt.AccessByRole(ui.RoleTab, "Playback"); !ok || !tab.Selected || tab.Offscreen {
			t.Fatal("swipe did not skip empty categories or reveal the selected tab")
		}
		chooseFilter(t, tt, "Clear Filters")
		clickSelectOption(t, tt, "Sort Plugins", "Most Downloads")
		tt.Advance(200 * time.Millisecond)
		checkToolbar(t, tt)
		sort, ok := tt.Find("Sort Plugins")
		search, _ := tt.Find("Search Plugin Store")
		if !ok || sort.X+sort.W > 360 {
			t.Fatalf("compact toolbar does not fit on one line: search=%v sort=%v", search, sort)
		}
		assertDIPNear(t, "compact sort beside search", search.Y, sort.Y, 1)
		assertReactiveClean(t, tt)
	})

	t.Run("user can uninstall the last installed plugin from the Installed filter", func(t *testing.T) {
		w, mgr, tt, _, _, _ := pluginCompatibilityFixture(t)
		if err := w.Plugins().InstallLocal(presentationPackage(t)); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		chooseFilter(t, tt, "Installed")
		if err := w.Plugins().Uninstall(mgr.Plugin("org.example.gallery")); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		if _, ok := tt.AccessByRole(ui.RoleTabList, "Plugin category"); ok {
			t.Fatal("removing the last package should hide the entire tab bar")
		}
		assertReactiveClean(t, tt)
	})

	t.Run("user can switch between local and development plugins as folders are linked and removed", func(t *testing.T) {
		// Given a local install also listed in the store and a store-only source.
		dir, checkout := t.TempDir(), t.TempDir()
		const localID, devID = "org.example.cinema", "org.example.scraper.demo"
		writeTestPluginBundle(t, dir, localID+".beeplugin", map[string]any{
			"identifier": localID, "name": "Cinema", "version": "1.0.0", "entry": "index.js", "author": map[string]string{"name": "Example"},
		}, nil)
		writeTestPluginBundle(t, checkout, ".", map[string]any{
			"identifier": devID, "name": "Test Scraper", "version": "1.0.0", "entry": "index.js", "author": map[string]string{"name": "Example"},
		}, nil)
		mgr, err := plugin.NewManager(dir, plugin.InstanceOptions{})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = mgr.Close() })
		if err := mgr.SetInstallOrigin(localID, plugin.OriginLocal); err != nil {
			t.Fatal(err)
		}
		store := &plugin.StoreClient{BundledEntries: []plugin.StoreEntry{
			{ID: localID, Name: "Cinema"}, {ID: "org.example.source.demo", Name: "Video Source"},
		}}
		w := New(SettingsDeps{Plugins: mgr, PluginsDir: dir, PluginStore: store})
		t.Cleanup(w.Close)
		w.SelectPage(PagePlugin)
		tt := ui.NewTester(w.View(), 1200, 800)
		t.Cleanup(tt.Close)
		tt.Frame()

		// When the user links a development folder while viewing Local.
		chooseFilter(t, tt, "Local")
		if _, err := mgr.LoadDevelopment(checkout); err != nil {
			t.Fatal(err)
		}
		w.Plugins().RefreshInstalled()
		tt.Frame()

		// Then Local stays selected and each status and origin shows just its own cards.
		checkFiltered := func(name, want, other string) {
			t.Helper()
			if _, ok := tt.Find("Installed Card " + want); !ok {
				t.Fatalf("%s missing %s", name, want)
			}
			for _, label := range []string{"Installed Card " + other, "Plugin Store Grid", "Sort Plugins"} {
				if _, ok := tt.Find(label); ok {
					t.Errorf("%s unexpectedly shows %s", name, label)
				}
			}
		}
		checkFiltered("Local", localID, devID)
		// All origins share one grid and participate in the same sort.
		chooseFilter(t, tt, "Clear Filters")
		clickSelectOption(t, tt, "Sort Plugins", "Name (A–Z)")
		tt.Advance(200 * time.Millisecond)
		grid, haveGrid := tt.Find("Plugin Store Grid")
		local, haveLocal := tt.Find("Store Card " + localID)
		dev, haveDev := tt.Find("Installed Card " + devID)
		source, haveSource := tt.Find("Store Card org.example.source.demo")
		if !haveGrid || !haveLocal || !haveDev || !haveSource || !grid.Contains(local.Center()) || !grid.Contains(dev.Center()) || !grid.Contains(source.Center()) {
			t.Fatalf("expected installed and store plugins in one grid, grid=%v local=%v dev=%v source=%v", grid, local, dev, source)
		}
		if _, duplicate := tt.Find("Installed Card " + localID); duplicate || slices.Contains(tt.Texts(), "Installed Plugins") || slices.Contains(tt.Texts(), "Plugin Store") {
			t.Fatal("the mixed grid repeated an installed plugin or its section heading")
		}
		if dev.Y > source.Y || (dev.Y == source.Y && dev.X >= source.X) {
			t.Fatal("name sort should put Test Scraper ahead of Video Source")
		}
		chooseFilter(t, tt, "Installed")
		if _, ok := tt.AccessByRole(ui.RoleTab, "Other Sources"); ok {
			t.Fatal("uninstalled source created an empty category under Installed")
		}
		clickTab(t, tt, "Scrapers")
		checkFiltered("Installed scrapers", devID, localID)
		chooseFilter(t, tt, "Clear Filters")
		if tab, ok := tt.AccessByRole(ui.RoleTab, "Scrapers"); !ok || !tab.Selected {
			t.Fatal("clearing the filter also cleared the category")
		}
		chooseFilter(t, tt, "Development")
		checkFiltered("Development", devID, localID)

		// When the last development folder is removed, its tabs vanish and All is usable.
		openInstalledPluginDetails(t, tt, "Installed Card "+devID)
		if err := tt.Click("Unload folder Test Scraper"); err != nil {
			t.Fatal(err)
		}
		waitForPluginText(t, tt, "Store Card org.example.source.demo")
		if tab, ok := tt.AccessByRole(ui.RoleTab, "All"); !ok || !tab.Selected {
			t.Fatal("removing the selected origin did not return to All")
		}
		if _, ok := tt.AccessByRole(ui.RoleTab, "Scrapers"); ok {
			t.Fatal("empty category remained after unloading the folder")
		}
		clickTab(t, tt, "Other Sources")
		if _, ok := tt.Find("Store Card org.example.source.demo"); !ok {
			t.Fatal("missing source from the catalog")
		}
		if _, ok := tt.Find("Store Card " + localID); ok {
			t.Fatal("Sources also shows a playback plugin")
		}
		assertReactiveClean(t, tt)
	})

	t.Run("user can remove a broken package without an Installed filter", func(t *testing.T) {
		// Given the only package on disk has no manifest.
		dir := t.TempDir()
		const name = "broken.beeplugin"
		if err := os.Mkdir(filepath.Join(dir, name), 0o700); err != nil {
			t.Fatal(err)
		}
		mgr, err := plugin.NewManager(dir, plugin.InstanceOptions{})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = mgr.Close() })
		store := &plugin.StoreClient{}
		w := New(SettingsDeps{Plugins: mgr, PluginsDir: dir, PluginStore: store})
		t.Cleanup(w.Close)
		w.SelectPage(PagePlugin)
		tt := ui.NewTester(w.View(), 960, 800)
		t.Cleanup(tt.Close)
		tt.Frame()
		if !tt.HasText(name) || tt.HasText("No matching plugins found") {
			t.Fatal("empty page should show recovery for the broken package")
		}

		// When the store adds its first listing.
		store.BundledEntries = []plugin.StoreEntry{{ID: "org.example.source.demo", Name: "Sample Source"}}
		if _, err := w.Plugins().FetchStore(t.Context()); err != nil {
			t.Fatal(err)
		}
		tt.Frame()

		// Then only catalog tabs appear and the recovery action remains available.
		if _, ok := tt.Find("Filter Plugins"); ok {
			t.Fatal("broken package produced an empty filter menu")
		}
		if _, ok := tt.AccessByRole(ui.RoleTab, "Other Sources"); !ok {
			t.Fatal("store refresh did not reveal Other Sources")
		}
		for range 2 { // Request removal, then confirm.
			if err := tt.Click("Remove " + name); err != nil {
				t.Fatal(err)
			}
		}
		tt.Frame()
		if tt.HasText(name) || !tt.HasText("Sample Source") {
			t.Fatal("removing the broken package should leave the store listing")
		}
		assertReactiveClean(t, tt)
	})
}

func TestPluginStoreGridCardsAndGitHubStars(t *testing.T) {
	if unsup := githubMarkSVG.Unsupported(); len(unsup) != 0 {
		t.Fatalf("githubMarkSVG has unsupported SVG features: %v", unsup)
	}
	if unsup := starFilledSVG.Unsupported(); len(unsup) != 0 {
		t.Fatalf("starFilledSVG has unsupported SVG features: %v", unsup)
	}

	// Mock catalog + GitHub Search & Releases API server.
	catalogDownloads := 3800
	catalog := []plugin.StoreEntry{
		{
			Name:        "Online Media",
			ID:          "example.plugin.ytdl",
			URL:         "https://github.com/test-catalog/plugin-online-media",
			Description: "Play online media using yt-dlp.",
			Official:    true,
		},
		{
			Name:        "Jellyfin",
			ID:          "test.media.jellyfin",
			URL:         "https://github.com/test-owner/jellyfin",
			Description: "Browse and stream your Jellyfin media library with synced watch progress and subtitle tracks.",
		},
		{
			Name:        "AirPlay",
			ID:          "test.media.airplay",
			URL:         "https://github.com/test-airplay/airplay",
			Description: "Cast the current file to an Apple TV over AirPlay; the player stays the remote.",
		},
		{
			Name:        "Danmaku Cosmos",
			ID:          "com.karappo-yu.danmaku-cosmos",
			URL:         "https://github.com/test-owner/danmaku-cosmos",
			Description: "Niconico/Bilibili danmaku with CSS/Canvas dual rendering, Comment Art support.",
		},
		{
			Name:        "ListenBrainz",
			ID:          "cc.notfire.listenbrainz",
			URL:         "https://git.notfire.cc/test-owner/listenbrainz",
			Description: "Scrobble your music playback directly to ListenBrainz.",
			Downloads:   &catalogDownloads,
			Version:     "1.0.4",
			License:     "GPL-3.0",
		},
		{
			Name:        "Userscript",
			ID:          "example.plugin.user-script",
			URL:         "https://github.com/test-catalog/plugin-userscript",
			Description: "Run user scripts.",
		},
	}
	type mockRepo struct {
		stars     int
		forks     int
		downloads int
		version   string
		license   string
		pushedAt  string
	}
	now := time.Now().UTC()
	mockRepos := map[string]mockRepo{
		"test-catalog/plugin-online-media": {
			stars: 51, forks: 14, downloads: 18400, version: "v1.2.0", license: "MIT",
			pushedAt: now.Add(-48 * time.Hour).Format(time.RFC3339),
		},
		"test-owner/jellyfin": {
			stars: 1240, forks: 84, downloads: 42500, version: "v1.4.2", license: "MIT",
			pushedAt: now.Add(-6 * time.Hour).Format(time.RFC3339),
		},
		"test-airplay/airplay": {
			stars: 50, forks: 7, downloads: 9600, version: "v0.9.1", license: "Apache-2.0",
			pushedAt: now.Add(-20 * 24 * time.Hour).Format(time.RFC3339),
		},
		"test-owner/danmaku-cosmos": {
			stars: 22, forks: 3, downloads: 1520, version: "v2.0.0", license: "MIT",
			pushedAt: now.Add(-60 * 24 * time.Hour).Format(time.RFC3339),
		},
		"test-catalog/plugin-userscript": {
			stars: 62, forks: 11, downloads: 6400, version: "v1.1.0", license: "GPL-3.0",
			pushedAt: now.Add(-120 * 24 * time.Hour).Format(time.RFC3339),
		},
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/catalog.json":
			_ = json.NewEncoder(w).Encode(catalog)
		case r.URL.Path == "/search/repositories":
			q := r.URL.Query().Get("q")
			type lic struct {
				SPDXID string `json:"spdx_id"`
			}
			type item struct {
				FullName        string `json:"full_name"`
				StargazersCount int    `json:"stargazers_count"`
				ForksCount      int    `json:"forks_count"`
				PushedAt        string `json:"pushed_at"`
				License         *lic   `json:"license,omitempty"`
			}
			var items []item
			for _, f := range strings.Fields(q) {
				if slug, ok := strings.CutPrefix(f, "repo:"); ok {
					if m, exists := mockRepos[strings.ToLower(slug)]; exists {
						it := item{
							FullName:        slug,
							StargazersCount: m.stars,
							ForksCount:      m.forks,
							PushedAt:        m.pushedAt,
						}
						if m.license != "" {
							it.License = &lic{SPDXID: m.license}
						}
						items = append(items, it)
					}
				}
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"items": items})
		case strings.HasPrefix(r.URL.Path, "/repos/") && strings.HasSuffix(r.URL.Path, "/releases"):
			slug := strings.TrimPrefix(r.URL.Path, "/repos/")
			slug = strings.TrimSuffix(slug, "/releases")
			if m, exists := mockRepos[strings.ToLower(slug)]; exists && m.downloads > 0 {
				_ = json.NewEncoder(w).Encode([]map[string]any{
					{
						"tag_name":     m.version,
						"published_at": m.pushedAt,
						"assets":       []map[string]any{{"download_count": m.downloads}},
					},
				})
				return
			}
			_ = json.NewEncoder(w).Encode([]map[string]any{})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	// Create one installed plugin bundle on disk so installed grid cards are tested too.
	pluginsDir := t.TempDir()
	bundleDir := filepath.Join(pluginsDir, "example.plugin.ytdl.beeplugin")
	if err := os.MkdirAll(bundleDir, 0o700); err != nil {
		t.Fatal(err)
	}
	manifestJSON := `{"beeplayerApiVersion":1,
		"name": "Online Media",
		"identifier": "example.plugin.ytdl",
		"version": "1.2.0",
		"author": {"name": "Test Author"},
		"description": "Play online media using yt-dlp.",
		"entry": "index.js",
		"ghRepo": "test-catalog/plugin-online-media",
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
	if _, err := w.Plugins().FetchRepoStats(context.Background()); err != nil {
		t.Fatalf("FetchRepoStats: %v", err)
	}

	tt := ui.NewTester(w.View(), 900, 960)
	t.Cleanup(tt.Close)
	tt.Frame()

	// Verify the unified plugin page sections (Plugins browser + Developer/UI Slots).
	pluginPage := w.pagesByID[PagePlugin]
	wantSectionIDs := []string{
		sectionID(PagePlugin, "Plugins"),
		sectionID(PagePlugin, "UI Slots & Overrides"),
	}
	if len(pluginPage.Sections) != len(wantSectionIDs) {
		t.Fatalf("expected %d sections on PagePlugin, got %d (%+v)", len(wantSectionIDs), len(pluginPage.Sections), pluginPage.Sections)
	}
	for i, wantID := range wantSectionIDs {
		if pluginPage.Sections[i].ID != wantID {
			t.Fatalf("PagePlugin.Sections[%d].ID = %q, want %q", i, pluginPage.Sections[i].ID, wantID)
		}
	}

	wantLeft := settingsSidebarWidth + settingsContentPadX
	wantRight := float32(900) - settingsContentPadX

	// Verify single-row unified Store toolbar (search + filter + sort on one horizontal row).
	searchRect, ok := tt.Find("Search Plugin Store")
	if !ok {
		t.Fatal("missing Search Plugin Store input")
	}
	filterRect, ok := tt.Find("Filter Plugins")
	if !ok {
		t.Fatal("missing plugin filter menu")
	}
	sortRect, ok := tt.Find("Sort Plugins")
	if !ok {
		t.Fatal("missing Sort Plugins select")
	}
	assertDIPNear(t, "storeToolbar.searchVsFilter.Y", searchRect.Y, filterRect.Y, 2.0)
	assertDIPNear(t, "storeToolbar.searchVsSort.Y", searchRect.Y, sortRect.Y, 2.0)

	// Verify store grid renders 2 equal-width columns side-by-side with equal row height.
	card0, ok := tt.Find("Store Card example.plugin.ytdl")
	if !ok {
		t.Fatalf("missing Store Card example.plugin.ytdl, texts=%v", tt.Texts())
	}
	card1, ok := tt.Find("Store Card test.media.jellyfin")
	if !ok {
		t.Fatal("missing Store Card test.media.jellyfin")
	}
	card2, ok := tt.Find("Store Card test.media.airplay")
	if !ok {
		t.Fatal("missing Store Card test.media.airplay")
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

	// Verify GitHub repo addresses, formatted star & download counts, versions, and licenses are shown,
	// while raw reverse-DNS IDs are omitted from card footers.
	for _, want := range []string{
		"github.com/test-catalog/plugin-online-media",
		"github.com/test-owner/jellyfin",
		"github.com/test-airplay/airplay",
		"git.notfire.cc/test-owner/listenbrainz",
		"51",
		"1.2k",
		"50",
		"18.4k",
		"42.5k",
		"9.6k",
		"3.8k",
		"v1.4.2",
		"MIT",
		"Official",
		"Installed",
	} {
		if !tt.HasText(want) {
			t.Errorf("expected Plugins page to display %q, texts=%v", want, tt.Texts())
		}
	}
	if slices.Contains(tt.Texts(), "test.media.jellyfin") {
		t.Error("store card footer should not clutter UI with raw reverse-DNS bundle ID")
	}

	// Verify installed and uninstalled store cards place unified-height status/action buttons in the bottom-right.
	badge0, ok := tt.Find("Plugin Installed Badge example.plugin.ytdl")
	if !ok || !card0.Contains(badge0.Center()) || badge0.Center().Y <= card0.Center().Y || badge0.Center().X <= card0.Center().X {
		t.Fatalf("expected Plugin Installed Badge in bottom-right of installed store card0: found=%v badge=%+v card0=%+v", ok, badge0, card0)
	}
	installBtn1, ok := tt.Find("Store Install test.media.jellyfin")
	if !ok || !card1.Contains(installBtn1.Center()) || installBtn1.Center().Y <= card1.Center().Y || installBtn1.Center().X <= card1.Center().X {
		t.Fatalf("expected Install button in bottom-right of uninstalled store card1: found=%v btn=%+v card1=%+v", ok, installBtn1, card1)
	}
	assertDIPNear(t, "card0.installedBadge.Height == card1.installBtn.Height", badge0.H, installBtn1.H, 0.5)

	// Non-GitHub repo must not display a bogus star pill, but catalog downloads pill is shown.
	if _, ok := tt.Find("Stars test-owner/listenbrainz"); ok {
		t.Error("non-GitHub repo should not render a GitHub star pill")
	}
	if _, ok := tt.Find("Downloads cc.notfire.listenbrainz"); !ok {
		t.Error("expected catalog-provided Downloads pill for non-GitHub ListenBrainz plugin")
	}

	// Use the Installed filter and verify installed card grid, actions, and local origin badge.
	if err := mgr.SetInstallOrigin("example.plugin.ytdl", plugin.OriginLocal); err != nil {
		t.Fatal(err)
	}
	w.Plugins().RefreshInstalled()
	w.Plugins().storeFilter.Set(pluginFilterInstalled)
	tt.Frame()

	installedCardBox, ok := tt.Find("Installed Plugins Grid")
	if !ok {
		t.Fatalf("missing Installed Plugins Grid on Installed filter, texts=%v", tt.Texts())
	}
	assertDIPNear(t, "installedCardBox.Left", installedCardBox.X, wantLeft, 1.0)
	assertDIPNear(t, "installedCardBox.Right", installedCardBox.X+installedCardBox.W, wantRight, 1.0)

	installedCard, ok := tt.Find("Installed Card example.plugin.ytdl")
	if !ok {
		t.Fatal("missing Installed Card example.plugin.ytdl on Installed filter")
	}
	assertDIPNear(t, "installedCard.Left", installedCard.X, wantLeft, 1.0)
	assertDIPNear(t, "installedCard.Width", installedCard.W, (wantRight-wantLeft-pluginGridGap)/2, 1.0)
	if _, ok := tt.Find("Plugin Origin Local example.plugin.ytdl"); !ok {
		t.Fatalf("expected Local install origin badge on installed card, texts=%v", tt.Texts())
	}
	if badge, ok := tt.Find("Plugin Installed Badge example.plugin.ytdl"); !ok || !installedCard.Contains(badge.Center()) || badge.Center().Y <= installedCard.Center().Y || badge.Center().X <= installedCard.Center().X {
		t.Fatalf("expected Plugin Installed Badge in bottom-right of installed card: found=%v badge=%+v card=%+v", ok, badge, installedCard)
	}

	if _, ok := tt.Find("Enable Online Media"); ok {
		t.Fatal("the installed card still offers an enable switch")
	}
	// Clicking the installed card directly opens the plugin details dialog without a separate Details button.
	if err := tt.Click("Installed Card example.plugin.ytdl"); err != nil {
		t.Fatalf("click Installed Card example.plugin.ytdl: %v", err)
	}
	tt.Advance(200 * time.Millisecond)
	panel, ok := tt.Find("Plugin Dialog")
	if !ok {
		t.Fatal("missing plugin dialog")
	}
	for _, label := range []string{
		"Stars test-catalog/plugin-online-media", "Downloads test-catalog/plugin-online-media", "Advanced information",
		"Reload Online Media", "DevTool Online Media", "Uninstall Online Media",
	} {
		control, ok := tt.Find(label)
		if !ok || control.X < panel.X || control.X+control.W > panel.X+panel.W || control.Y+control.H > panel.Y+panel.H {
			t.Fatalf("expected %q inside plugin details: found=%v control=%+v panel=%+v", label, ok, control, panel)
		}
	}
	tt.Key(0, ui.KeyEscape)
	tt.Advance(200 * time.Millisecond)

	// Clear the Installed filter to browse the store.
	w.Plugins().storeFilter.Set(pluginFilterNone)
	tt.Frame()

	// Clicking a GitHub repository chip opens the canonical HTTPS GitHub URL without opening the details dialog.
	if _, ok := scrollUntilVisible(tt, "Open github.com/test-owner/jellyfin", 16); !ok {
		t.Fatal("Open github.com/test-owner/jellyfin not found on Plugins page")
	}
	if err := tt.Click("Open github.com/test-owner/jellyfin"); err != nil {
		t.Fatalf("click repo chip: %v", err)
	}
	if !slices.Contains(tt.OpenedURLs(), "https://github.com/test-owner/jellyfin") {
		t.Fatalf("expected https://github.com/test-owner/jellyfin in OpenedURLs, got %v", tt.OpenedURLs())
	}
	if _, ok := tt.Find("Plugin Dialog"); ok {
		t.Fatal("clicking repo chip should not open Plugin Dialog")
	}

	// Clicking a store card directly opens its details dialog.
	if err := tt.Click("Store Card test.media.jellyfin"); err != nil {
		t.Fatalf("click Store Card test.media.jellyfin: %v", err)
	}
	tt.Advance(200 * time.Millisecond)
	if _, ok := tt.Find("Plugin Dialog"); !ok {
		t.Fatal("clicking Store Card should open Plugin Dialog")
	}
	tt.Key(0, ui.KeyEscape)
	tt.Advance(200 * time.Millisecond)

	// Sorting by Most Stars puts Jellyfin (1,240 stars) first in row 1, col 1.
	w.Plugins().storeSort.Set(pluginSortStars)
	tt.Frame()
	jellySorted, ok := tt.Find("Store Card test.media.jellyfin")
	if !ok {
		t.Fatal("missing Jellyfin card after Most Stars sort")
	}
	userscriptSorted, ok := tt.Find("Store Card example.plugin.user-script")
	if !ok {
		t.Fatal("missing Userscript card after Most Stars sort")
	}
	if jellySorted.X >= userscriptSorted.X || jellySorted.Y > userscriptSorted.Y {
		t.Fatalf("expected Jellyfin (1240★) before Userscript (62★): jelly=%+v userscript=%+v", jellySorted, userscriptSorted)
	}

	// Sorting by Most Downloads puts Jellyfin (42.5k) before Online Media (18.4k).
	w.Plugins().storeSort.Set(pluginSortDownloads)
	tt.Frame()
	jellyDL, ok := tt.Find("Store Card test.media.jellyfin")
	if !ok {
		t.Fatal("missing Jellyfin card after Most Downloads sort")
	}
	onlineMediaDL, ok := tt.Find("Store Card example.plugin.ytdl")
	if !ok {
		t.Fatal("missing Online Media card after Most Downloads sort")
	}
	if jellyDL.X >= onlineMediaDL.X || jellyDL.Y > onlineMediaDL.Y {
		t.Fatalf("expected Jellyfin (42.5k downloads) before Online Media (18.4k downloads): jelly=%+v onlineMedia=%+v", jellyDL, onlineMediaDL)
	}

	// Sorting by Recently Updated puts Jellyfin (6h ago) before Online Media (2d ago).
	w.Plugins().storeSort.Set(pluginSortUpdated)
	tt.Frame()
	jellyUpd, ok := tt.Find("Store Card test.media.jellyfin")
	if !ok {
		t.Fatal("missing Jellyfin card after Recently Updated sort")
	}
	onlineMediaUpd, ok := tt.Find("Store Card example.plugin.ytdl")
	if !ok {
		t.Fatal("missing Online Media card after Recently Updated sort")
	}
	if jellyUpd.X >= onlineMediaUpd.X || jellyUpd.Y > onlineMediaUpd.Y {
		t.Fatalf("expected Jellyfin (6h ago) before Online Media (2d ago): jelly=%+v onlineMedia=%+v", jellyUpd, onlineMediaUpd)
	}

	// Filtering by functional category tabs (Media Servers vs Playback).
	w.Plugins().storeCategory.Set(storeCategoryMediaServer)
	tt.Frame()
	if _, ok := tt.Find("Store Card test.media.jellyfin"); !ok {
		t.Fatal("expected Jellyfin under Media Servers category")
	}
	if _, ok := tt.Find("Store Card test.media.airplay"); ok {
		t.Fatal("AirPlay should not appear under Media Servers category")
	}
	w.Plugins().storeCategory.Set(storeCategoryPlayback)
	tt.Frame()
	if _, ok := tt.Find("Store Card test.media.airplay"); !ok {
		t.Fatal("expected AirPlay under Playback category")
	}
	if _, ok := tt.Find("Store Card test.media.jellyfin"); ok {
		t.Fatal("Jellyfin should not appear under Playback category")
	}
	w.Plugins().storeCategory.Set(storeAll)
	tt.Frame()

	// Search covers both community and official listings, including repository slugs.
	w.Plugins().storeQuery.Set("test-airplay")
	tt.Frame()
	if _, ok := tt.Find("Store Card test.media.airplay"); !ok {
		t.Fatal("expected AirPlay to match repo owner search query")
	}
	if _, ok := tt.Find("Store Card example.plugin.ytdl"); ok {
		t.Fatal("expected Online Media to be filtered out by query 'test-airplay'")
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
	n0, ok := narrow.Find("Store Card example.plugin.ytdl")
	if !ok {
		t.Fatal("missing narrow Store Card example.plugin.ytdl")
	}
	n1, ok := narrow.Find("Store Card test.media.jellyfin")
	if !ok {
		t.Fatal("missing narrow Store Card test.media.jellyfin")
	}
	assertDIPNear(t, "narrow.card0.X vs card1.X", n0.X, n1.X, 0.5)
	if n1.Y <= n0.Y+n0.H {
		t.Fatalf("expected 1-column stack at 720px width: n0=%+v n1=%+v", n0, n1)
	}
	w.Plugins().storeFilter.Set(pluginFilterInstalled)
	narrow.Frame()
	narrowInstalled, ok := narrow.Find("Installed Card example.plugin.ytdl")
	if !ok {
		t.Fatal("missing narrow installed card")
	}
	assertDIPNear(t, "narrow.installedCard.Width", narrowInstalled.W, n0.W, 1.0)
	w.Plugins().storeFilter.Set(pluginFilterNone)
	narrow.Frame()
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

func TestPluginStoreCanceledChecks(t *testing.T) {
	// Build two valid .beeplugin archives on disk.
	makeArchive := func(id, name string) []byte {
		src := t.TempDir()
		manifest := `{"beeplayerApiVersion":1,"name":"` + name + `","identifier":"` + id + `","version":"1.0.0","author":{"name":"Test"},"entry":"index.js"}`
		if err := os.WriteFile(filepath.Join(src, "Info.json"), []byte(manifest), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(src, "index.js"), []byte("// ok\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		out := filepath.Join(t.TempDir(), id+".beeplugin")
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
	var onceA, onceB, onceRelease sync.Once
	releaseDownloads := func() { onceRelease.Do(func() { close(release) }) }

	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/catalog.json":
			_ = json.NewEncoder(w).Encode([]plugin.StoreEntry{
				{Name: "Alpha", ID: "org.test.alpha", URL: srv.URL + "/alpha.beeplugin", Description: "First plugin"},
				{Name: "Beta", ID: "org.test.beta", URL: srv.URL + "/beta.beeplugin", Description: "Second plugin"},
			})
		case "/alpha.beeplugin":
			onceA.Do(func() { close(startedA) })
			<-release
			_, _ = w.Write(arcA)
		case "/beta.beeplugin":
			onceB.Do(func() { close(startedB) })
			<-release
			_, _ = w.Write(arcB)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	defer releaseDownloads()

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
	if _, ok := scrollUntilVisible(tt, "Store Card org.test.alpha", 10); !ok {
		t.Fatal("Store Card Alpha not found")
	}
	openInstalledPluginDetails(t, tt, "Alpha")
	if err := tt.Click("Check compatibility"); err != nil {
		t.Fatalf("click Check compatibility: %v", err)
	}
	select {
	case <-startedA:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for Alpha download to start")
	}
	tt.Frame()

	// Closing a preview cancels the pending check. The next plugin should
	// be reviewable even before the previous server responds.
	w.ClosePluginDialog()
	tt.Frame()
	if _, ok := scrollUntilVisible(tt, "Store Card org.test.beta", 6); !ok {
		t.Fatal("Store Card Beta not found")
	}
	openInstalledPluginDetails(t, tt, "Beta")
	if err := tt.Click("Check compatibility"); err != nil {
		t.Fatalf("click Check compatibility while Alpha is installing: %v", err)
	}
	select {
	case <-startedB:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for Beta download to start concurrently")
	}
	tt.Frame()

	releaseDownloads()
	foundInstall := false
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end); {
		tt.Frame()
		if _, ok := tt.AccessByRole(ui.RoleButton, "Install"); ok {
			foundInstall = true
			tt.Advance(200 * time.Millisecond)
			break
		}
		time.Sleep(time.Millisecond)
	}
	if !foundInstall {
		t.Fatalf("missing Install button in plugin dialog: %v", tt.Texts())
	}
	if len(mgr.Plugins()) != 0 {
		t.Fatal("a compatibility check installed a package without consent")
	}
	if err := tt.Click("Install"); err != nil {
		t.Fatal(err)
	}
	waitForPluginText(t, tt, "Uninstall")
	if mgr.Plugin("org.test.alpha") != nil || mgr.Plugin("org.test.beta") == nil {
		t.Fatal("a cancelled check should not commit when another package is approved")
	}
	assertReactiveClean(t, tt)
}

func TestInstallFromURLReportsActivationFailure(t *testing.T) {
	const id = "org.test.broken"
	src := t.TempDir()
	manifest := `{"beeplayerApiVersion":2,"name":"Broken","identifier":"` + id + `","version":"1.0.0","author":{"name":"Test"},"entry":"main.js","globalEntry":"main.js","activationEvents":["onStartup"]}`
	if err := os.WriteFile(filepath.Join(src, "Info.json"), []byte(manifest), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "main.js"), []byte(`throw new Error("startup failed");`), 0o600); err != nil {
		t.Fatal(err)
	}
	archive := filepath.Join(t.TempDir(), "broken.beeplugin")
	if err := plugin.PackPlugin(src, archive); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.ServeFile(w, r, archive)
	}))
	t.Cleanup(srv.Close)
	mgr, err := plugin.NewManager(t.TempDir(), plugin.InstanceOptions{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = mgr.Close() })
	w := New(SettingsDeps{Plugins: mgr, PluginStore: &plugin.StoreClient{Client: srv.Client()}})
	ps := w.Plugins()
	if err := ps.InstallFromURL(t.Context(), srv.URL+"/broken.beeplugin"); err == nil || !strings.Contains(err.Error(), "startup failed") {
		t.Fatalf("expected activation error, got %v", err)
	}
	if got := ps.statusMsg.Peek(); got != "" {
		t.Fatalf("activation failure reported as success: %q", got)
	}
	if list := ps.installed.Peek(); len(list) != 0 || mgr.Plugin(id) != nil {
		t.Fatalf("failed first install left a registration behind: %+v", list)
	}
}

func TestPluginStoreAsyncFirstLoadPopulatesStarsAndDownloads(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/catalog.json":
			_ = json.NewEncoder(w).Encode([]plugin.StoreEntry{
				{
					Name:        "Jellyfin",
					ID:          "test.media.jellyfin",
					URL:         "https://github.com/test-owner/jellyfin",
					Description: "Jellyfin plugin",
				},
			})
		case "/search/repositories":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"items": []map[string]any{{
					"full_name":        "test-owner/jellyfin",
					"stargazers_count": 102,
					"forks_count":      12,
					"pushed_at":        "2026-12-20T12:04:11Z",
					"license":          map[string]any{"spdx_id": "MIT"},
				}},
			})
		case "/repos/test-owner/jellyfin/releases":
			_ = json.NewEncoder(w).Encode([]map[string]any{{
				"tag_name":     "v0.11.0",
				"published_at": "2026-12-19T21:45:57Z",
				"assets":       []map[string]any{{"download_count": 4266}},
			}})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	cfg, err := config.OpenStore("")
	if err != nil {
		t.Fatal(err)
	}
	w := New(SettingsDeps{
		Config: cfg,
		PluginStore: &plugin.StoreClient{
			URL:           srv.URL + "/catalog.json",
			GitHubAPIBase: srv.URL,
			Client:        srv.Client(),
		},
	})
	w.SelectPage(PagePlugin)

	tt := ui.NewTester(w.View(), 900, 860)
	t.Cleanup(tt.Close)
	tt.Frame()

	// Trigger the exact same async first-load path that runs in the live app.
	w.Plugins().EnsureStoreLoaded()

	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		tt.Frame()
		if tt.HasText("102") && tt.HasText("4.3k") && tt.HasText("v0.11.0") {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	tt.Frame()

	for _, want := range []string{"102", "4.3k", "v0.11.0", "MIT"} {
		if !tt.HasText(want) {
			t.Fatalf("expected async first-load to display %q, texts=%v", want, tt.Texts())
		}
	}
	assertReactiveClean(t, tt)
}
