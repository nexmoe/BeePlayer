package menu

import (
	"fmt"
	"slices"
	"sync"

	"github.com/nexmoe/BeePlayer/internal/plugin"
)

// PluginMenuHost implements plugin.MenuHost for a single plugin and notifies
// MenuController whenever menu items change.
type PluginMenuHost struct {
	mu       sync.RWMutex
	items    []plugin.MenuItem
	onChange func()
}

var _ plugin.MenuHost = (*PluginMenuHost)(nil)

// NewPluginMenuHost creates a MenuHost with an optional refresh callback.
func NewPluginMenuHost(onChange func()) *PluginMenuHost {
	return &PluginMenuHost{onChange: onChange}
}

func (h *PluginMenuHost) AddItem(item plugin.MenuItem) error {
	h.mu.Lock()
	h.items = append(h.items, clonePluginMenuItem(item))
	cb := h.onChange
	h.mu.Unlock()
	if cb != nil {
		cb()
	}
	return nil
}

func (h *PluginMenuHost) RemoveAt(index int) error {
	h.mu.Lock()
	if index < 0 || index >= len(h.items) {
		h.mu.Unlock()
		return fmt.Errorf("plugin menu index %d out of range", index)
	}
	h.items = append(h.items[:index], h.items[index+1:]...)
	cb := h.onChange
	h.mu.Unlock()
	if cb != nil {
		cb()
	}
	return nil
}

func (h *PluginMenuHost) RemoveAllItems() error {
	h.mu.Lock()
	h.items = nil
	cb := h.onChange
	h.mu.Unlock()
	if cb != nil {
		cb()
	}
	return nil
}

func (h *PluginMenuHost) ForceUpdate() error {
	h.mu.RLock()
	cb := h.onChange
	h.mu.RUnlock()
	if cb != nil {
		cb()
	}
	return nil
}

func (h *PluginMenuHost) Items() []plugin.MenuItem {
	h.mu.RLock()
	defer h.mu.RUnlock()
	out := make([]plugin.MenuItem, len(h.items))
	for i, it := range h.items {
		out[i] = clonePluginMenuItem(it)
	}
	return out
}

func clonePluginMenuItem(it plugin.MenuItem) plugin.MenuItem {
	out := it
	if len(it.Children) > 0 {
		out.Children = make([]plugin.MenuItem, len(it.Children))
		for i, c := range it.Children {
			out.Children[i] = clonePluginMenuItem(c)
		}
	}
	return out
}

// PluginMenuRegistry tracks per-plugin MenuHost instances so MenuController
// can populate dynamic per-plugin submenus in the Plugin menu.
type PluginMenuRegistry struct {
	mu       sync.RWMutex
	hosts    map[string]*PluginMenuHost
	onChange func()
}

// NewPluginMenuRegistry creates a registry with an optional change callback.
func NewPluginMenuRegistry(onChange func()) *PluginMenuRegistry {
	return &PluginMenuRegistry{
		hosts:    make(map[string]*PluginMenuHost),
		onChange: onChange,
	}
}

// SetOnChange sets the callback invoked whenever any registered plugin menu changes.
func (r *PluginMenuRegistry) SetOnChange(fn func()) {
	r.mu.Lock()
	r.onChange = fn
	for _, h := range r.hosts {
		h.mu.Lock()
		h.onChange = fn
		h.mu.Unlock()
	}
	r.mu.Unlock()
}

// HostFor returns (creating if needed) the MenuHost bound to pluginID.
func (r *PluginMenuRegistry) HostFor(pluginID string) *PluginMenuHost {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.hosts == nil {
		r.hosts = make(map[string]*PluginMenuHost)
	}
	if h, ok := r.hosts[pluginID]; ok {
		return h
	}
	h := NewPluginMenuHost(r.onChange)
	r.hosts[pluginID] = h
	return h
}

// ItemsFor returns a snapshot of registered menu items for pluginID.
func (r *PluginMenuRegistry) ItemsFor(pluginID string) []plugin.MenuItem {
	r.mu.RLock()
	h := r.hosts[pluginID]
	r.mu.RUnlock()
	if h == nil {
		return nil
	}
	return h.Items()
}

// PluginIDs returns all plugin IDs that have a registered MenuHost, sorted.
func (r *PluginMenuRegistry) PluginIDs() []string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	ids := make([]string, 0, len(r.hosts))
	for id := range r.hosts {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	return ids
}
