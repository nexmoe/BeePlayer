package plugin

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"

	"github.com/MoeForge/moejs"
)

type ReloadMode uint8

const (
	ReloadSoft ReloadMode = iota
	ReloadManifest
)

func readReplacement(root string, old Manifest) (Manifest, error) {
	dir, err := os.OpenRoot(root)
	if err != nil {
		return Manifest{}, err
	}
	defer dir.Close()
	file, err := dir.Open("Info.json")
	if err != nil {
		return Manifest{}, err
	}
	defer file.Close()
	v, err := ParseManifest(file)
	if err != nil {
		return Manifest{}, err
	}
	if old.Identifier != "" && old.Identifier != v.Identifier {
		return Manifest{}, errors.New("identifier cannot change on reload")
	}
	for _, entry := range []string{v.Entry, v.GlobalEntry} {
		if entry != "" {
			stat, e := dir.Stat(entry)
			if e != nil || !stat.Mode().IsRegular() {
				return Manifest{}, fmt.Errorf("missing entry %q", entry)
			}
			src, e := dir.ReadFile(entry)
			if e != nil {
				return Manifest{}, e
			}
			if _, e = moejs.CompileFunction(entry, "module, exports", string(src), moejs.FunctionOptions{}); v.BeePlayerAPIVersion == BeePlayerAPIVersionV2 && (e != nil || strings.HasSuffix(entry, ".mjs")) {
				_, e = moejs.Compile(entry, string(src))
			}
			if e != nil {
				return Manifest{}, fmt.Errorf("%s: %w", entry, e)
			}

		}
	}
	return v, nil
}

func (p *ManagedPlugin) closeGeneration() error {
	var err error
	if p.staticRelease != nil {
		p.staticRelease()
	}
	for _, player := range p.players {
		err = errors.Join(err, player.Close())
	}
	if p.global != nil {
		err = errors.Join(err, p.global.Close())
	}
	return err
}

// reloadConsent is bound to both the installed generation and the exact
// manifest/entry files that were displayed. Review never holds lifecycle locks.
type reloadConsent struct {
	installed, files string
}

func reloadFingerprint(root string, v Manifest) (string, error) {
	d, err := os.OpenRoot(root)
	if err != nil {
		return "", err
	}
	defer d.Close()
	h := sha256.New()
	if err = json.NewEncoder(h).Encode(v); err != nil {
		return "", err
	}
	for _, entry := range []string{v.Entry, v.GlobalEntry} {
		if entry == "" {
			continue
		}
		b, err := d.ReadFile(entry)
		if err != nil {
			return "", err
		}
		sum := sha256.Sum256(b)
		h.Write(sum[:])
	}
	return fmt.Sprintf("%x", h.Sum(nil)), nil
}

func (m *Manager) reviewReload(root string, v Manifest) (*reloadConsent, error) {
	id := v.Identifier
	m.mu.Lock()
	current := m.plugins[id]
	review := m.opts.ReviewPermissions
	installed := m.installedDigestLocked(id)
	m.mu.Unlock()
	if err := m.CheckCompatibility(v).activationError(); err != nil {
		return nil, err
	}
	if current == nil || !NeedsUpdateApproval(current.Manifest, v) {
		return nil, nil
	}
	fingerprint, err := reloadFingerprint(root, v)
	if err != nil {
		return nil, err
	}
	if review == nil || !review(id, UpdatePermissionDiff(current.Manifest, v)) {
		return nil, fmt.Errorf("%s: reload requires permission review", ERR_PERMISSION_MISSING)
	}
	return &reloadConsent{installed, fingerprint}, nil
}

func (m *Manager) validateReloadLocked(old *ManagedPlugin, root string, v Manifest, approval *reloadConsent) error {
	if old == nil || !NeedsUpdateApproval(old.Manifest, v) {
		return nil
	}
	if approval != nil && approval.installed == m.installedDigestLocked(v.Identifier) {
		fingerprint, err := reloadFingerprint(root, v)
		if err == nil && fingerprint == approval.files {
			return nil
		}
	}
	return fmt.Errorf("%s: reload approval expired", ERR_PERMISSION_MISSING)
}

// HotReload builds a fresh message hub and generation off to the side. It
// publishes the generation only after all entries have executed successfully.
func (m *Manager) HotReload(id string, mode ReloadMode) (err error) {
	var approval *reloadConsent
	if p := m.Plugin(id); p != nil && mode == ReloadManifest {
		v, e := readReplacement(p.Root, p.Manifest)
		if e != nil {
			err = fmt.Errorf("%s: %w", ERR_MANIFEST_INVALID, e)
			m.report(id, "lifecycle", err)
			return err
		}
		approval, err = m.reviewReload(p.Root, v)
		if err != nil {
			return err
		}
	}
	m.activationMu.Lock()
	defer m.activationMu.Unlock()
	return m.hotReload(id, mode, nil, nil, approval)
}

// hotReload runs with activationMu held. A non-nil target changes the bundle
// root only when the entire generation is ready to be published. The optional
// save function persists the replacement while the manager lock is held.
func (m *Manager) hotReload(id string, mode ReloadMode, target *ManagedPlugin, save func() error, approval *reloadConsent) (err error) {
	m.mu.Lock()
	old := m.plugins[id]
	if m.closed || m.SafeMode || old == nil || old.Builtin || old.stopping || (!old.Available() && old.State != StateFaulted) || len(old.starting) > 0 {
		m.mu.Unlock()
		return errors.New("plugin unavailable")
	}
	previous := old.State
	transition := StateReloading
	if previous == StateFaulted {
		transition = StateFaulted
	}
	old.State = transition
	old.pending.Add(1)
	defer old.pending.Done()
	generation := old.generation
	hosts := maps.Clone(old.hosts)
	registrar := m.opts.Static

	m.mu.Unlock()

	var next *ManagedPlugin
	committed := false
	defer func() {
		if committed {
			return
		}
		if next != nil {
			_ = next.closeGeneration()
		}
		m.mu.Lock()
		if old.State == transition {
			old.State = previous
		}
		m.mu.Unlock()
		m.report(id, "lifecycle", err)
	}()
	v := old.Manifest
	if target == nil {
		target = old
	}
	switch mode {
	case ReloadSoft:
	case ReloadManifest:
		v, err = readReplacement(target.Root, v)
		if err != nil {
			return fmt.Errorf("%s: %w", ERR_MANIFEST_INVALID, err)
		}
		baseline := old
		if target == old.original {
			baseline = target
		}
		m.mu.Lock()
		err = m.validateReloadLocked(baseline, target.Root, v, approval)
		m.mu.Unlock()
		if err != nil {
			return err
		}
	default:
		return errors.New("unknown reload mode")
	}
	h := m.HostProfile()
	m.mu.Lock()
	order, report := m.planLocked(v, h, nil, true)
	granted := m.grantedPermissionsLocked(id)
	resetGrants := target.resetGrants || target.Root != old.Root || old.Manifest.GHRepo != v.GHRepo
	if resetGrants {
		granted = nil
	}
	effective := v.EffectiveContributions(h, granted)
	m.mu.Unlock()
	e := report.activationError()
	if e != nil {
		return e
	}
	waitForEvent := previous == StateReadyLazy || target == old.original && target.State != StateActive
	lazy := effective.dormant || waitForEvent && !target.Development && effective.lazy()
	if !lazy {
		for _, key := range order[:len(order)-1] {
			if e = m.settlePending(key, m.activateOne(key, h)); e != nil {
				return e
			}
		}
	}
	next = m.managed(v, target.Root, target.IsExternal)
	next.Development, next.original, next.linkPath = target.Development, target.original, target.linkPath
	next.hosts = hosts
	next.effective = &effective
	next.Compatibility = report
	next.Origin = target.Origin
	next.generation = generation + 1
	next.stateHub = old.stateHub.fork()
	next.prefs = old.prefs.fork()
	if mode == ReloadManifest && v.BeePlayerAPIVersion == BeePlayerAPIVersionV2 {
		next.staticRelease, err = registerStatic(registrar, effective)
		if err != nil {
			return err
		}
	}
	next.State = StateReadyLazy
	if !lazy {
		if script := v.globalScript(); script != "" {
			next.global, err = m.newInstance(next, nil)
			if err != nil {
				return err
			}
			if err = next.global.RunEntry(script); err != nil {
				return err
			}
		}
		if !v.backendOnly() {
			for _, label := range slices.Sorted(maps.Keys(hosts)) {
				inst, e := m.newInstance(next, hosts[label])
				if e != nil {
					return e
				}
				next.players[label] = inst
				if e = inst.RunEntry(v.Entry); e != nil {
					return e
				}
				if inst.opts.Window != nil {
					inst.Emit("beeplayer.window-loaded")
				}
			}
		}
		next.State = StateActive
	}
	m.mu.Lock()
	if m.closed || old.stopping || old.State != transition || len(old.hosts) != len(hosts) {
		m.mu.Unlock()
		return errors.New("reload cancelled")
	}
	if e = m.checkBindingsLocked(next); e != nil {
		m.mu.Unlock()
		return e
	}
	if e = next.stateHub.commit(); e == nil {
		e = next.prefs.commit()
	}
	if e != nil {
		m.mu.Unlock()
		return e
	}
	if resetGrants {
		if e = m.forgetGrantsLocked(id); e != nil {
			m.mu.Unlock()
			return e
		}
	}
	if save == nil && next.Development && mode == ReloadManifest {
		registration := developmentApproval(next.Root, v)
		save = func() error { return m.saveDevelopmentLocked(id, &registration) }
	}
	if save != nil {
		if e = save(); e != nil {
			m.mu.Unlock()
			return e
		}
	}
	if mode == ReloadSoft {
		next.staticRelease = old.staticRelease
		old.staticRelease = nil
	}
	m.plugins[id] = next
	committed = true
	m.mu.Unlock()
	if err := old.closeGeneration(); err != nil {
		m.report(id, "lifecycle", err)
	}
	m.Record(DiagRecord{PluginID: id, PluginVersion: v.Version, Instance: "host", Source: "lifecycle", Msg: "Plugin reloaded", Fields: map[string]any{"mode": []string{"soft", "manifest"}[mode]}})
	return nil
}
