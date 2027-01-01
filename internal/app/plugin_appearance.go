package app

import (
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/plugin"
)

// Scope transient styles to their owning runtime. A failed hot reload can
// then discard the candidate without disturbing the live generation.
func (h *pluginHostsV2) appearanceKey(c plugin.HostCall) string {
	h.layerMu.Lock()
	defer h.layerMu.Unlock()
	if layer := h.layer(c); layer != nil {
		return layer.appearanceKey
	}
	return c.PluginID
}

func (h *pluginHostsV2) savedPluginTheme() config.PluginThemeSelection {
	var wanted config.PluginThemeSelection
	if h.a.Config != nil {
		_ = h.a.Config.JSON(config.KeyPluginTheme, &wanted)
	}
	return wanted
}

func (h *pluginHostsV2) bindPluginAppearance() {
	cfg, tm := h.a.Config, h.a.PluginThemes
	if cfg == nil {
		return
	}
	enable := func(config.Key, any) { tm.SetOverridesEnabled(!h.a.SafeMode && cfg.Bool(config.KeyPluginUIEnabled)) }
	enable(config.KeyPluginUIEnabled, nil)
	h.off = append(h.off, cfg.Subscribe(config.KeyPluginUIEnabled, enable), cfg.Subscribe(config.KeyPluginTheme, func(config.Key, any) {
		wanted := h.savedPluginTheme()
		if err := tm.SelectOwnedTheme(wanted.PluginID, wanted.ThemeID); err != nil {
			// Keep a missing provider's preference on disk. putTheme restores it
			// once the correct package has registered again.
			_ = tm.SelectOwnedTheme("", "")
		}
	}))
}
