package app

import (
	"strings"

	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/plugin"
	"github.com/nexmoe/BeePlayer/internal/pluginui"
)

func (h *pluginHostsV2) pluginText(id, value, locale string) string {
	if !strings.HasPrefix(value, "$t:") {
		return value
	}
	if binding := h.find(id, "manifest", id, "static"); binding != nil {
		return binding.data.(*plugin.Localizer).Text(locale, value)
	}
	if managed := h.managed(id); managed != nil {
		return managed.Text(locale, value)
	}
	return strings.TrimPrefix(value, "$t:")
}

func (h *pluginHostsV2) putSlot(m pluginui.SlotMutation) error {
	m.Surface.Title = h.pluginText(m.PluginID, m.Surface.Title, i18n.Locale())
	return h.a.PluginSlots.RegisterMutation(m)
}

func (h *pluginHostsV2) putTheme(t pluginui.ThemePreset) error {
	t.Label = h.pluginText(t.PluginID, t.Label, i18n.Locale())
	if _, err := h.a.PluginThemes.RegisterTheme(t); err != nil {
		return err
	}
	// The saved owner must match even when another package reuses this theme ID.
	if wanted := h.savedPluginTheme(); wanted.ThemeID == t.ID && wanted.PluginID == t.PluginID {
		return h.a.PluginThemes.SelectOwnedTheme(t.PluginID, t.ID)
	}
	return nil
}

func (h *pluginHostsV2) localeChanged(locale string) {
	for _, b := range h.list("", "slot") {
		m := b.data.(pluginui.SlotMutation)
		if strings.HasPrefix(m.Surface.Title, "$t:") {
			_ = h.putSlot(m)
		}
	}
	for _, b := range h.list("", "theme") {
		t := b.data.(pluginui.ThemePreset)
		if strings.HasPrefix(t.Label, "$t:") {
			_ = h.putTheme(t)
		}
	}
	for id := range h.a.PluginDevTools {
		if win := h.window("devtool:" + id); win != nil {
			win.SetTitle(i18n.T("plugin.devtool.title") + " · " + id)
		}
	}
	h.onUI(func() {
		if h.a.WelcomeWindow != nil {
			h.a.WelcomeWindow.RefreshPluginLayout()
		}
	})
	h.themeChanged()
	h.emit("localeChanged", map[string]any{"locale": locale})
}
