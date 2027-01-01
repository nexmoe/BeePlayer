package library

import (
	"cmp"
	"encoding/json"
	"maps"
	"slices"
)

// WorkTranslation contains only display fields and coverage. Work and episode
// IDs, provider selection and user locks belong to the shared work.
type WorkTranslation struct {
	Title         string        `json:"title"`
	OriginalTitle string        `json:"originalTitle,omitempty"`
	Overview      string        `json:"overview,omitempty"`
	Creator       string        `json:"creator,omitempty"`
	PosterKey     string        `json:"posterKey,omitempty"`
	BackdropKey   string        `json:"backdropKey,omitempty"`
	Metadata      MediaMetadata `json:"metadata"`
	Episodes      []Episode     `json:"episodes,omitempty"`
}

func translationMetadata(m MediaMetadata) MediaMetadata {
	m.CatalogID, m.PluginTitle, m.PluginYear, m.PluginLibrary = "", "", 0, nil
	m.ManualMatch, m.ManualProvider, m.ManualExternalID, m.ScrapeEditedAt = false, "", "", 0
	m.ScrapeDisabled = false
	m.LocalLogoKey = ""
	return m
}

// A fresh scrape or a pre-translation sync record only has the primary item.
// Never re-seed a stored translation when only the work's edit time changes.
func (w *Work) seedTranslations() {
	if len(w.Translations) > 0 {
		return
	}
	m := DecodeMediaMetadata(w.Item.MetadataJSON)
	if m.ScrapeLanguage == "" {
		return
	}
	m = translationMetadata(m)
	if m.ScrapedAt == 0 {
		m.ScrapedAt = timeValue(w.UpdatedAt)
	}
	if m.SeasonScrapedAt == nil && len(m.ScrapedSeasons) > 0 {
		m.SeasonScrapedAt = map[int]int64{}
	}
	for _, n := range m.ScrapedSeasons {
		if m.SeasonScrapedAt[n] == 0 {
			m.SeasonScrapedAt[n] = m.ScrapedAt
		}
	}
	// The source row may still hold fallback text for untouched seasons
	// from its previous language. Only stamp seasons actually requested.
	covers := func(n int) bool {
		return len(m.SeasonScrapedAt) == 0 || m.SeasonScrapedAt[n] != 0
	}
	maps.DeleteFunc(m.Seasons, func(n int, _ SeasonMetadata) bool { return !covers(n) })
	t := WorkTranslation{
		Title: w.Item.Title, OriginalTitle: w.Item.OriginalTitle, Overview: w.Item.Overview,
		Creator: w.Item.Creator, PosterKey: w.Item.PosterKey, BackdropKey: w.Item.BackdropKey, Metadata: m,
	}
	if w.Item.Kind == "series" {
		for _, e := range w.Episodes {
			// An indexed scrape carries all the original files, including seasons
			// that the provider did not translate in this request.
			if e.SeasonNum < 0 || e.EpisodeNum <= 0 || !covers(e.SeasonNum) {
				continue
			}
			e.ID, e.SeriesID = "", ""
			t.Episodes = append(t.Episodes, e)
		}
		slices.SortFunc(t.Episodes, compareWorkEpisode)
	}
	w.Translations = map[string]WorkTranslation{m.ScrapeLanguage: t}
}

// Localized returns a view without mutating cached snapshots. A miss retains
// the fallback language so callers can distinguish it from a cache hit.
func (w Work) Localized(language string) Work {
	t, ok := w.Translations[language]
	if !ok {
		return w
	}
	item := &w.Item
	item.Title, item.SortTitle = t.Title, t.Title
	item.OriginalTitle = cmp.Or(t.OriginalTitle, item.OriginalTitle)
	item.Overview, item.Creator = t.Overview, t.Creator
	item.PosterKey, item.BackdropKey = cmp.Or(t.PosterKey, item.PosterKey), cmp.Or(t.BackdropKey, item.BackdropKey)
	m, shared := t.Metadata, DecodeMediaMetadata(item.MetadataJSON)
	m.ManualMatch, m.ManualProvider, m.ManualExternalID, m.ScrapeEditedAt = shared.ManualMatch, shared.ManualProvider, shared.ManualExternalID, shared.ScrapeEditedAt
	if item.Kind == "series" {
		// Preserve all route keys and non-translated facts, including the
		// season-specific IDs needed to request missing translations.
		if len(shared.Seasons) > 0 {
			m.Seasons = maps.Clone(m.Seasons)
			if m.Seasons == nil {
				m.Seasons = map[int]SeasonMetadata{}
			}
			for n, s := range shared.Seasons {
				base := SeasonMetadata{Number: s.Number, OriginalTitle: s.OriginalTitle, Year: s.Year, AirDate: s.AirDate,
					PosterURL: s.PosterURL, BackdropURL: s.BackdropURL, Rating: s.Rating, Ratings: s.Ratings, RuntimeSec: s.RuntimeSec, ExternalIDs: s.ExternalIDs}
				m.Seasons[n] = mergeSeasonMetadata(m.Seasons[n], base, firstText, "")
			}
		}
		w.Episodes = overlayTranslationEpisodes(w.Episodes, t.Episodes)
	}
	item.MetadataJSON = EncodeMediaMetadata(m)
	return w
}

// ApplyLocalizedEpisodes overlays translated episode titles and stills onto
// lazily loaded base work episodes without mutating the caller's slice.
func (w Work) ApplyLocalizedEpisodes(language string) Work {
	if w.Item.Kind != "series" || len(w.Episodes) == 0 {
		return w
	}
	t, ok := w.Translations[language]
	if !ok {
		return w
	}
	w.Episodes = overlayTranslationEpisodes(w.Episodes, t.Episodes)
	return w
}

func overlayTranslationEpisodes(base, translated []Episode) []Episode {
	if len(base) == 0 {
		return base
	}
	// Both lists are sorted by season and episode. Overlay in one pass,
	// leaving the immutable snapshot and its work episode IDs intact.
	out := slices.Clone(base)
	j := 0
	for i := range out {
		e := &out[i]
		for j < len(translated) && compareWorkEpisode(translated[j], *e) < 0 {
			j++
		}
		e.Title, e.Overview = "", ""
		if j < len(translated) && compareWorkEpisode(translated[j], *e) == 0 {
			tr := translated[j]
			e.Title, e.Overview = tr.Title, tr.Overview
			e.StillKey = cmp.Or(tr.StillKey, e.StillKey)
		}
	}
	return out
}

func mergeTranslations(a, b map[string]WorkTranslation) map[string]WorkTranslation {
	if len(b) == 0 {
		return a
	}
	if len(a) == 0 {
		return b
	}
	out := maps.Clone(a)
	for lang, t := range b {
		current, ok := out[lang]
		if !ok {
			out[lang] = t
			continue
		}
		if current.Metadata.ScrapedAt < t.Metadata.ScrapedAt {
			current, t = t, current
		}
		// A newer series header does not imply a newer translation for every season.
		preferOther := func(n int) bool { return t.Metadata.SeasonScrapedAt[n] > current.Metadata.SeasonScrapedAt[n] }
		current.Episodes = mergeWorkEpisodes("", current.Episodes, t.Episodes, preferOther)
		current.Metadata.Seasons = maps.Clone(current.Metadata.Seasons)
		for n, s := range t.Metadata.Seasons {
			if old, ok := current.Metadata.Seasons[n]; ok && preferOther(n) {
				current.Metadata.Seasons[n] = mergeSeasonMetadata(s, old, firstText, lang)
			}
		}
		current.Metadata = mergeWorkMetadata(current.Metadata, t.Metadata)
		current.OriginalTitle = cmp.Or(current.OriginalTitle, t.OriginalTitle)
		current.Overview = cmp.Or(current.Overview, t.Overview)
		current.Creator = cmp.Or(current.Creator, t.Creator)
		current.PosterKey = cmp.Or(current.PosterKey, t.PosterKey)
		current.BackdropKey = cmp.Or(current.BackdropKey, t.BackdropKey)
		out[lang] = current
	}
	return out
}

// WorkAddsTranslations lets the sync engine merge an older envelope that
// contains an unseen language or season. A lock edit alone is not a scrape.
func WorkAddsTranslations(current, incoming []byte) bool {
	var old, next Work
	if json.Unmarshal(current, &old) != nil || json.Unmarshal(incoming, &next) != nil || old.ID != next.ID || conflictingWork(old.Item, next.Item) {
		return false
	}
	old.seedTranslations()
	next.seedTranslations()
	for lang, t := range next.Translations {
		got, ok := old.Translations[lang]
		if !ok || t.Metadata.ScrapedAt > got.Metadata.ScrapedAt {
			return true
		}
		for _, season := range t.Metadata.ScrapedSeasons {
			if !slices.Contains(got.Metadata.ScrapedSeasons, season) {
				return true
			}
		}
		for season, stamp := range t.Metadata.SeasonScrapedAt {
			if stamp > got.Metadata.SeasonScrapedAt[season] {
				return true
			}
		}
		// Devices can index different files even in the same season.
		for _, ep := range t.Episodes {
			i, ok := slices.BinarySearchFunc(got.Episodes, ep, compareWorkEpisode)
			if !ok || ep.Title != "" && got.Episodes[i].Title == "" || ep.Overview != "" && got.Episodes[i].Overview == "" {
				return true
			}
		}
	}
	return false
}
