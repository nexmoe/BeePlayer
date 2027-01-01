package welcome

import (
	"cmp"
	"slices"
	"strconv"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/series"
	"github.com/nexmoe/BeePlayer/internal/ui/studio"
)

// A search collection is only a presentation. Each entry keeps its own
// source, provider IDs, routes, metadata, favorite and playback checkpoint.
type catalogSeriesEntry struct {
	card           MediaCard
	base, original string
	season, part   int
}

func seriesEntry(card MediaCard, title string) catalogSeriesEntry {
	base, n, p, marked := series.ParseTitle(title)
	original, on, op, om := series.ParseTitle(card.OriginalTitle)
	if !marked && om {
		n = on
	}
	if p == 0 && (!om || on == n) {
		p = op
	}
	return catalogSeriesEntry{card: card, base: base, original: normalizeCompareTitle(original), season: n, part: p}
}

func coherentSeries(entries []catalogSeriesEntry) bool {
	if len(entries) < 2 {
		return false
	}
	var original string
	// Douban and Bangumi IDs can vary by season. Show-level IDs cannot.
	var tmdb, tvdb string
	for i, e := range entries {
		if i > 0 {
			prev := entries[i-1]
			// A second candidate for the same slot could be a remake, dub or cut.
			if (e.season == prev.season && e.part == prev.part) || (e.card.Year > 0 && prev.card.Year > e.card.Year) {
				return false
			}
		}
		tmdbID, tvdbID := e.card.ExternalIDs["tmdb"], e.card.ExternalIDs["tvdb"]
		if tmdb != "" && tmdbID != "" && tmdb != tmdbID ||
			tvdb != "" && tvdbID != "" && tvdb != tvdbID ||
			original != "" && e.original != "" && original != e.original {
			return false
		}
		tmdb, tvdb = cmp.Or(tmdb, tmdbID), cmp.Or(tvdb, tvdbID)
		original = cmp.Or(original, e.original)
		// Production countries can change between seasons. Use them only for
		// pairs without a matching original title or a shared show ID.
		for _, prev := range entries[:i] {
			if len(e.card.Countries) == 0 || len(prev.card.Countries) == 0 ||
				e.original != "" && e.original == prev.original ||
				tmdbID != "" && tmdbID == prev.card.ExternalIDs["tmdb"] ||
				tvdbID != "" && tvdbID == prev.card.ExternalIDs["tvdb"] {
				continue
			}
			if !slices.ContainsFunc(e.card.Countries, func(country string) bool {
				return cardMatchesRegion(&prev.card, normalizeLibraryRegionKey(country))
			}) {
				return false
			}
		}
	}
	return true
}

func seriesChoice(entries []catalogSeriesEntry, query string) MediaCard {
	_, season, part, explicit := series.ParseTitle(query)
	best, score := 0, -1
	count := 0
	for i, e := range entries {
		if i == 0 || e.season != entries[i-1].season {
			count++
		}
		rank := 0
		if explicit && season == e.season {
			rank += 4
		}
		if part > 0 && part == e.part {
			rank += 2
		}
		if e.card.Position > 0 && !e.card.Watched {
			rank++
		}
		if rank > score || rank == score && e.card.Position > 0 && !e.card.Watched && e.card.LastPlayedAt.After(entries[best].card.LastPlayedAt) {
			score, best = rank, i
		}
	}
	card := entries[best].card
	card.Title = entries[0].base
	for _, e := range entries {
		if card.PosterKey == "" {
			card.PosterKey = e.card.PosterKey
		}
	}
	if count > 1 {
		card.Subtitle = i18n.Tf("welcome.card.seasons", map[string]any{"count": count})
	} else {
		card.Subtitle = i18n.Tf("welcome.card.parts", map[string]any{"count": len(entries)})
	}
	if first, last := entries[0].card.Year, entries[len(entries)-1].card.Year; first > 0 && last > first {
		card.Subtitle = strconv.Itoa(first) + "–" + strconv.Itoa(last) + " · " + card.Subtitle
	}
	return card
}

// CatalogSeriesListings applies the same ambiguity and source checks to
// background discovery as to visible search results. Values are original
// provider IDs in part order, never media IDs or scraped titles.
func CatalogSeriesListings(cards []MediaCard, id string) map[int][]string {
	entries := catalogSeriesGroups(cards, nil)[id]
	groups := make(map[int][]string)
	for _, e := range entries {
		ids := groups[e.season]
		// Accept an unmarked first part, but never bridge a missing part.
		if e.card.CatalogItemID == "" || e.part != len(ids)+1 && !(e.part == 0 && len(ids) == 0) {
			return nil
		}
		groups[e.season] = append(ids, e.card.CatalogItemID)
	}
	return groups
}

func catalogSeriesGroups(items, listings []MediaCard) map[string][]catalogSeriesEntry {
	var byID map[string][]catalogSeriesEntry
	type key struct {
		source, title string
		anime         bool
	}
	groups := make(map[key][]catalogSeriesEntry)
	// Previously watched cards may have a series-wide title. Prefer the current
	// listing for parsing while leaving the saved card and its progress intact.
	fresh := make(map[string]*MediaCard, len(listings))
	for i := range listings {
		c := &listings[i]
		fresh[c.ID] = c
	}
	for i := range items {
		c := &items[i]
		if c.Kind != MediaSeries || c.Live || !catalogMediaID(c.ID) || c.SourceID == "" {
			continue
		}
		listing := c
		if latest := fresh[c.ID]; latest != nil && latest.SourceID == c.SourceID {
			listing = latest
		}
		e := seriesEntry(*c, cmp.Or(listing.CatalogTitle, listing.Title))
		e.card.PosterKey = cmp.Or(listing.PosterKey, c.PosterKey)
		k := key{source: c.SourceID, title: normalizeCompareTitle(e.base)}
		if k.title == "" {
			continue
		}
		if listing.PluginLibrary != nil {
			for _, cat := range listing.PluginLibrary.Categories {
				if cat.ID == "anime" {
					k.anime = true
				}
			}
		}
		groups[k] = append(groups[k], e)
	}
	for _, entries := range groups {
		if len(entries) < 2 {
			continue
		}
		slices.SortFunc(entries, func(a, b catalogSeriesEntry) int {
			return cmp.Or(cmp.Compare(a.season, b.season), cmp.Compare(a.part, b.part))
		})
		if !coherentSeries(entries) {
			continue
		}
		if byID == nil {
			byID = map[string][]catalogSeriesEntry{}
		}
		for _, e := range entries {
			byID[e.card.ID] = entries
		}
	}
	return byID
}

// Run after route deduplication and filtering, on the owned result slice.
// Never collapse a movie, a live channel, or series from unrelated sources.
func (wall *catalogWall) groupSearchSeries(items []MediaCard, query string) []MediaCard {
	wall.series = nil
	if query == "" || len(items) < 2 {
		return items
	}
	wall.series = catalogSeriesGroups(items, wall.items)
	if wall.series == nil {
		return items
	}
	out := items[:0]
	seen := map[string]bool{}
	for _, card := range items {
		if entries := wall.series[card.ID]; len(entries) > 0 {
			id := entries[0].card.ID
			if seen[id] {
				continue
			}
			seen[id] = true
			card = seriesChoice(entries, query)
		}
		out = append(out, card)
	}
	return out
}

// A tab may point at a provider season, a separate catalog listing, or both.
// Keep the displayed season independent of the provider's local route number.
type detailSeasonTab struct {
	number  int
	local   *Season
	entries []catalogSeriesEntry
}

func (w *WelcomeWindow) detailSeasonTabs(det *MediaDetail) []detailSeasonTab {
	tabs := make([]detailSeasonTab, len(det.Seasons))
	for i := range det.Seasons {
		tabs[i] = detailSeasonTab{number: det.Seasons[i].Number, local: &det.Seasons[i]}
	}
	entries := w.catalogWall.series[det.ID]
	if len(entries) == 0 || !strings.HasPrefix(w.detailCoverTag.Peek(), "poster:search:") {
		return tabs
	}
	// A standalone second or third season is often returned as local season 1.
	if len(tabs) == 1 && tabs[0].number == 1 {
		for _, e := range entries {
			if e.card.ID == det.ID {
				tabs[0].number = e.season
				break
			}
		}
	}
	for _, e := range entries {
		i := slices.IndexFunc(tabs, func(t detailSeasonTab) bool { return t.number == e.season })
		if i < 0 {
			i = len(tabs)
			tabs = append(tabs, detailSeasonTab{number: e.season})
		}
		tabs[i].entries = append(tabs[i].entries, e)
	}
	slices.SortStableFunc(tabs, func(a, b detailSeasonTab) int { return cmp.Compare(a.number, b.number) })
	return tabs
}

func (tab detailSeasonTab) active(id string, season int) bool {
	if tab.local != nil {
		return tab.local.Number == season
	}
	return slices.ContainsFunc(tab.entries, func(e catalogSeriesEntry) bool { return e.card.ID == id })
}

// Only the current season needs an alternate listing selector. Some main
// listings already contain both parts, so never concatenate their episodes.
func (w *WelcomeWindow) renderSeasonParts(tab detailSeasonTab, id string, colors func() studio.Colors) {
	if len(tab.entries) < 2 || tab.local != nil && tab.local.CombinedParts {
		return
	}
	selected := 0
	if tab.local != nil {
		_, _, part, _ := series.ParseTitle(tab.local.DisplayTitle)
		if part == 0 {
			_, _, part, _ = series.ParseTitle(tab.local.OriginalTitle)
		}
		if i := slices.IndexFunc(tab.entries, func(e catalogSeriesEntry) bool { return e.part == part }); i >= 0 {
			selected = i
		}
	}
	labels := make([]string, len(tab.entries))
	for i, e := range tab.entries {
		if e.card.ID == id {
			selected = i
		}
		labels[i] = i18n.T("welcome.detail.mainEntry")
		if e.part > 0 {
			labels[i] = i18n.Tf("welcome.detail.partNum", map[string]any{"num": e.part})
		}
	}
	value := ui.NewSignal(labels[selected])
	tag := w.detailCoverTag.Peek()
	studio.SelectNamed(value, labels, nil, colors, studio.WithSelectFontSize(func() float32 { return 13 })).
		Label(labels[selected]).
		Style(s.Height(28), s.MinHeight(28), s.Padding(0, 10), s.Margin(0, 0, 5, 0), s.NoShrink(true)).
		OnChange(func() {
			if i := slices.Index(labels, value.Peek()); i >= 0 && i != selected {
				w.openHomeCard(tab.entries[i].card, tag)
			}
		})
}
