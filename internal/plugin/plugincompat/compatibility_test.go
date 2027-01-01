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
	// A device that never supported a feature should still receive fixes. Use
	// the same release on multiple target profiles to distinguish effective loss.
	const download = "downloads.enqueue@1"
	const nextDownload = "downloads.enqueue@2"
	const catalog = "vfs.catalog@1"
	for _, tc := range []struct {
		name      string
		available []string
		want      string
	}{
		{"user without downloads still receives catalog fixes", []string{catalog}, "1.2.0"},
		{"user gains offline viewing when a newer release supports this device", []string{catalog, nextDownload}, "1.2.0"},
		{"user keeps working downloads by taking a lower compatible update", []string{catalog, download}, "1.1.0"},
		{"user receives an update that keeps downloads through a newer API", []string{catalog, download, nextDownload}, "1.2.0"},
		{"user gets no automatic update without a device inventory", nil, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Given a catalog app with a patch and an update using a newer download service.
			h := host{Version: "1.4.0", APIs: []int{2}, Capabilities: tc.available}
			build := func(version, api string) release {
				return release{
					Manifest: plugin.Manifest{Identifier: "example.cinema", Version: version, BeePlayerAPIVersion: 2},
					Required: []string{catalog}, Optional: []string{api},
					Features: map[string][]string{"browse": {catalog}, "offline": {api}},
				}
			}
			// When checking both updates against the same device as the installed release.
			got := recommend(h, build("1.0.0", download), []release{build("1.2.0", nextDownload), build("1.1.0", download)})
			// Then the user keeps all previously working features.
			if got != tc.want {
				t.Fatalf("recommended %q, want %q", got, tc.want)
			}
		})
	}

	t.Run("user keeps a working feature when a replacement drops it or omits its feature list", func(t *testing.T) {
		// Given a desktop with downloads and a version that replaces offline viewing with sharing.
		h := host{Version: "1.4.0", APIs: []int{2}, Capabilities: []string{catalog, download}}
		current := release{
			Manifest: plugin.Manifest{Identifier: "example.cinema", Version: "1.0.0", BeePlayerAPIVersion: 2},
			Required: []string{catalog}, Optional: []string{download},
			Features: map[string][]string{"browse": {catalog}, "offline": {download}},
		}
		replacement := release{Manifest: current.Manifest, Required: current.Required,
			Features: map[string][]string{"browse": {catalog}, "share": {catalog}}}
		replacement.Manifest.Version = "1.1.0"
		unknown := replacement
		unknown.Manifest.Version, unknown.Features = "1.2.0", nil
		// When checking for updates including another release without a feature inventory.
		got := recommend(h, current, []release{replacement, unknown})
		// Then neither candidate can silently replace a working offline viewer.
		if got != "" {
			t.Fatalf("unexpected automatic update %q", got)
		}
	})

	t.Run("user reviews changes manually when the installed plugin predates feature declarations", func(t *testing.T) {
		// Given an older installation with no way to tell which features worked.
		h := host{Version: "1.4.0", APIs: []int{2}}
		current := release{Manifest: plugin.Manifest{Identifier: "example.legacy", Version: "1.0.0", BeePlayerAPIVersion: 2}}
		next := release{Manifest: current.Manifest, Features: map[string][]string{"play": {}}}
		next.Manifest.Version = "1.1.0"
		// When a release with a verified feature list becomes available.
		got := recommend(h, current, []release{next})
		// Then an unknown baseline cannot be treated as an empty feature list.
		if got != "" {
			t.Fatalf("unexpected automatic update %q", got)
		}
	})

	t.Run("user gets the newest compatible stable update for the installed plugin", func(t *testing.T) {
		// Given a release list that includes a preview, a different plugin and a newer incompatible build.
		h := host{Version: "1.4.0", APIs: []int{2}, Capabilities: []string{}}
		installed := plugin.Manifest{Identifier: "example.catalog", Version: "1.0.0", BeePlayerAPIVersion: 2}
		candidate := func(id, version, minimum string) release {
			return release{Manifest: plugin.Manifest{Identifier: id, BeePlayerAPIVersion: 2, Version: version, MinBeePlayerVersion: minimum},
				Features: map[string][]string{"play": {}}}
		}
		versions := []release{
			candidate(installed.Identifier, "3.0.0", "2.0.0"),
			candidate(installed.Identifier, "1.10.0+build-7", "1.4.0"),
			candidate(installed.Identifier, "1.9.0", "1.3.0"),
			candidate(installed.Identifier, "2.0.0-rc.1", "1.4.0"),
			candidate("other.catalog", "4.0.0", "1.3.0"),
		}
		// When the user checks for automatic updates.
		got := recommend(h, release{Manifest: installed, Features: map[string][]string{"play": {}}}, versions)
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
		// When the new package requires a future host.
		next, err := plugin.InspectPackage(pack("2.0.0", "1.5.0"))
		if err != nil {
			t.Fatal(err)
		}
		features := map[string][]string{"notes": {}}
		selected := recommend(h, release{Manifest: p.Manifest, Features: features}, []release{{Manifest: next.Manifest, Features: features}})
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
