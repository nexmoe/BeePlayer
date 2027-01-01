package welcome

import (
	"cmp"
	"context"
	"maps"
	"math"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"
	"unsafe"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/platform"
	"github.com/nexmoe/BeePlayer/internal/ui/emptystate"
	"github.com/nexmoe/BeePlayer/internal/ui/studio"
)

const (
	posterWallMinWidth           float32 = 154
	videoWallMinWidth            float32 = 236
	libraryFilteredCacheMaxCount         = 64
	libraryGridPageSize                  = 96
	libraryGridAutoloadThreshold float32 = 700
)

type libraryAutoloadEdge struct {
	near bool
	maxY float32
}

type libraryGridKey struct {
	id  string
	idx int
}

type libraryGridItem struct {
	idx  int
	card *MediaCard
}

type libraryCategoryCacheEntry struct {
	raw          []MediaCard
	facets       []libraryFacet
	genres       []string
	regions      []string
	years        []int
	hasRatings   bool
	topGenres    []string
	topGenresLim int
	topGenresSet bool
}

type libraryMediaFilters struct {
	genre  string
	region string
	decade int
	year   int
	rating libraryRatingFilter
	filter LibraryFilter
}

type libraryFilteredCacheKey struct {
	cat     LibraryCategory
	filters libraryMediaFilters
	sortBy  LibrarySort
}

// libraryQueryCache memoizes LibraryProvider queries, top genres, filtered/sorted
// grids, recently added, spotlight, and continue-watching slices per WelcomeWindow
// dataRev. It automatically invalidates whenever dataRev advances or deps change.
type detailCacheEntry struct {
	det *MediaDetail
	ok  bool
}

type libraryQueryCache struct {
	mu               sync.Mutex
	rev              uint64
	valid            bool
	lib              LibraryProvider
	categories       map[LibraryCategory]*libraryCategoryCacheEntry
	filtered         map[libraryFilteredCacheKey][]MediaCard
	details          map[string]detailCacheEntry
	recentlyAdded    []MediaCard
	recentlyAddedLim int
	recentlyAddedSet bool
	spotlight        []MediaCard
	spotlightSet     bool
	continueItems    []ContinueItem
	continueSet      bool
	searchQuery      string
	searchFiles      bool
	searchResult     SearchResults
}

func newLibraryQueryCache() libraryQueryCache {
	return libraryQueryCache{
		categories: make(map[LibraryCategory]*libraryCategoryCacheEntry, 6),
		filtered:   make(map[libraryFilteredCacheKey][]MediaCard, 8),
		details:    make(map[string]detailCacheEntry, 4),
	}
}

func sameProvider(a, b any) bool {
	// The same interface value can be reused even for providers containing
	// slices or maps. Only compare underlying values if safe to do so.
	va, vb := reflect.ValueOf(a), reflect.ValueOf(b)
	return va == vb || (va.Comparable() && a == b)
}

func (c *libraryQueryCache) invalidate() {
	c.mu.Lock()
	c.valid = false
	c.rev = 0
	c.lib = nil
	clear(c.categories)
	clear(c.filtered)
	clear(c.details)
	c.recentlyAdded = nil
	c.recentlyAddedLim = 0
	c.recentlyAddedSet = false
	c.spotlight = nil
	c.spotlightSet = false
	c.continueItems = nil
	c.continueSet = false
	c.searchQuery = ""
	c.searchResult = SearchResults{}
	c.mu.Unlock()
}

func (c *libraryQueryCache) ensureRevLocked(rev uint64, lib LibraryProvider) {
	if c.valid && c.rev == rev && sameProvider(c.lib, lib) {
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
	if c.details == nil {
		c.details = make(map[string]detailCacheEntry, 4)
	} else {
		clear(c.details)
	}
	c.recentlyAdded = nil
	c.recentlyAddedLim = 0
	c.recentlyAddedSet = false
	c.spotlight = nil
	c.spotlightSet = false
	c.continueItems = nil
	c.continueSet = false
	c.searchQuery = ""
	c.searchResult = SearchResults{}
}

func (w *WelcomeWindow) cachedCategoryEntryLocked(rev uint64, cat LibraryCategory) *libraryCategoryCacheEntry {
	w.libCache.ensureRevLocked(rev, w.deps.Library)
	if entry, ok := w.libCache.categories[cat]; ok {
		return entry
	}
	var raw []MediaCard
	if strings.HasPrefix(string(cat), pluginCategoryPrefix) {
		raw = pluginCategoryCards(w.cachedCategoryEntryLocked(rev, CategoryAll).raw, cat)
	} else if w.deps.Library != nil {
		kind, favOnly := libraryCategoryQuery(cat)
		raw = w.deps.Library.ListMedia(kind, favOnly)
		if cat == CategoryVideos || cat == CategorySeries || cat == CategoryMovies {
			raw = nativeTypeCards(raw)
		}
	}
	entry := &libraryCategoryCacheEntry{
		raw:        raw,
		facets:     libraryFacets(raw),
		genres:     collectTopGenres(raw, 0),
		regions:    collectTopRegions(raw),
		years:      collectDistinctYears(raw),
		hasRatings: hasLibraryRatings(raw),
	}
	w.libCache.categories[cat] = entry
	return entry
}

func (w *WelcomeWindow) cachedDetail(rev uint64, id string) (*MediaDetail, bool) {
	if id == "" || w.deps.Library == nil {
		return nil, false
	}
	w.libCache.mu.Lock()
	w.libCache.ensureRevLocked(rev, w.deps.Library)
	if entry, found := w.libCache.details[id]; found {
		w.libCache.mu.Unlock()
		return entry.det, entry.ok
	}
	lib := w.deps.Library
	w.libCache.mu.Unlock()

	det, ok := lib.GetDetail(id)

	w.libCache.mu.Lock()
	if w.libCache.valid && w.libCache.rev == rev && sameProvider(w.libCache.lib, lib) {
		if w.libCache.details == nil {
			w.libCache.details = make(map[string]detailCacheEntry, 4)
		} else if len(w.libCache.details) >= 8 {
			clear(w.libCache.details)
		}
		w.libCache.details[id] = detailCacheEntry{det: det, ok: ok}
	}
	w.libCache.mu.Unlock()
	return det, ok
}

func (w *WelcomeWindow) invalidateDetailCache(id string) {
	w.libCache.mu.Lock()
	if id == "" {
		clear(w.libCache.details)
	} else {
		delete(w.libCache.details, id)
	}
	w.libCache.mu.Unlock()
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
	return w.cachedLibraryGridMediaFacets(rev, cat, libraryMediaFilters{genre: genre, filter: filter}, sortBy)
}

func (w *WelcomeWindow) cachedLibraryGridMediaFacets(
	rev uint64,
	cat LibraryCategory,
	filters libraryMediaFilters,
	sortBy LibrarySort,
) (rawCount int, items []MediaCard) {
	filters.genre = trimSpaceFast(filters.genre)
	filters.region = normalizeLibraryRegionKey(filters.region)
	w.libCache.mu.Lock()
	defer w.libCache.mu.Unlock()
	entry := w.cachedCategoryEntryLocked(rev, cat)
	rawCount = len(entry.raw)
	key := libraryFilteredCacheKey{cat: cat, filters: filters, sortBy: sortBy}
	if cached, ok := w.libCache.filtered[key]; ok {
		return rawCount, cached
	}
	result := filterFacetsAndSortMedia(entry.raw, filters, sortBy)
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
	w.libCache.ensureRevLocked(rev, w.deps.Library)
	if w.libCache.spotlightSet {
		items := w.libCache.spotlight
		w.libCache.mu.Unlock()
		return items
	}
	if w.deps.Library == nil {
		w.libCache.spotlight = nil
		w.libCache.spotlightSet = true
		w.libCache.mu.Unlock()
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
	favorites := w.cachedCategoryEntryLocked(rev, CategoryFavorites).raw
	movies := w.cachedCategoryEntryLocked(rev, CategoryMovies).raw
	series := w.cachedCategoryEntryLocked(rev, CategorySeries).raw
	all := w.cachedCategoryEntryLocked(rev, CategoryAll).raw
	videos := w.cachedCategoryEntryLocked(rev, CategoryVideos).raw
	w.libCache.mu.Unlock()

	var historyCards []MediaCard
	if countNonVideoCards(recentlyAdded, favorites, movies, series, all) < 12 {
		historyCards = w.historySpotlightCards()
	}
	computed := buildSpotlightItems(recentlyAdded, favorites, movies, series, all, videos, historyCards, nil)

	w.libCache.mu.Lock()
	w.libCache.ensureRevLocked(rev, w.deps.Library)
	w.libCache.spotlight = computed
	w.libCache.spotlightSet = true
	w.libCache.mu.Unlock()
	return computed
}

func (w *WelcomeWindow) effectiveSpotlightItems(rev uint64) []MediaCard {
	local := w.cachedSpotlightItems(rev)
	catalog := w.spotlightCatalogCards()
	if len(catalog) == 0 {
		return local
	}
	if len(local) == 0 {
		return buildSpotlightItems(nil, nil, nil, nil, nil, nil, nil, catalog)
	}
	var localNonVideo, localVideos []MediaCard
	for _, c := range local {
		if c.Kind == MediaVideo {
			localVideos = append(localVideos, c)
		} else {
			localNonVideo = append(localNonVideo, c)
		}
	}
	if len(localNonVideo) >= 12 {
		return local
	}
	return buildSpotlightItems(localNonVideo, nil, nil, nil, nil, localVideos, nil, catalog)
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

func (w *WelcomeWindow) searchLocal(rev uint64, query string, includeFiles bool) SearchResults {
	q := trimSpaceFast(query)
	if q == "" {
		return SearchResults{}
	}
	w.libCache.mu.Lock()
	w.libCache.ensureRevLocked(rev, w.deps.Library)
	if w.libCache.searchFiles == includeFiles && w.libCache.searchQuery == q {
		res := w.libCache.searchResult
		w.libCache.mu.Unlock()
		return res
	}
	w.libCache.mu.Unlock()

	computed := w.collectLocalSearch(q, includeFiles, "")

	w.libCache.mu.Lock()
	w.libCache.ensureRevLocked(rev, w.deps.Library)
	w.libCache.searchQuery = q
	w.libCache.searchFiles = includeFiles
	w.libCache.searchResult = computed
	w.libCache.mu.Unlock()
	return computed
}

func (w *WelcomeWindow) collectLocalSearch(q string, includeFiles bool, pinyin string) SearchResults {
	computed := w.searchMediaAndRecents(q, pinyin)
	if includeFiles && w.deps.Sources != nil {
		if source, ok := w.deps.Sources.(splitFileSearcher); ok {
			computed.Files = source.SearchLocalFiles(q)
		} else {
			computed.Files = w.deps.Sources.SearchFiles(q)
		}
	}
	return computed
}

func filterSearchMediaByCategory(items []MediaCard, cat LibraryCategory) []MediaCard {
	if len(items) == 0 {
		return nil
	}
	if strings.HasPrefix(string(cat), pluginCategoryPrefix) {
		return pluginCategoryCards(items, cat)
	}
	switch cat {
	case CategoryAll:
		return items
	case CategoryRecents:
		return nil
	case CategoryMovies:
		out := make([]MediaCard, 0, len(items))
		for i := range items {
			if items[i].Kind == MediaMovie && !hasDedicatedCategory(&items[i]) {
				out = append(out, items[i])
			}
		}
		return out
	case CategorySeries:
		out := make([]MediaCard, 0, len(items))
		for i := range items {
			if items[i].Kind == MediaSeries && !hasDedicatedCategory(&items[i]) {
				out = append(out, items[i])
			}
		}
		return out
	case CategoryVideos:
		out := make([]MediaCard, 0, len(items))
		for i := range items {
			if items[i].Kind == MediaVideo && !hasDedicatedCategory(&items[i]) {
				out = append(out, items[i])
			}
		}
		return out
	case CategoryFavorites:
		out := make([]MediaCard, 0, len(items))
		for i := range items {
			if items[i].Favorite {
				out = append(out, items[i])
			}
		}
		return out
	default:
		return items
	}
}

func pluginSearchItemCount(groups []PluginSearchGroup) int {
	n := 0
	for _, g := range groups {
		n += len(g.Items)
	}
	return n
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
	type genreEntry struct {
		name  string
		count int
	}
	var small [32]genreEntry
	smallLen := 0
	var overflow map[string]int
	for i := range items {
		for _, g := range items[i].Genres {
			if len(g) == 0 {
				continue
			}
			if g[0] <= ' ' || g[len(g)-1] <= ' ' || g[0] >= 0x80 || g[len(g)-1] >= 0x80 {
				g = trimSpaceFast(g)
				if g == "" {
					continue
				}
			}
			if overflow != nil {
				overflow[g]++
				continue
			}
			found := false
			for j := 0; j < smallLen; j++ {
				if small[j].name == g {
					small[j].count++
					found = true
					break
				}
			}
			if !found {
				if smallLen < len(small) {
					small[smallLen] = genreEntry{name: g, count: 1}
					smallLen++
				} else {
					overflow = make(map[string]int, len(small)*2)
					for j := 0; j < smallLen; j++ {
						overflow[small[j].name] = small[j].count
					}
					overflow[g] = 1
				}
			}
		}
	}
	type genreCount struct {
		name  string
		lower string
		count int
	}
	var ranked []genreCount
	if overflow != nil {
		ranked = make([]genreCount, 0, len(overflow))
		for g, c := range overflow {
			ranked = append(ranked, genreCount{name: g, lower: strings.ToLower(g), count: c})
		}
	} else {
		if smallLen == 0 {
			return nil
		}
		ranked = make([]genreCount, smallLen)
		for i := 0; i < smallLen; i++ {
			ranked[i] = genreCount{name: small[i].name, lower: strings.ToLower(small[i].name), count: small[i].count}
		}
	}
	slices.SortFunc(ranked, func(a, b genreCount) int {
		if a.count != b.count {
			return b.count - a.count
		}
		if c := strings.Compare(a.lower, b.lower); c != 0 {
			return c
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
	idxs := make([]int32, 0, min(len(items), max(64, len(items)/2)))
	for i := range items {
		if cardMatchesGenre(&items[i], g, gASCII) {
			idxs = append(idxs, int32(i))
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
				FocusRing(false).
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

func collectTopRegions(items []MediaCard) []string {
	if len(items) == 0 {
		return nil
	}
	counts := make(map[string]int, 16)
	for i := range items {
		seenCard := make(map[string]bool, len(items[i].Countries))
		for _, c := range items[i].Countries {
			key := normalizeLibraryRegionKey(c)
			if key == "" || seenCard[key] {
				continue
			}
			seenCard[key] = true
			counts[key]++
		}
	}
	if len(counts) == 0 {
		return nil
	}
	type regionCount struct {
		key   string
		count int
	}
	ranked := make([]regionCount, 0, len(counts))
	for k, c := range counts {
		ranked = append(ranked, regionCount{key: k, count: c})
	}
	slices.SortFunc(ranked, func(a, b regionCount) int {
		if a.count != b.count {
			return b.count - a.count
		}
		return strings.Compare(a.key, b.key)
	})
	out := make([]string, len(ranked))
	for i := range ranked {
		out[i] = ranked[i].key
	}
	return out
}

func collectDistinctYears(items []MediaCard) []int {
	if len(items) == 0 {
		return nil
	}
	seen := make(map[int]bool, 16)
	var years []int
	for i := range items {
		y := items[i].Year
		if y > 0 && !seen[y] {
			seen[y] = true
			years = append(years, y)
		}
	}
	if len(years) == 0 {
		return nil
	}
	slices.SortFunc(years, func(a, b int) int { return b - a })
	return years
}

func cardMatchesRegion(card *MediaCard, regionKey string) bool {
	for _, c := range card.Countries {
		if strings.EqualFold(normalizeLibraryRegionKey(c), regionKey) {
			return true
		}
	}
	return false
}

func filterAndSortMedia(items []MediaCard, filter LibraryFilter, sortBy LibrarySort) []MediaCard {
	return filterFacetsAndSortMedia(items, libraryMediaFilters{filter: filter}, sortBy)
}

func filterGenreAndSortMedia(items []MediaCard, genre string, filter LibraryFilter, sortBy LibrarySort) []MediaCard {
	return filterFacetsAndSortMedia(items, libraryMediaFilters{genre: genre, filter: filter}, sortBy)
}

// compareLowerFold compares strings identically to strings.Compare(strings.ToLower(a), strings.ToLower(b))
// with zero heap allocations.
func compareLowerFold(a, b string) int {
	ia, ib := 0, 0
	for ia < len(a) && ib < len(b) {
		ca, cb := a[ia], b[ib]
		if ca < 0x80 && cb < 0x80 {
			if ca >= 'A' && ca <= 'Z' {
				ca += 'a' - 'A'
			}
			if cb >= 'A' && cb <= 'Z' {
				cb += 'a' - 'A'
			}
			if ca != cb {
				return int(ca) - int(cb)
			}
			ia++
			ib++
			continue
		}
		ra, sa := utf8.DecodeRuneInString(a[ia:])
		rb, sb := utf8.DecodeRuneInString(b[ib:])
		if ra != rb {
			la := unicode.ToLower(ra)
			lb := unicode.ToLower(rb)
			if la != lb {
				if la < lb {
					return -1
				}
				return 1
			}
		}
		ia += sa
		ib += sb
	}
	return cmp.Compare(len(a)-ia, len(b)-ib)
}

func filterFacetsAndSortMedia(items []MediaCard, filters libraryMediaFilters, sortBy LibrarySort) []MediaCard {
	if len(items) == 0 {
		return []MediaCard{}
	}
	g := trimSpaceFast(filters.genre)
	gASCII := g != "" && isASCII(g)
	r := normalizeLibraryRegionKey(filters.region)
	filtered := filters.activeCount() > 0
	matches := func(card *MediaCard) bool {
		return (filters.year <= 0 || card.Year == filters.year) &&
			(filters.decade == 0 || decadeStart(card.Year) == filters.decade) &&
			filters.rating.matches(card.Rating) &&
			(g == "" || cardMatchesGenre(card, g, gASCII)) &&
			(r == "" || cardMatchesRegion(card, r)) &&
			matchesLibraryFilterPtr(card, filters.filter)
	}

	if sortBy == SortRelevance {
		if !filtered {
			return slices.Clone(items)
		}
		var stack [256]int32
		idxs := stack[:0]
		for i := range items {
			if !matches(&items[i]) {
				continue
			}
			idxs = append(idxs, int32(i))
		}
		if len(idxs) == 0 {
			return []MediaCard{}
		}
		out := make([]MediaCard, len(idxs))
		for i, idx := range idxs {
			out[i] = items[idx]
		}
		return out
	}

	initCap := len(items)
	if filtered {
		initCap = min(len(items), 64)
	}

	switch sortBy {
	case SortTitle:
		type titleKey struct {
			idx        int32
			arenaOff   int32
			titleLower string
		}
		keys := make([]titleKey, 0, initCap)
		var asciiNeedBytes int
		for i := range items {
			card := &items[i]
			if filtered && !matches(card) {
				continue
			}
			t := card.Title
			var lower string
			if t != "" {
				needsLower := false
				hasUpperNonASCII := false
				for j := 0; j < len(t); {
					c := t[j]
					if c < 0x80 {
						if c >= 'A' && c <= 'Z' {
							needsLower = true
						}
						j++
						continue
					}
					r, sz := utf8.DecodeRuneInString(t[j:])
					if unicode.ToLower(r) != r {
						hasUpperNonASCII = true
						break
					}
					j += sz
				}
				if hasUpperNonASCII {
					lower = strings.ToLower(t)
				} else if !needsLower {
					lower = t
				} else {
					asciiNeedBytes += len(t)
				}
			}
			keys = append(keys, titleKey{idx: int32(i), titleLower: lower})
		}
		if len(keys) == 0 {
			return []MediaCard{}
		}
		if asciiNeedBytes > 0 {
			buf := make([]byte, asciiNeedBytes)
			pos := 0
			for i := range keys {
				if keys[i].titleLower != "" {
					continue
				}
				t := items[keys[i].idx].Title
				if t == "" {
					continue
				}
				keys[i].arenaOff = int32(pos)
				for j := 0; j < len(t); j++ {
					c := t[j]
					if c >= 'A' && c <= 'Z' {
						c += 'a' - 'A'
					}
					buf[pos] = c
					pos++
				}
			}
			arena := unsafe.String(unsafe.SliceData(buf), len(buf))
			for i := range keys {
				if keys[i].titleLower == "" {
					t := items[keys[i].idx].Title
					if t != "" {
						off := int(keys[i].arenaOff)
						keys[i].titleLower = arena[off : off+len(t)]
					}
				}
			}
		}
		slices.SortFunc(keys, func(a, b titleKey) int {
			if c := strings.Compare(a.titleLower, b.titleLower); c != 0 {
				return c
			}
			return cmp.Compare(a.idx, b.idx)
		})
		out := make([]MediaCard, len(keys))
		for i := range keys {
			out[i] = items[keys[i].idx]
		}
		return out

	case SortYear:
		type yearKey struct {
			year  int32
			idx   int32
			title string
		}
		keys := make([]yearKey, 0, initCap)
		for i := range items {
			card := &items[i]
			if filtered && !matches(card) {
				continue
			}
			keys = append(keys, yearKey{year: int32(card.Year), idx: int32(i), title: card.Title})
		}
		if len(keys) == 0 {
			return []MediaCard{}
		}
		slices.SortFunc(keys, func(a, b yearKey) int {
			if a.year != b.year {
				return int(b.year - a.year)
			}
			if c := compareLowerFold(a.title, b.title); c != 0 {
				return c
			}
			return cmp.Compare(a.idx, b.idx)
		})
		out := make([]MediaCard, len(keys))
		for i := range keys {
			out[i] = items[keys[i].idx]
		}
		return out

	case SortRating:
		type ratingKey struct {
			rating float64
			idx    int32
			title  string
		}
		keys := make([]ratingKey, 0, initCap)
		for i := range items {
			card := &items[i]
			if filtered && !matches(card) {
				continue
			}
			keys = append(keys, ratingKey{rating: card.Rating, idx: int32(i), title: card.Title})
		}
		if len(keys) == 0 {
			return []MediaCard{}
		}
		slices.SortFunc(keys, func(a, b ratingKey) int {
			if a.rating != b.rating {
				if a.rating > b.rating {
					return -1
				}
				return 1
			}
			if c := compareLowerFold(a.title, b.title); c != 0 {
				return c
			}
			return cmp.Compare(a.idx, b.idx)
		})
		out := make([]MediaCard, len(keys))
		for i := range keys {
			out[i] = items[keys[i].idx]
		}
		return out

	default: // SortRecentlyAdded
		type addedKey struct {
			sec   int64
			nsec  int32
			idx   int32
			title string
		}
		keys := make([]addedKey, 0, initCap)
		for i := range items {
			card := &items[i]
			if filtered && !matches(card) {
				continue
			}
			keys = append(keys, addedKey{
				sec:   card.AddedAt.Unix(),
				nsec:  int32(card.AddedAt.Nanosecond()),
				idx:   int32(i),
				title: card.Title,
			})
		}
		if len(keys) == 0 {
			return []MediaCard{}
		}
		slices.SortFunc(keys, func(a, b addedKey) int {
			if a.sec != b.sec {
				if a.sec > b.sec {
					return -1
				}
				return 1
			}
			if a.nsec != b.nsec {
				if a.nsec > b.nsec {
					return -1
				}
				return 1
			}
			if c := compareLowerFold(a.title, b.title); c != 0 {
				return c
			}
			return cmp.Compare(a.idx, b.idx)
		})
		out := make([]MediaCard, len(keys))
		for i := range keys {
			out[i] = items[keys[i].idx]
		}
		return out
	}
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

func nativeLibraryTabs() []tvTabOption {
	return []tvTabOption{
		{id: string(CategoryAll), label: i18n.T("welcome.nav.allMedia")},
		{id: string(CategoryMovies), label: i18n.T("welcome.nav.movies")},
		{id: string(CategorySeries), label: i18n.T("welcome.nav.series")},
		{id: string(CategoryVideos), label: i18n.T("welcome.nav.videos")},
	}
}

func libraryCategoryTabKey(options []tvTabOption) string {
	var b strings.Builder
	for i, opt := range options {
		if i > 0 {
			b.WriteByte('\x1f')
		}
		b.WriteString(opt.id)
		b.WriteByte('\x1e')
		b.WriteString(opt.label)
	}
	return b.String()
}

func (w *WelcomeWindow) renderLibraryHeaderLeft(colors func() studio.Colors) {
	// Keyed on the rendered category tab list so periodic scan/scrape progress
	// ticks (which bump dataRev) do not tear down the scrollable tab bar,
	// flicker its overflow "More" button, or close its open dropdown menu.
	var layout catalogLayout
	ui.DynamicOn(func() string {
		layout = w.libraryTabs()
		return libraryCategoryTabKey(layout.options) + "@" + strconv.FormatUint(w.pluginRev.Get(), 10)
	}, func(_ string) {
		options := layout.options
		ui.Watch(w.libraryCategory.Get, func(active, _ LibraryCategory) {
			if len(options) > 0 && !slices.ContainsFunc(options, func(o tvTabOption) bool { return o.id == string(active) }) {
				w.selectLibraryTab(options[0].id)
			}
		})
		w.renderUnderlineSlidingTabBar("Library Category Tabs", options,
			func() string { return string(w.libraryCategory.Get()) }, w.selectLibraryTab, colors, w.catalogTabSurface(layout))
	})
}

func (w *WelcomeWindow) libraryMediaFilters() libraryMediaFilters {
	return libraryMediaFilters{
		genre:  strings.TrimSpace(w.libraryGenre.Get()),
		region: normalizeLibraryRegionKey(w.libraryRegion.Get()),
		decade: w.libraryDecade.Get(),
		year:   w.libraryYear.Get(),
		rating: w.libraryRating.Get(),
		filter: w.libraryFilter.Get(),
	}
}

func (f libraryMediaFilters) activeCount() int {
	n := 0
	if f.genre != "" {
		n++
	}
	if f.region != "" {
		n++
	}
	if f.decade > 0 {
		n++
	}
	if f.year > 0 {
		n++
	}
	if f.rating != "" {
		n++
	}
	if f.filter != FilterAll {
		n++
	}
	return n
}

func (w *WelcomeWindow) activeLibraryFilterCount() int {
	return w.libraryMediaFilters().activeCount() + len(w.libraryFacets.Get())
}

func (w *WelcomeWindow) renderLibraryHeaderRight(colors func() studio.Colors) {
	ui.Dynamic(func() {
		ui.Row().Style(
			s.Align(s.Center),
			s.Justify(s.Start),
			s.Dynamic(func() s.Attr {
				if isCompactLayout() {
					return s.Of(s.Width(s.Fill), s.MinWidth(0), s.Gap(8))
				}
				if vw := viewportWidth(); vw > 0 && vw < 1200 {
					return s.Of(s.NoShrink(true), s.Gap(6))
				}
				return s.Of(s.NoShrink(true), s.Gap(10))
			}),
		).Children(func() {
			// Quiet borderless pill search field embedded directly in the header toolbar
			// (grows inline beside action buttons on compact phone widths, matching Sources).
			ui.Box().Label("Library Search Bar").Style(s.Dynamic(func() s.Attr {
				if isCompactLayout() {
					return s.Of(s.Grow(1), s.MinWidth(0))
				}
				return s.NoShrink(true)
			})).Children(func() {
				w.renderLibrarySearchField(colors)
			})

			ui.Dynamic(func() {
				if !w.isBigScreen() && len(w.catalogSources()) == 0 && w.catalogScope.Get() == "" {
					w.renderLibrarySort(colors)
				}
			})

			w.renderMinimalAddSourceIconBtn(colors)
		})
	})
}

func (w *WelcomeWindow) renderLibrarySort(colors func() studio.Colors) {
	targetSort := w.librarySort
	var sortOptions []tvTabOption
	if strings.TrimSpace(w.searchQuery.Get()) != "" {
		targetSort = w.searchSort
		sortOptions = append(sortOptions, tvTabOption{id: string(SortRelevance), label: i18n.T("welcome.library.sortRelevance")})
	}
	sortOptions = append(sortOptions,
		tvTabOption{id: string(SortRecentlyAdded), label: i18n.T("welcome.library.sortAdded")},
		tvTabOption{id: string(SortYear), label: i18n.T("welcome.library.sortYear")},
		tvTabOption{id: string(SortRating), label: i18n.T("welcome.library.sortRating")},
		tvTabOption{id: string(SortTitle), label: i18n.T("welcome.library.sortTitle")},
	)
	w.renderTVSelectPopover(
		i18n.T("welcome.library.sortLabel"),
		"list",
		sortOptions,
		func() string { return string(targetSort.Get()) },
		func(id string) {
			if id != "" && LibrarySort(id) != targetSort.Peek() {
				targetSort.Set(LibrarySort(id))
			}
		},
		nil,
		134,
		colors,
	)
}

type libraryFacetOption struct {
	value string
	label string
}

type libraryFacetRowSpec struct {
	control      string
	defaultLabel string
	surface      func(fallback func())

	id          string
	label       string
	options     []libraryFacetOption
	selectedVal string
	onSelect    func(val string)
	isPlugin    bool
}

func pluginFacetFieldID(f libraryFacet) string {
	if _, id, ok := strings.Cut(f.key, "/"); ok {
		return strings.ToLower(strings.TrimSpace(id))
	}
	return strings.ToLower(strings.TrimSpace(f.key))
}

func isHiddenTechnicalFacet(f libraryFacet) bool {
	switch pluginFacetFieldID(f) {
	case "format", "stream_format", "streamformat", "protocol",
		"language", "lang",
		"quality", "resolution", "definition", "clarity",
		"attribute", "attributes", "spec", "specs":
		return true
	}
	lbl := strings.ToLower(strings.TrimSpace(f.label))
	if base, _, ok := strings.Cut(lbl, " · "); ok {
		lbl = strings.TrimSpace(base)
	}
	switch lbl {
	case "流格式", "语言", "清晰度", "画质", "分辨率", "属性",
		"stream format", "format", "language", "quality", "resolution", "specs":
		return true
	}
	return false
}

func pluginFacetsCoverGenre(fields []libraryFacet) bool {
	for _, f := range fields {
		switch pluginFacetFieldID(f) {
		case "type", "genre", "genres", "category":
			return true
		}
		lbl := strings.ToLower(strings.TrimSpace(f.label))
		if base, _, ok := strings.Cut(lbl, " · "); ok {
			lbl = strings.TrimSpace(base)
		}
		if lbl == "类型" || lbl == "分类" || lbl == "genre" {
			return true
		}
	}
	return false
}

func pluginFacetsCoverRegion(fields []libraryFacet) bool {
	for _, f := range fields {
		switch pluginFacetFieldID(f) {
		case "region", "area", "country", "countries":
			return true
		}
		lbl := strings.ToLower(strings.TrimSpace(f.label))
		if base, _, ok := strings.Cut(lbl, " · "); ok {
			lbl = strings.TrimSpace(base)
		}
		if lbl == "地区" || lbl == "国家" || lbl == "region" {
			return true
		}
	}
	return false
}

func measureFacetTextWidth(text string, fontSize float32, weight s.Weight, tnum bool) float32 {
	if text == "" {
		return 0
	}
	attrs := []s.Attr{
		s.FontSize(fontSize),
		s.SingleLine(true),
		s.FontWeight(weight),
	}
	if tnum {
		attrs = append(attrs, s.FontFeatures("tnum"))
	}
	st := s.Of(attrs...)
	var lay *ui.TextLayout
	if c := ui.Current(); c != nil {
		lay = c.ShapeText(text, st, 0)
	} else {
		lay = ui.ShapeText(text, st, 0)
	}
	if lay != nil && lay.Width > 0 {
		return float32(math.Ceil(float64(lay.Width)))
	}
	var px float32
	for _, r := range text {
		if r > 0x7F && !unicode.IsSpace(r) {
			px += fontSize
		} else {
			px += fontSize * 0.6
		}
	}
	return float32(math.Ceil(float64(px)))
}

func estimateFacetLabelWidth(label string) float32 {
	px := measureFacetTextWidth(label, 14, s.Medium, false) + 8
	if px < 46 {
		return 46
	}
	if px > 108 {
		return 108
	}
	return px
}

func measureFacetChipWidth(label string, fontSize, padX, maxW float32, tnum bool) float32 {
	// Measure at Semibold (the wider selected weight) + 1 DIP rounding cushion so
	// toggling selection never causes an unexpected wrap onto a second line.
	w := measureFacetTextWidth(label, fontSize, s.Semibold, tnum) + 2*padX + 1
	if maxW > 0 && w > maxW {
		return maxW
	}
	return w
}

func measureFacetToggleWidth(text string, fontSize, padX, gap, iconSize float32) float32 {
	return measureFacetTextWidth(text, fontSize, s.Medium, false) + 2*padX + gap + float32(math.Ceil(float64(iconSize))) + 1
}

func libraryFilterPanelWidth() float32 {
	vw := safeViewportWidth()
	if vw <= 0 {
		vw = float32(DefaultWindowWidth)
	}
	w := vw - currentRailWidth() - 2*currentPagePadX()
	if w < 160 {
		return 160
	}
	return w
}

func fitFacetRowOptions(
	options []libraryFacetOption,
	selectedVal string,
	isExpanded bool,
	availW, allChipW, toggleW, chipGap float32,
	measureOpt func(libraryFacetOption) float32,
) (visible []libraryFacetOption, canCollapse bool) {
	if len(options) == 0 {
		return nil, false
	}

	// Pass 1: check whether all options fit on a single row without an expand toggle.
	// Stop as soon as cumulative width exceeds availW so large option lists stay O(1 row).
	measured := make([]float32, 0, min(len(options), 32))
	totalW := allChipW
	for _, opt := range options {
		w := measureOpt(opt)
		measured = append(measured, w)
		totalW += chipGap + w
		if totalW > availW {
			canCollapse = true
			break
		}
	}
	if !canCollapse {
		return options, false
	}
	if isExpanded {
		return options, true
	}

	// Collapsed single row: reserve room for "All" chip and the "More/展开" toggle.
	budget := availW - allChipW - chipGap - toggleW
	if budget < 0 {
		budget = 0
	}

	visible = make([]libraryFacetOption, 0, len(measured))
	visWidths := make([]float32, 0, len(measured))
	var used float32
	selectedIncluded := selectedVal == ""
	for i := 0; i < len(measured); i++ {
		need := chipGap + measured[i]
		if used+need > budget {
			break
		}
		visible = append(visible, options[i])
		visWidths = append(visWidths, measured[i])
		used += need
		if options[i].value == selectedVal {
			selectedIncluded = true
		}
	}

	// Keep the active selection visible even when its index lies past the collapsed cutoff,
	// trimming trailing chips if needed so the collapsed row remains strictly a single line.
	if !selectedIncluded {
		for i := len(visible); i < len(options); i++ {
			if options[i].value != selectedVal {
				continue
			}
			var selW float32
			if i < len(measured) {
				selW = measured[i]
			} else {
				selW = measureOpt(options[i])
			}
			selNeed := chipGap + selW
			for len(visible) > 0 && used+selNeed > budget {
				last := len(visible) - 1
				used -= chipGap + visWidths[last]
				visible = visible[:last]
				visWidths = visWidths[:last]
			}
			visible = append(visible, options[i])
			break
		}
	}
	return visible, true
}

func libraryFacetChipStyle(colors func() studio.Colors, padX, maxW float32, isAllChip, isSelected bool) s.Attr {
	attrs := []s.Attr{
		s.Padding(0, padX),
		s.Align(s.Center),
		s.Justify(s.Center),
		s.NoShrink(true),
		s.Cursor(s.CursorPointer),
		ui.Animate(studio.RowTransition),
		s.Dynamic(func() s.Attr {
			sc := colors()
			tk := currentLayoutTokens()
			h := float32(36)
			if tk.BigScreen {
				h = 44
			}
			dim := s.Of(s.Height(h), s.MinHeight(h), s.Radius(h/2))
			if isSelected {
				if isAllChip {
					if sc.Dark {
						return s.Of(
							dim,
							s.Background(s.RGBA(255, 255, 255, 0.13)),
							s.TextColor(sc.TextPrimary),
							s.Focused(s.Background(s.RGBA(255, 255, 255, 0.22)), s.Scale(1.05)),
							bigScreenFocusPillAttr(sc, tk),
						)
					}
					return s.Of(
						dim,
						s.Background(s.RGBA(15, 23, 42, 0.09)),
						s.TextColor(sc.TextPrimary),
						s.Focused(s.Background(s.RGBA(15, 23, 42, 0.15)), s.Scale(1.05)),
						bigScreenFocusPillAttr(sc, tk),
					)
				}
				bgAlpha := float32(0.18)
				hoverAlpha := float32(0.25)
				if !sc.Dark {
					bgAlpha = 0.13
					hoverAlpha = 0.19
				}
				return s.Of(
					dim,
					s.Background(sc.Brand.Alpha(bgAlpha)),
					s.TextColor(sc.Brand),
					s.Hover(s.Background(sc.Brand.Alpha(hoverAlpha))),
					s.Focused(s.Background(sc.Brand.Alpha(hoverAlpha)), s.Scale(1.05)),
					bigScreenFocusPillAttr(sc, tk),
				)
			}
			return s.Of(
				dim,
				s.Background(s.Transparent),
				s.TextColor(sc.TextSecondary),
				s.Hover(s.Background(sc.HoverBg), s.TextColor(sc.TextPrimary)),
				s.Focused(s.Background(sc.HoverBg), s.TextColor(sc.TextPrimary), s.Scale(1.05)),
				bigScreenFocusPillAttr(sc, tk),
			)
		}),
	}
	if maxW > 0 {
		attrs = append(attrs, s.MaxWidth(maxW))
	}
	return s.Of(attrs...)
}

func (w *WelcomeWindow) renderLibraryFilterPanel(
	filters libraryMediaFilters,
	genres []string,
	regions []string,
	years []int,
	hasRatings bool,
	pluginFields []libraryFacet,
	validFacets map[string]string,
	matchedCount int,
	rawCount int,
	colors func() studio.Colors,
) {
	if rawCount == 0 && filters.activeCount() == 0 {
		return
	}

	activeGenre, activeRegion := filters.genre, filters.region

	// Ensure active values remain visible even if a search narrows options.
	if activeGenre != "" && !slices.Contains(genres, activeGenre) {
		genres = append(slices.Clone(genres), activeGenre)
	}
	if activeRegion != "" && !slices.Contains(regions, activeRegion) {
		regions = append(slices.Clone(regions), activeRegion)
	}

	var visiblePluginFields []libraryFacet
	for _, f := range pluginFields {
		if !isHiddenTechnicalFacet(f) {
			visiblePluginFields = append(visiblePluginFields, f)
		}
	}

	var nativeRows []libraryFacetRowSpec
	if len(genres) > 0 && !pluginFacetsCoverGenre(visiblePluginFields) {
		opts := make([]libraryFacetOption, len(genres))
		for i, g := range genres {
			opts[i] = libraryFacetOption{value: g, label: g}
		}
		nativeRows = append(nativeRows, libraryFacetRowSpec{
			id:          "genre",
			label:       i18n.T("welcome.library.facetGenre"),
			options:     opts,
			selectedVal: activeGenre,
			onSelect:    func(v string) { w.libraryGenre.Set(v) },
		})
	}
	if len(regions) > 0 && !pluginFacetsCoverRegion(visiblePluginFields) {
		opts := make([]libraryFacetOption, len(regions))
		for i, r := range regions {
			opts[i] = libraryFacetOption{value: r, label: localizeLibraryRegion(r)}
		}
		nativeRows = append(nativeRows, libraryFacetRowSpec{
			id:          "region",
			label:       i18n.T("welcome.library.facetRegion"),
			options:     opts,
			selectedVal: activeRegion,
			onSelect:    func(v string) { w.libraryRegion.Set(v) },
		})
	}
	decadeRow, yearRow := w.libraryReleaseRows(years, filters)
	if len(decadeRow.options) > 0 && (filters.decade > 0 || !slices.ContainsFunc(visiblePluginFields, isDecadeFacet)) {
		nativeRows = append(nativeRows, decadeRow)
	}
	if len(yearRow.options) > 0 && (filters.year > 0 || !slices.ContainsFunc(visiblePluginFields, isExactYearFacet)) {
		nativeRows = append(nativeRows, yearRow)
	}

	if hasRatings || filters.rating != "" {
		nativeRows = append(nativeRows, w.libraryRatingRow(filters.rating))
	}

	var pluginRows []libraryFacetRowSpec
	for _, field := range visiblePluginFields {
		f := field
		opts := make([]libraryFacetOption, len(f.options))
		for i, opt := range f.options {
			opts[i] = libraryFacetOption{value: opt, label: opt}
		}
		pluginRows = append(pluginRows, libraryFacetRowSpec{
			id:          "plugin:" + f.key,
			label:       f.label,
			options:     opts,
			selectedVal: validFacets[f.key],
			onSelect:    func(v string) { w.setLibraryFacetValue(validFacets, f, v) },
			isPlugin:    true,
		})
	}

	activeCount := filters.activeCount() + len(validFacets)
	w.renderFacetRows(nativeRows, pluginRows, activeCount, matchedCount, rawCount, colors)
}

// The empty result button disappears as soon as the list is repopulated.
// Restore the toolbar before the grid remounts, keeping the current search.
func (w *WelcomeWindow) resetEmptyLibraryFilters() {
	if w.isBigScreenPeek() {
		w.rememberFocus(w.currentFocusScope(), "filter:toggle")
		w.tvFiltersOpen.Set(false)
	}
	w.resetLibraryFilters()
}

func (w *WelcomeWindow) closeTVFilters() bool {
	if !w.isBigScreenPeek() || w.CurrentNav() != NavAllMedia || !w.tvFiltersOpen.Peek() {
		return false
	}
	w.rememberFocus(w.currentFocusScope(), "filter:toggle")
	w.tvFiltersOpen.Set(false)
	return true
}

// Keep the row's layout and focus keys stable as the results are filtered.
func tvFilterKey(row libraryFacetRowSpec, value string) string {
	if value == "" {
		return "filter:" + row.id + ":all"
	}
	return "filter:" + row.id + ":value:" + value
}

func (w *WelcomeWindow) renderTVLibraryFilters(rows []libraryFacetRowSpec, activeCount, matchedCount, rawCount int, colors func() studio.Colors) {
	var sortRow libraryFacetRowSpec
	if idx := slices.IndexFunc(rows, func(row libraryFacetRowSpec) bool { return row.id == "sort" }); idx >= 0 {
		sortRow = rows[idx]
		rows = slices.Delete(rows, idx, idx+1)
	}
	local := len(w.catalogSources()) == 0 && w.catalogScope.Get() == ""
	if len(rows) == 0 && sortRow.id == "" && !local && activeCount == 0 {
		return
	}

	tk := w.layoutTokens()
	open := w.tvFiltersOpen.Get()
	h := headerControlHeight(tk)
	pill := s.Of(s.Height(h), s.Radius(h/2), s.Padding(0, 18), s.Gap(10), s.NoShrink(true), s.Align(s.Center),
		s.Cursor(s.CursorPointer), s.Dynamic(func() s.Attr {
			sc := colors()
			bg, hover, _ := studio.PillSurfaceColors(sc)
			return s.Of(s.Background(bg), s.TextColor(sc.TextPrimary), s.Hover(s.Background(hover)))
		}))
	textStyle := s.Of(s.FontSize(tk.Type.Control), s.FontWeight(s.Medium), s.SingleLine(true))
	ui.Row().Label("Library Filter Toolbar").Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(14), s.Padding(6, 0)).Children(func() {
		if len(rows) > 0 {
			w.tvButton("filter:toggle", func() {
				if w.closeTVFilters() {
					return
				}
				value, _, _ := strings.Cut(rows[0].selectedVal, "\x00")
				w.rememberFocus(w.currentFocusScope(), tvFilterKey(rows[0], value))
				w.tvFiltersOpen.Set(true)
			}).Label(i18n.T("welcome.library.filterLabel")).Expanded(open).Style(pill).Children(func() {
				welcomeLineIcon("sliders", 20, 1.8, studio.PrimaryIconColor)
				label := i18n.T("welcome.library.filterShort")
				if activeCount > 0 {
					label += " (" + strconv.Itoa(activeCount) + ")"
				}
				ui.Text(label).Role(ui.RoleNone).Style(textStyle)
				arrow := "chevron-down"
				if open {
					arrow = "chevron-up"
				}
				welcomeLineIcon(arrow, 18, 1.9, studio.MutedIconColor)
			})
		}
		if activeCount > 0 {
			label := i18n.T("welcome.library.resetFilter")
			w.tvButton("filter:reset", func() {
				w.rememberFocus(w.currentFocusScope(), "filter:toggle")
				w.resetLibraryFilters()
			}).Label(label).Style(pill).Children(func() {
				welcomeLineIcon("x", 18, 2, studio.MutedIconColor)
				ui.Text(label).Role(ui.RoleNone).Style(textStyle)
			})
		}
		if sortRow.id != "" {
			fallback := func() {
				opts := []tvTabOption{{id: "", label: sortRow.defaultLabel}}
				for _, opt := range sortRow.options {
					opts = append(opts, tvTabOption{id: opt.value, label: opt.label})
				}
				w.renderTVSelectPopover(sortRow.label, "list", opts, ui.NewSignal(sortRow.selectedVal).Get, sortRow.onSelect, nil, 134, colors)
			}
			if len(sortRow.options) == 0 && sortRow.surface != nil {
				sortRow.surface(fallback)
			} else {
				fallback()
			}
		} else if local {
			w.renderLibrarySort(colors)
		}
		if activeCount > 0 {
			ui.Text(i18n.Tf("welcome.library.filteredCount", map[string]any{"count": matchedCount, "total": rawCount})).
				Style(s.Grow(1), s.TextAlign(s.End), s.FontSize(tk.Type.Meta), s.FontFeatures("tnum"),
					s.Dynamic(func() s.Attr { return s.TextColor(colors().TextMuted) }))
		}
	})
	if !open || len(rows) == 0 {
		return
	}

	labelWidth := float32(92)
	counts := make(map[string]int)
	for _, row := range rows {
		labelWidth = max(labelWidth, min(180, measureFacetTextWidth(row.label, tk.Type.Meta, s.Medium, false)+4))
		for _, opt := range row.options {
			counts[opt.label]++
		}
	}
	ui.Column().Label("Library Filter Panel").Style(
		s.Width(s.Fill), s.Gap(4), s.ZIndex(1),
		ui.Animate(studio.DisclosureRevealTransition),
		s.Enter(s.Opacity(0), s.Y(-8)),
		s.Dynamic(func() s.Attr { return s.Background(colors().Canvas) }),
	).Children(func() {
		for _, row := range rows {
			ui.Row().Label("Library Filter Row "+row.id).Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(12)).Children(func() {
				ui.Text(row.label).Style(s.Width(labelWidth), s.NoShrink(true), s.SingleLine(true), s.Ellipsis("…"),
					s.FontSize(tk.Type.Meta), s.FontWeight(s.Medium), s.Dynamic(func() s.Attr { return s.TextColor(colors().TextSecondary) }))
				// Plugin surfaces may only support pointer input. Use the same bound
				// values and callbacks with TV controls wherever choices are available.
				fallback := func() { w.renderTVFilterChoices(row, counts, colors) }
				if len(row.options) == 0 && row.surface != nil {
					row.surface(fallback)
				} else {
					fallback()
				}
			})
		}
	})
}

func (w *WelcomeWindow) renderTVFilterChoices(row libraryFacetRowSpec, counts map[string]int, colors func() studio.Colors) {
	selected := strings.Split(row.selectedVal, "\x00")
	font := w.layoutTokens().Type.Control
	chip := func(value, label string) {
		key := tvFilterKey(row, value)
		checked := slices.Contains(selected, value)
		name := label
		if value == "" || counts[label] > 1 {
			name = row.label + " " + label
		}
		// Reserve the checkmark width on both sides so unselected text stays
		// centered and toggling a filter doesn't move the following choices.
		padding := float32(28)
		if checked {
			padding = 16
		}
		w.tvButton(key, func() {
			w.rememberFocus(w.currentFocusScope(), key)
			if checked && row.control != "multi-select" {
				row.onSelect("")
			} else {
				row.onSelect(value)
			}
		}).Label(name).Checked(checked).Style(libraryFacetChipStyle(colors, padding, 360, value == "", checked), s.Gap(6)).
			Children(func() {
				if checked {
					welcomeLineIcon("check", 18, 2.3, studio.PrimaryIconColor)
				}
				ui.Text(label).Role(ui.RoleNone).Style(s.FontSize(font), s.FontWeight(s.Medium), s.SingleLine(true), s.Ellipsis("…"), s.FontFeatures("tnum"))
			})
	}
	ui.Box().Scrollbars(false).Style(s.Grow(1), s.Basis(0), s.MinWidth(0), s.Overflow(s.ScrollX)).Children(func() {
		ui.Row().Style(s.Gap(12), s.Padding(7, 8), s.Align(s.Center)).Children(func() {
			chip("", firstNonEmptyStr(row.defaultLabel, i18n.T("welcome.library.filterAll")))
			for _, opt := range row.options {
				chip(opt.value, opt.label)
			}
		})
	})
}

func (w *WelcomeWindow) renderFacetRows(nativeRows, pluginRows []libraryFacetRowSpec, activeCount, matchedCount, rawCount int, colors func() studio.Colors) {
	if w.isBigScreen() {
		// Expanding the chooser must leave the result grid and its scroll position intact.
		ui.Dynamic(func() {
			w.renderTVLibraryFilters(slices.Concat(nativeRows, pluginRows), activeCount, matchedCount, rawCount, colors)
		})
		return
	}
	if len(nativeRows) == 0 && len(pluginRows) == 0 {
		return
	}

	// Uniform label rail width across all rows so every "All" chip aligns cleanly,
	// and count option labels so duplicate values across rows get disambiguated
	// accessible button labels (e.g. "Region · Western Local").
	var labelColW float32 = 46
	optLabelCounts := make(map[string]int, 32)
	for _, r := range nativeRows {
		if wEst := estimateFacetLabelWidth(r.label); wEst > labelColW {
			labelColW = wEst
		}
		for _, o := range r.options {
			optLabelCounts[o.label]++
		}
	}
	for _, r := range pluginRows {
		if wEst := estimateFacetLabelWidth(r.label); wEst > labelColW {
			labelColW = wEst
		}
		for _, o := range r.options {
			optLabelCounts[o.label]++
		}
	}

	compact := isCompactLayout()
	panelW := libraryFilterPanelWidth()
	allLabel := i18n.T("welcome.library.filterAll")
	expandText := i18n.T("welcome.library.expandRow")
	collapseText := i18n.T("welcome.library.collapseRow")
	expandedMap := w.libraryFacetExpanded.Get()
	chipFontSize := float32(14)
	chipPadX := float32(16)
	chipGap := float32(8)
	labelGap := float32(14)
	toggleFontSize := float32(13.5)
	togglePadX := float32(12)
	toggleGap := float32(5)
	toggleIconSize := float32(13.5)
	chipRowH := float32(36)
	labelFontSize := float32(14)
	if compact {
		chipFontSize = 13.5
		chipPadX = 12
		chipGap = 6
		labelGap = 10
		togglePadX = 10
	}

	rowLabelW := labelColW
	if compact && rowLabelW > 68 {
		rowLabelW = 68
	}
	chipsAvailW := max(float32(120), panelW-rowLabelW-labelGap)
	allChipW := measureFacetChipWidth(allLabel, chipFontSize, chipPadX, chipsAvailW, false)
	expandToggleW := measureFacetToggleWidth(expandText, toggleFontSize, togglePadX, toggleGap, toggleIconSize)

	renderRow := func(row libraryFacetRowSpec) {
		isExpanded := expandedMap[row.id]
		visible, canCollapse := fitFacetRowOptions(
			row.options,
			row.selectedVal,
			isExpanded,
			chipsAvailW,
			allChipW,
			expandToggleW,
			chipGap,
			func(opt libraryFacetOption) float32 {
				return measureFacetChipWidth(opt.label, chipFontSize, chipPadX, chipsAvailW, true)
			},
		)

		optMaxW := chipsAvailW
		if canCollapse && !isExpanded && len(visible) == 1 && visible[0].value == row.selectedVal {
			if singleBudget := chipsAvailW - allChipW - expandToggleW - 2*chipGap; singleBudget > 64 && singleBudget < optMaxW {
				optMaxW = singleBudget
			}
		}

		renderChips := func(opts []libraryFacetOption, showToggle, expanded bool) {
			// "All" default chip.
			allSelected := row.selectedVal == ""
			allWeight := s.Medium
			if allSelected {
				allWeight = s.Semibold
			}
			w.tvButton("filter:"+row.id+":all", func() { row.onSelect("") }).
				FocusRing(false).
				Label(row.label+" "+allLabel).
				Style(libraryFacetChipStyle(colors, chipPadX, chipsAvailW, true, allSelected), s.Width(allChipW)).
				Children(func() {
					ui.Text(allLabel).
						Role(ui.RoleNone).
						Style(
							s.FontSize(chipFontSize),
							s.SingleLine(true),
							s.Ellipsis("…"),
							s.FontWeight(allWeight),
						)
				})

			for _, opt := range opts {
				o := opt
				sel := row.selectedVal == o.value || row.control == "multi-select" && slices.Contains(strings.Split(row.selectedVal, "\x00"), o.value)
				optWeight := s.Medium
				if sel {
					optWeight = s.Semibold
				}
				btnLabel := o.label
				if optLabelCounts[o.label] > 1 {
					btnLabel = row.label + " " + o.label
				}
				w.tvButton("filter:"+row.id+":"+o.value, func() {
					if sel && row.control != "multi-select" {
						row.onSelect("")
					} else {
						row.onSelect(o.value)
					}
				}).
					FocusRing(false).
					Label(btnLabel).
					Style(libraryFacetChipStyle(colors, chipPadX, optMaxW, false, sel),
						s.Width(measureFacetChipWidth(o.label, chipFontSize, chipPadX, optMaxW, true))).
					Children(func() {
						ui.Text(o.label).
							Role(ui.RoleNone).
							Style(
								s.FontSize(chipFontSize),
								s.SingleLine(true),
								s.Ellipsis("…"),
								s.FontFeatures("tnum"),
								s.FontWeight(optWeight),
							)
					})
			}

			if showToggle {
				btnText := expandText
				iconName := "chevron-down"
				if expanded {
					btnText = collapseText
					iconName = "chevron-up"
				}
				w.tvButton("filter:"+row.id+":expand", func() {
					next := maps.Clone(w.libraryFacetExpanded.Peek())
					if next == nil {
						next = map[string]bool{}
					}
					if next[row.id] {
						delete(next, row.id)
					} else {
						next[row.id] = true
					}
					w.libraryFacetExpanded.Set(next)
				}).
					FocusRing(false).
					Label(row.label+" "+btnText).
					Style(
						s.Height(chipRowH),
						s.MinHeight(chipRowH),
						s.Padding(0, togglePadX),
						s.Radius(chipRowH/2),
						s.Align(s.Center),
						s.Justify(s.Center),
						s.Gap(toggleGap),
						s.NoShrink(true),
						s.Cursor(s.CursorPointer),
						ui.Animate(studio.RowTransition),
						s.Dynamic(func() s.Attr {
							sc := colors()
							return s.Of(
								s.Background(s.Transparent),
								s.TextColor(sc.TextMuted),
								s.Hover(s.Background(sc.HoverBg), s.TextColor(sc.TextPrimary)),
								s.Focused(s.Background(sc.HoverBg), s.TextColor(sc.TextPrimary), s.Scale(1.04)),
								bigScreenFocusPillAttr(sc, w.layoutTokens()),
							)
						}),
					).Children(func() {
					ui.Text(btnText).
						Role(ui.RoleNone).
						Style(s.FontSize(toggleFontSize), s.FontWeight(s.Medium), s.SingleLine(true))
					welcomeLineIcon(iconName, toggleIconSize, 1.9, studio.SubtleIconColor)
				})
			}
		}

		ui.Row().
			Role(ui.RoleNone).
			Label("Library Filter Row "+row.id).
			Style(
				s.Width(s.Fill),
				s.Align(s.Start),
				s.Justify(s.Start),
				s.Gap(labelGap),
			).Children(func() {
			// Left dimension label vertically centered with the first chip row.
			ui.Row().
				Role(ui.RoleNone).
				Style(
					s.Width(rowLabelW),
					s.Height(chipRowH),
					s.Align(s.Center),
					s.Justify(s.Start),
					s.NoShrink(true),
				).Children(func() {
				ui.Text(row.label).
					Role(ui.RoleNone).
					Style(
						s.Width(s.Fill),
						s.FontSize(labelFontSize),
						s.FontWeight(s.Medium),
						s.SingleLine(true),
						s.Ellipsis("…"),
						s.TextAlign(s.Start),
						s.Dynamic(func() s.Attr { return s.TextColor(colors().TextMuted) }),
					)
			})

			// Width-adaptive single-row chip strip when collapsed; wraps into multiple rows when expanded.
			ui.Row().
				Role(ui.RoleNone).
				Style(
					s.Grow(1),
					s.MinWidth(0),
					s.Wrap(true),
					s.Align(s.Center),
					s.Justify(s.Start),
					s.GapX(chipGap),
					s.GapY(8),
				).Children(func() {
				fallback := func() {
					if row.control == "select" {
						opts := []tvTabOption{{id: "", label: firstNonEmptyStr(row.defaultLabel, allLabel)}}
						for _, o := range row.options {
							opts = append(opts, tvTabOption{id: o.value, label: o.label})
						}
						w.renderTVSelectPopover(row.label, "", opts, ui.NewSignal(row.selectedVal).Get, row.onSelect, nil, 134, colors)
						return
					}
					renderChips(visible, canCollapse, isExpanded)
				}
				if row.surface != nil {
					row.surface(fallback)
				} else {
					fallback()
				}
			})
		})
	}

	rowGap := float32(12)
	if compact {
		rowGap = 10
	}
	ui.Column().
		Label("Library Filter Panel").
		Style(
			s.Width(s.Fill),
			s.Padding(2, 0, 2, 0),
			s.Gap(rowGap),
		).Children(func() {
		for _, row := range nativeRows {
			renderRow(row)
		}
		if len(pluginRows) > 0 {
			ui.Column().
				Label("Library source filters").
				Style(s.Width(s.Fill), s.Gap(rowGap)).
				Children(func() {
					for _, row := range pluginRows {
						renderRow(row)
					}
				})
		}

		// Quiet active-filter summary + 1-click Reset strip (borderless, tvOS-sized).
		if activeCount > 0 {
			ui.Row().
				Label("Library Active Filter Summary").
				Style(
					s.Width(s.Fill),
					s.Align(s.Center),
					s.Justify(s.SpaceBetween),
					s.Gap(10),
					s.Padding(4, 0, 0, 0),
				).Children(func() {
				ui.Text(i18n.Tf("welcome.library.filteredCount", map[string]any{
					"count": matchedCount,
					"total": rawCount,
				})).Style(
					s.FontWeight(s.Medium),
					s.FontFeatures("tnum"),
					s.Dynamic(func() s.Attr {
						fs := float32(13)
						if t := w.layoutTokens(); t.BigScreen {
							fs = t.Type.Meta
						}
						return s.Of(s.FontSize(fs), s.TextColor(colors().TextMuted))
					}),
				)
				resetLabel := i18n.T("welcome.library.resetFilter")
				resetH := float32(32)
				resetFS := float32(13)
				w.tvButton("filter:reset", w.resetLibraryFilters).
					FocusRing(false).
					Label(resetLabel).
					Style(
						s.Height(resetH),
						s.MinHeight(resetH),
						s.Padding(0, 14),
						s.Radius(resetH/2),
						s.Align(s.Center),
						s.Justify(s.Center),
						s.Gap(6),
						s.NoShrink(true),
						s.Cursor(s.CursorPointer),
						ui.Animate(studio.RowTransition),
						s.Dynamic(func() s.Attr {
							sc := colors()
							t := w.layoutTokens()
							if sc.Dark {
								return s.Of(
									s.Background(s.RGBA(255, 255, 255, 0.07)),
									s.TextColor(sc.TextSecondary),
									s.Hover(s.Background(s.RGBA(255, 255, 255, 0.14)), s.TextColor(sc.TextPrimary)),
									s.Focused(s.Background(s.RGBA(255, 255, 255, 0.20)), s.TextColor(sc.TextPrimary), s.Scale(1.04)),
									bigScreenFocusPillAttr(sc, t),
								)
							}
							return s.Of(
								s.Background(s.RGBA(15, 23, 42, 0.05)),
								s.TextColor(sc.TextSecondary),
								s.Hover(s.Background(s.RGBA(15, 23, 42, 0.095)), s.TextColor(sc.TextPrimary)),
								s.Focused(s.Background(s.RGBA(15, 23, 42, 0.13)), s.TextColor(sc.TextPrimary), s.Scale(1.04)),
								bigScreenFocusPillAttr(sc, t),
							)
						}),
					).Children(func() {
					welcomeLineIcon("x", 14, 1.9, studio.MutedIconColor)
					ui.Text(resetLabel).
						Role(ui.RoleNone).
						Style(s.FontSize(resetFS), s.FontWeight(s.Medium), s.SingleLine(true))
				})
			})
		}
	})
}

// Keep paging across background updates and trips to a detail view.
// Watch the query at the window level so remounting a grid won't reset it.
func (w *WelcomeWindow) watchLibraryGridLimit() {
	ui.WatchFunc(func() struct{} {
		w.libraryCategory.Get()
		w.searchQuery.Get()
		w.searchSort.Get()
		w.librarySort.Get()
		w.libraryMediaFilters()
		w.libraryFacets.Get()
		w.catalogScope.Get()
		w.catalogOrder.Get()
		return struct{}{}
	}, func(_, _ struct{}) {
		if w.libraryGridLimit.Peek() > libraryGridPageSize {
			w.libraryGridLimit.Set(libraryGridPageSize)
			w.scrollFor(NavAllMedia).ScrollTo(0, 0)
		}
	}, nil)
}

func (w *WelcomeWindow) renderLibraryGridView(viewCtx context.Context, colors func() studio.Colors) {
	// Retire queued artwork on navigation, while keeping in-flight decodes
	// shared across progress updates to the same view.
	viewCtx, cancel := context.WithCancel(viewCtx)
	ui.OnCleanup(cancel)
	ui.OnCleanup(w.catalogWall.suspend)
	w.watchCatalogScope()
	scroll := w.scrollFor(NavAllMedia)
	var maxSectionCards int
	var lastExpandedMaxY float32
	ui.Watch(func() libraryAutoloadEdge {
		maxY := scroll.MaxY()
		if maxY <= 0 {
			return libraryAutoloadEdge{}
		}
		y := scroll.Y()
		if y <= 0 || y < maxY-libraryGridAutoloadThreshold {
			return libraryAutoloadEdge{}
		}
		return libraryAutoloadEdge{near: true, maxY: maxY}
	}, func(edge, _ libraryAutoloadEdge) {
		if !edge.near {
			lastExpandedMaxY = 0
			return
		}
		if edge.maxY == lastExpandedMaxY {
			return
		}
		cur := w.libraryGridLimit.Peek()
		if cur >= maxSectionCards {
			w.loadMoreCatalog()
			return
		}
		lastExpandedMaxY = edge.maxY
		w.libraryGridLimit.Set(cur + libraryGridPageSize)
	})
	ui.Watch(w.libraryCategory.Get, func(next, prev LibraryCategory) {
		if prev != "" && next != prev {
			scroll.ScrollTo(0, 0)
			w.libraryFacets.Set(nil)
			w.libraryFacetExpanded.Set(nil)
		}
	})
	ui.Watch(w.searchQuery.Get, func(next, prev string) {
		if strings.TrimSpace(next) != strings.TrimSpace(prev) {
			scroll.ScrollTo(0, 0)
		}
	})

	ui.Column().Style(
		s.Grow(1),
		s.MinHeight(0),
		s.Width(s.Fill),
	).Children(func() {
		contentGap := s.Dynamic(func() s.Attr {
			if isCompactLayout() {
				return s.Gap(18)
			}
			return s.Gap(28)
		})
		wall := ui.ScrollView().
			TrackScroll(scroll).
			Label("Library Poster Wall "+NavAllMedia).
			Style(
				s.Grow(1),
				s.MinHeight(0),
				s.Width(s.Fill),
				s.Dynamic(func() s.Attr {
					padL := effectivePagePadLeft()
					padR := effectivePagePadRight()
					bottom := w.pageBottomPadding()
					if isCompactLayout() {
						return s.Padding(2, padR, bottom, padL)
					}
					return s.Padding(6, padR, bottom, padL)
				}),
			)
		studio.AttachTabSwipe(wall, studio.TabSwipeOptions{
			Enabled: func() bool {
				return (platform.IsMobile() || isCompactLayoutPeek()) && strings.TrimSpace(w.searchQuery.Peek()) == ""
			},
			CanStep: func(delta int) bool {
				opts := w.libraryTabs().options
				if len(opts) <= 1 {
					return false
				}
				cur := string(w.libraryCategory.Peek())
				idx := slices.IndexFunc(opts, func(o tvTabOption) bool { return o.id == cur })
				if idx < 0 {
					idx = 0
				}
				next := idx + delta
				return next >= 0 && next < len(opts)
			},
			OnStep: func(delta int) {
				opts := w.libraryTabs().options
				if len(opts) <= 1 {
					return
				}
				cur := string(w.libraryCategory.Peek())
				idx := slices.IndexFunc(opts, func(o tvTabOption) bool { return o.id == cur })
				if idx < 0 {
					idx = 0
				}
				next := max(0, min(len(opts)-1, idx+delta))
				if next != idx {
					w.selectLibraryTab(opts[next].id)
				}
			},
		})
		wall.Children(emptystate.Viewport(contentGap, func() {
			w.renderTMDBSetupHintSlot("Library TMDB Setup Hint", func() bool {
				if strings.TrimSpace(w.searchQuery.Get()) != "" {
					return false
				}
				cat := w.libraryCategory.Get()
				return cat == CategoryAll || cat == CategoryMovies || cat == CategorySeries
			}, colors)

			lastLibCat := LibraryCategory("")
			ui.Dynamic(func() {
				maxSectionCards = 0
				rev := w.dataRev.Get()
				pRev := w.pluginRev.Get()
				cat := w.libraryCategory.Get()
				animateCat := w.isBigScreenPeek() && lastLibCat != "" && lastLibCat != cat
				lastLibCat = cat
				q := strings.TrimSpace(w.searchQuery.Get())
				renderBody := func() {
					if src := w.catalogSources(); len(src) != 0 || w.catalogScope.Get() != "" {
						maxSectionCards = w.renderCatalogGrid(viewCtx, rev, pRev, src, cat, q, colors)
						return
					}
					w.catalogWall.reset()

					if q != "" {
						maxSectionCards = w.renderLibrarySearchResults(viewCtx, rev, pRev, cat, q, colors)
						return
					}

					w.libCache.mu.Lock()
					entry := w.cachedCategoryEntryLocked(rev, cat)
					fields := entry.facets
					genres := entry.genres
					regions := entry.regions
					years := entry.years
					hasRatings := entry.hasRatings
					w.libCache.mu.Unlock()

					selected := w.validLibraryFacets(fields)
					filters := w.libraryMediaFilters()
					rawCount, items := w.cachedLibraryGridMediaFacets(rev, cat, filters, w.librarySort.Get())
					items = filterPluginCards(items, selected)
					w.bindAgentLibrary(items, filters, w.librarySort.Peek(), selected, SearchResults{})

					w.renderLibraryFilterPanel(filters, genres, regions, years, hasRatings, fields, selected, len(items), rawCount, colors)

					if len(items) == 0 {
						filteredEmpty := rawCount > 0 && (filters.activeCount() > 0 || len(selected) != 0)
						cfg := emptystate.Config{
							Label:        "Library Empty Card",
							FillHeight:   true,
							Illustration: emptystate.MediaIllustration(),
							Colors:       studio.EmptyStatePalette(colors),
						}
						if filteredEmpty {
							cfg.Illustration = emptystate.SearchIllustration()
							cfg.Title = i18n.T("welcome.library.filteredEmptyTitle")
							cfg.Description = i18n.T("welcome.library.filteredEmptyHint")
							if w.isBigScreen() {
								cfg.Actions = []emptystate.Action{{Label: i18n.T("welcome.library.resetFilter"), Primary: true, OnClick: w.resetEmptyLibraryFilters}}
							}
						} else {
							cfg.Title = i18n.T("welcome.library.emptyTitle")
							cfg.Description = i18n.T("welcome.library.emptyHint")
							cfg.Actions = []emptystate.Action{
								{Label: i18n.T("welcome.action.addSource"), Primary: true, OnClick: w.showSourceChoices},
							}
						}
						w.renderEmptyState(cfg)
						return
					}

					maxSectionCards = w.renderLibraryMediaSections(viewCtx, rev, cat, items, "library", "Poster Wall Grid", "Video Wall Grid", false, colors)
				}
				if !animateCat {
					renderBody()
					return
				}
				ui.Column().Role(ui.RoleNone).Style(
					s.Width(s.Fill),
					contentGap,
					ui.Animate(studio.BigScreenPageTransition),
					s.Enter(s.Opacity(0), s.Y(8)),
				).Children(renderBody)
			})
		}))
	})
}

func (w *WelcomeWindow) renderLibrarySearchResults(
	viewCtx context.Context,
	rev, pluginRev uint64,
	cat LibraryCategory,
	query string,
	colors func() studio.Colors,
) int {
	res := w.searchLocal(rev, query, cat == CategoryAll)
	loading := false
	if cat == CategoryAll && w.catalogScope.Get() != indexScope {
		loading = w.searchPlugins(rev, pluginRev, query, &res)
	}
	catMatches := filterSearchMediaByCategory(res.Media, cat)
	fields := libraryFacets(catMatches)
	selected := w.validLibraryFacets(fields)

	filters := w.libraryMediaFilters()
	items := filterFacetsAndSortMedia(catMatches, filters, w.searchSort.Get())
	items = filterPluginCards(items, selected)

	w.renderLibraryFilterPanel(
		filters,
		collectTopGenres(catMatches, 0),
		collectTopRegions(catMatches),
		collectDistinctYears(catMatches),
		hasLibraryRatings(catMatches),
		fields,
		selected,
		len(items),
		len(catMatches),
		colors,
	)

	mediaFilterActive := filters.activeCount() > 0 || len(selected) != 0
	var (
		matchedRecents []model.HistoryEntry
		matchedFiles   []BrowserEntry
		matchedPlugins []PluginSearchGroup
	)
	if cat == CategoryAll {
		matchedRecents = res.Recents
		matchedFiles = res.Files
		matchedPlugins = res.PluginGroups
	}

	w.bindAgentLibrary(items, filters, w.searchSort.Peek(), selected, SearchResults{Recents: matchedRecents, Files: matchedFiles, PluginGroups: matchedPlugins})
	total := len(items) + len(matchedRecents) + len(matchedFiles) + pluginSearchItemCount(matchedPlugins)
	if total == 0 {
		if loading {
			ui.Text(i18n.T("player.loading")).Label("Welcome Search Loading").Style(
				s.FontSize(13), s.Padding(20), s.TextAlign(s.Center),
				s.Dynamic(func() s.Attr { return s.TextColor(colors().TextSecondary) }),
			)
			return 0
		}
		filteredEmpty := len(catMatches) > 0 && mediaFilterActive
		hasOtherResults := cat != CategoryAll && res.Total() > 0
		cfg := emptystate.Config{
			Label:        "Welcome Search Empty Card",
			FillHeight:   true,
			Illustration: emptystate.SearchIllustration(),
			Title:        i18n.T("welcome.search.emptyTitle"),
			Description:  i18n.T("welcome.search.emptyHint"),
			Colors:       studio.EmptyStatePalette(colors),
		}
		if filteredEmpty {
			cfg.Title = i18n.T("welcome.library.filteredEmptyTitle")
			cfg.Description = i18n.T("welcome.library.filteredEmptyHint")
			cfg.Actions = append(cfg.Actions, emptystate.Action{Label: i18n.T("welcome.library.resetFilter"), OnClick: w.resetEmptyLibraryFilters})
		}
		if hasOtherResults {
			cfg.Actions = append(cfg.Actions, emptystate.Action{Label: i18n.T("welcome.search.searchAllMedia"), Primary: true, OnClick: func() {
				w.libraryCategory.Set(CategoryAll)
				w.libraryFacets.Set(nil)
			}})
		}
		cfg.Actions = append(cfg.Actions, emptystate.Action{Label: i18n.T("welcome.clearSearch"), OnClick: func() {
			w.searchQuery.Set("")
			w.requestLibrarySearchFocus()
		}})
		w.renderEmptyState(cfg)
		return 0
	}

	ui.Box().Style(s.Width(s.Fill)).Children(func() {
		ui.Text(i18n.Tf("welcome.search.totalCount", map[string]any{"count": total})).
			Label("Welcome Search Results Count").
			Style(
				s.FontWeight(s.Medium),
				s.FontFeatures("tnum"),
				s.TextAlign(s.Start),
				s.Dynamic(func() s.Attr {
					fs := float32(12)
					if tk := w.layoutTokens(); tk.BigScreen {
						fs = tk.Type.Meta
					}
					return s.Of(s.FontSize(fs), s.TextColor(colors().TextSecondary))
				}),
			)
	})

	maxSectionCards := 0
	if len(items) > 0 {
		wrapMediaGroup := cat == CategoryAll
		maxSectionCards = w.renderLibraryMediaSections(viewCtx, rev, cat, items, "search", "Search Media Grid", "Search Video Grid", wrapMediaGroup, colors)
	} else if len(catMatches) > 0 && mediaFilterActive {
		studio.StudioCard("Library Search Filtered Notice", colors, s.Of(s.Padding(16, 18), s.Direction(s.Horizontal), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(12)), func() {
			ui.Row().Style(s.Grow(1), s.MinWidth(0), s.Align(s.Center), s.Gap(10)).Children(func() {
				welcomeLineIcon("sliders", 16, 1.75, studio.SubtleIconColor)
				ui.Text(i18n.T("welcome.library.filteredEmptyTitle")).Style(
					s.Grow(1),
					s.MinWidth(0),
					s.FontSize(12.5),
					s.FontWeight(s.Medium),
					s.TextAlign(s.Start),
					s.Dynamic(func() s.Attr { return s.TextColor(colors().TextSecondary) }),
				)
			})
			ui.ButtonBase().
				FocusRing(false).
				Label(i18n.T("welcome.library.resetFilter")).
				OnClick(w.resetLibraryFilters).
				Style(studio.SecondaryBtnStyle(colors), s.NoShrink(true), s.Align(s.Center), s.Justify(s.Center)).
				Children(func() {
					ui.Text(i18n.T("welcome.library.resetFilter")).Style(s.FontSize(12), s.FontWeight(s.Medium))
				})
		})
	}

	w.renderSearchSupplementalGroups(matchedRecents, matchedFiles, matchedPlugins, colors)
	return maxSectionCards
}

func (w *WelcomeWindow) renderLibraryMediaSections(
	viewCtx context.Context,
	rev uint64,
	cat LibraryCategory,
	items []MediaCard,
	cardScope, posterGridLabel, videoGridLabel string,
	wrapInMediaGroup bool,
	colors func() studio.Colors,
) int {
	// Group references into the cached result. Only visible cards need to
	// be copied into the UI, even for a catalog split across many sections.
	var posters, videos []*MediaCard
	live := make(map[string][]*MediaCard)
	for i := range items {
		card := &items[i]
		if (cat == CategoryAll || cat == CategoryFavorites) && hasLiveCategory(card) && !strings.HasPrefix(card.ID, "catalog:") {
			// A channel may appear in several tabs, but only once on the combined wall.
			p := card.PluginLibrary
			id := pluginCategoryPrefix + p.Provider + "/" + p.Categories[0].ID
			live[id] = append(live[id], card)
		} else if card.Kind == MediaVideo {
			videos = append(videos, card)
		} else {
			posters = append(posters, card)
		}
	}

	// Keep the outer grid Box stable and incrementally append cards with
	// keyed ui.For as libraryGridLimit grows on scroll, avoiding full-grid
	// teardown and poster flicker.
	renderVisibleCards := func(cards []*MediaCard, renderCard func(*MediaCard)) {
		if len(cards) <= libraryGridPageSize {
			for _, card := range cards {
				renderCard(card)
			}
			return
		}
		ui.For(
			func() []libraryGridItem {
				n := min(len(cards), w.libraryGridLimit.Get())
				out := make([]libraryGridItem, n)
				for i := range n {
					out[i] = libraryGridItem{idx: i, card: cards[i]}
				}
				return out
			},
			func(it libraryGridItem) libraryGridKey {
				return libraryGridKey{id: it.card.ID, idx: it.idx}
			},
			func(it libraryGridItem) {
				renderCard(it.card)
			},
		)
	}

	renderPosterGrid := func(cards []*MediaCard) {
		ui.Box().
			Label(posterGridLabel).
			Style(
				s.Width(s.Fill),
				s.Align(s.Start),
				s.Dynamic(func() s.Attr {
					tk := w.layoutTokens()
					return posterGridColumnsStyle(tk.BigScreen, tk, posterWallMinWidth)
				}),
			).Children(func() {
			renderVisibleCards(cards, func(card *MediaCard) {
				w.posterCard(viewCtx, cardScope, *card, colors)
			})
		})
	}

	renderVideoGrid := func(cards []*MediaCard) {
		ui.Box().
			Label(videoGridLabel).
			Style(
				s.Width(s.Fill),
				s.Align(s.Start),
				s.Dynamic(func() s.Attr {
					if isCompactLayout() {
						return s.Of(
							s.Columns(s.RepeatAutoFill(s.Fr(1).Min(260))),
							s.GapX(14),
							s.GapY(18),
						)
					}
					if tk := w.layoutTokens(); tk.BigScreen {
						return s.Of(
							s.Columns(s.RepeatAutoFill(s.Fr(1).Min(tk.Card.VideoWidth))),
							s.GapX(tk.Space.GridGap),
							s.GapY(tk.Space.GridGap+6),
						)
					}
					return s.Of(
						s.Columns(s.RepeatAutoFill(s.Fr(1).Min(videoWallMinWidth))),
						s.GapX(18),
						s.GapY(24),
					)
				}),
			).Children(func() {
			renderVisibleCards(cards, func(card *MediaCard) {
				w.videoWideCard(viewCtx, *card, colors)
			})
		})
	}

	maxSectionCards := 0
	renderBody := func() {
		switch {
		case len(live) == 0 && len(posters) == 0:
			maxSectionCards = len(videos)
			renderVideoGrid(videos)
		case len(live) == 0 && len(videos) == 0:
			maxSectionCards = len(posters)
			renderPosterGrid(posters)
		default:
			ui.Column().Style(s.Width(s.Fill), s.Gap(32)).Children(func() {
				section := func(label string, cards []*MediaCard, render func([]*MediaCard)) {
					if len(cards) == 0 {
						return
					}
					maxSectionCards = max(maxSectionCards, len(cards))
					ui.Column().Style(s.Width(s.Fill), s.Gap(14)).Children(func() {
						w.sectionHeader(label, len(cards), "", nil, colors)
						render(cards)
					})
				}
				section(i18n.T("welcome.library.moviesAndTV"), posters, renderPosterGrid)
				section(i18n.T("welcome.nav.videos"), videos, renderVideoGrid)
				if len(live) != 0 {
					all := w.cachedCategoryMedia(rev, CategoryAll)
					for _, tab := range pluginCategoryTabs(all, nativeLibraryTabs()) {
						section(tab.label, live[tab.id], renderVideoGrid)
					}
				}
			})
		}
	}

	if wrapInMediaGroup {
		ui.Column().Style(s.Width(s.Fill), s.Gap(10)).Children(func() {
			w.sectionHeader(i18n.T("welcome.search.groupMedia"), len(items), "", nil, colors)
			renderBody()
		})
		return maxSectionCards
	}
	renderBody()
	return maxSectionCards
}
