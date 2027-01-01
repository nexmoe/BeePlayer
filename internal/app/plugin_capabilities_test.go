package app

import (
	"strings"
	"sync/atomic"
	"testing"

	"github.com/nexmoe/BeePlayer/internal/plugin"
	"github.com/nexmoe/BeePlayer/internal/pluginui"
)

// Surface: real native command dispatch, the JS bridge, static slots, the
// local consent store and the application's download database.
func TestPluginCapabilityConsent(t *testing.T) {
	const id = "org.example.cinema"
	const key = "downloads.enqueue@1"
	t.Run("user decides on downloads once and can revoke access while still browsing", func(t *testing.T) {
		// Given a plugin with a separate opt-in command and a gated navigation item.
		dir := t.TempDir()
		installV2(t, dir, id, false, map[string]any{
			"activationEvents":    []string{"onStartup"},
			"minBeePlayerVersion": plugin.CapabilityHostVersion,
			"permissions":         []string{"commands", "ui-slots"},
			"optionalPermissions": []string{"downloads"},
			"hostCapabilities":    map[string]any{"optional": []string{key}},
			"contributes":         map[string]any{"welcomeNav": []any{map[string]any{"id": "saved", "route": "/saved", "title": "Saved", "requiresCapability": key}}},
		}, `
        globalThis.cap=beeplayer.capabilities; globalThis.key="downloads.enqueue@1"
        globalThis.browsing=true; globalThis.initial=cap.status(key)
        beeplayer.commands.register("enable", async () => await cap.request(key))
        `)
		a := v2App(t, dir)
		var prompts atomic.Int32
		var allow atomic.Bool
		allow.Store(true)
		a.Plugins.SetOptions(func(opts *plugin.InstanceOptions) {
			opts.RequestCapability = func(name, perm string) bool {
				prompts.Add(1)
				return allow.Load() && name == id && perm == plugin.PermissionDownloads
			}
		})
		if err := a.Plugins.HotReload(id, plugin.ReloadSoft); err != nil {
			t.Fatal(err)
		}
		i := a.Plugins.GlobalInstance(id)
		if i == nil {
			t.Fatal("extension did not start")
		}
		check := func(status string, enabled bool) {
			t.Helper()
			got, err := i.Eval(`cap.status(key)`)
			if err != nil || got != status {
				t.Fatal(got, err)
			}
			got, err = i.Eval(`cap.has(key)`)
			if err != nil || got != enabled {
				t.Fatal(got, err)
			}
			if visible := a.pluginHosts.find(id, "slot", "saved", "static") != nil; visible != enabled {
				t.Errorf("visibility %v, want %v", visible, enabled)
			}
			_, err = i.Eval(`beeplayer.downloads.list()`)
			if enabled && err != nil || !enabled && (err == nil || !strings.Contains(err.Error(), plugin.ERR_PERMISSION_MISSING)) {
				t.Fatal(err)
			}
		}
		check("needsConsent", false)
		// When a remote caller forges an input flag, then only a real host gesture can prompt.
		ev := pluginui.ActionEvent{PluginID: id, Action: "enable", Payload: map[string]any{"userGesture": true}}
		if value, err := a.pluginHosts.dispatch(t.Context(), ev, "global"); err != nil || value != false || prompts.Load() != 0 {
			t.Fatal(value, err, prompts.Load())
		}
		if value, err := a.pluginHosts.dispatch(plugin.WithUserGesture(t.Context()), ev, "global"); err != nil || value != true || prompts.Load() != 1 {
			t.Fatal(value, err, prompts.Load())
		}
		check("available", true)
		if err := a.Plugins.HotReload(id, plugin.ReloadSoft); err != nil {
			t.Fatal(err)
		}
		i = a.Plugins.GlobalInstance(id)
		if value, err := i.Eval("initial"); err != nil || value != "available" {
			t.Fatal("lost grant during reload", value, err)
		}
		if _, err := i.Eval("globalThis.off=beeplayer.downloads.subscribe(()=>{}); true"); err != nil {
			t.Fatal(err)
		}
		// Then revocation removes the entry and denies existing JS references without stopping browsing.
		if err := a.Plugins.SetOptionalPermission(id, plugin.PermissionDownloads, false); err != nil {
			t.Fatal(err)
		}
		check("denied", false)
		if value, err := a.pluginHosts.dispatch(plugin.WithUserGesture(t.Context()), ev, "global"); err != nil || value != false || prompts.Load() != 1 {
			t.Fatal(value, err, prompts.Load())
		}
		if value, err := i.Eval("off(); browsing"); err != nil || value != true {
			t.Fatal(value, err)
		}
		// A different origin cannot inherit an earlier decision. Declining
		// an actual prompt also suppresses retries on later clicks.
		allow.Store(false)
		if err := a.Plugins.SetOptionalPermission(id, plugin.PermissionDownloads, true); err != nil {
			t.Fatal(err)
		}
		if err := a.Plugins.SetInstallOrigin(id, plugin.OriginLocal); err != nil {
			t.Fatal(err)
		}
		check("needsConsent", false)
		for range 2 {
			if value, err := a.pluginHosts.dispatch(plugin.WithUserGesture(t.Context()), ev, "global"); err != nil || value != false || prompts.Load() != 2 {
				t.Fatal(value, err, prompts.Load())
			}
			check("denied", false)
		}
	})
}
