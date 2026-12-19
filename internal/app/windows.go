package app

import (
	"context"
	"path/filepath"

	"github.com/egoist/mygo"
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
	if newWindow && !separate {
		a.Players.NewPlayerCore()
	}
	if _, err := a.openRequest(ipc.OpenRequest{Files: paths, SeparateWindows: separate}); err != nil {
		logger.Default().Logf(logger.General, logger.LevelWarning, "open: %v", err)
	}
}

func (a *Application) initializeWindows(version, build string) {
	a.uiReady = true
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
	a.Actions.OpenHistoryWindow = func() { a.HistoryWindow.Show() }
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
	a.Actions.ShowOnlineSubChooser = func(c *player.Core) {
		go func() {
			candidates, err := c.SearchOnlineSubtitles(context.Background())
			if err != nil {
				logger.Default().Logf(logger.General, logger.LevelWarning, "subtitle search: %v", err)
				return
			}
			mygo.RunOnMain(func() {
				a.SubChooseWindow = windows.NewSubChooseWindow(c, a.Subtitles, a.Config, "")
				a.SubChooseWindow.SetCandidates(candidates)
				a.SubChooseWindow.Show()
			})
		}()
	}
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
			_ = a.Extras.MoveToTrash(c.Info.Snapshot().CurrentURL)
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
	a.InitialWindow = windows.NewInitialWindow(a.Config, a.History, a.Actions, version)
	a.InitialWindow.OnOpenFiles = func(paths []string) { a.openFiles(paths, false) }
	a.InitialWindow.OnOpenURL = func(url string) { _, _ = a.openRequest(ipc.OpenRequest{Files: []string{url}}) }
	a.HistoryWindow = windows.NewHistoryWindow(a.History, a.Config)
	a.HistoryWindow.OnPlayURL = func(url string) { _, _ = a.openRequest(ipc.OpenRequest{Files: []string{url}}) }
	a.OpenURLWindow = windows.NewOpenURLWindow(a.Config, a.Secrets)
	a.LogWindow = windows.NewLogWindow(logger.Default(), a.Config)
	a.AboutWindow = windows.NewAboutWindow(a.Config, version, build)
	a.GuideWindow = windows.NewGuideWindow(a.Config)
	a.SettingsWindow = settings.New(settings.SettingsDeps{Config: a.Config, Secrets: a.Secrets, History: a.History, Keybinds: a.Keybinds, KeybindsDir: filepath.Join(a.dataDir, "keybindings"), Subtitles: a.Subtitles, YTDLP: a.YTDLP, Plugins: a.Plugins, PluginsDir: filepath.Join(a.dataDir, "plugins"), ThumbCache: a.CacheManager, Logger: logger.Default(), Extras: a.Extras, Players: a.Players, Actions: a.Actions})
	a.Menu = menu.New(menu.MenuDeps{
		Manager:     a.Players,
		Config:      a.Config,
		History:     a.History,
		Filters:     a.Filters,
		Subtitles:   a.Subtitles,
		Plugins:     a.Plugins,
		PluginMenus: a.PluginMenus,
		Extras:      a.Extras,
		Actions:     a.Actions,
		OnOpenScreenshotFolder: func() {
			folder := a.Config.String(config.KeyScreenshotFolder)
			if folder != "" {
				_ = a.Extras.OpenInFileManager(folder)
			}
		},
		OnSetWindowSize: func(c *player.Core, scale float64) {
			if scale < 0 {
				a.handleCommand(c, "fit-to-screen")
			} else if c != nil && c.Input.WindowScale != nil {
				c.Input.WindowScale(scale)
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

func (a *Application) handleCommand(c *player.Core, cmd string) bool {
	switch cmd {
	case "open-file":
		if a.Actions.OpenFileDialog != nil {
			a.Actions.OpenFileDialog(false)
		}
	case "open-url":
		if a.Actions.OpenURLWindow != nil {
			a.Actions.OpenURLWindow(false)
		}
	case "toggle-music-mode":
		if a.Actions.ToggleMusicMode != nil {
			a.Actions.ToggleMusicMode(c)
		}
	case "toggle-pip":
		if a.Actions.TogglePIP != nil {
			a.Actions.TogglePIP(c)
		}
	case "toggle-fullscreen":
		if a.Actions.ToggleFullScreen != nil {
			a.Actions.ToggleFullScreen(c)
		}
	case "video-panel":
		if a.Actions.ToggleSidebar != nil {
			a.Actions.ToggleSidebar(c, beeui.SidebarVideo)
		}
	case "audio-panel":
		if a.Actions.ToggleSidebar != nil {
			a.Actions.ToggleSidebar(c, beeui.SidebarAudio)
		}
	case "sub-panel":
		if a.Actions.ToggleSidebar != nil {
			a.Actions.ToggleSidebar(c, beeui.SidebarSubtitles)
		}
	case "playlist-panel":
		if a.Actions.ToggleSidebar != nil {
			a.Actions.ToggleSidebar(c, beeui.SidebarPlaylist)
		}
	case "chapter-panel":
		if a.Actions.ToggleSidebar != nil {
			a.Actions.ToggleSidebar(c, beeui.SidebarChapters)
		}
	case "plugin-panel":
		if a.Actions.ToggleSidebar != nil {
			a.Actions.ToggleSidebar(c, beeui.SidebarPlugins)
		}
	case "open-settings":
		if a.Actions.OpenSettingsWindow != nil {
			a.Actions.OpenSettingsWindow("")
		}
	case "show-inspector":
		if a.Actions.OpenInspectorWindow != nil {
			a.Actions.OpenInspectorWindow()
		}
	case "show-history":
		if a.Actions.OpenHistoryWindow != nil {
			a.Actions.OpenHistoryWindow()
		}
	case "show-log":
		if a.Actions.OpenLogWindow != nil {
			a.Actions.OpenLogWindow()
		}
	case "bigger-window":
		if c.Input.WindowScale != nil {
			c.Input.WindowScale(1.1)
		}
	case "smaller-window":
		if c.Input.WindowScale != nil {
			c.Input.WindowScale(1 / 1.1)
		}
	case "fit-to-screen":
		if s := a.session(c); s != nil {
			if w := s.Main.Window(); w != nil && !w.IsDestroyed() {
				area := mygo.Screen.DisplayMatching(w.Bounds()).WorkArea
				snap := c.Info.Snapshot()
				if area.Width > 0 && area.Height > 0 && snap.VideoWidth > 0 && snap.VideoHeight > 0 {
					scale := min(float64(area.Width)/float64(snap.VideoWidth), float64(area.Height)/float64(snap.VideoHeight))
					width, height := int(float64(snap.VideoWidth)*scale), int(float64(snap.VideoHeight)*scale)
					w.SetBounds(mygo.Rectangle{X: area.X + (area.Width-width)/2, Y: area.Y + (area.Height-height)/2, Width: width, Height: height})
				}
			}
		}
	case "flip", "toggle-flip":
		_ = c.ToggleFlipVertical()
	case "mirror", "toggle-mirror":
		_ = c.ToggleFlipHorizontal()
	case "save-playlist":
		a.Actions.SavePlaylistDialog(c)
	case "delete-current-file":
		a.Actions.DeleteCurrentFile(c)
	case "find-online-subs":
		a.Actions.ShowOnlineSubChooser(c)
	case "show-current-file-in-finder":
		a.Actions.ShowExternalFile(c.Info.Snapshot().CurrentURL)
	case "live-text":
		_ = a.Config.Set(config.KeyEnableLiveText, !a.Config.Bool(config.KeyEnableLiveText))
	default:
		return false
	}
	return true
}
