package welcome

import (
	"context"
	"fmt"
	"html"
	"math"
	"net/url"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/platform"
	"github.com/nexmoe/BeePlayer/internal/pluginui"
	"github.com/nexmoe/BeePlayer/internal/ui/emptystate"
	"github.com/nexmoe/BeePlayer/internal/ui/studio"
)

var spotlightExpandTransition = &ui.Transition{
	Animation: ui.Animation{
		Spring: ui.SpringOptions{
			Duration: 240 * time.Millisecond,
			Bounce:   0,
		},
		Oklab: true,
	},
	Width:   true,
	Colors:  true,
	Opacity: true,
	Radius:  true,
	Shadow:  true,
}

// spotlightSurfaceTransition animates visual surface properties (colors, radius, shadow)
// on an inner fill child of an expanding spotlight card without re-animating Width or Position,
// preventing double-spring lag between the outer card frame and its inner artwork surface.
var spotlightSurfaceTransition = &ui.Transition{
	Animation: ui.Animation{
		Spring: ui.SpringOptions{
			Duration: 240 * time.Millisecond,
			Bounce:   0,
		},
		Oklab: true,
	},
	Colors:  true,
	Opacity: true,
	Radius:  true,
	Shadow:  true,
}

var spotlightOverlayFadeTransition = &ui.Transition{
	Animation: ui.Animation{
		Duration: 150 * time.Millisecond,
		Ease:     ui.EaseOut,
	},
	ExitDuration: 100 * time.Millisecond,
	Opacity:      true,
}

var (
	continueSECodeRe     = regexp.MustCompile(`(?i)(?:^|[ ._\-\[\(\/\\])s(\d{1,3})[ ._\-]*e(\d{1,4})(?:[vV]\d+)?(?:$|[^0-9])`)
	continueCrossCodeRe  = regexp.MustCompile(`(?i)(?:^|[ ._\-\[\(\/\\])(\d{1,2})x(\d{1,4})(?:$|[^0-9])`)
	continueZHSeasonEpRe = regexp.MustCompile(`第\s*(\d{1,3})\s*[季部][^\d\n]{0,8}第\s*(\d{1,4})\s*[集话話]`)
	continueSeasonDirRe  = regexp.MustCompile(`(?i)(?:^|[/\\])(?:season[ ._\-]*|s)(\d{1,3})[/\\]|(?:^|[/\\])第\s*(\d{1,3})\s*[季部][/\\]`)
	continueEpOnlyRe     = regexp.MustCompile(`(?i)(?:^|[ ._\-\[\(\/\\])(?:ep|e)[ ._\-]*(\d{1,4})(?:$|[^0-9])|第\s*(\d{1,4})\s*[集话話]`)
)

func parseContinueEpisodeCode(code string) (season, episode int, ok bool) {
	code = strings.TrimSpace(code)
	if code == "" {
		return 0, 0, false
	}
	if m := continueSECodeRe.FindStringSubmatch(code); m != nil {
		sNum, err1 := strconv.Atoi(m[1])
		eNum, err2 := strconv.Atoi(m[2])
		if err1 == nil && err2 == nil && eNum > 0 {
			return sNum, eNum, true
		}
	}
	if m := continueCrossCodeRe.FindStringSubmatch(code); m != nil {
		sNum, err1 := strconv.Atoi(m[1])
		eNum, err2 := strconv.Atoi(m[2])
		if err1 == nil && err2 == nil && eNum > 0 {
			return sNum, eNum, true
		}
	}
	if m := continueZHSeasonEpRe.FindStringSubmatch(code); m != nil {
		sNum, err1 := strconv.Atoi(m[1])
		eNum, err2 := strconv.Atoi(m[2])
		if err1 == nil && err2 == nil && eNum > 0 {
			return sNum, eNum, true
		}
	}
	return 0, 0, false
}

func parseContinueEpisodeFromText(raw string) (season, episode int, ok bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return 0, 0, false
	}
	if u, err := url.Parse(raw); err == nil && u.Path != "" {
		if decoded, err := url.PathUnescape(u.Path); err == nil && decoded != "" {
			raw = decoded
		} else {
			raw = u.Path
		}
	}
	if sNum, eNum, parsed := parseContinueEpisodeCode(raw); parsed {
		return sNum, eNum, true
	}
	if dm := continueSeasonDirRe.FindStringSubmatch(raw); dm != nil {
		sStr := dm[1]
		if sStr == "" {
			sStr = dm[2]
		}
		if sNum, err := strconv.Atoi(sStr); err == nil {
			if em := continueEpOnlyRe.FindStringSubmatch(raw); em != nil {
				eStr := em[1]
				if eStr == "" {
					eStr = em[2]
				}
				if eNum, err := strconv.Atoi(eStr); err == nil && eNum > 0 {
					return sNum, eNum, true
				}
			}
		}
	}
	return 0, 0, false
}

func resolveContinueSeasonEpisode(item ContinueItem, det *MediaDetail) (season, episode int, ok bool) {
	if item.EpisodeNum > 0 {
		return item.SeasonNum, item.EpisodeNum, true
	}
	if det != nil && item.EpisodeID != "" {
		for _, ssn := range det.Seasons {
			for _, ep := range ssn.Episodes {
				if ep.ID == item.EpisodeID && ep.EpisodeNum > 0 {
					return ep.SeasonNum, ep.EpisodeNum, true
				}
			}
		}
	}
	if sNum, eNum, parsed := parseContinueEpisodeCode(item.EpisodeCode); parsed {
		return sNum, eNum, true
	}
	if item.MediaID == "" {
		if sNum, eNum, parsed := parseContinueEpisodeFromText(item.URL); parsed {
			return sNum, eNum, true
		}
		if sNum, eNum, parsed := parseContinueEpisodeFromText(item.Title); parsed {
			return sNum, eNum, true
		}
	}
	return 0, 0, false
}

func formatContinueEpisodeLabel(season, episode int) string {
	if episode <= 0 {
		return ""
	}
	if season > 0 {
		return i18n.Tf("welcome.detail.playEpisode", map[string]any{
			"season":  season,
			"episode": episode,
		})
	}
	return welcomeText(fmt.Sprintf("Special E%d", episode), fmt.Sprintf("特别篇 第%d集", episode))
}

func continueEpisodeLabel(item ContinueItem, det *MediaDetail) string {
	if sNum, eNum, ok := resolveContinueSeasonEpisode(item, det); ok {
		return formatContinueEpisodeLabel(sNum, eNum)
	}
	return strings.TrimSpace(item.EpisodeCode)
}

func continueEpisodeSubtitle(item ContinueItem, det *MediaDetail, epLabel string) string {
	epTitle := strings.TrimSpace(item.Subtitle)
	if epTitle == "" && det != nil && item.EpisodeID != "" {
		for _, ssn := range det.Seasons {
			for _, ep := range ssn.Episodes {
				if ep.ID == item.EpisodeID {
					epTitle = strings.TrimSpace(ep.Title)
					break
				}
			}
		}
	}
	if epLabel == "" {
		return ""
	}
	if item.MediaID == "" {
		return epLabel
	}
	if epTitle == "" ||
		strings.EqualFold(epTitle, epLabel) ||
		strings.EqualFold(epTitle, strings.TrimSpace(item.EpisodeCode)) ||
		strings.EqualFold(epTitle, strings.TrimSpace(item.Title)) {
		return epLabel
	}
	if _, _, isRawCode := parseContinueEpisodeCode(epTitle); isRawCode && len(epTitle) <= 10 {
		return epLabel
	}
	return epLabel + " · " + epTitle
}

func continueSourceBadge(item ContinueItem) string {
	if name := strings.TrimSpace(item.SourceName); name != "" {
		return name
	}
	if badge := strings.TrimSpace(item.SourceBadge); badge != "" {
		return badge
	}
	if item.SourceKind == SourceLocal {
		return i18n.T("welcome.badge.local")
	}
	if item.SourceKind != "" {
		return sourceKindBadgeLabel(item.SourceKind)
	}
	return ""
}

func canonicalLocalPath(raw string) string {
	p, ok := localHistoryPath(raw)
	if !ok || p == "" {
		return ""
	}
	clean := filepath.Clean(p)
	if eval, err := filepath.EvalSymlinks(clean); err == nil && eval != "" {
		return eval
	}
	return clean
}

func (w *WelcomeWindow) resolveHistoryMetadata(urls []string) map[string]HistoryMetadata {
	if len(urls) == 0 || w.deps.Library == nil {
		return nil
	}
	resolver, ok := w.deps.Library.(HistoryMetadataProvider)
	if !ok {
		return nil
	}
	return resolver.ResolveHistoryMetadata(urls)
}

// mergedContinueItems combines unfinished local/network history entries and library
// Continue Watching / Next Up items sorted by most recently played.
func (w *WelcomeWindow) mergedContinueItems() []ContinueItem {
	seenURL := make(map[string]struct{})
	seenLocal := make(map[string]struct{})
	seenEpisode := make(map[string]struct{})
	seenMedia := make(map[string]struct{})
	var items []ContinueItem

	if w.deps.Library != nil {
		for _, c := range w.deps.Library.ContinueWatching() {
			if c.URL != "" {
				seenURL[c.URL] = struct{}{}
			}
			if lp := canonicalLocalPath(c.LocalPath); lp != "" {
				seenLocal[lp] = struct{}{}
			} else if lp := canonicalLocalPath(c.URL); lp != "" {
				seenLocal[lp] = struct{}{}
			}
			if c.EpisodeID != "" {
				seenEpisode[c.EpisodeID] = struct{}{}
			} else if c.MediaID != "" {
				seenMedia[c.MediaID] = struct{}{}
			}
			items = append(items, c)
		}
	}

	recent := w.recentEntries()
	candURLs := make([]string, 0, len(recent))
	for _, e := range recent {
		if e.Duration <= 0 || e.Progress <= 0 {
			continue
		}
		ratio := float64(e.Progress) / float64(e.Duration)
		if ratio < 0.02 || ratio >= 0.96 {
			continue
		}
		if e.URL != "" {
			candURLs = append(candURLs, e.URL)
		}
	}
	resolvedMeta := w.resolveHistoryMetadata(candURLs)

	for _, e := range recent {
		if _, dup := seenURL[e.URL]; dup {
			continue
		}
		localKey := canonicalLocalPath(e.URL)
		if localKey != "" {
			if _, dup := seenLocal[localKey]; dup {
				continue
			}
		}
		if e.Duration <= 0 || e.Progress <= 0 {
			continue
		}
		ratio := float64(e.Progress) / float64(e.Duration)
		if ratio < 0.02 || ratio >= 0.96 {
			continue
		}
		meta, hasMeta := resolvedMeta[e.URL]
		if hasMeta {
			if meta.PlayURL != "" {
				if _, dup := seenURL[meta.PlayURL]; dup {
					continue
				}
			}
			if meta.EpisodeID != "" {
				if _, dup := seenEpisode[meta.EpisodeID]; dup {
					continue
				}
			} else if meta.MediaID != "" {
				if _, dup := seenMedia[meta.MediaID]; dup {
					continue
				}
			}
		}

		badge := i18n.T("welcome.badge.local")
		kind := SourceLocal
		if e.IsNetwork {
			badge = i18n.T("welcome.badge.network")
			kind = SourceWebDAV
		}
		rem := e.Duration - e.Progress
		if rem < 0 {
			rem = 0
		}
		ci := ContinueItem{
			ID:           "hist:" + e.URL,
			Title:        e.Name,
			Subtitle:     formatRecentHint(e),
			URL:          e.URL,
			LocalPath:    localKey,
			SourceKind:   kind,
			SourceBadge:  badge,
			Position:     e.Progress,
			Duration:     e.Duration,
			Remaining:    rem,
			LastPlayedAt: e.Date,
			IsLocal:      !e.IsNetwork,
			IsNetwork:    e.IsNetwork,
		}
		if hasMeta && meta.MediaID != "" {
			ci.MediaID = meta.MediaID
			ci.EpisodeID = meta.EpisodeID
			if strings.TrimSpace(meta.Title) != "" {
				ci.Title = meta.Title
			}
			ci.Subtitle = meta.Subtitle
			ci.SeasonNum = meta.SeasonNum
			ci.EpisodeNum = meta.EpisodeNum
			ci.EpisodeCode = meta.EpisodeCode
			ci.PosterKey = meta.PosterKey
			ci.BackdropKey = meta.BackdropKey
			ci.SourceID = meta.SourceID
			ci.SourceName = meta.SourceName
			ci.SourceBadge = ""
			if meta.SourceKind != "" {
				ci.SourceKind = meta.SourceKind
			}
			if meta.PlayURL != "" {
				ci.URL = meta.PlayURL
			}
			if meta.EpisodeID != "" {
				seenEpisode[meta.EpisodeID] = struct{}{}
			} else {
				seenMedia[meta.MediaID] = struct{}{}
			}
			if meta.PlayURL != "" {
				seenURL[meta.PlayURL] = struct{}{}
			}
		}
		seenURL[e.URL] = struct{}{}
		if localKey != "" {
			seenLocal[localKey] = struct{}{}
		}
		items = append(items, ci)
	}

	slices.SortStableFunc(items, func(a, b ContinueItem) int {
		if a.LastPlayedAt.After(b.LastPlayedAt) {
			return -1
		}
		if b.LastPlayedAt.After(a.LastPlayedAt) {
			return 1
		}
		return 0
	})
	return items
}

// buildSpotlightItems selects up to 6 cinematic showcase items for the Home Hero Spotlight,
// prioritizing movies & series with backdrops/posters, high ratings, and recent additions.
func buildSpotlightItems(recentlyAdded, movies, series, videos []MediaCard) []MediaCard {
	seen := make(map[string]bool)
	var pool []MediaCard
	appendUnique := func(list []MediaCard) {
		for _, c := range list {
			if c.ID == "" || seen[c.ID] {
				continue
			}
			seen[c.ID] = true
			pool = append(pool, c)
		}
	}
	// Prefer movies & series over short web videos for the cinematic spotlight.
	for _, c := range recentlyAdded {
		if c.Kind != MediaVideo {
			appendUnique([]MediaCard{c})
		}
	}
	appendUnique(movies)
	appendUnique(series)
	if len(pool) == 0 {
		appendUnique(recentlyAdded)
		appendUnique(videos)
	}
	if len(pool) == 0 {
		return nil
	}

	score := func(c MediaCard) int {
		sc := 0
		if c.BackdropKey != "" {
			sc += 40
		}
		if c.PosterKey != "" {
			sc += 20
		}
		if c.Rating > 0 {
			sc += int(c.Rating * 3)
		}
		if c.Favorite {
			sc += 12
		}
		if len(c.Tags) > 0 {
			sc += 6
		}
		return sc
	}
	slices.SortStableFunc(pool, func(a, b MediaCard) int {
		sa, sb := score(a), score(b)
		if sa != sb {
			return sb - sa
		}
		return b.AddedAt.Compare(a.AddedAt)
	})
	if len(pool) > 12 {
		pool = pool[:12]
	}
	return pool
}

func (w *WelcomeWindow) renderHomeView(viewCtx context.Context, colors func() studio.Colors) {
	scroll := w.scrollFor(NavHome)
	ui.ScrollView().
		TrackScroll(scroll).
		Label("Welcome Home Feed").
		Style(
			s.Grow(1),
			s.MinHeight(0),
			s.Width(s.Fill),
			s.Dynamic(func() s.Attr {
				padBottom := PagePadBottom
				if w.isBigScreen() {
					padBottom = BigScreenOverscanPadY + BigScreenGlyphBarHeight + 16
				}
				if w.hasHomeSpotlight() {
					return s.Padding(0, 0, padBottom, 0)
				}
				padTop := PagePadTop
				if w.isBigScreen() {
					padTop = BigScreenOverscanPadY
				}
				return s.Padding(padTop, 0, padBottom, 0)
			}),
		).Children(emptystate.Viewport(s.Gap(32), func() {
		ui.Dynamic(func() {
			rev := w.dataRev.Get()
			_ = w.pluginRev.Get()
			hasSources := w.hasConfiguredSources()
			continueItems := w.cachedContinueItems(rev)

			var recentlyAdded, movies, series, videos, favorites []MediaCard
			if w.deps.Library != nil {
				recentlyAdded = w.cachedRecentlyAdded(rev, 16)
				movies = w.cachedCategoryMedia(rev, CategoryMovies)
				series = w.cachedCategoryMedia(rev, CategorySeries)
				videos = w.cachedCategoryMedia(rev, CategoryVideos)
				favorites = w.cachedCategoryMedia(rev, CategoryFavorites)
			}
			srcs := w.sources()
			spotlightItems := w.cachedSpotlightItems(rev)
			useContinueHero := len(continueItems) > 0
			hasHero := useContinueHero || len(spotlightItems) > 0
			resolved, catalogRows := w.homeSections()
			isEmptyHome := !hasSources && !hasHero &&
				len(recentlyAdded) == 0 && len(movies) == 0 &&
				len(series) == 0 && len(videos) == 0 && len(favorites) == 0

			wrapPadded := func(fn func()) {
				ui.Column().Style(
					s.Width(s.Fill),
					s.Gap(14),
					s.Dynamic(func() s.Attr { return s.Padding(0, currentPagePadX()) }),
				).Children(fn)
			}

			renderSpotlightSection := func() {
				if useContinueHero || len(spotlightItems) == 0 {
					return
				}
				w.renderHomeSpotlight(viewCtx, spotlightItems, colors)
			}

			renderContinueSection := func(asTopHero bool) {
				if len(continueItems) == 0 {
					return
				}
				if asTopHero {
					w.renderContinueHeroSpotlight(viewCtx, continueItems, colors)
					return
				}
				wrapPadded(func() {
					w.sectionHeader(
						i18n.T("welcome.home.continueWatching"),
						len(continueItems),
						i18n.T("welcome.action.viewAll"),
						func() { w.SelectNav(NavRecents) },
						colors,
					)
					w.renderHorizontalShelf(horizontalShelfOpts{
						key:      "home:continue",
						label:    "Continue Watching Row",
						gap:      16,
						stepPx:   520,
						arrowTop: 52,
					}, colors, func() {
						for _, ci := range continueItems {
							w.continueWideCard(viewCtx, ci, colors)
						}
					})
				})
			}

			renderQuickOpenSection := func() {
				if isEmptyHome {
					fillHeight := !slices.ContainsFunc(resolved.Items, func(item pluginui.ResolvedItem) bool {
						return !item.IsBuiltin()
					})
					w.renderEmptyHomeOnboarding(colors, fillHeight)
					return
				}
				if !hasSources && !w.quickOpenDismissed.Get() {
					wrapPadded(func() {
						w.renderQuickOpenCard(colors)
					})
				}
			}

			renderFavoritesSection := func() {
				if len(favorites) == 0 {
					return
				}
				var favPosters, favVideos []MediaCard
				for _, card := range favorites {
					if card.Kind == MediaVideo {
						favVideos = append(favVideos, card)
					} else {
						favPosters = append(favPosters, card)
					}
				}
				videoOnlyFav := len(favPosters) == 0 && len(favVideos) > 0
				shownFav := favPosters
				if videoOnlyFav {
					shownFav = favVideos
				}
				if len(shownFav) == 0 {
					return
				}
				wrapPadded(func() {
					w.sectionHeader(
						i18n.T("welcome.nav.favorites"),
						len(shownFav),
						i18n.T("welcome.action.viewAll"),
						func() { w.SelectNav(NavFavorites) },
						colors,
					)
					stepPx := float32(492)
					arrowTop := float32(94)
					if videoOnlyFav {
						stepPx = 520
						arrowTop = 54
					}
					w.renderHorizontalShelf(horizontalShelfOpts{
						key:      "home:favorites",
						label:    "Favorites Featured Row",
						gap:      16,
						stepPx:   stepPx,
						arrowTop: arrowTop,
					}, colors, func() {
						for _, card := range shownFav[:min(len(shownFav), 16)] {
							if videoOnlyFav {
								w.videoRowItem(viewCtx, card, colors)
							} else {
								w.posterRowItem(viewCtx, "home:favorites", card, colors)
							}
						}
					})
				})
			}

			renderRecentlyAddedSection := func() {
				if len(recentlyAdded) == 0 {
					return
				}
				var recentPosters, recentVideos []MediaCard
				hasChannels := false
				for _, card := range recentlyAdded {
					if card.Kind == MediaVideo {
						hasChannels = hasChannels || hasLiveCategory(&card)
						recentVideos = append(recentVideos, card)
					} else {
						recentPosters = append(recentPosters, card)
					}
				}
				videoOnlyRecent := len(recentPosters) == 0 && len(recentVideos) > 0
				shownRecent := recentPosters
				if videoOnlyRecent {
					shownRecent = recentVideos
				}
				if len(shownRecent) == 0 {
					return
				}
				wrapPadded(func() {
					w.sectionHeader(
						i18n.T("welcome.home.recentlyAdded"),
						len(shownRecent),
						i18n.T("welcome.action.viewAll"),
						func() {
							if videoOnlyRecent && !hasChannels {
								w.libraryCategory.Set(CategoryVideos)
							} else {
								w.libraryCategory.Set(CategoryAll)
							}
							w.SelectNav(NavAllMedia)
						},
						colors,
					)
					stepPx := float32(492)
					arrowTop := float32(94)
					if videoOnlyRecent {
						stepPx = 520
						arrowTop = 54
					}
					w.renderHorizontalShelf(horizontalShelfOpts{
						key:      "home:recently-added",
						label:    "Recently Added Row",
						gap:      16,
						stepPx:   stepPx,
						arrowTop: arrowTop,
					}, colors, func() {
						for _, card := range shownRecent {
							if videoOnlyRecent {
								w.videoRowItem(viewCtx, card, colors)
							} else {
								w.posterRowItem(viewCtx, "home:recent", card, colors)
							}
						}
					})
				})
			}

			renderMoviesSection := func() {
				if len(movies) == 0 {
					return
				}
				wrapPadded(func() {
					w.sectionHeader(
						i18n.T("welcome.home.moviesFeatured"),
						len(movies),
						i18n.T("welcome.action.viewAll"),
						func() { w.SelectNav(NavMovies) },
						colors,
					)
					w.renderHorizontalShelf(horizontalShelfOpts{
						key:      "home:movies",
						label:    "Movies Featured Row",
						gap:      16,
						stepPx:   492,
						arrowTop: 94,
					}, colors, func() {
						for _, card := range movies[:min(len(movies), 12)] {
							w.posterRowItem(viewCtx, "home:movies", card, colors)
						}
					})
				})
			}

			renderSeriesSection := func() {
				if len(series) == 0 {
					return
				}
				wrapPadded(func() {
					w.sectionHeader(
						i18n.T("welcome.home.seriesFeatured"),
						len(series),
						i18n.T("welcome.action.viewAll"),
						func() { w.SelectNav(NavSeries) },
						colors,
					)
					w.renderHorizontalShelf(horizontalShelfOpts{
						key:      "home:series",
						label:    "Series Featured Row",
						gap:      16,
						stepPx:   492,
						arrowTop: 94,
					}, colors, func() {
						for _, card := range series[:min(len(series), 12)] {
							w.posterRowItem(viewCtx, "home:series", card, colors)
						}
					})
				})
			}

			renderVideosSection := func() {
				if len(videos) == 0 {
					return
				}
				wrapPadded(func() {
					w.sectionHeader(
						i18n.T("welcome.home.videos"),
						len(videos),
						i18n.T("welcome.action.viewAll"),
						func() { w.SelectNav(NavVideos) },
						colors,
					)
					w.renderHorizontalShelf(horizontalShelfOpts{
						key:      "home:videos",
						label:    "Videos Featured Row",
						gap:      16,
						stepPx:   520,
						arrowTop: 54,
					}, colors, func() {
						for _, card := range videos[:min(len(videos), 12)] {
							w.videoRowItem(viewCtx, card, colors)
						}
					})
				})
			}

			renderSourcesOverviewSection := func() {
				if len(srcs) == 0 {
					return
				}
				wrapPadded(func() {
					w.sectionHeader(
						i18n.T("welcome.home.sourcesOverview"),
						len(srcs),
						i18n.T("welcome.action.addSource"),
						func() { w.openAddSourceModal() },
						colors,
					)
					ui.Box().
						Label("Sources Overview Grid").
						Style(
							s.Width(s.Fill),
							s.GapX(12),
							s.GapY(12),
							s.Align(s.Start),
							s.Dynamic(func() s.Attr {
								if isCompactLayout() {
									return s.Columns(s.RepeatAutoFill(s.Fr(1).Min(260)))
								}
								return s.Columns(s.RepeatAutoFill(s.Fr(1).Min(210)))
							}),
						).Children(func() {
						for _, src := range srcs {
							item := src
							ui.ButtonBase().
								Label("Source Overview "+item.Name).
								Tooltip(sourceRowTooltip(item)).
								OnClick(func() { w.OpenSource(item.ID) }).
								Style(
									s.Position(s.Relative),
									s.Overflow(s.Clip),
									s.Width(s.Fill),
									s.Padding(12, studio.CardPadX),
									s.Radius(12),
									s.BorderWidth(studio.CardBorderWidth),
									s.Align(s.Center),
									s.Justify(s.Start),
									s.Gap(12),
									s.Cursor(s.CursorPointer),
									ui.Animate(studio.RowTransition),
									s.Dynamic(func() s.Attr {
										sc := colors()
										border := sc.CardBorder
										if item.Status == SourceScanning {
											border = sc.Brand.Alpha(0.32)
										} else if item.Status == SourceError {
											border = sc.Danger.Alpha(0.35)
										}
										return s.Of(
											s.Background(sc.CardBg),
											s.BorderColor(border),
											s.Hover(s.Background(sc.HoverBg), s.BorderColor(sc.WellHoverBorder)),
										)
									}),
								).Children(func() {
								sourceLayeredIcon(item.Kind, 24, nil)
								ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Align(s.Start), s.Gap(2)).Children(func() {
									ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.Start), s.Gap(6)).Children(func() {
										ui.Text(item.Name).
											Role(ui.RoleNone).
											Label("Source Overview Title "+item.Name).
											Style(
												s.MinWidth(0),
												s.FontSize(13),
												s.FontWeight(s.Medium),
												s.SingleLine(true),
												s.Ellipsis("…"),
												s.TextAlign(s.Start),
												s.Dynamic(func() s.Attr { return s.TextColor(colors().TextPrimary) }),
											)
										if item.Status == SourceScanning {
											renderPulsingDot(5, func() s.Color { return colors().Brand })
										} else if item.Status == SourceError {
											ui.Box().
												Role(ui.RoleNone).
												Style(
													s.Width(6),
													s.Height(6),
													s.Radius(3),
													s.NoShrink(true),
													s.Dynamic(func() s.Attr { return s.Background(colors().Danger) }),
												)
										}
									})
									switch item.Status {
									case SourceScanning:
										prog := effectiveScanProgress(item)
										ui.Text(formatScanProgressText(prog)).Style(
											s.FontSize(11.5),
											s.FontWeight(s.Medium),
											s.FontFeatures("tnum"),
											s.SingleLine(true),
											s.Ellipsis("…"),
											s.TextAlign(s.Start),
											s.Dynamic(func() s.Attr { return s.TextColor(colors().Brand) }),
										)
									case SourceError:
										errText := strings.TrimSpace(item.LastError)
										if errText == "" {
											errText = i18n.T("welcome.sources.statusError")
										} else {
											errText = i18n.T("welcome.sources.statusError") + " · " + errText
										}
										ui.Text(errText).Style(
											s.FontSize(11.5),
											s.SingleLine(true),
											s.Ellipsis("…"),
											s.TextAlign(s.Start),
											s.Dynamic(func() s.Attr { return s.TextColor(colors().Danger) }),
										)
									default:
										meta := sourceKindBadgeLabel(item.Kind)
										if item.ItemCount > 0 {
											meta += " · " + i18n.Tf("welcome.sources.itemCount", map[string]any{"count": item.ItemCount})
										}
										if rel := formatRelativeScanTime(item.LastScanAt); rel != "" {
											meta += " · " + rel
										}
										ui.Text(meta).Style(
											s.FontSize(11.5),
											s.SingleLine(true),
											s.Ellipsis("…"),
											s.TextAlign(s.Start),
											s.Dynamic(func() s.Attr { return s.TextColor(colors().TextSecondary) }),
										)
									}
								})
								welcomeLineIcon("chevron-right", 14, 1.75, studio.SubtleIconColor)

								if item.Status == SourceScanning {
									prog := effectiveScanProgress(item)
									ui.Box().
										Role(ui.RoleNone).
										Label("Source Overview Progress "+item.ID).
										PassThrough(true).
										Style(
											s.Position(s.Absolute),
											s.Left(0),
											s.Right(0),
											s.Bottom(0),
											s.Height(2.5),
											s.Overflow(s.Clip),
											s.Dynamic(func() s.Attr { return s.Background(colors().MutedBg) }),
										).Children(func() {
										if prog.ScrapeTotal > 0 {
											ui.Box().
												Role(ui.RoleNone).
												Style(
													s.Height(2.5),
													s.Width(s.Percent(scrapeProgressPercent(prog))),
													s.Dynamic(func() s.Attr { return s.Background(colors().Brand) }),
												)
										} else {
											renderIndeterminateBar(2.5, colors)
										}
									})
								}
							})
						}
					})
				})
			}

			renderBanners := func() {
				hasTMDBHint := func() bool {
					if w.deps.Library == nil || w.tmdbHintDismissed.Get() {
						return false
					}
					st := w.deps.Library.ScraperStatus()
					if st.HasMovieSeriesScraper {
						return false
					}
					return len(movies) > 0 || len(series) > 0
				}
				hasDefaultBanner := func() bool {
					return !isEmptyHome && w.shouldShowDefaultPlayerBanner()
				}
				hasAnyBanner := func() bool {
					return hasDefaultBanner() || hasTMDBHint()
				}
				ui.Show(hasAnyBanner, func() {
					ui.Column().Style(
						s.Width(s.Fill),
						s.Gap(12),
						s.Dynamic(func() s.Attr { return s.Padding(0, currentPagePadX()) }),
					).Children(func() {
						if !isEmptyHome {
							w.renderDefaultPlayerBannerSlot(colors)
						}
						w.renderTMDBSetupHintSlot("Home TMDB Setup Hint", nil, colors)
					})
				})
			}

			renderBuiltinSection := func(anchorID string, continueAsHero bool) {
				switch anchorID {
				case "builtin:welcome.home.spotlight":
					renderSpotlightSection()
					if !useContinueHero && hasHero {
						renderBanners()
					}
				case pluginui.AnchorWelcomeHomeContinueWatching:
					renderContinueSection(continueAsHero)
					if continueAsHero {
						renderBanners()
					}
				case "builtin:welcome.home.quickOpen":
					renderQuickOpenSection()
				case "builtin:welcome.home.recents", pluginui.AnchorWelcomeHomeRecentlyPlayed:
					// Reserved anchor for plugin placement relative to recents.
				case pluginui.AnchorWelcomeHomeRecentlyAdded:
					renderRecentlyAddedSection()
				case "builtin:welcome.home.movies":
					renderMoviesSection()
				case "builtin:welcome.home.series":
					renderSeriesSection()
				case "builtin:welcome.home.videos":
					renderVideosSection()
				case "builtin:welcome.home.favorites":
					renderFavoritesSection()
				case "builtin:welcome.home.sources":
					renderSourcesOverviewSection()
				}
			}

			renderAllBuiltinSections := func() {
				if !hasHero {
					renderBanners()
				}
				renderContinueSection(useContinueHero)
				if useContinueHero {
					renderBanners()
				}
				renderSpotlightSection()
				if !useContinueHero && hasHero {
					renderBanners()
				}
				renderQuickOpenSection()
				renderRecentlyAddedSection()
				renderMoviesSection()
				renderSeriesSection()
				renderVideosSection()
				renderFavoritesSection()
				renderSourcesOverviewSection()
			}

			if resolved.ReplacedBy != nil {
				rep := *resolved.ReplacedBy
				if rep.Surface.Mode == pluginui.SurfaceModeWebView {
					surfID := firstNonEmptyStr(rep.Surface.SurfaceID, rep.ID, "welcome.home")
					if host := w.resolveWebViewHost(rep.PluginID, surfID, rep.Surface.Entry); host != nil {
						wrapPadded(func() {
							studio.StudioCard("Plugin Home WebView Card", colors, s.Of(s.Padding(12), s.Align(s.Stretch)), func() {
								w.renderWelcomeWebView(host, "Plugin Home WebView", 0, colors)
							})
						})
						return
					}
					renderAllBuiltinSections()
					return
				}
				surf, ok := w.resolveSDUISurface(rep.PluginID, firstNonEmptyStr(rep.Surface.SurfaceID, rep.ID))
				if !ok {
					renderAllBuiltinSections()
					return
				}
				wrapPadded(func() {
					w.renderSDUIWithFallback(surf, w.sduiRenderContext(colors, rep.PluginID, surf.SurfaceID, nil), renderAllBuiltinSections)
				})
				return
			}

			continueFirst := useContinueHero && len(resolved.Items) > 0 &&
				resolved.Items[0].IsBuiltin() &&
				resolved.Items[0].AnchorID == pluginui.AnchorWelcomeHomeContinueWatching

			if !hasHero || (useContinueHero && !continueFirst) {
				renderBanners()
			}
			for i := 0; i < len(resolved.Items); {
				it := resolved.Items[i]
				i++
				if it.IsBuiltin() {
					renderBuiltinSection(it.AnchorID, continueFirst)
					continue
				}
				if row, ok := catalogRows[it.AnchorID]; ok {
					if row.ranking {
						// Only coalesce adjacent cards after all slot placements have
						// resolved. Built-ins and other plugins retain their positions.
						start := i - 1
						for i < len(resolved.Items) && catalogRows[resolved.Items[i].AnchorID].ranking {
							i++
						}
						w.renderHomeRankings(viewCtx, resolved.Items[start:i], catalogRows, colors)
						continue
					}
					w.renderCatalogHomeSection(viewCtx, it.AnchorID, row, colors)
					continue
				}
				if it.Mutation != nil {
					mut := *it.Mutation
					wrapPadded(func() {
						w.renderPluginHomeSection(mut, colors)
					})
				}
			}
		})
	}))
}

// renderContinueHeroSpotlight places the user's Continue Watching feed directly at
// the top of Home over the full-window cover backdrop with a fixed-height Zero-CLS
// editorial lockup and an interactive spring-animated Expanding Showcase Strip.
func (w *WelcomeWindow) renderContinueHeroSpotlight(viewCtx context.Context, items []ContinueItem, colors func() studio.Colors) {
	if len(items) == 0 {
		return
	}
	shown := items
	if len(shown) > 16 {
		shown = shown[:16]
	}

	ui.Box().
		Role(ui.RoleNone).
		Label("Home Hero Spotlight").
		Style(
			s.Position(s.Relative),
			s.Width(s.Fill),
			s.Direction(s.Vertical),
			s.Align(s.Stretch),
			s.Justify(s.Start),
			s.Background(s.Transparent),
		).Children(func() {
		ui.Column().
			Role(ui.RoleNone).
			Label("Spotlight Content").
			Style(
				s.Position(s.Relative),
				s.ZIndex(3),
				s.Width(s.Fill),
				s.Align(s.Stretch),
				s.Dynamic(func() s.Attr {
					if isCompactLayout() {
						topPad := compactHeroTopPad(viewportTitleBar())
						gap := float32(24)
						if platform.IsShortViewport(viewportSize().Height) {
							gap = 18
						}
						return s.Of(s.Padding(topPad, 0, 8, 0), s.Gap(gap))
					}
					if isMobileShortLandscape() {
						return s.Of(s.Padding(74, 0, 8, 0), s.Gap(22))
					}
					return s.Of(s.Padding(124, 0, 8, 0), s.Gap(34))
				}),
			).Children(func() {
			// A. Left-Aligned Fixed-Height Editorial Lockup (strictly 148 DIP tall on desktop -> 0.00 DIP CLS across items!)
			ui.Box().
				Role(ui.RoleNone).
				Label("Spotlight Editorial Box").
				Style(
					s.Width(s.Fill),
					s.NoShrink(true),
					s.Overflow(s.Clip),
					s.Direction(s.Vertical),
					s.Align(s.Start),
					s.Justify(s.Start),
					s.Dynamic(func() s.Attr {
						if isCompactLayout() {
							h := float32(150)
							if platform.IsShortViewport(viewportSize().Height) {
								h = 136
							}
							return s.Of(s.Height(h), s.Padding(0, currentPagePadX()))
						}
						return s.Of(s.Height(148), s.Padding(0, PagePadX))
					}),
				).Children(func() {
				ui.Dynamic(func() {
					rawIdx := w.spotlightIdx.Get()
					idx := ((rawIdx % len(shown)) + len(shown)) % len(shown)
					ci := shown[idx]

					var det *MediaDetail
					if ci.MediaID != "" && w.deps.Library != nil {
						if d, ok := w.deps.Library.GetDetail(ci.MediaID); ok && d != nil {
							det = d
						}
					}

					title := ci.Title
					overview := strings.TrimSpace(ci.Subtitle)
					var (
						kindText    string
						year        int
						status      string
						rating      float64
						ratings     []MediaRating
						externalIDs map[string]string
					)
					if det != nil {
						switch det.Kind {
						case MediaMovie:
							kindText = i18n.T("welcome.nav.movies")
						case MediaSeries:
							kindText = i18n.T("welcome.nav.series")
						case MediaVideo:
							kindText = platformDisplayName(det.Platform)
						}
						year = det.Year
						status = det.Status
						rating = det.Rating
						ratings = det.Ratings
						externalIDs = det.ExternalIDs
						if ov := strings.TrimSpace(html.UnescapeString(det.Overview)); ov != "" {
							overview = ov
						} else if ci.EpisodeID != "" {
							for _, season := range det.Seasons {
								found := false
								for _, ep := range season.Episodes {
									if ep.ID == ci.EpisodeID && strings.TrimSpace(ep.Overview) != "" {
										overview = strings.TrimSpace(html.UnescapeString(ep.Overview))
										found = true
										break
									}
								}
								if found {
									break
								}
							}
						}
					}
					if kindText == "" {
						kindText = continueSourceBadge(ci)
					}

					ui.Column().
						Role(ui.RoleNone).
						Style(
							s.Width(s.Fill),
							s.MaxWidth(560),
							s.Align(s.Start),
							s.Gap(0),
						).Children(func() {
						// 1. Fixed 48 DIP Single-Line Display Title (36 DIP on compact)
						ui.Box().
							Role(ui.RoleNone).
							Style(
								s.Width(s.Fill),
								s.NoShrink(true),
								s.Align(s.Start),
								s.Justify(s.Center),
								s.Dynamic(func() s.Attr {
									if isCompactLayout() {
										return s.Height(36)
									}
									return s.Height(48)
								}),
							).Children(func() {
							titleAttrs := []s.Attr{
								s.Width(s.Fill),
								s.FontWeight(s.Bold),
								s.LetterSpacing(-0.9),
								s.LineHeight(1.12),
								s.SingleLine(true),
								s.Ellipsis("…"),
								s.TextAlign(s.Start),
								s.Dynamic(func() s.Attr {
									fs := float32(40)
									if w.isBigScreen() {
										fs = w.scaleTokens().HeroTitleFontSize
									} else if isCompactLayout() {
										fs = 28
									}
									if colors().Dark {
										return s.Of(
											s.FontSize(fs),
											s.TextColor(s.Hex("#FFFFFF")),
											ui.TextShadow(0, 2, 20, s.RGBA(0, 0, 0, 0.55)),
										)
									}
									return s.Of(s.FontSize(fs), s.TextColor(s.Hex("#111827")))
								}),
							}
							if ci.MediaID != "" {
								titleAttrs = append(titleAttrs, ui.Animate(heroTitleMatchTransition(ci.MediaID)))
							}
							ui.Text(title).
								Role(ui.RoleNone).
								Label("Spotlight Title").
								Style(titleAttrs...)
						})

						// 2. Fixed 24 DIP Single-Line Metadata Row: Kind • Year [IMDb/BGM] Rating • Episode • Remaining
						ui.Row().
							Label("Spotlight Meta Row").
							Style(
								s.Width(s.Fill),
								s.Height(24),
								s.Margin(10, 0, 0, 0),
								s.NoShrink(true),
								s.Overflow(s.Clip),
								s.Align(s.Center),
								s.Justify(s.Start),
								s.Gap(10),
							).Children(func() {
							metaColor := func() s.Attr {
								if colors().Dark {
									return s.TextColor(s.RGBA(255, 255, 255, 0.84))
								}
								return s.TextColor(s.Hex("#374151"))
							}
							hasPrev := false
							if kindText != "" {
								ui.Text(kindText).Style(
									s.FontSize(14.5),
									s.FontWeight(s.Medium),
									s.SingleLine(true),
									s.NoShrink(true),
									s.Dynamic(metaColor),
								)
								hasPrev = true
							}
							if year > 0 {
								if hasPrev {
									renderHeroDotSeparator(colors)
								}
								yrStr := fmt.Sprintf("%d", year)
								if det != nil && det.Kind == MediaSeries && detailIsOngoingStatus(status) {
									yrStr += "-"
								}
								ui.Text(yrStr).Style(
									s.FontSize(14.5),
									s.FontWeight(s.Medium),
									s.FontFeatures("tnum"),
									s.SingleLine(true),
									s.NoShrink(true),
									s.Dynamic(metaColor),
								)
								hasPrev = true
							}
							if rating > 0 || len(ratings) > 0 {
								renderCinemaRatingBadges(rating, ratings, externalIDs, true, colors)
								hasPrev = true
							}
							if epLabel := continueEpisodeLabel(ci, det); epLabel != "" {
								if hasPrev {
									renderHeroDotSeparator(colors)
								}
								ui.Text(epLabel).
									Role(ui.RoleNone).
									Label("Spotlight Episode").
									Style(
										s.FontSize(14),
										s.FontWeight(s.Semibold),
										s.FontFeatures("tnum"),
										s.SingleLine(true),
										s.NoShrink(true),
										s.Dynamic(metaColor),
									)
								hasPrev = true
							}
							if remStr := formatRemaining(ci.Remaining); remStr != "" {
								if hasPrev {
									renderHeroDotSeparator(colors)
								}
								ui.Text(remStr).Style(
									s.FontSize(14),
									s.FontWeight(s.Medium),
									s.FontFeatures("tnum"),
									s.SingleLine(true),
									s.NoShrink(true),
									s.Dynamic(metaColor),
								)
							}
						})

						// 3. Fixed 48 DIP 2-Line Synopsis / Subtitle Slot (zero vertical CLS)
						ui.Box().
							Role(ui.RoleNone).
							Style(
								s.Width(s.Fill),
								s.Height(48),
								s.Margin(14, 0, 0, 0),
								s.NoShrink(true),
								s.Overflow(s.Clip),
								s.Align(s.Start),
								s.Justify(s.Start),
							).Children(func() {
							if ov := strings.TrimSpace(overview); ov != "" {
								ui.Text(ov).Style(
									s.Width(s.Fill),
									s.FontSize(14),
									s.LineHeight(1.62),
									s.MaxLines(2),
									s.Ellipsis("…"),
									s.TextAlign(s.Start),
									s.Dynamic(func() s.Attr {
										if colors().Dark {
											return s.TextColor(s.RGBA(255, 255, 255, 0.80))
										}
										return s.TextColor(s.Hex("#4B5563"))
									}),
								)
							}
						})
					})
				})
			})

			// B. Continue Watching Expanding Showcase Strip
			ui.Column().Style(s.Width(s.Fill), s.Gap(14)).Children(func() {
				ui.Row().
					Style(
						s.Width(s.Fill),
						s.Align(s.Center),
						s.Justify(s.SpaceBetween),
						s.Gap(12),
						s.Dynamic(func() s.Attr { return s.Padding(0, currentPagePadX()) }),
					).
					Children(func() {
						ui.Row().Style(s.Align(s.Center), s.Gap(8)).Children(func() {
							ui.Text(i18n.T("welcome.home.continueWatching")).
								Label("Section Title "+i18n.T("welcome.home.continueWatching")).
								Style(
									s.FontSize(19.5),
									s.FontWeight(s.Semibold),
									s.LetterSpacing(-0.3),
									s.TextAlign(s.Start),
									s.Dynamic(func() s.Attr { return s.TextColor(colors().TextPrimary) }),
								)
							ui.Text(fmt.Sprintf("%d", len(items))).Style(
								s.FontSize(13),
								s.FontWeight(s.Medium),
								s.FontFeatures("tnum"),
								s.Dynamic(func() s.Attr { return s.TextColor(colors().TextMuted) }),
							)
						})

						ui.ButtonBase().
							Label(i18n.T("welcome.action.viewAll")).
							OnClick(func() { w.SelectNav(NavRecents) }).
							Style(
								s.Height(26),
								s.Padding(0, 6),
								s.Radius(6),
								s.Gap(3),
								s.Align(s.Center),
								s.Justify(s.Center),
								s.Cursor(s.CursorPointer),
								ui.Animate(studio.RowTransition),
								s.Dynamic(func() s.Attr {
									sc := colors()
									return s.Of(
										s.TextColor(sc.TextSecondary),
										s.Hover(s.Background(sc.HoverBg), s.TextColor(sc.TextPrimary)),
									)
								}),
							).Children(func() {
							ui.Text(i18n.T("welcome.action.viewAll")).Style(s.FontSize(12.5), s.FontWeight(s.Medium), s.SingleLine(true))
							welcomeLineIcon("chevron-right", 13, 1.85, studio.SubtleIconColor)
						})
					})

				// Fixed-height Showcase Strip container (zero vertical CLS across hover transitions)
				ui.Box().
					Role(ui.RoleNone).
					Style(
						s.Width(s.Fill),
						s.NoShrink(true),
						s.Dynamic(func() s.Attr {
							if w.isBigScreen() {
								return s.Height(254)
							}
							if isCompactLayout() {
								return s.Height(176)
							}
							return s.Height(198)
						}),
					).
					Children(func() {
						w.renderHorizontalShelf(horizontalShelfOpts{
							key:         "home:continue",
							label:       "Continue Watching Row",
							gap:         14,
							stepPx:      440,
							arrowTop:    77,
							usePagePadX: true,
						}, colors, func() {
							for i, item := range shown {
								w.renderContinueHeroCard(viewCtx, i, len(shown), item, colors)
							}
						})
					})
			})
		})
	})
}

func continuePosterSourceURL(item ContinueItem) string {
	if lp := strings.TrimSpace(item.LocalPath); lp != "" {
		return lp
	}
	return strings.TrimSpace(item.URL)
}

func (w *WelcomeWindow) renderContinueHeroCard(viewCtx context.Context, idx, total int, item ContinueItem, colors func() studio.Colors) {
	isActive := func() bool {
		if total <= 0 {
			return false
		}
		raw := w.spotlightIdx.Get()
		cur := ((raw % total) + total) % total
		return cur == idx
	}

	backdropKey := item.BackdropKey
	posterKey := item.PosterKey
	var det *MediaDetail
	hasDetail := false
	if item.MediaID != "" && w.deps.Library != nil {
		if d, ok := w.deps.Library.GetDetail(item.MediaID); ok && d != nil {
			det = d
			hasDetail = true
			if backdropKey == "" {
				backdropKey = d.BackdropKey
			}
			if posterKey == "" {
				posterKey = d.PosterKey
			}
		}
	}
	epLabel := continueEpisodeLabel(item, det)
	epSub := continueEpisodeSubtitle(item, det, epLabel)

	var posterBmp *ui.Bitmap
	posterResolved := true
	if posterKey != "" {
		posterBmp, posterResolved = w.peekPoster("art:" + posterKey)
	}
	posterSig := ui.NewSignal(posterBmp)
	if !posterResolved && posterKey != "" && w.deps.ArtworkLoader != nil {
		disposed := false
		ui.OnCleanup(func() { disposed = true })
		w.requestArtwork(viewCtx, posterKey, func(bmp *ui.Bitmap) {
			w.poster.post(func() {
				if !disposed && bmp != nil {
					posterSig.Set(bmp)
				}
			})
		})
	}

	posterSourceURL := continuePosterSourceURL(item)
	var backdropBmp *ui.Bitmap
	backdropResolved := true
	if backdropKey != "" {
		backdropBmp, backdropResolved = w.peekHeroPoster(backdropKey)
	} else if posterKey == "" && posterSourceURL != "" {
		he := model.HistoryEntry{
			URL:       posterSourceURL,
			Name:      item.Title,
			Progress:  item.Position,
			Duration:  item.Duration,
			IsNetwork: item.IsNetwork && strings.TrimSpace(item.LocalPath) == "",
		}
		if cached, ok := w.peekPoster("hist:" + he.URL); ok {
			backdropBmp, backdropResolved = cached, true
		} else if w.canLoadHistoryPoster(he) {
			backdropResolved = false
		}
	}
	backdropSig := ui.NewSignal(backdropBmp)
	if !backdropResolved {
		disposed := false
		ui.OnCleanup(func() { disposed = true })
		if backdropKey != "" {
			w.requestHeroArtwork(viewCtx, backdropKey, func(bmp *ui.Bitmap) {
				w.poster.post(func() {
					if !disposed && bmp != nil {
						backdropSig.Set(bmp)
					}
				})
			})
		} else if posterSourceURL != "" {
			he := model.HistoryEntry{
				URL:       posterSourceURL,
				Name:      item.Title,
				Progress:  item.Position,
				Duration:  item.Duration,
				IsNetwork: item.IsNetwork && strings.TrimSpace(item.LocalPath) == "",
			}
			w.requestHistoryPoster(viewCtx, he, func(bmp *ui.Bitmap) {
				w.poster.post(func() {
					if !disposed && bmp != nil {
						backdropSig.Set(bmp)
					}
				})
			})
		}
	}

	progressPct := item.ProgressRatio() * 100
	if progressPct > 0 && progressPct < 4 {
		progressPct = 4
	}
	sourceBadge := continueSourceBadge(item)

	openCard := func() {
		// Continue Watching launches playback directly into the player (no detour to Detail).
		if item.URL != "" {
			w.playURL(item.URL)
			return
		}
		if hasDetail && item.MediaID != "" {
			w.OpenDetail(item.MediaID)
		}
	}

	focused := ui.NewSignal(false)
	scope := "nav:" + NavHome
	focusKey := "continue:" + item.ID
	if focusKey == "continue:" {
		focusKey = fmt.Sprintf("continue:%d", idx)
	}

	var btn ui.Element
	btn = ui.ButtonBase().
		Label("Continue "+item.Title).
		OnHover(func(in bool) {
			if in {
				w.spotlightIdx.Set(idx)
			}
		}).
		OnFocus(func(in bool) {
			focused.Set(in)
			if in {
				w.spotlightIdx.Set(idx)
				w.setFocusedCard(w.continueContextTarget(item, scope, focusKey))
				w.scrollFocusedIntoView(btn)
			} else {
				w.clearFocusedCard(focusKey)
			}
		}).
		OnLongPress(func() {
			if w.isBigScreenPeek() {
				w.OpenCardContextMenu(w.continueContextTarget(item, scope, focusKey))
			}
		}).
		OnClick(openCard).
		ContextMenu(func(m *ui.Menu) {
			if item.URL != "" {
				m.Item(i18n.T("welcome.spotlight.playNow")).OnClick(func() {
					w.playURL(item.URL)
				})
			}
			if hasDetail && item.MediaID != "" {
				m.Item(i18n.T("welcome.spotlight.details")).OnClick(func() {
					w.OpenDetail(item.MediaID)
				})
			}
			if item.ID != "" && (strings.HasPrefix(item.ID, "hist:") && w.deps.History != nil || !strings.HasPrefix(item.ID, "hist:") && w.deps.Library != nil) {
				m.Separator()
				m.Item(i18n.T("welcome.continue.remove")).OnClick(func() {
					if strings.HasPrefix(item.ID, "hist:") {
						if w.deps.History != nil {
							_ = w.deps.History.Remove(strings.TrimPrefix(item.ID, "hist:"))
						}
					} else if w.deps.Library != nil {
						_ = w.deps.Library.RemoveContinue(item.ID)
					}
					w.Refresh()
				})
			}
		}).
		Style(
			s.Position(s.Relative),
			s.NoShrink(true),
			s.Align(s.Stretch),
			s.Justify(s.Center),
			s.Cursor(s.CursorPointer),
			ui.Animate(spotlightExpandTransition),
			s.Dynamic(func() s.Attr {
				activeW, inactiveW, cardH := spotlightCardMetrics(130)
				dim := s.Of(s.Width(inactiveW), s.Height(cardH))
				if isActive() {
					dim = s.Of(s.Width(activeW), s.Height(cardH))
				}
				if w.isBigScreen() && focused.Get() {
					return s.Of(dim, s.Scale(BigScreenFocusScale))
				}
				return dim
			}),
		)
	w.registerFocusElement(scope, focusKey, btn, idx == 0, openCard)

	btn.Children(func() {
		activeBmp := func() *ui.Bitmap {
			if isActive() {
				if b := backdropSig.Get(); b != nil {
					return b
				}
			}
			if p := posterSig.Get(); p != nil {
				return p
			}
			return backdropSig.Get()
		}
		activeImg := func() ui.ImageSource {
			if b := activeBmp(); b != nil {
				return b
			}
			return nil
		}

		// Inner thumbnail surface (1px border so Continue Image fills W-2 x H-2 cleanly)
		ui.Box().
			Role(ui.RoleNone).
			Label("Continue Thumb "+item.Title).
			Style(
				s.Position(s.Relative),
				s.Width(s.Fill),
				s.Height(s.Fill),
				s.BorderWidth(1),
				s.Overflow(s.Clip),
				s.Align(s.Center),
				s.Justify(s.Center),
				ui.Animate(spotlightSurfaceTransition),
				s.Dynamic(func() s.Attr {
					sc := colors()
					if w.isBigScreen() && focused.Get() {
						ring := s.Hex("#FFFFFF")
						if !sc.Dark {
							ring = sc.Brand
						}
						return s.Of(
							s.Radius(14),
							s.BorderWidth(BigScreenFocusRingWidth),
							s.BorderColor(ring),
							s.Background(s.Hex("#141822")),
							s.Shadow(s.BoxShadow{Y: 16, Blur: 36, Color: s.RGBA(0, 0, 0, 0.62)}),
						)
					}
					if isActive() {
						if sc.Dark {
							return s.Of(
								s.Radius(14),
								s.BorderColor(s.RGBA(255, 255, 255, 0.24)),
								s.Background(s.Hex("#141822")),
								s.Shadow(s.BoxShadow{Y: 14, Blur: 32, Color: s.RGBA(0, 0, 0, 0.56)}),
							)
						}
						return s.Of(
							s.Radius(14),
							s.BorderColor(s.RGBA(15, 23, 42, 0.16)),
							s.Background(sc.TileSurface),
							s.Shadow(s.BoxShadow{Y: 12, Blur: 28, Color: s.RGBA(15, 23, 42, 0.22)}),
						)
					}
					if sc.Dark {
						return s.Of(
							s.Radius(12),
							s.BorderColor(s.RGBA(255, 255, 255, 0.14)),
							s.Background(s.Hex("#141822")),
							s.Hover(s.BorderColor(s.RGBA(255, 255, 255, 0.42))),
						)
					}
					return s.Of(
						s.Radius(12),
						s.BorderColor(s.RGBA(15, 23, 42, 0.12)),
						s.Background(sc.TileSurface),
						s.Shadow(s.BoxShadow{Y: 4, Blur: 12, Color: s.RGBA(15, 23, 42, 0.08)}),
						s.Hover(s.BorderColor(s.RGBA(15, 23, 42, 0.34))),
					)
				}),
			).Children(func() {
			ui.Show(func() bool { return activeBmp() != nil }, func() {
				ui.Image(activeImg).
					Fit(ui.Cover).
					Label("Continue Image "+item.Title).
					Style(s.Position(s.Absolute), s.Insets(0), s.ZIndex(0))
			}, func() {
				tint := detailCastTint(item.Title)
				ui.Box().
					Role(ui.RoleNone).
					PassThrough(true).
					Style(
						s.Position(s.Absolute),
						s.Insets(0),
						s.Align(s.Center),
						s.Justify(s.Center),
						s.Dynamic(func() s.Attr {
							sc := colors()
							end := s.Hex("#141822")
							alpha := float32(0.28)
							if !sc.Dark {
								end = sc.TileSurface
								alpha = 0.16
							}
							return ui.GradientFill(ui.LinearGradient{
								Angle: 145,
								Stops: []ui.GradientStop{
									{Color: tint.Alpha(alpha), At: 0.0},
									{Color: end, At: 1.0},
								},
							})
						}),
					).Children(func() {
					iconName := "film"
					if isAudioFilename(posterSourceURL) {
						iconName = "music"
					}
					welcomeLineIcon(iconName, 26, 1.5, studio.SubtleIconColor)
				})
			})

			// Smooth 3-stop Oklab bottom scrim (only over artwork or dark theme so light placeholders stay crisp)
			ui.Show(func() bool { return activeBmp() != nil || colors().Dark }, func() {
				ui.Box().
					Role(ui.RoleNone).
					PassThrough(true).
					Style(
						s.Position(s.Absolute),
						s.Left(0),
						s.Right(0),
						s.Bottom(0),
						s.Height(92),
						s.ZIndex(1),
						ui.GradientFill(ui.LinearGradient{
							Angle: 180,
							Oklab: true,
							Stops: []ui.GradientStop{
								{Color: s.RGBA(0, 0, 0, 0.0), At: 0.0},
								{Color: s.RGBA(0, 0, 0, 0.20), At: 0.46},
								{Color: s.RGBA(0, 0, 0, 0.76), At: 1.0},
							},
						}),
					)
			})

			// Top-left frosted source / next-up pills on expanded active card (no 01/02/03 rank clutter)
			ui.Show(func() bool { return isActive() && (sourceBadge != "" || item.IsNextUp) }, func() {
				ui.Row().
					Role(ui.RoleNone).
					PassThrough(true).
					Style(
						s.Position(s.Absolute),
						s.Top(10),
						s.Left(10),
						s.ZIndex(2),
						s.Align(s.Center),
						s.Gap(6),
						ui.Animate(spotlightOverlayFadeTransition),
						s.Enter(s.Opacity(0)),
						s.Exit(s.Opacity(0)),
					).Children(func() {
					if sourceBadge != "" {
						ui.Box().
							Role(ui.RoleNone).
							Style(
								s.Padding(3, 8),
								s.Radius(7),
								s.BorderWidth(1),
								s.BorderColor(s.RGBA(255, 255, 255, 0.16)),
								s.Background(s.RGBA(12, 14, 18, 0.52)),
							).Children(func() {
							ui.Text(sourceBadge).Style(
								s.FontSize(11),
								s.FontWeight(s.Medium),
								s.TextColor(s.RGBA(255, 255, 255, 0.90)),
							)
						})
					}
					if item.IsNextUp {
						ui.Box().
							Role(ui.RoleNone).
							Style(
								s.Padding(3, 8),
								s.Radius(7),
								s.Background(studio.AccentBlue.Alpha(0.88)),
							).Children(func() {
							ui.Text(i18n.T("welcome.badge.nextUp")).Style(
								s.FontSize(11),
								s.FontWeight(s.Semibold),
								s.TextColor(s.Hex("#FFFFFF")),
							)
						})
					}
				})
			})

			// Bottom-left crisp title (+ season/episode subtitle for series) & bottom-right remaining pill
			ui.Show(isActive, func() {
				ui.Row().
					Role(ui.RoleNone).
					PassThrough(true).
					Style(
						s.Position(s.Absolute),
						s.Left(14),
						s.Right(14),
						s.Bottom(12),
						s.ZIndex(2),
						s.Align(s.End),
						s.Justify(s.SpaceBetween),
						s.Gap(10),
						ui.Animate(spotlightOverlayFadeTransition),
						s.Enter(s.Opacity(0)),
						s.Exit(s.Opacity(0)),
					).Children(func() {
					ui.Column().
						Role(ui.RoleNone).
						Style(s.Grow(1), s.MinWidth(0), s.Align(s.Start), s.Gap(2)).
						Children(func() {
							ui.Text(item.Title).
								Role(ui.RoleNone).
								Label("Continue Title "+item.Title).
								Style(
									s.Width(s.Fill),
									s.FontSize(15.5),
									s.FontWeight(s.Semibold),
									s.SingleLine(true),
									s.Ellipsis("…"),
									s.TextAlign(s.Start),
									s.Dynamic(func() s.Attr {
										if activeBmp() != nil || colors().Dark {
											return s.Of(
												s.TextColor(s.Hex("#FFFFFF")),
												ui.TextShadow(0, 1, 10, s.RGBA(0, 0, 0, 0.65)),
											)
										}
										return s.TextColor(colors().TextPrimary)
									}),
								)
							if epSub != "" {
								ui.Text(epSub).
									Role(ui.RoleNone).
									Label("Continue Episode "+item.Title).
									Style(
										s.Width(s.Fill),
										s.FontSize(12),
										s.FontWeight(s.Medium),
										s.FontFeatures("tnum"),
										s.SingleLine(true),
										s.Ellipsis("…"),
										s.TextAlign(s.Start),
										s.Dynamic(func() s.Attr {
											if activeBmp() != nil || colors().Dark {
												return s.Of(
													s.TextColor(s.RGBA(255, 255, 255, 0.88)),
													ui.TextShadow(0, 1, 8, s.RGBA(0, 0, 0, 0.65)),
												)
											}
											return s.TextColor(colors().TextSecondary)
										}),
									)
							}
						})
					if remStr := formatRemaining(item.Remaining); remStr != "" {
						ui.Box().
							Role(ui.RoleNone).
							Style(
								s.Padding(2.5, 7.5),
								s.Radius(6),
								s.NoShrink(true),
								s.Background(s.RGBA(10, 12, 16, 0.66)),
								s.BorderWidth(1),
								s.BorderColor(s.RGBA(255, 255, 255, 0.16)),
							).Children(func() {
							ui.Text(remStr).Style(
								s.FontSize(10.5),
								s.FontWeight(s.Medium),
								s.FontFeatures("tnum"),
								s.TextColor(s.RGBA(255, 255, 255, 0.94)),
							)
						})
					}
				})
			}, func() {
				// Collapsed card: display crisp season/episode pill on artwork cards, or stacked episode + title on placeholders
				ui.Show(func() bool { return activeBmp() != nil }, func() {
					if epLabel != "" {
						ui.Box().
							Role(ui.RoleNone).
							PassThrough(true).
							Style(
								s.Position(s.Absolute),
								s.Left(8),
								s.Bottom(11),
								s.MaxWidth(114),
								s.ZIndex(2),
								s.Padding(2.5, 7),
								s.Radius(6),
								s.Background(s.RGBA(10, 12, 16, 0.74)),
								s.BorderWidth(1),
								s.BorderColor(s.RGBA(255, 255, 255, 0.18)),
								ui.Animate(spotlightOverlayFadeTransition),
								s.Enter(s.Opacity(0)),
								s.Exit(s.Opacity(0)),
							).Children(func() {
							ui.Text(epLabel).
								Role(ui.RoleNone).
								Label("Continue Episode "+item.Title).
								Style(
									s.FontSize(10.5),
									s.FontWeight(s.Semibold),
									s.FontFeatures("tnum"),
									s.SingleLine(true),
									s.Ellipsis("…"),
									s.TextColor(s.RGBA(255, 255, 255, 0.96)),
								)
						})
					}
				}, func() {
					ui.Column().
						Role(ui.RoleNone).
						PassThrough(true).
						Style(
							s.Position(s.Absolute),
							s.Left(10),
							s.Right(10),
							s.Bottom(11),
							s.ZIndex(2),
							s.Align(s.Start),
							s.Gap(2),
						).Children(func() {
						if epLabel != "" {
							ui.Text(epLabel).
								Role(ui.RoleNone).
								Label("Continue Episode "+item.Title).
								Style(
									s.Width(s.Fill),
									s.FontSize(10.5),
									s.FontWeight(s.Semibold),
									s.FontFeatures("tnum"),
									s.SingleLine(true),
									s.Ellipsis("…"),
									s.TextAlign(s.Start),
									s.Dynamic(func() s.Attr {
										if colors().Dark {
											return s.TextColor(s.RGBA(255, 255, 255, 0.78))
										}
										return s.TextColor(colors().TextSecondary)
									}),
								)
						}
						ui.Text(item.Title).
							Role(ui.RoleNone).
							Label("Continue Title "+item.Title).
							Style(
								s.Width(s.Fill),
								s.FontSize(12),
								s.FontWeight(s.Medium),
								s.SingleLine(true),
								s.Ellipsis("…"),
								s.TextAlign(s.Start),
								s.Dynamic(func() s.Attr {
									if colors().Dark {
										return s.TextColor(s.RGBA(255, 255, 255, 0.90))
									}
									return s.TextColor(colors().TextPrimary)
								}),
							)
					})
				})
			})

			// Playback progress bar along the bottom edge
			if progressPct > 0 {
				ui.Box().
					Role(ui.RoleNone).
					PassThrough(true).
					Style(
						s.Position(s.Absolute),
						s.Left(0),
						s.Right(0),
						s.Bottom(0),
						s.Height(3.5),
						s.ZIndex(3),
						s.Background(s.RGBA(255, 255, 255, 0.22)),
					).Children(func() {
					ui.Box().Style(
						s.Width(s.Percent(progressPct)),
						s.Height(3.5),
						s.Background(studio.AccentBlue),
					)
				})
			}
		})

		// Crisp inset focus border overlay for the expanded active card (keeps Continue Image flush at W-2 x H-2)
		ui.Show(isActive, func() {
			ui.Box().
				Role(ui.RoleNone).
				PassThrough(true).
				Style(
					s.Position(s.Absolute),
					s.Insets(0),
					s.Radius(14),
					s.BorderWidth(2),
					s.ZIndex(4),
					ui.Animate(spotlightOverlayFadeTransition),
					s.Enter(s.Opacity(0)),
					s.Exit(s.Opacity(0)),
					s.Dynamic(func() s.Attr {
						if colors().Dark {
							return s.BorderColor(s.Hex("#FFFFFF"))
						}
						return s.BorderColor(s.Hex("#111827"))
					}),
				)
		})
	})
}

// renderHomeSpotlight renders an editorial zero-CLS Hero Stage over the full-window
// ambient cover backdrop paired with an interactive spring-animated Expanding Poster
// Showcase Strip: hovering any vertical 2:3 poster smoothly expands it into a wide
// white-bordered 16:9 backdrop card and updates the full-window backdrop, title, rating
// & synopsis above with 0.00 DIP vertical layout shift.
func (w *WelcomeWindow) renderHomeSpotlight(viewCtx context.Context, items []MediaCard, colors func() studio.Colors) {
	if len(items) == 0 {
		return
	}

	ui.Box().
		Role(ui.RoleNone).
		Label("Home Hero Spotlight").
		Style(
			s.Position(s.Relative),
			s.Width(s.Fill),
			s.Direction(s.Vertical),
			s.Align(s.Stretch),
			s.Justify(s.Start),
			s.Background(s.Transparent),
		).Children(func() {
		// Foreground Stage: Generous Top Whitespace + Fixed-Height Zero-CLS Editorial Lockup + Expanding Showcase Strip
		ui.Column().
			Role(ui.RoleNone).
			Label("Spotlight Content").
			Style(
				s.Position(s.Relative),
				s.ZIndex(3),
				s.Width(s.Fill),
				s.Align(s.Stretch),
				s.Dynamic(func() s.Attr {
					if isCompactLayout() {
						topPad := compactHeroTopPad(viewportTitleBar())
						gap := float32(24)
						if platform.IsShortViewport(viewportSize().Height) {
							gap = 18
						}
						return s.Of(s.Padding(topPad, 0, 8, 0), s.Gap(gap))
					}
					if isMobileShortLandscape() {
						return s.Of(s.Padding(74, 0, 8, 0), s.Gap(22))
					}
					return s.Of(s.Padding(124, 0, 8, 0), s.Gap(34))
				}),
			).Children(func() {
			// A. Left-Aligned Fixed-Height Editorial Lockup (strictly 148 DIP tall on desktop -> 0.00 DIP CLS across items!)
			ui.Box().
				Role(ui.RoleNone).
				Label("Spotlight Editorial Box").
				Style(
					s.Width(s.Fill),
					s.NoShrink(true),
					s.Overflow(s.Clip),
					s.Direction(s.Vertical),
					s.Align(s.Start),
					s.Justify(s.Start),
					s.Dynamic(func() s.Attr {
						if isCompactLayout() {
							h := float32(150)
							if platform.IsShortViewport(viewportSize().Height) {
								h = 136
							}
							return s.Of(s.Height(h), s.Padding(0, currentPagePadX()))
						}
						return s.Of(s.Height(148), s.Padding(0, studio.ContentPadX))
					}),
				).Children(func() {
				ui.Dynamic(func() {
					rawIdx := w.spotlightIdx.Get()
					idx := ((rawIdx % len(items)) + len(items)) % len(items)
					card := items[idx]

					var det *MediaDetail
					if w.deps.Library != nil {
						if d, ok := w.deps.Library.GetDetail(card.ID); ok && d != nil {
							det = d
						}
					}

					title := card.Title
					overview := html.UnescapeString(card.Overview)
					genres := card.Genres
					status := card.Status
					rating := card.Rating
					ratings := card.Ratings
					year := card.Year
					var externalIDs map[string]string
					if det != nil {
						if overview == "" {
							overview = html.UnescapeString(det.Overview)
						}
						if len(genres) == 0 {
							genres = det.Genres
						}
						if status == "" {
							status = det.Status
						}
						if rating <= 0 {
							rating = det.Rating
						}
						if len(ratings) == 0 {
							ratings = det.Ratings
						}
						if year <= 0 {
							year = det.Year
						}
						externalIDs = det.ExternalIDs
					}

					ui.Column().
						Role(ui.RoleNone).
						Style(
							s.Width(s.Fill),
							s.MaxWidth(540),
							s.Align(s.Start),
							s.Gap(0),
						).Children(func() {
						// 1. Fixed 48 DIP Single-Line Display Title (36 DIP on compact, zero wrap / zero CLS)
						ui.Box().
							Role(ui.RoleNone).
							Style(
								s.Width(s.Fill),
								s.NoShrink(true),
								s.Align(s.Start),
								s.Justify(s.Center),
								s.Dynamic(func() s.Attr {
									if isCompactLayout() {
										return s.Height(36)
									}
									return s.Height(48)
								}),
							).Children(func() {
							titleAttrs := []s.Attr{
								s.Width(s.Fill),
								s.FontWeight(s.Bold),
								s.LetterSpacing(-0.9),
								s.LineHeight(1.12),
								s.SingleLine(true),
								s.Ellipsis("…"),
								s.TextAlign(s.Start),
								s.Dynamic(func() s.Attr {
									fs := float32(40)
									if w.isBigScreen() {
										fs = w.scaleTokens().HeroTitleFontSize
									} else if isCompactLayout() {
										fs = 28
									}
									if colors().Dark {
										return s.Of(
											s.FontSize(fs),
											s.TextColor(s.Hex("#FFFFFF")),
											ui.TextShadow(0, 2, 20, s.RGBA(0, 0, 0, 0.55)),
										)
									}
									return s.Of(s.FontSize(fs), s.TextColor(s.Hex("#111827")))
								}),
							}
							if card.ID != "" {
								titleAttrs = append(titleAttrs, ui.Animate(heroTitleMatchTransition(card.ID)))
							}
							ui.Text(title).
								Role(ui.RoleNone).
								Label("Spotlight Title").
								Style(titleAttrs...)
						})

						// 2. Fixed 24 DIP Single-Line Metadata Row: "电影  •  2026   [IMDb] 8.0" (clean & uncluttered)
						ui.Row().
							Style(
								s.Width(s.Fill),
								s.Height(24),
								s.Margin(10, 0, 0, 0),
								s.NoShrink(true),
								s.Overflow(s.Clip),
								s.Align(s.Center),
								s.Justify(s.Start),
								s.Gap(10),
							).Children(func() {
							metaColor := func() s.Attr {
								if colors().Dark {
									return s.TextColor(s.RGBA(255, 255, 255, 0.84))
								}
								return s.TextColor(s.Hex("#374151"))
							}
							hasPrev := false
							kindText := ""
							switch card.Kind {
							case MediaMovie:
								kindText = i18n.T("welcome.nav.movies")
							case MediaSeries:
								kindText = i18n.T("welcome.nav.series")
							case MediaVideo:
								kindText = platformDisplayName(card.Platform)
							}
							if kindText != "" {
								ui.Text(kindText).Style(
									s.FontSize(14.5),
									s.FontWeight(s.Medium),
									s.SingleLine(true),
									s.NoShrink(true),
									s.Dynamic(metaColor),
								)
								hasPrev = true
							}
							if year > 0 {
								if hasPrev {
									renderHeroDotSeparator(colors)
								}
								yrStr := fmt.Sprintf("%d", year)
								if card.Kind == MediaSeries && detailIsOngoingStatus(status) {
									yrStr += "-"
								}
								ui.Text(yrStr).Style(
									s.FontSize(14.5),
									s.FontWeight(s.Medium),
									s.FontFeatures("tnum"),
									s.SingleLine(true),
									s.NoShrink(true),
									s.Dynamic(metaColor),
								)
								hasPrev = true
							} else if len(genres) > 0 {
								if hasPrev {
									renderHeroDotSeparator(colors)
								}
								ui.Text(genres[0]).Style(
									s.FontSize(14.5),
									s.FontWeight(s.Medium),
									s.SingleLine(true),
									s.NoShrink(true),
									s.Dynamic(metaColor),
								)
								hasPrev = true
							}
							if rating > 0 || len(ratings) > 0 {
								renderCinemaRatingBadges(rating, ratings, externalIDs, true, colors)
							}
						})

						// 3. Fixed 48 DIP 2-Line Synopsis Slot (reserves exact 2-line height even when overview is empty!)
						ui.Box().
							Role(ui.RoleNone).
							Style(
								s.Width(s.Fill),
								s.Height(48),
								s.Margin(14, 0, 0, 0),
								s.NoShrink(true),
								s.Overflow(s.Clip),
								s.Align(s.Start),
								s.Justify(s.Start),
							).Children(func() {
							if ov := strings.TrimSpace(overview); ov != "" {
								ui.Text(ov).Style(
									s.Width(s.Fill),
									s.FontSize(14),
									s.LineHeight(1.62),
									s.MaxLines(2),
									s.Ellipsis("…"),
									s.TextAlign(s.Start),
									s.Dynamic(func() s.Attr {
										if colors().Dark {
											return s.TextColor(s.RGBA(255, 255, 255, 0.80))
										}
										return s.TextColor(s.Hex("#4B5563"))
									}),
								)
							}
						})
					})
				})
			})

			// B. Expanding Poster Showcase Strip (matching "本周热门电影" in reference layout)
			ui.Column().Style(s.Width(s.Fill), s.Gap(14)).Children(func() {
				ui.Row().
					Style(
						s.Width(s.Fill),
						s.Align(s.Center),
						s.Justify(s.Start),
						s.Dynamic(func() s.Attr { return s.Padding(0, currentPagePadX()) }),
					).
					Children(func() {
						ui.Text(i18n.T("welcome.spotlight.featured")).
							Label("Spotlight Showcase Heading").
							Style(
								s.FontSize(19.5),
								s.FontWeight(s.Semibold),
								s.LetterSpacing(-0.3),
								s.TextAlign(s.Start),
								s.Dynamic(func() s.Attr {
									return s.TextColor(colors().TextPrimary)
								}),
							)
					})

				// Fixed-height Showcase Strip container (zero vertical CLS across hover transitions)
				ui.Box().
					Role(ui.RoleNone).
					Style(
						s.Width(s.Fill),
						s.NoShrink(true),
						s.Dynamic(func() s.Attr {
							if w.isBigScreen() {
								return s.Height(254)
							}
							if isCompactLayout() {
								return s.Height(176)
							}
							return s.Height(198)
						}),
					).
					Children(func() {
						w.renderHorizontalShelf(horizontalShelfOpts{
							key:         "home:spotlight-strip",
							label:       "Home Spotlight Strip",
							gap:         14,
							stepPx:      440,
							arrowTop:    77,
							usePagePadX: true,
						}, colors, func() {
							for i, item := range items {
								w.renderSpotlightExpandCard(viewCtx, i, len(items), item, colors)
							}
						})
					})
			})
		})
	})
}

// renderSpotlightExpandCard renders one interactive card in the Home Hero Expanding Showcase Strip.
// When active (hovered/selected), it springs open to a 332×188 (16:9) wide backdrop card with a crisp
// 2px pure-white focus ring and bottom-left title; when inactive, it stands as a 126×188 (2:3) poster.
func (w *WelcomeWindow) renderSpotlightExpandCard(viewCtx context.Context, idx, total int, card MediaCard, colors func() studio.Colors) {
	isActive := func() bool {
		if total <= 0 {
			return false
		}
		raw := w.spotlightIdx.Get()
		cur := ((raw % total) + total) % total
		return cur == idx
	}

	posterBmp, posterResolved := w.peekPoster("art:" + card.PosterKey)
	posterSig := ui.NewSignal(posterBmp)
	if !posterResolved && card.PosterKey != "" && w.deps.ArtworkLoader != nil {
		disposed := false
		ui.OnCleanup(func() { disposed = true })
		w.requestArtwork(viewCtx, card.PosterKey, func(bmp *ui.Bitmap) {
			w.poster.post(func() {
				if !disposed && bmp != nil {
					posterSig.Set(bmp)
				}
			})
		})
	}

	backdropKey := card.BackdropKey
	if backdropKey == "" && w.deps.Library != nil {
		if d, ok := w.deps.Library.GetDetail(card.ID); ok && d != nil && d.BackdropKey != "" {
			backdropKey = d.BackdropKey
		}
	}
	backdropBmp, backdropResolved := w.peekHeroPoster(backdropKey)
	backdropSig := ui.NewSignal(backdropBmp)
	if !backdropResolved && backdropKey != "" && backdropKey != card.PosterKey {
		disposed := false
		ui.OnCleanup(func() { disposed = true })
		w.requestHeroArtwork(viewCtx, backdropKey, func(bmp *ui.Bitmap) {
			w.poster.post(func() {
				if !disposed && bmp != nil {
					backdropSig.Set(bmp)
				}
			})
		})
	}

	focused := ui.NewSignal(false)
	scope := "nav:" + NavHome
	focusKey := "spotlight:" + card.ID
	if focusKey == "spotlight:" {
		focusKey = fmt.Sprintf("spotlight:%d", idx)
	}

	var btn ui.Element
	btn = ui.ButtonBase().
		Label("Spotlight Card "+card.Title).
		OnHover(func(in bool) {
			if in {
				w.spotlightIdx.Set(idx)
			}
		}).
		OnFocus(func(in bool) {
			focused.Set(in)
			if in {
				w.spotlightIdx.Set(idx)
				w.setFocusedCard(w.mediaCardContextTarget(card, scope, focusKey))
				w.scrollFocusedIntoView(btn)
			} else {
				w.clearFocusedCard(focusKey)
			}
		}).
		OnLongPress(func() {
			if w.isBigScreenPeek() {
				w.OpenCardContextMenu(w.mediaCardContextTarget(card, scope, focusKey))
			}
		}).
		OnClick(func() { w.OpenDetail(card.ID) }).
		Style(
			s.Position(s.Relative),
			s.NoShrink(true),
			s.Overflow(s.Clip),
			s.Align(s.Center),
			s.Justify(s.Center),
			s.Cursor(s.CursorPointer),
			ui.Animate(spotlightExpandTransition),
			s.Dynamic(func() s.Attr {
				sc := colors()
				activeW, inactiveW, cardH := spotlightCardMetrics(126)
				if w.isBigScreen() && focused.Get() {
					ring := s.Hex("#FFFFFF")
					if !sc.Dark {
						ring = sc.Brand
					}
					return s.Of(
						s.Width(activeW),
						s.Height(cardH),
						s.Radius(14),
						s.BorderWidth(BigScreenFocusRingWidth),
						s.BorderColor(ring),
						s.Scale(BigScreenFocusScale),
						s.Background(s.Hex("#141822")),
						s.Shadow(s.BoxShadow{Y: 16, Blur: 36, Color: s.RGBA(0, 0, 0, 0.60)}),
					)
				}
				if isActive() {
					if sc.Dark {
						return s.Of(
							s.Width(activeW),
							s.Height(cardH),
							s.Radius(14),
							s.BorderWidth(2),
							s.BorderColor(s.Hex("#FFFFFF")),
							s.Background(s.Hex("#141822")),
							s.Shadow(s.BoxShadow{Y: 14, Blur: 32, Color: s.RGBA(0, 0, 0, 0.56)}),
						)
					}
					return s.Of(
						s.Width(activeW),
						s.Height(cardH),
						s.Radius(14),
						s.BorderWidth(2.5),
						s.BorderColor(s.Hex("#111827")),
						s.Background(sc.TileSurface),
						s.Shadow(s.BoxShadow{Y: 12, Blur: 28, Color: s.RGBA(15, 23, 42, 0.22)}),
					)
				}
				if sc.Dark {
					return s.Of(
						s.Width(inactiveW),
						s.Height(cardH),
						s.Radius(12),
						s.BorderWidth(1),
						s.BorderColor(s.RGBA(255, 255, 255, 0.14)),
						s.Background(s.Hex("#141822")),
						s.Hover(s.BorderColor(s.RGBA(255, 255, 255, 0.42))),
					)
				}
				return s.Of(
					s.Width(inactiveW),
					s.Height(cardH),
					s.Radius(12),
					s.BorderWidth(1),
					s.BorderColor(s.RGBA(15, 23, 42, 0.12)),
					s.Background(sc.TileSurface),
					s.Shadow(s.BoxShadow{Y: 4, Blur: 12, Color: s.RGBA(15, 23, 42, 0.08)}),
					s.Hover(s.BorderColor(s.RGBA(15, 23, 42, 0.34))),
				)
			}),
		)
	w.registerFocusElement(scope, focusKey, btn, idx == 0, func() { w.OpenDetail(card.ID) })

	// Attach plugin card context menu on showcase strip cards too
	if slots := w.welcomeCardSlots(); slots.contextMenu {
		menuRes := slots.registry.ResolveSlot(pluginui.SlotWelcomeCardContextMenu, nil, w.cardEvalCtx(card))
		var menuMuts []pluginui.SlotMutation
		for _, it := range menuRes.Items {
			if it.Mutation != nil {
				menuMuts = append(menuMuts, *it.Mutation)
			}
		}
		menuMuts = append(menuMuts, menuRes.SlotAugments...)
		if len(menuMuts) > 0 {
			c := card
			btn.ContextMenu(func(m *ui.Menu) {
				for _, mut := range menuMuts {
					mt := mut
					label := firstNonEmptyStr(mt.Surface.Title, mt.ID)
					action := firstNonEmptyStr(mt.Surface.Action, mt.ID)
					m.Item(label).ID(mt.PluginID + ":" + mt.ID).OnClick(func() {
						payload := map[string]any{
							"mediaId":   c.ID,
							"mediaKind": string(c.Kind),
							"title":     c.Title,
							"sourceId":  c.SourceID,
						}
						for k, v := range mt.Surface.Meta {
							if _, exists := payload[k]; !exists {
								payload[k] = v
							}
						}
						w.emitPluginAction(mt.PluginID, firstNonEmptyStr(mt.Surface.SurfaceID, pluginui.SlotWelcomeCardContextMenu), action, payload)
						if mt.Surface.Route != "" && mt.Surface.Action == "" {
							w.NavigatePluginRoute(mt.Surface.Route)
						}
					})
				}
			})
		}
	}

	btn.Children(func() {
		// Artwork Layer: prefers wide backdrop when expanded, crisp vertical poster when collapsed
		activeBmp := func() *ui.Bitmap {
			if isActive() {
				if b := backdropSig.Get(); b != nil {
					return b
				}
			}
			if p := posterSig.Get(); p != nil {
				return p
			}
			return backdropSig.Get()
		}
		activeImg := func() ui.ImageSource {
			if b := activeBmp(); b != nil {
				return b
			}
			return nil
		}
		ui.Show(func() bool { return activeBmp() != nil }, func() {
			ui.Image(activeImg).
				Fit(ui.Cover).
				Style(s.Position(s.Absolute), s.Insets(0), s.ZIndex(0))
		}, func() {
			tint := detailCastTint(card.Title)
			ui.Box().
				Role(ui.RoleNone).
				PassThrough(true).
				Style(
					s.Position(s.Absolute),
					s.Insets(0),
					s.Align(s.Center),
					s.Justify(s.Center),
					ui.GradientFill(ui.LinearGradient{
						Angle: 145,
						Stops: []ui.GradientStop{
							{Color: tint.Alpha(0.28), At: 0.0},
							{Color: s.Hex("#141822"), At: 1.0},
						},
					}),
				).Children(func() {
				icon := "film"
				if card.Kind == MediaSeries {
					icon = "tv"
				}
				welcomeLineIcon(icon, 26, 1.5, studio.SubtleIconColor)
			})
		})

		// Smooth 3-stop Oklab bottom scrim for title legibility without hard edges
		ui.Box().
			Role(ui.RoleNone).
			PassThrough(true).
			Style(
				s.Position(s.Absolute),
				s.Left(0),
				s.Right(0),
				s.Bottom(0),
				s.Height(92),
				s.ZIndex(1),
				ui.GradientFill(ui.LinearGradient{
					Angle: 180,
					Oklab: true,
					Stops: []ui.GradientStop{
						{Color: s.RGBA(0, 0, 0, 0.0), At: 0.0},
						{Color: s.RGBA(0, 0, 0, 0.18), At: 0.46},
						{Color: s.RGBA(0, 0, 0, 0.74), At: 1.0},
					},
				}),
			)

		// Bottom-left crisp white title shown on expanded active card (or fallback when artwork absent)
		ui.Show(isActive, func() {
			ui.Row().
				Role(ui.RoleNone).
				PassThrough(true).
				Style(
					s.Position(s.Absolute),
					s.Left(14),
					s.Right(14),
					s.Bottom(13),
					s.ZIndex(2),
					s.Align(s.Center),
					s.Justify(s.SpaceBetween),
					s.Gap(8),
				).Children(func() {
				ui.Text(card.Title).Style(
					s.Grow(1),
					s.MinWidth(0),
					s.FontSize(16),
					s.FontWeight(s.Semibold),
					s.SingleLine(true),
					s.Ellipsis("…"),
					s.TextAlign(s.Start),
					s.TextColor(s.Hex("#FFFFFF")),
					ui.TextShadow(0, 1, 10, s.RGBA(0, 0, 0, 0.65)),
				)
				if card.Rating > 0 {
					ui.Row().
						Role(ui.RoleNone).
						Style(
							s.Padding(2.5, 7),
							s.Radius(6),
							s.Gap(3.5),
							s.Align(s.Center),
							s.NoShrink(true),
							s.Background(s.RGBA(10, 12, 16, 0.66)),
							s.BorderWidth(1),
							s.BorderColor(s.RGBA(255, 255, 255, 0.16)),
						).Children(func() {
						welcomeFilledStarIcon(10, detailHeroGoldColor)
						ui.Text(fmt.Sprintf("%.1f", card.Rating)).Style(
							s.FontSize(11),
							s.FontWeight(s.Semibold),
							s.FontFeatures("tnum"),
							s.TextColor(s.Hex("#FFFFFF")),
						)
					})
				}
			})
		}, func() {
			// Subtle single-line title on collapsed poster bottom if no poster art is loaded yet
			ui.Show(func() bool { return posterSig.Get() == nil }, func() {
				ui.Text(card.Title).
					Role(ui.RoleNone).
					Style(
						s.Position(s.Absolute),
						s.Left(10),
						s.Right(10),
						s.Bottom(10),
						s.ZIndex(2),
						s.FontSize(12),
						s.FontWeight(s.Medium),
						s.SingleLine(true),
						s.Ellipsis("…"),
						s.TextAlign(s.Start),
						s.TextColor(s.RGBA(255, 255, 255, 0.90)),
					)
			})
		})
	})
}

func (w *WelcomeWindow) renderQuickOpenCard(colors func() studio.Colors) {
	studio.StudioCard("Quick Open Card", colors, s.Of(
		s.Position(s.Relative),
		s.Padding(20, studio.CardPadX),
		s.Dynamic(func() s.Attr {
			if colors().Dark {
				return ui.GradientFill(ui.RadialGradient{
					Center: ui.Point{X: 0.85, Y: 0.20},
					Oklab:  true,
					Stops: []ui.GradientStop{
						{Color: studio.AccentBlue.Alpha(0.14), At: 0.0},
						{Color: studio.AccentViolet.Alpha(0.06), At: 0.45},
						{Color: colors().CardBg, At: 1.0},
					},
				})
			}
			return ui.GradientFill(ui.RadialGradient{
				Center: ui.Point{X: 0.85, Y: 0.20},
				Oklab:  true,
				Stops: []ui.GradientStop{
					{Color: studio.AccentBlue.Alpha(0.07), At: 0.0},
					{Color: colors().CardBg, At: 1.0},
				},
			})
		}),
	), func() {
		ui.Row().Style(
			s.Width(s.Fill),
			s.Dynamic(func() s.Attr {
				if isCompactLayout() {
					return s.Of(s.Direction(s.Vertical), s.Align(s.Stretch), s.Gap(16))
				}
				return s.Of(s.Direction(s.Horizontal), s.Align(s.Start), s.Gap(22))
			}),
		).Children(func() {
			// Left: calm local player drop zone & immediate open actions
			ui.Column().Style(
				s.MinWidth(0),
				s.Align(s.Start),
				s.Gap(10),
				s.Dynamic(func() s.Attr {
					if isCompactLayout() {
						return s.Width(s.Fill)
					}
					return s.Grow(1.15)
				}),
			).Children(func() {
				ui.Row().Style(s.Align(s.Center), s.Justify(s.Start), s.Gap(8)).Children(func() {
					welcomeLineIcon("film", 18, 1.65, studio.PrimaryIconColor)
					ui.Text(i18n.T("welcome.quickOpen.title")).Style(
						s.FontSize(15),
						s.FontWeight(s.Semibold),
						s.TextAlign(s.Start),
						s.Dynamic(func() s.Attr { return s.TextColor(colors().TextPrimary) }),
					)
				})
				ui.Text(i18n.T("welcome.quickOpen.dropHint")).Style(
					s.Width(s.Fill),
					s.FontSize(12.5),
					s.LineHeight(1.5),
					s.TextAlign(s.Start),
					s.Dynamic(func() s.Attr { return s.TextColor(colors().TextSecondary) }),
				)
				ui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Align(s.Center), s.Justify(s.Start), s.Gap(8), s.Padding(4, 0, 0, 0)).Children(func() {
					ui.ButtonBase().
						Label(i18n.T("welcome.quickOpen.openFile")).
						OnClick(w.triggerOpenFile).
						Style(studio.PrimaryBtnStyle(colors), s.Height(34), s.Radius(999), s.Padding(0, 16), s.Gap(6), s.Align(s.Center), s.Justify(s.Center)).
						Children(func() {
							ui.Text(i18n.T("welcome.quickOpen.openFile")).Style(s.FontSize(12.5), s.FontWeight(s.Semibold))
						})
					ui.ButtonBase().
						Label(i18n.T("welcome.quickOpen.openURL")).
						OnClick(w.triggerOpenURL).
						Style(studio.SecondaryBtnStyle(colors), s.Height(34), s.Radius(999), s.Padding(0, 16), s.Gap(6), s.Align(s.Center), s.Justify(s.Center)).
						Children(func() {
							ui.Text(i18n.T("welcome.quickOpen.openURL")).Style(s.FontSize(12.5), s.FontWeight(s.Medium))
						})
				})
			})

			// Adaptive hairline separator (vertical on desktop, horizontal on compact)
			ui.Box().Style(
				s.NoShrink(true),
				s.Dynamic(func() s.Attr {
					if isCompactLayout() {
						return s.Of(s.Width(s.Fill), s.Height(1), s.Background(colors().Hairline))
					}
					return s.Of(s.Width(1), s.Height(104), s.Background(colors().Hairline))
				}),
			)

			// Right: dismissible callout to connect local folders / Cloudflare R2 / S3 / NAS for poster wall
			ui.Column().Style(
				s.MinWidth(0),
				s.Align(s.Start),
				s.Gap(8),
				s.Dynamic(func() s.Attr {
					if isCompactLayout() {
						return s.Width(s.Fill)
					}
					return s.Grow(1)
				}),
			).Children(func() {
				ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.Start), s.Gap(6)).Children(func() {
					welcomeLineIcon("sparkles", 15, 1.8, detailBrandIconColor)
					ui.Text(i18n.T("welcome.quickOpen.libraryTitle")).Style(
						s.Grow(1),
						s.MinWidth(0),
						s.FontSize(14),
						s.FontWeight(s.Semibold),
						s.TextAlign(s.Start),
						s.Dynamic(func() s.Attr { return s.TextColor(colors().TextPrimary) }),
					)
					ui.ButtonBase().
						Label(i18n.T("welcome.quickOpen.dismiss")).
						Tooltip(i18n.T("welcome.quickOpen.dismiss")).
						OnClick(func() { w.quickOpenDismissed.Set(true) }).
						Style(
							s.Width(22),
							s.Height(22),
							s.Radius(6),
							s.Align(s.Center),
							s.Justify(s.Center),
							s.Cursor(s.CursorPointer),
							s.Dynamic(func() s.Attr {
								return s.Hover(s.Background(colors().HoverBg))
							}),
						).Children(func() {
						welcomeLineIcon("x", 13, 1.75, studio.SubtleIconColor)
					})
				})
				ui.Text(i18n.T("welcome.quickOpen.libraryHint")).Style(
					s.Width(s.Fill),
					s.FontSize(12),
					s.LineHeight(1.48),
					s.TextAlign(s.Start),
					s.Dynamic(func() s.Attr { return s.TextColor(colors().TextSecondary) }),
				)
				ui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Align(s.Center), s.Justify(s.Start), s.Gap(5)).Children(func() {
					for _, proto := range []string{"Local", "R2 / S3", "SMB", "WebDAV", "Jellyfin", "Plex"} {
						ui.Badge(proto).Style(studio.BadgeStyle(colors, ""), s.Height(20), s.Padding(0, 7), s.FontSize(10.5))
					}
				})
				ui.Row().Style(s.Align(s.Center), s.Justify(s.Start), s.Padding(2, 0, 0, 0)).Children(func() {
					ui.ButtonBase().
						Label(i18n.T("welcome.quickOpen.connectSources")).
						OnClick(func() { w.openAddSourceModal() }).
						Style(studio.SecondaryBtnStyle(colors), s.Height(32), s.Radius(999), s.Padding(0, 14), s.Gap(6), s.Align(s.Center), s.Justify(s.Center)).
						Children(func() {
							welcomeLineIcon("plus", 13, 1.8, studio.MutedIconColor)
							ui.Text(i18n.T("welcome.quickOpen.connectSources")).Style(s.FontSize(12), s.FontWeight(s.Medium))
						})
				})
			})
		})
	})
}

func (w *WelcomeWindow) continueWideCard(viewCtx context.Context, item ContinueItem, colors func() studio.Colors) {
	hovered := ui.NewSignal(false)
	focused := ui.NewSignal(false)
	ratio := item.ProgressRatio()

	posterSourceURL := continuePosterSourceURL(item)
	var initialBmp *ui.Bitmap
	var resolved bool
	if item.BackdropKey != "" {
		initialBmp, resolved = w.peekPoster("art:" + item.BackdropKey)
	} else if item.PosterKey != "" {
		initialBmp, resolved = w.peekPoster("art:" + item.PosterKey)
	} else if posterSourceURL != "" {
		initialBmp, resolved = w.peekPoster("hist:" + posterSourceURL)
	}
	thumbSig := ui.NewSignal(initialBmp)
	if !resolved {
		disposed := false
		ui.OnCleanup(func() { disposed = true })
		if item.BackdropKey != "" && w.deps.ArtworkLoader != nil {
			w.requestArtwork(viewCtx, item.BackdropKey, func(bmp *ui.Bitmap) {
				w.poster.post(func() {
					if !disposed && bmp != nil {
						thumbSig.Set(bmp)
					}
				})
			})
		} else if item.PosterKey != "" && w.deps.ArtworkLoader != nil {
			w.requestArtwork(viewCtx, item.PosterKey, func(bmp *ui.Bitmap) {
				w.poster.post(func() {
					if !disposed && bmp != nil {
						thumbSig.Set(bmp)
					}
				})
			})
		} else if posterSourceURL != "" {
			he := model.HistoryEntry{
				URL:       posterSourceURL,
				Name:      item.Title,
				Progress:  item.Position,
				Duration:  item.Duration,
				IsNetwork: item.IsNetwork && strings.TrimSpace(item.LocalPath) == "",
			}
			if w.canLoadHistoryPoster(he) {
				w.requestHistoryPoster(viewCtx, he, func(bmp *ui.Bitmap) {
					w.poster.post(func() {
						if !disposed && bmp != nil {
							thumbSig.Set(bmp)
						}
					})
				})
			}
		}
	}

	ui.Box().
		OnHover(hovered.Set).
		Style(
			s.Position(s.Relative),
			s.NoShrink(true),
			s.Dynamic(func() s.Attr {
				return s.Width(shelfCardWidth(232, 196, 28))
			}),
		).Children(func() {
		var btn ui.Element
		scope := "nav:" + NavHome
		focusKey := "continue-wide:" + item.ID
		openCard := func() {
			if item.URL != "" {
				w.playURL(item.URL)
			} else if item.MediaID != "" {
				w.OpenDetail(item.MediaID)
			}
		}
		btn = ui.ButtonBase().
			Label("Continue "+item.Title).
			OnFocus(func(in bool) {
				focused.Set(in)
				if in {
					w.setFocusedCard(w.continueContextTarget(item, scope, focusKey))
					w.scrollFocusedIntoView(btn)
				} else {
					w.clearFocusedCard(focusKey)
				}
			}).
			OnLongPress(func() {
				if w.isBigScreenPeek() {
					w.OpenCardContextMenu(w.continueContextTarget(item, scope, focusKey))
				}
			}).
			OnClick(openCard).
			Style(
				s.Direction(s.Vertical),
				s.Align(s.Stretch),
				s.Justify(s.Start),
				s.Width(s.Fill),
				s.Gap(8),
				s.Cursor(s.CursorPointer),
			)
		w.registerFocusElement(scope, focusKey, btn, false, openCard)
		btn.Children(func() {
			// 16:9 Wide Thumbnail Surface
			ui.Box().
				Role(ui.RoleNone).
				Label("Continue Thumb "+item.Title).
				Style(
					s.Position(s.Relative),
					s.Width(s.Fill),
					s.AspectRatio(16.0/9.0),
					s.Radius(12),
					s.BorderWidth(1),
					s.Overflow(s.Clip),
					s.Align(s.Center),
					s.Justify(s.Center),
					ui.Animate(detailCardTransition),
					s.Dynamic(func() s.Attr {
						sc := colors()
						if w.isBigScreen() && focused.Get() {
							ring := s.Hex("#FFFFFF")
							if !sc.Dark {
								ring = sc.Brand
							}
							return s.Of(
								s.Background(sc.TileSurface),
								s.BorderWidth(BigScreenFocusRingWidth),
								s.BorderColor(ring),
								s.Scale(BigScreenFocusScale),
								s.Shadow(s.BoxShadow{Y: 14, Blur: 32, Color: s.RGBA(0, 0, 0, 0.56)}),
							)
						}
						if hovered.Get() || focused.Get() {
							return s.Of(
								s.Background(sc.TileSurface),
								s.BorderColor(sc.WellHoverBorder),
								s.Y(-2),
								s.Shadow(s.BoxShadow{Y: 10, Blur: 24, Color: sc.Shadow}),
							)
						}
						return s.Of(
							s.Background(sc.TileSurface),
							s.BorderColor(sc.CardBorder),
						)
					}),
				).Children(func() {
				ui.Show(func() bool { return thumbSig.Get() != nil }, func() {
					ui.Image(func() ui.ImageSource { return thumbSig.Get() }).
						Fit(ui.Cover).
						Label("Continue Image "+item.Title).
						Style(s.Position(s.Absolute), s.Insets(0), s.ZIndex(0))
				}, func() {
					iconName := "film"
					if isAudioFilename(posterSourceURL) {
						iconName = "music"
					}
					welcomeLineIcon(iconName, 24, 1.5, studio.SubtleIconColor)
				})

				// Bottom dark gradient scrim (only over actual artwork so placeholders stay clean)
				ui.Show(func() bool { return thumbSig.Get() != nil }, func() {
					ui.Box().
						Role(ui.RoleNone).
						PassThrough(true).
						Style(
							s.Position(s.Absolute),
							s.Left(0),
							s.Right(0),
							s.Bottom(0),
							s.Height(52),
							s.ZIndex(1),
							ui.GradientFill(ui.LinearGradient{
								Angle: 180,
								Stops: []ui.GradientStop{
									{Color: s.RGBA(0, 0, 0, 0.0), At: 0.0},
									{Color: s.RGBA(0, 0, 0, 0.68), At: 1.0},
								},
							}),
						)
				})

				// Top-left source & offline badges
				ui.Row().
					PassThrough(true).
					Style(s.Position(s.Absolute), s.Top(8), s.Left(8), s.ZIndex(2), s.Gap(4)).
					Children(func() {
						badge := continueSourceBadge(item)
						if badge != "" {
							ui.Box().Style(
								s.Padding(2, 6),
								s.Radius(5),
								s.BorderWidth(1),
								s.BorderColor(s.RGBA(255, 255, 255, 0.14)),
								s.Background(s.RGBA(10, 12, 16, 0.66)),
							).Children(func() {
								ui.Text(badge).Style(
									s.FontSize(10),
									s.FontWeight(s.Medium),
									s.TextColor(s.RGBA(255, 255, 255, 0.94)),
								)
							})
						}
						if item.IsOffline {
							ui.Box().Style(
								s.Padding(2, 6),
								s.Radius(5),
								s.Background(studio.LightColors.Positive.Alpha(0.90)),
							).Children(func() {
								ui.Text(i18n.T("welcome.badge.offline")).Style(
									s.FontSize(10),
									s.FontWeight(s.Semibold),
									s.TextColor(s.Hex("#FFFFFF")),
								)
							})
						}
						if item.IsNextUp {
							ui.Box().Style(
								s.Padding(2, 6),
								s.Radius(5),
								s.Background(studio.AccentBlue.Alpha(0.90)),
							).Children(func() {
								ui.Text(i18n.T("welcome.badge.nextUp")).Style(
									s.FontSize(10),
									s.FontWeight(s.Semibold),
									s.TextColor(s.Hex("#FFFFFF")),
								)
							})
						}
					})

				// Hover center Play button overlay
				ui.Box().
					PassThrough(true).
					Style(
						s.Position(s.Absolute),
						s.Insets(0),
						s.ZIndex(2),
						s.Align(s.Center),
						s.Justify(s.Center),
					).Children(func() {
					ui.Box().
						PassThrough(true).
						Style(
							s.Width(42),
							s.Height(42),
							s.Radius(21),
							s.Align(s.Center),
							s.Justify(s.Center),
							s.Background(s.RGBA(10, 12, 16, 0.72)),
							s.BorderWidth(1),
							s.BorderColor(s.RGBA(255, 255, 255, 0.30)),
							ui.Animate(detailCardTransition),
							s.Dynamic(func() s.Attr {
								if hovered.Get() {
									return s.Of(s.Opacity(1), s.Scale(1.0))
								}
								return s.Of(s.Opacity(0), s.Scale(0.88))
							}),
						).Children(func() {
						welcomeFilledPlayIcon(14, whiteIconColor)
					})
				})

				// Bottom-right remaining time pill
				if remStr := formatRemaining(item.Remaining); remStr != "" {
					ui.Box().
						PassThrough(true).
						Style(
							s.Position(s.Absolute),
							s.Right(8),
							s.Bottom(9),
							s.ZIndex(2),
							s.Padding(2, 6),
							s.Radius(4),
							s.Background(s.RGBA(0, 0, 0, 0.68)),
						).Children(func() {
						ui.Text(remStr).Style(
							s.FontSize(10),
							s.FontWeight(s.Medium),
							s.FontFeatures("tnum"),
							s.TextColor(s.RGBA(255, 255, 255, 0.94)),
						)
					})
				}

				// Bottom progress hairline
				if ratio > 0 {
					pct := max(ratio*100, float32(3))
					ui.Box().
						PassThrough(true).
						Style(
							s.Position(s.Absolute),
							s.Left(0),
							s.Right(0),
							s.Bottom(0),
							s.ZIndex(3),
							s.Height(3.5),
							s.Background(s.RGBA(255, 255, 255, 0.22)),
						).Children(func() {
						ui.Box().Style(
							s.Width(s.Percent(pct)),
							s.Height(3.5),
							s.Background(studio.AccentBlue),
						)
					})
				}
			})

			// Title + subtitle
			ui.Column().Style(s.Width(s.Fill), s.MinWidth(0), s.Align(s.Start), s.Gap(2)).Children(func() {
				ui.Text(item.Title).
					Role(ui.RoleNone).
					Label("Continue Title "+item.Title).
					Style(
						s.FontSize(13),
						s.FontWeight(s.Semibold),
						s.SingleLine(true),
						s.Ellipsis("…"),
						s.TextAlign(s.Start),
						s.Dynamic(func() s.Attr { return s.TextColor(colors().TextPrimary) }),
					)
				var wideDet *MediaDetail
				if item.MediaID != "" && w.deps.Library != nil {
					if d, ok := w.deps.Library.GetDetail(item.MediaID); ok && d != nil {
						wideDet = d
					}
				}
				sub := item.Subtitle
				if epLabel := continueEpisodeLabel(item, wideDet); epLabel != "" {
					sub = continueEpisodeSubtitle(item, wideDet, epLabel)
				}
				if sub != "" {
					ui.Text(sub).Style(
						s.FontSize(11.5),
						s.FontFeatures("tnum"),
						s.SingleLine(true),
						s.Ellipsis("…"),
						s.TextAlign(s.Start),
						s.Dynamic(func() s.Attr { return s.TextColor(colors().TextSecondary) }),
					)
				}
			})
		})

		// Top-right hover quick actions: Mark Watched & Remove from Continue Watching
		ui.Row().
			Style(
				s.Position(s.Absolute),
				s.Top(7),
				s.Right(7),
				s.ZIndex(3),
				s.Gap(4),
				ui.Animate(studio.RowTransition),
				s.Dynamic(func() s.Attr {
					if hovered.Get() {
						return s.Opacity(1)
					}
					return s.Opacity(0)
				}),
			).Children(func() {
			if item.MediaID != "" && w.deps.Library != nil {
				ui.ButtonBase().
					Label(i18n.T("welcome.continue.markWatched")+" "+item.Title).
					Tooltip(i18n.T("welcome.continue.markWatched")).
					OnClick(func() {
						_ = w.deps.Library.MarkWatched(item.MediaID, item.EpisodeID, true)
						w.Refresh()
					}).
					Style(
						s.Width(24),
						s.Height(24),
						s.Radius(12),
						s.Align(s.Center),
						s.Justify(s.Center),
						s.Background(s.RGBA(0, 0, 0, 0.72)),
						s.BorderWidth(1),
						s.BorderColor(s.RGBA(255, 255, 255, 0.16)),
						s.Cursor(s.CursorPointer),
					).Children(func() {
					welcomeLineIcon("check", 12, 2.0, whiteIconColor)
				})
			}
			ui.ButtonBase().
				Label(i18n.T("welcome.continue.remove")+" "+item.Title).
				Tooltip(i18n.T("welcome.continue.remove")).
				OnClick(func() {
					if strings.HasPrefix(item.ID, "hist:") {
						if w.deps.History != nil {
							_ = w.deps.History.Remove(strings.TrimPrefix(item.ID, "hist:"))
						}
					} else if w.deps.Library != nil {
						_ = w.deps.Library.RemoveContinue(item.ID)
					}
					w.Refresh()
				}).
				Style(
					s.Width(24),
					s.Height(24),
					s.Radius(12),
					s.Align(s.Center),
					s.Justify(s.Center),
					s.Background(s.RGBA(0, 0, 0, 0.72)),
					s.BorderWidth(1),
					s.BorderColor(s.RGBA(255, 255, 255, 0.16)),
					s.Cursor(s.CursorPointer),
				).Children(func() {
				welcomeLineIcon("x", 12, 2.0, whiteIconColor)
			})
		})
	})
}

func whiteIconColor(bool) s.Color { return s.Hex("#FFFFFF") }

func renderOfflineMicroBadge(label, text string, extra ...s.Attr) {
	attrs := []s.Attr{
		s.Padding(2, 6),
		s.Radius(5),
		s.Gap(3),
		s.Align(s.Center),
		s.Justify(s.Center),
		s.Background(s.RGBA(12, 166, 114, 0.92)),
	}
	attrs = append(attrs, extra...)
	ui.Row().
		PassThrough(true).
		Label(label).
		Style(attrs...).
		Children(func() {
			welcomeLineIcon("check", 10, 2.2, whiteIconColor)
			ui.Text(text).
				Role(ui.RoleNone).
				Style(
					s.FontSize(9.5),
					s.FontWeight(s.Semibold),
					s.FontFeatures("tnum"),
					s.SingleLine(true),
					s.TextColor(s.Hex("#FFFFFF")),
				)
		})
}

func renderDownloadingMicroBadge(label, text string, extra ...s.Attr) {
	attrs := []s.Attr{
		s.Padding(2, 6),
		s.Radius(5),
		s.Gap(3),
		s.Align(s.Center),
		s.Justify(s.Center),
		s.Background(studio.AccentBlue.Alpha(0.92)),
	}
	attrs = append(attrs, extra...)
	ui.Row().
		PassThrough(true).
		Label(label).
		Style(attrs...).
		Children(func() {
			welcomeLineIcon("download", 10, 2.0, whiteIconColor)
			ui.Text(text).
				Role(ui.RoleNone).
				Style(
					s.FontSize(9.5),
					s.FontWeight(s.Semibold),
					s.FontFeatures("tnum"),
					s.SingleLine(true),
					s.TextColor(s.Hex("#FFFFFF")),
				)
		})
}

func (w *WelcomeWindow) renderPluginHomeSection(m pluginui.SlotMutation, colors func() studio.Colors) {
	ui.Column().
		Label("Plugin Home Section "+m.ID).
		Style(s.Width(s.Fill), s.Gap(10)).
		Children(func() {
			if m.Surface.Title != "" {
				var onAction func()
				actionLabel := ""
				if m.Surface.Route != "" {
					actionLabel = i18n.T("welcome.action.viewAll")
					route := m.Surface.Route
					onAction = func() { w.NavigatePluginRoute(route) }
				}
				w.sectionHeader(m.Surface.Title, 0, actionLabel, onAction, colors)
			}
			if m.Surface.Mode == pluginui.SurfaceModeWebView {
				surfID := firstNonEmptyStr(m.Surface.SurfaceID, m.ID)
				if host := w.resolveWebViewHost(m.PluginID, surfID, m.Surface.Entry); host != nil {
					studio.StudioCard("Plugin Home WebView "+m.ID, colors, s.Of(s.Padding(12), s.Align(s.Stretch)), func() {
						w.renderWelcomeWebView(host, "Plugin Home WebView "+m.ID, 240, colors)
					})
					return
				}
			}
			if surf, ok := w.resolveSDUISurface(m.PluginID, firstNonEmptyStr(m.Surface.SurfaceID, m.ID)); ok {
				pluginui.RenderSDUI(surf, w.sduiRenderContext(colors, m.PluginID, surf.SurfaceID, nil))
			}
		})
}

func (w *WelcomeWindow) posterRowItem(viewCtx context.Context, scope string, card MediaCard, colors func() studio.Colors) {
	ui.Box().Style(
		s.NoShrink(true),
		s.Dynamic(func() s.Attr {
			if w.isBigScreen() {
				return s.Width(w.scaleTokens().PosterCardWidth)
			}
			if isCompactLayout() {
				return s.Width(124)
			}
			return s.Width(148)
		}),
	).Children(func() {
		w.posterCard(viewCtx, scope, card, colors)
	})
}

func (w *WelcomeWindow) cardEvalCtx(card MediaCard) map[string]any {
	ctx := w.slotEvalCtx()
	ctx["mediaId"] = card.ID
	ctx["mediaKind"] = string(card.Kind)
	ctx["title"] = card.Title
	ctx["year"] = card.Year
	ctx["sourceId"] = card.SourceID
	ctx["favorite"] = card.Favorite
	ctx["isOffline"] = card.IsOffline
	return ctx
}

func (w *WelcomeWindow) welcomeCardBadges(card MediaCard) []pluginui.SlotMutation {
	if !w.hasWelcomeCardBadgeSlots() {
		return nil
	}
	res := w.cardSlots.registry.ResolveSlot(pluginui.SlotWelcomeCardBadges, nil, w.cardEvalCtx(card))
	var badges []pluginui.SlotMutation
	for _, item := range res.Items {
		if item.Mutation != nil {
			badges = append(badges, *item.Mutation)
		}
	}
	return append(badges, res.SlotAugments...)
}

func formatMediaCardEpisodeLabel(card MediaCard) string {
	if card.CurrentEpisode > 0 {
		if card.CurrentSeason > 1 {
			return i18n.Tf("welcome.card.seasonEpisode", map[string]any{
				"season":  card.CurrentSeason,
				"episode": card.CurrentEpisode,
			})
		}
		return i18n.Tf("welcome.card.episodeNum", map[string]any{
			"episode": card.CurrentEpisode,
		})
	}
	return strings.TrimSpace(card.EpisodeCode)
}

func formatMediaCardStatus(card MediaCard) (string, bool) {
	if card.Live {
		parts := make([]string, 0, 3)
		if card.OriginalTitle != "" && card.OriginalTitle != card.Title {
			parts = append(parts, card.OriginalTitle)
		}
		if len(card.Genres) > 0 {
			parts = append(parts, strings.Join(card.Genres, " / "))
		}
		if len(card.Countries) > 0 {
			parts = append(parts, card.Countries[0])
		}
		return strings.Join(parts, " · "), false
	}
	if card.Kind == MediaSeries && card.EpisodeCount > 0 {
		if card.Watched {
			return i18n.T("welcome.card.watched") + " · " + i18n.Tf("welcome.card.totalEpisodes", map[string]any{
				"count": card.EpisodeCount,
			}), false
		}
		if card.Position > 0 {
			epLbl := formatMediaCardEpisodeLabel(card)
			if epRatio := card.EpisodeProgressRatio(); epRatio > 0 {
				pct := max(1, int(math.Round(float64(epRatio*100))))
				if epLbl != "" {
					return fmt.Sprintf("%s · %d%%", epLbl, pct), true
				}
				return i18n.Tf("welcome.card.progressPct", map[string]any{"pct": pct}), true
			}
			if epLbl != "" {
				if card.WatchedCount > 0 {
					return fmt.Sprintf("%s · %d/%d", epLbl, card.WatchedCount, card.EpisodeCount), true
				}
				return epLbl, true
			}
		}
		if card.WatchedCount > 0 {
			epLbl := formatMediaCardEpisodeLabel(card)
			if epLbl != "" {
				return fmt.Sprintf("%s · %d/%d", epLbl, card.WatchedCount, card.EpisodeCount), true
			}
			return i18n.Tf("welcome.card.watchedEps", map[string]any{
				"watched": card.WatchedCount,
				"total":   card.EpisodeCount,
			}), true
		}
		return "", false
	}

	if card.Watched {
		return i18n.T("welcome.card.watched"), false
	}
	if ratio := card.ProgressRatio(); ratio > 0 {
		pct := max(1, int(math.Round(float64(ratio*100))))
		pctStr := i18n.Tf("welcome.card.progressPct", map[string]any{"pct": pct})
		dur := card.ProgressDur
		if dur <= 0 {
			dur = card.Duration
		}
		if remStr := formatRemaining(dur - card.Position); remStr != "" {
			return pctStr + " · " + remStr, true
		}
		return pctStr, true
	}
	return "", false
}

func renderCardProgressBar(label string, ratio float32) {
	if ratio <= 0 {
		return
	}
	pct := max(ratio*100, float32(3))
	ui.Box().
		Role(ui.RoleNone).
		Label(label).
		PassThrough(true).
		Style(
			s.Position(s.Absolute),
			s.Left(0),
			s.Right(0),
			s.Bottom(0),
			s.ZIndex(3),
			s.Height(3.5),
			s.Background(s.RGBA(255, 255, 255, 0.22)),
		).Children(func() {
		ui.Box().Style(
			s.Width(s.Percent(pct)),
			s.Height(3.5),
			s.Background(studio.AccentBlue),
		)
	})
}

func renderCardWatchedBadge(label string, top, right float32) {
	ui.Box().
		Role(ui.RoleNone).
		Label(label).
		PassThrough(true).
		Style(
			s.Position(s.Absolute),
			s.Top(top),
			s.Right(right),
			s.ZIndex(2),
			s.Width(18),
			s.Height(18),
			s.Radius(9),
			s.Align(s.Center),
			s.Justify(s.Center),
			s.Background(studio.LightColors.Positive.Alpha(0.92)),
			s.Shadow(s.BoxShadow{Y: 2, Blur: 6, Color: s.RGBA(0, 0, 0, 0.35)}),
		).Children(func() {
		welcomeLineIcon("check", 10, 2.2, whiteIconColor)
	})
}

// Keep free-form catalog copy within the native single-line metadata row.
// Technical badges and progress indicators have their own display semantics.
func cardMetadataParts(card MediaCard, parts []string) []string {
	if !catalogMediaID(card.ID) {
		return parts
	}
	if subtitle := strings.TrimSpace(card.Subtitle); subtitle != "" {
		parts = []string{subtitle}
	}
	source := firstNonEmptyStr(card.SourceName, welcomeText("Online", "在线"))
	if card.MultipleSources {
		source = i18n.T("welcome.card.multipleSources")
	}
	if slices.Contains(parts, source) {
		return parts
	}
	return append([]string{source}, parts...)
}

func (w *WelcomeWindow) loadCardArtwork(viewCtx context.Context, artKey string) (ui.Reader[*ui.Bitmap], ui.Reader[bool]) {
	initialBmp, resolved := w.peekPoster("art:" + artKey)
	bmpSig := ui.NewSignal(initialBmp)
	pending := !resolved && artKey != "" && w.deps.ArtworkLoader != nil
	loading := ui.NewSignal(pending)
	if pending {
		loadCtx, cancel := context.WithCancel(viewCtx)
		ui.OnCleanup(cancel)
		w.requestArtwork(loadCtx, artKey, func(bmp *ui.Bitmap) {
			w.poster.post(func() {
				if loadCtx.Err() == nil {
					bmpSig.Set(bmp)
					loading.Set(false)
				}
			})
		})
	}
	return bmpSig, loading
}

func renderCardArtworkPlaceholder(loading ui.Reader[bool], icon string) {
	ui.Show(loading.Get, func() {
		ui.Spinner().PassThrough(true).Label(i18n.T("player.loading")).
			Style(s.Width(22), s.Height(22))
	}, func() {
		welcomeLineIcon(icon, 26, 1.5, studio.SubtleIconColor)
	})
}

func (w *WelcomeWindow) openHomeCard(card MediaCard, matchTag string) {
	// A visible shelf can outlive the app's bounded card cache.
	if catalogMediaID(card.ID) {
		if lib, ok := w.deps.Library.(interface{ RestoreCatalogHeader(MediaCard) }); ok {
			lib.RestoreCatalogHeader(card)
		}
	}
	w.openDetailFrom(card.ID, matchTag)
}

func (w *WelcomeWindow) posterCard(viewCtx context.Context, scope string, card MediaCard, colors func() studio.Colors) {
	hovered := ui.NewSignal(false)
	focused := ui.NewSignal(false)
	highlighted := func() bool { return hovered.Get() || focused.Get() }
	progressRatio := card.ProgressRatio()
	bottomInset := float32(8)
	if progressRatio > 0 {
		bottomInset = 11
	}
	bmpSig, loading := w.loadCardArtwork(viewCtx, card.PosterKey)

	matchTag := "poster:" + scope + ":" + card.ID
	focusScope := "nav:" + w.CurrentNav()
	if strings.HasPrefix(scope, "home:") {
		focusScope = "nav:" + NavHome
	}
	var btn ui.Element
	btn = ui.ButtonBase().
		Label(card.Title).
		OnHover(hovered.Set).
		OnFocus(func(in bool) {
			focused.Set(in)
			if in {
				w.setFocusedCard(w.mediaCardContextTarget(card, focusScope, matchTag))
				w.scrollFocusedIntoView(btn)
			} else {
				w.clearFocusedCard(matchTag)
			}
		}).
		OnLongPress(func() {
			if w.isBigScreenPeek() {
				w.OpenCardContextMenu(w.mediaCardContextTarget(card, focusScope, matchTag))
			}
		}).
		OnClick(func() { w.openHomeCard(card, matchTag) }).
		Style(
			s.Direction(s.Vertical),
			s.Align(s.Stretch),
			s.Justify(s.Start),
			s.Width(s.Fill),
			s.MinWidth(0),
			s.Gap(8),
			s.Cursor(s.CursorPointer),
		)
	w.registerFocusElement(focusScope, matchTag, btn, false, func() { w.openHomeCard(card, matchTag) })

	if slots := w.welcomeCardSlots(); slots.contextMenu {
		menuRes := slots.registry.ResolveSlot(pluginui.SlotWelcomeCardContextMenu, nil, w.cardEvalCtx(card))
		var menuMuts []pluginui.SlotMutation
		for _, it := range menuRes.Items {
			if it.Mutation != nil {
				menuMuts = append(menuMuts, *it.Mutation)
			}
		}
		menuMuts = append(menuMuts, menuRes.SlotAugments...)
		if len(menuMuts) > 0 {
			c := card
			btn.ContextMenu(func(m *ui.Menu) {
				for _, mut := range menuMuts {
					mt := mut
					label := firstNonEmptyStr(mt.Surface.Title, mt.ID)
					action := firstNonEmptyStr(mt.Surface.Action, mt.ID)
					m.Item(label).ID(mt.PluginID + ":" + mt.ID).OnClick(func() {
						payload := map[string]any{
							"mediaId":   c.ID,
							"mediaKind": string(c.Kind),
							"title":     c.Title,
							"sourceId":  c.SourceID,
						}
						for k, v := range mt.Surface.Meta {
							if _, exists := payload[k]; !exists {
								payload[k] = v
							}
						}
						w.emitPluginAction(mt.PluginID, firstNonEmptyStr(mt.Surface.SurfaceID, pluginui.SlotWelcomeCardContextMenu), action, payload)
						if mt.Surface.Route != "" && mt.Surface.Action == "" {
							w.NavigatePluginRoute(mt.Surface.Route)
						}
					})
				}
			})
		}
	}

	btn.Children(func() {
		// 2:3 Cinema Poster Surface with elevation hover lift & ambient scrim
		ui.Box().
			Role(ui.RoleNone).
			Label("Poster Thumb "+card.Title).
			Style(
				s.Position(s.Relative),
				s.Width(s.Fill),
				s.AspectRatio(2.0/3.0),
				s.Radius(12),
				s.BorderWidth(1),
				s.Overflow(s.Clip),
				s.Align(s.Center),
				s.Justify(s.Center),
				ui.Animate(detailCardTransition),
				s.Dynamic(func() s.Attr {
					if w.detailID.Get() != "" && w.detailCoverTag.Get() == matchTag {
						return s.Opacity(0)
					}
					sc := colors()
					if w.isBigScreen() && focused.Get() {
						ring := s.Hex("#FFFFFF")
						if !sc.Dark {
							ring = sc.Brand
						}
						return s.Of(
							s.Background(sc.TileSurface),
							s.BorderWidth(BigScreenFocusRingWidth),
							s.BorderColor(ring),
							s.Scale(BigScreenFocusScale),
							s.Shadow(s.BoxShadow{Y: 16, Blur: 34, Color: s.RGBA(0, 0, 0, 0.56)}),
						)
					}
					if highlighted() {
						border := sc.WellHoverBorder
						shadowColor := s.RGBA(0, 0, 0, 0.45)
						if !sc.Dark {
							border = sc.Brand.Alpha(0.45)
							shadowColor = s.RGBA(15, 23, 42, 0.22)
						}
						return s.Of(
							s.Background(sc.TileSurface),
							s.BorderColor(border),
							s.Y(-3),
							s.Shadow(s.BoxShadow{Y: 12, Blur: 28, Color: shadowColor}),
						)
					}
					return s.Of(
						s.Background(sc.TileSurface),
						s.BorderColor(sc.CardBorder),
					)
				}),
			).Children(func() {
			if card.Live {
				renderChannelArt(card, bmpSig, colors)
			} else {
				ui.Show(func() bool { return bmpSig.Get() != nil }, func() {
					ui.Box().
						Role(ui.RoleNone).
						PassThrough(true).
						Style(
							s.Position(s.Absolute),
							s.Insets(0),
							s.Radius(11),
							s.Overflow(s.Clip),
							s.ZIndex(0),
							ui.Animate(heroCoverMatchTransition(matchTag)),
						).Children(func() {
						ui.Image(func() ui.ImageSource { return bmpSig.Get() }).
							Fit(ui.Cover).
							Style(s.Position(s.Absolute), s.Insets(0))
					})
				}, func() {
					// Subtle atmospheric gradient placeholder when poster is absent
					ui.Box().
						Role(ui.RoleNone).
						PassThrough(true).
						Style(
							s.Position(s.Absolute),
							s.Insets(0),
							s.Align(s.Center),
							s.Justify(s.Center),
							s.Dynamic(func() s.Attr {
								tint := detailCastTint(card.Title)
								sc := colors()
								return ui.GradientFill(ui.LinearGradient{
									Angle: 155,
									Stops: []ui.GradientStop{
										{Color: tint.Alpha(0.18), At: 0.0},
										{Color: sc.TileSurface, At: 1.0},
									},
								})
							}),
						).Children(func() {
						placeholderIcon := "film"
						if card.Kind == MediaSeries {
							placeholderIcon = "tv"
						}
						renderCardArtworkPlaceholder(loading, placeholderIcon)
					})
				})

				// Smooth 3-stop Oklab bottom cinema scrim (only when poster art is loaded so placeholders stay crisp)
				ui.Show(func() bool { return bmpSig.Get() != nil }, func() {
					ui.Box().
						Role(ui.RoleNone).
						PassThrough(true).
						Style(
							s.Position(s.Absolute),
							s.Left(0),
							s.Right(0),
							s.Bottom(0),
							s.Height(88),
							s.ZIndex(1),
							ui.GradientFill(ui.LinearGradient{
								Angle: 180,
								Oklab: true,
								Stops: []ui.GradientStop{
									{Color: s.RGBA(0, 0, 0, 0.0), At: 0.0},
									{Color: s.RGBA(0, 0, 0, 0.12), At: 0.45},
									{Color: s.RGBA(0, 0, 0, 0.58), At: 1.0},
								},
							}),
						)
				})

			}
			// Center frosted play icon indicator fading in smoothly on hover (hidden in TV/Big Screen mode)
			ui.Show(func() bool { return !w.isBigScreen() }, func() {
				ui.Box().
					PassThrough(true).
					Style(
						s.Position(s.Absolute),
						s.Insets(0),
						s.ZIndex(2),
						s.Align(s.Center),
						s.Justify(s.Center),
					).Children(func() {
					ui.Box().
						PassThrough(true).
						Style(
							s.Width(42),
							s.Height(42),
							s.Radius(21),
							s.Align(s.Center),
							s.Justify(s.Center),
							s.Background(s.RGBA(10, 12, 18, 0.68)),
							s.BorderWidth(1),
							s.BorderColor(s.RGBA(255, 255, 255, 0.30)),
							ui.Animate(detailCardTransition),
							s.Dynamic(func() s.Attr {
								if hovered.Get() {
									return s.Of(s.Opacity(1), s.Scale(1.0))
								}
								return s.Of(s.Opacity(0), s.Scale(0.86))
							}),
						).Children(func() {
						welcomeFilledPlayIcon(14, whiteIconColor)
					})
				})
			})

			// Top-left frosted quality micro-badges (4K / DV / HDR10+)
			if len(card.Tags) > 0 {
				ui.Row().
					PassThrough(true).
					Style(s.Position(s.Absolute), s.Top(8), s.Left(8), s.ZIndex(2), s.Gap(4)).
					Children(func() {
						for _, tag := range card.Tags[:min(len(card.Tags), 2)] {
							ui.Box().Style(
								s.Padding(2, 5.5),
								s.Radius(5),
								s.BorderWidth(1),
								s.BorderColor(s.RGBA(255, 255, 255, 0.16)),
								s.Background(s.RGBA(10, 12, 16, 0.68)),
							).Children(func() {
								ui.Text(tag).Style(
									s.FontWeight(s.Semibold),
									s.TextColor(s.RGBA(255, 255, 255, 0.95)),
									s.Dynamic(func() s.Attr {
										if w.isBigScreen() {
											return s.FontSize(w.scaleTokens().MinFontSize)
										}
										return s.FontSize(9.5)
									}),
								)
							})
						}
					})
			}

			// Top-right unwatched / watched indicator (numeric pill for series, checkmark when watched, luminous dot for unwatched movies)
			if card.UnwatchedCount > 0 {
				ui.Box().
					PassThrough(true).
					Style(
						s.Position(s.Absolute),
						s.Top(8),
						s.Right(8),
						s.ZIndex(2),
						s.MinWidth(20),
						s.Height(20),
						s.Padding(0, 6),
						s.Radius(10),
						s.Align(s.Center),
						s.Justify(s.Center),
						s.Background(studio.AccentBlue),
						s.Shadow(s.BoxShadow{Y: 2, Blur: 6, Color: studio.AccentBlue.Alpha(0.45)}),
					).Children(func() {
					ui.Text(fmt.Sprintf("%d", card.UnwatchedCount)).Style(
						s.FontSize(10),
						s.FontWeight(s.Semibold),
						s.FontFeatures("tnum"),
						s.TextColor(s.Hex("#FFFFFF")),
					)
				})
			} else if card.Watched {
				renderCardWatchedBadge("Watched Badge "+card.Title, 8, 8)
			} else if card.Unwatched {
				ui.Box().
					PassThrough(true).
					Style(
						s.Position(s.Absolute),
						s.Top(9),
						s.Right(9),
						s.ZIndex(2),
						s.Width(8),
						s.Height(8),
						s.Radius(4),
						s.Background(studio.AccentBlue),
						s.Shadow(s.BoxShadow{Y: 0, Blur: 6, Color: studio.AccentBlue.Alpha(0.65)}),
					)
			}

			// Bottom-left offline / downloading status micro-badge
			if card.IsOffline {
				badgeText := i18n.T("welcome.badge.offline")
				if card.EpisodeCount > 0 && card.OfflineCount > 0 && card.OfflineCount < card.EpisodeCount {
					badgeText = fmt.Sprintf("%d/%d", card.OfflineCount, card.EpisodeCount)
				}
				renderOfflineMicroBadge(
					"Offline Badge "+card.Title,
					badgeText,
					s.Position(s.Absolute),
					s.Bottom(bottomInset),
					s.Left(8),
					s.ZIndex(2),
				)
			} else if card.IsDownloading {
				renderDownloadingMicroBadge(
					"Downloading Badge "+card.Title,
					i18n.T("welcome.badge.downloading"),
					s.Position(s.Absolute),
					s.Bottom(bottomInset),
					s.Left(8),
					s.ZIndex(2),
				)
			}

			// Bottom-right gold rating pill + plugin-contributed overlay badges (welcome.card.badges)
			if badgeMuts := w.welcomeCardBadges(card); len(badgeMuts) > 0 || card.Rating > 0 {
				row := ui.Row().
					PassThrough(true).
					Style(s.Position(s.Absolute), s.Bottom(bottomInset), s.Right(8), s.ZIndex(2), s.Gap(4), s.Align(s.Center))
				if len(badgeMuts) > 0 {
					row.Label("Plugin Card Badges " + card.ID)
				}
				row.Children(func() {
					if card.Rating > 0 {
						ui.Row().
							Role(ui.RoleNone).
							Style(
								s.Padding(2, 6),
								s.Radius(5),
								s.Gap(3),
								s.Align(s.Center),
								s.Justify(s.Center),
								s.Background(s.RGBA(10, 12, 16, 0.72)),
								s.BorderWidth(1),
								s.BorderColor(s.RGBA(255, 255, 255, 0.14)),
							).Children(func() {
							welcomeFilledStarIcon(9.5, detailHeroGoldColor)
							ui.Text(fmt.Sprintf("%.1f", card.Rating)).Style(
								s.FontWeight(s.Semibold),
								s.FontFeatures("tnum"),
								s.TextColor(s.Hex("#FFFFFF")),
								s.Dynamic(func() s.Attr {
									if w.isBigScreen() {
										return s.FontSize(w.scaleTokens().MinFontSize)
									}
									return s.FontSize(10)
								}),
							)
						})
					}
					for _, mut := range badgeMuts {
						mt := mut
						if mt.Surface.Mode == pluginui.SurfaceModeSDUI {
							if surf, ok := w.resolveSDUISurface(mt.PluginID, firstNonEmptyStr(mt.Surface.SurfaceID, mt.ID)); ok {
								pluginui.RenderSDUI(surf, w.sduiRenderContext(colors, mt.PluginID, surf.SurfaceID, map[string]any{
									"mediaId": card.ID,
								}))
								continue
							}
						}
						txt := mutationBadgeText(mt)
						if txt == "" {
							txt = strings.TrimSpace(mt.Surface.Title)
						}
						if txt == "" {
							continue
						}
						bg := s.RGBA(0, 0, 0, 0.74)
						switch mutationBadgeTone(mt) {
						case "brand":
							if mt.Surface.Meta != nil && mt.Surface.Meta["tone"] == "brand" {
								bg = studio.AccentBlue.Alpha(0.90)
							}
						case "positive":
							bg = studio.LightColors.Positive.Alpha(0.90)
						case "warning":
							bg = studio.AccentAmber.Alpha(0.90)
						case "danger":
							bg = studio.LightColors.Danger.Alpha(0.90)
						}
						ui.Box().
							Label("Card Plugin Badge "+card.ID+" "+txt).
							Style(
								s.Padding(2, 5.5),
								s.Radius(5),
								s.Background(bg),
							).Children(func() {
							ui.Text(txt).Style(
								s.FontSize(9.5),
								s.FontWeight(s.Semibold),
								s.TextColor(s.RGBA(255, 255, 255, 0.94)),
							)
						})
					}
				})
			}

			// Bottom playback progress hairline
			renderCardProgressBar("Poster Progress "+card.Title, progressRatio)
		})

		// Strictly Left-Aligned Title + Playback Progress / Year & Genre Metadata
		ui.Column().Style(s.Width(s.Fill), s.MinWidth(0), s.Align(s.Start), s.Gap(2)).Children(func() {
			ui.Text(card.Title).
				Role(ui.RoleNone).
				Label("Poster Title "+card.Title).
				Style(
					s.Width(s.Fill),
					s.SingleLine(true),
					s.Ellipsis("…"),
					s.TextAlign(s.Start),
					s.Dynamic(func() s.Attr {
						fs := float32(13)
						if w.isBigScreen() {
							fs = w.scaleTokens().CardTitleFontSize
						}
						if highlighted() {
							return s.Of(s.FontSize(fs), s.FontWeight(s.Semibold), s.TextColor(colors().TextPrimary))
						}
						return s.Of(s.FontSize(fs), s.FontWeight(s.Medium), s.TextColor(colors().TextPrimary))
					}),
				)
			if statusText, activeProgress := formatMediaCardStatus(card); statusText != "" {
				weight := s.Regular
				if activeProgress {
					weight = s.Medium
				}
				ui.Text(statusText).
					Role(ui.RoleNone).
					Label("Poster Progress Text "+card.Title).
					Style(
						s.Width(s.Fill),
						s.FontWeight(weight),
						s.FontFeatures("tnum"),
						s.SingleLine(true),
						s.Ellipsis("…"),
						s.TextAlign(s.Start),
						s.Dynamic(func() s.Attr {
							fs := float32(11.5)
							if w.isBigScreen() {
								fs = w.scaleTokens().SecondaryFontSize
							}
							if activeProgress {
								return s.Of(s.FontSize(fs), s.TextColor(colors().Brand))
							}
							return s.Of(s.FontSize(fs), s.TextColor(colors().TextSecondary))
						}),
					)
			} else {
				var metaParts []string
				if card.Year > 0 {
					metaParts = append(metaParts, fmt.Sprintf("%d", card.Year))
				}
				if len(card.Genres) > 0 {
					metaParts = append(metaParts, card.Genres[0])
				} else if card.Rating > 0 {
					metaParts = append(metaParts, fmt.Sprintf("★ %.1f", card.Rating))
				}
				if card.MultipleSources {
					metaParts = append(metaParts, i18n.T("welcome.card.multipleSources"))
				}
				if card.Kind == MediaSeries && card.EpisodeCount > 0 {
					metaParts = append(metaParts, i18n.Tf("welcome.card.totalEpisodes", map[string]any{
						"count": card.EpisodeCount,
					}))
				}
				metaParts = cardMetadataParts(card, metaParts)
				if len(metaParts) > 0 {
					ui.Text(strings.Join(metaParts, " · ")).Style(
						s.Width(s.Fill),
						s.FontFeatures("tnum"),
						s.SingleLine(true),
						s.Ellipsis("…"),
						s.TextAlign(s.Start),
						s.Dynamic(func() s.Attr {
							fs := float32(11.5)
							if w.isBigScreen() {
								fs = w.scaleTokens().SecondaryFontSize
							}
							return s.Of(s.FontSize(fs), s.TextColor(colors().TextSecondary))
						}),
					)
				}
			}
		})
	})
}

func (w *WelcomeWindow) videoRowItem(viewCtx context.Context, card MediaCard, colors func() studio.Colors) {
	ui.Box().Style(
		s.NoShrink(true),
		s.Dynamic(func() s.Attr {
			return s.Width(shelfCardWidth(246, 208, 28))
		}),
	).Children(func() {
		w.videoWideCard(viewCtx, card, colors)
	})
}

func (w *WelcomeWindow) videoWideCard(viewCtx context.Context, card MediaCard, colors func() studio.Colors) {
	hovered := ui.NewSignal(false)
	focused := ui.NewSignal(false)
	highlighted := func() bool { return hovered.Get() || focused.Get() }
	progressRatio := card.ProgressRatio()
	bottomInset := float32(7)
	if progressRatio > 0 {
		bottomInset = 10
	}
	artKey := card.BackdropKey
	if artKey == "" || card.Live {
		artKey = card.PosterKey
	}
	bmpSig, loading := w.loadCardArtwork(viewCtx, artKey)

	focusScope := "nav:" + w.CurrentNav()
	focusKey := "video:" + card.ID
	var btn ui.Element
	btn = ui.ButtonBase().
		Label(card.Title).
		OnHover(hovered.Set).
		OnFocus(func(in bool) {
			focused.Set(in)
			if in {
				w.setFocusedCard(w.mediaCardContextTarget(card, focusScope, focusKey))
				w.scrollFocusedIntoView(btn)
			} else {
				w.clearFocusedCard(focusKey)
			}
		}).
		OnLongPress(func() {
			if w.isBigScreenPeek() {
				w.OpenCardContextMenu(w.mediaCardContextTarget(card, focusScope, focusKey))
			}
		}).
		OnClick(func() { w.OpenDetail(card.ID) }).
		Style(
			s.Direction(s.Vertical),
			s.Align(s.Stretch),
			s.Justify(s.Start),
			s.Width(s.Fill),
			s.MinWidth(0),
			s.Gap(8),
			s.Cursor(s.CursorPointer),
		)
	w.registerFocusElement(focusScope, focusKey, btn, false, func() { w.OpenDetail(card.ID) })
	btn.Children(func() {
		// 16:9 Widescreen Video Thumbnail Surface
		ui.Box().
			Role(ui.RoleNone).
			Label("Video Thumb "+card.Title).
			Style(
				s.Position(s.Relative),
				s.Width(s.Fill),
				s.AspectRatio(16.0/9.0),
				s.Radius(11),
				s.BorderWidth(1),
				s.Overflow(s.Clip),
				s.Align(s.Center),
				s.Justify(s.Center),
				ui.Animate(detailCardTransition),
				s.Dynamic(func() s.Attr {
					sc := colors()
					if w.isBigScreen() && focused.Get() {
						ring := s.Hex("#FFFFFF")
						if !sc.Dark {
							ring = sc.Brand
						}
						return s.Of(
							s.Background(sc.TileSurface),
							s.BorderWidth(BigScreenFocusRingWidth),
							s.BorderColor(ring),
							s.Scale(BigScreenFocusScale),
							s.Shadow(s.BoxShadow{Y: 16, Blur: 34, Color: s.RGBA(0, 0, 0, 0.56)}),
						)
					}
					if highlighted() {
						return s.Of(
							s.Background(sc.TileSurface),
							s.BorderColor(sc.WellHoverBorder),
							s.Y(-2),
							s.Shadow(s.BoxShadow{Y: 10, Blur: 22, Color: sc.Shadow}),
						)
					}
					return s.Of(
						s.Background(sc.TileSurface),
						s.BorderColor(sc.CardBorder),
					)
				}),
			).Children(func() {
			if card.Live {
				renderChannelArt(card, bmpSig, colors)
			} else {
				ui.Show(func() bool { return bmpSig.Get() != nil }, func() {
					ui.Image(func() ui.ImageSource { return bmpSig.Get() }).
						Fit(ui.Cover).
						Label("Video Image "+card.Title).
						Style(s.Position(s.Absolute), s.Insets(0), s.ZIndex(0))
				}, func() {
					renderCardArtworkPlaceholder(loading, "play")
				})

				// Bottom dark scrim (only rendered when video thumbnail art is loaded)
				ui.Show(func() bool { return bmpSig.Get() != nil }, func() {
					ui.Box().
						Role(ui.RoleNone).
						PassThrough(true).
						Style(
							s.Position(s.Absolute),
							s.Left(0),
							s.Right(0),
							s.Bottom(0),
							s.Height(46),
							s.ZIndex(1),
							ui.GradientFill(ui.LinearGradient{
								Angle: 180,
								Stops: []ui.GradientStop{
									{Color: s.RGBA(0, 0, 0, 0.0), At: 0.0},
									{Color: s.RGBA(0, 0, 0, 0.64), At: 1.0},
								},
							}),
						)
				})

			}
			// Hover center Play overlay (hidden in TV/Big Screen mode)
			ui.Show(func() bool { return !w.isBigScreen() }, func() {
				ui.Box().
					PassThrough(true).
					Style(
						s.Position(s.Absolute),
						s.Insets(0),
						s.ZIndex(2),
						s.Align(s.Center),
						s.Justify(s.Center),
					).Children(func() {
					ui.Box().
						PassThrough(true).
						Style(
							s.Width(38),
							s.Height(38),
							s.Radius(19),
							s.Align(s.Center),
							s.Justify(s.Center),
							s.Background(s.RGBA(10, 12, 16, 0.70)),
							s.BorderWidth(1),
							s.BorderColor(s.RGBA(255, 255, 255, 0.28)),
							ui.Animate(detailCardTransition),
							s.Dynamic(func() s.Attr {
								if hovered.Get() {
									return s.Of(s.Opacity(1), s.Scale(1.0))
								}
								return s.Of(s.Opacity(0), s.Scale(0.88))
							}),
						).Children(func() {
						welcomeFilledPlayIcon(13, whiteIconColor)
					})
				})
			})

			// Live artwork already has its own top-left badge.
			var pills []string
			if plat := platformDisplayName(card.Platform); plat != "" {
				pills = append(pills, plat)
			}
			for _, tag := range card.Tags {
				if len(pills) >= 2 {
					break
				}
				if strings.TrimSpace(tag) != "" {
					pills = append(pills, tag)
				}
			}
			if !card.Live && len(pills) > 0 {
				ui.Row().
					PassThrough(true).
					Style(s.Position(s.Absolute), s.Top(7), s.Left(7), s.ZIndex(2), s.Gap(4)).
					Children(func() {
						for _, pill := range pills {
							ui.Box().Style(
								s.Padding(2, 5.5),
								s.Radius(5),
								s.BorderWidth(1),
								s.BorderColor(s.RGBA(255, 255, 255, 0.14)),
								s.Background(s.RGBA(10, 12, 16, 0.68)),
							).Children(func() {
								ui.Text(pill).Style(
									s.FontSize(9.5),
									s.FontWeight(s.Semibold),
									s.TextColor(s.RGBA(255, 255, 255, 0.94)),
								)
							})
						}
					})
			}

			// Bottom-right duration pill
			if card.Duration > 0 {
				ui.Box().
					PassThrough(true).
					Style(
						s.Position(s.Absolute),
						s.Right(7),
						s.Bottom(bottomInset),
						s.ZIndex(2),
						s.Padding(2, 5.5),
						s.Radius(4),
						s.Background(s.RGBA(0, 0, 0, 0.70)),
					).Children(func() {
					ui.Text(model.FormatVideoTime(card.Duration.Seconds(), false)).Style(
						s.FontSize(10),
						s.FontWeight(s.Medium),
						s.FontFeatures("tnum"),
						s.TextColor(s.RGBA(255, 255, 255, 0.94)),
					)
				})
			}

			// A live channel has no end-of-file watched state.
			if !card.Live && card.Watched {
				renderCardWatchedBadge("Watched Badge "+card.Title, 7, 7)
			} else if !card.Live && card.Unwatched {
				ui.Box().
					PassThrough(true).
					Style(
						s.Position(s.Absolute),
						s.Top(8),
						s.Right(8),
						s.ZIndex(2),
						s.Width(8),
						s.Height(8),
						s.Radius(4),
						s.Background(studio.AccentBlue),
					)
			}

			// Bottom-left offline / downloading status micro-badge
			if card.IsOffline {
				badgeText := i18n.T("welcome.badge.offline")
				if card.EpisodeCount > 0 && card.OfflineCount > 0 && card.OfflineCount < card.EpisodeCount {
					badgeText = fmt.Sprintf("%d/%d", card.OfflineCount, card.EpisodeCount)
				}
				renderOfflineMicroBadge(
					"Offline Badge "+card.Title,
					badgeText,
					s.Position(s.Absolute),
					s.Bottom(bottomInset),
					s.Left(7),
					s.ZIndex(2),
				)
			} else if card.IsDownloading {
				renderDownloadingMicroBadge(
					"Downloading Badge "+card.Title,
					i18n.T("welcome.badge.downloading"),
					s.Position(s.Absolute),
					s.Bottom(bottomInset),
					s.Left(7),
					s.ZIndex(2),
				)
			}

			// Bottom-right plugin-contributed overlay badges (welcome.card.badges)
			if badgeMuts := w.welcomeCardBadges(card); len(badgeMuts) > 0 {
				ui.Row().
					PassThrough(true).
					Label("Plugin Card Badges "+card.ID).
					Style(s.Position(s.Absolute), s.Bottom(8), s.Right(8), s.ZIndex(2), s.Gap(4)).
					Children(func() {
						for _, mut := range badgeMuts {
							mt := mut
							if mt.Surface.Mode == pluginui.SurfaceModeSDUI {
								if surf, ok := w.resolveSDUISurface(mt.PluginID, firstNonEmptyStr(mt.Surface.SurfaceID, mt.ID)); ok {
									pluginui.RenderSDUI(surf, w.sduiRenderContext(colors, mt.PluginID, surf.SurfaceID, map[string]any{
										"mediaId": card.ID,
									}))
									continue
								}
							}
							txt := mutationBadgeText(mt)
							if txt == "" {
								txt = strings.TrimSpace(mt.Surface.Title)
							}
							if txt == "" {
								continue
							}
							bg := s.RGBA(0, 0, 0, 0.70)
							switch mutationBadgeTone(mt) {
							case "brand":
								if mt.Surface.Meta != nil && mt.Surface.Meta["tone"] == "brand" {
									bg = studio.AccentBlue.Alpha(0.90)
								}
							case "positive":
								bg = studio.LightColors.Positive.Alpha(0.90)
							case "warning":
								bg = studio.AccentAmber.Alpha(0.90)
							case "danger":
								bg = studio.LightColors.Danger.Alpha(0.90)
							}
							ui.Box().
								Label("Card Plugin Badge "+card.ID+" "+txt).
								Style(
									s.Padding(1.5, 5.5),
									s.Radius(4),
									s.Background(bg),
								).Children(func() {
								ui.Text(txt).Style(
									s.FontSize(9.5),
									s.FontWeight(s.Semibold),
									s.TextColor(s.RGBA(255, 255, 255, 0.94)),
								)
							})
						}
					})
			}

			// Bottom playback progress hairline
			renderCardProgressBar("Video Progress "+card.Title, progressRatio)
		})

		// Title (2-line max) + Playback Progress / Creator · Year metadata
		ui.Column().Style(s.Width(s.Fill), s.MinWidth(0), s.Align(s.Start), s.Gap(2)).Children(func() {
			ui.Text(card.Title).
				Role(ui.RoleNone).
				Label("Video Title "+card.Title).
				Style(
					s.Width(s.Fill),
					s.FontSize(13),
					s.FontWeight(s.Semibold),
					s.LineHeight(1.32),
					s.MaxLines(2),
					s.Ellipsis("…"),
					s.TextAlign(s.Start),
					s.Dynamic(func() s.Attr { return s.TextColor(colors().TextPrimary) }),
				)
			if statusText, activeProgress := formatMediaCardStatus(card); statusText != "" {
				weight := s.Regular
				if activeProgress {
					weight = s.Medium
				}
				ui.Text(statusText).
					Role(ui.RoleNone).
					Label("Video Progress Text "+card.Title).
					Style(
						s.Width(s.Fill),
						s.FontSize(11.5),
						s.FontWeight(weight),
						s.FontFeatures("tnum"),
						s.SingleLine(true),
						s.Ellipsis("…"),
						s.TextAlign(s.Start),
						s.Dynamic(func() s.Attr {
							if activeProgress {
								return s.TextColor(colors().Brand)
							}
							return s.TextColor(colors().TextSecondary)
						}),
					)
			} else {
				var metaParts []string
				if creator := strings.TrimSpace(card.Creator); creator != "" {
					metaParts = append(metaParts, creator)
				}
				if card.Year > 0 {
					metaParts = append(metaParts, fmt.Sprintf("%d", card.Year))
				}
				if len(metaParts) == 0 {
					if plat := platformDisplayName(card.Platform); plat != "" {
						metaParts = append(metaParts, plat)
					}
				}
				metaParts = cardMetadataParts(card, metaParts)
				if len(metaParts) > 0 {
					ui.Text(strings.Join(metaParts, " · ")).Style(
						s.Width(s.Fill),
						s.FontSize(11.5),
						s.FontFeatures("tnum"),
						s.SingleLine(true),
						s.Ellipsis("…"),
						s.TextAlign(s.Start),
						s.Dynamic(func() s.Attr { return s.TextColor(colors().TextSecondary) }),
					)
				}
			}
		})
	})
}
