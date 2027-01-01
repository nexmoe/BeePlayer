package player

import (
	"context"
	"maps"
	"sync"
	"time"

	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/ffmpeg"
	"github.com/nexmoe/BeePlayer/internal/keybind"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/mpv"
	"github.com/nexmoe/BeePlayer/internal/platform"
	"github.com/nexmoe/BeePlayer/internal/plugin"
	"github.com/nexmoe/BeePlayer/internal/subtitle"
)

// ManagerDeps are shared by the entire player pool. NewMPV creates one independent controller per core.
type ManagerDeps struct {
	Config                        *config.Store
	History                       *config.HistoryStore
	Filters                       *config.FilterStore
	Keybinds                      *keybind.Manager
	Subtitles                     *subtitle.Registry
	DataDir                       string
	Resolver                      plugin.StreamResolver
	FFmpeg                        *ffmpeg.Controller
	ThumbnailCache                *ffmpeg.ThumbnailCache
	LoadArtwork                   func(ctx context.Context, key string) ([]byte, error)
	WatchLaterDir                 string
	Plugins                       *plugin.Manager
	PluginIDs                     []string
	Hardware                      platform.HardwareProbe
	Extras                        platform.PlatformExtras
	NewMPV                        func() *mpv.Controller
	OnAudioLoaded                 func(*Core, string)
	OnPlaybackClose               func(*Core)
	OnPlaybackState               func()
	CopyScreenshot                func([]byte) error
	PrepareSubtitleProvider       func(context.Context) error
	OnAutomaticSubtitles          func(context.Context, *Core, string, []subtitle.Candidate)
	PrepareOnlineSubtitleProvider func(context.Context, subtitle.Provider) error
	ResolveSubtitleEnglishTitle   func(context.Context, subtitle.SearchRequest) (title string, year int)
	OnlineSubtitleCacheDir        func() string
	OnOnlineSubtitleResults       func(context.Context, *Core, string, subtitle.SearchResult)
}
type Manager struct {
	Deps             ManagerDeps
	mu               sync.RWMutex
	cores            []*Core
	active, last     *Core
	nextID           int
	nextListener     uint64
	created, changed map[uint64]func(*Core)
}

func NewManager(deps ManagerDeps) *Manager {
	if deps.Config == nil {
		deps.Config, _ = config.OpenStore("")
	}
	if deps.NewMPV == nil {
		load := sync.OnceValues(func() (*mpv.Library, error) { return mpv.LoadLibrary() })
		deps.NewMPV = func() *mpv.Controller {
			return mpv.NewLazyNativeController(load)
		}
	}
	return &Manager{Deps: deps, created: map[uint64]func(*Core){}, changed: map[uint64]func(*Core){}}
}
func (m *Manager) All() []*Core {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return append([]*Core(nil), m.cores...)
}
func (m *Manager) First() *Core {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if len(m.cores) == 0 {
		return nil
	}
	return m.cores[0]
}
func (m *Manager) Active() *Core     { m.mu.RLock(); defer m.mu.RUnlock(); return m.active }
func (m *Manager) LastActive() *Core { m.mu.RLock(); defer m.mu.RUnlock(); return m.last }
func (m *Manager) SetActive(c *Core) {
	m.mu.Lock()
	if c != nil {
		found := false
		for _, v := range m.cores {
			if v == c {
				found = true
				break
			}
		}
		if !found {
			m.mu.Unlock()
			return
		}
	}
	if m.active == c {
		m.mu.Unlock()
		return
	}
	m.active = c
	if c != nil {
		m.last = c
	}
	fs := make([]func(*Core), 0, len(m.changed))
	for _, f := range m.changed {
		fs = append(fs, f)
	}
	m.mu.Unlock()
	for _, f := range fs {
		f(c)
	}
}
func (m *Manager) NewPlayerCore() *Core {
	return m.NewPlayerCoreWithOptions(nil)
}

// NewPlayerCoreWithOptions creates a session with options set before mpv starts.
func (m *Manager) NewPlayerCoreWithOptions(options map[string]string) *Core {
	m.mu.Lock()
	m.nextID++
	id := m.nextID
	m.mu.Unlock()
	var controller *mpv.Controller
	if m.Deps.NewMPV != nil {
		controller = m.Deps.NewMPV()
	}
	c := NewCore(id, CoreDeps{MPV: controller, Config: m.Deps.Config, PreInitOptions: maps.Clone(options)})
	c.manager = m
	c.Info.onStateChange = m.Deps.OnPlaybackState
	c.bindPlaylistHistorySubscription()
	m.mu.Lock()
	m.cores = append(m.cores, c)
	fs := make([]func(*Core), 0, len(m.created))
	for _, f := range m.created {
		fs = append(fs, f)
	}
	m.mu.Unlock()
	if len(m.Deps.PluginIDs) > 0 && c.Start() == nil {
		for _, id := range m.Deps.PluginIDs {
			_ = c.AttachPlugin(id)
		}
	}
	for _, f := range fs {
		f(c)
	}
	m.SetActive(c)
	return c
}
func (m *Manager) ActiveOrNew() *Core {
	if c := m.Active(); c != nil && c.Info.published().State != model.StateShutDown {
		return c
	}
	return m.NewPlayerCore()
}
func (m *Manager) ActiveOrNewForMenuAction(alt bool) *Core {
	if alt {
		return m.NewPlayerCore()
	}
	return m.ActiveOrNew()
}
func (m *Manager) forEachCore(fn func(*Core)) {
	m.mu.RLock()
	for _, c := range m.cores {
		fn(c)
	}
	m.mu.RUnlock()
}
func (m *Manager) NonIdle() []*Core {
	m.mu.RLock()
	out := make([]*Core, 0, len(m.cores))
	for _, c := range m.cores {
		s := c.Info.published().State
		if s != model.StateIdle && s != model.StateShuttingDown && s != model.StateShutDown {
			out = append(out, c)
		}
	}
	m.mu.RUnlock()
	return out
}

// PlayingURL finds an existing session for an explicit media open.
func (m *Manager) PlayingURL(location string) *Core {
	identity := mediaIdentity(location)
	for _, c := range m.NonIdle() {
		if mediaIdentity(c.Info.published().CurrentURL) == identity {
			return c
		}
	}
	return nil
}

func (m *Manager) OpenURLs(urls []string, invert bool) int {
	if len(urls) == 0 {
		return 0
	}
	newWindow := m.Deps.Config.Bool(config.KeyAlwaysOpenInNewWindow) != invert
	if !newWindow {
		return m.ActiveOrNew().OpenURLs(urls)
	}
	if len(urls) > 1 && m.Deps.Config.Bool(config.KeyGroupSimultaneousOpensInPlaylist) {
		return m.NewPlayerCore().OpenURLs(urls)
	}
	n := 0
	for _, u := range urls {
		if !m.Deps.Config.Bool(config.KeyAllowDuplicatePlayers) {
			if existing := m.PlayingURL(u); existing != nil {
				m.SetActive(existing)
				continue
			}
		}
		n += m.NewPlayerCore().OpenURLs([]string{u})
	}
	return n
}
func (m *Manager) ShutdownAll(timeout time.Duration) {
	done := make(chan struct{})
	go func() {
		var wg sync.WaitGroup
		for _, c := range m.All() {
			wg.Go(c.Shutdown)
		}
		wg.Wait()
		close(done)
	}()
	if timeout <= 0 {
		<-done
		return
	}
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case <-done:
	case <-timer.C:
	}
}
func (m *Manager) listen(created bool, f func(*Core)) func() {
	if f == nil {
		return func() {}
	}
	m.mu.Lock()
	m.nextListener++
	id := m.nextListener
	var table map[uint64]func(*Core)
	if created {
		table = m.created
	} else {
		table = m.changed
	}
	table[id] = f
	m.mu.Unlock()
	var once sync.Once
	return func() { once.Do(func() { m.mu.Lock(); delete(table, id); m.mu.Unlock() }) }
}
func (m *Manager) OnCoreCreated(f func(*Core)) func()   { return m.listen(true, f) }
func (m *Manager) OnActiveChanged(f func(*Core)) func() { return m.listen(false, f) }
