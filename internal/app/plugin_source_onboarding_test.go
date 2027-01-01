package app

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/plugin"
	"github.com/nexmoe/BeePlayer/internal/ui/settings"
)

func sourceInstallView(t *testing.T) (*Application, *ui.Tester, func(string), func(string)) {
	t.Helper()
	a := newV2App(t, t.TempDir())
	checkPluginE2E(t, a.ensureMediaPlatform())
	a.SettingsWindow = a.newSettingsWindow("test", "dev", nil)
	a.WelcomeWindow = a.newWelcomeWindow("test")
	w := a.WelcomeWindow
	tt := ui.NewTester(w.View(), 1160, 900)
	t.Cleanup(func() { tt.SetLocale(""); tt.Close() })
	tt.SetLocale("en")
	tt.Frame()
	w.OpenSettings(settings.PagePlugin)
	tt.Advance(250 * time.Millisecond)
	wait := func(label string) {
		t.Helper()
		waitForPlugin(t, label, func() bool {
			tt.Frame()
			_, ok := tt.Find(label)
			return ok
		})
		tt.Advance(250 * time.Millisecond)
	}
	click := func(label string) {
		t.Helper()
		checkPluginE2E(t, tt.Click(label))
		tt.Frame()
		tt.Advance(250 * time.Millisecond)
	}
	return a, tt, wait, click
}

const setupPluginID = "org.example.source-setup"

func packSetupSource(t *testing.T, version, activation, script string) string {
	t.Helper()
	dir := t.TempDir()
	manifest := map[string]any{
		"beeplayerApiVersion": 2, "name": "Cloud Library", "version": version,
		"author": map[string]string{"name": "Example"}, "identifier": setupPluginID,
		"entry": "main.js", "globalEntry": "main.js",
		"permissions": []string{"beeplayer-source"}, "activationEvents": []string{activation},
	}
	data, err := json.Marshal(manifest)
	checkPluginE2E(t, err)
	checkPluginE2E(t, os.WriteFile(filepath.Join(dir, "Info.json"), data, 0600))
	checkPluginE2E(t, os.WriteFile(filepath.Join(dir, "main.js"), []byte(script), 0600))
	archive := filepath.Join(t.TempDir(), "cloud.beeplugin")
	checkPluginE2E(t, plugin.PackPlugin(dir, archive))
	return archive
}

const setupDrive = `beeplayer.vfs.registerProvider({
 id:"drive", name:"Private drive", multiInstance:true, scan:false, scrape:false,
 configSchema:{defaultName:"My drive",fields:[{type:"text",key:"folder",label:"Drive folder",default:"library",required:true}]},
 list:()=>[],stat:path=>({path}),resolveStream:()=>({})
});`

func TestSourcePluginOnboarding(t *testing.T) {
	t.Run("user installing a source-category tool without a connector stays in plugin details", func(t *testing.T) {
		// Given an installer with a source permission but no provider.
		a, tt, wait, click := sourceInstallView(t)
		checkPluginE2E(t, a.SettingsWindow.OpenLocalPluginPackage(packSetupSource(t, "1.0.0", "onStartup", "// no provider")))
		wait("Install Cloud Library")
		// When installation completes.
		click("Install Cloud Library")
		// Then the plugin is managed normally without an empty form.
		wait("Reload Cloud Library")
		if tt.HasText("Add Source Sheet") || tt.HasText("Source Plugin Setup") {
			t.Fatal("unexpected setup")
		}
	})
	t.Run("user installs a media server from Settings and can cancel setup without adding a connection", func(t *testing.T) {
		// Given a fresh profile with the actual Emby package in the plugin store.
		a, tt, wait, click := sourceInstallView(t)
		const id = "io.beeplayer.source.emby"
		before, err := a.LibraryDB.ListSources(t.Context())
		checkPluginE2E(t, err)
		a.SettingsWindow.OpenPluginDialog(id)
		wait("Install Emby")
		// When the user installs Emby, without visiting Sources.
		click("Install Emby")
		// Then the account form replaces the details dialog. Cancel keeps the installed plugin and writes no credentials or source.
		wait("Add Source Sheet")
		if !tt.HasText("Connect to Emby") || !tt.HasText("Server URL") || !tt.HasText("Account") || a.SettingsWindow.IsPluginDialogOpen() {
			t.Fatal("Emby sign-in form not selected")
		}
		click("Cancel")
		after, err := a.LibraryDB.ListSources(t.Context())
		checkPluginE2E(t, err)
		if len(after) != len(before) || !a.Plugins.Active(id) || tt.HasText("Add Source Sheet") {
			t.Fatal("cancelling changed connections or the plugin")
		}
		a.SettingsWindow.OpenPluginDialog(id)
		wait("Plugin Dialog")
		if tt.HasText("Add Source Sheet") {
			t.Fatal("reopening a plugin repeated setup")
		}
	})
	t.Run("user installs a lazy source package and saves the preconfigured connection only on confirmation", func(t *testing.T) {
		// Given a local package that registers its provider on demand.
		a, tt, wait, click := sourceInstallView(t)
		archive := packSetupSource(t, "1.0.0", "onSource:"+setupPluginID, setupDrive)
		checkPluginE2E(t, a.SettingsWindow.OpenLocalPluginPackage(archive))
		wait("Install Cloud Library")
		// When the user installs it and explicitly saves the default form.
		click("Install Cloud Library")
		wait("Add Source Sheet")
		if !tt.HasText("Drive folder") || a.SettingsWindow.IsPluginDialogOpen() {
			t.Fatal("missing provider fields")
		}
		click("Save Source")
		// Then the form creates the right connection and updating the plugin leaves the existing connection alone.
		saved := func() bool {
			rows, err := a.LibraryDB.ListSources(t.Context())
			checkPluginE2E(t, err)
			var count int
			for _, row := range rows {
				cfg, err := sourceSettings(row)
				if err == nil && cfg.PluginID == setupPluginID {
					count++
					if row.Name != "My drive" || cfg.ProviderKey != "drive" || cfg.PluginFields["folder"] != "library" {
						t.Fatal("wrong provider or defaults")
					}
				}
			}
			return count == 1
		}
		if !saved() || tt.HasText("Add Source Sheet") {
			t.Fatal("source was not created once")
		}
		a.WelcomeWindow.OpenSettings(settings.PagePlugin)
		tt.Advance(250 * time.Millisecond)
		checkPluginE2E(t, a.SettingsWindow.OpenLocalPluginPackage(packSetupSource(t, "1.1.0", "onStartup", setupDrive)))
		wait("Update Cloud Library")
		click("Update Cloud Library")
		wait("Reload Cloud Library")
		if tt.HasText("Add Source Sheet") || !saved() {
			t.Fatal("update restarted setup")
		}
	})
	t.Run("user chooses between the new plugin's providers before entering connection details", func(t *testing.T) {
		// Given more providers than fit on one page and distinct field sets.
		a, tt, wait, click := sourceInstallView(t)
		script := setupDrive + `
  for (let n = 0; n < 18; n++) {
   beeplayer.vfs.registerProvider({
    id:"backup"+n, name:"Backup "+n, multiInstance:true, scan:false, scrape:false,
    configSchema:{fields:[]}, list:()=>[], stat:path=>({path}), resolveStream:()=>({})
   });
  }
  beeplayer.vfs.registerProvider({
   id:"team",name:"Team storage",multiInstance:true,scan:false,scrape:false,
   configSchema:{fields:[{key:"team",type:"text",label:"Team ID",required:true}]},
   list:()=>[],stat:path=>({path}),resolveStream:()=>({})
  });`
		checkPluginE2E(t, a.SettingsWindow.OpenLocalPluginPackage(packSetupSource(t, "1.0.0", "onStartup", script)))
		wait("Install Cloud Library")
		// When the user scrolls to the last provider and selects it.
		click("Install Cloud Library")
		wait("Choose a source type")
		first, ok := tt.Find("Private drive")
		if !ok || tt.HasText("Add Source Sheet") {
			t.Fatal("provider was selected without consent")
		}
		tt.Scroll(first.Center(), 0, 2000)
		tt.Advance(250 * time.Millisecond)
		click("Team storage")
		// Then the chosen form enforces its own required fields.
		wait("Add Source Sheet")
		click("Save Source")
		if !tt.HasText("Team ID is required") || tt.HasText("Drive folder") {
			t.Fatal("wrong provider schema")
		}
		click("Cancel")
	})
}
