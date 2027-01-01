package menu

import (
	"fmt"
	"maps"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"unsafe"

	"github.com/egoist/mygo"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/platform"
	"github.com/nexmoe/BeePlayer/internal/player"
	"github.com/nexmoe/BeePlayer/internal/plugin"
	"github.com/nexmoe/BeePlayer/internal/pluginui"
	"github.com/nexmoe/BeePlayer/internal/subtitle"
	bui "github.com/nexmoe/BeePlayer/internal/ui"
)

// Standard aspect ratio and crop presets.
var (
	StandardAspects = []string{"4:3", "5:4", "16:9", "16:10", "1:1", "3:2", "2.35:1", "2.39:1"}
	StandardRotates = []int{0, 90, 180, 270}
)

// MenuDeps supplies the services and UI callbacks wired into MenuController.
type MenuDeps struct {
	Manager         *player.Manager
	Config          *config.Store
	History         *config.HistoryStore
	Filters         *config.FilterStore
	Subtitles       *subtitle.Registry
	Plugins         *plugin.Manager
	PluginMenus     *PluginMenuRegistry
	PluginUI        *pluginui.SlotRegistry
	OnPluginAction  func(pluginui.ActionEvent)
	OnOpenPluginTab func(*player.Core, string)
	Extras          platform.PlatformExtras
	Actions         bui.AppActions
	OpenRecent      func(string)

	OnCheckForUpdates      func()
	OnOpenScreenshotFolder func()
	OnJumpToDialog         func(core *player.Core)
	OnSubFontDialog        func(core *player.Core)
	OnSetWindowSize        func(core *player.Core, scale float64) // 0.5, 1.0, 2.0, -1 for fit to screen
	OnToggleFloatOnTop     func(core *player.Core)
	OnOpenSettingsPage     func(pageID string)

	// Optional Studio Pro Review menu callbacks.
	ReviewEnabled             func() bool
	OnToggleStudioMode        func(core *player.Core)
	OnOpenStudioWorkbench     func()
	OnSetReviewColorPreset    func(core *player.Core, preset string)
	OnLoadReviewLUT           func(core *player.Core)
	OnToggleReviewLUTBypass   func(core *player.Core)
	OnSetReviewGuide          func(core *player.Core, aspect string)
	OnToggleReviewScopes      func(core *player.Core)
	OnToggleReviewAudioMeters func(core *player.Core)
	OnOpenCompareFile         func(core *player.Core)
	OnExportReviewNLE         func(core *player.Core, format string)
}

// MenuController builds and dynamically refreshes BeePlayer's native application,
// context, and Dock menus.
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
		deps.PluginMenus.SetOnChange(mc.scheduleRefresh)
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

// Plugin lifecycle operations can hold their activation lock while changing
// menus. Post the refresh so the worker never waits for the UI thread.
func (mc *MenuController) scheduleRefresh() {
	if mygo.App.IsReady() {
		mygo.App.WhenReady(mc.Refresh)
		return
	}
	mc.Refresh()
}

// BindLifecycle subscribes to active player changes, state snapshots, and menu-affecting
// preferences so menus stay synchronized automatically. Call the returned function to unsubscribe.
func (mc *MenuController) BindLifecycle() func() {
	var cleanups []func()
	cleanups = append(cleanups, platform.WatchTVOrBigScreen(mc.Refresh))
	var activeUnsub func()
	var activeMu sync.Mutex
	var lastMenuState player.Snapshot
	var lastMenuRev uint64
	var haveMenuState bool
	var watchedCore *player.Core

	if mc.deps.PluginUI != nil {
		cleanups = append(cleanups, mc.deps.PluginUI.Subscribe(mc.scheduleRefresh))
	}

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
		lastMenuRev = 0
		if activeUnsub != nil {
			activeUnsub()
			activeUnsub = nil
		}
		if core != nil {
			activeUnsub = core.Info.OnChange(func() {
				rev := core.Info.MenuRevision()
				activeMu.Lock()
				if watchedCore != core {
					activeMu.Unlock()
					return
				}
				if haveMenuState && rev == lastMenuRev {
					activeMu.Unlock()
					return
				}
				state := menuState(*core.Info.Published())
				changed := !haveMenuState || !menuStateEqual(&lastMenuState, &state)
				lastMenuState, lastMenuRev, haveMenuState = state, rev, true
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
	cleanups = append(cleanups, mygo.App.OnLocaleChanged(func(string) {
		mc.Refresh()
	}))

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
		RecordingKind: s.RecordingKind, Shuffle: s.Shuffle,
		Speed: s.Speed, Volume: s.Volume, Muted: s.Muted, AudioDelay: s.AudioDelay,
		SubDelay: s.SubDelay, SubVisible: s.SubVisible, SecondSubVisible: s.SecondSubVisible,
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

func sliceSameOrEqual[S ~[]E, E comparable](a, b S) bool {
	if len(a) != len(b) {
		return false
	}
	if len(a) == 0 || unsafe.SliceData(a) == unsafe.SliceData(b) {
		return true
	}
	return slices.Equal(a, b)
}

func filtersEqual(a, b []model.Filter) bool {
	if len(a) != len(b) {
		return false
	}
	if len(a) == 0 || unsafe.SliceData(a) == unsafe.SliceData(b) {
		return true
	}
	for i := range a {
		if a[i].Name != b[i].Name || a[i].Label != b[i].Label || a[i].Enabled != b[i].Enabled || !maps.Equal(a[i].Params, b[i].Params) {
			return false
		}
	}
	return true
}

func menuStateEqual(a, b *player.Snapshot) bool {
	return a.State == b.State &&
		a.CurrentURL == b.CurrentURL &&
		a.IsNetworkResource == b.IsNetworkResource &&
		a.RecordingKind == b.RecordingKind &&
		a.Shuffle == b.Shuffle &&
		a.Speed == b.Speed &&
		a.Volume == b.Volume &&
		a.Muted == b.Muted &&
		a.AudioDelay == b.AudioDelay &&
		a.SubDelay == b.SubDelay &&
		a.SubVisible == b.SubVisible &&
		a.SecondSubVisible == b.SecondSubVisible &&
		a.Aspect == b.Aspect &&
		a.Crop == b.Crop &&
		a.Rotation == b.Rotation &&
		a.Deinterlace == b.Deinterlace &&
		a.HWDec == b.HWDec &&
		a.LoopStatus == b.LoopStatus &&
		a.FileLoop == b.FileLoop &&
		a.PlaylistLoop == b.PlaylistLoop &&
		a.VID == b.VID &&
		a.AID == b.AID &&
		a.SID == b.SID &&
		a.SecondSID == b.SecondSID &&
		a.CurrentPlaylistIndex == b.CurrentPlaylistIndex &&
		a.CurrentChapterIndex == b.CurrentChapterIndex &&
		a.CurrentAudioDevice == b.CurrentAudioDevice &&
		a.InMiniPlayer == b.InMiniPlayer &&
		a.IsFullScreen == b.IsFullScreen &&
		a.IsOnTop == b.IsOnTop &&
		a.PIPStatus == b.PIPStatus &&
		sliceSameOrEqual(a.VideoTracks, b.VideoTracks) &&
		sliceSameOrEqual(a.AudioTracks, b.AudioTracks) &&
		sliceSameOrEqual(a.SubTracks, b.SubTracks) &&
		sliceSameOrEqual(a.SecondSubTracks, b.SecondSubTracks) &&
		sliceSameOrEqual(a.Playlist, b.Playlist) &&
		sliceSameOrEqual(a.Chapters, b.Chapters) &&
		sliceSameOrEqual(a.AudioDevices, b.AudioDevices) &&
		filtersEqual(a.VideoFilters, b.VideoFilters) &&
		filtersEqual(a.AudioFilters, b.AudioFilters)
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
	return *core.Info.Published(), true
}

// BuildAppMenu builds the application menu hierarchy (App, File, Playback, Video,
// Audio, Subtitles, Plugin, Window, Help) enriched with PluginUI menu.app.* / menu.plugin slots.
func (mc *MenuController) BuildAppMenu() *mygo.Menu {
	core := mc.activeCore()
	snap, hasCore := mc.snapshotFor(core)
	evalCtx := mc.menuEvalContext(snap, hasCore)

	appMenu := mc.buildAppSubmenu()
	appMenu.Submenu = mc.appendPluginSlotItems(appMenu.Submenu, pluginui.SlotMenuApp, evalCtx)

	fileMenu := mc.buildFileMenu(core, snap, hasCore)
	fileMenu.Submenu = mc.appendPluginSlotItems(fileMenu.Submenu, "menu.app.file", evalCtx)

	playbackMenu := mc.buildPlaybackMenu(core, snap, hasCore)
	playbackMenu.Submenu = mc.appendPluginSlotItems(playbackMenu.Submenu, "menu.app.playback", evalCtx)

	videoMenu := mc.buildVideoMenu(core, snap, hasCore)
	videoMenu.Submenu = mc.appendPluginSlotItems(videoMenu.Submenu, "menu.app.video", evalCtx)

	audioMenu := mc.buildAudioMenu(core, snap, hasCore)
	audioMenu.Submenu = mc.appendPluginSlotItems(audioMenu.Submenu, "menu.app.audio", evalCtx)

	subtitlesMenu := mc.buildSubtitlesMenu(core, snap, hasCore)
	subtitlesMenu.Submenu = mc.appendPluginSlotItems(subtitlesMenu.Submenu, "menu.app.subtitles", evalCtx)

	pluginMenu := mc.buildPluginMenu(core)
	pluginMenu.Submenu = mc.appendPluginSlotItems(pluginMenu.Submenu, pluginui.SlotMenuPlugin, evalCtx)
	pluginMenu.Submenu = mc.appendPluginSlotItems(pluginMenu.Submenu, "menu.app.plugin", evalCtx)

	windowMenu := mc.buildWindowMenu()
	windowMenu.Submenu = mc.appendPluginSlotItems(windowMenu.Submenu, "menu.app.window", evalCtx)

	helpMenu := mc.buildHelpMenu()
	helpMenu.Submenu = mc.appendPluginSlotItems(helpMenu.Submenu, "menu.app.help", evalCtx)

	top := []*mygo.MenuItem{
		appMenu,
		fileMenu,
		mc.buildViewMenu(),
		playbackMenu,
		videoMenu,
		audioMenu,
		subtitlesMenu,
		pluginMenu,
	}
	top = append(top, mc.customAppMenuGroups(evalCtx)...)
	top = append(top, windowMenu, helpMenu)
	if platform.IsTVOrBigScreen() {
		clearBareMenuShortcuts(top)
	}
	return mygo.NewMenu(top)
}

// Native menus handle shortcuts before the focused view. On TV the player
// and browser share a window, so leave bare keys to the current view even
// when the menu still points at the last player. Include filters and plugins.
func clearBareMenuShortcuts(items []*mygo.MenuItem) {
	for _, item := range items {
		// A modified MyGo shortcut has a modifier before the first "+".
		if item.Accelerator != "" && strings.IndexByte(item.Accelerator, '+') <= 0 {
			item.Accelerator = ""
		}
		clearBareMenuShortcuts(item.Submenu)
	}
}

// BuildContextMenu builds the right-click context menu for the given player core.
func (mc *MenuController) BuildContextMenu(core *player.Core) *mygo.Menu {
	if core == nil {
		core = mc.activeCore()
	}
	snap, hasCore := mc.snapshotFor(core)

	pauseLabel := i18n.T("common.pause")
	if snap.State == model.StatePaused || snap.State == model.StateIdle {
		pauseLabel = i18n.T("common.play")
	}
	fsLabel := i18n.T("menu.video.enterFullScreen")
	if snap.IsFullScreen {
		fsLabel = i18n.T("menu.video.exitFullScreen")
	}

	primarySubs := mc.buildTrackSubmenu(core, model.TrackSub, snap.SubTracks, visibleTrackID(snap.SID, snap.SubVisible), hasCore)
	primarySubs[0].Label = i18n.T("common.off")
	primarySubs = append(primarySubs, mygo.Separator(),
		mc.buildLoadExternalSubtitleItem("ctx.loadExternalSub", core, hasCore),
		mc.buildSearchOnlineSubtitleItem("ctx.searchOnlineSub", core, hasCore),
	)
	secondarySubs := mc.buildSecondarySubtitleTracks(core, snap, hasCore)
	secondarySubs[0].Label = i18n.T("common.off")

	items := []*mygo.MenuItem{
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
			Label:    i18n.T("common.stop"),
			Disabled: !hasCore,
			Click: func(*mygo.MenuItem, *mygo.Window) {
				if core != nil {
					_ = core.Stop()
				}
			},
		},
		mc.buildRecordingMenu("ctx.recording", core, snap),
		mygo.Separator(),
		{
			ID:      "ctx.videoTrack",
			Label:   i18n.T("menu.video.track"),
			Submenu: mc.buildTrackSubmenu(core, model.TrackVideo, snap.VideoTracks, snap.VID, hasCore),
		},
		{
			ID:      "ctx.audioTrack",
			Label:   i18n.T("menu.audio.track"),
			Submenu: mc.buildTrackSubmenu(core, model.TrackAudio, snap.AudioTracks, snap.AID, hasCore),
		},
		{
			ID:      "ctx.subTrack",
			Label:   i18n.T("osc.quick.primarySub"),
			Submenu: primarySubs,
		},
		{
			ID:      "ctx.secondSubTrack",
			Label:   i18n.T("osc.quick.secondarySub"),
			Submenu: secondarySubs,
		},
		{
			ID:      "ctx.chapters",
			Label:   i18n.T("menu.playback.chapters"),
			Submenu: mc.buildChaptersSubmenu(core, snap, hasCore),
		},
		mygo.Separator(),
		{
			ID:       "ctx.screenshot",
			Label:    i18n.T("menu.playback.screenshot"),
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
			Label:    i18n.T("menu.video.pip"),
			Disabled: !hasCore,
			Click: func(*mygo.MenuItem, *mygo.Window) {
				if mc.deps.Actions.TogglePIP != nil && core != nil {
					mc.deps.Actions.TogglePIP(core)
				}
			},
		},
		{
			ID:       "ctx.musicMode",
			Label:    i18n.T("menu.video.musicMode"),
			Disabled: !hasCore,
			Click: func(*mygo.MenuItem, *mygo.Window) {
				if mc.deps.Actions.ToggleMusicMode != nil && core != nil {
					mc.deps.Actions.ToggleMusicMode(core)
				}
			},
		},
	}
	if hasCore && mc.isCoreInStudioMode(core) {
		items = append(items, mygo.Separator(), mc.buildContextReviewSubmenu(core, hasCore))
	}
	items = append(items,
		mygo.Separator(),
		&mygo.MenuItem{
			ID:    "ctx.inspector",
			Label: i18n.T("menu.window.inspector"),
			Click: func(*mygo.MenuItem, *mygo.Window) {
				if mc.deps.Actions.OpenInspectorWindow != nil {
					mc.deps.Actions.OpenInspectorWindow()
				}
			},
		},
		&mygo.MenuItem{
			ID:    "ctx.settings",
			Label: i18n.T("menu.app.settings"),
			Click: func(*mygo.MenuItem, *mygo.Window) {
				mc.openSettings("")
			},
		},
	)
	items = mc.appendPluginSlotItems(items, pluginui.SlotMainContextMenu, mc.menuEvalContext(snap, hasCore))
	items = append(items, &mygo.MenuItem{
		ID:    "ctx.about",
		Label: i18n.T("settings.about.title"),
		Click: func(*mygo.MenuItem, *mygo.Window) {
			mc.openSettings("about")
		},
	})
	return mygo.NewMenu(items)
}

// BuildDockMenu builds the macOS Dock icon right-click menu.
func (mc *MenuController) BuildDockMenu() *mygo.Menu {
	core := mc.activeCore()
	snap, hasCore := mc.snapshotFor(core)
	items := []*mygo.MenuItem{
		{
			ID:    "dock.open",
			Label: i18n.T("menu.file.open"),
			Click: func(*mygo.MenuItem, *mygo.Window) {
				if mc.deps.Actions.OpenFileDialog != nil {
					mc.deps.Actions.OpenFileDialog(false)
				}
			},
		},
		{
			ID:    "dock.openURL",
			Label: i18n.T("menu.file.openURL"),
			Click: func(*mygo.MenuItem, *mygo.Window) {
				if mc.deps.Actions.OpenURLWindow != nil {
					mc.deps.Actions.OpenURLWindow(false)
				}
			},
		},
		{
			ID:    "dock.newWindow",
			Label: i18n.T("menu.file.newWindow"),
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
			Label: i18n.T("menu.playback.history"),
			Click: func(*mygo.MenuItem, *mygo.Window) {
				if mc.deps.Actions.OpenHistoryWindow != nil {
					mc.deps.Actions.OpenHistoryWindow()
				}
			},
		},
		{
			ID:    "dock.settings",
			Label: i18n.T("menu.app.settings"),
			Click: func(*mygo.MenuItem, *mygo.Window) {
				mc.openSettings("")
			},
		},
	}
	items = mc.appendPluginSlotItems(items, pluginui.SlotMenuDock, mc.menuEvalContext(snap, hasCore))
	return mygo.NewMenu(items)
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
				Label: i18n.T("menu.app.about"),
				Click: func(*mygo.MenuItem, *mygo.Window) {
					if mc.deps.Actions.OpenAboutWindow != nil {
						mc.deps.Actions.OpenAboutWindow()
					}
				},
			},
			{
				ID:    "app.updates",
				Label: i18n.T("menu.app.updates"),
				Click: func(*mygo.MenuItem, *mygo.Window) {
					if mc.deps.OnCheckForUpdates != nil {
						mc.deps.OnCheckForUpdates()
					}
				},
			},
			mygo.Separator(),
			{
				ID:          "app.settings",
				Label:       i18n.T("menu.app.settings"),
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
				Label:       i18n.T("menu.app.quit"),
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

func (mc *MenuController) buildViewMenu() *mygo.MenuItem {
	label := i18n.T("menu.bigScreenMode")
	if platform.IsBigScreen() {
		label = i18n.T("menu.exitBigScreenMode")
	}
	toggle := mc.deps.Actions.ToggleBigScreenMode
	return &mygo.MenuItem{
		ID: "menu.view", Label: i18n.T("menu.view"),
		Submenu: []*mygo.MenuItem{{
			ID: "view.bigScreenMode", Label: label, Accelerator: "CmdOrCtrl+Shift+T",
			Disabled: toggle == nil,
			Click: func(*mygo.MenuItem, *mygo.Window) {
				if toggle != nil {
					toggle()
				}
			},
		}},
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
		Label: i18n.T("menu.file"),
		Submenu: []*mygo.MenuItem{
			{
				ID:          "file.open",
				Label:       i18n.T("menu.file.open"),
				Accelerator: "CmdOrCtrl+O",
				Click: func(*mygo.MenuItem, *mygo.Window) {
					if mc.deps.Actions.OpenFileDialog != nil {
						mc.deps.Actions.OpenFileDialog(false)
					}
				},
			},
			{
				ID:          "file.openNewWindow",
				Label:       i18n.T("menu.file.openNewWindow"),
				Accelerator: "CmdOrCtrl+Alt+O",
				Click: func(*mygo.MenuItem, *mygo.Window) {
					if mc.deps.Actions.OpenFileDialog != nil {
						mc.deps.Actions.OpenFileDialog(true)
					}
				},
			},
			{
				ID:          "file.openURL",
				Label:       i18n.T("menu.file.openURL"),
				Accelerator: "CmdOrCtrl+Shift+O",
				Click: func(*mygo.MenuItem, *mygo.Window) {
					if mc.deps.Actions.OpenURLWindow != nil {
						mc.deps.Actions.OpenURLWindow(false)
					}
				},
			},
			{
				ID:          "file.openURLNewWindow",
				Label:       i18n.T("menu.file.openURLNewWindow"),
				Accelerator: "CmdOrCtrl+Alt+Shift+O",
				Click: func(*mygo.MenuItem, *mygo.Window) {
					if mc.deps.Actions.OpenURLWindow != nil {
						mc.deps.Actions.OpenURLWindow(true)
					}
				},
			},
			{
				ID:      "file.openRecent",
				Label:   i18n.T("menu.file.openRecent"),
				Submenu: mc.buildOpenRecentSubmenu(),
			},
			mygo.Separator(),
			{
				ID:       "file.savePlaylist",
				Label:    i18n.T("menu.file.savePlaylist"),
				Disabled: !hasCore || len(snap.Playlist) == 0,
				Click: func(*mygo.MenuItem, *mygo.Window) {
					if mc.deps.Actions.SavePlaylistDialog != nil && core != nil {
						mc.deps.Actions.SavePlaylistDialog(core)
					}
				},
			},
			{
				ID:       "file.showInFinder",
				Label:    i18n.T("menu.file.showInFileManager"),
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
				Label:    i18n.T("menu.file.deleteCurrentFile"),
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
				Label:       i18n.T("menu.file.newWindow"),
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
				Label:       i18n.T("menu.file.closeWindow"),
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
			{ID: "file.openRecent.empty", Label: i18n.T("menu.file.noRecentItems"), Disabled: true},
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
		Label: i18n.T("menu.file.clearMenu"),
		Click: func(*mygo.MenuItem, *mygo.Window) {
			if mc.deps.History != nil {
				_ = mc.deps.History.Clear()
				mc.Refresh()
			}
		},
	})
	return items
}

func (mc *MenuController) buildRecordingMenu(id string, core *player.Core, snap player.Snapshot) *mygo.MenuItem {
	available := core != nil && (snap.State == model.StatePlaying || snap.State == model.StatePaused)
	entry := &mygo.MenuItem{ID: id, Label: i18n.T("menu.playback.recording"), Disabled: !available}
	for _, option := range []struct {
		kind  player.RecordKind
		label string
	}{
		{player.RecordVideo, i18n.T("menu.playback.recordVideo")},
		{player.RecordAudio, i18n.T("menu.playback.recordAudio")},
		{player.RecordStream, i18n.T("menu.playback.recordStream")},
		{player.RecordLive, i18n.T("menu.playback.recordLive")},
	} {
		active := snap.RecordingKind == option.kind
		label := option.label
		if active {
			label = i18n.T("menu.playback.stopRecording")
		}
		entry.Submenu = append(entry.Submenu, &mygo.MenuItem{
			ID: id + "." + string(option.kind), Label: label,
			Type: mygo.MenuItemCheckbox, Checked: active,
			Disabled: !available || (snap.RecordingKind != "" && !active),
			Click: func(*mygo.MenuItem, *mygo.Window) {
				if core != nil {
					if _, _, err := core.ToggleRecording(option.kind); err != nil {
						core.Info.EmitOSD(model.OSDMessage{Type: model.OSDCustom, Text: err.Error()})
					}
				}
			},
		})
	}
	return entry
}

func (mc *MenuController) buildPlaybackMenu(core *player.Core, snap player.Snapshot, hasCore bool) *mygo.MenuItem {
	pauseLabel := i18n.T("common.pause")
	if snap.State == model.StatePaused || snap.State == model.StateIdle {
		pauseLabel = i18n.T("common.play")
	}

	return &mygo.MenuItem{
		ID:    "menu.playback",
		Label: i18n.T("menu.playback"),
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
				Label:       i18n.T("common.stop"),
				Accelerator: "CmdOrCtrl+.",
				Disabled:    !hasCore,
				Click: func(*mygo.MenuItem, *mygo.Window) {
					if core != nil {
						_ = core.Stop()
					}
				},
			},
			mc.buildRecordingMenu("playback.recording", core, snap),
			mygo.Separator(),
			{
				ID:       "playback.stepForward",
				Label:    i18n.T("menu.playback.stepForward"),
				Disabled: !hasCore,
				// Bare Right Arrow is handled by MainWindow so short tap seeks and
				// long-press holds temporary speed without NSMenu intercepting repeats.
				Click: func(*mygo.MenuItem, *mygo.Window) {
					if core != nil {
						_ = core.SeekBy(config.SeekStep(mc.deps.Config, config.KeySeekStepNormal))
					}
				},
			},
			{
				ID:          "playback.nextFrame",
				Label:       i18n.T("menu.playback.nextFrame"),
				Accelerator: ".",
				Disabled:    !hasCore,
				Click: func(*mygo.MenuItem, *mygo.Window) {
					if core != nil {
						_ = core.FrameStep()
					}
				},
			},
			{
				ID:       "playback.stepBackward",
				Label:    i18n.T("menu.playback.stepBackward"),
				Disabled: !hasCore,
				// Bare Left Arrow is handled by MainWindow so short tap seeks and
				// long-press holds temporary speed without NSMenu intercepting repeats.
				Click: func(*mygo.MenuItem, *mygo.Window) {
					if core != nil {
						_ = core.SeekBy(-config.SeekStep(mc.deps.Config, config.KeySeekStepNormal))
					}
				},
			},
			{
				ID:          "playback.prevFrame",
				Label:       i18n.T("menu.playback.prevFrame"),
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
				Label:    i18n.T("menu.playback.jumpToBeginning"),
				Disabled: !hasCore,
				Click: func(*mygo.MenuItem, *mygo.Window) {
					if core != nil {
						_ = core.JumpToBeginning()
					}
				},
			},
			{
				ID:          "playback.jumpTo",
				Label:       i18n.T("menu.playback.jumpTo"),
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
				Label:    i18n.Tf("menu.playback.speedIndicator", map[string]any{"speed": fmt.Sprintf("%.2f", snap.Speed)}),
				Disabled: true,
			},
			{
				ID:          "playback.speedUp",
				Label:       i18n.T("menu.playback.speedUp"),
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
				Label:       i18n.T("menu.playback.speedUpSlightly"),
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
				Label:       i18n.T("menu.playback.speedDown"),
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
				Label:       i18n.T("menu.playback.speedDownSlightly"),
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
				Label:       i18n.T("menu.playback.speedReset"),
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
				Label:       i18n.T("menu.playback.screenshot"),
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
				Label:       i18n.T("menu.playback.advancedScreenshot"),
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
				Label: i18n.T("menu.playback.gotoScreenshotFolder"),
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
				Label:       i18n.T("menu.playback.abLoop"),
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
				Label:       i18n.T("menu.playback.fileLoop"),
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
				ID:       "playback.transcriptPanel",
				Label:    i18n.T("menu.playback.transcriptPanel"),
				Disabled: !hasCore,
				Click: func(*mygo.MenuItem, *mygo.Window) {
					if mc.deps.Actions.ToggleSidebar != nil && core != nil {
						mc.deps.Actions.ToggleSidebar(core, bui.SidebarTranscript)
					}
				},
			},
			{
				ID:          "playback.playlistPanel",
				Label:       i18n.T("menu.playback.playlistPanel"),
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
				Label:   i18n.T("menu.playback.playlist"),
				Submenu: mc.buildPlaylistSubmenu(core, snap, hasCore),
			},
			{
				ID:       "playback.playlistLoop",
				Label:    i18n.T("menu.playback.playlistLoop"),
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
				Label:       i18n.T("menu.playback.nextMedia"),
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
				Label:       i18n.T("menu.playback.prevMedia"),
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
				Label:       i18n.T("menu.playback.chaptersPanel"),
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
				Label:   i18n.T("menu.playback.chapters"),
				Submenu: mc.buildChaptersSubmenu(core, snap, hasCore),
			},
			{
				ID:       "playback.nextChapter",
				Label:    i18n.T("menu.playback.nextChapter"),
				Disabled: !hasCore || len(snap.Chapters) == 0,
				Click: func(*mygo.MenuItem, *mygo.Window) {
					if core != nil {
						_ = core.NextChapter()
					}
				},
			},
			{
				ID:       "playback.prevChapter",
				Label:    i18n.T("menu.playback.prevChapter"),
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
				Label:       i18n.T("menu.playback.history"),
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
		return []*mygo.MenuItem{{ID: "playback.playlist.empty", Label: i18n.T("common.emptyAngle"), Disabled: true}}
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
		return []*mygo.MenuItem{{ID: "playback.chapters.empty", Label: i18n.T("menu.playback.noChaptersAngle"), Disabled: true}}
	}
	items := make([]*mygo.MenuItem, 0, len(snap.Chapters))
	for i, ch := range snap.Chapters {
		idx := i
		title := ch.Title
		if title == "" {
			title = i18n.Tf("player.chapterNumber", map[string]any{"index": i + 1})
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
	fsLabel := i18n.T("menu.video.enterFullScreen")
	if snap.IsFullScreen {
		fsLabel = i18n.T("menu.video.exitFullScreen")
	}
	pipLabel := i18n.T("menu.video.enterPIP")
	if snap.PIPStatus == platform.PIPInPIP {
		pipLabel = i18n.T("menu.video.exitPIP")
	}
	musicLabel := i18n.T("menu.video.enterMusicMode")
	if snap.InMiniPlayer {
		musicLabel = i18n.T("menu.video.exitMusicMode")
	}

	return &mygo.MenuItem{
		ID:    "menu.video",
		Label: i18n.T("menu.video"),
		Submenu: []*mygo.MenuItem{
			{
				ID:          "video.quickSettings",
				Label:       i18n.T("menu.video.quickSettings"),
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
				Label:   i18n.T("menu.video.track"),
				Submenu: mc.buildTrackSubmenu(core, model.TrackVideo, snap.VideoTracks, snap.VID, hasCore),
			},
			mygo.Separator(),
			{
				ID:      "video.aspect",
				Label:   i18n.T("menu.video.aspect"),
				Submenu: mc.buildAspectSubmenu(core, snap, hasCore),
			},
			{
				ID:      "video.crop",
				Label:   i18n.T("menu.video.crop"),
				Submenu: mc.buildCropSubmenu(core, snap, hasCore),
			},
			{
				ID:      "video.rotation",
				Label:   i18n.T("menu.video.rotation"),
				Submenu: mc.buildRotationSubmenu(core, snap, hasCore),
			},
			{
				ID:      "video.flip",
				Label:   i18n.T("menu.video.flip"),
				Submenu: mc.buildFlipSubmenu(core, snap, hasCore),
			},
			mygo.Separator(),
			{
				ID:       "video.deinterlace",
				Label:    i18n.T("menu.video.deinterlace"),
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
				Label:    i18n.T("menu.video.hwdec"),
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
				Label:       i18n.T("menu.video.halfSize"),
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
				Label:       i18n.T("menu.video.normalSize"),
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
				Label:       i18n.T("menu.video.doubleSize"),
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
				Label:       i18n.T("menu.video.fitToScreen"),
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
				Label:       i18n.T("menu.video.floatOnTop"),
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
				Label:       i18n.T("menu.video.filters"),
				Accelerator: "CmdOrCtrl+Shift+F",
				Click: func(*mygo.MenuItem, *mygo.Window) {
					if mc.deps.Actions.OpenVideoFilterWindow != nil {
						mc.deps.Actions.OpenVideoFilterWindow()
					}
				},
			},
			{
				ID:      "video.savedFilters",
				Label:   i18n.T("menu.video.savedFilters"),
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
			Label:    i18n.T("common.default"),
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
			Label:    i18n.T("common.none"),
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
		Label:    i18n.T("menu.video.interactiveCrop"),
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
			Label:    i18n.T("menu.video.flipHorizontal"),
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
			Label:    i18n.T("menu.video.flipVertical"),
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
	volStr := fmt.Sprintf("%.0f", snap.Volume)
	volLabel := i18n.Tf("menu.audio.volumeIndicator", map[string]any{"volume": volStr})
	if snap.Muted {
		volLabel = i18n.Tf("menu.audio.volumeMutedIndicator", map[string]any{"volume": volStr})
	}
	return &mygo.MenuItem{
		ID:    "menu.audio",
		Label: i18n.T("menu.audio"),
		Submenu: []*mygo.MenuItem{
			{
				ID:          "audio.quickSettings",
				Label:       i18n.T("menu.video.quickSettings"),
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
				Label:   i18n.T("menu.audio.track"),
				Submenu: mc.buildTrackSubmenu(core, model.TrackAudio, snap.AudioTracks, snap.AID, hasCore),
			},
			{
				ID:       "audio.loadExternal",
				Label:    i18n.T("menu.audio.loadExternal"),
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
				Label:       i18n.T("menu.audio.volumeUp"),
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
				Label:       i18n.T("menu.audio.volumeDown"),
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
				Label:       i18n.T("menu.audio.mute"),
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
				Label:    i18n.Tf("menu.audio.delayIndicator", map[string]any{"delay": fmt.Sprintf("%+.2f", snap.AudioDelay)}),
				Disabled: true,
			},
			{
				ID:       "audio.delayUp",
				Label:    i18n.T("menu.audio.delayUp"),
				Disabled: !hasCore,
				Click: func(*mygo.MenuItem, *mygo.Window) {
					if core != nil {
						_ = core.SetAudioDelay(core.Info.Snapshot().AudioDelay + 0.5)
					}
				},
			},
			{
				ID:       "audio.delayDown",
				Label:    i18n.T("menu.audio.delayDown"),
				Disabled: !hasCore,
				Click: func(*mygo.MenuItem, *mygo.Window) {
					if core != nil {
						_ = core.SetAudioDelay(core.Info.Snapshot().AudioDelay - 0.5)
					}
				},
			},
			{
				ID:       "audio.delayReset",
				Label:    i18n.T("menu.audio.delayReset"),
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
				Label:   i18n.T("menu.audio.device"),
				Submenu: mc.buildAudioDeviceSubmenu(core, snap, hasCore),
			},
			mygo.Separator(),
			{
				ID:    "audio.filters",
				Label: i18n.T("menu.audio.filters"),
				Click: func(*mygo.MenuItem, *mygo.Window) {
					if mc.deps.Actions.OpenAudioFilterWindow != nil {
						mc.deps.Actions.OpenAudioFilterWindow()
					}
				},
			},
			{
				ID:      "audio.savedFilters",
				Label:   i18n.T("menu.audio.savedFilters"),
				Submenu: mc.buildSavedFiltersSubmenu(core, false, snap.AudioFilters, hasCore),
			},
		},
	}
}

func (mc *MenuController) buildAudioDeviceSubmenu(core *player.Core, snap player.Snapshot, hasCore bool) []*mygo.MenuItem {
	devices := snap.AudioDevices
	if len(devices) == 0 {
		devices = []model.AudioDevice{{Name: "auto", Desc: i18n.T("menu.audio.autoselectDevice")}}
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
		if d.Name == "auto" && (label == "" || label == "Autoselect device") {
			label = i18n.T("menu.audio.autoselectDevice")
		} else if label == "" {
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
	hideLabel := i18n.T("menu.subtitles.hide")
	if !snap.SubVisible {
		hideLabel = i18n.T("menu.subtitles.show")
	}
	return &mygo.MenuItem{
		ID:    "menu.subtitles",
		Label: i18n.T("menu.subtitles"),
		Submenu: []*mygo.MenuItem{
			{
				ID:          "sub.quickSettings",
				Label:       i18n.T("menu.video.quickSettings"),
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
				Label:   i18n.T("menu.subtitles.track"),
				Submenu: mc.buildTrackSubmenu(core, model.TrackSub, snap.SubTracks, visibleTrackID(snap.SID, snap.SubVisible), hasCore),
			},
			{
				ID:      "sub.secondTrack",
				Label:   i18n.T("menu.subtitles.secondTrack"),
				Submenu: mc.buildSecondarySubtitleTracks(core, snap, hasCore),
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
			mc.buildLoadExternalSubtitleItem("sub.loadExternal", core, hasCore),
			mygo.Separator(),
			mc.buildSearchOnlineSubtitleItem("sub.findOnline", core, hasCore),
			{
				ID:      "sub.onlineSource",
				Label:   i18n.T("menu.subtitles.onlineSource"),
				Submenu: mc.buildOnlineSubSourceSubmenu(core),
			},
			{
				ID:      "sub.encoding",
				Label:   i18n.T("menu.subtitles.encoding"),
				Submenu: mc.buildEncodingSubmenu(core),
			},
			mygo.Separator(),
			{
				ID:       "sub.delayIndicator",
				Label:    i18n.Tf("menu.subtitles.delayIndicator", map[string]any{"delay": fmt.Sprintf("%+.2f", snap.SubDelay)}),
				Disabled: true,
			},
			{
				ID:       "sub.delayUp",
				Label:    i18n.T("menu.subtitles.delayUp"),
				Disabled: !hasCore,
				Click: func(*mygo.MenuItem, *mygo.Window) {
					if core != nil {
						_ = core.SetSubDelay(core.Info.Snapshot().SubDelay + 0.5)
					}
				},
			},
			{
				ID:       "sub.delayDown",
				Label:    i18n.T("menu.subtitles.delayDown"),
				Disabled: !hasCore,
				Click: func(*mygo.MenuItem, *mygo.Window) {
					if core != nil {
						_ = core.SetSubDelay(core.Info.Snapshot().SubDelay - 0.5)
					}
				},
			},
			{
				ID:       "sub.delayReset",
				Label:    i18n.T("menu.subtitles.delayReset"),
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
				Label:    i18n.T("menu.subtitles.scaleUp"),
				Disabled: !hasCore,
				Click: func(*mygo.MenuItem, *mygo.Window) {
					if core != nil {
						_ = core.SetSubScale(core.Info.Snapshot().SubScale * 1.1)
					}
				},
			},
			{
				ID:       "sub.scaleDown",
				Label:    i18n.T("menu.subtitles.scaleDown"),
				Disabled: !hasCore,
				Click: func(*mygo.MenuItem, *mygo.Window) {
					if core != nil {
						_ = core.SetSubScale(core.Info.Snapshot().SubScale / 1.1)
					}
				},
			},
			{
				ID:       "sub.scaleReset",
				Label:    i18n.T("menu.subtitles.scaleReset"),
				Disabled: !hasCore,
				Click: func(*mygo.MenuItem, *mygo.Window) {
					if core != nil {
						_ = core.SetSubScale(1.0)
					}
				},
			},
			{
				ID:       "sub.font",
				Label:    i18n.T("menu.subtitles.font"),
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

func (mc *MenuController) buildLoadExternalSubtitleItem(id string, core *player.Core, hasCore bool) *mygo.MenuItem {
	return &mygo.MenuItem{
		ID:       id,
		Label:    i18n.T("menu.subtitles.loadExternal"),
		Disabled: !hasCore,
		Click: func(*mygo.MenuItem, *mygo.Window) {
			if load := mc.deps.Actions.LoadExternalSubDialog; load != nil && core != nil {
				load(core)
			}
		},
	}
}

func (mc *MenuController) buildSearchOnlineSubtitleItem(id string, core *player.Core, hasCore bool) *mygo.MenuItem {
	return &mygo.MenuItem{
		ID:       id,
		Label:    i18n.T("osc.quick.searchOnlineSub"),
		Disabled: !hasCore,
		Click: func(*mygo.MenuItem, *mygo.Window) {
			if search := mc.deps.Actions.ShowOnlineSubChooser; search != nil && core != nil {
				search(core)
			}
		},
	}
}

func (mc *MenuController) buildOnlineSubSourceSubmenu(core *player.Core) []*mygo.MenuItem {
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
			ID:    "sub.onlineSource." + provID,
			Label: e.name,
			Click: func(*mygo.MenuItem, *mygo.Window) {
				if open := mc.deps.Actions.ConfigureSubtitleSource; open != nil {
					open(core, provID, nil)
				} else if open := mc.deps.Actions.OpenSettingsWindow; open != nil {
					open("subtitles")
				}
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

func visibleTrackID(id int, visible bool) int {
	if !visible {
		return 0
	}
	return id
}

func (mc *MenuController) buildSecondarySubtitleTracks(core *player.Core, snap player.Snapshot, hasCore bool) []*mygo.MenuItem {
	tracks := snap.SecondSubTracks
	if len(tracks) == 0 {
		tracks = snap.SubTracks
	}
	return mc.buildTrackSubmenu(core, model.TrackSecondSub, tracks, visibleTrackID(snap.SecondSID, snap.SecondSubVisible), hasCore)
}

func (mc *MenuController) buildTrackSubmenu(core *player.Core, kind model.TrackType, tracks []model.Track, selectedID int, hasCore bool) []*mygo.MenuItem {
	prefix := fmt.Sprintf("track.%s", kind)
	items := []*mygo.MenuItem{
		{
			ID:       prefix + ".none",
			Label:    i18n.T("common.noneAngle"),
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
		return []*mygo.MenuItem{{ID: prefix + ".empty", Label: i18n.T("menu.video.noSavedFiltersAngle"), Disabled: true}}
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
			Label: i18n.T("menu.plugin.manage"),
			Click: func(*mygo.MenuItem, *mygo.Window) {
				mc.openSettings("plugin")
			},
		},
		{
			ID:       "plugin.panel",
			Label:    i18n.T("menu.plugin.panel"),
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
			if !p.Available() {
				continue
			}
			id := p.Manifest.Identifier
			byID[id] = &plugEntry{id: id, name: p.Text(i18n.Locale(), p.Manifest.Name)}
		}
	}
	if reg := mc.deps.PluginMenus; reg != nil {
		// A plugin can register both global and per-player commands. Never
		// expose actions belonging to a different window in the active menu.
		for _, key := range reg.PluginIDs() {
			id, label, scoped := strings.Cut(key, ":")
			if scoped && (core == nil || label != core.Label()) {
				continue
			}
			commands := reg.ItemsFor(key)
			if len(commands) == 0 {
				continue
			}
			if byID[id] == nil {
				byID[id] = &plugEntry{id: id, name: id}
			}
			byID[id].items = append(byID[id].items, commands...)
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
	// Sidebar tabs can be offscreen on a narrow player. Keep a direct
	// shortcut in the same menu as the plugin's other commands.
	if slots, open := mc.deps.PluginUI, mc.deps.OnOpenPluginTab; slots != nil && open != nil && core != nil {
		for _, item := range slots.ResolveSlot(pluginui.SlotMainSidebarTabs, nil, nil).Items {
			tab := item.Mutation
			if tab == nil || tab.Surface.Title == "" || !tab.Surface.TopLevel {
				continue
			}
			if !addedPluginSubmenu {
				items = append(items, mygo.Separator())
				addedPluginSubmenu = true
			}
			key := tab.PluginID + ":" + tab.ID
			items = append(items, &mygo.MenuItem{
				ID: "plugin.tab." + key, Label: tab.Surface.Title,
				Click: func(*mygo.MenuItem, *mygo.Window) { open(core, key) },
			})
		}
	}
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
		devItems = []*mygo.MenuItem{{ID: "plugin.devtool.empty", Label: i18n.T("menu.plugin.noActivePluginsAngle"), Disabled: true}}
	}

	items = append(items,
		mygo.Separator(),
		&mygo.MenuItem{
			ID:      "plugin.devtool",
			Label:   i18n.T("menu.plugin.devTool"),
			Submenu: devItems,
		},
		&mygo.MenuItem{
			ID:       "plugin.reloadAll",
			Label:    i18n.T("menu.plugin.reloadAll"),
			Disabled: mc.deps.Plugins == nil,
			Click: func(*mygo.MenuItem, *mygo.Window) {
				if mc.deps.Plugins == nil {
					return
				}
				for _, p := range mc.deps.Plugins.Plugins() {
					if p.Available() {
						_ = mc.deps.Plugins.Reload(p.Manifest.Identifier)
					}
				}
				mc.Refresh()
			},
		},
	)

	return &mygo.MenuItem{
		ID:      "menu.plugin",
		Label:   i18n.T("menu.plugin"),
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
		Label: i18n.T("menu.window"),
		Submenu: []*mygo.MenuItem{
			{ID: "window.minimize", Role: mygo.RoleMinimize},
			{ID: "window.zoom", Role: mygo.RoleZoom},
			mygo.Separator(),
			{
				ID:          "window.inspector",
				Label:       i18n.T("menu.window.inspector"),
				Accelerator: "CmdOrCtrl+I",
				Click: func(*mygo.MenuItem, *mygo.Window) {
					if mc.deps.Actions.OpenInspectorWindow != nil {
						mc.deps.Actions.OpenInspectorWindow()
					}
				},
			},
			{
				ID:    "window.log",
				Label: i18n.T("menu.window.log"),
				Click: func(*mygo.MenuItem, *mygo.Window) {
					if mc.deps.Actions.OpenLogWindow != nil {
						mc.deps.Actions.OpenLogWindow()
					}
				},
			},
			{
				ID:    "window.welcome",
				Label: i18n.T("menu.window.welcome"),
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
		Label: i18n.T("menu.help"),
		Submenu: []*mygo.MenuItem{
			{
				ID:    "help.guide",
				Label: i18n.T("menu.help.guide"),
				Click: func(*mygo.MenuItem, *mygo.Window) {
					if mc.deps.Actions.OpenGuideWindow != nil {
						mc.deps.Actions.OpenGuideWindow()
					}
				},
			},
			{
				ID:    "help.about",
				Label: i18n.T("menu.app.about"),
				Click: func(*mygo.MenuItem, *mygo.Window) {
					if mc.deps.Actions.OpenAboutWindow != nil {
						mc.deps.Actions.OpenAboutWindow()
					}
				},
			},
		},
	}
}
