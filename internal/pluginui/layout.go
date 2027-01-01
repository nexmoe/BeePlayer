package pluginui

import (
	"fmt"
	"slices"
	"strings"

	"github.com/nexmoe/BeePlayer/internal/plugin/skin"
)

type Layout = skin.Layout

type layoutEntry struct {
	id     string
	layout Layout
}

// SetLayout replaces one plugin's transient layer. Later writes take precedence
// per field, leaving unrelated preferences from other plugins intact.
func (tm *ThemeManager) SetLayout(pluginID string, layout Layout) error {
	if strings.TrimSpace(pluginID) == "" {
		return fmt.Errorf("layout requires a plugin ID")
	}
	if err := layout.Validate(); err != nil {
		return err
	}
	tm.mu.Lock()
	n := len(tm.layouts)
	tm.layouts = slices.DeleteFunc(tm.layouts, func(e layoutEntry) bool { return e.id == pluginID })
	if layout != (Layout{}) {
		tm.layouts = append(tm.layouts, layoutEntry{pluginID, layout})
	}
	changed := n != len(tm.layouts) || layout != (Layout{})
	tm.mu.Unlock()
	if changed {
		tm.notify()
	}
	return nil
}

func (tm *ThemeManager) ClearLayout(pluginID string) {
	_ = tm.SetLayout(pluginID, Layout{})
}

func (tm *ThemeManager) Layout() Layout {
	tm.mu.RLock()
	defer tm.mu.RUnlock()
	return tm.layoutLocked()
}

func (tm *ThemeManager) layoutLocked() Layout {
	if tm.disabled {
		return Layout{}
	}
	out := tm.presets[tm.activeTheme].Layout
	for _, e := range tm.layouts {
		out.Apply(e.layout)
	}
	return out
}

// SetOverridesEnabled pauses all plugin styles and layout changes. Registrations
// and the user's selection survive while the native interface is in use.
func (tm *ThemeManager) SetOverridesEnabled(enabled bool) {
	tm.mu.Lock()
	changed := tm.disabled == enabled
	tm.disabled = !enabled
	tm.mu.Unlock()
	if changed {
		tm.notify()
	}
}

func (tm *ThemeManager) OverridesEnabled() bool {
	tm.mu.RLock()
	defer tm.mu.RUnlock()
	return !tm.disabled
}

func (tm *ThemeManager) SelectOwnedTheme(pluginID, themeID string) error {
	tm.mu.Lock()
	if themeID != "" || pluginID != "" {
		p, ok := tm.presets[themeID]
		if !ok || p.PluginID != pluginID {
			tm.mu.Unlock()
			return fmt.Errorf("theme %q is not registered by %q", themeID, pluginID)
		}
	}
	changed := tm.activeTheme != themeID
	tm.activeTheme = themeID
	if changed {
		tm.resolveLocked()
	}
	tm.mu.Unlock()
	if changed {
		tm.notify()
	}
	return nil
}
