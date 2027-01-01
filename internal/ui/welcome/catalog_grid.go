package welcome

import (
	"context"
	"maps"
	"slices"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/ui/emptystate"
	"github.com/nexmoe/BeePlayer/internal/ui/studio"
)

type catalogFilterContext struct {
	category             LibraryCategory
	scope, query, locale string
	dataRev, pluginRev   uint64
}

type catalogFilterOptions struct {
	context    catalogFilterContext
	choices    map[string][]string
	years      []int
	hasRatings bool
}

func (w *WelcomeWindow) catalogSelection(controls []catalogControl) catalogSelection {
	sel := catalogSelection{scope: w.catalogScope.Get(), private: map[string]string{}}
	sel.filter = w.libraryFilter.Get()
	private := w.libraryFacets.Get()
	for _, c := range controls {
		switch c.Field {
		case "genre":
			sel.genre = w.libraryGenre.Get()
		case "decade":
			sel.decade = w.libraryDecade.Get()
		case "year":
			sel.year = w.libraryYear.Get()
		case "rating":
			sel.rating = w.libraryRating.Get()
		case "region":
			sel.region = w.libraryRegion.Get()
		case "sort":
			sel.order = w.catalogOrder.Get()
		default:
			if value := private[c.key]; value != "" {
				sel.private[c.key] = value
			}
		}
	}
	return sel
}

func (w *WelcomeWindow) renderCatalogGrid(ctx context.Context, rev, pRev uint64, sources []CatalogSource, cat LibraryCategory, q string, colors func() studio.Colors) int {
	all := w.cachedCategoryMedia(rev, CategoryAll)
	scope := w.catalogScope.Get()
	layout := buildCatalogLayout(sources, all, w.sources(), scope)
	bindings := layout.bindings[string(cat)]
	local := layout.indexed(all, cat, scope)
	controls := append(layout.controls(cat), layout.legacyControls(local)...)
	sel := w.catalogSelection(controls)
	wall := &w.catalogWall
	w.beginCatalog(sel.targets(bindings, q))
	filterContext := catalogFilterContext{category: cat, scope: scope, query: q, locale: i18n.Locale(), dataRev: rev, pluginRev: pRev}
	if wall.filterOptions.context != filterContext {
		wall.filterOptions = catalogFilterOptions{context: filterContext, choices: make(map[string][]string)}
	}

	var extra SearchResults
	supplemental := q != "" && cat == CategoryAll && sel.scope == "" && len(sel.private) == 0 && sel.order != SortRecentlyAdded && sel.filter == FilterAll
	loading := false
	if q != "" {
		extra = w.searchLocal(rev, q, supplemental)
		local = layout.indexed(extra.Media, cat, scope)
	}
	if supplemental {
		loading = w.searchPlugins(rev, pRev, q, &extra)
	} else {
		w.cancelPluginSearch()
	}
	// Keep shared index snapshots immutable even though grouping compacts in place.
	raw := append(local, wall.items...)
	items := make([]MediaCard, 0, len(raw))
	for i := range local {
		if matchesCatalogFields(&local[i], sel.private) {
			items = append(items, local[i])
		}
	}
	// Host-side filters apply to the merged poster, preserving alternate playback sources.
	posterFilters := libraryMediaFilters{filter: FilterAll, decade: sel.decade, rating: sel.rating}
	indexedFilters := sel.libraryMediaFilters
	indexedFilters.decade = 0
	indexedFilters.rating = ""
	if indexedFilters.activeCount() > 0 {
		items = filterFacetsAndSortMedia(items, indexedFilters, SortRelevance)
	}
	// A queried card may omit a matching field: the provider has already filtered it.
	for i := range wall.items {
		if matchesLibraryFilterPtr(&wall.items[i], sel.filter) {
			items = append(items, wall.items[i])
		}
	}
	items, wall.origins = mergeCatalogCards(items)
	items = wall.groupSearchSeries(items, q)
	order := SortRelevance
	switch sel.order {
	case SortYear, SortRating, SortTitle, SortRecentlyAdded:
		order = sel.order
	}
	if order != SortRelevance || posterFilters.activeCount() > 0 {
		items = filterFacetsAndSortMedia(items, posterFilters, order)
	}

	w.bindAgentLibrary(items, sel.libraryMediaFilters, sel.order, sel.private, extra)
	singleSource := sel.scope
	if singleSource == "" && len(bindings) == 1 && !layout.local {
		singleSource = bindings[0].source.ID
	}
	rows := w.catalogRows(controls, raw, sel, sources, bindings, singleSource, q != "", colors)
	active := sel.activeCount() + len(sel.private)
	w.renderFacetRows(rows, nil, active, len(items), len(raw), colors)

	maxCards := 0
	if len(items) > 0 {
		scope, poster, video := "library", "Poster Wall Grid", "Video Wall Grid"
		if q != "" {
			scope, poster, video = "search", "Search Media Grid", "Search Video Grid"
		}
		maxCards = w.renderLibraryMediaSections(ctx, rev, cat, items, scope, poster, video, q != "" && cat == CategoryAll, colors)
	}
	status := w.renderCatalogStatus(sources, colors)
	if supplemental {
		w.renderSearchSupplementalGroups(extra.Recents, extra.Files, extra.PluginGroups, colors)
	}
	if len(items) == 0 && !status && (!supplemental || len(extra.Recents)+len(extra.Files)+pluginSearchItemCount(extra.PluginGroups) == 0) {
		if loading {
			ui.Text(i18n.T("player.loading")).Label("Catalog Empty").Style(
				s.Padding(20), s.TextAlign(s.Center), s.Dynamic(func() s.Attr { return s.TextColor(colors().TextSecondary) }),
			)
		} else {
			title, description := i18n.T("welcome.library.filteredEmptyTitle"), i18n.T("welcome.library.filteredEmptyHint")
			if q != "" && (active == 0 || len(raw) == 0) {
				title, description = i18n.T("welcome.search.emptyTitle"), i18n.T("welcome.search.emptyHint")
			}
			emptystate.Render(emptystate.Config{
				Label:        "Catalog Empty",
				FillHeight:   true,
				Illustration: emptystate.SearchIllustration(),
				Title:        title,
				Description:  description,
				Colors:       studio.EmptyStatePalette(colors),
			})
		}
	}
	return maxCards
}

func (w *WelcomeWindow) renderCatalogStatus(sources []CatalogSource, colors func() studio.Colors) bool {
	var status bool
	for _, p := range w.catalogWall.pages {
		if p.done {
			continue
		}
		status = true
		name := p.target.Source
		for _, src := range sources {
			if src.ID == p.target.Source {
				name = src.Name
				break
			}
		}
		msg := name + " · " + i18n.T("player.loading")
		if p.err != nil {
			msg = name + " · " + i18n.T("welcome.catalog.pageFailed")
		}
		if !p.busy && p.err == nil {
			msg = name
		}
		ui.Row().Label("Catalog Status "+p.target.Source).Style(s.Gap(10), s.Wrap(true), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
			ui.Text(msg).Style(s.FontSize(13), s.Dynamic(func() s.Attr { return s.TextColor(colors().TextSecondary) }))
			if p.busy {
				return
			}
			label := i18n.T("welcome.catalog.loadMore")
			if p.err != nil {
				label = i18n.T("common.retry")
			}
			ui.ButtonBase().FocusRing(false).Label(label + " " + name).Style(studio.SecondaryBtnStyle(colors)).OnClick(func() {
				w.loadCatalogPage(p, p.err != nil)
				w.catalogWall.rev.Set(w.catalogWall.rev.Peek() + 1)
			}).Children(func() { ui.Text(label) })
		})
	}
	return status
}

func (w *WelcomeWindow) catalogRows(controls []catalogControl, raw []MediaCard, sel catalogSelection, sources []CatalogSource, bindings []catalogBinding, singleSource string, search bool, colors func() studio.Colors) []libraryFacetRowSpec {
	options := &w.catalogWall.filterOptions
	var rows []libraryFacetRowSpec
	var decadeRow, yearRow libraryFacetRowSpec
	if sel.scope != "" && !slices.ContainsFunc(controls, func(c catalogControl) bool { return c.Field == "source" }) {
		// The user must always have a way to leave an isolated, empty layout.
		row := libraryFacetRowSpec{id: "source", label: i18n.T("welcome.catalog.source"), selectedVal: sel.scope, options: w.sourceOptions(sources), onSelect: w.selectCatalogSource}
		rows = append(rows, row)
	}
	for _, c := range controls {
		row := libraryFacetRowSpec{id: strings.ReplaceAll(c.key, "\x00", "/"), label: c.Label, control: c.Control}
		var choices []string
		switch c.Field {
		case "source":
			row.options = w.sourceOptions(sources)
			row.selectedVal = sel.scope
			row.onSelect = w.selectCatalogSource
		case "sort":
			row.label = firstNonEmptyStr(row.label, i18n.T("welcome.library.sortLabel"))
			row.options = catalogSortOptions(bindings, singleSource)
			row.defaultLabel = i18n.T("welcome.catalog.defaultSort")
			if search {
				row.defaultLabel = i18n.T("welcome.library.sortRelevance")
			}
			row.selectedVal = string(sel.order)
			row.onSelect = func(v string) { w.catalogOrder.Set(LibrarySort(v)) }
			if row.control == "" {
				row.control = "select"
			}
		case "genre":
			row.label = firstNonEmptyStr(row.label, i18n.T("welcome.library.facetGenre"))
			choices = collectTopGenres(raw, 0)
			for _, p := range w.catalogWall.pages {
				choices = appendChoices(choices, p.facets.Genres)
			}
			row.selectedVal = sel.genre
			row.onSelect = w.libraryGenre.Set
		case "region":
			row.label = firstNonEmptyStr(row.label, i18n.T("welcome.library.facetRegion"))
			choices = collectTopRegions(raw)
			for _, p := range w.catalogWall.pages {
				choices = appendChoices(choices, p.facets.Regions)
			}
			row.selectedVal = sel.region
			row.onSelect = w.libraryRegion.Set
		case "decade", "year":
			if yearRow.id == "" {
				years := collectDistinctYears(raw)
				for _, p := range w.catalogWall.pages {
					years = appendChoices(years, p.facets.Years)
				}
				options.years = appendChoices(options.years, years)
				slices.Sort(options.years)
				slices.Reverse(options.years)
				decadeRow, yearRow = w.libraryReleaseRows(options.years, sel.libraryMediaFilters)
			}
			row = yearRow
			if c.Field == "decade" {
				row = decadeRow
			}
			row.label = firstNonEmptyStr(c.Label, row.label)
			row.control = c.Control
		case "rating":
			options.hasRatings = options.hasRatings || hasLibraryRatings(raw)
			if sel.rating == "" && !options.hasRatings {
				continue
			}
			row = w.libraryRatingRow(sel.rating)
			row.label = firstNonEmptyStr(c.Label, row.label)
			row.control = c.Control
		default:
			field := strings.TrimPrefix(c.Field, "filter:")
			for _, p := range w.catalogWall.pages {
				if p.target.Source == c.owner {
					choices = appendChoices(choices, p.facets.Filters[field])
				}
			}
			for i := range raw {
				card := &raw[i]
				if card.SourceID != c.owner || card.PluginLibrary == nil {
					continue
				}
				for _, f := range card.PluginLibrary.Filters {
					if f.ID == field {
						choices = appendChoices(choices, f.Values)
					}
				}
			}
			row.selectedVal = sel.private[c.key]
			row.onSelect = func(v string) { w.selectCatalogField(c, v) }
		}
		if c.Field == "genre" || c.Field == "region" || strings.HasPrefix(c.Field, "filter:") {
			// A filtered page can omit or re-rank known options. Keep their original order.
			choices = appendChoices(options.choices[c.key], choices)
			if row.selectedVal != "" {
				choices = appendChoices(choices, strings.Split(row.selectedVal, "\x00"))
			}
			options.choices[c.key] = choices
			for _, v := range choices {
				label := v
				if c.Field == "region" {
					label = localizeLibraryRegion(v)
				}
				row.options = append(row.options, libraryFacetOption{v, label})
			}
		}
		if c.Surface != nil && c.Field != "source" && c.owner != "" && (strings.HasPrefix(c.Field, "filter:") || singleSource == c.owner) {
			for _, src := range sources {
				if src.ID != c.owner {
					continue
				}
				row.surface = func(fallback func()) {
					w.renderCatalogSurface(src, c.Surface.Entry, row.label, row.selectedVal, row.options, row.onSelect, colors, fallback)
				}
			}
		}
		if len(row.options) > 0 {
			rows = append(rows, row)
		}
	}
	return rows
}

func (w *WelcomeWindow) selectCatalogSource(v string) {
	// Apply the privacy boundary before clearing private fields. MyGo signals
	// may run their dependents synchronously between two writes.
	w.catalogScope.Set(v)
	w.resetLibraryFilters()
	w.catalogOrder.Set("")
}

func (w *WelcomeWindow) selectCatalogField(c catalogControl, v string) {
	next := maps.Clone(w.libraryFacets.Peek())
	if next == nil {
		next = map[string]string{}
	}
	if v != "" && c.Control == "multi-select" && next[c.key] != "" {
		values := strings.Split(next[c.key], "\x00")
		if i := slices.Index(values, v); i >= 0 {
			values = slices.Delete(values, i, i+1)
		} else {
			values = append(values, v)
		}
		slices.Sort(values)
		v = strings.Join(values, "\x00")
	}
	for key := range next {
		if owner, _, _ := strings.Cut(key, "\x00"); owner != c.owner {
			delete(next, key)
		}
	}
	if v == "" {
		delete(next, c.key)
	} else {
		next[c.key] = v
	}
	w.libraryFacets.Set(next)
}

// If a focused subscription is removed, stay within the local index. A pending
// search must never be broadcast to unrelated subscriptions as a side effect.
func (w *WelcomeWindow) watchCatalogScope() {
	ui.Watch(func() bool {
		scope := w.catalogScope.Get()
		if scope == "" || scope == indexScope {
			return false
		}
		w.dataRev.Get()
		return !slices.ContainsFunc(w.sourceOptions(w.catalogSources()), func(o libraryFacetOption) bool { return o.value == scope })
	}, func(removed, _ bool) {
		if removed {
			w.selectCatalogSource(indexScope)
		}
	})
}
