package app

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/diagnostics"
	"github.com/nexmoe/BeePlayer/internal/ipc"
	"github.com/nexmoe/BeePlayer/internal/logger"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/platform"
	"github.com/nexmoe/BeePlayer/internal/player"
	"github.com/nexmoe/BeePlayer/internal/plugin"
	"github.com/nexmoe/BeePlayer/internal/profile"
	"github.com/nexmoe/BeePlayer/internal/ui/settings"
)

var Version = "dev"
var Commit = "unknown"
var BuildDate = "unknown"

// MyGo embeds the package version even when the build has no BeePlayer ldflags.
func buildVersion() string {
	if Version == "dev" && !mygo.IsDev() {
		if version := mygo.App.Version(); version != "" {
			return version
		}
	}
	return Version
}

// pluginHostVersion resolves the semantic BeePlayer version used for plugin
// compatibility checks. Both production and `mygo dev` app bundles embed the
// configured version in package metadata even when buildVersion() reports "dev".
func pluginHostVersion() string {
	if version := strings.TrimPrefix(strings.TrimSpace(buildVersion()), "v"); version != "" && version != "dev" {
		return version
	}
	if version := strings.TrimPrefix(strings.TrimSpace(mygo.App.Version()), "v"); version != "" && version != "dev" {
		return version
	}
	return ""
}

// RunMain creates the application and runs its event loop on the main thread.
func RunMain(args []string) error {
	started := time.Now()
	if len(args) == 1 && (args[0] == "--version") {
		fmt.Printf("BeePlayer %s (%s, %s)\n", buildVersion(), Commit, BuildDate)
		return nil
	}
	if len(args) == 1 && (args[0] == "--help" || args[0] == "-h") {
		fmt.Println("Usage: beeplayer [--safe-mode] [--tv | --big-screen] [--mpv-OPTION[=VALUE]] [--separate-windows] [--music-mode] [--pip] [files...]")
		return nil
	}
	initMobilePlatform()
	cwd, err := os.Getwd()
	if err != nil {
		if !platform.IsMobile() {
			return err
		}
		cwd = ""
	}
	var piped bool
	if !platform.IsMobile() {
		info, _ := os.Stdin.Stat()
		piped = info != nil && (info.Mode().IsRegular() || info.Mode()&os.ModeNamedPipe != 0)
	}
	request, err := parseArguments(args, cwd, piped)
	if err != nil {
		return err
	}
	dataDir, err := mobileAppDataDir()
	if err != nil {
		return err
	}
	a, err := newApplicationCore(dataDir, safeModeRequested(args))
	if err != nil {
		return err
	}
	a.startupAsync.Store(true)
	return a.runWithDiagnostics(request, started)
}

// Run configures the native lifecycle and blocks in MyGo's main loop.
func (a *Application) Run(initial ipc.OpenRequest) error {
	return a.runWithDiagnostics(initial, time.Now())
}

func (a *Application) runWithDiagnostics(initial ipc.OpenRequest, started time.Time) error {
	if err := registerSurfacePages(); err != nil {
		return err
	}
	if err := registerPluginPages(); err != nil {
		return err
	}
	version := buildVersion()
	if !platform.IsMobile() {
		mygo.App.SetName(profile.DesktopName())
	} else {
		mygo.App.SetName("BeePlayer")
	}
	mygo.App.SetVersion(version)
	a.bindTheme()
	a.bindLanguage()
	if !platform.IsMobile() && !profile.IsDesktopTest() && !mygo.App.RequestSingleInstanceLock() {
		return a.Shutdown()
	}
	if a.startupAsync.Load() {
		// Overlap plugin restoration and SQLite/catalog pre-warming with native
		// AppKit/UIKit launch instead of running them serially before App.Run().
		a.startStartupPlugins()
		go func() {
			if !a.closing.Load() {
				mediaWarning("prewarm media platform", a.ensureMediaPlatform())
			}
		}()
	}
	// Only automated desktop previews should park at the screen edge.
	preview := runtime.GOOS == "darwin" && profile.IsDesktopTest() &&
		len(initial.Files) == 0 && !initial.Stdin && os.Getenv("BEEPLAYER_DEV_WINDOW") != "normal"
	if preview {
		mygo.App.SetActivationPolicy(mygo.ActivationPolicyAccessory)
		var off func()
		off = mygo.App.OnDidBecomeActive(func() {
			// Restore the Dock and menu bar once the user activates the app.
			off()
			mygo.App.SetActivationPolicy(mygo.ActivationPolicyRegular)
		})
		defer off()
	}
	// Only the primary instance may rotate a session or truncate crash.log.
	logsDir := filepath.Join(a.dataDir, "logs")
	log := logger.Default()
	log.SetSessionEvents(true)
	defer log.SetSessionEvents(false)
	if !log.HasFile() {
		if err := log.SetRotatingFile(filepath.Join(logsDir, "beeplayer.log"), 10<<20, 5); err != nil {
			logger.Event(logger.General, logger.LevelError, "app.log_open_failed", logger.Field{Key: "error", Value: err})
		}
	}
	capture, captureErr := diagnostics.InstallCrashCapture(logsDir)
	if captureErr != nil {
		logger.Event(logger.General, logger.LevelError, "crash.install_failed", logger.Field{Key: "error", Value: captureErr})
	}
	watchdog := &diagnostics.Watchdog{
		LogsDir: logsDir,
		Ping:    func(ack func()) { mygo.App.WhenReady(func() { ack() }) },
		StateProvider: func() map[string]any {
			return map[string]any{"version": version, "commit": Commit, "players": a.diagnosticPlayers(true), "dropped_log_writes": log.Dropped()}
		},
	}
	defer watchdog.Stop()
	var shutdownOnce sync.Once
	shutdown := func() {
		shutdownOnce.Do(func() {
			start := time.Now()
			watchdog.Stop()
			err := a.Shutdown()
			logger.Event(logger.General, logger.LevelDebug, "app.shutdown", logger.Field{Key: "duration_ms", Value: time.Since(start).Milliseconds()}, logger.Field{Key: "ok", Value: err == nil})
			_ = log.Close()
		})
	}
	updates := a.configureUpdater(version)
	logger.Default().Logf(logger.General, logger.LevelDebug, "BeePlayer %s commit %s built %s", version, Commit, BuildDate)
	if extras := a.Extras; extras != nil {
		go func() {
			if a.closing.Load() {
				return
			}
			info := extras.SystemInfo()
			if !a.closing.Load() {
				logger.Default().Logf(logger.General, logger.LevelDebug, "BeePlayer system: %+v", info)
			}
		}()
	}
	launching := true
	var launchOpens []func()
	openWhenReady := func(open func()) {
		if launching {
			launchOpens = append(launchOpens, open)
			return
		}
		open()
	}
	// MyGo dispatches to the innermost drop target first. The window handler
	// receives only unclaimed files, including drops on auxiliary windows.
	offDrops := mygo.App.OnWindowCreated(func(win *mygo.Window) {
		if win.Page() == nil {
			win.OnFileDrop(a.handleWindowFileDrop)
		}
	})
	defer offDrops()
	mygo.App.OnOpenFile(func(path string) {
		openWhenReady(func() {
			if !a.consumeLaunch(path) {
				a.openFiles([]string{path}, false)
			}
		})
	})
	mygo.App.OnOpenURL(func(raw string) {
		openWhenReady(func() {
			if a.consumeLaunch(raw) {
				return
			}
			if err := a.HandleURL(raw); err != nil {
				logger.Default().Logf(logger.General, logger.LevelWarning, "open URL: %v", err)
			}
		})
	})
	mygo.App.OnOpenShare(func(share mygo.IncomingShare) {
		if share.URL == "" {
			return
		}
		openWhenReady(func() {
			_, _ = a.openRequest(ipc.OpenRequest{Files: []string{share.URL}})
		})
	})
	mygo.App.OnActivate(func(visible bool) {
		if !launching && !visible {
			a.activate()
		}
	})
	mygo.App.OnWindowAllClosed(func() {
		if platform.IsMobile() {
			return
		}
		if runtime.GOOS != "darwin" || a.Config.Bool(config.KeyQuitWhenNoOpenedWindow) {
			mygo.App.Quit()
		}
	})
	mygo.App.OnSecondInstance(func(args []string, cwd string) {
		req, err := parseArguments(args, cwd, false)
		if err != nil {
			logger.Default().Logf(logger.General, logger.LevelWarning, "arguments: %v", err)
			return
		}
		if len(req.Files) > 0 || req.BigScreen {
			a.suppressLaunch(req.Files)
			mygo.App.WhenReady(func() { a.suppressedLaunch = nil })
			_, err = a.openRequest(req)
			if err != nil {
				logger.Default().Logf(logger.General, logger.LevelWarning, "open: %v", err)
			}
		} else if !launching {
			a.activate()
		}
	})
	offQuit := mygo.App.OnWillQuit(func(*mygo.QuitEvent) { shutdown() })
	defer offQuit()
	offMobile := a.bindMobileLifecycle()
	defer offMobile()
	initMS := time.Since(started).Milliseconds()
	var startErr error
	mygo.App.WhenReady(func() {
		watchdog.Start()
		if err := a.waitStartupPlugins(nil); err != nil && !a.SafeMode {
			startErr = err
			mygo.App.Quit()
			return
		}
		logger.Event(logger.General, logger.LevelDebug, "app.startup",
			logger.Field{Key: "init_ms", Value: initMS}, logger.Field{Key: "ready_ms", Value: time.Since(started).Milliseconds()},
			logger.Field{Key: "version", Value: version}, logger.Field{Key: "commit", Value: Commit})
		a.initializeWindowsWithUpdater(version, Commit, updates)
		if preview && a.WelcomeWindow != nil {
			a.WelcomeWindow.PrepareBackgroundPreview()
		}
		if initial.BigScreen {
			a.SetBigScreenMode(true)
		} else if platform.IsTVOrBigScreen() {
			a.enableTVControls()
		}
		if platform.IsMobile() {
			a.restoreMobileSession(mygo.App.RestoredState())
		}
		if !platform.IsMobile() {
			a.IPC, startErr = ipc.Listen("", func(ctx context.Context, req ipc.OpenRequest, input io.Reader) (ipc.Session, error) {
				var stream *inputStream
				if req.Stdin {
					var err error
					stream, err = newInputStream(input)
					if err != nil {
						return ipc.Session{}, err
					}
					req.Stdin = false
					req.Files = replaceStdin(req.Files, stream.url)
				}
				var session ipc.Session
				var err error
				mygo.RunOnMain(func() { session, err = a.openRequest(req) })
				if stream != nil {
					if err != nil || session.Done == nil {
						stream.Close()
					} else {
						go func() {
							select {
							case <-session.Done:
							case <-ctx.Done():
							}
							stream.Close()
						}()
					}
				}
				return session, err
			})
			if startErr == nil {
				startErr = a.registerDevIPC()
			}
			if startErr != nil {
				mygo.App.Quit()
				return
			}
			if !profile.IsDesktopTest() {
				a.registerMCPHTTP(ipc.Client{})
			}
		}
		// MyGo delivers launch arguments after this WhenReady callback.
		// Process CLI options first, then handle the remaining file and URL events.
		mygo.App.WhenReady(func() {
			var initialStream *inputStream
			if initial.Stdin {
				stream, err := newInputStream(os.Stdin)
				if err != nil {
					startErr = err
					mygo.App.Quit()
					return
				}
				initial.Stdin = false
				initial.Files = replaceStdin(initial.Files, stream.url)
				initialStream = stream
			}
			if len(initial.Files) > 0 {
				a.suppressLaunch(initial.Files)
				session, err := a.openRequest(initial)
				if err != nil {
					logger.Default().Logf(logger.General, logger.LevelWarning, "open: %v", err)
				}
				if initialStream != nil {
					if err != nil || session.Done == nil {
						initialStream.Close()
					} else {
						go func() { <-session.Done; initialStream.Close() }()
					}
				}
			}
			mygo.App.WhenReady(func() {
				launching = false
				for _, open := range launchOpens {
					open()
				}
				launchOpens = nil
				a.suppressedLaunch = nil
				a.activate()
			})
		})
	})
	err := mygo.App.Run()
	shutdown()
	// Keep crash output installed through panic unwinding and native shutdown.
	_ = capture.Close()
	if startErr != nil {
		return startErr
	}
	return err
}

// DiagnosticReport collects only snapshots. It never queries mpv or walks
// the main-thread-only window/session maps.
func (a *Application) DiagnosticReport() diagnostics.DiagnosticReport {
	return diagnostics.BuildReport(buildVersion(), Commit, filepath.Join(a.dataDir, "logs"), a.diagnosticPlayers(false), logger.Default().Entries())
}

func (a *Application) diagnosticPlayers(cachedOnly bool) []diagnostics.PlayerSnapshot {
	if a.Players == nil {
		return nil
	}
	active := a.Players.Active()
	var snapshots []diagnostics.PlayerSnapshot
	for _, core := range a.Players.All() {
		// The UI can be stuck inside a PlaybackInfo update. In a hang dump,
		// rely on the worker's last observation and the lock-free render stats.
		health := diagnostics.PlaybackFor(core)
		state := health.State
		if !cachedOnly {
			state = core.Info.State().String()
		}
		if state == model.StateShutDown.String() || (core != active && (state == "" || state == model.StateIdle.String())) {
			continue
		}
		p := diagnostics.PlayerSnapshot{ID: core.ID, State: state, Active: core == active, Playback: health}
		if core.Engine != nil {
			p.Render = core.Engine.FrameStats()
		}
		snapshots = append(snapshots, p)
	}
	return snapshots
}

func launchKey(raw string) string {
	if u, err := url.Parse(raw); err == nil && u.Scheme == "file" {
		path := filepath.FromSlash(u.Path)
		if runtime.GOOS == "windows" {
			path = strings.TrimPrefix(path, `\`)
		}
		return filepath.Clean(path)
	}
	if filepath.IsAbs(raw) {
		return filepath.Clean(raw)
	}
	return raw
}

func (a *Application) suppressLaunch(files []string) {
	if a.suppressedLaunch == nil {
		a.suppressedLaunch = make(map[string]int)
	}
	for _, file := range files {
		a.suppressedLaunch[launchKey(file)]++
	}
}
func (a *Application) consumeLaunch(raw string) bool {
	key := launchKey(raw)
	if a.suppressedLaunch[key] == 0 {
		return false
	}
	a.suppressedLaunch[key]--
	return true
}

func (a *Application) activate() {
	if a.WelcomeWindow == nil {
		return
	}
	for _, session := range a.Sessions {
		main := session.Main.Window()
		if (main != nil && !main.IsDestroyed()) || session.Mini.IsOpen() {
			return
		}
	}
	a.showWelcome()
}

func (a *Application) openPluginPackage(archivePath string) error {
	// In single-window mode the player covers the embedded Settings page.
	if w := a.WelcomeWindow; w != nil && w.IsPlayerFullScreen() {
		w.MinimizePlayer()
	}
	a.showSettings(settings.PagePlugin)
	if a.SettingsWindow == nil {
		return errors.New("settings window unavailable")
	}
	return a.SettingsWindow.OpenLocalPluginPackage(archivePath)
}

func (a *Application) openRequest(req ipc.OpenRequest) (ipc.Session, error) {
	if req.Stdin {
		return ipc.Session{}, errors.New("streamed stdin is not yet supported")
	}
	if req.MusicMode && req.PIP {
		return ipc.Session{}, errors.New("cannot use music mode and PiP together")
	}
	if req.BigScreen {
		a.SetBigScreenMode(true)
		if len(req.Files) == 0 {
			return ipc.Session{}, nil
		}
	}
	if len(req.Files) == 0 {
		return ipc.Session{}, errors.New("no media specified")
	}
	var pluginFiles, mediaFiles []string
	for _, file := range req.Files {
		if pkg, ok := model.PluginPackagePath(file); ok {
			pluginFiles = append(pluginFiles, pkg)
		} else {
			mediaFiles = append(mediaFiles, file)
		}
	}
	var openErr error
	for _, pkg := range pluginFiles {
		if err := a.openPluginPackage(pkg); err != nil {
			openErr = errors.Join(openErr, err)
		}
	}
	if len(mediaFiles) == 0 {
		return ipc.Session{}, openErr
	}
	req.Files = mediaFiles
	if platform.IsTVOrBigScreen() {
		req.SeparateWindows = false
	}
	var cores []*player.Core
	for index := 0; index < len(req.Files); index++ {
		media := req.Files[index]
		if strings.HasPrefix(media, "beeplayer://") {
			if err := a.HandleURL(media); err != nil {
				return ipc.Session{}, err
			}
			continue
		}
		var core *player.Core
		if len(cores) == 0 || req.SeparateWindows {
			if req.SeparateWindows || len(req.MPVOptions) > 0 {
				core = a.Players.NewPlayerCoreWithOptions(req.MPVOptions)
			} else {
				core = a.coreForOpen(false)
			}
			cores = append(cores, core)
			if a.uiReady {
				if session := a.Sessions[core.ID]; session != nil {
					session.Main.CancelPlaybackPreparation()
				}
			}
			if err := core.Start(); err != nil {
				return ipc.Session{}, err
			}
			batch := []string{media}
			if !req.SeparateWindows {
				for index+1 < len(req.Files) {
					next := req.Files[index+1]
					if strings.HasPrefix(next, "beeplayer://") {
						break
					}
					batch = append(batch, next)
					index++
				}
			}
			if core.OpenURLs(batch) != len(batch) {
				return ipc.Session{}, fmt.Errorf("could not open media batch beginning with %q", media)
			}
			if req.MusicMode && a.Actions.ToggleMusicMode != nil {
				a.Actions.ToggleMusicMode(core)
			} else if req.PIP && a.Actions.TogglePIP != nil {
				a.Actions.TogglePIP(core)
			} else {
				a.presentOpenSession(core)
			}
		} else {
			if err := cores[len(cores)-1].AppendToPlaylist(media); err != nil {
				return ipc.Session{}, err
			}
		}
	}
	if len(cores) == 0 {
		return ipc.Session{}, nil
	}
	done := make(chan struct{})
	var once sync.Once
	var wg sync.WaitGroup
	wg.Add(len(cores))
	for _, c := range cores {
		core := c
		var off func()
		var lock sync.Mutex
		finished := false
		callback := func() {
			st := core.Info.State()
			if st != model.StateIdle && st != model.StateShutDown {
				return
			}
			lock.Lock()
			defer lock.Unlock()
			if !finished {
				finished = true
				wg.Done()
				if off != nil {
					off()
				}
			}
		}
		lock.Lock()
		off = core.Info.OnChange(callback)
		lock.Unlock()
		callback()
	}
	go func() { wg.Wait(); once.Do(func() { close(done) }) }()
	return ipc.Session{ID: fmt.Sprint(cores[0].ID), Done: done}, nil
}

// HandleURL routes a parsed URL to the corresponding BeePlayer surface.
func (a *Application) HandleURL(raw string) error {
	if pkg, ok := model.PluginPackagePath(raw); ok {
		return a.openPluginPackage(pkg)
	}
	request, err := ParseDeepLink(raw)
	if err != nil {
		return err
	}
	if request.PluginID != "" {
		return a.handlePluginLink(request)
	}
	if request.MediaLink != (model.MediaLink{}) {
		return a.openMediaLink(request.MediaLink)
	}
	if pkg, ok := model.PluginPackagePath(request.URL); ok {
		return a.openPluginPackage(pkg)
	}
	options := make(map[string]string)
	for name, value := range request.MPVOptions {
		if plugin.IsSafeMPVOption(name) {
			options[name] = value
		}
	}
	last := a.Players.LastActive()
	if platform.IsTVOrBigScreen() {
		last = a.selectPlaybackCore()
		if request.Enqueue && last != nil && len(last.Info.Snapshot().Playlist) > 0 {
			return last.AppendToPlaylist(request.URL)
		}
	}
	var c *player.Core
	if len(options) > 0 {
		c = a.Players.NewPlayerCoreWithOptions(options)
	} else {
		c = a.coreForOpen(request.NewWindow)
	}
	if err := c.Start(); err != nil {
		return err
	}
	if request.Enqueue && last != nil && len(last.Info.Snapshot().Playlist) > 0 {
		if err := last.AppendToPlaylist(request.URL); err != nil {
			return err
		}
	} else {
		if c.OpenURLs([]string{request.URL}) == 0 {
			return fmt.Errorf("could not open %q", request.URL)
		}
		if platform.IsTVOrBigScreen() {
			a.presentOpenSession(c)
		}
	}
	if request.FullScreen {
		a.session(c).Main.SetFullScreen(true)
	} else if request.PIP {
		a.Actions.TogglePIP(c)
	}
	return nil
}

func replaceStdin(files []string, url string) []string {
	out := make([]string, 0, len(files)+1)
	found := false
	for _, file := range files {
		if file == "-" {
			if !found {
				out = append(out, url)
				found = true
			}
		} else {
			out = append(out, file)
		}
	}
	if !found {
		out = append(out, url)
	}
	return out
}
