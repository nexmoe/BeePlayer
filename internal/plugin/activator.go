package plugin

import (
	"errors"
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strings"
)

type PluginState string

const (
	StateDiscovered PluginState = "discovered"
	StateDisabled   PluginState = "disabled"
	StateReadyLazy  PluginState = "readyLazy"
	StateActivating PluginState = "activating"
	StateActive     PluginState = "active"
	StateReloading  PluginState = "reloading"
	StateFaulted    PluginState = "faulted"
)

func (m *Manager) managed(manifest Manifest, root string, external bool) *ManagedPlugin {
	return &ManagedPlugin{Manifest: manifest, Root: root, localizer: bundleLocalizer(manifest.I18n, root), icon: folderPluginIcon(root, manifest.Icon), IsExternal: external, State: StateDiscovered, hub: &MessageHub{}, players: map[string]*PluginInstance{}, hosts: map[string]PlayerHost{}, starting: map[string]uint64{}}
}

func (p *ManagedPlugin) snapshot() *ManagedPlugin {
	return &ManagedPlugin{Manifest: p.Manifest, Root: p.Root, localizer: p.localizer, icon: p.icon, IsExternal: p.IsExternal, Builtin: p.Builtin, Development: p.Development, Origin: p.Origin, Enabled: p.Enabled, State: p.State}
}

func (m *Manager) dataPath(v Manifest, base string) string {
	if v.BeePlayerAPIVersion != BeePlayerAPIVersionV2 || base == "" {
		base = filepath.Join(m.dir, ".data")
	}
	return filepath.Join(base, v.Identifier)
}

// State returns the current lifecycle state or the empty string for an unknown ID.
func (m *Manager) State(id string) PluginState {
	m.mu.Lock()
	defer m.mu.Unlock()
	if p := m.plugins[id]; p != nil {
		return p.State
	}
	return ""
}

// Active reports whether a plugin currently provides its host-backed capabilities.
func (m *Manager) Active(id string) bool {
	if m == nil {
		return false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.activeLocked(id)
}

func (m *Manager) activeLocked(id string) bool {
	p := m.plugins[id]
	return !m.closed && p != nil && p.Enabled && (p.Builtin || !m.SafeMode) && (p.State == StateActive || p.State == StateReloading)
}

// StateHub returns the shared store for the current generation. Hosts should
// rebind subscriptions when their surfaces are recreated on reload.
func (m *Manager) StateHub(id string) *StateHub {
	m.mu.Lock()
	defer m.mu.Unlock()
	if p := m.plugins[id]; p != nil && p.Enabled {
		return p.stateHub
	}
	return nil
}

// StaticContributions exposes the enabled manifest even before activation.
// Callers must treat the returned manifest data as read-only.
func (m *Manager) StaticContributions(id string) (Contributes, *SettingsSchema, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if p := m.plugins[id]; p != nil && p.Enabled && p.Manifest.BeePlayerAPIVersion == BeePlayerAPIVersionV2 {
		return p.Manifest.Contributes, p.Manifest.SettingsSchema, true
	}
	return Contributes{}, nil, false
}

func registerStatic(host StaticHost, v Manifest) (func(), error) {
	c := v.Contributes
	check := func(p string) error {
		if !v.HasPermission(p) {
			return fmt.Errorf("%s: static contribution requires %s", ERR_PERMISSION_MISSING, p)
		}
		return nil
	}
	for _, item := range c.SlotMutations {
		if protectedSlot(item.Slot + item.SlotID + item.TargetAnchor + item.Anchor) {
			return nil, fmt.Errorf("%s: %s", ERR_SLOT_PROTECTED, item.ID)
		}
		perm := PermissionUISlots
		switch item.Kind {
		case "hide", "replace", "reorder":
			perm = PermissionUIModify
		case "insert", "augment", "":
		default:
			return nil, fmt.Errorf("%s: invalid mutation %s", ERR_MANIFEST_INVALID, item.Kind)
		}
		if e := check(perm); e != nil {
			return nil, e
		}
	}
	for perm, n := range map[string]int{
		PermissionUISlots:  len(c.WelcomeNav) + len(c.WelcomeHomeSections) + len(c.MainSidebarTabs) + len(c.OSCControls) + len(c.SettingsPages),
		PermissionCommands: len(c.Commands), PermissionThemeOverride: len(c.Themes), PermissionAgentExtend: len(c.AgentSkills),
	} {
		if n > 0 {
			if e := check(perm); e != nil {
				return nil, e
			}
		}
	}
	if host == nil {
		return nil, nil
	}
	return host.RegisterStatic(v)
}

func (v Manifest) globalScript() string {
	if v.backendOnly() || v.BeePlayerAPIVersion == BeePlayerAPIVersionV2 && v.GlobalEntry == "" {
		return v.Entry
	}
	return v.GlobalEntry
}

func (v Manifest) events() []string {
	if v.BeePlayerAPIVersion != BeePlayerAPIVersionV2 {
		return nil
	}
	if len(v.ActivationEvents) > 0 {
		return v.ActivationEvents
	}
	var out []string
	c := v.Contributes
	if len(c.WelcomeNav)+len(c.WelcomeHomeSections) > 0 {
		out = append(out, "onWelcomeOpen")
	}
	for _, nav := range c.WelcomeNav {
		if nav.Route != "" {
			out = append(out, "onRoute:"+nav.Route)
		}
	}
	if len(c.MainSidebarTabs)+len(c.OSCControls) > 0 {
		out = append(out, "onPlayerOpen")
	}
	for _, cmd := range c.Commands {
		out = append(out, "onCommand:"+cmd.ID)
	}
	for _, s := range c.SlotMutations {
		slot := s.Slot
		if slot == "" {
			slot = s.SlotID
		}
		out = append(out, "onSlot:"+slot)
	}
	if len(c.SettingsPages) > 0 || v.SettingsSchema != nil {
		out = append(out, "onSettingsOpen")
	}
	return out
}

func (v Manifest) lazy() bool {
	events := v.events()
	return len(events) > 0 && !slices.Contains(events, "onStartup") && !slices.Contains(events, "onStartupFinished")
}

func (v Manifest) matches(event string) bool {
	for _, pattern := range v.events() {
		if pattern == event || strings.HasSuffix(pattern, "*") && strings.HasPrefix(event, strings.TrimSuffix(pattern, "*")) {
			return true
		}
	}
	return false
}

// orderLocked validates the complete graph before any JS or registration.
// A replacement manifest participates in cycle checks during cold reload.
func (m *Manager) orderLocked(id string, replacement *Manifest) ([]string, error) {
	var out []string
	seen := map[string]uint8{}
	var visit func(string) error
	visit = func(key string) error {
		switch seen[key] {
		case 1:
			return fmt.Errorf("%s: dependency cycle at %s", ERR_MANIFEST_INVALID, key)
		case 2:
			return nil
		}
		p := m.plugins[key]
		if p == nil {
			return fmt.Errorf("%s: missing dependency %s", ERR_MANIFEST_INVALID, key)
		}
		v := p.Manifest
		if key == id && replacement != nil {
			v = *replacement
		}
		seen[key] = 1
		if v.BeePlayerAPIVersion == BeePlayerAPIVersionV2 {
			if v.MinBeePlayerVersion != "" && !versionMatches(m.opts.BeePlayerVersion, ">="+v.MinBeePlayerVersion) {
				return fmt.Errorf("%s: %s requires BeePlayer %s or newer", ERR_MANIFEST_INVALID, key, v.MinBeePlayerVersion)
			}
			for _, dep := range slices.Sorted(maps.Keys(v.Dependencies)) {
				if err := visit(dep); err != nil {
					return err
				}
				if !versionMatches(m.plugins[dep].Manifest.Version, v.Dependencies[dep]) {
					return fmt.Errorf("%s: %s needs %s %s", ERR_MANIFEST_INVALID, key, dep, v.Dependencies[dep])
				}
			}
		}
		seen[key] = 2
		out = append(out, key)
		return nil
	}
	err := visit(id)
	return out, err
}

func (m *Manager) IngestWebViewLog(pluginID, instance string, r DiagRecord) {
	m.mu.Lock()
	if p := m.plugins[pluginID]; p != nil {
		r.PluginVersion = p.Manifest.Version
	}
	m.mu.Unlock()
	m.DiagLog.IngestWebViewLog(pluginID, instance, r)
}

func (m *Manager) report(id, source string, err error) {
	code, _, _ := strings.Cut(err.Error(), ":")
	if Hint(code) == "" {
		code = ""
	}
	m.Record(DiagRecord{PluginID: id, Source: source, Instance: "host", Level: "error", Code: code, Msg: err.Error()})
}

func (m *Manager) Enable(id string) error {
	if builtin, err := m.setBuiltinEnabled(id, true); builtin {
		return err
	}
	m.activationMu.Lock()
	defer m.activationMu.Unlock()
	return m.activate(id, false, true)
}

func (m *Manager) activate(id string, trigger, persist bool) error {
	m.mu.Lock()
	p := m.plugins[id]
	if m.closed || p == nil {
		m.mu.Unlock()
		return errors.New("plugin unavailable")
	}
	if p.Builtin {
		m.mu.Unlock()
		return nil
	}
	if m.SafeMode {
		p.State = StateDisabled
		m.mu.Unlock()
		return nil
	}
	if trigger && (!p.Enabled || p.State != StateReadyLazy) || !trigger && p.Enabled {
		m.mu.Unlock()
		return nil
	}
	order, err := m.orderLocked(id, nil)
	if err != nil {
		p.State = StateFaulted
	}
	lazy := !trigger && !p.Development && p.Manifest.lazy()
	m.mu.Unlock()
	if err != nil {
		m.report(id, "lifecycle", err)
		return err
	}
	if lazy {
		return m.startOne(id, false, persist)
	}
	for _, key := range order {
		if e := m.startOne(key, true, persist); e != nil {
			return e
		}
	}
	return nil
}

// ActivateOnDemand starts a single enabled lazy plugin and its dependencies.
func (m *Manager) ActivateOnDemand(id string) error {
	m.activationMu.Lock()
	defer m.activationMu.Unlock()
	return m.activate(id, true, true)
}

// HasPendingActivation reads the current lazy registrations without joining a
// lifecycle operation. It can be used by a UI that schedules activation later.
func (m *Manager) HasPendingActivation(event string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, p := range m.plugins {
		if p.Enabled && p.State == StateReadyLazy && p.Manifest.matches(event) {
			return true
		}
	}
	return false
}

// TriggerActivation activates only matching lazy plugins and their required
// dependencies. Failures are isolated so other matches can still start.
func (m *Manager) TriggerActivation(event string) error {
	m.activationMu.Lock()
	defer m.activationMu.Unlock()
	m.mu.Lock()
	var ids []string
	for id, p := range m.plugins {
		if p.Enabled && p.State == StateReadyLazy && p.Manifest.matches(event) {
			ids = append(ids, id)
		}
	}
	m.mu.Unlock()
	slices.Sort(ids)
	var err error
	for _, id := range ids {
		err = errors.Join(err, m.activate(id, true, true))
	}
	return err
}
