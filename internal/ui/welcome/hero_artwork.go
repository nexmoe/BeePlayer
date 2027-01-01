package welcome

import "slices"

type heroArtwork struct {
	backdrop string
	poster   string
}

func (art heroArtwork) key() string {
	return firstNonEmptyStr(art.backdrop, art.poster)
}

func (art heroArtwork) usesPosterBackdrop(kind MediaKind) bool {
	return art.backdrop == "" && art.poster != "" && kind != MediaVideo
}

func seasonEpisodeHeroArtwork(art heroArtwork, season *Season, episode *Episode) heroArtwork {
	if season != nil {
		if season.BackdropKey != "" || season.PosterKey != "" {
			art.backdrop = season.BackdropKey
			art.poster = firstNonEmptyStr(season.PosterKey, art.poster)
		}
		// The resume record may be lighter than the episode loaded with the season.
		if episode != nil && episode.StillKey == "" && episode.ID != "" {
			if idx := slices.IndexFunc(season.Episodes, func(candidate Episode) bool { return candidate.ID == episode.ID }); idx >= 0 {
				episode = &season.Episodes[idx]
			}
		}
	}
	if episode != nil {
		art.backdrop = firstNonEmptyStr(episode.StillKey, art.backdrop)
	}
	return art
}

func detailHeroArtwork(det *MediaDetail, season *Season, route string) heroArtwork {
	if det == nil {
		return heroArtwork{}
	}
	art := heroArtwork{backdrop: det.BackdropKey, poster: det.PosterKey}
	if season == nil {
		return art
	}
	episode, _ := detailSelectedEpisode(det, season, route)
	if episode != nil && episode.SeasonNum != season.Number {
		episode = nil
	}
	return seasonEpisodeHeroArtwork(art, season, episode)
}

func continueHeroArtwork(item ContinueItem, det *MediaDetail) heroArtwork {
	art := heroArtwork{backdrop: item.BackdropKey, poster: item.PosterKey}
	if det != nil {
		art.backdrop = firstNonEmptyStr(art.backdrop, det.BackdropKey)
		art.poster = firstNonEmptyStr(art.poster, det.PosterKey)
		if det.Kind == MediaSeries {
			season, episode := continueHeroEpisode(item, det)
			art = seasonEpisodeHeroArtwork(art, season, episode)
		}
	}
	art.backdrop = firstNonEmptyStr(item.EpisodeStillKey, art.backdrop)
	return art
}

func continueHeroEpisode(item ContinueItem, det *MediaDetail) (*Season, *Episode) {
	if episode := continueDetailEpisode(item, det); episode != nil {
		return heroSeason(det, episode.SeasonNum), episode
	}
	seasonNum, episodeNum, ok := resolveContinueSeasonEpisode(item, nil)
	if !ok {
		return nil, nil
	}
	season := heroSeason(det, seasonNum)
	if season != nil {
		if idx := slices.IndexFunc(season.Episodes, func(candidate Episode) bool { return candidate.EpisodeNum == episodeNum }); idx >= 0 {
			return season, &season.Episodes[idx]
		}
	}
	return season, nil
}

func (w *WelcomeWindow) spotlightHeroArtwork(rev uint64, card MediaCard) heroArtwork {
	art := heroArtwork{backdrop: card.BackdropKey, poster: card.PosterKey}
	if card.Kind != MediaSeries && art.backdrop != "" && art.poster != "" {
		return art
	}
	det, _ := w.cachedDetail(rev, card.ID)
	if det == nil {
		return art
	}
	art.backdrop = firstNonEmptyStr(art.backdrop, det.BackdropKey)
	art.poster = firstNonEmptyStr(art.poster, det.PosterKey)
	if episode, ok := detailSmartTargetEpisodeForSeason(det, nil); ok {
		return seasonEpisodeHeroArtwork(art, heroSeason(det, episode.SeasonNum), episode)
	}
	if det.Kind == MediaSeries {
		return seasonEpisodeHeroArtwork(art, detailSeasonByNumber(det, det.CatalogDefaultSeason), nil)
	}
	return art
}

func heroSeason(det *MediaDetail, number int) *Season {
	if season := detailSeasonByNumber(det, number); season != nil && season.Number == number {
		return season
	}
	return nil
}
