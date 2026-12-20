package app

import (
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/ffmpeg"
	"github.com/nexmoe/BeePlayer/internal/ipc"
	"github.com/nexmoe/BeePlayer/internal/keybind"
	"github.com/nexmoe/BeePlayer/internal/netutil"
	"github.com/nexmoe/BeePlayer/internal/platform"
	"github.com/nexmoe/BeePlayer/internal/player"
	"github.com/nexmoe/BeePlayer/internal/plugin"
	"github.com/nexmoe/BeePlayer/internal/subtitle"
	beeui "github.com/nexmoe/BeePlayer/internal/ui"
	"github.com/nexmoe/BeePlayer/internal/ui/mainwin"
	"github.com/nexmoe/BeePlayer/internal/ui/menu"
	"github.com/nexmoe/BeePlayer/internal/ui/miniplayer"
	"github.com/nexmoe/BeePlayer/internal/ui/settings"
	"github.com/nexmoe/BeePlayer/internal/ui/sidebar"
	"github.com/nexmoe/BeePlayer/internal/ui/windows"
)

type PlayerSession struct {
	Core    *player.Core
	Main    *mainwin.MainWindow
	Sidebar *sidebar.Controller
	Mini    *miniplayer.MiniPlayerWindow
}

// Application owns shared services; creation does not start a native event loop.
type Application struct {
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
	Players           *player.Manager
	IPC               *ipc.Server
	SystemSync        *player.SystemSync
	Menu              *menu.MenuController
	PluginMenus       *menu.PluginMenuRegistry
	Actions           beeui.AppActions
	Sessions          map[int]*PlayerSession
	overlayMu         sync.RWMutex
	overlays          map[string][]*pluginWebHost
	uiReady           bool
	InitialWindow     *windows.InitialWindow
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
	shutdown          sync.Once
	shutdownErr       error
}

// NewApplication loads persistent state from dir and prepares shared services.
func NewApplication(dir string) (*Application, error) {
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
	plugins, err := plugin.NewManager(filepath.Join(dir, "plugins"), plugin.InstanceOptions{DataDir: filepath.Join(dir, "plugin-data"), TempDir: filepath.Join(dir, "plugin-tmp")})
	if err != nil {
		proxyPrefOff()
		return nil, err
	}
	a := &Application{Config: cfg, History: history, Filters: config.NewFilterStore(cfg), Secrets: config.NewSecretsStore("io.beeplayer.app"), Keybinds: keybind.NewManager(filepath.Join(dir, "keybindings")), Subtitles: subtitle.NewRegistry(subtitle.NewShooterProvider("", nil), subtitle.NewAssrtProvider("", "", nil), subtitle.NewOpenSubProvider("", "", "BeePlayer", nil)), YTDLP: &subtitle.YTDLPManager{DataDir: dir}, FFmpeg: ffmpeg.NewController(), ThumbnailCache: cache, CacheManager: cache.Manager(), Hardware: platform.NewHardwareProbe(), Extras: platform.NewPlatformExtras(), Positioner: platform.NewWindowPositioner(), Plugins: plugins, Sessions: make(map[int]*PlayerSession), overlays: make(map[string][]*pluginWebHost), dataDir: dir}
	a.proxyPrefOff = proxyPrefOff
	a.bindThumbnailCacheLimit()
	a.PluginMenus = menu.NewPluginMenuRegistry(func() {
		if a.Menu != nil {
			a.Menu.Refresh()
		}
	})
	a.Players = player.NewManager(player.ManagerDeps{Config: a.Config, History: a.History, Filters: a.Filters, Keybinds: a.Keybinds, Subtitles: a.Subtitles, YTDLP: a.YTDLP, FFmpeg: a.FFmpeg, ThumbnailCache: a.ThumbnailCache, WatchLaterDir: filepath.Join(dir, "watch_later"), Plugins: a.Plugins, Hardware: a.Hardware, Extras: a.Extras})
	a.Plugins.SetOptions(func(o *plugin.InstanceOptions) {
		o.Global = a.Players
		o.Subtitle = &player.SubtitlePluginHost{Registry: a.Subtitles}
		o.Utility = &pluginUtilityHost{app: a}
		o.HostFactory = a.makePluginHosts
	})
	return a, nil
}

func (a *Application) subtitleCacheDir() string {
	// The Utilities page clears this directory recursively. Keep downloads in
	// their own subdirectory even when the user selects a shared folder.
	return filepath.Join(config.ConfiguredStorageFolder(a.Config, config.StorageSubtitles), "online")
}

// Shutdown stops IPC and playback before closing plugin instances. It is idempotent.
func (a *Application) Shutdown() error {
	a.shutdown.Do(func() {
		if a.IPC != nil {
			a.shutdownErr = a.IPC.Close()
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
		if a.Players != nil {
			a.Players.ShutdownAll(10 * time.Second)
		}
		if a.proxyPrefOff != nil {
			defer a.proxyPrefOff()
		}
		if a.Plugins != nil {
			if err := a.Plugins.Close(); a.shutdownErr == nil {
				a.shutdownErr = err
			}
		}
	})
	return a.shutdownErr
}
