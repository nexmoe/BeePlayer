package render

import (
	"os"
	"path/filepath"
	"testing"
)

func TestMoltenVKICDDiscovery(t *testing.T) {
	dir := t.TempDir()
	lib := filepath.Join(dir, "libMoltenVK.dylib")
	if err := os.WriteFile(lib, []byte("placeholder"), 0o600); err != nil {
		t.Fatal(err)
	}
	manifest := filepath.Join(dir, "MoltenVK_icd.json")
	if err := os.WriteFile(manifest, []byte(`{"ICD":{"library_path":"libMoltenVK.dylib"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := moltenVKICD("", "", []string{dir}); got != manifest {
		t.Fatalf("bundled driver = %q", got)
	}
	if got := moltenVKICD("", manifest, nil); got != manifest {
		t.Fatalf("legacy override = %q", got)
	}
	// An explicit modern override takes precedence even if unusable; do not
	// silently ignore it and select another driver.
	if got := moltenVKICD(filepath.Join(dir, "missing"), manifest, []string{dir}); got != "" {
		t.Fatalf("ignored override: %q", got)
	}
	if err := os.Remove(lib); err != nil {
		t.Fatal(err)
	}
	if got := moltenVKICD("", "", []string{manifest}); got != "" {
		t.Fatalf("accepted missing driver: %q", got)
	}
}
