package plugin

import (
	"strings"
	"testing"
)

func capabilityInfo(fields string) string {
	return `{"identifier":"example.cinema","beeplayerApiVersion":2,"entry":"main.js","name":"Cinema","version":"2.0.1","author":{"name":"A"},` + fields + `}`
}

func TestCapabilityContracts(t *testing.T) {
	for _, tc := range []struct{ scenario, fields, path string }{
		{"user catches a missing host version before relying on capability checks", `"hostCapabilities":{"required":["example.more@1"]}`, "minBeePlayerVersion"},
		{"user cannot target older players with a permission prompt", `"minBeePlayerVersion":"1.0","hostCapabilities":{"optional":["downloads.enqueue@1"]},"optionalPermissions":["downloads"]`, "minBeePlayerVersion"},
		{"user catches a capability in both groups", `"minBeePlayerVersion":"2","hostCapabilities":{"required":["unknown.more@1"],"optional":["unknown.more@1"]}`, "hostCapabilities.optional[0]"},
		{"user sees the exact invalid major", `"hostCapabilities":{"optional":["example.more@01"]}`, "hostCapabilities.optional[0]"},
		{"user sees an undeclared menu requirement", `"minBeePlayerVersion":"2","contributes":{"commands":[{"id":"show","requiresCapability":"example.x@1"}]}`, "requiresCapability"},
		{"user sees the feature with an undeclared requirement", `"features":{"offline":{"title":"Download","requires":["downloads.enqueue@1"]}}`, "features.offline.requires[0]"},
		{"user cannot make a required permission optional", `"minBeePlayerVersion":"2","hostCapabilities":{"required":["downloads.enqueue@1"]},"optionalPermissions":["downloads"]`, "downloads"},
		{"user cannot request elevated capabilities without their permission", `"minBeePlayerVersion":"2","hostCapabilities":{"required":["utils.exec@1"]}`, "exec"},
		{"user cannot grant unscoped process access at runtime", `"minBeePlayerVersion":"2","optionalPermissions":["exec"]`, "optionalPermissions[0]"},
		{"user sees an invalid extension version", `"minBeePlayerVersion":"2","requiredExtensions":[{"id":"test.binary","version":"abc"}]`, "requiredExtensions[0].version"},
	} {
		t.Run(tc.scenario, func(t *testing.T) {
			// Given a package relying on an inconsistent declaration.
			raw := capabilityInfo(tc.fields)
			// When the author validates it.
			_, err := ParseManifest(strings.NewReader(raw))
			// Then the error identifies the exact field to repair.
			if err == nil || !strings.Contains(err.Error(), tc.path) {
				t.Fatalf("expected %s, got %v", tc.path, err)
			}
		})
	}
}

func TestHostCompatibility(t *testing.T) {
	t.Run("user keeps legacy metadata private and can identify an unsupported future API", func(t *testing.T) {
		// Given a provider with its own metadata format.
		raw := capabilityInfo(`"features":true,"hostCapabilities":"custom","optionalPermissions":42`)
		// When inspecting a v1 and a future release of the same provider.
		old, err := ParseManifest(strings.NewReader(strings.Replace(raw, "Version\":2", "Version\":1", 1)))
		if err != nil {
			t.Fatal(err)
		}
		_, future := ParseManifest(strings.NewReader(strings.Replace(raw, "Version\":2", "Version\":99", 1)))
		// Then v1 ignores the extension fields, and future APIs are not reported as damaged JSON.
		if old.Features != nil || old.OptionalPermissions != nil || len(old.HostCapabilities.Optional) > 0 || future == nil || !strings.Contains(future.Error(), ERR_API_UNSUPPORTED) {
			t.Fatal(old, future)
		}
	})
	t.Run("user sees every reason a device cannot run a package, in stable order", func(t *testing.T) {
		// Given a device with a different major capability and a known empty extension catalog.
		h := HostProfile{Version: CapabilityHostVersion + "-beta.1", APIs: []int{2}, Capabilities: []string{"vfs.catalog@2"}, Extensions: map[string]string{}}
		m, err := ParseManifest(strings.NewReader(capabilityInfo(`"minBeePlayerVersion":"` + CapabilityHostVersion + `","permissions":["beeplayer-source"],"hostCapabilities":{"required":["vfs.catalog@1"],"optional":["downloads.enqueue@1"]},"optionalPermissions":["downloads"],"features":{"offline":{"title":"Download","requires":["downloads.enqueue@1"]}},"requiredExtensions":[{"id":"subtitles","version":"^1.0"}]`)))
		if err != nil {
			t.Fatal(err)
		}
		// When checking compatibility without activating the extension.
		r := Evaluate(m, h)
		// Then strict failures take precedence and optional losses retain their feature IDs.
		if r.Status != "blocked" || len(r.Issues) != 4 || r.Issues[0].Code != ERR_HOST_TOO_OLD || r.Issues[1].Code != ERR_CAPABILITY_REQUIRED || r.Issues[2].Feature != "offline" || r.Issues[3].Code != ERR_EXTENSION_REQUIRED {
			t.Fatalf("%+v", r)
		}
		h.Version = CapabilityHostVersion
		h.Capabilities = append(h.Capabilities, "vfs.catalog@1")
		h.Extensions["subtitles"] = "1.4"
		if r = Evaluate(m, h); r.Status != "degraded" || len(r.Issues) != 1 || r.Issues[0].Code != "WARN_CAPABILITY_UNAVAILABLE" {
			t.Fatal(r)
		}
		h.Capabilities = append(h.Capabilities, "downloads.enqueue@1")
		if r = Evaluate(m, h); r.Status != "compatible" || len(r.Issues) > 0 || m.HasPermission(PermissionDownloads) {
			t.Fatal(r)
		}
	})
	t.Run("user can distinguish incomplete snapshots from genuinely missing services", func(t *testing.T) {
		// Given a real host without the downloads service.
		h := RuntimeProfile(InstanceOptions{BeePlayerVersion: "dev"})
		m := Manifest{BeePlayerAPIVersion: 2, HostCapabilities: CapabilityRequirements{Optional: []string{"downloads.enqueue@1"}}}
		// When collecting only the version or only services.
		unknown := h
		unknown.Capabilities = nil
		// Then unknown data matters only to plugins with a matching requirement.
		if h.Version != "" || Evaluate(m, unknown).Status != "unknown" || Evaluate(m, h).Status != "degraded" {
			t.Fatal(h)
		}
		m.HostCapabilities = CapabilityRequirements{}
		if Evaluate(m, unknown).Status != "compatible" {
			t.Fatal("unrelated host data blocked startup")
		}
		m.MinBeePlayerVersion = CapabilityHostVersion
		if Evaluate(m, unknown).Status != "unknown" {
			t.Fatal("dev compared as a version")
		}
		m.RequiredExtensions = []RequiredExtension{{ID: "codec", Version: "^3"}}
		h.Version = CapabilityHostVersion
		if Evaluate(m, h).Status != "unknown" {
			t.Fatal("uncollected extensions reported as absent")
		}
		h.Extensions = map[string]string{"codec": "2"}
		if Evaluate(m, h).Status != "blocked" {
			t.Fatal("wrong extension version accepted")
		}
		m.MinBeePlayerVersion = ""
		if Evaluate(m, h).Status != "degraded" {
			t.Fatal("legacy extension probe blocked startup")
		}
	})
	t.Run("user keeps downloads across an interface change but sees a removed feature", func(t *testing.T) {
		// Given complete feature inventories and two available protocol versions.
		h := HostProfile{APIs: []int{2}, Capabilities: []string{"cache@1", "cache@2"}}
		current := Manifest{BeePlayerAPIVersion: 2, Features: map[string]Feature{"offline": {Title: "Offline", Requires: []string{"cache@1"}}}}
		next := current
		next.Features = map[string]Feature{"offline": {Title: "Download", Requires: []string{"cache@2"}}}
		// When the stable feature is retained, then protocol or title changes are harmless.
		if lost, ok := LostFeatures(current, next, h, nil); !ok || len(lost) > 0 {
			t.Fatal(lost, ok)
		}
		next.Features = map[string]Feature{}
		if lost, ok := LostFeatures(current, next, h, nil); !ok || len(lost) != 1 || lost[0] != "offline" {
			t.Fatal(lost, ok)
		}
		next.Features = nil
		if _, ok := LostFeatures(current, next, h, nil); ok {
			t.Fatal("legacy metadata assumed complete")
		}
	})
}

func TestCapabilityRuntime(t *testing.T) {
	const id = "example.cinema"
	fields := `,"minBeePlayerVersion":"` + CapabilityHostVersion + `","hostCapabilities":{"optional":["downloads.enqueue@1"]},"optionalPermissions":["downloads"]`
	t.Run("user sees only runnable commands and keeps explicit activation events", func(t *testing.T) {
		// Given a download command requiring permission on a supported device.
		m, err := ParseManifest(strings.NewReader(capabilityInfo(strings.TrimPrefix(fields, ",") + `,"permissions":["commands"],"contributes":{"commands":[{"id":"save","requiresCapability":"downloads.enqueue@1"}]}`)))
		if err != nil {
			t.Fatal(err)
		}
		h := HostProfile{Capabilities: []string{"downloads.enqueue@1"}}
		// When filtering two snapshots of the same package.
		pending := m.EffectiveContributions(h, nil)
		enabled := m.EffectiveContributions(h, []string{"downloads"})
		// Then only the approved command can wake the plugin.
		if len(pending.Contributes.Commands) != 0 || !pending.lazy() || pending.matches("onCommand:save") || !enabled.matches("onCommand:save") || len(m.Contributes.Commands) != 1 {
			t.Fatal(m, pending, enabled)
		}
		m.ActivationEvents = []string{"onStartup"}
		if !m.EffectiveContributions(h, nil).matches("onStartup") {
			t.Fatal("explicit event lost")
		}
	})
	t.Run("user can enable and revoke local optional access across launches and sources", func(t *testing.T) {
		// Given a real installation whose host has no download service.
		dir := t.TempDir()
		installV2(t, dir, id, fields, `globalThis.cap=beeplayer.capabilities`)
		opts := InstanceOptions{BeePlayerVersion: CapabilityHostVersion}
		m := testManager(t, dir, opts)
		if err := m.PrepareInstalled(id); err != nil {
			t.Fatal(err)
		}
		inst := m.GlobalInstance(id)
		if mustEval(t, inst, `[cap.status("downloads.enqueue@1"),cap.status("unknown@1"),cap.has("downloads.enqueue@1")].join(",")`) != "unsupported,unknown,false" {
			t.Fatal("misreported unavailable host")
		}
		if _, err := inst.Eval("beeplayer.downloads.list()"); err == nil || !strings.Contains(err.Error(), ERR_PERMISSION_MISSING) {
			t.Fatal(err)
		}
		// When access is granted and the player restarts.
		if err := m.SetOptionalPermission(id, PermissionExec, true); err == nil {
			t.Fatal("accepted undeclared permission")
		}
		if err := m.SetOptionalPermission(id, PermissionDownloads, true); err != nil {
			t.Fatal(err)
		}
		if _, err := inst.Eval("beeplayer.downloads.list()"); err == nil || !strings.Contains(err.Error(), "host unavailable") {
			t.Fatal(err)
		}
		if err := m.Close(); err != nil {
			t.Fatal(err)
		}
		m = testManager(t, dir, opts)
		// Then the host never mutates base permissions, and revocation takes effect immediately.
		inst = m.GlobalInstance(id)
		if g := m.GrantedPermissions(id); len(g) != 1 || g[0] != "downloads" || inst.opts.Manifest.HasPermission("downloads") {
			t.Fatal(g)
		}
		if err := m.SetOptionalPermission(id, PermissionDownloads, false); err != nil {
			t.Fatal(err)
		}
		if _, err := inst.Eval("beeplayer.downloads.list()"); err == nil || !strings.Contains(err.Error(), ERR_PERMISSION_MISSING) {
			t.Fatal(err)
		}
		if err := m.SetOptionalPermission(id, PermissionDownloads, true); err != nil {
			t.Fatal(err)
		}
		if err := m.SetInstallOrigin(id, OriginLocal); err != nil {
			t.Fatal(err)
		}
		if len(m.GrantedPermissions(id)) != 0 {
			t.Fatal("inherited another origin's consent")
		}
	})
}

func TestNativeSourceRequirements(t *testing.T) {
	t.Run("user checks a media server adapter before any package code runs", func(t *testing.T) {
		// Given an official package, a profile without an inventory and a build without adapters.
		const id = "io.beeplayer.source.plex"
		m := Manifest{BeePlayerAPIVersion: 2, Identifier: id}
		profile := HostProfile{APIs: []int{2}}
		manager := testManager(t, t.TempDir(), InstanceOptions{})
		// When checking both targets before installation.
		unknown, missing := Evaluate(m, profile), manager.CheckCompatibility(m)
		// Then absence and missing information stay distinct.
		if unknown.Status != "unknown" || missing.Status != "blocked" || missing.Issues[0].Code != ERR_CAPABILITY_REQUIRED {
			t.Fatal(unknown, missing)
		}
		profile.NativeSources = []string{id}
		if got := Evaluate(m, profile); got.Status != "compatible" {
			t.Fatal(got)
		}
		m.Identifier = "org.example.plex"
		if got := manager.CheckCompatibility(m); got.Status != "compatible" {
			t.Fatal("unrelated package was treated as a native adapter", got)
		}
	})
}
