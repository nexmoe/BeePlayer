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
	"github.com/nexmoe/BeePlayer/internal/vfs"
)

type catalogSessionKey struct{}

// Each player owns its queue independently of the detail view and its LRU.
// Keep the provider revision and episode descriptors, never a resolved stream.
type catalogPlaybackSession struct {
	view      catalogView
	mu        sync.Mutex
	preferred string
}

func (s *catalogPlaybackSession) selectSource(label string) {
	s.mu.Lock()
	s.preferred = label
	s.mu.Unlock()
}

func (s *catalogPlaybackSession) sourceFor(ep vfs.CatalogEpisode) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if slices.Contains(ep.Sources, s.preferred) {
		return s.preferred
	}
	return ""
}

func (s *catalogPlaybackSession) withEpisode(ctx context.Context, ep vfs.CatalogEpisode, choice string) context.Context {
	ctx = context.WithValue(ctx, catalogSessionKey{}, s)
	ctx = context.WithValue(ctx, playbackSourceKey{}, choice)
	return context.WithValue(ctx, catalogPlaybackKey{}, &library.CatalogPlayback{Record: s.view.record, Episode: ep})
}

func (s *catalogPlaybackSession) resolve(ctx context.Context, a *Application, ep vfs.CatalogEpisode, choice string) (player.TrackedMedia, error) {
	if _, src, ok := a.activeCatalog(s.view.source.ID); !ok || sourceVersion(src) != s.view.source {
		return player.TrackedMedia{}, fs.ErrClosed
	}
	if choice != "" && !slices.Contains(ep.Sources, choice) {
		return player.TrackedMedia{}, fs.ErrInvalid
	}
	file := library.MediaFile{SourceID: s.view.source.ID, Path: ep.Path}
	return a.buildTrackedMedia(s.withEpisode(ctx, ep, choice), file)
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
	}
	return item
}

// Paging for playback must not move the UI's cursor. A history link may have
// loaded just the middle of a long series. Replay the opaque cursors from the
// first page in that case, always retaining the already playable selection.
func (a *Application) playlistEpisodes(ctx context.Context, view catalogView) []vfs.CatalogEpisode {
	cursor := view.nextCursor
	episodes := make([]vfs.CatalogEpisode, 0, len(view.episodes))
	paths := make(map[string]bool, len(view.episodes))
	add := func(rows []vfs.CatalogEpisode) {
		for _, ep := range rows {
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
		for len(seen) < catalog.MaxPages && !seen[cursor] {
			seen[cursor] = true
			page, err := a.media.catalog.requests.Detail(paging, view.source, cp, vfs.CatalogDetailRequest{ID: view.record.Card.ID, Cursor: cursor}, false)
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
	if play.Record.Card.MediaKind == "series" && !play.Record.Card.Live {
		episodes = a.playlistEpisodes(ctx, session.view)
	}
	var progress map[string]library.WatchProgress
	if a.LibraryDB != nil {
		rows, _ := a.LibraryDB.ListWatchProgress(ctx)
		progress = make(map[string]library.WatchProgress, len(rows))
		for _, p := range rows {
			progress[p.MediaKey] = p
		}
	}
	items := make([]player.TrackedPlaylistItem, 0, len(episodes))
	start := -1
	for _, ep := range episodes {
		if ep.Path == file.Path {
			start = len(items)
			ep = play.Episode
		}
		item := catalogPlaylistItem(play.Record, ep)
		p := progress[library.MediaFileID(file.SourceID, ep.Path)]
		item.Duration, item.Progress, item.Watched = p.DurationSec, p.PositionSec, p.Watched
		item.Resolve = func(ctx context.Context) (player.TrackedMedia, error) {
			return session.resolve(ctx, a, ep, session.sourceFor(ep))
		}
		items = append(items, item)
	}
	return items, start
}
