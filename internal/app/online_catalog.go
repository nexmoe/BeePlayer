package app

import (
	"cmp"
	"container/list"
	"context"
	"io/fs"
	"maps"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/nexmoe/BeePlayer/internal/catalog"
	"github.com/nexmoe/BeePlayer/internal/catalog/streaming"
	"github.com/nexmoe/BeePlayer/internal/library"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/ui/welcome"
	"github.com/nexmoe/BeePlayer/internal/vfs"
)

var _ welcome.CatalogLibrary = welcomeLibrary{}

// A bounded set of headers and expanded details for visible cards. The Go
// source, callbacks, configuration and resolved streams never enter the cache.
type catalogView struct {
	externalUnavailable bool
	source              catalog.Source
	record              library.CatalogRecord
	seasons             []vfs.CatalogSeason
	defaultSeason       int
	loadedSeasons       map[int]bool
	completeSeasons     map[int]bool
	staleSeasons        map[int]bool
	seasonCursors       map[int]string
	seasonReasons       map[int]string
	episodes            []vfs.CatalogEpisode
	nextCursor          string
	anchored            bool
	opened              bool
	language            string
	enriched            *catalogEnrichment // Read-only snapshot, never part of the playback record.
}
type catalogViewEntry struct {
	id      string
	view    catalogView
	keys    []model.WorkKey
	expires time.Time
	size    int
}
type catalogState struct {
	catalogEnricher
	requests  catalog.Coordinator
	mu        sync.Mutex
	views     map[string]*list.Element
	byWorkKey map[model.WorkKey]map[string]struct{}
	recent    list.List
	bytes     int
}

func (s *catalogState) evict(el *list.Element) {
	e := el.Value.(*catalogViewEntry)
	delete(s.views, e.id)
	for _, k := range e.keys {
		if ids := s.byWorkKey[k]; ids != nil {
			delete(ids, e.id)
			if len(ids) == 0 {
				delete(s.byWorkKey, k)
			}
		}
	}
	s.bytes -= e.size
	s.recent.Remove(el)
}

func estimateCatalogViewSize(id string, v catalogView) int {
	c := v.record.Card
	size := 256 + len(id) + len(v.record.SourceID) + len(c.ID) + len(c.MediaKind) +
		len(c.Title) + len(c.OriginalTitle) + len(c.Subtitle) + len(c.Overview) +
		len(c.ArtworkURL) + len(c.BackdropURL) + len(c.Creator) + len(c.Status)
	for k, val := range c.ExternalIDs {
		size += len(k) + len(val) + 16
	}
	for _, g := range c.Genres {
		size += len(g) + 8
	}
	for _, cn := range c.Countries {
		size += len(cn) + 8
	}
	for _, ep := range v.episodes {
		size += 128 + len(ep.Name) + len(ep.Path) + len(ep.ArtworkURL)
		for _, src := range ep.Sources {
			size += len(src) + 8
		}
	}
	for _, sn := range v.seasons {
		for _, item := range sn.ListingIDs {
			size += len(item) + 16
		}
		size += 160 + len(sn.Title) + len(sn.OriginalTitle) + len(sn.Overview) + len(sn.ArtworkURL) + len(sn.BackdropURL)
	}
	return size
}

func (s *catalogState) invalidateWhere(matches func(catalog.Source) bool) {
	s.requests.Invalidate(matches)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.invalidateEnrichmentLocked(matches)
	for _, el := range s.views {
		if matches(el.Value.(*catalogViewEntry).view.source) {
			s.evict(el)
		}
	}
}

func (s *catalogState) clear() { s.invalidateWhere(func(catalog.Source) bool { return true }) }

func (s *catalogState) invalidate(id string) {
	s.invalidateWhere(func(src catalog.Source) bool { return src.ID == id })
}

func (s *catalogState) invalidateProvider(id string) {
	s.invalidateWhere(func(src catalog.Source) bool { return src.Provider == id })
}

func (s *catalogState) saveLocked(id string, v catalogView) {
	v.enriched = nil
	if s.views == nil {
		s.views = make(map[string]*list.Element)
	}
	if el := s.views[id]; el != nil {
		s.evict(el)
	}
	size := estimateCatalogViewSize(id, v)
	if size > 8<<20 {
		return
	}
	for s.bytes+size > 8<<20 || s.recent.Len() >= 4096 {
		s.evict(s.recent.Back())
	}
	var keys []model.WorkKey
	if !v.record.Card.Live {
		identity := catalogDetailIdentity(v)
		for k := range model.WorkIdentity(identity).Keys {
			keys = append(keys, k)
		}
		if len(keys) > 0 {
			if s.byWorkKey == nil {
				s.byWorkKey = make(map[model.WorkKey]map[string]struct{})
			}
			for _, k := range keys {
				ids := s.byWorkKey[k]
				if ids == nil {
					ids = make(map[string]struct{}, 2)
					s.byWorkKey[k] = ids
				}
				ids[id] = struct{}{}
			}
		}
	}
	s.views[id] = s.recent.PushFront(&catalogViewEntry{id, v, keys, time.Now().Add(catalog.MaxAge), size})
	s.bytes += size
}

func (s *catalogState) lookup(id, language string) (catalogView, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if el := s.views[id]; el != nil {
		entry := el.Value.(*catalogViewEntry)
		s.recent.MoveToFront(el)
		v := entry.view
		v.enriched = s.enrichmentLocked(v.source, id, language)
		if time.Now().After(entry.expires) || v.language != "" && v.language != language {
			v.opened = false
			v.episodes = nil
			v.seasons = nil
			v.loadedSeasons = nil
			v.completeSeasons = nil
			v.staleSeasons = nil
			v.defaultSeason, v.nextCursor, v.anchored = 0, "", false
			v.seasonCursors = nil
			v.seasonReasons = nil
		}
		v.language = language
		return v, true
	}
	return catalogView{}, false
}

func (a *Application) activeCatalog(sourceID string) (vfs.CatalogProvider, welcome.CatalogSource, bool) {
	if a.VFSRegistry != nil {
		p, ok := a.VFSRegistry.Get(sourceID)
		cp, capable := p.(vfs.CatalogProvider)
		if ok && capable {
			if c, on := cp.CatalogCapabilities(); on {
				src := welcome.CatalogSource{ID: sourceID, Name: providerName(p), Provider: c.Provider, Schema: c.Schema, Browse: c.Browse, Search: c.Search, Revision: c.Revision}
				if p.Kind().IsStreaming() {
					// Disabling a plugin takes effect before its provider is removed asynchronously.
					if _, enabled := a.Plugins.NativeSource(p.Kind()); !enabled {
						return nil, welcome.CatalogSource{}, false
					}
					src.ExternalOnly, src.ExternalName = true, p.Kind().StreamingName()
					if _, market, ok := strings.Cut(c.Provider, "/"); ok && len(market) == 2 {
						src.ExternalName += " · " + strings.ToUpper(market)
						if src.Name == p.Kind().StreamingName() {
							src.Name = src.ExternalName
						}
					}
				}
				return cp, src, true
			}
		}
	}
	return nil, welcome.CatalogSource{}, false
}

// Provider IDs are assigned by the host when binding a source. Never accept a
// plugin ID from a layout declaration to look up preferences.
func (b welcomeLibrary) HomeSectionSettings(provider string) map[string]any {
	owner, _, ok := strings.Cut(provider, "/")
	if !ok || b.app.Plugins == nil {
		return nil
	}
	id, err := url.PathUnescape(owner)
	if err != nil {
		return nil
	}
	return b.app.Plugins.LayoutSettings(id)
}

func (b welcomeLibrary) CatalogSources() []welcome.CatalogSource {
	if b.app.VFSRegistry == nil {
		return nil
	}
	var out []welcome.CatalogSource
	for _, p := range b.app.VFSRegistry.List() {
		if _, src, ok := b.app.activeCatalog(p.ID()); ok {
			out = append(out, src)
		}
	}
	slices.SortStableFunc(out, func(a, b welcome.CatalogSource) int {
		return cmp.Or(cmp.Compare(a.Name, b.Name), cmp.Compare(a.Provider, b.Provider), cmp.Compare(a.ID, b.ID))
	})
	return out
}

func sourceVersion(src welcome.CatalogSource) catalog.Source {
	return catalog.Source{ID: src.ID, Provider: src.Provider, Revision: src.Revision}
}

func (b welcomeLibrary) CatalogPage(ctx context.Context, sourceID string, req vfs.CatalogQueryRequest, refresh bool) (welcome.CatalogPage, error) {
	var out welcome.CatalogPage
	ctx, done, err := b.app.mediaContext(ctx)
	if err != nil {
		return out, err
	}
	defer done()
	cp, src, ok := b.app.activeCatalog(sourceID)
	if !ok {
		return out, fs.ErrNotExist
	}
	cache := &b.app.media.catalog
	version := sourceVersion(src)
	req.Language = b.app.scrapeLanguage()
	page, err := cache.requests.Page(ctx, version, cp, req, refresh)
	if err != nil {
		return out, err
	}
	idx := b.indexPtr()
	cache.mu.Lock()
	defer cache.mu.Unlock()
	if _, now, ok := b.app.activeCatalog(sourceID); !ok || version != sourceVersion(now) || ctx.Err() != nil || req.Language != b.app.scrapeLanguage() {
		return out, context.Canceled
	}
	out.NextCursor, out.Facets = page.NextCursor, page.Facets
	out.Items = make([]welcome.MediaCard, 0, len(page.Items))
	for _, c := range page.Items {
		v := catalogView{source: version, language: req.Language, record: library.CatalogRecord{SourceID: sourceID, Card: c}}
		card := idx.onlineCard(src, v.record, v.language)
		if el := cache.views[card.ID]; el != nil {
			e := el.Value.(*catalogViewEntry)
			if e.view.source == version && e.view.language == req.Language && len(e.view.episodes) > 0 && e.expires.After(time.Now()) {
				out.Items = append(out.Items, card)
				continue
			}
		}
		cache.saveLocked(card.ID, v)
		out.Items = append(out.Items, card)
	}
	return out, nil
}

func (idx *welcomeLibraryIndex) onlineCard(src welcome.CatalogSource, r library.CatalogRecord, language string) welcome.MediaCard {
	c := r.Card
	key := library.CatalogItemID(r.SourceID, c.ID)
	plugin, keyPart, _ := strings.Cut(src.Provider, "/")
	plugin, _ = url.PathUnescape(plugin)
	keyPart, _ = url.PathUnescape(keyPart)
	class := src.Schema.Classify(plugin, keyPart, src.Name, vfs.Entry{Categories: c.Categories, Filters: c.Filters})
	out := welcome.MediaCard{
		ID: key, CatalogID: key, CatalogItemID: c.ID, CatalogRevision: src.Revision, CatalogTitle: c.Title,
		ExternalIDs: c.ExternalIDs, SourceID: r.SourceID, SourceName: cmp.Or(src.Name, idx.sources[r.SourceID].Name),
		PluginLibrary: class, Live: c.Live, Kind: welcome.MediaKind(c.MediaKind), Title: c.Title, Subtitle: c.Subtitle,
		OriginalTitle: c.OriginalTitle, Overview: c.Overview, Genres: c.Genres, Status: c.Status, Countries: c.Countries,
		Creator: c.Creator, Duration: mediaDuration(c.RuntimeSec), Year: c.Year, Rating: c.Rating,
		PosterKey: c.ArtworkURL, BackdropKey: c.BackdropURL,
		Favorite: idx.workFavorite(catalogDetailIdentity(catalogView{record: r}), key), Unwatched: true,
	}
	if src.ExternalOnly {
		out.ExternalTargets = []welcome.ExternalCatalogRef{externalRef(src, c.ID)}
	}
	idx.projectWorkCard(&out, language)
	if src.ExternalOnly && out.PosterKey == "" && idx.works[key] == nil {
		// Reuse a local scrape only on a confirmed work ID. Never transfer
		// the matching file, playback route or source binding to the index.
		identity := cardDetailIdentity(out)
		for _, match := range idx.matchingDetailItems(identity, key, src.ID) {
			if match.row.PosterKey == "" {
				continue
			}
			if ok, strong := identity.match(idx.workIdentity(match.row.ID, itemDetailIdentity(match.row))); ok && strong {
				out.PosterKey = match.row.PosterKey
				out.BackdropKey = cmp.Or(out.BackdropKey, match.row.BackdropKey)
				break
			}
		}
	}
	if src.ExternalOnly && out.PosterKey == "" {
		out.PosterKey = streaming.PosterURL(out.ExternalIDs["imdb"])
	}
	idx.applyCatalogCardProgress(&out)
	idx.catalogOfflineCard(&out)
	return out
}

func (idx *welcomeLibraryIndex) applyCatalogCardProgress(card *welcome.MediaCard) {
	card.LastPlayedAt = time.Time{}
	card.Watched, card.Unwatched = false, true
	card.CurrentEpisode, card.CurrentSeason = 0, 0
	card.Position, card.ProgressDur = 0, 0
	if ep, p := idx.mergedCatalogCheckpoint(card); p.MediaKey != "" {
		card.Watched, card.Unwatched = p.Watched, !p.Watched
		card.CurrentEpisode, card.CurrentSeason = ep.Episode, ep.Season
		card.LastPlayedAt = p.LastPlayedAt
		if !p.Watched {
			card.Position = mediaDuration(p.PositionSec)
			card.ProgressDur = mediaDuration(p.DurationSec)
		}
	}
}

// RestoreCatalogHeader rehydrates a still-visible card after LRU eviction.
// It never accepts a route or bypasses detail resolution.
func (b welcomeLibrary) RestoreCatalogHeader(c welcome.MediaCard) {
	if !vfs.ValidCatalogID(c.CatalogItemID) || library.CatalogItemID(c.SourceID, c.CatalogItemID) != c.ID {
		return
	}
	s := &b.app.media.catalog
	s.mu.Lock()
	defer s.mu.Unlock()
	_, src, on := b.app.activeCatalog(c.SourceID)
	if !on || c.CatalogRevision != src.Revision || s.views[c.ID] != nil {
		return
	}
	record := library.CatalogRecord{SourceID: c.SourceID, Card: vfs.CatalogCard{
		ID: c.CatalogItemID, MediaKind: string(c.Kind), Live: c.Live, ExternalIDs: maps.Clone(c.ExternalIDs),
		PluginMetadata: vfs.PluginMetadata{Title: c.Title, OriginalTitle: c.OriginalTitle, Year: c.Year, Rating: c.Rating, Genres: c.Genres, Countries: c.Countries, ArtworkURL: c.PosterKey},
	}}
	s.saveLocked(c.ID, catalogView{source: sourceVersion(src), record: record})
}

func (b welcomeLibrary) catalogView(id string) (catalogView, bool) {
	if view, ok := b.app.media.catalog.lookup(id, b.app.scrapeLanguage()); ok {
		if _, src, active := b.app.activeCatalog(view.source.ID); active && sourceVersion(src) == view.source {
			return view, true
		}
	}
	idx := b.indexPtr()
	r, ok := idx.personal.Items[id]
	if !ok {
		r, ok = idx.opened[id]
	}
	if ok {
		_, src, _ := b.app.activeCatalog(r.SourceID)
		version := sourceVersion(src)
		return catalogView{source: version, record: r, language: b.app.scrapeLanguage(), enriched: b.app.media.catalog.enrichment(version, id, b.app.scrapeLanguage())}, true
	}
	return catalogView{}, false
}

func (b welcomeLibrary) CatalogDetail(ctx context.Context, id, cursor, anchorPath string, refresh bool) (welcome.CatalogDetailPage, error) {
	return b.CatalogDetailSeason(ctx, id, 0, cursor, anchorPath, refresh)
}

func (b welcomeLibrary) CatalogDetailSeason(ctx context.Context, id string, season int, cursor, anchorPath string, refresh bool) (welcome.CatalogDetailPage, error) {
	return b.catalogDetailSeason(ctx, id, season, cursor, anchorPath, refresh, true)
}

func (b welcomeLibrary) catalogDetailSeason(ctx context.Context, id string, season int, cursor, anchorPath string, refresh, enrich bool) (welcome.CatalogDetailPage, error) {
	var out welcome.CatalogDetailPage
	ctx, done, err := b.app.mediaContext(ctx)
	if err != nil {
		return out, err
	}
	defer done()
	view, ok := b.catalogView(id)
	if !ok {
		return out, fs.ErrNotExist
	}
	cp, src, ok := b.app.activeCatalog(view.record.SourceID)
	if !ok || sourceVersion(src) != view.source {
		return out, fs.ErrClosed
	}
	language := b.app.scrapeLanguage()
	var key library.CatalogDetailKey
	if enrich && anchorPath == "" {
		key = b.catalogSnapshotKey(ctx, view)
	}
	cache := &b.app.media.catalog
	if enrich && cursor == "" && anchorPath == "" && !view.record.Card.Live {
		// Restore any previously scraped work from SQLite immediately so hero
		// metadata appears before slow plugin route queries return. For movies
		// whose wall card already carries a canonical external ID, also kick off
		// metadata scraping in parallel with the plugin detail fetch.
		if view.enriched == nil {
			if b.restoreCatalogWork(ctx, id, view) {
				b.app.media.changes.notifyUI()
			}
		}
		if view.record.Card.MediaKind == "movie" && hasCanonicalCatalogID(view.record.Card.ExternalIDs) {
			idx := b.indexPtr()
			matches := idx.matchingDetailItems(catalogDetailIdentity(view), id, view.record.SourceID)
			metadata := idx.libraryDetailMetadata(matches, false)
			cache.mu.Lock()
			var work func(context.Context)
			if _, now, active := b.app.activeCatalog(src.ID); active && view.source == sourceVersion(now) && ctx.Err() == nil && language == b.app.scrapeLanguage() {
				work = cache.prepareEnrichmentLocked(b.app, id, view, 0, metadata, refresh && !welcome.IsCatalogRevalidation(ctx))
			}
			cache.mu.Unlock()
			if work != nil {
				b.app.media.changes.notifyUI()
				b.app.mediaBackground(work)
			}
		}
	}
	// A history link or an explicit site selection may refer to a different
	// listing than the one through which the show was opened.
	listingSeason := season
	if listingSeason == 0 && anchorPath != "" && view.record.Card.MediaKind == "series" {
		if i := slices.IndexFunc(view.episodes, func(ep vfs.CatalogEpisode) bool { return ep.Path == anchorPath }); i >= 0 {
			listingSeason = view.episodes[i].Season
		} else {
			listingSeason = b.catalogEpisodeIdentity(b.indexPtr(), id, src.ID, anchorPath).number.season
		}
	}
	listingSeason = cmp.Or(listingSeason, view.defaultSeason)
	seasonIDs := view.listingIDs(listingSeason)
	if anchorPath != "" && len(seasonIDs) == 0 && listingSeason > 0 {
		if saved, ok := b.storedSeason(ctx, view, listingSeason); ok && saved.covers(listingSeason, anchorPath) && len(saved.listingIDs(listingSeason)) != 0 {
			seasonIDs = saved.listingIDs(listingSeason)
			if len(view.episodes) == 0 {
				view = saved
			}
		}
	}
	if len(seasonIDs) != 0 && cursor == "" {
		loader := catalogSeasonLoader{welcomeLibrary: b, id: id, src: src, cp: cp, key: key}
		return loader.loadCatalogListings(ctx, view, listingSeason, seasonIDs, catalogLoad{
			refresh: refresh, enrich: enrich, key: key, anchor: anchorPath,
		})
	}
	d, err := cache.requests.Detail(ctx, view.source, cp, vfs.CatalogDetailRequest{
		Language: language,
		ID:       view.record.Card.ID, Season: season, Cursor: cursor, AnchorPath: anchorPath,
	}, refresh)
	if err != nil {
		return out, err
	}
	if language != b.app.scrapeLanguage() {
		return out, context.Canceled
	}
	if d.Card.ID != view.record.Card.ID {
		return out, fs.ErrInvalid
	}
	return b.applyCatalogDetail(ctx, id, view, src, d, catalogLoad{
		season: season, cursor: cursor, anchor: anchorPath, refresh: refresh, enrich: enrich, key: key,
	})
}

type catalogLoad struct {
	season                           int
	cursor, anchor                   string
	refresh, enrich, restored, stale bool
	key                              library.CatalogDetailKey
}

func hasCanonicalCatalogID(ids map[string]string) bool {
	for k, v := range ids {
		if model.CanonicalWorkID(k) && strings.TrimSpace(v) != "" {
			return true
		}
	}
	return false
}

func (b welcomeLibrary) applyCatalogDetail(ctx context.Context, id string, view catalogView, src welcome.CatalogSource, d vfs.CatalogDetail, load catalogLoad) (welcome.CatalogDetailPage, error) {
	season, cursor, anchorPath := load.season, load.cursor, load.anchor
	refresh, enrich := load.refresh, load.enrich
	var out welcome.CatalogDetailPage
	cache := &b.app.media.catalog
	language := b.app.scrapeLanguage()
	if view.language != "" && view.language != language || load.key.Language != "" && load.key.Language != language {
		return out, context.Canceled
	}
	if d.Card.MediaKind == "series" {
		d.Episodes = catalogPageEpisodes(d, season)
	}
	view.record.Card = d.Card
	view.externalUnavailable = src.ExternalOnly && d.UnavailableReason != ""
	view.language = language
	// A direct request for the last page or an anchor is not a complete list.
	if cursor == "" {
		view.anchored = anchorPath != ""
	} else if cursor != view.nextCursor {
		view.anchored = true
	}
	view.opened = enrich && !view.anchored && d.NextCursor == "" && d.UnavailableReason == "" && !d.Card.Live
	if d.DefaultSeason > 0 {
		view.defaultSeason = d.DefaultSeason
	}
	targetSeason := season
	if targetSeason == 0 && anchorPath != "" && len(d.Episodes) > 0 {
		targetSeason = d.Episodes[0].Season
	}
	if targetSeason == 0 {
		targetSeason = d.DefaultSeason
	}
	if targetSeason == 0 && len(d.Episodes) > 0 {
		targetSeason = d.Episodes[0].Season
	}
	multiSeason := len(d.Seasons) > 0 || len(view.seasons) > 0 || season > 0
	if !multiSeason {
		view.completeSeasons = nil
		view.nextCursor = d.NextCursor
		if cursor == "" {
			view.episodes = d.Episodes
		} else {
			seen := make(map[string]bool, len(view.episodes))
			for _, e := range view.episodes {
				seen[e.Path] = true
			}
			view.episodes = slices.Clone(view.episodes)
			for _, e := range d.Episodes {
				if !seen[e.Path] {
					view.episodes = append(view.episodes, e)
				}
			}
		}
	} else {
		if refresh && season == 0 && cursor == "" {
			view.seasons = nil
			view.loadedSeasons = nil
			view.completeSeasons = nil
			view.seasonCursors = nil
			view.seasonReasons = nil
			view.episodes = nil
		}
		loaded := maps.Clone(view.loadedSeasons)
		if loaded == nil {
			loaded = map[int]bool{}
		}
		cursors := maps.Clone(view.seasonCursors)
		if cursors == nil {
			cursors = map[int]string{}
		}
		reasons := maps.Clone(view.seasonReasons)
		if reasons == nil {
			reasons = map[int]string{}
		}
		existingSeasons := make(map[int]vfs.CatalogSeason, len(view.seasons))
		for _, cs := range view.seasons {
			existingSeasons[cs.Number] = cs
		}
		if len(d.Seasons) > 0 {
			merged := make([]vfs.CatalogSeason, 0, len(d.Seasons))
			for _, cs := range d.Seasons {
				if cs.Loaded {
					loaded[cs.Number] = true
				}
				if prev, exists := existingSeasons[cs.Number]; exists && loaded[cs.Number] && !cs.Loaded {
					prev.Loaded = true
					merged = append(merged, prev)
				} else {
					merged = append(merged, cs)
				}
			}
			view.seasons = merged
		}
		loaded[targetSeason] = true
		cursors[targetSeason] = d.NextCursor
		reasons[targetSeason] = d.UnavailableReason
		view.loadedSeasons = loaded
		view.completeSeasons = maps.Clone(view.completeSeasons)
		if view.completeSeasons == nil {
			view.completeSeasons = map[int]bool{}
		}
		view.completeSeasons[targetSeason] = view.opened
		// A provider can return several complete seasons in a single page.
		// Don't request those routes again just to schedule their metadata.
		if view.opened && cursor == "" && len(d.Seasons) > 1 {
			counts := map[int]int{}
			for _, ep := range d.Episodes {
				counts[ep.Season]++
			}
			for _, cs := range d.Seasons {
				if cs.Loaded && counts[cs.Number] > 0 && counts[cs.Number] >= cs.EpisodeCount {
					view.completeSeasons[cs.Number] = true
				}
			}
		}
		view.seasonCursors = cursors
		view.seasonReasons = reasons
		view.nextCursor = d.NextCursor
		if cursor == "" {
			kept := make([]vfs.CatalogEpisode, 0, len(view.episodes)+len(d.Episodes))
			seen := make(map[string]bool, len(view.episodes)+len(d.Episodes))
			for _, e := range view.episodes {
				if e.Season != targetSeason && !seen[e.Path] {
					seen[e.Path] = true
					kept = append(kept, e)
				}
			}
			for _, e := range d.Episodes {
				if !seen[e.Path] {
					seen[e.Path] = true
					kept = append(kept, e)
				}
			}
			view.episodes = kept
		} else {
			seen := make(map[string]bool, len(view.episodes))
			for _, e := range view.episodes {
				seen[e.Path] = true
			}
			view.episodes = slices.Clone(view.episodes)
			for _, e := range d.Episodes {
				if !seen[e.Path] {
					seen[e.Path] = true
					view.episodes = append(view.episodes, e)
				}
			}
		}
	}
	view.staleSeasons = maps.Clone(view.staleSeasons)
	if view.staleSeasons == nil {
		view.staleSeasons = make(map[int]bool)
	}
	view.staleSeasons[targetSeason] = load.stale
	if len(view.seasons) == 0 {
		view.staleSeasons[0] = load.stale
	}
	var idx *welcomeLibraryIndex
	var matches []detailMatch
	var metadata detailLibraryMetadata
	if enrich {
		if !load.restored && view.opened && ctx.Err() == nil {
			if _, now, active := b.app.activeCatalog(src.ID); active && sourceVersion(now) == view.source {
				b.saveCatalogSeason(ctx, load.key, view, targetSeason)
			}
		}
		idx = b.catalogDetailIndex(ctx)
		if !d.Card.Live {
			matches = idx.matchingDetailItems(catalogDetailIdentity(view), id, view.record.SourceID)
			metadata = idx.libraryDetailMetadata(matches, d.Card.MediaKind == "series")
			if cursor == "" {
				b.restoreCatalogWork(ctx, id, view)
			}
		}
	}
	cache.mu.Lock()
	if _, now, ok := b.app.activeCatalog(src.ID); !ok || view.source != sourceVersion(now) || ctx.Err() != nil || view.language != b.app.scrapeLanguage() {
		cache.mu.Unlock()
		return out, context.Canceled
	}
	// Route hydration and season prefetch can start from the same snapshot.
	// Commit a single-season response without losing complete sibling seasons
	// published during the request. A full refresh still replaces the series.
	if entry := cache.views[id]; entry != nil && season > 0 && view.opened {
		current := entry.Value.(*catalogViewEntry)
		if current.expires.After(time.Now()) && current.view.source == view.source && current.view.language == view.language {
			view.retainSiblingSeasons(current.view, season)
		}
	}
	cache.saveLocked(id, view)
	if !enrich {
		cache.mu.Unlock()
		out.NextCursor, out.DefaultSeason = d.NextCursor, view.defaultSeason
		return out, nil
	}
	view.enriched = cache.enrichmentLocked(view.source, id, b.app.scrapeLanguage())
	work := cache.prepareEnrichmentLocked(b.app, id, view, targetSeason, metadata, refresh && cursor == "" && !welcome.IsCatalogRevalidation(ctx))
	cache.mu.Unlock()
	if work != nil {
		b.app.mediaBackground(work)
	}
	out.Detail = idx.onlineDetail(src, view, matches, metadata)
	// A live load still needs discovery. Subsequent GetDetail projections
	// and cold restores can use the completed snapshot immediately.
	out.Detail.CatalogCached = load.restored
	out.Detail.CatalogStale = load.stale
	out.Detail.ScrapeState = b.DetailScrapeState(&out.Detail, targetSeason)
	out.DefaultSeason = view.defaultSeason
	out.NextCursor, out.UnavailableReason = d.NextCursor, d.UnavailableReason
	return out, nil
}

// A catalog request runs off the UI thread. Check for a just-completed
// library scrape before scheduling live enrichment against an older snapshot.
func (b welcomeLibrary) catalogDetailIndex(ctx context.Context) *welcomeLibraryIndex {
	idx := b.indexPtr()
	cache, db := &b.app.media.welcomeIndex, b.app.LibraryDB
	if db == nil || !cache.useAsync(b.app) {
		return idx
	}
	version, err := db.CatalogSnapshotVersion(ctx)
	if err != nil {
		return idx
	}
	cache.mu.RLock()
	snapshot, previousVersion, sameDB := cache.snapshot, cache.version, cache.db == db
	cache.mu.RUnlock()
	dirty := library.CatalogAll
	language := b.app.scrapeLanguage()
	if sameDB && snapshot != nil && snapshot.language == language {
		dirty = library.DirtyTables(previousVersion, version)
		const detailTables = library.CatalogItems | library.CatalogEpisodes | library.CatalogFiles | library.CatalogSources | library.CatalogDownloads | library.CatalogProgress | library.CatalogWorks
		if dirty&detailTables == 0 {
			return snapshot
		}
	} else {
		snapshot = nil
	}
	if fresh, ok := loadLocalizedWelcomeIndex(ctx, db, snapshot, dirty, language); ok {
		return &fresh
	}
	return idx
}

func catalogPlayURL(id, source, path, route string) string {
	q := url.Values{"catalog": {id}, "source": {source}, "path": {path}}
	if route != "" {
		q.Set("route", route)
	}
	return (&url.URL{Scheme: "beeplayer-vfs", RawQuery: q.Encode()}).String()
}

// CatalogDetailWithProgress projects live progress and metadata onto the
// open detail's episode pages, which can outlive the catalog cache.
func (b welcomeLibrary) CatalogDetailWithProgress(detail *welcome.MediaDetail) *welcome.MediaDetail {
	idx := b.indexPtr()
	refreshed := *detail
	// Rebuild action references from current bindings, including after a market
	// change or removal. Never retain an old target just because a page is cached.
	refreshed.ExternalTargets = nil
	refreshed.ResumeEpisode = nil
	idx.applyCatalogCardProgress(&refreshed.MediaCard)
	refreshed.Position = refreshed.MediaCard.Position
	refreshed.Seasons = slices.Clone(detail.Seasons)
	for i := range refreshed.Seasons {
		season := &refreshed.Seasons[i]
		season.Episodes = slices.Clone(season.Episodes)
	}
	target := idx.workIdentity(detail.ID, cardDetailIdentity(detail.MediaCard))
	_, src, active := b.app.activeCatalog(detail.SourceID)
	active = active && src.Revision == detail.CatalogRevision
	var view catalogView
	if active {
		var ok bool
		view, ok = b.catalogView(detail.ID)
		if !ok {
			view.source = sourceVersion(src)
			view.enriched = b.app.media.catalog.enrichment(view.source, detail.ID, b.app.scrapeLanguage())
		}
		view.language = b.app.scrapeLanguage()
		if src.ExternalOnly && !view.externalUnavailable && detail.CatalogItemID != "" {
			refreshed.ExternalTargets = []welcome.ExternalCatalogRef{externalRef(src, detail.CatalogItemID)}
		}
		if !detail.Live {
			refreshed.Versions = slices.Clone(detail.Versions)
			b.addCatalogDetailRoutes(idx, &refreshed, target, view, src.ExternalOnly)
		}
	}
	// Resolve resume pointers only after the union has finished growing and sorting.
	key := idx.latestCatalog[detail.ID]
	last := idx.personal.Plays[key].Episode
	for i := range refreshed.Seasons {
		season := &refreshed.Seasons[i]
		for j := range season.Episodes {
			ep := &season.Episodes[j]
			idx.applyCatalogEpisodeProgress(ep)
			if key != "" && ep.ID == key {
				refreshed.RemotePath, refreshed.PlayURL = last.Path, ep.PlayURL
				refreshed.ResumeEpisode = ep
			}
		}
	}
	if key != "" && detail.Kind == welcome.MediaSeries && refreshed.ResumeEpisode == nil && strings.HasPrefix(detail.PlayURL, "beeplayer-vfs:") {
		// The player can paginate ahead of the detail. The persisted episode
		// can resume via the catalog's anchor lookup without changing the UI cursor.
		ep := &welcome.Episode{
			ID: key, Title: last.Name, SeasonNum: last.Season, EpisodeNum: last.Episode,
			SourceID: detail.SourceID, SourceKind: detail.SourceKind, SourceName: detail.SourceName,
			RemotePath: last.Path, PlayURL: catalogPlayURL(detail.ID, detail.SourceID, last.Path, ""),
		}
		idx.applyCatalogEpisodeProgress(ep)
		refreshed.ResumeEpisode = ep
	}
	if key != "" && slices.ContainsFunc(detail.Versions, func(v welcome.MediaVersion) bool { return v.SourceID == detail.SourceID && v.Path == last.Path }) {
		refreshed.RemotePath = last.Path
		refreshed.PlayURL = catalogPlayURL(detail.ID, detail.SourceID, last.Path, "")
	}
	var excludeSource string
	if src.ExternalOnly {
		excludeSource = detail.SourceID
	}
	matches := idx.matchingDetailItems(target, detail.ID, excludeSource)
	if !detail.Live && len(matches) > 0 {
		refreshed.Versions = slices.Clone(refreshed.Versions)
		for i := range refreshed.Seasons {
			for j := range refreshed.Seasons[i].Episodes {
				refreshed.Seasons[i].Episodes[j].Versions = slices.Clone(refreshed.Seasons[i].Episodes[j].Versions)
			}
		}
		idx.addIndexedDetailVersions(&refreshed, matches, nil, detail.SourceID)
	}
	idx.applyDetailWatch(&refreshed, idx.detailWatchProgress(target, matches), view)
	refreshed.ScrapeLocked = slices.ContainsFunc(matches, func(m detailMatch) bool { return m.row.ScrapeLocked })
	if refreshed.ScrapeLocked {
		idx.libraryDetailMetadata(matches, detail.Kind == welcome.MediaSeries).apply(&refreshed, b.app.scrapeLanguage())
	}
	if active {
		idx.applyWorkDetail(&refreshed, view)
		if preview := b.app.media.catalog.previewEnrichment(view.source, detail.ID, view.language); preview != nil && preview != view.enriched {
			preview.apply(&refreshed)
		}
	}
	idx.catalogOfflineDetail(&refreshed)
	b.applyCatalogScrapeState(&refreshed)
	return &refreshed
}

func (idx *welcomeLibraryIndex) applyCatalogEpisodeProgress(ep *welcome.Episode) {
	p := idx.progress[ep.ID]
	if strings.HasPrefix(ep.PlayURL, "beeplayer-file:") {
		for _, v := range ep.Versions {
			p = mergeWatchProgress(p, idx.progress[v.ID])
		}
	}
	applyEpisodeWatch(ep, p)
}

func catalogDetailHeader(card welcome.MediaCard, c vfs.CatalogCard) welcome.MediaDetail {
	return welcome.MediaDetail{
		MediaCard: card, Overview: c.Overview, Tagline: c.Tagline, Genres: c.Genres, Status: c.Status,
		Countries: c.Countries, Directors: c.Directors, Cast: c.Cast, Runtime: card.Duration, Position: card.Position,
		SourceKind: welcome.SourcePlugin, ExternalIDs: c.ExternalIDs, Resolution: c.Resolution, HDRFormat: c.HDRFormat, AudioFormat: c.AudioCodec,
	}
}

func catalogSeasonHeader(cs vfs.CatalogSeason) welcome.Season {
	return welcome.Season{
		CombinedParts: cs.CombinedParts, UnavailableSpecials: cs.UnavailableSpecials,
		Number:        cs.Number,
		Title:         cs.Title,
		DisplayTitle:  cs.DisplayTitle,
		OriginalTitle: cs.OriginalTitle,
		Year:          cs.Year,
		Overview:      cs.Overview,
		PosterKey:     cs.ArtworkURL,
		BackdropKey:   cs.BackdropURL,
		Rating:        cs.Rating,
		Genres:        cs.Genres,
		Status:        cs.Status,
		Countries:     cs.Countries,
		Runtime:       mediaDuration(cs.RuntimeSec),
		Directors:     cs.Directors,
		Cast:          cs.Cast,
		ExternalIDs:   maps.Clone(cs.ExternalIDs),
		EpisodeCount:  cs.EpisodeCount,
	}
}

func (idx *welcomeLibraryIndex) onlineDetail(src welcome.CatalogSource, v catalogView, matches []detailMatch, metadata detailLibraryMetadata) welcome.MediaDetail {
	c := v.record.Card
	card := idx.onlineCard(src, v.record, v.language)
	d := catalogDetailHeader(card, c)
	if v.externalUnavailable {
		d.ExternalTargets = nil
	}
	if last := idx.latestCatalog[card.ID]; last != "" {
		d.RemotePath = idx.personal.Plays[last].Episode.Path
	}
	seasons := map[int]int{}
	if card.Kind == welcome.MediaSeries && len(v.seasons) > 0 {
		for _, cs := range v.seasons {
			if _, exists := seasons[cs.Number]; exists {
				continue
			}
			seasons[cs.Number] = len(d.Seasons)
			season := catalogSeasonHeader(cs)
			season.CatalogUnloaded = !cs.Loaded && !v.loadedSeasons[cs.Number]
			season.NextCursor = v.seasonCursors[cs.Number]
			season.UnavailableReason = v.seasonReasons[cs.Number]
			d.Seasons = append(d.Seasons, season)
		}
	}
	for _, e := range v.episodes {
		key := library.MediaFileID(card.SourceID, e.Path)
		play := catalogPlayURL(card.ID, card.SourceID, e.Path, "")
		if d.RemotePath == e.Path || d.RemotePath == "" && d.PlayURL == "" {
			d.PlayURL = play
			// A default play action is not a resume anchor. Otherwise a
			// previously loaded season can override the provider default.
			if card.Kind != welcome.MediaSeries {
				d.RemotePath = e.Path
			}
		}
		// Smart already owns the default URL. A library metadata match must
		// not turn that URL into a site named after the catalog provider.
		// Separate film editions still need their own selectable paths.
		versions := catalogEpisodeVersions(src, card.ID, e, card.Kind != welcome.MediaSeries && len(v.episodes) > 1)
		if card.Kind != welcome.MediaSeries {
			d.Versions = append(d.Versions, versions...)
			continue
		}
		i, ok := seasons[e.Season]
		if !ok {
			i = len(d.Seasons)
			seasons[e.Season] = i
			d.Seasons = append(d.Seasons, welcome.Season{Number: e.Season})
		}
		ep := welcome.Episode{
			ID: key, SeasonNum: e.Season, EpisodeNum: e.Episode, Title: e.Name, AirDate: e.AirDate, Special: e.Special,
			StillKey: e.ArtworkURL, RemotePath: e.Path, SourceID: card.SourceID, SourceKind: welcome.SourcePlugin, SourceName: card.SourceName,
			Versions: versions, PlayURL: play,
		}
		idx.applyCatalogEpisodeProgress(&ep)
		d.Seasons[i].Episodes = append(d.Seasons[i].Episodes, ep)
		d.EpisodeCount++
	}
	for i := range d.Seasons {
		sortBroadcasts(d.Seasons[i].Episodes, detailBroadcast)
	}
	if !c.Live {
		idx.addIndexedDetailVersions(&d, matches, nil, v.record.SourceID)
		idx.applyDetailWatch(&d, idx.detailWatchProgress(idx.workIdentity(card.ID, catalogDetailIdentity(v)), matches), v)
		if len(matches) > 0 {
			metadata.apply(&d, v.language)
		}
	}
	if v.source == sourceVersion(src) {
		d.ScrapeLocked = metadata.locked
		idx.applyWorkDetail(&d, v)
		d.CatalogCached = v.covers(0, d.RemotePath)
		d.CatalogDefaultSeason = v.defaultSeason
		selected := v.defaultSeason
		if d.ResumeEpisode != nil {
			selected = d.ResumeEpisode.SeasonNum
		}
		d.CatalogStale = d.CatalogCached && (v.staleSeasons[selected] || v.staleSeasons[0])
	}
	idx.catalogOfflineDetail(&d)
	return d
}

func catalogEpisodeVersions(src welcome.CatalogSource, id string, ep vfs.CatalogEpisode, includeDefault bool) []welcome.MediaVersion {
	key := library.MediaFileID(src.ID, ep.Path)
	var versions []welcome.MediaVersion
	for _, route := range ep.Sources {
		// A refreshed detail may reorder the routes while the menu is open.
		versions = append(versions, welcome.MediaVersion{
			ID: key + "-" + strconv.FormatUint(src.Revision, 10) + "-" + route, Label: route,
			SourceID: src.ID, SourceName: src.Name, SourceKind: welcome.SourcePlugin,
			Path: ep.Path, PlayURL: catalogPlayURL(id, src.ID, ep.Path, route),
		})
	}
	if len(versions) == 0 && includeDefault {
		versions = append(versions, welcome.MediaVersion{ID: key, Label: cmp.Or(ep.Name, src.Name),
			SourceID: src.ID, SourceName: src.Name, SourceKind: welcome.SourcePlugin,
			Path: ep.Path, PlayURL: catalogPlayURL(id, src.ID, ep.Path, "")})
	}
	return versions
}

type catalogPlaybackKey struct{}

func (a *Application) catalogPlaybackContext(ctx context.Context, u *url.URL) (context.Context, error) {
	q := u.Query()
	id, source, path, route := q.Get("catalog"), q.Get("source"), q.Get("path"), q.Get("route")
	if model.PlaybackSourcePinned(u) {
		ctx = context.WithValue(ctx, pinnedPlaybackKey{}, true)
	}
	if id == "" {
		return ctx, nil
	}
	if _, src, active := a.activeCatalog(source); active && src.ExternalOnly {
		return ctx, fs.ErrPermission
	}
	if offline, ok := a.offlineCatalogContext(ctx, id, source, path, route); ok {
		return offline, nil
	}
	b := welcomeLibrary{welcomeBridge{app: a}}
	v, ok := b.catalogView(id)
	if !ok || v.record.SourceID != source || !vfs.ValidCatalogPath(path) {
		return ctx, fs.ErrInvalid
	}
	if _, _, active := a.activeCatalog(source); !active {
		if err := a.prepareExistingSource(ctx, source); err != nil {
			return ctx, err
		}
		v, ok = b.catalogView(id)
		if !ok {
			return ctx, fs.ErrNotExist
		}
	}
	// A history link can target a different page from the one the detail
	// view has cached. Ask for that page without trusting the requested path.
	if !slices.ContainsFunc(v.episodes, func(e vfs.CatalogEpisode) bool {
		return e.Path == path && (route == "" || slices.Contains(e.Sources, route))
	}) {
		// Snapshots intentionally omit site lists. An explicit choice must
		// still be verified against the provider before it can be used.
		var hit bool
		if route == "" {
			_, hit = b.CachedCatalogDetail(ctx, id, 0, path)
		}
		if !hit {
			if _, err := b.CatalogDetail(ctx, id, "", path, false); err != nil {
				return ctx, err
			}
		}
		fresh, found := b.catalogView(id)
		if !found || fresh.source != v.source {
			return ctx, fs.ErrClosed
		}
		v = fresh
	}
	for _, ep := range v.episodes {
		if ep.Path == path && (route == "" || slices.Contains(ep.Sources, route)) {
			session := &catalogPlaybackSession{view: v, selection: &playbackSelection{choice: sourceChoice{site: route, pinned: model.PlaybackSourcePinned(u)}}}
			return session.withEpisode(ctx, ep, route), nil
		}
	}
	return ctx, fs.ErrNotExist
}

func (idx *welcomeLibraryIndex) loadPersonal(ctx context.Context, db *library.DB) error {
	saved, err := db.PersonalCatalog(ctx)
	if err != nil {
		return err
	}
	idx.personal = saved
	idx.latestCatalog = make(map[string]string)
	for key, play := range saved.Plays {
		if p, ok := idx.progress[key]; ok {
			id := library.CatalogItemID(play.Record.SourceID, play.Record.Card.ID)
			if current := idx.latestCatalog[id]; current == "" || p.LastPlayedAt.After(idx.progress[current].LastPlayedAt) {
				idx.latestCatalog[id] = key
			}
		}
	}
	return nil
}

func (b welcomeLibrary) savedCatalogCards(idx *welcomeLibraryIndex, kind welcome.MediaKind, favorites bool, query string) []welcome.MediaCard {
	var items []welcome.MediaCard
	for id, r := range idx.personal.Items {
		if idx.personal.Indexed[id] != "" || !idx.favorites[id] && (favorites || idx.latestCatalog[id] == "") || kind != "" && kind != welcome.MediaKind(r.Card.MediaKind) {
			continue
		}
		_, src, _ := b.app.activeCatalog(r.SourceID)
		card := idx.onlineCard(src, r, idx.language)
		if query != "" && !strings.Contains(strings.ToLower(card.Title+" "+card.OriginalTitle+" "+r.Card.Title), strings.ToLower(strings.TrimSpace(query))) {
			continue
		}
		items = append(items, card)
	}
	slices.SortFunc(items, func(a, b welcome.MediaCard) int {
		return cmp.Or(cmp.Compare(a.Title, b.Title), cmp.Compare(a.ID, b.ID))
	})
	return items
}

// Retain the navigation handles of visible cards. On the next read reload
// their routes and enrichment from the newly imported work.
func (s *catalogState) workRecordsChanged() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.invalidateEnrichmentLocked(func(catalog.Source) bool { return true })
	for _, el := range s.views {
		el.Value.(*catalogViewEntry).expires = time.Time{}
	}
}
