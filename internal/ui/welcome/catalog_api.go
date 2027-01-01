package welcome

import (
	"context"

	"github.com/nexmoe/BeePlayer/internal/vfs"
)

// CatalogLibrary is the optional, asynchronous side of LibraryProvider.
// CatalogSources reads an immutable snapshot. The other methods run off the UI thread.
type CatalogLibrary interface {
	CatalogSources() []CatalogSource
	CatalogPage(ctx context.Context, sourceID string, req vfs.CatalogQueryRequest, refresh bool) (CatalogPage, error)
	CatalogDetail(ctx context.Context, id, cursor, anchorPath string, refresh bool) (CatalogDetailPage, error)
}

type CatalogSource struct {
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
	NextCursor, UnavailableReason string
}
