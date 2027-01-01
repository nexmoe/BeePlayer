package welcome

import (
	"slices"
	"testing"

	"github.com/nexmoe/BeePlayer/internal/vfs"
)

func TestLibraryDecadeFilter(t *testing.T) {
	t.Run("user picks a decade, narrows it to a year and changes decades without losing a rating", func(t *testing.T) {
		// Given titles on both sides of a decade and one with no year.
		tt := libraryFilterFixture(t, "zh-Hans", 1280,
			MediaCard{ID: "a", Kind: MediaMovie, Title: "秋", Year: 1989, Rating: 7.5},
			MediaCard{ID: "b", Kind: MediaMovie, Title: "日出", Year: 1990, Rating: 8.1},
			MediaCard{ID: "c", Kind: MediaMovie, Title: "日落", Year: 1999, Rating: 7.9},
			MediaCard{ID: "d", Kind: MediaMovie, Title: "夏", Year: 2000, Rating: 8.6},
			MediaCard{ID: "e", Kind: MediaMovie, Title: "未知", Rating: 9.0},
		)
		texts := tt.Texts()
		newest, middle, oldest := slices.Index(texts, "2000 年代"), slices.Index(texts, "1990 年代"), slices.Index(texts, "1980 年代")
		if newest < 0 || newest >= middle || middle >= oldest || tt.HasExactText("0 年代") {
			t.Fatalf("expected available decades newest first: %v", texts)
		}
		// When selecting the nineties.
		clickLibraryOption(t, tt, "1990 年代")
		// Then both boundary years match and the year choices narrow to this decade.
		if !tt.HasExactText("已筛选 2 / 5 部") || !tt.HasExactText("日出") || !tt.HasExactText("日落") || tt.HasExactText("未知") ||
			tt.HasExactText("1989") || tt.HasExactText("2000") {
			t.Fatalf("decade results: %v", tt.Texts())
		}
		clickLibraryOption(t, tt, "1990")
		if !tt.HasExactText("已筛选 1 / 5 部") || !tt.HasExactText("日出") || tt.HasExactText("日落") {
			t.Fatalf("specific year: %v", tt.Texts())
		}
		clickLibraryOption(t, tt, "年份 全部")
		if !tt.HasExactText("已筛选 2 / 5 部") || !tt.HasExactText("日落") || tt.HasExactText("夏") {
			t.Fatalf("clearing the year should keep the decade: %v", tt.Texts())
		}
		clickLibraryOption(t, tt, "1990")
		clickLibraryOption(t, tt, "8 分及以上")
		clickLibraryOption(t, tt, "2000 年代")
		if !tt.HasExactText("夏") || tt.HasExactText("日出") {
			t.Fatalf("changing decade should clear the conflicting year: %v", tt.Texts())
		}
		clickLibraryOption(t, tt, "1980 年代")
		if !tt.HasExactText("没有符合当前筛选条件的影片") {
			t.Fatalf("changing decade should preserve the score: %v", tt.Texts())
		}
		clickLibraryOption(t, tt, "清除筛选")
		if !tt.HasExactText("秋") || !tt.HasExactText("未知") || tt.HasExactText("清除筛选") {
			t.Fatalf("reset should restore all titles: %v", tt.Texts())
		}
		assertReactiveClean(t, tt)
	})

	t.Run("user keeps an older decade visible after collapsing the choices on a phone", func(t *testing.T) {
		// Given more decades than a narrow screen fits on one line.
		tt := libraryFilterFixture(t, "zh-Hans", 360,
			MediaCard{ID: "a", Kind: MediaMovie, Title: "往昔", Year: 1978},
			MediaCard{ID: "b", Kind: MediaMovie, Title: "远方", Year: 1999},
			MediaCard{ID: "c", Kind: MediaMovie, Title: "今朝", Year: 2022},
		)
		// When the user picks the oldest decade and collapses the row.
		clickLibraryOption(t, tt, "年代 展开")
		clickLibraryOption(t, tt, "1970 年代")
		clickLibraryOption(t, tt, "年代 收起")
		// Then the selection stays accessible and can be cleared in place.
		assertWithinViewportX(t, "1970 年代", findButtonUnclipped(t, tt, "1970 年代"), 360)
		if !tt.HasExactText("往昔") || tt.HasExactText("今朝") {
			t.Fatalf("collapsed decade: %v", tt.Texts())
		}
		clickLibraryOption(t, tt, "1970 年代")
		if !tt.HasExactText("今朝") || tt.HasExactText("清除筛选") {
			t.Fatalf("cleared decade: %v", tt.Texts())
		}
		assertReactiveClean(t, tt)
	})

	t.Run("user can clear a decade when search only finds films outside it", func(t *testing.T) {
		// Given an active decade filter and a title from a later decade.
		tt := libraryFilterFixture(t, "en", 1080,
			MediaCard{ID: "a", Kind: MediaMovie, Title: "Yesterday", Year: 1998},
			MediaCard{ID: "b", Kind: MediaMovie, Title: "Tomorrow", Year: 2011},
		)
		clickLibraryOption(t, tt, "1990s")
		// When a search has a match outside the selected decade.
		clickLibraryOption(t, tt, "Search Welcome")
		tt.Type("Tomorrow")
		tt.Frame()
		// Then the selected decade remains available and clearing it preserves the query.
		if !tt.HasExactText("No titles match this filter") {
			t.Fatalf("filtered search: %v", tt.Texts())
		}
		clickLibraryOption(t, tt, "1990s")
		if !tt.HasExactText("Tomorrow") || tt.HasExactText("Yesterday") || tt.HasExactText("Reset Filter") {
			t.Fatalf("clearing decade in search: %v", tt.Texts())
		}
		assertReactiveClean(t, tt)
	})

	t.Run("user keeps the exact year filter when a source supplies its own decades", func(t *testing.T) {
		// Given an indexed source with its own names for the decades.
		card := func(title string, year int, era string) MediaCard {
			return MediaCard{ID: title, Kind: MediaMovie, Title: title, Year: year,
				PluginLibrary: &vfs.PluginClassification{Provider: "vod", Filters: []vfs.PluginLibraryFilter{{
					PluginLibraryField: vfs.PluginLibraryField{ID: "decade", Label: "Era"},
					Values:             []string{era},
				}}},
			}
		}
		tt := libraryFilterFixture(t, "en", 1080, card("First", 1990, "Nineties"), card("Last", 1999, "Nineties"), card("New", 2000, "Noughties"))
		// When the user picks the source's decade and an exact release year.
		clickLibraryOption(t, tt, "Nineties")
		clickLibraryOption(t, tt, "1999")
		// Then the year narrows the results and there is no duplicate decade selector.
		if tt.HasExactText("Decade All") || !tt.HasExactText("Last") || tt.HasExactText("First") || tt.HasExactText("New") {
			t.Fatalf("source decade and release year: %v", tt.Texts())
		}
		assertReactiveClean(t, tt)
	})

	t.Run("user filters a mixed library and more online pages by the same decade", func(t *testing.T) {
		// Given indexed movies and a catalog whose next page contains another matching film.
		_, feed, tt := catalogFixture(t, 1280, []CatalogSource{catalogFixtureSource("A", "anim")}, []MediaCard{
			{ID: "a", SourceID: "nas", Kind: MediaMovie, Title: "Local", Year: 1981},
			{ID: "b", SourceID: "nas", Kind: MediaMovie, Title: "Modern", Year: 2022},
		})
		req := nextCatalogCall(t, feed.requests)
		req.reply <- CatalogPage{NextCursor: "two", Facets: vfs.CatalogFacets{Years: []int{1989, 1995}}, Items: []MediaCard{
			{ID: "catalog:c", SourceID: "A", Kind: MediaMovie, Title: "Classic", Year: 1980},
			{ID: "catalog:d", SourceID: "A", Kind: MediaMovie, Title: "Unlisted"},
		}}
		waitUntilWelcome(t, tt, func() bool { return tt.HasExactText("Classic") }, "catalog titles")
		// When the user selects a decade and loads another page.
		clickLibraryOption(t, tt, "1980s")
		clickLibraryOption(t, tt, "Load more Feed A")
		next := nextCatalogCall(t, feed.requests)
		next.reply <- CatalogPage{Items: []MediaCard{
			{ID: "catalog:e", SourceID: "A", Kind: MediaMovie, Title: "Finale", Year: 1989},
			{ID: "catalog:f", SourceID: "A", Kind: MediaMovie, Title: "Sequel", Year: 1995},
		}}
		// Then only films from the selected decade appear across both sources and pages.
		waitUntilWelcome(t, tt, func() bool { return tt.HasExactText("Finale") }, "next page in decade")
		if !tt.HasExactText("3 of 6 titles") || !tt.HasExactText("Local") || !tt.HasExactText("Classic") || tt.HasExactText("Sequel") || tt.HasExactText("Unlisted") {
			t.Fatalf("mixed results: %v", tt.Texts())
		}
		clickLibraryOption(t, tt, "Decade All")
		if !tt.HasExactText("Sequel") || !tt.HasExactText("Modern") || !tt.HasExactText("Unlisted") {
			t.Fatalf("restored catalog pages: %v", tt.Texts())
		}
		assertReactiveClean(t, tt)
	})
}
