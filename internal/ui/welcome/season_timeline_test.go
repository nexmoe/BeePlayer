package welcome

import (
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/vfs"
)

func TestSeasonBroadcastTimeline(t *testing.T) {
	t.Run("user sees the prologue, mid-season special and OVA in broadcast order without renumbering the series", func(t *testing.T) {
		// Given a gap in playable episodes and two available extras.
		season := Season{Number: 2, CombinedParts: true, Episodes: []Episode{
			{ID: "prologue", SeasonNum: 2, Special: true, Title: "序章", AirDate: "2024-01-01", Watched: true},
			{ID: "one", SeasonNum: 2, EpisodeNum: 1, Title: "起点", AirDate: "2024-01-08", Watched: true},
			{ID: "two", SeasonNum: 2, EpisodeNum: 2, Title: "终点", AirDate: "2024-01-22"},
			{ID: "ova", SeasonNum: 2, Special: true, Title: "番外", AirDate: "2024-04-01"},
		}, UnavailableSpecials: []vfs.CatalogSpecial{{Name: "幕间", AirDate: "2024-01-15"}}}
		// When opening a series and looking at its single season tab.
		cfg, hist, lib, srcs, dls := makeFullFixture(t)
		detail := &MediaDetail{MediaCard: MediaCard{ID: "show", Kind: MediaSeries, Title: "北境"}, Seasons: []Season{season}}
		lib.details[detail.ID] = detail
		w := New(WelcomeDeps{Config: cfg, History: hist, Library: lib, Sources: srcs, Downloads: dls})
		tt := ui.NewTester(w.View(), 1580, 1000)
		defer tt.Close()
		tt.Frame()
		w.OpenDetail(detail.ID)
		tt.Frame()
		tt.Advance(time.Second)
		// Then the reference-only card is in the right position and excluded from playback.
		li, a := tt.Find("Episode Title S02E01")
		sp, b := tt.Find("Unavailable Special 2024-01-15")
		ri, c := tt.Find("Episode Title S02E02")
		if !a || !b || !c || li.X >= sp.X || sp.X >= ri.X || !tt.HasText("2 + 3 SP") || !tt.HasText(i18n.T("welcome.detail.specialUnavailable")) {
			t.Fatalf("timeline %v %v %v: %v", li, sp, ri, tt.Texts())
		}
		view := season.timeline()
		next, ok := detailSmartTargetEpisodeInSeasons([]Season{*view})
		if !ok || next.ID != "two" || len(season.Episodes) != 4 || view.Episodes[4].ID != "ova" {
			t.Fatal("source mutated or resume skipped a regular episode")
		}
		view.Episodes[3].Watched = true
		next, ok = detailSmartTargetEpisodeInSeasons([]Season{*view})
		if !ok || next.ID != "ova" {
			t.Fatal("missing extra after the finale")
		}
	})
	t.Run("user keeps unnumbered daily entries in source order", func(t *testing.T) {
		// Given an ordinary series without specials, when opening it, then the listing is unchanged.
		season := Season{Episodes: []Episode{{ID: "one"}, {ID: "two"}}}
		if season.tabCount() != "2" || !slices.EqualFunc(season.timeline().Episodes, season.Episodes, func(a, b Episode) bool { return a.ID == b.ID }) {
			t.Fatal("daily listing changed")
		}
	})
}
