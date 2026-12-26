package plugin

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
)

type ManagedPlugin struct {
	Manifest   Manifest
	Root       string
	IsExternal bool
	Enabled    bool
	hub        *MessageHub
	global     *PluginInstance
	players    map[string]*PluginInstance
	hosts      map[string]PlayerHost
	generation uint64
	starting   map[string]uint64
	pending    sync.WaitGroup
	stopping   bool
	stopped    chan struct{}
}
type Manager struct {
	mu      sync.Mutex
	dir     string
	opts    InstanceOptions
	plugins map[string]*ManagedPlugin
	closed  bool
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
func DiscoverManager(dir string, opts InstanceOptions) (*Manager, error) {
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	m := &Manager{dir: dir, opts: opts, plugins: map[string]*ManagedPlugin{}}
	for _, entry := range entries {
		external := strings.HasSuffix(entry.Name(), ".iinaplugin-dev")
		if !external && (!entry.IsDir() || !strings.HasSuffix(entry.Name(), ".iinaplugin")) {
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
		file, err := os.Open(filepath.Join(root, "Info.json"))
		if err != nil {
			return nil, err
		}
		manifest, err := ParseManifest(file)
		file.Close()
		if err != nil {
			return nil, err
		}
		if m.plugins[manifest.Identifier] != nil {
			return nil, fmt.Errorf("duplicate plugin identifier %s", manifest.Identifier)
		}
		m.plugins[manifest.Identifier] = &ManagedPlugin{Manifest: manifest, Root: root, IsExternal: external, hub: &MessageHub{}, players: map[string]*PluginInstance{}, hosts: map[string]PlayerHost{}, starting: map[string]uint64{}}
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
	for id, on := range state {
		if on && m.plugins[id] != nil {
			if err := m.Enable(id); err != nil {
				return err
			}
		}
	}
	return nil
}

func (m *Manager) instanceOptions(p *ManagedPlugin, host PlayerHost) (InstanceOptions, error) {
	m.mu.Lock()
	opts := m.opts
	m.mu.Unlock()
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
	opts.DataDir = filepath.Join(m.dir, ".data", p.Manifest.Identifier)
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
	state := map[string]bool{}
	for id, p := range m.plugins {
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
func (m *Manager) Enable(id string) (err error) {
	m.mu.Lock()
	p := m.plugins[id]
	if m.closed || p == nil {
		m.mu.Unlock()
		return errors.New("plugin unavailable")
	}
	if p.stopping {
		m.mu.Unlock()
		return errors.New("plugin is stopping")
	}
	if p.Enabled {
		m.mu.Unlock()
		return nil
	}
	p.Enabled = true
	p.generation++
	generation := p.generation
	p.pending.Add(1)
	m.mu.Unlock()
	defer func() {
		p.pending.Done()
		if err != nil {
			m.mu.Lock()
			active := p.Enabled && p.generation == generation
			m.mu.Unlock()
			if active {
				_ = m.Disable(id)
			}
		}
	}()
	globalEntry := p.Manifest.GlobalEntry
	if p.Manifest.backendOnly() {
		globalEntry = p.Manifest.Entry
	}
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
	return m.saveLocked()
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
		err = m.saveLocked()
	}
	m.mu.Unlock()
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
	m.mu.Lock()
	closed := m.closed
	m.mu.Unlock()
	if closed {
		return errors.New("manager closed")
	}
	return m.stopPlugin(id, true)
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
	if p.Manifest.backendOnly() {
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
	delete(p.starting, label)
	p.players[label] = instance
	m.mu.Unlock()
	if err = instance.RunEntry(p.Manifest.Entry); err != nil {
		m.mu.Lock()
		if p.players[label] == instance {
			delete(p.players, label)
			delete(p.hosts, label)
		}
		m.mu.Unlock()
		_ = instance.Close()
		return err
	}
	if instance.opts.Window != nil {
		instance.Emit("iina.window-loaded")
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

// Plugins returns a snapshot slice of all discovered managed plugins.
func (m *Manager) Plugins() []*ManagedPlugin {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]*ManagedPlugin, 0, len(m.plugins))
	for _, p := range m.plugins {
		out = append(out, p)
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
			out = append(out, p)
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
		fn(&m.opts)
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

// InstallPackage installs and discovers an IINA archive without activating it.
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
	p := &ManagedPlugin{Manifest: manifest, Root: root, hub: &MessageHub{}, players: map[string]*PluginInstance{}, hosts: map[string]PlayerHost{}, starting: map[string]uint64{}}
	m.plugins[manifest.Identifier] = p
	return p, nil
}
