package welcome

import (
	"context"
	"fmt"
	"image"
	"math"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/pluginui"
	"github.com/nexmoe/BeePlayer/internal/ui/studio"
)

func TestPosterFailureSurvivesBitmapEviction(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := New(WelcomeDeps{})
		defer w.Close()
		w.posterCap = 1
		w.putPosterLocked("hero:offline", nil)
		w.putPosterLocked("art:another", ui.NewBitmap(image.NewRGBA(image.Rect(0, 0, 8, 8))))
		w.PrunePosterCache()
		if bmp, settled := w.peekPoster("hero:offline"); bmp != nil || !settled {
			t.Fatal("evicting decoded artwork made a failed request eligible immediately")
		}
		time.Sleep(31 * time.Second)
		if _, settled := w.peekPoster("hero:offline"); settled {
			t.Fatal("the failed request remained blocked after its retry interval")
		}
	})
}

func TestMobileDecodedPosterCacheUsesPixelBudget(t *testing.T) {
	w := New(WelcomeDeps{})
	defer w.Close()
	w.goos = "ios"
	large := ui.NewCanvas(3072, 3072).Bitmap()
	w.putPosterLocked("hero:first", large)
	w.putPosterLocked("hero:second", ui.NewCanvas(3072, 3072).Bitmap())
	if _, ok := w.peekPoster("hero:first"); ok {
		t.Fatal("two 36 MiB images exceeded the mobile cache budget")
	}
	if _, ok := w.peekPoster("hero:second"); !ok {
		t.Fatal("the most recent image should fit by itself")
	}
	w.putPosterLocked("hero:second", ui.NewCanvas(2048, 2048).Bitmap())
	w.putPosterLocked("hero:third", large)
	if _, ok := w.peekPoster("hero:second"); !ok {
		t.Fatal("replacing a large bitmap with a smaller one did not reclaim its byte budget")
	}
}

// Count the provider boundary because every call used to decode the entire
// media_files table on the UI thread, even with an empty plugin registry.
type hangSources struct {
	stubSources
	reads atomic.Int32
}

func (s *hangSources) ListSources() []SourceItem {
	s.reads.Add(1)
	return s.stubSources.ListSources()
}

func hangLibrary(n int, kind MediaKind) (*WelcomeWindow, *stubLibrary, *hangSources) {
	lib := &stubLibrary{cards: make([]MediaCard, n)}
	for i := range lib.cards {
		title := fmt.Sprintf("Video %04d", i+1)
		lib.cards[i] = MediaCard{ID: title, Title: title, Kind: kind, SourceID: "catalog"}
	}
	src := &hangSources{}
	src.sources = []SourceItem{{ID: "catalog", Name: "Catalog", Status: SourceOnline, ItemCount: n}}
	w := New(WelcomeDeps{Library: lib, Sources: src, PluginSlots: pluginui.NewSlotRegistry()})
	w.SelectNav(NavAllMedia)
	return w, lib, src
}

// user opens a 1,600-video plugin library and scrolls down for automatic infinite loading.
func TestHangRegressionLibrary(t *testing.T) {
	// Given an open Library while a plugin catalog is still loading.
	w, lib, src := hangLibrary(1600, MediaVideo)
	cards := lib.cards
	lib.cards = nil
	tt := ui.NewTester(w.View(), 1080, 720)
	t.Cleanup(tt.Close)
	// When the catalog arrives, include provider notification, layout and
	// paint. The separate SQLite benchmark also measures cold window creation.
	lib.cards = cards
	start := time.Now()
	lib.notify()
	tt.Frame()
	elapsed := time.Since(start)
	// Then only the first page is mounted. Allow one read each for the
	// empty and populated library, regardless of the number of cards.
	t.Logf("catalog render %v, ListSources calls %d", elapsed, src.reads.Load())
	if got := src.reads.Load(); got > 2 {
		t.Errorf("ListSources called %d times, want at most 2", got)
	}
	if elapsed >= 100*time.Millisecond {
		t.Errorf("catalog render took %v, want under 100ms", elapsed)
	}
	if _, ok := tt.Find("Load More"); ok {
		t.Fatal("unexpected manual Load More button in library grid")
	}
	checkPage := func(last int) {
		t.Helper()
		for _, n := range []int{1, last, last + 1} {
			title := fmt.Sprintf("Video %04d", n)
			if _, ok := tt.Find(title); ok != (n <= last) {
				t.Fatalf("%s mounted = %t, want page ending at %d", title, ok, last)
			}
		}
	}
	page := libraryGridPageSize
	checkPage(page)

	// Scrolling near the bottom automatically appends the next batch without
	// clicking any button and without remaking the outer grid.
	scroll := w.scrollFor(NavAllMedia)
	if scroll.MaxY() <= 0 {
		t.Fatalf("expected scrollable library grid, got MaxY=%.1f", scroll.MaxY())
	}
	remakesBefore := len(tt.Remakes())
	scroll.ScrollTo(0, scroll.MaxY())
	tt.Frame()
	tt.Frame()
	for _, r := range tt.Remakes()[remakesBefore:] {
		if r.Remade() {
			t.Errorf("scroll auto-load remade %s (%d nodes, %s); expected incremental ui.For append", r.At, r.Made, r.Cause)
		}
	}
	if _, ok := tt.Find("Load More"); ok {
		t.Fatal("unexpected manual Load More button after auto-load")
	}
	checkPage(page * 2)

	// A second scroll to the new bottom seamlessly loads the third batch.
	scroll.ScrollTo(0, scroll.MaxY())
	tt.Frame()
	tt.Frame()
	checkPage(page * 3)

	// Background refresh keeps the current loaded window without over-expanding.
	lib.notify()
	tt.Frame()
	checkPage(page * 3)

	// Changing sort resets back to the first page.
	w.librarySort.Set(SortTitle)
	tt.Frame()
	checkPage(page)
	assertReactiveClean(t, tt)
}

// user reaches the last poster of a catalog just over one page via infinite scroll.
func TestHangRegressionPosterPaging(t *testing.T) {
	// Given exactly one page, all posters are mounted with no Load More button.
	page := libraryGridPageSize
	w, lib, _ := hangLibrary(page, MediaMovie)
	tt := ui.NewTester(w.View(), 1080, 720)
	t.Cleanup(tt.Close)
	if _, ok := tt.Find("Load More"); ok {
		t.Fatal("unexpected Load More button on a single-page poster grid")
	}
	lastFirstPage := fmt.Sprintf("Video %04d", page)
	if _, ok := tt.Find(lastFirstPage); !ok {
		t.Fatalf("missing last poster %s on a %d-poster grid", lastFirstPage, page)
	}
	// When two more movies (including a duplicate ID) are added, they wait
	// until the user scrolls near the bottom.
	lib.cards = append(lib.cards,
		MediaCard{ID: "dup-id", Title: "Zebra", Kind: MediaMovie},
		MediaCard{ID: "dup-id", Title: "Zebra Duplicate", Kind: MediaMovie},
	)
	lib.notify()
	tt.Frame()
	if _, ok := tt.Find("Zebra"); ok {
		t.Fatal("extra poster already mounted before scroll")
	}
	scroll := w.scrollFor(NavAllMedia)
	scroll.ScrollTo(0, math.MaxFloat32)
	tt.Frame()
	tt.Frame()
	// Then both appended posters mount seamlessly with no Load More button.
	if _, ok := tt.Find("Zebra"); !ok {
		t.Fatal("missing auto-loaded poster Zebra")
	}
	if _, ok := tt.Find("Zebra Duplicate"); !ok {
		t.Fatal("missing auto-loaded duplicate-ID poster")
	}
	if _, ok := tt.Find("Load More"); ok {
		t.Fatal("unexpected Load More button on last page")
	}
	assertReactiveClean(t, tt)
}

// user sees newly registered badges without repeated source reads.
func TestHangRegressionCardBadges(t *testing.T) {
	// Given both types of card and no initial badge mutations.
	w, lib, src := hangLibrary(2, MediaVideo)
	lib.cards[0].Kind = MediaMovie
	tt := ui.NewTester(w.View(), 1080, 720)
	t.Cleanup(tt.Close)
	slots := w.pluginSlots()
	check := func(visible bool) {
		t.Helper()
		for _, card := range lib.cards {
			if _, ok := tt.Find("Card Plugin Badge " + card.ID + " HD"); ok != visible {
				t.Fatalf("badge on %s visible = %t, want %t", card.ID, ok, visible)
			}
		}
	}
	check(false)
	// When a plugin contributes a conditional badge after mounting.
	if err := slots.RegisterMutation(pluginui.SlotMutation{
		ID: "quality", PluginID: "test.quality", SlotID: pluginui.SlotWelcomeCardBadges,
		Kind: pluginui.MutationInsert, When: "hasSources", Surface: pluginui.SurfaceSpec{Badge: "HD"},
	}); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	// Then both cards react to registration and removal using the same source snapshot.
	check(true)
	slots.UnregisterPlugin("test.quality")
	tt.Frame()
	check(false)
	if got := src.reads.Load(); got != 1 {
		t.Fatalf("ListSources called %d times for one data revision", got)
	}
	assertReactiveClean(t, tt)
}

// user sees the latest data after a burst of background library changes.
func TestHangRegressionRefreshBurst(t *testing.T) {
	// Given a mounted library with a single source.
	w, lib, src := hangLibrary(1, MediaVideo)
	tt := ui.NewTester(w.View(), 1080, 720)
	t.Cleanup(tt.Close)
	before := src.reads.Load()
	// When many changes arrive before the UI handles its next frame.
	var burst sync.WaitGroup
	for range 64 {
		burst.Go(lib.notify)
	}
	burst.Wait()
	lib.cards[0].Title = "Latest"
	src.mu.Lock()
	src.sources = nil
	src.mu.Unlock()
	lib.notify()
	tt.Frame()
	// Then one refresh includes the last change and invalidates the previous source list.
	if _, ok := tt.Find("Latest"); !ok || w.hasConfiguredSources() {
		t.Fatal("refresh missed the final library or source change")
	}
	if got := src.reads.Load() - before; got != 1 {
		t.Fatalf("burst caused %d source reads, want one", got)
	}
	assertReactiveClean(t, tt)
}

// user switches catalogs, including an empty one, without stale badge conditions.
func TestHangRegressionSourceSnapshot(t *testing.T) {
	// Given two providers and no change to the library revision.
	w, _, src := hangLibrary(1600, MediaVideo)
	empty := &hangSources{}
	// When each card checks its source condition before and after the swap.
	for _, provider := range []*hangSources{src, empty} {
		w.deps.Sources = provider
		for range 1600 {
			if w.hasConfiguredSources() != (provider == src) {
				t.Fatal("stale source information after switching providers")
			}
		}
		// Then even an empty snapshot is fetched just once.
		if got := provider.reads.Load(); got != 1 {
			t.Fatalf("got %d source reads, want one per provider", got)
		}
	}
}

// user opens hundreds of covers while the artwork service is busy.
func TestHangRegressionBitmapWorkers(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		// Given blocked decodes, so the whole burst is outstanding at once.
		w := New(WelcomeDeps{})
		const requests = 500
		release := make(chan struct{})
		var started, finished atomic.Int32
		load := func(context.Context) (*ui.Bitmap, bool) {
			started.Add(1)
			<-release
			return &ui.Bitmap{}, true
		}
		// When 500 distinct requests are issued concurrently.
		before := runtime.NumGoroutine()
		for i := range requests {
			go w.requestBitmap(t.Context(), fmt.Sprint(i), load, func(*ui.Bitmap) { finished.Add(1) })
		}
		synctest.Wait()
		// Then only the workers remain, and all requests finish when unblocked.
		delta := runtime.NumGoroutine() - before
		t.Logf("%d pending requests, %d additional goroutines", requests, delta)
		if delta > recentPosterConcurrent+8 || started.Load() != recentPosterConcurrent {
			t.Errorf("got %d additional goroutines, %d active decodes", delta, started.Load())
		}
		// Closing a view before its queued job starts must skip the decode.
		ctx, cancel := context.WithCancel(t.Context())
		w.requestBitmap(ctx, "cancelled", load, func(*ui.Bitmap) { t.Error("cancelled callback") })
		cancel()
		close(release)
		synctest.Wait()
		workers := w.posterReads.workers + w.posterLoads.workers
		if started.Load() != requests || finished.Load() != requests || workers != 0 || len(w.inFlight) != 0 {
			t.Fatalf("started %d, completed %d, %d workers and %d loads left",
				started.Load(), finished.Load(), workers, len(w.inFlight))
		}
	})
}

func TestPosterCardLoadingEndsOnSuccessAndFailure(t *testing.T) {
	for _, test := range []struct {
		name string
		ok   bool
	}{
		{"loaded", true},
		{"unavailable", false},
	} {
		t.Run(test.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				release := make(chan struct{})
				defer func() {
					if release != nil {
						close(release)
					}
				}()
				w := New(WelcomeDeps{ArtworkLoader: func(ctx context.Context, _ string) (*ui.Bitmap, bool) {
					select {
					case <-ctx.Done():
						return nil, false
					case <-release:
					}
					if !test.ok {
						return nil, false
					}
					return ui.NewBitmap(image.NewRGBA(image.Rect(0, 0, 32, 48))), true
				}})
				tt := ui.NewTester(func() {
					w.poster.bind()
					w.posterCard(t.Context(), "library", MediaCard{
						ID: "film", Title: "Film", PosterKey: "cover", Kind: MediaMovie,
					}, func() studio.Colors { return studio.DarkColors })
				}, 200, 360)
				defer tt.Close()
				tt.Frame()
				synctest.Wait()
				label := i18n.T("player.loading")
				if _, ok := tt.Find(label); !ok {
					t.Fatal("pending poster has no loading indicator")
				}
				close(release)
				synctest.Wait()
				release = nil
				tt.Frame()
				if _, ok := tt.Find(label); ok {
					t.Fatal("loading indicator remains after artwork resolved")
				}
				if bmp, resolved := w.peekPoster("art:cover"); !resolved || (bmp != nil) != test.ok {
					t.Fatalf("unexpected artwork result: bitmap present=%t, resolved=%t", bmp != nil, resolved)
				}
			})
		})
	}
}

// 5-second history progress checkpoints during active video playback must not
// rebuild WelcomeWindow on the shared main UI thread.
func TestHangRegressionHistoryProgressDoesNotRefreshWelcome(t *testing.T) {
	hist, err := config.OpenHistoryStore("")
	if err != nil {
		t.Fatal(err)
	}
	entry := model.HistoryEntry{URL: "/movies/demo.mkv", Date: time.Now(), Duration: time.Hour, Progress: 10 * time.Second}
	if err := hist.Add(entry); err != nil {
		t.Fatal(err)
	}
	lib := &stubLibrary{cards: []MediaCard{{ID: "m1", Title: "Demo", Kind: MediaMovie, SourceID: "local"}}}
	src := &hangSources{}
	src.sources = []SourceItem{{ID: "local", Name: "Local", Status: SourceOnline, ItemCount: 1}}
	w := New(WelcomeDeps{History: hist, Library: lib, Sources: src, PluginSlots: pluginui.NewSlotRegistry()})
	w.SelectNav(NavAllMedia)
	tt := ui.NewTester(w.View(), 1080, 720)
	t.Cleanup(tt.Close)

	revBefore := w.dataRev.Peek()
	readsBefore := src.reads.Load()

	// Periodic 5-second progress update (recentChanged=false) must NOT trigger a full Welcome refresh.
	entry.Progress = 15 * time.Second
	if err := hist.UpdateProgress(entry); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if got := w.dataRev.Peek(); got != revBefore {
		t.Fatalf("UpdateProgress bumped Welcome dataRev %d -> %d", revBefore, got)
	}
	if got := src.reads.Load(); got != readsBefore {
		t.Fatalf("UpdateProgress triggered %d ListSources reads, want 0", got-readsBefore)
	}

	// Adding a new history item (recentChanged=true) must still refresh Welcome.
	if err := hist.Add(model.HistoryEntry{URL: "/movies/other.mkv", Date: time.Now(), Duration: time.Hour}); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if got := w.dataRev.Peek(); got <= revBefore {
		t.Fatalf("History.Add did not refresh Welcome (dataRev=%d)", got)
	}
}
