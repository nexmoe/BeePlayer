package plugin

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"

	"github.com/MoeForge/moejs"
)

// Keep decisions in manager-owned storage, outside the plugin data and sync
// directories. A missing key is a requestable permission. False is a denial.
type permissionGrants struct {
	Origin    string          `json:"origin"`
	Decisions map[string]bool `json:"decisions"`
	prompting *PluginInstance
}

func grantOrigin(p *ManagedPlugin) string {
	return string(p.EffectiveOrigin()) + "|" + p.Root + "|" + p.Manifest.GHRepo
}

func (m *Manager) loadGrantsLocked() error {
	if m.optionalGrants != nil {
		return nil
	}
	var grants map[string]permissionGrants
	if m.dir != "" {
		data, err := os.ReadFile(filepath.Join(m.dir, ".optional-grants.json"))
		if err == nil {
			if err = json.Unmarshal(data, &grants); err != nil {
				return err
			}
		} else if !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	if grants == nil {
		grants = map[string]permissionGrants{}
	}
	m.optionalGrants = grants
	return nil
}

func (m *Manager) saveGrantsLocked(next map[string]permissionGrants) error {
	if m.dir != "" {
		if err := writeJSON(filepath.Join(m.dir, ".optional-grants.json"), next); err != nil {
			return err
		}
	}
	m.optionalGrants = next
	return nil
}

func (m *Manager) forgetGrantsLocked(id string) error {
	if err := m.loadGrantsLocked(); err != nil {
		return err
	}
	if _, ok := m.optionalGrants[id]; !ok {
		return nil
	}
	next := maps.Clone(m.optionalGrants)
	delete(next, id)
	return m.saveGrantsLocked(next)
}

func (m *Manager) grantedPermissionsLocked(id string) []string {
	p := m.plugins[id]
	if p == nil || len(p.Manifest.OptionalPermissions) == 0 || m.loadGrantsLocked() != nil {
		return nil
	}
	g := m.optionalGrants[id]
	if g.Origin != grantOrigin(p) {
		return nil
	}
	var allowed []string
	for _, perm := range p.Manifest.OptionalPermissions {
		if g.Decisions[perm] && slices.Contains(OptionalPermissions(), perm) {
			allowed = append(allowed, perm)
		}
	}
	return allowed
}

// GrantedPermissions returns only enabled optional permissions.
func (m *Manager) GrantedPermissions(id string) []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.grantedPermissionsLocked(id)
}

// OptionalPermissionAvailable allows settings to hide a prompt when none of
// the plugin's declared features would be enabled on this device.
func (m *Manager) OptionalPermissionAvailable(id, permission string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	p := m.plugins[id]
	if p == nil || m.closed || m.SafeMode || !slices.Contains(p.Manifest.OptionalPermissions, permission) {
		return false
	}
	for _, capability := range p.Manifest.HostCapabilities.Optional {
		if spec, ok := capabilityRegistry[capability]; ok && spec.permission == permission && spec.present(m.opts) {
			return true
		}
	}
	return false
}

func (i *PluginInstance) optionalDecision(permission string) (granted, decided bool) {
	m, p := i.opts.manager, i.opts.permissionOwner
	if m == nil || p == nil || !slices.Contains(i.opts.Manifest.OptionalPermissions, permission) || !slices.Contains(OptionalPermissions(), permission) {
		return false, false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	id := i.opts.Manifest.Identifier
	// An in-progress reload may use the previous generation's existing
	// approval only while staging the same plugin from the same origin.
	current := m.plugins[id]
	staging := current != nil && current.State == StateReloading && current.generation+1 == p.generation && grantOrigin(current) == grantOrigin(p)
	if m.closed || m.SafeMode || (current != p && !staging) || i.ctx.Err() != nil || !p.Available() || p.stopping || m.loadGrantsLocked() != nil {
		return false, true
	}
	g := m.optionalGrants[id]
	if g.Origin != grantOrigin(p) {
		return false, false
	}
	granted, decided = g.Decisions[permission]
	return
}

// SetOptionalPermission is the settings action. Script requests additionally
// require a current instance, a verified gesture and a native consent decision.
func (m *Manager) SetOptionalPermission(id, permission string, grant bool) error {
	m.activationMu.Lock()
	defer m.activationMu.Unlock()
	return m.setOptionalPermission(id, permission, grant, nil)
}

func (m *Manager) setOptionalPermission(id, permission string, grant bool, requester *PluginInstance) error {
	m.mu.Lock()
	p := m.plugins[id]
	if p == nil || m.closed || m.SafeMode || p.stopping || !slices.Contains(OptionalPermissions(), permission) || !slices.Contains(p.Manifest.OptionalPermissions, permission) {
		m.mu.Unlock()
		return fmt.Errorf("%s: %s", ERR_PERMISSION_MISSING, permission)
	}
	if err := m.loadGrantsLocked(); err != nil {
		m.mu.Unlock()
		return err
	}
	previous, exists := m.optionalGrants[id]
	g := previous
	if g.Origin != grantOrigin(p) {
		g = permissionGrants{Origin: grantOrigin(p)}
	}
	if requester != nil && (p != requester.opts.permissionOwner || !p.Available() || requester.ctx.Err() != nil || g.prompting != requester) {
		m.mu.Unlock()
		return errors.New("plugin permission request expired")
	}
	g.prompting = nil
	g.Decisions = maps.Clone(g.Decisions)
	if g.Decisions == nil {
		g.Decisions = make(map[string]bool)
	}
	g.Decisions[permission] = grant
	next := maps.Clone(m.optionalGrants)
	next[id] = g
	if err := m.saveGrantsLocked(next); err != nil {
		m.mu.Unlock()
		return err
	}
	m.mu.Unlock()
	if !grant {
		m.releaseOptionalSubscriptions(id, permission)
	}
	err := m.refreshOptionalContributions(id)
	if err != nil && grant {
		// A failed new registration must not leave invisible access enabled.
		m.mu.Lock()
		restore := maps.Clone(m.optionalGrants)
		previous.prompting = nil
		if exists {
			restore[id] = previous
		} else {
			delete(restore, id)
		}
		err = errors.Join(err, m.saveGrantsLocked(restore))
		m.mu.Unlock()
	}
	return err
}

// Stop native subscriptions as well as blocking new calls. The callback
// rechecks the grant on the JS loop in case an event was already queued.
func (m *Manager) releaseOptionalSubscriptions(id, permission string) {
	m.mu.Lock()
	var instances []*PluginInstance
	if p := m.plugins[id]; p != nil && p.Available() {
		if p.global != nil {
			instances = append(instances, p.global)
		}
		instances = append(instances, slices.Collect(maps.Values(p.players))...)
	}
	m.mu.Unlock()
	for _, instance := range instances {
		instance.loop.RunOnLoop(func(_ *moejs.Runtime) {
			for id, obj := range instance.callbacks {
				if obj.optionalPermission != "" && (permission == "" || obj.optionalPermission == permission) {
					instance.releaseCallback(id)
				}
			}
		})
	}
}

// activationMu serializes this with activation, reload and package replacement.
// Do not hold the registry mutex during host calls. Register the replacement
// before releasing the old controls so unrelated surfaces stay mounted.
func (m *Manager) refreshOptionalContributions(id string) error {
	m.mu.Lock()
	p := m.plugins[id]
	if p == nil || m.closed || p.stopping || !p.Available() {
		m.mu.Unlock()
		return nil
	}
	opts := m.opts
	opts.ExtensionVersions = nil // static guards check services only
	effective := p.Manifest.EffectiveContributions(RuntimeProfile(opts), m.grantedPermissionsLocked(id))
	before := p.activeManifest()
	if reflect.DeepEqual(before.Contributes, effective.Contributes) {
		m.mu.Unlock()
		return nil
	}
	p.pending.Add(1)
	defer p.pending.Done()
	m.mu.Unlock()

	release, err := registerStatic(opts.Static, effective)
	if err != nil {
		return err
	}
	m.mu.Lock()
	if !m.closed && !p.stopping && p.Available() && m.plugins[id] == p {
		p.effective = &effective
		p.staticRelease, release = release, p.staticRelease
	}
	m.mu.Unlock()
	if release != nil {
		release()
	}
	return nil
}

// Never hold either manager lock across a native dialog. Settings actions,
// removal, origin changes and shutdown must invalidate an outstanding prompt.
func (i *PluginInstance) requestOptionalPermission(permission string) (bool, error) {
	m, p := i.opts.manager, i.opts.permissionOwner
	id := i.opts.Manifest.Identifier
	if m == nil || p == nil || i.opts.RequestCapability == nil {
		return false, nil
	}
	m.mu.Lock()
	if i.ctx.Err() != nil || m.closed || m.SafeMode || m.plugins[id] != p || !p.Available() || p.stopping || m.loadGrantsLocked() != nil {
		m.mu.Unlock()
		return false, nil
	}
	g := m.optionalGrants[id]
	if g.Origin != grantOrigin(p) {
		g = permissionGrants{Origin: grantOrigin(p)}
	}
	if allowed, decided := g.Decisions[permission]; decided || g.prompting != nil {
		m.mu.Unlock()
		return allowed, nil
	}
	g.prompting = i
	m.optionalGrants[id] = g
	m.mu.Unlock()
	defer func() {
		m.mu.Lock()
		defer m.mu.Unlock()
		if current := m.optionalGrants[id]; current.prompting == i {
			current.prompting = nil
			m.optionalGrants[id] = current
		}
	}()
	// Closing the plugin may happen on the native UI thread while the
	// permission dialog is still queued for presentation.
	type outcome struct {
		grant bool
		err   error
	}
	answer := make(chan outcome, 1)
	go func() {
		grant := i.opts.RequestCapability(id, permission)
		// Serialize with updates, even if an unrelated plugin is starting.
		// The worker below can still drain when shutdown owns activationMu.
		m.activationMu.Lock()
		defer m.activationMu.Unlock()
		if i.ctx.Err() != nil {
			return
		}
		err := m.setOptionalPermission(id, permission, grant, i)
		answer <- outcome{grant && err == nil, err}
	}()
	select {
	case result := <-answer:
		return result.grant, result.err
	case <-i.ctx.Done():
		return false, nil
	}
}
