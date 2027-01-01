package plugin

import (
	"encoding/json"
	"errors"
	"maps"
	"os"
	"path/filepath"
)

// InstallOrigin records how a plugin was installed so the UI can distinguish
// locally imported packages and linked development folders from store installs.
type InstallOrigin string

const (
	OriginStore   InstallOrigin = "store"
	OriginLocal   InstallOrigin = "local"
	OriginDev     InstallOrigin = "dev"
	OriginBuiltin InstallOrigin = "builtin"
)

// EffectiveOrigin returns the normalized install origin for this plugin.
func (p *ManagedPlugin) EffectiveOrigin() InstallOrigin {
	if p == nil {
		return ""
	}
	if p.Builtin {
		return OriginBuiltin
	}
	if p.Development || p.IsExternal {
		return OriginDev
	}
	if p.Origin == OriginLocal || p.Origin == OriginStore || p.Origin == OriginDev || p.Origin == OriginBuiltin {
		return p.Origin
	}
	return OriginStore
}

func (m *Manager) loadOrigins() error {
	m.origins = make(map[string]InstallOrigin)
	data, err := os.ReadFile(filepath.Join(m.dir, ".origins.json"))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if err := json.Unmarshal(data, &m.origins); err != nil {
		return err
	}
	if m.origins == nil {
		m.origins = make(map[string]InstallOrigin)
	}
	return nil
}

func (m *Manager) saveOriginsLocked() error {
	if m.SafeMode || m.dir == "" {
		return nil
	}
	b, err := json.Marshal(m.origins)
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(m.dir, ".origins-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err := f.Write(b); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(f.Name(), filepath.Join(m.dir, ".origins.json"))
}

// SetInstallOrigin records and persists the install origin (e.g., OriginLocal or OriginStore)
// for an installed plugin identifier.
func (m *Manager) SetInstallOrigin(id string, origin InstallOrigin) error {
	if m == nil || id == "" {
		return nil
	}
	m.activationMu.Lock()
	defer m.activationMu.Unlock()
	return m.setInstallOrigin(id, origin)
}

// setInstallOrigin requires activationMu, including when committing a plan.
func (m *Manager) setInstallOrigin(id string, origin InstallOrigin) error {
	m.mu.Lock()
	p := m.plugins[id]
	changed := p != nil && p.EffectiveOrigin() != origin
	err := m.setInstallOriginLocked(id, origin, changed)
	m.mu.Unlock()
	if err != nil || !changed {
		return err
	}
	m.releaseOptionalSubscriptions(id, "")
	return m.refreshOptionalContributions(id)
}

func (m *Manager) setInstallOriginLocked(id string, origin InstallOrigin, changed bool) error {
	if m.closed {
		return errors.New("manager closed")
	}
	if m.origins == nil {
		m.origins = make(map[string]InstallOrigin)
	}
	if changed {
		if err := m.forgetGrantsLocked(id); err != nil {
			return err
		}
	}
	prev := maps.Clone(m.origins)
	if origin == "" {
		delete(m.origins, id)
	} else {
		m.origins[id] = origin
	}
	if err := m.saveOriginsLocked(); err != nil {
		m.origins = prev
		return err
	}
	if p := m.plugins[id]; p != nil && !p.Builtin && !p.Development && !p.IsExternal {
		p.Origin = origin
	}
	return nil
}
