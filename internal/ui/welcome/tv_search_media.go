package welcome

import (
	"fmt"
	"slices"
	"sort"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/library"
	"github.com/nexmoe/BeePlayer/internal/model"
)

// The keyboard is a preview. Never overwrite the query, results, or requests
// owned by the underlying library while the user edits or cancels a draft.
type tvMediaQuery struct {
	pluginSearchSession
	localKey     searchKey
	includeFiles bool
	local        SearchResults
	readings     []tvTitleReading
	ready        *ui.Signal[bool]
	merged       bool
}

type tvTitleReading struct {
	key  string
	card *MediaCard
}

// The database already searches indexed titles. Some providers only search
// literal titles and saved catalog items may have no database row at all.
// Build a prefix table once per snapshot, not on every remote keypress.
func tvTitleReadings(cards []MediaCard) []tvTitleReading {
	readings := make([]tvTitleReading, 0, len(cards))
	for i := range cards {
		card := &cards[i]
		for j, title := range [...]string{card.Title, card.OriginalTitle} {
			if j == 1 && title == card.Title {
				continue
			}
			if full, initials := library.PinyinKeys(title); full != "" {
				readings = append(readings, tvTitleReading{full, card}, tvTitleReading{initials, card})
			}
		}
	}
	slices.SortFunc(readings, func(a, b tvTitleReading) int { return strings.Compare(a.key, b.key) })
	return readings
}

// supplementPinyin reports whether a large snapshot is still being indexed.
// A late result only publishes the index. The current query always picks its
// own matches, even if the user edited the text while the worker was running.
func (q *tvMediaQuery) supplementPinyin(w *WelcomeWindow, prefix string) bool {
	if prefix == "" || q.merged {
		return false
	}
	if q.ready == nil {
		rev := q.localKey.dataRev
		cards := w.cachedCategoryMedia(rev, CategoryAll)
		if len(cards) <= 5000 {
			q.readings = tvTitleReadings(cards)
			q.ready = ui.NewSignal(true)
		} else {
			ready := ui.NewSignal(false)
			q.ready = ready
			go func() {
				readings := tvTitleReadings(cards)
				w.poster.postIfBound(func() {
					if edit := w.tvKeyboard.Peek(); edit != nil && &edit.media == q && q.ready == ready && w.dataRev.Peek() == rev {
						q.readings = readings
						ready.Set(true)
					}
				})
			}()
		}
	}
	if !q.ready.Get() {
		return true
	}
	q.merged = true
	i := sort.Search(len(q.readings), func(i int) bool { return q.readings[i].key >= prefix })
	// Preserve the provider ranking. Several spellings can point at one
	// title, and the provider may already have matched it via its own index.
	if i < len(q.readings) && strings.HasPrefix(q.readings[i].key, prefix) {
		seen := make(map[string]bool, len(q.local.Media))
		for _, card := range q.local.Media {
			seen[card.ID] = true
		}
		q.local.Media = slices.Clip(q.local.Media)
		for ; i < len(q.readings) && len(seen) < 200 && strings.HasPrefix(q.readings[i].key, prefix); i++ {
			card := q.readings[i].card
			if !seen[card.ID] {
				seen[card.ID] = true
				q.local.Media = append(q.local.Media, *card)
			}
		}
	}
	return false
}

func (w *WelcomeWindow) tvMediaSearchHits(scope, query string) ([]tvSearchHit, bool) {
	edit := w.tvKeyboard.Peek()
	if edit == nil {
		return nil, false
	}
	q := &edit.media
	query = strings.TrimSpace(query)
	rev, pluginRev := w.dataRev.Get(), w.pluginRev.Get()
	home := scope == homeTVScope
	cat := CategoryAll
	var catalog *catalogLayout
	var sel catalogSelection
	if !home {
		cat = w.libraryCategory.Get()
		if sources := w.catalogSources(); len(sources) > 0 || w.catalogScope.Get() != "" {
			all := w.cachedCategoryMedia(rev, CategoryAll)
			layout := buildCatalogLayout(sources, all, w.sources(), w.catalogScope.Get())
			catalog = &layout
			local := layout.indexed(all, cat, w.catalogScope.Get())
			sel = w.catalogSelection(append(layout.controls(cat), layout.legacyControls(local)...))
		}
	}
	extra := cat == CategoryAll && (catalog == nil || sel.scope == "" && len(sel.private) == 0 && sel.order != SortRecentlyAdded && sel.filter == FilterAll)
	var res SearchResults
	loading := false
	if query == "" {
		if extra {
			res.Recents = w.recentEntries()
			slices.SortStableFunc(res.Recents, func(a, b model.HistoryEntry) int { return b.Date.Compare(a.Date) })
		}
		switch {
		case home:
			res.Media = w.cachedRecentlyAdded(rev, 12)
		case catalog != nil:
			res.Media = w.cachedCategoryMedia(rev, CategoryAll)
		default:
			res.Media = w.cachedCategoryMedia(rev, cat)
		}
	} else {
		key := searchKey{query: query, dataRev: rev, pluginRev: pluginRev}
		prefix := library.PinyinQuery(query)
		if q.localKey != key || q.includeFiles != extra {
			if key.dataRev != q.localKey.dataRev {
				q.ready, q.readings = nil, nil
			}
			q.local = w.collectLocalSearch(query, extra, prefix)
			q.localKey, q.includeFiles, q.merged = key, extra, false
		}
		loading = q.supplementPinyin(w, prefix)
		res = q.local
		if !extra {
			res.Recents = nil
		}
	}
	if query != "" && extra {
		if q.rev == nil {
			q.rev = ui.NewSignal(uint64(0))
		}
		loading = q.search(w, rev, pluginRev, query, &res, func() bool { return w.tvKeyboard.Peek() == edit }) || loading
	} else {
		q.stop()
	}
	if catalog != nil {
		cards := catalog.indexed(res.Media, cat, sel.scope)
		if len(sel.private) > 0 {
			cards = slices.DeleteFunc(cards, func(c MediaCard) bool { return !matchesCatalogFields(&c, sel.private) })
		}
		res.Media = cards
		if sel.order != SortRelevance || sel.activeCount() > 0 {
			res.Media = filterFacetsAndSortMedia(cards, sel.libraryMediaFilters, sel.order)
		}
	} else if !home {
		filters := w.libraryMediaFilters()
		if query != "" {
			res.Media = filterSearchMediaByCategory(res.Media, cat)
		}
		var selected map[string]string
		if len(w.libraryFacets.Get()) > 0 {
			selected = w.validLibraryFacets(libraryFacets(res.Media))
		}
		// Reuse the visible wall for suggestions. For the default search
		// order the preview only reads the index, so no full clone is needed
		// each time a delayed provider publishes its results.
		if query == "" {
			_, res.Media = w.cachedLibraryGridMediaFacets(rev, cat, filters, w.librarySort.Get())
		} else if order := w.searchSort.Get(); order != SortRelevance || filters.activeCount() > 0 {
			res.Media = filterFacetsAndSortMedia(res.Media, filters, order)
		}
		res.Media = filterPluginCards(res.Media, selected)
	}
	hits, more := w.tvMediaPreview(res, query == "")
	// Full catalog queries belong to the library. Keep them opt-in, with
	// an explicit destination instead of changing routes on Enter.
	if query != "" {
		if home {
			more = more || slices.ContainsFunc(w.catalogSources(), func(src CatalogSource) bool { return src.Search })
		} else if catalog != nil {
			more = more || len(sel.targets(catalog.bindings[string(cat)], query)) > 0
		}
		if more {
			hits = append(hits, tvSearchHit{
				id: "library", label: "TV Search Library", title: i18n.T("tv.search.inLibrary"), subtitle: query,
				open: func() { edit.commit(query) },
			})
		}
	}
	return hits, loading
}

// Reserve space for each source so a large local library doesn't hide
// matching files, recents or online items.
func (w *WelcomeWindow) tvMediaPreview(res SearchResults, empty bool) ([]tvSearchHit, bool) {
	var hits []tvSearchHit
	more := len(res.Recents) > 12
	seen := map[string]bool{}
	add := func(hit tvSearchHit, mediaID, url string) {
		if hit.title == "" || seen[hit.id] || mediaID != "" && seen["media:"+mediaID] || url != "" && seen["url:"+url] {
			return
		}
		hit.label = "TV Search Result " + hit.title
		hits = append(hits, hit)
		seen[hit.id] = true
		if mediaID != "" {
			seen["media:"+mediaID] = true
		}
		if url != "" {
			seen["url:"+url] = true
		}
	}
	recents := func() {
		entries := res.Recents[:min(12, len(res.Recents))]
		meta := w.recentMetadata(entries)
		for _, entry := range entries {
			m := meta[entry.URL]
			title, hint, url := recentDisplayInfo(entry, m)
			if url == "" {
				continue
			}
			hit := tvSearchHit{id: "recent:" + entry.URL, title: title, subtitle: hint, open: func() { w.playURL(url) }}
			if m.PosterKey != "" || m.BackdropKey != "" {
				hit.media = &MediaCard{ID: m.MediaID, Title: title, PosterKey: m.PosterKey, BackdropKey: m.BackdropKey}
			}
			add(hit, m.MediaID, url)
		}
	}
	limit := 24
	if empty {
		recents()
		limit = 12
	}
	for i := range res.Media {
		if len(hits) >= limit {
			more = true
			break
		}
		c := &res.Media[i]
		if c.ID == "" || c.WorkID != "" && seen["work:"+c.WorkID] {
			continue
		}
		add(tvSearchHit{
			id: "media:" + c.ID, title: c.Title, subtitle: firstNonEmptyStr(c.Subtitle, c.SourceName),
			media: c, open: func() { w.openHomeCard(*c, "") },
		}, c.ID, c.PlayURL)
		if c.WorkID != "" {
			seen["work:"+c.WorkID] = true
		}
	}
	if empty {
		return hits, false
	}
	recents()
	limit = len(hits) + 12
	for _, file := range res.Files {
		if len(hits) >= limit {
			more = true
			break
		}
		url := firstNonEmptyStr(file.PlayURL, file.Path)
		if url == "" && !file.IsDir {
			continue
		}
		add(tvSearchHit{
			id:    "file:" + file.SourceID + ":" + firstNonEmptyStr(file.Path, url, file.Name),
			title: file.Name, subtitle: file.Subtitle, open: func() { w.openSearchFile(file) },
		}, "", file.PlayURL)
	}
	limit = len(hits) + 12
	for _, group := range res.PluginGroups {
		for i, item := range group.Items {
			if len(hits) >= limit {
				return hits, true
			}
			if item.OnClick == nil && item.MediaID == "" && item.PlayURL == "" && item.Route == "" && item.Action == "" {
				continue
			}
			id := "plugin:" + group.PluginID + ":" + firstNonEmptyStr(item.ID, item.MediaID, item.PlayURL, item.Route, fmt.Sprint(i))
			add(tvSearchHit{
				id: id, title: item.Title, subtitle: firstNonEmptyStr(item.Subtitle, group.Title),
				open: func() { w.openSearchPlugin(group.PluginID, item) },
			}, item.MediaID, item.PlayURL)
		}
	}
	return hits, more
}
