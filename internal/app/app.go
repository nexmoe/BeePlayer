package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"
	"github.com/nexmoe/BeePlayer/internal/agent"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/download"
	"github.com/nexmoe/BeePlayer/internal/extman"
	"github.com/nexmoe/BeePlayer/internal/ffmpeg"
	"github.com/nexmoe/BeePlayer/internal/gamepad"
	"github.com/nexmoe/BeePlayer/internal/ipc"
	"github.com/nexmoe/BeePlayer/internal/keybind"
	"github.com/nexmoe/BeePlayer/internal/library"
	"github.com/nexmoe/BeePlayer/internal/netutil"
	"github.com/nexmoe/BeePlayer/internal/platform"
	"github.com/nexmoe/BeePlayer/internal/player"
	"github.com/nexmoe/BeePlayer/internal/plugin"
	"github.com/nexmoe/BeePlayer/internal/pluginui"
	"github.com/nexmoe/BeePlayer/internal/sourceplugin"
	"github.com/nexmoe/BeePlayer/internal/subtitle"
	syncpkg "github.com/nexmoe/BeePlayer/internal/sync"
	beeui "github.com/nexmoe/BeePlayer/internal/ui"
	"github.com/nexmoe/BeePlayer/internal/ui/mainwin"
	"github.com/nexmoe/BeePlayer/internal/ui/menu"
	"github.com/nexmoe/BeePlayer/internal/ui/miniplayer"
	"github.com/nexmoe/BeePlayer/internal/ui/settings"
	"github.com/nexmoe/BeePlayer/internal/ui/sidebar"
	"github.com/nexmoe/BeePlayer/internal/ui/welcome"
	"github.com/nexmoe/BeePlayer/internal/ui/windows"
	"github.com/nexmoe/BeePlayer/internal/vfs"
)

type PlayerSession struct {
	Review  *PlayerReviewSession
	Stage   *pluginui.StageState
	Core    *player.Core
	Main    *mainwin.MainWindow
	Sidebar *sidebar.Controller
	Mini    *miniplayer.MiniPlayerWindow

	releaseReviewStream func()
}

// Application owns shared services; creation does not start a native event loop.
type Application struct {
	reviewMu          sync.Mutex
	Review            *ReviewService
	reviewHost        *ReviewCullHost
	reviewOff         func()
	agentMu           sync.Mutex
	agentSvc          *agent.Service
	agentMCPURL       string
	Config            *config.Store
	History           *config.HistoryStore
	Filters           *config.FilterStore
	Secrets           *config.SecretsStore
	Keybinds          *keybind.Manager
	Subtitles         *subtitle.Registry
	YTDLP             *subtitle.YTDLPManager
	FFmpeg            *ffmpeg.Controller
	ThumbnailCache    *ffmpeg.ThumbnailCache
	CacheManager      *ffmpeg.CacheManager
	Hardware          platform.HardwareProbe
	Extras            platform.PlatformExtras
	Positioner        *platform.WindowPositioner
	Plugins           *plugin.Manager
	SafeMode          bool
	PluginSlots       *pluginui.SlotRegistry
	PluginSDUI        *pluginui.SDUISurfaceStore
	PluginSurfaces    *pluginui.SurfacePool
	PluginThemes      *pluginui.ThemeManager
	PluginWindows     *pluginui.WindowManager
	PluginDevTools    map[string]*windows.PluginDevToolWindow
	pluginHosts       *pluginHostsV2
	sourcePluginSetup sync.Mutex
	devPrefOff        func()
	mcpHTTP           desktopMCP
	Players           *player.Manager
	IPC               *ipc.Server
	SystemSync        *player.SystemSync
	Menu              *menu.MenuController
	PluginMenus       *menu.PluginMenuRegistry
	Actions           beeui.AppActions
	Sessions          map[int]*PlayerSession
	overlayMu         sync.RWMutex
	overlays          map[string][]*pluginWebHost
	gamepadManager    *gamepad.Manager
	bigScreen         bigScreenState
	uiReady           bool
	WelcomeWindow     *welcome.WelcomeWindow
	VFSRegistry       *vfs.Registry
	VFSGateway        *vfs.Gateway
	LibraryDB         *library.DB
	Library           *library.Service
	Downloads         *download.Manager
	DownloadResolver  *download.Resolver
	ExtMan            *extman.Manager
	CloudSync         *syncpkg.Service
	media             mediaPlatform
	SettingsWindow    *settings.SettingsWindow
	InspectorWindow   *windows.InspectorWindow
	VideoFilterWindow *windows.FilterWindow
	AudioFilterWindow *windows.FilterWindow
	HistoryWindow     *windows.HistoryWindow
	OpenURLWindow     *windows.OpenURLWindow
	SubChooseWindow   *windows.SubChooseWindow
	LogWindow         *windows.LogWindow
	AboutWindow       *windows.AboutWindow
	GuideWindow       *windows.GuideWindow
	dataDir           string
	menuOff           func()
	cachePrefOff      func()
	updatePrefOff     func()
	langPrefOff       func()
	themePrefOff      func()
	localeOff         func()
	proxyPrefOff      func()
	suppressedLaunch  map[string]int
	closing           atomic.Bool
	shutdown          sync.Once
	shutdownErr       error
}

// NewApplication loads persistent state from dir and prepares shared services.
func NewApplication(dir string) (*Application, error) {
	return newApplication(dir, os.Getenv("BEEPLAYER_SAFE_MODE") == "1")
}

func newApplication(dir string, safeMode bool) (*Application, error) {
	if dir == "" {
		return nil, fmt.Errorf("application data directory is empty")
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, fmt.Errorf("create application data directory: %w", err)
	}
	cfg, err := config.OpenStore(filepath.Join(dir, "preferences.json"))
	if err != nil {
		return nil, err
	}
	history, err := config.OpenHistoryStore(filepath.Join(dir, "history.json"))
	if err != nil {
		return nil, err
	}
	cache, err := ffmpeg.NewConfiguredThumbnailCache(cfg)
	if err != nil {
		return nil, err
	}
	proxyPrefOff := netutil.BindProxyPreference(func() string { return cfg.String(config.KeyHttpProxy) })
	opts := plugin.InstanceOptions{
		IncludeStudio: true,
		DataDir:       filepath.Join(dir, "plugin-data"), TempDir: filepath.Join(dir, "plugin-tmp"),
		LogsDir: filepath.Join(dir, "logs", "plugins"), SafeMode: safeMode,
	}
	if Version != "dev" {
		opts.BeePlayerVersion = Version
	}
	builtins := sourceplugin.Builtins(cfg, dir)
	plugins, err := plugin.DiscoverManager(filepath.Join(dir, "plugins"), opts, builtins...)
	if safeMode && err != nil {
		// A broken manifest or dev symlink must not block a recovery launch.
		// Discover an empty registry without changing the user's installation.
		empty, e := os.MkdirTemp(dir, ".plugin-recovery-*")
		if e != nil {
			proxyPrefOff()
			return nil, errors.Join(err, e)
		}
		defer os.Remove(empty)
		plugins, err = plugin.DiscoverManager(empty, opts, builtins...)
	}
	if err != nil {
		proxyPrefOff()
		return nil, err
	}
	a := &Application{Config: cfg, History: history, Filters: config.NewFilterStore(cfg), Secrets: config.NewSecretsStore(secretsServiceName()), Keybinds: keybind.NewManager(filepath.Join(dir, "keybindings")), Subtitles: subtitle.NewRegistry(subtitle.NewShooterProvider("", nil), subtitle.NewAssrtProvider("", "", nil), subtitle.NewOpenSubProvider("", "", "BeePlayer", nil)), YTDLP: &subtitle.YTDLPManager{DataDir: dir}, FFmpeg: ffmpeg.NewController(), ThumbnailCache: cache, CacheManager: cache.Manager(), Hardware: platform.NewHardwareProbe(), Extras: platform.NewPlatformExtras(), Positioner: platform.NewWindowPositioner(), Plugins: plugins, Sessions: make(map[int]*PlayerSession), overlays: make(map[string][]*pluginWebHost), dataDir: dir, media: mediaPlatform{activity: make(chan struct{}, 1)}}
	a.SafeMode = safeMode
	a.initPluginUI()
	a.proxyPrefOff = proxyPrefOff
	a.bindThumbnailCacheLimit()
	a.PluginMenus = menu.NewPluginMenuRegistry(func() {
		if a.Menu != nil {
			a.Menu.Refresh()
		}
	})
	a.Players = player.NewManager(player.ManagerDeps{Config: a.Config, History: a.History, Filters: a.Filters, Keybinds: a.Keybinds, Subtitles: a.Subtitles, YTDLP: a.YTDLP, FFmpeg: a.FFmpeg, ThumbnailCache: a.ThumbnailCache, WatchLaterDir: filepath.Join(dir, "watch_later"), Plugins: a.Plugins, Hardware: a.Hardware, Extras: a.Extras, OnPlaybackState: a.signalMediaActivity})
	a.Plugins.SetOptions(func(o *plugin.InstanceOptions) {
		a.pluginHosts.wire(o)
		o.Global = a.Players
		o.Subtitle = &player.SubtitlePluginHost{Registry: a.Subtitles}
		o.Utility = &pluginUtilityHost{app: a}
		o.HostFactory = a.makePluginHosts
		o.Scraper = scraperHost{app: a}
		o.Source = sourceHost{app: a}
		o.Danmaku = danmakuHost{app: a}
		o.Library = detailHost{app: a}
	})
	if !safeMode {
		// An installed OpenStream 2.0.0 still calls the removed HTTP global.
		// Upgrade the bundle independently of the user's enabled setting.
		mediaWarning("migrate OpenStream", sourceplugin.Store().MigrateBundled(context.Background(), "org.beeplayer.openstream", "2.0.0", a.Plugins))
	}
	if err := a.Plugins.RestoreEnabled(); err != nil && !safeMode {
		_ = a.Shutdown()
		return nil, err
	}
	return a, nil
}

func secretsServiceName() string {
	if mygo.IsDev() {
		return "io.beeplayer.app.dev"
	}
	return "io.beeplayer.app"
}

func (a *Application) subtitleCacheDir() string {
	// The Utilities page clears this directory recursively. Keep downloads in
	// their own subdirectory even when the user selects a shared folder.
	return filepath.Join(config.ConfiguredStorageFolder(a.Config, config.StorageSubtitles), "online")
}

// Shutdown stops IPC and playback before closing plugin instances. It is idempotent.
func (a *Application) Shutdown() error {
	a.shutdown.Do(func() {
		a.closing.Store(true)
		a.stopBigScreen()
		a.closeMCPHTTP()
		if a.devPrefOff != nil {
			a.devPrefOff()
		}
		if a.IPC != nil {
			a.shutdownErr = errors.Join(a.shutdownErr, a.IPC.Close())
		}
		a.agentMu.Lock()
		svc := a.agentSvc
		a.agentSvc = nil
		a.agentMu.Unlock()
		if svc != nil {
			a.shutdownErr = errors.Join(a.shutdownErr, svc.Close())
		}
		if a.menuOff != nil {
			a.menuOff()
		}
		if a.cachePrefOff != nil {
			a.cachePrefOff()
		}
		if a.updatePrefOff != nil {
			a.updatePrefOff()
		}
		if a.langPrefOff != nil {
			a.langPrefOff()
		}
		if a.themePrefOff != nil {
			a.themePrefOff()
		}
		if a.localeOff != nil {
			a.localeOff()
		}
		if a.SystemSync != nil {
			a.SystemSync.Close()
		}
		a.stopReviewSessions()
		if a.Players != nil {
			a.Players.ShutdownAll(10 * time.Second)
		}
		if a.proxyPrefOff != nil {
			defer a.proxyPrefOff()
		}
		if a.pluginHosts != nil {
			a.pluginHosts.stop()
		}
		a.shutdownErr = errors.Join(a.shutdownErr, a.closeReviewService(), a.closeMediaPlatform())
		if a.Plugins != nil {
			a.shutdownErr = errors.Join(a.shutdownErr, a.Plugins.Close())
		}
	})
	return a.shutdownErr
}
