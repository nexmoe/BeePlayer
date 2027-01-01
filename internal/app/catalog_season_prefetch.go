package app

import (
	"cmp"
	"context"
	"io/fs"
	"maps"
	"reflect"
	"slices"
	"time"

	"github.com/nexmoe/BeePlayer/internal/catalog"
	"github.com/nexmoe/BeePlayer/internal/library"
	"github.com/nexmoe/BeePlayer/internal/series"
	"github.com/nexmoe/BeePlayer/internal/ui/welcome"
	"github.com/nexmoe/BeePlayer/internal/vfs"
)

// Keep the provider and its revision fixed for one detail session. Parts
// are used only until the optional broadcast pass has finished.
type catalogSeasonLoader struct {
	welcomeLibrary
	id    string
	src   welcome.CatalogSource
	cp    vfs.CatalogProvider
	key   library.CatalogDetailKey
	parts map[int][]vfs.CatalogDetail
}

func (v catalogView) listingIDs(n int) []string {
	for _, s := range v.seasons {
		if s.Number == n {
			return s.ListingIDs
		}
	}
	return nil
}

// Some feeds omit the season on extras or on a whole season-specific page.
// Respect a declared season zero, and don't infer across mixed regular runs.
func catalogPageEpisodes(d vfs.CatalogDetail, requested int) []vfs.CatalogEpisode {
	rows := normalizeCatalogSpecials(d.Episodes)
	if slices.ContainsFunc(d.Seasons, func(s vfs.CatalogSeason) bool { return s.Number == 0 }) {
		return rows
	}
	n := requested
	for _, ep := range rows {
		if ep.Special || ep.Season == 0 {
			continue
		}
		if n > 0 && ep.Season != n {
			return rows
		}
		n = ep.Season
	}
	if n == 0 && len(d.Seasons) == 1 {
		n = d.Seasons[0].Number
	}
	if n == 0 {
		n = d.DefaultSeason
	}
	for i := range rows {
		if rows[i].Season == 0 && (rows[i].Special || requested > 0 || len(d.Seasons) > 0) {
			rows[i].Season = n
		}
	}
	return rows
}

// Discover within the current subscription only. A plugin with a native season
// list already owns that grouping. Search must never replace its routing.
func (b catalogSeasonLoader) discoverCatalogSeasons(ctx context.Context, v catalogView, related []welcome.MediaCard) map[int][]string {
	src := b.src
	idx := b.indexPtr()
	root := idx.onlineCard(src, v.record, v.language)
	cards := []welcome.MediaCard{root}
	seen := map[string]bool{root.ID: true}
	add := func(c welcome.MediaCard) {
		if c.SourceID != src.ID || c.CatalogRevision != src.Revision || c.ID != library.CatalogItemID(src.ID, c.CatalogItemID) {
			return
		}
		if c.ID == root.ID && c.CatalogTitle != "" {
			// A detail response may use the bare show title for every listing.
			cards[0] = c
		} else if !seen[c.ID] {
			seen[c.ID] = true
			cards = append(cards, c)
		}
	}
	for _, c := range related {
		add(c)
	}
	base, _, _, _ := series.ParseTitle(cards[0].CatalogTitle)
	if src.Search && base != "" {
		query := vfs.CatalogQueryRequest{Category: "all", Query: base, Language: v.language}
		search, cancel := context.WithTimeout(ctx, 8*time.Second)
		defer cancel()
		cursors := make(map[string]bool)
		for len(cursors) < 4 && !cursors[query.Cursor] {
			cursors[query.Cursor] = true
			page, err := b.app.media.catalog.requests.Page(search, v.source, b.cp, query, false)
			if err != nil {
				break
			}
			for _, c := range page.Items {
				add(idx.onlineCard(src, library.CatalogRecord{SourceID: src.ID, Card: c}, v.language))
			}
			query.Cursor = page.NextCursor
			if query.Cursor == "" {
				break
			}
		}
	}
	return welcome.CatalogSeriesListings(cards, root.ID)
}

// Read pages in isolation. A partial response, cycle or error must not move
// the visible cursor or publish an incomplete season as ready.
func (b catalogSeasonLoader) readCatalogSeason(ctx context.Context, v catalogView, id string, season int, refresh bool) (vfs.CatalogDetail, error) {
	req := vfs.CatalogDetailRequest{ID: id, Season: season, Language: v.language}
	var out vfs.CatalogDetail
	cursors, paths := make(map[string]bool), make(map[string]bool)
	for len(cursors) < catalog.MaxPages && !cursors[req.Cursor] {
		cursors[req.Cursor] = true
		page, err := b.app.media.catalog.requests.Detail(ctx, v.source, b.cp, req, refresh)
		if err != nil {
			return vfs.CatalogDetail{}, err
		}
		if page.Card.ID != id || page.Card.Live || page.Card.MediaKind != "series" || page.UnavailableReason != "" || len(page.Episodes) == 0 || season == 0 && len(page.Seasons) > 1 {
			return vfs.CatalogDetail{}, fs.ErrInvalid
		}
		if req.Cursor == "" {
			out.Card, out.Seasons, out.DefaultSeason = page.Card, page.Seasons, page.DefaultSeason
		}
		for _, ep := range catalogPageEpisodes(page, season) {
			if season > 0 && ep.Season != season || paths[ep.Path] {
				return vfs.CatalogDetail{}, fs.ErrInvalid
			}
			paths[ep.Path] = true
			out.Episodes = append(out.Episodes, ep)
		}
		req.Cursor = page.NextCursor
		if req.Cursor == "" {
			return out, nil
		}
	}
	return vfs.CatalogDetail{}, fs.ErrInvalid
}

func (b welcomeLibrary) catalogBroadcastAllowed(id string, v catalogView) bool {
	if v.enriched != nil && (v.enriched.meta.ManualMatch || v.enriched.work.Item.ScrapeLocked) {
		return false
	}
	return !b.catalogScrapeLocked(id)
}

// Read the same joined episode numbers for a detail page and a cold resume,
// without changing the active page or writing a new snapshot.
func (b catalogSeasonLoader) readCatalogListings(ctx context.Context, v catalogView, n int, ids []string, refresh bool) (vfs.CatalogDetail, []vfs.CatalogDetail, error) {
	parts := make([]vfs.CatalogDetail, 0, len(ids))
	for _, item := range ids {
		d, err := b.readCatalogSeason(ctx, v, item, 0, refresh)
		if err != nil {
			return vfs.CatalogDetail{}, nil, err
		}
		part, ok := joinCatalogSeason(n, []vfs.CatalogDetail{d})
		if !ok {
			return vfs.CatalogDetail{}, nil, fs.ErrInvalid
		}
		parts = append(parts, part)
	}
	d, ok := joinCatalogSeason(n, parts)
	if !ok {
		return vfs.CatalogDetail{}, nil, fs.ErrInvalid
	}
	return d, parts, nil
}

// Keep the original card identity for history, favorites and resolving streams.
// Only the requested season is replaced. The plugin still receives its own
// listing IDs and local numbering on a later refresh.
func (b catalogSeasonLoader) loadCatalogListings(ctx context.Context, v catalogView, n int, ids []string, load catalogLoad) (welcome.CatalogDetailPage, error) {
	var empty welcome.CatalogDetailPage
	d, parts, err := b.readCatalogListings(ctx, v, n, ids, load.refresh)
	if err != nil {
		return empty, err
	}
	if load.anchor != "" && !slices.ContainsFunc(d.Episodes, func(ep vfs.CatalogEpisode) bool { return ep.Path == load.anchor }) {
		return empty, fs.ErrNotExist
	}
	if slices.Contains(ids, v.record.Card.ID) && len(v.listingIDs(v.defaultSeason)) == 0 {
		// A standalone Part 2 often calls itself local S1. Replace that
		// provisional view only after all of its paths are accounted for.
		paths := make(map[string]bool, len(d.Episodes))
		for _, ep := range d.Episodes {
			paths[ep.Path] = true
		}
		for _, ep := range v.episodes {
			if !paths[ep.Path] {
				return empty, fs.ErrInvalid
			}
		}
		v = catalogView{source: v.source, record: v.record, language: v.language, defaultSeason: n}
	}
	if b.parts != nil {
		b.parts[n] = parts
	}
	d.Seasons[0].ListingIDs = slices.Clone(ids)
	// We read all pages above, even for an anchor request.
	load.season, load.anchor = n, ""
	return b.applyPrefetchedSeason(ctx, v, d, load)
}

func (b catalogSeasonLoader) applyPrefetchedSeason(ctx context.Context, v catalogView, d vfs.CatalogDetail, load catalogLoad) (welcome.CatalogDetailPage, error) {
	n := load.season
	s := vfs.CatalogSeason{Number: n}
	headers := slices.Clone(v.seasons)
	at := slices.IndexFunc(headers, func(s vfs.CatalogSeason) bool { return s.Number == n })
	if at >= 0 {
		s = headers[at]
	}
	for _, cs := range d.Seasons {
		if cs.Number == n {
			s = cs
			break
		}
	}
	s.Loaded = true
	if s.EpisodeCount == 0 {
		s.EpisodeCount = len(d.Episodes)
	}
	if at >= 0 {
		headers[at] = s
	} else {
		headers = append(headers, s)
		slices.SortFunc(headers, func(a, b vfs.CatalogSeason) int { return cmp.Compare(a.Number, b.Number) })
	}
	other := make(map[string]bool)
	for _, ep := range v.episodes {
		if ep.Season != n {
			other[ep.Path] = true
		}
	}
	for _, ep := range d.Episodes {
		if ep.Season != n || other[ep.Path] {
			return welcome.CatalogDetailPage{}, fs.ErrInvalid
		}
	}
	d.Seasons, d.Card, d.DefaultSeason = headers, v.record.Card, v.defaultSeason
	return b.applyCatalogDetail(ctx, b.id, v, b.src, d, load)
}

// PrefetchCatalogSeasons runs off the UI thread after the initial route is
// playable. One season at a time bounds plugin traffic, and failures are
// isolated so an unavailable middle season never hides the next one.
func (b welcomeLibrary) PrefetchCatalogSeasons(ctx context.Context, id string, active int, related []welcome.MediaCard, publish func(welcome.MediaDetail)) {
	ctx, done, err := b.app.mediaContext(ctx)
	if err != nil {
		return
	}
	defer done()
	v, ok := b.catalogView(id)
	if !ok || v.record.Card.Live || v.record.Card.MediaKind != "series" || !v.opened || len(v.episodes) == 0 {
		return
	}
	cp, src, ok := b.app.activeCatalog(v.source.ID)
	if !ok || sourceVersion(src) != v.source {
		return
	}
	loader := catalogSeasonLoader{welcomeLibrary: b, id: id, src: src, cp: cp, key: b.catalogSnapshotKey(ctx, v), parts: make(map[int][]vfs.CatalogDetail)}
	active = cmp.Or(active, v.defaultSeason, v.episodes[0].Season)
	plan := make(map[int][]string)
	for _, s := range v.seasons {
		plan[s.Number] = s.ListingIDs
	}
	for _, ep := range v.episodes {
		if _, ok := plan[ep.Season]; !ok {
			plan[ep.Season] = nil
		}
	}
	first := active
	assembled := len(v.listingIDs(v.defaultSeason)) > 0
	if len(plan) <= 1 || assembled {
		groups := loader.discoverCatalogSeasons(ctx, v, related)
		for n, ids := range groups {
			if !slices.Contains(ids, v.record.Card.ID) {
				continue
			}
			if !assembled {
				plan = groups
				first = n
			} else if v.defaultSeason == n {
				maps.Copy(plan, groups)
			}
			break
		}
	}
	order := slices.Sorted(maps.Keys(plan))
	if i := slices.Index(order, first); i >= 0 {
		order = append([]int{first}, slices.Delete(order, i, i+1)...)
	}
	// A cold provider can temporarily miss a season. Give the other tabs
	// their first attempt before retrying a missing native season once.
	attempts := order
	for i := 0; i < len(attempts); i++ {
		n, retry := attempts[i], i >= len(order)
		if ctx.Err() != nil {
			return
		}
		current, ok := b.catalogView(id)
		if !ok || current.source != v.source || current.language != v.language || !current.opened {
			return
		}
		run, cancel := context.WithTimeout(ctx, 25*time.Second)
		page, err := loader.prefetchCatalogSeason(run, current, n, plan[n], retry)
		cancel()
		if ctx.Err() != nil {
			return
		}
		if err != nil {
			// Never attach siblings to a provisional season if remapping it failed.
			if n == first && !assembled && len(plan[n]) > 0 {
				return
			}
			if !retry && n != first && len(plan[n]) == 0 && !current.covers(n, "") {
				attempts = append(attempts, n)
			}
			continue
		}
		if page.Detail.ID != "" {
			publish(page.Detail)
		}
	}
	// External metadata must not hold up another season's playable routes.
	for _, n := range order {
		if ctx.Err() != nil {
			return
		}
		current, ok := b.catalogView(id)
		if !ok || current.source != v.source || current.language != v.language || !b.catalogBroadcastAllowed(id, current) {
			return
		}
		if !current.covers(n, "") || current.staleSeasons[n] {
			continue
		}
		run, cancel := context.WithTimeout(ctx, 25*time.Second)
		page, err := loader.fillCatalogBroadcast(run, current, n)
		cancel()
		if err == nil && ctx.Err() == nil && page.Detail.ID != "" {
			publish(page.Detail)
		}
	}
}

// The caller owns the episode slice and season maps. Headers may still be
// shared with a previous view when a provider omitted season metadata.
func (v *catalogView) retainSiblingSeasons(current catalogView, requested int) {
	var missing map[int]bool
	for _, header := range current.seasons {
		n := header.Number
		if n == requested || !current.completeSeasons[n] || v.completeSeasons[n] {
			continue
		}
		if missing == nil {
			missing = make(map[int]bool)
			v.seasons = slices.Clone(v.seasons)
		}
		missing[n] = true
		if i := slices.IndexFunc(v.seasons, func(h vfs.CatalogSeason) bool { return h.Number == n }); i >= 0 {
			v.seasons[i] = header
		} else {
			v.seasons = append(v.seasons, header)
		}
		v.loadedSeasons[n], v.completeSeasons[n], v.staleSeasons[n] = true, true, current.staleSeasons[n]
		delete(v.seasonReasons, n)
		delete(v.seasonCursors, n)
	}
	if missing == nil {
		return
	}
	slices.SortFunc(v.seasons, func(a, b vfs.CatalogSeason) int { return cmp.Compare(a.Number, b.Number) })
	v.episodes = slices.DeleteFunc(v.episodes, func(e vfs.CatalogEpisode) bool { return missing[e.Season] })
	for _, ep := range current.episodes {
		if missing[ep.Season] {
			v.episodes = append(v.episodes, ep)
		}
	}
}

func (v catalogView) seasonDetail(n int) vfs.CatalogDetail {
	d := vfs.CatalogDetail{Card: v.record.Card, Seasons: v.seasons, DefaultSeason: v.defaultSeason}
	for _, ep := range v.episodes {
		if ep.Season == n {
			d.Episodes = append(d.Episodes, ep)
		}
	}
	return d
}

func (b catalogSeasonLoader) prefetchCatalogSeason(ctx context.Context, v catalogView, n int, ids []string, retry bool) (welcome.CatalogDetailPage, error) {
	var empty welcome.CatalogDetailPage
	fresh := func(v catalogView) bool {
		return v.covers(n, "") && !v.staleSeasons[n] && slices.Equal(v.listingIDs(n), ids)
	}
	if fresh(v) {
		// A fully loaded route can still be missing localized metadata.
		_, _ = b.cachedCatalogView(ctx, b.id, n, "", v)
		return empty, nil
	}
	load := catalogLoad{season: n, key: b.key, enrich: true}
	if len(ids) == 0 || len(v.listingIDs(v.defaultSeason)) > 0 {
		if stored, ok := b.storedSeason(ctx, v, n); ok && fresh(stored) {
			load.restored = true
			return b.applyPrefetchedSeason(ctx, v, stored.seasonDetail(n), load)
		}
	}
	if len(ids) > 0 {
		return b.loadCatalogListings(ctx, v, n, ids, load)
	}
	d, err := b.readCatalogSeason(ctx, v, v.record.Card.ID, n, retry)
	if err != nil {
		return empty, err
	}
	return b.applyPrefetchedSeason(ctx, v, d, load)
}

func (b catalogSeasonLoader) fillCatalogBroadcast(ctx context.Context, v catalogView, n int) (welcome.CatalogDetailPage, error) {
	var empty welcome.CatalogDetailPage
	parts := b.parts[n]
	if len(parts) == 0 {
		parts = []vfs.CatalogDetail{v.seasonDetail(n)}
	}
	changed := false
	for i, part := range parts {
		updated := b.supplementCatalogBroadcast(ctx, part, n)
		if !reflect.DeepEqual(updated, part) {
			parts[i] = updated
			changed = true
		}
	}
	if !changed || !b.catalogBroadcastAllowed(b.id, v) {
		return empty, nil
	}
	d := parts[0]
	if len(parts) > 1 {
		var ok bool
		d, ok = joinCatalogSeason(n, parts)
		if !ok {
			return empty, fs.ErrInvalid
		}
	}
	if len(b.parts[n]) != 0 {
		d.Seasons[0].ListingIDs = v.listingIDs(n)
	}
	return b.applyPrefetchedSeason(ctx, v, d, catalogLoad{season: n, key: b.key, enrich: true})
}
