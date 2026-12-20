package plugin

import "context"

// PlayerHost is implemented by the playback layer. Callbacks may arrive from
// arbitrary goroutines and are marshalled onto the plugin's event loop.
type PlayerHost interface {
	Label() string
	Open(string) error
	OSD(string) error
	Pause() error
	Resume() error
	Stop() error
	Seek(float64, bool) error
	SeekTo(float64) error
	SetSpeed(float64) error
	Chapters() ([]map[string]any, error)
	PlayChapter(int) error
	SetUIVisibility(bool) error
	History() (any, error)
	PlaylistList() ([]map[string]any, error)
	PlaylistAdd(string) error
	PlaylistRemove(int) error
	PlaylistMove(int, int) error
	PlaylistPlay(int) error
	PlaylistNext() error
	PlaylistPrevious() error
	GetFlag(string) (bool, error)
	GetNumber(string) (float64, error)
	GetString(string) (string, error)
	GetNative(string) (any, error)
	Set(string, any) error
	Command(string, []string) error
	AddHook(string, int, func(func())) (func(), error)
	RemoveHooks()
	Subscribe(func(string, ...any)) func()
}

type GlobalHost interface {
	CreatePlayerInstance(map[string]any) (string, error)
	ListPlayerLabels() []string
}

// WebViewHost is the shared bridge for the three plugin web surfaces.
type WebViewHost interface {
	LoadFile(string) error
	Show() error
	Hide() error
	SetOpacity(float64) error
	SimpleMode() error
	SetStyle(string) error
	SetContent(string) error
	SetClickable(bool) error
	SetProperty(string, any) error
	SetFrame(float64, float64, float64, float64) error
	PostMessage(string, any) error
	OnMessage(func(string, any)) func()
	IsOpen() bool
	Close() error
}
type OverlayHost interface{ WebViewHost }
type SidebarHost interface{ WebViewHost }
type StandaloneWindowHost interface {
	WebViewHost
	Open(map[string]any) error
}

type MenuItem struct {
	Title      string
	KeyBinding string
	Enabled    bool
	Checked    bool
	Separator  bool
	Action     func()
	Children   []MenuItem
}
type MenuHost interface {
	AddItem(MenuItem) error
	RemoveAt(int) error
	RemoveAllItems() error
	ForceUpdate() error
	Items() []MenuItem
}
type SubtitleProvider struct {
	ID       string
	Name     string
	Search   func(map[string]any) (any, error)
	Download func(any) ([]string, error)
}
type SubtitleHost interface {
	RegisterProvider(SubtitleProvider) error
	UnregisterProvider(string) error
}
type UIUtilityHost interface {
	Ask(string, string) (bool, error)
	Prompt(string, string) (string, error)
	ChooseFile(context.Context, map[string]any) ([]string, error)
	ShowInFinder(string) error
	OpenExternal(string) error
	PreferredLocalizations() []string
	KeychainRead(string) (string, error)
	KeychainWrite(string, string) error
	TrashFile(string) error
}
