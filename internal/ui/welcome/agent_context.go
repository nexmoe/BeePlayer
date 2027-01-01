package welcome

import (
	"cmp"
	"path"
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/ui/sidebar/agentpane"
)

// Native tabs may have several mounted page trees. Each renderer offers only
// its displayed data, and only the active route is read when the user sends.
type agentPageReader struct {
	read func(map[string]any)
}

func (w *WelcomeWindow) bindAgentPage(key string, read func(map[string]any)) {
	if w.deps.EnsureAgent == nil {
		return
	}
	h := &w.homeAgent
	if h.pages == nil {
		h.pages = make(map[string]*agentPageReader)
	}
	reader := &agentPageReader{read}
	h.pages[key] = reader
	ui.OnCleanup(func() {
		if h.pages[key] == reader {
			delete(h.pages, key)
		}
	})
}

func (w *WelcomeWindow) agentPageContext() agentpane.PageContext {
	nav := w.effectiveBrowseNav()
	fields := map[string]any{}
	page := agentpane.PageContext{Page: "home", Activity: "browsing", Details: fields}
	key := nav
	switch {
	case w.isStudioModePeek():
		key, page.Page, page.Activity = "studio", "studio", "reviewing clips"
		st := w.studio.cullState
		fields["selectedCount"] = len(st.SelectedClipIDs.Peek())
		fields["inspectorOpen"] = st.InspectorOpen.Peek()
		fields["minRating"] = st.MinRating.Peek()
		fields["query"] = agentText(st.SearchQuery.Peek())
		for _, clip := range st.Entries.Peek() {
			if clip.Clip.ID != "" && clip.Clip.ID == st.FocusedClipID.Peek() {
				fields["focusedClip"] = agentText(clip.Entry.Name)
				fields["markers"] = clip.MarkerCount
				break
			}
		}
	case w.detailID.Peek() != "":
		key, page.Page, page.Activity = "detail:"+w.detailID.Peek(), "detail", "viewing media details"
		page.Target = w.detailID.Peek()
		if w.reviewOpen.Peek() {
			page.Activity = "reading a review"
		} else if w.gallery.open.Peek() {
			page.Activity = "viewing stills"
		}
		if title := w.detailCardTitle; title != "" {
			fields["title"] = agentText(title)
		}
	case isLibraryNav(nav):
		key, page.Page = NavAllMedia, "library"
		fields["category"] = agentText(string(w.libraryCategory.Peek()))
		if q := strings.TrimSpace(w.searchQuery.Peek()); q != "" {
			page.Activity, fields["query"] = "searching", agentText(q)
		}
	case isMeNav(nav):
		key, page.Page = NavMe, "me"
		tab := w.meTab.Peek()
		fields["tab"] = string(tab)
		switch tab {
		case MeTabDownloads:
			page.Activity = "managing downloads"
		case MeTabRecents:
			page.Activity, fields["filter"] = "browsing watch history", w.recentsFilter.Peek()
		case MeTabFavorites:
			page.Activity, fields["sort"] = "browsing favorites", w.meFavoritesSort.Peek()
		}
	case nav == NavSources:
		page.Page, page.Activity = "sources", "managing media sources"
		query := w.sourcesSearchQuery.Peek()
		if query != "" {
			fields["query"], page.Activity = agentText(query), "searching sources"
		}
		matches := filterSourcesList(w.sourceItems, query)
		fields["count"] = len(matches)
		var sources []map[string]any
		for _, src := range matches[:min(8, len(matches))] {
			sources = append(sources, map[string]any{"name": agentText(src.Name), "kind": src.Kind, "status": src.Status, "items": src.ItemCount})
		}
		fields["sources"] = sources
	case nav == NavSettings:
		page.Page, page.Activity = "settings", "configuring BeePlayer"
		if host, ok := w.settingsHost().(interface {
			NavigationLocation() (string, string, string)
		}); ok {
			section, subsection, query := host.NavigationLocation()
			page.Target = section
			switch {
			case query != "":
				page.Activity, fields["query"] = "searching settings", agentText(query)
			case section != "":
				fields["section"] = agentText(section)
				if subsection != "" {
					fields["subsection"] = agentText(subsection)
				}
			default:
				page.Activity = "browsing settings categories"
			}
		}
	case nav == NavAbout:
		page.Page, page.Activity = "about", "viewing app information"
		fields["version"] = agentText(w.deps.Version)
	default:
		if id, ok := ParseSourceNavID(nav); ok {
			page.Page, page.Activity = "source-browser", "browsing files"
			page.Target = id
			w.agentSourceFolder(id, fields)
		} else if route, ok := ParsePluginNavID(nav); ok {
			page.Page, page.Activity = "plugin", "browsing a plugin page"
			page.Target = route
			if title := w.resolvePluginRouteTitle(route); title != route {
				fields["title"] = agentText(title)
			}
		}
	}
	if reader := w.homeAgent.pages[key]; reader != nil {
		reader.read(fields)
	}
	switch page.Page {
	case "home", "library", "me":
		if titles := w.homeAgent.cardsInView(); len(titles) > 0 {
			fields["cardsInView"] = titles
		}
	}
	if w.playerOpen.Peek() && w.playerMinimized.Peek() {
		if host := w.ActivePlayerRoute(); host != nil {
			sn := host.PlayerSnapshot()
			page.MiniPlayer = map[string]any{"title": agentText(sn.Title), "playing": sn.Playing, "positionSec": sn.Position, "durationSec": sn.Duration, "audioOnly": sn.AudioOnly}
		}
	}
	return page
}

func agentText(text string) string {
	return agentpane.ContextText(text, 120)
}

func agentStrings(values []string) []string {
	var result []string
	for _, text := range values[:min(5, len(values))] {
		if v := agentText(text); v != "" {
			result = append(result, v)
		}
	}
	return result
}

func agentTitles(cards []MediaCard) []string {
	var titles []string
	for i := range cards[:min(8, len(cards))] {
		if title := agentText(cards[i].Title); title != "" {
			titles = append(titles, title)
		}
	}
	return titles
}

func (w *WelcomeWindow) agentSourceFolder(id string, fields map[string]any) {
	for _, src := range w.sourceItems {
		if src.ID == id {
			fields["source"], fields["kind"], fields["status"] = agentText(src.Name), src.Kind, src.Status
			break
		}
	}
	if w.browserSourceID.Peek() != id {
		return
	}
	if dir := w.browserPath.Peek(); dir != "" && dir != "/" && !strings.ContainsAny(dir, "?#") && !strings.Contains(dir, "://") {
		fields["folder"] = agentText(path.Base(strings.ReplaceAll(dir, "\\", "/")))
	}
	fields["loading"], fields["hasError"] = w.browserLoading.Peek(), w.browserError.Peek() != ""
	entries := w.browserEntries.Peek()
	fields["count"] = len(entries)
	var names []string
	for _, entry := range entries[:min(8, len(entries))] {
		names = append(names, agentText(entry.Name))
	}
	fields["firstEntries"] = names
}

// Use the final merged and filtered grid, including catalog results. This
// avoids fetching data, scanning the index, or replaying a search on send.
func (w *WelcomeWindow) bindAgentLibrary(items []MediaCard, filters libraryMediaFilters, order LibrarySort, facets map[string]string, extra SearchResults) {
	w.bindAgentPage(NavAllMedia, func(fields map[string]any) {
		fields["mediaCount"], fields["firstTitles"] = len(items), agentTitles(items)
		fields["sort"] = order
		if filters.filter != FilterAll && filters.filter != "" {
			fields["filter"] = filters.filter
		}
		if filters.genre != "" {
			fields["genre"] = agentText(filters.genre)
		}
		if filters.region != "" {
			fields["region"] = agentText(filters.region)
		}
		if filters.decade > 0 {
			fields["decade"] = filters.decade
		}
		if filters.year > 0 {
			fields["year"] = filters.year
		}
		if filters.rating != "" {
			fields["rating"] = filters.rating
		}
		if len(facets) > 0 {
			values := map[string]string{}
			for k, v := range facets {
				values[agentText(k)] = agentText(v)
				if len(values) == 6 {
					break
				}
			}
			fields["facets"] = values
		}
		if scope := w.catalogScope.Peek(); scope != "" {
			if scope == indexScope {
				fields["scope"] = "indexed media"
			}
			for _, src := range w.sourceItems {
				if src.ID == scope {
					fields["source"] = agentText(src.Name)
					break
				}
			}
		}
		if n := len(extra.Recents) + len(extra.Files) + pluginSearchItemCount(extra.PluginGroups); n > 0 {
			fields["otherResultCount"] = n
			var titles []string
			for _, m := range extra.Recents[:min(4, len(extra.Recents))] {
				titles = append(titles, agentText(m.Name))
			}
			for _, f := range extra.Files[:min(4, len(extra.Files))] {
				titles = append(titles, agentText(f.Name))
			}
			for _, group := range extra.PluginGroups {
				if len(titles) >= 8 {
					break
				}
				for _, item := range group.Items[:min(8-len(titles), len(group.Items))] {
					titles = append(titles, agentText(item.Title))
				}
			}
			fields["otherResults"] = titles
		}
	})
}

func (w *WelcomeWindow) bindAgentDetail(id string, base func() *MediaDetail) {
	w.bindAgentPage("detail:"+id, func(fields map[string]any) {
		det, season := effectiveDetailForSeason(base(), w.detailSeason.Peek())
		if det == nil {
			return
		}
		fields["title"], fields["kind"] = agentText(det.Title), det.Kind
		if det.Year > 0 {
			fields["year"] = det.Year
		}
		if det.Rating > 0 {
			fields["rating"] = det.Rating
		}
		if len(det.Genres) > 0 {
			fields["genres"] = agentStrings(det.Genres)
		}
		if len(det.Directors) > 0 {
			fields["directors"] = agentStrings(det.Directors)
		}
		if len(det.Cast) > 0 {
			fields["cast"] = agentStrings(det.Cast)
		}
		if det.Overview != "" {
			fields["overview"] = agentpane.ContextText(det.Overview, 480)
		}
		if det.SourceName != "" {
			fields["source"] = agentText(det.SourceName)
		}
		if det.Runtime > 0 {
			fields["durationSec"] = det.Runtime.Seconds()
		}
		if det.Position > 0 {
			fields["resumeSec"] = det.Position.Seconds()
		}
		fields["watched"], fields["offline"] = det.Watched, det.IsOffline
		if season != nil {
			fields["season"] = season.Number
			fields["episodeCount"] = max(season.EpisodeCount, len(season.Episodes))
			if q := w.detailEpisodeQuery.Peek(); q != "" {
				fields["episodeQuery"] = agentText(q)
			}
			if ep, ok := detailSelectedEpisode(det, season, w.episodeRoute.Peek()); ok {
				fields["playTarget"] = map[string]any{"season": ep.SeasonNum, "episode": ep.EpisodeNum, "title": agentText(ep.Title), "resumeSec": ep.Progress.Seconds()}
			}
		}
	})
}

// A grid may be scrolled past its first results. Keep a reference to the
// displayed title only, and resolve card order on send without reading other
// windows or scraping arbitrary UI text.
type agentCard struct {
	view    *ui.Context
	title   string
	visible ui.Reader[bool]
}

func (w *WelcomeWindow) bindAgentCard(el ui.Element, title string) {
	if w.deps.EnsureAgent == nil || title == "" {
		return
	}
	h := &w.homeAgent
	if h.cards == nil {
		h.cards = make(map[ui.Element]agentCard)
	}
	h.cards[el] = agentCard{ui.Current(), title, el.InView(ui.InViewOptions{Amount: .25})}
	ui.OnCleanup(func() { delete(h.cards, el) })
}

func (h *homeAgent) cardsInView() []string {
	view := currentUIContextSafe()
	type card struct {
		title string
		x, y  float32
	}
	var shown []card
	for el, c := range h.cards {
		if c.view == view && c.visible.Peek() {
			box := el.Bounds()
			shown = append(shown, card{c.title, box.X, box.Y})
		}
	}
	slices.SortFunc(shown, func(a, b card) int {
		return cmp.Or(cmp.Compare(a.y, b.y), cmp.Compare(a.x, b.x), cmp.Compare(a.title, b.title))
	})
	var titles []string
	for _, c := range shown[:min(12, len(shown))] {
		titles = append(titles, agentpane.ContextText(c.title, 72))
	}
	return titles
}
