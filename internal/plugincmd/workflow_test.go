package plugincmd

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/nexmoe/BeePlayer/internal/plugin"
)

func command(t *testing.T, cwd string, want int, args ...string) []byte {
	t.Helper()
	var out, stderr bytes.Buffer
	if code := Run(args, cwd, filepath.Join(cwd, "plugins"), &out, &stderr); code != want {
		t.Fatalf("%v: exit %d, expected %d\n%s%s", args, code, want, out.String(), stderr.String())
	}
	return out.Bytes()
}

func TestTemplates(t *testing.T) {
	for _, name := range []string{"iina", "v2-basic", "v2-welcome-page", "v2-osc-stage", "v2-scraper-source", "dual-target"} {
		t.Run("user tests and distributes "+name, func(t *testing.T) {
			// Given an empty workspace, create a project and editor declarations.
			dir := t.TempDir()
			command(t, dir, 0, "new", "demo", "--template="+name)
			command(t, dir, 0, "types", "demo")
			for _, file := range []string{"beeplayer.d.ts", "manifest.schema.json"} {
				if _, err := os.Stat(filepath.Join(dir, "demo", file)); err != nil {
					t.Fatal(err)
				}
			}
			// When the developer runs both offline gates.
			args := []string{"check", "demo", "--json"}
			if name == "dual-target" || name == "iina" {
				args = append(args, "--iina-compat")
			}
			if !json.Valid(command(t, dir, 0, args...)) {
				t.Fatal("invalid diagnostics")
			}
			var report struct{ Passed, Failed int }
			out := command(t, dir, 0, "test", "demo", "--json")
			if json.Unmarshal(out, &report) != nil || report.Passed < 1 || report.Failed != 0 {
				t.Fatalf("report %s", out)
			}
			// Then the package is installable as a BeePlayer bundle.
			command(t, dir, 0, "pack", "demo", "-o", "demo.beeplugin")
			if _, err := plugin.InstallPlugin(filepath.Join(dir, "demo.beeplugin"), t.TempDir()); err != nil {
				t.Fatal(err)
			}
		})
	}
}
