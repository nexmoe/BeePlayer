package plugin

import (
	"archive/zip"
	"os"
	"path/filepath"
	"testing"
)

func TestPackage(t *testing.T) {
	t.Run("user packs and installs a plugin", func(t *testing.T) {
		// Given a plugin folder with an IINA manifest and entry point.
		base := t.TempDir()
		src := filepath.Join(base, "source")
		if err := os.Mkdir(src, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(src, "Info.json"), []byte(`{"beeplayerApiVersion":1,"name":"Demo","identifier":"org.example.demo","version":"1","author":{"name":"A"},"entry":"main.js"}`), 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(src, "main.js"), []byte("42"), 0600); err != nil {
			t.Fatal(err)
		}
		// When the user packs and installs the plugin.
		archive := filepath.Join(base, "demo.beeplugin")
		if err := PackPlugin(src, archive); err != nil {
			t.Fatal(err)
		}
		dest, err := InstallPlugin(archive, filepath.Join(base, "plugins"))
		if err != nil {
			t.Fatal(err)
		}
		// Then the installed entry point matches the original.
		b, err := os.ReadFile(filepath.Join(dest, "main.js"))
		if err != nil || string(b) != "42" {
			t.Fatalf("entry: %q %v", b, err)
		}
	})
	t.Run("user is protected from archive traversal", func(t *testing.T) {
		// Given a package containing a path outside the destination.
		base := t.TempDir()
		f, err := os.Create(filepath.Join(base, "evil.zip"))
		if err != nil {
			t.Fatal(err)
		}
		z := zip.NewWriter(f)
		w, err := z.Create("../escaped")
		if err != nil {
			t.Fatal(err)
		}
		_, _ = w.Write([]byte("bad"))
		if err = z.Close(); err != nil {
			t.Fatal(err)
		}
		if err = f.Close(); err != nil {
			t.Fatal(err)
		}
		// When it is installed, then installation fails without writing outside the root.
		if _, err = InstallPlugin(f.Name(), filepath.Join(base, "plugins")); err == nil {
			t.Fatal("unsafe archive accepted")
		}
		if _, err = os.Stat(filepath.Join(base, "escaped")); !os.IsNotExist(err) {
			t.Fatalf("unexpected file: %v", err)
		}
	})
}

func TestInstallOrUpgradePackage(t *testing.T) {
	pack := func(version, script string) string {
		src := t.TempDir()
		manifest := `{"beeplayerApiVersion":2,"identifier":"org.example.upgrade","name":"UpgradeTest","version":"` + version + `","author":{"name":"Test"},"entry":"main.js","globalEntry":"main.js","activationEvents":["onStartup"],"permissions":["console"]}`
		if err := os.WriteFile(filepath.Join(src, "Info.json"), []byte(manifest), 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(src, "main.js"), []byte(script), 0600); err != nil {
			t.Fatal(err)
		}
		out := filepath.Join(t.TempDir(), "upgrade-"+version+".beeplugin")
		if err := PackPlugin(src, out); err != nil {
			t.Fatal(err)
		}
		return out
	}

	dir := filepath.Join(t.TempDir(), "plugins")
	m, err := NewManager(dir, InstanceOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()

	// Fresh install.
	p1, upgraded, err := m.InstallOrUpgradePackage(pack("1.0.0", `globalThis.v = "1.0.0";`))
	if err != nil || upgraded || !p1.Enabled || p1.Manifest.Version != "1.0.0" {
		t.Fatalf("fresh install: p=%+v upgraded=%v err=%v", p1, upgraded, err)
	}

	// Upgrade in-place to 2.0.0.
	p2, upgraded, err := m.InstallOrUpgradePackage(pack("2.0.0", `globalThis.v = "2.0.0";`))
	if err != nil || !upgraded || !p2.Enabled || p2.Manifest.Version != "2.0.0" {
		t.Fatalf("upgrade: p=%+v upgraded=%v err=%v", p2, upgraded, err)
	}

	// Broken upgrade rolls back cleanly to 2.0.0.
	if _, _, err := m.InstallOrUpgradePackage(pack("3.0.0", `throw new Error("boom");`)); err == nil {
		t.Fatal("expected broken upgrade to fail")
	}
	got := m.Plugins()
	if len(got) != 1 || got[0].Manifest.Version != "2.0.0" || !got[0].Enabled {
		t.Fatalf("expected rollback to 2.0.0 enabled, got %+v", got)
	}
}
