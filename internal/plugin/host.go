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
	ID              string
	Name            string
	Structured      bool
	Fingerprint     string
	Search          func(map[string]any) (any, error)
	Download        func(any) ([]string, error)
	SearchContext   func(context.Context, map[string]any) (any, error)
	DownloadContext func(context.Context, any) ([]string, error)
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

// HostCall carries JSON values across the runtime boundary. Callback keys
// are argument indices ("1") or object members ("0.execute"). Callbacks
// return JSON, run on the owning event loop and must be invoked after the
// registration call returns. TraceID links UI events and their diagnostics.
type HostCall struct {
	HasPermission                       func(string) bool
	PluginID, Instance, Method, TraceID string
	Args                                []any
	Callbacks                           map[string]HostCallback
	AllowsNetwork                       func(string) bool
}

type HostCallback func(context.Context, ...any) (any, error)

// Release removes only this registration, even when generations overlap
// during a manifest reload. Hosts must marshal UI work onto their UI thread.
type HostResult struct {
	Value   any
	Release func()
}

type UIHost interface {
	UI(context.Context, HostCall) (HostResult, error)
}

type WindowHost interface {
	Window(context.Context, HostCall) (HostResult, error)
}

type StageHost interface {
	Stage(context.Context, HostCall) (HostResult, error)
}

type ThemeHost interface {
	Theme(context.Context, HostCall) (HostResult, error)
}

type CommandHost interface {
	Command(context.Context, HostCall) (HostResult, error)
}

type RouteHost interface {
	Route(context.Context, HostCall) (HostResult, error)
}

type AppHost interface {
	App(context.Context, HostCall) (HostResult, error)
}

type PlaybackHost interface {
	Playback(context.Context, HostCall) (HostResult, error)
}

type TranscriptHost interface {
	Transcript(context.Context, HostCall) (HostResult, error)
}

type DownloadHost interface {
	Download(context.Context, HostCall) (HostResult, error)
}

type ShaderHost interface {
	Shader(context.Context, HostCall) (HostResult, error)
}

// ToolApprovalHost connects write tools to the harness approval dispatcher.
// Without approval the bridge rejects write tools, including tools that omit
// the readOnly flag.
type ToolApprovalHost interface {
	ApproveTool(ctx context.Context, pluginID, name string, input any) error
}

type AgentHost interface {
	Agent(context.Context, HostCall) (HostResult, error)
}

type ExtManHost interface {
	ExtMan(context.Context, HostCall) (HostResult, error)
}

type LibraryV2Host interface {
	Library(context.Context, HostCall) (HostResult, error)
}

type VFSHost interface {
	VFS(context.Context, HostCall) (HostResult, error)
}

// SecretsHost matches mygo.SecretsModule. Keys are scoped by the runtime.
type SecretsHost interface {
	Get(string) ([]byte, error)
	Set(string, []byte) error
	Delete(string) error
}

// StaticHost registers enabled contributions independently of JS instances.
// Release must only remove the registration created by this call. During
// reload a replacement for the same plugin can already be present.
type StaticHost interface {
	RegisterStatic(Manifest) (release func(), err error)
}
