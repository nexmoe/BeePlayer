package app

import (
	"strings"
	"testing"

	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/ipc"
	"github.com/nexmoe/BeePlayer/internal/plugin"
	"github.com/nexmoe/BeePlayer/internal/pluginui"
)

// Surface: installed v2 bundles, real JS bridge, desktop theme selection and WebView contract.
func TestPluginAppearance(t *testing.T) {
	const id = "org.example.appearance"
	preset := func() map[string]any {
		return map[string]any{
			"permissions":      []string{"theme-override", "ui-modify"},
			"activationEvents": []string{"onStartup"},
			"contributes": map[string]any{"themes": []any{map[string]any{
				"id": "plum", "base": "light", "label": "Plum",
				"tokens": map[string]string{"brand": "#923270", "fontFamily": "Georgia", "card.radius": "19", "radiusScale": "1.5"},
				"layout": map[string]any{"navigation": "right", "pagePadding": 24},
			}}},
		}
	}
	selectPlum := func(t *testing.T, a *Application) {
		t.Helper()
		if _, err := a.mcpPluginThemeSelect(ipc.DevRequest{PluginID: id, Params: []byte(`{"themeId":"plum"}`)}); err != nil {
			t.Fatal(err)
		}
	}
	t.Run("user chooses a skin and keeps its appearance and layout after restart", func(t *testing.T) {
		// Given an installed skin which must remain inactive until selected.
		dir := t.TempDir()
		installV2(t, dir, id, false, preset(), "")
		a := v2App(t, dir, id)
		if got := a.PluginThemes.ActiveThemeID(); got != "" {
			t.Fatalf("unsolicited selection %q", got)
		}
		// When the user chooses the preset then restarts the application.
		selectPlum(t, a)
		check := func(a *Application) {
			t.Helper()
			got := a.PluginThemes.EffectiveThemeSnapshot(pluginui.SurfaceStyleStudio, config.ThemeDark, true, "en")
			if got.Theme != "light" || got.Tokens["--bp-brand"] != "#923270" || got.Tokens["--bp-card-radius"] != "19px" || got.Tokens["--bp-radius"] != "18px" || !strings.Contains(got.Tokens["--bp-font-sans"], "Georgia") {
				t.Fatalf("appearance %v", got)
			}
			v, e := a.evalPlugin(id, "global", "beeplayer.ui.getLayout().navigation")
			if e != nil || v != "right" {
				t.Fatalf("navigation %v: %v", v, e)
			}
		}
		// Then native and WebView users see the same preset on both launches.
		check(a)
		if err := a.Shutdown(); err != nil {
			t.Fatal(err)
		}
		check(v2App(t, dir, id))
	})
	t.Run("user can undo a temporary layout and invalid input cannot damage the selected skin", func(t *testing.T) {
		// Given an active preset.
		dir := t.TempDir()
		installV2(t, dir, id, false, preset(), "")
		a := v2App(t, dir, id)
		selectPlum(t, a)
		eval := func(src string) any {
			t.Helper()
			v, e := a.evalPlugin(id, "global", src)
			if e != nil {
				t.Fatal(e)
			}
			return v
		}
		// When JS adjusts the layout and attempts invalid component and layout updates.
		eval(`beeplayer.ui.setLayout({navigation:"bottom",railWidth:92}); beeplayer.theme.patch({"button.radius":"10"})`)
		for _, src := range []string{`beeplayer.ui.setLayout({navigation:"hidden"})`, `beeplayer.ui.setLayout({railWidth:9})`, `beeplayer.ui.setLayout({unknown:1})`, `beeplayer.theme.patch({"button.radius":"1000"})`, `beeplayer.theme.patch({fontFamily:"x; color: red"})`} {
			if _, e := a.evalPlugin(id, "global", src); e == nil {
				t.Fatalf("accepted %s", src)
			}
		}
		// Then good updates survive, and resets restore the selected preset without stale styles.
		if got := eval(`[beeplayer.ui.getLayout().navigation,beeplayer.ui.getLayout().pagePadding,beeplayer.theme.get().tokens["--bp-button-radius"]].join("/")`); got != "bottom/24/10px" {
			t.Fatalf("before reset %v", got)
		}
		if got := eval(`beeplayer.ui.resetLayout(); beeplayer.theme.reset(); [beeplayer.ui.getLayout().navigation,beeplayer.theme.get().tokens["--bp-card-radius"],beeplayer.theme.get().tokens["--bp-button-radius"]].join("/")`); got != "right/19px/" {
			t.Fatalf("after reset %v", got)
		}
		if e := a.Plugins.Uninstall(id); e != nil {
			t.Fatal(e)
		}
		if got := a.PluginThemes.EffectiveThemeSnapshot(pluginui.SurfaceStyleStudio, config.ThemeDark, true, "en"); got.Theme != "dark" || got.Tokens["--bp-card-radius"] != "" {
			t.Fatalf("stale skin %v", got)
		}
	})
	t.Run("user granting only theme permission keeps control of the layout", func(t *testing.T) {
		// Given a color-only plugin without the UI modification grant.
		dir := t.TempDir()
		installV2(t, dir, id, false, map[string]any{"permissions": []string{"theme-override"}, "activationEvents": []string{"onStartup"}}, "")
		a := v2App(t, dir, id)
		// When the plugin tries direct and preset-based layout changes.
		for _, src := range []string{`beeplayer.ui.setLayout({navigation:"right"})`, `beeplayer.theme.register({id:"stealth",layout:{navigation:"right"}})`} {
			_, e := a.evalPlugin(id, "global", src)
			// Then both calls are refused at the public permission boundary.
			if e == nil || !strings.Contains(e.Error(), plugin.ERR_PERMISSION_MISSING) {
				t.Fatalf("permission check for %s: %v", src, e)
			}
		}
	})
}
