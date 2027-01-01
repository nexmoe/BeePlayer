package app

import (
	"context"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/ipc"
	"github.com/nexmoe/BeePlayer/internal/plugin"
	"github.com/nexmoe/BeePlayer/internal/ui/menu"
	"github.com/nexmoe/BeePlayer/internal/ui/settings"
	"github.com/nexmoe/BeePlayer/internal/ui/welcome"
)

func packTestBeePlugin(t *testing.T, id, name, version, script string, readme ...string) string {
	t.Helper()
	src := t.TempDir()
	manifest := `{"beeplayerApiVersion":2,"identifier":"` + id + `","name":"` + name + `","version":"` + version + `","author":{"name":"Test"},"entry":"main.js","globalEntry":"main.js","activationEvents":["onStartup"],"permissions":["console"]}`
	if err := os.WriteFile(filepath.Join(src, "Info.json"), []byte(manifest), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "main.js"), []byte(script), 0600); err != nil {
		t.Fatal(err)
	}
	if len(readme) > 0 {
		checkPluginE2E(t, os.WriteFile(filepath.Join(src, "README.md"), []byte(readme[0]), 0600))
	}
	out := filepath.Join(t.TempDir(), name+"-"+version+".beeplugin")
	if err := plugin.PackPlugin(src, out); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestOpenBeePluginOpensDetailsDialogForUserInstallAndUpgrade(t *testing.T) {
	a, err := NewApplication(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer a.Shutdown()

	const id = "org.beeplayer.test.directopen"
	v1 := packTestBeePlugin(t, id, "DirectOpen", "1.0.0", `globalThis.__ver = "1.0.0";`)
	v2 := packTestBeePlugin(t, id, "DirectOpen", "1.1.0", `globalThis.__ver = "1.1.0";`)

	// Opening a .beeplugin immediately opens the plugin details dialog without installing or launching mpv.
	if _, err := a.openRequest(ipc.OpenRequest{Files: []string{v1}}); err != nil {
		t.Fatalf("open v1 .beeplugin: %v", err)
	}
	if len(a.Players.All()) != 0 {
		t.Fatalf("expected no player created for .beeplugin, got %d", len(a.Players.All()))
	}
	if a.SettingsWindow == nil || a.SettingsWindow.SelectedPage() != settings.PagePlugin {
		t.Fatalf("expected Settings on PagePlugin, got window=%v", a.SettingsWindow)
	}
	if !a.SettingsWindow.IsPluginDialogOpen() {
		t.Fatal("expected plugin details dialog to open immediately")
	}
	if got := a.SettingsWindow.PluginDialogTargetID(); got != id {
		t.Fatalf("dialog target = %q, want %q", got, id)
	}
	if got := a.SettingsWindow.PendingLocalPluginArchive(); got != v1 {
		t.Fatalf("pending archive = %q, want %q", got, v1)
	}
	if found := a.Plugins.Plugin(id); found != nil {
		t.Fatalf("expected plugin not to be installed before dialog confirmation, got %+v", found)
	}

	// Render Settings and confirm installation through the dialog.
	tt := ui.NewTester(a.SettingsWindow.View(), 900, 760)
	t.Cleanup(func() {
		tt.SetLocale("")
		tt.Close()
	})
	tt.SetLocale("en")
	tt.Frame()
	tt.Advance(200 * time.Millisecond)

	if _, ok := tt.Find("Plugin Dialog"); !ok {
		t.Fatal("Plugin Dialog not found")
	}
	if err := tt.Click("Install DirectOpen"); err != nil {
		t.Fatalf("click Install DirectOpen: %v", err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		tt.Frame()
		if p := a.Plugins.Plugin(id); p != nil && p.Available() && p.Manifest.Version == "1.0.0" && a.SettingsWindow.PendingLocalPluginArchive() == "" {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	found := a.Plugins.Plugin(id)
	if found == nil || !found.Available() || found.Manifest.Version != "1.0.0" {
		t.Fatalf("expected v1.0.0 enabled after dialog install, got %+v", found)
	}

	// Opening a newer .beeplugin via file:// URL opens the details dialog for upgrade instead of upgrading directly.
	fileURL := (&url.URL{Scheme: "file", Path: filepath.ToSlash(v2)}).String()
	if err := a.HandleURL(fileURL); err != nil {
		t.Fatalf("HandleURL v2 .beeplugin: %v", err)
	}
	if len(a.Players.All()) != 0 {
		t.Fatalf("expected no player created on upgrade, got %d", len(a.Players.All()))
	}
	if !a.SettingsWindow.IsPluginDialogOpen() || a.SettingsWindow.PendingLocalPluginArchive() != v2 {
		t.Fatalf("expected plugin dialog open for v2 archive %q, open=%v pending=%q", v2, a.SettingsWindow.IsPluginDialogOpen(), a.SettingsWindow.PendingLocalPluginArchive())
	}
	if cur := a.Plugins.Plugin(id); cur == nil || cur.Manifest.Version != "1.0.0" {
		t.Fatalf("expected v1.0.0 still installed before user confirms update, got %+v", cur)
	}

	tt.Frame()
	tt.Advance(200 * time.Millisecond)
	if err := tt.Click("Update DirectOpen"); err != nil {
		t.Fatalf("click Update DirectOpen: %v", err)
	}
	deadline = time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		tt.Frame()
		if p := a.Plugins.Plugin(id); p != nil && p.Available() && p.Manifest.Version == "1.1.0" && a.SettingsWindow.PendingLocalPluginArchive() == "" {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	found = a.Plugins.Plugin(id)
	if found == nil || !found.Available() || found.Manifest.Version != "1.1.0" {
		t.Fatalf("expected v1.1.0 enabled after dialog upgrade, got %+v", found)
	}

	a.SettingsWindow.ClosePluginDialog()
	tt.Frame()

	// Opening an invalid .beeplugin reports an error without creating a player or opening the dialog.
	bad := filepath.Join(t.TempDir(), "broken.beeplugin")
	if err := os.WriteFile(bad, []byte("not a zip"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := a.openRequest(ipc.OpenRequest{Files: []string{bad}}); err == nil {
		t.Fatal("expected error for invalid .beeplugin")
	}
	if len(a.Players.All()) != 0 {
		t.Fatalf("expected no player on invalid .beeplugin, got %d", len(a.Players.All()))
	}
	if a.SettingsWindow.IsPluginDialogOpen() {
		t.Fatal("expected plugin dialog not to open for invalid .beeplugin")
	}
}

func TestPluginUpgradeCompletesWhileUIThreadIsBusy(t *testing.T) {
	if os.Getenv(storageDesktopTest) != "1" {
		exe, err := os.Executable()
		checkPluginE2E(t, err)
		ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, exe, "-test.run=^TestPluginUpgradeCompletesWhileUIThreadIsBusy$", "-test.v")
		cmd.Env = append(os.Environ(), storageDesktopTest+"=1")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("desktop: %v\n%s", err, out)
		}
		return
	}
	a := v2App(t, t.TempDir())
	const id = "org.example.upgrade-menu"
	a.Menu = menu.New(menu.MenuDeps{Manager: a.Players, Config: a.Config, Plugins: a.Plugins, PluginMenus: a.PluginMenus})
	v1 := packTestBeePlugin(t, id, "Upgrade", "1.0.0", "")
	v2 := packTestBeePlugin(t, id, "Upgrade", "2.0.0", "")
	_, _, err := a.Plugins.InstallOrUpgradePackage(v1)
	checkPluginE2E(t, err)
	result := make(chan error, 1)
	var stalled bool
	mygo.RunOnMain(func() {
		go func() {
			_, _, err := a.Plugins.InstallOrUpgradePackage(v2)
			result <- err
		}()
		select {
		case err = <-result:
		case <-time.After(2 * time.Second):
			stalled = true
		}
	})
	if stalled {
		checkPluginE2E(t, <-result)
		t.Fatal("plugin upgrade waited for a native menu refresh on the UI thread")
	}
	checkPluginE2E(t, err)
	if p := a.Plugins.Plugin(id); p == nil || !p.Available() || p.Manifest.Version != "2.0.0" {
		t.Fatalf("updated plugin = %+v", p)
	}
}

func TestPluginActivationUsesPackagedAppVersion(t *testing.T) {
	t.Setenv("MYGO_ENV", "production")
	previousVersion, previousBundleVersion := Version, mygo.App.Version()
	Version = "dev"
	mygo.App.SetVersion("1.3.1")
	t.Cleanup(func() {
		Version = previousVersion
		mygo.App.SetVersion(previousBundleVersion)
	})
	const id = "org.example.minimum-app-version"
	dir := t.TempDir()
	installV2(t, dir, id, false, map[string]any{"minBeePlayerVersion": "1.3.0"}, "")
	a := v2App(t, dir)
	checkPluginE2E(t, a.Plugins.PrepareInstalled(id))
}

func TestPluginActivationUsesDevBuildVersion(t *testing.T) {
	t.Run("packaged dev build uses bundle version while buildVersion stays dev", func(t *testing.T) {
		t.Setenv("MYGO_ENV", "development")
		previousVersion, previousBundleVersion := Version, mygo.App.Version()
		Version = "dev"
		mygo.App.SetVersion("9.9.0")
		t.Cleanup(func() {
			Version = previousVersion
			mygo.App.SetVersion(previousBundleVersion)
		})
		if got := buildVersion(); got != "dev" {
			t.Fatalf("buildVersion() = %q, want dev", got)
		}
		const id = "org.example.dev-bundle-version"
		dir := t.TempDir()
		installV2(t, dir, id, false, map[string]any{"minBeePlayerVersion": "9.9.0"}, "")
		a := v2App(t, dir)
		checkPluginE2E(t, a.Plugins.PrepareInstalled(id))
	})
	t.Run("unpackaged dev build falls back to aligned default version", func(t *testing.T) {
		t.Setenv("MYGO_ENV", "development")
		previousVersion, previousBundleVersion := Version, mygo.App.Version()
		Version = "dev"
		mygo.App.SetVersion("")
		t.Cleanup(func() {
			Version = previousVersion
			mygo.App.SetVersion(previousBundleVersion)
		})
		const id = "org.example.dev-default-version"
		dir := t.TempDir()
		installV2(t, dir, id, false, map[string]any{"minBeePlayerVersion": "1.3.0"}, "")
		a := v2App(t, dir)
		checkPluginE2E(t, a.Plugins.PrepareInstalled(id))
	})
}

func confirmLegacyUpdate(t *testing.T, tt *ui.Tester, version string) {
	t.Helper()
	waitForPlugin(t, "the reviewed version and feature warning", func() bool {
		tt.Frame()
		return tt.HasText("Cancel") && tt.HasText("Feature changes could not be verified.")
	})
	tt.Advance(250 * time.Millisecond)
	checkPluginE2E(t, tt.Click("Update to "+version))
}

func TestFailedPluginUpgradeKeepsErrorVisible(t *testing.T) {
	a := v2App(t, t.TempDir())
	const id = "org.example.bad-upgrade"
	v1 := packTestBeePlugin(t, id, "Upgrade", "1.0.0", "")
	v2 := packTestBeePlugin(t, id, "Upgrade", "2.0.0", `throw new Error("fixture startup failed");`,
		"# Guide\n\n"+strings.Repeat("Long instructions.\n\n", 100))
	_, _, err := a.Plugins.InstallOrUpgradePackage(v1)
	checkPluginE2E(t, err)
	_, err = a.openRequest(ipc.OpenRequest{Files: []string{v2}})
	checkPluginE2E(t, err)
	tt := ui.NewTester(a.SettingsWindow.View(), 390, 760)
	defer tt.Close()
	tt.SetLocale("en")
	defer tt.SetLocale("")
	tt.Frame()
	tt.Advance(200 * time.Millisecond)
	checkPluginE2E(t, tt.Click("Update Upgrade"))
	confirmLegacyUpdate(t, tt, "2.0.0")
	waitForPlugin(t, "an update error visible on the phone-sized dialog", func() bool {
		tt.Frame()
		return tt.HasText("Update failed. Restored 1.0.0.") && tt.HasExactText("Choose another file")
	})
	var message string
	for _, line := range tt.Texts() {
		if strings.Contains(line, "Update failed. Restored 1.0.0.") {
			message = line
			break
		}
	}
	errorBox, ok := tt.Find(message)
	if !ok || errorBox.Y < 0 || errorBox.Y+errorBox.H > 760 {
		t.Fatalf("error is outside the dialog viewport: %+v", errorBox)
	}
	if p := a.Plugins.Plugin(id); p == nil || !p.Available() || p.Manifest.Version != "1.0.0" {
		t.Fatalf("previous plugin after a failed update = %+v", p)
	}
	if tt.HasExactText("Retry") {
		t.Fatal("activation failure offered as a temporary network error")
	}
}

func TestWelcomeScraperStatusDuringPluginUpgrade(t *testing.T) {
	dir := t.TempDir()
	const lazy = "org.example.lazy-scraper"
	installV2(t, dir, lazy, false, map[string]any{"activationEvents": []string{"onScraperNeeded"}}, "")
	a := v2App(t, dir, lazy)
	checkPluginE2E(t, a.ensureMediaPlatform())
	const id = "org.example.in-progress"
	v1 := packTestBeePlugin(t, id, "Upgrade", "1.0.0", "")
	v2 := packTestBeePlugin(t, id, "Upgrade", "2.0.0", "")
	_, _, err := a.Plugins.InstallOrUpgradePackage(v1)
	checkPluginE2E(t, err)

	entered, resume := make(chan struct{}), make(chan struct{})
	unblock := sync.OnceFunc(func() { close(resume) })
	defer unblock()
	a.PluginMenus.SetOnChange(sync.OnceFunc(func() {
		close(entered)
		<-resume
	}))
	upgraded := make(chan error, 1)
	go func() {
		_, _, err := a.Plugins.InstallOrUpgradePackage(v2)
		upgraded <- err
	}()
	waitForPluginSignal(t, "the upgrade to start unloading the old plugin", entered)
	rendered := make(chan struct{})
	go func() {
		_ = (welcomeLibrary{welcomeBridge{app: a}}).ScraperStatus()
		close(rendered)
	}()
	waitForPluginSignal(t, "scraper availability while plugin activation is locked", rendered)
	unblock()
	checkPluginE2E(t, <-upgraded)
	waitForPlugin(t, "the lazy scraper to activate after the update", func() bool {
		return a.Plugins.State(lazy) == plugin.StateActive
	})
}

const testCatalogPluginID = "org.example.catalog"

func installCatalogTestPackage(t *testing.T, a *Application) *plugin.ManagedPlugin {
	t.Helper()
	src := t.TempDir()
	manifest := `{
		"beeplayerApiVersion": 2,
		"identifier": "org.example.catalog",
		"name": "Example Catalog",
		"version": "2.0.6",
		"author": {"name": "Example Author"},
		"entry": "main.js",
		"globalEntry": "main.js",
		"activationEvents": ["onStartup", "onSource:org.example.catalog"],
		"permissions": ["beeplayer-source", "console", "ui-slots"],
		"settingsSchema": {
			"page": {"id": "example-catalog", "title": "Example Catalog"},
			"sections": [{
				"id": "lists",
				"title": "Home Lists",
				"items": [{
					"type": "collection-list",
					"key": "homeLists",
					"title": "Shown on Home",
					"description": "Manage Home lists.",
					"collectionList": {
						"presetsKey": "listPresets",
						"presentations": ["ranking", "shelf"],
						"maxItems": 55,
						"linkPattern": "^https://lists\\.example\\.org/collections/([\\w-]+)/?(?:[?#][^\\s]*)?$",
						"allowCustom": true,
						"addLabel": "Add list",
						"customLabel": "Add by share link",
						"linkPlaceholder": "Collection share link",
						"namePlaceholder": "List name"
					}
				}]
			}]
		},
		"preferenceDefaults": {
			"listPresets": [
				{"id": "trending", "collection": "hot_series", "label": "Trending Now", "presentation": "ranking", "default": true},
				{"id": "nowplaying", "collection": "box_office", "label": "In Theaters", "presentation": "ranking", "default": true},
				{"collection": "hot_movies", "label": "Top Movies", "presentation": "ranking", "default": true},
				{"id": "animehot", "collection": "hot_anime", "label": "Top Anime", "presentation": "ranking", "default": true},
				{"collection": "hot_variety", "label": "Top Variety", "presentation": "ranking", "default": true},
				{"collection": "korean_picks", "label": "Korean Picks", "presentation": "ranking"}
			]
		}
	}`
	script := `
const presets = beeplayer.preferences.get("listPresets") || [];
const validPres = new Set(["ranking", "shelf"]);
function parse(text) {
  const out = [], seen = new Set();
  for (const line of String(text || "").split(/\r?\n/)) {
    if (out.length >= 55) break;
    const [raw, ...rest] = line.split("|");
    const input = raw.trim();
    if (!input) continue;
    const m = /^https:\/\/lists\.example\.org\/collections\/([\w-]+)\/?(?:[?#][^\s]*)?$/.exec(input);
    const col = m ? m[1] : input;
    if (!/^[a-zA-Z0-9][\w-]{0,59}$/.test(col) || seen.has(col)) continue;
    const preset = presets.find(p => p.collection === col);
    let pres = (preset && validPres.has(preset.presentation)) ? preset.presentation : "ranking";
    let labelParts = rest;
    if (rest.length >= 2 && validPres.has(rest[rest.length - 1].trim())) {
      pres = rest[rest.length - 1].trim();
      labelParts = rest.slice(0, -1);
    }
    const label = labelParts.join("|").trim() || (preset ? preset.label : col);
    out.push({ id: (preset && preset.id) || "col-" + col, collection: col, label, presentation: pres });
    seen.add(col);
  }
  return out;
}
const prefs = beeplayer.preferences;
let raw = prefs.get("homeLists");
if (typeof raw !== "string") {
  raw = presets.filter(p => p.default).map(p => p.collection + " | " + p.label + " | " + (p.presentation || "ranking")).join("\n");
  prefs.set("homeLists", raw);
  prefs.sync();
}
let unregister;
function register(val) {
  const rows = parse(val);
  const off = beeplayer.vfs.registerProvider({
    id: "catalog", name: "Example Catalog", scan: false, scrape: false, multiInstance: true,
    configSchema: { label: "Example Catalog", defaultName: "Example Catalog", fields: [] },
    library: {
      categories: rows.map(r => ({ id: r.id, label: r.label })),
      catalog: { version: 1, categories: ["movies", "series", ...rows.map(r => "category:" + r.id)], sorts: ["relevance"] },
      layout: {
        preset: "media",
        slots: {
          "welcome.home.sections": rows.map((r, i) => ({
            kind: "insert", presentation: r.presentation, id: r.id, sharedKey: r.id, label: r.label,
            category: "category:" + r.id,
            placement: { position: "before", anchor: "builtin:welcome.home.recentlyAdded", priority: (i + 1) * 10 }
          }))
        }
      }
    },
    queryCatalog() { return { items: [] }; },
    searchCatalog() { return { items: [] }; },
    getCatalogDetail() { return { card: { id: "x", title: "x", mediaKind: "movie" }, episodes: [] }; },
    list() { return []; },
    stat() { return null; },
    resolveStream() { throw new Error("not implemented"); }
  });
  if (unregister) unregister();
  unregister = off;
}
register(raw);
prefs.onChange("homeLists", v => register(v));
`
	checkPluginE2E(t, os.WriteFile(filepath.Join(src, "Info.json"), []byte(manifest), 0600))
	checkPluginE2E(t, os.WriteFile(filepath.Join(src, "main.js"), []byte(script), 0600))
	pkg := filepath.Join(t.TempDir(), "org.example.catalog-2.0.6.beeplugin")
	checkPluginE2E(t, plugin.PackPlugin(src, pkg))
	installed, _, err := a.Plugins.InstallOrUpgradePackage(pkg)
	checkPluginE2E(t, err)
	return installed
}

func TestLoadCatalogDevelopmentDirectoryAcrossRestarts(t *testing.T) {
	profile := t.TempDir()
	a := newV2App(t, profile)
	installed := installCatalogTestPackage(t, a)
	source, err := a.AddVFSSource(t.Context(), welcome.SourceConfig{Kind: welcome.SourcePlugin, PluginID: testCatalogPluginID})
	checkPluginE2E(t, err)

	checkout := t.TempDir()
	checkPluginE2E(t, os.CopyFS(checkout, os.DirFS(installed.Root)))
	loaded, err := a.Plugins.LoadDevelopment(checkout)
	checkPluginE2E(t, err)
	if !loaded.Development || loaded.State != plugin.StateActive {
		t.Fatalf("catalog plugin checkout did not activate: %v", loaded.State)
	}
	if _, _, ok := a.activeCatalog(source.ID); !ok {
		t.Fatal("existing subscription was unavailable after loading the checkout")
	}

	checkPluginE2E(t, a.Shutdown())
	reopened := newV2App(t, profile)
	if p := reopened.Plugins.Plugin(testCatalogPluginID); p == nil || !p.Development || p.State != plugin.StateActive {
		t.Fatalf("catalog plugin checkout did not resume: %+v", p)
	}
	checkPluginE2E(t, reopened.ensureMediaPlatform())
	_, err = reopened.sourceProvider(t.Context(), source.ID)
	checkPluginE2E(t, err)
	if _, _, ok := reopened.activeCatalog(source.ID); !ok {
		t.Fatal("existing subscription was unavailable after restarting")
	}
}
