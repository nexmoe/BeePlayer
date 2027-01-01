package library

import (
	"cmp"
	"encoding/json"
	"maps"
	"slices"
	"strconv"
)

func conflictingWork(a, b MediaItem) bool {
	return !workIdentity(a).Compatible(workIdentity(b))
}

func preferWork(a, b Work, ma, mb MediaMetadata) bool {
	if ma.ScrapeEditedAt != mb.ScrapeEditedAt {
		return ma.ScrapeEditedAt > mb.ScrapeEditedAt
	}
	if a.Item.ScrapeLocked != b.Item.ScrapeLocked {
		return a.Item.ScrapeLocked
	}
	if ma.ManualMatch != mb.ManualMatch {
		return ma.ManualMatch
	}
	if (ma.ScrapeLanguage != "") != (mb.ScrapeLanguage != "") {
		return ma.ScrapeLanguage != ""
	}
	if !a.UpdatedAt.Equal(b.UpdatedAt) {
		return a.UpdatedAt.After(b.UpdatedAt)
	}
	return ma.ScrapeLanguage > mb.ScrapeLanguage
}

func preferList[T any](primary, other []T) []T {
	if len(primary) > 0 {
		return primary
	}
	return other
}

// Fill missing fields without replacing a manual choice with a later raw
// catalog header. Scrape coverage is specific to the selected language.
func mergeWorkMetadata(a, b MediaMetadata) MediaMetadata {
	if a.ScrapeEditedAt == b.ScrapeEditedAt {
		a.StillURLs = preferList(a.StillURLs, b.StillURLs)
	}
	a.Genres = preferList(a.Genres, b.Genres)
	a.Countries = preferList(a.Countries, b.Countries)
	a.Directors = preferList(a.Directors, b.Directors)
	a.Cast = preferList(a.Cast, b.Cast)
	a.CastMembers = preferList(a.CastMembers, b.CastMembers)
	a.Status = cmp.Or(a.Status, b.Status)
	a.Tagline = cmp.Or(a.Tagline, b.Tagline)
	a.RuntimeSec = cmp.Or(a.RuntimeSec, b.RuntimeSec)
	a.Ratings = mergeMediaRatings(a.Ratings, b.Ratings, false)
	if a.ScrapeLanguage == b.ScrapeLanguage {
		if a.LogoURL == "" && !a.TMDBLogoChecked && a.ScrapeEditedAt == b.ScrapeEditedAt {
			a.LogoURL, a.TMDBLogoChecked = b.LogoURL, b.TMDBLogoChecked
		}
		a.ScrapedAt = max(a.ScrapedAt, b.ScrapedAt)
		if len(b.SeasonScrapedAt) > 0 {
			stamps := maps.Clone(b.SeasonScrapedAt)
			for n, stamp := range a.SeasonScrapedAt {
				stamps[n] = max(stamps[n], stamp)
			}
			a.SeasonScrapedAt = stamps
		}
		a.ScrapedSeasons = slices.Concat(a.ScrapedSeasons, b.ScrapedSeasons)
		slices.Sort(a.ScrapedSeasons)
		a.ScrapedSeasons = slices.Compact(a.ScrapedSeasons)
	}
	if a.Seasons == nil {
		a.Seasons = make(map[int]SeasonMetadata)
	}
	for n, season := range b.Seasons {
		a.Seasons[n] = mergeSeasonMetadata(a.Seasons[n], season, firstText, "")
	}
	return a
}

func mergeWork(id string, old, in Work, force bool) (Work, bool) {
	a, b := in, old
	ma, mb := DecodeMediaMetadata(in.Item.MetadataJSON), DecodeMediaMetadata(old.Item.MetadataJSON)
	incomingWins := old.ID == "" || force || preferWork(a, b, ma, mb)
	conflict := old.ID != "" && conflictingWork(old.Item, in.Item)
	reset := conflict && incomingWins
	if !incomingWins {
		a, b = b, a
		ma, mb = mb, ma
	}
	if conflict || (!incomingWins && a.Item.ScrapeLocked && !b.Item.ScrapeLocked) {
		b.Item = MediaItem{}
		mb = MediaMetadata{}
		if conflict || b.ID == "" {
			b.Episodes = nil
			b.Translations = nil
		}
	}
	item, other := a.Item, b.Item
	item.ID = id
	item.OriginalTitle = cmp.Or(item.OriginalTitle, other.OriginalTitle)
	item.Year = cmp.Or(item.Year, other.Year)
	item.Overview = cmp.Or(item.Overview, other.Overview)
	item.Creator = cmp.Or(item.Creator, other.Creator)
	item.Rating = cmp.Or(item.Rating, other.Rating)
	item.PosterKey = cmp.Or(item.PosterKey, other.PosterKey)
	item.BackdropKey = cmp.Or(item.BackdropKey, other.BackdropKey)
	item.PosterFallbackURL = cmp.Or(item.PosterFallbackURL, other.PosterFallbackURL)
	item.SourceURL, item.Platform, item.PinyinFull, item.PinyinInitials = "", "", "", ""
	item.scrapePending = false
	ma = mergeWorkMetadata(ma, mb)
	ma.ScrapeDisabled = false
	ma.LocalLogoKey = ""
	ma.CatalogID, ma.PluginTitle, ma.PluginYear, ma.PluginLibrary = "", "", 0, nil
	item.MetadataJSON = EncodeMediaMetadata(ma)
	ids := workIdentity(item).ExternalIDs
	if ids == nil {
		ids = map[string]string{}
	}
	for k, v := range workIdentity(other).ExternalIDs {
		if ids[k] == "" {
			ids[k] = v
		}
	}
	raw, _ := json.Marshal(ids)
	item.ExternalIDsJSON = string(raw)
	item.UpdatedAt = a.UpdatedAt
	aliases := append(slices.Clone(old.Aliases), in.Aliases...)
	slices.Sort(aliases)
	w := Work{ID: id, Item: item, UpdatedAt: a.UpdatedAt, Aliases: slices.Compact(aliases)}
	w.Translations = mergeTranslations(a.Translations, b.Translations)
	if item.Kind == "series" {
		w.Episodes = mergeWorkEpisodes(id, a.Episodes, b.Episodes, nil)
	}
	return w, reset
}

func compareWorkEpisode(a, b Episode) int {
	return cmp.Or(cmp.Compare(a.SeasonNum, b.SeasonNum), cmp.Compare(a.EpisodeNum, b.EpisodeNum))
}

func mergeWorkEpisodes(id string, primary, secondary []Episode, preferSecondary func(int) bool) []Episode {
	type number struct{ season, episode int }
	byNumber := make(map[number]Episode, len(primary))
	for i, list := range [][]Episode{secondary, primary} {
		for _, ep := range list {
			if ep.SeasonNum < 0 || ep.EpisodeNum <= 0 {
				continue
			}
			key := number{ep.SeasonNum, ep.EpisodeNum}
			other, ok := byNumber[key]
			if i == 1 && ok && preferSecondary != nil && preferSecondary(ep.SeasonNum) {
				ep, other = other, ep
			}
			if id != "" {
				ep.SeriesID = id
				ep.ID = libraryID("workepisode", id, strconv.Itoa(ep.SeasonNum), strconv.Itoa(ep.EpisodeNum))
			}
			ep.Title = cmp.Or(ep.Title, other.Title)
			ep.Overview = cmp.Or(ep.Overview, other.Overview)
			ep.StillKey = cmp.Or(ep.StillKey, other.StillKey)
			ep.RuntimeSec = cmp.Or(ep.RuntimeSec, other.RuntimeSec)
			ep.AirDate = cmp.Or(ep.AirDate, other.AirDate)
			byNumber[key] = ep
		}
	}
	var episodes []Episode
	for _, ep := range byNumber {
		episodes = append(episodes, ep)
	}
	slices.SortFunc(episodes, compareWorkEpisode)
	return episodes
}
