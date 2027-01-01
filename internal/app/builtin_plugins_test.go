package app

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/compat"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/extman"
	"github.com/nexmoe/BeePlayer/internal/library"
	"github.com/nexmoe/BeePlayer/internal/plugin"
	"github.com/nexmoe/BeePlayer/internal/sourceplugin"
	"github.com/nexmoe/BeePlayer/internal/ui/welcome"
	"github.com/nexmoe/BeePlayer/internal/vfs"
)

func TestBuiltinSourceIgnoresOldUninstalledState(t *testing.T) {
	const id = "io.beeplayer.source.local"
	profile := t.TempDir()
	pluginDir := filepath.Join(profile, "plugins")
	checkPluginE2E(t, os.MkdirAll(pluginDir, 0700))
	checkPluginE2E(t, os.WriteFile(filepath.Join(pluginDir, ".builtins.json"),
		[]byte(`{"io.beeplayer.source.local":{"installed":false,"enabled":false}}`), 0600))
	a := newV2App(t, profile)
	if got := a.Plugins.NativeSourceKinds(); !slices.Equal(got, []vfs.SourceKind{
		vfs.SourceLocal, vfs.SourceS3, vfs.SourceSMB, vfs.SourceWebDAV, vfs.SourceNFS, vfs.SourceSFTP, vfs.SourceFTP,
	}) {
		t.Fatal(got)
	}
	if a.Plugins.Plugin(extman.YTDLP) != nil || a.Plugins.Plugin(extman.HDRScopes) != nil {
		t.Fatal("store plugins should start uninstalled")
	}

	checkPluginE2E(t, a.ensureMediaPlatform())
	if _, err := os.Stat(filepath.Join(profile, "extensions")); !os.IsNotExist(err) {
		t.Fatalf("a fresh media library should not create a legacy extension directory, got %v", err)
	}
	row := library.Source{ID: "existing-local-source", Kind: "local", Name: "Existing folder", Endpoint: t.TempDir(),
		ConfigJSON: `{"pluginId":"obsolete.source.local"}`}
	checkPluginE2E(t, os.WriteFile(filepath.Join(row.Endpoint, "example.mkv"), []byte("fixture"), 0600))
	checkPluginE2E(t, a.LibraryDB.PutSource(t.Context(), row))
	if err := a.Plugins.Uninstall(id); err == nil {
		t.Fatal("built-in source plugin accepted disable")
	}
	p, err := a.sourceProvider(t.Context(), row.ID)
	checkPluginE2E(t, err)
	path, err := p.(*vfs.Local).PlaybackPath(t.Context(), "example.mkv")
	checkPluginE2E(t, err)
	expected, err := filepath.EvalSymlinks(filepath.Join(row.Endpoint, "example.mkv"))
	checkPluginE2E(t, err)
	if p.ID() != row.ID || path != expected {
		t.Fatal("old plugin state blocked the existing source", p.ID(), path)
	}
}

func TestMediaServerSourcesAreInstalledFromStore(t *testing.T) {
	profile := t.TempDir()
	a := newV2App(t, profile)
	checkPluginE2E(t, a.ensureMediaPlatform())
	settings := a.newSettingsWindow("test", "dev", nil)
	defer settings.Close()
	entries, err := settings.Plugins().FetchStore(t.Context())
	checkPluginE2E(t, err)

	kinds := append([]vfs.SourceKind{vfs.SourceEmby, vfs.SourceJellyfin, vfs.SourcePlex, vfs.SourceFnOS}, testBrandSources...)
	bundled := sourceplugin.Store().BundledEntries
	if len(entries) != len(bundled) {
		t.Fatalf("settings listed %d store entries, want %d", len(entries), len(bundled))
	}
	for _, want := range bundled {
		if !slices.ContainsFunc(entries, func(e plugin.StoreEntry) bool { return e.ID == want.ID }) {
			t.Fatalf("settings omitted store plugin %s", want.ID)
		}
	}
	for _, kind := range kinds {
		t.Run(string(kind), func(t *testing.T) {
			id := "io.beeplayer.source." + string(kind)
			if !slices.ContainsFunc(entries, func(e plugin.StoreEntry) bool { return e.ID == id }) ||
				slices.ContainsFunc(a.Plugins.BuiltinPlugins(), func(p *plugin.ManagedPlugin) bool { return p.Manifest.Identifier == id }) ||
				a.Plugins.Plugin(id) != nil || slices.Contains(a.Plugins.NativeSourceKinds(), kind) {
				t.Fatal("connector must be listed in the store and absent from built-in sources")
			}

			// Model a connection saved by an older version with its original ID and credential reference.
			cfg := welcome.SourceConfig{Kind: kind, PluginID: id}
			credential := `{"username":"saved-user","password":"saved-password"}`
			switch {
			case kind.IsMediaServer():
				cfg.URL, cfg.UserID = "http://127.0.0.1:8096", "legacy-user"
				credential = `{"token":"saved-token"}`
			case kind.IsNASShare():
				cfg.Host, cfg.Port, cfg.Share = "nas.local", "445", "Movies"
			case kind == vfs.SourceNextcloud:
				cfg.URL = "https://cloud.example.org/dav/"
			case kind == vfs.SourceInfiniCloud:
				cfg.URL = "https://home.teracloud.jp/dav/"
			case kind.IsStreaming():
				credential = ""
			}
			raw, err := json.Marshal(cfg)
			checkPluginE2E(t, err)
			row := library.Source{ID: "legacy-" + string(kind), Kind: string(kind), Name: string(kind), Endpoint: firstNonempty(cfg.URL, cfg.Host),
				ConfigJSON: string(raw)}
			if credential != "" {
				row.SecretRef = "saved-credential-" + string(kind)
				checkPluginE2E(t, a.Secrets.Set(row.SecretRef, []byte(credential)))
			}
			checkPluginE2E(t, a.LibraryDB.PutSource(t.Context(), row))
			if view := (welcomeSources{welcomeBridge{app: a}}).sourceItem(row); view.Status != welcome.SourceMissingPlugin {
				t.Fatalf("saved source did not ask for its plugin: %v", view.Status)
			}
			if _, err := a.sourceProviderForUse(t.Context(), row.ID); err == nil {
				t.Fatal("used a source without installing its plugin")
			}

			installed, err := sourceplugin.Store().InstallBundled(t.Context(), id, a.Plugins)
			checkPluginE2E(t, err)
			if installed.Builtin || !installed.Available() || !slices.Contains(a.Plugins.NativeSourceKinds(), kind) {
				t.Fatal("store install did not activate the connector")
			}
			provider, err := a.sourceProviderForUse(t.Context(), row.ID)
			checkPluginE2E(t, err)
			if provider.Kind() != kind || provider.ID() != row.ID {
				t.Fatal("store install did not reconnect the saved source")
			}

			checkPluginE2E(t, a.Plugins.Uninstall(id))
			if _, _, active := a.activeCatalog(row.ID); kind.IsStreaming() && active {
				t.Fatal("disabled index still offered an external playback action")
			}
			a.pluginsChanged()
			waitForPlugin(t, "uninstalled connector removed its provider", func() bool {
				_, live := a.VFSRegistry.Get(row.ID)
				return !live
			})
			if _, err := a.sourceProviderForUse(t.Context(), row.ID); err == nil {
				t.Fatal("uninstalled connector was still usable")
			}
			_, err = sourceplugin.Store().InstallBundled(t.Context(), id, a.Plugins)
			checkPluginE2E(t, err)
			a.pluginsChanged()
			waitForPlugin(t, "reinstalled connector restored its provider", func() bool {
				_, live := a.VFSRegistry.Get(row.ID)
				return live
			})
			checkPluginE2E(t, a.Plugins.Uninstall(id))
			a.pluginsChanged()
			waitForPlugin(t, "uninstalled connector removed its provider", func() bool {
				_, live := a.VFSRegistry.Get(row.ID)
				return !live
			})
			saved, err := a.LibraryDB.GetSource(t.Context(), row.ID)
			checkPluginE2E(t, err)
			if !sameSourceSettings(saved, row) {
				t.Fatal("uninstall changed the saved connection")
			}
			if credential != "" {
				got, err := a.Secrets.Get(row.SecretRef)
				checkPluginE2E(t, err)
				if string(got) != credential {
					t.Fatal("uninstall changed the saved credential")
				}
			}
		})
	}

	_, err = sourceplugin.Store().InstallBundled(t.Context(), "io.beeplayer.source.plex", a.Plugins)
	checkPluginE2E(t, err)
	checkPluginE2E(t, a.Shutdown())
	reopened := newV2App(t, profile)
	if _, enabled := reopened.Plugins.NativeSource(vfs.SourcePlex); !enabled {
		t.Fatal("Plex did not remain installed and active after restarting")
	}
}

func TestBuiltinBilibiliPGCScraper(t *testing.T) {
	const id = "io.beeplayer.scraper.bilibili-pgc"
	for _, tc := range []struct{ locale, name string }{
		{"en", "Bilibili Anime & TV Scraper"},
		{"zh-Hans", "哔哩哔哩番剧刮削器"},
		{"ja", "bilibili アニメ・ドラマ スクレーパー"},
		{"ko", "빌리빌리 애니메이션·TV 스크래퍼"},
	} {
		t.Run("user gets the Bilibili scraper by default in "+tc.locale, func(t *testing.T) {
			// Given a fresh profile with an explicit display language.
			a := newV2App(t, t.TempDir())
			checkPluginE2E(t, a.Config.Set(config.KeyAppLanguage, tc.locale))
			checkPluginE2E(t, a.ensureMediaPlatform())
			// When the user opens the scraper list before installing anything.
			if p := a.Plugins.Plugin(id); p == nil || p.Builtin || !p.CanUninstall() || !slices.Contains(a.ActiveScraperNames(), tc.name) {
				t.Fatal("missing localized default store scraper")
			}
			checkPluginE2E(t, a.Plugins.Uninstall(id))
			if slices.Contains(a.ActiveScraperNames(), tc.name) {
				t.Fatal("removed plugin still provides results")
			}
			_, err := sourceplugin.Store().InstallBundled(t.Context(), id, a.Plugins)
			checkPluginE2E(t, err)
			// Then the reinstalled scraper retains its localized identity.
			if got := a.ActiveScraperNames(); !slices.Contains(got, tc.name) {
				t.Fatalf("want %q in %v", tc.name, got)
			}
			checkPluginE2E(t, a.Plugins.Uninstall(id))
			if slices.Contains(a.ActiveScraperNames(), tc.name) {
				t.Fatal("disabling the plugin did not unregister the scraper")
			}
		})
	}
}

func TestBundledSourcePackagesStayOutOfStore(t *testing.T) {
	a := newV2App(t, t.TempDir())
	packages := sourceplugin.BundledPackages()
	if len(packages.BundledEntries) != 4 {
		t.Fatal(packages.BundledEntries)
	}
	settings := a.newSettingsWindow("test", "dev", nil)
	defer settings.Close()
	entries, err := settings.Plugins().FetchStore(t.Context())
	checkPluginE2E(t, err)
	for _, entry := range packages.BundledEntries {
		if slices.ContainsFunc(entries, func(listed plugin.StoreEntry) bool { return listed.ID == entry.ID }) {
			t.Fatalf("bundled source %s appeared in the store", entry.ID)
		}
		t.Run(entry.Name, func(t *testing.T) {
			installed, err := packages.InstallBundled(t.Context(), entry.ID, a.Plugins)
			checkPluginE2E(t, err)
			if !installed.Available() || installed.Manifest.Identifier != entry.ID || installed.Manifest.Version != entry.Version {
				t.Fatal(installed)
			}
			if installed.Text("en", installed.Manifest.Description) == installed.Text("zh-Hans", installed.Manifest.Description) {
				t.Fatal("package description did not localize")
			}
			checkPluginE2E(t, a.Plugins.TriggerActivation("onStartup"))
			if js := a.Plugins.GlobalInstance(entry.ID); js != nil {
				value, err := js.Eval(`typeof globalThis["` + compat.LegacyNamespace + `"] === "undefined" && typeof beeplayer.http.get === "function"`)
				checkPluginE2E(t, err)
				if value != true {
					t.Fatal(value)
				}
			}
		})
	}
}

func TestSavedSourceReconnectsOnFirstUse(t *testing.T) {
	const id = "org.beeplayer.opencinema"
	a := newV2App(t, t.TempDir())
	if schemas := a.pluginSourceSchemas(); len(schemas) != 0 {
		t.Fatalf("a clean profile advertised uninstalled plugins: %+v", schemas)
	}
	cfg := welcome.SourceConfig{Kind: welcome.SourcePlugin, PluginID: id}
	if _, err := a.AddVFSSource(t.Context(), cfg); err == nil || a.sourcePlugin(id) != nil {
		t.Fatal("creating a new source installed a plugin from the store")
	}
	_, err := sourceplugin.BundledPackages().InstallBundled(t.Context(), id, a.Plugins)
	checkPluginE2E(t, err)
	schemas := a.pluginSourceSchemas()
	if len(schemas) != 1 || schemas[0].PluginID != id {
		t.Fatalf("unexpected providers after install: %+v", schemas)
	}
	row, err := a.AddVFSSource(t.Context(), welcome.SourceConfig{Kind: welcome.SourcePlugin, PluginID: id, ProviderKey: schemas[0].ProviderKey})
	checkPluginE2E(t, err)
	checkPluginE2E(t, a.Plugins.Uninstall(id))
	if schemas := a.pluginSourceSchemas(); len(schemas) != 0 {
		t.Fatalf("a disabled plugin still advertised a source: %+v", schemas)
	}
	if _, err := a.AddVFSSource(t.Context(), cfg); err == nil || a.sourcePlugin(id) != nil {
		t.Fatal("creating a new source enabled a disabled plugin")
	}
	view := (welcomeSources{welcomeBridge{app: a}}).sourceItem(row)
	if view.Status != welcome.SourceNeedsPlugin || view.LastError != "" {
		t.Fatalf("uninstalled bundled source should be ready to reconnect, got %+v", view)
	}
	a.restoreSources(t.Context(), false)
	if a.sourcePlugin(id) != nil {
		t.Fatal("background restore enabled a disabled plugin")
	}
	p, err := a.sourceProviderForUse(t.Context(), row.ID)
	checkPluginE2E(t, err)
	if !a.sourcePlugin(id).Available() || p.ID() != row.ID {
		t.Fatal("first use did not recover the saved source")
	}
	checkPluginE2E(t, a.Plugins.Uninstall(id))
	if a.sourcePlugin(id) != nil {
		t.Fatal("uninstalled package remained in the plugin manager")
	}
	p, err = a.sourceProviderForUse(t.Context(), row.ID)
	checkPluginE2E(t, err)
	if a.sourcePlugin(id) == nil || p.ID() != row.ID {
		t.Fatal("reinstalled plugin did not reconnect the original source")
	}

}

func TestExternalPluginUpgradesFromSeparatePackage(t *testing.T) {
	const id = testCatalogPluginID
	for _, enabled := range []bool{true, false} {
		t.Run(fmt.Sprintf("enabled=%t", enabled), func(t *testing.T) {
			profile := t.TempDir()
			pluginsDir := filepath.Join(profile, "plugins")
			root := filepath.Join(pluginsDir, id+compat.LegacyBundleExtension)
			checkPluginE2E(t, os.MkdirAll(root, 0700))
			checkPluginE2E(t, os.WriteFile(filepath.Join(root, "Info.json"), []byte(`{
				"beeplayerApiVersion":2,
				"identifier":"org.example.catalog",
				"name":"Example Catalog",
				"version":"2.0.0",
				"author":{"name":"Example Author"},
				"entry":"main.js",
				"permissions":["beeplayer-source","console","ui-slots"]
			}`), 0600))
			checkPluginE2E(t, os.WriteFile(filepath.Join(root, "main.js"), []byte("// Legacy plugin fixture\n"), 0600))
			state, err := json.Marshal(map[string]bool{id: enabled})
			checkPluginE2E(t, err)
			checkPluginE2E(t, os.WriteFile(filepath.Join(pluginsDir, ".enabled.json"), state, 0600))
			data := filepath.Join(profile, "plugin-data", id)
			checkPluginE2E(t, os.MkdirAll(data, 0700))
			checkPluginE2E(t, os.WriteFile(filepath.Join(data, "kept.txt"), []byte("keep"), 0600))

			a := newV2App(t, profile)
			p := a.Plugins.Plugin(id)
			if p == nil || p.Manifest.Version != "2.0.0" || !p.Available() || p.Root != root {
				t.Fatalf("startup changed the installed plugin: %+v", p)
			}
			p = installCatalogTestPackage(t, a)
			if p.Manifest.Version != "2.0.6" || p.Root != root {
				t.Fatalf("unexpected state after explicit upgrade: %+v", p)
			}
			schemas, err := a.prepareSourcePlugin(t.Context(), id)
			checkPluginE2E(t, err)
			if len(schemas) == 0 {
				t.Fatal("the upgraded plugin did not register its source")
			}
			if content, err := os.ReadFile(filepath.Join(data, "kept.txt")); err != nil || string(content) != "keep" {
				t.Fatalf("the plugin data did not survive upgrade: %q, %v", content, err)
			}
		})
	}
}

func TestPluginCollectionListAppliesLive(t *testing.T) {
	profile := t.TempDir()
	prefs := filepath.Join(profile, "plugins", ".preferences")
	checkPluginE2E(t, os.MkdirAll(prefs, 0700))
	prefsFile := filepath.Join(prefs, testCatalogPluginID+".json")

	a := newV2App(t, profile)
	checkPluginE2E(t, a.Config.Set(config.KeyAppLanguage, "en"))
	installCatalogTestPackage(t, a)
	src, err := a.AddVFSSource(t.Context(), welcome.SourceConfig{Kind: welcome.SourcePlugin, PluginID: testCatalogPluginID})
	checkPluginE2E(t, err)
	sections := func() []vfs.LibraryMutation {
		_, src, ok := a.activeCatalog(src.ID)
		if !ok {
			return nil
		}
		return src.Schema.Layout.Slots["welcome.home.sections"]
	}
	initial := sections()
	if len(initial) != 5 || initial[0].ID != "trending" || initial[1].ID != "nowplaying" || initial[2].ID != "col-hot_movies" || initial[3].ID != "animehot" || initial[4].ID != "col-hot_variety" {
		t.Fatalf("initial sections = %+v", initial)
	}

	sw := a.newSettingsWindow("test", "dev", nil)
	defer sw.Close()
	sw.SelectPage("example-catalog")
	view := ui.NewTester(sw.View(), 1080, 760)
	defer view.Close()
	view.Frame()
	click := func(label string) {
		t.Helper()
		checkPluginE2E(t, view.Click(label))
		view.Frame()
	}
	if !view.HasText("Trending Now") || !view.HasText("In Theaters") || !view.HasText("Top Anime") {
		t.Fatal("settings did not show the default collection list")
	}
	click("Move down Trending Now")
	waitForPlugin(t, "reordered home lists", func() bool { rows := sections(); return len(rows) == 5 && rows[0].ID == "nowplaying" })
	click("Rename In Theaters")
	click("New name")
	view.Key(ui.Cmd, ui.KeyA)
	view.Type("At the movies")
	view.Frame()
	click("Save name")
	waitForPlugin(t, "renamed home list", func() bool { rows := sections(); return len(rows) == 5 && rows[0].Label == "At the movies" })
	click("Remove Trending Now")
	waitForPlugin(t, "removed home list", func() bool { return len(sections()) == 4 })
	click("Show At the movies as Poster")
	waitForPlugin(t, "switched home list to shelf", func() bool {
		rows := sections()
		return len(rows) == 4 && rows[0].ID == "nowplaying" && rows[0].Presentation == "shelf" && rows[0].Settings == nil
	})
	click("Add list")
	click("Add Korean Picks")
	waitForPlugin(t, "added recommended list", func() bool {
		rows := sections()
		return len(rows) == 5 && rows[4].ID == "col-korean_picks" && rows[4].Presentation == "ranking"
	})
	click("Add by share link")
	click("Collection share link")
	view.Type("https://lists.example.org/collections/Custom123?share=1")
	click("List name")
	view.Type("My list")
	view.Frame()
	click("Add to list")
	waitForPlugin(t, "added custom list", func() bool {
		rows := sections()
		return len(rows) == 6 && rows[5].Category == "category:col-Custom123" && rows[5].Label == "My list" && rows[5].Presentation == "ranking"
	})

	list := []string{"korean_picks | Weekend", "Custom123 | My list"}
	for i := range 53 {
		list = append(list, fmt.Sprintf("custom_%02d", i))
	}
	custom := strings.Join(list, "\n")
	checkPluginE2E(t, a.setPluginSetting(testCatalogPluginID, "homeLists", custom))
	waitForPlugin(t, "saved home lists", func() bool {
		rows := sections()
		return len(rows) == 55 && rows[0].Label == "Weekend" && rows[1].Label == "My list" &&
			rows[1].Category == "category:col-Custom123" && rows[54].ID == "col-custom_52"
	})
	data, err := os.ReadFile(prefsFile)
	checkPluginE2E(t, err)
	var stored map[string]any
	checkPluginE2E(t, json.Unmarshal(data, &stored))
	if stored["homeLists"] != custom {
		t.Fatal("the edited list did not persist")
	}
	checkPluginE2E(t, a.setPluginSetting(testCatalogPluginID, "homeLists", ""))
	waitForPlugin(t, "all home lists removed", func() bool { return len(sections()) == 0 })
}
