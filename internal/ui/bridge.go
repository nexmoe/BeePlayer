package ui

import (
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/transfer"
	mygoui "github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/harness"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/player"
)

// SidebarTab identifies the panels embeddable in the leading/trailing sidebars.
type SidebarTab string

const (
	SidebarNone       SidebarTab = ""
	SidebarVideo      SidebarTab = "video"
	SidebarAudio      SidebarTab = "audio"
	SidebarSubtitles  SidebarTab = "subtitles"
	SidebarLayout     SidebarTab = "layout"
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
	OpenFileDialog          func(inNewWindow bool)
	OpenURLWindow           func(inNewWindow bool)
	OpenInitialWindow       func()
	OpenMediaLink           func(model.MediaLink) error
	OpenAgentOrigin         func(harness.ThreadOrigin, string) error
	OpenSettingsWindow      func(pageID string)
	OpenInspectorWindow     func()
	OpenVideoFilterWindow   func()
	OpenAudioFilterWindow   func()
	OpenHistoryWindow       func()
	OpenLogWindow           func()
	OpenAboutWindow         func()
	OpenGuideWindow         func()
	ToggleBigScreenMode     func()
	ToggleMusicMode         func(core *player.Core)
	TogglePIP               func(core *player.Core)
	ToggleFullScreen        func(core *player.Core)
	EnterInteractiveCrop    func(core *player.Core)
	ShowSidebar             func(core *player.Core, tab SidebarTab)
	ToggleSidebar           func(core *player.Core, tab SidebarTab)
	ShowOnlineSubChooser    func(core *player.Core)
	ConfigureSubtitleSource func(core *player.Core, providerID string, onReturn func(changedIDs []string))
	OpenPlayerTextKeyboard  func(mygoui.Element, *mygoui.Signal[string], func())
	OpenPluginDevTool       func(pluginID string)
	OpenPluginPackages      func(paths []string)
	ShowAppContextMenu      func(win *mygo.Window)
	QuickMenu               func(*mygoui.Menu)
	NewWindow               func()
	QuitApp                 func()
	ShowExternalFile        func(path string)
	DeleteCurrentFile       func(core *player.Core)
	SavePlaylistDialog      func(core *player.Core)
	LoadExternalSubDialog   func(core *player.Core)
	LoadExternalAudDialog   func(core *player.Core)
	OnMenuRefreshNeeded     func()
	// Optional render hook for custom plugin WebView overlays over the video layer.
	RenderPluginOverlay func(core *player.Core, c *mygoui.Context)
}

// DroppedPaths prefers the native paths of files dragged from Finder or Explorer.
// A URL-only drag can also carry a media stream.
func DroppedPaths(data transfer.Data) []string {
	if files, err := data.Files(); err == nil && len(files) > 0 {
		return files
	}
	urls, _ := data.URLs()
	return urls
}
