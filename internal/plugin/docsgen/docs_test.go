package docsgen

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nexmoe/BeePlayer/internal/plugin"
	"github.com/nexmoe/BeePlayer/internal/pluginui"
	"github.com/nexmoe/BeePlayer/internal/vfs"
)

func TestExport(t *testing.T) {
	t.Run("user verifies a fresh export and gets every drift path", func(t *testing.T) {
		// Given a clean export of all SDK files and generated references.
		dir := t.TempDir()
		if err := Export(dir, "all", false); err != nil {
			t.Fatal(err)
		}
		if err := Export(dir, "all", true); err != nil {
			t.Fatal(err)
		}
		sdk := filepath.Join(dir, "sdk/beeplayer.d.ts")
		ref := filepath.Join(dir, "skills/beeplayer-plugin-debug/references/error-codes.md")
		// When a file is edited and another removed, check must not repair them.
		if err := os.WriteFile(sdk, []byte("edited"), 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.Remove(ref); err != nil {
			t.Fatal(err)
		}
		err := Export(dir, "all", true)
		// Then the diagnostic names both exact paths and preserves the edit.
		if err == nil || !strings.Contains(err.Error(), sdk) || !strings.Contains(err.Error(), ref) {
			t.Fatal(err)
		}
		if b, e := os.ReadFile(sdk); e != nil || string(b) != "edited" {
			t.Fatal(e, string(b))
		}
		if _, e := os.Stat(ref); !os.IsNotExist(e) {
			t.Fatal(e)
		}
		if e := Export(dir, "unknown", false); e == nil {
			t.Fatal("accepted unknown format")
		}
	})
	t.Run("user checks committed SDK files against the current runtime", func(t *testing.T) {
		// Given the source tree, when CI checks it, then no catalog or output drifts.
		if err := Export("../../..", "all", true); err != nil {
			t.Fatal(err)
		}
	})
}

func TestSDK(t *testing.T) {
	t.Run("provider registers the documented Home layout", func(t *testing.T) {
		var schema vfs.PluginLibrarySchema
		if err := json.Unmarshal([]byte(homeLibraryExample), &schema); err != nil {
			t.Fatal(err)
		}
		if err := schema.Validate(); err != nil {
			t.Fatal(err)
		}
		if err := schema.ValidateCatalogBinding(false, false, true, false, true, func(p string) bool {
			return p == "ui-slots" || p == "ui-modify"
		}); err != nil {
			t.Fatal(err)
		}
	})
	t.Run("user builds identical nodes with the SDK and virtual module", func(t *testing.T) {
		// Given a copy of the distributable helper and the real plugin loader.
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "ui-kit.js"), []byte(GenerateUIKitJS()), 0600); err != nil {
			t.Fatal(err)
		}
		inst, err := plugin.NewInstance(plugin.InstanceOptions{Root: dir, Manifest: plugin.Manifest{BeePlayerAPIVersion: 2}})
		if err != nil {
			t.Fatal(err)
		}
		defer inst.Close()
		// When the developer builds the same keyed button using both modules.
		got, e := inst.Eval(`(()=>{
 const a=require("beeplayer/ui"), b=require("./ui-kit.js");
 const button=k=>k.button("Go",{key:"go",onClick:"open"});
 return [Object.keys(a).sort().join(",")===Object.keys(b).sort().join(","), JSON.stringify(button(a))===JSON.stringify(button(b)), Object.keys(b).length]
 })()`)
		if e != nil {
			t.Fatal(e)
		}
		// Then every component exists and the key and action serialize identically.
		values := got.([]any)
		if values[0] != true || values[1] != true || values[2] != int64(1+len(pluginui.AllSDUIComponents())) {
			t.Fatal(values)
		}
	})
	t.Run("user validates unversioned, v1 and v2 manifests against one schema", func(t *testing.T) {
		// Given legitimate legacy custom fields and all checked-in golden manifests.
		const base = `{"beeplayerApiVersion":1,"name":"Test","identifier":"org.test","version":"1","author":{"name":"A"},"entry":"main.js"`
		inputs := []string{base + `,"contributes":1}`, base + `,"beeplayerApiVersion":1,"activationEvents":false}`}
		files, err := filepath.Glob("../testdata/golden/*/Info.json")
		if err != nil || len(files) != 6 {
			t.Fatal(err, files)
		}
		for _, f := range files {
			b, e := os.ReadFile(f)
			if e != nil {
				t.Fatal(e)
			}
			inputs = append(inputs, string(b))
		}
		// When validators receive both valid and invalid profiles.
		for _, src := range inputs {
			if e := ValidateManifestJSON([]byte(src)); e != nil {
				t.Fatal(e)
			}
		}
		for _, suffix := range []string{`"beeplayerApiVersion":3`, `"permissions":["no-such-permission"]`, `"name":""`, `"beeplayerApiVersion":2,"activationEvents":["on:"]`, `"beeplayerApiVersion":2,"contributes":{"welcomeNav":[{"name":"x","surface":{"mode":"webview"}}]}`, `"beeplayerApiVersion":2,"settingsSchema":{"sections":[]}`} {
			if e := ValidateManifestJSON([]byte(base + "," + suffix + "}")); e == nil {
				t.Error("accepted", suffix)
			}
		}
		// Then editors also receive a well-formed 2020-12 schema.
		b, e := GenerateManifestSchema()
		var schema object
		if e != nil || json.Unmarshal(b, &schema) != nil || schema["$schema"] != "https://json-schema.org/draft/2020-12/schema" {
			t.Fatal(e, string(b))
		}
	})
}

func TestCapabilitySchema(t *testing.T) {
	t.Run("user sees capability errors in v2 and retains legacy private metadata", func(t *testing.T) {
		// Given a private key in a legacy bundle and a malformed v2 declaration.
		const base = `{"name":"X","identifier":"org.x","version":"1","author":{"name":"X"},"entry":"main.js","beeplayerApiVersion":`
		legacy := []byte(base + `1,"features":true,"hostCapabilities":2,"optionalPermissions":false}`)
		// When the editor and SDK inspect the contract.
		if err := ValidateManifestJSON(legacy); err != nil {
			t.Fatal(err)
		}
		for _, bad := range []string{`"hostCapabilities":{"required":["api@0"]}`, `"features":{"download":{"title":"Download"}}`, `"optionalPermissions":["exec"]`, `"contributes":{"commands":[{"id":"x","requiresCapability":"Bad@"}]}`} {
			if err := ValidateManifestJSON([]byte(base + "2," + bad + "}")); err == nil {
				t.Errorf("accepted %s", bad)
			}
		}
		// Then SDK types and docs expose the real permission and version contract.
		ts := GenerateTypeScriptDefs()
		for _, term := range []string{"interface Feature {", "interface CapabilityRequirements {", `"needsConsent"`, "Promise<boolean>", "requiresCapability?"} {
			if !strings.Contains(ts, term) {
				t.Errorf("SDK omitted %s", term)
			}
		}
		guide := GenerateSkillReferences()["manifest-v2.md"]
		if !strings.Contains(guide, plugin.CapabilityHostVersion) {
			t.Error("missing minimum supported version")
		}
		for id := range plugin.CapabilityPermissions() {
			if !strings.Contains(guide, id) {
				t.Errorf("missing %s", id)
			}
		}
	})
}
