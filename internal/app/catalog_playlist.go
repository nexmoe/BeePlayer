package app

import (
	"cmp"
	"context"
	"io/fs"
	"slices"
	"sync"
	"time"

	"github.com/nexmoe/BeePlayer/internal/catalog"
	"github.com/nexmoe/BeePlayer/internal/library"
	"github.com/nexmoe/BeePlayer/internal/player"
	"github.com/nexmoe/BeePlayer/internal/ui/welcome"
	"github.com/nexmoe/BeePlayer/internal/vfs"
)

type catalogSessionKey struct{}

// Each player owns its queue independently of the detail view and its LRU.
// Keep the provider revision and episode descriptors, never a resolved stream.
type catalogPlaybackSession struct {
	view      catalogView
	selection *playbackSelection
}

type playbackSelection struct {
	mu     sync.Mutex
	choice sourceChoice
}

type sourceChoice struct {
	site     string
	pinned   bool
	sourceID string
	view     *catalogView
	episode  vfs.CatalogEpisode
}

func (s *playbackSelection) set(choice sourceChoice) {
	if s != nil {
		s.mu.Lock()
		s.choice = choice
		s.mu.Unlock()
	}
}

func (s *playbackSelection) get() sourceChoice {
	if s == nil {
		return sourceChoice{}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.choice
}

func (choice sourceChoice) playbackContext(ctx context.Context) context.Context {
	ctx = context.WithValue(ctx, pinnedPlaybackKey{}, choice.pinned)
	return context.WithValue(ctx, playbackSourceKey{}, choice.site)
}

func sourceChoiceFromContext(ctx context.Context) sourceChoice {
	site, _ := ctx.Value(playbackSourceKey{}).(string)
	return sourceChoice{site: site, pinned: site != "" || ctx.Value(pinnedPlaybackKey{}) == true}
}

func (s *catalogPlaybackSession) withEpisode(ctx context.Context, ep vfs.CatalogEpisode, choice string) context.Context {
	ctx = context.WithValue(ctx, catalogSessionKey{}, s)
	ctx = context.WithValue(ctx, playbackSourceKey{}, choice)
	return context.WithValue(ctx, catalogPlaybackKey{}, &library.CatalogPlayback{Record: s.view.record, Episode: ep})
}

func episodeSites(ep vfs.CatalogEpisode, rows []vfs.CatalogEpisode) []string {
	for _, row := range rows {
		if row.Path == ep.Path && row.Season == ep.Season && row.Episode == ep.Episode {
			return row.Sources
		}
	}
	return nil
}

// A queue built from SQLite can outlive the detail's background site lookup.
// Copy only site names for the same episode, leaving the queue snapshot intact.
func (s *catalogPlaybackSession) withLiveSites(a *Application, ep vfs.CatalogEpisode, preferLive bool) vfs.CatalogEpisode {
	if !preferLive && len(ep.Sources) != 0 {
		return ep
	}
	id := library.CatalogItemID(s.view.source.ID, s.view.record.Card.ID)
	if view, ok := a.media.catalog.lookup(id, cmp.Or(s.view.language, a.scrapeLanguage())); ok && view.source == s.view.source {
		if sites := episodeSites(ep, view.episodes); len(sites) != 0 {
			ep.Sources = sites
		}
	}
	return ep
}

// Restore site lists omitted by disk snapshots. An explicit retry refreshes
// them even when the queue already has sites for the episode.
func (s *catalogPlaybackSession) playbackEpisode(ctx context.Context, a *Application, ep vfs.CatalogEpisode, refresh bool) (vfs.CatalogEpisode, error) {
	cp, src, ok := a.activeCatalog(s.view.source.ID)
	if !ok || sourceVersion(src) != s.view.source {
		return ep, fs.ErrClosed
	}
	ep = s.withLiveSites(a, ep, refresh)
	if (!refresh && len(ep.Sources) != 0) || s.view.record.Card.Live || src.Schema.PlaybackSourceFilter == "" {
		return ep, nil
	}
	requestCtx := ctx
	if refresh {
		// Leave time for stream resolution and startup probes if the catalog is slow.
		var cancel context.CancelFunc
		requestCtx, cancel = context.WithTimeout(ctx, 8*time.Second)
		defer cancel()
	}
	var page vfs.CatalogDetail
	var err error
	if ids := s.view.listingIDs(ep.Season); len(ids) > 0 {
		loader := catalogSeasonLoader{welcomeLibrary: welcomeLibrary{welcomeBridge{app: a}}, cp: cp, src: src}
		page, _, err = loader.readCatalogListings(requestCtx, s.view, ep.Season, ids, refresh)
	} else {
		// Share the first page with an in-flight detail request. For long
		// seasons and later pages, request the page containing this path.
		req := vfs.CatalogDetailRequest{ID: s.view.record.Card.ID, Season: ep.Season, Language: cmp.Or(s.view.language, a.scrapeLanguage())}
		if ep.Episode > 200 {
			req.AnchorPath = ep.Path
		}
		page, err = a.media.catalog.requests.Detail(requestCtx, s.view.source, cp, req, refresh)
		if err == nil && req.AnchorPath == "" && page.NextCursor != "" && !slices.ContainsFunc(page.Episodes, func(row vfs.CatalogEpisode) bool { return row.Path == ep.Path }) {
			req.AnchorPath = ep.Path
			page, err = a.media.catalog.requests.Detail(requestCtx, s.view.source, cp, req, refresh)
		}
		if page.Card.ID != req.ID {
			page = vfs.CatalogDetail{}
		}
	}
	if _, live, ok := a.activeCatalog(src.ID); !ok || sourceVersion(live) != s.view.source {
		return ep, fs.ErrClosed
	}
	if ctx.Err() != nil {
		return ep, ctx.Err()
	}
	if err == nil {
		if sites := episodeSites(ep, catalogPageEpisodes(page, ep.Season)); len(sites) != 0 {
			ep.Sources = sites
		}
	}
	// A provider may still resolve streams if its detail service failed.
	// Manual switches require a verified site even in that case.
	return ep, nil
}

func (s *catalogPlaybackSession) resolve(ctx context.Context, a *Application, ep vfs.CatalogEpisode, choice string) (player.TrackedMedia, error) {
	if _, src, ok := a.activeCatalog(s.view.source.ID); !ok || sourceVersion(src) != s.view.source {
		return player.TrackedMedia{}, fs.ErrClosed
	}
	if choice != "" {
		var err error
		ep, err = s.playbackEpisode(ctx, a, ep, false)
		if err != nil {
			return player.TrackedMedia{}, err
		}
	}
	if choice != "" && !slices.Contains(ep.Sources, choice) {
		return player.TrackedMedia{}, fs.ErrInvalid
	}
	file := library.MediaFile{SourceID: s.view.source.ID, Path: ep.Path}
	return a.buildTrackedMedia(s.withEpisode(ctx, ep, choice), file)
}

// Reuse the detail projection for the player and its history entry. Only
// copy display fields back. The provider's path and route selection are
// kept separate from the episode metadata.
func (a *Application) catalogDisplay(idx *welcomeLibraryIndex, rec library.CatalogRecord, episodes []vfs.CatalogEpisode) (library.CatalogRecord, []vfs.CatalogEpisode) {
	card := &rec.Card
	_, src, active := a.activeCatalog(rec.SourceID)
	if idx == nil || card.Live || !active || (card.MediaKind != "series" && card.MediaKind != "movie") {
		return rec, episodes
	}
	id := library.CatalogItemID(rec.SourceID, card.ID)
	matches := idx.matchingDetailItems(catalogDetailIdentity(catalogView{record: rec}), id, rec.SourceID)
	language := a.scrapeLanguage()
	enriched := a.media.catalog.enrichment(sourceVersion(src), id, language)
	if len(matches) == 0 && enriched == nil && idx.works[id] == nil {
		return rec, episodes
	}
	metadata := idx.libraryDetailMetadata(matches, card.MediaKind == "series")
	d := welcome.MediaDetail{MediaCard: idx.onlineCard(src, rec, language), ExternalIDs: card.ExternalIDs, ScrapeLocked: metadata.locked}
	if d.Kind == welcome.MediaSeries {
		for _, row := range episodes {
			s := detailSeason(&d, row.Season)
			s.Episodes = append(s.Episodes, welcome.Episode{Title: row.Name, SeasonNum: row.Season, EpisodeNum: row.Episode, Special: row.Special, AirDate: row.AirDate, StillKey: row.ArtworkURL, RemotePath: row.Path})
		}
	}
	metadata.apply(&d, language)
	idx.applyWorkDetail(&d, catalogView{record: rec, episodes: episodes, enriched: enriched, language: language})
	card.Title, card.OriginalTitle, card.Year = d.Title, d.OriginalTitle, d.Year
	card.ArtworkURL, card.BackdropURL, card.Rating = d.PosterKey, d.BackdropKey, d.Rating
	card.ExternalIDs = d.ExternalIDs
	if len(d.Seasons) > 0 {
		display := make(map[string]welcome.Episode, len(episodes))
		for _, s := range d.Seasons {
			for _, ep := range s.Episodes {
				display[ep.RemotePath] = ep
			}
		}
		episodes = slices.Clone(episodes)
		for i, ep := range episodes {
			if row, ok := display[ep.Path]; ok {
				episodes[i].Name, episodes[i].ArtworkURL = row.Title, row.StillKey
			}
		}
	}
	return rec, episodes
}

func catalogPlaylistItem(rec library.CatalogRecord, ep vfs.CatalogEpisode) player.TrackedPlaylistItem {
	card := rec.Card
	id := library.CatalogItemID(rec.SourceID, card.ID)
	item := player.TrackedPlaylistItem{
		PlaylistKey: catalogPlayURL(id, rec.SourceID, ep.Path, ""),
		Title:       card.Title, ArtworkKey: cmp.Or(ep.ArtworkURL, card.BackdropURL, card.ArtworkURL), IsNetwork: true,
	}
	if card.MediaKind == "series" {
		item.SeriesID = id
		item.ScopeKey = "series:" + id
		item.EpisodeID = library.MediaFileID(rec.SourceID, ep.Path)
		item.Subtitle = card.Title
		item.Title = formatEpisodePlaylistTitle(library.Episode{SeasonNum: ep.Season, EpisodeNum: ep.Episode, Title: ep.Name}, library.MediaFile{})
		if ep.Special && ep.Name != "" {
			item.Title = ep.Name
		}
	}
	return item
}

// Paging for playback must not move the UI's cursor. A history link may have
// loaded just the middle of a long series. Replay the opaque cursors from the
// first page in that case, always retaining the already playable selection.
func (a *Application) playlistEpisodes(ctx context.Context, view catalogView) []vfs.CatalogEpisode {
	return a.playlistEpisodesForSeason(ctx, view, 0)
}

func (a *Application) playlistEpisodesForSeason(ctx context.Context, view catalogView, season int) []vfs.CatalogEpisode {
	multiSeason := len(view.seasons) > 0
	cursor := view.nextCursor
	if multiSeason && season > 0 {
		cursor = view.seasonCursors[season]
	}
	episodes := make([]vfs.CatalogEpisode, 0, len(view.episodes))
	paths := make(map[string]bool, len(view.episodes))
	add := func(rows []vfs.CatalogEpisode) {
		for _, ep := range rows {
			if multiSeason && season > 0 && ep.Season != season {
				continue
			}
			if !paths[ep.Path] {
				paths[ep.Path] = true
				episodes = append(episodes, ep)
			}
		}
	}
	if view.anchored {
		cursor = ""
	} else {
		add(view.episodes)
	}
	if cp, src, ok := a.activeCatalog(view.source.ID); ok && sourceVersion(src) == view.source && (view.anchored || cursor != "") {
		// Bound the extra work before opening playback, even for providers
		// that never end a feed or cycle cursors.
		paging, cancel := context.WithTimeout(ctx, 2*time.Second)
		defer cancel()
		seen := make(map[string]bool)
		reqSeason := 0
		if multiSeason && season > 0 {
			reqSeason = season
		}
		for len(seen) < catalog.MaxPages && !seen[cursor] {
			seen[cursor] = true
			page, err := a.media.catalog.requests.Detail(paging, view.source, cp, vfs.CatalogDetailRequest{
				ID: view.record.Card.ID, Season: reqSeason, Cursor: cursor, Language: cmp.Or(view.language, a.scrapeLanguage()),
			}, false)
			if err != nil || page.Card.ID != view.record.Card.ID || len(page.Episodes) == 0 {
				break
			}
			add(page.Episodes)
			cursor = page.NextCursor
			if cursor == "" {
				break
			}
		}
	}
	if view.anchored {
		add(view.episodes)
	}
	if sortBroadcasts(episodes, catalogBroadcast) {
		return episodes
	}
	// A provider can aggregate sites in different orders. Keep extras
	// and specials in their original order after numbered episodes.
	slices.SortStableFunc(episodes, func(left, right vfs.CatalogEpisode) int {
		switch {
		case left.Episode == 0 && right.Episode == 0:
			return 0
		case left.Episode == 0:
			return 1
		case right.Episode == 0:
			return -1
		default:
			return cmp.Or(cmp.Compare(left.Season, right.Season), cmp.Compare(left.Episode, right.Episode))
		}
	})
	return episodes
}

func (a *Application) catalogPlaylist(ctx context.Context, session *catalogPlaybackSession, file library.MediaFile) ([]player.TrackedPlaylistItem, int) {
	play, ok := ctx.Value(catalogPlaybackKey{}).(*library.CatalogPlayback)
	if !ok || file.SourceID != play.Record.SourceID || file.Path != play.Episode.Path {
		return nil, -1
	}
	episodes := []vfs.CatalogEpisode{play.Episode}
	view := session.view
	if play.Record.Card.MediaKind == "series" && !play.Record.Card.Live {
		if !session.selection.get().pinned && !view.covers(play.Episode.Season, file.Path) {
			b := welcomeLibrary{welcomeBridge{app: a}}
			if stored, ok := b.storedSeason(ctx, view, play.Episode.Season); ok && stored.covers(play.Episode.Season, file.Path) {
				view = stored
			}
		}
		episodes = a.playlistEpisodesForSeason(ctx, view, play.Episode.Season)
	}
	display, rows := play.Record, episodes
	idx := &welcomeLibraryIndex{}
	var workProgress map[detailEpisodeNumber]library.WatchProgress
	if a.LibraryDB != nil {
		idx = (welcomeLibrary{welcomeBridge{app: a}}).catalogDetailIndex(ctx)
		if !play.Record.Card.Live {
			workProgress = idx.catalogWatchProgress(play.Record, view)
			display, rows = a.catalogDisplay(idx, play.Record, episodes)
		}
	}
	id := library.CatalogItemID(play.Record.SourceID, play.Record.Card.ID)
	queue := newWorkPlaylist(idx, id, session.selection, workProgress)
	for i, ep := range episodes {
		if ep.Path == file.Path {
			ep = play.Episode
		}
		item := catalogPlaylistItem(display, rows[i])
		playlistKey := item.PlaylistKey
		p := idx.progress[library.MediaFileID(file.SourceID, ep.Path)]
		p = mergeWatchProgress(p, catalogEpisodeWatch(play.Record.Card.MediaKind, ep, workProgress))
		item.Resolve = func(ctx context.Context) (player.TrackedMedia, error) {
			choice := session.selection.get()
			ctx = choice.playbackContext(ctx)
			if choice.pinned && choice.view != nil {
				selectedView := choice.view
				if play.Record.Card.MediaKind == "movie" {
					selected := &catalogPlaybackSession{view: *selectedView, selection: session.selection}
					return selected.resolve(ctx, a, choice.episode, choice.site)
				}
				if selectedView.source != session.view.source || selectedView.record.Card.ID != session.view.record.Card.ID {
					b := welcomeLibrary{welcomeBridge{app: a}}
					m := personalCatalogMedia(library.CatalogPlayback{Record: play.Record, Episode: ep})
					selected := &catalogPlaybackSession{view: *selectedView, selection: session.selection}
					row, err := b.historyEpisode(ctx, m, detailCatalogMatch{
						id: library.CatalogItemID(selectedView.source.ID, selectedView.record.Card.ID), view: *selectedView,
					})
					if err != nil {
						return player.TrackedMedia{}, err
					}
					media, err := selected.resolve(ctx, a, row, choice.site)
					media.PlaylistKey = playlistKey
					return media, err
				}
			}
			media, err := session.resolve(ctx, a, ep, choice.site)
			if err == nil || choice.pinned || ctx.Err() != nil || play.Record.Card.Live {
				return media, err
			}
			m := personalCatalogMedia(library.CatalogPlayback{Record: play.Record, Episode: ep})
			if !m.shareEpisode() {
				return media, err
			}
			b := welcomeLibrary{welcomeBridge{app: a}}
			idx := b.catalogDetailIndex(ctx)
			card := play.Record.Card
			b.tryCatalogEpisodeAlternatives(ctx, idx, m, card.Title, card.OriginalTitle, func(ctx context.Context, view catalogView, ep vfs.CatalogEpisode) bool {
				alternate := catalogPlaybackSession{view: view, selection: session.selection}
				next, resolveErr := alternate.resolve(ctx, a, ep, "")
				if resolveErr != nil {
					return false
				}
				next.PlaylistKey = playlistKey
				media, err = next, nil
				return true
			})
			return media, err
		}
		queue.addBroadcast(ep, item, p, ep.Path == file.Path)
	}
	season := 0
	if len(session.view.seasons) > 0 {
		season = play.Episode.Season
	}
	return queue.build(ctx, a, season)
}
