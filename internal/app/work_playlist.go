package app

import (
	"cmp"
	"context"
	"io/fs"
	"slices"
	"strings"

	"github.com/nexmoe/BeePlayer/internal/library"
	"github.com/nexmoe/BeePlayer/internal/player"
	"github.com/nexmoe/BeePlayer/internal/ui/welcome"
	"github.com/nexmoe/BeePlayer/internal/vfs"
)

// A playlist has one row per playable numbered episode. A work supplies
// metadata and progress, while each route keeps its own resolver and key.
// Unnumbered extras are local to the selected source.
type workQueueRow struct {
	order   detailEpisodeNumber
	airDate string
	item    player.TrackedPlaylistItem
	current bool
}

type workPlaylist struct {
	idx       *welcomeLibraryIndex
	alias     string
	selection *playbackSelection
	rows      []workQueueRow
	byNumber  map[detailEpisodeNumber]int
	progress  map[detailEpisodeNumber]library.WatchProgress
}

func newWorkPlaylist(idx *welcomeLibraryIndex, alias string, selection *playbackSelection, progress map[detailEpisodeNumber]library.WatchProgress) *workPlaylist {
	return &workPlaylist{idx: idx, alias: alias, selection: selection, byNumber: make(map[detailEpisodeNumber]int), progress: progress}
}

func (q *workPlaylist) add(n detailEpisodeNumber, item player.TrackedPlaylistItem, p library.WatchProgress, current bool) {
	if n.episode > 0 {
		p = mergeWatchProgress(p, q.progress[n])
	}
	if p.MediaKey != "" {
		item.Progress, item.Watched = p.PositionSec, p.Watched
		item.Duration = cmp.Or(item.Duration, p.DurationSec)
	}
	selection := q.selection
	item.SourcePinned = func() bool { return selection.get().pinned }
	row := workQueueRow{order: n, item: item, current: current}
	if n.episode <= 0 {
		row.order.episode = -1 // Undated, unclassified extras follow numbered episodes.
	}
	if n.episode > 0 {
		if i, ok := q.byNumber[n]; ok {
			if current {
				q.rows[i] = row
			}
			return
		}
		q.byNumber[n] = len(q.rows)
	}
	q.rows = append(q.rows, row)
}

// The provider timeline is already sorted. Give each special the preceding
// episode's sort key (zero before the premiere). The stable sort then keeps
// specials in place even if another source fills gaps in the regular run.
func (q *workPlaylist) addBroadcast(ep vfs.CatalogEpisode, item player.TrackedPlaylistItem, p library.WatchProgress, current bool) {
	n := detailEpisodeNumber{ep.Season, ep.Episode}
	q.add(n, item, p, current)
	if ep.Episode > 0 {
		row := &q.rows[q.byNumber[n]]
		if row.item.EpisodeID == item.EpisodeID {
			row.airDate = ep.AirDate
		}
	} else if ep.Special {
		i := len(q.rows) - 1
		if i > 0 && q.rows[i-1].order.season == ep.Season {
			n.episode = max(0, q.rows[i-1].order.episode)
		}
		q.rows[i].order = n
	}
}

func (q *workPlaylist) addIndexed(ctx context.Context, a *Application, e library.Episode, f library.MediaFile, series library.MediaItem, current bool) {
	name, err := vfs.CleanPath(f.Path)
	if err != nil || name == "" {
		return
	}
	if f.ID == "" {
		f.ID = library.MediaFileID(f.SourceID, name)
	}
	key := sourcePlayURL(f.SourceID, name)
	network := true
	if src, ok := q.idx.sources[f.SourceID]; ok {
		if local := localFilePlaybackPath(src, name); local != "" {
			key, network = local, false
		}
	}
	if network && a.DownloadResolver != nil {
		if out, err := a.DownloadResolver.Resolve(ctx, f.SourceID, name, f.ID); err == nil && out.LocalPath != "" {
			network = false
		}
	}
	p := q.idx.progress[cmp.Or(f.OriginFileID, f.ID)]
	if p.MediaKey == "" {
		p = q.idx.progress[e.ID]
	}
	selection := q.selection
	q.add(detailEpisodeNumber{e.SeasonNum, e.EpisodeNum}, player.TrackedPlaylistItem{
		PlaylistKey: key, Title: formatEpisodePlaylistTitle(e, f), Subtitle: series.Title, ArtworkKey: cmp.Or(e.StillKey, series.BackdropKey, series.PosterKey),
		SeriesID: e.SeriesID, EpisodeID: e.ID, ScopeKey: "series:" + e.SeriesID, Duration: cmp.Or(f.DurationSec, e.RuntimeSec), IsNetwork: network,
		Resolve: func(ctx context.Context) (player.TrackedMedia, error) {
			choice := selection.get()
			if choice.pinned && (choice.view != nil || choice.sourceID != "" && choice.sourceID != f.SourceID) {
				return player.TrackedMedia{}, fs.ErrNotExist
			}
			ctx = context.WithValue(ctx, indexedSourceSelectionKey{}, selection)
			return a.buildTrackedMedia(choice.playbackContext(ctx), f)
		},
	}, p, current)
}

// Only fill gaps from verified aliases and available routes. Metadata alone
// cannot create a playable row. Never search a provider to populate a queue.
func (q *workPlaylist) fill(ctx context.Context, a *Application, w *library.Work, season int) {
	if q.selection.get().pinned {
		return
	}
	missing := func(n detailEpisodeNumber) bool {
		_, exists := q.byNumber[n]
		return !exists && n.episode > 0 && (season == 0 || n.season == season)
	}
	for _, id := range w.Aliases {
		if id == q.alias {
			continue
		}
		if row := q.idx.itemByID[id]; row != nil {
			for _, e := range q.idx.seriesEpisodes(id) {
				if !missing(detailEpisodeNumber{e.SeasonNum, e.EpisodeNum}) {
					continue
				}
				for _, f := range q.idx.files[e.ID] {
					if _, ok := q.idx.sources[f.SourceID]; ok && !f.IsLocalCopy {
						q.addIndexed(ctx, a, e, f, *row, false)
						break
					}
				}
			}
		}
	}
	b := welcomeLibrary{welcomeBridge{app: a}}
	for _, id := range w.Aliases {
		if id == q.alias {
			continue
		}
		rec, ok := q.idx.opened[id]
		if !ok {
			continue
		}
		_, src, ok := a.activeCatalog(rec.SourceID)
		if !ok {
			continue
		}
		v := catalogView{source: sourceVersion(src), record: rec}
		seen := map[int]bool{}
		for _, e := range w.Episodes {
			if seen[e.SeasonNum] || !missing(detailEpisodeNumber{e.SeasonNum, e.EpisodeNum}) {
				continue
			}
			seen[e.SeasonNum] = true
			stored, ok := b.storedSeason(ctx, v, e.SeasonNum)
			if !ok {
				continue
			}
			var duplicates map[string]bool
			if primary, ok := ctx.Value(catalogSessionKey{}).(*catalogPlaybackSession); ok {
				duplicates = primary.view.duplicateSpecialRoutes(stored)
			}
			session := &catalogPlaybackSession{view: stored, selection: q.selection}
			for _, route := range stored.episodes {
				n := detailEpisodeNumber{route.Season, route.Episode}
				if !missing(n) || duplicates[route.Path] {
					continue
				}
				item := catalogPlaylistItem(stored.record, route)
				item.Resolve = func(ctx context.Context) (player.TrackedMedia, error) {
					choice := session.selection.get()
					if choice.pinned {
						return player.TrackedMedia{}, fs.ErrNotExist
					}
					return session.resolve(ctx, a, route, "")
				}
				q.add(n, item, q.idx.progress[item.EpisodeID], false)
			}
		}
	}
}

func (q *workPlaylist) build(ctx context.Context, a *Application, season int) ([]player.TrackedPlaylistItem, int) {
	if !slices.ContainsFunc(q.rows, func(r workQueueRow) bool { return r.current }) {
		return nil, -1
	}
	if w := q.idx.fullWork(q.alias); w != nil && w.Item.Kind == "series" {
		q.fill(ctx, a, w, season)
		language := a.scrapeLanguage()
		for _, e := range w.Episodes {
			i, ok := q.byNumber[detailEpisodeNumber{e.SeasonNum, e.EpisodeNum}]
			if !ok || broadcastDatesConflict(q.rows[i].airDate, e.AirDate) {
				continue
			}
			item := &q.rows[i].item
			generic := formatEpisodePlaylistTitle(library.Episode{SeasonNum: e.SeasonNum, EpisodeNum: e.EpisodeNum}, library.MediaFile{})
			display := welcome.Episode{EpisodeNum: e.EpisodeNum, Title: strings.TrimPrefix(strings.TrimPrefix(item.Title, generic), " · ")}
			display.Title = library.LocalizedText(language, display.Title, e.Title)
			display.EnrichCatalogTitle(e.Title)
			e.Title = display.Title
			item.Title = formatEpisodePlaylistTitle(e, library.MediaFile{})
			item.Duration = cmp.Or(item.Duration, e.RuntimeSec)
			item.ArtworkKey = cmp.Or(e.StillKey, item.ArtworkKey, w.Item.BackdropKey, w.Item.PosterKey)
			item.Subtitle = cmp.Or(w.Item.Title, item.Subtitle)
		}
	}
	slices.SortStableFunc(q.rows, func(a, b workQueueRow) int {
		if a.order.episode < 0 || b.order.episode < 0 {
			switch {
			case a.order.episode >= 0:
				return -1
			case b.order.episode >= 0:
				return 1
			default:
				return 0
			}
		}
		return cmp.Or(cmp.Compare(a.order.season, b.order.season), cmp.Compare(a.order.episode, b.order.episode))
	})
	items := make([]player.TrackedPlaylistItem, 0, len(q.rows))
	start := -1
	for _, r := range q.rows {
		if r.current {
			start = len(items)
		}
		if id := q.idx.workIDs[q.alias]; id != "" && r.item.SeriesID != "" {
			r.item.ScopeKey = "series:" + id
			resolve := r.item.Resolve
			r.item.Resolve = func(ctx context.Context) (player.TrackedMedia, error) {
				m, err := resolve(ctx)
				if err == nil {
					m.ScopeKey, m.Title, m.Subtitle, m.ArtworkKey = r.item.ScopeKey, r.item.Title, r.item.Subtitle, r.item.ArtworkKey
				}
				return m, err
			}
		}
		items = append(items, r.item)
	}
	return items, start
}
