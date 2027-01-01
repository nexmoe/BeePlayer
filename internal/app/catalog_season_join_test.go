package app

import (
	"fmt"
	"reflect"
	"testing"

	"github.com/nexmoe/BeePlayer/internal/vfs"
)

// These catalog contract cases cover inconsistent combinations of numbering,
// presentation order and missing dates that a single live feed can't supply.
func TestCatalogSeasonJoin(t *testing.T) {
	part := func(title, id string, numbers ...int) vfs.CatalogDetail {
		d := vfs.CatalogDetail{Card: vfs.CatalogCard{ID: id, MediaKind: "series"}}
		d.Card.Title = title
		for i, n := range numbers {
			d.Episodes = append(d.Episodes, vfs.CatalogEpisode{
				Path: fmt.Sprintf("%s/route-%d", id, i), Name: fmt.Sprintf("第%02d集", n), Season: 1, Episode: n,
			})
		}
		return d
	}

	t.Run("user sees one season and resumes the same route after a part restarts at episode one", func(t *testing.T) {
		// Given a prologue, restarted numbers, a late-listed recap and an unavailable OVA.
		one := part("北境 第二季 Part 1", "one", 0, 1, 2)
		two := part("北境 第二季 Part 2", "two", 1, 2)
		two.Episodes[0].Sources = []string{"Original", "Backup"}
		two.Episodes = append(two.Episodes, vfs.CatalogEpisode{Name: "SP", Path: "two/sp", AirDate: "2024-04-10"})
		for i, date := range []string{"2023-07-02", "2023-07-09", "2023-07-16"} {
			one.Episodes[i].AirDate = date
		}
		two.Episodes[0].AirDate, two.Episodes[1].AirDate = "2024-04-07", "2024-04-14"
		notice := vfs.CatalogSpecial{Name: "OVA", AirDate: "2024-04-18"}
		two.Seasons = []vfs.CatalogSeason{{Number: 1, EpisodeCount: 2, UnavailableSpecials: []vfs.CatalogSpecial{notice}}}
		// When opening the whole season.
		d, ok := joinCatalogSeason(2, []vfs.CatalogDetail{one, two})
		// Then only playable rows count and the special plays between regular episodes.
		if !ok || d.DefaultSeason != 2 || len(d.Seasons) != 1 || len(d.Episodes) != 6 {
			t.Fatalf("joined detail: %+v", d)
		}
		s := d.Seasons[0]
		if s.Number != 2 || !s.Loaded || !s.CombinedParts || s.DisplayTitle != "北境 第二季" || s.EpisodeCount != 6 ||
			!reflect.DeepEqual(s.UnavailableSpecials, []vfs.CatalogSpecial{notice}) {
			t.Fatalf("season: %+v", s)
		}
		for i, path := range []string{"one/route-0", "one/route-1", "one/route-2", "two/route-0", "two/sp", "two/route-1"} {
			ep := d.Episodes[i]
			n := []int{0, 1, 2, 3, 0, 4}[i]
			if ep.Season != 2 || ep.Path != path || ep.Episode != n || ep.Special != (n == 0) {
				t.Errorf("row %d: %+v", i, ep)
			}
		}
		if ep := d.Episodes[3]; ep.Name != "第03集" || ep.AirDate != "2024-04-07" || !reflect.DeepEqual(ep.Sources, two.Episodes[0].Sources) {
			t.Fatalf("renumbered route: %+v", ep)
		}
		d.Episodes[3].Sources[0], s.UnavailableSpecials[0].Name = "", ""
		if two.Episodes[0].Episode != 1 || two.Episodes[0].Name != "第01集" || two.Episodes[0].Sources[0] != "Original" ||
			two.Seasons[0].UnavailableSpecials[0] != notice || one.Episodes[0].Special {
			t.Fatal("the provider's original detail changed")
		}
	})

	t.Run("user keeps season-wide numbers and finds the undated recap after episode eighteen", func(t *testing.T) {
		// Given two parts where the second continues the first and a recap was listed last.
		one := part("星海", "one", 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12)
		two := part("星海 Part 2", "two", 13, 14, 15, 16, 17, 18, 19)
		two.Episodes = append(two.Episodes, vfs.CatalogEpisode{Name: "第18.5话", Path: "two/recap"})
		// When opening this season.
		d, ok := joinCatalogSeason(1, []vfs.CatalogDetail{one, two})
		// Then the recap has its own slot, without advancing the next episode.
		if !ok || len(d.Episodes) != 20 || d.Episodes[17].Episode != 18 || d.Episodes[18].Path != "two/recap" ||
			!d.Episodes[18].Special || d.Episodes[19].Episode != 19 || d.Episodes[19].Name != "第19集" {
			t.Fatalf("recap order: %+v", d.Episodes)
		}
	})

	t.Run("user can open part two alone before loading a season with already continuous numbering", func(t *testing.T) {
		// Given a later part in descending order with no episode fields, and a localized first part.
		one := part("The North II: Homecoming Part 1", "one", 1, 2)
		two := part("The North II: Homecoming Part 2", "two", 4, 3)
		two.Episodes[0].Episode, two.Episodes[1].Episode = 0, 0
		// When opening the later part and then joining both.
		later, ok := joinCatalogSeason(2, []vfs.CatalogDetail{two})
		if !ok || len(later.Episodes) != 2 || later.Episodes[0].Episode != 3 || later.Episodes[1].Episode != 4 {
			t.Fatalf("standalone part: %+v", later)
		}
		d, ok := joinCatalogSeason(2, []vfs.CatalogDetail{one, later})
		// Then the title keeps its original spelling and the episode number and route are unchanged.
		if !ok || d.Seasons[0].DisplayTitle != "The North II: Homecoming" || len(d.Episodes) != 4 ||
			d.Episodes[2].Episode != 3 || d.Episodes[2].Path != "two/route-1" {
			t.Fatalf("joined part: %+v", d)
		}
	})

	t.Run("user keeps descriptive episode names when the provider sends no episode numbers", func(t *testing.T) {
		// Given a season with no numeric metadata and a zero-labelled episode listed last.
		one := part("北境", "one")
		one.Episodes = []vfs.CatalogEpisode{
			{Name: "初雪", Path: "a"}, {Name: "暴风", Path: "b"}, {Name: "第0集 · 归来", Path: "c"},
		}
		// When opening the season on its own.
		d, ok := joinCatalogSeason(1, []vfs.CatalogDetail{one})
		// Then an unnumbered first episode is still a regular, and the explicit prologue plays first.
		if !ok || len(d.Episodes) != 3 || d.Seasons[0].CombinedParts || d.Episodes[0].Path != "c" ||
			!d.Episodes[0].Special || d.Episodes[1].Name != "初雪" || d.Episodes[1].Episode != 1 || d.Episodes[2].Episode != 2 {
			t.Fatalf("unnumbered episodes: %+v", d)
		}
	})

	t.Run("user sees consecutive regular numbers when a plugin counts the special as a playlist position", func(t *testing.T) {
		// Given explicit episode labels with an SP and a prologue carrying ordinary playlist positions.
		one := part("星海 Part 1", "one", 1, 2, 3, 4)
		for i, name := range []string{"第0集", "第1集", "SP", "第2集"} {
			one.Episodes[i].Name = name
		}
		two := part("星海 Part 2", "two", 1)
		two.Episodes[0].Name = "EP01 · 返航"
		// When opening both parts.
		d, ok := joinCatalogSeason(1, []vfs.CatalogDetail{one, two})
		// Then the specials keep their positions but do not advance regular numbering.
		if !ok || len(d.Episodes) != 5 || d.Episodes[4].Name != "EP03 · 返航" {
			t.Fatalf("numbered playlist: %+v", d)
		}
		for i, n := range []int{0, 1, 0, 2, 3} {
			if ep := d.Episodes[i]; ep.Episode != n || ep.Special != (n == 0) {
				t.Errorf("row %d: %+v", i, ep)
			}
		}
	})

	t.Run("user sees a dated split even if an unmarked first listing is much longer", func(t *testing.T) {
		// Given an unmarked first part, a short new part and the same announcement in both.
		one := part("星海", "one", 1, 2, 3, 4)
		two := part("星海 Part 2", "two", 1)
		one.Episodes[3].AirDate, two.Episodes[0].AirDate = "2023-06-30", "2024-01-01"
		notice := vfs.CatalogSpecial{Name: "OVA", AirDate: "2023-07-01"}
		one.Seasons = []vfs.CatalogSeason{{Number: 1, UnavailableSpecials: []vfs.CatalogSpecial{notice}}}
		two.Seasons = one.Seasons
		// When loading the later broadcast.
		d, ok := joinCatalogSeason(1, []vfs.CatalogDetail{one, two})
		// Then the new episode is included and the announcement appears only once.
		if !ok || len(d.Episodes) != 5 || d.Episodes[4].Episode != 5 ||
			!reflect.DeepEqual(d.Seasons[0].UnavailableSpecials, []vfs.CatalogSpecial{notice}) {
			t.Fatalf("split season: %+v", d)
		}
	})

	t.Run("user sees a fractional special in the right part even when only some dates are known", func(t *testing.T) {
		// Given restarted numbers, a late-listed recap with an absolute number, and one known date.
		one := part("星海 Part 1", "one", 1, 2)
		two := part("星海 Part 2", "two", 1, 2)
		two.Episodes = append(two.Episodes, vfs.CatalogEpisode{Path: "recap", Name: "特别篇 3.5 · 远航", Special: true})
		two.Episodes[0].AirDate = "2024-04-07"
		// When opening both parts.
		d, ok := joinCatalogSeason(1, []vfs.CatalogDetail{one, two})
		// Then the special plays after number three without inventing an air date.
		if !ok || len(d.Episodes) != 5 || d.Episodes[3].Path != "recap" || d.Episodes[3].AirDate != "" || d.Episodes[4].Episode != 4 {
			t.Fatalf("partial dates: %+v", d.Episodes)
		}
	})

	t.Run("user retains separate listings when the episode runs overlap or cannot be joined reliably", func(t *testing.T) {
		// Given listings with duplicate broadcasts, different editions or holes in the run.
		base := part("北境", "one", 1, 2)
		next := part("北境 Part 2", "two", 1, 2)
		dated := part("北境", "dates", 1, 2)
		dated.Episodes[1].AirDate = "2024-01-08"
		older := part("北境 Part 2", "older", 1, 2)
		older.Episodes[0].AirDate = "2024-01-01"
		multi := part("北境 Part 2", "multi", 1, 2)
		multi.Episodes[1].Season = 2
		named, repeated := part("北境", "full", 1, 2), part("北境 Part 2", "dup", 1, 2)
		named.Episodes[1].Name, repeated.Episodes[0].Name = "风暴", "风暴"
		incomplete := part("北境 Part 2", "unfinished", 1, 2)
		incomplete.Seasons = []vfs.CatalogSeason{{Number: 1, EpisodeCount: 3}}
		paged := part("北境 Part 2", "paged", 1, 2)
		paged.NextCursor = "more"
		// The catalog cache drops announcements above its per-season limit.
		announcements := []vfs.CatalogDetail{part("北境 Part 1", "a", 1), part("北境 Part 2", "b", 1)}
		for i := range announcements {
			s := vfs.CatalogSeason{Number: 1}
			for j := range 51 {
				s.UnavailableSpecials = append(s.UnavailableSpecials, vfs.CatalogSpecial{
					Name: fmt.Sprintf("SP %d", 51*i+j), AirDate: "2024-01-01",
				})
			}
			announcements[i].Seasons = []vfs.CatalogSeason{s}
		}
		for _, parts := range [][]vfs.CatalogDetail{
			{base, base}, {base, multi}, {dated, older}, {base, part("北境 Part 2", "two", 1, 3)},
			{base, part("北境 Part 2", "two", 2, 3)}, {base, part("北境 Part 2", "two", 1, 1)},
			{part("北境", "one", 1, 2, 3, 4), next}, {base, part("北境 国语版 Part 2", "two", 1, 2)},
			{base, part("北境 Part 2", "two", 0)}, {base, part("北境 Part 2", "two")},
			{named, repeated}, {base, incomplete}, {base, paged}, announcements, {},
		} {
			// When attempting to form a single season.
			_, ok := joinCatalogSeason(1, parts)
			// Then the source's original listings remain available separately.
			if ok {
				t.Errorf("unsafe merge accepted: %+v", parts)
			}
		}
	})
}

func TestCatalogSpecialLabels(t *testing.T) {
	t.Run("user sees explicit specials and broadcast dates without losing ordinary episodes", func(t *testing.T) {
		// Given mixed provider labels, including words that only start like special markers.
		rows := []vfs.CatalogEpisode{
			{Name: "第00集：序章", Episode: 1}, {Name: "SP02"}, {Name: "OVA 1"}, {Name: "第18.5話"},
			{Name: "特別篇 2024-05-01"}, {Name: "幕间", Special: true}, {Name: "S02E00"},
			{Name: "Episode 10", Episode: 10}, {Name: "Spring"}, {Name: "Oval"}, {Name: "序章"},
			{Name: "2024-02-31"}, {Name: "0 degrees"}, {Name: "Episode 11", Episode: 11},
		}
		// When opening a plugin detail page.
		out := normalizeCatalogSpecials(rows)
		// Then only explicit markers become specials, and no regular numbers are assigned or shifted.
		if len(out) != len(rows) || rows[0].Special || rows[0].Episode != 1 || out[4].AirDate != "2024-05-01" {
			t.Fatalf("normalized labels: %+v", out)
		}
		for i, ep := range out {
			if ep.Special != (i < 7) || ep.Special && ep.Episode != 0 || !ep.Special && !reflect.DeepEqual(ep, rows[i]) {
				t.Errorf("row %d: %+v", i, ep)
			}
		}
	})
}
