package plugin

import (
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

// HotReload builds a fresh message hub and generation off to the side. It
// publishes the generation only after all entries have executed successfully.
func (m *Manager) HotReload(id string, mode ReloadMode) (err error) {
	m.activationMu.Lock()
	defer m.activationMu.Unlock()
	return m.hotReload(id, mode, nil, nil)
}

// hotReload runs with activationMu held. A non-nil target changes the bundle
// root only when the entire generation is ready to be published. The optional
// save function persists the replacement while the manager lock is held.
func (m *Manager) hotReload(id string, mode ReloadMode, target *ManagedPlugin, save func() error) (err error) {
	m.mu.Lock()
	old := m.plugins[id]
	if m.closed || old == nil || old.Builtin || old.stopping || (!old.Enabled && old.State != StateFaulted) || len(old.starting) > 0 {
		m.mu.Unlock()
		return errors.New("plugin unavailable")
	}
	previous := old.State
	old.State = StateReloading
	old.pending.Add(1)
	defer old.pending.Done()
	generation := old.generation
	hosts := maps.Clone(old.hosts)
	registrar := m.opts.Static
	review := m.opts.ReviewPermissions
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
		if old.State == StateReloading {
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
		baseline := old.Manifest.Permissions
		if target == old.original {
			baseline = target.Manifest.Permissions
		}
		delta := DiffPermissions(baseline, v.Permissions)
		approved := len(delta.AddedL4) == 0
		if review != nil && len(delta.AddedL4)+len(delta.AddedL2) > 0 {
			approved = review(id, delta)
		}
		if !approved {
			return fmt.Errorf("%s: upgrade requires approval for %v", ERR_PERMISSION_MISSING, delta.Added)
		}
	default:
		return errors.New("unknown reload mode")
	}
	m.mu.Lock()
	order, e := m.orderLocked(id, &v)
	m.mu.Unlock()
	if e != nil {
		return e
	}
	lazy := previous == StateReadyLazy && !target.Development && v.lazy()
	if !lazy {
		for _, key := range order[:len(order)-1] {
			if e = m.startOne(key, true, true); e != nil {
				return e
			}
		}
	}
	next = m.managed(v, target.Root, target.IsExternal)
	next.Development, next.original = target.Development, target.original
	next.hosts = hosts
	next.Enabled = true
	next.generation = generation + 1
	next.stateHub = old.stateHub.fork()
	next.prefs = old.prefs.fork()
	if mode == ReloadManifest && v.BeePlayerAPIVersion == BeePlayerAPIVersionV2 {
		next.staticRelease, err = registerStatic(registrar, v)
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
	if m.closed || old.stopping || old.State != StateReloading || len(old.hosts) != len(hosts) {
		m.mu.Unlock()
		return errors.New("reload cancelled")
	}
	if e = next.stateHub.commit(); e == nil {
		e = next.prefs.commit()
	}
	if e != nil {
		m.mu.Unlock()
		return e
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
	if !old.Enabled {
		if e = m.savePluginEnabledLocked(next); e != nil {
			m.plugins[id] = old
			m.mu.Unlock()
			return e
		}
	}
	committed = true
	m.mu.Unlock()
	if err := old.closeGeneration(); err != nil {
		m.report(id, "lifecycle", err)
		return err
	}
	m.Record(DiagRecord{PluginID: id, PluginVersion: v.Version, Instance: "host", Source: "lifecycle", Msg: "Plugin reloaded", Fields: map[string]any{"mode": []string{"soft", "manifest"}[mode]}})
	return nil
}
