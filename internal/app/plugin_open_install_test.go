package app

import (
	"net/url"
	"os"
	"path/filepath"
	"testing"

	"github.com/nexmoe/BeePlayer/internal/ipc"
	"github.com/nexmoe/BeePlayer/internal/plugin"
	"github.com/nexmoe/BeePlayer/internal/ui/settings"
)

func packTestBeePlugin(t *testing.T, id, name, version, script string) string {
	t.Helper()
	src := t.TempDir()
	manifest := `{"beeplayerApiVersion":2,"identifier":"` + id + `","name":"` + name + `","version":"` + version + `","author":{"name":"Test"},"entry":"main.js","globalEntry":"main.js","activationEvents":["onStartup"],"permissions":["console"]}`
	if err := os.WriteFile(filepath.Join(src, "Info.json"), []byte(manifest), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "main.js"), []byte(script), 0600); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(t.TempDir(), name+"-"+version+".beeplugin")
	if err := plugin.PackPlugin(src, out); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestOpenBeePluginInstallsAndUpgradesWithoutSpawningPlayer(t *testing.T) {
	a, err := NewApplication(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer a.Shutdown()

	const id = "org.beeplayer.test.directopen"
	v1 := packTestBeePlugin(t, id, "DirectOpen", "1.0.0", `globalThis.__ver = "1.0.0";`)
	v2 := packTestBeePlugin(t, id, "DirectOpen", "1.1.0", `globalThis.__ver = "1.1.0";`)

	// Opening a .beeplugin installs and enables it without launching mpv.
	if _, err := a.openRequest(ipc.OpenRequest{Files: []string{v1}}); err != nil {
		t.Fatalf("open v1 .beeplugin: %v", err)
	}
	if len(a.Players.All()) != 0 {
		t.Fatalf("expected no player created for .beeplugin, got %d", len(a.Players.All()))
	}
	if a.SettingsWindow == nil || a.SettingsWindow.SelectedPage() != settings.PagePlugin {
		t.Fatalf("expected Settings on PagePlugin, got window=%v", a.SettingsWindow)
	}
	var found *plugin.ManagedPlugin
	for _, p := range a.Plugins.Plugins() {
		if p.Manifest.Identifier == id {
			found = p
		}
	}
	if found == nil || !found.Enabled || found.Manifest.Version != "1.0.0" {
		t.Fatalf("expected v1.0.0 enabled, got %+v", found)
	}

	// Opening a newer .beeplugin via file:// URL upgrades the installed plugin in-place.
	fileURL := (&url.URL{Scheme: "file", Path: filepath.ToSlash(v2)}).String()
	if err := a.HandleURL(fileURL); err != nil {
		t.Fatalf("HandleURL v2 .beeplugin: %v", err)
	}
	if len(a.Players.All()) != 0 {
		t.Fatalf("expected no player created on upgrade, got %d", len(a.Players.All()))
	}
	found = nil
	for _, p := range a.Plugins.Plugins() {
		if p.Manifest.Identifier == id {
			found = p
		}
	}
	if found == nil || !found.Enabled || found.Manifest.Version != "1.1.0" {
		t.Fatalf("expected v1.1.0 enabled after upgrade, got %+v", found)
	}

	// Opening an invalid .beeplugin reports an error without creating a player.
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
}
