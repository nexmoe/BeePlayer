package plugin

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func installV2(t testing.TB, dir, id, fields, source string) string {
	t.Helper()
	root := filepath.Join(dir, id+".beeplugin")
	if err := os.MkdirAll(root, 0700); err != nil {
		t.Fatal(err)
	}
	for name, data := range map[string]string{"Info.json": `{"beeplayerApiVersion":2,"identifier":"` + id + `","name":"Demo","version":"1.2.3","author":{"name":"A"},"entry":"main.js"` + fields + `}`, "main.js": source} {
		if err := os.WriteFile(filepath.Join(root, name), []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

func TestPluginPlatform(t *testing.T) {
	t.Run("user opens a matching route before the extension starts", func(t *testing.T) {
		// Given an installed navigation plugin with an activation pattern.
		dir := t.TempDir()
		const id = "test.navigation"
		installV2(t, dir, id, `,"globalEntry":"main.js","activationEvents":["onRoute:/anime/*"]`, `console.log("ready")`)
		m, err := NewManager(dir, InstanceOptions{})
		if err != nil {
			t.Fatal(err)
		}
		defer m.Close()
		// When enabled without navigating.
		if err = m.Enable(id); err != nil {
			t.Fatal(err)
		}
		// Then no runtime has started.
		if m.GlobalInstance(id) != nil {
			t.Fatal("started before navigation")
		}
	})
	t.Run("user rejects undeclared permission names in a v2 plugin", func(t *testing.T) {
		// Given a plugin requesting an unknown capability.
		raw := `{"beeplayerApiVersion":2,"identifier":"test.bad","name":"Demo","version":"1","author":{"name":"A"},"entry":"main.js","permissions":["ui-admin"]}`
		// When the user loads the manifest, then validation identifies the bad field.
		if _, err := ParseManifest(strings.NewReader(raw)); err == nil || !strings.Contains(err.Error(), "permissions") {
			t.Fatalf("invalid permission: %v", err)
		}
	})
	t.Run("user can safely inspect console output containing credentials", func(t *testing.T) {
		// Given a legacy script.
		i, err := NewInstance(InstanceOptions{Root: t.TempDir()})
		if err != nil {
			t.Fatal(err)
		}
		defer i.Close()
		// When it prints a request.
		if _, err = i.Eval(`console.log("https://example.com/?token=hidden")`); err != nil {
			t.Fatal(err)
		}
		// Then even legacy consumers receive a sanitized message.
		if got := i.Logs()[0].Message; got != "https://example.com/?token=[REDACTED]" {
			t.Fatal(got)
		}
	})
}

func TestLegacyAndV2ManifestVersions(t *testing.T) {
	t.Run("user retains legacy plugin fields even when a plugin uses its own metadata", func(t *testing.T) {
		// Given nonstandard fields in a supported v1 manifest.
		for _, api := range []string{`,"beeplayerApiVersion":1`} {
			raw := `{"identifier":"test.legacy","version":"old","entry":"p.js","globalEntry":"g.js","name":"Legacy","author":{"name":"A"},"dependencies":["unknown"],"i18n":true,"settingsSchema":"custom.json"` + api + "}"
			// When parsed, then legacy fields continue to work independently of v2 metadata.
			m, e := ParseManifest(strings.NewReader(raw))
			if e != nil || m.GlobalEntry != "g.js" || m.SettingsSchema != nil {
				t.Fatal(m, e)
			}
		}
	})
	t.Run("user can decline unsupported plugin versions before running code", func(t *testing.T) {
		// Given a release candidate that does not satisfy a stable minimum.
		dir := t.TempDir()
		installV2(t, dir, "test.minimum", `,"minBeePlayerVersion":"0.4.0"`, "throw Error()")
		m := testManager(t, dir, InstanceOptions{BeePlayerVersion: "0.4.0-beta.10"})
		// When enabled, then the required version is reported.
		if e := m.Enable("test.minimum"); e == nil || !strings.Contains(e.Error(), "requires BeePlayer 0.4.0") {
			t.Fatal(e)
		}
	})
	t.Run("defaultBeePlayerVersion stays aligned with mygo.config.ts", func(t *testing.T) {
		data, err := os.ReadFile("../../mygo.config.ts")
		if err != nil {
			t.Fatal(err)
		}
		match := regexp.MustCompile(`const version = process\.env\.BEEPLAYER_VERSION \|\| "([^"]+)"`).FindSubmatch(data)
		if len(match) != 2 {
			t.Fatal("mygo.config.ts default version not found")
		}
		if got, want := defaultBeePlayerVersion, string(match[1]); got != want {
			t.Fatalf("defaultBeePlayerVersion = %q, want %q from mygo.config.ts", got, want)
		}
	})
}
