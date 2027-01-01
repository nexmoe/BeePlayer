package vfs

import (
	"context"
	"errors"
)

var ErrCatalogNetwork = errors.New("catalog connection failed")

// CatalogProvider is optional. A disabled or legacy binding reports false even
// though its Go adapter still implements this interface.
type CatalogProvider interface {
	CatalogCapabilities() (CatalogCapabilities, bool)
	QueryCatalog(context.Context, CatalogQueryRequest) (CatalogPage, error)
	SearchCatalog(context.Context, CatalogSearchRequest) (CatalogPage, error)
	GetCatalogDetail(context.Context, CatalogDetailRequest) (CatalogDetail, error)
}

type CatalogCapabilities struct {
	Provider       string
	Schema         PluginLibrarySchema
	Browse, Search bool
	Revision       uint64
}

type CatalogSchema struct {
	HomeOnly   bool          `json:"homeOnly,omitempty"`
	Version    int           `json:"version"`
	Categories []string      `json:"categories"`
	Sorts      []CatalogSort `json:"sorts,omitempty"`
}

// Migrations only read a public option from the current source. A retired
// scan is a reversible presentation change and never a request to delete data.
type LibraryMigrations struct {
	Field       string            `json:"field"`
	Values      map[string]string `json:"values"`
	RetiredScan []string          `json:"retiredScan,omitempty"`
}

func (s PluginLibrarySchema) MigrationNotice(fields map[string]string) string {
	if s.Migrations == nil {
		return ""
	}
	return s.Migrations.Values[fields[s.Migrations.Field]]
}

type CatalogSort struct {
	ID    string `json:"id"`
	Label string `json:"label,omitempty"`
}

type LibraryLayout struct {
	Preset string                       `json:"preset"`
	Slots  map[string][]LibraryMutation `json:"slots,omitempty"`
}
type LibraryMutation struct {
	ID               string               `json:"id"`
	Kind             string               `json:"kind"`
	Label            string               `json:"label,omitempty"`
	Category         string               `json:"category,omitempty"`
	SharedKey        string               `json:"sharedKey,omitempty"`
	Presentation     string               `json:"presentation,omitempty"` // Home inserts default to a poster shelf.
	Settings         *HomeSectionSettings `json:"settings,omitempty"`
	Field            string               `json:"field,omitempty"`
	Control          string               `json:"control,omitempty"`
	Tabs             []string             `json:"tabs,omitempty"`
	Placement        LibraryPlacement     `json:"placement,omitempty"`
	TargetAnchor     string               `json:"targetAnchor,omitempty"`
	OverflowPriority int                  `json:"overflowPriority,omitempty"`
	Surface          *LibrarySurface      `json:"surface,omitempty"`
}

// HomeSectionSettings names preferences in the contributing plugin's settingsSchema.
type HomeSectionSettings struct {
	Visible      string `json:"visible,omitempty"`
	Presentation string `json:"presentation,omitempty"`
	Order        string `json:"order,omitempty"`
}

type LibraryPlacement struct {
	Position string `json:"position,omitempty"`
	Anchor   string `json:"anchor,omitempty"`
	Priority int    `json:"priority,omitempty"`
	Group    string `json:"group,omitempty"`
}
type LibrarySurface struct {
	Mode  string `json:"mode"`
	Entry string `json:"entry"`
}

type CatalogQueryRequest struct {
	Language        string              `json:"language,omitempty"`
	Category        string              `json:"category"`
	Query           string              `json:"query,omitempty"`
	SourceItemsOnly bool                `json:"sourceItemsOnly,omitempty"`
	Genre           string              `json:"genre,omitempty"`
	Region          string              `json:"region,omitempty"`
	Year            int                 `json:"year,omitempty"`
	Sort            string              `json:"sort,omitempty"`
	Filters         map[string][]string `json:"filters,omitempty"`
	Cursor          string              `json:"cursor,omitempty"`
	Limit           int                 `json:"limit"`
}
type CatalogSearchRequest = CatalogQueryRequest

type CatalogCard struct {
	PluginMetadata
	ID          string              `json:"id"`
	MediaKind   string              `json:"mediaKind"`
	ExternalIDs map[string]string   `json:"externalIds,omitempty"`
	Categories  []string            `json:"categories,omitempty"`
	Filters     map[string][]string `json:"filters,omitempty"`
	Subtitle    string              `json:"subtitle,omitempty"`
	Live        bool                `json:"live,omitempty"`
}
type CatalogFacets struct {
	Genres  []string            `json:"genres,omitempty"`
	Regions []string            `json:"regions,omitempty"`
	Years   []int               `json:"years,omitempty"`
	Filters map[string][]string `json:"filters,omitempty"`
}
type CatalogPage struct {
	Items      []CatalogCard `json:"items"`
	NextCursor string        `json:"nextCursor,omitempty"`
	Facets     CatalogFacets `json:"facets,omitempty"`
}
type CatalogDetailRequest struct {
	Language   string `json:"language,omitempty"`
	ID         string `json:"id"`
	Season     int    `json:"season,omitempty"`
	Cursor     string `json:"cursor,omitempty"`
	Limit      int    `json:"limit"`
	AnchorPath string `json:"anchorPath,omitempty"`
}

// CatalogSpecial describes an aired special without a playable route.
// Keep these announcements separate from catalog episodes and playlists.
type CatalogSpecial struct {
	Name    string `json:"name"`
	AirDate string `json:"airDate"`
}

type CatalogSeason struct {
	// Host-owned provenance for assembled seasons. Ignored on live plugin responses.
	ListingIDs          []string         `json:"listingIds,omitempty"`
	CombinedParts       bool             `json:"combinedParts,omitempty"`
	UnavailableSpecials []CatalogSpecial `json:"unavailableSpecials,omitempty"`
	PluginMetadata
	Number       int               `json:"number"`
	Title        string            `json:"title,omitempty"`
	DisplayTitle string            `json:"displayTitle,omitempty"`
	EpisodeCount int               `json:"episodeCount,omitempty"`
	ExternalIDs  map[string]string `json:"externalIds,omitempty"`
	Loaded       bool              `json:"loaded,omitempty"`
}
type CatalogEpisode struct {
	AirDate    string   `json:"airDate,omitempty"`
	Special    bool     `json:"special,omitempty"`
	Path       string   `json:"path"`
	Name       string   `json:"name"`
	Season     int      `json:"season,omitempty"`
	Episode    int      `json:"episode,omitempty"`
	ArtworkURL string   `json:"artworkUrl,omitempty"`
	Sources    []string `json:"sources,omitempty"`
}
type CatalogDetail struct {
	Card              CatalogCard      `json:"card"`
	Seasons           []CatalogSeason  `json:"seasons,omitempty"`
	DefaultSeason     int              `json:"defaultSeason,omitempty"`
	Episodes          []CatalogEpisode `json:"episodes"`
	NextCursor        string           `json:"nextCursor,omitempty"`
	UnavailableReason string           `json:"unavailableReason,omitempty"`
}
