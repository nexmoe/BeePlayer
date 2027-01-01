package ui

import (
	"github.com/egoist/mygo"
	mygoui "github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/player"
)

// SidebarTab identifies the panels embeddable in the leading/trailing sidebars.
type SidebarTab string

const (
	SidebarNone      SidebarTab = ""
	SidebarVideo     SidebarTab = "video"
	SidebarAudio     SidebarTab = "audio"
	SidebarSubtitles SidebarTab = "subtitles"
	SidebarLayout    SidebarTab = "layout"
	SidebarPlaylist   SidebarTab = "playlist"
	SidebarTranscript SidebarTab = "transcript"
	SidebarAgent      SidebarTab = "agent"
	SidebarChapters   SidebarTab = "chapters"
	SidebarPlugins    SidebarTab = "plugins"
)

// SidebarHost is the decoupled contract implemented by internal/ui/sidebar.Controller
// and consumed by internal/ui/mainwin.MainWindow without circular imports.
type SidebarHost interface {
	Show(tab SidebarTab)
	Toggle(tab SidebarTab)
	HideAll()
	IsShowing(tab SidebarTab) bool
	IsAnyShowing() bool
	RenderLeading()
	RenderTrailing()
}

// AppActions provides window- and app-level callbacks shared across mainwin,
// sidebar, miniplayer, windows, settings, and menu packages.
type AppActions struct {
	OpenFileDialog        func(inNewWindow bool)
	OpenURLWindow         func(inNewWindow bool)
	OpenInitialWindow     func()
	OpenSettingsWindow    func(pageID string)
	OpenInspectorWindow   func()
	OpenVideoFilterWindow func()
	OpenAudioFilterWindow func()
	OpenHistoryWindow     func()
	OpenLogWindow         func()
	OpenAboutWindow       func()
	OpenGuideWindow       func()
	ToggleBigScreenMode   func()
	ToggleMusicMode       func(core *player.Core)
	TogglePIP             func(core *player.Core)
	ToggleFullScreen      func(core *player.Core)
	EnterInteractiveCrop  func(core *player.Core)
	ShowSidebar           func(core *player.Core, tab SidebarTab)
	ToggleSidebar         func(core *player.Core, tab SidebarTab)
	ShowOnlineSubChooser  func(core *player.Core)
	OpenPluginDevTool     func(pluginID string)
	ShowAppContextMenu    func(win *mygo.Window)
	NewWindow             func()
	QuitApp               func()
	ShowExternalFile      func(path string)
	DeleteCurrentFile     func(core *player.Core)
	SavePlaylistDialog    func(core *player.Core)
	LoadExternalSubDialog func(core *player.Core)
	LoadExternalAudDialog func(core *player.Core)
	OnMenuRefreshNeeded   func()
	// Optional render hook for custom plugin WebView overlays over the video layer.
	RenderPluginOverlay func(core *player.Core, c *mygoui.Context)
}
