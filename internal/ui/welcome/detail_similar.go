package welcome

import (
	"cmp"
	"context"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/library"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/series"
	"github.com/nexmoe/BeePlayer/internal/ui/studio"
)

// Recommendations come from the user's library and already loaded catalog
// pages. A date or a technical badge alone says little about subject matter.
func similarTitles(det *MediaDetail, lists ...[]MediaCard) []MediaCard {
	genres := det.Genres
	if len(genres) == 0 {
		genres = det.MediaCard.Genres
	}
	creator := strings.TrimSpace(det.Creator)
	if det.Live || len(genres) == 0 && creator == "" {
		return nil
	}
	genreKeys := make(map[string]bool, len(genres))
	for _, g := range genres {
		if key := detailGenreKey(g); key != "" {
			genreKeys[key] = true
		}
	}
	type match struct {
		card  *MediaCard
		score int
	}
	var matches []match
	for _, cards := range lists {
		for i := range cards {
			c := &cards[i]
			if c.ID == "" || c.ID == det.ID || c.Live || c.Kind != det.Kind || strings.TrimSpace(c.Title) == "" {
				continue
			}
			score := 0
			if creator != "" && strings.EqualFold(creator, strings.TrimSpace(c.Creator)) {
				score += 2
			}
			for key := range genreKeys {
				if slices.ContainsFunc(c.Genres, func(other string) bool {
					return key == detailGenreKey(other)
				}) {
					score++
				}
			}
			if score > 0 {
				matches = append(matches, match{c, score})
			}
		}
	}
	slices.SortStableFunc(matches, func(a, b match) int {
		return cmp.Or(cmp.Compare(b.score, a.score), cmp.Compare(b.card.Rating, a.card.Rating), cmp.Compare(b.card.Year, a.card.Year))
	})

	// Resolve identities only for the top candidates, not every item in a
	// large library. Different providers may list the same work by different titles.
	const limit = 12
	current := det.MediaCard
	current.ExternalIDs = effectiveExternalIDs(det)
	seen := make([]model.WorkIdentity, 0, limit+1)
	ids := map[string]bool{}
	add := func(c *MediaCard) bool {
		if ids[c.ID] {
			return false
		}
		ids[c.ID] = true
		work := model.NewWorkIdentity(string(c.Kind), c.Title, c.OriginalTitle, c.Year, c.ExternalIDs)
		work.WorkID = c.WorkID
		for _, prev := range seen {
			if same, _ := work.Match(prev); same || work.WorkID != "" && work.WorkID == prev.WorkID {
				return false
			}
			for provider, id := range work.ExternalIDs {
				if model.CanonicalWorkID(provider) && prev.ExternalIDs[provider] == id {
					return false
				}
			}
		}
		seen = append(seen, work)
		return true
	}
	add(&current)
	out := make([]MediaCard, 0, min(limit, len(matches)))
	for _, m := range matches {
		if add(m.card) {
			out = append(out, *m.card)
			if len(out) == limit {
				break
			}
		}
	}
	return out
}

type recommendationTitleKey struct {
	id, title string
	revision  uint64
	linkedIDs [5]string
}

type recommendationTitles map[recommendationTitleKey]*ui.Signal[string]

func (titles recommendationTitles) localized(w *WelcomeWindow, ctx context.Context, card MediaCard) string {
	if i18n.Locale() != i18n.LangEnglish || !containsCJK(card.Title) {
		return card.Title
	}
	alt := strings.TrimSpace(card.OriginalTitle)
	if query := library.PinyinQuery(alt); query != "" {
		base, _, _, _ := series.ParseTitle(card.Title)
		full, _ := library.PinyinKeys(card.Title)
		basePinyin, _ := library.PinyinKeys(base)
		if query == full || query == basePinyin {
			alt = ""
		}
	}
	if alt == "" || containsCJK(alt) {
		lib, ok := w.deps.Library.(interface {
			EnglishRecommendationTitle(context.Context, MediaCard) string
		})
		if !ok || !catalogMediaID(card.ID) {
			return card.Title
		}
		key := recommendationTitleKey{id: card.ID, title: card.Title, revision: card.CatalogRevision,
			linkedIDs: [5]string{card.ExternalIDs[library.TMDBID], card.ExternalIDs[library.OMDbID],
				card.ExternalIDs[library.TVmazeID], card.ExternalIDs["imdb"], card.ExternalIDs["tvdb"]}}
		result := titles[key]
		if result == nil {
			result = ui.NewSignal("")
			titles[key] = result
			go func() {
				request, cancel := context.WithTimeout(ctx, 12*time.Second)
				defer cancel()
				if name := lib.EnglishRecommendationTitle(request, card); name != "" {
					w.poster.postIfBound(func() {
						if ctx.Err() == nil {
							result.Set(name)
						}
					})
				}
			}()
		}
		alt = result.Get()
		if alt == "" {
			return card.Title
		}
	}
	if card.Kind == MediaSeries {
		_, number, part, explicit := series.ParseTitle(card.Title)
		alt = titleWithSeasonAndPart(alt, number, part, explicit)
	}
	edition := model.NewWorkIdentity(string(card.Kind), card.Title, "", 0, nil).Edition
	if name := englishDubName(edition); name != "" {
		alt += " · " + i18n.Tf("welcome.detail.dubbed", map[string]any{"language": name})
	}
	return alt
}

func englishDubName(edition string) string {
	switch edition {
	case "mandarin", "台配":
		return "Mandarin"
	case "japanese":
		return "Japanese"
	case "cantonese":
		return "Cantonese"
	case "english":
		return "English"
	}
	return ""
}

func localizeRecommendationMetadata(card MediaCard) MediaCard {
	card.Genres = slices.Clone(card.Genres)
	for i, genre := range card.Genres {
		card.Genres[i] = detailGenreLabel(genre)
	}
	if i18n.Locale() == i18n.LangEnglish && catalogMediaID(card.ID) && containsCJK(card.Subtitle) {
		var parts []string
		if card.Year > 0 {
			parts = append(parts, strconv.Itoa(card.Year))
		}
		if countries := detailLocalizeCountries(card.Countries); countries != "" && !containsCJK(countries) {
			parts = append(parts, countries)
		}
		for _, genre := range card.Genres {
			if genre != "" && !containsCJK(genre) {
				parts = append(parts, genre)
				break
			}
		}
		card.Subtitle = strings.Join(parts, " / ")
	}
	return card
}

func (w *WelcomeWindow) renderSimilarTitles(ctx context.Context, activeDetail func() (*MediaDetail, *Season), revision func() uint64, titles recommendationTitles, colors func() studio.Colors) {
	kind := ui.NewMemo(func() MediaKind {
		det, _ := activeDetail()
		return det.Kind
	})
	results := ui.NewMemoFunc(func() []MediaCard {
		active, _ := activeDetail()
		if active.Live || len(active.Genres) == 0 && len(active.MediaCard.Genres) == 0 && active.Creator == "" {
			return nil
		}
		w.catalogWall.rev.Get()
		return similarTitles(active, w.cachedCategoryMedia(revision(), CategoryAll), w.catalogWall.items, w.spotlightCatalogCards())
	}, func(a, b []MediaCard) bool { return reflect.DeepEqual(a, b) })
	ui.Dynamic(func() {
		cards := results.Get()
		if len(cards) == 0 {
			return
		}
		scope := w.currentFocusScope()
		opts := horizontalShelfOpts{key: scope + ":similar", label: "Detail Similar Row", gap: 16, stepPx: 492, arrowTop: 94, bleedUnderRail: true}
		if kind.Get() == MediaVideo {
			opts.stepPx, opts.arrowTop = 520, 54
		}
		ui.Column().Style(s.Width(s.Fill), s.Dynamic(func() s.Attr {
			return s.Of(s.Gap(w.layoutTokens().Space.ShelfHeaderGap), s.Padding(0, homePagePadRight(), 0, homePagePadLeft()))
		})).Children(func() {
			w.sectionHeader(i18n.T("welcome.detail.similar"), len(cards), "", nil, colors)
			w.renderHorizontalShelf(opts, w.scrollFor("detail"), colors, func() {
				for _, card := range cards {
					if card.Kind == MediaVideo {
						ui.Box().Style(s.NoShrink(true), s.Dynamic(func() s.Attr { return s.Width(shelfCardWidth(246, 208, 28)) })).Children(func() {
							w.videoWideCardInScope(ctx, card, scope, colors)
						})
					} else {
						ui.Dynamic(func() {
							display := localizeRecommendationMetadata(card)
							display.Title = titles.localized(w, ctx, card)
							w.posterRowItemWithAction(ctx, scope, display, colors, func() { w.openRecommendation(card) })
						})
					}
				}
			})
		})
	})
}

// Opening a related title replaces the detail stage, not the underlying
// library page. Back restores the season, edition and reading position.
type detailLocation struct {
	id, tag, version, route, episodeView, query string
	season, page                                int
	desc, expanded                              bool
	scrollY                                     float32
	origin                                      playerLaunchOrigin
}

func (w *WelcomeWindow) openRecommendation(card MediaCard) {
	w.detailTrail = append(w.detailTrail, detailLocation{
		id: w.detailID.Peek(), tag: w.detailCoverTag.Peek(), origin: w.detailCardOrigin,
		season: w.detailSeason.Peek(), version: w.detailVersion.Peek(), route: w.episodeRoute.Peek(),
		episodeView: w.detailEpisodeView.Peek(), page: w.detailEpisodePage.Peek(), desc: w.detailEpisodeDesc.Peek(),
		query: w.detailEpisodeQuery.Peek(), expanded: w.detailOverviewExpanded.Peek(),
		scrollY: w.scrollFor("detail").Y(),
	})
	w.openHomeCard(card, "")
	w.scrollFor("detail").ScrollTo(0, 0)
}

func (w *WelcomeWindow) backFromDetail() {
	if len(w.detailTrail) == 0 {
		w.PopDetail()
		return
	}
	last := len(w.detailTrail) - 1
	loc := w.detailTrail[last]
	w.detailTrail = w.detailTrail[:last]
	w.detailCardOrigin = loc.origin
	w.openDetailFrom(loc.id, loc.tag)
	w.detailSeason.Set(loc.season)
	w.detailVersion.Set(loc.version)
	w.episodeRoute.Set(loc.route)
	w.detailEpisodeView.Set(loc.episodeView)
	w.detailEpisodePage.Set(loc.page)
	w.detailEpisodeDesc.Set(loc.desc)
	w.detailEpisodeQuery.Set(loc.query)
	w.detailOverviewExpanded.Set(loc.expanded)
	w.scrollFor("detail").ScrollTo(0, loc.scrollY)
}

func (w *WelcomeWindow) clearDetail() {
	w.detailTrail = nil
	w.gallery.open.Set(false)
	w.reviewOpen.Set(false)
	w.detailID.Set("")
}
