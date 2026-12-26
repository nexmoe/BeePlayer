package app

import (
	"cmp"
	"encoding/json"
	"path"
	"strings"
	"sync"

	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/plugin"
	"github.com/nexmoe/BeePlayer/internal/pluginui"
)

// One catalog per manifest generation. Resolve $t: labels without starting
// the JS runtime, even when restoring a large collection of lazy entries.
type pluginCatalog struct {
	manifest plugin.Manifest
	mu       sync.Mutex
	locale   string
	messages map[string]string
}

func (h *pluginHostsV2) pluginText(id, value, locale string) string {
	key, translated := strings.CutPrefix(value, "$t:")
	if !translated {
		return value
	}
	b := h.find(id, "manifest", id, "static")
	if b == nil {
		return key
	}
	c := b.data.(*pluginCatalog)
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.messages == nil || c.locale != locale {
		c.locale = locale
		c.messages = map[string]string{}
		cfg := c.manifest.I18n
		fallback := cmp.Or(cfg.DefaultLocale, "en")
		for _, tag := range []string{fallback, locale} {
			if tag == "" || strings.ContainsAny(tag, "/\\") {
				continue
			}
			file, err := h.asset(id, path.Join(cmp.Or(cfg.Dir, "locales"), tag+".json"))
			if err == nil {
				_ = json.Unmarshal(file, &c.messages)
			}
			if fallback == locale {
				break
			}
		}
	}
	return cmp.Or(c.messages[key], key)
}

func (h *pluginHostsV2) putSlot(m pluginui.SlotMutation) error {
	m.Surface.Title = h.pluginText(m.PluginID, m.Surface.Title, i18n.Locale())
	return h.a.PluginSlots.RegisterMutation(m)
}

func (h *pluginHostsV2) putTheme(t pluginui.ThemePreset) error {
	t.Label = h.pluginText(t.PluginID, t.Label, i18n.Locale())
	_, err := h.a.PluginThemes.RegisterTheme(t)
	return err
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
	h.themeChanged()
	h.emit("localeChanged", map[string]any{"locale": locale})
}
