package welcome

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/ffmpeg"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/pluginui"
	beeui "github.com/nexmoe/BeePlayer/internal/ui"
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
	NavDownloads    = "downloads"
	NavSourcePrefix = "source:"
	NavPluginPrefix = "plugin:"
)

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

func welcomeText(en, zhHans string) string {
	if strings.HasPrefix(strings.ToLower(i18n.Locale()), "zh") && zhHans != "" {
		return zhHans
	}
	return en
}

// SourceKind classifies a configured media or file source.
type SourceKind string

const (
	SourceLocal    SourceKind = "local"
	SourceS3       SourceKind = "s3" // Cloudflare R2 / AWS S3 / MinIO / S3-compatible
	SourceSMB      SourceKind = "smb"
	SourceWebDAV   SourceKind = "webdav"
	SourceNFS      SourceKind = "nfs"
	SourceSFTP     SourceKind = "sftp"
	SourceFTP      SourceKind = "ftp"
	SourceJellyfin SourceKind = "jellyfin"
	SourceEmby     SourceKind = "emby"
	SourcePlex     SourceKind = "plex"
	SourcePlugin   SourceKind = "plugin"
)

// AllConfigurableSourceKinds lists all source kinds supported by the Add/Edit Source sheet.
var AllConfigurableSourceKinds = []SourceKind{
	SourceLocal,
	SourceS3,
	SourceSMB,
	SourceWebDAV,
	SourceNFS,
	SourceSFTP,
	SourceFTP,
	SourceJellyfin,
	SourceEmby,
	SourcePlex,
}

// SourceStatus describes the live availability of a source.
type SourceStatus string

const (
	SourceOnline   SourceStatus = "online"
	SourceOffline  SourceStatus = "offline"
	SourceScanning SourceStatus = "scanning"
	SourceError    SourceStatus = "error"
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
)

// LibrarySort determines ordering on the poster wall grid.
type LibrarySort string

const (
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

// DownloadsFilter filters the Offline Downloads view.
type DownloadsFilter string

const (
	DownloadsFilterAll     DownloadsFilter = "all"
	DownloadsFilterOffline DownloadsFilter = "offline"
	DownloadsFilterActive  DownloadsFilter = "active"
)

// RecentsFilter filters the Recents & History page.
type RecentsFilter string

const (
	RecentsAll     RecentsFilter = "all"
	RecentsLocal   RecentsFilter = "local"
	RecentsNetwork RecentsFilter = "network"
)

// ContinueItem represents a unified Continue Watching / Next Up 16:9 card
// across local unfinished files, network streams, and library movies/episodes.
type ContinueItem struct {
	ID           string
	MediaID      string
	EpisodeID    string
	Title        string
	Subtitle     string
	URL          string
	SourceID     string
	SourceName   string
	SourceKind   SourceKind
	SourceBadge  string
	PosterKey    string
	BackdropKey  string
	Position     time.Duration
	Duration     time.Duration
	Remaining    time.Duration
	LastPlayedAt time.Time
	IsLocal      bool
	IsNetwork    bool
	IsOffline    bool
	IsNextUp     bool
	EpisodeCode  string
	Tags         []string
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

// MediaCard represents one media library card (2:3 movie/series poster or 16:9 web video).
type MediaCard struct {
	ID             string
	Kind           MediaKind // MediaMovie, MediaSeries, or MediaVideo
	Title          string
	OriginalTitle  string
	Creator        string
	Platform       string // e.g. "youtube", "bilibili", "xiaoyuzhou", "web"
	SourceURL      string
	Duration       time.Duration
	Year           int
	Rating         float64
	PosterKey      string
	BackdropKey    string
	SourceID       string
	SourceName     string
	Tags           []string // e.g. "4K", "DV", "HDR10+", "HDR"
	Unwatched      bool
	UnwatchedCount int
	Favorite       bool
	AddedAt        time.Time
	PlayURL        string
	IsOffline      bool
	IsDownloading  bool
	OfflineCount   int
	EpisodeCount   int
	OfflineBytes   int64
}

// MediaVersion represents one playable file version of a movie or episode.
type MediaVersion struct {
	ID          string
	Label       string
	Path        string
	SourceID    string
	Size        int64
	VideoCodec  string
	AudioCodec  string
	Resolution  string
	HDRFormat   string
	IsLocalCopy bool
	PlayURL     string
}

// Episode represents a single TV show episode in a season list.
type Episode struct {
	ID         string
	SeasonNum  int
	EpisodeNum int
	Title      string
	Overview   string
	StillKey   string
	Runtime    time.Duration
	Progress   time.Duration
	Watched    bool
	AirDate    string
	PlayURL    string
	SourceID      string
	RemotePath    string
	IsOffline     bool
	IsDownloading bool
}

// Season groups episodes for a TV series.
type Season struct {
	Number   int
	Title    string
	Episodes []Episode
}

// MediaDetail holds the full detail view model for a movie or TV series.
type MediaDetail struct {
	MediaCard
	Overview     string
	Genres       []string
	Directors    []string
	Cast         []string
	Runtime      time.Duration
	Position     time.Duration
	CodecSummary string
	Resolution   string
	HDRFormat    string
	AudioFormat  string
	Versions     []MediaVersion
	Seasons      []Season
	Stills       []string
	ScrapeLocked  bool
	ExternalIDs   map[string]string
	IsOffline     bool
	IsDownloading bool
	OfflineTaskID string
	RemotePath    string
}

// SourceConfig holds editable configuration fields for adding or updating a source.
// Secret fields are passed through to the SourceBrowserProvider for secure storage.
type SourceConfig struct {
	Name string `json:"name,omitempty"`
	Kind SourceKind

	// Local folder
	LocalPath string `json:"localPath,omitempty"`

	// Cloudflare R2 / AWS S3 / MinIO
	Endpoint        string `json:"endpoint,omitempty"`
	Region          string // defaults to "auto" for Cloudflare R2 / S3 `json:"region,omitempty"`
	Bucket          string `json:"bucket,omitempty"`
	Prefix          string `json:"prefix,omitempty"`
	ForcePathStyle  bool   `json:"forcePathStyle,omitempty"`
	AccessKeyID     string `json:",omitempty"`
	SecretAccessKey string `json:",omitempty"`
	SessionToken    string `json:",omitempty"`
	PublicBaseURL   string `json:"publicBaseURL,omitempty"`

	// SMB / NFS / SFTP / FTP
	Host           string `json:"host,omitempty"`
	Port           string `json:"port,omitempty"`
	Share          string `json:"share,omitempty"`
	ExportPath     string `json:"root,omitempty"`
	Username       string `json:",omitempty"`
	Password       string `json:",omitempty"`
	PrivateKeyPath string `json:",omitempty"`
	KnownHostsPath string `json:"knownHostsPath,omitempty"`
	Passphrase     string `json:",omitempty"`
	Guest          bool   `json:"guest,omitempty"`
	UseTLS         bool   `json:"useTLS,omitempty"`

	// WebDAV / Jellyfin / Emby / Plex
	URL    string `json:"url,omitempty"`
	APIKey string `json:",omitempty"`
	Token  string `json:",omitempty"`
	UserID string `json:"userID,omitempty"`

	// Plugin source
	PluginID     string            `json:"pluginId,omitempty"`
	PluginFields map[string]string `json:"pluginFields,omitempty"`
}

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
	Key         string
	Label       string
	Type        string // "text" | "input" | "secret" | "select" | "toggle" | "number" | "path"
	Placeholder string
	Default     string
	Required    bool
	Options     []string
	Choices     []PluginSourceFieldOption
}

// PluginSourceSchema describes a custom source protocol contributed by a plugin.
type PluginSourceSchema struct {
	PluginID string
	Label    string
	Icon     string
	Fields   []PluginSourceField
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
	ScanProgress *ScanProgressView
	Config       SourceConfig
}

// BrowserEntry represents a file or directory inside a source directory listing.
type BrowserEntry struct {
	SourceID  string
	Path      string
	Name      string
	IsDir     bool
	Size      int64
	ModTime   time.Time
	MediaKind     MediaKind
	PlayURL       string
	IsOffline     bool
	IsDownloading bool
}

// DownloadTaskView represents one offline download task in the Downloads view.
type DownloadTaskView struct {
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

// WelcomeActions binds window-level player and OS actions for WelcomeWindow.
type WelcomeActions struct {
	OpenFileDialog     func(inNewWindow bool)
	OpenURLWindow      func(inNewWindow bool)
	OpenSettingsWindow func(pageID string)
	OpenExternalURL    func(rawURL string)
	PlayFiles          func(paths []string)
	PlayURL            func(rawURL string)
	RevealFile         func(path string)
	ChooseFolder       func() (string, bool)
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
	Config     *config.Store
	History    *config.HistoryStore
	FFmpeg     *ffmpeg.Controller
	ThumbCache *ffmpeg.ThumbnailCache

	Library   LibraryProvider
	Sources   SourceBrowserProvider
	Downloads DownloadProvider
	MediaAuth MediaServerAuthProvider

	DetailSections func(*MediaDetail) []DetailSection
	Actions        WelcomeActions
	AppActions     beeui.AppActions
	Version        string

	// Optional hooks for loading local history video frames or library poster/backdrop artwork.
	PosterLoader  func(ctx context.Context, entry model.HistoryEntry) (model.Thumbnail, bool)
	ArtworkLoader func(ctx context.Context, key string) (*ui.Bitmap, bool)

	// Optional v0.4 Plugin Platform UI integrations.
	PluginSlots           *pluginui.SlotRegistry
	PluginSDUI            *pluginui.SDUISurfaceStore
	PluginSurfaces        *pluginui.SurfacePool
	PluginThemes          *pluginui.ThemeManager
	MountPluginWebView    func(pluginID, surfaceID, entry string) *pluginui.WebViewSurfaceHost
	PluginSearchProviders func(query string) []PluginSearchGroup
	PluginSourceSchemas   func() []PluginSourceSchema
	OnPluginAction        func(pluginui.ActionEvent)
	OnPluginRouteActivate func(route string)
}
