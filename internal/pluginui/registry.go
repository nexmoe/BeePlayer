package pluginui

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"unicode"

	"github.com/nexmoe/BeePlayer/internal/vfs"
)

// Machine-readable error codes for the BeePlayer plugin UI protocol.
const (
	ErrCodeSlotUnknown   = "ERR_SLOT_UNKNOWN"
	ErrCodeSlotProtected = "ERR_SLOT_PROTECTED"
	ErrCodeSlotConflict  = "ERR_SLOT_CONFLICT"
	ErrCodeSDUISchema    = "ERR_SDUI_SCHEMA"
	ErrCodeWebViewCSP    = "ERR_WEBVIEW_CSP"
)

// Sentinel errors for SlotRegistry operations.
var (
	ErrSlotProtected = errors.New(ErrCodeSlotProtected)
	ErrSlotUnknown   = errors.New(ErrCodeSlotUnknown)
)

// SlotError carries a stable machine error code, diagnostic message, and actionable fix hint.
type SlotError struct {
	Code        string   `json:"code"`
	SlotID      string   `json:"slotId,omitempty"`
	AnchorID    string   `json:"anchorId,omitempty"`
	Message     string   `json:"message"`
	Hint        string   `json:"hint,omitempty"`
	Suggestions []string `json:"suggestions,omitempty"`
	Err         error    `json:"-"`
}

func (e *SlotError) Error() string {
	if e == nil {
		return ""
	}
	if e.Hint != "" {
		return fmt.Sprintf("%s: %s (%s)", e.Code, e.Message, e.Hint)
	}
	return fmt.Sprintf("%s: %s", e.Code, e.Message)
}

func (e *SlotError) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.Err
}

// Canonical Slot IDs across all BeePlayer windows.
const (
	// MainWindow slots
	SlotMainTitlebarLeading          = "main.titlebar.leading"
	SlotMainTitlebarTitle            = "main.titlebar.title"
	SlotMainTitlebarTrailing         = "main.titlebar.trailing"
	SlotMainStageOverlay             = "main.stage.overlay"
	SlotMainStageHUD                 = "main.stage.hud"
	SlotMainOSCTimeline              = "main.osc.timeline"
	SlotMainOSCLeft                  = "main.osc.left"
	SlotMainOSCRight                 = "main.osc.right"
	SlotMainOSCBar                   = "main.osc.bar"
	SlotMainOSCQuickSettings         = "main.osc.quickSettings"
	SlotMainOSD                      = "main.osd"
	SlotMainSidebarTabs              = "main.sidebar.tabs"
	SlotMainSidebarPlaylistItem      = "main.sidebar.playlist.item"
	SlotMainSidebarTranscriptToolbar = "main.sidebar.transcript.toolbar"
	SlotMainSidebarTranscriptCue     = "main.sidebar.transcript.cue"
	SlotMainContextMenu              = "main.contextMenu"

	// WelcomeWindow slots
	SlotWelcomeSidebarGroups   = "welcome.sidebar.groups"
	SlotWelcomeSidebarNav      = "welcome.sidebar.nav"
	SlotWelcomePage            = "welcome.page"
	SlotWelcomeHeaderActions   = "welcome.header.actions"
	SlotWelcomeLibraryTabs     = "welcome.library.tabs"
	SlotWelcomeLibraryFilters  = "welcome.library.filters"
	SlotWelcomeHomeSections    = "welcome.home.sections"
	SlotWelcomeCardBadges      = "welcome.card.badges"
	SlotWelcomeCardContextMenu = "welcome.card.contextMenu"
	SlotWelcomeDetailHero      = "welcome.detail.hero"
	SlotWelcomeDetailActions   = "welcome.detail.actions"
	SlotWelcomeDetailMeta      = "welcome.detail.meta"
	SlotWelcomeDetailSections  = "welcome.detail.sections"
	SlotWelcomeBrowserActions  = "welcome.browser.actions"
	SlotWelcomeSourceModal     = "welcome.sourceModal"
	SlotWelcomeSearchProviders = "welcome.search.providers"

	// SettingsWindow slots
	SlotSettingsPluginPreferences  = "settings.plugin.preferences"
	SlotSettingsPages              = "settings.pages"
	SlotSettingsPageSectionsFormat = "settings.page.<id>.sections"

	// MiniPlayer slots
	SlotMiniPlayerControls       = "miniplayer.controls"
	SlotMiniPlayerStrip          = "miniplayer.strip"
	SlotMiniPlayerArtworkOverlay = "miniplayer.artwork.overlay"

	// Inspector slots
	SlotInspectorTabs           = "inspector.tabs"
	SlotInspectorSectionGeneral = "inspector.section.general"
	SlotInspectorSectionStatus  = "inspector.section.status"
	SlotInspectorSectionSystem  = "inspector.section.system"

	// Menus slots
	SlotMenuApp    = "menu.app"
	SlotMenuPlugin = "menu.plugin"
	SlotMenuDock   = "menu.dock"

	// Protected Chrome slots (never hideable or replaceable)
	SlotProtectedWindowControls   = "system.window.controls"
	SlotProtectedSettingsPlugin   = "settings.page.plugin"
	SlotProtectedPermissionDialog = "system.permission.dialog"
	SlotProtectedPluginDevTool    = "window.pluginDevTool"
)

// SettingsPageSectionsSlot returns the canonical section slot ID for a Settings page.
func SettingsPageSectionsSlot(pageID string) string {
	return "settings.page." + pageID + ".sections"
}

// Canonical built-in Anchor IDs referenced by before:/after:/augment/hide/reorder/replace.
const (
	// Protected built-in anchors
	AnchorMainTitlebarWindowControls     = "builtin:main.titlebar.windowControls"
	AnchorWelcomeTitlebarWindowControls  = "builtin:welcome.titlebar.windowControls"
	AnchorSettingsTitlebarWindowControls = "builtin:settings.titlebar.windowControls"
	AnchorSettingsPagePlugin             = "builtin:settings.page.plugin"
	AnchorSystemPermissionDialog         = "builtin:system.permission.dialog"
	AnchorPluginDevTool                  = "builtin:window.pluginDevTool"

	// MainWindow built-in anchors
	AnchorMainTitlebarTitle     = "builtin:main.titlebar.title"
	AnchorMainTitlebarPin       = "builtin:main.titlebar.pin"
	AnchorMainOSCPlayPause      = "builtin:main.osc.playPause"
	AnchorMainOSCBackward       = "builtin:main.osc.backward"
	AnchorMainOSCForward        = "builtin:main.osc.forward"
	AnchorMainOSCVolume         = "builtin:main.osc.volume"
	AnchorMainOSCTime           = "builtin:main.osc.time"
	AnchorMainOSCSubtitles      = "builtin:main.osc.subtitles"
	AnchorMainOSCAudio          = "builtin:main.osc.audio"
	AnchorMainOSCSettings       = "builtin:main.osc.settings"
	AnchorMainOSCPiP            = "builtin:main.osc.pip"
	AnchorMainOSCFullscreen     = "builtin:main.osc.fullscreen"
	AnchorMainOSCSidebar        = "builtin:main.osc.sidebar"
	AnchorMainSidebarTranscript = "builtin:main.sidebar.transcript"
	AnchorMainSidebarPlaylist   = "builtin:main.sidebar.playlist"
	AnchorMainSidebarChapters   = "builtin:main.sidebar.chapters"
	AnchorMainSidebarPlugins    = "builtin:main.sidebar.plugins"

	// WelcomeWindow built-in anchors
	AnchorWelcomeSidebarHome          = "builtin:welcome.sidebar.home"
	AnchorWelcomeSidebarLibrary       = "builtin:welcome.sidebar.library"
	AnchorWelcomeSidebarSources       = "builtin:welcome.sidebar.sources"
	AnchorWelcomeSidebarMe            = "builtin:welcome.sidebar.me"
	AnchorWelcomeSidebarDownloads     = "builtin:welcome.sidebar.downloads"
	AnchorWelcomeHomeContinueWatching = "builtin:welcome.home.continueWatching"
	AnchorWelcomeHomeRecentlyPlayed   = "builtin:welcome.home.recentlyPlayed"
	AnchorWelcomeHomeRecentlyAdded    = "builtin:welcome.home.recentlyAdded"
	AnchorWelcomeDetailPlay           = "builtin:welcome.detail.play"
	AnchorWelcomeDetailFavorite       = "builtin:welcome.detail.favorite"

	// MiniPlayer built-in anchors
	AnchorMiniPlayerPrev      = "builtin:miniplayer.controls.prev"
	AnchorMiniPlayerPlayPause = "builtin:miniplayer.controls.playPause"
	AnchorMiniPlayerNext      = "builtin:miniplayer.controls.next"

	// Inspector built-in anchors
	AnchorInspectorTabGeneral = "builtin:inspector.tabs.general"
	AnchorInspectorTabStatus  = "builtin:inspector.tabs.status"
	AnchorInspectorTabSystem  = "builtin:inspector.tabs.system"
)

// MutationKind identifies one of the five UI mutation semantics.
type MutationKind string

const (
	MutationInsert  MutationKind = "insert"
	MutationAugment MutationKind = "augment"
	MutationHide    MutationKind = "hide"
	MutationReorder MutationKind = "reorder"
	MutationReplace MutationKind = "replace"
)

// SurfaceMode describes how a slot mutation renders its content.
type SurfaceMode string

const (
	SurfaceModeSDUI    SurfaceMode = "sdui"
	SurfaceModeWebView SurfaceMode = "webview"
	SurfaceModeAction  SurfaceMode = "action"
	SurfaceModeAugment SurfaceMode = "augment"
	SurfaceModeStage   SurfaceMode = "stage"
)

// SurfaceSpec describes the payload attached to a SlotMutation.
type SurfaceSpec struct {
	Mode      SurfaceMode    `json:"mode,omitempty"`
	SurfaceID string         `json:"surfaceId,omitempty"`
	Entry     string         `json:"entry,omitempty"`
	Route     string         `json:"route,omitempty"`
	Title     string         `json:"title,omitempty"`
	Subtitle  string         `json:"subtitle,omitempty"`
	Icon      string         `json:"icon,omitempty"`
	Badge     string         `json:"badge,omitempty"`
	Tooltip   string         `json:"tooltip,omitempty"`
	Action    string         `json:"action,omitempty"`
	Group     string         `json:"group,omitempty"`
	TopLevel  bool           `json:"topLevel,omitempty"`
	Meta      map[string]any `json:"meta,omitempty"`
}

// Placement positions an inserted or reordered item relative to built-ins and siblings.
type Placement struct {
	Position string `json:"position,omitempty"` // "first" | "last" | "before" | "after"
	Anchor   string `json:"anchor,omitempty"`   // target anchor or sibling ID
	Priority int    `json:"priority,omitempty"` // smaller comes first
	Group    string `json:"group,omitempty"`    // optional visual divider group
}

// SlotMutation is a plugin-contributed UI mutation targeting a canonical Slot.
type SlotMutation struct {
	ID               string       `json:"id"`
	PluginID         string       `json:"pluginId"`
	SlotID           string       `json:"slotId"`
	Kind             MutationKind `json:"kind"`
	Placement        Placement    `json:"placement,omitempty"`
	TargetAnchor     string       `json:"targetAnchor,omitempty"`
	When             string       `json:"when,omitempty"`
	OverflowPriority int          `json:"overflowPriority,omitempty"`
	Surface          SurfaceSpec  `json:"surface,omitempty"`

	order uint64 // deterministic registration sequence
}

// SlotSpec describes a registered slot in BeePlayer's UI catalog (exported for docsgen & CLI check).
type SlotSpec struct {
	ID             string         `json:"id"`
	Window         string         `json:"window"`
	Description    string         `json:"description"`
	AllowedKinds   []MutationKind `json:"allowedKinds"`
	BuiltinAnchors []string       `json:"builtinAnchors,omitempty"`
	Protected      bool           `json:"protected,omitempty"`
	Exclusive      bool           `json:"exclusive,omitempty"` // true when replace is exclusive
	DynamicPattern bool           `json:"dynamicPattern,omitempty"`
}

// AllowsKind reports whether this slot permits mutation kind k.
func (sp SlotSpec) AllowsKind(k MutationKind) bool {
	return slices.Contains(sp.AllowedKinds, k)
}

// BuiltinItem represents one built-in UI element supplied by the host window during ResolveSlot.
type BuiltinItem struct {
	ID        string         `json:"id"`
	AnchorID  string         `json:"anchorId"`
	Label     string         `json:"label,omitempty"`
	Protected bool           `json:"protected,omitempty"`
	Meta      map[string]any `json:"meta,omitempty"`
}

// ResolvedItem represents a single resolved entry in a slot (either built-in or plugin-inserted),
// along with any augments attached to it.
type ResolvedItem struct {
	ID               string         `json:"id"`
	AnchorID         string         `json:"anchorId,omitempty"`
	Builtin          *BuiltinItem   `json:"builtin,omitempty"`
	Mutation         *SlotMutation  `json:"mutation,omitempty"`
	Augments         []SlotMutation `json:"augments,omitempty"`
	Group            string         `json:"group,omitempty"`
	OverflowPriority int            `json:"overflowPriority,omitempty"`
}

// IsBuiltin reports whether the resolved item is a built-in host element.
func (r ResolvedItem) IsBuiltin() bool { return r.Builtin != nil }

// SlotConflict records an exclusive replace contention on a slot.
type SlotConflict struct {
	SlotID         string   `json:"slotId"`
	WinnerPluginID string   `json:"winnerPluginId"`
	WinnerMutID    string   `json:"winnerMutationId"`
	Contenders     []string `json:"contenders"`
	UserSelected   bool     `json:"userSelected"`
}

// ResolvedSlot is the deterministic layout output of SlotRegistry.ResolveSlot.
type ResolvedSlot struct {
	SlotID       string         `json:"slotId"`
	Items        []ResolvedItem `json:"items"`
	SlotAugments []SlotMutation `json:"slotAugments,omitempty"`
	HiddenIDs    []string       `json:"hiddenIds,omitempty"`
	ReplacedBy   *SlotMutation  `json:"replacedBy,omitempty"`
	Conflicts    []SlotConflict `json:"conflicts,omitempty"`
}

// RegistrySnapshot is an immutable inspection snapshot for DevTool and CLI `slots --json`.
type RegistrySnapshot struct {
	Revision  uint64                  `json:"revision"`
	Specs     []SlotSpec              `json:"specs"`
	Mutations []SlotMutation          `json:"mutations"`
	Overrides map[string]string       `json:"overrides,omitempty"`
	Conflicts map[string]SlotConflict `json:"conflicts,omitempty"`
}

// protectedAnchors lists anchors that can never be hidden, reordered out, or replaced.
var protectedAnchors = map[string]bool{
	AnchorMainTitlebarWindowControls:     true,
	AnchorWelcomeTitlebarWindowControls:  true,
	AnchorSettingsTitlebarWindowControls: true,
	AnchorSettingsPagePlugin:             true,
	AnchorSystemPermissionDialog:         true,
	AnchorPluginDevTool:                  true,
}

// IsProtectedAnchor reports whether anchorID refers to Protected Chrome.
func IsProtectedAnchor(anchorID string) bool {
	if protectedAnchors[anchorID] {
		return true
	}
	lower := strings.ToLower(strings.TrimSpace(anchorID))
	return strings.Contains(lower, "windowcontrols") ||
		strings.Contains(lower, "permissiondialog") ||
		strings.Contains(lower, "permission.dialog") ||
		strings.Contains(lower, "plugindevtool") ||
		lower == "builtin:settings.page.plugin" ||
		lower == "settings.page.plugin"
}

// canonicalSlotSpecs defines the complete, single-source-of-truth Slot catalog from DESIGN_PLUGIN.md Section 5.3.
var canonicalSlotSpecs = []SlotSpec{
	// MainWindow
	{
		ID:             SlotMainTitlebarLeading,
		Window:         "main",
		Description:    "MainWindow titlebar leading cluster (right of OS traffic lights)",
		AllowedKinds:   []MutationKind{MutationInsert, MutationAugment, MutationHide},
		BuiltinAnchors: []string{AnchorMainTitlebarWindowControls},
	},
	{
		ID:             SlotMainTitlebarTitle,
		Window:         "main",
		Description:    "MainWindow titlebar center title area",
		AllowedKinds:   []MutationKind{MutationInsert, MutationAugment, MutationHide},
		BuiltinAnchors: []string{AnchorMainTitlebarTitle},
	},
	{
		ID:             SlotMainTitlebarTrailing,
		Window:         "main",
		Description:    "MainWindow titlebar trailing controls",
		AllowedKinds:   []MutationKind{MutationInsert, MutationAugment, MutationHide},
		BuiltinAnchors: []string{AnchorMainTitlebarPin},
	},
	{
		ID:           SlotMainStageOverlay,
		Window:       "main",
		Description:  "MainWindow video stage overlay layer (WebView / GPU danmaku)",
		AllowedKinds: []MutationKind{MutationInsert, MutationReplace},
		Exclusive:    true,
	},
	{
		ID:           SlotMainStageHUD,
		Window:       "main",
		Description:  "MainWindow 4-corner native GPU HUD & skip-prompt overlay",
		AllowedKinds: []MutationKind{MutationInsert, MutationReplace},
		Exclusive:    true,
	},
	{
		ID:           SlotMainOSCTimeline,
		Window:       "main",
		Description:  "MainWindow PlaySlider timeline segments, markers & hover peek extensions",
		AllowedKinds: []MutationKind{MutationAugment},
	},
	{
		ID:           SlotMainOSCLeft,
		Window:       "main",
		Description:  "MainWindow Cinema Bottom OSC left control cluster",
		AllowedKinds: []MutationKind{MutationInsert, MutationAugment, MutationHide, MutationReorder},
		BuiltinAnchors: []string{
			AnchorMainOSCPlayPause, AnchorMainOSCBackward, AnchorMainOSCForward,
			AnchorMainOSCVolume, AnchorMainOSCTime,
		},
	},
	{
		ID:           SlotMainOSCRight,
		Window:       "main",
		Description:  "MainWindow Cinema Bottom OSC right control cluster",
		AllowedKinds: []MutationKind{MutationInsert, MutationAugment, MutationHide, MutationReorder},
		BuiltinAnchors: []string{
			AnchorMainOSCSubtitles, AnchorMainOSCAudio, AnchorMainOSCSettings,
			AnchorMainOSCPiP, AnchorMainOSCFullscreen, AnchorMainOSCSidebar,
		},
	},
	{
		ID:           SlotMainOSCBar,
		Window:       "main",
		Description:  "MainWindow entire bottom OSC bar (exclusive replacement)",
		AllowedKinds: []MutationKind{MutationReplace},
		Exclusive:    true,
	},
	{
		ID:           SlotMainOSCQuickSettings,
		Window:       "main",
		Description:  "MainWindow QuickSettings popover rows and drill-down subpages",
		AllowedKinds: []MutationKind{MutationInsert, MutationAugment},
	},
	{
		ID:           SlotMainOSD,
		Window:       "main",
		Description:  "MainWindow on-screen display (OSD) view",
		AllowedKinds: []MutationKind{MutationAugment, MutationReplace},
		Exclusive:    true,
	},
	{
		ID:           SlotMainSidebarTabs,
		Window:       "main",
		Description:  "MainWindow right sidebar top-level tabs",
		AllowedKinds: []MutationKind{MutationInsert, MutationHide},
		BuiltinAnchors: []string{
			AnchorMainSidebarTranscript, AnchorMainSidebarPlaylist,
			AnchorMainSidebarChapters, AnchorMainSidebarPlugins,
		},
	},
	{
		ID:           SlotMainSidebarPlaylistItem,
		Window:       "main",
		Description:  "MainWindow playlist row actions & context menu items",
		AllowedKinds: []MutationKind{MutationInsert, MutationAugment},
	},
	{
		ID:           SlotMainSidebarTranscriptToolbar,
		Window:       "main",
		Description:  "MainWindow transcript pane top toolbar",
		AllowedKinds: []MutationKind{MutationInsert, MutationAugment},
	},
	{
		ID:           SlotMainSidebarTranscriptCue,
		Window:       "main",
		Description:  "MainWindow transcript cue inline badges & actions",
		AllowedKinds: []MutationKind{MutationInsert, MutationAugment},
	},
	{
		ID:           SlotMainContextMenu,
		Window:       "main",
		Description:  "MainWindow video area right-click context menu",
		AllowedKinds: []MutationKind{MutationInsert},
	},

	// WelcomeWindow
	{
		ID:           SlotWelcomeSidebarGroups,
		Window:       "welcome",
		Description:  "WelcomeWindow sidebar section groups",
		AllowedKinds: []MutationKind{MutationInsert, MutationAugment, MutationHide, MutationReorder},
	},
	{
		ID:           SlotWelcomeSidebarNav,
		Window:       "welcome",
		Description:  "WelcomeWindow sidebar navigation rows",
		AllowedKinds: []MutationKind{MutationInsert, MutationAugment, MutationHide, MutationReorder},
		BuiltinAnchors: []string{
			AnchorWelcomeSidebarHome, AnchorWelcomeSidebarLibrary,
			AnchorWelcomeSidebarSources, AnchorWelcomeSidebarMe, AnchorWelcomeSidebarDownloads,
		},
	},
	{
		ID:           SlotWelcomePage,
		Window:       "welcome",
		Description:  "WelcomeWindow full-canvas custom plugin pages & sub-routes",
		AllowedKinds: []MutationKind{MutationInsert},
	},
	{
		ID:           SlotWelcomeHeaderActions,
		Window:       "welcome",
		Description:  "WelcomeWindow right-pane header trailing actions",
		AllowedKinds: []MutationKind{MutationInsert},
	},
	{
		ID:             SlotWelcomeLibraryTabs,
		Window:         "welcome",
		Description:    "Per-source library tabs (library.layout)",
		AllowedKinds:   []MutationKind{MutationInsert, MutationHide, MutationReorder},
		BuiltinAnchors: []string{"builtin:welcome.library.tabs.all", "builtin:welcome.library.tabs.movies", "builtin:welcome.library.tabs.series", "builtin:welcome.library.tabs.videos"},
	},
	{
		ID:             SlotWelcomeLibraryFilters,
		Window:         "welcome",
		Description:    "Per-source library filters (library.layout)",
		AllowedKinds:   []MutationKind{MutationInsert, MutationHide, MutationReorder},
		BuiltinAnchors: []string{"builtin:welcome.library.filters.genre", "builtin:welcome.library.filters.region", "builtin:welcome.library.filters.decade", "builtin:welcome.library.filters.year", "builtin:welcome.library.filters.rating", "builtin:welcome.library.filters.sort", "builtin:welcome.library.filters.source"},
	},
	{
		ID:             SlotWelcomeHomeSections,
		Window:         "welcome",
		Description:    "WelcomeWindow Home page content sections",
		AllowedKinds:   []MutationKind{MutationInsert, MutationHide, MutationReorder, MutationReplace},
		BuiltinAnchors: vfs.HomeSectionAnchors(),
		Exclusive:      true,
	},
	{
		ID:           SlotWelcomeCardBadges,
		Window:       "welcome",
		Description:  "WelcomeWindow poster card overlay badges",
		AllowedKinds: []MutationKind{MutationInsert, MutationAugment},
	},
	{
		ID:           SlotWelcomeCardContextMenu,
		Window:       "welcome",
		Description:  "WelcomeWindow poster card right-click menu",
		AllowedKinds: []MutationKind{MutationInsert, MutationAugment},
	},
	{
		ID:           SlotWelcomeDetailHero,
		Window:       "welcome",
		Description:  "WelcomeWindow detail page hero banner",
		AllowedKinds: []MutationKind{MutationInsert, MutationAugment, MutationReplace},
		Exclusive:    true,
	},
	{
		ID:           SlotWelcomeDetailActions,
		Window:       "welcome",
		Description:  "WelcomeWindow detail page primary/secondary action bar",
		AllowedKinds: []MutationKind{MutationInsert, MutationAugment},
		BuiltinAnchors: []string{
			AnchorWelcomeDetailPlay, AnchorWelcomeDetailFavorite,
		},
	},
	{
		ID:           SlotWelcomeDetailMeta,
		Window:       "welcome",
		Description:  "WelcomeWindow detail page metadata chips & fields",
		AllowedKinds: []MutationKind{MutationInsert, MutationAugment},
	},
	{
		ID:           SlotWelcomeDetailSections,
		Window:       "welcome",
		Description:  "WelcomeWindow detail page plugin cards (SDUI or Bridged WebView)",
		AllowedKinds: []MutationKind{MutationInsert, MutationAugment},
	},
	{
		ID:           SlotWelcomeBrowserActions,
		Window:       "welcome",
		Description:  "WelcomeWindow remote source browser toolbar actions",
		AllowedKinds: []MutationKind{MutationInsert},
	},
	{
		ID:           SlotWelcomeSourceModal,
		Window:       "welcome",
		Description:  "WelcomeWindow Add Source modal custom provider forms",
		AllowedKinds: []MutationKind{MutationInsert},
	},
	{
		ID:           SlotWelcomeSearchProviders,
		Window:       "welcome",
		Description:  "WelcomeWindow global search (Cmd+K/Cmd+F) provider groups",
		AllowedKinds: []MutationKind{MutationInsert},
	},

	// SettingsWindow
	{
		ID:           SlotSettingsPluginPreferences,
		Window:       "settings",
		Description:  "SettingsWindow plugin preferences subview (preferencesPage / v2 schema / SDUI)",
		AllowedKinds: []MutationKind{MutationInsert},
	},
	{
		ID:             SlotSettingsPages,
		Window:         "settings",
		Description:    "SettingsWindow sidebar custom settings pages",
		AllowedKinds:   []MutationKind{MutationInsert},
		BuiltinAnchors: []string{AnchorSettingsPagePlugin},
	},
	{
		ID:             SlotSettingsPageSectionsFormat,
		Window:         "settings",
		Description:    "SettingsWindow trailing Kubai Studio sections inside settings page <id>",
		AllowedKinds:   []MutationKind{MutationInsert},
		DynamicPattern: true,
	},

	// MiniPlayer
	{
		ID:           SlotMiniPlayerControls,
		Window:       "miniplayer",
		Description:  "MiniPlayer transport deck controls",
		AllowedKinds: []MutationKind{MutationInsert, MutationAugment},
		BuiltinAnchors: []string{
			AnchorMiniPlayerPrev, AnchorMiniPlayerPlayPause, AnchorMiniPlayerNext,
		},
	},
	{
		ID:           SlotMiniPlayerStrip,
		Window:       "miniplayer",
		Description:  "MiniPlayer expandable content strip (e.g., synced lyrics)",
		AllowedKinds: []MutationKind{MutationInsert, MutationAugment},
	},
	{
		ID:           SlotMiniPlayerArtworkOverlay,
		Window:       "miniplayer",
		Description:  "MiniPlayer artwork overlay badges & micro-views",
		AllowedKinds: []MutationKind{MutationInsert, MutationAugment},
	},

	// Inspector
	{
		ID:           SlotInspectorTabs,
		Window:       "inspector",
		Description:  "InspectorWindow top-level tabs",
		AllowedKinds: []MutationKind{MutationInsert},
		BuiltinAnchors: []string{
			AnchorInspectorTabGeneral, AnchorInspectorTabStatus, AnchorInspectorTabSystem,
		},
	},
	{
		ID:           SlotInspectorSectionGeneral,
		Window:       "inspector",
		Description:  "InspectorWindow General tab telemetry rows",
		AllowedKinds: []MutationKind{MutationInsert},
	},
	{
		ID:           SlotInspectorSectionStatus,
		Window:       "inspector",
		Description:  "InspectorWindow Status tab live telemetry rows",
		AllowedKinds: []MutationKind{MutationInsert},
	},
	{
		ID:           SlotInspectorSectionSystem,
		Window:       "inspector",
		Description:  "InspectorWindow System tab telemetry rows",
		AllowedKinds: []MutationKind{MutationInsert},
	},

	// Menus
	{
		ID:           SlotMenuApp,
		Window:       "menu",
		Description:  "Application menu bar semantic groups (menu.app or menu.app.<group>)",
		AllowedKinds: []MutationKind{MutationInsert},
	},
	{
		ID:           SlotMenuPlugin,
		Window:       "menu",
		Description:  "Plugin top-level menu",
		AllowedKinds: []MutationKind{MutationInsert},
	},
	{
		ID:           SlotMenuDock,
		Window:       "menu",
		Description:  "macOS Dock / Windows JumpList menu",
		AllowedKinds: []MutationKind{MutationInsert},
	},

	// Protected Chrome entries (explicitly cataloged so check/docsgen know they are protected)
	{
		ID:           SlotProtectedWindowControls,
		Window:       "system",
		Description:  "OS window control buttons (traffic lights / caption buttons) — Protected Chrome",
		AllowedKinds: nil,
		Protected:    true,
	},
	{
		ID:           SlotProtectedSettingsPlugin,
		Window:       "settings",
		Description:  "Settings -> Plugins management page — Protected Chrome",
		AllowedKinds: nil,
		Protected:    true,
	},
	{
		ID:           SlotProtectedPermissionDialog,
		Window:       "system",
		Description:  "Plugin permission & security approval dialog — Protected Chrome",
		AllowedKinds: nil,
		Protected:    true,
	},
	{
		ID:           SlotProtectedPluginDevTool,
		Window:       "devtool",
		Description:  "PluginDevToolWindow — Protected Chrome",
		AllowedKinds: nil,
		Protected:    true,
	},
}

var canonicalSlotMap = func() map[string]SlotSpec {
	m := make(map[string]SlotSpec, len(canonicalSlotSpecs))
	for _, sp := range canonicalSlotSpecs {
		m[sp.ID] = sp
	}
	return m
}()

// AllSlotSpecs returns a deterministic copy of all canonical slot specifications
// for documentation generation (`docsgen`) and CLI validation (`beeplayer-plugin check`).
func AllSlotSpecs() []SlotSpec {
	out := make([]SlotSpec, len(canonicalSlotSpecs))
	for i, sp := range canonicalSlotSpecs {
		cp := sp
		if len(sp.AllowedKinds) > 0 {
			cp.AllowedKinds = append([]MutationKind(nil), sp.AllowedKinds...)
		}
		if len(sp.BuiltinAnchors) > 0 {
			cp.BuiltinAnchors = append([]string(nil), sp.BuiltinAnchors...)
		}
		out[i] = cp
	}
	slices.SortFunc(out, func(a, b SlotSpec) int {
		return strings.Compare(a.ID, b.ID)
	})
	return out
}

// LookupSlotSpec resolves a canonical slot ID, including dynamic patterns like
// `settings.page.<id>.sections` and `menu.app.<group>`.
func LookupSlotSpec(slotID string) (SlotSpec, bool) {
	if sp, ok := canonicalSlotMap[slotID]; ok {
		return sp, true
	}
	// Dynamic settings.page.<id>.sections
	if strings.HasPrefix(slotID, "settings.page.") && strings.HasSuffix(slotID, ".sections") {
		pageID := strings.TrimSuffix(strings.TrimPrefix(slotID, "settings.page."), ".sections")
		if pageID != "" && !strings.Contains(pageID, ".") {
			if pageID == "plugin" {
				// Protected page cannot be mutated via generic sections slot; plugins must use settings.plugin.preferences.
				return SlotSpec{
					ID:          slotID,
					Window:      "settings",
					Description: "Protected settings.page.plugin",
					Protected:   true,
				}, true
			}
			return SlotSpec{
				ID:           slotID,
				Window:       "settings",
				Description:  fmt.Sprintf("Settings page %q trailing plugin sections", pageID),
				AllowedKinds: []MutationKind{MutationInsert},
			}, true
		}
	}
	// Dynamic menu.app.<group>
	if strings.HasPrefix(slotID, "menu.app.") {
		sub := strings.TrimPrefix(slotID, "menu.app.")
		if sub != "" && !strings.Contains(sub, " ") {
			return SlotSpec{
				ID:           slotID,
				Window:       "menu",
				Description:  fmt.Sprintf("Application menu group %q", sub),
				AllowedKinds: []MutationKind{MutationInsert},
			}, true
		}
	}
	return SlotSpec{}, false
}

// SuggestSlotID returns up to 3 closest canonical Slot IDs by Levenshtein edit distance.
func SuggestSlotID(unknown string) []string {
	unknown = strings.ToLower(strings.TrimSpace(unknown))
	type scored struct {
		id   string
		dist int
	}
	cands := make([]scored, 0, len(canonicalSlotSpecs))
	for _, sp := range canonicalSlotSpecs {
		if sp.Protected {
			continue
		}
		d := levenshtein(unknown, strings.ToLower(sp.ID))
		cands = append(cands, scored{id: sp.ID, dist: d})
	}
	slices.SortFunc(cands, func(a, b scored) int {
		if a.dist != b.dist {
			return a.dist - b.dist
		}
		return strings.Compare(a.id, b.id)
	})
	limit := min(3, len(cands))
	out := make([]string, limit)
	for i := range limit {
		out[i] = cands[i].id
	}
	return out
}

func levenshtein(a, b string) int {
	ra := []rune(a)
	rb := []rune(b)
	if len(ra) == 0 {
		return len(rb)
	}
	if len(rb) == 0 {
		return len(ra)
	}
	prev := make([]int, len(rb)+1)
	curr := make([]int, len(rb)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(ra); i++ {
		curr[0] = i
		for j := 1; j <= len(rb); j++ {
			cost := 1
			if ra[i-1] == rb[j-1] {
				cost = 0
			}
			curr[j] = min(
				prev[j]+1,
				min(curr[j-1]+1, prev[j-1]+cost),
			)
		}
		prev, curr = curr, prev
	}
	return prev[len(rb)]
}

// SlotRegistry manages all plugin UI slot mutations, Protected Chrome enforcement,
// conflict arbitration, user replace overrides, and reactive subscriptions.
type SlotRegistry struct {
	mu          sync.RWMutex
	mutations   map[string][]SlotMutation // slotID -> mutations
	overrides   map[string]string         // slotID -> winning pluginID ("" = BeePlayer built-in override if present in map)
	seq         uint64
	revision    atomic.Uint64
	subNext     uint64
	subscribers map[uint64]func()
}

// NewSlotRegistry constructs an empty SlotRegistry ready for plugin registrations.
func NewSlotRegistry() *SlotRegistry {
	return &SlotRegistry{
		mutations:   make(map[string][]SlotMutation),
		overrides:   make(map[string]string),
		subscribers: make(map[uint64]func()),
	}
}

// Revision returns the monotonic reactive revision counter incremented on every state change.
func (r *SlotRegistry) Revision() uint64 {
	return r.revision.Load()
}

// Subscribe registers fn to be invoked whenever any slot mutation or override changes.
// Returns an unsubscribe function safe to call multiple times.
func (r *SlotRegistry) Subscribe(fn func()) func() {
	if fn == nil {
		return func() {}
	}
	r.mu.Lock()
	r.subNext++
	id := r.subNext
	r.subscribers[id] = fn
	r.mu.Unlock()
	return func() {
		r.mu.Lock()
		delete(r.subscribers, id)
		r.mu.Unlock()
	}
}

func (r *SlotRegistry) notify() {
	r.revision.Add(1)
	r.mu.RLock()
	fns := make([]func(), 0, len(r.subscribers))
	for _, fn := range r.subscribers {
		fns = append(fns, fn)
	}
	r.mu.RUnlock()
	for _, fn := range fns {
		fn()
	}
}

// RegisterMutation validates and registers (or replaces by PluginID+ID) a SlotMutation.
func (r *SlotRegistry) RegisterMutation(m SlotMutation) error {
	if strings.TrimSpace(m.PluginID) == "" {
		return &SlotError{
			Code:    ErrCodeSlotUnknown,
			SlotID:  m.SlotID,
			Message: "mutation pluginId must not be empty",
		}
	}
	if strings.TrimSpace(m.ID) == "" {
		return &SlotError{
			Code:    ErrCodeSlotUnknown,
			SlotID:  m.SlotID,
			Message: "mutation id must not be empty",
		}
	}

	spec, ok := LookupSlotSpec(m.SlotID)
	if !ok {
		suggestions := SuggestSlotID(m.SlotID)
		return &SlotError{
			Code:        ErrCodeSlotUnknown,
			SlotID:      m.SlotID,
			Message:     fmt.Sprintf("unknown slot %q", m.SlotID),
			Hint:        fmt.Sprintf("did you mean one of: %s", strings.Join(suggestions, ", ")),
			Suggestions: suggestions,
			Err:         ErrSlotUnknown,
		}
	}

	// Protected Chrome enforcement on slot level.
	if spec.Protected {
		return &SlotError{
			Code:    ErrCodeSlotProtected,
			SlotID:  m.SlotID,
			Message: fmt.Sprintf("slot %q is Protected Chrome and cannot be mutated", m.SlotID),
			Hint:    "Protected Chrome (OS window controls, settings.page.plugin, permission dialogs, DevTool) cannot be hidden or replaced; use settings.plugin.preferences or settings.pages instead.",
			Err:     ErrSlotProtected,
		}
	}

	// Protected Chrome enforcement on anchor level (hide / replace / reorder).
	if (m.Kind == MutationHide || m.Kind == MutationReplace || m.Kind == MutationReorder) &&
		(IsProtectedAnchor(m.TargetAnchor) || IsProtectedAnchor(m.Placement.Anchor)) {
		anchor := m.TargetAnchor
		if anchor == "" {
			anchor = m.Placement.Anchor
		}
		return &SlotError{
			Code:     ErrCodeSlotProtected,
			SlotID:   m.SlotID,
			AnchorID: anchor,
			Message:  fmt.Sprintf("anchor %q is Protected Chrome and cannot be %sd", anchor, m.Kind),
			Hint:     "Protected Chrome elements cannot be hidden, reordered, or replaced.",
			Err:      ErrSlotProtected,
		}
	}

	// Validate mutation kind against slot contract.
	switch m.Kind {
	case MutationInsert, MutationAugment, MutationHide, MutationReorder, MutationReplace:
	default:
		return &SlotError{
			Code:    ErrCodeSlotUnknown,
			SlotID:  m.SlotID,
			Message: fmt.Sprintf("invalid mutation kind %q", m.Kind),
			Hint:    "Allowed kinds are insert, augment, hide, reorder, replace.",
		}
	}

	if !spec.AllowsKind(m.Kind) {
		allowed := make([]string, len(spec.AllowedKinds))
		for i, k := range spec.AllowedKinds {
			allowed[i] = string(k)
		}
		return &SlotError{
			Code:    ErrCodeSlotProtected,
			SlotID:  m.SlotID,
			Message: fmt.Sprintf("slot %q does not allow %q mutations", m.SlotID, m.Kind),
			Hint:    fmt.Sprintf("Allowed mutation kinds for %q: %s", m.SlotID, strings.Join(allowed, ", ")),
			Err:     ErrSlotProtected,
		}
	}

	// Normalize placement shorthand like "before:builtin:main.osc.subtitles" if caller passed it in Anchor/Position.
	if m.Placement.Position == "" && strings.Contains(m.Placement.Anchor, ":") {
		if strings.HasPrefix(m.Placement.Anchor, "before:") {
			m.Placement.Position = "before"
			m.Placement.Anchor = strings.TrimPrefix(m.Placement.Anchor, "before:")
		} else if strings.HasPrefix(m.Placement.Anchor, "after:") {
			m.Placement.Position = "after"
			m.Placement.Anchor = strings.TrimPrefix(m.Placement.Anchor, "after:")
		}
	}
	if m.Placement.Position == "" {
		m.Placement.Position = "last"
	}

	// Deep copy metadata map to keep registry immutable from caller mutations.
	if m.Surface.Meta != nil {
		m.Surface.Meta = maps.Clone(m.Surface.Meta)
	}

	r.mu.Lock()
	r.seq++
	m.order = r.seq
	list := r.mutations[m.SlotID]
	replaced := false
	for i := range list {
		if list[i].PluginID == m.PluginID && list[i].ID == m.ID {
			m.order = list[i].order
			list[i] = m
			replaced = true
			break
		}
	}
	if !replaced {
		list = append(list, m)
	}
	r.mutations[m.SlotID] = list
	r.mu.Unlock()

	r.notify()
	return nil
}

// UnregisterMutation removes a single mutation registered by pluginID with mutationID.
func (r *SlotRegistry) UnregisterMutation(pluginID, mutationID string) bool {
	r.mu.Lock()
	changed := false
	for slotID, list := range r.mutations {
		filtered := slices.DeleteFunc(list, func(m SlotMutation) bool {
			if m.PluginID == pluginID && m.ID == mutationID {
				changed = true
				return true
			}
			return false
		})
		if len(filtered) == 0 {
			delete(r.mutations, slotID)
		} else {
			r.mutations[slotID] = filtered
		}
	}
	r.mu.Unlock()
	if changed {
		r.notify()
	}
	return changed
}

// UnregisterPlugin removes all slot mutations owned by pluginID and clears any overrides
// pointing to that plugin so zero stale state remains on unload.
func (r *SlotRegistry) UnregisterPlugin(pluginID string) {
	r.mu.Lock()
	changed := false
	for slotID, list := range r.mutations {
		filtered := slices.DeleteFunc(list, func(m SlotMutation) bool {
			if m.PluginID == pluginID {
				changed = true
				return true
			}
			return false
		})
		if len(filtered) == 0 {
			delete(r.mutations, slotID)
		} else {
			r.mutations[slotID] = filtered
		}
	}
	for slotID, winner := range r.overrides {
		if winner == pluginID {
			delete(r.overrides, slotID)
			changed = true
		}
	}
	r.mu.Unlock()
	if changed {
		r.notify()
	}
}

// SetUserReplaceWinner sets the user-selected winning plugin for an exclusive replace slot.
// Passing pluginID == "" (or "builtin") forces BeePlayer's built-in UI to win over plugin replacements.
func (r *SlotRegistry) SetUserReplaceWinner(slotID, pluginID string) {
	r.mu.Lock()
	r.overrides[slotID] = pluginID
	r.mu.Unlock()
	r.notify()
}

// ResetSlotOverride removes any user-configured replace winner for slotID, restoring automatic arbitration.
func (r *SlotRegistry) ResetSlotOverride(slotID string) {
	r.mu.Lock()
	_, existed := r.overrides[slotID]
	delete(r.overrides, slotID)
	r.mu.Unlock()
	if existed {
		r.notify()
	}
}

// UserReplaceWinner returns the configured user override for slotID and whether one is set.
func (r *SlotRegistry) UserReplaceWinner(slotID string) (string, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	v, ok := r.overrides[slotID]
	return v, ok
}

// ResolveSlot deterministically applies hide, reorder, insert, augment, and exclusive replace
// mutations for slotID given built-in items and the current evaluation context.
func (r *SlotRegistry) ResolveSlot(slotID string, builtins []BuiltinItem, evalCtx map[string]any) ResolvedSlot {
	return r.ResolveSlotWith(slotID, builtins, evalCtx, nil)
}

// ResolveSlotWith includes validated, view-scoped contributions in one resolution.
// These never enter the shared registry or notify other windows.
func (r *SlotRegistry) ResolveSlotWith(slotID string, builtins []BuiltinItem, evalCtx map[string]any, scoped []SlotMutation) ResolvedSlot {
	r.mu.RLock()
	raw := append([]SlotMutation(nil), r.mutations[slotID]...)
	overrideWinner, hasOverride := r.overrides[slotID]
	order := r.seq
	r.mu.RUnlock()
	for _, m := range scoped {
		if m.SlotID == slotID && (m.Kind == MutationInsert || m.Kind == MutationHide || m.Kind == MutationReorder) {
			order++
			m.order = order
			raw = append(raw, m)
		}
	}

	// Filter active mutations via `When` expression evaluator.
	active := make([]SlotMutation, 0, len(raw))
	for _, m := range raw {
		if EvalWhen(m.When, evalCtx) {
			active = append(active, m)
		}
	}

	// Deterministic tie-break sort: Priority ASC, registration order ASC, PluginID ASC, ID ASC.
	sortMutations := func(ms []SlotMutation) {
		slices.SortStableFunc(ms, func(a, b SlotMutation) int {
			if a.Placement.Priority != b.Placement.Priority {
				return a.Placement.Priority - b.Placement.Priority
			}
			if a.order != b.order {
				if a.order < b.order {
					return -1
				}
				return 1
			}
			if c := strings.Compare(a.PluginID, b.PluginID); c != 0 {
				return c
			}
			return strings.Compare(a.ID, b.ID)
		})
	}

	var hides, reorders, inserts, augments, replaces []SlotMutation
	for _, m := range active {
		switch m.Kind {
		case MutationHide:
			hides = append(hides, m)
		case MutationReorder:
			reorders = append(reorders, m)
		case MutationInsert:
			inserts = append(inserts, m)
		case MutationAugment:
			augments = append(augments, m)
		case MutationReplace:
			replaces = append(replaces, m)
		}
	}
	sortMutations(hides)
	sortMutations(reorders)
	sortMutations(inserts)
	sortMutations(augments)
	sortMutations(replaces)

	res := ResolvedSlot{
		SlotID: slotID,
	}

	// 1. Exclusive replace arbitration (user-selected winner > priority > registration order).
	if len(replaces) > 0 {
		var winner *SlotMutation
		userSelected := false

		if hasOverride {
			if overrideWinner == "" || overrideWinner == "builtin" {
				// User explicitly restored BeePlayer built-in.
				userSelected = true
				winner = nil
			} else {
				for i := range replaces {
					if replaces[i].PluginID == overrideWinner {
						cp := replaces[i]
						winner = &cp
						userSelected = true
						break
					}
				}
			}
		}
		if winner == nil && !(hasOverride && (overrideWinner == "" || overrideWinner == "builtin")) {
			cp := replaces[0]
			winner = &cp
		}

		if len(replaces) > 1 || (hasOverride && (overrideWinner == "" || overrideWinner == "builtin")) {
			contenders := make([]string, 0, len(replaces))
			for _, m := range replaces {
				if !slices.Contains(contenders, m.PluginID) {
					contenders = append(contenders, m.PluginID)
				}
			}
			conflict := SlotConflict{
				SlotID:       slotID,
				Contenders:   contenders,
				UserSelected: userSelected,
			}
			if winner != nil {
				conflict.WinnerPluginID = winner.PluginID
				conflict.WinnerMutID = winner.ID
			} else {
				conflict.WinnerPluginID = "builtin"
			}
			res.Conflicts = append(res.Conflicts, conflict)
		}

		res.ReplacedBy = winner
	}

	// 2. Build hidden set (skipping Protected Chrome anchors).
	hiddenSet := make(map[string]bool, len(hides))
	for _, h := range hides {
		target := h.TargetAnchor
		if target == "" {
			target = h.Placement.Anchor
		}
		if target == "" || IsProtectedAnchor(target) {
			continue
		}
		hiddenSet[target] = true
	}

	// 3. Seed items from built-ins, filtering out non-protected hidden anchors.
	items := make([]ResolvedItem, 0, len(builtins)+len(inserts))
	for i := range builtins {
		b := builtins[i]
		if !b.Protected && !IsProtectedAnchor(b.AnchorID) && (hiddenSet[b.AnchorID] || hiddenSet[b.ID]) {
			res.HiddenIDs = append(res.HiddenIDs, b.AnchorID)
			continue
		}
		cp := b
		items = append(items, ResolvedItem{
			ID:       cp.ID,
			AnchorID: cp.AnchorID,
			Builtin:  &cp,
		})
	}

	// Helper to locate an item by AnchorID or ID.
	findIndex := func(list []ResolvedItem, anchor string) int {
		if anchor == "" {
			return -1
		}
		for i, it := range list {
			if it.AnchorID == anchor || it.ID == anchor {
				return i
			}
		}
		return -1
	}

	// 4. Apply `reorder` mutations.
	for _, ro := range reorders {
		target := ro.TargetAnchor
		if target == "" || IsProtectedAnchor(target) {
			continue
		}
		idx := findIndex(items, target)
		if idx < 0 {
			continue
		}
		moved := items[idx]
		if moved.Builtin != nil && moved.Builtin.Protected {
			continue
		}
		items = append(items[:idx], items[idx+1:]...)
		items = placeItem(items, moved, ro.Placement, findIndex)
	}

	// 5. Apply `insert` mutations.
	// Insert "first" items in order at the front (preserve sorted order among "first" items).
	firstCount := 0
	for _, ins := range inserts {
		cp := ins
		it := ResolvedItem{
			ID:               cp.ID,
			AnchorID:         cp.PluginID + ":" + cp.ID,
			Mutation:         &cp,
			Group:            cp.Placement.Group,
			OverflowPriority: cp.OverflowPriority,
		}
		if cp.Placement.Position == "first" {
			items = slices.Insert(items, firstCount, it)
			firstCount++
		} else {
			items = placeItem(items, it, cp.Placement, findIndex)
		}
	}

	// 6. Apply `augment` mutations.
	for _, aug := range augments {
		target := aug.TargetAnchor
		if target == "" {
			target = aug.Placement.Anchor
		}
		if target == "" {
			res.SlotAugments = append(res.SlotAugments, aug)
			continue
		}
		idx := findIndex(items, target)
		if idx >= 0 {
			items[idx].Augments = append(items[idx].Augments, aug)
		} else {
			res.SlotAugments = append(res.SlotAugments, aug)
		}
	}

	res.Items = items
	return res
}

func placeItem(items []ResolvedItem, item ResolvedItem, p Placement, findIndex func([]ResolvedItem, string) int) []ResolvedItem {
	switch p.Position {
	case "first":
		return slices.Insert(items, 0, item)
	case "before":
		if idx := findIndex(items, p.Anchor); idx >= 0 {
			return slices.Insert(items, idx, item)
		}
		return append(items, item)
	case "after":
		if idx := findIndex(items, p.Anchor); idx >= 0 {
			return slices.Insert(items, idx+1, item)
		}
		return append(items, item)
	default:
		return append(items, item)
	}
}

// PartitionOverflow splits plugin-contributed items into visible and overflow slices
// for narrow windows (e.g., 360px MainWindow OSC). Built-in items are never moved to overflow.
// Items with HIGHER OverflowPriority values collapse into overflow first.
func PartitionOverflow(items []ResolvedItem, maxPluginVisible int) (visible []ResolvedItem, overflow []ResolvedItem) {
	if maxPluginVisible < 0 {
		maxPluginVisible = 0
	}
	type indexed struct {
		idx      int
		priority int
	}
	var pluginIndices []indexed
	for i, it := range items {
		if !it.IsBuiltin() {
			pluginIndices = append(pluginIndices, indexed{idx: i, priority: it.OverflowPriority})
		}
	}
	if len(pluginIndices) <= maxPluginVisible {
		return append([]ResolvedItem(nil), items...), nil
	}

	// Sort plugin items by OverflowPriority DESC (higher priority collapses first), then later index first.
	slices.SortStableFunc(pluginIndices, func(a, b indexed) int {
		if a.priority != b.priority {
			return b.priority - a.priority
		}
		return b.idx - a.idx
	})
	dropCount := len(pluginIndices) - maxPluginVisible
	dropped := make(map[int]bool, dropCount)
	for i := range dropCount {
		dropped[pluginIndices[i].idx] = true
	}

	visible = make([]ResolvedItem, 0, len(items)-dropCount)
	overflow = make([]ResolvedItem, 0, dropCount)
	for i, it := range items {
		if dropped[i] {
			overflow = append(overflow, it)
		} else {
			visible = append(visible, it)
		}
	}
	return visible, overflow
}

// Snapshot returns an immutable diagnostic snapshot of the entire SlotRegistry.
func (r *SlotRegistry) Snapshot() RegistrySnapshot {
	r.mu.RLock()
	var muts []SlotMutation
	slotIDs := make([]string, 0, len(r.mutations))
	for sid := range r.mutations {
		slotIDs = append(slotIDs, sid)
	}
	slices.Sort(slotIDs)
	for _, sid := range slotIDs {
		muts = append(muts, r.mutations[sid]...)
	}
	overrides := maps.Clone(r.overrides)
	rev := r.revision.Load()
	r.mu.RUnlock()

	conflicts := make(map[string]SlotConflict)
	for _, sid := range slotIDs {
		resolved := r.ResolveSlot(sid, nil, nil)
		for _, c := range resolved.Conflicts {
			conflicts[sid] = c
		}
	}

	return RegistrySnapshot{
		Revision:  rev,
		Specs:     AllSlotSpecs(),
		Mutations: muts,
		Overrides: overrides,
		Conflicts: conflicts,
	}
}

// ---------------------------------------------------------------------------
// `When` Context Visibility Expression Evaluator
// Supports: &&, ||, !, ==, !=, <, <=, >, >=, parentheses, dotted identifiers,
// single/double-quoted strings, numbers, booleans (true/false), and null/nil.
// ---------------------------------------------------------------------------

// EvalWhen evaluates a context visibility expression against ctx.
// An empty expression always evaluates to true. Malformed expressions safely evaluate to false.
func EvalWhen(expr string, ctx map[string]any) bool {
	expr = strings.TrimSpace(expr)
	if expr == "" {
		return true
	}
	tokens, err := tokenizeWhen(expr)
	if err != nil || len(tokens) == 0 {
		return false
	}
	p := &whenParser{tokens: tokens, ctx: ctx}
	val, err := p.parseOr()
	if err != nil || p.pos < len(p.tokens) {
		return false
	}
	return isTruthy(val)
}

type whenTokKind uint8

const (
	tokEOF whenTokKind = iota
	tokIdent
	tokString
	tokNumber
	tokBool
	tokNull
	tokAnd
	tokOr
	tokNot
	tokEq
	tokNeq
	tokLt
	tokLte
	tokGt
	tokGte
	tokLParen
	tokRParen
)

type whenTok struct {
	kind whenTokKind
	text string
	num  float64
	b    bool
}

func tokenizeWhen(src string) ([]whenTok, error) {
	var out []whenTok
	i := 0
	n := len(src)
	for i < n {
		c := src[i]
		if unicode.IsSpace(rune(c)) {
			i++
			continue
		}
		if i+1 < n {
			two := src[i : i+2]
			switch two {
			case "&&":
				out = append(out, whenTok{kind: tokAnd, text: two})
				i += 2
				continue
			case "||":
				out = append(out, whenTok{kind: tokOr, text: two})
				i += 2
				continue
			case "==":
				out = append(out, whenTok{kind: tokEq, text: two})
				i += 2
				continue
			case "!=":
				out = append(out, whenTok{kind: tokNeq, text: two})
				i += 2
				continue
			case "<=":
				out = append(out, whenTok{kind: tokLte, text: two})
				i += 2
				continue
			case ">=":
				out = append(out, whenTok{kind: tokGte, text: two})
				i += 2
				continue
			}
		}
		switch c {
		case '!':
			out = append(out, whenTok{kind: tokNot, text: "!"})
			i++
		case '<':
			out = append(out, whenTok{kind: tokLt, text: "<"})
			i++
		case '>':
			out = append(out, whenTok{kind: tokGt, text: ">"})
			i++
		case '(':
			out = append(out, whenTok{kind: tokLParen, text: "("})
			i++
		case ')':
			out = append(out, whenTok{kind: tokRParen, text: ")"})
			i++
		case '\'', '"':
			quote := c
			i++
			var sb strings.Builder
			closed := false
			for i < n {
				ch := src[i]
				if ch == '\\' && i+1 < n {
					i++
					sb.WriteByte(src[i])
					i++
					continue
				}
				if ch == quote {
					i++
					closed = true
					break
				}
				sb.WriteByte(ch)
				i++
			}
			if !closed {
				return nil, errors.New("unterminated string")
			}
			out = append(out, whenTok{kind: tokString, text: sb.String()})
		default:
			if c >= '0' && c <= '9' || (c == '-' && i+1 < n && src[i+1] >= '0' && src[i+1] <= '9') {
				start := i
				if c == '-' {
					i++
				}
				for i < n && ((src[i] >= '0' && src[i] <= '9') || src[i] == '.') {
					i++
				}
				num, err := strconv.ParseFloat(src[start:i], 64)
				if err != nil {
					return nil, err
				}
				out = append(out, whenTok{kind: tokNumber, text: src[start:i], num: num})
			} else if isIdentStart(c) {
				start := i
				for i < n && isIdentPart(src[i]) {
					i++
				}
				word := src[start:i]
				switch word {
				case "true":
					out = append(out, whenTok{kind: tokBool, text: word, b: true})
				case "false":
					out = append(out, whenTok{kind: tokBool, text: word, b: false})
				case "null", "nil":
					out = append(out, whenTok{kind: tokNull, text: word})
				default:
					out = append(out, whenTok{kind: tokIdent, text: word})
				}
			} else {
				return nil, fmt.Errorf("unexpected char %q", c)
			}
		}
	}
	return out, nil
}

func isIdentStart(c byte) bool {
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || c == '_'
}

func isIdentPart(c byte) bool {
	return isIdentStart(c) || (c >= '0' && c <= '9') || c == '.' || c == '-'
}

type whenParser struct {
	tokens []whenTok
	pos    int
	ctx    map[string]any
}

func (p *whenParser) peek() whenTok {
	if p.pos >= len(p.tokens) {
		return whenTok{kind: tokEOF}
	}
	return p.tokens[p.pos]
}

func (p *whenParser) next() whenTok {
	t := p.peek()
	if p.pos < len(p.tokens) {
		p.pos++
	}
	return t
}

func (p *whenParser) parseOr() (any, error) {
	left, err := p.parseAnd()
	if err != nil {
		return nil, err
	}
	for p.peek().kind == tokOr {
		p.next()
		right, err := p.parseAnd()
		if err != nil {
			return nil, err
		}
		left = isTruthy(left) || isTruthy(right)
	}
	return left, nil
}

func (p *whenParser) parseAnd() (any, error) {
	left, err := p.parseCmp()
	if err != nil {
		return nil, err
	}
	for p.peek().kind == tokAnd {
		p.next()
		right, err := p.parseCmp()
		if err != nil {
			return nil, err
		}
		left = isTruthy(left) && isTruthy(right)
	}
	return left, nil
}

func (p *whenParser) parseCmp() (any, error) {
	left, err := p.parseUnary()
	if err != nil {
		return nil, err
	}
	switch k := p.peek().kind; k {
	case tokEq, tokNeq, tokLt, tokLte, tokGt, tokGte:
		p.next()
		right, err := p.parseUnary()
		if err != nil {
			return nil, err
		}
		return evalCompare(k, left, right), nil
	}
	return left, nil
}

func (p *whenParser) parseUnary() (any, error) {
	if p.peek().kind == tokNot {
		p.next()
		val, err := p.parseUnary()
		if err != nil {
			return nil, err
		}
		return !isTruthy(val), nil
	}
	return p.parsePrimary()
}

func (p *whenParser) parsePrimary() (any, error) {
	t := p.next()
	switch t.kind {
	case tokString:
		return t.text, nil
	case tokNumber:
		return t.num, nil
	case tokBool:
		return t.b, nil
	case tokNull:
		return nil, nil
	case tokIdent:
		return lookupCtxPath(p.ctx, t.text), nil
	case tokLParen:
		v, err := p.parseOr()
		if err != nil {
			return nil, err
		}
		if p.next().kind != tokRParen {
			return nil, errors.New("expected ')'")
		}
		return v, nil
	default:
		return nil, fmt.Errorf("unexpected token %q", t.text)
	}
}

func lookupCtxPath(ctx map[string]any, path string) any {
	if ctx == nil {
		return nil
	}
	// Check exact key first (supports flat dotted keys like "playback.hasVideo" in ctx!).
	if v, ok := ctx[path]; ok {
		return v
	}
	// Walk nested maps for dotted paths like "playback.hasVideo" -> ctx["playback"]["hasVideo"].
	parts := strings.Split(path, ".")
	var cur any = ctx
	for _, part := range parts {
		m, ok := cur.(map[string]any)
		if !ok {
			return nil
		}
		v, exists := m[part]
		if !exists {
			return nil
		}
		cur = v
	}
	return cur
}

func isTruthy(v any) bool {
	switch x := v.(type) {
	case nil:
		return false
	case bool:
		return x
	case string:
		return x != ""
	case int:
		return x != 0
	case int64:
		return x != 0
	case float32:
		return x != 0
	case float64:
		return x != 0
	default:
		return true
	}
}

func toFloat64(v any) (float64, bool) {
	switch x := v.(type) {
	case int:
		return float64(x), true
	case int64:
		return float64(x), true
	case float32:
		return float64(x), true
	case float64:
		return x, true
	default:
		return 0, false
	}
}

func evalCompare(op whenTokKind, a, b any) bool {
	if af, aok := toFloat64(a); aok {
		if bf, bok := toFloat64(b); bok {
			switch op {
			case tokEq:
				return af == bf
			case tokNeq:
				return af != bf
			case tokLt:
				return af < bf
			case tokLte:
				return af <= bf
			case tokGt:
				return af > bf
			case tokGte:
				return af >= bf
			}
		}
	}
	if op == tokEq {
		return fmt.Sprint(a) == fmt.Sprint(b) && (a == nil) == (b == nil)
	}
	if op == tokNeq {
		return !(fmt.Sprint(a) == fmt.Sprint(b) && (a == nil) == (b == nil))
	}
	as, aok := a.(string)
	bs, bok := b.(string)
	if aok && bok {
		switch op {
		case tokLt:
			return as < bs
		case tokLte:
			return as <= bs
		case tokGt:
			return as > bs
		case tokGte:
			return as >= bs
		}
	}
	return false
}
