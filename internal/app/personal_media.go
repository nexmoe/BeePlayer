package app

import (
	"slices"
	"strings"

	"github.com/nexmoe/BeePlayer/internal/library"
	"github.com/nexmoe/BeePlayer/internal/vfs"
)

func samePersonalWork(a, b detailIdentity) bool {
	ok, _ := a.match(b)
	return ok
}

func (idx *welcomeLibraryIndex) workFavorite(target detailIdentity, id string) bool {
	if idx.favorites[id] || idx.favorites[idx.personal.Indexed[id]] {
		return true
	}
	return slices.ContainsFunc(idx.workProgress(idx.workIdentity(id, target)), func(w *workProgress) bool { return w.favorite })
}

type personalMedia struct {
	work   detailIdentity
	itemID string
	number detailEpisodeNumber
	play   *library.CatalogPlayback
	file   *library.MediaFile
}

func (b welcomeLibrary) personalMedia(idx *welcomeLibraryIndex, id, key string) personalMedia {
	if play, ok := idx.personal.Plays[key]; ok {
		return personalCatalogMedia(play)
	}
	if strings.HasPrefix(id, "catalog:") {
		if view, ok := b.catalogView(id); ok {
			for _, ep := range view.episodes {
				if library.MediaFileID(view.record.SourceID, ep.Path) == key || view.record.Card.MediaKind == "movie" && key == id {
					return personalCatalogMedia(library.CatalogPlayback{Record: view.record, Episode: ep})
				}
			}
		}
	}
	return idx.indexedPersonalMedia(id, key)
}

func personalCatalogMedia(play library.CatalogPlayback) personalMedia {
	return personalMedia{
		work:   catalogDetailIdentity(catalogView{record: play.Record}),
		itemID: library.CatalogItemID(play.Record.SourceID, play.Record.Card.ID),
		number: detailEpisodeNumber{play.Episode.Season, play.Episode.Episode}, play: &play,
	}
}

func (idx *welcomeLibraryIndex) indexedMediaLocation(id, key string) personalMedia {
	out := personalMedia{itemID: firstNonempty(id, key), file: idx.fileByID[key]}
	ep := idx.lookupEpisode(key)
	if out.file != nil {
		if out.file.ItemID != "" {
			out.itemID = out.file.ItemID
		}
		if linked := idx.lookupEpisode(out.file.EpisodeID); linked != nil {
			ep = linked
		}
	}
	if ep != nil {
		out.itemID = ep.SeriesID
		out.number = detailEpisodeNumber{ep.SeasonNum, ep.EpisodeNum}
	}
	return out
}

func (idx *welcomeLibraryIndex) indexedPersonalMedia(id, key string) personalMedia {
	out := idx.indexedMediaLocation(id, key)
	if row := idx.itemByID[out.itemID]; row != nil {
		out.work = idx.workIdentity(out.itemID, itemDetailIdentity(*row))
	}
	return out
}

func (m personalMedia) shareEpisode() bool {
	return m.work.Kind == "movie" || m.work.Kind == "series" && m.number.episode > 0
}

// Keep aliases for existing records so an older route checkpoint cannot
// reappear after a work-level edit or removal.
func (idx *welcomeLibraryIndex) personalProgressKeys(m personalMedia, initial string) []string {
	m.work = idx.workIdentity(m.itemID, m.work)
	keys := []string{initial}
	if !m.shareEpisode() {
		return keys
	}
	addIndexed := func(id string) {
		if m.work.Kind == "series" {
			eps := idx.seriesEpisodes(id)
			i := slices.IndexFunc(eps, func(ep library.Episode) bool {
				return ep.SeasonNum == m.number.season && ep.EpisodeNum == m.number.episode
			})
			if i < 0 {
				return
			}
			id = eps[i].ID
		}
		keys = append(keys, id)
		for _, file := range idx.files[id] {
			keys = append(keys, file.ID)
		}
		for _, file := range idx.offlineFiles[id] {
			keys = append(keys, file.ID, file.OriginFileID)
		}
	}
	if idx.itemByID[m.itemID] != nil {
		addIndexed(m.itemID)
	}
	if _, ok := idx.checkedWorkProgress(m.work); !ok {
		return normalizedPersonalKeys(keys)
	}
	for _, match := range idx.matchingDetailItems(m.work, m.itemID, "") {
		addIndexed(match.row.ID)
	}
	for key, play := range idx.personal.Plays {
		old := personalCatalogMedia(play)
		if samePersonalWork(m.work, idx.workIdentity(old.itemID, old.work)) && (m.work.Kind == "movie" || m.number == old.number) {
			keys = append(keys, key)
		}
	}
	return normalizedPersonalKeys(keys)
}

func (idx *welcomeLibraryIndex) languagePreferenceKeys(m personalMedia, current string) []string {
	keys := idx.personalProgressKeys(m, current)
	slices.SortStableFunc(keys, func(a, b string) int {
		order := idx.progress[b].LastPlayedAt.Compare(idx.progress[a].LastPlayedAt)
		if order == 0 && a != b && a == current {
			return -1
		}
		if order == 0 && a != b && b == current {
			return 1
		}
		return order
	})
	return keys
}

func (idx *welcomeLibraryIndex) catalogWorkFavorites(work detailIdentity, id string) (string, []string) {
	work = idx.workIdentity(id, work)
	keys := []string{id}
	if _, ok := idx.checkedWorkProgress(work); !ok {
		return "", keys
	}
	primary := ""
	for _, match := range idx.matchingDetailItems(work, id, "") {
		keys = append(keys, match.row.ID)
		if primary == "" || match.row.ID < primary {
			primary = match.row.ID
		}
	}
	for key, record := range idx.personal.Items {
		if samePersonalWork(work, idx.workIdentity(key, catalogDetailIdentity(catalogView{record: record}))) {
			keys = append(keys, key)
			if linked := idx.personal.Indexed[key]; linked != "" {
				keys = append(keys, linked)
			}
		}
	}
	return primary, normalizedPersonalKeys(keys)
}

func normalizedPersonalKeys(keys []string) []string {
	keys = slices.DeleteFunc(keys, func(k string) bool { return k == "" })
	slices.Sort(keys)
	return slices.Compact(keys)
}

func (m personalMedia) matchesEpisode(ep vfs.CatalogEpisode) bool {
	return m.work.Kind == "movie" || ep.Episode > 0 &&
		m.number == (detailEpisodeNumber{ep.Season, ep.Episode})
}
