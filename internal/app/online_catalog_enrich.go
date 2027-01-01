package app

import (
	"cmp"
	"context"
	"encoding/json"
	"maps"
	"slices"
	"strings"

	"github.com/nexmoe/BeePlayer/internal/catalog"
	"github.com/nexmoe/BeePlayer/internal/catalog/streaming"
	"github.com/nexmoe/BeePlayer/internal/library"
	"github.com/nexmoe/BeePlayer/internal/ui/welcome"
)

const catalogEnrichmentLimit = 64

// The in-memory layer owns job lifetimes and projections only. Work owns
// scraped fields, manual corrections and locks, even after cache eviction.
type catalogEnricher struct {
	jobs  map[detailScrapeKey]*detailScrapeJob
	works map[string]*catalogEnrichment
}
type catalogEnrichment struct {
	source  catalog.Source
	work    library.Work
	meta    library.MediaMetadata
	display detailLibraryMetadata
}

func (c *catalogEnricher) invalidateEnrichmentLocked(matches func(catalog.Source) bool) {
	maps.DeleteFunc(c.works, func(_ string, w *catalogEnrichment) bool { return matches(w.source) })
	for key, job := range c.jobs {
		if matches(job.source) {
			if job.cancel != nil {
				job.cancel()
			}
			delete(c.jobs, key)
		}
	}
}

func (c *catalogEnricher) enrichmentLocked(source catalog.Source, id, language string) *catalogEnrichment {
	if w := c.works[id]; w != nil && w.source == source {
		_, translated := w.work.Translations[language]
		if translated || w.work.Item.ScrapeLocked || w.meta.ManualMatch || w.meta.ScrapeLanguage == "" || w.meta.ScrapeLanguage == language {
			return w
		}
	}
	return c.previewEnrichmentLocked(source, id, language)
}

func (c *catalogEnricher) previewEnrichmentLocked(source catalog.Source, id, language string) *catalogEnrichment {
	for k, job := range c.jobs {
		if job.preview == nil || job.cancel == nil || k.language != language || job.source != source {
			continue
		}
		if k.id == id || slices.Contains(job.aliases, id) {
			return job.preview
		}
	}
	return nil
}

func (s *catalogState) enrichment(source catalog.Source, id, language string) *catalogEnrichment {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.enrichmentLocked(source, id, language)
}

func (s *catalogState) previewEnrichment(source catalog.Source, id, language string) *catalogEnrichment {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.previewEnrichmentLocked(source, id, language)
}

func (s *catalogState) indexedPreview(id, workID, language string) *catalogEnrichment {
	s.mu.Lock()
	defer s.mu.Unlock()
	for k, job := range s.jobs {
		if job.preview == nil || job.cancel == nil || k.language != language {
			continue
		}
		if k.id == id || (workID != "" && k.id == workID) || slices.Contains(job.aliases, id) {
			return job.preview
		}
	}
	return nil
}

func (c *catalogEnricher) rememberWorkLocked(id string, entry *catalogEnrichment) {
	if c.works == nil {
		c.works = make(map[string]*catalogEnrichment)
	}
	if current := c.works[id]; current != nil && current.source == entry.source && current.work.UpdatedAt.After(entry.work.UpdatedAt) {
		return
	}
	if len(c.works) >= catalogEnrichmentLimit && c.works[id] == nil {
		var oldest string
		for k, w := range c.works {
			if oldest == "" || w.work.UpdatedAt.Before(c.works[oldest].work.UpdatedAt) {
				oldest = k
			}
		}
		delete(c.works, oldest)
	}
	c.works[id] = entry
}

// Reuse the indexed detail projection, while preserving the source's own
// routes, episode numbering and non-placeholder titles.
func projectCatalogWork(view catalogView, work library.Work) *catalogEnrichment {
	item := work.Item
	meta := library.DecodeMediaMetadata(item.MetadataJSON)
	ids := itemDetailIdentity(item).ExternalIDs
	episodes := work.Episodes
	if len(view.seasons) == 0 && view.defaultSeason == 0 && len(view.episodes) > 0 {
		local := view.episodes[0].Season
		if actual := library.CatalogWorkSeason(view.record.Card.Title, local); actual != local {
			episodes = nil
			for _, ep := range work.Episodes {
				if ep.SeasonNum == actual {
					ep.SeasonNum = local
					episodes = append(episodes, ep)
				}
			}
			season := meta.Seasons[actual]
			season.Number = local
			meta.Seasons = map[int]library.SeasonMetadata{local: season}
		}
	}
	idx := welcomeLibraryIndex{episodes: map[string][]library.Episode{item.ID: episodes}}
	display := idx.libraryDetailMetadata([]detailMatch{{row: item, meta: meta, ids: ids}}, item.Kind == "series")
	return &catalogEnrichment{source: view.source, work: work, meta: meta, display: display}
}

func projectIndexedWork(source catalog.Source, work library.Work) *catalogEnrichment {
	item := work.Item
	meta := library.DecodeMediaMetadata(item.MetadataJSON)
	ids := itemDetailIdentity(item).ExternalIDs
	idx := welcomeLibraryIndex{episodes: map[string][]library.Episode{item.ID: work.Episodes}}
	display := idx.libraryDetailMetadata([]detailMatch{{row: item, meta: meta, ids: ids}}, item.Kind == "series")
	return &catalogEnrichment{source: source, work: work, meta: meta, display: display}
}

func catalogScrapeInput(v catalogView, number int, metadata detailLibraryMetadata, language string) library.CatalogScrape {
	card := v.record.Card
	ids, _ := json.Marshal(catalogIDs(card.ExternalIDs, metadata.header.ExternalIDs))
	input := library.CatalogScrape{
		Item:     library.MediaItem{Kind: card.MediaKind, Title: card.Title, OriginalTitle: card.OriginalTitle, Year: card.Year, LocalTitle: true, ExternalIDsJSON: string(ids)},
		Language: language, Primary: v.defaultSeason == 0 || v.defaultSeason == number,
	}
	input.Season.Number = number
	if card.MediaKind == "series" && len(v.seasons) == 0 && v.defaultSeason == 0 && number <= 1 {
		input.Season.Number = library.CatalogWorkSeason(card.Title, number)
	}
	for _, s := range v.seasons {
		if s.Number == number {
			input.Season = s
		}
		if s.Number == 1 {
			input.FirstYear = s.Year
		}
	}
	input.Season.ExternalIDs = catalogIDs(input.Season.ExternalIDs, metadata.seasons[input.Season.Number].ExternalIDs)
	if card.MediaKind == "series" {
		for _, ep := range v.episodes {
			if ep.Season != number {
				continue
			}
			// The catalog count includes playable specials. The regular
			// season scraper cannot satisfy a request for an extra row.
			if ep.Special {
				input.Season.EpisodeCount = max(0, input.Season.EpisodeCount-1)
				continue
			}
			input.Episodes = append(input.Episodes, library.Episode{SeasonNum: input.Season.Number, EpisodeNum: ep.Episode})
		}
	}
	return input
}

func (c *catalogEnricher) prepareEnrichmentLocked(a *Application, id string, v catalogView, number int, metadata detailLibraryMetadata, refresh bool) func(context.Context) {
	card := v.record.Card
	if card.Live || (card.MediaKind != "series" && card.MediaKind != "movie") || a.Library == nil || a.Library.ScrapeQueue == nil {
		return nil
	}
	language := a.scrapeLanguage()
	if card.MediaKind == "movie" {
		number = 0
	}
	input := catalogScrapeInput(v, number, metadata, language)
	var saved *catalogEnrichment
	// Old text cannot satisfy a new locale, but its verified IDs still can.
	if entry := c.works[id]; entry != nil && entry.source == v.source {
		saved = entry
	}
	if saved != nil {
		ids := catalogIDs(card.ExternalIDs, metadata.header.ExternalIDs, saved.display.header.ExternalIDs)
		seasonIDs := saved.display.seasons[number].ExternalIDs
		input.Season.ExternalIDs = catalogIDs(input.Season.ExternalIDs, seasonIDs)
		if saved.meta.ManualMatch {
			// Provider-supplied season IDs must not override a manual correction.
			input.Season.ExternalIDs = maps.Clone(seasonIDs)
			ids = maps.Clone(saved.display.header.ExternalIDs)
			input.Item.Title = saved.work.Item.Title
			input.Item.OriginalTitle = saved.work.Item.OriginalTitle
			input.Item.Year = saved.work.Item.Year
		}
		// An unlocked manual match pins the identity, not the language.
		// Carry the original edit timestamp so a newer edit still wins.
		if saved.meta.ScrapeEditedAt != 0 || saved.meta.ManualMatch {
			input.Item.MetadataJSON = library.EncodeMediaMetadata(library.MediaMetadata{
				ScrapeEditedAt: saved.meta.ScrapeEditedAt, ManualMatch: saved.meta.ManualMatch,
				ManualProvider: saved.meta.ManualProvider, ManualExternalID: saved.meta.ManualExternalID,
			})
		}
		raw, _ := json.Marshal(ids)
		input.Item.ExternalIDsJSON = string(raw)
	}
	b := welcomeLibrary{welcomeBridge{app: a}}
	r := detailScrapeRequest{id: id, language: language, season: input.Season.Number, count: input.Season.EpisodeCount, episodes: input.Episodes,
		metadata: metadata, source: v.source, view: &v,
		run: func(ctx context.Context) (library.Work, error) { return b.scrapeCatalogWork(ctx, v, input) },
	}
	if saved != nil {
		r.saved = saved.work
	}
	return c.prepareDetailScrapeLocked(a, r, refresh)
}

func (e *catalogEnrichment) apply(d *welcome.MediaDetail) {
	if e == nil || d.Live || (d.Kind != welcome.MediaMovie && d.Kind != welcome.MediaSeries) {
		return
	}
	d.WorkID = e.work.ID
	if e.meta.ScrapeEditedAt > 0 {
		d.ScrapeLocked = e.work.Item.ScrapeLocked
	} else {
		d.ScrapeLocked = d.ScrapeLocked || e.work.Item.ScrapeLocked
	}
	h := e.display.header
	if e.meta.ManualMatch || e.meta.TMDBLogoChecked || h.LogoKey != "" {
		d.LogoKey = h.LogoKey
	}
	if d.CatalogID != "" || !e.work.Item.LocalTitle {
		d.Title = library.LocalizedTitle(e.meta.ScrapeLanguage, string(d.Kind), d.Title, e.work.Item.Title)
	}
	if e.meta.ManualMatch {
		d.Title = e.work.Item.Title
		d.OriginalTitle = h.OriginalTitle
		d.Year = e.work.Item.Year
		d.ExternalIDs = nil
		d.Rating, d.Ratings = e.work.Item.Rating, nil
		d.Overview, d.Tagline = h.Overview, h.Tagline
		d.PosterKey, d.BackdropKey = h.PosterKey, h.BackdropKey
		if d.Kind == welcome.MediaMovie {
			d.Stills = slices.Clone(h.Stills)
		}
		d.Runtime = h.Runtime
		d.Genres, d.Countries, d.Directors, d.Cast, d.CastMembers = nil, nil, nil, nil, nil
		d.Status = h.Status
	}
	if len(d.Ratings) == 0 && d.Rating > 0 && d.ExternalIDs[library.DoubanID] != "" {
		d.Ratings = []welcome.MediaRating{{Source: library.DoubanID, Value: d.Rating, Scale: 10}}
	}
	e.display.apply(d, e.meta.ScrapeLanguage)
	tmdb := h.ExternalIDs[library.TMDBID] != ""
	if tmdb {
		d.BackdropKey = cmp.Or(originalTMDBArt(h.BackdropKey), d.BackdropKey)
		d.CastMembers = slices.Clone(d.CastMembers)
		for i := range d.CastMembers {
			d.CastMembers[i].ProfileKey = originalTMDBArt(d.CastMembers[i].ProfileKey)
		}
	}
	for i := range d.Seasons {
		s := &d.Seasons[i]
		if _, ok := e.display.seasons[s.Number]; !ok && !slices.Contains(e.meta.ScrapedSeasons, s.Number) {
			continue
		}
		s.PosterKey = cmp.Or(s.PosterKey, d.PosterKey)
		s.BackdropKey = cmp.Or(s.BackdropKey, d.BackdropKey)
		if tmdb {
			s.BackdropKey = cmp.Or(d.BackdropKey, s.BackdropKey)
			for i := range s.Episodes {
				s.Episodes[i].StillKey = originalTMDBArt(s.Episodes[i].StillKey)
			}
		}
		s.CastMembers = mergeDetailCast(e.meta.ScrapeLanguage, s.CastMembers, d.CastMembers)
		if tmdb {
			s.CastMembers = slices.Clone(s.CastMembers)
			for i := range s.CastMembers {
				s.CastMembers[i].ProfileKey = originalTMDBArt(s.CastMembers[i].ProfileKey)
			}
		}
	}
}
func originalTMDBArt(raw string) string {
	return strings.Replace(strings.Replace(raw, "/w780/", "/original/", 1), "/w342/", "/original/", 1)
}

func catalogIDs(current map[string]string, sources ...map[string]string) map[string]string {
	out := maps.Clone(current)
	if out == nil {
		out = make(map[string]string)
	}
	for _, src := range sources {
		for k, v := range src {
			if v != "" && out[k] == "" {
				out[k] = v
			}
		}
	}
	return out
}

func normalizeDetailCastRole(role string) string {
	switch strings.ToLower(strings.TrimSpace(role)) {
	case "actor", "actress", "cast":
		return "cast"
	case "director":
		return "director"
	default:
		return strings.TrimSpace(role)
	}
}

func detailCastHasPortrait(src []welcome.CastMember) bool {
	return slices.ContainsFunc(src, func(cm welcome.CastMember) bool {
		return strings.TrimSpace(cm.ProfileKey) != ""
	})
}

func mergeDetailCast(language string, existing, incoming []welcome.CastMember) []welcome.CastMember {
	if len(incoming) == 0 {
		return existing
	}
	name := func(cm welcome.CastMember) string { return cm.Name }
	if library.PreferLocalizedCredits(language, existing, incoming, name) {
		existing, incoming = incoming, existing
	}
	primaryLocalized := library.PreferLocalizedCredits(language, incoming, existing, name)
	out := slices.Clone(existing)
	for i := range out {
		out[i].Role = normalizeDetailCastRole(out[i].Role)
	}
	in := slices.Clone(incoming)
	for i := range in {
		in[i].Role = normalizeDetailCastRole(in[i].Role)
	}
	if len(out) > 0 && !primaryLocalized && !detailCastHasPortrait(out) && detailCastHasPortrait(in) {
		return mergeDetailCast(language, in, out)
	}
	for _, cm := range in {
		if cm.Name == "" {
			continue
		}
		i := slices.IndexFunc(out, func(p welcome.CastMember) bool { return strings.EqualFold(p.Name, cm.Name) })
		if i < 0 {
			if !primaryLocalized {
				out = append(out, cm)
			}
		} else {
			out[i].ProfileKey = cmp.Or(out[i].ProfileKey, cm.ProfileKey)
			out[i].Character = library.LocalizedText(language, out[i].Character, cm.Character)
			out[i].Role = cmp.Or(out[i].Role, cm.Role)
		}
	}
	return out
}

func catalogPoster(current, incoming string) string {
	if incoming != "" && (current == "" || streaming.IsPosterURL(current) || catalogThumbnail(current) && !catalogThumbnail(incoming)) {
		return incoming
	}
	return current
}

func catalogThumbnail(raw string) bool {
	return strings.Contains(raw, "/w342/") || strings.Contains(raw, "/w500/") ||
		strings.Contains(raw, "/thumb/") || strings.Contains(raw, "/small/") || strings.Contains(raw, "/600x600bb") ||
		strings.Contains(raw, "/s_ratio_poster/") || strings.Contains(raw, "/m_ratio_poster/") ||
		strings.Contains(raw, "qnmob3-sign.doubanio.com")
}
