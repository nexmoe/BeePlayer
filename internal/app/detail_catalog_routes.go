package app

import (
	"cmp"
	"context"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/nexmoe/BeePlayer/internal/catalog"
	"github.com/nexmoe/BeePlayer/internal/library"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/ui/welcome"
	"github.com/nexmoe/BeePlayer/internal/vfs"
)

type detailCatalogMatch struct {
	id   string
	view catalogView
	src  welcome.CatalogSource
}

// RecoverCatalogDetail retries with the same work and edition. A saved
// episode path identifies a number in the old catalog, never a path in the
// new catalog. The loader follows the replacement's own cursors.
func (b welcomeLibrary) RecoverCatalogDetail(ctx context.Context, id string, season int, anchor string, load func(context.Context, string, int) (welcome.CatalogDetailPage, error)) (welcome.CatalogDetailPage, string) {
	ctx, done, err := b.app.mediaContext(ctx)
	if err != nil {
		return welcome.CatalogDetailPage{}, ""
	}
	defer done()
	view, ok := b.catalogView(id)
	if !ok || view.record.Card.Live {
		return welcome.CatalogDetailPage{}, ""
	}
	ctx, cancel := context.WithTimeout(ctx, 18*time.Second)
	defer cancel()
	idx := b.catalogDetailIndex(ctx)
	card := view.record.Card
	target := catalogDetailIdentity(view)
	var saved personalMedia
	if anchor != "" && card.MediaKind == "series" {
		saved = b.catalogEpisodeIdentity(idx, id, view.record.SourceID, anchor)
		if !saved.shareEpisode() {
			return welcome.CatalogDetailPage{}, ""
		}
		season = saved.number.season
		if page, path := b.recoverJoinedEpisode(ctx, id, view, saved); path != "" {
			return page, path
		}
	}

	var replacement welcome.CatalogDetailPage
	var replacementAnchor string
	b.visitCatalogMatches(ctx, idx, target, card.Title, card.OriginalTitle, id, func(m detailCatalogMatch) bool {
		page, err := load(ctx, m.id, season)
		if err != nil || ctx.Err() != nil || page.Detail.ID != m.id {
			return false
		}
		loaded, ok := b.catalogView(m.id)
		if !ok || loaded.source != sourceVersion(m.src) || loaded.record.Card.Live || !samePersonalWork(target, catalogDetailIdentity(loaded)) {
			return false
		}
		path, ok := catalogRecoveryPath(page, loaded, season, saved)
		if !ok {
			return false
		}
		replacementAnchor = path
		from, to := b.catalogSnapshotKey(ctx, view), b.catalogSnapshotKey(ctx, loaded)
		if from.SourceID != "" && to.SourceID != "" {
			if len(loaded.seasons) > 0 {
				to.Season = cmp.Or(season, loaded.defaultSeason)
			}
			mediaWarning("remember catalog recovery", b.app.LibraryDB.RememberCatalogRecovery(ctx, from, to))
		}
		replacement = page
		return true
	})
	return replacement, replacementAnchor
}

func catalogRecoveryPath(page welcome.CatalogDetailPage, loaded catalogView, season int, saved personalMedia) (string, bool) {
	if page.Detail.Kind == welcome.MediaMovie {
		return "", len(loaded.episodes) > 0 && page.Detail.PlayURL != ""
	}
	for _, ep := range loaded.episodes {
		if season != 0 && ep.Season != season {
			continue
		}
		if !saved.shareEpisode() {
			return "", true
		}
		if ep.Episode == saved.number.episode {
			return ep.Path, true
		}
	}
	return "", false
}

// ResolveArchivedCatalogDetail reopens a saved work when its original
// catalog is unavailable, using the same edition matching as playback.
func (b welcomeLibrary) ResolveArchivedCatalogDetail(ctx context.Context, id string) string {
	ctx, done, err := b.app.mediaContext(ctx)
	if err != nil {
		return ""
	}
	defer done()
	idx := b.catalogDetailIndex(ctx)
	record, ok := idx.personal.Items[id]
	if !ok || record.Card.Live {
		return ""
	}
	if _, _, active := b.app.activeCatalog(record.SourceID); active {
		return ""
	}
	target := catalogDetailIdentity(catalogView{record: record})
	for _, item := range idx.matchingDetailItems(target, id, "") {
		return item.row.ID
	}
	ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	var replacement string
	b.visitCatalogMatches(ctx, idx, target, record.Card.Title, record.Card.OriginalTitle, id, func(m detailCatalogMatch) bool {
		replacement = m.id
		return true
	})
	return replacement
}

// Snapshot the candidates before querying providers or the library. Cached
// records can be browsed, saved or discovered by a prior detail visit.
func (b welcomeLibrary) matchingCatalogRoutes(idx *welcomeLibraryIndex, target detailIdentity) []detailCatalogMatch {
	if target.Kind != "movie" && target.Kind != "series" {
		return nil
	}
	var targetKeys []model.WorkKey
	for key := range model.WorkIdentity(target).Keys {
		targetKeys = append(targetKeys, key)
	}
	if len(targetKeys) == 0 {
		return nil
	}

	var views map[string]catalogView
	addView := func(id string, v catalogView) {
		if views == nil {
			views = make(map[string]catalogView, 4)
		}
		if _, exists := views[id]; !exists {
			views[id] = v
		}
	}

	now := time.Now()
	language := b.app.scrapeLanguage()
	matchCache := idx.ensureDetailMatchCache()

	cache := &b.app.media.catalog
	cache.mu.Lock()
	addCached := func(id string) {
		if views != nil {
			if _, exists := views[id]; exists {
				return
			}
		}
		entry := cache.views[id]
		if entry == nil {
			return
		}
		e := entry.Value.(*catalogViewEntry)
		v := e.view
		if !now.Before(e.expires) || v.language != "" && v.language != language {
			v.seasons = nil
			v.episodes = nil
			v.loadedSeasons = nil
		}
		addView(id, v)
	}
	if len(cache.views) > 0 {
		for _, key := range targetKeys {
			for id := range cache.byWorkKey[key] {
				addCached(id)
			}
		}
		if matchCache != nil {
			for _, key := range targetKeys {
				for _, w := range matchCache.worksByKey[key] {
					addCached(w.ID)
					for _, alias := range w.Aliases {
						addCached(alias)
					}
				}
			}
			if target.WorkID != "" {
				for _, alias := range matchCache.aliasesByWorkID[target.WorkID] {
					addCached(alias)
				}
			}
		} else {
			for id := range cache.views {
				addCached(id)
			}
		}
	}
	cache.mu.Unlock()

	if matchCache != nil {
		for _, key := range targetKeys {
			for _, id := range matchCache.savedByKey[key] {
				if views != nil {
					if _, known := views[id]; known {
						continue
					}
				}
				if r, ok := idx.personal.Items[id]; ok {
					addView(id, catalogView{record: r})
				} else if r, ok := idx.opened[id]; ok {
					addView(id, catalogView{record: r})
				}
			}
		}
	} else {
		for id, r := range idx.personal.Items {
			addView(id, catalogView{record: r})
		}
		for id, r := range idx.opened {
			addView(id, catalogView{record: r})
		}
	}

	if len(views) == 0 {
		return nil
	}
	var matches []detailCatalogMatch
	for id, v := range views {
		if v.record.Card.Live {
			continue
		}
		identity := idx.workIdentity(id, catalogDetailIdentity(v))
		ok, strong := target.match(identity)
		if !ok {
			continue
		}
		_, src, active := b.app.activeCatalog(v.record.SourceID)
		if src.ExternalOnly && (!strong || v.externalUnavailable) {
			continue
		}
		if active && (v.source.ID == "" || v.source == sourceVersion(src)) {
			matches = append(matches, detailCatalogMatch{id, v, src})
		}
	}
	slices.SortFunc(matches, func(a, b detailCatalogMatch) int {
		return cmp.Or(cmp.Compare(a.src.Name, b.src.Name), cmp.Compare(a.id, b.id))
	})
	return matches
}

// DiscoverIndexedDetailRoutes runs only for an open indexed detail. It uses
// catalog search and detail APIs so probing availability never schedules a scraper.
func (b welcomeLibrary) DiscoverIndexedDetailRoutes(ctx context.Context, id string, season int) {
	ctx, done, err := b.app.mediaContext(ctx)
	if err != nil {
		return
	}
	defer done()
	idx := b.indexPtr()
	item := idx.itemByID[id]
	if item == nil || (item.Kind != "movie" && item.Kind != "series") || library.DecodeMediaMetadata(item.MetadataJSON).Live {
		return
	}
	if item.Kind == "movie" {
		season = 0
	}
	b.discoverDetailRoutes(ctx, idx, idx.workIdentity(id, itemDetailIdentity(*item)), item.Title, item.OriginalTitle, "", season)
}

func (b welcomeLibrary) DiscoverCatalogDetailRoutes(ctx context.Context, id string, season int) {
	b.catalogDetailRoutes(ctx, id, season, true)
}

// A cached detail still needs the other known cards, but should not search
// every provider again each time the user opens the work.
func (b welcomeLibrary) RestoreCatalogDetailRoutes(ctx context.Context, id string, season int) {
	b.catalogDetailRoutes(ctx, id, season, false)
}

func (b welcomeLibrary) catalogDetailRoutes(ctx context.Context, id string, season int, search bool) {
	ctx, done, err := b.app.mediaContext(ctx)
	if err != nil {
		return
	}
	defer done()
	if view, ok := b.catalogView(id); ok && !view.record.Card.Live {
		card := view.record.Card
		if card.MediaKind == "movie" {
			season = 0
		}
		idx := b.catalogDetailIndex(ctx)
		target := idx.workIdentity(id, catalogDetailIdentity(view))
		if !search {
			card.Title, card.OriginalTitle = "", ""
		}
		b.discoverDetailRoutes(ctx, idx, target, card.Title, card.OriginalTitle, id, season)
	}
}

func (b welcomeLibrary) discoverDetailRoutes(ctx context.Context, idx *welcomeLibraryIndex, target detailIdentity, title, originalTitle, id string, season int) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	b.visitCatalogCandidates(ctx, idx, target, title, originalTitle, id, true, func(m detailCatalogMatch) bool {
		if m.src.ExternalOnly {
			// The local index already matched the platform ID. It has no
			// episode pages or playback routes to resolve.
			b.app.media.changes.notifyUI()
			return false
		}
		hasSeason := season == 0 || m.view.loadedSeasons[season] ||
			slices.ContainsFunc(m.view.episodes, func(ep vfs.CatalogEpisode) bool { return ep.Season == season })
		if len(m.view.episodes) > 0 && hasSeason && !m.view.anchored && m.view.nextCursor == "" && m.view.seasonCursors[season] == "" {
			return false
		}
		v := m.view
		v.source = sourceVersion(m.src)
		if stored, ok := b.storedSeason(ctx, v, season); ok && stored.covers(season, "") {
			cache := &b.app.media.catalog
			cache.mu.Lock()
			if _, src, active := b.app.activeCatalog(v.source.ID); active && sourceVersion(src) == v.source && ctx.Err() == nil {
				cache.saveLocked(m.id, stored)
			}
			cache.mu.Unlock()
			b.app.media.changes.notifyUI()
			return false
		}
		cursor := ""
		seen := make(map[string]bool)
		notified := false
		for !seen[cursor] && len(seen) < catalog.MaxPages {
			seen[cursor] = true
			page, err := b.catalogDetailSeason(ctx, m.id, season, cursor, "", false, false)
			if err != nil {
				break
			}
			cursor = page.NextCursor
			if cursor == "" {
				break
			}
			// Deliver the first batch of discovered routes to the UI immediately
			// instead of waiting for every page of a multi-page sibling provider.
			b.app.media.changes.notifyUI()
			notified = true
		}
		if !notified || cursor == "" {
			b.app.media.changes.notifyUI()
		}
		return false
	})
}

// visitCatalogMatches offers known candidates first, then searches the enabled
// catalogs. Only the failed card is excluded during recovery. A provider can
// expose several independent cards for the same work.
func (b welcomeLibrary) visitCatalogMatches(ctx context.Context, idx *welcomeLibraryIndex, target detailIdentity, title, originalTitle, excludeID string, visit func(detailCatalogMatch) bool) {
	b.visitCatalogCandidates(ctx, idx, target, title, originalTitle, excludeID, false, visit)
}

func (b welcomeLibrary) visitCatalogCandidates(ctx context.Context, idx *welcomeLibraryIndex, target detailIdentity, title, originalTitle, excludeID string, includeExternal bool, visit func(detailCatalogMatch) bool) {
	if target.Kind != "movie" && target.Kind != "series" {
		return
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	seen := map[string]bool{excludeID: true}
	knownSource := make(map[string]bool)
	for _, m := range b.matchingCatalogRoutes(idx, target) {
		if ctx.Err() != nil {
			return
		}
		if m.src.ExternalOnly && !includeExternal {
			continue
		}
		if m.src.ExternalOnly {
			knownSource[m.src.ID] = true
		}
		if seen[m.id] {
			continue
		}
		seen[m.id], knownSource[m.src.ID] = true, true
		if visit(m) {
			return
		}
	}

	if title == "" && originalTitle == "" {
		return
	}
	queries := []string{title, originalTitle}
	if paren := strings.LastIndexAny(title, "(（"); paren > 0 && target.Edition != "" {
		queries = append(queries, strings.TrimSpace(title[:paren]), title[paren:])
	}
	queryKeys := make(map[string]bool)
	queries = slices.DeleteFunc(queries, func(query string) bool {
		key := detailTitle(query)
		duplicate := key == "" || queryKeys[key]
		queryKeys[key] = true
		return duplicate
	})

	results := make(chan detailCatalogMatch)
	var workers sync.WaitGroup
	for _, src := range b.CatalogSources() {
		if src.ExternalOnly && (!includeExternal || knownSource[src.ID]) {
			continue
		}
		if !src.Search || excludeID == "" && knownSource[src.ID] {
			continue
		}
		workers.Go(func() {
			if src.ExternalOnly && (target.ExternalIDs["tmdb"] != "" || target.ExternalIDs["imdb"] != "") {
				m, ok := b.lookupExternalMatch(ctx, src, target)
				if ok {
					select {
					case results <- m:
					case <-ctx.Done():
					}
				}
				return
			}
			for _, query := range queries {
				if ctx.Err() != nil {
					return
				}
				req := vfs.CatalogQueryRequest{Query: query, SourceItemsOnly: excludeID != ""}
				if req.SourceItemsOnly {
					// Unmerged results repeat each season for every site. Use the
					// full page size without extending the two-page request budget.
					req.Limit = 100
				}
				for range 2 {
					page, err := b.CatalogPage(ctx, src.ID, req, false)
					if err != nil {
						break
					}
					for _, card := range page.Items {
						if card.ID == excludeID || card.Live {
							continue
						}
						view, ok := b.catalogView(card.ID)
						if !ok || view.source != sourceVersion(src) || !samePersonalWork(target, catalogDetailIdentity(view)) {
							continue
						}
						select {
						case results <- detailCatalogMatch{card.ID, view, src}:
						case <-ctx.Done():
							return
						}
					}
					if page.NextCursor == "" || page.NextCursor == req.Cursor {
						break
					}
					req.Cursor = page.NextCursor
				}
			}
		})
	}
	go func() {
		workers.Wait()
		close(results)
	}()
	for {
		select {
		case <-ctx.Done():
			return
		case m, ok := <-results:
			if !ok {
				return
			}
			if !seen[m.id] && ctx.Err() == nil {
				seen[m.id] = true
				if visit(m) {
					return
				}
			}
		}
	}
}

func (b welcomeLibrary) addCatalogDetailRoutes(idx *welcomeLibraryIndex, d *welcome.MediaDetail, identity detailIdentity, primary catalogView, externalOnly bool) {
	indexed := !strings.HasPrefix(d.ID, "catalog:")
	var positions detailEpisodeIndex
	matches := b.matchingCatalogRoutes(idx, identity)
	// The same provider may return a season's paths on a generic sibling
	// card as well. Prefer the owning series over an arbitrary hashed ID.
	if d.Kind == welcome.MediaSeries {
		slices.SortStableFunc(matches, func(a, b detailCatalogMatch) int {
			return cmp.Or(cmp.Compare(a.src.Name, b.src.Name), cmp.Compare(a.src.ID, b.src.ID), cmp.Compare(len(b.view.seasons), len(a.view.seasons)))
		})
	}
	for _, m := range matches {
		if m.id == d.ID {
			continue
		}
		if m.src.ExternalOnly {
			if !slices.ContainsFunc(d.ExternalTargets, func(t welcome.ExternalCatalogRef) bool { return t.SourceID == m.src.ID }) {
				d.ExternalTargets = append(d.ExternalTargets, externalRef(m.src, m.view.record.Card.ID))
			}
			continue
		}
		// Leave recovery of an empty internal listing to its original
		// recovery path. Platform actions above are independent of that path.
		if len(m.view.episodes) == 0 || !indexed && !externalOnly && d.PlayURL == "" {
			continue
		}
		if externalOnly {
			if ok, strong := identity.match(idx.workIdentity(m.id, catalogDetailIdentity(m.view))); !ok || !strong {
				continue
			}
		}
		if !d.ScrapeLocked {
			card := idx.onlineCard(m.src, m.view.record, m.view.language)
			mergeLibraryHeader(d, catalogDetailHeader(card, m.view.record.Card), idx.language)
		}
		duplicates := primary.duplicateSpecialRoutes(m.view)
		// A second card from this plugin may be a disk snapshot too.
		// Its default episode URL can fill a gap, but is not another site.
		includeDefault := indexed || m.src.ID != d.SourceID || d.Kind == welcome.MediaMovie
		for _, row := range m.view.episodes {
			if row.Path == "" || duplicates[row.Path] || d.Kind != welcome.MediaMovie && (d.Kind != welcome.MediaSeries || row.Episode <= 0) {
				continue
			}
			versions := catalogEpisodeVersions(m.src, m.id, row, includeDefault)
			for i := range versions {
				v := &versions[i]
				if d.Kind == welcome.MediaSeries && len(row.Sources) == 0 {
					v.Label = v.SourceName
				} else if (indexed || v.SourceID != d.SourceID) && v.Label != v.SourceName {
					v.Label = v.SourceName + " · " + v.Label
				}
			}
			if d.Kind == welcome.MediaMovie {
				d.Versions = dedupDetailVersions(append(d.Versions, versions...))
				if d.PlayURL == "" {
					d.RemotePath, d.PlayURL = row.Path, catalogPlayURL(m.id, m.src.ID, row.Path, "")
				}
				continue
			}
			ep := positions.get(d, row.Season, row.Episode)
			if ep.ID == "" {
				ep.ID, ep.Title = library.MediaFileID(m.src.ID, row.Path), row.Name
			}
			if !d.ScrapeLocked {
				ep.EnrichCatalogTitle(row.Name)
				ep.StillKey = cmp.Or(ep.StillKey, row.ArtworkURL)
			}
			ep.Versions = dedupDetailVersions(append(slices.Clone(ep.Versions), versions...))
			if ep.PlayURL == "" {
				ep.RemotePath, ep.PlayURL = row.Path, catalogPlayURL(m.id, m.src.ID, row.Path, "")
				ep.SourceID, ep.SourceName, ep.SourceKind = m.src.ID, m.src.Name, welcome.SourcePlugin
			}
		}

		if d.Kind == welcome.MediaSeries {
			for _, cs := range m.view.seasons {
				// A season offered only by this provider is fetched on tab
				// selection. Never copy its cursor into the primary session.
				if cs.Number <= 0 {
					continue
				}
				s := detailSeason(d, cs.Number)
				s.EpisodeCount = max(s.EpisodeCount, cs.EpisodeCount)
				if !d.ScrapeLocked {
					mergeLibrarySeason(s, catalogSeasonHeader(cs), idx.language)
				}
			}
		}
	}
	if positions != nil {
		sortDetailSeasons(d)
	}
}
