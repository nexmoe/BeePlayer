package welcome

import (
	"context"
	"errors"
	"fmt"
	"image"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/agent"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/ffmpeg"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/pluginui"
	beeui "github.com/nexmoe/BeePlayer/internal/ui"
	"github.com/nexmoe/BeePlayer/internal/vfs"
)

// ErrNoScrapers indicates that no metadata scrapers (e.g. TMDB or scraper plugins)
// are configured for the requested media item.
var ErrNoScrapers = errors.New("no metadata scrapers configured")

// Navigation identifiers for the Welcome window sidebar.
const (
	NavHome         = "home"
	NavRecents      = "recents"
	NavAllMedia     = "library-all"
	NavMovies       = "library-movies"
	NavSeries       = "library-series"
	NavVideos       = "library-videos"
	NavFavorites    = "library-favorites"
	NavSources      = "sources"
	NavMe           = "me"
	NavDownloads    = "downloads"
	NavSettings     = "settings"
	NavAbout        = "about"
	NavSourcePrefix = "source:"
	NavPluginPrefix = "plugin:"
)

// SettingsHost integrates BeePlayer's embedded Settings view as a first-class
// route (NavSettings) inside WelcomeWindow with a two-layer sidebar layout.
type SettingsHost interface {
	EmbeddedView() func()
	SelectPage(pageID string)
	OnEnterSettings()
	OnLeaveSettings()
	ResetCompactRoot()
	NavigateBack() bool
	FocusSearch()
	Close()
}

// PlayerRouteSnapshot carries lightweight live playback metadata rendered in
// WelcomeWindow's single-window MiniPlayer bar.
type PlayerRouteSnapshot struct {
	Title     string
	Subtitle  string
	Playing   bool
	Position  float64
	Duration  float64
	AudioOnly bool
}

// PlayerRouteHost integrates BeePlayer's embedded MainWindow player stage as a
// first-class full-screen route + persistent MiniPlayer bar inside WelcomeWindow
// on single-window platforms (iOS, Android, TV).
type PlayerRouteHost interface {
	EmbeddedView() func()
	PlayerSnapshot() PlayerRouteSnapshot
	TogglePlayPause()
	ClosePlayerRoute()
	WatchSnapshot(onChange func()) func()
}

// SourceNavID builds the sidebar navigation identifier for a source ID.
func SourceNavID(sourceID string) string {
	return NavSourcePrefix + sourceID
}

// ParseSourceNavID extracts the source ID from a sidebar navigation identifier.
func ParseSourceNavID(navID string) (string, bool) {
	if strings.HasPrefix(navID, NavSourcePrefix) {
		return strings.TrimPrefix(navID, NavSourcePrefix), true
	}
	return "", false
}

// PluginNavID builds the sidebar navigation identifier for a plugin page route.
func PluginNavID(route string) string {
	return NavPluginPrefix + strings.TrimPrefix(route, NavPluginPrefix)
}

// ParsePluginNavID extracts the plugin route from a sidebar navigation identifier.
func ParsePluginNavID(navID string) (string, bool) {
	if strings.HasPrefix(navID, NavPluginPrefix) {
		route := strings.TrimPrefix(navID, NavPluginPrefix)
		return route, route != ""
	}
	return "", false
}

// SourceKind classifies a configured media or file source.
type SourceKind = vfs.SourceKind

const (
	SourceLocal       = vfs.SourceLocal
	SourceS3          = vfs.SourceS3 // Cloudflare R2 / AWS S3 / MinIO / S3-compatible
	SourceSMB         = vfs.SourceSMB
	SourceWebDAV      = vfs.SourceWebDAV
	Source123Pan      = vfs.Source123Pan
	SourcePikPak      = vfs.SourcePikPak
	SourceJianguoyun  = vfs.SourceJianguoyun
	SourceNextcloud   = vfs.SourceNextcloud
	SourceKoofr       = vfs.SourceKoofr
	SourceInfiniCloud = vfs.SourceInfiniCloud
	SourceYandexDisk  = vfs.SourceYandexDisk
	SourcePCloud      = vfs.SourcePCloud
	SourceNetflix     = vfs.SourceNetflix
	SourceAppleTV     = vfs.SourceAppleTV
	SourceDisneyPlus  = vfs.SourceDisneyPlus
	SourceNFS         = vfs.SourceNFS
	SourceSFTP        = vfs.SourceSFTP
	SourceFTP         = vfs.SourceFTP
	SourceJellyfin    = vfs.SourceJellyfin
	SourceEmby        = vfs.SourceEmby
	SourcePlex        = vfs.SourcePlex
	SourceFnOS        = vfs.SourceFnOS
	SourcePlugin      = vfs.SourcePlugin
)

// SourceStatus describes the live availability of a source.
type SourceStatus string

const (
	SourceOnline        SourceStatus = "online"
	SourceOffline       SourceStatus = "offline"
	SourceNeedsPlugin   SourceStatus = "needs-plugin"
	SourceMissingPlugin SourceStatus = "missing-plugin"
	SourceScanning      SourceStatus = "scanning"
	SourceError         SourceStatus = "error"
)

// MediaKind classifies a media library item or browser entry.
type MediaKind string

const (
	MediaAll      MediaKind = ""
	MediaMovie    MediaKind = "movie"
	MediaSeries   MediaKind = "series"
	MediaVideo    MediaKind = "video"
	MediaAudio    MediaKind = "audio"
	MediaSubtitle MediaKind = "subtitle"
	MediaImage    MediaKind = "image"
	MediaOther    MediaKind = "other"
)

// DownloadState describes the lifecycle state of an offline download task.
type DownloadState string

const (
	DownloadQueued    DownloadState = "queued"
	DownloadActive    DownloadState = "active"
	DownloadPaused    DownloadState = "paused"
	DownloadCompleted DownloadState = "completed"
	DownloadFailed    DownloadState = "failed"
	DownloadCancelled DownloadState = "cancelled"
)

// LibraryCategory classifies the active category tab inside the unified Media Library view.
type LibraryCategory string

const (
	CategoryAll       LibraryCategory = "all"
	CategoryMovies    LibraryCategory = "movies"
	CategorySeries    LibraryCategory = "series"
	CategoryVideos    LibraryCategory = "videos"
	CategoryFavorites LibraryCategory = "favorites"
	CategoryRecents   LibraryCategory = "recents"
)

// LibrarySort determines ordering on the poster wall grid.
type LibrarySort string

const (
	SortRelevance     LibrarySort = "relevance"
	SortRecentlyAdded LibrarySort = "added"
	SortYear          LibrarySort = "year"
	SortRating        LibrarySort = "rating"
	SortTitle         LibrarySort = "title"
)

// LibraryFilter filters items on the poster wall grid.
type LibraryFilter string

const (
	FilterAll       LibraryFilter = "all"
	FilterUnwatched LibraryFilter = "unwatched"
	FilterOffline   LibraryFilter = "offline"
	Filter4K        LibraryFilter = "4k"
	FilterHDR       LibraryFilter = "hdr"
)

// MeTab selects the active section inside the unified Me ("我的") page.
type MeTab string

const (
	MeTabRecents   MeTab = "recents"
	MeTabFavorites MeTab = "favorites"
	MeTabDownloads MeTab = "downloads"
)

// RecentsFilter filters the Recents & History section.
type RecentsFilter string

const (
	RecentsAll     RecentsFilter = "all"
	RecentsLocal   RecentsFilter = "local"
	RecentsNetwork RecentsFilter = "network"
)

// ActivePlaybackDevice describes one device currently playing a media item.
type ActivePlaybackDevice struct {
	DeviceID        string
	DeviceName      string
	Platform        string
	IsCurrentDevice bool
	UpdatedAt       time.Time
}

// ActivePlaybackSession describes an active local or cloud-synced playback session.
type ActivePlaybackSession struct {
	MediaKey        string
	MediaID         string
	EpisodeID       string
	URL             string
	LocalPath       string
	Title           string
	Position        time.Duration
	Duration        time.Duration
	DeviceID        string
	DeviceName      string
	Platform        string
	IsCurrentDevice bool
	UpdatedAt       time.Time
}

// ContinueItem represents a unified Continue Watching / Next Up 16:9 card
// across local unfinished files, network streams, and library movies/episodes.
type ContinueItem struct {
	ID               string
	MediaID          string
	EpisodeID        string
	SeasonNum        int
	EpisodeNum       int
	Title            string
	Subtitle         string
	URL              string
	LocalPath        string
	SourceID         string
	SourceName       string
	SourceKind       SourceKind
	SourceBadge      string
	PosterKey        string
	BackdropKey      string
	EpisodeStillKey  string
	Position         time.Duration
	Duration         time.Duration
	Remaining        time.Duration
	LastPlayedAt     time.Time
	IsLocal          bool
	IsNetwork        bool
	IsOffline        bool
	IsNextUp         bool
	IsPlaying        bool
	PlayingDevices   []ActivePlaybackDevice
	PlayingUpdatedAt time.Time
	EpisodeCode      string
	Tags             []string
}

// ProgressRatio returns the normalized playback ratio in [0, 1].
func (c ContinueItem) ProgressRatio() float32 {
	if c.Duration <= 0 || c.Position <= 0 {
		return 0
	}
	r := float32(c.Position) / float32(c.Duration)
	if r > 1 {
		return 1
	}
	return r
}

// PlayingDeviceSummary returns the display name of the primary playing device
// (or "<device> +N" when multiple devices are playing the same item).
func (c ContinueItem) PlayingDeviceSummary() string {
	names := c.playingDeviceNames()
	if len(names) == 0 {
		return ""
	}
	if len(names) == 1 {
		return names[0]
	}
	return fmt.Sprintf("%s +%d", names[0], len(names)-1)
}

// PlayingDeviceNames returns all distinct non-empty playing device names in
// priority order (current device first, then most recently active).
func (c ContinueItem) PlayingDeviceNames() []string {
	return c.playingDeviceNames()
}

func (c ContinueItem) playingDeviceNames() []string {
	if len(c.PlayingDevices) == 0 {
		return nil
	}
	seen := make(map[string]struct{}, len(c.PlayingDevices))
	out := make([]string, 0, len(c.PlayingDevices))
	for _, d := range c.PlayingDevices {
		name := strings.TrimSpace(d.DeviceName)
		if name == "" {
			name = strings.TrimSpace(d.DeviceID)
		}
		if name == "" {
			continue
		}
		if _, dup := seen[name]; dup {
			continue
		}
		seen[name] = struct{}{}
		out = append(out, name)
	}
	return out
}

// MediaRating represents a single source rating (e.g. Douban, IMDb, Rotten Tomatoes, Metacritic, TMDB, Bangumi).
type MediaRating struct {
	Source string
	Value  float64
	Scale  float64
	Votes  int
	Label  string
}

// ExternalCatalogRef identifies an action. Official links stay inside the provider.
type ExternalCatalogRef struct {
	SourceID, ItemID, Name string
	Revision               uint64
}

// MediaCard represents one media library card (2:3 movie/series poster or 16:9 web video).
type MediaCard struct {
	ExternalTargets []ExternalCatalogRef `json:"-"`
	WorkID          string               `json:"-"` // Internal identity shared by persisted catalog and indexed entries.
	CatalogItemID   string               // Opaque provider ID, used only with the matching source revision.
	CatalogRevision uint64
	CatalogTitle    string    `json:"-"` // Original listing before localized work projection.
	LastPlayedAt    time.Time `json:"-"`
	Subtitle        string    // Optional display text supplied by a catalog, separate from technical badges.
	CatalogID       string    // Stable host ID shared by indexed and on-demand representations.
	ExternalIDs     map[string]string
	MultipleSources bool
	PluginLibrary   *vfs.PluginClassification
	Live            bool
	ID              string
	Kind            MediaKind // MediaMovie, MediaSeries, or MediaVideo
	Title           string
	OriginalTitle   string
	Overview        string
	Genres          []string
	Status          string
	Countries       []string
	Creator         string
	Platform        string // e.g. "youtube", "bilibili", "xiaoyuzhou", "web"
	SourceURL       string
	Duration        time.Duration
	Year            int
	Rating          float64
	Ratings         []MediaRating
	PosterKey       string
	BackdropKey     string
	LogoKey         string // Transparent, localized movie or series wordmark.
	SourceID        string
	SourceName      string
	Tags            []string // e.g. "4K", "DV", "HDR10+", "HDR"
	Watched         bool
	Unwatched       bool
	UnwatchedCount  int
	WatchedCount    int
	Position        time.Duration
	ProgressDur     time.Duration
	CurrentSeason   int
	CurrentEpisode  int
	EpisodeCode     string
	Favorite        bool
	AddedAt         time.Time
	PlayURL         string
	IsOffline       bool
	IsDownloading   bool
	OfflineCount    int
	EpisodeCount    int
	OfflineBytes    int64
}

// EpisodeProgressRatio returns the normalized playback ratio in [0, 1] for the
// active movie/video or current in-progress episode.
func (c MediaCard) EpisodeProgressRatio() float32 {
	if c.Watched || c.Position <= 0 {
		return 0
	}
	dur := c.ProgressDur
	if dur <= 0 {
		dur = c.Duration
	}
	if dur <= 0 {
		return 0
	}
	r := float32(c.Position) / float32(dur)
	if r > 1 {
		return 1
	}
	return r
}

// ProgressRatio returns the normalized playback ratio in [0, 1] for the card's
// bottom progress bar (overall series completion for series, or playback ratio
// for movies/videos).
func (c MediaCard) ProgressRatio() float32 {
	if c.Watched {
		return 0
	}
	if c.Kind == MediaSeries && c.EpisodeCount > 0 {
		epFrac := c.EpisodeProgressRatio()
		if c.WatchedCount <= 0 && epFrac <= 0 {
			return 0
		}
		r := (float32(c.WatchedCount) + epFrac) / float32(c.EpisodeCount)
		if r > 1 {
			return 1
		}
		return r
	}
	return c.EpisodeProgressRatio()
}

// CastMember represents one credited actor or crew member with optional character & headshot photo.
type CastMember struct {
	Name       string
	Character  string
	Role       string
	ProfileKey string
}

// MediaVersion represents one playable file version of a movie or episode.
type MediaVersion struct {
	Automatic     bool // Provider-selected route within this edition.
	ID            string
	Label         string
	Path          string
	SourceID      string
	SourceName    string
	SourceKind    SourceKind
	Size          int64
	Duration      time.Duration
	VideoCodec    string
	AudioCodec    string
	Resolution    string
	HDRFormat     string
	IsLocalCopy   bool
	OfflineTaskID string
	IsDownloading bool
	PlayURL       string
}

// Episode represents a single TV show episode in a season list.
type Episode struct {
	Special       bool
	unavailable   bool
	Versions      []MediaVersion
	ID            string
	SeasonNum     int
	EpisodeNum    int
	Title         string
	Overview      string
	StillKey      string
	Runtime       time.Duration
	Progress      time.Duration
	Watched       bool
	LastPlayedAt  time.Time
	AirDate       string
	PlayURL       string
	SourceID      string
	SourceName    string
	SourceKind    SourceKind
	RemotePath    string
	FileSize      int64
	CodecSummary  string
	IsOffline     bool
	IsDownloading bool
}

// Season groups episodes for a TV series with optional season-specific metadata.
type Season struct {
	CombinedParts       bool
	UnavailableSpecials []vfs.CatalogSpecial
	Number              int
	Title               string // Tab label (e.g. "Season 1", or empty for localized "Season N")
	DisplayTitle        string // Distinct season title or arc name for hero display
	OriginalTitle       string
	Year                int
	AirDate             string
	Overview            string
	PosterKey           string
	BackdropKey         string
	Rating              float64
	Ratings             []MediaRating
	Genres              []string
	Status              string
	Countries           []string
	Runtime             time.Duration
	Directors           []string
	Cast                []string
	CastMembers         []CastMember
	ExternalIDs         map[string]string
	EpisodeCount        int    // Optional known episode count before lazy-loading episodes
	CatalogUnloaded     bool   // True when episodes for this catalog season have not been fetched yet
	NextCursor          string // Optional per-season pagination cursor
	UnavailableReason   string // Optional per-season unavailable reason
	Episodes            []Episode
}

// MediaDetail holds the full detail view model for a movie or TV series.
type MediaDetail struct {
	MediaCard
	CatalogCached        bool // Complete episode list for this active source and resume target.
	CatalogStale         bool // Usable snapshot eligible for a background refresh.
	CatalogDefaultSeason int
	ScrapeState          DetailScrapeState
	Overview             string
	Tagline              string
	Genres               []string
	Status               string
	Countries            []string
	Directors            []string
	Cast                 []string
	CastMembers          []CastMember
	Runtime              time.Duration
	Position             time.Duration
	FileSize             int64
	SourceKind           SourceKind
	CodecSummary         string
	Resolution           string
	HDRFormat            string
	AudioFormat          string
	Versions             []MediaVersion
	Seasons              []Season
	ResumeEpisode        *Episode // Latest catalog episode, which may be outside the loaded pages.
	Stills               []string
	ReviewsDisabled      bool // The source opted out of external lookups.
	ScrapeLocked         bool
	ExternalIDs          map[string]string
	IsOffline            bool
	IsDownloading        bool
	OfflineTaskID        string
	RemotePath           string
}

type SourceConfig = vfs.SourceConfig

// PluginSearchItem represents a single result returned by a plugin instant-search provider.
type PluginSearchItem struct {
	ID       string
	Title    string
	Subtitle string
	Badge    string
	Icon     string
	MediaID  string
	PlayURL  string
	Route    string
	Action   string
	Payload  map[string]any
	OnClick  func()
}

// PluginSearchGroup groups plugin-provided instant search results under a section header.
type PluginSearchGroup struct {
	PluginID string
	Title    string
	Items    []PluginSearchItem
}

// PluginSourceFieldOption describes one selectable option for a select field in PluginSourceSchema.
type PluginSourceFieldOption struct {
	Label string
	Value string
}

// PluginSourceField defines a single configuration field for a custom plugin source.
type PluginSourceField struct {
	Key          string
	Label        string
	Type         string // "text" | "input" | "secret" | "select" | "toggle" | "number" | "path"
	Placeholder  string
	Default      string
	Required     bool
	Options      []string
	Choices      []PluginSourceFieldOption
	LegacyLabels map[string]string
	VisibleWhen  *PluginFieldCondition
}

// PluginFieldCondition matches values of a select field in the same form.
type PluginFieldCondition struct {
	Key    string
	Values []string
}

// PluginSourceSchema describes a custom source protocol contributed by a plugin.
type PluginSourceSchema struct {
	ProviderKey string
	Category    string
	DefaultName string
	PluginID    string
	Label       string
	Icon        string
	Fields      []PluginSourceField
}

// RematchCandidate represents one interactive metadata match candidate returned by scrapers.
type RematchCandidate struct {
	ProviderID    string
	ProviderName  string
	ExternalID    string
	Title         string
	OriginalTitle string
	Year          int
	Overview      string
	PosterURL     string
}

// ScanProgressView represents live file scanning or metadata scraping progress.
type ScanProgressView struct {
	Phase        string // "scanning" or "scraping"
	Path         string
	Directories  int
	Visited      int
	Updated      int
	Skipped      int
	ScrapeDone   int
	ScrapeTotal  int
	CurrentTitle string
}

// SourceItem represents a configured media or file source shown in the sidebar.
type SourceItem struct {
	ID           string
	Name         string
	Kind         SourceKind
	Endpoint     string
	Status       SourceStatus
	LastError    string
	ItemCount    int
	LastScanAt   time.Time
	ScanDisabled bool
	ScanProgress *ScanProgressView
	Config       SourceConfig
}

// BrowserEntry represents a file or directory inside a source directory listing.
type BrowserEntry struct {
	SourceID      string
	Path          string
	Name          string
	IsDir         bool
	Size          int64
	ModTime       time.Time
	MediaKind     MediaKind
	PlayURL       string
	ArtworkURL    string
	Subtitle      string
	IsOffline     bool
	IsDownloading bool
}

// DownloadTaskView represents one offline download task in the Downloads view.
type DownloadTaskView struct {
	Route            string
	ID               string
	Title            string
	Subtitle         string
	MediaID          string
	MediaKind        MediaKind
	SourceID         string
	SourceName       string
	RemotePath       string
	LocalPath        string
	TotalBytes       int64
	DoneBytes        int64
	SpeedBytesPerSec int64
	ETA              time.Duration
	State            DownloadState
	Error            string
	PosterKey        string
	BackdropKey      string
	PlayURL          string
}

// ProgressRatio returns the download completion ratio in [0, 1].
func (d DownloadTaskView) ProgressRatio() float32 {
	if d.State == DownloadCompleted {
		return 1
	}
	if d.TotalBytes <= 0 || d.DoneBytes <= 0 {
		return 0
	}
	r := float32(d.DoneBytes) / float32(d.TotalBytes)
	if r > 1 {
		return 1
	}
	return r
}

// SearchResults aggregates instant inline search results across media, recents, source files, and plugins.
type SearchResults struct {
	Media        []MediaCard
	Recents      []model.HistoryEntry
	Files        []BrowserEntry
	PluginGroups []PluginSearchGroup
}

// Total returns the total number of matched entries across all search groups.
func (r SearchResults) Total() int {
	total := len(r.Media) + len(r.Recents) + len(r.Files)
	for _, g := range r.PluginGroups {
		total += len(g.Items)
	}
	return total
}

// ScraperStatusView reports whether a movie/TV metadata scraper is configured
// and how many movie/series items are still waiting for metadata scraping.
type ScraperStatusView struct {
	HasMovieSeriesScraper bool
	PendingMovieSeries    int
}

// HistoryMetadata holds library metadata resolved for a playback history entry.
type HistoryMetadata struct {
	MediaID          string
	EpisodeID        string
	Title            string
	Subtitle         string
	SeasonNum        int
	EpisodeNum       int
	EpisodeCode      string
	PosterKey        string
	BackdropKey      string
	EpisodeStillKey  string
	SourceID         string
	SourceName       string
	SourceKind       SourceKind
	PlayURL          string
	HideFromContinue bool
}

// HistoryMetadataProvider is an optional interface implemented by LibraryProvider
// to enrich playback history entries with library metadata.
type HistoryMetadataProvider interface {
	ResolveHistoryMetadata(urls []string) map[string]HistoryMetadata
}

// ActivePlaybackProvider is an optional interface implemented by LibraryProvider
// to expose active local and cloud-synced playback sessions.
type ActivePlaybackProvider interface {
	ActivePlaybacks() []ActivePlaybackSession
}

// LibraryProvider supplies poster wall media items, continue watching, details, and mutations.
type LibraryProvider interface {
	ContinueWatching() []ContinueItem
	RecentlyAdded(limit int) []MediaCard
	ListMedia(kind MediaKind, favoritesOnly bool) []MediaCard
	GetDetail(id string) (*MediaDetail, bool)
	ToggleFavorite(id string) (bool, error)
	MarkWatched(mediaID, episodeID string, watched bool) error
	RemoveContinue(id string) error
	Rematch(id, query string) error
	SearchRematch(ctx context.Context, mediaID, query string) ([]RematchCandidate, error)
	ApplyRematch(ctx context.Context, mediaID, providerID, externalID string, lock bool) error
	ScrapeProgress() (ScanProgressView, bool)
	ScraperStatus() ScraperStatusView
	SetScrapeLocked(id string, locked bool) error
	Search(query string) []MediaCard
	Subscribe(fn func()) func()
}

// PlexDiscoveredServer represents a Plex server returned after OAuth PIN authorization.
type PlexDiscoveredServer struct {
	Name, URL, Token string
	Owned            bool
}

// MediaServerAuthProvider supplies optional interactive authentication flows
// for Jellyfin / Emby username+password sign-in and Plex OAuth PIN linking.
type MediaServerAuthProvider interface {
	AuthenticateJellyfin(ctx context.Context, kind SourceKind, serverURL, username, password string) (userID, token string, err error)
	StartPlexPIN(ctx context.Context) (pinID int64, code, authURL string, err error)
	PollPlexPIN(ctx context.Context, pinID int64) (token string, servers []PlexDiscoveredServer, ready bool, err error)
}

// SourceBrowserProvider supplies configured sources, directory browsing, and CRUD operations.
type SourceBrowserProvider interface {
	ListSources() []SourceItem
	ListDir(ctx context.Context, sourceID, dirPath string) ([]BrowserEntry, error)
	AddSource(cfg SourceConfig) (SourceItem, error)
	UpdateSource(id string, cfg SourceConfig) (SourceItem, error)
	RemoveSource(id string) error
	RescanSource(id string) error
	SearchFiles(query string) []BrowserEntry
	Subscribe(fn func()) func()
}

// Sources with live search can supply indexed files immediately. The second
// call runs in the background and returns only additional, deduplicated hits.
type splitFileSearcher interface {
	SearchLocalFiles(query string) []BrowserEntry
	SearchPluginFiles(ctx context.Context, query string, local []BrowserEntry) []BrowserEntry
}

// MediaDownloadProvider validates an exact playback route off the UI thread.
type MediaDownloadProvider interface {
	CanDownload(ctx context.Context, playURL, sourceID, remotePath string) bool
	EnqueueMedia(ctx context.Context, playURL, sourceID, remotePath, title string) error
}

// DownloadProvider supplies offline download task listing and controls.
type DownloadProvider interface {
	ListTasks() []DownloadTaskView
	ActiveCount() int
	Enqueue(sourceID, remotePath, title string) error
	Pause(id string) error
	Resume(id string) error
	Cancel(id string) error
	Delete(id string) error
	Subscribe(fn func()) func()
}

// QuickVideoFormats are the individual choices offered on macOS and the
// common defaults we check before showing the Home prompt.
var QuickVideoFormats = []string{"mp4", "mkv", "mov"}

// DefaultPlayerProvider checks and registers BeePlayer as the OS default video player.
type DefaultPlayerProvider interface {
	DefaultVideoFormats() (active []string, total int)
	OpenDefaultAppsSettings() error
	// An empty extension requests the platform's general video setup.
	SetAsDefaultVideoPlayer(ext string) error
}

// WelcomeActions binds window-level player and OS actions for WelcomeWindow.
type WelcomeActions struct {
	OpenFileDialog      func(inNewWindow bool)
	OpenURLWindow       func(inNewWindow bool)
	OpenSettingsWindow  func(pageID string)
	OpenAboutWindow     func()
	OnCheckForUpdates   func()
	OpenExternalURL     func(rawURL string)
	OpenCatalogExternal func(context.Context, ExternalCatalogRef) error
	PlayFiles           func(paths []string)
	PlayURL             func(rawURL string)
	RevealFile          func(path string)
	ChooseFolder        func() (string, bool)
}

type DetailSection struct {
	ID, Title string
	PluginID  string
	SurfaceID string
	Mode      string
	Entry     string
	LoadHTML  func(context.Context) ([]byte, error)
}

// WelcomeDeps bundles all optional and required dependencies for WelcomeWindow.
type WelcomeDeps struct {
	AgentApprovals *AgentApprovals
	EnsureAgent    func() (*agent.Service, error)
	Config         *config.Store
	History        *config.HistoryStore
	FFmpeg         *ffmpeg.Controller
	ThumbCache     *ffmpeg.ThumbnailCache

	Library       LibraryProvider
	Sources       SourceBrowserProvider
	Downloads     DownloadProvider
	MediaAuth     MediaServerAuthProvider
	DefaultPlayer DefaultPlayerProvider
	Settings      SettingsHost

	DetailSections func(*MediaDetail) []DetailSection
	Actions        WelcomeActions
	AppActions     beeui.AppActions
	Version        string

	// Optional hooks for loading local history video frames or library poster/backdrop artwork.
	PosterLoader      func(ctx context.Context, entry model.HistoryEntry) (model.Thumbnail, bool)
	ArtworkLoader     func(ctx context.Context, key string) (*ui.Bitmap, bool)
	HeroArtworkLoader func(ctx context.Context, key string) (*ui.Bitmap, bool)
	// Only local cache reads belong here. Slow sources use the loaders above.
	CachedArtworkLoader func(ctx context.Context, key string, original bool) (*ui.Bitmap, bool)

	// Optional v0.4 Plugin Platform UI integrations.
	PluginSlots              *pluginui.SlotRegistry
	PluginSDUI               *pluginui.SDUISurfaceStore
	PluginSurfaces           *pluginui.SurfacePool
	PluginThemes             *pluginui.ThemeManager
	MountPluginWebView       func(pluginID, surfaceID, entry string) *pluginui.WebViewSurfaceHost
	PluginSearchProviders    func(query string) []PluginSearchGroup
	PluginSearchProvidersCtx func(ctx context.Context, query string) []PluginSearchGroup
	PluginSourceSchemas      func() []PluginSourceSchema
	PrepareExistingSource    func(context.Context, string) error
	BuiltinSourceKinds       func() []SourceKind
	StoreSourceKinds         func() []SourceKind
	SourcePluginIcon         func(SourceKind, string) image.Image
	OnPluginAction           func(pluginui.ActionEvent)
	OnPluginRouteActivate    func(route string)
}
