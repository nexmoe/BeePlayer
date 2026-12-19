package plugin

import (
	"os"
	"path/filepath"
	"testing"
)

func TestSandbox(t *testing.T) {
	t.Run("user can access plugin data without escaping through a symlink", func(t *testing.T) {
		// Given isolated roots and a symlink pointing outside the data root.
		data := t.TempDir()
		outside := t.TempDir()
		if err := os.WriteFile(filepath.Join(outside, "secret"), []byte("secret"), 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(outside, filepath.Join(data, "link")); err != nil {
			t.Skipf("symlink unavailable: %v", err)
		}
		s, err := NewSandbox(Manifest{Permissions: []string{PermissionFileSystem}}, data, t.TempDir(), t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		defer s.Close()
		// When writing data and trying both traversal methods.
		if err = s.WriteFile("@data/note", []byte("ok"), 0600); err != nil {
			t.Fatal(err)
		}
		// Then normal data is available and outside files are inaccessible.
		b, err := s.ReadFile("@data/note")
		if err != nil || string(b) != "ok" {
			t.Fatalf("%q %v", b, err)
		}
		for _, p := range []string{"@data/../secret", "@data/link/secret", "/etc/passwd"} {
			if _, err = s.ReadFile(p); err == nil {
				t.Fatalf("escape permitted: %s", p)
			}
		}
	})
}
