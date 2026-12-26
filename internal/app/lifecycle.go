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

	"github.com/egoist/mygo"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/ipc"
	"github.com/nexmoe/BeePlayer/internal/logger"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/player"
	"github.com/nexmoe/BeePlayer/internal/plugin"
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

// RunMain creates the application and runs its event loop on the main thread.
func RunMain(args []string) error {
	if len(args) == 1 && (args[0] == "--version") {
		fmt.Printf("BeePlayer %s (%s, %s)\n", buildVersion(), Commit, BuildDate)
		return nil
	}
	if len(args) == 1 && (args[0] == "--help" || args[0] == "-h") {
		fmt.Println("Usage: beeplayer [--safe-mode] [--mpv-OPTION[=VALUE]] [--separate-windows] [--music-mode] [--pip] [files...]")
		return nil
	}
	cwd, err := os.Getwd()
	if err != nil {
		return err
	}
	info, _ := os.Stdin.Stat()
	piped := info != nil && (info.Mode().IsRegular() || info.Mode()&os.ModeNamedPipe != 0)
	request, err := parseArguments(args, cwd, piped)
	if err != nil {
		return err
	}
	dir, err := os.UserConfigDir()
	if err != nil {
		return err
	}
	a, err := newApplication(filepath.Join(dir, "BeePlayer"), safeModeRequested(args))
	if err != nil {
		return err
	}
	return a.Run(request)
}

// Run configures the native lifecycle and blocks in MyGo's main loop.
func (a *Application) Run(initial ipc.OpenRequest) error {
	if err := registerSurfacePages(); err != nil {
		return err
	}
	if err := registerPluginPages(); err != nil {
		return err
	}
	version := buildVersion()
	mygo.App.SetName("BeePlayer")
	mygo.App.SetVersion(version)
	a.bindTheme()
	a.bindLanguage()
	if !mygo.App.RequestSingleInstanceLock() {
		return a.Shutdown()
	}
	updates := a.configureUpdater(version)
	logger.Default().Logf(logger.General, logger.LevelDebug, "BeePlayer %s commit %s built %s; system: %+v", version, Commit, BuildDate, a.Extras.SystemInfo())
	launching := true
	var launchOpens []func()
	openWhenReady := func(open func()) {
		if launching {
			launchOpens = append(launchOpens, open)
			return
		}
		open()
	}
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
	mygo.App.OnActivate(func(visible bool) {
		if !launching && !visible {
			a.activate()
		}
	})
	mygo.App.OnWindowAllClosed(func() {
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
		if len(req.Files) > 0 {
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
	mygo.App.OnWillQuit(func(*mygo.QuitEvent) { _ = a.Shutdown(); _ = logger.Default().Close() })
	var startErr error
	mygo.App.WhenReady(func() {
		a.initializeWindowsWithUpdater(version, Commit, updates)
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
	_ = a.Shutdown()
	if startErr != nil {
		return startErr
	}
	return err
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

func (a *Application) openRequest(req ipc.OpenRequest) (ipc.Session, error) {
	if req.Stdin {
		return ipc.Session{}, errors.New("streamed stdin is not yet supported")
	}
	if req.MusicMode && req.PIP {
		return ipc.Session{}, errors.New("cannot use music mode and PiP together")
	}
	if len(req.Files) == 0 {
		return ipc.Session{}, errors.New("no media specified")
	}
	a.prepareOnlinePlayback(req.Files)
	var cores []*player.Core
	for index := 0; index < len(req.Files); index++ {
		media := req.Files[index]
		if strings.HasPrefix(media, "beeplayer://") || strings.HasPrefix(media, "iina://") {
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
				core = a.Players.ActiveOrNew()
			}
			cores = append(cores, core)
			if err := core.Start(); err != nil {
				return ipc.Session{}, err
			}
			batch := []string{media}
			if !req.SeparateWindows {
				for index+1 < len(req.Files) {
					next := req.Files[index+1]
					if strings.HasPrefix(next, "beeplayer://") || strings.HasPrefix(next, "iina://") {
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
			st := core.Info.Snapshot().State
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

// HandleURL routes a parsed URL to a player.
func (a *Application) HandleURL(raw string) error {
	request, err := ParseDeepLink(raw)
	if err != nil {
		return err
	}
	if request.PluginID != "" {
		return a.handlePluginLink(request)
	}
	options := make(map[string]string)
	for name, value := range request.MPVOptions {
		if plugin.IsSafeMPVOption(name) {
			options[name] = value
		}
	}
	a.prepareOnlinePlayback([]string{request.URL})
	last := a.Players.LastActive()
	var c *player.Core
	if request.NewWindow || len(options) > 0 {
		c = a.Players.NewPlayerCoreWithOptions(options)
	} else {
		c = a.Players.ActiveOrNew()
	}
	if err := c.Start(); err != nil {
		return err
	}
	if request.Enqueue && last != nil && len(last.Info.Snapshot().Playlist) > 0 {
		last.RefreshYTDLP()
		if err := last.AppendToPlaylist(request.URL); err != nil {
			return err
		}
	} else {
		if c.OpenURLs([]string{request.URL}) == 0 {
			return fmt.Errorf("could not open %q", request.URL)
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
