package player

import (
	"errors"
	"fmt"
	"runtime"
	"sync"

	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/mpv"
	"github.com/nexmoe/BeePlayer/internal/plugin"
)

var _ plugin.PlayerHost = (*Core)(nil)
var _ plugin.GlobalHost = (*Manager)(nil)

func (c *Core) Label() string { return fmt.Sprintf("player-%d", c.ID) }
func (c *Core) Open(path string) error {
	if c.OpenURLs([]string{path}) != 1 {
		return errors.New("player: unable to open media")
	}
	return nil
}
func (c *Core) OSD(text string) error { c.osd(model.OSDCustom, text); return nil }
func (c *Core) Chapters() ([]map[string]any, error) {
	chapters := c.Info.published().Chapters
	out := make([]map[string]any, len(chapters))
	for i, v := range chapters {
		out[i] = map[string]any{"index": v.Index, "title": v.Title, "time": v.Time}
	}
	return out, nil
}
func (c *Core) SetUIVisibility(v bool) error {
	if c.UIVisibility == nil {
		return errors.New("player: UI visibility host unavailable")
	}
	return c.UIVisibility(v)
}
func (c *Core) History() (any, error) {
	if c.manager == nil || c.manager.Deps.History == nil {
		return []model.HistoryEntry{}, nil
	}
	return c.manager.Deps.History.Entries(), nil
}
func (c *Core) PlaylistList() ([]map[string]any, error) {
	items := c.Info.published().Playlist
	out := make([]map[string]any, len(items))
	for i, v := range items {
		out[i] = map[string]any{"filename": v.Filename, "title": v.Title, "isCurrent": v.IsCurrent, "isPlaying": v.IsPlaying, "duration": v.Duration}
	}
	return out, nil
}
func (c *Core) PlaylistAdd(v string) error  { return c.AppendToPlaylist(v) }
func (c *Core) PlaylistRemove(i int) error  { return c.RemovePlaylistItem(i) }
func (c *Core) PlaylistMove(a, b int) error { return c.MovePlaylistItem(a, b) }
func (c *Core) PlaylistPlay(i int) error    { return c.PlayPlaylistIndex(i) }
func (c *Core) PlaylistPrevious() error     { return c.PlaylistPrev() }
func (c *Core) GetFlag(n string) (bool, error) {
	if err := c.requireMPV(); err != nil {
		return false, err
	}
	return c.MPV.GetFlag(n)
}
func (c *Core) GetNumber(n string) (float64, error) {
	if err := c.requireMPV(); err != nil {
		return 0, err
	}
	return c.MPV.GetDouble(n)
}
func (c *Core) GetString(n string) (string, error) {
	if err := c.requireMPV(); err != nil {
		return "", err
	}
	return c.MPV.GetString(n)
}
func (c *Core) GetNative(n string) (any, error) {
	if err := c.requireMPV(); err != nil {
		return nil, err
	}
	return c.MPV.GetNode(n)
}
func (c *Core) Set(n string, v any) error {
	if err := c.requireMPV(); err != nil {
		return err
	}
	switch x := v.(type) {
	case bool:
		return c.MPV.SetFlag(n, x)
	case string:
		return c.MPV.SetString(n, x)
	case int:
		return c.MPV.SetInt(n, int64(x))
	case int64:
		return c.MPV.SetInt(n, x)
	case float64:
		return c.MPV.SetDouble(n, x)
	default:
		return c.MPV.SetNode(n, v)
	}
}
func (c *Core) Command(name string, args []string) error {
	if err := c.requireMPV(); err != nil {
		return err
	}
	return c.MPV.Command(append([]string{name}, args...)...)
}
func (c *Core) AddHook(name string, priority int, cb func(func())) (func(), error) {
	if err := c.requireMPV(); err != nil {
		return nil, err
	}
	c.eventMu.Lock()
	c.hookNext++
	owner := fmt.Sprintf("%s-hook-%d", c.Label(), c.hookNext)
	if c.hookOwners == nil {
		c.hookOwners = map[string]struct{}{}
	}
	c.hookOwners[owner] = struct{}{}
	c.eventMu.Unlock()
	if c.MPV.AddHook(owner, name, priority, cb) == 0 {
		c.eventMu.Lock()
		delete(c.hookOwners, owner)
		c.eventMu.Unlock()
		return nil, errors.New("player: could not register hook")
	}
	var once sync.Once
	return func() {
		once.Do(func() { c.MPV.RemoveHooks(owner); c.eventMu.Lock(); delete(c.hookOwners, owner); c.eventMu.Unlock() })
	}, nil
}
func (c *Core) RemoveHooks() {
	c.eventMu.Lock()
	owners := c.hookOwners
	c.hookOwners = nil
	c.eventMu.Unlock()
	if c.MPV != nil {
		for owner := range owners {
			c.MPV.RemoveHooks(owner)
		}
	}
}
func (c *Core) Subscribe(f func(string, ...any)) func() {
	if f == nil {
		return func() {}
	}
	c.eventMu.Lock()
	if c.events == nil {
		c.events = map[uint64]func(string, ...any){}
	}
	c.eventNext++
	id := c.eventNext
	c.events[id] = f
	c.rebuildEventsLocked()
	c.eventMu.Unlock()
	var once sync.Once
	return func() {
		once.Do(func() {
			c.eventMu.Lock()
			delete(c.events, id)
			c.rebuildEventsLocked()
			c.eventMu.Unlock()
		})
	}
}
func (c *Core) rebuildEventsLocked() {
	if len(c.events) == 0 {
		c.eventsSlice = nil
		c.eventsCount.Store(0)
		return
	}
	fs := make([]func(string, ...any), 0, len(c.events))
	for _, f := range c.events {
		fs = append(fs, f)
	}
	c.eventsSlice = fs
	c.eventsCount.Store(int32(len(fs)))
}
func (c *Core) emitEvent(e mpv.Event) {
	if c.eventsCount.Load() == 0 {
		return
	}
	name := ""
	switch e.Type {
	case mpv.EventStartFile:
		name = "mpv.start-file"
	case mpv.EventEndFile:
		name = "mpv.end-file"
	case mpv.EventFileLoaded:
		name = "mpv.file-loaded"
	case mpv.EventPropertyChange:
		name = "mpv.property-change"
	case mpv.EventSeek:
		name = "mpv.seek"
	case mpv.EventPlaybackRestart:
		name = "mpv.playback-restart"
	}
	if name == "" {
		return
	}
	c.eventMu.Lock()
	fs := c.eventsSlice
	c.eventMu.Unlock()
	for _, f := range fs {
		f(name, e.Name, e.Value)
	}
}
func (m *Manager) CreatePlayerInstance(_ map[string]any) (string, error) {
	return m.NewPlayerCore().Label(), nil
}
func (m *Manager) ListPlayerLabels() []string {
	cores := m.All()
	out := make([]string, len(cores))
	for i, c := range cores {
		out[i] = c.Label()
	}
	return out
}

// AttachPlugin loads an enabled plugin for this player.
func (c *Core) AttachPlugin(id string) error {
	if c.manager == nil || c.manager.Deps.Plugins == nil {
		return errors.New("plugin manager unavailable")
	}
	if err := c.Start(); err != nil {
		return err
	}
	return c.AttachPluginHost(id)
}

// AttachPluginHost records ownership without starting mpv. A lazy plugin can
// receive a player while its first media file is still being selected.
func (c *Core) AttachPluginHost(id string) error {
	if c.manager == nil || c.manager.Deps.Plugins == nil {
		return errors.New("plugin manager unavailable")
	}
	c.pluginMu.Lock()
	defer c.pluginMu.Unlock()
	if c.Info.published().State == model.StateShuttingDown || c.Info.published().State == model.StateShutDown {
		return errors.New("player shutting down")
	}
	if _, ok := c.pluginIDs[id]; ok && c.manager.Deps.Plugins.HasPlayerHost(id, c.Label()) {
		return nil
	}
	if err := c.manager.Deps.Plugins.AddPlayer(id, c); err != nil {
		return err
	}
	if c.pluginIDs == nil {
		c.pluginIDs = map[string]struct{}{}
	}
	c.pluginIDs[id] = struct{}{}
	return nil
}
func (c *Core) unloadPlugins() {
	c.pluginMu.Lock()
	ids := c.pluginIDs
	c.pluginIDs = nil
	c.pluginMu.Unlock()
	if c.manager != nil && c.manager.Deps.Plugins != nil {
		for id := range ids {
			_ = c.manager.Deps.Plugins.RemovePlayer(id, c.Label())
		}
	}
}

// PluginUIHosts are supplied by the UI when creating a plugin.Manager.
type PluginUIHosts struct {
	Overlay plugin.OverlayHost
	Sidebar plugin.SidebarHost
	Window  plugin.StandaloneWindowHost
	Menu    plugin.MenuHost
	Utility plugin.UIUtilityHost
}

// InstanceOptions supplies the Wave 1 plugin manager with its UI and player adapters.
func (h PluginUIHosts) InstanceOptions(global plugin.GlobalHost, subtitles plugin.SubtitleHost, input plugin.InputHost) plugin.InstanceOptions {
	return plugin.InstanceOptions{Global: global, Subtitle: subtitles, Input: input, Overlay: h.Overlay, Sidebar: h.Sidebar, Window: h.Window, Menu: h.Menu, Utility: h.Utility}
}
func (c *Core) KeyBindings() map[string]any {
	out := map[string]any{}
	if c.manager == nil || c.manager.Deps.Keybinds == nil {
		return out
	}
	profile := c.manager.Deps.Config.String(config.KeyCurrentInputConfigName)
	list, err := c.manager.Deps.Keybinds.LoadForPlatform(profile, runtime.GOOS)
	if err != nil {
		return out
	}
	for _, b := range list {
		out[b.NormalizedKey] = b.RawAction
	}
	return out
}

var _ plugin.InputHost = (*Core)(nil)

// DispatchPluginInput gives the active plugins for this player a chance to
// consume a keyboard, pointer or wheel event before the caller handles it.
func (c *Core) DispatchPluginInput(ev plugin.InputEvent) bool {
	return c.manager != nil && c.manager.Deps.Plugins != nil &&
		c.manager.Deps.Plugins.DispatchInput(c.Label(), ev)
}

// ScopePlugin gives each plugin its own provider namespace and download roots.
func (h *SubtitlePluginHost) ScopePlugin(id, dataDir, tempDir string) plugin.SubtitleHost {
	if h.PluginID != "" {
		return h
	}
	return &SubtitlePluginHost{Registry: h.Registry, PluginID: id, DataDir: dataDir, TempDir: tempDir}
}
