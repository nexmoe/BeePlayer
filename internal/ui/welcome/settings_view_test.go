package welcome

import (
	"context"
	"encoding/json"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/keybind"
	"github.com/nexmoe/BeePlayer/internal/platform"
	"github.com/nexmoe/BeePlayer/internal/plugin"
	"github.com/nexmoe/BeePlayer/internal/pluginui"
	"github.com/nexmoe/BeePlayer/internal/review"
	"github.com/nexmoe/BeePlayer/internal/sourceplugin"
	"github.com/nexmoe/BeePlayer/internal/ui/settings"
	"github.com/nexmoe/BeePlayer/internal/ui/studio"
)

func newEmbeddedSettingsFixture(t *testing.T) (*WelcomeWindow, *settings.SettingsWindow, *[]string) {
	t.Helper()
	cfg, hist, lib, srcs, dls := makeFullFixture(t)
	kbDir := t.TempDir()
	sw := settings.New(settings.SettingsDeps{
		Config:      cfg,
		Keybinds:    keybind.NewManager(kbDir),
		KeybindsDir: kbDir,
		Extras:      platform.NewPlatformExtras(),
	})

	var externalSettingsCalls []string
	w := New(WelcomeDeps{
		Config:    cfg,
		History:   hist,
		Library:   lib,
		Sources:   srcs,
		Downloads: dls,
		Settings:  sw,
		Actions: WelcomeActions{
			OpenSettingsWindow: func(page string) {
				externalSettingsCalls = append(externalSettingsCalls, page)
			},
		},
	})
	return w, sw, &externalSettingsCalls
}

func TestWelcomeInlineSettingsTwoLayerSidebarDesktop(t *testing.T) {
	const tol float32 = 1.5

	for _, tc := range []struct {
		name  string
		theme config.Theme
	}{
		{"light", config.ThemeLight},
		{"dark", config.ThemeDark},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w, sw, externalCalls := newEmbeddedSettingsFixture(t)
			_ = w.deps.Config.Set(config.KeyThemeMaterial, tc.theme)

			tt := ui.NewTester(w.View(), 1080, 740)
			t.Cleanup(tt.Close)
			tt.SetDark(tc.theme == config.ThemeDark)
			tt.SetTitleBar(ui.TitleBar{Height: 52, Left: 78, Bottom: 22, ControlsLeft: 14})
			tt.Frame()
			tt.Frame()

			// Clicking Settings on Layer 1 rail opens inline Settings route (NO standalone window).
			if err := tt.Click("Settings…"); err != nil {
				t.Fatalf("click Settings on rail: %v", err)
			}
			tt.Frame()
			tt.Frame()

			if got := w.selectedNav.Peek(); got != NavSettings {
				t.Fatalf("selectedNav = %q, want %q", got, NavSettings)
			}
			if len(*externalCalls) != 0 {
				t.Fatalf("external OpenSettingsWindow calls = %v, want none (inline route)", *externalCalls)
			}
			if !sw.IsMounted() {
				t.Fatal("expected SettingsWindow to report IsMounted() == true while on NavSettings")
			}

			// Welcome Header is hidden on NavSettings; Welcome Settings Page fills the content canvas.
			if _, exists := tt.Find("Welcome Header"); exists {
				t.Fatal("did not expect Welcome Header while on NavSettings")
			}
			if _, ok := tt.Find("Welcome Settings Page"); !ok {
				t.Fatal("expected Welcome Settings Page")
			}

			// Two-layer sidebar geometry:
			// Layer 1 (outer icon rail): X = 0, W = 80
			// Layer 2 (settings category sidebar): X = 80, W = 236
			// Right content canvas (Settings Header): X = 316, W = 764
			railRect := findUnclipped(t, tt, "Welcome Sidebar Rail")
			assertDIPNear(t, "layer1.X", railRect.X, 0, tol)
			assertDIPNear(t, "layer1.W", railRect.W, SidebarRailWidth, tol)

			if _, ok := tt.Find("Sidebar Selected Highlight bottom"); !ok {
				t.Fatal("expected bottom group traveling selected highlight when Settings is active")
			}

			secSidebar := findUnclipped(t, tt, "Settings Secondary Sidebar")
			assertDIPNear(t, "layer2.X", secSidebar.X, SidebarRailWidth, tol)
			assertDIPNear(t, "layer2.W", secSidebar.W, studio.SidebarWidth, tol)

			secHeader := findUnclipped(t, tt, "Embedded Sidebar Header")
			settingsHeader := findUnclipped(t, tt, "Settings Header")
			settingsPageTitle := findUnclipped(t, tt, "Settings Page Title")

			assertDIPNear(t, "layer2TopSpacer.Y", secHeader.Y, 0, tol)
			assertDIPNear(t, "layer2TopSpacer.H", secHeader.H, 42, tol)
			assertDIPNear(t, "settingsHeader.Y", settingsHeader.Y, 0, tol)
			assertDIPNear(t, "settingsHeader.H", settingsHeader.H, 36+48+36, tol)
			homeTile := findButtonUnclipped(t, tt, "Home")
			searchSettings := findUnclipped(t, tt, "Search Settings")
			assertDIPNear(t, "searchSettings.CenterY == home.CenterY", searchSettings.Y+searchSettings.H/2, homeTile.Y+homeTile.H/2, tol)
			assertDIPNear(t, "settingsTitle.CenterY == home.CenterY", settingsPageTitle.Y+settingsPageTitle.H/2, homeTile.Y+homeTile.H/2, tol)
			assertDIPNear(t, "settingsHeader.X", settingsHeader.X, SidebarRailWidth+studio.SidebarWidth, tol)
			assertDIPNear(t, "settingsHeader.W", settingsHeader.W, 1080-SidebarRailWidth-studio.SidebarWidth, tol)
			wantInnerRailX := SidebarRailWidth + studio.SidebarWidth + studio.ContentPadX + 18
			assertDIPNear(t, "settingsPageTitle.X", settingsPageTitle.X, wantInnerRailX, tol)
			sectionHeader := findUnclipped(t, tt, "Appearance & Language")
			langIcon := findUnclipped(t, tt, "Row Icon Language")
			assertDIPNear(t, "settingsSecHeader.X", sectionHeader.X, wantInnerRailX, tol)
			assertDIPNear(t, "settingsLangIcon.X", langIcon.X, wantInnerRailX, tol)

			// Layer 2 inner rail alignment: search icon and category icons align vertically.
			searchIcon := findUnclipped(t, tt, "Settings Search Icon")
			generalIcon := findUnclipped(t, tt, "Sidebar Icon "+settings.PageGeneral)
			assertDIPNear(t, "layer2 searchIcon vs generalIcon X", searchIcon.X, generalIcon.X, 1.0)

			// Optional visual snapshot export on General (default landing page).
			if outDir := os.Getenv("BEEPLAYER_DUMP_INLINE_SETTINGS_DIR"); outDir != "" {
				_ = os.MkdirAll(outDir, 0o755)
				tt.Advance(250 * time.Millisecond)
				tt.Frame()
				if img := tt.Image(); img != nil {
					if f, err := os.Create(filepath.Join(outDir, "desktop-general-"+tc.name+".png")); err == nil {
						_ = png.Encode(f, img)
						_ = f.Close()
					}
				}
			}

			// Switch settings category via Layer 2 sidebar.
			if err := tt.Click("Video"); err != nil {
				t.Fatalf("click Video in Layer 2 sidebar: %v", err)
			}
			tt.Advance(250 * time.Millisecond)
			tt.Frame()
			if got := sw.SelectedPage(); got != settings.PageVideo {
				t.Fatalf("selectedPage = %q, want %q", got, settings.PageVideo)
			}
			if !tt.HasText("Hardware decoder") && !tt.HasText("Tone Mapping") {
				t.Fatalf("expected Video page settings content, texts=%v", tt.Texts())
			}

			// Optional visual snapshot export on Video page.
			if outDir := os.Getenv("BEEPLAYER_DUMP_INLINE_SETTINGS_DIR"); outDir != "" {
				_ = os.MkdirAll(outDir, 0o755)
				if img := tt.Image(); img != nil {
					if f, err := os.Create(filepath.Join(outDir, "desktop-video-"+tc.name+".png")); err == nil {
						_ = png.Encode(f, img)
						_ = f.Close()
					}
				}
			}

			// Navigating away via Layer 1 rail unmounts Settings cleanly.
			if err := tt.Click("Home"); err != nil {
				t.Fatalf("click Home on Layer 1 rail: %v", err)
			}
			tt.Frame()
			if got := w.selectedNav.Peek(); got != NavHome {
				t.Fatalf("selectedNav after Home = %q, want %q", got, NavHome)
			}
			if sw.IsMounted() {
				t.Fatal("expected SettingsWindow to unmount when leaving NavSettings")
			}

			// Studio Mode -> OpenSettings("audio") returns to Cinema Mode + NavSettings on Audio page.
			w.SetReviewCullHost(&stubReviewCullHost{})
			w.SetWorkspaceMode(review.ModeStudio)
			tt.Frame()
			w.OpenSettings(settings.PageAudio)
			tt.Frame()
			if w.WorkspaceMode() != review.ModeCinema {
				t.Fatalf("WorkspaceMode = %v, want ModeCinema", w.WorkspaceMode())
			}
			if got := w.selectedNav.Peek(); got != NavSettings {
				t.Fatalf("selectedNav = %q, want %q", got, NavSettings)
			}
			if got := sw.SelectedPage(); got != settings.PageAudio {
				t.Fatalf("selectedPage = %q, want %q", got, settings.PageAudio)
			}

			assertReactiveClean(t, tt)
		})
	}
}

func TestWelcomeInlineSettingsResponsiveNarrowAndPhone(t *testing.T) {
	const tol float32 = 1.5
	w, sw, externalCalls := newEmbeddedSettingsFixture(t)

	// Start at desktop 1080x740 and navigate inline to Settings.
	tt := ui.NewTester(w.View(), 1080, 740)
	t.Cleanup(tt.Close)
	tt.SetTitleBar(ui.TitleBar{Height: 52, Left: 78, Bottom: 22, ControlsLeft: 14})
	tt.Frame()
	w.OpenSettings("")
	tt.Frame()
	tt.Frame()

	if _, ok := tt.Find("Settings Secondary Sidebar"); !ok {
		t.Fatal("expected Settings Secondary Sidebar at 1080x740")
	}

	// 1. Narrow desktop split (720x720): Layer 1 rail (80 DIP) + compact Settings stack (640 DIP).
	tt.Resize(720, 720)
	tt.Frame()
	tt.Frame()

	railRect := findUnclipped(t, tt, "Welcome Sidebar Rail")
	assertDIPNear(t, "narrow desktop rail.W", railRect.W, SidebarRailWidth, tol)
	compactShell := findUnclipped(t, tt, "Settings Compact Shell")
	assertDIPNear(t, "narrow desktop compactShell.X", compactShell.X, SidebarRailWidth, tol)
	assertDIPNear(t, "narrow desktop compactShell.W", compactShell.W, 720-SidebarRailWidth, tol)

	// Because Layer 1 rail already owns macOS traffic lights, compact header sits flush near top.
	compactHdr := findUnclipped(t, tt, "Settings Compact Header")
	if compactHdr.Y > 8 {
		t.Errorf("narrow desktop Settings Compact Header Y=%.1f, want <= 8 (no duplicate traffic-light gap)", compactHdr.Y)
	}

	if outDir := os.Getenv("BEEPLAYER_DUMP_INLINE_SETTINGS_DIR"); outDir != "" {
		_ = os.MkdirAll(outDir, 0o755)
		if img := tt.Image(); img != nil {
			if f, err := os.Create(filepath.Join(outDir, "narrow-720.png")); err == nil {
				_ = png.Encode(f, img)
				_ = f.Close()
			}
		}
	}

	// 2. Phone compact mode (390x844 with safe area): bottom nav replaces Layer 1 rail.
	tt.SetInsets(47, 0, 34, 0)
	tt.Resize(390, 844)
	tt.Frame()
	tt.Frame()

	if _, exists := tt.Find("Welcome Sidebar Rail"); exists {
		t.Fatal("did not expect Welcome Sidebar Rail at 390x844")
	}
	bottomNav := findUnclipped(t, tt, "Welcome Bottom Nav")
	assertWithinViewportX(t, "Welcome Bottom Nav", bottomNav, 390)

	phoneShell := findUnclipped(t, tt, "Settings Compact Shell")
	assertDIPNear(t, "phone compactShell.X", phoneShell.X, 0, tol)
	assertDIPNear(t, "phone compactShell.W", phoneShell.W, 390, tol)
	if phoneShell.Y+phoneShell.H > bottomNav.Y+tol {
		t.Errorf("Settings Compact Shell bottom %.1f overlaps Welcome Bottom Nav top %.1f", phoneShell.Y+phoneShell.H, bottomNav.Y)
	}
	phoneHdr := findUnclipped(t, tt, "Settings Compact Header")
	if phoneHdr.Y < 46 {
		t.Errorf("phone Settings Compact Header Y=%.1f, want >= 47 (SafeArea top inset)", phoneHdr.Y)
	}

	// Tap Video -> enters Level 2 detail with Back button.
	if err := tt.Click("Video"); err != nil {
		t.Fatalf("click Video on phone compact Level 1: %v", err)
	}
	tt.Frame()
	if got := sw.SelectedPage(); got != settings.PageVideo {
		t.Fatalf("selectedPage = %q, want %q", got, settings.PageVideo)
	}
	if _, ok := tt.Find("Back"); !ok {
		t.Fatal("expected Back button on phone compact Level 2")
	}

	if outDir := os.Getenv("BEEPLAYER_DUMP_INLINE_SETTINGS_DIR"); outDir != "" {
		_ = os.MkdirAll(outDir, 0o755)
		if img := tt.Image(); img != nil {
			if f, err := os.Create(filepath.Join(outDir, "phone-detail.png")); err == nil {
				_ = png.Encode(f, img)
				_ = f.Close()
			}
		}
	}

	// Escape navigates back from compact Level 2 to Level 1 via WelcomeWindow.NavigateBack().
	tt.KeyPress(0, ui.KeyEscape)
	tt.Frame()
	if _, ok := tt.Find("Back"); ok {
		t.Fatal("expected Escape to return from Level 2 to Level 1")
	}
	if _, ok := tt.Find("Settings Compact Root Title"); !ok {
		t.Fatal("expected Settings Compact Root Title after Escape")
	}

	// Enter Level 2 again, then tap Settings tab in Welcome Bottom Nav -> returns to Level 1 root!
	if err := tt.Click("Playback"); err != nil {
		t.Fatalf("click Playback: %v", err)
	}
	tt.Frame()
	if _, ok := tt.Find("Back"); !ok {
		t.Fatal("expected Back button on Playback Level 2")
	}
	if err := tt.Click("Settings"); err != nil {
		t.Fatalf("tap bottom nav Settings while on Level 2: %v", err)
	}
	tt.Frame()
	if _, ok := tt.Find("Back"); ok {
		t.Fatal("expected tapping active Settings bottom nav tab to reset to Level 1 category root")
	}
	if len(*externalCalls) != 0 {
		t.Fatalf("externalCalls = %v, want none", *externalCalls)
	}

	// 3. Resize back to desktop (1080x740): restores two-layer sidebar cleanly.
	tt.SetInsets(0, 0, 0, 0)
	tt.Resize(1080, 740)
	tt.Frame()
	tt.Frame()
	if _, ok := tt.Find("Settings Secondary Sidebar"); !ok {
		t.Fatal("expected Settings Secondary Sidebar restored after resizing back to 1080x740")
	}
	if _, ok := tt.Find("Settings Compact Shell"); ok {
		t.Fatal("did not expect Settings Compact Shell after resizing back to 1080x740")
	}

	assertReactiveClean(t, tt)
}

func TestWelcomeInlineSettingsUnifiedPluginsPage(t *testing.T) {
	cfg, hist, lib, srcs, dls := makeFullFixture(t)
	kbDir := t.TempDir()
	pluginsDir := t.TempDir()

	// Seed a third-party plugin alongside the built-ins to cover both card types.
	bundleDir := filepath.Join(pluginsDir, "example.plugin.ytdl.beeplugin")
	if err := os.MkdirAll(bundleDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bundleDir, "Info.json"), []byte(`{"beeplayerApiVersion":1,
		"name": "Online Media",
		"identifier": "example.plugin.ytdl",
		"version": "1.2.0",
		"author": {"name": "Test Author"},
		"description": "Play online media using yt-dlp.",
		"entry": "index.js",
		"ghRepo": "test-catalog/plugin-online-media",
		"permissions": ["network-request", "show-osd"]
	}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bundleDir, "index.js"), []byte("// noop\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	mgr, err := plugin.DiscoverManager(pluginsDir, plugin.InstanceOptions{}, sourceplugin.NativeSources(cfg, t.TempDir())...)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = mgr.Close() })
	const embyID = "io.beeplayer.source.emby"
	store := sourceplugin.Store()
	if _, err := store.InstallBundled(t.Context(), plugin.StudioID, mgr); err != nil {
		t.Fatal(err)
	}
	if _, err := store.InstallBundled(t.Context(), embyID, mgr); err != nil {
		t.Fatal(err)
	}
	slots := pluginui.NewSlotRegistry()

	now := time.Now().UTC()
	catalog := []plugin.StoreEntry{
		{
			Name:        "Online Media",
			ID:          "example.plugin.ytdl",
			URL:         "https://github.com/test-catalog/plugin-online-media",
			Description: "Play online media using yt-dlp with automatic quality selection.",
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
			URL:         "https://github.com/test-owner/airplay",
			Description: "Cast the current file to an Apple TV over AirPlay; BeePlayer stays the remote.",
		},
		{
			Name:        "Danmaku Cosmos",
			ID:          "com.karappo-yu.danmaku-cosmos",
			URL:         "https://github.com/test-owner/danmaku-cosmos",
			Description: "Niconico/Bilibili danmaku with smooth Canvas rendering and Comment Art support.",
		},
	}
	type mockStats struct {
		stars, forks, downloads int
		version, license        string
		pushedAt                string
	}
	statsByRepo := map[string]mockStats{
		"test-catalog/plugin-online-media": {
			stars: 51, forks: 14, downloads: 18400, version: "v1.2.0", license: "MIT",
			pushedAt: now.Add(-3 * 24 * time.Hour).Format(time.RFC3339),
		},
		"test-owner/jellyfin": {
			stars: 1240, forks: 84, downloads: 42500, version: "v1.4.2", license: "MIT",
			pushedAt: now.Add(-5 * time.Hour).Format(time.RFC3339),
		},
		"test-owner/airplay": {
			stars: 318, forks: 21, downloads: 9600, version: "v0.9.4", license: "Apache-2.0",
			pushedAt: now.Add(-14 * 24 * time.Hour).Format(time.RFC3339),
		},
		"test-owner/danmaku-cosmos": {
			stars: 186, forks: 19, downloads: 5400, version: "v2.1.0", license: "GPL-3.0",
			pushedAt: now.Add(-45 * 24 * time.Hour).Format(time.RFC3339),
		},
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/catalog.json":
			_ = json.NewEncoder(w).Encode(catalog)
		case r.URL.Path == "/search/repositories":
			var items []map[string]any
			for slug, m := range statsByRepo {
				items = append(items, map[string]any{
					"full_name":        slug,
					"stargazers_count": m.stars,
					"forks_count":      m.forks,
					"pushed_at":        m.pushedAt,
					"license":          map[string]any{"spdx_id": m.license},
				})
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"items": items})
		case strings.HasPrefix(r.URL.Path, "/repos/") && strings.HasSuffix(r.URL.Path, "/releases"):
			slug := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/repos/"), "/releases")
			if m, ok := statsByRepo[strings.ToLower(slug)]; ok {
				_ = json.NewEncoder(w).Encode([]map[string]any{{
					"tag_name":     m.version,
					"published_at": m.pushedAt,
					"assets":       []map[string]any{{"download_count": m.downloads}},
				}})
				return
			}
			_ = json.NewEncoder(w).Encode([]map[string]any{})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	store.URL = srv.URL + "/catalog.json"
	store.GitHubAPIBase = srv.URL
	store.Client = srv.Client()

	for _, tc := range []struct {
		name  string
		theme config.Theme
	}{
		{"dark", config.ThemeDark},
		{"light", config.ThemeLight},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_ = cfg.Set(config.KeyThemeMaterial, tc.theme)
			sw := settings.New(settings.SettingsDeps{
				Config:      cfg,
				Keybinds:    keybind.NewManager(kbDir),
				KeybindsDir: kbDir,
				Plugins:     mgr,
				PluginsDir:  pluginsDir,
				PluginSlots: slots,
				PluginStore: store,
				Extras:      platform.NewPlatformExtras(),
			})
			if _, err := sw.Plugins().FetchStore(context.Background()); err != nil {
				t.Fatalf("FetchStore: %v", err)
			}
			if _, err := sw.Plugins().FetchRepoStats(context.Background()); err != nil {
				t.Fatalf("FetchRepoStats: %v", err)
			}
			w := New(WelcomeDeps{
				Config:    cfg,
				History:   hist,
				Library:   lib,
				Sources:   srcs,
				Downloads: dls,
				Settings:  sw,
			})

			tt := ui.NewTester(w.View(), 1600, 980)
			t.Cleanup(tt.Close)
			tt.SetDark(tc.theme == config.ThemeDark)
			tt.SetTitleBar(ui.TitleBar{Height: 52, Left: 78, Bottom: 22, ControlsLeft: 14})
			tt.Frame()

			w.OpenSettings(settings.PagePlugin)
			tt.Advance(250 * time.Millisecond)
			tt.Frame()

			checkBuiltins := func(mainLabel, studioLabel string) {
				t.Helper()
				main, hasMain := tt.Find(mainLabel)
				_, hasBuiltins := tt.Find("Built-in Plugins Grid")
				studio, hasStudio := tt.Find(studioLabel)
				ftp, hasFTP := tt.Find("Installed Card io.beeplayer.source.ftp")
				if !hasMain || hasBuiltins || !hasStudio || !hasFTP || !main.Contains(studio.Center()) || !main.Contains(ftp.Center()) {
					t.Fatalf("expected built-in sources inside %s without a separate section, main=%v hasBuiltins=%v studio=%v ftp=%v", mainLabel, main, hasBuiltins, studio, ftp)
				}
				if tt.HasExactText("Installed Plugins") {
					t.Fatal("unified plugin grid should not render a separate Installed Plugins section")
				}
			}
			checkBuiltins("Plugin Store Grid", "Store Card "+plugin.StudioID)
			if _, ok := tt.Find("Plugin Page Tabs"); ok {
				t.Fatal("expected unified plugin category tabs without separate Plugin Page Tabs")
			}
			for _, label := range []string{
				"Developer Mode Card",
				"Downloads test-owner/jellyfin",
				"Stars test-owner/jellyfin",
				"Plugin Store Grid",
				"Store Card " + embyID,
				"Store Card io.beeplayer.source.jellyfin",
				"Store Card io.beeplayer.source.plex",
				"Store Card " + plugin.StudioID,
				"Installed Card io.beeplayer.source.local",
				"Protected Chrome Card",
				"UI Slots Overrides Card",
			} {
				if _, ok := tt.Find(label); !ok {
					t.Fatalf("embedded plugin page missing %q", label)
				}
			}
			for _, kind := range []string{"jellyfin", "plex", "fnos"} {
				card, _ := tt.Find("Store Card io.beeplayer.source." + kind)
				icon, ok := tt.Find("Plugin Icon io.beeplayer.source." + kind)
				if !ok || !card.Contains(icon.Center()) || icon.W != 30 || icon.H != 30 {
					t.Fatalf("missing App Store icon in %s store card: card=%v icon=%v", kind, card, icon)
				}
			}

			if outDir := os.Getenv("BEEPLAYER_DUMP_PLUGIN_PAGE_DIR"); outDir != "" {
				_ = os.MkdirAll(outDir, 0o755)
				if img := tt.Image(); img != nil {
					if f, err := os.Create(filepath.Join(outDir, "plugins-"+tc.name+".png")); err == nil {
						_ = png.Encode(f, img)
						_ = f.Close()
					}
				}
			}

			// Open the installed filter after refreshing the local package.
			if err := mgr.SetInstallOrigin("example.plugin.ytdl", plugin.OriginLocal); err != nil {
				t.Fatal(err)
			}
			sw.Plugins().RefreshInstalled()
			tt.Frame()
			if err := tt.Click("Filter Plugins"); err != nil {
				t.Fatal(err)
			}
			if option, ok := tt.AccessByRole(ui.RoleListItem, "Local"); !ok || option.Offscreen {
				t.Fatal("missing Local filter after refreshing the installed plugins")
			}
			if err := tt.Click("Installed"); err != nil {
				t.Fatalf("choose Installed filter: %v", err)
			}
			tt.Advance(250 * time.Millisecond)
			tt.Frame()
			checkBuiltins("Installed Plugins Grid", "Installed Card "+plugin.StudioID)

			for _, label := range []string{
				"Installed Plugins Grid",
				"Plugin Origin Local example.plugin.ytdl",
				"Installed Card io.beeplayer.source.ftp",
				"Installed Card io.beeplayer.source.local",
			} {
				if _, ok := tt.Find(label); !ok {
					t.Fatalf("installed filter missing %q", label)
				}
			}
			t.Run("user recognizes built-in sources by their own icons in Installed", func(t *testing.T) {
				// Given a profile with built-in sources alongside downloaded plugins.
				// When the user views the installed plugins in this theme.
				// Then every built-in source card contains its plugin artwork.
				for _, plug := range mgr.BuiltinPlugins() {
					if !plug.EffectiveCategory().IsSource() {
						continue
					}
					id := plug.Manifest.Identifier
					card, _ := tt.Find("Installed Card " + id)
					icon, ok := tt.Find("Plugin Icon " + id)
					if !ok || !card.Contains(icon.Center()) || icon.W != 30 || icon.H != 30 {
						t.Errorf("missing plugin artwork on %s: card=%v icon=%v", id, card, icon)
					}
				}
			})
			embyCard, hasEmby := tt.Find("Installed Card " + embyID)
			onlineCard, hasOnline := tt.Find("Installed Card example.plugin.ytdl")
			studioCard, hasStudio := tt.Find("Installed Card " + plugin.StudioID)
			if !hasEmby || !hasOnline || !hasStudio || onlineCard.X <= embyCard.X+embyCard.W || studioCard.X <= onlineCard.X+onlineCard.W {
				t.Fatalf("expected the first three installed cards side by side: emby=%+v online=%+v studio=%+v", embyCard, onlineCard, studioCard)
			}
			assertDIPNear(t, "installed grid row alignment", embyCard.Y, studioCard.Y, 1)
			assertDIPNear(t, "installed grid row height", embyCard.H, studioCard.H, 1)

			if outDir := os.Getenv("BEEPLAYER_DUMP_PLUGIN_PAGE_DIR"); outDir != "" {
				if img := tt.Image(); img != nil {
					if f, err := os.Create(filepath.Join(outDir, "plugins-installed-"+tc.name+".png")); err == nil {
						_ = png.Encode(f, img)
						_ = f.Close()
					}
				}
			}

			assertReactiveClean(t, tt)

			tt.Resize(520, 980)
			embyCard, hasEmby = tt.Find("Installed Card " + embyID)
			onlineCard, hasOnline = tt.Find("Installed Card example.plugin.ytdl")
			if !hasEmby || !hasOnline || onlineCard.Y <= embyCard.Y+embyCard.H {
				t.Fatalf("expected the first two installed cards to stack: emby=%+v online=%+v", embyCard, onlineCard)
			}
			assertDIPNear(t, "compact installed grid alignment", embyCard.X, onlineCard.X, 1)
			if err := tt.Click("Search Plugin Store"); err != nil {
				t.Fatal(err)
			}
			tt.Type("io.beeplayer.source.ftp")
			tt.Frame()
			grid, haveGrid := tt.Find("Installed Plugins Grid")
			ftp, haveFTP := tt.Find("Installed Card io.beeplayer.source.ftp")
			if !haveGrid || !haveFTP || !grid.Contains(ftp.Center()) || tt.HasExactText("Built-in Plugins Grid") || tt.HasText("No matching plugins found") {
				t.Fatal("a search matching only FTP should show it in the unified grid without a separate built-in section")
			}
			assertReactiveClean(t, tt)
		})
	}
}
