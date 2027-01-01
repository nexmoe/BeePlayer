package app

import (
	"context"
	"io/fs"
	"net/url"
	"slices"
	"strconv"
	"time"

	"github.com/nexmoe/BeePlayer/internal/catalog"
	"github.com/nexmoe/BeePlayer/internal/library"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/vfs"
)

func historyURLWithWork(raw string, m personalMedia) string {
	if !m.shareEpisode() || m.itemID == "" {
		return raw
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "beeplayer-vfs" && u.Scheme != "beeplayer-file" {
		return raw
	}
	q := u.Query()
	q.Set("work", m.itemID)
	if m.work.Kind == "series" {
		q.Set("season", strconv.Itoa(m.number.season))
		q.Set("episode", strconv.Itoa(m.number.episode))
	}
	u.RawQuery = q.Encode()
	return u.String()
}

func historyPersonalMedia(idx *welcomeLibraryIndex, u *url.URL) personalMedia {
	q := u.Query()
	if q.Get("catalog") != "" {
		key := library.MediaFileID(q.Get("source"), q.Get("path"))
		if play, ok := idx.personal.Plays[key]; ok && play.Record.SourceID == q.Get("source") &&
			library.CatalogItemID(play.Record.SourceID, play.Record.Card.ID) == q.Get("catalog") &&
			play.Episode.Path == q.Get("path") && !play.Record.Card.Live {
			return personalCatalogMedia(play)
		}
		return personalMedia{}
	}
	if row := idx.itemByID[q.Get("work")]; row != nil {
		season, _ := strconv.Atoi(q.Get("season"))
		episode, _ := strconv.Atoi(q.Get("episode"))
		return personalMedia{work: itemDetailIdentity(*row), itemID: row.ID, number: detailEpisodeNumber{season, episode}}
	}
	key := u.Opaque
	if u.Scheme == "beeplayer-vfs" {
		key = library.MediaFileID(q.Get("source"), q.Get("path"))
	}
	return idx.indexedPersonalMedia("", key)
}

func (b welcomeLibrary) catalogEpisodeIdentity(idx *welcomeLibraryIndex, id, source, path string) personalMedia {
	key := library.MediaFileID(source, path)
	if play, ok := idx.personal.Plays[key]; ok && play.Record.SourceID == source &&
		library.CatalogItemID(source, play.Record.Card.ID) == id && play.Episode.Path == path && !play.Record.Card.Live {
		return personalCatalogMedia(play)
	}
	if view, ok := b.catalogView(id); ok && view.record.SourceID == source && !view.record.Card.Live {
		for _, ep := range view.episodes {
			if ep.Path == path {
				return personalCatalogMedia(library.CatalogPlayback{Record: view.record, Episode: ep})
			}
		}
	}
	return personalMedia{}
}

func historyProgressKey(u *url.URL, raw string) string {
	if u != nil {
		switch u.Scheme {
		case "beeplayer-file":
			return u.Opaque
		case "beeplayer-vfs":
			return library.MediaFileID(u.Query().Get("source"), u.Query().Get("path"))
		}
	}
	return library.LegacyMediaKey(raw)
}

func (idx *welcomeLibraryIndex) hideHistoryContinue(m personalMedia, key string) bool {
	if idx.removedProgress[key] {
		return true
	}
	newest := idx.progress[key]
	for _, alias := range idx.personalProgressKeys(m, key) {
		if idx.removedProgress[alias] && newest.MediaKey == "" {
			return true
		}
		newest = mergeWatchProgress(newest, idx.progress[alias])
	}
	return newest.MediaKey != "" && (newest.Watched || newest.PositionSec <= 0)
}

func (a *Application) recoverHistoryPlayback(ctx context.Context, u *url.URL, original error) error {
	q := u.Query()
	if ctx.Err() != nil || model.PlaybackSourcePinned(u) {
		return original
	}
	b := welcomeLibrary{welcomeBridge{app: a}}
	idx := b.catalogDetailIndex(ctx)
	m := historyPersonalMedia(idx, u)
	if play, ok := ctx.Value(catalogPlaybackKey{}).(*library.CatalogPlayback); ok {
		m = personalCatalogMedia(*play)
	}
	if !m.shareEpisode() && q.Get("catalog") != "" {
		m = b.catalogEpisodeIdentity(idx, q.Get("catalog"), q.Get("source"), q.Get("path"))
	}
	if !m.shareEpisode() {
		return original
	}
	if m.play != nil && a.DownloadResolver != nil {
		record, ep := m.play.Record, m.play.Episode
		key := library.MediaFileID(record.SourceID, ep.Path)
		out, err := a.DownloadResolver.Resolve(ctx, record.SourceID, ep.Path, key)
		if err == nil && out.LocalPath != "" {
			if err := a.PlayVFS(ctx, record.SourceID, ep.Path); err == nil {
				return nil
			}
		}
	}
	exclude := q.Get("source")
	if m.file != nil {
		exclude = m.file.SourceID
	}
	var itemIDs []string
	if idx.itemByID[m.itemID] != nil {
		itemIDs = append(itemIDs, m.itemID)
	}
	for _, match := range idx.matchingDetailItems(m.work, m.itemID, "") {
		itemIDs = append(itemIDs, match.row.ID)
	}
	for _, itemID := range itemIDs {
		key := itemID
		if m.work.Kind == "series" {
			eps := idx.seriesEpisodes(itemID)
			at := slices.IndexFunc(eps, func(ep library.Episode) bool {
				return ep.SeasonNum == m.number.season && ep.EpisodeNum == m.number.episode
			})
			if at < 0 {
				continue
			}
			key = eps[at].ID
		}
		for _, files := range [][]library.MediaFile{idx.offlineFiles[key], idx.files[key]} {
			for _, file := range files {
				if ctx.Err() == nil && file.SourceID != exclude && a.playMediaFile(ctx, file) == nil {
					return nil
				}
			}
		}
	}
	title, originalTitle := "", ""
	if m.play != nil {
		title, originalTitle = m.play.Record.Card.Title, m.play.Record.Card.OriginalTitle
	} else if item := idx.itemByID[m.itemID]; item != nil {
		title, originalTitle = item.Title, item.OriginalTitle
	}
	if b.tryCatalogEpisodeAlternatives(ctx, idx, m, title, originalTitle, func(ctx context.Context, view catalogView, ep vfs.CatalogEpisode) bool {
		session := &catalogPlaybackSession{view: view, selection: &playbackSelection{}}
		return a.PlayVFS(session.withEpisode(ctx, ep, ""), view.source.ID, ep.Path) == nil
	}) {
		return nil
	}
	return original
}

func (b welcomeLibrary) tryCatalogEpisodeAlternatives(ctx context.Context, idx *welcomeLibraryIndex, m personalMedia, title, originalTitle string, try func(context.Context, catalogView, vfs.CatalogEpisode) bool) bool {
	ctx, cancel := context.WithTimeout(ctx, 18*time.Second)
	defer cancel()
	found := false
	b.visitCatalogMatches(ctx, idx, m.work, title, originalTitle, m.itemID, func(match detailCatalogMatch) bool {
		ep, err := b.historyEpisode(ctx, m, match)
		if err != nil || ctx.Err() != nil {
			return false
		}
		view, ok := b.catalogView(match.id)
		if !ok || view.record.Card.Live || view.source != sourceVersion(match.src) || !samePersonalWork(m.work, catalogDetailIdentity(view)) {
			return false
		}
		found = try(ctx, view, ep)
		return found
	})
	return found
}

func (b welcomeLibrary) historyEpisode(ctx context.Context, m personalMedia, match detailCatalogMatch) (vfs.CatalogEpisode, error) {
	findEpisode := func(v catalogView) (vfs.CatalogEpisode, bool) {
		if i := slices.IndexFunc(v.episodes, m.matchesEpisode); i >= 0 {
			return v.episodes[i], true
		}
		return vfs.CatalogEpisode{}, false
	}
	if ep, ok := findEpisode(match.view); ok {
		return ep, nil
	}
	if match.src.ID != "" {
		if _, hit := b.CachedCatalogDetail(ctx, match.id, m.number.season, ""); hit {
			if view, ok := b.catalogView(match.id); ok {
				if ep, found := findEpisode(view); found {
					return ep, nil
				}
			}
		}
	}
	cursor := ""
	seen := make(map[string]bool)
	for !seen[cursor] && len(seen) < catalog.MaxPages {
		seen[cursor] = true
		page, err := b.catalogDetailSeason(ctx, match.id, m.number.season, cursor, "", false, false)
		if err != nil {
			return vfs.CatalogEpisode{}, err
		}
		if view, ok := b.catalogView(match.id); ok {
			if ep, ok := findEpisode(view); ok {
				return ep, nil
			}
		}
		cursor = page.NextCursor
		if cursor == "" {
			break
		}
	}
	return vfs.CatalogEpisode{}, fs.ErrNotExist
}
