package app

import (
	"cmp"
	"container/list"
	"context"
	"encoding/json"
	"io/fs"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/nexmoe/BeePlayer/internal/catalog"
	"github.com/nexmoe/BeePlayer/internal/library"
	"github.com/nexmoe/BeePlayer/internal/ui/welcome"
	"github.com/nexmoe/BeePlayer/internal/vfs"
)

var _ welcome.CatalogLibrary = welcomeLibrary{}

// A bounded set of headers and expanded details for visible cards. The Go
// source, callbacks, configuration and resolved streams never enter the cache.
type catalogView struct {
	source     catalog.Source
	record     library.CatalogRecord
	episodes   []vfs.CatalogEpisode
	nextCursor string
	anchored   bool
}
type catalogViewEntry struct {
	id      string
	view    catalogView
	expires time.Time
	size    int
}
type catalogState struct {
	requests catalog.Coordinator
	mu       sync.Mutex
	views    map[string]*list.Element
	recent   list.List
	bytes    int
}

func (s *catalogState) evict(el *list.Element) {
	e := el.Value.(*catalogViewEntry)
	delete(s.views, e.id)
	s.bytes -= e.size
	s.recent.Remove(el)
}

func (s *catalogState) invalidateWhere(matches func(catalog.Source) bool) {
	s.requests.Invalidate(matches)
	s.mu.Lock()
	defer s.mu.Unlock()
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
	if s.views == nil {
		s.views = make(map[string]*list.Element)
	}
	if el := s.views[id]; el != nil {
		s.evict(el)
	}
	data, _ := json.Marshal(v.record)
	eps, _ := json.Marshal(v.episodes)
	size := len(data) + len(eps) + len(id)
	if size > 8<<20 {
		return
	}
	for s.bytes+size > 8<<20 || s.recent.Len() >= 4096 {
		s.evict(s.recent.Back())
	}
	s.views[id] = s.recent.PushFront(&catalogViewEntry{id, v, time.Now().Add(catalog.MaxAge), size})
	s.bytes += size
}

func (s *catalogState) lookup(id string) (catalogView, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if el := s.views[id]; el != nil {
		entry := el.Value.(*catalogViewEntry)
		s.recent.MoveToFront(el)
		v := entry.view
		if time.Now().After(entry.expires) {
			v.episodes = nil
		}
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
				return cp, welcome.CatalogSource{ID: sourceID, Name: providerName(p), Provider: c.Provider, Schema: c.Schema, Browse: c.Browse, Search: c.Search, Revision: c.Revision}, true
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
	page, err := cache.requests.Page(ctx, version, cp, req, refresh)
	if err != nil {
		return out, err
	}
	idx := b.indexPtr()
	cache.mu.Lock()
	defer cache.mu.Unlock()
	if _, now, ok := b.app.activeCatalog(sourceID); !ok || version != sourceVersion(now) || ctx.Err() != nil {
		return out, context.Canceled
	}
	out.NextCursor, out.Facets = page.NextCursor, page.Facets
	out.Items = make([]welcome.MediaCard, 0, len(page.Items))
	for _, c := range page.Items {
		v := catalogView{source: version, record: library.CatalogRecord{SourceID: sourceID, Card: c}}
		card := idx.onlineCard(src, v.record)
		if el := cache.views[card.ID]; el != nil {
			e := el.Value.(*catalogViewEntry)
			if e.view.source == version && len(e.view.episodes) > 0 && e.expires.After(time.Now()) {
				out.Items = append(out.Items, card)
				continue
			}
		}
		cache.saveLocked(card.ID, v)
		out.Items = append(out.Items, card)
	}
	return out, nil
}

func (idx *welcomeLibraryIndex) onlineCard(src welcome.CatalogSource, r library.CatalogRecord) welcome.MediaCard {
	c := r.Card
	key := library.CatalogItemID(r.SourceID, c.ID)
	plugin, keyPart, _ := strings.Cut(src.Provider, "/")
	plugin, _ = url.PathUnescape(plugin)
	keyPart, _ = url.PathUnescape(keyPart)
	class := src.Schema.Classify(plugin, keyPart, src.Name, vfs.Entry{Categories: c.Categories, Filters: c.Filters})
	out := welcome.MediaCard{
		ID: key, CatalogID: key, CatalogItemID: c.ID, CatalogRevision: src.Revision,
		ExternalIDs: c.ExternalIDs, SourceID: r.SourceID, SourceName: cmp.Or(src.Name, idx.sources[r.SourceID].Name),
		PluginLibrary: class, Live: c.Live, Kind: welcome.MediaKind(c.MediaKind), Title: c.Title, Subtitle: c.Subtitle,
		OriginalTitle: c.OriginalTitle, Overview: c.Overview, Genres: c.Genres, Status: c.Status, Countries: c.Countries,
		Creator: c.Creator, Duration: mediaDuration(c.RuntimeSec), Year: c.Year, Rating: c.Rating,
		PosterKey: c.ArtworkURL, BackdropKey: c.BackdropURL,
		Favorite: idx.favorites[key] || idx.favorites[idx.personal.Indexed[key]], Unwatched: true,
	}
	idx.applyCatalogCardProgress(&out)
	return out
}

func (idx *welcomeLibraryIndex) applyCatalogCardProgress(card *welcome.MediaCard) {
	card.Watched, card.Unwatched = false, true
	card.CurrentEpisode, card.CurrentSeason = 0, 0
	card.Position, card.ProgressDur = 0, 0
	if last := idx.latestCatalog[card.ID]; last != "" {
		ep := idx.personal.Plays[last].Episode
		p := idx.progress[last]
		card.Watched, card.Unwatched = p.Watched, !p.Watched
		card.CurrentEpisode, card.CurrentSeason = ep.Episode, ep.Season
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
		ID: c.CatalogItemID, MediaKind: string(c.Kind), Live: c.Live,
		PluginMetadata: vfs.PluginMetadata{Title: c.Title, OriginalTitle: c.OriginalTitle, Year: c.Year, Rating: c.Rating, Genres: c.Genres, Countries: c.Countries, ArtworkURL: c.PosterKey},
	}}
	s.saveLocked(c.ID, catalogView{source: sourceVersion(src), record: record})
}

func (b welcomeLibrary) catalogView(id string) (catalogView, bool) {
	if view, ok := b.app.media.catalog.lookup(id); ok {
		if _, src, active := b.app.activeCatalog(view.source.ID); active && sourceVersion(src) == view.source {
			return view, true
		}
	}
	if r, ok := b.indexPtr().personal.Items[id]; ok {
		_, src, _ := b.app.activeCatalog(r.SourceID)
		return catalogView{source: sourceVersion(src), record: r}, true
	}
	return catalogView{}, false
}

func (b welcomeLibrary) CatalogDetail(ctx context.Context, id, cursor, anchorPath string, refresh bool) (welcome.CatalogDetailPage, error) {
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
	cache := &b.app.media.catalog
	d, err := cache.requests.Detail(ctx, view.source, cp, vfs.CatalogDetailRequest{ID: view.record.Card.ID, Cursor: cursor, AnchorPath: anchorPath}, refresh)
	if err != nil {
		return out, err
	}
	if d.Card.ID != view.record.Card.ID {
		return out, fs.ErrInvalid
	}
	view.record.Card = d.Card
	view.nextCursor = d.NextCursor
	if cursor == "" {
		view.episodes = d.Episodes
		view.anchored = anchorPath != ""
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
	cache.mu.Lock()
	if _, now, ok := b.app.activeCatalog(src.ID); !ok || view.source != sourceVersion(now) || ctx.Err() != nil {
		cache.mu.Unlock()
		return out, context.Canceled
	}
	cache.saveLocked(id, view)
	cache.mu.Unlock()
	out.Detail = b.indexPtr().onlineDetail(src, view)
	out.NextCursor, out.UnavailableReason = d.NextCursor, d.UnavailableReason
	return out, nil
}

func catalogPlayURL(id, source, path, route string) string {
	q := url.Values{"catalog": {id}, "source": {source}, "path": {path}}
	if route != "" {
		q.Set("route", route)
	}
	return (&url.URL{Scheme: "beeplayer-vfs", RawQuery: q.Encode()}).String()
}

// CatalogDetailWithProgress projects the latest library snapshot onto the
// open detail's episode pages, which can outlive the catalog cache.
func (b welcomeLibrary) CatalogDetailWithProgress(detail *welcome.MediaDetail) *welcome.MediaDetail {
	idx := b.indexPtr()
	refreshed := *detail
	idx.applyCatalogCardProgress(&refreshed.MediaCard)
	refreshed.Position = refreshed.MediaCard.Position
	refreshed.Seasons = slices.Clone(detail.Seasons)
	key := idx.latestCatalog[detail.ID]
	last := idx.personal.Plays[key].Episode
	for i := range refreshed.Seasons {
		season := &refreshed.Seasons[i]
		season.Episodes = slices.Clone(season.Episodes)
		for j := range season.Episodes {
			ep := &season.Episodes[j]
			idx.applyCatalogEpisodeProgress(ep)
			if key != "" && ep.ID == key {
				refreshed.RemotePath, refreshed.PlayURL = last.Path, ep.PlayURL
				refreshed.ResumeEpisode = ep
			}
		}
	}
	if key != "" && detail.Kind == welcome.MediaSeries && refreshed.ResumeEpisode == nil {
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
	if key != "" && slices.ContainsFunc(detail.Versions, func(v welcome.MediaVersion) bool { return v.Path == last.Path }) {
		refreshed.RemotePath = last.Path
		refreshed.PlayURL = catalogPlayURL(detail.ID, detail.SourceID, last.Path, "")
	}
	return &refreshed
}

func (idx *welcomeLibraryIndex) applyCatalogEpisodeProgress(ep *welcome.Episode) {
	p := idx.progress[ep.ID]
	ep.Progress, ep.Runtime = mediaDuration(p.PositionSec), mediaDuration(p.DurationSec)
	ep.Watched, ep.LastPlayedAt = p.Watched, p.LastPlayedAt
}

func (idx *welcomeLibraryIndex) onlineDetail(src welcome.CatalogSource, v catalogView) welcome.MediaDetail {
	c := v.record.Card
	card := idx.onlineCard(src, v.record)
	d := welcome.MediaDetail{
		MediaCard: card, Overview: c.Overview, Tagline: c.Tagline, Genres: c.Genres, Status: c.Status,
		Countries: c.Countries, Directors: c.Directors, Cast: c.Cast, Runtime: card.Duration, Position: card.Position,
		SourceKind: welcome.SourcePlugin, ExternalIDs: c.ExternalIDs, Resolution: c.Resolution, HDRFormat: c.HDRFormat, AudioFormat: c.AudioCodec,
	}
	if last := idx.latestCatalog[card.ID]; last != "" {
		d.RemotePath = idx.personal.Plays[last].Episode.Path
	}
	seasons := map[int]int{}
	for _, e := range v.episodes {
		key := library.MediaFileID(card.SourceID, e.Path)
		play := catalogPlayURL(card.ID, card.SourceID, e.Path, "")
		if d.RemotePath == e.Path || d.RemotePath == "" && d.PlayURL == "" {
			d.PlayURL = play
			d.RemotePath = e.Path
		}
		versions := []welcome.MediaVersion{}
		for _, route := range e.Sources {
			// A refreshed detail may reorder the routes while the menu is open.
			versions = append(versions, welcome.MediaVersion{
				ID: key + "-" + strconv.FormatUint(src.Revision, 10) + "-" + route, Label: route,
				SourceID: card.SourceID, SourceName: src.Name, SourceKind: welcome.SourcePlugin,
				Path: e.Path, PlayURL: catalogPlayURL(card.ID, card.SourceID, e.Path, route),
			})
		}
		if card.Kind != welcome.MediaSeries {
			if len(versions) == 0 && len(v.episodes) > 1 {
				versions = append(versions, welcome.MediaVersion{ID: key, Label: e.Name, SourceID: card.SourceID, SourceName: src.Name, SourceKind: welcome.SourcePlugin, Path: e.Path, PlayURL: play})
			}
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
			ID: key, SeasonNum: e.Season, EpisodeNum: e.Episode, Title: e.Name,
			StillKey: e.ArtworkURL, RemotePath: e.Path, SourceID: card.SourceID, SourceKind: welcome.SourcePlugin, SourceName: card.SourceName,
			Versions: versions, PlayURL: play,
		}
		idx.applyCatalogEpisodeProgress(&ep)
		d.Seasons[i].Episodes = append(d.Seasons[i].Episodes, ep)
		d.EpisodeCount++
	}
	return d
}

type catalogPlaybackKey struct{}

func (a *Application) catalogPlaybackContext(ctx context.Context, u *url.URL) (context.Context, error) {
	q := u.Query()
	id, source, path, route := q.Get("catalog"), q.Get("source"), q.Get("path"), q.Get("route")
	if id == "" {
		return ctx, nil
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
	if len(v.episodes) == 0 || !slices.ContainsFunc(v.episodes, func(e vfs.CatalogEpisode) bool { return e.Path == path }) {
		if _, err := b.CatalogDetail(ctx, id, "", path, false); err != nil {
			return ctx, err
		}
		fresh, found := b.catalogView(id)
		if !found || fresh.source != v.source {
			return ctx, fs.ErrClosed
		}
		v = fresh
	}
	for _, ep := range v.episodes {
		if ep.Path == path && (route == "" || slices.Contains(ep.Sources, route)) {
			session := &catalogPlaybackSession{view: v, preferred: route}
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
		if query != "" && !strings.Contains(strings.ToLower(r.Card.Title+" "+r.Card.OriginalTitle), strings.ToLower(strings.TrimSpace(query))) {
			continue
		}
		_, src, _ := b.app.activeCatalog(r.SourceID)
		items = append(items, idx.onlineCard(src, r))
	}
	slices.SortFunc(items, func(a, b welcome.MediaCard) int {
		return cmp.Or(cmp.Compare(a.Title, b.Title), cmp.Compare(a.ID, b.ID))
	})
	return items
}
