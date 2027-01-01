package app

import (
	"github.com/nexmoe/BeePlayer/internal/library"
	"github.com/nexmoe/BeePlayer/internal/ui/welcome"
	"github.com/nexmoe/BeePlayer/internal/vfs"
)

// Playback routes have their own IDs. Progress is projected across matching
// works and numbered episodes, including records owned by unavailable sources.
func (idx *welcomeLibraryIndex) detailWatchProgress(target detailIdentity, matches []detailMatch) map[detailEpisodeNumber]library.WatchProgress {
	out := make(map[detailEpisodeNumber]library.WatchProgress)
	add := func(number detailEpisodeNumber, p library.WatchProgress) {
		if p.MediaKey != "" {
			out[number] = mergeWatchProgress(out[number], p)
		}
	}
	for _, state := range idx.workProgress(target) {
		for number, progress := range state.episodes {
			add(number, progress)
		}
	}
	// Preserve exact file and episode IDs even for an item without a year
	// or a public ID. Such an item has no keys in the cross-source lookup.
	addIndexed := func(number detailEpisodeNumber, id string) {
		add(number, idx.progress[id])
		for _, f := range idx.files[id] {
			add(number, idx.progress[f.ID])
			add(number, idx.progress[f.OriginFileID])
		}
	}
	for _, match := range matches {
		if match.meta.Live {
			continue
		}
		if target.Kind == "movie" {
			addIndexed(detailEpisodeNumber{}, match.row.ID)
			continue
		}
		for _, ep := range idx.seriesEpisodes(match.row.ID) {
			if ep.EpisodeNum > 0 {
				addIndexed(detailEpisodeNumber{ep.SeasonNum, ep.EpisodeNum}, ep.ID)
			}
		}
	}
	return out
}

func (idx *welcomeLibraryIndex) catalogWatchProgress(record library.CatalogRecord, view catalogView) map[detailEpisodeNumber]library.WatchProgress {
	id := library.CatalogItemID(record.SourceID, record.Card.ID)
	target := idx.workIdentity(id, catalogDetailIdentity(catalogView{record: record}))
	progress := idx.detailWatchProgress(target, idx.matchingDetailItems(target, id, ""))
	for _, season := range view.seasons {
		if !season.CombinedParts {
			continue
		}
		for _, ep := range view.episodes {
			if ep.Season != season.Number || ep.Episode == 0 {
				continue
			}
			n := detailEpisodeNumber{ep.Season, ep.Episode}
			progress[n] = idx.joinedEpisodeProgress(&view, id, record.SourceID, ep.Path, n, progress[n])
		}
	}
	return progress
}

// Detail, playback and the playlist must agree on which path owns a
// checkpoint. A card may not have the public IDs needed for workProgress.
func (idx *welcomeLibraryIndex) joinedEpisodeProgress(view *catalogView, id, source, path string, n detailEpisodeNumber, p library.WatchProgress) library.WatchProgress {
	if play, ok := idx.personal.Plays[p.MediaKey]; ok && play.Record.SourceID == source && play.Episode.Path != path {
		if view.joinedEpisodePath(play) != path {
			p = library.WatchProgress{}
		}
	}
	key := idx.latestCatalog[id]
	if key != "" && key != p.MediaKey && source == view.record.SourceID {
		play := idx.personal.Plays[key]
		if play.Episode.Season == n.season && play.Episode.Episode == n.episode && play.Episode.Path != path && view.joinedEpisodePath(play) == path {
			p = mergeWatchProgress(p, idx.progress[key])
		}
	}
	return p
}

func (idx *welcomeLibraryIndex) indexedWatchForFile(file library.MediaFile) library.WatchProgress {
	itemID := file.ItemID
	number := detailEpisodeNumber{}
	if ep := idx.lookupEpisode(file.EpisodeID); ep != nil {
		if ep.EpisodeNum <= 0 {
			return idx.progress[ep.ID]
		}
		itemID, number = ep.SeriesID, detailEpisodeNumber{ep.SeasonNum, ep.EpisodeNum}
	}
	if item := idx.itemByID[itemID]; item != nil {
		target := idx.workIdentity(itemID, itemDetailIdentity(*item))
		meta := library.DecodeMediaMetadata(item.MetadataJSON)
		matches := idx.matchingDetailItems(target, item.ID, "")
		matches = append(matches, detailMatch{row: *item, meta: meta})
		return idx.detailWatchProgress(target, matches)[number]
	}
	return library.WatchProgress{}
}

func catalogEpisodeWatch(kind string, ep vfs.CatalogEpisode, progress map[detailEpisodeNumber]library.WatchProgress) library.WatchProgress {
	if kind == "movie" {
		return progress[detailEpisodeNumber{}]
	}
	return progress[detailEpisodeNumber{ep.Season, ep.Episode}]
}

func applyEpisodeWatch(ep *welcome.Episode, p library.WatchProgress) {
	ep.Progress = mediaDuration(p.PositionSec)
	if p.DurationSec > 0 {
		ep.Runtime = mediaDuration(p.DurationSec)
	}
	ep.Watched, ep.LastPlayedAt = p.Watched, p.LastPlayedAt
}

func (idx *welcomeLibraryIndex) applyDetailWatch(d *welcome.MediaDetail, progress map[detailEpisodeNumber]library.WatchProgress, view catalogView) {
	if d.Live {
		return
	}
	if d.Kind == welcome.MediaMovie {
		p := mergeWatchProgress(idx.progress[idx.latestCatalog[d.ID]], progress[detailEpisodeNumber{}])
		if p.MediaKey != "" {
			d.Watched, d.Unwatched = p.Watched, !p.Watched
			d.Position, d.MediaCard.Position = mediaDuration(p.PositionSec), mediaDuration(p.PositionSec)
			d.ProgressDur = mediaDuration(p.DurationSec)
		}
		return
	}
	if d.Kind != welcome.MediaSeries {
		return
	}
	var newest library.WatchProgress
	latest := d.ResumeEpisode
	if latest != nil {
		newest = idx.progress[latest.ID]
	}
	d.UnwatchedCount = 0
	for i := range d.Seasons {
		for j := range d.Seasons[i].Episodes {
			ep := &d.Seasons[i].Episodes[j]
			n := detailEpisodeNumber{ep.SeasonNum, ep.EpisodeNum}
			shared := progress[n]
			if d.Seasons[i].CombinedParts && ep.EpisodeNum > 0 {
				shared = idx.joinedEpisodeProgress(&view, d.ID, ep.SourceID, ep.RemotePath, n, shared)
			}
			p := mergeWatchProgress(idx.progress[ep.ID], shared)
			if p.MediaKey != "" {
				applyEpisodeWatch(ep, p)
				// Replace a synthetic history row even when the checkpoint time
				// is identical and the joined episode now uses another path.
				resume := latest != nil && (ep.ID == latest.ID || d.Seasons[i].CombinedParts && p.MediaKey == latest.ID)
				if ep.PlayURL != "" && (newest.MediaKey == "" || p.LastPlayedAt.After(newest.LastPlayedAt) || resume) {
					newest, latest = p, ep
				}
			}
			if !ep.Watched {
				d.UnwatchedCount++
			}
		}
	}
	if latest != nil && newest.MediaKey != "" {
		d.ResumeEpisode = latest
		d.RemotePath, d.PlayURL = latest.RemotePath, latest.PlayURL
		d.CurrentSeason, d.CurrentEpisode = latest.SeasonNum, latest.EpisodeNum
		d.Position, d.MediaCard.Position = latest.Progress, latest.Progress
		d.ProgressDur = latest.Runtime
	}
}
