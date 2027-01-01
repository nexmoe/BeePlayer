package app

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/nexmoe/BeePlayer/internal/extman"
	"github.com/nexmoe/BeePlayer/internal/library"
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
	if got := a.Plugins.BuiltinSourceKinds(); !slices.Equal(got, []vfs.SourceKind{
		vfs.SourceLocal, vfs.SourceS3, vfs.SourceSMB, vfs.SourceWebDAV, vfs.SourceNFS, vfs.SourceSFTP, vfs.SourceFTP,
		vfs.SourceJellyfin, vfs.SourceEmby, vfs.SourcePlex,
	}) {
		t.Fatal(got)
	}
	if a.Plugins.BuiltinEnabled(extman.YTDLP) || a.Plugins.BuiltinEnabled(extman.HDRScopes) || a.ExtMan != nil {
		t.Fatal("on-demand plugins should start uninstalled without initializing the downloader")
	}

	checkPluginE2E(t, a.ensureMediaPlatform())
	row := library.Source{ID: "existing-local-source", Kind: "local", Name: "Existing folder", Endpoint: t.TempDir(),
		ConfigJSON: `{"pluginId":"obsolete.source.local"}`}
	checkPluginE2E(t, os.WriteFile(filepath.Join(row.Endpoint, "example.mkv"), []byte("fixture"), 0600))
	checkPluginE2E(t, a.LibraryDB.PutSource(t.Context(), row))
	if err := a.Plugins.Disable(id); err == nil {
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

func TestBundledStoreInstallsNativePlugins(t *testing.T) {
	a := newV2App(t, t.TempDir())
	store := sourceplugin.Store()
	entries, err := store.Fetch(t.Context())
	checkPluginE2E(t, err)
	if len(entries) != 5 {
		t.Fatal(entries)
	}
	for _, entry := range entries {
		t.Run(entry.Name, func(t *testing.T) {
			installed, err := store.InstallBundled(t.Context(), entry.ID, a.Plugins)
			checkPluginE2E(t, err)
			if !installed.Enabled || installed.Manifest.Identifier != entry.ID || installed.Manifest.Version != entry.Version {
				t.Fatal(installed)
			}
			if installed.Text("en", installed.Manifest.Description) == installed.Text("zh-Hans", installed.Manifest.Description) {
				t.Fatal("package description did not localize")
			}
			checkPluginE2E(t, a.Plugins.TriggerActivation("onStartup"))
			if js := a.Plugins.GlobalInstance(entry.ID); js != nil {
				value, err := js.Eval(`typeof iina === "undefined" && typeof beeplayer.http.get === "function"`)
				checkPluginE2E(t, err)
				if value != true {
					t.Fatal(value)
				}
			}
		})
	}
}

func TestSourcePluginPreparesOnFirstUse(t *testing.T) {
	const id = "org.beeplayer.opencinema"
	a := newV2App(t, t.TempDir())
	if !slices.ContainsFunc(a.availableSourcePlugins(), func(schema welcome.PluginSourceSchema) bool {
		return schema.PluginID == id && schema.NeedsSetup
	}) || a.sourcePlugin(id) != nil {
		t.Fatal("unused bundled source should appear without being installed")
	}
	schemas, err := a.prepareSourcePlugin(t.Context(), id)
	checkPluginE2E(t, err)
	if len(schemas) == 0 || a.sourcePlugin(id) == nil {
		t.Fatal("first use did not install and activate the source")
	}
	row, err := a.AddVFSSource(t.Context(), welcome.SourceConfig{Kind: welcome.SourcePlugin, PluginID: id, ProviderKey: schemas[0].ProviderKey})
	checkPluginE2E(t, err)
	checkPluginE2E(t, a.Plugins.Disable(id))
	view := (welcomeSources{welcomeBridge{app: a}}).sourceItem(row)
	if view.Status != welcome.SourceNeedsPlugin || view.LastError != "" {
		t.Fatalf("disabled source should be ready to reconnect, got %+v", view)
	}
	a.restoreSources(t.Context(), false)
	if a.sourcePlugin(id).Enabled {
		t.Fatal("background restore enabled a disabled plugin")
	}
	p, err := a.sourceProviderForUse(t.Context(), row.ID)
	checkPluginE2E(t, err)
	if !a.sourcePlugin(id).Enabled || p.ID() != row.ID {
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

func TestOpenStreamStartupMigratesOldPackage(t *testing.T) {
	const id = "org.beeplayer.openstream"
	for _, enabled := range []bool{true, false} {
		t.Run(fmt.Sprintf("enabled=%t", enabled), func(t *testing.T) {
			profile := t.TempDir()
			pluginsDir := filepath.Join(profile, "plugins")
			root := filepath.Join(pluginsDir, id+".iinaplugin")
			checkPluginE2E(t, os.MkdirAll(root, 0700))
			checkPluginE2E(t, os.WriteFile(filepath.Join(root, "Info.json"), []byte(`{
				"beeplayerApiVersion":2,
				"identifier":"org.beeplayer.openstream",
				"name":"OpenStream",
				"version":"2.0.0",
				"author":{"name":"BeePlayer Community"},
				"entry":"main.js",
				"permissions":["beeplayer-source","network-request","console","ui-slots"],
				"allowedDomains":["*"]
			}`), 0600))
			checkPluginE2E(t, os.WriteFile(filepath.Join(root, "main.js"), []byte(`iina.http.get("https://m.douban.com");`), 0600))
			state, err := json.Marshal(map[string]bool{id: enabled})
			checkPluginE2E(t, err)
			checkPluginE2E(t, os.WriteFile(filepath.Join(pluginsDir, ".enabled.json"), state, 0600))
			data := filepath.Join(profile, "plugin-data", id)
			checkPluginE2E(t, os.MkdirAll(data, 0700))
			checkPluginE2E(t, os.WriteFile(filepath.Join(data, "kept.txt"), []byte("keep"), 0600))

			a := newV2App(t, profile)
			p := a.Plugins.Plugin(id)
			if p == nil || p.Manifest.Version != "2.0.1" || p.Enabled != enabled || p.Root != root {
				t.Fatalf("unexpected state after migration: %+v", p)
			}
			if enabled {
				schemas, err := a.prepareSourcePlugin(t.Context(), id)
				checkPluginE2E(t, err)
				if len(schemas) == 0 {
					t.Fatal("the migrated plugin did not register its source")
				}
			}
			if content, err := os.ReadFile(filepath.Join(data, "kept.txt")); err != nil || string(content) != "keep" {
				t.Fatalf("the plugin data did not survive upgrade: %q, %v", content, err)
			}
		})
	}
}
