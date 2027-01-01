package plugincompat

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/nexmoe/BeePlayer/internal/buildversion"
	"github.com/nexmoe/BeePlayer/internal/plugin"
	"github.com/nexmoe/BeePlayer/internal/sourceplugin"
)

func TestCompatibility(t *testing.T) {
	t.Run("user keeps using a v1 plugin with private metadata on a newer host", func(t *testing.T) {
		// Given a classic plugin whose author used newer field names for other data.
		m, err := plugin.ParseManifest(strings.NewReader(`{
			"identifier":"example.legacy","name":"Legacy","author":{"name":"A"},
			"entry":"main.js","version":"classic","beeplayerApiVersion":1,
			"minBeePlayerVersion":"private","hostCapabilities":"custom"
		}`))
		if err != nil {
			t.Fatal(err)
		}
		// When a host supporting both APIs checks the package.
		got := assess(host{APIs: []int{1, 2}}, release{Manifest: m})
		// Then the v1 contract still applies without v2 requirements.
		if got.Status != "compatible" || len(got.Issues) != 0 {
			t.Fatal(got)
		}
	})

	t.Run("user can still select every shipped store and recovery package", func(t *testing.T) {
		// Given the real catalogs and the archives distributed with the app.
		for _, store := range []*plugin.StoreClient{sourceplugin.Store(), sourceplugin.BundledPackages()} {
			for _, entry := range store.BundledEntries {
				p, err := plugin.InspectPackage(filepath.Join("..", "..", "..", "internal", "sourceplugin", "store", entry.Bundle))
				if err != nil {
					t.Fatal(entry.Bundle, err)
				}
				// When a desktop supporting the existing plugin APIs checks the package.
				got := assess(host{Version: buildversion.Default, APIs: []int{1, 2}}, release{Manifest: p.Manifest})
				// Then the archive matches the catalog and needs no new declarations.
				if p.Manifest.Identifier != entry.ID || p.Manifest.Version != entry.Version || got.Status != "compatible" {
					t.Fatalf("%s: got %s %s, %+v", entry.Bundle, p.Manifest.Identifier, p.Manifest.Version, got)
				}
			}
		}
	})

	// The target matrix is a protocol test. A running device can only report one build.
	const catalog = "vfs.catalog@1"
	const download = "downloads.enqueue@1"
	for _, tc := range []struct {
		name   string
		target host
		want   report
	}{
		{"user can browse and download", host{"1.4.0", []int{2}, []string{catalog, download}},
			report{"compatible", nil}},
		{"user can browse without the optional download action", host{"1.4.0", []int{2}, []string{catalog}},
			report{"degraded", []issue{{"WARN_CAPABILITY_UNAVAILABLE", download}}}},
		{"user sees both the missing catalog and the unavailable download", host{"1.4.0", []int{2}, []string{}},
			report{"blocked", []issue{{"ERR_CAPABILITY_REQUIRED", catalog}, {"WARN_CAPABILITY_UNAVAILABLE", download}}}},
		{"user on a preview build cannot run a plugin requiring the final release", host{"1.4.0-rc.2", []int{2}, []string{catalog, download}},
			report{"blocked", []issue{{"ERR_HOST_TOO_OLD", "1.4.0"}}}},
		{"user on a v1 host cannot run a v2 plugin", host{"1.4.0", []int{1}, []string{catalog, download}},
			report{"blocked", []issue{{"ERR_API_UNSUPPORTED", "2"}}}},
		{"user without a host version sees a pending check", host{"", []int{2}, []string{catalog, download}},
			report{"unknown", []issue{{"HOST_VERSION_UNKNOWN", ""}}}},
		{"user without the host API list sees a pending check", host{"1.4.0", nil, []string{catalog, download}},
			report{"unknown", []issue{{"APIS_UNKNOWN", ""}}}},
		{"user without a capability inventory sees a pending check", host{"1.4.0", []int{2}, nil},
			report{"unknown", []issue{{"CAPABILITIES_UNKNOWN", ""}}}},
		{"user sees a definite blocker even if the host version is missing", host{"", []int{2}, []string{download}},
			report{"blocked", []issue{{"HOST_VERSION_UNKNOWN", ""}, {"ERR_CAPABILITY_REQUIRED", catalog}}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Given a catalog plugin that can work without offline downloads.
			candidate := release{
				Manifest: plugin.Manifest{BeePlayerAPIVersion: 2, MinBeePlayerVersion: "1.4.0"},
				Required: []string{catalog}, Optional: []string{download},
			}
			// When checking this device before installation.
			got := assess(tc.target, candidate)
			// Then the user gets the correct decision and reasons in a stable order.
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("got %+v, want %+v", got, tc.want)
			}
		})
	}
}

func TestUpdates(t *testing.T) {
	t.Run("user gets the newest compatible stable update for the installed plugin", func(t *testing.T) {
		// Given a release list that includes a preview, a different plugin and a newer incompatible build.
		h := host{Version: "1.4.0", APIs: []int{2}, Capabilities: []string{}}
		installed := plugin.Manifest{Identifier: "example.catalog", Version: "1.0.0", BeePlayerAPIVersion: 2}
		candidate := func(id, version, minimum string) release {
			return release{Manifest: plugin.Manifest{Identifier: id, BeePlayerAPIVersion: 2, Version: version, MinBeePlayerVersion: minimum}}
		}
		versions := []release{
			candidate(installed.Identifier, "3.0.0", "2.0.0"),
			candidate(installed.Identifier, "1.10.0+build-7", "1.4.0"),
			candidate(installed.Identifier, "1.9.0", "1.3.0"),
			candidate(installed.Identifier, "2.0.0-rc.1", "1.4.0"),
			candidate("other.catalog", "4.0.0", "1.3.0"),
		}
		// When the user checks for automatic updates.
		got := recommend(h, installed, versions)
		// Then the newest compatible stable release wins regardless of catalog order.
		if got != "1.10.0+build-7" {
			t.Fatal(got)
		}
	})

	t.Run("user keeps the live session when every newer release is unsuitable", func(t *testing.T) {
		// Given a real installed plugin with unsaved in-memory session data.
		h := host{Version: "1.4.0", APIs: []int{2}, Capabilities: []string{}}
		manager, err := plugin.NewManager(t.TempDir(), plugin.InstanceOptions{BeePlayerVersion: h.Version})
		if err != nil {
			t.Fatal(err)
		}
		defer manager.Close()
		pack := func(version, minimum string) string {
			dir := t.TempDir()
			info := `{"identifier":"example.session","version":"` + version + `","name":"Session",
				"beeplayerApiVersion":2,"minBeePlayerVersion":"` + minimum + `","entry":"main.js","author":{"name":"A"}}`
			if err := os.WriteFile(filepath.Join(dir, "Info.json"), []byte(info), 0600); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, "main.js"), []byte("globalThis.draft = ''"), 0600); err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(t.TempDir(), "session.beeplugin")
			if err := plugin.PackPlugin(dir, path); err != nil {
				t.Fatal(err)
			}
			return path
		}
		p, _, err := manager.InstallOrUpgradePackage(pack("1.0.0", "1.3.0"))
		if err != nil {
			t.Fatal(err)
		}
		id := p.Manifest.Identifier
		if _, err := manager.GlobalInstance(id).Eval(`draft = "chapter 7"`); err != nil {
			t.Fatal(err)
		}
		// When a new package requires a future host and a second candidate would lose a feature.
		next, err := plugin.InspectPackage(pack("2.0.0", "1.5.0"))
		if err != nil {
			t.Fatal(err)
		}
		limited := p.Manifest
		limited.Version = "1.1.0"
		selected := recommend(h, p.Manifest, []release{{Manifest: next.Manifest}, {Manifest: limited, Optional: []string{"downloads.enqueue@1"}}})
		var upgradeErr error
		if selected == next.Manifest.Version {
			_, _, upgradeErr = manager.InstallOrUpgradePackage(next.ArchivePath)
		}
		// Then no update is offered for automatic installation and the draft survives.
		got, err := manager.GlobalInstance(id).Eval("draft")
		if selected != "" || upgradeErr != nil || err != nil || got != "chapter 7" || manager.Plugin(id).Manifest.Version != "1.0.0" {
			t.Fatalf("recommendation %q, upgrade error %v, draft %q, error %v", selected, upgradeErr, got, err)
		}
	})
}
