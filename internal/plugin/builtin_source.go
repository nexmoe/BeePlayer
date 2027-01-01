package plugin

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"

	"github.com/nexmoe/BeePlayer/internal/extman"
	"github.com/nexmoe/BeePlayer/internal/platform"
	"github.com/nexmoe/BeePlayer/internal/vfs"
)

const StudioID = "io.beeplayer.studio"

func (p *ManagedPlugin) CanToggle() bool {
	return !p.Builtin || p.OnDemand || p.Manifest.Identifier == StudioID
}

// OpenBuiltinSource constructs a native VFS provider without exposing credentials to a script.
type OpenBuiltinSource func(context.Context, string, vfs.SourceConfig, vfs.SourceCredentials) (vfs.Provider, error)

// BuiltinSource contributes a source type from the application binary.
type BuiltinSource struct {
	Kind     vfs.SourceKind
	Manifest Manifest
	Open     OpenBuiltinSource
}

func (m *Manager) registerBuiltinSources(sources []BuiltinSource) error {
	m.builtinSources = make(map[vfs.SourceKind]BuiltinSource, len(sources))
	if err := m.loadBuiltinPreferences(); err != nil {
		return err
	}
	for _, source := range sources {
		id := source.Manifest.Identifier
		if source.Kind == "" || source.Kind == vfs.SourcePlugin || source.Open == nil ||
			!identifierPattern.MatchString(id) || id == StudioID || m.plugins[id] != nil || m.builtinSources[source.Kind].Open != nil {
			return fmt.Errorf("invalid or duplicate built-in source plugin %q", id)
		}
		p := m.managed(source.Manifest, "", false)
		p.Builtin = true
		// Source adapters are part of the app. Ignore state written by older
		// releases that allowed their removal.
		m.applyBuiltinState(p, builtinPreference{Installed: true, Enabled: true})
		m.plugins[id] = p
		m.builtinSources[source.Kind] = source
		m.builtinOrder = append(m.builtinOrder, source.Kind)
		m.builtinIDs = append(m.builtinIDs, id)
	}
	for _, manifest := range builtinExtensionManifests() {
		p := m.managed(manifest, "", false)
		p.Builtin, p.OnDemand = true, true
		m.plugins[manifest.Identifier] = p
		m.builtinIDs = append(m.builtinIDs, manifest.Identifier)
	}
	if m.opts.IncludeStudio {
		studio := m.managed(Manifest{
			Identifier: StudioID,
			Name:       "$t:review.mode.studio", Description: "$t:settings.plugin.builtinStudioDescription",
			Author: Author{Name: "BeePlayer"},
		}, "", false)
		studio.Builtin = true
		m.applyBuiltinState(studio, builtinPreference{Installed: true, Enabled: m.builtinPrefs[StudioID].Enabled})
		m.plugins[StudioID] = studio
		m.builtinIDs = append(m.builtinIDs, StudioID)
	}
	return nil
}

func (m *Manager) BuiltinSource(kind vfs.SourceKind) (BuiltinSource, bool) {
	if m == nil {
		return BuiltinSource{}, false
	}
	source, ok := m.builtinSources[kind]
	return source, ok && m.BuiltinEnabled(source.Manifest.Identifier)
}

func (m *Manager) BuiltinSourceKinds() []vfs.SourceKind {
	if m == nil {
		return nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	var kinds []vfs.SourceKind
	for _, kind := range m.builtinOrder {
		if p := m.plugins[m.builtinSources[kind].Manifest.Identifier]; p.Enabled && !m.closed {
			kinds = append(kinds, kind)
		}
	}
	return kinds
}

type builtinPreference struct {
	Installed bool `json:"installed"`
	Enabled   bool `json:"enabled"`
}

// BuiltinPlugins returns the catalog, including plugins the user has uninstalled.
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
	if m.closed || !p.Installed {
		return true, errors.New("plugin is not installed")
	}
	return true, m.setBuiltinPreferenceLocked(p, builtinPreference{Installed: true, Enabled: enabled})
}

// SyncBuiltinPackage reflects the installed package managed by the extension downloader.
// An empty version means the package is absent. Installation and ABI checks remain with ExtMan.
func (m *Manager) SyncBuiltinPackage(id, version string) {
	if m == nil {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	p := m.plugins[id]
	if m.closed || p == nil || !p.OnDemand {
		return
	}
	p.Manifest.Version = version
	enabled := version != ""
	if pref, ok := m.builtinPrefs[id]; ok {
		enabled = enabled && pref.Enabled
	}
	m.applyBuiltinState(p, builtinPreference{Installed: version != "", Enabled: enabled})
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

func (m *Manager) applyBuiltinState(p *ManagedPlugin, state builtinPreference) {
	p.Installed, p.Enabled = state.Installed, state.Installed && state.Enabled
	switch {
	case p.Enabled:
		p.State = StateActive
	case p.Installed:
		p.State = StateDisabled
	default:
		p.State = StateDiscovered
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

func (m *Manager) setBuiltinPreferenceLocked(p *ManagedPlugin, state builtinPreference) error {
	if p.Installed == state.Installed && p.Enabled == state.Enabled {
		return nil
	}
	next := maps.Clone(m.builtinPrefs)
	next[p.Manifest.Identifier] = state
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
	m.applyBuiltinState(p, state)
	return nil
}

func builtinExtensionManifests() []Manifest {
	if platform.IsMobile() {
		return nil
	}
	return []Manifest{
		{Identifier: extman.YTDLP, Name: "$t:settings.plugin.ext.ytdlp.name", Description: "$t:settings.plugin.ext.ytdlp.desc", Author: Author{Name: "BeePlayer"}},
		{Identifier: extman.HDRScopes, Name: "$t:settings.plugin.ext.hdrScopes.name", Description: "$t:settings.plugin.ext.hdrScopes.desc", Author: Author{Name: "BeePlayer"}},
	}
}
