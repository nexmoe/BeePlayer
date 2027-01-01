package app

import (
	"slices"

	"github.com/nexmoe/BeePlayer/internal/library"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/ui/welcome"
	"github.com/nexmoe/BeePlayer/internal/vfs"
)

// Build one read-only lookup per library snapshot. Keep the source-specific
// records intact. Only numbered episode checkpoints are portable across sites.
type workProgress struct {
	itemID   string
	identity detailIdentity
	episodes map[detailEpisodeNumber]library.WatchProgress
	favorite bool
}

func (idx *welcomeLibraryIndex) indexWorkProgress() {
	idx.byWork = nil
	if len(idx.progress) == 0 && len(idx.favorites) == 0 {
		return
	}
	idx.byWork = make(map[model.WorkKey][]*workProgress)
	works := make(map[string]*workProgress)
	// A long-running series may have hundreds of checkpoints. Decode each
	// item's identity only once per snapshot.
	state := func(id string) *workProgress {
		if w, ok := works[id]; ok {
			return w
		}
		identity := idx.savedWork(id)
		if identity.Kind == "" {
			works[id] = nil
			return nil
		}
		w := &workProgress{itemID: id, identity: identity, favorite: idx.favorites[id]}
		works[id] = w
		for key := range model.WorkIdentity(identity).Keys {
			idx.byWork[key] = append(idx.byWork[key], w)
		}
		return w
	}
	for id := range idx.favorites {
		state(id)
	}
	for key, p := range idx.progress {
		id, number := idx.progressLocation(key)
		w := state(id)
		if w == nil {
			continue
		}
		if w.identity.Kind == "movie" {
			number = detailEpisodeNumber{}
		} else if number.episode <= 0 {
			continue
		}
		if w.episodes == nil {
			w.episodes = make(map[detailEpisodeNumber]library.WatchProgress)
		}
		w.episodes[number] = mergeWatchProgress(w.episodes[number], p)
	}
}

func (idx *welcomeLibraryIndex) savedWork(id string) detailIdentity {
	if w := idx.works[id]; w != nil {
		i := itemDetailIdentity(w.Item)
		i.WorkID = w.ID
		return i
	}
	if row := idx.itemByID[id]; row != nil && !library.DecodeMediaMetadata(row.MetadataJSON).Live {
		return idx.workIdentity(id, itemDetailIdentity(*row))
	}
	if r, ok := idx.personal.Items[id]; ok && !r.Card.Live {
		return catalogDetailIdentity(catalogView{record: r})
	}
	return detailIdentity{}
}

func (idx *welcomeLibraryIndex) progressLocation(key string) (string, detailEpisodeNumber) {
	if play, ok := idx.personal.Plays[key]; ok {
		return library.CatalogItemID(play.Record.SourceID, play.Record.Card.ID), detailEpisodeNumber{play.Episode.Season, play.Episode.Episode}
	}
	m := idx.indexedMediaLocation("", key)
	return m.itemID, m.number
}

func (idx *welcomeLibraryIndex) workProgress(target detailIdentity) []*workProgress {
	states, _ := idx.checkedWorkProgress(target)
	return states
}

func (idx *welcomeLibraryIndex) checkedWorkProgress(target detailIdentity) (matches []*workProgress, unambiguous bool) {
	for key := range model.WorkIdentity(target).Keys {
		for _, w := range idx.byWork[key] {
			if slices.Contains(matches, w) || !samePersonalWork(target, w.identity) {
				continue
			}
			// A card missing external IDs must not bridge two conflicting IDs.
			for _, other := range matches {
				if !samePersonalWork(other.identity, w.identity) {
					return nil, false
				}
			}
			matches = append(matches, w)
		}
	}
	return matches, true
}

func episodeProgress(works []*workProgress, n detailEpisodeNumber, p library.WatchProgress) library.WatchProgress {
	for _, w := range works {
		p = mergeWatchProgress(p, w.episodes[n])
	}
	return p
}

func (idx *welcomeLibraryIndex) mergedCatalogCheckpoint(card *welcome.MediaCard) (vfs.CatalogEpisode, library.WatchProgress) {
	key := idx.latestCatalog[card.ID]
	best := idx.progress[key]
	ep := idx.personal.Plays[key].Episode
	if !card.Live && len(idx.byWork) > 0 {
		for _, w := range idx.workProgress(cardDetailIdentity(*card)) {
			for n, p := range w.episodes {
				if latest := mergeWatchProgress(best, p); latest.MediaKey != best.MediaKey {
					best = latest
					ep = vfs.CatalogEpisode{Season: n.season, Episode: n.episode}
				}
			}
		}
	}
	return ep, best
}
