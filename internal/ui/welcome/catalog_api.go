package welcome

import (
	"context"

	"github.com/nexmoe/BeePlayer/internal/vfs"
)

type catalogRevalidationKey struct{}

// WithCatalogRevalidation marks an automatic refresh of an expired snapshot.
// The provider can reuse metadata and throttle retries independently of a
// user-initiated refresh, while both bypass the cached episode list.
func WithCatalogRevalidation(ctx context.Context) context.Context {
	return context.WithValue(ctx, catalogRevalidationKey{}, true)
}

func IsCatalogRevalidation(ctx context.Context) bool {
	revalidate, _ := ctx.Value(catalogRevalidationKey{}).(bool)
	return revalidate
}

// CatalogLibrary is the optional, asynchronous side of LibraryProvider.
// CatalogSources reads an immutable snapshot. The other methods run off the UI thread.
type CatalogLibrary interface {
	CatalogSources() []CatalogSource
	CatalogPage(ctx context.Context, sourceID string, req vfs.CatalogQueryRequest, refresh bool) (CatalogPage, error)
	CatalogDetail(ctx context.Context, id, cursor, anchorPath string, refresh bool) (CatalogDetailPage, error)
}

// CatalogSeasonLibrary is an optional extension of CatalogLibrary supporting
// on-demand loading of individual seasons for multi-season catalog series.
type CatalogSeasonLibrary interface {
	CatalogDetailSeason(ctx context.Context, id string, season int, cursor, anchorPath string, refresh bool) (CatalogDetailPage, error)
}

type catalogRecoveryLibrary interface {
	RecoverCatalogDetail(ctx context.Context, id string, season int, anchor string, load func(context.Context, string, int) (CatalogDetailPage, error)) (CatalogDetailPage, string)
}

type CatalogSource struct {
	ExternalOnly       bool
	ExternalName       string
	ID, Name, Provider string
	Schema             vfs.PluginLibrarySchema
	Browse, Search     bool
	Revision           uint64
}
type CatalogPage struct {
	Items      []MediaCard
	NextCursor string
	Facets     vfs.CatalogFacets
}
type CatalogDetailPage struct {
	Detail                        MediaDetail
	DefaultSeason                 int
	NextCursor, UnavailableReason string
}
