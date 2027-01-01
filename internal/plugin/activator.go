package plugin

import (
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/nexmoe/BeePlayer/internal/plugin/skin"
)

type PluginState string

const (
	StateDiscovered PluginState = "discovered"
	StateSuspended  PluginState = "suspended"
	StateReadyLazy  PluginState = "readyLazy"
	StateActivating PluginState = "activating"
	StateActive     PluginState = "active"
	StateReloading  PluginState = "reloading"
	StateFaulted    PluginState = "faulted"
)

func (m *Manager) managed(manifest Manifest, root string, external bool) *ManagedPlugin {
	return &ManagedPlugin{Manifest: manifest, Root: root, localizer: bundleLocalizer(manifest.I18n, root), icon: folderPluginIcon(root, manifest.Icon), IsExternal: external, revision: NewTraceID(), State: StateDiscovered, hub: &MessageHub{}, players: map[string]*PluginInstance{}, hosts: map[string]PlayerHost{}, starting: map[string]uint64{}}
}

func (p *ManagedPlugin) snapshot() *ManagedPlugin {
	report := p.Compatibility
	if p.nativeBuiltin() {
		report = CompatibilityReport{Status: "compatible", Issues: []CompatibilityIssue{}}
	}
	report.Issues = slices.Clone(report.Issues)
	return &ManagedPlugin{Manifest: p.Manifest, Root: p.Root, localizer: p.localizer, icon: p.icon, assets: p.assets,
		IsExternal: p.IsExternal, Builtin: p.Builtin, Development: p.Development, Origin: p.Origin, provider: p.provider, linkPath: p.linkPath,
		Compatibility: report, State: p.State}
}

// Available reports whether the current generation accepts host operations.
func (p *ManagedPlugin) Available() bool {
	if p == nil {
		return false
	}
	switch p.State {
	case StateActivating, StateReadyLazy, StateActive, StateReloading:
		return true
	}
	return false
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
	return !m.closed && p != nil && (p.nativeBuiltin() || !m.SafeMode) && (p.State == StateActive || p.State == StateReloading)
}

// StateHub returns the shared store for the current generation. Hosts should
// rebind subscriptions when their surfaces are recreated on reload.
func (m *Manager) StateHub(id string) *StateHub {
	m.mu.Lock()
	defer m.mu.Unlock()
	if p := m.plugins[id]; p != nil && p.Available() {
		return p.stateHub
	}
	return nil
}

// StaticContributions exposes the installed manifest even before activation.
// Callers must treat the returned manifest data as read-only.
func (m *Manager) StaticContributions(id string) (Contributes, *SettingsSchema, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if p := m.plugins[id]; p != nil && p.Available() && p.Manifest.BeePlayerAPIVersion == BeePlayerAPIVersionV2 {
		v := p.activeManifest()
		return v.Contributes, v.SettingsSchema, true
	}
	return Contributes{}, nil, false
}

func registerStatic(host StaticHost, v Manifest) (func(), error) {
	c := v.Contributes
	check := func(p string) error {
		if !v.HasPermission(p) {
			return PermissionError(fmt.Sprintf("%s: static contribution requires %s", ERR_PERMISSION_MISSING, p))
		}
		return nil
	}
	for _, preset := range c.Themes {
		if preset.Layout != (skin.Layout{}) {
			if err := check(PermissionUIModify); err != nil {
				return nil, err
			}
		}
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
	if v.dormant {
		return true
	}
	events := v.events()
	return len(events) > 0 && !slices.Contains(events, "onStartup") && !slices.Contains(events, "onStartupFinished")
}

func (v Manifest) matches(event string) bool {
	if v.dormant {
		return false
	}
	for _, pattern := range v.events() {
		if pattern == event || strings.HasSuffix(pattern, "*") && strings.HasPrefix(event, strings.TrimSuffix(pattern, "*")) {
			return true
		}
	}
	return false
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
	msg := err.Error()
	if m.dir != "" {
		msg = strings.ReplaceAll(msg, m.dir, "<plugins>")
	}
	m.Record(DiagRecord{PluginID: id, Source: source, Instance: "host", Level: "error", Code: code, Msg: msg})
}

// PrepareInstalled retries preparation of an installed plugin and exposes its contributions.
func (m *Manager) PrepareInstalled(id string) error {
	m.activationMu.Lock()
	defer m.activationMu.Unlock()
	err := m.activate(id, false)
	if err == nil {
		m.recheckBlocked(id)
	}
	return err
}

func (m *Manager) activate(id string, trigger bool) error {
	h := m.HostProfile()
	m.mu.Lock()
	p := m.plugins[id]
	if m.closed || p == nil {
		m.mu.Unlock()
		return errors.New("plugin unavailable")
	}
	if p.provider != nil {
		m.mu.Unlock()
		return m.startProvider(p)
	}
	if p.nativeBuiltin() {
		m.mu.Unlock()
		return nil
	}
	if m.SafeMode {
		p.State = StateSuspended
		m.mu.Unlock()
		return nil
	}
	if trigger && p.Available() && p.State != StateReadyLazy || !trigger && p.Available() {
		m.mu.Unlock()
		return nil
	}
	order, report := m.planLocked(p.Manifest, h, nil, false)
	p.Compatibility = report
	err := report.activationError()
	if err != nil && !p.Available() {
		p.State = StateFaulted
	}
	effective := p.Manifest.EffectiveContributions(h, m.grantedPermissionsLocked(id))
	if trigger && effective.dormant {
		m.mu.Unlock()
		return nil
	}
	lazy := effective.dormant || !trigger && !p.Development && effective.lazy()
	m.mu.Unlock()
	if err != nil {
		m.report(id, "lifecycle", err)
		return m.settlePending(id, err)
	}
	if lazy {
		err = m.startOne(id, false, h)
		return m.settlePending(id, err)
	}
	for _, key := range order {
		err = m.activateOne(key, h)
		if err = m.settlePending(key, err); err != nil {
			if key != id {
				return m.settlePending(id, err)
			}
			return err
		}
	}
	return nil
}

// Persist that a script is about to run. A crash during entry execution
// must restore the previous bundle, unlike a still-waiting lazy install.
func (m *Manager) activateOne(id string, h HostProfile) error {
	if tx := m.pendingUpdate(id); tx != nil {
		if err := m.writeUpdate(tx, "activating"); err != nil {
			return err
		}
	}
	return m.startOne(id, true, h)
}

// ActivateOnDemand starts a single installed plugin and its dependencies.
func (m *Manager) ActivateOnDemand(id string) error {
	m.activationMu.Lock()
	defer m.activationMu.Unlock()
	return m.activate(id, true)
}

// HasPendingActivation reads the current lazy registrations without joining a
// lifecycle operation. It can be used by a UI that schedules activation later.
func (m *Manager) HasPendingActivation(event string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, p := range m.plugins {
		if p.Available() && p.State == StateReadyLazy && p.activeManifest().matches(event) {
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
		if p.Available() && p.State == StateReadyLazy && p.activeManifest().matches(event) {
			ids = append(ids, id)
		}
	}
	m.mu.Unlock()
	slices.Sort(ids)
	var err error
	for _, id := range ids {
		err = errors.Join(err, m.activate(id, true))
	}
	return err
}
