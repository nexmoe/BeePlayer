package plugin

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

const developmentFile = ".development.json"

type developmentRegistration struct {
	Root        string   `json:"root"`
	Reviewed    bool     `json:"reviewed,omitempty"`
	Permissions []string `json:"permissions,omitempty"`
	Domains     []string `json:"allowedDomains,omitempty"`
}

func developmentApproval(root string, v Manifest) developmentRegistration {
	return developmentRegistration{Root: root, Reviewed: true, Permissions: v.Permissions, Domains: v.AllowedDomains}
}

// restoreDevelopment overlays persisted checkouts after installed manifests have
// been discovered. A missing or invalid checkout leaves its installed copy usable.
func (m *Manager) restoreDevelopment() error {
	if m.SafeMode {
		return nil
	}
	data, err := os.ReadFile(filepath.Join(m.dir, developmentFile))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var registrations map[string]developmentRegistration
	if err := json.Unmarshal(data, &registrations); err != nil {
		return fmt.Errorf("read development folders: %w", err)
	}
	m.mu.Lock()
	m.development = registrations
	m.mu.Unlock()
	for _, id := range slices.Sorted(maps.Keys(registrations)) {
		saved := registrations[id]
		if !filepath.IsAbs(saved.Root) {
			m.report(id, "startup", errors.New("development folder path must be absolute"))
			continue
		}
		manifest, err := readReplacement(saved.Root, Manifest{Identifier: id})
		if err != nil {
			m.report(id, "startup", fmt.Errorf("development folder unavailable: %w", err))
			continue
		}
		if saved.Reviewed && NeedsUpdateApproval(Manifest{Permissions: saved.Permissions, AllowedDomains: saved.Domains}, manifest) {
			m.report(id, "startup", fmt.Errorf("%s: %w", ERR_PERMISSION_MISSING, ErrApprovalRequired))
			continue
		}
		if err = m.CheckCompatibility(manifest).activationError(); err != nil {
			m.report(id, "startup", err)
			continue
		}
		m.mu.Lock()
		old := m.plugins[id]
		if old == nil || !old.Builtin && !old.Development && !old.Available() {
			next := m.managed(manifest, saved.Root, true)
			next.Development = true
			if old != nil {
				next.original = old.snapshot()
			}
			m.plugins[id] = next
		}
		m.mu.Unlock()
	}
	return nil
}

func (m *Manager) saveDevelopmentLocked(id string, registration *developmentRegistration) error {
	next := maps.Clone(m.development)
	if next == nil {
		next = make(map[string]developmentRegistration)
	}
	if registration == nil {
		delete(next, id)
	} else {
		next[id] = *registration
	}
	if err := writeJSON(filepath.Join(m.dir, developmentFile), next); err != nil {
		return err
	}
	m.development = next
	return nil
}

// LoadDevelopment starts a trusted checkout and remembers the directory for
// future launches. Unloading it restores any installed copy.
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
	approval, err := m.reviewReload(root, manifest)
	if err != nil {
		return nil, err
	}
	registration := developmentApproval(root, manifest)
	save := func() error { return m.saveDevelopmentLocked(id, &registration) }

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
	replace := old != nil && old.Available()
	if !replace {
		if err = m.validateReloadLocked(old, root, manifest, approval); err != nil {
			m.mu.Unlock()
			return nil, err
		}
		if old != nil && old.Root != root {
			if err = m.forgetGrantsLocked(id); err != nil {
				m.mu.Unlock()
				return nil, err
			}
		}
		m.plugins[id] = next
	}
	m.mu.Unlock()
	if replace {
		err = m.hotReload(id, ReloadManifest, next, save, approval)
	} else {
		err = m.activate(id, false)
		if err == nil {
			m.mu.Lock()
			if next.Available() && !m.closed {
				err = save()
			} else {
				err = errors.New("development loading cancelled")
			}
			m.mu.Unlock()
			if err != nil {
				err = errors.Join(err, m.stopPlugin(id))
			}
		}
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

// UnloadDevelopment forgets a linked folder and restores any installed copy.
func (m *Manager) UnloadDevelopment(id string) (bool, error) {
	m.activationMu.Lock()
	defer m.activationMu.Unlock()
	m.mu.Lock()
	dev := m.plugins[id]
	if m.closed || dev == nil || !dev.Development || dev.stopping {
		m.mu.Unlock()
		return false, errors.New("no development folder loaded for this plugin")
	}
	previous := dev.original
	forget := func() error { return m.saveDevelopmentLocked(id, nil) }
	swap := previous != nil && dev.Available()
	if !swap {
		if previous == nil {
			if err := m.inUseLocked(id); err != nil {
				m.mu.Unlock()
				return false, err
			}
		}
		if err := m.forgetGrantsLocked(id); err != nil {
			m.mu.Unlock()
			return false, err
		}
		if err := forget(); err != nil {
			m.mu.Unlock()
			return false, err
		}
	}
	m.mu.Unlock()
	if swap {
		if err := m.hotReload(id, ReloadManifest, previous, forget, nil); err != nil {
			return false, err
		}
	} else {
		stopErr := m.stopPlugin(id)
		m.mu.Lock()
		if previous == nil {
			delete(m.plugins, id)
		} else {
			restored := m.managed(previous.Manifest, previous.Root, previous.IsExternal)
			restored.hosts = maps.Clone(dev.hosts)
			restored.Origin, restored.linkPath = previous.Origin, previous.linkPath
			m.plugins[id] = restored
		}
		m.mu.Unlock()
		if previous != nil {
			stopErr = errors.Join(stopErr, m.activate(id, false))
		}
		if stopErr != nil {
			return previous != nil, stopErr
		}
	}
	m.Record(DiagRecord{PluginID: id, Instance: "host", Source: "lifecycle", Msg: "Development folder unloaded"})
	return previous != nil, nil
}
