package menu

import (
	"github.com/egoist/mygo"
	"github.com/nexmoe/BeePlayer/internal/plugin"
)

// ReplaceItems publishes the entire menu tree in one refresh.
func (h *PluginMenuHost) ReplaceItems(items []plugin.MenuItem) error {
	snapshot := make([]plugin.MenuItem, len(items))
	for n, item := range items {
		snapshot[n] = clonePluginMenuItem(item)
	}
	h.mu.Lock()
	h.items = snapshot
	changed := h.onChange
	h.mu.Unlock()
	if changed != nil {
		if mygo.App.IsReady() {
			// Input interception can call forceUpdate while the UI thread
			// waits for the plugin callback to return.
			mygo.App.WhenReady(changed)
		} else {
			changed()
		}
	}
	return nil
}
