package plugin

import (
	"fmt"
	"maps"
	"slices"
	"strings"
)

// HostProfile takes a snapshot. A host-provided extension inventory may
// consult the manager, so never invoke it under the registry mutex.
func (m *Manager) HostProfile() HostProfile {
	m.mu.Lock()
	opts := m.opts
	m.mu.Unlock()
	h := RuntimeProfile(opts)
	m.mu.Lock()
	defer m.mu.Unlock()
	if h.Extensions == nil {
		h.ExtensionsIncomplete = true
		h.Extensions = make(map[string]string)
	}
	h.NativeSources = []string{}
	for _, source := range m.nativeSources {
		if source.Installable && source.Open != nil {
			h.NativeSources = append(h.NativeSources, source.Manifest.Identifier)
		}
	}
	slices.Sort(h.NativeSources)
	for id, p := range m.plugins {
		h.Extensions[id] = p.Manifest.Version
	}
	return h
}

func (m *Manager) CheckCompatibility(v Manifest) CompatibilityReport {
	return m.CheckCompatibilityWith(v, nil)
}

// CheckCompatibilityWith checks the graph as it would look after installing
// the planned set without starting any scripts.
func (m *Manager) CheckCompatibilityWith(v Manifest, planned map[string]Manifest) CompatibilityReport {
	h := m.HostProfile()
	m.mu.Lock()
	defer m.mu.Unlock()
	_, r := m.planLocked(v, h, planned, true)
	return r
}

const ERR_PLUGIN_DOWNGRADE = "ERR_PLUGIN_DOWNGRADE"

var ErrDowngrade = CompatibilityError(ERR_PLUGIN_DOWNGRADE + ": installed plugin version is newer")

func (m *Manager) downgradeBlock(id, version string) (CompatibilityReport, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if p := m.plugins[id]; p != nil && IsNewerVersion(p.Manifest.Version, version) {
		return CompatibilityReport{Status: "blocked", Issues: []CompatibilityIssue{
			{Code: ERR_PLUGIN_DOWNGRADE, Required: p.Manifest.Version, Actual: version},
		}}, true
	}
	return CompatibilityReport{}, false
}

// CheckInstallCompatibility checks whether a package can replace the installed version.
func (m *Manager) CheckInstallCompatibility(v Manifest) CompatibilityReport {
	if report, blocked := m.downgradeBlock(v.Identifier, v.Version); blocked {
		return report
	}
	return m.CheckCompatibility(v)
}

func (m *Manager) checkCompatibilityLocked(v Manifest, h HostProfile, reverse bool) CompatibilityReport {
	_, r := m.planLocked(v, h, nil, reverse)
	return r
}

// CompatibilityError reports that a plugin's requirements are not met on this host.
type CompatibilityError string

func (e CompatibilityError) Error() string { return string(e) }

func (r CompatibilityReport) activationError() error {
	if r.Status == "compatible" || r.Status == "degraded" {
		return nil
	}
	for _, issue := range r.Issues {
		if strings.HasPrefix(issue.Code, "WARN_") {
			continue
		}
		switch issue.Code {
		case ERR_PLUGIN_DOWNGRADE:
			return ErrDowngrade
		case ERR_HOST_TOO_OLD:
			return CompatibilityError(fmt.Sprintf("%s: requires BeePlayer %s or newer", issue.Code, issue.Required))
		case "ERR_DEPENDENCY_CYCLE":
			return CompatibilityError(fmt.Sprintf("%s: %s: %s", ERR_MANIFEST_INVALID, issue.Code, issue.Path))
		}
		return CompatibilityError(fmt.Sprintf("%s: %s %s %s", issue.Code, issue.Path, issue.Required, issue.Capability))
	}
	return CompatibilityError("plugin compatibility: " + r.Status)
}

// planLocked both validates a change and builds a deterministic startup
// order. Visit sibling edges even if one fails, so a preview can list all
// missing dependencies together.
func (m *Manager) planLocked(v Manifest, h HostProfile, planned map[string]Manifest, reverse bool) ([]string, CompatibilityReport) {
	h.Extensions = maps.Clone(h.Extensions)
	if h.Extensions == nil {
		h.ExtensionsIncomplete = true
		h.Extensions = make(map[string]string)
	}
	for id, item := range planned {
		h.Extensions[id] = item.Version
	}
	h.Extensions[v.Identifier] = v.Version
	resolve := func(id string) (Manifest, bool) {
		if id == v.Identifier {
			return v, true
		}
		if candidate, ok := planned[id]; ok && candidate.Identifier == id {
			return candidate, true
		}
		if p := m.plugins[id]; p != nil {
			return p.Manifest, true
		}
		return Manifest{}, false
	}
	var order []string
	seen := map[string]uint8{}
	report := CompatibilityReport{Status: "compatible", Issues: []CompatibilityIssue{}}
	block := func(code, path, required, actual string) {
		report.add("blocked", CompatibilityIssue{Code: code, Path: path, Required: required, Actual: actual, Action: "viewDependencies"})
	}
	var visit func(Manifest, string)
	visit = func(candidate Manifest, path string) {
		id := candidate.Identifier
		switch seen[id] {
		case 1:
			block("ERR_DEPENDENCY_CYCLE", path, id, "")
			return
		case 2:
			return
		}
		seen[id] = 1
		defer func() { seen[id] = 2; order = append(order, id) }()
		if p := m.plugins[id]; p != nil && p.nativeBuiltin() && id != v.Identifier {
			return
		}
		if p := m.plugins[id]; p != nil && p.withdrawn && (!reverse || id != v.Identifier) {
			block("ERR_RELEASE_WITHDRAWN", path, id, p.Manifest.Version)
			return
		}
		r := Evaluate(candidate, h)
		for _, issue := range r.Issues {
			if id != v.Identifier {
				issue.Path = path + "." + issue.Path
			}
			report.add(r.Status, issue)
		}
		if candidate.BeePlayerAPIVersion != BeePlayerAPIVersionV2 {
			return
		}
		if _, err := registerStatic(nil, candidate); err != nil {
			code, _, _ := strings.Cut(err.Error(), ":")
			block(code, path+".contributes", "", "")
		}
		for _, dep := range slices.Sorted(maps.Keys(candidate.Dependencies)) {
			next := path + " → " + dep
			d, ok := resolve(dep)
			if !ok {
				block("ERR_DEPENDENCY_MISSING", next, dep, "")
				continue
			}
			if want := candidate.Dependencies[dep]; !versionMatches(d.Version, want) {
				block("ERR_DEPENDENCY_VERSION", next+" "+want, dep, d.Version)
			}
			visit(d, next)
		}
	}
	visit(v, v.Identifier)
	if reverse {
		for _, id := range slices.Sorted(maps.Keys(m.plugins)) {
			if id == v.Identifier || !m.plugins[id].Available() {
				continue
			}
			dependent, _ := resolve(id)
			if want, ok := dependent.Dependencies[v.Identifier]; ok && !versionMatches(v.Version, want) {
				block("ERR_DEPENDENT_IN_USE", id+" → "+v.Identifier+" "+want, id, v.Version)
			}
			for _, ext := range dependent.RequiredExtensions {
				if ext.ID == v.Identifier && !ext.Optional && ext.Version != "" && !versionMatches(v.Version, ext.Version) && versionMatches(dependent.MinBeePlayerVersion, ">="+CapabilityHostVersion) {
					block("ERR_DEPENDENT_IN_USE", id+" → "+v.Identifier+" "+ext.Version, id, v.Version)
				}
			}
		}
	}
	return order, report
}

func (m *Manager) inUseLocked(id string) error {
	for _, key := range slices.Sorted(maps.Keys(m.plugins)) {
		p := m.plugins[key]
		if id == key || !p.Available() {
			continue
		}
		if _, ok := p.Manifest.Dependencies[id]; ok {
			return fmt.Errorf("ERR_DEPENDENT_IN_USE: %s requires %s", key, id)
		}
		if versionMatches(p.Manifest.MinBeePlayerVersion, ">="+CapabilityHostVersion) {
			for _, ext := range p.Manifest.RequiredExtensions {
				if ext.ID == id && !ext.Optional {
					return fmt.Errorf("ERR_DEPENDENT_IN_USE: %s requires %s", key, id)
				}
			}
		}
	}
	return nil
}

func (p *ManagedPlugin) activeManifest() Manifest {
	if p.effective != nil {
		return *p.effective
	}
	return p.Manifest
}

// Re-evaluate only dependency-related blocks after a repair. Never retry an
// unrelated script crash after a runtime failure.
func (m *Manager) recheckBlocked(changed string) {
	h := m.HostProfile()
	m.mu.Lock()
	var resume []string
	for id, p := range m.plugins {
		if id == changed || p.nativeBuiltin() || p.Available() {
			continue
		}
		_, requires := p.Manifest.Dependencies[changed]
		if !requires && !slices.ContainsFunc(p.Manifest.RequiredExtensions, func(ext RequiredExtension) bool { return ext.ID == changed }) && !slices.ContainsFunc(p.Compatibility.Issues, func(issue CompatibilityIssue) bool {
			return issue.Required == changed || strings.Contains(issue.Path, " → "+changed)
		}) {
			continue
		}
		blocked := p.Compatibility.Status == "blocked" || p.Compatibility.Status == "unknown"
		p.Compatibility = m.checkCompatibilityLocked(p.Manifest, h, false)
		if blocked && p.Compatibility.activationError() == nil {
			resume = append(resume, id)
		}
	}
	m.mu.Unlock()
	slices.Sort(resume)
	for _, id := range resume {
		if err := m.activate(id, false); err != nil {
			m.report(id, "lifecycle", err)
		}
	}
}
