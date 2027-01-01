package welcome

import (
	"fmt"
	"testing"
	"time"

	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/vfs"
)

// Surface: native library search and catalog detail.
func TestCatalogSeriesSearch(t *testing.T) {
	t.Run("user opens seven seasons of a series listed across production countries", func(t *testing.T) {
		w, f, tt := catalogFixture(t, 1600, []CatalogSource{catalogFixtureSource("pdd", "series")}, nil)
		_ = nextCatalogCall(t, f.requests)
		years := []int{2011, 2013, 2016, 2017, 2019, 2023, 2025}
		countries := [][]string{{"英国"}, {"英国"}, {"美国", "英国"}, {"美国"}, {"美国", "英国"}, {"美国"}, {"美国"}}
		var seasons []MediaCard
		for i, label := range []string{"第一季", "第二季", "第三季", "第四季", "第五季", "第六季", "第七季"} {
			item := fmt.Sprintf("s%d", i+1)
			card := MediaCard{
				ID: "catalog:" + item, SourceID: "pdd", CatalogItemID: item, Kind: MediaSeries,
				Title: "黑镜 " + label, OriginalTitle: fmt.Sprintf("Black Mirror Season %d", i+1),
				Year: years[i], Countries: countries[i], ExternalIDs: map[string]string{"douban": item},
			}
			seasons = append(seasons, card)
			f.details[card.ID] = &MediaDetail{MediaCard: card}
		}
		special := MediaCard{ID: "catalog:special", SourceID: "pdd", Kind: MediaSeries, Title: "黑镜：圣诞特别篇", OriginalTitle: "Black Mirror: White Christmas"}
		film := MediaCard{ID: "catalog:film", SourceID: "pdd", Kind: MediaMovie, Title: "黑镜：潘达斯奈基", OriginalTitle: "Black Mirror: Bandersnatch"}
		w.searchQuery.Set("黑镜")
		tt.Frame()
		results := []MediaCard{seasons[0], seasons[6], seasons[1], seasons[2], seasons[3], seasons[5], seasons[4], special, film}
		nextCatalogCall(t, f.requests).reply <- CatalogPage{Items: results}
		waitUntilWelcome(t, tt, func() bool { return tt.HasText(film.Title) }, "search results")
		if !tt.HasExactText("Poster Title 黑镜") || !tt.HasExactText("Poster Title "+special.Title) {
			t.Fatalf("expected a series poster and a separate special: %v", tt.Texts())
		}
		for _, card := range seasons {
			if tt.HasText("Poster Title " + card.Title) {
				t.Errorf("season still has its own poster: %s", card.Title)
			}
		}
		listings := CatalogSeriesListings(results, seasons[0].ID)
		for i, season := range seasons {
			if ids := listings[i+1]; len(ids) != 1 || ids[0] != season.CatalogItemID {
				t.Fatalf("season %d discovered as %v, want %s", i+1, ids, season.CatalogItemID)
			}
		}
		if err := tt.Click("Poster Title 黑镜"); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		req := nextCatalogCall(t, f.detailsRequested)
		if req.id != seasons[0].ID {
			t.Fatalf("opened %s instead of the first season", req.id)
		}
		req.reply <- CatalogDetailPage{Detail: MediaDetail{MediaCard: seasons[0], Seasons: []Season{{Number: 1, Episodes: []Episode{{EpisodeNum: 1, SeasonNum: 1, Title: "Opening"}}}}}, DefaultSeason: 1}
		waitUntilWelcome(t, tt, func() bool { return tt.HasText("Opening") }, "first season")
		seventh := i18n.Tf("welcome.detail.seasonNum", map[string]any{"num": 7})
		if err := tt.Click(seventh); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		if req := nextCatalogCall(t, f.detailsRequested); req.id != seasons[6].ID || req.season != 0 {
			t.Fatalf("season 7 opened route %s season %d", req.id, req.season)
		}
	})
	t.Run("user opens a series once and can still select its separately listed second part", func(t *testing.T) {
		// Given a series, two split parts, a special and a movie at one source.
		w, f, tt := catalogFixture(t, 1280, []CatalogSource{catalogFixtureSource("A", "anim")}, nil)
		_ = nextCatalogCall(t, f.requests)
		root := MediaCard{ID: "catalog:first", SourceID: "A", Kind: MediaSeries, Title: "北境：归途", Year: 2021}
		p1, p2, third, ova, movie := root, root, root, root, root
		p1.ID, p1.Title, p1.Year = "catalog:second", "北境 II 归途 Part.1", 2023
		p2.ID, p2.Title, p2.Year = "catalog:later", "北境 第二季 归途 Part 2", 2024
		third.ID, third.Title, third.Year = "catalog:third", "北境Ⅲ 归途", 2026
		ova.ID, ova.Title = "catalog:ova", "北境：归途 OVA"
		movie.ID, movie.Title, movie.Kind = "catalog:movie", "北境：归途 剧场版", MediaMovie
		for _, c := range []MediaCard{root, p1, p2, third} {
			f.details[c.ID] = &MediaDetail{MediaCard: c}
		}
		// When searching by the unqualified series name.
		w.searchQuery.Set("北境")
		tt.Frame()
		req := nextCatalogCall(t, f.requests)
		req.reply <- CatalogPage{Items: []MediaCard{third, p2, root, p1, ova, movie}}
		waitUntilWelcome(t, tt, func() bool { return tt.HasText(movie.Title) }, "full results")
		// Then only the main show, OVA and movie are visible. Original IDs still open.
		if !tt.HasText(root.Title) || !tt.HasText(ova.Title) || tt.HasText(third.Title) || tt.HasText(p1.Title) || tt.HasText(p2.Title) {
			t.Fatalf("unexpected search wall: %v", tt.Texts())
		}
		if err := tt.Click(root.Title); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		detail := nextCatalogCall(t, f.detailsRequested)
		if detail.id != root.ID {
			t.Fatal("wrong default", detail.id)
		}
		detail.reply <- CatalogDetailPage{Detail: MediaDetail{MediaCard: root, Seasons: []Season{{Number: 1, Episodes: []Episode{{EpisodeNum: 1, SeasonNum: 1, Title: "Opening"}}}, {Number: 2, CatalogUnloaded: true, ExternalIDs: map[string]string{"douban": "2"}}, {Number: 3, CatalogUnloaded: true}}}, DefaultSeason: 1}
		waitUntilWelcome(t, tt, func() bool { return tt.HasText("Opening") }, "first season")
		tab := i18n.Tf("welcome.detail.seasonNum", map[string]any{"num": 2})
		if err := tt.Click(tab); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		next := nextCatalogCall(t, f.detailsRequested)
		next.reply <- CatalogDetailPage{Detail: MediaDetail{MediaCard: root, Seasons: []Season{{Number: 1}, {Number: 2, DisplayTitle: p1.Title, Episodes: []Episode{{EpisodeNum: 1, SeasonNum: 2, Title: "Middle"}}}, {Number: 3, CatalogUnloaded: true}}}, DefaultSeason: 1}
		waitUntilWelcome(t, tt, func() bool { return tt.HasText("Middle") }, "second season")
		label := i18n.Tf("welcome.detail.partNum", map[string]any{"num": 2})
		firstPart := i18n.Tf("welcome.detail.partNum", map[string]any{"num": 1})
		if tt.HasText("Series entries") || tt.HasText(label) {
			t.Fatalf("expected a single row of season tabs, got %v", tt.Texts())
		}
		if err := tt.Click(firstPart); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		if err := tt.Click(label); err != nil {
			t.Fatalf("missing part picker: %v", err)
		}
		tt.Frame()
		if got := nextCatalogCall(t, f.detailsRequested).id; got != p2.ID {
			t.Errorf("part 2 opened %s", got)
		}
	})
	t.Run("user switches seasons in a single strip even when each entry only knows its local season one", func(t *testing.T) {
		// Given three seasons with separate listings for the first two seasons' later parts.
		w, f, tt := catalogFixture(t, 1200, []CatalogSource{catalogFixtureSource("A", "anim")}, nil)
		_ = nextCatalogCall(t, f.requests)
		var cards []MediaCard
		for i, title := range []string{"北境", "北境 Part 2", "北境 第二季 Part 1", "北境 第二季 Part 2", "北境 第三季"} {
			c := MediaCard{ID: "catalog:" + title, SourceID: "A", Kind: MediaSeries, Title: title, Year: 2021 + i}
			cards = append(cards, c)
			f.details[c.ID] = &MediaDetail{MediaCard: c}
		}
		w.searchQuery.Set("北境")
		tt.Frame()
		nextCatalogCall(t, f.requests).reply <- CatalogPage{Items: cards}
		waitUntilWelcome(t, tt, func() bool { return tt.HasText("Poster Title 北境") }, "series result")
		season := func(n int) string { return i18n.Tf("welcome.detail.seasonNum", map[string]any{"num": n}) }
		part := func(n int) string { return i18n.Tf("welcome.detail.partNum", map[string]any{"num": n}) }
		click := func(label string) {
			t.Helper()
			if err := tt.Click(label); err != nil {
				t.Fatal(err)
			}
			tt.Frame()
		}
		load := func(i, active int, episode string) {
			t.Helper()
			request := nextCatalogCall(t, f.detailsRequested)
			if request.id != cards[i].ID || request.season != 0 {
				t.Fatalf("unexpected route %s, season %d", request.id, request.season)
			}
			local := Season{Number: 1, Episodes: []Episode{{EpisodeNum: 1, SeasonNum: 1, Title: episode}}}
			request.reply <- CatalogDetailPage{
				Detail: MediaDetail{MediaCard: cards[i], Seasons: []Season{local}}, DefaultSeason: 1,
			}
			waitUntilWelcome(t, tt, func() bool { return tt.HasText(episode) }, "loaded "+episode)
			// Then all season labels are on the original strip, above the episodes.
			strip, exists := tt.Find("Detail Season Tabs Strip")
			if !exists || tt.HasText("Series entries") {
				t.Fatalf("unexpected season controls %v", tt.Texts())
			}
			for n := 1; n <= 3; n++ {
				r, ok := tt.Find(season(n))
				if !ok || r.Y < strip.Y-1 || r.Y+r.H > strip.Y+strip.H+1 {
					t.Fatalf("season %d missing from original strip %v", n, tt.Texts())
				}
			}
			bar, ok := tt.Find("Detail Season Tabs Active Bar")
			current, _ := tt.Find(season(active))
			if !ok || bar.X < current.X-1 || bar.X > current.X+current.W {
				t.Fatalf("season %d not selected: %v, %v", active, bar, current)
			}
		}
		// When switching across seasons and parts, then each original listing remains reachable.
		click("北境")
		load(0, 1, "Opening")
		if tt.HasText(part(2)) {
			t.Fatal("part options should be collapsed")
		}
		click(season(2))
		load(2, 2, "Middle")
		// The part selector stays beside the scrollable tabs, even on a phone.
		tt.Resize(390, 900)
		tt.Frame()
		strip, _ := tt.Find("Detail Season Tabs Strip")
		picker, ok := tt.Find(part(1))
		if !ok || picker.X < strip.X+strip.W-1 || picker.X+picker.W > 390 || picker.Y+picker.H < strip.Y || picker.Y > strip.Y+strip.H {
			t.Fatalf("part menu %v must share the season row %v", picker, strip)
		}
		tt.Resize(1200, 900)
		tt.Frame()
		click(part(1))
		click(part(2))
		load(3, 2, "Second half")
		click(season(3))
		load(4, 3, "Finale")
		if tt.HasText(part(1)) || tt.HasText(part(2)) || tt.HasText(i18n.T("welcome.detail.mainEntry")) {
			t.Fatal("unexpected part control on an unsplit season")
		}
		click(season(1))
		load(0, 1, "Opening")
		click(i18n.T("welcome.detail.mainEntry"))
		click(part(2))
		load(1, 1, "Later")
	})
	t.Run("user resumes a later season from a series search", func(t *testing.T) {
		// Given an in-progress season and a first season.
		w, f, tt := catalogFixture(t, 1024, []CatalogSource{catalogFixtureSource("A", "anim")}, nil)
		_ = nextCatalogCall(t, f.requests)
		base := MediaCard{ID: "catalog:one", SourceID: "A", Kind: MediaSeries, Title: "北境", Year: 2021}
		next := base
		next.ID, next.Title, next.Year, next.Position, next.ProgressDur = "catalog:two", "北境 第二季", 2023, time.Minute, 20*time.Minute
		f.details[next.ID] = &MediaDetail{MediaCard: next}
		// When the user opens the one visible title.
		w.searchQuery.Set("北境")
		tt.Frame()
		nextCatalogCall(t, f.requests).reply <- CatalogPage{Items: []MediaCard{base, next}}
		waitUntilWelcome(t, tt, func() bool { return tt.HasText("Poster Title " + base.Title) }, "series result")
		if err := tt.Click(base.Title); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		// Then the selected source retains its own identity.
		if got := nextCatalogCall(t, f.detailsRequested).id; got != next.ID {
			t.Errorf("opened %s instead of in-progress entry", got)
		}
	})
}

func TestSeriesSearchSafety(t *testing.T) {
	t.Run("user keeps recent progress when the saved card lacks the current source category", func(t *testing.T) {
		// Given older checkpoints in two seasons with series-wide names and no category.
		first := MediaCard{ID: "catalog:1", SourceID: "A", Title: "北境", OriginalTitle: "North", Year: 2021, Kind: MediaSeries, Position: time.Minute, LastPlayedAt: time.Unix(10, 0)}
		third := first
		third.ID, third.Year, third.OriginalTitle, third.LastPlayedAt = "catalog:3", 2026, "North Season 3", time.Unix(20, 0)
		current := []MediaCard{first, first, third}
		current[1].ID, current[1].Title, current[1].OriginalTitle, current[1].Year = "catalog:2", "北境 第二季", "North Season 2", 2024
		current[2].Title = "北境Ⅲ"
		for i := range current {
			current[i].Position = 0
			current[i].PluginLibrary = &vfs.PluginClassification{Categories: []vfs.PluginLibraryField{{ID: "anime"}}}
		}
		wall := catalogWall{items: current}
		for _, tc := range []struct{ query, id string }{{"北境", third.ID}, {"北境 第二季", current[1].ID}} {
			// When searching by name or by a specific season.
			cards, _ := mergeCatalogCards(append([]MediaCard{first, third}, current...))
			got := wall.groupSearchSeries(cards, tc.query)
			// Then the named season wins, otherwise the latest in-progress entry wins.
			if len(got) != 1 || got[0].ID != tc.id || got[0].Title != first.Title {
				t.Errorf("query %q returned %d entries, first %q, expected %q", tc.query, len(got), got[0].ID, tc.id)
			}
		}
	})
	t.Run("user keeps ambiguous shows and conflicting series separately accessible", func(t *testing.T) {
		// Given distinct adaptations which share a localized title.
		first := MediaCard{ID: "catalog:1", SourceID: "A", Title: "北境", OriginalTitle: "North", Year: 2021, Kind: MediaSeries, ExternalIDs: map[string]string{"tmdb": "101"}, Countries: []string{"Japan"}}
		for _, c := range []MediaCard{
			{Title: "北境", Year: 2025},
			{Title: "北境 第二季", Year: 1990},
			{Title: "北境 第二季", OriginalTitle: "South"},
			{Title: "北境 第二季", Countries: []string{"France"}},
			{Title: "北境 第二季", OriginalTitle: "North Season 2", ExternalIDs: map[string]string{"tmdb": "102"}},
			{Title: "北境 第二季 国语版"},
		} {
			c.ID, c.SourceID, c.Kind = "catalog:2", first.SourceID, MediaSeries
			// When displaying both results, then neither is swallowed.
			var wall catalogWall
			if got := wall.groupSearchSeries([]MediaCard{first, c}, "北境"); len(got) != 2 {
				t.Errorf("lost %q year=%d original=%q countries=%v ids=%v", c.Title, c.Year, c.OriginalTitle, c.Countries, c.ExternalIDs)
			}
		}
	})
	t.Run("user finds the same series across regions when its show ID matches", func(t *testing.T) {
		first := MediaCard{ID: "catalog:1", SourceID: "A", Title: "North Series 1", Year: 2021, Kind: MediaSeries, Countries: []string{"IE", "GB"}, ExternalIDs: map[string]string{"tvdb": "101"}}
		later := MediaCard{ID: "catalog:2", SourceID: "A", Title: "North Season 2", Year: 2024, Kind: MediaSeries, Countries: []string{"US"}, ExternalIDs: map[string]string{"tvdb": "101"}}
		for _, tc := range []struct {
			name      string
			countries []string
			ids       map[string]string
			want      int
		}{
			{"shared show ID", later.Countries, later.ExternalIDs, 1},
			{"one overlapping country", []string{"US", "GB"}, nil, 1},
			{"only the displayed title matches", later.Countries, nil, 2},
		} {
			t.Run(tc.name, func(t *testing.T) {
				card := later
				card.Countries, card.ExternalIDs = tc.countries, tc.ids
				var wall catalogWall
				if got := wall.groupSearchSeries([]MediaCard{first, card}, "North"); len(got) != tc.want {
					t.Errorf("got %d posters, want %d", len(got), tc.want)
				}
			})
		}
	})
	t.Run("user sees a season title only once even with a Roman numeral inside the title", func(t *testing.T) {
		// Given matching series and season names with different punctuation.
		title := "北境 II 归途 Part 2"
		// When the user opens the season, then the full name isn't repeated.
		if got := ResolveSeasonTitle("北境：归途", title, 2); got != title {
			t.Errorf("duplicate heading %q", got)
		}
	})
}
