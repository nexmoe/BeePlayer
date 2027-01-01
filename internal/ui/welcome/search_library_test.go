package welcome

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func TestHomeSearchSubmitsToLibraryAndFocusesInput(t *testing.T) {
	cfg, hist, lib, srcs, dls := makeFullFixture(t)
	w := New(WelcomeDeps{
		Config:    cfg,
		History:   hist,
		Library:   lib,
		Sources:   srcs,
		Downloads: dls,
	})

	// Pre-populate stale Library category & filter to verify entering search from Home starts clean.
	w.libraryCategory.Set(CategoryMovies)
	w.libraryFilter.Set(Filter4K)
	w.libraryGenre.Set("Sci-Fi")

	tt := ui.NewTester(w.View(), 1080, 720)
	t.Cleanup(tt.Close)
	tt.Frame()
	tt.Frame()

	if got := w.selectedNav.Peek(); got != NavHome {
		t.Fatalf("initial selectedNav = %q, want %q", got, NavHome)
	}

	// Focus and edit the draft on Home before submitting it.
	if err := tt.Click("Search Welcome"); err != nil {
		t.Fatalf("click Home Search Welcome pill: %v", err)
	}
	tt.Frame()
	tt.Frame()

	tt.Type("   ")
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if got := w.selectedNav.Peek(); got != NavHome {
		t.Fatalf("selectedNav after blank search = %q, want %q", got, NavHome)
	}
	tt.Type("Dune")
	tt.Frame()
	if w.selectedNav.Peek() != NavHome || w.searchQuery.Peek() != "" {
		t.Fatal("typing a draft should keep Home open without starting a Library search")
	}
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	tt.Frame()

	if got := w.selectedNav.Peek(); got != NavAllMedia {
		t.Fatalf("selectedNav after submitting Home search = %q, want %q", got, NavAllMedia)
	}
	if got := w.searchQuery.Peek(); got != "Dune" {
		t.Fatalf("submitted Library query = %q, want Dune", got)
	}
	if !w.isRailNavActive(NavAllMedia) {
		t.Fatal("expected Library rail item to be active after entering search from Home")
	}
	if got := w.libraryCategory.Peek(); got != CategoryAll {
		t.Fatalf("libraryCategory after entering search from Home = %q, want %q", got, CategoryAll)
	}
	if got := w.libraryFilter.Peek(); got != FilterAll {
		t.Fatalf("libraryFilter after entering search from Home = %q, want %q", got, FilterAll)
	}
	if got := w.libraryGenre.Peek(); got != "" {
		t.Fatalf("libraryGenre after entering search from Home = %q, want empty", got)
	}
	if _, ok := tt.Find("Library Search Bar"); !ok {
		t.Fatal("expected Library Search Bar mounted on Library page")
	}
	if w.searchInput == nil || !w.searchInput.Focused() {
		t.Fatal("expected Library search input to be focused after submitting Home search")
	}

	// Global Cmd+K from Sources also enters Library directly and focuses the search input.
	w.SelectNav(NavSources)
	tt.Frame()
	if got := w.selectedNav.Peek(); got != NavSources {
		t.Fatalf("selectedNav = %q, want %q", got, NavSources)
	}
	tt.KeyPress(ui.Cmd, ui.KeyK)
	tt.Frame()
	tt.Frame()
	if got := w.selectedNav.Peek(); got != NavAllMedia {
		t.Fatalf("selectedNav after Cmd+K from Sources = %q, want %q", got, NavAllMedia)
	}
	if w.searchInput == nil || !w.searchInput.Focused() {
		t.Fatal("expected Library search input focused after Cmd+K")
	}

	// Pressing Cmd+F while already on Library -> Movies preserves the Movies tab and focuses search.
	w.libraryCategory.Set(CategoryMovies)
	tt.Frame()
	tt.KeyPress(ui.Cmd, ui.KeyF)
	tt.Frame()
	if got := w.libraryCategory.Peek(); got != CategoryMovies {
		t.Fatalf("libraryCategory after Cmd+F inside Library = %q, want %q", got, CategoryMovies)
	}
	if w.searchInput == nil || !w.searchInput.Focused() {
		t.Fatal("expected Library search input focused after Cmd+F inside Library")
	}

	assertReactiveClean(t, tt)
}

func TestLibrarySearchCategoriesFiltersSortDetailAndRecents(t *testing.T) {
	cfg, hist, lib, srcs, dls := makeFullFixture(t)
	lib.cards = append(lib.cards, MediaCard{
		ID:      "m-dune-2021",
		Kind:    MediaMovie,
		Title:   "Dune",
		Year:    2021,
		Rating:  8.0,
		Genres:  []string{"Sci-Fi", "Adventure"},
		Tags:    []string{"1080p"},
		AddedAt: time.Now().Add(-48 * time.Hour),
	})

	w := New(WelcomeDeps{
		Config:    cfg,
		History:   hist,
		Library:   lib,
		Sources:   srcs,
		Downloads: dls,
	})
	w.librarySort.Set(SortTitle) // user's browse sort preference

	tt := ui.NewTester(w.View(), 1080, 900)
	t.Cleanup(tt.Close)
	tt.Frame()

	// Searching from Home transitions into Library with Library highlighted and Relevance sort active.
	w.searchQuery.Set("Dune")
	tt.Frame()
	tt.Frame()

	if got := w.selectedNav.Peek(); got != NavAllMedia {
		t.Fatalf("selectedNav after setting searchQuery = %q, want %q", got, NavAllMedia)
	}
	if !w.isRailNavActive(NavAllMedia) {
		t.Fatal("expected Library rail item active while searching")
	}
	if got := w.searchSort.Peek(); got != SortRelevance {
		t.Fatalf("searchSort = %q, want %q", got, SortRelevance)
	}
	if !tt.HasText("Dune: Part Two") || !tt.HasText("Dune.mkv") {
		t.Fatalf("expected Media Library and Source Files results on All Media, texts=%v", tt.Texts())
	}

	// Switching to Movies tab keeps query active, shows only Movies (no Source Files).
	if err := tt.Click("Movies"); err != nil {
		t.Fatalf("click Movies tab: %v", err)
	}
	tt.Frame()
	if got := w.searchQuery.Peek(); got != "Dune" {
		t.Fatalf("searchQuery after switching to Movies tab = %q, want Dune", got)
	}
	if !tt.HasText("Dune: Part Two") {
		t.Fatal("expected Dune: Part Two in Movies search results")
	}
	if _, ok := tt.Find("Search Files Card"); ok {
		t.Fatal("did not expect Source Files card on Movies category tab")
	}

	// Filtering Movies search by HDR narrows to only HDR Dune: Part Two.
	w.libraryFilter.Set(FilterHDR)
	tt.Frame()
	if !tt.HasText("Dune: Part Two") {
		t.Fatal("expected HDR movie Dune: Part Two to remain")
	}
	if tt.HasText("2021 · ★ 8.0") {
		t.Fatal("did not expect non-HDR 2021 Dune under HDR filter")
	}

	// Filtering by Offline (none offline) shows filtered empty state with Reset Filter.
	w.libraryFilter.Set(FilterOffline)
	tt.Frame()
	if _, ok := tt.Find("Reset Filter"); !ok {
		t.Fatal("expected Reset Filter action when search results are filtered out")
	}
	if err := tt.Click("Reset Filter"); err != nil {
		t.Fatalf("click Reset Filter: %v", err)
	}
	tt.Frame()
	if got := w.libraryFilter.Peek(); got != FilterAll {
		t.Fatalf("libraryFilter after Reset Filter = %q, want %q", got, FilterAll)
	}

	// Switching to TV Shows tab (no Dune series) offers Search All Media action.
	if err := tt.Click("TV Shows"); err != nil {
		t.Fatalf("click TV Shows tab: %v", err)
	}
	tt.Frame()
	if _, ok := tt.Find("Search All Media"); !ok {
		t.Fatal("expected Search All Media button when category has no matches but All Media does")
	}
	if err := tt.Click("Search All Media"); err != nil {
		t.Fatalf("click Search All Media: %v", err)
	}
	tt.Frame()
	if got := w.libraryCategory.Peek(); got != CategoryAll {
		t.Fatalf("libraryCategory after Search All Media = %q, want %q", got, CategoryAll)
	}

	// Changing sort while searching updates searchSort without clobbering browse librarySort.
	w.searchSort.Set(SortYear)
	tt.Frame()
	if got := w.librarySort.Peek(); got != SortTitle {
		t.Fatalf("browse librarySort was clobbered: got %q, want %q", got, SortTitle)
	}

	// Clicking a search result card opens Detail View while preserving the search query underneath.
	if err := tt.Click("Dune: Part Two"); err != nil {
		t.Fatalf("click Dune: Part Two search result: %v", err)
	}
	tt.Frame()
	tt.Advance(450 * time.Millisecond)
	tt.Frame()
	if got := w.detailID.Peek(); got != "m-dune" {
		t.Fatalf("detailID after clicking search result = %q, want m-dune", got)
	}
	if !tt.HasText("Paul Atreides unites with Chani") {
		t.Fatal("expected Detail View to render over Library search results")
	}

	// First Esc pops Detail View back to Library search results with query preserved.
	tt.KeyPress(0, ui.KeyEscape)
	tt.Frame()
	if got := w.detailID.Peek(); got != "" {
		t.Fatalf("detailID after first Escape = %q, want empty", got)
	}
	if got := w.searchQuery.Peek(); got != "Dune" {
		t.Fatalf("searchQuery after popping Detail View = %q, want Dune", got)
	}

	// Library search includes matching playback history entries in supplemental groups
	// (Recents tab itself lives in Me, not Media Library).
	if _, hasRec := tt.Find("Recents"); hasRec {
		t.Fatal("did not expect Recents tab inside Media Library")
	}
	w.searchQuery.Set("LocalClip")
	tt.Frame()
	if !tt.HasText("LocalClip.mp4") {
		t.Fatal("expected LocalClip.mp4 in Library search results")
	}
	if tt.HasText("Demo Live Stream") {
		t.Fatal("did not expect unmatched Demo Live Stream in Library search results")
	}

	// Second Esc clears searchQuery and resets searchSort back to Relevance.
	tt.KeyPress(0, ui.KeyEscape)
	tt.Frame()
	if got := w.searchQuery.Peek(); got != "" {
		t.Fatalf("searchQuery after Escape = %q, want empty", got)
	}
	if got := w.searchSort.Peek(); got != SortRelevance {
		t.Fatalf("searchSort after clearing search = %q, want %q", got, SortRelevance)
	}

	assertReactiveClean(t, tt)
}

func TestResponsivePhoneHomeSearchEntersLibrary(t *testing.T) {
	const vpW, vpH float32 = 375, 812
	cfg, hist, lib, srcs, dls := makeFullFixture(t)
	w := New(WelcomeDeps{
		Config:    cfg,
		History:   hist,
		Library:   lib,
		Sources:   srcs,
		Downloads: dls,
	})

	tt := ui.NewTester(w.View(), vpW, vpH)
	t.Cleanup(tt.Close)
	tt.Frame()
	tt.Frame()

	// Tap the search icon to submit the draft on compact Home.
	if err := tt.Click("Search Welcome"); err != nil {
		t.Fatalf("tap Home Search Welcome on phone: %v", err)
	}
	tt.Frame()
	tt.Frame()

	tt.Type("Dune")
	tt.Frame()
	if err := tt.Click("Search"); err != nil {
		t.Fatalf("tap Home search submit icon on phone: %v", err)
	}
	tt.Frame()
	tt.Frame()
	if got := w.selectedNav.Peek(); got != NavAllMedia {
		t.Fatalf("selectedNav after phone Home search submission = %q, want %q", got, NavAllMedia)
	}
	searchBar := findUnclipped(t, tt, "Library Search Bar")
	assertWithinViewportX(t, "Phone Library Search Bar", searchBar, vpW)
	searchInputRect := findUnclipped(t, tt, "Search Welcome")
	assertWithinViewportX(t, "Phone Library Search Input", searchInputRect, vpW)

	// Search bar and action buttons share one unified row below the category tabs.
	sortBtn := findUnclipped(t, tt, "Sort Library")
	addBtn := findButtonUnclipped(t, tt, "Add Source")
	assertWithinViewportX(t, "Phone Library Sort", sortBtn, vpW)
	assertWithinViewportX(t, "Phone Library Add Source", addBtn, vpW)
	assertDIPNear(t, "Phone Library Sort.Y == Search.Y", sortBtn.Y, searchBar.Y, 2.0)
	assertDIPNear(t, "Phone Library Add.Y == Search.Y", addBtn.Y, searchBar.Y, 2.0)

	if !tt.HasText("Dune: Part Two") {
		t.Fatal("expected Dune: Part Two in phone Library search results")
	}

	// Me -> Recents tab keeps Filter and Clear History cleanly within phone viewport.
	w.SelectNav(NavRecents)
	tt.Frame()
	tt.Frame()
	recentsFilter := findUnclipped(t, tt, "Recents Filter")
	clearHistory := findButtonUnclipped(t, tt, "Clear History")
	assertWithinViewportX(t, "Phone Recents Filter", recentsFilter, vpW)
	assertWithinViewportX(t, "Phone Recents Clear History", clearHistory, vpW)
	assertDIPNear(t, "Phone Recents Filter.Y == ClearHistory.Y", recentsFilter.Y, clearHistory.Y, 2.0)

	assertReactiveClean(t, tt)
}
