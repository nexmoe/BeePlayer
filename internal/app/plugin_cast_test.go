package app

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/plugin"
	"github.com/nexmoe/BeePlayer/internal/pluginui"
	"github.com/nexmoe/BeePlayer/internal/sourceplugin"
	"github.com/nexmoe/BeePlayer/internal/sourceplugin/cast"
)

// Surface: store installation, global JS instance, native gesture and real LAN discovery.
func TestCastStoreCompanion(t *testing.T) {
	t.Run("user grants Cast access only to the shipped package and only for a real click", func(t *testing.T) {
		// Given the official store build in an isolated profile
		a := v2App(t, t.TempDir())
		p, err := sourceplugin.Store().InstallBundled(t.Context(), cast.ID, a.Plugins)
		checkPluginE2E(t, err)
		if !officialCast(p) {
			t.Fatal("trusted cast bundle rejected")
		}
		js := a.Plugins.GlobalInstance(cast.ID)
		if js == nil {
			t.Fatal("no global Cast instance")
		}
		status, err := a.desktopCast("cast_status", "", "", nil, nil)
		checkPluginE2E(t, err)
		if status.(cast.View).State != "stopped" {
			t.Fatalf("unexpected MCP Cast state: %+v", status)
		}
		surface, ok := a.PluginSDUI.Get(cast.ID, "cast")
		if !ok {
			t.Fatal("missing Cast device chooser")
		}
		var hasAirPlayAction func(*pluginui.SDUINode) bool
		hasAirPlayAction = func(n *pluginui.SDUINode) bool {
			if n == nil {
				return false
			}
			if items, ok := n.Props["items"].([]any); n.Type == "list" && n.Props["onSelect"] == "selectDevice" && ok {
				for _, item := range items {
					if entry, ok := item.(map[string]any); ok && entry["value"] == "airplay" {
						return true
					}
				}
			}
			for _, child := range n.Children {
				if hasAirPlayAction(child) {
					return true
				}
			}
			return false
		}
		if hasAirPlayAction(surface.Tree()) != (runtime.GOOS == "darwin") {
			t.Fatalf("unexpected AirPlay 2 action for %s", runtime.GOOS)
		}
		// When another caller tries to trigger discovery without native input
		v, err := js.Eval(`typeof beeplayer.player.cast`)
		if v != "function" || err != nil {
			t.Fatal(v, err)
		}
		v, err = js.Eval(`(()=>{try{beeplayer.player.cast("discover",0,"player-1");return "accepted"}catch(_){return "denied"}})()`)
		if v != "denied" || err != nil {
			t.Fatal("untrusted discovery", v, err)
		}
		v, err = js.Eval(`(()=>{try{beeplayer.player.cast("airplay",0,"player-1");return "accepted"}catch(_){return "denied"}})()`)
		if v != "denied" || err != nil {
			t.Fatal("untrusted AirPlay request", v, err)
		}
		// Then the same ID is insufficient to grant a modified or sideloaded plugin LAN access
		checkPluginE2E(t, a.Plugins.SetInstallOrigin(cast.ID, plugin.OriginLocal))
		if officialCast(a.Plugins.Plugin(cast.ID)) {
			t.Fatal("sideloaded bundle accepted")
		}
		checkPluginE2E(t, a.Plugins.SetInstallOrigin(cast.ID, plugin.OriginStore))
		checkPluginE2E(t, os.WriteFile(filepath.Join(p.Root, "main.js"), []byte("/* modified */"), 0600))
		if officialCast(a.Plugins.Plugin(cast.ID)) {
			t.Fatal("altered bundle accepted")
		}
		if _, err := a.desktopCast("cast_devices", "", "", nil, nil); err == nil {
			t.Fatal("MCP delegated discovery to a modified Cast bundle")
		}
	})
	t.Run("user finds a receiver or gets the retry prompt and may then uninstall Cast", func(t *testing.T) {
		if os.Getenv("BEEPLAYER_TEST_CAST_DISCOVERY") != "1" {
			t.Skip("set BEEPLAYER_TEST_CAST_DISCOVERY=1 to discover local receivers without casting")
		}
		// Given the player's Cast chooser after store installation
		a := v2App(t, t.TempDir())
		_, err := sourceplugin.Store().InstallBundled(t.Context(), cast.ID, a.Plugins)
		checkPluginE2E(t, err)
		// When the user clicks Find devices
		ev := pluginui.ActionEvent{PluginID: cast.ID, SurfaceID: "cast", Action: "discover"}
		_, err = a.pluginHosts.dispatch(plugin.WithUserGesture(t.Context()), ev, "global")
		checkPluginE2E(t, err)
		// Then the panel offers receivers or shows the same-network retry message
		surface, ok := a.PluginSDUI.Get(cast.ID, "cast")
		if !ok {
			t.Fatal("missing Cast device chooser")
		}
		tree := surface.Tree()
		msg := a.Plugins.Plugin(cast.ID).Text(i18n.Locale(), "$t:empty")
		if runtime.GOOS == "darwin" {
			msg = a.Plugins.Plugin(cast.ID).Text(i18n.Locale(), "$t:emptyLAN")
		}
		retry := false
		devices := 0
		var visit func(*pluginui.SDUINode)
		visit = func(n *pluginui.SDUINode) {
			if n == nil {
				return
			}
			if n.Props["text"] == msg {
				retry = true
			}
			if items, ok := n.Props["items"].([]any); n.Type == "list" && ok {
				for _, item := range items {
					if entry, ok := item.(map[string]any); ok && entry["value"] != "airplay" {
						devices++
					}
				}
			}
			for _, child := range n.Children {
				visit(child)
			}
		}
		visit(tree)
		if !retry && devices == 0 {
			t.Fatalf("no result or retry prompt: %+v", tree)
		}
		t.Logf("discovered %d receiver choices", devices)
		checkPluginE2E(t, a.Plugins.Uninstall(cast.ID))
		if _, present := a.PluginSDUI.Get(cast.ID, "cast"); present {
			t.Fatal("Cast device chooser remained after removal")
		}
	})
}
