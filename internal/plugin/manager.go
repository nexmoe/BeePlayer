package plugin

import (
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"

	"github.com/nexmoe/BeePlayer/internal/compat"
	"github.com/nexmoe/BeePlayer/internal/vfs"
)

type ManagedPlugin struct {
	State         PluginState
	stateHub      *StateHub
	prefs         *StateHub
	staticRelease func()
	localizer     *Localizer
	icon          func() image.Image

	Manifest    Manifest
	Root        string
	IsExternal  bool
	Builtin     bool
	Development bool
	Origin      InstallOrigin
	original    *ManagedPlugin
	Enabled     bool
	hub         *MessageHub
	global      *PluginInstance
	players     map[string]*PluginInstance
	hosts       map[string]PlayerHost
	generation  uint64
	starting    map[string]uint64
	pending     sync.WaitGroup
	stopping    bool
	stopped     chan struct{}
}

type Manager struct {
	*DiagLog
	SafeMode          bool
	activationMu      sync.Mutex
	mu                sync.Mutex
	dir               string
	opts              InstanceOptions
	plugins           map[string]*ManagedPlugin
	development       map[string]developmentRegistration
	closed            bool
	nativeSources     map[vfs.SourceKind]NativeSource
	nativeSourceOrder []vfs.SourceKind
	builtinIDs        []string
	builtinPrefs      map[string]builtinPreference
	origins           map[string]InstallOrigin
}

func NewManager(dir string, opts InstanceOptions) (*Manager, error) {
	m, err := DiscoverManager(dir, opts)
	if err != nil {
		return nil, err
	}
	if err := m.RestoreEnabled(); err != nil {
		m.Close()
		return nil, err
	}
	return m, nil
}

// DiscoverManager loads manifests before starting any persisted plugin instances.
func DiscoverManager(dir string, opts InstanceOptions, sources ...NativeSource) (*Manager, error) {
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	if opts.BeePlayerVersion == "" {
		opts.BeePlayerVersion = defaultBeePlayerVersion
	}
	if opts.Diag == nil {
		if opts.LogsDir == "" {
			opts.LogsDir = filepath.Join(dir, ".logs")
			if filepath.Base(dir) == "plugins" {
				opts.LogsDir = filepath.Join(filepath.Dir(dir), "logs", "plugins")
			}
		}
		opts.Diag = NewDiagLog(opts.LogsDir)
	}
	m := &Manager{dir: dir, opts: opts, SafeMode: opts.SafeMode, DiagLog: opts.Diag, plugins: map[string]*ManagedPlugin{}}
	if err := m.loadOrigins(); err != nil {
		return nil, err
	}
	if err := m.registerNativeSources(sources); err != nil {
		return nil, err
	}
	for _, entry := range entries {
		// Older BeePlayer releases used these directory suffixes for native
		// packages too. Keep valid BeePlayer installs in place on upgrade.
		legacy := strings.HasSuffix(entry.Name(), compat.LegacyBundleExtension)
		external := strings.HasSuffix(entry.Name(), DevelopmentLinkSuffix)
		if !external && (!entry.IsDir() || !legacy && !strings.HasSuffix(entry.Name(), installedBundleSuffix)) {
			continue
		}
		if external && entry.Type()&os.ModeSymlink == 0 {
			continue
		}
		root := filepath.Join(dir, entry.Name())
		if external {
			root, err = filepath.EvalSymlinks(root)
			if err != nil {
				return nil, err
			}
		}
		folder, e := os.OpenRoot(root)
		if e != nil {
			return nil, e
		}
		file, err := folder.Open("Info.json")
		folder.Close()
		if err != nil {
			return nil, err
		}
		manifest, err := ParseManifest(file)
		file.Close()
		if legacy && errors.Is(err, errUnsupportedAPI) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if p := m.plugins[manifest.Identifier]; p != nil {
			if p.Builtin {
				continue
			}
			return nil, fmt.Errorf("duplicate plugin identifier %s", manifest.Identifier)
		}
		p := m.managed(manifest, root, external)
		if !external {
			p.Origin = m.origins[manifest.Identifier]
		}
		m.plugins[manifest.Identifier] = p
	}
	return m, nil
}

// RestoreEnabled starts persisted plugins after their application hosts are available.
func (m *Manager) RestoreEnabled() error {
	var err error
	state := map[string]bool{}
	b, e := os.ReadFile(filepath.Join(m.dir, ".enabled.json"))
	if e == nil {
		if err = json.Unmarshal(b, &state); err != nil {
			return err
		}
	} else if !errors.Is(e, os.ErrNotExist) {
		return e
	}
	m.activationMu.Lock()
	defer m.activationMu.Unlock()
	if err := m.restoreDevelopment(state); err != nil {
		return err
	}
	var enabled []string
	m.mu.Lock()
	for id, p := range m.plugins {
		on := state[id]
		if p.Development {
			on = m.development[id].Enabled
		}
		if on && !p.Builtin {
			enabled = append(enabled, id)
		}
	}
	m.mu.Unlock()
	sort.Strings(enabled)
	for _, id := range enabled {
		if err := m.activate(id, false, false); err != nil {
			m.report(id, "startup", err)
		}
	}
	return nil
}

func (m *Manager) instanceOptions(p *ManagedPlugin, host PlayerHost) (InstanceOptions, error) {
	m.mu.Lock()
	opts := m.opts
	m.mu.Unlock()
	opts.State = p.stateHub
	opts.prefs = p.prefs
	opts.Diag = m.DiagLog
	opts.manager = m
	opts.Root = p.Root
	opts.Manifest = p.Manifest
	opts.Hub = p.hub
	opts.Player = host
	opts.Label = ""
	if host != nil {
		opts.Label = host.Label()
		if input, ok := host.(InputHost); ok {
			opts.Input = input
		}
	}

	opts.PreferencesPath = filepath.Join(m.dir, ".preferences", p.Manifest.Identifier+".json")
	opts.DataDir = m.dataPath(p.Manifest, opts.DataDir)
	opts.TempDir = filepath.Join(m.dir, ".tmp", p.Manifest.Identifier)
	for _, d := range []string{opts.DataDir, opts.TempDir} {
		if err := os.MkdirAll(d, 0700); err != nil {
			return opts, err
		}
	}
	if scope, ok := opts.Subtitle.(interface {
		ScopePlugin(string, string, string) SubtitleHost
	}); ok {
		opts.Subtitle = scope.ScopePlugin(p.Manifest.Identifier, opts.DataDir, opts.TempDir)
	}
	if opts.HostFactory != nil {
		opts.Overlay, opts.Sidebar, opts.Window, opts.Menu = opts.HostFactory(p.Manifest, p.Root, opts.Label)
	}
	return opts, nil
}

func (m *Manager) newInstance(p *ManagedPlugin, host PlayerHost) (*PluginInstance, error) {
	opts, err := m.instanceOptions(p, host)
	if err != nil {
		return nil, err
	}
	instance, err := NewInstance(opts)
	if err != nil && opts.HostFactory != nil {
		for _, view := range []WebViewHost{opts.Overlay, opts.Sidebar, opts.Window} {
			if host, ok := view.(interface{ Dispose() error }); ok {
				err = errors.Join(err, host.Dispose())
			}
		}
	}
	return instance, err
}

func (m *Manager) saveLocked() error {
	if m.SafeMode {
		return nil
	}
	state := map[string]bool{}
	for id, p := range m.plugins {
		if p.Builtin {
			continue
		}
		if p.Development {
			if p.original == nil {
				continue
			}
			p = p.original
		}
		state[id] = p.Enabled
	}
	b, err := json.Marshal(state)
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(m.dir, ".enabled-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err = f.Write(b); err != nil {
		f.Close()
		return err
	}
	if err = f.Close(); err != nil {
		return err
	}
	return os.Rename(f.Name(), filepath.Join(m.dir, ".enabled.json"))
}

func (m *Manager) startOne(id string, force, persist bool) (err error) {
	m.mu.Lock()
	p := m.plugins[id]
	if m.closed || p == nil {
		m.mu.Unlock()
		return errors.New("plugin unavailable")
	}
	if p.Builtin {
		enabled := p.Enabled
		m.mu.Unlock()
		if !enabled {
			return fmt.Errorf("built-in plugin %s is unavailable", id)
		}
		return nil
	}
	if p.stopping {
		m.mu.Unlock()
		return errors.New("plugin is stopping")
	}
	if p.Enabled && (!force || p.State != StateReadyLazy) {
		m.mu.Unlock()
		return nil
	}
	fresh := !p.Enabled
	lazy := !force && p.Manifest.lazy()
	if fresh {
		p.Enabled = true
		p.prefs = NewStateHub()
		p.stateHub = NewStateHub(filepath.Join(m.dataPath(p.Manifest, m.opts.DataDir), "state.json"))
	}
	registrar := m.opts.Static
	p.State = StateActivating
	p.generation++
	generation := p.generation
	p.pending.Add(1)
	m.mu.Unlock()
	defer func() {
		p.pending.Done()
		if err == nil {
			message := "Plugin activated"
			if lazy {
				message = "Waiting for activation event"
			}
			m.Record(DiagRecord{PluginID: id, PluginVersion: p.Manifest.Version, Instance: "host", Source: "lifecycle", Msg: message})
		} else {
			m.mu.Lock()
			active := p.Enabled && p.generation == generation
			m.mu.Unlock()
			if active {
				_ = m.stopPlugin(id, persist)
				m.mu.Lock()
				if !p.Enabled && !m.closed {
					p.State = StateFaulted
				}
				m.mu.Unlock()
				m.report(id, "lifecycle", err)
			}
		}
	}()
	if fresh && p.Manifest.BeePlayerAPIVersion == BeePlayerAPIVersionV2 {
		release, e := registerStatic(registrar, p.Manifest)
		if e != nil {
			return e
		}
		m.mu.Lock()
		if !p.Enabled || p.generation != generation {
			m.mu.Unlock()
			if release != nil {
				release()
			}
			return errors.New("activation cancelled")
		}
		p.staticRelease = release
		m.mu.Unlock()
	}
	if lazy {
		m.mu.Lock()
		defer m.mu.Unlock()
		if !p.Enabled || p.generation != generation {
			return errors.New("activation cancelled")
		}
		p.State = StateReadyLazy
		if persist {
			return m.savePluginEnabledLocked(p)
		}
		return nil
	}
	globalEntry := p.Manifest.globalScript()
	if globalEntry != "" {
		instance, e := m.newInstance(p, nil)
		if e != nil {
			return e
		}
		m.mu.Lock()
		if m.closed || !p.Enabled || p.generation != generation {
			m.mu.Unlock()
			_ = instance.Close()
			return errors.New("plugin disabled during startup")
		}
		p.global = instance
		m.mu.Unlock()
		if e = instance.RunEntry(globalEntry); e != nil {
			return e
		}
	}
	// Player hosts survive a disable so they can be recreated when re-enabled.
	m.mu.Lock()
	hosts := make(map[string]PlayerHost, len(p.hosts))
	for label, h := range p.hosts {
		if p.players[label] == nil && p.starting[label] == 0 {
			hosts[label] = h
		}
	}
	m.mu.Unlock()
	for _, h := range hosts {
		if e := m.AddPlayer(id, h); e != nil {
			return e
		}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed || !p.Enabled || p.generation != generation {
		return errors.New("plugin disabled during startup")
	}
	p.State = StateActive
	if persist {
		return m.savePluginEnabledLocked(p)
	}
	return nil
}

func (m *Manager) stopPlugin(id string, persist bool) error {
	m.mu.Lock()
	p := m.plugins[id]
	if p == nil {
		m.mu.Unlock()
		return errors.New("plugin not found")
	}
	if p.stopping {
		done := p.stopped
		m.mu.Unlock()
		<-done
		return nil
	}
	p.stopping = true
	p.stopped = make(chan struct{})
	p.Enabled = false
	p.State = StateDisabled
	release := p.staticRelease
	p.staticRelease = nil
	p.generation++
	p.starting = map[string]uint64{}
	instances := make([]*PluginInstance, 0, len(p.players)+1)
	if p.global != nil {
		instances = append(instances, p.global)
		p.global = nil
	}
	for label, i := range p.players {
		instances = append(instances, i)
		delete(p.players, label)
	}
	var err error
	if persist {
		err = m.savePluginEnabledLocked(p)
	}
	m.mu.Unlock()
	if release != nil {
		release()
	}
	for _, i := range instances {
		err = errors.Join(err, i.Close())
	}
	p.pending.Wait()
	m.mu.Lock()
	p.stopping = false
	close(p.stopped)
	m.mu.Unlock()
	return err
}

func (m *Manager) Disable(id string) error {
	if builtin, err := m.setBuiltinEnabled(id, false); builtin {
		return err
	}
	m.mu.Lock()
	closed := m.closed
	m.mu.Unlock()
	if closed {
		return errors.New("manager closed")
	}
	err := m.stopPlugin(id, true)
	if err == nil {
		m.Record(DiagRecord{PluginID: id, Instance: "host", Source: "lifecycle", Msg: "Plugin disabled"})
	}
	return err
}

// HasPlayerHost tracks the current registration across development unloads.
// An open player may remember an ID whose entire registration was removed.
func (m *Manager) HasPlayerHost(id, label string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	p := m.plugins[id]
	return p != nil && (p.Builtin || p.Manifest.backendOnly() || p.hosts[label] != nil)
}

func (m *Manager) AddPlayer(id string, host PlayerHost) (err error) {
	if host == nil {
		return errors.New("player unavailable")
	}
	label := host.Label()
	if label == "" {
		return errors.New("player label required")
	}
	m.mu.Lock()
	p := m.plugins[id]
	if m.closed || p == nil || !p.Enabled || p.stopping {
		m.mu.Unlock()
		return errors.New("plugin unavailable")
	}
	if p.State == StateReadyLazy {
		p.hosts[label] = host
		m.mu.Unlock()
		return nil
	}
	if p.State == StateReloading {
		m.mu.Unlock()
		return errors.New("plugin is reloading")
	}
	if p.Builtin || p.Manifest.backendOnly() {
		m.mu.Unlock()
		return nil
	}
	if p.players[label] != nil || p.starting[label] != 0 {
		m.mu.Unlock()
		return errors.New("player already registered")
	}
	generation := p.generation
	p.starting[label] = generation
	p.hosts[label] = host
	p.pending.Add(1)
	m.mu.Unlock()
	defer p.pending.Done()
	instance, err := m.newInstance(p, host)
	if err != nil {
		m.mu.Lock()
		if p.starting[label] == generation {
			delete(p.starting, label)
			delete(p.hosts, label)
		}
		m.mu.Unlock()
		return err
	}
	m.mu.Lock()
	if m.closed || !p.Enabled || p.generation != generation || p.starting[label] != generation {
		m.mu.Unlock()
		_ = instance.Close()
		return errors.New("player startup cancelled")
	}
	p.players[label] = instance
	defer func() {
		m.mu.Lock()
		if p.players[label] == instance {
			delete(p.starting, label)
		}
		m.mu.Unlock()
	}()
	m.mu.Unlock()
	if err = instance.RunEntry(p.Manifest.Entry); err != nil {
		m.mu.Lock()
		if p.players[label] == instance {
			delete(p.starting, label)
			delete(p.players, label)
			delete(p.hosts, label)
		}
		m.mu.Unlock()
		_ = instance.Close()
		return err
	}
	if instance.opts.Window != nil {
		instance.Emit("beeplayer.window-loaded")
	}
	return nil
}

func (m *Manager) RemovePlayer(id, label string) error {
	m.mu.Lock()
	p := m.plugins[id]
	if p == nil {
		m.mu.Unlock()
		return errors.New("plugin not found")
	}
	instance := p.players[label]
	delete(p.players, label)
	delete(p.hosts, label)
	delete(p.starting, label)
	m.mu.Unlock()
	if instance != nil {
		return instance.Close()
	}
	return nil
}

func (m *Manager) Reload(id string) error {
	m.mu.Lock()
	p := m.plugins[id]
	v2 := p != nil && p.Manifest.BeePlayerAPIVersion == BeePlayerAPIVersionV2
	m.mu.Unlock()
	if v2 {
		return m.HotReload(id, ReloadSoft)
	}
	return m.reloadLegacy(id)
}

func (m *Manager) reloadLegacy(id string) error {
	m.mu.Lock()
	p := m.plugins[id]
	enabled := !m.closed && p != nil && p.Enabled
	m.mu.Unlock()
	if !enabled {
		return errors.New("plugin unavailable")
	}
	if err := m.Disable(id); err != nil {
		return err
	}
	return m.Enable(id)
}

func (m *Manager) GlobalInstance(id string) *PluginInstance {
	m.mu.Lock()
	defer m.mu.Unlock()
	if p := m.plugins[id]; p != nil {
		return p.global
	}
	return nil
}

func (m *Manager) Close() error {
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return nil
	}
	m.closed = true
	ids := make([]string, 0, len(m.plugins))
	for id := range m.plugins {
		ids = append(ids, id)
	}
	m.mu.Unlock()
	var err error
	for _, id := range ids {
		err = errors.Join(err, m.stopPlugin(id, false))
	}
	return err
}

// SubscribeLogs follows one currently running instance. A reload creates a
// new instance; callers should resubscribe after it.
func (m *Manager) SubscribeLogs(id, label string, fn func(LogEntry)) (func(), error) {
	m.mu.Lock()
	p := m.plugins[id]
	var instance *PluginInstance
	if p != nil {
		if label == "" {
			instance = p.global
		} else {
			instance = p.players[label]
		}
	}
	m.mu.Unlock()
	if instance == nil {
		return nil, errors.New("plugin instance not found")
	}
	return instance.SubscribeLogs(fn), nil
}

// Plugin returns a snapshot of an installed plugin.
func (m *Manager) Plugin(id string) *ManagedPlugin {
	m.mu.Lock()
	defer m.mu.Unlock()
	if p := m.plugins[id]; p != nil {
		return p.snapshot()
	}
	return nil
}

// Plugins returns a snapshot slice of all discovered managed plugins.
func (m *Manager) Plugins() []*ManagedPlugin {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]*ManagedPlugin, 0, len(m.plugins))
	for _, p := range m.plugins {
		out = append(out, p.snapshot())
	}
	return out
}

// SidebarTabPlugins returns enabled plugins that declare a sidebar tab.
func (m *Manager) SidebarTabPlugins() []*ManagedPlugin {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]*ManagedPlugin, 0)
	for _, p := range m.plugins {
		if p.Enabled && p.Manifest.SidebarTab["name"] != "" {
			out = append(out, p.snapshot())
		}
	}
	return out
}

// InstancesForPlayer returns active plugin instances attached to player label.
func (m *Manager) InstancesForPlayer(label string) []*Instance {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return nil
	}
	out := make([]*PluginInstance, 0)
	for _, p := range m.plugins {
		if p.Enabled {
			if inst := p.players[label]; inst != nil {
				out = append(out, inst)
			}
		}
	}
	sort.Slice(out, func(a, b int) bool {
		return out[a].opts.Manifest.Identifier < out[b].opts.Manifest.Identifier
	})
	return out
}

// PlayerInstances returns the same snapshot as InstancesForPlayer.
func (m *Manager) PlayerInstances(label string) []*PluginInstance {
	return m.InstancesForPlayer(label)
}

// SetOptions mutates the default InstanceOptions used for newly created plugin instances.
func (m *Manager) SetOptions(fn func(*InstanceOptions)) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if fn != nil {
		oldSafe := m.opts.SafeMode
		fn(&m.opts)
		if oldSafe != m.opts.SafeMode {
			m.SafeMode = m.opts.SafeMode
		}
	}
}

// DispatchInput routes an InputEvent to this player's active plugins. It also
// accepts the event name, key and arguments used by existing player callers.
func (m *Manager) DispatchInput(label string, event any, legacy ...any) bool {
	var ev InputEvent
	switch v := event.(type) {
	case InputEvent:
		ev = v
	case string:
		if len(legacy) == 0 {
			return false
		}
		key, ok := legacy[0].(string)
		if !ok {
			return false
		}
		ev = InputEvent{Type: v, Key: key, Args: legacy[1:]}
	default:
		return false
	}
	handled, _ := dispatchInput(m.InstancesForPlayer(label), ev)
	return handled
}

// InstallPackage discovers a BeePlayer archive without activating it.
func (m *Manager) InstallPackage(archive string) (*ManagedPlugin, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return nil, errors.New("manager closed")
	}
	var manifest Manifest
	root, err := installPlugin(archive, m.dir, func(candidate Manifest) error {
		if m.plugins[candidate.Identifier] != nil {
			return fmt.Errorf("duplicate plugin identifier %s", candidate.Identifier)
		}
		manifest = candidate
		return nil
	})
	if err != nil {
		return nil, err
	}
	p := m.managed(manifest, root, false)
	m.plugins[manifest.Identifier] = p
	return p.snapshot(), nil
}

// InstallOrUpgradePackage installs a .beeplugin archive, replacing
// an existing installed copy of the same plugin identifier atomically, and
// activates it immediately. On upgrade failure the previous bundle is restored.
func (m *Manager) InstallOrUpgradePackage(archive string) (*ManagedPlugin, bool, error) {
	return m.installOrUpgradePackage(archive, "", "")
}

func (m *Manager) installOrUpgradePackage(archive, migrationID, fromVersion string) (*ManagedPlugin, bool, error) {
	m.activationMu.Lock()
	defer m.activationMu.Unlock()

	contentDir, manifest, cleanup, err := stagePlugin(archive, m.dir)
	if err != nil {
		return nil, false, err
	}
	defer cleanup()

	id := manifest.Identifier
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return nil, false, errors.New("manager closed")
	}
	old := m.plugins[id]
	migrating := migrationID != ""
	if migrating && (migrationID != id || old == nil || old.Enabled || old.Manifest.Version != fromVersion ||
		!IsNewerVersion(manifest.Version, fromVersion) || len(DiffPermissions(old.Manifest.Permissions, manifest.Permissions).Added) != 0 ||
		!slices.Equal(old.Manifest.AllowedDomains, manifest.AllowedDomains)) {
		m.mu.Unlock()
		return nil, false, errors.New("bundled migration does not match the installed plugin")
	}
	review := m.opts.ReviewPermissions
	if old != nil {
		if old.Builtin {
			m.mu.Unlock()
			return nil, false, fmt.Errorf("cannot replace built-in source plugin %s", id)
		}
		if old.Development || old.IsExternal {
			m.mu.Unlock()
			return nil, false, fmt.Errorf("cannot replace linked development plugin %s; unload or unlink it first", id)
		}
		if old.stopping || len(old.starting) > 0 {
			m.mu.Unlock()
			return nil, false, errors.New("plugin unavailable")
		}
	}
	m.mu.Unlock()

	if old == nil {
		dest := filepath.Join(m.dir, id+installedBundleSuffix)
		if err := os.Rename(contentDir, dest); err != nil {
			return nil, false, err
		}
		m.mu.Lock()
		p := m.managed(manifest, dest, false)
		m.plugins[id] = p
		m.mu.Unlock()
		if err := m.activate(id, false, true); err != nil {
			m.mu.Lock()
			snap := m.plugins[id].snapshot()
			m.mu.Unlock()
			return snap, false, err
		}
		m.mu.Lock()
		snap := m.plugins[id].snapshot()
		m.mu.Unlock()
		m.Record(DiagRecord{PluginID: id, PluginVersion: snap.Manifest.Version, Instance: "host", Source: "lifecycle", Msg: "Plugin installed"})
		return snap, false, nil
	}

	delta := DiffPermissions(old.Manifest.Permissions, manifest.Permissions)
	approved := len(delta.AddedL4) == 0
	if review != nil && len(delta.AddedL4)+len(delta.AddedL2) > 0 {
		approved = review(id, delta)
	}
	if !approved {
		return nil, false, fmt.Errorf("%s: upgrade requires approval for %v", ERR_PERMISSION_MISSING, delta.Added)
	}

	m.mu.Lock()
	wasEnabled := old.Enabled
	dest := old.Root
	hosts := maps.Clone(old.hosts)
	m.mu.Unlock()

	if wasEnabled {
		if err := m.stopPlugin(id, false); err != nil {
			return nil, false, err
		}
	}

	backup := filepath.Join(m.dir, ".upgrade-backup-"+NewTraceID())
	hasBackup := false
	if err := os.Rename(dest, backup); err == nil {
		hasBackup = true
	} else if !errors.Is(err, os.ErrNotExist) {
		if wasEnabled {
			_ = m.activate(id, false, false)
		}
		return nil, false, err
	}
	if err := os.Rename(contentDir, dest); err != nil {
		if hasBackup {
			_ = os.Rename(backup, dest)
		}
		if wasEnabled {
			_ = m.activate(id, false, false)
		}
		return nil, false, err
	}

	next := m.managed(manifest, dest, false)
	next.hosts = hosts
	m.mu.Lock()
	m.plugins[id] = next
	m.mu.Unlock()

	if migrating {
		if hasBackup {
			_ = os.RemoveAll(backup)
		}
		m.Record(DiagRecord{PluginID: id, PluginVersion: manifest.Version, Instance: "host", Source: "lifecycle", Msg: "Plugin migrated to native BeePlayer APIs"})
		return next.snapshot(), true, nil
	}

	if err := m.activate(id, false, true); err != nil {
		_ = m.stopPlugin(id, false)
		_ = os.RemoveAll(dest)
		if hasBackup {
			_ = os.Rename(backup, dest)
			restored := m.managed(old.Manifest, dest, false)
			restored.hosts = hosts
			m.mu.Lock()
			m.plugins[id] = restored
			m.mu.Unlock()
			if wasEnabled {
				_ = m.activate(id, false, true)
			}
		} else {
			m.mu.Lock()
			delete(m.plugins, id)
			m.mu.Unlock()
		}
		return nil, false, err
	}
	if hasBackup {
		_ = os.RemoveAll(backup)
	}

	m.mu.Lock()
	snap := m.plugins[id].snapshot()
	m.mu.Unlock()
	m.Record(DiagRecord{PluginID: id, PluginVersion: snap.Manifest.Version, Instance: "host", Source: "lifecycle", Msg: "Plugin upgraded"})
	return snap, true, nil
}

// Uninstall removes an installed package while keeping its preferences and data.
func (m *Manager) Uninstall(id string) error {
	m.activationMu.Lock()
	defer m.activationMu.Unlock()

	m.mu.Lock()
	p := m.plugins[id]
	if m.closed || p == nil || p.Builtin || p.IsExternal || p.Root == "" {
		m.mu.Unlock()
		return errors.New("installed plugin package unavailable")
	}
	wasEnabled := p.Enabled
	m.mu.Unlock()

	if err := m.stopPlugin(id, false); err != nil {
		return err
	}
	backup := filepath.Join(m.dir, ".uninstall-"+NewTraceID())
	moved := true
	if err := os.Rename(p.Root, backup); err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			if wasEnabled {
				return errors.Join(err, m.activate(id, false, false))
			}
			return err
		}
		moved = false
	}

	m.mu.Lock()
	delete(m.plugins, id)
	prevOrigin, hadOrigin := m.origins[id]
	if hadOrigin {
		delete(m.origins, id)
	}
	err := m.saveLocked()
	if err == nil && hadOrigin {
		_ = m.saveOriginsLocked()
	}
	if err != nil {
		m.plugins[id] = p
		if hadOrigin {
			m.origins[id] = prevOrigin
		}
	}
	m.mu.Unlock()
	if err != nil {
		if moved {
			if restoreErr := os.Rename(backup, p.Root); restoreErr != nil {
				return errors.Join(err, restoreErr)
			}
		}
		if wasEnabled {
			err = errors.Join(err, m.activate(id, false, false))
		}
		return err
	}
	if moved {
		return os.RemoveAll(backup)
	}
	return nil
}
