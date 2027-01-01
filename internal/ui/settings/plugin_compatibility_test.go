package settings

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/plugin"
)

func waitForPluginText(t *testing.T, tt *ui.Tester, want string) {
	t.Helper()
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end); {
		tt.Frame()
		if _, ok := tt.Find(want); ok {
			tt.Advance(200 * time.Millisecond)
			return
		}
		runtime.Gosched()
	}
	t.Fatalf("missing %q in plugin dialog: %v", want, tt.Texts())
}

const dialogPluginID = "org.bee.test.sites"

func pluginCompatibilityFixture(t *testing.T) (*SettingsWindow, *plugin.Manager, *ui.Tester, func(string, string) string, func(string), func(string)) {
	t.Helper()
	pack := func(version, domain string) string {
		src := t.TempDir()
		manifest := fmt.Sprintf(`{"beeplayerApiVersion":2,"identifier":%q,"name":"Cinema","version":%q,"author":{"name":"Test"},"entry":"main.js","globalEntry":"main.js","activationEvents":["onStartup"],"permissions":["network-request"],"allowedDomains":[%q]}`, dialogPluginID, version, domain)
		if err := os.WriteFile(filepath.Join(src, "Info.json"), []byte(manifest), 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(src, "main.js"), []byte("globalThis.live=true"), 0600); err != nil {
			t.Fatal(err)
		}
		out := filepath.Join(t.TempDir(), "cinema.beeplugin")
		if err := plugin.PackPlugin(src, out); err != nil {
			t.Fatal(err)
		}
		return out
	}

	dir := t.TempDir()
	mgr, err := plugin.NewManager(dir, plugin.InstanceOptions{BeePlayerVersion: plugin.CapabilityHostVersion})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = mgr.Close() })
	cfg, err := config.OpenStore("")
	if err != nil {
		t.Fatal(err)
	}
	w := New(SettingsDeps{Config: cfg, Plugins: mgr, PluginsDir: dir})
	t.Cleanup(w.Close)
	w.SelectPage(PagePlugin)
	tt := ui.NewTester(w.View(), 900, 760)
	t.Cleanup(func() { tt.SetLocale(""); tt.Close() })
	tt.SetLocale(i18n.LangEnglish)
	tt.Frame()
	open := func(path string) {
		t.Helper()
		if err := w.OpenLocalPluginPackage(path); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		tt.Advance(200 * time.Millisecond)
	}
	click := func(label string) {
		t.Helper()
		if err := tt.Click(label); err != nil {
			t.Fatalf("click %q: %v, texts=%v", label, err, tt.Texts())
		}
		tt.Frame()
	}

	return w, mgr, tt, pack, open, click
}

func TestPluginCompatibilityDialog(t *testing.T) {
	t.Run("user can cancel an update that requests a broader set of sites", func(t *testing.T) {
		// Given a working plugin with access to a single host.
		_, mgr, tt, pack, open, click := pluginCompatibilityFixture(t)
		const id = dialogPluginID
		v1, v2 := pack("1.0.0", "api.example.com"), pack("2.0.0", "*.example.com")
		open(v1)
		click("Install Cinema")
		waitForPluginText(t, tt, "Uninstall")
		if tt.HasText("Automatically update this plugin") || tt.HasText("Other versions") {
			t.Fatalf("deprecated update controls remained visible: %v", tt.Texts())
		}

		// When the user backs out of an update that expands network access.
		open(v2)
		click("Update Cinema")
		waitForPluginText(t, tt, "Allow and update")
		tt.Resize(360, 800)
		tt.Frame()
		tt.Advance(200 * time.Millisecond)
		for _, label := range []string{"Allow and update", "Cancel", "*.example.com"} {
			if r, ok := tt.Find(label); !ok || r.X < 0 || r.X+r.W > 360 || r.Y < 0 || r.Y+r.H > 800 {
				t.Fatalf("narrow dialog clipped %q: %+v", label, r)
			}
		}
		if tt.HasText("Keep current version") || !tt.HasText("*.example.com") || tt.HasText("network-request · L4") {
			t.Fatalf("scope or detail disclosure incorrect: %v", tt.Texts())
		}
		click("Cancel")
		tt.Resize(900, 760)
		tt.Advance(200 * time.Millisecond)

		// Then the old version remains active with its previous scope.
		if p := mgr.Plugin(id); p == nil || !p.Available() || p.Manifest.Version != "1.0.0" || p.Manifest.AllowedDomains[0] != "api.example.com" {
			t.Fatalf("cancelled update replaced the plugin: %+v", p)
		}
		// When the user explicitly grants the new access.
		open(v2)
		click("Update Cinema")
		waitForPluginText(t, tt, "Allow and update")
		click("Allow and update")
		// The successful update keeps the older archive from replacing the installation.
		waitForPluginText(t, tt, "Uninstall")
		if p := mgr.Plugin(id); p == nil || !p.Available() || p.Manifest.Version != "2.0.0" {
			t.Fatalf("approved update did not activate: %+v", p)
		}
		open(v1)
		waitForPluginText(t, tt, "Version 2.0.0 is already installed. Choose this version or a newer one.")
		if _, ok := tt.Find("Roll back to 1.0.0"); ok {
			t.Fatal("older archive offered a downgrade")
		}
		assertReactiveClean(t, tt)
	})

	t.Run("user can cancel a queued update and apply it later", func(t *testing.T) {
		// Given the player is busy when a verified update is approved.
		_, mgr, tt, pack, open, click := pluginCompatibilityFixture(t)
		v1, v2 := pack("1.0.0", "api.example.com"), pack("2.0.0", "*.example.com")
		open(v1)
		click("Install Cinema")
		waitForPluginText(t, tt, "Uninstall")
		mgr.SetBusyCheck(func() bool { return true })
		approve := func() {
			t.Helper()
			open(v2)
			click("Update Cinema")
			waitForPluginText(t, tt, "Allow and update")
			click("Allow and update")
		}
		// When the user cancels the queued change.
		approve()
		waitForPluginText(t, tt, "Cancel update")
		if !tt.HasText("Update to 2.0.0 after playback") {
			t.Fatalf("missing playback status: %v", tt.Texts())
		}
		click("Cancel update")
		// Then the current plugin continues running and idle processing has no work.
		mgr.SetBusyCheck(nil)
		if mgr.ApplyPending(t.Context()) || mgr.Plugin(dialogPluginID).Manifest.Version != "1.0.0" {
			t.Fatal("cancelled update applied")
		}
		// The same update can be applied while idle.
		approve()
		waitForPluginText(t, tt, "Uninstall")
		if p := mgr.Plugin(dialogPluginID); p == nil || p.Manifest.Version != "2.0.0" || !p.Available() {
			t.Fatal("update did not activate the new version")
		}
		if _, ok := tt.Find("Restore previous version"); ok {
			t.Fatal("installed plugin offered manual recovery")
		}
		assertReactiveClean(t, tt)
	})
	t.Run("user must choose the file again when a local package changes after preview", func(t *testing.T) {
		// Given a file has been inspected but not installed.
		_, mgr, tt, pack, open, click := pluginCompatibilityFixture(t)
		pkg := pack("1.0.0", "api.example.com")
		open(pkg)
		// When the file changes to a different package with the same version.
		changed, err := os.ReadFile(pack("1.0.0", "*.example.com"))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(pkg, changed, 0600); err != nil {
			t.Fatal(err)
		}
		click("Install Cinema")
		// Then the user must inspect it again and no permission was granted.
		waitForPluginText(t, tt, "Choose another file")
		if mgr.Plugin(dialogPluginID) != nil || tt.HasText("Retry") || tt.HasText("current version is still installed") {
			t.Fatalf("unsafe mismatch handling: %v", tt.Texts())
		}
		click("Advanced information")
		if !tt.HasText("ERR_PACKAGE_MISMATCH") || tt.HasText(pkg) {
			t.Fatalf("unsafe or missing technical information: %v", tt.Texts())
		}
		assertReactiveClean(t, tt)
	})

	t.Run("user can retry a temporary download failure but not a corrupt package", func(t *testing.T) {
		// Given a direct URL that is initially unavailable.
		w, mgr, tt, _, _, click := pluginCompatibilityFixture(t)
		var online atomic.Bool
		srv := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
			if !online.Load() {
				rw.WriteHeader(http.StatusServiceUnavailable)
				return
			}
			_, _ = rw.Write([]byte("not a package"))
		}))
		t.Cleanup(srv.Close)
		w.Plugins().githubURL.Set(srv.URL + "/example.beeplugin")
		w.Plugins().githubOpen.Set(true)
		tt.Frame()
		tt.Advance(200 * time.Millisecond)
		// When the user checks the URL and retries after the service is available.
		click("Check compatibility")
		waitForPluginText(t, tt, "Retry")
		online.Store(true)
		click("Retry")
		// Then a malformed archive offers a way out, without another retry.
		waitForPluginText(t, tt, "Back to store")
		if _, ok := tt.Find("Retry"); ok || len(mgr.Plugins()) != 0 {
			t.Fatalf("incorrect action for corrupt download: %v", tt.Texts())
		}
		assertReactiveClean(t, tt)
	})
	t.Run("user can review a missing host feature without being prompted for permissions", func(t *testing.T) {
		// Given this host lacks the optional download service.
		_, mgr, tt, _, open, click := pluginCompatibilityFixture(t)
		src := t.TempDir()
		manifest := fmt.Sprintf(`{"beeplayerApiVersion":2,"identifier":%q,"name":"Cinema","version":"1.0.0","author":{"name":"Test"},"entry":"main.js","activationEvents":["onStartup"],"minBeePlayerVersion":%q,"hostCapabilities":{"optional":["downloads.enqueue@1"]},"optionalPermissions":["downloads"],"features":{"offline":{"title":"Offline viewing","requires":["downloads.enqueue@1"]}}}`, dialogPluginID, plugin.CapabilityHostVersion)
		if err := os.WriteFile(filepath.Join(src, "Info.json"), []byte(manifest), 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(src, "main.js"), []byte("globalThis.live=true"), 0600); err != nil {
			t.Fatal(err)
		}
		pkg := filepath.Join(t.TempDir(), "cinema.beeplugin")
		if err := plugin.PackPlugin(src, pkg); err != nil {
			t.Fatal(err)
		}
		// When installing it anyway.
		open(pkg)
		if !tt.HasText("Unavailable on this device: Offline viewing") {
			t.Fatalf("missing impact on offline viewing: %v", tt.Texts())
		}
		click("Install Cinema")
		// Then other features remain available and no ineffective grant is offered.
		waitForPluginText(t, tt, "Some features unavailable")
		if _, ok := tt.Find("Allow"); ok || !mgr.Plugin(dialogPluginID).Available() || len(mgr.GrantedPermissions(dialogPluginID)) != 0 {
			t.Fatalf("unsupported permission was requested: %v", tt.Texts())
		}
		assertReactiveClean(t, tt)
	})
}
