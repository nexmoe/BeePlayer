package plugin

import (
	"errors"
	"fmt"
	"maps"
	"path/filepath"
	"strings"
)

// LoadDevelopment runs a checkout for this session. No symlink, package file
// or persisted enablement is changed, even if this ID is already installed.
func (m *Manager) LoadDevelopment(dir string) (*ManagedPlugin, error) {
	if strings.TrimSpace(dir) == "" {
		return nil, errors.New("select a folder containing Info.json")
	}
	root, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	root, err = filepath.EvalSymlinks(root)
	if err != nil {
		return nil, err
	}
	manifest, err := readReplacement(root, Manifest{})
	if err != nil {
		return nil, fmt.Errorf("%s: %w", ERR_MANIFEST_INVALID, err)
	}
	id := manifest.Identifier
	m.activationMu.Lock()
	defer m.activationMu.Unlock()
	m.mu.Lock()
	old := m.plugins[id]
	if m.closed || m.SafeMode || old != nil && (old.Builtin || old.stopping) {
		m.mu.Unlock()
		return nil, errors.New("development loading unavailable while closed, stopping or in safe mode")
	}
	next := m.managed(manifest, root, true)
	next.Development = true
	if old != nil {
		next.hosts = maps.Clone(old.hosts)
		next.original = old.snapshot()
		if old.Development {
			next.original = old.original
		}
	}
	replace := old != nil && old.Enabled
	if !replace {
		m.plugins[id] = next
	}
	m.mu.Unlock()
	if replace {
		err = m.hotReload(id, ReloadManifest, next)
	} else {
		err = m.activate(id, false, false)
		if err != nil {
			m.mu.Lock()
			if old == nil {
				delete(m.plugins, id)
			} else {
				m.plugins[id] = old
			}
			m.mu.Unlock()
		}
	}
	if err != nil {
		return nil, err
	}
	m.mu.Lock()
	loaded := m.plugins[id].snapshot()
	m.mu.Unlock()
	m.Record(DiagRecord{PluginID: id, PluginVersion: loaded.Manifest.Version, Instance: "host", Source: "lifecycle", Msg: "Development folder loaded"})
	return loaded, nil
}

// UnloadDevelopment discards only the temporary registration. If the installed
// generation was active, start it successfully before retiring the checkout.
func (m *Manager) UnloadDevelopment(id string) (bool, error) {
	m.activationMu.Lock()
	defer m.activationMu.Unlock()
	m.mu.Lock()
	dev := m.plugins[id]
	if m.closed || dev == nil || !dev.Development || dev.stopping {
		m.mu.Unlock()
		return false, errors.New("no development folder loaded for this plugin")
	}
	previous, enabled := dev.original, dev.Enabled
	m.mu.Unlock()
	if previous != nil && previous.Enabled && enabled {
		if err := m.hotReload(id, ReloadManifest, previous); err != nil {
			return false, err
		}
	} else {
		if err := m.stopPlugin(id, false); err != nil {
			return false, err
		}
		m.mu.Lock()
		if previous == nil {
			delete(m.plugins, id)
		} else {
			restored := m.managed(previous.Manifest, previous.Root, previous.IsExternal)
			if !previous.Enabled {
				restored.State = previous.State
			}
			restored.hosts = maps.Clone(dev.hosts)
			m.plugins[id] = restored
		}
		m.mu.Unlock()
		if previous != nil && previous.Enabled {
			if err := m.activate(id, false, false); err != nil {
				return false, err
			}
		}
	}
	m.Record(DiagRecord{PluginID: id, Instance: "host", Source: "lifecycle", Msg: "Development folder unloaded"})
	return previous != nil, nil
}
