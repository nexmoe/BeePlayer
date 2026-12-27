package welcome

import (
	"context"
	"reflect"
	"slices"
	"strings"
	"sync"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/ui/studio"
)

const (
	posterWallMinWidth           float32 = 154
	videoWallMinWidth            float32 = 236
	libraryFilteredCacheMaxCount         = 64
)

type libraryCategoryCacheEntry struct {
	raw          []MediaCard
	topGenres    []string
	topGenresLim int
	topGenresSet bool
}

type libraryFilteredCacheKey struct {
	cat    LibraryCategory
	genre  string
	filter LibraryFilter
	sortBy LibrarySort
}

// libraryQueryCache memoizes LibraryProvider queries, top genres, filtered/sorted
// grids, recently added, spotlight, and continue-watching slices per WelcomeWindow
// dataRev. It automatically invalidates whenever dataRev advances or deps change.
type libraryQueryCache struct {
	mu               sync.Mutex
	rev              uint64
	valid            bool
	lib              LibraryProvider
	categories       map[LibraryCategory]*libraryCategoryCacheEntry
	filtered         map[libraryFilteredCacheKey][]MediaCard
	recentlyAdded    []MediaCard
	recentlyAddedLim int
	recentlyAddedSet bool
	spotlight        []MediaCard
	spotlightSet     bool
	continueItems    []ContinueItem
	continueSet      bool
}

func newLibraryQueryCache() libraryQueryCache {
	return libraryQueryCache{
		categories: make(map[LibraryCategory]*libraryCategoryCacheEntry, 6),
		filtered:   make(map[libraryFilteredCacheKey][]MediaCard, 8),
	}
}

func sameLibraryProvider(a, b LibraryProvider) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	va, vb := reflect.ValueOf(a), reflect.ValueOf(b)
	if va.Type() != vb.Type() {
		return false
	}
	if va.Type().Comparable() {
		return a == b
	}
	return false
}

func (c *libraryQueryCache) invalidate() {
	c.mu.Lock()
	c.valid = false
	c.rev = 0
	c.lib = nil
	clear(c.categories)
	clear(c.filtered)
	c.recentlyAdded = nil
	c.recentlyAddedLim = 0
	c.recentlyAddedSet = false
	c.spotlight = nil
	c.spotlightSet = false
	c.continueItems = nil
	c.continueSet = false
	c.mu.Unlock()
}

func (c *libraryQueryCache) ensureRevLocked(rev uint64, lib LibraryProvider) {
	if c.valid && c.rev == rev && sameLibraryProvider(c.lib, lib) {
		return
	}
	c.valid = true
	c.rev = rev
	c.lib = lib
	if c.categories == nil {
		c.categories = make(map[LibraryCategory]*libraryCategoryCacheEntry, 6)
	} else {
		clear(c.categories)
	}
	if c.filtered == nil {
		c.filtered = make(map[libraryFilteredCacheKey][]MediaCard, 8)
	} else {
		clear(c.filtered)
	}
	c.recentlyAdded = nil
	c.recentlyAddedLim = 0
	c.recentlyAddedSet = false
	c.spotlight = nil
	c.spotlightSet = false
	c.continueItems = nil
	c.continueSet = false
}

func (w *WelcomeWindow) cachedCategoryEntryLocked(rev uint64, cat LibraryCategory) *libraryCategoryCacheEntry {
	w.libCache.ensureRevLocked(rev, w.deps.Library)
	if entry, ok := w.libCache.categories[cat]; ok {
		return entry
	}
	var raw []MediaCard
	if w.deps.Library != nil {
		kind, favOnly := libraryCategoryQuery(cat)
		raw = w.deps.Library.ListMedia(kind, favOnly)
	}
	entry := &libraryCategoryCacheEntry{raw: raw}
	w.libCache.categories[cat] = entry
	return entry
}

func (w *WelcomeWindow) cachedCategoryMedia(rev uint64, cat LibraryCategory) []MediaCard {
	w.libCache.mu.Lock()
	defer w.libCache.mu.Unlock()
	return w.cachedCategoryEntryLocked(rev, cat).raw
}

func (w *WelcomeWindow) cachedCategoryTopGenres(rev uint64, cat LibraryCategory, limit int) []string {
	w.libCache.mu.Lock()
	defer w.libCache.mu.Unlock()
	entry := w.cachedCategoryEntryLocked(rev, cat)
	if entry.topGenresSet && entry.topGenresLim == limit {
		return entry.topGenres
	}
	entry.topGenres = collectTopGenres(entry.raw, limit)
	entry.topGenresLim = limit
	entry.topGenresSet = true
	return entry.topGenres
}

func (w *WelcomeWindow) cachedLibraryGridMedia(
	rev uint64,
	cat LibraryCategory,
	genre string,
	filter LibraryFilter,
	sortBy LibrarySort,
) (rawCount int, items []MediaCard) {
	normGenre := trimSpaceFast(genre)
	w.libCache.mu.Lock()
	defer w.libCache.mu.Unlock()
	entry := w.cachedCategoryEntryLocked(rev, cat)
	rawCount = len(entry.raw)
	key := libraryFilteredCacheKey{
		cat:    cat,
		genre:  normGenre,
		filter: filter,
		sortBy: sortBy,
	}
	if cached, ok := w.libCache.filtered[key]; ok {
		return rawCount, cached
	}
	result := filterGenreAndSortMedia(entry.raw, normGenre, filter, sortBy)
	if len(w.libCache.filtered) >= libraryFilteredCacheMaxCount {
		clear(w.libCache.filtered)
	}
	w.libCache.filtered[key] = result
	return rawCount, result
}

func (w *WelcomeWindow) cachedRecentlyAdded(rev uint64, limit int) []MediaCard {
	w.libCache.mu.Lock()
	defer w.libCache.mu.Unlock()
	w.libCache.ensureRevLocked(rev, w.deps.Library)
	if w.libCache.recentlyAddedSet && w.libCache.recentlyAddedLim == limit {
		return w.libCache.recentlyAdded
	}
	var items []MediaCard
	if w.deps.Library != nil {
		items = w.deps.Library.RecentlyAdded(limit)
	}
	w.libCache.recentlyAdded = items
	w.libCache.recentlyAddedLim = limit
	w.libCache.recentlyAddedSet = true
	return items
}

func (w *WelcomeWindow) cachedSpotlightItems(rev uint64) []MediaCard {
	w.libCache.mu.Lock()
	defer w.libCache.mu.Unlock()
	w.libCache.ensureRevLocked(rev, w.deps.Library)
	if w.libCache.spotlightSet {
		return w.libCache.spotlight
	}
	if w.deps.Library == nil {
		w.libCache.spotlight = nil
		w.libCache.spotlightSet = true
		return nil
	}
	var recentlyAdded []MediaCard
	if w.libCache.recentlyAddedSet && w.libCache.recentlyAddedLim == 16 {
		recentlyAdded = w.libCache.recentlyAdded
	} else {
		recentlyAdded = w.deps.Library.RecentlyAdded(16)
		w.libCache.recentlyAdded = recentlyAdded
		w.libCache.recentlyAddedLim = 16
		w.libCache.recentlyAddedSet = true
	}
	movies := w.cachedCategoryEntryLocked(rev, CategoryMovies).raw
	series := w.cachedCategoryEntryLocked(rev, CategorySeries).raw
	videos := w.cachedCategoryEntryLocked(rev, CategoryVideos).raw
	w.libCache.spotlight = buildSpotlightItems(recentlyAdded, movies, series, videos)
	w.libCache.spotlightSet = true
	return w.libCache.spotlight
}

func (w *WelcomeWindow) cachedContinueItems(rev uint64) []ContinueItem {
	w.libCache.mu.Lock()
	w.libCache.ensureRevLocked(rev, w.deps.Library)
	if w.libCache.continueSet {
		items := w.libCache.continueItems
		w.libCache.mu.Unlock()
		return items
	}
	w.libCache.mu.Unlock()

	computed := w.mergedContinueItems()

	w.libCache.mu.Lock()
	w.libCache.ensureRevLocked(rev, w.deps.Library)
	w.libCache.continueItems = computed
	w.libCache.continueSet = true
	w.libCache.mu.Unlock()
	return computed
}

func trimSpaceFast(str string) string {
	n := len(str)
	if n == 0 {
		return ""
	}
	if str[0] > ' ' && str[0] < 0x80 && str[n-1] > ' ' && str[n-1] < 0x80 {
		return str
	}
	return strings.TrimSpace(str)
}

func isASCII(str string) bool {
	for i := 0; i < len(str); i++ {
		if str[i] >= 0x80 {
			return false
		}
	}
	return true
}

func equalFoldFast(a, b string, bASCII bool) bool {
	if bASCII {
		if len(a) == len(b) {
			allASCII := true
			for i := 0; i < len(a); i++ {
				ca, cb := a[i], b[i]
				if ca >= 0x80 {
					allASCII = false
					break
				}
				if ca == cb {
					continue
				}
				if ca >= 'A' && ca <= 'Z' {
					ca += 'a' - 'A'
				}
				if cb >= 'A' && cb <= 'Z' {
					cb += 'a' - 'A'
				}
				if ca != cb {
					return false
				}
			}
			if allASCII {
				return true
			}
		} else if isASCII(a) {
			return false
		}
	}
	return strings.EqualFold(a, b)
}

// containsFoldASCII reports whether str contains upperSub (which must be ASCII uppercase)
// using zero-allocation ASCII case-insensitive matching.
func containsFoldASCII(str, upperSub string) bool {
	n := len(upperSub)
	if n == 0 {
		return true
	}
	if len(str) < n {
		return false
	}
	first := upperSub[0]
	limit := len(str) - n
	for i := 0; i <= limit; i++ {
		c := str[i]
		if c >= 'a' && c <= 'z' {
			c -= 'a' - 'A'
		}
		if c != first {
			continue
		}
		matched := true
		for j := 1; j < n; j++ {
			cj := str[i+j]
			if cj >= 'a' && cj <= 'z' {
				cj -= 'a' - 'A'
			}
			if cj != upperSub[j] {
				matched = false
				break
			}
		}
		if matched {
			return true
		}
	}
	return false
}

func collectTopGenres(items []MediaCard, limit int) []string {
	if len(items) == 0 {
		return nil
	}
	counts := make(map[string]int, 32)
	for i := range items {
		for _, g := range items[i].Genres {
			if g = trimSpaceFast(g); g != "" {
				counts[g]++
			}
		}
	}
	if len(counts) == 0 {
		return nil
	}
	type genreCount struct {
		name  string
		lower string
		count int
	}
	ranked := make([]genreCount, 0, len(counts))
	for g, c := range counts {
		ranked = append(ranked, genreCount{
			name:  g,
			lower: strings.ToLower(g),
			count: c,
		})
	}
	slices.SortFunc(ranked, func(a, b genreCount) int {
		if a.count != b.count {
			return b.count - a.count
		}
		if cmp := strings.Compare(a.lower, b.lower); cmp != 0 {
			return cmp
		}
		return strings.Compare(a.name, b.name)
	})
	n := len(ranked)
	if limit > 0 && n > limit {
		n = limit
	}
	genres := make([]string, n)
	for i := 0; i < n; i++ {
		genres[i] = ranked[i].name
	}
	return genres
}

func cardMatchesGenre(card *MediaCard, genre string, genreASCII bool) bool {
	for _, ig := range card.Genres {
		if equalFoldFast(trimSpaceFast(ig), genre, genreASCII) {
			return true
		}
	}
	return false
}

func filterByGenre(items []MediaCard, genre string) []MediaCard {
	g := trimSpaceFast(genre)
	if g == "" {
		return items
	}
	gASCII := isASCII(g)
	idxs := make([]int, 0, min(len(items), 64))
	for i := range items {
		if cardMatchesGenre(&items[i], g, gASCII) {
			idxs = append(idxs, i)
		}
	}
	out := make([]MediaCard, len(idxs))
	for i, idx := range idxs {
		out[i] = items[idx]
	}
	return out
}

func (w *WelcomeWindow) renderGenreChipStrip(labelPrefix string, genres []string, selected *ui.Signal[string], colors func() studio.Colors) {
	if len(genres) == 0 {
		return
	}
	ui.Row().
		Role(ui.RoleNone).
		Label(labelPrefix+"Genre Filter Strip").
		Style(
			s.Width(s.Fill),
			s.Wrap(true),
			s.Align(s.Center),
			s.Justify(s.Start),
			s.Gap(4),
		).Children(func() {
		chip := func(val, text string) {
			v := val
			ui.ButtonBase().
				Label(labelPrefix + "Genre " + text).
				OnClick(func() { selected.Set(v) }).
				Style(tvSecondaryChipStyle(colors, func() bool { return selected.Get() == v })).
				Children(func() {
					ui.Text(text).
						Role(ui.RoleNone).
						Style(
							s.FontSize(12),
							s.SingleLine(true),
							s.Dynamic(func() s.Attr {
								if selected.Get() == v {
									return s.FontWeight(s.Semibold)
								}
								return s.FontWeight(s.Medium)
							}),
						)
				})
		}
		chip("", i18n.T("welcome.posterWall.allGenres"))
		for _, g := range genres {
			chip(g, g)
		}
	})
}

type mediaSortKey struct {
	origIdx    int
	arenaOff   int
	titleLower string
	year       int
	rating     float64
	addedAt    time.Time
}

func filterAndSortMedia(items []MediaCard, filter LibraryFilter, sortBy LibrarySort) []MediaCard {
	return filterGenreAndSortMedia(items, "", filter, sortBy)
}

func filterGenreAndSortMedia(items []MediaCard, genre string, filter LibraryFilter, sortBy LibrarySort) []MediaCard {
	if len(items) == 0 {
		return []MediaCard{}
	}
	g := trimSpaceFast(genre)
	gASCII := g != "" && isASCII(g)

	initCap := len(items)
	if g != "" || filter != FilterAll {
		initCap = min(len(items), 64)
	}
	keys := make([]mediaSortKey, 0, initCap)
	for i := range items {
		card := &items[i]
		if g != "" && !cardMatchesGenre(card, g, gASCII) {
			continue
		}
		if !matchesLibraryFilterPtr(card, filter) {
			continue
		}
		keys = append(keys, mediaSortKey{
			origIdx: i,
			year:    card.Year,
			rating:  card.Rating,
			addedAt: card.AddedAt,
		})
	}
	if len(keys) == 0 {
		return []MediaCard{}
	}

	// Precompute lowercased title keys ONCE in O(N) before sorting so the O(N log N)
	// comparator performs zero strings.ToLower allocations. Pack pure-ASCII titles
	// needing lowercasing into a single contiguous strings.Builder arena (1 alloc).
	var asciiNeedBytes int
	for i := range keys {
		t := items[keys[i].origIdx].Title
		if t == "" {
			continue
		}
		needsLower := false
		ascii := true
		for j := 0; j < len(t); j++ {
			c := t[j]
			if c >= 0x80 {
				ascii = false
				break
			}
			if c >= 'A' && c <= 'Z' {
				needsLower = true
			}
		}
		if !ascii {
			keys[i].titleLower = strings.ToLower(t)
		} else if !needsLower {
			keys[i].titleLower = t
		} else {
			asciiNeedBytes += len(t)
		}
	}
	if asciiNeedBytes > 0 {
		var sb strings.Builder
		sb.Grow(asciiNeedBytes)
		for i := range keys {
			if keys[i].titleLower != "" {
				continue
			}
			t := items[keys[i].origIdx].Title
			if t == "" {
				continue
			}
			keys[i].arenaOff = sb.Len()
			for j := 0; j < len(t); j++ {
				c := t[j]
				if c >= 'A' && c <= 'Z' {
					c += 'a' - 'A'
				}
				sb.WriteByte(c)
			}
		}
		arena := sb.String()
		for i := range keys {
			if keys[i].titleLower == "" {
				t := items[keys[i].origIdx].Title
				if t != "" {
					keys[i].titleLower = arena[keys[i].arenaOff : keys[i].arenaOff+len(t)]
				}
			}
		}
	}

	switch sortBy {
	case SortYear:
		slices.SortStableFunc(keys, func(a, b mediaSortKey) int {
			if a.year != b.year {
				return b.year - a.year
			}
			return strings.Compare(a.titleLower, b.titleLower)
		})
	case SortRating:
		slices.SortStableFunc(keys, func(a, b mediaSortKey) int {
			if a.rating != b.rating {
				if a.rating > b.rating {
					return -1
				}
				return 1
			}
			return strings.Compare(a.titleLower, b.titleLower)
		})
	case SortTitle:
		slices.SortStableFunc(keys, func(a, b mediaSortKey) int {
			return strings.Compare(a.titleLower, b.titleLower)
		})
	default: // SortRecentlyAdded
		slices.SortStableFunc(keys, func(a, b mediaSortKey) int {
			if a.addedAt.After(b.addedAt) {
				return -1
			}
			if b.addedAt.After(a.addedAt) {
				return 1
			}
			return strings.Compare(a.titleLower, b.titleLower)
		})
	}

	out := make([]MediaCard, len(keys))
	for i := range keys {
		out[i] = items[keys[i].origIdx]
	}
	return out
}

func matchesLibraryFilter(card MediaCard, filter LibraryFilter) bool {
	return matchesLibraryFilterPtr(&card, filter)
}

func matchesLibraryFilterPtr(card *MediaCard, filter LibraryFilter) bool {
	switch filter {
	case FilterUnwatched:
		return card.Unwatched || card.UnwatchedCount > 0
	case FilterOffline:
		return card.IsOffline
	case Filter4K:
		for _, t := range card.Tags {
			if containsFoldASCII(t, "4K") || containsFoldASCII(t, "2160") {
				return true
			}
		}
		return false
	case FilterHDR:
		for _, t := range card.Tags {
			if containsFoldASCII(t, "HDR") || containsFoldASCII(t, "DV") || containsFoldASCII(t, "DOLBY") {
				return true
			}
		}
		return false
	default:
		return true
	}
}

func libraryCategoryQuery(cat LibraryCategory) (MediaKind, bool) {
	switch cat {
	case CategoryMovies:
		return MediaMovie, false
	case CategorySeries:
		return MediaSeries, false
	case CategoryVideos:
		return MediaVideo, false
	case CategoryFavorites:
		return MediaAll, true
	default:
		return MediaAll, false
	}
}

func (w *WelcomeWindow) renderLibraryHeaderLeft(colors func() studio.Colors) {
	renderTVSlidingTabBar(
		"Library Category Tabs",
		[]tvTabOption{
			{id: string(CategoryAll), label: i18n.T("welcome.nav.allMedia")},
			{id: string(CategoryMovies), label: i18n.T("welcome.nav.movies")},
			{id: string(CategorySeries), label: i18n.T("welcome.nav.series")},
			{id: string(CategoryVideos), label: i18n.T("welcome.nav.videos")},
			{id: string(CategoryFavorites), label: i18n.T("welcome.nav.favorites")},
			{id: string(CategoryRecents), label: i18n.T("welcome.nav.recents")},
		},
		func() string { return string(w.libraryCategory.Get()) },
		func(id string) {
			w.libraryCategory.Set(LibraryCategory(id))
			w.libraryGenre.Set("")
		},
		colors,
	)
}

func (w *WelcomeWindow) renderLibraryHeaderRight(colors func() studio.Colors) {
	ui.Dynamic(func() {
		if w.libraryCategory.Get() == CategoryRecents {
			w.renderRecentsHeaderRight(colors)
			return
		}
		ui.Row().Style(
			s.Align(s.Center),
			s.Justify(s.Start),
			s.Gap(8),
			s.Dynamic(func() s.Attr {
				if isCompactLayout() {
					return s.Of(s.Width(s.Fill), s.MinWidth(0))
				}
				return s.NoShrink(true)
			}),
		).Children(func() {
			ui.Dynamic(func() {
				rev := w.dataRev.Get()
				cat := w.libraryCategory.Get()
				genres := w.cachedCategoryTopGenres(rev, cat, 10)

				const genrePrefix = "genre:"
				filterOptions := []string{
					string(FilterAll),
					string(FilterUnwatched),
					string(FilterOffline),
					string(Filter4K),
					string(FilterHDR),
				}
				filterLabels := map[string]string{
					string(FilterAll):       i18n.T("welcome.library.filterAll"),
					string(FilterUnwatched): i18n.T("welcome.library.filterUnwatched"),
					string(FilterOffline):   i18n.T("welcome.library.filterOffline"),
					string(Filter4K):        i18n.T("welcome.library.filter4K"),
					string(FilterHDR):       i18n.T("welcome.library.filterHDR"),
				}
				for _, g := range genres {
					key := genrePrefix + g
					filterOptions = append(filterOptions, key)
					filterLabels[key] = g
				}

				currentFilterVal := func() string {
					if g := strings.TrimSpace(w.libraryGenre.Peek()); g != "" {
						return genrePrefix + g
					}
					return string(w.libraryFilter.Peek())
				}
				filterStr := ui.NewSignal(currentFilterVal())
				ui.Watch(filterStr.Get, func(next, prev string) {
					if next == prev || next == "" {
						return
					}
					if g, ok := strings.CutPrefix(next, genrePrefix); ok {
						if w.libraryFilter.Peek() != FilterAll {
							w.libraryFilter.Set(FilterAll)
						}
						if w.libraryGenre.Peek() != g {
							w.libraryGenre.Set(g)
						}
						return
					}
					if w.libraryGenre.Peek() != "" {
						w.libraryGenre.Set("")
					}
					if LibraryFilter(next) != w.libraryFilter.Peek() {
						w.libraryFilter.Set(LibraryFilter(next))
					}
				})
				ui.Watch(func() string {
					if g := strings.TrimSpace(w.libraryGenre.Get()); g != "" {
						return genrePrefix + g
					}
					return string(w.libraryFilter.Get())
				}, func(next, _ string) {
					if next != filterStr.Peek() {
						filterStr.Set(next)
					}
				})
				filterActive := func() bool {
					return w.libraryFilter.Get() != FilterAll || strings.TrimSpace(w.libraryGenre.Get()) != ""
				}
				ui.Box().Style(
					s.Position(s.Relative),
					s.Dynamic(func() s.Attr {
						if isCompactLayout() {
							return s.Of(s.Grow(1), s.MinWidth(0))
						}
						return s.NoShrink(true)
					}),
				).Children(func() {
					ui.SelectNamed(filterStr, filterOptions, func(v string) string {
						if lbl, ok := filterLabels[v]; ok {
							return lbl
						}
						return strings.TrimPrefix(v, genrePrefix)
					}).Label(i18n.T("welcome.library.filterLabel")).Style(
						tvFilterSelectStyle(colors, filterActive),
						s.Dynamic(func() s.Attr {
							if isCompactLayout() {
								return s.Of(s.Width(s.Fill), s.MinWidth(0))
							}
							return s.MinWidth(96)
						}),
					)
					ui.Box().
						Role(ui.RoleNone).
						PassThrough(true).
						Style(
							s.Position(s.Absolute),
							s.Top(0),
							s.Bottom(0),
							s.Left(12),
							s.Width(14),
							s.Align(s.Center),
							s.Justify(s.Center),
						).Children(func() {
						welcomeLineIcon("sliders", 13.5, 1.85, func(dark bool) s.Color {
							if filterActive() {
								return colors().Brand
							}
							return studio.MutedIconColor(dark)
						})
					})
				})
			})

			sortOptions := []string{
				string(SortRecentlyAdded),
				string(SortYear),
				string(SortRating),
				string(SortTitle),
			}
			sortLabels := map[string]string{
				string(SortRecentlyAdded): i18n.T("welcome.library.sortAdded"),
				string(SortYear):          i18n.T("welcome.library.sortYear"),
				string(SortRating):        i18n.T("welcome.library.sortRating"),
				string(SortTitle):         i18n.T("welcome.library.sortTitle"),
			}
			sortStr := ui.NewSignal(string(w.librarySort.Peek()))
			ui.Watch(sortStr.Get, func(next, prev string) {
				if next != prev && next != "" && LibrarySort(next) != w.librarySort.Peek() {
					w.librarySort.Set(LibrarySort(next))
				}
			})
			ui.Watch(w.librarySort.Get, func(next, _ LibrarySort) {
				if sNext := string(next); sNext != sortStr.Peek() {
					sortStr.Set(sNext)
				}
			})
			ui.Box().Style(
				s.Position(s.Relative),
				s.Dynamic(func() s.Attr {
					if isCompactLayout() {
						return s.Of(s.Grow(1), s.MinWidth(0))
					}
					return s.NoShrink(true)
				}),
			).Children(func() {
				ui.SelectNamed(sortStr, sortOptions, func(v string) string {
					if lbl, ok := sortLabels[v]; ok {
						return lbl
					}
					return v
				}).Label(i18n.T("welcome.library.sortLabel")).Style(
					tvFilterSelectStyle(colors, nil),
					s.Dynamic(func() s.Attr {
						if isCompactLayout() {
							return s.Of(s.Width(s.Fill), s.MinWidth(0))
						}
						return s.MinWidth(134)
					}),
				)
				ui.Box().
					Role(ui.RoleNone).
					PassThrough(true).
					Style(
						s.Position(s.Absolute),
						s.Top(0),
						s.Bottom(0),
						s.Left(12),
						s.Width(14),
						s.Align(s.Center),
						s.Justify(s.Center),
					).Children(func() {
					welcomeLineIcon("list", 13.5, 1.85, studio.MutedIconColor)
				})
			})

			w.renderMinimalAddSourceIconBtn(colors)
		})
	})
}

func (w *WelcomeWindow) renderLibraryGridView(viewCtx context.Context, colors func() studio.Colors) {
	scroll := w.scrollFor(NavAllMedia)
	ui.ScrollView().
		TrackScroll(scroll).
		Label("Library Poster Wall "+NavAllMedia).
		Style(
			s.Grow(1),
			s.MinHeight(0),
			s.Width(s.Fill),
			s.Gap(16),
			s.Dynamic(func() s.Attr {
				px := currentPagePadX()
				return s.Padding(PagePadTop, px, PagePadBottom, px)
			}),
		).Children(func() {
		w.renderTMDBSetupHintSlot("Library TMDB Setup Hint", func() bool {
			cat := w.libraryCategory.Get()
			return cat == CategoryAll || cat == CategoryMovies || cat == CategorySeries
		}, colors)

		ui.Dynamic(func() {
			rev := w.dataRev.Get()
			_ = w.pluginRev.Get()
			cat := w.libraryCategory.Get()
			if cat == CategoryRecents {
				w.renderRecentsContent(viewCtx, colors)
				return
			}
			_, favoritesOnly := libraryCategoryQuery(cat)

			// Single-tabbar Library layout: genre options live cleanly inside the header Filter pill.
			activeGenre := w.libraryGenre.Get()
			activeFilter := w.libraryFilter.Get()
			activeSort := w.librarySort.Get()
			rawCount, items := w.cachedLibraryGridMedia(rev, cat, activeGenre, activeFilter, activeSort)

			if len(items) == 0 {
				filteredEmpty := rawCount > 0 && (activeFilter != FilterAll || activeGenre != "")
				studio.StudioCard("Library Empty Card", colors, s.Of(s.Padding(48, 24), s.Align(s.Center), s.Gap(10)), func() {
					iconName := "film"
					if filteredEmpty {
						iconName = "sliders"
					}
					ui.Box().
						Role(ui.RoleNone).
						Style(
							s.Width(48),
							s.Height(48),
							s.Radius(12),
							s.Align(s.Center),
							s.Justify(s.Center),
							s.Dynamic(func() s.Attr { return s.Background(colors().TileSurface) }),
						).Children(func() {
						welcomeLineIcon(iconName, 22, 1.55, studio.SubtleIconColor)
					})

					var emptyTitle, emptyHint string
					switch {
					case filteredEmpty:
						emptyTitle = i18n.T("welcome.library.filteredEmptyTitle")
						emptyHint = i18n.T("welcome.library.filteredEmptyHint")
					case favoritesOnly:
						emptyTitle = i18n.T("welcome.library.emptyFavoritesTitle")
						emptyHint = i18n.T("welcome.library.emptyFavoritesHint")
					default:
						emptyTitle = i18n.T("welcome.library.emptyTitle")
						emptyHint = i18n.T("welcome.library.emptyHint")
					}
					ui.Text(emptyTitle).Style(
						s.FontSize(15),
						s.FontWeight(s.Semibold),
						s.Dynamic(func() s.Attr { return s.TextColor(colors().TextPrimary) }),
					)
					ui.Text(emptyHint).Style(
						s.FontSize(12.5),
						s.Dynamic(func() s.Attr { return s.TextColor(colors().TextSecondary) }),
					)

					if filteredEmpty {
						ui.ButtonBase().
							Label(i18n.T("welcome.library.resetFilter")).
							OnClick(func() {
								w.libraryFilter.Set(FilterAll)
								w.libraryGenre.Set("")
							}).
							Style(studio.SecondaryBtnStyle(colors), s.Gap(6), s.Align(s.Center), s.Justify(s.Center)).
							Children(func() {
								ui.Text(i18n.T("welcome.library.resetFilter")).Style(s.FontSize(12.5), s.FontWeight(s.Medium))
							})
					} else if !favoritesOnly {
						ui.ButtonBase().
							Label(i18n.T("welcome.action.addSource")).
							OnClick(func() { w.openAddSourceModal() }).
							Style(studio.PrimaryBtnStyle(colors), s.Gap(6), s.Align(s.Center), s.Justify(s.Center)).
							Children(func() {
								ui.Text("+ "+i18n.T("welcome.action.addSource")).Style(s.FontSize(12.5), s.FontWeight(s.Medium))
							})
					}
				})
				return
			}

			var posters, videos []MediaCard
			for _, card := range items {
				if card.Kind == MediaVideo {
					videos = append(videos, card)
				} else {
					posters = append(posters, card)
				}
			}

			renderPosterGrid := func(cards []MediaCard) {
				ui.Box().
					Label("Poster Wall Grid").
					Style(
						s.Width(s.Fill),
						s.Align(s.Start),
						s.Dynamic(func() s.Attr {
							if isCompactLayout() {
								return s.Of(
									s.Columns(s.RepeatAutoFill(s.Fr(1).Min(140))),
									s.GapX(12),
									s.GapY(16),
								)
							}
							return s.Of(
								s.Columns(s.RepeatAutoFill(s.Fr(1).Min(posterWallMinWidth))),
								s.GapX(18),
								s.GapY(22),
							)
						}),
					).Children(func() {
					for _, card := range cards {
						w.posterCard(viewCtx, "library", card, colors)
					}
				})
			}

			renderVideoGrid := func(cards []MediaCard) {
				ui.Box().
					Label("Video Wall Grid").
					Style(
						s.Width(s.Fill),
						s.Align(s.Start),
						s.Dynamic(func() s.Attr {
							if isCompactLayout() {
								return s.Of(
									s.Columns(s.RepeatAutoFill(s.Fr(1).Min(260))),
									s.GapX(12),
									s.GapY(16),
								)
							}
							return s.Of(
								s.Columns(s.RepeatAutoFill(s.Fr(1).Min(videoWallMinWidth))),
								s.GapX(16),
								s.GapY(20),
							)
						}),
					).Children(func() {
					for _, card := range cards {
						w.videoWideCard(viewCtx, card, colors)
					}
				})
			}

			switch {
			case len(posters) == 0 && len(videos) > 0:
				renderVideoGrid(videos)
			case len(videos) == 0 && len(posters) > 0:
				renderPosterGrid(posters)
			default:
				ui.Column().Style(s.Width(s.Fill), s.Gap(24)).Children(func() {
					ui.Column().Style(s.Width(s.Fill), s.Gap(10)).Children(func() {
						w.sectionHeader(i18n.T("welcome.library.moviesAndTV"), len(posters), "", nil, colors)
						renderPosterGrid(posters)
					})
					ui.Column().Style(s.Width(s.Fill), s.Gap(10)).Children(func() {
						w.sectionHeader(i18n.T("welcome.nav.videos"), len(videos), "", nil, colors)
						renderVideoGrid(videos)
					})
				})
			}
		})
	})
}
