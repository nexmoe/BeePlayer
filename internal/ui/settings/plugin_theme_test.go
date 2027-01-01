// Surface: General settings, native theme picker, persisted plugin preferences.
package settings

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/platform"
	"github.com/nexmoe/BeePlayer/internal/pluginui"
)

func TestPluginThemePreferences(t *testing.T) {
	t.Run("user previews a newly installed theme, switches it on and restores the original appearance", func(t *testing.T) {
		// Given an open General page with the built-in light theme.
		path := filepath.Join(t.TempDir(), "preferences.json")
		cfg, err := config.OpenStore(path)
		if err != nil {
			t.Fatal(err)
		}
		if err := cfg.Set(config.KeyThemeMaterial, config.ThemeLight); err != nil {
			t.Fatal(err)
		}
		themes := pluginui.NewThemeManager()
		w := New(SettingsDeps{Config: cfg, PluginThemes: themes})
		tt := ui.NewTester(w.View(), 960, 820)
		t.Cleanup(tt.Close)
		tt.Frame()
		click := func(label string) {
			t.Helper()
			if err := tt.Click(label); err != nil {
				t.Fatal(err)
			}
			tt.Frame()
		}
		// When a plugin publishes a dark theme, the user can inspect its colors and source.
		preset := pluginui.ThemePreset{
			PluginID: "org.example.theme", ID: "night", Label: "Nightfall", Base: "dark",
			Tokens: map[string]string{"brand": "#D413A7", "canvas": "#232534"},
		}
		if _, err := themes.RegisterTheme(preset); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		picker := i18n.T("settings.ui.pluginTheme")
		click(picker)
		if !tt.HasText(preset.PluginID) || !tt.HasText(preset.Label) {
			t.Fatalf("missing preview or author: %v", tt.Texts())
		}
		if image := tt.Image(); bytes.Count(image.Pix, []byte{0xD4, 0x13, 0xA7, 0xFF}) < 16 {
			t.Fatal("the menu should preview the theme accent before applying it")
		}
		click(preset.Label)
		// Then its dark appearance is active, while the light preference and theme owner survive on disk.
		if got := themes.ResolveStudioColors(config.ThemeLight, false); !got.Dark || got.Brand.R != 0xD4 || got.Brand.G != 0x13 || got.Brand.B != 0xA7 {
			t.Fatalf("the selected theme did not reach the settings palette: %+v", got.Brand)
		}
		reopened, err := config.OpenStore(path)
		if err != nil {
			t.Fatal(err)
		}
		var saved config.PluginThemeSelection
		if err := reopened.JSON(config.KeyPluginTheme, &saved); err != nil || saved.PluginID != preset.PluginID || saved.ThemeID != preset.ID {
			t.Fatalf("persisted selection = %+v, err = %v", saved, err)
		}
		click(picker)
		click(i18n.T("settings.ui.pluginThemeBuiltin"))
		if themes.ResolveStudioColors(config.ThemeLight, false).Dark || cfg.HasOverride(config.KeyPluginTheme) || cfg.Int(config.KeyThemeMaterial) != int(config.ThemeLight) {
			t.Fatal("restoring the built-in theme should retain the light preference")
		}
		assertReactiveClean(t, tt)
	})
	t.Run("user pauses all plugin styling, chooses another preset and resumes with the new choice", func(t *testing.T) {
		// Given both an active plugin color override and a theme preset.
		cfg, err := config.OpenStore("")
		if err != nil {
			t.Fatal(err)
		}
		themes := pluginui.NewThemeManager()
		if _, err := themes.PatchTokens("org.example.colors", map[string]string{"brand": "#06841C"}); err != nil {
			t.Fatal(err)
		}
		if _, err := themes.RegisterTheme(pluginui.ThemePreset{ID: "dawn", PluginID: "org.example.theme", Label: "Daybreak", Base: "light"}); err != nil {
			t.Fatal(err)
		}
		w := New(SettingsDeps{Config: cfg, PluginThemes: themes})
		tt := ui.NewTester(w.View(), 1080, 780)
		t.Cleanup(tt.Close)
		tt.Frame()
		switchName := i18n.T("settings.ui.pluginStyles")
		// When the user switches styling off, selects a preset and switches it back on.
		click := func(label string) {
			t.Helper()
			if err := tt.Click(label); err != nil {
				t.Fatal(err)
			}
			tt.Frame()
		}
		if sw, ok := tt.AccessByRole(ui.RoleSwitch, switchName); !ok || !sw.Checked || !sw.Focusable {
			t.Fatalf("plugin appearance master switch unavailable: %+v", sw)
		}
		click(switchName)
		click(i18n.T("settings.ui.pluginTheme"))
		click("Daybreak")
		if got := themes.ResolveStudioColors(config.ThemeDark, true); !got.Dark || got.Brand.R == 6 || cfg.Bool(config.KeyPluginUIEnabled) {
			t.Fatalf("styles leaked through while paused: %+v", got.Brand)
		}
		click(switchName)
		// Then both the selected preset and the plugin override resume together.
		if got := themes.ResolveStudioColors(config.ThemeDark, true); got.Dark || got.Brand.R != 6 || !cfg.Bool(config.KeyPluginUIEnabled) {
			t.Fatalf("the saved appearance was not resumed: %+v", got.Brand)
		}
		themes.UnregisterPlugin("org.example.theme")
		tt.Frame()
		if tt.HasText("Daybreak") || !tt.HasText(i18n.T("settings.ui.pluginThemeUnavailable")) || !themes.ResolveStudioColors(config.ThemeDark, true).Dark {
			t.Fatal("a removed theme should disappear from the picker and stop overriding the app")
		}
		click(i18n.T("settings.ui.pluginTheme"))
		click(i18n.T("settings.ui.pluginThemeBuiltin"))
		if cfg.HasOverride(config.KeyPluginTheme) || !tt.HasText(i18n.T("settings.ui.pluginThemeEmpty")) {
			t.Fatal("the unavailable theme should be forgotten when the user chooses the built-in appearance")
		}
		assertReactiveClean(t, tt)
	})
	t.Run("user can always reach the original controls after enlarging the settings typography", func(t *testing.T) {
		// Given General settings with the default text and spacing.
		cfg, err := config.OpenStore("")
		if err != nil {
			t.Fatal(err)
		}
		themes := pluginui.NewThemeManager()
		w := New(SettingsDeps{Config: cfg, PluginThemes: themes})
		tt := ui.NewTester(w.View(), 960, 820)
		t.Cleanup(tt.Close)
		tt.Frame()
		textHeight := func(label string) float32 {
			t.Helper()
			r, ok := tt.Find("Row Text " + label)
			if !ok || r.H <= 0 {
				t.Fatalf("unavailable settings label %q", label)
			}
			return r.H
		}
		name := i18n.T("settings.ui.theme")
		switchName := i18n.T("settings.ui.pluginStyles")
		original, toggle := textHeight(name), textHeight(switchName)
		// When the plugin applies enlarged text and a card color that would hide its labels.
		if _, err := themes.PatchTokens("org.example.style", map[string]string{
			"fontSizeScale": "1.3", "density": "comfortable", "card.background": "#111111", "card.foreground": "#111111",
		}); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		// Then normal settings respond to the scale and the original switch still works with a keyboard.
		if h := textHeight(name); h < original*1.2 || textHeight(switchName) != toggle {
			t.Fatalf("ordinary text height %.1f -> %.1f, appearance switch height %.1f -> %.1f", original, h, toggle, textHeight(switchName))
		}
		for range len(tt.AccessAll()) {
			if tt.Focused(switchName) {
				break
			}
			tt.Key(0, ui.KeyTab)
		}
		if !tt.Focused(switchName) {
			t.Fatal("appearance switch is missing from keyboard navigation")
		}
		tt.Key(0, ui.KeySpace)
		tt.Frame()
		if textHeight(name) != original || cfg.Bool(config.KeyPluginUIEnabled) {
			t.Fatal("space did not restore the original appearance")
		}
		assertReactiveClean(t, tt)
	})
	t.Run("user retains the old appearance if saving a new preset fails", func(t *testing.T) {
		// Given an on-disk preferences file whose location becomes unavailable.
		path := filepath.Join(t.TempDir(), "preferences.json")
		cfg, err := config.OpenStore(path)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.Mkdir(path, 0700); err != nil {
			t.Fatal(err)
		}
		themes := pluginui.NewThemeManager()
		if _, err := themes.RegisterTheme(pluginui.ThemePreset{ID: "spring", Label: "Spring", PluginID: "org.example.theme", Base: "light"}); err != nil {
			t.Fatal(err)
		}
		w := New(SettingsDeps{Config: cfg, PluginThemes: themes})
		tt := ui.NewTester(w.View(), 950, 790)
		t.Cleanup(tt.Close)
		tt.Frame()
		// When the user chooses a new preset.
		for _, label := range []string{i18n.T("settings.ui.pluginTheme"), "Spring"} {
			if err := tt.Click(label); err != nil {
				t.Fatal(err)
			}
			tt.Frame()
		}
		// Then the picker and active palette stay in sync with the previous selection.
		if !tt.HasText(i18n.T("settings.ui.pluginThemeBuiltin")) || !themes.ResolveStudioColors(config.ThemeDark, true).Dark || cfg.HasOverride(config.KeyPluginTheme) {
			t.Fatal("the selection changed even though it could not be saved")
		}
		if err := tt.Click(i18n.T("settings.ui.pluginStyles")); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		if sw, ok := tt.AccessByRole(ui.RoleSwitch, i18n.T("settings.ui.pluginStyles")); !ok || !sw.Checked || !themes.OverridesEnabled() {
			t.Fatal("a failed save must leave the appearance switch on")
		}
		assertReactiveClean(t, tt)
	})
	for _, tc := range []struct {
		name          string
		width, height float32
		tv            bool
	}{
		{"user changes a theme in a narrow settings window", 360, 800, false},
		{"user chooses a theme with directional keys on a TV", 1920, 1080, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Given a provider and a theme with long display names.
			if tc.tv {
				previous := platform.IsBigScreen()
				platform.SetBigScreenMode(true)
				t.Cleanup(func() { platform.SetBigScreenMode(previous) })
			}
			cfg, err := config.OpenStore("")
			if err != nil {
				t.Fatal(err)
			}
			themes := pluginui.NewThemeManager()
			p := pluginui.ThemePreset{ID: "rose", Label: "A rose garden at the heart of spring", PluginID: "org.example.studio.spring.collection", Base: "light"}
			if _, err := themes.RegisterTheme(p); err != nil {
				t.Fatal(err)
			}
			w := New(SettingsDeps{Config: cfg, PluginThemes: themes})
			tt := ui.NewTester(w.View(), tc.width, tc.height)
			t.Cleanup(tt.Close)
			w.SelectPage(PageGeneral)
			tt.Frame()
			// When the user opens the preset picker and activates its last choice.
			picker := i18n.T("settings.ui.pluginTheme")
			if err := tt.Click(picker); err != nil {
				t.Fatal(err)
			}
			tt.Frame()
			if r, ok := tt.Find(picker + " Menu"); !ok || r.X < 0 || r.Y < 0 || r.X+r.W > tc.width || r.Y+r.H > tc.height {
				t.Fatalf("preset menu outside the window: %+v", r)
			}
			if tc.tv {
				tt.Key(0, ui.KeyDown)
				tt.Key(0, ui.KeyEnter)
			} else if err := tt.Click(p.Label); err != nil {
				t.Fatal(err)
			}
			tt.Frame()
			// Then the menu closes and the chosen appearance becomes active.
			if _, open := tt.Find(picker + " Menu"); open || themes.ActiveThemeID() != p.ID || !tt.HasText(p.Label) {
				t.Fatalf("the selected theme is missing: %v", tt.Texts())
			}
			assertReactiveClean(t, tt)
		})
	}
}
