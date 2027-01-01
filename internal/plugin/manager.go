package plugin

import (
	"errors"
	"fmt"
	"image"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"sync"

	"github.com/nexmoe/BeePlayer/internal/vfs"
)

type ManagedPlugin struct {
	State         PluginState
	Compatibility CompatibilityReport
	effective     *Manifest
	resetGrants   bool
	stateHub      *StateHub
	prefs         *StateHub
	staticRelease func()
	localizer     *Localizer
	icon          func() image.Image
	assets        fs.FS

	Manifest    Manifest
	Root        string
	IsExternal  bool
	Builtin     bool
	Development bool
	Origin      InstallOrigin
	original    *ManagedPlugin
	provider    *NativeProvider
	linkPath    string
	hub         *MessageHub
	global      *PluginInstance
	players     map[string]*PluginInstance
	hosts       map[string]PlayerHost
	generation  uint64
	revision    string
	withdrawn   bool
	bindings    []apiBinding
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
	issues            map[string]discoveryProblem
	optionalGrants    map[string]permissionGrants
	updates           updateState
}

func NewManager(dir string, opts InstanceOptions) (*Manager, error) {
	m, err := DiscoverManager(dir, opts)
	if err != nil {
		return nil, err
	}
	if err := m.RestoreInstalled(); err != nil {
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
	if err := m.registerProviders(opts.BuiltinProviders); err != nil {
		return nil, err
	}
	m.issues = make(map[string]discoveryProblem)
	if !m.SafeMode {
		m.recoverUpdates()
	}
	if err := m.discoverPackages(); err != nil {
		return nil, err
	}
	for id, p := range m.plugins {
		if !p.Builtin && !p.IsExternal {
			r := m.updateRecord(id)
			p.withdrawn = r.Withdrawn[r.Digest]
		}
	}
	// Native providers must be attached before the first playback or scan,
	// including when JavaScript startup is deferred.
	for _, id := range m.builtinIDs {
		if p := m.plugins[id]; p != nil && p.provider != nil {
			if err := m.startProvider(p); err != nil {
				m.report(id, "startup", err)
			}
		}
	}
	return m, nil
}

// RestoreInstalled prepares installed plugins once the application hosts are available.
func (m *Manager) RestoreInstalled() error {
	m.activationMu.Lock()
	defer m.activationMu.Unlock()
	if err := m.restoreDevelopment(); err != nil {
		return err
	}
	h := m.HostProfile()
	m.mu.Lock()
	var ids []string
	for id, p := range m.plugins {
		if !p.nativeBuiltin() {
			p.Compatibility = m.checkCompatibilityLocked(p.Manifest, h, false)
			ids = append(ids, id)
		}
	}
	m.mu.Unlock()
	sort.Strings(ids)
	for _, id := range ids {
		if err := m.activate(id, false); err != nil {
			m.report(id, "startup", err)
		}
	}
	return nil
}

func (m *Manager) instanceOptions(p *ManagedPlugin, host PlayerHost) (InstanceOptions, error) {
	m.mu.Lock()
	opts := m.opts
	opts.permissionOwner = p
	opts.Manifest = p.activeManifest()
	m.mu.Unlock()
	opts.State = p.stateHub
	opts.prefs = p.prefs
	opts.Diag = m.DiagLog
	opts.manager = m
	opts.Root = p.Root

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
		opts.Overlay, opts.Sidebar, opts.Window, opts.Menu = opts.HostFactory(opts.Manifest, p.Root, opts.Label)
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

func (m *Manager) startOne(id string, force bool, h HostProfile) (err error) {
	m.mu.Lock()
	p := m.plugins[id]
	if m.closed || p == nil {
		m.mu.Unlock()
		return errors.New("plugin unavailable")
	}
	if p.nativeBuiltin() {
		enabled := p.Available()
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
	if p.Available() && (!force || p.State != StateReadyLazy) {
		m.mu.Unlock()
		return nil
	}
	fresh := !p.Available()
	v := p.Manifest.EffectiveContributions(h, m.grantedPermissionsLocked(id))
	p.effective = &v
	lazy := !force && v.lazy()
	if fresh {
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
			active := p.Available() && p.generation == generation
			m.mu.Unlock()
			if active {
				_ = m.stopPlugin(id)
				m.mu.Lock()
				if !p.Available() && !m.closed {
					p.State = StateFaulted
				}
				m.mu.Unlock()
				m.report(id, "lifecycle", err)
			}
		}
	}()
	if fresh && p.Manifest.BeePlayerAPIVersion == BeePlayerAPIVersionV2 {
		release, e := registerStatic(registrar, v)
		if e != nil {
			return e
		}
		m.mu.Lock()
		if !p.Available() || p.generation != generation {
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
		if !p.Available() || p.generation != generation {
			return errors.New("activation cancelled")
		}
		p.State = StateReadyLazy
		return nil
	}
	globalEntry := p.Manifest.globalScript()
	if globalEntry != "" {
		instance, e := m.newInstance(p, nil)
		if e != nil {
			return e
		}
		m.mu.Lock()
		if m.closed || !p.Available() || p.generation != generation {
			m.mu.Unlock()
			_ = instance.Close()
			return errors.New("plugin stopped during startup")
		}
		p.global = instance
		m.mu.Unlock()
		if e = instance.RunEntry(globalEntry); e != nil {
			return e
		}
	}
	// Recreate registered player hosts after a restart.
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
	if m.closed || !p.Available() || p.generation != generation {
		return errors.New("plugin stopped during startup")
	}
	if err = m.checkBindingsLocked(p); err != nil {
		return err
	}
	p.State = StateActive
	return nil
}

func (m *Manager) stopPlugin(id string) error {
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
	p.State = StateDiscovered
	p.bindings = nil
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
	if m.closed || p == nil || !p.Available() || p.stopping {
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
	if m.closed || !p.Available() || p.generation != generation || p.starting[label] != generation {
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
	linked := p != nil && p.IsExternal
	m.mu.Unlock()
	if linked {
		return m.HotReload(id, ReloadManifest)
	}
	if v2 {
		return m.HotReload(id, ReloadSoft)
	}
	return m.reloadLegacy(id)
}

func (m *Manager) reloadLegacy(id string) error {
	m.activationMu.Lock()
	defer m.activationMu.Unlock()
	m.mu.Lock()
	p := m.plugins[id]
	available := !m.closed && p != nil && (p.Available() || p.State == StateFaulted)
	m.mu.Unlock()
	if !available {
		return errors.New("plugin unavailable")
	}
	if err := m.stopPlugin(id); err != nil {
		return err
	}
	return m.activate(id, false)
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
	m.stopUpdates()
	var err error
	for _, id := range ids {
		err = errors.Join(err, m.stopPlugin(id))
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

// SidebarTabPlugins returns available plugins that declare a sidebar tab.
func (m *Manager) SidebarTabPlugins() []*ManagedPlugin {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]*ManagedPlugin, 0)
	for _, p := range m.plugins {
		if p.Available() && p.Manifest.SidebarTab["name"] != "" {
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
		if p.Available() {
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

// InstallPackage installs a BeePlayer archive.
func (m *Manager) InstallPackage(archive string) (*ManagedPlugin, error) {
	p, _, err := m.ApplyPackage(archive, ApplyOptions{InstalledDigest: "absent"})
	return p, err
}

// Uninstall removes an installed package while keeping its preferences and data.
func (m *Manager) Uninstall(id string) error {
	m.activationMu.Lock()
	defer m.activationMu.Unlock()

	m.mu.Lock()
	p := m.plugins[id]
	if m.closed || p == nil || p.Builtin || p.Development || p.Root == "" || p.IsExternal && p.linkPath == "" {
		m.mu.Unlock()
		return errors.New("installed plugin package unavailable")
	}
	if err := m.inUseLocked(id); err != nil {
		m.mu.Unlock()
		return err
	}
	wasAvailable := p.Available()
	root := p.Root
	if p.IsExternal {
		root = p.linkPath
	}
	m.mu.Unlock()

	if err := m.stopPlugin(id); err != nil {
		if wasAvailable {
			err = errors.Join(err, m.activate(id, false))
		}
		return err
	}
	backup := filepath.Join(m.dir, ".uninstall-"+NewTraceID())
	moved := true
	if err := os.Rename(root, backup); err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			if wasAvailable {
				return errors.Join(err, m.activate(id, false))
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
	err := m.forgetGrantsLocked(id)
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
			if restoreErr := os.Rename(backup, root); restoreErr != nil {
				return errors.Join(err, restoreErr)
			}
		}
		if wasAvailable {
			err = errors.Join(err, m.activate(id, false))
		}
		return err
	}
	m.forgetUpdate(id)
	m.recheckBlocked(id)
	if err := os.RemoveAll(m.updateDir(id)); err != nil {
		return err
	}
	if moved {
		return os.RemoveAll(backup)
	}
	return nil
}
