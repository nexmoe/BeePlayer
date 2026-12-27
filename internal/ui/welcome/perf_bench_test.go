package welcome

import (
	"context"
	"fmt"
	"image/color"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func makeBenchmarkCards(n int) []MediaCard {
	base := time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC)
	genrePool := [][]string{
		{"Action", "Sci-Fi", "Adventure"},
		{"Drama", "Thriller"},
		{"Comedy", "Romance"},
		{"Animation", "Fantasy", "Family"},
		{"Documentary", "History"},
		{"Crime", "Mystery", "Drama"},
		{"Horror", "Sci-Fi"},
		{" Sci-Fi ", "Action", "IMAX"},
	}
	tagPool := [][]string{
		{"4K", "Dolby Vision", "Atmos"},
		{"1080p", "HDR10"},
		{"2160p", "SDR"},
		{"1080p"},
		{"DV", "Remux"},
	}
	prefixes := []string{
		"The ", "A ", "Project ", "Chronicles of ", "Return to ", "Midnight ",
		"Neon ", "Solar ", "Quantum ", "Echoes of ", "星际 ", "Blade ",
	}
	cards := make([]MediaCard, n)
	for i := 0; i < n; i++ {
		kind := MediaMovie
		if i%3 == 1 {
			kind = MediaSeries
		} else if i%5 == 4 {
			kind = MediaVideo
		}
		cards[i] = MediaCard{
			ID:             fmt.Sprintf("media-%04d", i),
			Kind:           kind,
			Title:          fmt.Sprintf("%sCinema Entry %04d", prefixes[i%len(prefixes)], (i*73)%n),
			Genres:         genrePool[i%len(genrePool)],
			Year:           1980 + (i % 46),
			Rating:         5.0 + float64(i%50)*0.1,
			AddedAt:        base.Add(time.Duration(i%500) * time.Hour),
			Unwatched:      i%2 == 0,
			UnwatchedCount: i % 4,
			IsOffline:      i%3 == 0,
			Favorite:       i%7 == 0,
			Tags:           tagPool[i%len(tagPool)],
			PosterKey:      fmt.Sprintf("poster-%04d", i),
			BackdropKey:    fmt.Sprintf("backdrop-%04d", i),
		}
	}
	return cards
}

type countingLibrary struct {
	*stubLibrary
	listCalls     atomic.Int64
	recentCalls   atomic.Int64
	continueCalls atomic.Int64
}

func (l *countingLibrary) ListMedia(kind MediaKind, favoritesOnly bool) []MediaCard {
	l.listCalls.Add(1)
	return l.stubLibrary.ListMedia(kind, favoritesOnly)
}

func (l *countingLibrary) RecentlyAdded(limit int) []MediaCard {
	l.recentCalls.Add(1)
	return l.stubLibrary.RecentlyAdded(limit)
}

func (l *countingLibrary) ContinueWatching() []ContinueItem {
	l.continueCalls.Add(1)
	return l.stubLibrary.ContinueWatching()
}

func BenchmarkFilterAndSortMedia2000(b *testing.B) {
	cards := makeBenchmarkCards(2000)
	sorts := []struct {
		name   string
		sortBy LibrarySort
	}{
		{"Title", SortTitle},
		{"Year", SortYear},
		{"Rating", SortRating},
		{"RecentlyAdded", SortRecentlyAdded},
	}
	for _, tc := range sorts {
		b.Run(tc.name, func(b *testing.B) {
			b.ReportAllocs()
			b.ResetTimer()
			var sink []MediaCard
			for i := 0; i < b.N; i++ {
				sink = filterAndSortMedia(cards, FilterAll, tc.sortBy)
			}
			if len(sink) != len(cards) {
				b.Fatalf("got %d cards, want %d", len(sink), len(cards))
			}
		})
	}
}

func BenchmarkCollectTopGenres2000(b *testing.B) {
	cards := makeBenchmarkCards(2000)
	b.ReportAllocs()
	b.ResetTimer()
	var sink []string
	for i := 0; i < b.N; i++ {
		sink = collectTopGenres(cards, 10)
	}
	if len(sink) == 0 {
		b.Fatal("expected non-empty genres")
	}
}

func BenchmarkFilterByGenre2000(b *testing.B) {
	cards := makeBenchmarkCards(2000)
	b.ReportAllocs()
	b.ResetTimer()
	var sink []MediaCard
	for i := 0; i < b.N; i++ {
		sink = filterByGenre(cards, "Sci-Fi")
	}
	if len(sink) == 0 {
		b.Fatal("expected non-empty Sci-Fi results")
	}
}

func BenchmarkWelcomeLibraryMemoizedQuery(b *testing.B) {
	lib := &countingLibrary{
		stubLibrary: &stubLibrary{cards: makeBenchmarkCards(2000)},
	}
	w := New(WelcomeDeps{Library: lib})
	rev := w.dataRev.Peek()

	// Warm the memoization cache for the active revision.
	_ = w.cachedCategoryTopGenres(rev, CategoryAll, 10)
	_, _ = w.cachedLibraryGridMedia(rev, CategoryAll, "Sci-Fi", FilterAll, SortTitle)

	b.ReportAllocs()
	b.ResetTimer()
	var sinkGenres []string
	var sinkItems []MediaCard
	for i := 0; i < b.N; i++ {
		sinkGenres = w.cachedCategoryTopGenres(rev, CategoryAll, 10)
		_, sinkItems = w.cachedLibraryGridMedia(rev, CategoryAll, "Sci-Fi", FilterAll, SortTitle)
	}
	if len(sinkGenres) == 0 || len(sinkItems) == 0 {
		b.Fatalf("unexpected empty memoized results: genres=%d items=%d", len(sinkGenres), len(sinkItems))
	}
	if got := lib.listCalls.Load(); got != 1 {
		b.Fatalf("expected exactly 1 ListMedia call across memoized queries, got %d", got)
	}
}

func TestWelcomeLibraryMemoizationAndInvalidation(t *testing.T) {
	cards := makeBenchmarkCards(120)
	lib := &countingLibrary{
		stubLibrary: &stubLibrary{cards: cards},
	}
	w := New(WelcomeDeps{Library: lib})
	rev := w.dataRev.Peek()

	// Header topGenres + grid body query share a single ListMedia call.
	genres1 := w.cachedCategoryTopGenres(rev, CategoryAll, 10)
	rawCount1, items1 := w.cachedLibraryGridMedia(rev, CategoryAll, "", FilterAll, SortTitle)
	if len(genres1) == 0 || rawCount1 != len(cards) || len(items1) != len(cards) {
		t.Fatalf("unexpected initial query results: genres=%d raw=%d items=%d", len(genres1), rawCount1, len(items1))
	}
	if got := lib.listCalls.Load(); got != 1 {
		t.Fatalf("expected 1 ListMedia call for shared header+grid category, got %d", got)
	}

	// Changing filter/sort/genre reuses cached raw slice without re-calling ListMedia.
	_, filtered4K := w.cachedLibraryGridMedia(rev, CategoryAll, "Sci-Fi", Filter4K, SortYear)
	_, filtered4KAgain := w.cachedLibraryGridMedia(rev, CategoryAll, "Sci-Fi", Filter4K, SortYear)
	if !slices.EqualFunc(filtered4K, filtered4KAgain, func(a, b MediaCard) bool { return a.ID == b.ID }) {
		t.Fatal("memoized filtered result mismatch")
	}
	if got := lib.listCalls.Load(); got != 1 {
		t.Fatalf("expected still 1 ListMedia call across filter/sort/genre changes, got %d", got)
	}

	// Verify sort correctness against reference lowercased title order.
	for i := 1; i < len(items1); i++ {
		if strings.Compare(strings.ToLower(items1[i-1].Title), strings.ToLower(items1[i].Title)) > 0 {
			t.Fatalf("SortTitle out of order at %d: %q > %q", i, items1[i-1].Title, items1[i].Title)
		}
	}

	// Bumping dataRev (via Refresh) invalidates the cache.
	w.Refresh()
	rev2 := w.dataRev.Peek()
	if rev2 == rev {
		t.Fatalf("expected dataRev to advance after Refresh")
	}
	_ = w.cachedCategoryTopGenres(rev2, CategoryAll, 10)
	if got := lib.listCalls.Load(); got != 2 {
		t.Fatalf("expected 2nd ListMedia call after dataRev bump, got %d", got)
	}

	// Swapping deps.Library at same rev also invalidates the cache.
	lib2 := &countingLibrary{
		stubLibrary: &stubLibrary{cards: cards[:10]},
	}
	w.deps.Library = lib2
	rawCount2, _ := w.cachedLibraryGridMedia(rev2, CategoryAll, "", FilterAll, SortTitle)
	if rawCount2 != 10 || lib2.listCalls.Load() != 1 {
		t.Fatalf("expected cache invalidation on deps.Library swap: rawCount=%d calls=%d", rawCount2, lib2.listCalls.Load())
	}
}

func TestWelcomeBitmapLRUCacheAndInFlightDedup(t *testing.T) {
	var artLoads atomic.Int32
	var heroLoads atomic.Int32
	release := make(chan struct{})

	makeTestBmp := func() *ui.Bitmap {
		return makeGradientArtwork(8, 8, color.RGBA{R: 20, G: 40, B: 80, A: 255}, color.RGBA{R: 80, G: 40, B: 20, A: 255})
	}

	w := New(WelcomeDeps{
		ArtworkLoader: func(ctx context.Context, key string) (*ui.Bitmap, bool) {
			artLoads.Add(1)
			select {
			case <-release:
			case <-ctx.Done():
				return nil, false
			}
			return makeTestBmp(), true
		},
		HeroArtworkLoader: func(ctx context.Context, key string) (*ui.Bitmap, bool) {
			heroLoads.Add(1)
			select {
			case <-release:
			case <-ctx.Done():
				return nil, false
			}
			return makeTestBmp(), true
		},
	})
	w.thumbMu.Lock()
	w.posterCap = 3
	w.thumbMu.Unlock()

	// 1. In-flight deduplication for (key, hero): 8 concurrent callers -> 1 decode each.
	const callers = 8
	var wg sync.WaitGroup
	var artGot, heroGot atomic.Int32
	ctx := context.Background()
	for i := 0; i < callers; i++ {
		wg.Add(2)
		w.requestArtwork(ctx, "movie-1", func(bmp *ui.Bitmap) {
			if bmp != nil {
				artGot.Add(1)
			}
			wg.Done()
		})
		w.requestHeroArtwork(ctx, "movie-1", func(bmp *ui.Bitmap) {
			if bmp != nil {
				heroGot.Add(1)
			}
			wg.Done()
		})
	}
	close(release)
	wg.Wait()

	if artLoads.Load() != 1 || heroLoads.Load() != 1 {
		t.Fatalf("expected 1 art load and 1 hero load, got art=%d hero=%d", artLoads.Load(), heroLoads.Load())
	}
	if artGot.Load() != callers || heroGot.Load() != callers {
		t.Fatalf("expected all %d waiters notified, got art=%d hero=%d", callers, artGot.Load(), heroGot.Load())
	}

	// 2. Bounded LRU eviction: cap=3, currently has "art:movie-1" and "hero:movie-1".
	// Add "art:k3" (now full: [art:k3, hero:movie-1, art:movie-1]).
	// Touch "art:movie-1" via peekPoster -> moves it to MRU ([art:movie-1, art:k3, hero:movie-1]).
	// Add "art:k4" -> MUST evict LRU "hero:movie-1" and KEEP "art:movie-1" & "art:k3"!
	w.thumbMu.Lock()
	w.putPosterLocked("art:k3", makeTestBmp())
	w.thumbMu.Unlock()

	if bmp, ok := w.peekPoster("art:movie-1"); !ok || bmp == nil {
		t.Fatal("expected art:movie-1 cache hit")
	}

	w.thumbMu.Lock()
	w.putPosterLocked("art:k4", makeTestBmp())
	cacheLen := len(w.posters)
	w.thumbMu.Unlock()

	if cacheLen != 3 {
		t.Fatalf("expected bounded cache size 3, got %d", cacheLen)
	}
	if _, ok := w.peekPoster("hero:movie-1"); ok {
		t.Fatal("expected LRU entry hero:movie-1 to be evicted")
	}
	if bmp, ok := w.peekPoster("art:movie-1"); !ok || bmp == nil {
		t.Fatal("expected recently touched art:movie-1 to remain in LRU cache")
	}
	if bmp, ok := w.peekPoster("art:k3"); !ok || bmp == nil {
		t.Fatal("expected art:k3 to remain in LRU cache")
	}
	if bmp, ok := w.peekPoster("art:k4"); !ok || bmp == nil {
		t.Fatal("expected newly inserted art:k4 to remain in LRU cache")
	}

	// 3. Surviving waiter resilience: cancelling first waiter's context does not starve second waiter.
	firstStarted := make(chan struct{}, 1)
	var loads2 atomic.Int32
	w2 := New(WelcomeDeps{
		ArtworkLoader: func(ctx context.Context, key string) (*ui.Bitmap, bool) {
			n := loads2.Add(1)
			if n == 1 {
				firstStarted <- struct{}{}
				<-ctx.Done()
				return nil, false
			}
			return makeTestBmp(), true
		},
	})
	ctxA, cancelA := context.WithCancel(context.Background())
	ctxB := context.Background()
	gotB := make(chan *ui.Bitmap, 1)

	w2.requestArtwork(ctxA, "shared-key", func(*ui.Bitmap) {})
	<-firstStarted
	w2.requestArtwork(ctxB, "shared-key", func(bmp *ui.Bitmap) {
		gotB <- bmp
	})
	cancelA()

	select {
	case bmp := <-gotB:
		if bmp == nil {
			t.Fatal("expected non-nil bitmap for surviving waiter")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for surviving waiter after first waiter cancelled")
	}
}
