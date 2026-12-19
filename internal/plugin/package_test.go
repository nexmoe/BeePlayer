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
		if err := os.WriteFile(filepath.Join(src, "Info.json"), []byte(`{"name":"Demo","identifier":"org.example.demo","version":"1","author":{"name":"A"},"entry":"main.js"}`), 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(src, "main.js"), []byte("42"), 0600); err != nil {
			t.Fatal(err)
		}
		// When the user packs and installs the plugin.
		archive := filepath.Join(base, "demo.iinaplgz")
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
