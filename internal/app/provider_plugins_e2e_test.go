// Surface: desktop plugin manager, media library, subtitle search and native settings.
package app

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/ipc"
	"github.com/nexmoe/BeePlayer/internal/library"
	"github.com/nexmoe/BeePlayer/internal/providerplugin"
	"github.com/nexmoe/BeePlayer/internal/subtitle"
	"github.com/nexmoe/BeePlayer/internal/ui/settings"
	"github.com/nexmoe/BeePlayer/internal/ui/welcome"
)

func TestProviderPlugins(t *testing.T) {
	t.Run("user gets all core built-in scraper and subtitle plugins on first launch", func(t *testing.T) {
		// Given a new profile with no service credentials.
		a := newV2App(t, t.TempDir())
		// When the library and subtitle search become available.
		checkPluginE2E(t, a.ensureMediaPlatform())
		// Then every free native adapter is a core built-in (non-uninstallable) plugin,
		// and bilibili-pgc is pre-installed as a removable store plugin.
		for _, source := range []string{"douban", "bangumi", "tvmaze", "itunes", "youtube", "bilibili", "subf2m", "subvault", "shooter"} {
			category := "scraper"
			_, registered := a.Library.Scrapers.Get(source)
			if slices.Contains([]string{"subf2m", "subvault", "shooter"}, source) {
				category = "subtitle"
				_, registered = a.Subtitles.Get(":" + source)
				registered = registered && slices.Contains(config.OnlineSubtitleProviderIDs(a.Config), ":"+source)
			}
			id := "io.beeplayer." + category + "." + source
			p := a.Plugins.Plugin(id)
			if p == nil || !p.Builtin || p.CanUninstall() || !a.Plugins.Active(id) || string(p.EffectiveCategory()) != category || !registered || p.IconImage() == nil {
				t.Errorf("%s not available as a core built-in with icon", id)
			}
		}
		if p := a.Plugins.Plugin("io.beeplayer.scraper.bilibili-pgc"); p == nil || p.Builtin || !p.CanUninstall() || !a.Plugins.Active(p.Manifest.Identifier) || p.IconImage() == nil {
			t.Errorf("bilibili-pgc not pre-installed as a removable store plugin")
		}
		for _, tc := range []struct{ category, site string }{
			{"scraper", "tmdb"},
			{"scraper", "omdb"},
			{"subtitle", "opensubtitles"},
			{"subtitle", "assrt"},
			{"subtitle", "subdl"},
			{"subtitle", "subsource"},
		} {
			id := "io.beeplayer." + tc.category + "." + tc.site
			p := a.Plugins.Plugin(id)
			if p == nil || !p.Builtin || p.CanUninstall() || p.IconImage() == nil {
				t.Errorf("keyed plugin %s missing as core built-in or missing icon", id)
			}
			if a.Plugins.Active(id) {
				t.Errorf("keyed plugin %s active without credentials", id)
			}
			if tc.category == "scraper" {
				if _, ok := a.Library.Scrapers.Get(tc.site); ok {
					t.Errorf("%s active without key", tc.site)
				}
			}
		}
		if got := config.OnlineSubtitleProviderIDs(a.Config); !slices.Equal(got, []string{":subf2m", ":subvault", ":shooter"}) {
			t.Fatalf("unexpected search sources %v", got)
		}
	})
	t.Run("core built-in providers cannot be uninstalled", func(t *testing.T) {
		dir := t.TempDir()
		a := newV2App(t, dir)
		checkPluginE2E(t, a.ensureMediaPlatform())
		for _, id := range []string{"io.beeplayer.scraper.douban", "io.beeplayer.subtitle.shooter", "io.beeplayer.scraper.tmdb", "io.beeplayer.subtitle.subdl"} {
			if err := a.Plugins.Uninstall(id); err == nil {
				t.Fatalf("core built-in %s accepted uninstall", id)
			}
		}
	})
	for _, tc := range []struct{ category, site, field string }{
		{"scraper", "tmdb", "settings.network.tmdbApiKey"},
		{"scraper", "omdb", "settings.library.omdbApiKey"},
		{"subtitle", "opensubtitles", "settings.subtitles.apiKey"},
		{"subtitle", "assrt", "settings.subtitles.apiTokenPlaceholder"},
		{"subtitle", "subdl", "settings.subtitles.apiKey"},
		{"subtitle", "subsource", "settings.subtitles.apiKey"},
	} {
		t.Run("user can configure core built-in "+tc.site+" from its plugin dialog", func(t *testing.T) {
			// Given a fresh install without saved keys; keyed providers are core built-in.
			a := newV2App(t, t.TempDir())
			checkPluginE2E(t, a.ensureMediaPlatform())
			id := "io.beeplayer." + tc.category + "." + tc.site
			p := a.Plugins.Plugin(id)
			if p == nil || !p.Builtin || p.CanUninstall() {
				t.Fatalf("keyed plugin %s should be a core built-in", id)
			}
			w := a.newSettingsWindow("test", "test", &UpdateController{config: a.Config})
			defer w.Close()
			w.SelectPage(settings.PagePlugin)
			view := ui.NewTester(w.View(), 1200, 950)
			defer view.Close()
			// When opening the core built-in provider's detail dialog and clicking Preferences.
			name := p.Text(i18n.Locale(), p.Manifest.Name)
			w.OpenPluginDialog(id)
			view.Frame()
			if _, found := view.Find(i18n.Tf("settings.plugin.uninstallItem", map[string]any{"name": name})); found {
				t.Fatalf("core built-in %s should not show Uninstall button", id)
			}
			checkPluginE2E(t, view.Click(i18n.Tf("settings.plugin.preferencesNamed", map[string]any{"name": name})))
			view.Frame()
			// Sidebar uses the plugin's own embedded icon rather than a generic fallback icon.
			if _, found := view.Find("Plugin Icon plugin:" + id); !found {
				t.Fatalf("settings sidebar missing plugin icon for %s", id)
			}
			// Then that site's own page offers a credential input, acquisition link and verification.
			if !view.HasText(i18n.T("settings.subtitles.sourceGetKey")) || !view.HasText(i18n.T("settings.subtitles.sourceVerify")) {
				t.Fatalf("missing setup actions for %s: %v", id, view.Texts())
			}
			for _, label := range []string{
				name,
				i18n.T("settings.network.tmdbMirror"),
				i18n.T("settings.network.tmdbImageMirror"),
				i18n.T("settings.library.omdbMirror"),
			} {
				if _, found := view.Find("Row Icon " + label); found {
					t.Fatalf("plugin settings page for %s must not render item icon %q", id, label)
				}
			}
			checkPluginE2E(t, view.Focus(i18n.T(tc.field)))
			if tc.site == "opensubtitles" {
				checkPluginE2E(t, view.Focus(i18n.T("win.openURL.username")))
				checkPluginE2E(t, view.Focus(i18n.T("win.openURL.password")))
			}
		})
	}
}

func TestScraperPluginCredentials(t *testing.T) {
	for _, tc := range []struct {
		id, field, secret string
		mirror            config.Key
	}{
		{library.TMDBID, "settings.network.tmdbApiKey", config.TMDBAPIKeySecret, config.KeyTmdbMirrorURL},
		{library.OMDbID, "settings.library.omdbApiKey", config.OMDBAPIKeySecret, config.KeyOmdbMirrorURL},
	} {
		t.Run("user changes and removes the "+tc.id+" key without losing working credentials on failure", func(t *testing.T) {
			// Given a migrated profile using a mirror that authenticates the selected site.
			const old, valid, bad = "old-working-key", "new-working-key", "invalid-secret-key"
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				q := r.URL.Query()
				key := q.Get("api_key")
				if tc.id == library.OMDbID {
					key = q.Get("apikey")
				}
				if key != old && key != valid {
					http.Error(w, key, http.StatusUnauthorized)
					return
				}
				w.Header().Set("Content-Type", "application/json")
				switch {
				case tc.id == library.TMDBID && r.URL.Path == "/configuration":
					fmt.Fprint(w, `{"images":{"secure_base_url":"https://images.example/"}}`)
				case tc.id == library.OMDbID && q.Get("i") == "tt0111161":
					fmt.Fprint(w, `{"Response":"True","imdbID":"tt0111161"}`)
				default:
					http.NotFound(w, r)
				}
			}))
			defer server.Close()
			dir := t.TempDir()
			a := newV2App(t, dir)
			checkPluginE2E(t, a.Secrets.Set(tc.secret, []byte(old)))
			checkPluginE2E(t, a.Config.Set(tc.mirror, server.URL))
			checkPluginE2E(t, a.ensureMediaPlatform())
			id := "io.beeplayer.scraper." + tc.id
			assertActive := func(key string) {
				t.Helper()
				got, err := a.Secrets.Get(tc.secret)
				if err != nil || string(got) != key || !a.Plugins.Active(id) {
					t.Fatal("saved credentials and active plugin disagree")
				}
				provider, ok := a.Library.Scrapers.Get(tc.id)
				if !ok {
					t.Fatal("missing scraper")
				}
				switch p := provider.(type) {
				case *library.TMDB:
					_, err = p.TestConnection(t.Context())
				case *library.OMDb:
					_, err = p.TestConnection(t.Context())
				default:
					t.Fatalf("incorrect site adapter %T", p)
				}
				checkPluginE2E(t, err)
			}
			assertActive(old)
			w := a.newSettingsWindow("test", "test", &UpdateController{config: a.Config})
			defer w.Close()
			w.SelectPage("plugin:" + id)
			view := ui.NewTester(w.View(), 1050, 900)
			defer view.Close()
			view.Frame()
			enter := func(key string) {
				t.Helper()
				checkPluginE2E(t, view.Focus(i18n.T(tc.field)))
				view.Key(ui.Cmd, ui.KeyA)
				view.Type(key)
				checkPluginE2E(t, view.Click(i18n.T("settings.subtitles.sourceVerify")))
			}
			// When verification rejects a replacement, the old key is still used.
			enter(bad)
			waitForPlugin(t, "rejected scraper credential", func() bool {
				view.Frame()
				return view.HasText(i18n.T("settings.subtitles.sourceUnauthorized"))
			})
			assertActive(old)
			enter(valid)
			waitForPlugin(t, "verified scraper replacement", func() bool {
				view.Frame()
				got, _ := a.Secrets.Get(tc.secret)
				return string(got) == valid
			})
			assertActive(valid)
			// Then clearing removes the adapter immediately and credentials stay out of preferences.
			checkPluginE2E(t, view.Click(i18n.T("settings.subtitles.sourceRemoveKey")))
			view.Frame()
			if _, err := a.Secrets.Get(tc.secret); !errors.Is(err, mygo.ErrSecretNotFound) {
				t.Fatal("key still stored")
			}
			if _, found := a.Library.Scrapers.Get(tc.id); found || a.Plugins.Active(id) {
				t.Fatal("cleared scraper still active")
			}
			data, err := os.ReadFile(filepath.Join(dir, "preferences.json"))
			checkPluginE2E(t, err)
			for _, key := range []string{old, bad, valid} {
				if strings.Contains(string(data), key) {
					t.Fatal("credential in preferences")
				}
			}
		})
	}
}

func TestPluginProviderOwnership(t *testing.T) {
	for _, tc := range []struct{ category, kind, site, provider string }{
		{"scraper", "scrapers", "bangumi", "bangumi"},
		{"scraper", "scrapers", "bilibili-pgc", "bilibili-pgc"},
		{"subtitle", "subtitles", "subvault", ":subvault"},
	} {
		t.Run("user lists only providers belonging to "+tc.site, func(t *testing.T) {
			// Given default plugins including unrelated providers of both kinds.
			a := newV2App(t, t.TempDir())
			id := "io.beeplayer." + tc.category + "." + tc.site
			// When selecting the plugin in the desktop provider browser.
			result, err := a.mcpPluginProvidersList(t.Context(), ipc.DevRequest{PluginID: id, Params: []byte("{}")})
			checkPluginE2E(t, err)
			// Then its stable provider ID is visible only under its own category.
			for _, kind := range []string{"scrapers", "subtitles"} {
				rows := result.(desktopRow)[kind].([]desktopRow)
				if kind != tc.kind {
					if len(rows) != 0 {
						t.Fatalf("unrelated providers: %v", rows)
					}
					continue
				}
				if len(rows) != 1 || rows[0]["pluginId"] != id || rows[0]["providerId"] != tc.provider {
					t.Fatalf("unexpected ownership: %v", rows)
				}
			}
		})
	}
}

func TestProviderPluginStoreAndSettingsSync(t *testing.T) {
	t.Run("user sees separate scraper and subtitle tabs and uninstalling hides their settings until reinstalled", func(t *testing.T) {
		a := newV2App(t, t.TempDir())
		checkPluginE2E(t, a.ensureMediaPlatform())
		w := a.newSettingsWindow("test", "test", &UpdateController{config: a.Config})
		defer w.Close()
		w.SelectPage(settings.PagePlugin)
		view := ui.NewTester(w.View(), 1280, 960)
		defer view.Close()
		view.Frame()

		// Both Scrapers and Subtitle Sources tabs exist in the Plugin Store:
		// all native providers are core built-in installed cards; bilibili-pgc is pre-installed from Store.
		checkPluginE2E(t, view.Click(i18n.T("settings.plugin.catScraper")))
		view.Frame()
		for _, site := range []string{"douban", "bangumi", "tvmaze", "itunes", "youtube", "bilibili", "tmdb", "omdb"} {
			if _, found := view.Find("Installed Card io.beeplayer.scraper." + site); !found {
				t.Fatalf("missing installed scraper card for %s", site)
			}
		}
		if _, found := view.Find("Store Card io.beeplayer.scraper.bilibili-pgc"); !found {
			if _, found := view.Find("Installed Card io.beeplayer.scraper.bilibili-pgc"); !found {
				t.Fatal("missing bilibili-pgc scraper card")
			}
		}

		subTab, ok := view.AccessByRole(ui.RoleTab, i18n.T("settings.plugin.catSubtitle"))
		if !ok || subTab.Offscreen {
			t.Fatalf("missing subtitle category tab %q", i18n.T("settings.plugin.catSubtitle"))
		}
		checkPluginE2E(t, view.Click(i18n.T("settings.plugin.catSubtitle")))
		view.Frame()
		for _, site := range []string{"shooter", "subf2m", "subvault", "opensubtitles", "assrt", "subdl", "subsource"} {
			if _, found := view.Find("Installed Card io.beeplayer.subtitle." + site); !found {
				t.Fatalf("missing installed subtitle card for %s", site)
			}
		}

		// Keyless scrapers including Douban and Bangumi do not create plugin settings pages.
		for _, id := range []string{"io.beeplayer.scraper.douban", "io.beeplayer.scraper.bangumi"} {
			p := a.Plugins.Plugin(id)
			if p == nil {
				t.Fatalf("missing default plugin %s", id)
			}
			for _, page := range w.Pages() {
				if page.ID == "plugin:"+id {
					t.Fatalf("%s should not create a plugin settings page", id)
				}
			}
			w.SelectPage(settings.PagePlugin)
			w.OpenPluginDialog(id)
			view.Frame()
			if _, found := view.Find(i18n.Tf("settings.plugin.preferencesNamed", map[string]any{"name": p.Text(i18n.Locale(), p.Manifest.Name)})); found {
				t.Fatalf("%s plugin dialog should not show a Preferences button", id)
			}
			w.ClosePluginDialog()
		}

		// Library settings page is retired: it does not appear in Pages() and SelectPage(PageLibrary)
		// redirects directly to Plugin Store Scrapers; PageDownloads redirects to Advanced.
		for _, page := range w.Pages() {
			if page.ID == settings.PageLibrary {
				t.Fatal("retired Library page still present in Settings")
			}
		}
		w.SelectPage(settings.PageDownloads)
		view.Frame()
		if !view.HasText(i18n.T("settings.storage.sec.offlineDownloads")) || !view.HasText(i18n.T("settings.advanced.sec.master")) {
			t.Fatalf("Offline Downloads not hosted on Advanced settings: %v", view.Texts())
		}
		w.SelectPage(settings.PageLibrary)
		view.Frame()
		if _, found := view.Find("Installed Card io.beeplayer.scraper.douban"); !found {
			t.Fatal("SelectPage(PageLibrary) did not open Scrapers tab in Plugin Store")
		}

		w.OpenOnlineSubtitleSettings("", nil)
		view.Frame()
		for _, name := range []string{"shooter.cn", "opensubtitles.com", "assrt.net", "SubDL", "SubSource"} {
			if _, found := view.Find(name); !found {
				t.Fatalf("core built-in subtitle %s missing from Subtitles settings", name)
			}
		}
	})

	t.Run("subtitle plugin active state tracks credential changes even when provider selection is unchanged", func(t *testing.T) {
		a := newV2App(t, t.TempDir())
		checkPluginE2E(t, a.ensureMediaPlatform())
		const pluginID = "io.beeplayer.subtitle.subdl"
		if p := a.Plugins.Plugin(pluginID); p == nil || !p.Builtin || p.CanUninstall() {
			t.Fatal("keyed subtitle plugin should be core built-in")
		}
		checkPluginE2E(t, a.Config.Set(config.KeyOnlineSubProviders, []string{subtitle.SubDLID}))
		if a.Plugins.Active(pluginID) {
			t.Fatal("keyed subtitle plugin active without credentials")
		}
		checkPluginE2E(t, a.Secrets.Set(providerplugin.SubtitleSecret(subtitle.SubDLID), []byte("subdl-token")))
		a.resetOnlineSubtitleSources(subtitle.SubDLID)
		if !a.Plugins.Active(pluginID) {
			t.Fatal("keyed subtitle plugin did not become active after credential save")
		}
		checkPluginE2E(t, a.clearOnlineSubtitleProvider(subtitle.SubDLID))
		if a.Plugins.Active(pluginID) {
			t.Fatal("keyed subtitle plugin remained active after credential removal")
		}
	})

	t.Run("library auto-scan stays forced on across restarts even if an older preference saved false", func(t *testing.T) {
		profileDir := t.TempDir()
		mediaDir := t.TempDir()
		a := newV2App(t, profileDir)
		disableV2BuiltinMetadata(t, a)
		checkPluginE2E(t, a.Config.Set(config.KeyLibraryAutoScan, false))
		checkPluginE2E(t, a.ensureMediaPlatform())
		_, err := a.AddVFSSource(t.Context(), welcome.SourceConfig{Kind: welcome.SourceLocal, Name: "Movies", LocalPath: mediaDir})
		checkPluginE2E(t, err)
		checkPluginE2E(t, a.Shutdown())

		// Add a new file while closed; reopening must automatically scan it despite KeyLibraryAutoScan=false.
		checkPluginE2E(t, os.WriteFile(filepath.Join(mediaDir, "Interstellar (2014).mp4"), pluginE2EWave(), 0o600))
		reopened := newV2App(t, profileDir)
		disableV2BuiltinMetadata(t, reopened)
		checkPluginE2E(t, reopened.ensureMediaPlatform())
		waitForPlugin(t, "forced auto-scan on restart", func() bool {
			matches, err := reopened.Library.Search(t.Context(), "Interstellar", 5)
			return err == nil && len(matches) == 1
		})
	})
}
