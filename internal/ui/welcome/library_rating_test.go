package welcome

import (
	"slices"
	"testing"

	"github.com/egoist/mygo/ui"
)

func libraryFilterFixture(t *testing.T, locale string, width float32, cards ...MediaCard) *ui.Tester {
	t.Helper()
	w := New(WelcomeDeps{Library: &stubLibrary{cards: cards}})
	t.Cleanup(w.Close)
	w.SelectNav(NavAllMedia)
	tt := ui.NewTester(w.View(), width, 900)
	t.Cleanup(tt.Close)
	tt.SetLocale(locale)
	tt.Frame()
	return tt
}

func clickLibraryOption(t *testing.T, tt *ui.Tester, label string) {
	t.Helper()
	if err := tt.Click(label); err != nil {
		t.Fatalf("click %q: %v", label, err)
	}
	tt.Frame()
}

func TestLibraryRatingFilter(t *testing.T) {
	t.Run("user combines a minimum rating with the release year and clears either filter", func(t *testing.T) {
		// Given movies just below, at and above the threshold, and one without a score.
		tt := libraryFilterFixture(t, "en", 1280,
			MediaCard{ID: "a", Kind: MediaMovie, Title: "Summit", Year: 2024, Rating: 9.1},
			MediaCard{ID: "b", Kind: MediaMovie, Title: "Glacier", Year: 2025, Rating: 8.0},
			MediaCard{ID: "c", Kind: MediaMovie, Title: "Valley", Year: 2025, Rating: 7.9},
			MediaCard{ID: "d", Kind: MediaMovie, Title: "Meadow", Year: 2025},
		)

		// When the user requires at least eight points and then restricts the year.
		clickLibraryOption(t, tt, "8+")
		if !tt.HasExactText("2 of 4 titles") || !tt.HasExactText("Summit") || !tt.HasExactText("Glacier") || tt.HasExactText("Valley") || tt.HasExactText("Meadow") {
			t.Fatalf("minimum rating results: %v", tt.Texts())
		}
		for _, order := range []struct{ label, first, second string }{
			{"Rating", "Summit", "Glacier"},
			{"Title", "Glacier", "Summit"},
			{"Release Year", "Glacier", "Summit"},
		} {
			clickLibraryOption(t, tt, "Sort Library")
			clickLibraryOption(t, tt, order.label)
			texts := tt.Texts()
			first, second := slices.Index(texts, order.first), slices.Index(texts, order.second)
			if first < 0 || first >= second || !tt.HasExactText("2 of 4 titles") || tt.HasExactText("Valley") {
				t.Fatalf("filtered results sorted by %s: %v", order.label, texts)
			}
		}
		clickLibraryOption(t, tt, "2025")
		// Then only the exact match remains, and a higher threshold has a recoverable empty state.
		if !tt.HasExactText("1 of 4 titles") || !tt.HasExactText("Glacier") || tt.HasExactText("Summit") {
			t.Fatalf("combined results: %v", tt.Texts())
		}
		clickLibraryOption(t, tt, "9+")
		if !tt.HasExactText("No titles match this filter") || tt.HasExactText("Glacier") {
			t.Fatalf("empty results: %v", tt.Texts())
		}
		clickLibraryOption(t, tt, "Rating All")
		if !tt.HasExactText("3 of 4 titles") || !tt.HasExactText("Meadow") || tt.HasExactText("Summit") {
			t.Fatalf("year alone: %v", tt.Texts())
		}
		clickLibraryOption(t, tt, "Unrated")
		if !tt.HasExactText("1 of 4 titles") || !tt.HasExactText("Meadow") {
			t.Fatalf("unrated results: %v", tt.Texts())
		}
		clickLibraryOption(t, tt, "Reset Filter")
		if !tt.HasExactText("Summit") || !tt.HasExactText("Meadow") || tt.HasExactText("Reset Filter") {
			t.Fatalf("reset results: %v", tt.Texts())
		}
		assertReactiveClean(t, tt)
	})

	t.Run("user filters search results without treating missing scores as low ratings", func(t *testing.T) {
		// Given a search matching scored and unscored films.
		tt := libraryFilterFixture(t, "en", 1280,
			MediaCard{ID: "a", Kind: MediaMovie, Title: "River North", Rating: 6.0},
			MediaCard{ID: "b", Kind: MediaMovie, Title: "River West", Rating: 5.9},
			MediaCard{ID: "c", Kind: MediaMovie, Title: "River East"},
			MediaCard{ID: "d", Kind: MediaMovie, Title: "Ocean", Rating: 5.1},
		)
		clickLibraryOption(t, tt, "Search Welcome")
		tt.Type("River")
		tt.Frame()

		// When switching between the two sides of the six-point boundary.
		clickLibraryOption(t, tt, "Below 6")
		// Then neither side includes the unscored title or unrelated results.
		if !tt.HasExactText("1 of 3 titles") || !tt.HasExactText("River West") || tt.HasExactText("River East") || tt.HasExactText("Ocean") {
			t.Fatalf("low ratings in search: %v", tt.Texts())
		}
		clickLibraryOption(t, tt, "6+")
		if !tt.HasExactText("1 of 3 titles") || !tt.HasExactText("River North") {
			t.Fatalf("minimum rating in search: %v", tt.Texts())
		}
		clickLibraryOption(t, tt, "7+")
		if !tt.HasExactText("No titles match this filter") {
			t.Fatalf("empty search after filtering: %v", tt.Texts())
		}
		clickLibraryOption(t, tt, "7+")
		if !tt.HasExactText("River East") || !tt.HasExactText("River West") || tt.HasExactText("Ocean") {
			t.Fatalf("clearing rating should preserve search: %v", tt.Texts())
		}
		assertReactiveClean(t, tt)
	})

	t.Run("user can see and clear a rating on a narrow Chinese display", func(t *testing.T) {
		// Given two movies with different scores on a phone-sized display.
		tt := libraryFilterFixture(t, "zh-Hans", 360,
			MediaCard{ID: "a", Kind: MediaMovie, Title: "风景", Rating: 8.8},
			MediaCard{ID: "b", Kind: MediaMovie, Title: "星空", Rating: 6.9},
		)
		// When the user picks an option from the expanded row and collapses it.
		clickLibraryOption(t, tt, "评分 展开")
		clickLibraryOption(t, tt, "8 分及以上")
		clickLibraryOption(t, tt, "评分 收起")
		// Then the active choice stays visible and another category starts unfiltered.
		assertWithinViewportX(t, "8 分及以上", findButtonUnclipped(t, tt, "8 分及以上"), 360)
		if !tt.HasExactText("风景") || tt.HasExactText("星空") || !tt.HasExactText("已筛选 1 / 2 部") {
			t.Fatalf("collapsed rating: %v", tt.Texts())
		}
		clickLibraryOption(t, tt, "电影")
		if !tt.HasExactText("星空") || tt.HasExactText("清除筛选") {
			t.Fatalf("tab retained a stale rating: %v", tt.Texts())
		}
		assertReactiveClean(t, tt)
	})

	t.Run("user filters indexed titles and arriving online pages together", func(t *testing.T) {
		// Given a mixed library with an online page still loading.
		_, feed, tt := catalogFixture(t, 1280, []CatalogSource{catalogFixtureSource("A", "anim")}, []MediaCard{
			{ID: "a", SourceID: "nas", Kind: MediaMovie, Title: "Sunrise", Rating: 8.4},
			{ID: "b", SourceID: "nas", Kind: MediaMovie, Title: "Sunset", Rating: 6.5},
		})
		req := nextCatalogCall(t, feed.requests)
		// When a minimum rating is already active when the page arrives.
		clickLibraryOption(t, tt, "8+")
		req.reply <- CatalogPage{NextCursor: "second", Items: []MediaCard{
			{ID: "catalog:c", SourceID: "A", Kind: MediaMovie, Title: "Morning", Rating: 8.0},
			{ID: "catalog:d", SourceID: "A", Kind: MediaMovie, Title: "Evening", Rating: 7.5},
			{ID: "catalog:e", SourceID: "A", Kind: MediaMovie, Title: "Night"},
		}}
		// Then the same threshold applies to both sources and to subsequent pages.
		waitUntilWelcome(t, tt, func() bool { return tt.HasExactText("Morning") }, "online rating match")
		if !tt.HasExactText("2 of 5 titles") || !tt.HasExactText("Sunrise") || tt.HasExactText("Sunset") || tt.HasExactText("Evening") || tt.HasExactText("Night") {
			t.Fatalf("mixed results: %v", tt.Texts())
		}
		clickLibraryOption(t, tt, "Load more Feed A")
		next := nextCatalogCall(t, feed.requests)
		next.reply <- CatalogPage{Items: []MediaCard{
			{ID: "catalog:f", SourceID: "A", Kind: MediaMovie, Title: "Dawn", Rating: 9.0},
			{ID: "catalog:g", SourceID: "A", Kind: MediaMovie, Title: "Dusk", Rating: 4.0},
		}}
		waitUntilWelcome(t, tt, func() bool { return tt.HasExactText("Dawn") }, "next matching page")
		if !tt.HasExactText("3 of 7 titles") || tt.HasExactText("Dusk") || !tt.HasExactText("Morning") {
			t.Fatalf("second page: %v", tt.Texts())
		}
		clickLibraryOption(t, tt, "Default")
		clickLibraryOption(t, tt, "Title")
		texts := tt.Texts()
		dawn, sunrise := slices.Index(texts, "Dawn"), slices.Index(texts, "Sunrise")
		if dawn < 0 || dawn >= sunrise || !tt.HasExactText("3 of 7 titles") || tt.HasExactText("Dusk") {
			t.Fatalf("sorted mixed results: %v", texts)
		}
		clickLibraryOption(t, tt, "Reset Filter")
		if !tt.HasExactText("Sunset") || !tt.HasExactText("Evening") || !tt.HasExactText("Night") || !tt.HasExactText("Dusk") {
			t.Fatalf("cleared mixed results: %v", tt.Texts())
		}
		assertReactiveClean(t, tt)
	})
}
