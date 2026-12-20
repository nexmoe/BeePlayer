package menu

import (
	"fmt"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"sync"

	"github.com/egoist/mygo"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/platform"
	"github.com/nexmoe/BeePlayer/internal/player"
	"github.com/nexmoe/BeePlayer/internal/plugin"
	"github.com/nexmoe/BeePlayer/internal/subtitle"
	bui "github.com/nexmoe/BeePlayer/internal/ui"
)

// Standard IINA aspect ratio and crop presets.
var (
	StandardAspects = []string{"4:3", "5:4", "16:9", "16:10", "1:1", "3:2", "2.35:1", "2.39:1"}
	StandardRotates = []int{0, 90, 180, 270}
)

// MenuDeps supplies the services and UI callbacks wired into MenuController.
type MenuDeps struct {
	Manager     *player.Manager
	Config      *config.Store
	History     *config.HistoryStore
	Filters     *config.FilterStore
	Subtitles   *subtitle.Registry
	Plugins     *plugin.Manager
	PluginMenus *PluginMenuRegistry
	Extras      platform.PlatformExtras
	Actions     bui.AppActions
	OpenRecent  func(string)

	OnCheckForUpdates      func()
	OnOpenScreenshotFolder func()
	OnJumpToDialog         func(core *player.Core)
	OnSubFontDialog        func(core *player.Core)
	OnSetWindowSize        func(core *player.Core, scale float64) // 0.5, 1.0, 2.0, -1 for fit to screen
	OnToggleFloatOnTop     func(core *player.Core)
	OnOpenSettingsPage     func(pageID string)
}

// MenuController builds and dynamically refreshes BeePlayer's native application,
// context, and Dock menus with 1:1 IINA hierarchy parity.
type MenuController struct {
	deps MenuDeps

	mu          sync.RWMutex
	currentMenu *mygo.Menu
	dockMenu    *mygo.Menu
}

// New creates a MenuController bound to deps.
func New(deps MenuDeps) *MenuController {
	if deps.Config == nil {
		deps.Config, _ = config.OpenStore("")
	}
	if deps.Filters == nil {
		deps.Filters = config.NewFilterStore(deps.Config)
	}
	if deps.Extras == nil {
		deps.Extras = platform.NewPlatformExtras()
	}
	mc := &MenuController{deps: deps}
	if deps.PluginMenus != nil {
		deps.PluginMenus.SetOnChange(mc.Refresh)
	}
	return mc
}

// CurrentMenu returns the most recently built application menu.
func (mc *MenuController) CurrentMenu() *mygo.Menu {
	mc.mu.RLock()
	defer mc.mu.RUnlock()
	return mc.currentMenu
}

// Refresh rebuilds the application and Dock menus and installs them on mygo.App when ready.
func (mc *MenuController) Refresh() {
	appMenu := mc.BuildAppMenu()
	dockMenu := mc.BuildDockMenu()
	mc.mu.Lock()
	mc.currentMenu = appMenu
	mc.dockMenu = dockMenu
	mc.mu.Unlock()

	if mygo.App.IsReady() {
		mygo.App.SetMenu(appMenu)
		if runtime.GOOS == "darwin" {
			mygo.App.Dock.SetMenu(dockMenu)
		}
	}
}

// BindLifecycle subscribes to active player changes, state snapshots, and menu-affecting
// preferences so menus stay synchronized automatically. Call the returned function to unsubscribe.
func (mc *MenuController) BindLifecycle() func() {
	var cleanups []func()
	var activeUnsub func()
	var activeMu sync.Mutex
	var lastMenuState player.Snapshot
	var haveMenuState bool
	var watchedCore *player.Core

	if mc.deps.History != nil {
		cleanups = append(cleanups, mc.deps.History.Subscribe(func(recentChanged bool) {
			if recentChanged {
				if mygo.App.IsReady() {
					mygo.App.WhenReady(mc.Refresh)
				} else {
					mc.Refresh()
				}
			}
		}))
	}

	watchCore := func(core *player.Core) {
		activeMu.Lock()
		watchedCore = core
		haveMenuState = false
		if activeUnsub != nil {
			activeUnsub()
			activeUnsub = nil
		}
		if core != nil {
			activeUnsub = core.Info.OnChange(func() {
				state := menuState(core.Info.Snapshot())
				activeMu.Lock()
				if watchedCore != core {
					activeMu.Unlock()
					return
				}
				changed := !haveMenuState || !reflect.DeepEqual(lastMenuState, state)
				lastMenuState, haveMenuState = state, true
				activeMu.Unlock()
				if changed {
					mc.Refresh()
				}
			})
		}
		activeMu.Unlock()
		mc.Refresh()
	}

	if mc.deps.Manager != nil {
		cleanups = append(cleanups, mc.deps.Manager.OnActiveChanged(watchCore))
		watchCore(mc.deps.Manager.Active())
	} else {
		mc.Refresh()
	}

	for _, key := range []config.Key{
		config.KeySavedVideoFilters,
		config.KeySavedAudioFilters,
		config.KeyOnlineSubProvider,
		config.KeyDefaultEncoding,
		config.KeyEnableCmdN,
		config.KeyRecordRecentFiles,
		config.KeyTrackAllFilesInRecentOpenMenu,
	} {
		cleanups = append(cleanups, mc.deps.Config.Subscribe(key, func(config.Key, any) {
			mc.Refresh()
		}))
	}

	return func() {
		activeMu.Lock()
		watchedCore = nil
		if activeUnsub != nil {
			activeUnsub()
			activeUnsub = nil
		}
		activeMu.Unlock()
		for _, fn := range cleanups {
			if fn != nil {
				fn()
			}
		}
	}
}

// menuState retains only snapshot fields read while constructing the menus.
// Position, thumbnail progress and telemetry change frequently but do not
// affect any menu item. Keep this projection in sync with the builders.
func menuState(s player.Snapshot) player.Snapshot {
	return player.Snapshot{
		State: s.State, CurrentURL: s.CurrentURL, IsNetworkResource: s.IsNetworkResource,
		Speed: s.Speed, Volume: s.Volume, Muted: s.Muted, AudioDelay: s.AudioDelay,
		SubDelay: s.SubDelay, SubVisible: s.SubVisible,
		Aspect: s.Aspect, Crop: s.Crop, Rotation: s.Rotation, Deinterlace: s.Deinterlace, HWDec: s.HWDec,
		LoopStatus: s.LoopStatus, FileLoop: s.FileLoop, PlaylistLoop: s.PlaylistLoop,
		VideoTracks: s.VideoTracks, AudioTracks: s.AudioTracks, SubTracks: s.SubTracks, SecondSubTracks: s.SecondSubTracks,
		VID: s.VID, AID: s.AID, SID: s.SID, SecondSID: s.SecondSID,
		Playlist: s.Playlist, CurrentPlaylistIndex: s.CurrentPlaylistIndex,
		Chapters: s.Chapters, CurrentChapterIndex: s.CurrentChapterIndex,
		AudioDevices: s.AudioDevices, CurrentAudioDevice: s.CurrentAudioDevice,
		VideoFilters: s.VideoFilters, AudioFilters: s.AudioFilters,
		InMiniPlayer: s.InMiniPlayer, IsFullScreen: s.IsFullScreen, IsOnTop: s.IsOnTop, PIPStatus: s.PIPStatus,
	}
}

func (mc *MenuController) activeCore() *player.Core {
	if mc.deps.Manager == nil {
		return nil
	}
	if c := mc.deps.Manager.Active(); c != nil {
		return c
	}
	return mc.deps.Manager.LastActive()
}

func (mc *MenuController) snapshotFor(core *player.Core) (player.Snapshot, bool) {
	if core == nil {
		return player.Snapshot{Speed: 1, Volume: 100, SubScale: 1, SubVisible: true, SecondSubVisible: true}, false
	}
	return core.Info.Snapshot(), true
}

// BuildAppMenu builds the complete IINA menu hierarchy (App, File, Playback, Video,
// Audio, Subtitles, Plugin, Window, Help).
func (mc *MenuController) BuildAppMenu() *mygo.Menu {
	core := mc.activeCore()
	snap, hasCore := mc.snapshotFor(core)

	top := []*mygo.MenuItem{
		mc.buildAppSubmenu(),
		mc.buildFileMenu(core, snap, hasCore),
		mc.buildPlaybackMenu(core, snap, hasCore),
		mc.buildVideoMenu(core, snap, hasCore),
		mc.buildAudioMenu(core, snap, hasCore),
		mc.buildSubtitlesMenu(core, snap, hasCore),
		mc.buildPluginMenu(core),
		mc.buildWindowMenu(),
		mc.buildHelpMenu(),
	}
	return mygo.NewMenu(top)
}

// BuildContextMenu builds the right-click context menu for the given player core.
func (mc *MenuController) BuildContextMenu(core *player.Core) *mygo.Menu {
	if core == nil {
		core = mc.activeCore()
	}
	snap, hasCore := mc.snapshotFor(core)

	pauseLabel := "Pause"
	if snap.State == model.StatePaused || snap.State == model.StateIdle {
		pauseLabel = "Play"
	}
	fsLabel := "Enter Full Screen"
	if snap.IsFullScreen {
		fsLabel = "Exit Full Screen"
	}

	return mygo.NewMenu([]*mygo.MenuItem{
		{
			ID:       "ctx.togglePause",
			Label:    pauseLabel,
			Disabled: !hasCore,
			Click: func(*mygo.MenuItem, *mygo.Window) {
				if core != nil {
					_ = core.TogglePause()
				}
			},
		},
		{
			ID:       "ctx.stop",
			Label:    "Stop",
			Disabled: !hasCore,
			Click: func(*mygo.MenuItem, *mygo.Window) {
				if core != nil {
					_ = core.Stop()
				}
			},
		},
		mygo.Separator(),
		{
			ID:      "ctx.videoTrack",
			Label:   "Video Track",
			Submenu: mc.buildTrackSubmenu(core, model.TrackVideo, snap.VideoTracks, snap.VID, hasCore),
		},
		{
			ID:      "ctx.audioTrack",
			Label:   "Audio Track",
			Submenu: mc.buildTrackSubmenu(core, model.TrackAudio, snap.AudioTracks, snap.AID, hasCore),
		},
		{
			ID:      "ctx.subTrack",
			Label:   "Subtitle Track",
			Submenu: mc.buildTrackSubmenu(core, model.TrackSub, snap.SubTracks, snap.SID, hasCore),
		},
		{
			ID:      "ctx.chapters",
			Label:   "Chapters",
			Submenu: mc.buildChaptersSubmenu(core, snap, hasCore),
		},
		mygo.Separator(),
		{
			ID:       "ctx.screenshot",
			Label:    "Take a Screenshot",
			Disabled: !hasCore,
			Click: func(*mygo.MenuItem, *mygo.Window) {
				if core != nil {
					_ = core.Screenshot(mc.deps.Config.Bool(config.KeyScreenshotIncludeSubtitle))
				}
			},
		},
		{
			ID:       "ctx.fullScreen",
			Label:    fsLabel,
			Disabled: !hasCore,
			Click: func(*mygo.MenuItem, *mygo.Window) {
				if mc.deps.Actions.ToggleFullScreen != nil && core != nil {
					mc.deps.Actions.ToggleFullScreen(core)
				}
			},
		},
		{
			ID:       "ctx.pip",
			Label:    "Picture in Picture",
			Disabled: !hasCore,
			Click: func(*mygo.MenuItem, *mygo.Window) {
				if mc.deps.Actions.TogglePIP != nil && core != nil {
					mc.deps.Actions.TogglePIP(core)
				}
			},
		},
		{
			ID:       "ctx.musicMode",
			Label:    "Music Mode",
			Disabled: !hasCore,
			Click: func(*mygo.MenuItem, *mygo.Window) {
				if mc.deps.Actions.ToggleMusicMode != nil && core != nil {
					mc.deps.Actions.ToggleMusicMode(core)
				}
			},
		},
		mygo.Separator(),
		{
			ID:    "ctx.inspector",
			Label: "Inspector",
			Click: func(*mygo.MenuItem, *mygo.Window) {
				if mc.deps.Actions.OpenInspectorWindow != nil {
					mc.deps.Actions.OpenInspectorWindow()
				}
			},
		},
		{
			ID:    "ctx.settings",
			Label: "Settings…",
			Click: func(*mygo.MenuItem, *mygo.Window) {
				mc.openSettings("")
			},
		},
	})
}

// BuildDockMenu builds the macOS Dock icon right-click menu.
func (mc *MenuController) BuildDockMenu() *mygo.Menu {
	return mygo.NewMenu([]*mygo.MenuItem{
		{
			ID:    "dock.open",
			Label: "Open…",
			Click: func(*mygo.MenuItem, *mygo.Window) {
				if mc.deps.Actions.OpenFileDialog != nil {
					mc.deps.Actions.OpenFileDialog(false)
				}
			},
		},
		{
			ID:    "dock.openURL",
			Label: "Open URL…",
			Click: func(*mygo.MenuItem, *mygo.Window) {
				if mc.deps.Actions.OpenURLWindow != nil {
					mc.deps.Actions.OpenURLWindow(false)
				}
			},
		},
		{
			ID:    "dock.newWindow",
			Label: "New Window",
			Click: func(*mygo.MenuItem, *mygo.Window) {
				if mc.deps.Actions.NewWindow != nil {
					mc.deps.Actions.NewWindow()
				} else if mc.deps.Manager != nil {
					mc.deps.Manager.NewPlayerCore()
				}
			},
		},
		mygo.Separator(),
		{
			ID:    "dock.history",
			Label: "Playback History",
			Click: func(*mygo.MenuItem, *mygo.Window) {
				if mc.deps.Actions.OpenHistoryWindow != nil {
					mc.deps.Actions.OpenHistoryWindow()
				}
			},
		},
		{
			ID:    "dock.settings",
			Label: "Settings…",
			Click: func(*mygo.MenuItem, *mygo.Window) {
				mc.openSettings("")
			},
		},
	})
}

func (mc *MenuController) openSettings(pageID string) {
	if mc.deps.OnOpenSettingsPage != nil {
		mc.deps.OnOpenSettingsPage(pageID)
		return
	}
	if mc.deps.Actions.OpenSettingsWindow != nil {
		mc.deps.Actions.OpenSettingsWindow(pageID)
	}
}

func (mc *MenuController) buildAppSubmenu() *mygo.MenuItem {
	return &mygo.MenuItem{
		ID:    "menu.app",
		Label: "BeePlayer",
		Submenu: []*mygo.MenuItem{
			{
				ID:    "app.about",
				Label: "About BeePlayer",
				Click: func(*mygo.MenuItem, *mygo.Window) {
					if mc.deps.Actions.OpenAboutWindow != nil {
						mc.deps.Actions.OpenAboutWindow()
					}
				},
			},
			{
				ID:    "app.updates",
				Label: "Check for Updates…",
				Click: func(*mygo.MenuItem, *mygo.Window) {
					if mc.deps.OnCheckForUpdates != nil {
						mc.deps.OnCheckForUpdates()
					}
				},
			},
			mygo.Separator(),
			{
				ID:          "app.settings",
				Label:       "Settings…",
				Accelerator: "CmdOrCtrl+,",
				Click: func(*mygo.MenuItem, *mygo.Window) {
					mc.openSettings("")
				},
			},
			mygo.Separator(),
			{ID: "app.hide", Role: mygo.RoleHide},
			{ID: "app.hideOthers", Role: mygo.RoleHideOthers},
			{ID: "app.unhide", Role: mygo.RoleUnhide},
			mygo.Separator(),
			{
				ID:          "app.quit",
				Label:       "Quit BeePlayer",
				Role:        mygo.RoleQuit,
				Accelerator: "CmdOrCtrl+Q",
				Click: func(*mygo.MenuItem, *mygo.Window) {
					if mc.deps.Actions.QuitApp != nil {
						mc.deps.Actions.QuitApp()
					}
				},
			},
		},
	}
}

func (mc *MenuController) buildFileMenu(core *player.Core, snap player.Snapshot, hasCore bool) *mygo.MenuItem {
	hasFile := hasCore && snap.CurrentURL != ""
	newWindowShortcut := ""
	if mc.deps.Config.Bool(config.KeyEnableCmdN) {
		newWindowShortcut = "CmdOrCtrl+N"
	}
	return &mygo.MenuItem{
		ID:    "menu.file",
		Label: "File",
		Submenu: []*mygo.MenuItem{
			{
				ID:          "file.open",
				Label:       "Open…",
				Accelerator: "CmdOrCtrl+O",
				Click: func(*mygo.MenuItem, *mygo.Window) {
					if mc.deps.Actions.OpenFileDialog != nil {
						mc.deps.Actions.OpenFileDialog(false)
					}
				},
			},
			{
				ID:          "file.openNewWindow",
				Label:       "Open in New Window…",
				Accelerator: "CmdOrCtrl+Alt+O",
				Click: func(*mygo.MenuItem, *mygo.Window) {
					if mc.deps.Actions.OpenFileDialog != nil {
						mc.deps.Actions.OpenFileDialog(true)
					}
				},
			},
			{
				ID:          "file.openURL",
				Label:       "Open URL…",
				Accelerator: "CmdOrCtrl+Shift+O",
				Click: func(*mygo.MenuItem, *mygo.Window) {
					if mc.deps.Actions.OpenURLWindow != nil {
						mc.deps.Actions.OpenURLWindow(false)
					}
				},
			},
			{
				ID:          "file.openURLNewWindow",
				Label:       "Open URL in New Window…",
				Accelerator: "CmdOrCtrl+Alt+Shift+O",
				Click: func(*mygo.MenuItem, *mygo.Window) {
					if mc.deps.Actions.OpenURLWindow != nil {
						mc.deps.Actions.OpenURLWindow(true)
					}
				},
			},
			{
				ID:      "file.openRecent",
				Label:   "Open Recent",
				Submenu: mc.buildOpenRecentSubmenu(),
			},
			mygo.Separator(),
			{
				ID:       "file.savePlaylist",
				Label:    "Save Current Playlist…",
				Disabled: !hasCore || len(snap.Playlist) == 0,
				Click: func(*mygo.MenuItem, *mygo.Window) {
					if mc.deps.Actions.SavePlaylistDialog != nil && core != nil {
						mc.deps.Actions.SavePlaylistDialog(core)
					}
				},
			},
			{
				ID:       "file.showInFinder",
				Label:    "Show Current File in File Manager",
				Disabled: !hasFile || snap.IsNetworkResource,
				Click: func(*mygo.MenuItem, *mygo.Window) {
					if mc.deps.Actions.ShowExternalFile != nil {
						mc.deps.Actions.ShowExternalFile(snap.CurrentURL)
					} else if mc.deps.Extras != nil {
						_ = mc.deps.Extras.OpenInFileManager(snap.CurrentURL)
					}
				},
			},
			{
				ID:       "file.deleteCurrentFile",
				Label:    "Delete Current File",
				Disabled: !hasFile || snap.IsNetworkResource,
				Click: func(*mygo.MenuItem, *mygo.Window) {
					if mc.deps.Actions.DeleteCurrentFile != nil && core != nil {
						mc.deps.Actions.DeleteCurrentFile(core)
					} else if mc.deps.Extras != nil {
						_ = mc.deps.Extras.MoveToTrash(snap.CurrentURL)
					}
				},
			},
			mygo.Separator(),
			{
				ID:          "file.newWindow",
				Label:       "New Window",
				Accelerator: newWindowShortcut,
				Click: func(*mygo.MenuItem, *mygo.Window) {
					if mc.deps.Actions.NewWindow != nil {
						mc.deps.Actions.NewWindow()
					} else if mc.deps.Manager != nil {
						mc.deps.Manager.NewPlayerCore()
					}
				},
			},
			{
				ID:          "file.closeWindow",
				Label:       "Close Window",
				Role:        mygo.RoleClose,
				Accelerator: "CmdOrCtrl+W",
			},
		},
	}
}

func (mc *MenuController) buildOpenRecentSubmenu() []*mygo.MenuItem {
	var entries []model.HistoryEntry
	if mc.deps.History != nil && mc.deps.Config.Bool(config.KeyRecordRecentFiles) {
		entries = mc.deps.History.Entries()
		if !mc.deps.Config.Bool(config.KeyTrackAllFilesInRecentOpenMenu) {
			entries = slices.DeleteFunc(entries, func(e model.HistoryEntry) bool { return e.AutomaticPlaylistItem })
		}
	}
	if len(entries) == 0 {
		return []*mygo.MenuItem{
			{ID: "file.openRecent.empty", Label: "No Recent Items", Disabled: true},
		}
	}
	limit := min(len(entries), 15)
	items := make([]*mygo.MenuItem, 0, limit+2)
	for i := 0; i < limit; i++ {
		e := entries[i]
		label := e.Name
		if label == "" {
			label = filepath.Base(e.URL)
		}
		targetURL := e.URL
		items = append(items, &mygo.MenuItem{
			ID:    fmt.Sprintf("file.openRecent.%d", i),
			Label: label,
			Click: func(*mygo.MenuItem, *mygo.Window) {
				if mc.deps.OpenRecent != nil {
					mc.deps.OpenRecent(targetURL)
				} else if mc.deps.Manager != nil {
					mc.deps.Manager.OpenURLs([]string{targetURL}, false)
				}
			},
		})
	}
	items = append(items, mygo.Separator(), &mygo.MenuItem{
		ID:    "file.openRecent.clear",
		Label: "Clear Menu",
		Click: func(*mygo.MenuItem, *mygo.Window) {
			if mc.deps.History != nil {
				_ = mc.deps.History.Clear()
				mc.Refresh()
			}
		},
	})
	return items
}

func (mc *MenuController) buildPlaybackMenu(core *player.Core, snap player.Snapshot, hasCore bool) *mygo.MenuItem {
	pauseLabel := "Pause"
	if snap.State == model.StatePaused || snap.State == model.StateIdle {
		pauseLabel = "Play"
	}
	exactSeek := config.SeekOption(mc.deps.Config.Int(config.KeyUseExactSeek)) == config.SeekOptionExact

	return &mygo.MenuItem{
		ID:    "menu.playback",
		Label: "Playback",
		Submenu: []*mygo.MenuItem{
			{
				ID:          "playback.togglePause",
				Label:       pauseLabel,
				Accelerator: "Space",
				Disabled:    !hasCore,
				Click: func(*mygo.MenuItem, *mygo.Window) {
					if core != nil {
						_ = core.TogglePause()
					}
				},
			},
			{
				ID:          "playback.stop",
				Label:       "Stop",
				Accelerator: "CmdOrCtrl+.",
				Disabled:    !hasCore,
				Click: func(*mygo.MenuItem, *mygo.Window) {
					if core != nil {
						_ = core.Stop()
					}
				},
			},
			mygo.Separator(),
			{
				ID:          "playback.stepForward",
				Label:       "Step Forward 5s",
				Accelerator: "Right",
				Disabled:    !hasCore,
				Click: func(*mygo.MenuItem, *mygo.Window) {
					if core != nil {
						_ = core.Seek(5, exactSeek)
					}
				},
			},
			{
				ID:          "playback.nextFrame",
				Label:       "Next Frame",
				Accelerator: ".",
				Disabled:    !hasCore,
				Click: func(*mygo.MenuItem, *mygo.Window) {
					if core != nil {
						_ = core.FrameStep()
					}
				},
			},
			{
				ID:          "playback.stepBackward",
				Label:       "Step Backward 5s",
				Accelerator: "Left",
				Disabled:    !hasCore,
				Click: func(*mygo.MenuItem, *mygo.Window) {
					if core != nil {
						_ = core.Seek(-5, exactSeek)
					}
				},
			},
			{
				ID:          "playback.prevFrame",
				Label:       "Previous Frame",
				Accelerator: ",",
				Disabled:    !hasCore,
				Click: func(*mygo.MenuItem, *mygo.Window) {
					if core != nil {
						_ = core.FrameBackStep()
					}
				},
			},
			{
				ID:       "playback.jumpToBeginning",
				Label:    "Jump to Beginning",
				Disabled: !hasCore,
				Click: func(*mygo.MenuItem, *mygo.Window) {
					if core != nil {
						_ = core.JumpToBeginning()
					}
				},
			},
			{
				ID:          "playback.jumpTo",
				Label:       "Jump to…",
				Accelerator: "CmdOrCtrl+J",
				Disabled:    !hasCore,
				Click: func(*mygo.MenuItem, *mygo.Window) {
					if mc.deps.OnJumpToDialog != nil && core != nil {
						mc.deps.OnJumpToDialog(core)
					}
				},
			},
			mygo.Separator(),
			{
				ID:       "playback.speedIndicator",
				Label:    fmt.Sprintf("Speed: %.2fx", snap.Speed),
				Disabled: true,
			},
			{
				ID:          "playback.speedUp",
				Label:       "Speed Up",
				Accelerator: "CmdOrCtrl+]",
				Disabled:    !hasCore,
				Click: func(*mygo.MenuItem, *mygo.Window) {
					if core != nil {
						_ = core.SpeedUp(false)
					}
				},
			},
			{
				ID:          "playback.speedUpSlightly",
				Label:       "Speed Up Slightly",
				Accelerator: "CmdOrCtrl+Alt+]",
				Disabled:    !hasCore,
				Click: func(*mygo.MenuItem, *mygo.Window) {
					if core != nil {
						_ = core.SpeedUp(true)
					}
				},
			},
			{
				ID:          "playback.speedDown",
				Label:       "Speed Down",
				Accelerator: "CmdOrCtrl+[",
				Disabled:    !hasCore,
				Click: func(*mygo.MenuItem, *mygo.Window) {
					if core != nil {
						_ = core.SpeedDown(false)
					}
				},
			},
			{
				ID:          "playback.speedDownSlightly",
				Label:       "Speed Down Slightly",
				Accelerator: "CmdOrCtrl+Alt+[",
				Disabled:    !hasCore,
				Click: func(*mygo.MenuItem, *mygo.Window) {
					if core != nil {
						_ = core.SpeedDown(true)
					}
				},
			},
			{
				ID:          "playback.speedReset",
				Label:       "Reset Speed",
				Accelerator: "CmdOrCtrl+\\",
				Disabled:    !hasCore,
				Click: func(*mygo.MenuItem, *mygo.Window) {
					if core != nil {
						_ = core.ResetSpeed()
					}
				},
			},
			mygo.Separator(),
			{
				ID:          "playback.screenshot",
				Label:       "Take a Screenshot",
				Accelerator: "CmdOrCtrl+S",
				Disabled:    !hasCore,
				Click: func(*mygo.MenuItem, *mygo.Window) {
					if core != nil {
						_ = core.Screenshot(mc.deps.Config.Bool(config.KeyScreenshotIncludeSubtitle))
					}
				},
			},
			{
				ID:          "playback.advancedScreenshot",
				Label:       "Advanced Screenshot (Video Only)",
				Accelerator: "CmdOrCtrl+Alt+S",
				Disabled:    !hasCore,
				Click: func(*mygo.MenuItem, *mygo.Window) {
					if core != nil {
						_ = core.Screenshot(false)
					}
				},
			},
			{
				ID:    "playback.gotoScreenshotFolder",
				Label: "Go to Screenshot Folder",
				Click: func(*mygo.MenuItem, *mygo.Window) {
					if mc.deps.OnOpenScreenshotFolder != nil {
						mc.deps.OnOpenScreenshotFolder()
					} else if mc.deps.Extras != nil {
						_ = mc.deps.Extras.OpenInFileManager(mc.deps.Config.String(config.KeyScreenshotFolder))
					}
				},
			},
			mygo.Separator(),
			{
				ID:          "playback.abLoop",
				Label:       "A-B Loop",
				Type:        mygo.MenuItemCheckbox,
				Checked:     snap.LoopStatus != model.LoopCleared,
				Accelerator: "CmdOrCtrl+L",
				Disabled:    !hasCore,
				Click: func(*mygo.MenuItem, *mygo.Window) {
					if core != nil {
						_ = core.ABLoop()
					}
				},
			},
			{
				ID:          "playback.fileLoop",
				Label:       "File Loop",
				Type:        mygo.MenuItemCheckbox,
				Checked:     snap.FileLoop,
				Accelerator: "CmdOrCtrl+Shift+L",
				Disabled:    !hasCore,
				Click: func(*mygo.MenuItem, *mygo.Window) {
					if core != nil {
						_ = core.ToggleFileLoop()
					}
				},
			},
			mygo.Separator(),
			{
				ID:          "playback.playlistPanel",
				Label:       "Playlist Panel",
				Accelerator: "CmdOrCtrl+Shift+P",
				Disabled:    !hasCore,
				Click: func(*mygo.MenuItem, *mygo.Window) {
					if mc.deps.Actions.ToggleSidebar != nil && core != nil {
						mc.deps.Actions.ToggleSidebar(core, bui.SidebarPlaylist)
					}
				},
			},
			{
				ID:      "playback.playlist",
				Label:   "Playlist",
				Submenu: mc.buildPlaylistSubmenu(core, snap, hasCore),
			},
			{
				ID:       "playback.playlistLoop",
				Label:    "Playlist Loop",
				Type:     mygo.MenuItemCheckbox,
				Checked:  snap.PlaylistLoop,
				Disabled: !hasCore,
				Click: func(*mygo.MenuItem, *mygo.Window) {
					if core != nil {
						_ = core.TogglePlaylistLoop()
					}
				},
			},
			{
				ID:          "playback.nextMedia",
				Label:       "Next Media",
				Accelerator: "CmdOrCtrl+Right",
				Disabled:    !hasCore,
				Click: func(*mygo.MenuItem, *mygo.Window) {
					if core != nil {
						_ = core.PlaylistNext()
					}
				},
			},
			{
				ID:          "playback.prevMedia",
				Label:       "Previous Media",
				Accelerator: "CmdOrCtrl+Left",
				Disabled:    !hasCore,
				Click: func(*mygo.MenuItem, *mygo.Window) {
					if core != nil {
						_ = core.PlaylistPrev()
					}
				},
			},
			mygo.Separator(),
			{
				ID:          "playback.chaptersPanel",
				Label:       "Chapters Panel",
				Accelerator: "CmdOrCtrl+Shift+C",
				Disabled:    !hasCore,
				Click: func(*mygo.MenuItem, *mygo.Window) {
					if mc.deps.Actions.ToggleSidebar != nil && core != nil {
						mc.deps.Actions.ToggleSidebar(core, bui.SidebarChapters)
					}
				},
			},
			{
				ID:      "playback.chapters",
				Label:   "Chapters",
				Submenu: mc.buildChaptersSubmenu(core, snap, hasCore),
			},
			{
				ID:       "playback.nextChapter",
				Label:    "Next Chapter",
				Disabled: !hasCore || len(snap.Chapters) == 0,
				Click: func(*mygo.MenuItem, *mygo.Window) {
					if core != nil {
						_ = core.NextChapter()
					}
				},
			},
			{
				ID:       "playback.prevChapter",
				Label:    "Previous Chapter",
				Disabled: !hasCore || len(snap.Chapters) == 0,
				Click: func(*mygo.MenuItem, *mygo.Window) {
					if core != nil {
						_ = core.PrevChapter()
					}
				},
			},
			mygo.Separator(),
			{
				ID:          "playback.history",
				Label:       "Playback History",
				Accelerator: "CmdOrCtrl+H",
				Click: func(*mygo.MenuItem, *mygo.Window) {
					if mc.deps.Actions.OpenHistoryWindow != nil {
						mc.deps.Actions.OpenHistoryWindow()
					}
				},
			},
		},
	}
}

func (mc *MenuController) buildPlaylistSubmenu(core *player.Core, snap player.Snapshot, hasCore bool) []*mygo.MenuItem {
	if !hasCore || len(snap.Playlist) == 0 {
		return []*mygo.MenuItem{{ID: "playback.playlist.empty", Label: "<Empty>", Disabled: true}}
	}
	items := make([]*mygo.MenuItem, 0, len(snap.Playlist))
	for i, p := range snap.Playlist {
		idx := i
		label := p.Title
		if label == "" {
			label = filepath.Base(p.Filename)
		}
		checked := p.IsCurrent || i == snap.CurrentPlaylistIndex
		items = append(items, &mygo.MenuItem{
			ID:      fmt.Sprintf("playback.playlist.%d", idx),
			Label:   label,
			Type:    mygo.MenuItemRadio,
			Checked: checked,
			Click: func(*mygo.MenuItem, *mygo.Window) {
				if core != nil {
					_ = core.PlayPlaylistIndex(idx)
				}
			},
		})
	}
	return items
}

func (mc *MenuController) buildChaptersSubmenu(core *player.Core, snap player.Snapshot, hasCore bool) []*mygo.MenuItem {
	if !hasCore || len(snap.Chapters) == 0 {
		return []*mygo.MenuItem{{ID: "playback.chapters.empty", Label: "<No Chapters>", Disabled: true}}
	}
	items := make([]*mygo.MenuItem, 0, len(snap.Chapters))
	for i, ch := range snap.Chapters {
		idx := i
		title := ch.Title
		if title == "" {
			title = fmt.Sprintf("Chapter %d", i+1)
		}
		label := fmt.Sprintf("%s – %s", model.FormatVideoTime(ch.Time, false), title)
		items = append(items, &mygo.MenuItem{
			ID:      fmt.Sprintf("playback.chapters.%d", idx),
			Label:   label,
			Type:    mygo.MenuItemRadio,
			Checked: i == snap.CurrentChapterIndex,
			Click: func(*mygo.MenuItem, *mygo.Window) {
				if core != nil {
					_ = core.PlayChapter(idx)
				}
			},
		})
	}
	return items
}

func (mc *MenuController) buildVideoMenu(core *player.Core, snap player.Snapshot, hasCore bool) *mygo.MenuItem {
	fsLabel := "Enter Full Screen"
	if snap.IsFullScreen {
		fsLabel = "Exit Full Screen"
	}
	pipLabel := "Enter Picture in Picture"
	if snap.PIPStatus == platform.PIPInPIP {
		pipLabel = "Exit Picture in Picture"
	}
	musicLabel := "Switch to Music Mode"
	if snap.InMiniPlayer {
		musicLabel = "Exit Music Mode"
	}

	return &mygo.MenuItem{
		ID:    "menu.video",
		Label: "Video",
		Submenu: []*mygo.MenuItem{
			{
				ID:          "video.quickSettings",
				Label:       "Quick Settings Panel",
				Accelerator: "CmdOrCtrl+Shift+V",
				Disabled:    !hasCore,
				Click: func(*mygo.MenuItem, *mygo.Window) {
					if mc.deps.Actions.ToggleSidebar != nil && core != nil {
						mc.deps.Actions.ToggleSidebar(core, bui.SidebarVideo)
					}
				},
			},
			{
				ID:      "video.track",
				Label:   "Video Track",
				Submenu: mc.buildTrackSubmenu(core, model.TrackVideo, snap.VideoTracks, snap.VID, hasCore),
			},
			mygo.Separator(),
			{
				ID:      "video.aspect",
				Label:   "Aspect Ratio",
				Submenu: mc.buildAspectSubmenu(core, snap, hasCore),
			},
			{
				ID:      "video.crop",
				Label:   "Crop",
				Submenu: mc.buildCropSubmenu(core, snap, hasCore),
			},
			{
				ID:      "video.rotation",
				Label:   "Rotation",
				Submenu: mc.buildRotationSubmenu(core, snap, hasCore),
			},
			{
				ID:      "video.flip",
				Label:   "Flip",
				Submenu: mc.buildFlipSubmenu(core, snap, hasCore),
			},
			mygo.Separator(),
			{
				ID:       "video.deinterlace",
				Label:    "Deinterlace",
				Type:     mygo.MenuItemCheckbox,
				Checked:  snap.Deinterlace,
				Disabled: !hasCore,
				Click: func(*mygo.MenuItem, *mygo.Window) {
					if core != nil {
						_ = core.ToggleDeinterlace()
					}
				},
			},
			{
				ID:       "video.hwdec",
				Label:    "Hardware Decoding",
				Type:     mygo.MenuItemCheckbox,
				Checked:  snap.HWDec != "" && snap.HWDec != "no",
				Disabled: !hasCore,
				Click: func(*mygo.MenuItem, *mygo.Window) {
					if core != nil {
						_ = core.ToggleHardwareDecoding()
					}
				},
			},
			mygo.Separator(),
			{
				ID:          "video.halfSize",
				Label:       "Half Size",
				Accelerator: "CmdOrCtrl+0",
				Disabled:    !hasCore,
				Click: func(*mygo.MenuItem, *mygo.Window) {
					if mc.deps.OnSetWindowSize != nil && core != nil {
						mc.deps.OnSetWindowSize(core, 0.5)
					}
				},
			},
			{
				ID:          "video.normalSize",
				Label:       "Normal Size",
				Accelerator: "CmdOrCtrl+1",
				Disabled:    !hasCore,
				Click: func(*mygo.MenuItem, *mygo.Window) {
					if mc.deps.OnSetWindowSize != nil && core != nil {
						mc.deps.OnSetWindowSize(core, 1.0)
					}
				},
			},
			{
				ID:          "video.doubleSize",
				Label:       "Double Size",
				Accelerator: "CmdOrCtrl+2",
				Disabled:    !hasCore,
				Click: func(*mygo.MenuItem, *mygo.Window) {
					if mc.deps.OnSetWindowSize != nil && core != nil {
						mc.deps.OnSetWindowSize(core, 2.0)
					}
				},
			},
			{
				ID:          "video.fitToScreen",
				Label:       "Fit to Screen",
				Accelerator: "CmdOrCtrl+3",
				Disabled:    !hasCore,
				Click: func(*mygo.MenuItem, *mygo.Window) {
					if mc.deps.OnSetWindowSize != nil && core != nil {
						mc.deps.OnSetWindowSize(core, -1)
					}
				},
			},
			mygo.Separator(),
			{
				ID:          "video.fullScreen",
				Label:       fsLabel,
				Accelerator: "Ctrl+CmdOrCtrl+F",
				Disabled:    !hasCore,
				Click: func(*mygo.MenuItem, *mygo.Window) {
					if mc.deps.Actions.ToggleFullScreen != nil && core != nil {
						mc.deps.Actions.ToggleFullScreen(core)
					}
				},
			},
			{
				ID:          "video.pip",
				Label:       pipLabel,
				Accelerator: "CmdOrCtrl+Shift+I",
				Disabled:    !hasCore,
				Click: func(*mygo.MenuItem, *mygo.Window) {
					if mc.deps.Actions.TogglePIP != nil && core != nil {
						mc.deps.Actions.TogglePIP(core)
					}
				},
			},
			{
				ID:          "video.floatOnTop",
				Label:       "Float on Top",
				Type:        mygo.MenuItemCheckbox,
				Checked:     snap.IsOnTop,
				Accelerator: "CmdOrCtrl+T",
				Disabled:    !hasCore,
				Click: func(*mygo.MenuItem, *mygo.Window) {
					if mc.deps.OnToggleFloatOnTop != nil && core != nil {
						mc.deps.OnToggleFloatOnTop(core)
					}
				},
			},
			{
				ID:          "video.musicMode",
				Label:       musicLabel,
				Accelerator: "CmdOrCtrl+Alt+M",
				Disabled:    !hasCore,
				Click: func(*mygo.MenuItem, *mygo.Window) {
					if mc.deps.Actions.ToggleMusicMode != nil && core != nil {
						mc.deps.Actions.ToggleMusicMode(core)
					}
				},
			},
			mygo.Separator(),
			{
				ID:          "video.filters",
				Label:       "Video Filters…",
				Accelerator: "CmdOrCtrl+Shift+F",
				Click: func(*mygo.MenuItem, *mygo.Window) {
					if mc.deps.Actions.OpenVideoFilterWindow != nil {
						mc.deps.Actions.OpenVideoFilterWindow()
					}
				},
			},
			{
				ID:      "video.savedFilters",
				Label:   "Saved Video Filters",
				Submenu: mc.buildSavedFiltersSubmenu(core, true, snap.VideoFilters, hasCore),
			},
		},
	}
}

func (mc *MenuController) buildAspectSubmenu(core *player.Core, snap player.Snapshot, hasCore bool) []*mygo.MenuItem {
	cur := snap.Aspect
	if cur == "" || cur == "-1" {
		cur = "Default"
	}
	items := []*mygo.MenuItem{
		{
			ID:       "video.aspect.default",
			Label:    "Default",
			Type:     mygo.MenuItemRadio,
			Checked:  cur == "Default",
			Disabled: !hasCore,
			Click: func(*mygo.MenuItem, *mygo.Window) {
				if core != nil {
					_ = core.SetAspect("-1")
				}
			},
		},
	}
	for _, a := range StandardAspects {
		aspect := a
		items = append(items, &mygo.MenuItem{
			ID:       "video.aspect." + aspect,
			Label:    aspect,
			Type:     mygo.MenuItemRadio,
			Checked:  cur == aspect,
			Disabled: !hasCore,
			Click: func(*mygo.MenuItem, *mygo.Window) {
				if core != nil {
					_ = core.SetAspect(aspect)
				}
			},
		})
	}
	return items
}

func (mc *MenuController) buildCropSubmenu(core *player.Core, snap player.Snapshot, hasCore bool) []*mygo.MenuItem {
	cur := snap.Crop
	if cur == "" {
		cur = "None"
	}
	items := []*mygo.MenuItem{
		{
			ID:       "video.crop.none",
			Label:    "None",
			Type:     mygo.MenuItemRadio,
			Checked:  cur == "None",
			Disabled: !hasCore,
			Click: func(*mygo.MenuItem, *mygo.Window) {
				if core != nil {
					_ = core.SetCrop("")
				}
			},
		},
	}
	for _, c := range StandardAspects {
		crop := c
		items = append(items, &mygo.MenuItem{
			ID:       "video.crop." + crop,
			Label:    crop,
			Type:     mygo.MenuItemRadio,
			Checked:  cur == crop,
			Disabled: !hasCore,
			Click: func(*mygo.MenuItem, *mygo.Window) {
				if core != nil {
					_ = core.SetCrop(crop)
				}
			},
		})
	}
	items = append(items, mygo.Separator(), &mygo.MenuItem{
		ID:       "video.crop.interactive",
		Label:    "Interactive Crop…",
		Disabled: !hasCore,
		Click: func(*mygo.MenuItem, *mygo.Window) {
			if mc.deps.Actions.EnterInteractiveCrop != nil && core != nil {
				mc.deps.Actions.EnterInteractiveCrop(core)
			}
		},
	})
	return items
}

func (mc *MenuController) buildRotationSubmenu(core *player.Core, snap player.Snapshot, hasCore bool) []*mygo.MenuItem {
	items := make([]*mygo.MenuItem, 0, len(StandardRotates))
	for _, deg := range StandardRotates {
		r := deg
		items = append(items, &mygo.MenuItem{
			ID:       fmt.Sprintf("video.rotation.%d", r),
			Label:    fmt.Sprintf("%d°", r),
			Type:     mygo.MenuItemRadio,
			Checked:  snap.Rotation%360 == r,
			Disabled: !hasCore,
			Click: func(*mygo.MenuItem, *mygo.Window) {
				if core != nil {
					_ = core.SetRotation(r)
				}
			},
		})
	}
	return items
}

func (mc *MenuController) buildFlipSubmenu(core *player.Core, snap player.Snapshot, hasCore bool) []*mygo.MenuItem {
	hasHFlip := hasActiveFilter(snap.VideoFilters, "hflip")
	hasVFlip := hasActiveFilter(snap.VideoFilters, "vflip")
	return []*mygo.MenuItem{
		{
			ID:       "video.flip.horizontal",
			Label:    "Flip Horizontal (Mirror)",
			Type:     mygo.MenuItemCheckbox,
			Checked:  hasHFlip,
			Disabled: !hasCore,
			Click: func(*mygo.MenuItem, *mygo.Window) {
				if core != nil {
					_ = core.ToggleFlipHorizontal()
				}
			},
		},
		{
			ID:       "video.flip.vertical",
			Label:    "Flip Vertical",
			Type:     mygo.MenuItemCheckbox,
			Checked:  hasVFlip,
			Disabled: !hasCore,
			Click: func(*mygo.MenuItem, *mygo.Window) {
				if core != nil {
					_ = core.ToggleFlipVertical()
				}
			},
		},
	}
}

func hasActiveFilter(filters []model.Filter, name string) bool {
	for _, f := range filters {
		if f.Enabled && (f.Name == name || strings.Contains(f.StringFormat(), name)) {
			return true
		}
	}
	return false
}

func (mc *MenuController) buildAudioMenu(core *player.Core, snap player.Snapshot, hasCore bool) *mygo.MenuItem {
	volLabel := fmt.Sprintf("Volume: %.0f%%", snap.Volume)
	if snap.Muted {
		volLabel += " (Muted)"
	}
	return &mygo.MenuItem{
		ID:    "menu.audio",
		Label: "Audio",
		Submenu: []*mygo.MenuItem{
			{
				ID:          "audio.quickSettings",
				Label:       "Quick Settings Panel",
				Accelerator: "CmdOrCtrl+Shift+A",
				Disabled:    !hasCore,
				Click: func(*mygo.MenuItem, *mygo.Window) {
					if mc.deps.Actions.ToggleSidebar != nil && core != nil {
						mc.deps.Actions.ToggleSidebar(core, bui.SidebarAudio)
					}
				},
			},
			{
				ID:      "audio.track",
				Label:   "Audio Track",
				Submenu: mc.buildTrackSubmenu(core, model.TrackAudio, snap.AudioTracks, snap.AID, hasCore),
			},
			{
				ID:       "audio.loadExternal",
				Label:    "Load External Audio Track…",
				Disabled: !hasCore,
				Click: func(*mygo.MenuItem, *mygo.Window) {
					if mc.deps.Actions.LoadExternalAudDialog != nil && core != nil {
						mc.deps.Actions.LoadExternalAudDialog(core)
					}
				},
			},
			mygo.Separator(),
			{
				ID:       "audio.volumeIndicator",
				Label:    volLabel,
				Disabled: true,
			},
			{
				ID:          "audio.volumeUp",
				Label:       "Volume +5%",
				Accelerator: "Up",
				Disabled:    !hasCore,
				Click: func(*mygo.MenuItem, *mygo.Window) {
					if core != nil {
						_ = core.ChangeVolume(5)
					}
				},
			},
			{
				ID:          "audio.volumeDown",
				Label:       "Volume -5%",
				Accelerator: "Down",
				Disabled:    !hasCore,
				Click: func(*mygo.MenuItem, *mygo.Window) {
					if core != nil {
						_ = core.ChangeVolume(-5)
					}
				},
			},
			{
				ID:          "audio.mute",
				Label:       "Mute",
				Type:        mygo.MenuItemCheckbox,
				Checked:     snap.Muted,
				Accelerator: "M",
				Disabled:    !hasCore,
				Click: func(*mygo.MenuItem, *mygo.Window) {
					if core != nil {
						_ = core.ToggleMute()
					}
				},
			},
			mygo.Separator(),
			{
				ID:       "audio.delayIndicator",
				Label:    fmt.Sprintf("Audio Delay: %+.2fs", snap.AudioDelay),
				Disabled: true,
			},
			{
				ID:       "audio.delayUp",
				Label:    "Audio Delay +0.5s",
				Disabled: !hasCore,
				Click: func(*mygo.MenuItem, *mygo.Window) {
					if core != nil {
						_ = core.SetAudioDelay(core.Info.Snapshot().AudioDelay + 0.5)
					}
				},
			},
			{
				ID:       "audio.delayDown",
				Label:    "Audio Delay -0.5s",
				Disabled: !hasCore,
				Click: func(*mygo.MenuItem, *mygo.Window) {
					if core != nil {
						_ = core.SetAudioDelay(core.Info.Snapshot().AudioDelay - 0.5)
					}
				},
			},
			{
				ID:       "audio.delayReset",
				Label:    "Reset Audio Delay",
				Disabled: !hasCore,
				Click: func(*mygo.MenuItem, *mygo.Window) {
					if core != nil {
						_ = core.SetAudioDelay(0)
					}
				},
			},
			mygo.Separator(),
			{
				ID:      "audio.device",
				Label:   "Audio Device",
				Submenu: mc.buildAudioDeviceSubmenu(core, snap, hasCore),
			},
			mygo.Separator(),
			{
				ID:    "audio.filters",
				Label: "Audio Filters…",
				Click: func(*mygo.MenuItem, *mygo.Window) {
					if mc.deps.Actions.OpenAudioFilterWindow != nil {
						mc.deps.Actions.OpenAudioFilterWindow()
					}
				},
			},
			{
				ID:      "audio.savedFilters",
				Label:   "Saved Audio Filters",
				Submenu: mc.buildSavedFiltersSubmenu(core, false, snap.AudioFilters, hasCore),
			},
		},
	}
}

func (mc *MenuController) buildAudioDeviceSubmenu(core *player.Core, snap player.Snapshot, hasCore bool) []*mygo.MenuItem {
	devices := snap.AudioDevices
	if len(devices) == 0 {
		devices = []model.AudioDevice{{Name: "auto", Desc: "Autoselect device"}}
	}
	cur := snap.CurrentAudioDevice
	if cur == "" {
		cur = mc.deps.Config.String(config.KeyAudioDevice)
	}
	if cur == "" {
		cur = "auto"
	}
	items := make([]*mygo.MenuItem, 0, len(devices))
	for i, dev := range devices {
		d := dev
		label := d.Desc
		if label == "" {
			label = d.Name
		}
		items = append(items, &mygo.MenuItem{
			ID:       fmt.Sprintf("audio.device.%d", i),
			Label:    label,
			Type:     mygo.MenuItemRadio,
			Checked:  d.Name == cur,
			Disabled: !hasCore,
			Click: func(*mygo.MenuItem, *mygo.Window) {
				if core != nil {
					_ = core.SetAudioDevice(d.Name)
				}
			},
		})
	}
	return items
}

func (mc *MenuController) buildSubtitlesMenu(core *player.Core, snap player.Snapshot, hasCore bool) *mygo.MenuItem {
	hideLabel := "Hide Subtitles"
	if !snap.SubVisible {
		hideLabel = "Show Subtitles"
	}
	secondTracks := snap.SecondSubTracks
	if len(secondTracks) == 0 {
		secondTracks = snap.SubTracks
	}
	providerID := mc.deps.Config.String(config.KeyOnlineSubProvider)
	if providerID == "" {
		providerID = subtitle.OpenSubID
	}
	providerName := mc.onlineProviderName(providerID)

	return &mygo.MenuItem{
		ID:    "menu.subtitles",
		Label: "Subtitles",
		Submenu: []*mygo.MenuItem{
			{
				ID:          "sub.quickSettings",
				Label:       "Quick Settings Panel",
				Accelerator: "CmdOrCtrl+Shift+S",
				Disabled:    !hasCore,
				Click: func(*mygo.MenuItem, *mygo.Window) {
					if mc.deps.Actions.ToggleSidebar != nil && core != nil {
						mc.deps.Actions.ToggleSidebar(core, bui.SidebarSubtitles)
					}
				},
			},
			{
				ID:      "sub.track",
				Label:   "Subtitle Track",
				Submenu: mc.buildTrackSubmenu(core, model.TrackSub, snap.SubTracks, snap.SID, hasCore),
			},
			{
				ID:      "sub.secondTrack",
				Label:   "Second Subtitle Track",
				Submenu: mc.buildTrackSubmenu(core, model.TrackSecondSub, secondTracks, snap.SecondSID, hasCore),
			},
			{
				ID:       "sub.toggleVisible",
				Label:    hideLabel,
				Type:     mygo.MenuItemCheckbox,
				Checked:  !snap.SubVisible,
				Disabled: !hasCore,
				Click: func(*mygo.MenuItem, *mygo.Window) {
					if core != nil {
						_ = core.SetSubVisible(!core.Info.Snapshot().SubVisible)
					}
				},
			},
			{
				ID:       "sub.loadExternal",
				Label:    "Load External Subtitle…",
				Disabled: !hasCore,
				Click: func(*mygo.MenuItem, *mygo.Window) {
					if mc.deps.Actions.LoadExternalSubDialog != nil && core != nil {
						mc.deps.Actions.LoadExternalSubDialog(core)
					}
				},
			},
			mygo.Separator(),
			{
				ID:       "sub.findOnline",
				Label:    fmt.Sprintf("Find Online Subtitles (%s)…", providerName),
				Disabled: !hasCore,
				Click: func(*mygo.MenuItem, *mygo.Window) {
					if mc.deps.Actions.ShowOnlineSubChooser != nil && core != nil {
						mc.deps.Actions.ShowOnlineSubChooser(core)
					}
				},
			},
			{
				ID:      "sub.onlineSource",
				Label:   "Online Subtitle Source",
				Submenu: mc.buildOnlineSubSourceSubmenu(providerID),
			},
			{
				ID:      "sub.encoding",
				Label:   "Encoding",
				Submenu: mc.buildEncodingSubmenu(core),
			},
			mygo.Separator(),
			{
				ID:       "sub.delayIndicator",
				Label:    fmt.Sprintf("Subtitle Delay: %+.2fs", snap.SubDelay),
				Disabled: true,
			},
			{
				ID:       "sub.delayUp",
				Label:    "Subtitle Delay +0.5s",
				Disabled: !hasCore,
				Click: func(*mygo.MenuItem, *mygo.Window) {
					if core != nil {
						_ = core.SetSubDelay(core.Info.Snapshot().SubDelay + 0.5)
					}
				},
			},
			{
				ID:       "sub.delayDown",
				Label:    "Subtitle Delay -0.5s",
				Disabled: !hasCore,
				Click: func(*mygo.MenuItem, *mygo.Window) {
					if core != nil {
						_ = core.SetSubDelay(core.Info.Snapshot().SubDelay - 0.5)
					}
				},
			},
			{
				ID:       "sub.delayReset",
				Label:    "Reset Subtitle Delay",
				Disabled: !hasCore,
				Click: func(*mygo.MenuItem, *mygo.Window) {
					if core != nil {
						_ = core.SetSubDelay(0)
					}
				},
			},
			mygo.Separator(),
			{
				ID:       "sub.scaleUp",
				Label:    "Scale Larger",
				Disabled: !hasCore,
				Click: func(*mygo.MenuItem, *mygo.Window) {
					if core != nil {
						_ = core.SetSubScale(core.Info.Snapshot().SubScale * 1.1)
					}
				},
			},
			{
				ID:       "sub.scaleDown",
				Label:    "Scale Smaller",
				Disabled: !hasCore,
				Click: func(*mygo.MenuItem, *mygo.Window) {
					if core != nil {
						_ = core.SetSubScale(core.Info.Snapshot().SubScale / 1.1)
					}
				},
			},
			{
				ID:       "sub.scaleReset",
				Label:    "Reset Scale",
				Disabled: !hasCore,
				Click: func(*mygo.MenuItem, *mygo.Window) {
					if core != nil {
						_ = core.SetSubScale(1.0)
					}
				},
			},
			{
				ID:       "sub.font",
				Label:    "Font…",
				Disabled: !hasCore,
				Click: func(*mygo.MenuItem, *mygo.Window) {
					if mc.deps.OnSubFontDialog != nil && core != nil {
						mc.deps.OnSubFontDialog(core)
					} else {
						mc.openSettings("subtitles")
					}
				},
			},
		},
	}
}

func (mc *MenuController) onlineProviderName(id string) string {
	if mc.deps.Subtitles != nil {
		if p, ok := mc.deps.Subtitles.Get(id); ok {
			return p.Name()
		}
	}
	switch id {
	case subtitle.OpenSubID:
		return "OpenSubtitles"
	case subtitle.ShooterID:
		return "Shooter"
	case subtitle.AssrtID:
		return "Assrt"
	default:
		return id
	}
}

func (mc *MenuController) buildOnlineSubSourceSubmenu(activeID string) []*mygo.MenuItem {
	type entry struct{ id, name string }
	list := []entry{
		{subtitle.OpenSubID, "OpenSubtitles"},
		{subtitle.ShooterID, "Shooter"},
		{subtitle.AssrtID, "Assrt"},
	}
	seen := map[string]bool{
		subtitle.OpenSubID: true,
		subtitle.ShooterID: true,
		subtitle.AssrtID:   true,
	}
	if mc.deps.Subtitles != nil {
		for _, p := range mc.deps.Subtitles.Providers() {
			if seen[p.ID()] {
				for i := range list {
					if list[i].id == p.ID() {
						list[i].name = p.Name()
					}
				}
				continue
			}
			list = append(list, entry{id: p.ID(), name: p.Name()})
		}
	}
	items := make([]*mygo.MenuItem, 0, len(list))
	for _, e := range list {
		provID := e.id
		items = append(items, &mygo.MenuItem{
			ID:      "sub.onlineSource." + provID,
			Label:   e.name,
			Type:    mygo.MenuItemRadio,
			Checked: provID == activeID,
			Click: func(*mygo.MenuItem, *mygo.Window) {
				_ = mc.deps.Config.Set(config.KeyOnlineSubProvider, provID)
			},
		})
	}
	return items
}

func (mc *MenuController) buildEncodingSubmenu(core *player.Core) []*mygo.MenuItem {
	cur := mc.deps.Config.String(config.KeyDefaultEncoding)
	if cur == "" {
		cur = "auto"
	}
	encs := subtitle.Encodings()
	items := make([]*mygo.MenuItem, 0, len(encs)+1)
	for i, enc := range encs {
		code := enc.Code
		items = append(items, &mygo.MenuItem{
			ID:      "sub.encoding." + code,
			Label:   enc.Name,
			Type:    mygo.MenuItemRadio,
			Checked: strings.EqualFold(code, cur),
			Click: func(*mygo.MenuItem, *mygo.Window) {
				_ = mc.deps.Config.Set(config.KeyDefaultEncoding, code)
				if core != nil {
					_ = core.SetSubEncoding(code)
				}
			},
		})
		if i == 0 {
			items = append(items, mygo.Separator())
		}
	}
	return items
}

func (mc *MenuController) buildTrackSubmenu(core *player.Core, kind model.TrackType, tracks []model.Track, selectedID int, hasCore bool) []*mygo.MenuItem {
	prefix := fmt.Sprintf("track.%s", kind)
	items := []*mygo.MenuItem{
		{
			ID:       prefix + ".none",
			Label:    "<None>",
			Type:     mygo.MenuItemRadio,
			Checked:  selectedID <= 0,
			Disabled: !hasCore,
			Click: func(*mygo.MenuItem, *mygo.Window) {
				if core != nil {
					_ = core.SetTrack(kind, 0)
				}
			},
		},
	}
	for _, tr := range tracks {
		t := tr
		items = append(items, &mygo.MenuItem{
			ID:       fmt.Sprintf("%s.%d", prefix, t.ID),
			Label:    t.ReadableTitle(),
			Type:     mygo.MenuItemRadio,
			Checked:  t.ID == selectedID,
			Disabled: !hasCore,
			Click: func(*mygo.MenuItem, *mygo.Window) {
				if core != nil {
					_ = core.SetTrack(kind, t.ID)
				}
			},
		})
	}
	return items
}

func (mc *MenuController) buildSavedFiltersSubmenu(core *player.Core, video bool, activeFilters []model.Filter, hasCore bool) []*mygo.MenuItem {
	kind := config.AudioFilters
	prefix := "audio.savedFilters"
	if video {
		kind = config.VideoFilters
		prefix = "video.savedFilters"
	}
	var saved []model.SavedFilter
	if mc.deps.Filters != nil {
		saved, _ = mc.deps.Filters.List(kind)
	}
	if len(saved) == 0 {
		return []*mygo.MenuItem{{ID: prefix + ".empty", Label: "<No Saved Filters>", Disabled: true}}
	}
	items := make([]*mygo.MenuItem, 0, len(saved))
	for i, sf := range saved {
		f := sf
		idx := i
		activeIdx := findMatchingFilterIndex(activeFilters, f.FilterString)
		items = append(items, &mygo.MenuItem{
			ID:          fmt.Sprintf("%s.%d", prefix, idx),
			Label:       f.Name,
			Type:        mygo.MenuItemCheckbox,
			Checked:     activeIdx >= 0,
			Accelerator: f.ShortcutKey,
			Disabled:    !hasCore,
			Click: func(*mygo.MenuItem, *mygo.Window) {
				if core == nil {
					return
				}
				curFilters := core.Info.Snapshot().AudioFilters
				if video {
					curFilters = core.Info.Snapshot().VideoFilters
				}
				if pos := findMatchingFilterIndex(curFilters, f.FilterString); pos >= 0 {
					_ = core.RemoveFilter(video, pos)
				} else {
					_ = core.AddFilter(video, parseSavedFilter(f.FilterString))
				}
			},
		})
	}
	return items
}

func findMatchingFilterIndex(filters []model.Filter, raw string) int {
	raw = strings.TrimSpace(raw)
	for i, f := range filters {
		if f.Enabled && strings.TrimSpace(f.StringFormat()) == raw {
			return i
		}
	}
	return -1
}

func parseSavedFilter(raw string) model.Filter {
	raw = strings.TrimSpace(raw)
	name, params, hasEq := strings.Cut(raw, "=")
	if !hasEq {
		return model.Filter{Name: name, Enabled: true}
	}
	return model.Filter{Name: name, RawParamStr: params, Enabled: true}
}

func (mc *MenuController) buildPluginMenu(core *player.Core) *mygo.MenuItem {
	items := []*mygo.MenuItem{
		{
			ID:    "plugin.manage",
			Label: "Manage Plugins…",
			Click: func(*mygo.MenuItem, *mygo.Window) {
				mc.openSettings("plugin")
			},
		},
		{
			ID:       "plugin.panel",
			Label:    "Plugins Panel",
			Disabled: core == nil,
			Click: func(*mygo.MenuItem, *mygo.Window) {
				if mc.deps.Actions.ToggleSidebar != nil && core != nil {
					mc.deps.Actions.ToggleSidebar(core, bui.SidebarPlugins)
				}
			},
		},
	}

	// Collect plugins from plugin.Manager and/or PluginMenuRegistry
	type plugEntry struct {
		id    string
		name  string
		items []plugin.MenuItem
	}
	byID := make(map[string]*plugEntry)
	if mc.deps.Plugins != nil {
		for _, p := range mc.deps.Plugins.Plugins() {
			if !p.Enabled {
				continue
			}
			pe := &plugEntry{id: p.Manifest.Identifier, name: p.Manifest.Name}
			if mc.deps.PluginMenus != nil {
				pe.items = mc.deps.PluginMenus.ItemsFor(p.Manifest.Identifier)
			}
			byID[pe.id] = pe
		}
	}
	if mc.deps.PluginMenus != nil {
		for _, id := range mc.deps.PluginMenus.PluginIDs() {
			if existing, ok := byID[id]; ok {
				if len(existing.items) == 0 {
					existing.items = mc.deps.PluginMenus.ItemsFor(id)
				}
				continue
			}
			if regItems := mc.deps.PluginMenus.ItemsFor(id); len(regItems) > 0 {
				byID[id] = &plugEntry{id: id, name: id, items: regItems}
			}
		}
	}

	entries := make([]*plugEntry, 0, len(byID))
	for _, pe := range byID {
		entries = append(entries, pe)
	}
	slices.SortFunc(entries, func(a, b *plugEntry) int {
		return strings.Compare(strings.ToLower(a.name), strings.ToLower(b.name))
	})

	addedPluginSubmenu := false
	for _, pe := range entries {
		if len(pe.items) == 0 {
			continue
		}
		if !addedPluginSubmenu {
			items = append(items, mygo.Separator())
			addedPluginSubmenu = true
		}
		items = append(items, &mygo.MenuItem{
			ID:      "plugin.sub." + pe.id,
			Label:   pe.name,
			Submenu: convertPluginMenuItems("plugin.item."+pe.id, pe.items),
		})
	}

	// Developer Tool submenu + Reload All
	devItems := make([]*mygo.MenuItem, 0, len(entries))
	for _, pe := range entries {
		pid := pe.id
		devItems = append(devItems, &mygo.MenuItem{
			ID:    "plugin.devtool." + pid,
			Label: pe.name,
			Click: func(*mygo.MenuItem, *mygo.Window) {
				if mc.deps.Actions.OpenPluginDevTool != nil {
					mc.deps.Actions.OpenPluginDevTool(pid)
				}
			},
		})
	}
	if len(devItems) == 0 {
		devItems = []*mygo.MenuItem{{ID: "plugin.devtool.empty", Label: "<No Active Plugins>", Disabled: true}}
	}

	items = append(items,
		mygo.Separator(),
		&mygo.MenuItem{
			ID:      "plugin.devtool",
			Label:   "Developer Tool",
			Submenu: devItems,
		},
		&mygo.MenuItem{
			ID:       "plugin.reloadAll",
			Label:    "Reload All Plugins",
			Disabled: mc.deps.Plugins == nil,
			Click: func(*mygo.MenuItem, *mygo.Window) {
				if mc.deps.Plugins == nil {
					return
				}
				for _, p := range mc.deps.Plugins.Plugins() {
					if p.Enabled {
						_ = mc.deps.Plugins.Reload(p.Manifest.Identifier)
					}
				}
				mc.Refresh()
			},
		},
	)

	return &mygo.MenuItem{
		ID:      "menu.plugin",
		Label:   "Plugin",
		Submenu: items,
	}
}

func convertPluginMenuItems(prefix string, src []plugin.MenuItem) []*mygo.MenuItem {
	out := make([]*mygo.MenuItem, 0, len(src))
	for i, it := range src {
		if it.Separator {
			out = append(out, mygo.Separator())
			continue
		}
		item := it
		id := fmt.Sprintf("%s.%d", prefix, i)
		mi := &mygo.MenuItem{
			ID:       id,
			Label:    item.Title,
			Disabled: !item.Enabled,
		}
		if len(item.Children) > 0 {
			mi.Type = mygo.MenuItemSubmenu
			mi.Submenu = convertPluginMenuItems(id, item.Children)
		} else if item.Checked {
			mi.Type = mygo.MenuItemCheckbox
			mi.Checked = true
		}
		if item.Action != nil {
			action := item.Action
			mi.Click = func(*mygo.MenuItem, *mygo.Window) {
				action()
			}
		}
		out = append(out, mi)
	}
	return out
}

func (mc *MenuController) buildWindowMenu() *mygo.MenuItem {
	return &mygo.MenuItem{
		ID:    "menu.window",
		Label: "Window",
		Submenu: []*mygo.MenuItem{
			{ID: "window.minimize", Role: mygo.RoleMinimize},
			{ID: "window.zoom", Role: mygo.RoleZoom},
			mygo.Separator(),
			{
				ID:          "window.inspector",
				Label:       "Inspector",
				Accelerator: "CmdOrCtrl+I",
				Click: func(*mygo.MenuItem, *mygo.Window) {
					if mc.deps.Actions.OpenInspectorWindow != nil {
						mc.deps.Actions.OpenInspectorWindow()
					}
				},
			},
			{
				ID:    "window.log",
				Label: "Log Window",
				Click: func(*mygo.MenuItem, *mygo.Window) {
					if mc.deps.Actions.OpenLogWindow != nil {
						mc.deps.Actions.OpenLogWindow()
					}
				},
			},
			{
				ID:    "window.welcome",
				Label: "Welcome Window",
				Click: func(*mygo.MenuItem, *mygo.Window) {
					if mc.deps.Actions.OpenInitialWindow != nil {
						mc.deps.Actions.OpenInitialWindow()
					}
				},
			},
			mygo.Separator(),
			{ID: "window.front", Role: mygo.RoleFront},
		},
	}
}

func (mc *MenuController) buildHelpMenu() *mygo.MenuItem {
	return &mygo.MenuItem{
		ID:    "menu.help",
		Label: "Help",
		Submenu: []*mygo.MenuItem{
			{
				ID:    "help.guide",
				Label: "BeePlayer Highlights & Guide",
				Click: func(*mygo.MenuItem, *mygo.Window) {
					if mc.deps.Actions.OpenGuideWindow != nil {
						mc.deps.Actions.OpenGuideWindow()
					}
				},
			},
			{
				ID:    "help.about",
				Label: "About BeePlayer",
				Click: func(*mygo.MenuItem, *mygo.Window) {
					if mc.deps.Actions.OpenAboutWindow != nil {
						mc.deps.Actions.OpenAboutWindow()
					}
				},
			},
		},
	}
}
