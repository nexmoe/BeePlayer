package plugin

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Surface: local package and on-disk recovery using the actual JS runtime.
func lifecycleArchive(t *testing.T, id, version, fields, script string) string {
	t.Helper()
	dir := t.TempDir()
	raw := `{"name":"Cinema","identifier":"` + id + `","version":"` + version + `","author":{"name":"A"},"entry":"main.js","beeplayerApiVersion":2` + fields + `}`
	if err := os.WriteFile(filepath.Join(dir, "Info.json"), []byte(raw), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "main.js"), []byte(script), 0600); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(t.TempDir(), "test.beeplugin")
	if err := PackPlugin(dir, out); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestCompatibilityLifecycle(t *testing.T) {
	const id = "example.cinema"
	opts := InstanceOptions{BeePlayerVersion: "1.4.0"}
	t.Run("user can browse healthy plugins alongside corrupt and duplicate installations", func(t *testing.T) {
		// Given a working plugin, a corrupt bundle and two contenders for the same identity.
		dir := t.TempDir()
		installV2(t, dir, id, "", `globalThis.ready = true`)
		broken := installV2(t, dir, "example.broken", "", "")
		if err := os.WriteFile(filepath.Join(broken, "Info.json"), []byte("{"), 0600); err != nil {
			t.Fatal(err)
		}
		duplicate := installV2(t, dir, "example.duplicate", "", "")
		if err := os.CopyFS(filepath.Join(dir, "second.beeplugin"), os.DirFS(duplicate)); err != nil {
			t.Fatal(err)
		}
		if err := writeJSON(filepath.Join(dir, ".enabled.json"), map[string]bool{id: true, "example.duplicate": true}); err != nil {
			t.Fatal(err)
		}
		// When the player launches normally.
		m := testManager(t, dir, opts)
		// Then the healthy plugin runs, but neither duplicate gets to start.
		if !m.Active(id) || m.Active("example.duplicate") || mustEval(t, m.GlobalInstance(id), "ready") != true {
			t.Fatal("healthy startup lost or duplicate executed")
		}
	})
	t.Run("user keeps an unsaved draft when a replacement cannot run", func(t *testing.T) {
		// Given a working session and a dependent plugin requiring version one.
		m := testManager(t, t.TempDir(), opts)
		if _, _, err := m.InstallOrUpgradePackage(lifecycleArchive(t, id, "1.0.0", "", `globalThis.draft = ""`)); err != nil {
			t.Fatal(err)
		}
		if _, _, err := m.InstallOrUpgradePackage(lifecycleArchive(t, "example.client", "1.0.0", `,"dependencies":{"example.cinema":"^1"}`, `globalThis.open = true`)); err != nil {
			t.Fatal(err)
		}
		mustEval(t, m.GlobalInstance(id), `draft = "chapter seven"`)
		// When trying a future release, a parse error, and a version that breaks the client.
		for _, pkg := range []string{
			lifecycleArchive(t, id, "1.1.0", `,"minBeePlayerVersion":"2.0"`, ""),
			lifecycleArchive(t, id, "1.2.0", "", "("),
			lifecycleArchive(t, id, "2.0.0", "", ""),
		} {
			if _, _, err := m.InstallOrUpgradePackage(pkg); err == nil {
				t.Fatal("ineligible update accepted")
			}
			// Then the original draft and the consumer remain available.
			if !m.Active("example.client") || !m.Active(id) || mustEval(t, m.GlobalInstance(id), "draft") != "chapter seven" {
				t.Fatal("session was lost")
			}
		}
		if m.Uninstall(id) == nil || !m.Active(id) {
			t.Fatal("dependency removed out from under its client")
		}
	})
	t.Run("user can update an installed plugin with a legacy disabled record", func(t *testing.T) {
		dir := t.TempDir()
		installV2(t, dir, id, "", `globalThis.ready = true`)
		if err := writeJSON(filepath.Join(dir, ".enabled.json"), map[string]bool{id: false}); err != nil {
			t.Fatal(err)
		}
		m := testManager(t, dir, opts)
		if !m.Active(id) {
			t.Fatal("the installed plugin did not start")
		}
		p, _, err := m.InstallOrUpgradePackage(lifecycleArchive(t, id, "2.0.0", "", `globalThis.updated = true`))
		if err != nil || !p.Available() || mustEval(t, m.GlobalInstance(id), "updated") != true {
			t.Fatalf("update did not activate: %v, %v", p, err)
		}
	})
	t.Run("user regains previously enabled plugins after updating the host", func(t *testing.T) {
		// Given an enabled plugin temporarily blocked by the host version.
		dir := t.TempDir()
		installV2(t, dir, id, `,"minBeePlayerVersion":"2.0"`, `globalThis.ready = true`)
		installV2(t, dir, "example.peer", "", "")
		if err := writeJSON(filepath.Join(dir, ".enabled.json"), map[string]bool{id: true, "example.missing": true}); err != nil {
			t.Fatal(err)
		}
		m := testManager(t, dir, opts)
		if m.Active(id) {
			t.Fatal("blocked plugin started")
		}
		// When the user changes an unrelated setting and then upgrades the host.
		if err := m.PrepareInstalled("example.peer"); err != nil {
			t.Fatal(err)
		}
		if err := m.Close(); err != nil {
			t.Fatal(err)
		}
		after := testManager(t, dir, InstanceOptions{BeePlayerVersion: "2.0.0"})
		// Then the blocked plugin resumes and no unavailable preference has been overwritten.
		var prefs map[string]bool
		b, err := os.ReadFile(filepath.Join(dir, ".enabled.json"))
		if err != nil || json.Unmarshal(b, &prefs) != nil || !prefs["example.missing"] || !after.Active(id) {
			t.Fatalf("preferences lost %s", b)
		}
	})
	t.Run("user keeps data and the previous version if a lazy update fails at first use", func(t *testing.T) {
		// Given a lazy upgrade with a script that mutates a saved preference before failing.
		dir := t.TempDir()
		m := testManager(t, dir, opts)
		if _, _, err := m.InstallOrUpgradePackage(lifecycleArchive(t, id, "1.0.0", "", `globalThis.saved=beeplayer.preferences.get("note")`)); err != nil {
			t.Fatal(err)
		}
		mustEval(t, m.GlobalInstance(id), `beeplayer.preferences.set("note","old");beeplayer.preferences.sync()`)
		if _, _, err := m.InstallOrUpgradePackage(lifecycleArchive(t, id, "1.1.0", `,"activationEvents":["onPlayerOpen"]`, `beeplayer.preferences.set("note","new");beeplayer.preferences.sync();throw Error("startup failed")`)); err != nil {
			t.Fatal(err)
		}
		// When the user restarts and finally opens a player.
		if err := m.Close(); err != nil {
			t.Fatal(err)
		}
		after := testManager(t, dir, opts)
		if after.State(id) != StateReadyLazy {
			t.Fatalf("not lazy: %s", after.State(id))
		}
		err := after.TriggerActivation("onPlayerOpen")
		// Then the old plugin runs with its original value.
		if err == nil || !strings.Contains(err.Error(), "startup failed") || !after.Active(id) || after.Plugin(id).Manifest.Version != "1.0.0" || mustEval(t, after.GlobalInstance(id), "saved") != "old" {
			t.Fatalf("restore %v %v", after.Plugin(id), err)
		}
	})
}
