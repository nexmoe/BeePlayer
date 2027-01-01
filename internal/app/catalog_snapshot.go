package app

import (
	"context"
	"net/url"
	"slices"
	"strings"

	"github.com/nexmoe/BeePlayer/internal/library"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/ui/welcome"
	"github.com/nexmoe/BeePlayer/internal/vfs"
)

// catalogSnapshotKey is only used by background requests. Runtime revision
// numbers are process-local, so verify both the installed provider version
// and the persistent subscription revision on disk.
func (b welcomeLibrary) catalogSnapshotKey(ctx context.Context, view catalogView) (key library.CatalogDetailKey) {
	if b.app.LibraryDB == nil || b.app.Plugins == nil || view.record.Card.Live {
		return key
	}
	owner, _, _ := strings.Cut(view.source.Provider, "/")
	owner, _ = url.PathUnescape(owner)
	p := b.app.Plugins.Plugin(owner)
	if p == nil || !p.Available() {
		return key
	}
	providerKey := view.source.Provider + "@" + p.Manifest.Version
	if p.Development {
		// Scope development checkouts separately so local snapshots survive
		// restarts without ever crossing into sync or released plugin caches.
		providerKey = view.source.Provider + "@dev:" + p.Manifest.Version
	}
	key, _ = b.app.LibraryDB.CatalogKey(ctx, view.source.ID, providerKey, view.record.Card.ID, b.app.scrapeLanguage())
	return key
}

func (v catalogView) covers(season int, anchor string) bool {
	if season == 0 && anchor == "" {
		season = v.defaultSeason
	}
	return v.opened && !v.anchored && !v.record.Card.Live && v.nextCursor == "" &&
		slices.ContainsFunc(v.episodes, func(ep vfs.CatalogEpisode) bool {
			return (season == 0 || ep.Season == season) && (anchor == "" || ep.Path == anchor) &&
				(v.completeSeasons == nil || v.completeSeasons[ep.Season]) && v.seasonCursors[ep.Season] == "" && v.seasonReasons[ep.Season] == ""
		})
}

// CachedCatalogDetail restores a complete season before starting network
// requests. The caller's anchor must be present, not just the same title.
func (b welcomeLibrary) CachedCatalogDetail(ctx context.Context, id string, season int, anchor string) (welcome.CatalogDetailPage, bool) {
	var empty welcome.CatalogDetailPage
	ctx, done, err := b.app.mediaContext(ctx)
	if err != nil {
		return empty, false
	}
	defer done()
	view, ok := b.catalogView(id)
	if !ok || view.record.Card.Live {
		return empty, false
	}
	return b.cachedCatalogView(ctx, id, season, anchor, view)
}

func (b welcomeLibrary) cachedCatalogView(ctx context.Context, id string, season int, anchor string, view catalogView) (welcome.CatalogDetailPage, bool) {
	var empty welcome.CatalogDetailPage
	cp, src, ok := b.app.activeCatalog(view.record.SourceID)
	if !ok || view.source != sourceVersion(src) {
		return empty, false
	}
	if season == 0 && anchor != "" && view.record.Card.MediaKind == "series" {
		season = b.catalogEpisodeIdentity(b.catalogDetailIndex(ctx), id, src.ID, anchor).number.season
	}
	if view.covers(season, anchor) {
		idx := b.catalogDetailIndex(ctx)
		matches := idx.matchingDetailItems(catalogDetailIdentity(view), id, src.ID)
		metadata := idx.libraryDetailMetadata(matches, view.record.Card.MediaKind == "series")
		// Eviction of the in-memory projection must not re-run a scrape.
		// This path can also observe an edit imported from another device.
		if w := idx.fullWork(id); w != nil {
			if view.enriched == nil || w.UpdatedAt.After(view.enriched.work.UpdatedAt) {
				b.publishCatalogWork(id, view, *w, false)
			}
		} else if view.enriched == nil {
			b.restoreCatalogWork(ctx, id, view)
		}
		if season == 0 {
			season = view.defaultSeason
		}
		if season == 0 && len(view.episodes) > 0 {
			season = view.episodes[0].Season
		}
		cache := &b.app.media.catalog
		cache.mu.Lock()
		if _, now, active := b.app.activeCatalog(src.ID); !active || sourceVersion(now) != view.source || ctx.Err() != nil || view.language != b.app.scrapeLanguage() {
			cache.mu.Unlock()
			return empty, false
		}
		view.enriched = cache.enrichmentLocked(view.source, id, b.app.scrapeLanguage())
		work := cache.prepareEnrichmentLocked(b.app, id, view, season, metadata, false)
		cache.mu.Unlock()
		if work != nil {
			b.app.mediaBackground(work)
		}
		d := idx.onlineDetail(src, view, matches, metadata)
		d.CatalogCached = true
		d.CatalogStale = view.staleSeasons[season] || view.staleSeasons[0]
		d.ScrapeState = b.DetailScrapeState(&d, season)
		return welcome.CatalogDetailPage{Detail: d, DefaultSeason: view.defaultSeason}, true
	}
	provider, ok := cp.(*vfs.PluginSource)
	if !ok {
		return empty, false
	}
	key := b.catalogSnapshotKey(ctx, view)
	if key.SourceID == "" {
		return empty, false
	}
	key.Season = season
	d, stale, ok := b.app.LibraryDB.StoredCatalogDetail(ctx, key)
	if !ok || d.Card.MediaKind != view.record.Card.MediaKind {
		return empty, false
	}
	d, err := provider.ValidateCachedDetail(key.ItemID, d)
	if err != nil {
		return empty, false
	}
	if season == 0 && anchor == "" && len(d.Seasons) > 0 {
		season = d.DefaultSeason
	}
	if !slices.ContainsFunc(d.Episodes, func(ep vfs.CatalogEpisode) bool {
		return (anchor == "" || ep.Path == anchor) && (season == 0 || ep.Season == season)
	}) {
		return empty, false
	}
	if season == 0 && len(d.Seasons) > 0 {
		season = d.Episodes[0].Season
	}
	result, err := b.applyCatalogDetail(ctx, id, view, src, d, catalogLoad{season: season, enrich: true, restored: true, stale: stale, key: key})
	return result, err == nil
}

func (b welcomeLibrary) saveCatalogSeason(ctx context.Context, key library.CatalogDetailKey, v catalogView, season int) {
	if key.SourceID == "" || !v.covers(season, "") {
		return
	}
	episodes := v.episodes
	if len(v.seasons) > 0 {
		key.Season = season
		episodes = slices.DeleteFunc(slices.Clone(episodes), func(ep vfs.CatalogEpisode) bool { return ep.Season != season })
	}
	err := b.app.LibraryDB.SaveCatalogDetail(ctx, key, vfs.CatalogDetail{
		Card: v.record.Card, Seasons: v.seasons, DefaultSeason: v.defaultSeason, Episodes: episodes,
	})
	if err == nil {
		b.app.workChanged()
	} else if ctx.Err() == nil {
		mediaWarning("save catalog detail", err)
	}
}

// A joined season can replace a season-wide path with a part-local path.
// The reverse also happens: an old part-local E2 can still exist as E14.
// Never reassign a surviving path or guess from a generic episode number.
func (v catalogView) joinedEpisodePath(play library.CatalogPlayback) string {
	old := play.Episode
	if old.Season <= 0 || old.Episode <= 0 || old.Special || old.Path == "" ||
		play.Record.SourceID != v.record.SourceID || play.Record.Card.ID != v.record.Card.ID ||
		!slices.ContainsFunc(v.seasons, func(s vfs.CatalogSeason) bool { return s.Number == old.Season && s.CombinedParts }) ||
		!v.covers(old.Season, "") {
		return ""
	}
	title := model.NormalizeWorkTitle(old.Name)
	if label := parseCatalogEpisodeLabel(title); title == "" || label.generic || label.special {
		return ""
	}
	var path string
	for _, ep := range v.episodes {
		if ep.Path == old.Path {
			return ""
		}
		if ep.Season == old.Season && ep.Episode == old.Episode && !ep.Special {
			if path != "" || model.NormalizeWorkTitle(ep.Name) != title {
				return ""
			}
			path = ep.Path
		}
	}
	return path
}

func (b welcomeLibrary) recoverJoinedEpisode(ctx context.Context, id string, original catalogView, saved personalMedia) (welcome.CatalogDetailPage, string) {
	var empty welcome.CatalogDetailPage
	if saved.play == nil || saved.itemID != id {
		return empty, ""
	}
	season := saved.number.season
	v := original
	if !v.covers(season, "") {
		var ok bool
		if v, ok = b.storedSeason(ctx, original, season); !ok {
			return empty, ""
		}
	}
	if path := v.joinedEpisodePath(*saved.play); path != "" {
		if page, ok := b.cachedCatalogView(ctx, id, season, path, original); ok {
			return page, path
		}
	}
	return empty, ""
}

// CachedCatalogRecovery is only called for unpinned initial loads. Recheck
// source revisions, edition and episode before adopting a previous fallback.
func (b welcomeLibrary) CachedCatalogRecovery(ctx context.Context, id string, season int, anchor string) (welcome.CatalogDetailPage, string) {
	var empty welcome.CatalogDetailPage
	ctx, done, err := b.app.mediaContext(ctx)
	if err != nil {
		return empty, ""
	}
	defer done()
	original, ok := b.catalogView(id)
	if !ok || original.record.Card.Live || original.covers(season, anchor) {
		return empty, ""
	}
	key := b.catalogSnapshotKey(ctx, original)
	if key.SourceID == "" {
		return empty, ""
	}
	var saved personalMedia
	if anchor != "" && original.record.Card.MediaKind == "series" {
		saved = b.catalogEpisodeIdentity(b.catalogDetailIndex(ctx), id, key.SourceID, anchor)
		if !saved.shareEpisode() {
			return empty, ""
		}
		season = saved.number.season
		if page, path := b.recoverJoinedEpisode(ctx, id, original, saved); path != "" {
			return page, path
		}
	}
	key.Season = season
	source, item := b.app.LibraryDB.CatalogRecovery(ctx, key)
	if source == "" || !vfs.ValidCatalogID(item) {
		return empty, ""
	}
	_, src, active := b.app.activeCatalog(source)
	if !active {
		return empty, ""
	}
	target := library.CatalogItemID(source, item)
	view, ok := b.catalogView(target)
	if !ok {
		view = catalogView{source: sourceVersion(src), record: library.CatalogRecord{SourceID: source,
			Card: vfs.CatalogCard{ID: item, MediaKind: original.record.Card.MediaKind}}}
	}
	page, hit := b.cachedCatalogView(ctx, target, season, "", view)
	if !hit {
		return empty, ""
	}
	loaded, ok := b.catalogView(target)
	if !ok || !samePersonalWork(catalogDetailIdentity(original), catalogDetailIdentity(loaded)) {
		return empty, ""
	}
	path, ok := catalogRecoveryPath(page, loaded, season, saved)
	if !ok {
		return empty, ""
	}
	return page, path
}

// Read a complete validated route without changing a page cursor, starting a
// scraper, or assuming a site list from another device is still available.
func (b welcomeLibrary) storedSeason(ctx context.Context, v catalogView, season int) (catalogView, bool) {
	cp, src, ok := b.app.activeCatalog(v.record.SourceID)
	provider, supported := cp.(*vfs.PluginSource)
	if !ok || !supported || sourceVersion(src) != v.source {
		return catalogView{}, false
	}
	key := b.catalogSnapshotKey(ctx, v)
	if key.SourceID == "" {
		return catalogView{}, false
	}
	key.Season = season
	d, stale, ok := b.app.LibraryDB.StoredCatalogDetail(ctx, key)
	if !ok || d.Card.MediaKind != v.record.Card.MediaKind {
		return catalogView{}, false
	}
	d, err := provider.ValidateCachedDetail(key.ItemID, d)
	if err != nil {
		return catalogView{}, false
	}
	return catalogView{source: v.source, record: library.CatalogRecord{SourceID: src.ID, Card: d.Card}, episodes: d.Episodes,
		seasons: d.Seasons, defaultSeason: d.DefaultSeason, opened: true, language: key.Language, staleSeasons: map[int]bool{season: stale}}, true
}
