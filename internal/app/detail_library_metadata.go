package app

import (
	"cmp"
	"maps"
	"slices"

	"github.com/nexmoe/BeePlayer/internal/library"
	"github.com/nexmoe/BeePlayer/internal/ui/welcome"
)

type detailLibraryMetadata struct {
	language                  string
	localizedMerge            bool
	header                    welcome.MediaDetail
	seasons                   map[int]welcome.Season
	episodes                  map[detailEpisodeNumber]welcome.Episode
	locked                    bool
	legacyPortraitlessCast    bool
	legacyPortraitlessSeasons map[int]bool
	legacyHeaderCredits       bool
	legacySeasonCredits       map[int]bool
}

func (idx *welcomeLibraryIndex) libraryDetailMetadata(matches []detailMatch, series bool) detailLibraryMetadata {
	var out detailLibraryMetadata
	if series {
		out.seasons = make(map[int]welcome.Season)
		out.episodes = make(map[detailEpisodeNumber]welcome.Episode)
	}
	for _, match := range matches {
		row, meta := match.row, match.meta
		if out.header.Overview == "" {
			out.language, out.localizedMerge = meta.ScrapeLanguage, meta.LocalizedMerge
		}
		out.locked = out.locked || row.ScrapeLocked
		if slices.ContainsFunc(meta.CastMembers, func(cm library.CastMember) bool { return cm.Role == "Actor" }) {
			out.legacyPortraitlessCast = true
		}
		out.legacyHeaderCredits = out.legacyHeaderCredits || library.NeedsLocalizedCredits("en", meta.LocalizedCredits, meta.Directors, meta.Cast, meta.CastMembers)
		mergeLibraryHeader(&out.header, welcome.MediaDetail{
			MediaCard: welcome.MediaCard{
				OriginalTitle: row.OriginalTitle, Year: row.Year, PosterKey: row.PosterKey, BackdropKey: row.BackdropKey, LogoKey: meta.LogoURL,
				Rating: row.Rating, Ratings: welcomeRatings(meta.Ratings),
			},
			Overview: row.Overview, Tagline: meta.Tagline, Stills: meta.StillURLs, Runtime: mediaDuration(meta.RuntimeSec),
			Status: meta.Status, Genres: meta.Genres, Countries: meta.Countries, Directors: meta.Directors,
			Cast: meta.Cast, CastMembers: welcomeCastMembers(meta.CastMembers), ExternalIDs: match.ids,
		}, "")
		if !series {
			continue
		}
		for number, sm := range meta.Seasons {
			if slices.ContainsFunc(sm.CastMembers, func(cm library.CastMember) bool { return cm.Role == "Actor" }) {
				if out.legacyPortraitlessSeasons == nil {
					out.legacyPortraitlessSeasons = make(map[int]bool)
				}
				out.legacyPortraitlessSeasons[number] = true
			}
			s := out.seasons[number]
			if library.NeedsLocalizedCredits("en", sm.LocalizedCredits, sm.Directors, sm.Cast, sm.CastMembers) {
				if out.legacySeasonCredits == nil {
					out.legacySeasonCredits = make(map[int]bool)
				}
				out.legacySeasonCredits[number] = true
			}
			mergeLibrarySeason(&s, indexedSeasonMetadata(number, sm), "")
			out.seasons[number] = s
		}
		for _, row := range idx.seriesEpisodes(row.ID) {
			key := detailEpisodeNumber{row.SeasonNum, row.EpisodeNum}
			ep := out.episodes[key]
			ep.SeasonNum, ep.EpisodeNum = row.SeasonNum, row.EpisodeNum
			mergeLibraryEpisode(&ep, welcome.Episode{
				Title: row.Title, Overview: row.Overview, StillKey: row.StillKey, AirDate: row.AirDate, Runtime: mediaDuration(row.RuntimeSec),
			}, out.seasons[row.SeasonNum], out.header)
			ep.Title = cmp.Or(ep.Title, row.Title)
			out.episodes[key] = ep
		}
	}
	return out
}

func (m detailLibraryMetadata) validFor(language string, season int) bool {
	source := library.MediaMetadata{ScrapeLanguage: m.language, LocalizedMerge: m.localizedMerge}
	return !source.NeedsLocalization(language, m.header.Overview) &&
		(language != "en-US" || !m.legacyHeaderCredits && !m.legacySeasonCredits[season])
}

func (m detailLibraryMetadata) completeHeader() bool {
	h := m.header
	if m.legacyPortraitlessCast && len(h.CastMembers) > 0 && !detailCastHasPortrait(h.CastMembers) {
		return false
	}
	return library.ScrapeHeaderComplete(h.PosterKey, h.BackdropKey, h.Overview, len(h.CastMembers), h.ExternalIDs)
}

func (m detailLibraryMetadata) completeSeason(number int, expected []int, count int) bool {
	if m.legacyPortraitlessSeasons[number] && len(m.seasons[number].CastMembers) > 0 && !detailCastHasPortrait(m.seasons[number].CastMembers) {
		return false
	}
	hasMetadata := func(ep welcome.Episode) bool {
		return library.ScrapeEpisodeComplete(ep.StillKey, ep.Title, ep.Overview, ep.AirDate)
	}
	found := 0
	for key, ep := range m.episodes {
		if key.season != number {
			continue
		}
		if !hasMetadata(ep) {
			return false
		}
		found++
	}
	if found == 0 || found < count {
		return false
	}
	for _, episode := range expected {
		if !hasMetadata(m.episodes[detailEpisodeNumber{number, episode}]) {
			return false
		}
	}
	return true
}

func (m detailLibraryMetadata) apply(d *welcome.MediaDetail, language string) {
	if language != "" {
		d.Overview = library.LocalizedText(language, d.Overview, m.header.Overview)
		d.Tagline = library.LocalizedText(language, d.Tagline, m.header.Tagline)
		d.Genres = library.LocalizedLabels(language, d.Genres, m.header.Genres)
	}
	mergeLibraryHeader(d, m.header, language)
	var seenStills map[string]struct{}
	if len(d.Stills) > 0 && len(m.episodes) > 0 {
		seenStills = make(map[string]struct{}, len(d.Stills))
		for _, k := range d.Stills {
			seenStills[k] = struct{}{}
		}
	}
	for i := range d.Seasons {
		s := &d.Seasons[i]
		season := m.seasons[s.Number]
		if language != "" && !s.CombinedParts {
			s.DisplayTitle = library.LocalizedText(language, s.DisplayTitle, season.DisplayTitle)
			s.Overview = library.LocalizedText(language, s.Overview, season.Overview)
			s.Genres = library.LocalizedLabels(language, s.Genres, season.Genres)
		}
		mergeLibrarySeason(s, season, language)
		for j := range s.Episodes {
			ep := &s.Episodes[j]
			incoming := m.episodes[detailEpisodeNumber{s.Number, ep.EpisodeNum}]
			// A prior part-local scrape or a provider counting a prologue as
			// episode one must not overwrite the dated broadcast timeline.
			if ep.Special || broadcastDatesConflict(ep.AirDate, incoming.AirDate) {
				continue
			}
			if language != "" {
				ep.Title = library.LocalizedText(language, ep.Title, incoming.Title)
				ep.Overview = library.LocalizedText(language, ep.Overview, incoming.Overview)
			}
			mergeLibraryEpisode(ep, incoming, *s, *d)
			if ep.StillKey != "" {
				if seenStills == nil {
					seenStills = make(map[string]struct{}, len(d.Stills)+8)
					for _, k := range d.Stills {
						seenStills[k] = struct{}{}
					}
				}
				if _, exists := seenStills[ep.StillKey]; !exists {
					seenStills[ep.StillKey] = struct{}{}
					d.Stills = append(d.Stills, ep.StillKey)
				}
			}
		}
	}
}

func reuseDetailList[T any](current, incoming []T) []T {
	if len(current) != 0 {
		return current
	}
	return slices.Clone(incoming)
}

func mergeLibraryHeader(d *welcome.MediaDetail, incoming welcome.MediaDetail, language string) {
	d.ExternalIDs = catalogIDs(d.ExternalIDs, incoming.ExternalIDs)
	d.MediaCard.ExternalIDs = d.ExternalIDs
	d.OriginalTitle = cmp.Or(d.OriginalTitle, incoming.OriginalTitle)
	d.Year = cmp.Or(d.Year, incoming.Year)
	d.PosterKey = catalogPoster(d.PosterKey, incoming.PosterKey)
	d.BackdropKey = cmp.Or(d.BackdropKey, incoming.BackdropKey)
	d.LogoKey = cmp.Or(d.LogoKey, incoming.LogoKey)
	d.Stills = reuseDetailList(d.Stills, incoming.Stills)
	d.Overview = cmp.Or(d.Overview, incoming.Overview)
	d.MediaCard.Overview = d.Overview
	d.Tagline = cmp.Or(d.Tagline, incoming.Tagline)
	d.Runtime = cmp.Or(d.Runtime, incoming.Runtime)
	d.Duration = cmp.Or(d.Duration, d.Runtime)
	d.Status = cmp.Or(d.Status, incoming.Status)
	d.Genres = reuseDetailList(d.Genres, incoming.Genres)
	d.Countries = reuseDetailList(d.Countries, incoming.Countries)
	d.Directors = library.LocalizedCreditNames(language, d.Directors, incoming.Directors)
	d.Cast = library.LocalizedCreditNames(language, d.Cast, incoming.Cast)
	d.CastMembers = mergeDetailCast(language, d.CastMembers, incoming.CastMembers)
	d.Rating = cmp.Or(d.Rating, incoming.Rating)
	d.Ratings = welcome.MergeSeasonRatings(d.Ratings, incoming.Ratings)
	d.MediaCard.Genres, d.MediaCard.Countries, d.MediaCard.Status = d.Genres, d.Countries, d.Status
}

func indexedSeasonMetadata(number int, sm library.SeasonMetadata) welcome.Season {
	s := welcome.Season{
		Number: number, Year: sm.Year, AirDate: sm.AirDate, Overview: sm.Overview,
		PosterKey: sm.PosterURL, BackdropKey: sm.BackdropURL, Rating: sm.Rating, Ratings: welcomeRatings(sm.Ratings),
		Genres: sm.Genres, Status: sm.Status, Countries: sm.Countries, Runtime: mediaDuration(sm.RuntimeSec),
		Directors: sm.Directors, Cast: sm.Cast, CastMembers: welcomeCastMembers(sm.CastMembers), ExternalIDs: maps.Clone(sm.ExternalIDs),
	}
	if !library.IsGenericSeasonTitle(sm.Title, number) {
		s.DisplayTitle = sm.Title
	}
	if !library.IsGenericSeasonTitle(sm.OriginalTitle, number) {
		s.OriginalTitle = sm.OriginalTitle
	}
	return s
}

func mergeLibrarySeason(s *welcome.Season, incoming welcome.Season, language string) {
	s.DisplayTitle = cmp.Or(s.DisplayTitle, incoming.DisplayTitle)
	s.OriginalTitle = cmp.Or(s.OriginalTitle, incoming.OriginalTitle)
	s.Year = cmp.Or(s.Year, incoming.Year)
	s.AirDate = cmp.Or(s.AirDate, incoming.AirDate)
	s.Overview = cmp.Or(s.Overview, incoming.Overview)
	s.PosterKey = catalogPoster(s.PosterKey, incoming.PosterKey)
	s.BackdropKey = cmp.Or(s.BackdropKey, incoming.BackdropKey)
	s.Rating = cmp.Or(s.Rating, incoming.Rating)
	s.Ratings = welcome.MergeSeasonRatings(s.Ratings, incoming.Ratings)
	s.Status = cmp.Or(s.Status, incoming.Status)
	s.Runtime = cmp.Or(s.Runtime, incoming.Runtime)
	s.Genres = reuseDetailList(s.Genres, incoming.Genres)
	s.Countries = reuseDetailList(s.Countries, incoming.Countries)
	s.Directors = library.LocalizedCreditNames(language, s.Directors, incoming.Directors)
	s.Cast = library.LocalizedCreditNames(language, s.Cast, incoming.Cast)
	s.CastMembers = mergeDetailCast(language, s.CastMembers, incoming.CastMembers)
	s.ExternalIDs = catalogIDs(s.ExternalIDs, incoming.ExternalIDs)
}

func mergeLibraryEpisode(ep *welcome.Episode, incoming welcome.Episode, season welcome.Season, header welcome.MediaDetail) {
	ep.EnrichCatalogTitle(incoming.Title)
	ep.Overview = cmp.Or(ep.Overview, incoming.Overview)
	ep.AirDate = cmp.Or(ep.AirDate, incoming.AirDate)
	ep.Runtime = cmp.Or(ep.Runtime, incoming.Runtime)
	if incoming.StillKey != "" && (ep.StillKey == "" || ep.StillKey == season.PosterKey ||
		ep.StillKey == season.BackdropKey || ep.StillKey == header.PosterKey || ep.StillKey == header.BackdropKey || catalogThumbnail(ep.StillKey)) {
		ep.StillKey = incoming.StillKey
	}
}
