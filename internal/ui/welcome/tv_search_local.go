package welcome

import (
	"fmt"
	"slices"
	"strings"

	"github.com/nexmoe/BeePlayer/internal/library"
)

func tvPinyinMatch(title, prefix string) bool {
	if prefix == "" {
		return false
	}
	full, initials := library.PinyinKeys(title)
	return strings.HasPrefix(full, prefix) || strings.HasPrefix(initials, prefix)
}

// TV previews use the keyboard draft. The original page's filters, selection
// and scroll position remain untouched until a result is chosen.
func (w *WelcomeWindow) tvLocalSearchHits(scope, query string) []tvSearchHit {
	var hits []tvSearchHit
	switch {
	case scope == sourcesTVScope:
		sources := w.sourcesForRev(w.progressRev.Get())
		prefix := library.PinyinQuery(query)
		// Match the source hub: connected folders first, streaming indexes last.
		for _, streaming := range []bool{false, true} {
			for _, src := range sources {
				if src.Kind.IsStreaming() != streaming {
					continue
				}
				if !sourceMatchesQuery(src, query) && !tvPinyinMatch(src.Name, prefix) {
					continue
				}
				id := src.ID
				hits = append(hits, tvSearchHit{
					id: "source:" + id, label: "TV Source " + src.Name,
					title: src.Name, subtitle: sourceKindBadgeLabel(src.Kind),
					open: func() { w.OpenSource(id) },
				})
			}
		}
	case scope == "nav:"+NavSettings:
		if host, ok := w.settingsHost().(interface {
			TVSearch(string, func(id, title, page string, open func()))
		}); ok {
			host.TVSearch(query, func(id, title, page string, open func()) {
				hits = append(hits, tvSearchHit{
					id: "setting:" + id, label: "TV Setting " + title + " — " + page,
					title: title, subtitle: page, open: open,
				})
			})
		}
	case strings.HasPrefix(scope, "detail:"):
		season := w.tvSearchSeason.Get()
		if season == nil {
			return nil
		}
		episodes := orderedSeasonEpisodes(season.Episodes, w.detailEpisodeDesc.Get())
		if strings.TrimSpace(query) != "" {
			episodes, _ = filterSeasonEpisodesWithPinyin(episodes, query, library.PinyinQuery(query))
		}
		for _, ep := range episodes {
			if ep.unavailable || ep.PlayURL == "" && !slices.ContainsFunc(ep.Versions, playableVersion) {
				continue
			}
			code := fmt.Sprintf("S%02dE%02d", ep.SeasonNum, ep.EpisodeNum)
			title, _ := episodeDisplayTitle(ep)
			hits = append(hits, tvSearchHit{
				id: "episode:" + code + ":" + ep.ID, label: "TV Episode " + code + " " + title,
				title: title, subtitle: code, open: func() { w.playEpisode(&ep) },
			})
			if len(hits) >= episodeSearchMaxResults {
				break
			}
		}
	}
	return hits
}
