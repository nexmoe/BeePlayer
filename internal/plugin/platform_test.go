package plugin

import (
	"os"
	"path/filepath"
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
		if err = m.PrepareInstalled(id); err != nil {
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
	t.Run("v2 plugin settings items cannot declare item icons", func(t *testing.T) {
		raw := `{"beeplayerApiVersion":2,"identifier":"test.icon.rejected","version":"1.0.0","entry":"main.js","name":"No Item Icon","author":{"name":"A"},"settingsSchema":{"page":{"id":"demo","title":"Demo","icon":"plugins"},"sections":[{"id":"general","title":"General","items":[{"key":"flag","type":"toggle","title":"Flag","icon":"sparkles"}]}]}}`
		if _, err := ParseManifest(strings.NewReader(raw)); err == nil || !strings.Contains(err.Error(), ERR_MANIFEST_INVALID) || !strings.Contains(err.Error(), "item icon is not allowed") {
			t.Fatalf("expected item icon rejection, got %v", err)
		}
	})
	t.Run("user can decline unsupported plugin versions before running code", func(t *testing.T) {
		// Given a release candidate that does not satisfy a stable minimum.
		dir := t.TempDir()
		installV2(t, dir, "test.minimum", `,"minBeePlayerVersion":"0.4.0"`, "throw Error()")
		m := testManager(t, dir, InstanceOptions{BeePlayerVersion: "0.4.0-beta.10"})
		// When enabled, then the required version is reported.
		if e := m.PrepareInstalled("test.minimum"); e == nil || !strings.Contains(e.Error(), "requires BeePlayer 0.4.0") {
			t.Fatal(e)
		}
	})
	t.Run("user can load a plugin requiring the packaged version on a development build", func(t *testing.T) {
		// Given a bundle using the same minimum as the MyGo package default.
		data, err := os.ReadFile("../buildversion/VERSION")
		if err != nil {
			t.Fatal(err)
		}
		version := strings.TrimSpace(string(data))
		dir := t.TempDir()
		installV2(t, dir, "test.current", `,"minBeePlayerVersion":"`+version+`"`, "")
		// When the build has no injected version.
		m := testManager(t, dir, InstanceOptions{})
		if err := m.PrepareInstalled("test.current"); err != nil {
			t.Fatal(err)
		}
		// Then both compatibility checks and the script see the packaged version.
		if got := mustEval(t, m.GlobalInstance("test.current"), "beeplayer.core.getVersion().beeplayer"); got != version {
			t.Fatalf("got %v, want %s", got, version)
		}
	})
}
