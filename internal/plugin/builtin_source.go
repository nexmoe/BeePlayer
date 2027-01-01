package plugin

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"

	"github.com/nexmoe/BeePlayer/internal/vfs"
)

const StudioID = "io.beeplayer.studio"

func (p *ManagedPlugin) CanToggle() bool {
	return !p.Builtin || p.Manifest.Identifier == StudioID
}

// OpenNativeSource constructs a native VFS provider without exposing credentials to a script.
type OpenNativeSource func(context.Context, string, vfs.SourceConfig, vfs.SourceCredentials) (vfs.Provider, error)

// NativeSource contributes a host-backed source type. Installable adapters require a plugin package.
type NativeSource struct {
	Kind        vfs.SourceKind
	Manifest    Manifest
	Open        OpenNativeSource
	Installable bool
}

func (m *Manager) registerNativeSources(sources []NativeSource) error {
	m.nativeSources = make(map[vfs.SourceKind]NativeSource, len(sources))
	if err := m.loadBuiltinPreferences(); err != nil {
		return err
	}
	seen := make(map[string]bool, len(sources))
	for _, source := range sources {
		id := source.Manifest.Identifier
		if source.Kind == "" || source.Kind == vfs.SourcePlugin || source.Open == nil ||
			!identifierPattern.MatchString(id) || id == StudioID || seen[id] || m.nativeSources[source.Kind].Open != nil {
			return fmt.Errorf("invalid or duplicate native source plugin %q", id)
		}
		seen[id] = true
		m.nativeSources[source.Kind] = source
		m.nativeSourceOrder = append(m.nativeSourceOrder, source.Kind)
		if source.Installable {
			continue
		}
		p := m.managed(source.Manifest, "", false)
		p.Builtin = true
		// Source adapters are part of the app. Ignore state written by older
		// releases that allowed their removal.
		p.Enabled, p.State = true, StateActive
		m.plugins[id] = p
		m.builtinIDs = append(m.builtinIDs, id)
	}
	if m.opts.IncludeStudio {
		studio := m.managed(Manifest{
			Identifier: StudioID,
			Category:   string(CategoryPlayback),
			Name:       "$t:review.mode.studio", Description: "$t:settings.plugin.builtinStudioDescription",
			Author: Author{Name: "BeePlayer"},
		}, "", false)
		studio.Builtin = true
		studio.setBuiltinState(m.builtinPrefs[StudioID].Enabled)
		m.plugins[StudioID] = studio
		m.builtinIDs = append(m.builtinIDs, StudioID)
	}
	return nil
}

func (m *Manager) NativeSource(kind vfs.SourceKind) (NativeSource, bool) {
	if m == nil {
		return NativeSource{}, false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	source := m.nativeSources[kind]
	return source, m.activeLocked(source.Manifest.Identifier)
}

func (m *Manager) InstallableSource(kind vfs.SourceKind) bool {
	return m != nil && m.nativeSources[kind].Installable
}

func (m *Manager) NativeSourceKinds() []vfs.SourceKind {
	if m == nil {
		return nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	var kinds []vfs.SourceKind
	for _, kind := range m.nativeSourceOrder {
		if m.activeLocked(m.nativeSources[kind].Manifest.Identifier) {
			kinds = append(kinds, kind)
		}
	}
	return kinds
}

type builtinPreference struct {
	Installed bool `json:"installed"`
	Enabled   bool `json:"enabled"`
	Migrated  bool `json:"migrated,omitempty"`
}

// BuiltinPlugins returns only the plugins that are part of the app.
func (m *Manager) BuiltinPlugins() []*ManagedPlugin {
	if m == nil {
		return nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []*ManagedPlugin
	for _, id := range m.builtinIDs {
		out = append(out, m.plugins[id].snapshot())
	}
	return out
}

func (m *Manager) setBuiltinEnabled(id string, enabled bool) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	p := m.plugins[id]
	if p == nil || !p.Builtin {
		return false, nil
	}
	if !p.CanToggle() {
		return true, errors.New("built-in source plugins are always available")
	}
	if m.closed {
		return true, errors.New("manager closed")
	}
	if p.Enabled == enabled {
		return true, nil
	}
	if err := m.saveBuiltinPreferenceLocked(id, builtinPreference{Installed: true, Enabled: enabled}); err != nil {
		return true, err
	}
	p.setBuiltinState(enabled)
	return true, nil
}

func (m *Manager) BuiltinEnabled(id string) bool {
	if m == nil {
		return false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	p := m.plugins[id]
	return !m.closed && p != nil && p.Builtin && p.Enabled
}

func (p *ManagedPlugin) setBuiltinState(enabled bool) {
	p.Enabled = enabled
	p.State = StateDisabled
	if enabled {
		p.State = StateActive
	}
}

func (m *Manager) loadBuiltinPreferences() error {
	m.builtinPrefs = make(map[string]builtinPreference)
	data, err := os.ReadFile(filepath.Join(m.dir, ".builtins.json"))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if err := json.Unmarshal(data, &m.builtinPrefs); err != nil {
		return err
	}
	if m.builtinPrefs == nil {
		m.builtinPrefs = make(map[string]builtinPreference)
	}
	return nil
}

func (m *Manager) saveBuiltinPreferenceLocked(id string, state builtinPreference) error {
	next := maps.Clone(m.builtinPrefs)
	next[id] = state
	data, err := json.Marshal(next)
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(m.dir, ".builtins-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(data)
	if err = errors.Join(err, f.Close()); err != nil {
		return err
	}
	if err := os.Rename(f.Name(), filepath.Join(m.dir, ".builtins.json")); err != nil {
		return err
	}
	m.builtinPrefs = next
	return nil
}
