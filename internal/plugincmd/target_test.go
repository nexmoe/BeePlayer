package plugincmd

import (
	"encoding/json"
	"path/filepath"
	"testing"
)

func TestTargetCheck(t *testing.T) {
	t.Run("user checks a package on an older host without executing it", func(t *testing.T) {
		// Given a v2 plugin targeting a newer host and an offline host snapshot.
		dir := t.TempDir()
		command(t, dir, 0, "new", "demo")
		write(t, filepath.Join(dir, "demo/Info.json"), `{"name":"Demo","identifier":"org.example.demo","author":{"name":"A"},"entry":"src/index.js","version":"1.0.0","beeplayerApiVersion":2,"minBeePlayerVersion":"2.0.0"}`)
		write(t, filepath.Join(dir, "demo/src/index.js"), `throw new Error("never run during a check")`)
		write(t, filepath.Join(dir, "host.json"), `{"version":"1.4.0","apis":[1,2],"capabilities":[]}`)
		// When the developer compares static and targeted validation.
		result := func(code int, args ...string) map[string]any {
			t.Helper()
			var r map[string]any
			data := command(t, dir, code, append([]string{"check", "demo", "--json"}, args...)...)
			if err := json.Unmarshal(data, &r); err != nil {
				t.Fatal(err)
			}
			return r
		}
		plain := result(0)
		older := result(2, "--target", "host.json")
		// Then only the target receives a version blocker and static validation makes no device claim.
		report, _ := older["compatibility"].(map[string]any)
		if plain["ok"] != true || plain["compatibility"] != nil || older["ok"] != false || report["status"] != "blocked" {
			t.Fatal(plain, older)
		}
	})
}

func TestTargetDependencies(t *testing.T) {
	t.Run("user checks an installed requirement from a legacy target profile", func(t *testing.T) {
		// Given an otherwise compatible plugin and an exported host registry.
		dir := t.TempDir()
		command(t, dir, 0, "new", "demo")
		write(t, filepath.Join(dir, "demo/Info.json"), `{"name":"Demo","identifier":"org.example.demo","author":{"name":"A"},"entry":"src/index.js","version":"1.0.0","beeplayerApiVersion":2,"dependencies":{"org.example.subtitles":"^1.0.0"}}`)
		write(t, filepath.Join(dir, "demo/src/index.js"), "42")
		write(t, filepath.Join(dir, "host.json"), `{"version":"1.4.0","apis":[1,2],"plugins":{"org.example.subtitles":{"version":"1.0.0","beeplayerApiVersion":2,"disabled":true}}}`)
		// When the developer checks the target without running the service.
		data := command(t, dir, 0, "check", "demo", "--json", "--target", "host.json")
		var r checkResult
		if err := json.Unmarshal(data, &r); err != nil {
			t.Fatal(err)
		}
		// Then the legacy disabled flag has no effect on the installed dependency.
		if !r.OK || r.Compatibility == nil || len(r.Compatibility.Issues) != 0 {
			t.Fatal(string(data))
		}
	})
}

func TestExampleCompatibilityMatrix(t *testing.T) {
	t.Run("user checks the published example against the minimum host and devices without services", func(t *testing.T) {
		// Given the actual developer example and target inventories across versions.
		dir, err := filepath.Abs("testdata/plugin-capabilities")
		if err != nil {
			t.Fatal(err)
		}
		for _, tc := range []struct {
			version, capabilities, status string
			exit                          int
		}{
			{"1.3.17", `["vfs.catalog@1","downloads.enqueue@1"]`, "blocked", 2},
			{"1.3.18", `["vfs.catalog@1"]`, "degraded", 0},
			{"1.3.18", `[]`, "blocked", 2},
			{"1.4.0-rc.1", `["vfs.catalog@1","downloads.enqueue@1"]`, "compatible", 0},
			{"1.4.0", `null`, "unknown", 2},
		} {
			// When the author checks this target using the public CLI.
			cwd := t.TempDir()
			write(t, filepath.Join(cwd, "host.json"), `{"apis":[1,2],"version":"`+tc.version+`","capabilities":`+tc.capabilities+`}`)
			data := command(t, cwd, tc.exit, "check", dir, "--target=host.json", "--json")
			// Then the CLI's exit and report agree on whether the device is suitable.
			var r checkResult
			if err := json.Unmarshal(data, &r); err != nil || r.Compatibility == nil || r.Compatibility.Status != tc.status {
				t.Fatal(tc, string(data), err)
			}
		}
	})
}

func TestCatalogReleaseInfo(t *testing.T) {
	t.Run("user creates catalog metadata from a real zip without uploading it", func(t *testing.T) {
		// Given the documented sample bundled as a plugin.
		dir, err := filepath.Abs("testdata/plugin-capabilities")
		if err != nil {
			t.Fatal(err)
		}
		cwd := t.TempDir()
		command(t, cwd, 0, "pack", dir, "-o", "cinema.beeplugin")
		// When the author requests metadata for a future HTTPS download URL.
		data := command(t, cwd, 0, "release-info", "cinema.beeplugin", "--url=https://example.invalid/cinema.beeplugin", "--json")
		// Then the catalog row contains the packaged manifest and digest.
		var item struct {
			SHA256, Version string
			Manifest        struct{ Identifier string }
		}
		if err = json.Unmarshal(data, &item); err != nil || len(item.SHA256) != 64 || item.Version != "1.10.0" || item.Manifest.Identifier != "org.example.cinema" {
			t.Fatal(err, string(data))
		}
	})
}
