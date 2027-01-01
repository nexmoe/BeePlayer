package library

import (
	"maps"
	"net/url"
	"slices"
	"strings"
)

// Older scrapes stored both a source-specific score and an unattributed
// primary score. Replace the primary only when it matches a TVmaze score.
func withoutTVmazeRatings(rating float64, ratings []MediaRating) (float64, []MediaRating) {
	isTVmaze := func(r MediaRating) bool { return strings.EqualFold(strings.TrimSpace(r.Source), TVmazeID) }
	if !slices.ContainsFunc(ratings, isTVmaze) {
		return rating, ratings
	}
	remaining := slices.DeleteFunc(slices.Clone(ratings), isTVmaze)
	if rating <= 0 || !slices.ContainsFunc(ratings, func(r MediaRating) bool {
		return isTVmaze(r) && r.Value == rating
	}) {
		return rating, remaining
	}
	var fallback float64
	for _, r := range remaining {
		if r.Value <= 0 || r.Value > 10 || (r.Scale != 0 && r.Scale != 10) {
			continue
		}
		if r.Value == rating {
			return rating, remaining
		}
		if fallback == 0 {
			fallback = r.Value
		}
	}
	return fallback, remaining
}

func (m *MediaMetadata) removeLegacyTVmazeMetadata(rating float64) (float64, bool) {
	rating, ratings := withoutTVmazeRatings(rating, m.Ratings)
	changed := len(ratings) != len(m.Ratings)
	m.Ratings = ratings
	if strings.Contains(strings.ToLower(m.LogoURL), "tvmaze.com") {
		if u, err := url.Parse(m.LogoURL); err == nil {
			host := strings.ToLower(u.Hostname())
			if host == "tvmaze.com" || strings.HasSuffix(host, ".tvmaze.com") {
				m.LogoURL = ""
				changed = true
			}
		}
	}
	var seasons map[int]SeasonMetadata
	for number, season := range m.Seasons {
		value, scores := withoutTVmazeRatings(season.Rating, season.Ratings)
		if len(scores) == len(season.Ratings) {
			continue
		}
		if seasons == nil {
			seasons = maps.Clone(m.Seasons)
		}
		season.Rating, season.Ratings = value, scores
		seasons[number] = season
	}
	if seasons != nil {
		m.Seasons = seasons
	}
	return rating, changed || seasons != nil
}

func (item *MediaItem) removeLegacyTVmazeMetadata() {
	// Scraped provider IDs and CDN hosts are lowercase. Skip unrelated rows.
	if !strings.Contains(item.MetadataJSON, TVmazeID) {
		return
	}
	meta := DecodeMediaMetadata(item.MetadataJSON)
	if rating, changed := meta.removeLegacyTVmazeMetadata(item.Rating); changed {
		item.Rating, item.MetadataJSON = rating, EncodeMediaMetadata(meta)
	}
}

func (w *Work) removeLegacyTVmazeMetadata() {
	w.Item.removeLegacyTVmazeMetadata()
	var cleaned map[string]WorkTranslation
	for language, translation := range w.Translations {
		if _, changed := translation.Metadata.removeLegacyTVmazeMetadata(0); !changed {
			continue
		}
		if cleaned == nil {
			cleaned = maps.Clone(w.Translations)
		}
		cleaned[language] = translation
	}
	if cleaned != nil {
		w.Translations = cleaned
	}
}
