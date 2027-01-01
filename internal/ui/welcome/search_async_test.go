package welcome

import (
	"context"
	"testing"
	"testing/synctest"
	"time"

	"github.com/egoist/mygo/ui"
)

// The Movies tab used to ask for files even though it never displayed them.
type searchTabSources struct {
	*stubSources
	fileQueries int
}

func (s *searchTabSources) SearchFiles(query string) []BrowserEntry {
	s.fileQueries++
	return s.stubSources.SearchFiles(query)
}

// Surface: desktop Library search.
// user sees local results on the first frame even when a plugin is offline.
func TestLibrarySearchNeverBlocksUIOnSlowPluginProvider(t *testing.T) {
	// Given a 1,600-item library and a remote provider held until explicitly released.
	w, lib, src := hangLibrary(1600, MediaMovie)
	lib.cards[1599].Title = "Dune (local)"
	src.files = []BrowserEntry{{Name: "Dune.mkv"}}
	type request struct {
		query         string
		ctx           context.Context
		release, done chan struct{}
	}
	requests := make(chan request, 16)
	w.pluginSearchDebounce = time.Millisecond
	w.deps.PluginSearchProviders = func(string) []PluginSearchGroup {
		t.Error("typing invoked the synchronous plugin entry point")
		return nil
	}
	w.deps.PluginSearchProvidersCtx = func(ctx context.Context, q string) []PluginSearchGroup {
		r := request{q, ctx, make(chan struct{}), make(chan struct{})}
		defer close(r.done)
		requests <- r
		select {
		case <-ctx.Done():
			// Even a provider returning stale data on cancellation must be ignored.
		case <-r.release:
		case <-time.After(2 * time.Second):
			t.Error("blocked search was never released or cancelled")
		}
		return []PluginSearchGroup{{Title: "Catalog", Items: []PluginSearchItem{{Title: "Remote " + q}}}}
	}
	tt := ui.NewTester(w.View(), 1080, 720)
	t.Cleanup(tt.Close)
	t.Cleanup(w.Close)
	next := func(q string) request {
		t.Helper()
		select {
		case r := <-requests:
			if r.query != q {
				t.Fatalf("provider received %q, want %q", r.query, q)
			}
			return r
		case <-time.After(time.Second):
			t.Fatalf("no request for %q", q)
			return request{}
		}
	}
	cancelled := func(r request) {
		t.Helper()
		select {
		case <-r.done:
			if r.ctx.Err() != context.Canceled {
				t.Fatalf("search for %q was not cancelled", r.query)
			}
		case <-time.After(time.Second):
			t.Fatalf("search for %q still running", r.query)
		}
	}

	// When the user types a title, include signal propagation, layout and paint.
	start := time.Now()
	w.searchQuery.Set("dune")
	tt.Frame()
	elapsed := time.Since(start)
	t.Logf("first local search frame with 1,600 items: %v", elapsed)
	// Then the first frame shows local media and files without waiting for a plugin.
	if elapsed >= 50*time.Millisecond || !tt.HasText("Dune (local)") || !tt.HasText("Dune.mkv") {
		t.Fatalf("local results missing or too slow (%v)", elapsed)
	}
	r := next("dune")
	for _, q := range []string{"d", "du", "dun", "dune"} {
		w.searchQuery.Set(q)
		tt.Frame()
		cancelled(r)
		r = next(q)
		if tt.HasText("Section Title Catalog") {
			t.Fatal("a cancelled search published its results")
		}
	}
	close(r.release)
	waitUntilWelcome(t, tt, func() bool { return tt.HasText("Remote dune") }, "latest remote result")
	for _, stale := range []string{"Remote d", "Remote du", "Remote dun"} {
		if tt.HasExactText(stale) {
			t.Fatalf("stale result %q", stale)
		}
	}
	w.searchQuery.Set("clear")
	tt.Frame()
	r = next("clear")
	w.searchQuery.Set("")
	tt.Frame()
	cancelled(r)
	w.searchQuery.Set("unknown")
	tt.Frame()
	r = next("unknown")
	if !tt.HasText("Welcome Search Loading") || tt.HasText("Welcome Search Empty Card") {
		t.Fatal("empty state flashed while the plugin was searching")
	}
	w.libraryCategory.Set(CategoryMovies)
	tt.Frame()
	cancelled(r)
	w.searchQuery.Set("movies only")
	tt.Frame()
	w.searchQuery.Set("close")
	w.libraryCategory.Set(CategoryAll)
	tt.Frame()
	r = next("close")
	w.Close()
	cancelled(r)
	assertReactiveClean(t, tt)
}

// user types quickly, clears search, switches tabs and closes during debounce.
func TestLibrarySearchNeverBlocksDebounceAndCache(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		// Given a provider that can finish as soon as the debounce expires.
		queries := make(chan string, 16)
		src := &searchTabSources{stubSources: &stubSources{}}
		w := New(WelcomeDeps{Sources: src, PluginSearchProvidersCtx: func(ctx context.Context, q string) []PluginSearchGroup {
			queries <- q
			return []PluginSearchGroup{{Title: "Catalog", Items: []PluginSearchItem{{Title: "Remote " + q}}}}
		}})
		w.SelectNav(NavAllMedia)
		tt := ui.NewTester(w.View(), 1080, 720)
		defer tt.Close()
		// When all four keys arrive within one debounce period.
		set := func(q string) {
			w.searchQuery.Set(q)
			tt.Frame()
		}
		advance := func(d time.Duration) {
			time.Sleep(d) // synctest virtual time
			synctest.Wait()
			tt.Frame()
		}
		for _, q := range []string{"d", "du", "dun"} {
			set(q)
			advance(40 * time.Millisecond)
		}
		set("dune")
		advance(199 * time.Millisecond)
		if len(queries) != 0 {
			t.Fatalf("provider started early for %q", <-queries)
		}
		advance(time.Millisecond)
		// Then only the final query runs. A cache hit cancels pending work too.
		set("other")
		set("dune")
		if !tt.HasText("Remote dune") {
			t.Fatal("missing cached remote result")
		}
		advance(time.Second)
		if len(queries) != 1 || <-queries != "dune" {
			t.Fatal("expected only the debounced search for dune")
		}
		w.bumpPluginRev()
		tt.Frame()
		if tt.HasText("Remote dune") {
			t.Fatal("previous plugin revision still visible")
		}
		advance(200 * time.Millisecond)
		if !tt.HasText("Remote dune") || len(queries) != 1 || <-queries != "dune" {
			t.Fatal("missing new plugin revision")
		}
		set("clear")
		set(" ")
		advance(time.Second)
		set("tab")
		before := src.fileQueries
		w.libraryCategory.Set(CategoryMovies)
		tt.Frame()
		set("movies")
		advance(time.Second)
		if src.fileQueries != before {
			t.Fatal("file search ran while the Movies tab was active")
		}
		w.libraryCategory.Set(CategoryAll)
		set("close")
		w.Close()
		advance(time.Second)
		if len(queries) != 0 {
			t.Fatalf("unexpected search for %q after clearing, switching tabs or closing", <-queries)
		}
	})
}
