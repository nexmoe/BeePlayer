// Surface: Settings / Built-in plugins and Home.
package app

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/library"
	"github.com/nexmoe/BeePlayer/internal/plugin"
	"github.com/nexmoe/BeePlayer/internal/sourceplugin"
	"github.com/nexmoe/BeePlayer/internal/ui/settings"
	"github.com/nexmoe/BeePlayer/internal/ui/welcome"
	"github.com/nexmoe/BeePlayer/internal/vfs"
)

func TestHomeChartsPlugin(t *testing.T) {
	t.Run("user following a Chinese system locale gets Chinese charts before desktop startup", func(t *testing.T) {
		// Given a system language with a country code and no UI locale yet.
		t.Setenv("LANG", "zh_CN.UTF-8")
		a := newV2App(t, t.TempDir())
		checkPluginE2E(t, a.ensureMediaPlatform())
		// When the chart provider starts without a manual installation.
		const id = "org.beeplayer.charts"
		_, src, ok := a.activeCatalog(id)
		if !ok {
			t.Fatal("chart provider missing")
		}
		// Then it uses the same Chinese lineup as the zh-Hans interface.
		rows := src.Schema.Layout.Slots["welcome.home.sections"]
		if len(rows) != 11 || rows[0].Label != "最近热播" {
			t.Fatalf("expected Chinese charts, got %d rows", len(rows))
		}
	})

	t.Run("user gets regional charts on first launch and can reinstall them with their settings", func(t *testing.T) {
		// Given an empty library with no external plugin or media subscription.
		ctx := t.Context()
		t.Setenv("LANG", "ja_JP.UTF-8")
		profile := t.TempDir()
		a := newV2App(t, profile)
		checkPluginE2E(t, a.ensureMediaPlatform())
		const id = "org.beeplayer.charts"
		// When the app opens the plugin registry.
		p := a.Plugins.Plugin(id)
		if p == nil || p.Builtin || !p.CanUninstall() || !p.Available() || p.EffectiveOrigin() != plugin.OriginStore || a.Plugins.GlobalInstance(id) == nil {
			t.Fatal("expected a running, removable default store plugin")
		}
		if slices.ContainsFunc(a.Plugins.BuiltinPlugins(), func(p *plugin.ManagedPlugin) bool { return p.Manifest.Identifier == id }) || !slices.ContainsFunc(sourceplugin.Store().StoreCatalog(), func(e plugin.StoreEntry) bool { return e.ID == id }) {
			t.Fatal("expected charts in store catalog and not in core built-in plugins")
		}
		if p.Text("ja", p.Manifest.Name) != "ホームランキング" || !strings.Contains(p.ReadmeIn("ko"), "홈 차트") || a.pluginHosts.pluginText(id, "$t:name", "zh-Hans") != "首页榜单" {
			t.Fatal("missing localized built-in assets")
		}
		lib := welcomeLibrary{welcomeBridge{app: a}}
		rows := func() []vfs.LibraryMutation {
			for _, src := range lib.CatalogSources() {
				if src.ID == id && src.Schema.Layout != nil {
					return src.Schema.Layout.Slots["welcome.home.sections"]
				}
			}
			return nil
		}
		// Then the Japanese defaults are shown on Home without creating a source or receiving searches.
		got := rows()
		if len(got) != 3 || got[0].Label != "Bangumi · 放送中アニメ" || got[1].Label != "Apple · 日本のアニメ映画" || got[2].Presentation != "ranking" {
			t.Fatalf("Japanese charts = %+v", got)
		}
		if slices.ContainsFunc(a.pluginSourceSchemas(), func(s welcome.PluginSourceSchema) bool { return s.PluginID == id }) {
			t.Fatal("Home charts appeared in Add Source")
		}
		if listed := (welcomeSources{lib.welcomeBridge}).ListSources(); len(listed) != 0 {
			t.Errorf("home-only catalog listed as a media source: %s", listed[0].Name)
		}
		if err := a.ScanAllSources(ctx); err == nil || err.Error() != i18n.T("settings.library.scanNoSources") {
			t.Errorf("chart counted as a scannable source: %v", err)
		}
		if _, err := lib.CatalogPage(ctx, id, vfs.CatalogQueryRequest{Category: "all", Query: "private"}, false); err == nil {
			t.Fatal("chart received a library search")
		}
		checkPluginE2E(t, a.Plugins.SetSetting(id, "homeCharts", "tv_hot | 我的榜单 | shelf\napple-kr-movies |  | ranking"))
		waitForPlugin(t, "custom chart order", func() bool {
			r := rows()
			return len(r) == 2 && r[0].Label == "我的榜单" && r[0].Presentation == "shelf"
		})
		checkPluginE2E(t, a.Plugins.Uninstall(id))
		if len(rows()) != 0 {
			t.Fatal("disabled plugin left charts on Home")
		}
		checkPluginE2E(t, a.Shutdown())
		a = newV2App(t, profile)
		checkPluginE2E(t, a.ensureMediaPlatform())
		lib = welcomeLibrary{welcomeBridge{app: a}}
		if len(rows()) != 0 || a.Plugins.Plugin(id) != nil || a.Plugins.GlobalInstance(id) != nil {
			t.Fatal("restart re-enabled a disabled chart provider")
		}
		checkPluginE2E(t, a.Config.Set(config.KeyAppLanguage, "ko"))
		_, err := sourceplugin.Store().InstallBundled(ctx, id, a.Plugins)
		checkPluginE2E(t, err)
		got = rows()
		if len(got) != 2 || got[0].Label != "我的榜单" || got[1].Label != "Apple · 한국 인기 영화" {
			t.Fatalf("saved charts = %+v", got)
		}
		checkPluginE2E(t, a.Plugins.SetSetting(id, "homeCharts", ""))
		waitForPlugin(t, "empty Home", func() bool { return len(rows()) == 0 })
		checkPluginE2E(t, a.Plugins.SetSetting(id, "homeCharts", "$t:defaults"))
		waitForPlugin(t, "reset to Korean defaults", func() bool { r := rows(); return len(r) == 3 && r[0].Label == "Apple · 한국 인기 영화" })
		checkPluginE2E(t, a.Shutdown())
		a = newV2App(t, profile)
		checkPluginE2E(t, a.ensureMediaPlatform())
		lib = welcomeLibrary{welcomeBridge{app: a}}
		if len(rows()) != 3 || rows()[0].Label != "Apple · 한국 인기 영화" {
			t.Fatal("re-enabled charts or locale did not survive restart")
		}
	})
}

func TestBuiltInChartsUpgrade(t *testing.T) {
	const id = "org.beeplayer.charts"
	t.Run("user with a legacy opt-out in .builtins.json does not get charts auto-installed", func(t *testing.T) {
		profile := t.TempDir()
		plugins := filepath.Join(profile, "plugins")
		checkPluginE2E(t, os.MkdirAll(plugins, 0700))
		checkPluginE2E(t, os.WriteFile(filepath.Join(plugins, ".builtins.json"), []byte(`{"org.beeplayer.charts":{"installed":false}}`), 0600))
		a := newV2App(t, profile)
		checkPluginE2E(t, a.ensureMediaPlatform())
		if a.Plugins.Plugin(id) != nil {
			t.Fatal("legacy opt-out was overridden by default store install")
		}
	})
	t.Run("user in safe mode can recover without starting chart scripts", func(t *testing.T) {
		// Given a clean profile, when the user launches in safe mode.
		profile := t.TempDir()
		a, err := newApplication(profile, true)
		checkPluginE2E(t, err)
		defer a.Shutdown()
		if a.Plugins.GlobalInstance(id) != nil || a.Plugins.Active(id) {
			t.Fatal("charts started in safe mode")
		}
		checkPluginE2E(t, a.Shutdown())
		// Then the next normal launch still uses the default.
		if !newV2App(t, profile).Plugins.Active(id) {
			t.Fatal("safe mode disabled default charts permanently")
		}
	})
}

func TestHomeChartSettings(t *testing.T) {
	for _, tc := range []struct{ lang, action, add string }{
		{"en", "Plugin Settings Home Charts", "Add chart"},
		{"zh-Hans", "插件设置 首页榜单", "添加榜单"},
		{"ja", "ホームランキングの設定", "ランキングを追加"},
		{"ko", "홈 차트 설정", "차트 추가"},
	} {
		t.Run("user opens localized chart settings in "+tc.lang, func(t *testing.T) {
			// Given the built-in plugin in the user's language.
			t.Setenv("LANG", tc.lang)
			a := newV2App(t, t.TempDir())
			checkPluginE2E(t, a.Config.Set(config.KeyAppLanguage, tc.lang))
			checkPluginE2E(t, a.ensureMediaPlatform())
			sw := a.newSettingsWindow("test", "dev", nil)
			defer sw.Close()
			sw.SelectPage(settings.PagePlugin)
			view := ui.NewTester(sw.View(), 1280, 960)
			defer view.Close()
			view.SetLocale(tc.lang)
			defer view.SetLocale("")
			view.Frame()
			// When opening settings from the localized plugin card.
			checkPluginE2E(t, view.Click(i18n.In(tc.lang, "settings.plugin.filterLabel")))
			checkPluginE2E(t, view.Click(i18n.In(tc.lang, "settings.plugin.tabInstalled")))
			view.Frame()
			if _, ok := view.Find(tc.action); !ok {
				t.Fatalf("missing plugin settings action %q", tc.action)
			}
			checkPluginE2E(t, view.Click(tc.action))
			view.Frame()
			// Then the chart editor is in the same language.
			if _, ok := view.Find(tc.add); !ok {
				t.Errorf("missing add chart button %q", tc.add)
			}
		})
	}

	t.Run("user can uninstall and reinstall Home Charts from plugin settings", func(t *testing.T) {
		t.Setenv("LANG", "en_US.UTF-8")
		a := newV2App(t, t.TempDir())
		checkPluginE2E(t, a.ensureMediaPlatform())
		const id = "org.beeplayer.charts"
		sw := a.newSettingsWindow("test", "dev", nil)
		defer sw.Close()
		sw.SelectPage(settings.PagePlugin)
		view := ui.NewTester(sw.View(), 1280, 900)
		defer view.Close()
		view.Frame()
		checkPluginE2E(t, view.Click("Filter Plugins"))
		checkPluginE2E(t, view.Click("Installed"))
		view.Frame()
		checkPluginE2E(t, view.Click("Installed Card "+id))
		view.Advance(250 * time.Millisecond)
		checkPluginE2E(t, view.Click("Uninstall Home Charts"))
		waitForPlugin(t, "Home Charts uninstall", func() bool {
			view.Frame()
			_, _, registered := a.activeCatalog(id)
			return a.Plugins.Plugin(id) == nil && !registered
		})
		checkPluginE2E(t, view.Click("Filter Plugins"))
		checkPluginE2E(t, view.Click("Clear Filters"))
		view.Frame()
		checkPluginE2E(t, view.Click("Search Plugin Store"))
		view.Type("Home Charts")
		view.Frame()
		checkPluginE2E(t, view.Click("Store Install "+id))
		view.Advance(250 * time.Millisecond)
		checkPluginE2E(t, view.Click("Install Home Charts"))
		waitForPlugin(t, "Home Charts reinstall", func() bool {
			view.Frame()
			_, settingsVisible := view.Find("Plugin Settings Home Charts")
			_, _, registered := a.activeCatalog(id)
			return settingsVisible && registered && a.Plugins.Active(id)
		})
	})

	t.Run("user reorders the default charts in Settings and can restore the regional lineup", func(t *testing.T) {
		// Given an English profile with built-in charts.
		t.Setenv("LANG", "en_US.UTF-8")
		a := newV2App(t, t.TempDir())
		checkPluginE2E(t, a.ensureMediaPlatform())
		const id = "org.beeplayer.charts"
		sw := a.newSettingsWindow("test", "dev", nil)
		defer sw.Close()
		sw.SelectPage("home-charts")
		v := ui.NewTester(sw.View(), 1200, 960)
		defer v.Close()
		v.Frame()
		const top = "Apple · Top Movies (US)"
		first := func() string {
			_, s, ok := a.activeCatalog(id)
			if !ok || s.Schema.Layout == nil {
				return ""
			}
			rows := s.Schema.Layout.Slots["welcome.home.sections"]
			if len(rows) == 0 {
				return ""
			}
			return rows[0].Label
		}
		// A switch from an English region to English keeps in-flight requests.
		_, before, _ := a.activeCatalog(id)
		checkPluginE2E(t, a.Config.Set(config.KeyAppLanguage, "en"))
		listener := a.pluginHosts.find(id, "event", "localeChanged", "global")
		if listener == nil {
			t.Fatal("missing locale listener")
		}
		_, err := listener.invoke(t.Context(), map[string]any{"locale": "en"})
		checkPluginE2E(t, err)
		if _, after, _ := a.activeCatalog(id); after.Revision != before.Revision {
			t.Fatal("equivalent locale invalidated chart requests")
		}
		// When a chart is moved, the updated order reaches Home immediately.
		checkPluginE2E(t, v.Click("Move down "+top))
		v.Frame()
		waitForPlugin(t, "TV before movies", func() bool { return first() == "Apple · Top TV Seasons (US)" })
		// Then reset restores defaults, including automatic language changes.
		checkPluginE2E(t, v.Click("Reset Shown on Home"))
		v.Frame()
		waitForPlugin(t, "movies first", func() bool { return first() == top })
		checkPluginE2E(t, a.Config.Set(config.KeyAppLanguage, "ja"))
		a.pluginHosts.emit("localeChanged", map[string]any{"locale": "ja"})
		waitForPlugin(t, "Japanese defaults", func() bool { return first() == "Bangumi · 放送中アニメ" })
	})
}

func TestHomeChartsLive(t *testing.T) {
	if os.Getenv("BEEPLAYER_TEST_LIVE_CHARTS") != "1" {
		t.Skip("set BEEPLAYER_TEST_LIVE_CHARTS=1 to query public chart feeds")
	}
	t.Run("user can preview and expand every regional preset", func(t *testing.T) {
		// Given each region's defaults on the built-in plugin.
		ctx := t.Context()
		t.Setenv("LANG", "en_US.UTF-8")
		a := newV2App(t, t.TempDir())
		checkPluginE2E(t, a.ensureMediaPlatform())
		disableV2BuiltinMetadata(t, a)
		const id = "org.beeplayer.charts"
		lib := welcomeLibrary{welcomeBridge{app: a}}
		for _, region := range []struct {
			lang, first string
			count       int
		}{{"en", "apple-us-movies", 3}, {"ja", "bangumi-airing", 3}, {"ko", "apple-kr-movies", 3}, {"zh-Hans", "trending", 11}} {
			checkPluginE2E(t, a.Config.Set(config.KeyAppLanguage, region.lang))
			a.pluginHosts.emit("localeChanged", map[string]any{"locale": region.lang})
			var rows []vfs.LibraryMutation
			waitForPlugin(t, region.lang+" charts", func() bool {
				_, src, ok := a.activeCatalog(id)
				if !ok || src.Schema.Layout == nil {
					return false
				}
				rows = src.Schema.Layout.Slots["welcome.home.sections"]
				return len(rows) == region.count && rows[0].ID == region.first
			})
			for _, row := range rows {
				t.Run("user opens "+row.ID, func(t *testing.T) {
					// When Home requests a five-title preview.
					req := vfs.CatalogQueryRequest{Category: row.Category, Limit: 5}
					page, err := lib.CatalogPage(ctx, id, req, false)
					checkPluginE2E(t, err)
					if len(page.Items) == 0 {
						t.Fatal("empty chart")
					}
					first := page.Items[0]
					// Then the chart exposes identifiable works with posters, and
					// expanding it continues from the preview at a larger page size.
					if first.Title == "" || first.PosterKey == "" || len(first.ExternalIDs) == 0 {
						t.Fatal("missing title, poster or external ID")
					}
					if page.NextCursor != "" {
						req.Cursor, req.Limit = page.NextCursor, 20
						next, err := lib.CatalogPage(ctx, id, req, false)
						checkPluginE2E(t, err)
						if len(next.Items) == 0 || next.Items[0].ID == first.ID {
							t.Fatal("chart did not advance")
						}
					}
				})
			}
		}
	})

	t.Run("user expands a movie chart and can play a matching local file", func(t *testing.T) {
		// Given built-in charts and a local work matching a real title outside the preview.
		ctx := t.Context()
		t.Setenv("LANG", "en_US.UTF-8")
		a := newV2App(t, t.TempDir())
		checkPluginE2E(t, a.ensureMediaPlatform())
		disableV2BuiltinMetadata(t, a)
		const id = "org.beeplayer.charts"
		provider, _, ok := a.activeCatalog(id)
		if !ok {
			t.Fatal("chart provider not registered")
		}
		feed, err := provider.QueryCatalog(ctx, vfs.CatalogQueryRequest{Category: "category:apple-us-movies", Language: "en", Limit: 6})
		checkPluginE2E(t, err)
		if len(feed.Items) < 6 {
			t.Fatal("missing movie chart entries")
		}
		card := feed.Items[5]
		dir := t.TempDir()
		data := pluginE2EWave()
		checkPluginE2E(t, os.WriteFile(filepath.Join(dir, "sample.wav"), data, 0600))
		checkPluginE2E(t, a.LibraryDB.PutSource(ctx, library.Source{ID: "local", Kind: "local", Name: "Films", Endpoint: dir}))
		checkPluginE2E(t, a.LibraryDB.PutMediaItem(ctx, library.MediaItem{ID: "movie", Kind: "movie", Title: card.Title, Year: card.Year}))
		checkPluginE2E(t, a.LibraryDB.PutMediaFile(ctx, library.MediaFile{ID: "sample", SourceID: "local", ItemID: "movie", Path: "sample.wav", Size: int64(len(data))}))
		// When opening Home and expanding the first chart.
		w := a.newWelcomeWindow("test")
		defer w.Close()
		v := ui.NewTester(w.View(), 1440, 1200)
		defer v.Close()
		waitForPlugin(t, "chart preview", func() bool { v.Frame(); return v.HasText(feed.Items[0].Title) })
		checkPluginE2E(t, v.Click("View All Apple · Top Movies (US)"))
		// The local shelf can already show this title behind the modal.
		// Wait for the expanded list and its own clickable sixth entry.
		waitForPlugin(t, "expanded chart", func() bool {
			v.Frame()
			_, open := v.Find("Chart Virtual List @catalog/" + id + ":apple-us-movies")
			return open && v.HasText(card.Title) && v.Click(card.Title) == nil
		})
		// Then the native detail page offers the indexed file without a chart playback provider.
		lib := welcomeLibrary{welcomeBridge{app: a}}
		detail, err := lib.CatalogDetail(ctx, library.CatalogItemID(id, card.ID), "", "", false)
		checkPluginE2E(t, err)
		if !strings.HasPrefix(lib.CatalogDetailWithProgress(&detail.Detail).PlayURL, "beeplayer-file:") {
			t.Fatal("missing local route")
		}
		waitForPlugin(t, "playable detail", func() bool { v.Frame(); return v.HasText("Play") && v.HasText(card.Title) })
	})
}
