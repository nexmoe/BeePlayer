package app

import (
	"context"
	"errors"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/egoist/mygo"
	mygoui "github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/ipc"
	"github.com/nexmoe/BeePlayer/internal/library"
	"github.com/nexmoe/BeePlayer/internal/logger"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/platform"
	"github.com/nexmoe/BeePlayer/internal/player"
	"github.com/nexmoe/BeePlayer/internal/plugin"
	"github.com/nexmoe/BeePlayer/internal/pluginui"
	"github.com/nexmoe/BeePlayer/internal/sourceplugin/ytdlp"
	"github.com/nexmoe/BeePlayer/internal/subtitle"
	"github.com/nexmoe/BeePlayer/internal/syncv2"
	beeui "github.com/nexmoe/BeePlayer/internal/ui"
	"github.com/nexmoe/BeePlayer/internal/ui/mainwin"
	"github.com/nexmoe/BeePlayer/internal/ui/menu"
	"github.com/nexmoe/BeePlayer/internal/ui/miniplayer"
	"github.com/nexmoe/BeePlayer/internal/ui/settings"
	"github.com/nexmoe/BeePlayer/internal/ui/sidebar"
	"github.com/nexmoe/BeePlayer/internal/ui/welcome"
	"github.com/nexmoe/BeePlayer/internal/ui/windows"
)

func (a *Application) session(core *player.Core) *PlayerSession {
	if core == nil {
		return nil
	}
	if s := a.Sessions[core.ID]; s != nil {
		return s
	}
	s := &PlayerSession{Core: core, Stage: pluginui.NewStageState()}
	s.Sidebar = sidebar.New(core, a.Config, a.Plugins, a.Actions)
	s.Sidebar.SetAgentProvider(a.EnsureAgent)
	if a.FFmpeg != nil || a.ThumbnailCache != nil {
		s.Sidebar.SetThumbnailProvider(a.FFmpeg, a.ThumbnailCache)
	}
	s.Sidebar.SetPlaylistArtworkLoader(func(ctx context.Context, key string) ([]byte, error) {
		if a.Library == nil || a.Library.Artwork == nil {
			return nil, fs.ErrNotExist
		}
		return a.Library.Artwork.Get(ctx, key, library.ArtworkCard)
	})
	// MainWindow supplies its built-in PiP implementation when TogglePIP is nil.
	mainActions := a.Actions
	mainActions.OpenPluginPackages = a.openDroppedFiles
	mainActions.TogglePIP = nil
	mainActions.ShowAppContextMenu = func(w *mygo.Window) {
		if a.Menu != nil {
			a.Menu.BuildContextMenu(core).Popup(w)
		}
	}
	s.Main = mainwin.New(core, a.Config, s.Sidebar, mainActions)
	s.Mini = miniplayer.New(core, a.Config, a.Actions)
	s.Mini.OnOpenFiles = func(paths []string) { s.Main.HandleDroppedPathsWithMods(paths, false) }
	s.Mini.SetPosterLoader(s.Sidebar.PosterLoader())
	oldCommand := core.Input.AppCommand
	core.Input.AppCommand = func(cmd string) bool {
		if a.handleCommand(core, cmd) {
			return true
		}
		return oldCommand != nil && oldCommand(cmd)
	}
	a.Sessions[core.ID] = s
	a.wireReview(s)
	if h := a.pluginHosts; h != nil {
		onAction := a.pluginActionFor(core.Label())
		s.Main.SetPluginUI(a.PluginSlots, a.PluginSDUI, s.Stage, a.PluginThemes, onAction)
		s.Sidebar.SetPluginUI(a.PluginSlots, a.PluginSDUI, onAction)
		s.Mini.SetPluginUI(a.PluginSlots, a.PluginSDUI, onAction)
		h.mu.Lock()
		h.stages[core.Label()] = s.Stage
		h.mu.Unlock()
		a.attachPlugins(core)
		_ = a.Plugins.TriggerActivation("onPlayerOpen")
	}
	return s
}

func (a *Application) openFiles(paths []string, invert bool) {
	if err := a.openFilesWithResult(paths, invert); err != nil {
		logger.Default().Logf(logger.General, logger.LevelWarning, "open: %v", err)
	}
}

func (a *Application) openFilesWithResult(paths []string, invert bool) error {
	mediaPaths, subtitles, expandedDir := prepareOpenedPaths(paths)
	if len(mediaPaths) == 0 {
		if len(subtitles) > 0 {
			if core := a.selectPlaybackCore(); core != nil && core.Info.Snapshot().State != model.StateShutDown {
				for _, sub := range subtitles {
					_ = core.LoadExternalSubtitle(sub)
				}
				a.presentOpenSession(core)
			}
		}
		return nil
	}
	paths = mediaPaths

	newWindow := !platform.IsTVOrBigScreen() && a.Config.Bool(config.KeyAlwaysOpenInNewWindow) != invert
	separate := newWindow && !a.Config.Bool(config.KeyGroupSimultaneousOpensInPlaylist)
	if expandedDir || len(subtitles) > 0 {
		separate = false
	}
	if separate && !a.Config.Bool(config.KeyAllowDuplicatePlayers) {
		pending := make([]string, 0, len(paths))
		for _, path := range paths {
			if core := a.Players.PlayingURL(path); core != nil {
				a.Players.SetActive(core)
				a.presentOpenSession(core)
			} else {
				pending = append(pending, path)
			}
		}
		paths = pending
		if len(paths) == 0 {
			return nil
		}
	}
	hasMedia := false
	for _, p := range paths {
		if _, ok := model.PluginPackagePath(p); !ok {
			hasMedia = true
			break
		}
	}
	if newWindow && !separate && hasMedia {
		a.Players.NewPlayerCore()
	}
	if _, err := a.openRequest(ipc.OpenRequest{Files: paths, SeparateWindows: separate}); err != nil {
		return err
	}
	if len(subtitles) > 0 {
		if core := a.Players.Active(); core != nil {
			attachSubtitlesOnLoad(core, subtitles)
		}
	}
	return nil
}

func (a *Application) openRecent(location string) {
	a.playWelcomeURL(location)
}

func (a *Application) openExternalURL(rawURL string) {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return
	}
	go func(target string) {
		_ = mygo.Shell.OpenExternal(target)
	}(u.String())
}

func (a *Application) initializeHistoryWindows(version string) {
	a.WelcomeWindow = a.newWelcomeWindow(version)
	a.HistoryWindow = windows.NewHistoryWindow(a.History, a.Config)
	a.HistoryWindow.OnPlayURL = a.openRecent
}

func (a *Application) showWelcome() {
	if a.Plugins != nil {
		_ = a.Plugins.TriggerActivation("onWelcomeOpen")
	}
	if a.WelcomeWindow == nil || !a.uiReady || !mygo.App.IsReady() {
		return
	}
	mediaWarning("open media platform", a.ensureMediaPlatform())
	a.pluginHosts.track("welcome", a.WelcomeWindow.Show())
}

func (a *Application) openMediaLink(link model.MediaLink) error {
	if a.WelcomeWindow == nil || !a.uiReady || !mygo.App.IsReady() {
		return errors.New("media library UI is unavailable")
	}
	revision := a.mediaLinkRevision.Add(1)
	a.showWelcome()
	if link.SourceID != "" {
		a.mediaBackground(func(ctx context.Context) {
			prepare, cancel := context.WithTimeout(ctx, 15*time.Second)
			defer cancel()
			id, _, err := a.ensureCatalogHeader(prepare, "", link.SourceID, link.ItemID)
			if err == nil {
				lib := welcomeLibrary{welcomeBridge{app: a}}
				_, err = lib.catalogDetailSeason(prepare, id, 0, "", "", false, false)
			}
			target := model.MediaLink{ItemID: id}
			if err != nil {
				if link.Query == "" {
					return
				}
				target = model.MediaLink{Query: link.Query}
			}
			a.pluginHosts.onUI(func() {
				if !a.closing.Load() && a.mediaLinkRevision.Load() == revision {
					a.WelcomeWindow.OpenMediaLink(target)
				}
			})
		})
		return nil
	}
	a.WelcomeWindow.OpenMediaLink(link)
	return nil
}

func (a *Application) prepareSettingsPage(page string) {
	if a.Plugins != nil {
		_ = a.Plugins.TriggerActivation("onSettingsOpen")
		if a.PluginSlots != nil {
			for _, m := range a.PluginSlots.Snapshot().Mutations {
				if m.SlotID == pluginui.SlotSettingsPages && (page == m.ID || page != "" && page == m.Surface.Route) {
					_ = a.Plugins.TriggerActivation("onSlot:" + m.SlotID)
					break
				}
			}
		}
	}
	switch page {
	case settings.PageAI:
		svc, err := a.EnsureAgent()
		if err != nil {
			logger.Default().Logf(logger.General, logger.LevelWarning, "open ai settings: %v", err)
		} else if a.SettingsWindow != nil {
			a.SettingsWindow.SetAgentService(svc)
		}
	case settings.PageGeneral, settings.PageLibrary, settings.PageDownloads, settings.PageSync,
		"sources", "cloud-sync", "extensions",
		settings.PageStorage, settings.PagePlugin:
		if err := a.ensureMediaPlatform(); err != nil {
			mediaWarning("open media settings", err)
		} else if a.SettingsWindow != nil {
			a.SettingsWindow.SetMediaServices(a.Library, a.VFSRegistry, a.Downloads, nil)
			a.SettingsWindow.SetSyncV2(a.SyncV2)
		}
	}
}

// Tools opened while browsing must not create an empty player behind the sheet.
func (a *Application) auxiliaryCore() *player.Core {
	if platform.IsSingleWindow() {
		return a.selectPlaybackCore()
	}
	return a.Players.ActiveOrNew()
}

func (a *Application) showAuxSheet(title string, view func(func()) func()) bool {
	if !platform.IsSingleWindow() {
		return false
	}
	a.showWelcome()
	if w := a.WelcomeWindow; w != nil {
		w.OpenAuxSheet(title, view(w.CloseAuxSheet))
	}
	return true
}

func (a *Application) showSubtitleCandidates(c *player.Core, candidates []subtitle.Candidate) {
	a.SubChooseWindow = windows.NewSubChooseWindow(c, a.Subtitles, a.Config, a.subtitleCacheDir())
	a.SubChooseWindow.SetCandidates(candidates)
	if !a.showAuxSheet(i18n.T("win.subChooser.title"), a.SubChooseWindow.EmbeddedView) {
		a.SubChooseWindow.Show()
	}
}

func (a *Application) initializeWindows(version, build string) {
	a.initializeWindowsWithUpdater(version, build, &UpdateController{config: a.Config, version: version})
}

func (a *Application) initializeWindowsWithUpdater(version, build string, updates *UpdateController) {
	// Restored plugins may have chosen their Home sections using LANG before
	// the native desktop's preferred language was available.
	utility := pluginUtilityHost{app: a}
	startupLocale := utility.PreferredLocalizations()[0]
	a.uiReady = true
	h := a.pluginHosts
	h.enableNative()
	h.startUpdates()
	h.off = append(h.off, mygo.Theme.OnUpdated(func() { h.dark.Store(mygo.Theme.IsDark()); h.themeChanged() }), mygo.App.OnLocaleChanged(h.localeChanged))
	if locale := utility.PreferredLocalizations()[0]; locale != startupLocale {
		h.emit("localeChanged", map[string]any{"locale": locale})
	}
	a.Players.Deps.OnAudioLoaded = a.autoEnterMusicMode
	a.Players.Deps.LoadArtwork = func(ctx context.Context, key string) ([]byte, error) {
		if a.Library == nil || a.Library.Artwork == nil {
			return nil, fs.ErrNotExist
		}
		return a.Library.Artwork.Get(ctx, key, library.ArtworkOriginal)
	}
	a.Players.Deps.OnPlaybackClose = func(c *player.Core) {
		mygo.App.WhenReady(func() {
			if s := a.Sessions[c.ID]; s != nil {
				s.Main.Close()
				s.Mini.Close()
			}
		})
	}
	a.Players.Deps.CopyScreenshot = mygo.Clipboard.WriteImage
	a.Players.Deps.PrepareSubtitleProvider = a.prepareSubtitleProvider
	a.Players.Deps.OnOnlineSubtitleResults = a.showAutomaticSubtitleSidebarResults
	a.Actions = beeui.AppActions{}
	if !platform.IsMobile() {
		a.Actions.QuickMenu = a.populateLogoMenu
	}
	a.Actions.ToggleBigScreenMode = a.ToggleBigScreenMode
	a.Actions.OpenInitialWindow = a.showWelcome
	a.Actions.OpenMediaLink = a.openMediaLink
	a.Actions.OpenAgentOrigin = a.openAgentOrigin
	a.Actions.OpenFileDialog = func(newWindow bool) {
		dir := config.ConfiguredStorageFolder(a.Config, config.StorageDefaultOpen)
		if info, err := os.Stat(dir); err != nil || !info.IsDir() {
			dir = ""
		}
		paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{Title: i18n.T("app.dialog.openMedia"), Multiple: true, DefaultPath: dir})
		if err == nil && len(paths) != 0 {
			a.openFiles(paths, newWindow)
		}
	}
	a.Actions.OpenURLWindow = func(newWindow bool) {
		onOpen := func(raw string, enqueue bool) {
			c := a.coreForOpen(newWindow && !platform.IsSingleWindow())
			if enqueue && len(c.Info.Snapshot().Playlist) > 0 {
				_ = c.AppendToPlaylist(raw)
			} else {
				_, _ = a.openRequest(ipc.OpenRequest{Files: []string{raw}})
			}
		}
		if platform.IsSingleWindow() {
			a.showWelcome()
			if a.WelcomeWindow != nil {
				a.WelcomeWindow.OpenInlineURLDialog(onOpen)
			}
			return
		}
		if a.OpenURLWindow == nil {
			a.OpenURLWindow = windows.NewOpenURLWindow(a.Config, a.Secrets)
		}
		a.OpenURLWindow.OnOpenURL = onOpen
		a.OpenURLWindow.Show()
	}
	a.Actions.OpenSettingsWindow = a.showSettings
	a.Actions.OpenInspectorWindow = func() {
		a.InspectorWindow = windows.NewInspectorWindow(a.auxiliaryCore(), a.Config)
		a.InspectorWindow.SetPluginUI(a.PluginSlots, a.PluginSDUI, a.onPluginAction)
		if !a.showAuxSheet(i18n.T("win.inspector.title"), a.InspectorWindow.EmbeddedView) {
			a.pluginHosts.track("inspector", a.InspectorWindow.Show())
		}
	}
	a.Actions.OpenVideoFilterWindow = func() {
		a.VideoFilterWindow = windows.NewFilterWindow(config.VideoFilters, a.auxiliaryCore(), a.Filters, a.Config)
		if !a.showAuxSheet(a.VideoFilterWindow.Title(), a.VideoFilterWindow.EmbeddedView) {
			a.VideoFilterWindow.Show()
		}
	}
	a.Actions.OpenAudioFilterWindow = func() {
		a.AudioFilterWindow = windows.NewFilterWindow(config.AudioFilters, a.auxiliaryCore(), a.Filters, a.Config)
		if !a.showAuxSheet(a.AudioFilterWindow.Title(), a.AudioFilterWindow.EmbeddedView) {
			a.AudioFilterWindow.Show()
		}
	}
	// Playback History is integrated inline inside the Welcome Window's Recent pane.
	a.Actions.OpenHistoryWindow = func() {
		a.showWelcome()
		a.WelcomeWindow.SelectNav(welcome.NavRecents)
	}
	a.Actions.OpenLogWindow = func() {
		if a.LogWindow == nil {
			// NewLogWindow seeds the view from the logger's 4,000-entry history.
			a.LogWindow = windows.NewLogWindow(logger.Default(), a.Config)
		}
		if !a.showAuxSheet(i18n.T("win.log.title"), a.LogWindow.EmbeddedView) {
			a.LogWindow.Show()
		}
	}
	// About is integrated as a subpage inside Settings (no separate About window).
	a.Actions.OpenAboutWindow = func() {
		a.showSettings(settings.PageAbout)
	}
	a.Actions.OpenGuideWindow = func() {
		if a.GuideWindow == nil {
			a.GuideWindow = windows.NewGuideWindow(a.Config)
		}
		if !a.showAuxSheet(i18n.T("win.guide.title"), a.GuideWindow.EmbeddedView) {
			a.GuideWindow.Show()
		}
	}
	a.Actions.ToggleMusicMode = func(c *player.Core) {
		if s := a.session(c); s != nil {
			if platform.IsSingleWindow() {
				// A delayed audio-loaded callback can outlive a TV route.
				if platform.IsTVOrBigScreen() && a.embeddedSession() != s {
					return
				}
				if a.WelcomeWindow == nil {
					a.WelcomeWindow = a.newWelcomeWindow(Version)
				}
				if a.WelcomeWindow != nil {
					if a.WelcomeWindow.IsPlayerMinimized() {
						a.WelcomeWindow.RestorePlayer()
						c.Info.Update(func(v *player.Snapshot) { v.InMiniPlayer = false })
					} else {
						if !a.WelcomeWindow.HasActivePlayer() {
							a.presentPlayer(s)
						}
						a.WelcomeWindow.MinimizePlayer()
						c.Info.Update(func(v *player.Snapshot) { v.InMiniPlayer = true })
					}
				}
				return
			}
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
				a.pluginHosts.track("mini:"+c.Label(), win)
				if !wasOpen && win != nil {
					win.OnClosed(func() {
						if main := s.Main.Window(); main == nil || main.IsDestroyed() || !main.IsVisible() {
							s.closePanels()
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
	a.Actions.ConfigureSubtitleSource = a.openOnlineSubtitleSettings
	a.Actions.OpenPlayerTextKeyboard = func(source mygoui.Element, value *mygoui.Signal[string], submit func()) {
		if a.WelcomeWindow != nil {
			a.WelcomeWindow.OpenPlayerTextKeyboard(source, value, submit)
		}
	}
	a.Actions.ShowAppContextMenu = func(w *mygo.Window) {
		if a.Menu != nil && w != nil {
			a.Menu.BuildContextMenu(a.Players.Active()).Popup(w)
		}
	}
	a.Actions.NewWindow = func() {
		if platform.IsTVOrBigScreen() {
			a.showWelcome()
			return
		}
		a.Players.NewPlayerCore()
	}
	a.Actions.QuitApp = mygo.App.Quit
	a.Actions.ShowExternalFile = func(path string) { _ = a.Extras.OpenInFileManager(path) }
	a.Actions.DeleteCurrentFile = func(c *player.Core) {
		if c != nil {
			a.performCommand("delete-current-file", c.DeleteCurrentMedia(a.Extras.MoveToTrash))
		}
	}
	a.Actions.SavePlaylistDialog = func(c *player.Core) {
		dir := config.ConfiguredStorageFolder(a.Config, config.StoragePlaylists)
		if err := os.MkdirAll(dir, 0700); err != nil {
			logger.Default().Logf(logger.General, logger.LevelWarning, "create playlist folder: %v", err)
			dir = ""
		}
		if p, err := mygo.Dialog.Save(mygo.SaveDialogOptions{Title: i18n.T("app.dialog.savePlaylist"), DefaultPath: dir}); err == nil && p != "" {
			_ = c.SavePlaylist(p)
		}
	}
	a.Actions.LoadExternalSubDialog = func(c *player.Core) {
		if p, err := mygo.Dialog.Open(mygo.OpenDialogOptions{Title: i18n.T("app.dialog.openSubtitle")}); err == nil && len(p) > 0 {
			_ = c.LoadExternalSubtitle(p[0])
		}
	}
	a.Actions.LoadExternalAudDialog = func(c *player.Core) {
		if p, err := mygo.Dialog.Open(mygo.OpenDialogOptions{Title: i18n.T("app.dialog.openAudio")}); err == nil && len(p) > 0 {
			_ = c.LoadExternalAudio(p[0])
		}
	}
	a.Actions.OnMenuRefreshNeeded = func() {
		if a.Menu != nil {
			a.Menu.Refresh()
		}
	}
	a.Actions.OpenPluginDevTool = a.openPluginDevTool
	a.Actions.RenderPluginOverlay = a.renderPluginOverlays
	a.initializeHistoryWindows(version)
	if a.WelcomeWindow != nil {
		a.WelcomeWindow.SetCheckForUpdates(updates.CheckForUpdates)
	}
	a.SettingsWindow = a.newSettingsWindow(version, build, updates)
	if a.WelcomeWindow != nil {
		a.WelcomeWindow.SetSettingsHost(a.SettingsWindow)
	}
	a.Menu = menu.New(a.withReviewMenu(menu.MenuDeps{
		Manager:           a.Players,
		Config:            a.Config,
		History:           a.History,
		OpenRecent:        a.openRecent,
		OnCheckForUpdates: updates.CheckForUpdates,
		Filters:           a.Filters,
		Subtitles:         a.Subtitles,
		Plugins:           a.Plugins,
		PluginMenus:       a.PluginMenus,
		PluginUI:          a.PluginSlots,
		OnPluginAction:    a.onPluginAction,
		OnOpenPluginTab: func(core *player.Core, key string) {
			if s := a.session(core); s != nil {
				s.Sidebar.ShowPluginTab(key)
			}
		},
		Extras:  a.Extras,
		Actions: a.Actions,
		OnOpenScreenshotFolder: func() {
			folder := config.ConfiguredStorageFolder(a.Config, config.StorageScreenshots)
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
		OnOpenSettingsPage: a.Actions.OpenSettingsWindow,
	}))
	if !platform.IsMobile() {
		a.menuOff = a.bindDesktopMenus(updates)
	}
	a.Players.OnCoreCreated(func(c *player.Core) {
		s := a.session(c)
		if platform.IsSingleWindow() {
			a.presentPlayer(s)
			return
		}
		a.showDesktopPlayer(s)
	})
	if a.Config.Bool(config.KeyCloudSyncEnabled) {
		go func() { mediaWarning("start sync", a.ensureMediaPlatform()) }()
	}
	a.SystemSync = player.NewSystemSync(a.Players, mygo.Power, mygo.NowPlaying)
}

// A player started inside Big Screen needs desktop window bindings on its first exit.
func (a *Application) showDesktopPlayer(s *PlayerSession) {
	if s == nil {
		return
	}
	if platform.IsSingleWindow() {
		a.presentPlayer(s)
		return
	}
	c := s.Core
	existing := s.Main.Window()
	if existing != nil && !existing.IsDestroyed() {
		s.Main.Show()
		return
	}
	s.Main.Show()
	if win := s.Main.Window(); win != nil {
		a.pluginHosts.track("main:"+c.Label(), win)
		win.OnFocus(func() {
			if !platform.IsTVOrBigScreen() {
				a.Players.SetActive(c)
			}
		})
		win.OnClosed(func() {
			if mini := s.Mini.Window(); mini == nil || mini.IsDestroyed() || !mini.IsVisible() {
				s.closePanels()
				if a.Players.Active() == c {
					a.Players.SetActive(nil)
				}
				go c.Shutdown()
			}
		})
	}
}

func (a *Application) newSettingsWindow(version, build string, updates *UpdateController) *settings.SettingsWindow {
	var ctrl settings.SyncV2Controller
	a.media.mu.Lock()
	if a.SyncV2 != nil {
		ctrl = a.SyncV2
	}
	a.media.mu.Unlock()
	w := settings.New(settings.SettingsDeps{
		SyncV2:      ctrl,
		PluginSlots: a.PluginSlots, PluginSDUI: a.PluginSDUI, PluginSurfaces: a.PluginSurfaces, PluginThemes: a.PluginThemes,
		OfferSourceSetup: a.offerInstalledSource,
		OnPluginAction:   a.onPluginAction, OnPluginsChanged: func() { a.pluginsChanged(); a.syncChanged(syncv2.DomainPluginsReview) },
		OnPluginSettingChanged: a.setPluginSetting,
		SavePluginPreferences: func(id string, values map[string]any) error {
			if err := a.Plugins.SetPagePreferences(id, values); err != nil {
				return err
			}
			a.resetSubtitleProviderSettingsForPlugin(id)
			a.syncChanged(syncv2.DomainPluginsReview)
			return nil
		},

		Config:                      a.Config,
		MCPHTTPConnection:           a.mcpHTTPConnection,
		Secrets:                     a.Secrets,
		History:                     a.History,
		Keybinds:                    a.Keybinds,
		OnKeybindsChanged:           func(string) { a.syncChanged(syncv2.DomainSettings) },
		KeybindsDir:                 filepath.Join(a.dataDir, "keybindings"),
		Subtitles:                   a.Subtitles,
		SubtitleSourceConfiguration: a.subtitleSourceConfiguration,
		ConfigureSubtitleSource:     a.configureOnlineSubtitleProvider,
		ClearSubtitleSource:         a.clearOnlineSubtitleProvider,
		OpenExternalURL:             a.openExternalURL,
		PluginTools:                 map[string]plugin.ExecutableTool{ytdlp.ID: a.resolver},
		OnPluginToolUpdated:         a.refreshResolver,
		Plugins:                     a.Plugins,
		PluginsDir:                  filepath.Join(a.dataDir, "plugins"),
		PluginStore:                 a.pluginStore(),
		ThumbCache:                  a.CacheManager,
		SubCacheDir:                 a.subtitleCacheDir(),
		ArtworkCacheDir:             filepath.Join(a.dataDir, "artwork"),
		PluginTempDir:               filepath.Join(a.dataDir, "plugin-tmp"),
		Logger:                      logger.Default(),
		Extras:                      a.Extras,
		Players:                     a.Players,
		Actions:                     a.Actions,
		Version:                     version,
		Build:                       build,
		OnCheckForUpdates:           updates.CheckForUpdates,
		OnPageSelected:              a.prepareSettingsPage,
		OnTMDBKeyChanged:            a.reloadTMDB,
		OnTestTMDBKey:               a.TestTMDBKey,
		OnOMDbKeyChanged:            a.reloadOMDb,
		OnTestOMDbKey:               a.TestOMDbKey,
		OnCloudSync:                 a.SyncCloud,
		OnOpenWelcomeSources: func() {
			a.showWelcome()
			if a.WelcomeWindow != nil {
				a.WelcomeWindow.SelectNav(welcome.NavSources)
			}
		},
		HostWindow: func() *mygo.Window {
			if a.WelcomeWindow != nil {
				return a.WelcomeWindow.Window()
			}
			return nil
		},
		OnOpenHost:       a.showSettings,
		OnScanLibraryNow: a.ScanAllSources,
		OnScrapePendingNow: func(ctx context.Context) error {
			if !a.HasScrapers() {
				return library.ErrNoScrapers
			}
			return a.ScrapePendingAll(ctx)
		},
	})
	w.SetOnExitBigScreen(func() { a.SetBigScreenMode(false) })
	return w
}
