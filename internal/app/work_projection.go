package app

import (
	"cmp"
	"context"

	"github.com/nexmoe/BeePlayer/internal/library"
	"github.com/nexmoe/BeePlayer/internal/ui/welcome"
	"github.com/nexmoe/BeePlayer/internal/vfs"
)

// Rebuild only when the library changes. Playback ticks reuse the immutable
// projection. A single-source indexed item already has its metadata in items.
func (idx *welcomeLibraryIndex) loadWorks(ctx context.Context, db *library.DB) error {
	works, err := db.WorkProjectionHeaders(ctx)
	if err != nil {
		return err
	}
	idx.db = db
	idx.workEpCache = new(lazyWorkEpisodeCache)
	idx.workIDs, err = db.WorkAliases(ctx)
	if err != nil {
		return err
	}
	idx.works = make(map[string]*library.Work, len(works))
	for i := range works {
		works[i] = works[i].Localized(idx.language)
		w := &works[i]
		idx.works[w.ID] = w
		for _, a := range w.Aliases {
			idx.works[a] = w
		}
	}
	refs, err := db.CatalogReferences(ctx)
	if err != nil {
		return err
	}
	idx.opened = make(map[string]library.CatalogRecord, len(refs))
	for id, r := range refs {
		w := idx.works[id]
		if w == nil {
			continue
		}
		m := w.Item
		idx.opened[id] = library.CatalogRecord{SourceID: r.SourceID, Card: vfs.CatalogCard{ID: r.ItemID, MediaKind: m.Kind, ExternalIDs: itemDetailIdentity(m).ExternalIDs, PluginMetadata: vfs.PluginMetadata{Title: m.Title, OriginalTitle: m.OriginalTitle, Year: m.Year, Overview: m.Overview, Rating: m.Rating, ArtworkURL: m.PosterKey, BackdropURL: m.BackdropKey}}}
	}
	return nil
}

func (idx *welcomeLibraryIndex) workIdentity(id string, fallback detailIdentity) detailIdentity {
	if w := idx.works[id]; w != nil && w.Item.Kind == fallback.Kind {
		fallback = itemDetailIdentity(w.Item)
	}
	fallback.WorkID = idx.workIDs[id]
	return fallback
}

func (idx *welcomeLibraryIndex) projectWorkCard(c *welcome.MediaCard, language string) {
	if c.Live {
		return
	}
	c.WorkID = idx.workIDs[c.ID]
	w := idx.works[c.ID]
	if w == nil || w.Item.Kind != string(c.Kind) {
		return
	}
	item := w.Item
	c.WorkID = w.ID
	ids := itemDetailIdentity(item).ExternalIDs
	meta := library.DecodeMediaMetadata(item.MetadataJSON)
	if meta.ManualMatch || meta.TMDBLogoChecked || meta.LogoURL != "" {
		c.LogoKey = meta.LogoURL
	}
	if meta.ManualMatch {
		// An explicit rematch supersedes the original listing for series grouping too.
		c.CatalogTitle = ""
		c.Title, c.OriginalTitle, c.Year, c.ExternalIDs = item.Title, item.OriginalTitle, item.Year, ids
		c.Overview, c.PosterKey, c.BackdropKey, c.Rating = item.Overview, item.PosterKey, item.BackdropKey, item.Rating
		c.Genres, c.Status, c.Countries = meta.Genres, meta.Status, meta.Countries
	} else {
		c.OriginalTitle = cmp.Or(c.OriginalTitle, item.OriginalTitle)
		c.Year = cmp.Or(c.Year, item.Year)
		c.ExternalIDs = catalogIDs(c.ExternalIDs, ids)
		c.PosterKey = catalogPoster(c.PosterKey, item.PosterKey)
		c.BackdropKey = cmp.Or(c.BackdropKey, item.BackdropKey)
		c.Rating = cmp.Or(c.Rating, item.Rating)
		if language != "" && language == meta.ScrapeLanguage {
			if idx.canTranslateTitle(c.ID) {
				c.Title = library.LocalizedTitle(language, item.Kind, c.Title, item.Title)
			}
			c.Overview = library.LocalizedText(language, c.Overview, item.Overview)
			c.Genres = library.LocalizedLabels(language, c.Genres, meta.Genres)
		} else {
			c.Overview = cmp.Or(c.Overview, item.Overview)
		}
	}
	for _, alias := range w.Aliases {
		if idx.favorites[alias] {
			c.Favorite = true
			break
		}
	}
}

// Use the same projection on indexed details, cold catalog cards and player
// history. A just-finished foreground scrape can be newer than this snapshot.
func (idx *welcomeLibraryIndex) applyWorkDetail(d *welcome.MediaDetail, view catalogView) {
	w := idx.fullWork(d.ID)
	e := view.enriched
	if w != nil && (e == nil || w.UpdatedAt.After(e.work.UpdatedAt)) {
		e = projectCatalogWork(view, *w)
	}
	// A lock pins the match, not the language. Project outside the catalog
	// mutex and never mutate the entry retained by another open window.
	if view.language != "" && e != nil && e.meta.ScrapeLanguage != view.language {
		if _, ok := e.work.Translations[view.language]; ok {
			e = projectCatalogWork(view, e.work.Localized(view.language))
		} else if e.meta.ScrapeLanguage != "" && !e.meta.ManualMatch && !e.work.Item.ScrapeLocked {
			return
		}
	}
	title := d.Title
	e.apply(d)
	if e != nil && !e.meta.ManualMatch && !idx.canTranslateTitle(d.ID) {
		d.Title = title
	}
}

// Keep file, episode and progress keys attached to their own source. Only the
// display copy used by history, Continue Watching and playback is enriched.
func (idx *welcomeLibraryIndex) canTranslateTitle(id string) bool {
	row := idx.itemByID[id]
	return row == nil || !row.LocalTitle || library.DecodeMediaMetadata(row.MetadataJSON).PluginLibrary != nil
}

func (idx *welcomeLibraryIndex) displayPlayback(row library.PlaybackEntry) library.PlaybackEntry {
	w := idx.works[row.Item.ID]
	if w == nil {
		return row
	}
	m := library.DecodeMediaMetadata(w.Item.MetadataJSON)
	lang := idx.language
	if m.ManualMatch {
		row.Item.Title = w.Item.Title
	} else if m.ScrapeLanguage == lang && idx.canTranslateTitle(row.Item.ID) {
		row.Item.Title = library.LocalizedTitle(lang, row.Item.Kind, row.Item.Title, w.Item.Title)
	}
	row.Item.PosterKey = catalogPoster(row.Item.PosterKey, w.Item.PosterKey)
	row.Item.BackdropKey = cmp.Or(row.Item.BackdropKey, w.Item.BackdropKey)
	if row.Episode == nil || lang != m.ScrapeLanguage && !w.Item.ScrapeLocked {
		return row
	}
	if full := idx.fullWork(row.Item.ID); full != nil {
		w = full
	}
	ep := *row.Episode
	n := library.CatalogWorkSeason(row.Item.Title, ep.SeasonNum)
	for _, e := range w.Episodes {
		if e.SeasonNum != n || e.EpisodeNum != ep.EpisodeNum {
			continue
		}
		label := welcome.Episode{EpisodeNum: ep.EpisodeNum, Title: library.LocalizedText(lang, ep.Title, e.Title)}
		label.EnrichCatalogTitle(e.Title)
		ep.Title, ep.StillKey = label.Title, cmp.Or(e.StillKey, ep.StillKey)
		row.Episode = &ep
		break
	}
	if len(m.Seasons) > 0 {
		row.Item.MetadataJSON = w.Item.MetadataJSON
	}
	return row
}

func (idx *welcomeLibraryIndex) displayCatalogPlayback(play library.CatalogPlayback) library.CatalogPlayback {
	card, ep := &play.Record.Card, &play.Episode
	id := library.CatalogItemID(play.Record.SourceID, card.ID)
	row := idx.displayPlayback(library.PlaybackEntry{
		Item:    library.MediaItem{ID: id, Kind: card.MediaKind, Title: card.Title, PosterKey: card.ArtworkURL, BackdropKey: card.BackdropURL},
		Episode: &library.Episode{Title: ep.Name, SeasonNum: ep.Season, EpisodeNum: ep.Episode, StillKey: ep.ArtworkURL},
	})
	card.Title, card.ArtworkURL, card.BackdropURL = row.Item.Title, row.Item.PosterKey, row.Item.BackdropKey
	ep.Name, ep.ArtworkURL = row.Episode.Title, row.Episode.StillKey
	return play
}
