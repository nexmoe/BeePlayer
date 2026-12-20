package app

import (
	"path/filepath"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/plugins/updater"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/ipc"
	"github.com/nexmoe/BeePlayer/internal/logger"
	"github.com/nexmoe/BeePlayer/internal/player"
	beeui "github.com/nexmoe/BeePlayer/internal/ui"
	"github.com/nexmoe/BeePlayer/internal/ui/mainwin"
	"github.com/nexmoe/BeePlayer/internal/ui/menu"
	"github.com/nexmoe/BeePlayer/internal/ui/miniplayer"
	"github.com/nexmoe/BeePlayer/internal/ui/settings"
	"github.com/nexmoe/BeePlayer/internal/ui/sidebar"
	"github.com/nexmoe/BeePlayer/internal/ui/windows"
)

func (a *Application) session(core *player.Core) *PlayerSession {
	if core == nil {
		return nil
	}
	if s := a.Sessions[core.ID]; s != nil {
		return s
	}
	s := &PlayerSession{Core: core}
	s.Sidebar = sidebar.New(core, a.Config, a.Plugins, a.Actions)
	// MainWindow supplies its built-in PiP implementation when TogglePIP is nil.
	mainActions := a.Actions
	mainActions.TogglePIP = nil
	s.Main = mainwin.New(core, a.Config, s.Sidebar, mainActions)
	s.Mini = miniplayer.New(core, a.Config, a.Actions)
	oldCommand := core.Input.IINACommand
	core.Input.IINACommand = func(cmd string) bool {
		if a.handleCommand(core, cmd) {
			return true
		}
		return oldCommand != nil && oldCommand(cmd)
	}
	a.Sessions[core.ID] = s
	return s
}

func (a *Application) openFiles(paths []string, invert bool) {
	newWindow := a.Config.Bool(config.KeyAlwaysOpenInNewWindow) != invert
	separate := newWindow && !a.Config.Bool(config.KeyGroupSimultaneousOpensInPlaylist)
	if separate && !a.Config.Bool(config.KeyAllowDuplicatePlayers) {
		pending := make([]string, 0, len(paths))
		for _, path := range paths {
			if core := a.Players.PlayingURL(path); core != nil {
				a.Players.SetActive(core)
				if session := a.Sessions[core.ID]; session != nil {
					if core.Info.Snapshot().InMiniPlayer {
						session.Mini.Show()
					} else {
						session.Main.Show()
					}
				}
			} else {
				pending = append(pending, path)
			}
		}
		paths = pending
		if len(paths) == 0 {
			return
		}
	}
	if newWindow && !separate {
		a.Players.NewPlayerCore()
	}
	if _, err := a.openRequest(ipc.OpenRequest{Files: paths, SeparateWindows: separate}); err != nil {
		logger.Default().Logf(logger.General, logger.LevelWarning, "open: %v", err)
	}
}

func (a *Application) openRecent(location string) {
	a.openFiles([]string{location}, false)
}

func (a *Application) initializeHistoryWindows(version string) {
	a.InitialWindow = windows.NewInitialWindow(a.Config, a.History, a.Actions, version)
	a.InitialWindow.OnOpenFiles = func(paths []string) { a.openFiles(paths, false) }
	a.InitialWindow.OnOpenURL = a.openRecent
	a.HistoryWindow = windows.NewHistoryWindow(a.History, a.Config)
	a.HistoryWindow.OnPlayURL = a.openRecent
}

func (a *Application) initializeWindows(version, build string) {
	a.uiReady = true
	a.Players.Deps.OnAudioLoaded = a.autoEnterMusicMode
	a.Players.Deps.CopyScreenshot = mygo.Clipboard.WriteImage
	a.Players.Deps.PrepareSubtitleProvider = a.prepareSubtitleProvider
	a.Players.Deps.OnAutomaticSubtitles = a.showAutomaticSubtitleResults
	a.Actions = beeui.AppActions{}
	a.Actions.OpenInitialWindow = func() { a.InitialWindow.Show() }
	a.Actions.OpenFileDialog = func(newWindow bool) {
		paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{Title: "Open Media", Multiple: true})
		if err == nil && len(paths) != 0 {
			a.openFiles(paths, newWindow)
		}
	}
	a.Actions.OpenURLWindow = func(newWindow bool) {
		a.OpenURLWindow.OnOpenURL = func(raw string, enqueue bool) {
			c := a.Players.ActiveOrNewForMenuAction(newWindow)
			if enqueue && len(c.Info.Snapshot().Playlist) > 0 {
				_ = c.AppendToPlaylist(raw)
			} else {
				_, _ = a.openRequest(ipc.OpenRequest{Files: []string{raw}})
			}
		}
		a.OpenURLWindow.Show()
	}
	a.Actions.OpenSettingsWindow = func(page string) { a.SettingsWindow.Open(page) }
	a.Actions.OpenInspectorWindow = func() {
		a.InspectorWindow = windows.NewInspectorWindow(a.Players.ActiveOrNew(), a.Config)
		a.InspectorWindow.Show()
	}
	a.Actions.OpenVideoFilterWindow = func() {
		a.VideoFilterWindow = windows.NewFilterWindow(config.VideoFilters, a.Players.ActiveOrNew(), a.Filters, a.Config)
		a.VideoFilterWindow.Show()
	}
	a.Actions.OpenAudioFilterWindow = func() {
		a.AudioFilterWindow = windows.NewFilterWindow(config.AudioFilters, a.Players.ActiveOrNew(), a.Filters, a.Config)
		a.AudioFilterWindow.Show()
	}
	// Playback History is integrated inline inside the Welcome Window's Recent pane.
	a.Actions.OpenHistoryWindow = func() { a.InitialWindow.Show() }
	a.Actions.OpenLogWindow = func() { a.LogWindow.Show() }
	a.Actions.OpenAboutWindow = func() { a.AboutWindow.Show() }
	a.Actions.OpenGuideWindow = func() { a.GuideWindow.Show() }
	a.Actions.ToggleMusicMode = func(c *player.Core) {
		if s := a.session(c); s != nil {
			if s.Mini.IsOpen() && s.Mini.Window().IsVisible() {
				s.Mini.Window().Hide()
				s.Main.Show()
				c.Info.Update(func(v *player.Snapshot) { v.InMiniPlayer = false })
			} else {
				if s.Main.Window() != nil {
					s.Main.Window().Hide()
				}
				wasOpen := s.Mini.IsOpen()
				win := s.Mini.Show()
				if !wasOpen && win != nil {
					win.OnClosed(func() {
						if main := s.Main.Window(); main == nil || main.IsDestroyed() || !main.IsVisible() {
							s.Sidebar.Close()
							go c.Shutdown()
						}
					})
				}
				c.Info.Update(func(v *player.Snapshot) { v.InMiniPlayer = true })
			}
		}
	}
	a.Actions.TogglePIP = func(c *player.Core) {
		if s := a.session(c); s != nil {
			s.Main.TogglePIP()
		}
	}
	a.Actions.ToggleFullScreen = func(c *player.Core) {
		if s := a.session(c); s != nil {
			s.Main.ToggleFullScreen()
		}
	}
	a.Actions.EnterInteractiveCrop = func(c *player.Core) {
		if s := a.session(c); s != nil {
			s.Main.EnterInteractiveCrop()
		}
	}
	a.Actions.ShowSidebar = func(c *player.Core, tab beeui.SidebarTab) {
		if s := a.session(c); s != nil {
			s.Sidebar.Show(tab)
		}
	}
	a.Actions.ToggleSidebar = func(c *player.Core, tab beeui.SidebarTab) {
		if s := a.session(c); s != nil {
			s.Sidebar.Toggle(tab)
		}
	}
	a.Actions.ShowOnlineSubChooser = a.showOnlineSubtitleChooser
	a.Actions.ShowAppContextMenu = func(w *mygo.Window) {
		if a.Menu != nil && w != nil {
			a.Menu.BuildContextMenu(a.Players.Active()).Popup(w)
		}
	}
	a.Actions.NewWindow = func() { a.Players.NewPlayerCore() }
	a.Actions.QuitApp = mygo.App.Quit
	a.Actions.ShowExternalFile = func(path string) { _ = a.Extras.OpenInFileManager(path) }
	a.Actions.DeleteCurrentFile = func(c *player.Core) {
		if c != nil {
			a.performCommand("delete-current-file", c.DeleteCurrentMedia(a.Extras.MoveToTrash))
		}
	}
	a.Actions.SavePlaylistDialog = func(c *player.Core) {
		if p, err := mygo.Dialog.Save(mygo.SaveDialogOptions{Title: "Save Playlist"}); err == nil && p != "" {
			_ = c.SavePlaylist(p)
		}
	}
	a.Actions.LoadExternalSubDialog = func(c *player.Core) {
		if p, err := mygo.Dialog.Open(mygo.OpenDialogOptions{Title: "Open Subtitle"}); err == nil && len(p) > 0 {
			_ = c.LoadExternalSubtitle(p[0])
		}
	}
	a.Actions.LoadExternalAudDialog = func(c *player.Core) {
		if p, err := mygo.Dialog.Open(mygo.OpenDialogOptions{Title: "Open Audio"}); err == nil && len(p) > 0 {
			_ = c.LoadExternalAudio(p[0])
		}
	}
	a.Actions.OnMenuRefreshNeeded = func() {
		if a.Menu != nil {
			a.Menu.Refresh()
		}
	}
	a.Actions.OpenPluginDevTool = func(_ string) {
		if a.LogWindow != nil {
			a.LogWindow.Show()
		}
	}
	a.Actions.RenderPluginOverlay = a.renderPluginOverlays
	a.initializeHistoryWindows(version)
	a.OpenURLWindow = windows.NewOpenURLWindow(a.Config, a.Secrets)
	a.LogWindow = windows.NewLogWindow(logger.Default(), a.Config)
	a.AboutWindow = windows.NewAboutWindow(a.Config, version, build)
	a.AboutWindow.OnCheckForUpdates = updater.CheckForUpdates
	a.GuideWindow = windows.NewGuideWindow(a.Config)
	a.SettingsWindow = settings.New(settings.SettingsDeps{Config: a.Config, Secrets: a.Secrets, History: a.History, Keybinds: a.Keybinds, KeybindsDir: filepath.Join(a.dataDir, "keybindings"), Subtitles: a.Subtitles, YTDLP: a.YTDLP, Plugins: a.Plugins, PluginsDir: filepath.Join(a.dataDir, "plugins"), ThumbCache: a.CacheManager, Logger: logger.Default(), Extras: a.Extras, Players: a.Players, Actions: a.Actions})
	a.Menu = menu.New(menu.MenuDeps{
		Manager:           a.Players,
		Config:            a.Config,
		History:           a.History,
		OpenRecent:        a.openRecent,
		OnCheckForUpdates: updater.CheckForUpdates,
		Filters:           a.Filters,
		Subtitles:         a.Subtitles,
		Plugins:           a.Plugins,
		PluginMenus:       a.PluginMenus,
		Extras:            a.Extras,
		Actions:           a.Actions,
		OnOpenScreenshotFolder: func() {
			folder := a.Config.String(config.KeyScreenshotFolder)
			if folder != "" {
				_ = a.Extras.OpenInFileManager(folder)
			}
		},
		OnSetWindowSize: func(c *player.Core, scale float64) {
			if scale < 0 {
				a.handleCommand(c, "fit-to-screen")
			} else if s := a.session(c); s != nil {
				s.Main.SetVideoSize(scale)
			}
		},
		OnToggleFloatOnTop: func(c *player.Core) {
			if s := a.session(c); s != nil {
				s.Main.ToggleOnTop()
			}
		},
		OnOpenSettingsPage: func(pageID string) {
			a.SettingsWindow.Open(pageID)
		},
	})
	a.menuOff = a.Menu.BindLifecycle()
	a.Players.OnCoreCreated(func(c *player.Core) {
		s := a.session(c)
		s.Main.Show()
		if win := s.Main.Window(); win != nil {
			win.OnFocus(func() { a.Players.SetActive(c) })
			win.OnClosed(func() {
				if mini := s.Mini.Window(); mini == nil || mini.IsDestroyed() || !mini.IsVisible() {
					s.Sidebar.Close()
					go c.Shutdown()
				}
			})
		}
	})
	a.SystemSync = player.NewSystemSync(a.Players, mygo.Power, mygo.NowPlaying)
}
