package plugin

import "maps"

// ProfilePlugin is the dependency information needed for offline checks.
// Never export plugin configuration, paths, domain lists or consent records.
type ProfilePlugin struct {
	Version      string                 `json:"version"`
	API          int                    `json:"beeplayerApiVersion"`
	Builtin      bool                   `json:"builtin,omitempty"`
	State        PluginState            `json:"state,omitempty"`
	Minimum      string                 `json:"minBeePlayerVersion,omitempty"`
	Dependencies map[string]string      `json:"dependencies,omitempty"`
	Extensions   []RequiredExtension    `json:"requiredExtensions,omitempty"`
	Requirements CapabilityRequirements `json:"hostCapabilities,omitzero"`
}

func (m *Manager) TargetProfile() HostProfile {
	h := m.HostProfile()
	m.mu.Lock()
	defer m.mu.Unlock()
	h.Plugins = make(map[string]ProfilePlugin, len(m.plugins))
	for id, p := range m.plugins {
		v := p.Manifest
		h.Plugins[id] = ProfilePlugin{Version: v.Version, API: v.BeePlayerAPIVersion, Builtin: p.Builtin, State: p.State,
			Minimum: v.MinBeePlayerVersion, Dependencies: maps.Clone(v.Dependencies), Extensions: v.RequiredExtensions, Requirements: v.HostCapabilities}
	}
	return h
}

// EvaluateTarget uses the same graph walk as an installation. A profile
// without a registry can verify stand-alone packages but no dependencies.
func EvaluateTarget(v Manifest, h HostProfile) CompatibilityReport {
	if h.Plugins == nil {
		report := Evaluate(v, h)
		if len(v.Dependencies) > 0 {
			report.add("unknown", CompatibilityIssue{Code: "DEPENDENCIES_UNKNOWN", Path: "dependencies", Action: "checkHost"})
		}
		return report
	}
	registry := Manager{plugins: make(map[string]*ManagedPlugin, len(h.Plugins))}
	for id, p := range h.Plugins {
		state := p.State
		if state == "" {
			// Older host snapshots only described install and enable flags.
			state = StateActive
		}
		registry.plugins[id] = &ManagedPlugin{Builtin: p.Builtin, State: state, Manifest: Manifest{
			Identifier: id, Version: p.Version, BeePlayerAPIVersion: p.API, MinBeePlayerVersion: p.Minimum, Dependencies: p.Dependencies,
			RequiredExtensions: p.Extensions, HostCapabilities: p.Requirements,
		}}
	}
	_, r := registry.planLocked(v, h, nil, true)
	return r
}
