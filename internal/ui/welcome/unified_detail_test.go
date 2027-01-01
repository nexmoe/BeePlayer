package welcome

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/i18n"
)

// surface: iPhone native detail view
func TestUnifiedDetailSeason(t *testing.T) {
	t.Run("user sees only the selected season's artwork progress on an indexed series", func(t *testing.T) {
		// Given a completed first season and a second season missing episode artwork.
		d := &MediaDetail{MediaCard: MediaCard{ID: "indexed", Kind: MediaSeries, Title: "Night Train"}, ScrapeState: DetailScraped, Seasons: []Season{
			{Number: 1, Episodes: []Episode{{ID: "first", SeasonNum: 1, EpisodeNum: 1, StillKey: "still", Title: "Arrival"}}},
			{Number: 2, Episodes: []Episode{{ID: "second", SeasonNum: 2, EpisodeNum: 1, Title: "Departure"}}},
		}}
		w := New(WelcomeDeps{Library: &stubLibrary{details: map[string]*MediaDetail{d.ID: d}}})
		tt := ui.NewTester(w.View(), 402, 874)
		defer tt.Close()
		defer w.Close()
		tt.Frame()
		// When the user opens the series and switches to the second season.
		w.OpenDetail(d.ID)
		tt.Frame()
		tt.Advance(500 * time.Millisecond)
		count := func(found int) string {
			return i18n.Tf("welcome.detail.episodeArtwork", map[string]any{"found": found, "total": 1})
		}
		if tt.HasText(count(1)) || tt.HasText(i18n.T("welcome.detail.scrapeDone")) || tt.HasExactText(i18n.T("welcome.detail.scrapeRetry")) {
			t.Errorf("first season should hide complete artwork status: %v", tt.Texts())
		}
		barBefore := findUnclipped(t, tt, "Detail Season Tabs Active Bar")
		stripBefore := findUnclipped(t, tt, "Detail Season Tabs Strip")
		if gap := (stripBefore.Y + stripBefore.H) - (barBefore.Y + barBefore.H); gap < 0 || gap > 2.0 {
			t.Errorf("expected Detail Season Tabs Active Bar flush on bottom hairline of strip: barBottom=%.1f stripBottom=%.1f gap=%.1f",
				barBefore.Y+barBefore.H, stripBefore.Y+stripBefore.H, gap)
		}
		tab2Name := i18n.Tf("welcome.detail.seasonNum", map[string]any{"num": 2})
		tab2Rect := findUnclipped(t, tt, tab2Name)
		if err := tt.Click(tab2Name); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		tt.Advance(60 * time.Millisecond)
		barMid := findUnclipped(t, tt, "Detail Season Tabs Active Bar")
		if barMid.X <= barBefore.X+1 || barMid.X >= tab2Rect.X-1 {
			t.Errorf("expected Detail Season Tabs Active Bar to animate mid-flight between season 1 and 2: before=%.1f mid=%.1f target=%.1f",
				barBefore.X, barMid.X, tab2Rect.X)
		}
		tt.Advance(400 * time.Millisecond)
		barAfter := findUnclipped(t, tt, "Detail Season Tabs Active Bar")
		if barAfter.X <= barBefore.X {
			t.Errorf("expected Detail Season Tabs Active Bar to slide right on season switch: before=%.1f after=%.1f", barBefore.X, barAfter.X)
		}
		tab2Settled := findUnclipped(t, tt, tab2Name)
		if diff := barAfter.X - tab2Settled.X; diff < -0.5 || diff > 0.5 {
			t.Errorf("expected settled Detail Season Tabs Active Bar X (%.1f) to align with tab 2 X (%.1f)", barAfter.X, tab2Settled.X)
		}
		if diff := barAfter.W - tab2Settled.W; diff < -0.5 || diff > 0.5 {
			t.Errorf("expected settled Detail Season Tabs Active Bar W (%.1f) to match tab 2 W (%.1f)", barAfter.W, tab2Settled.W)
		}
		// Then only the second season contributes to the missing-artwork count.
		if !tt.HasText(count(0)) || tt.HasText(count(1)) {
			t.Errorf("second season should report exactly one missing still: %v", tt.Texts())
		}
		assertReactiveClean(t, tt)
	})

	t.Run("season tab underline keeps animating even when dataRev rebuilds detail view on switch", func(t *testing.T) {
		d := &MediaDetail{MediaCard: MediaCard{ID: "rebuilt-series", Kind: MediaSeries, Title: "Rebuilt Show"}, ScrapeState: DetailScraped, Seasons: []Season{
			{Number: 1, Episodes: []Episode{{ID: "s1e1", SeasonNum: 1, EpisodeNum: 1, StillKey: "s1", Title: "One"}}},
			{Number: 2, Episodes: []Episode{{ID: "s2e1", SeasonNum: 2, EpisodeNum: 1, StillKey: "s2", Title: "Two"}}},
			{Number: 3, Episodes: []Episode{{ID: "s3e1", SeasonNum: 3, EpisodeNum: 1, StillKey: "s3", Title: "Three"}}},
		}}
		w := New(WelcomeDeps{Library: &stubLibrary{details: map[string]*MediaDetail{d.ID: d}}})
		tt := ui.NewTester(w.View(), 1080, 800)
		defer tt.Close()
		defer w.Close()
		tt.Frame()
		w.OpenDetail(d.ID)
		tt.Frame()
		tt.Advance(500 * time.Millisecond)

		barBefore := findUnclipped(t, tt, "Detail Season Tabs Active Bar")
		tab3Name := i18n.Tf("welcome.detail.seasonNum", map[string]any{"num": 3})
		tab3Rect := findUnclipped(t, tt, tab3Name)

		// Click Season 3 and immediately trigger a full detail rebuild (mirroring catalog.ensureSeason / dataRev).
		if err := tt.Click(tab3Name); err != nil {
			t.Fatal(err)
		}
		w.Refresh()
		tt.Frame()
		tt.Advance(60 * time.Millisecond)

		barMid := findUnclipped(t, tt, "Detail Season Tabs Active Bar")
		if barMid.X <= barBefore.X+1 || barMid.X >= tab3Rect.X-1 {
			t.Errorf("expected underline to keep sliding across detail rebuild: before=%.1f mid=%.1f target=%.1f",
				barBefore.X, barMid.X, tab3Rect.X)
		}
		tt.Advance(400 * time.Millisecond)
		barAfter := findUnclipped(t, tt, "Detail Season Tabs Active Bar")
		tab3Settled := findUnclipped(t, tt, tab3Name)
		if diff := barAfter.X - tab3Settled.X; diff < -0.5 || diff > 0.5 {
			t.Errorf("expected settled bar X (%.1f) to align with season 3 tab X (%.1f)", barAfter.X, tab3Settled.X)
		}
		assertReactiveClean(t, tt)
	})
}

func TestUnifiedDownloadSelection(t *testing.T) {
	t.Run("user gets the selected film file even if a menu refresh reorders or removes versions", func(t *testing.T) {
		// Given a remote film with a downloadable edition and a manifest.
		w := New(WelcomeDeps{Downloads: &stubDownloads{}})
		defer w.Close()
		versions := []MediaVersion{
			{ID: "manifest", SourceID: "server", Path: "live.m3u8", PlayURL: "beeplayer-file:adaptive"},
			{ID: "file", SourceID: "server", Path: "night.mp4", PlayURL: "beeplayer-file:night"},
		}
		d := &MediaDetail{MediaCard: MediaCard{Kind: MediaMovie, Title: "Night Train"}, Versions: versions}
		// When a choice is pinned after a refresh.
		w.detailVersion.Set("file")
		req, ok := w.selectedDownload(d, nil, "")
		if !ok || req.raw != versions[1].PlayURL || req.name != versions[1].Path {
			t.Fatal("wrong movie choice")
		}
		// Then a disappeared selection and a manifest are both unavailable.
		for _, pin := range []string{"gone", "manifest"} {
			w.detailVersion.Set(pin)
			if _, ok := w.selectedDownload(d, nil, ""); ok {
				t.Errorf("invalid choice %q", pin)
			}
		}
	})

	t.Run("user can download a different edition without replacing the saved episode", func(t *testing.T) {
		// Given two versions, with the first already saved.
		w := New(WelcomeDeps{Downloads: &stubDownloads{}})
		defer w.Close()
		d := &MediaDetail{MediaCard: MediaCard{ID: "series", Kind: MediaSeries, Title: "Show"}}
		ep := Episode{IsOffline: true, Versions: []MediaVersion{
			{ID: "a", SourceID: "server", Label: "A", Path: "one.mp4", IsLocalCopy: true, PlayURL: "beeplayer-file:one"},
			{ID: "b", SourceID: "server", Label: "B", Path: "two.mp4", PlayURL: "beeplayer-file:two"},
		}}
		// When choosing the second version.
		w.episodeRoute.Set(catalogChoiceKey(ep.Versions[1], true))
		req, ok := w.selectedDownload(d, &ep, "S01E01")
		// Then only that version is offered. A missing route cannot fall back to another.
		if !ok || req.raw != ep.Versions[1].PlayURL || req.name != "two.mp4" {
			t.Errorf("second version should be downloadable: %+v", req)
		}
		for _, pin := range []string{"", catalogChoiceKey(ep.Versions[0], true), "gone"} {
			w.episodeRoute.Set(pin)
			if _, ok := w.selectedDownload(d, &ep, "S01E01"); ok {
				t.Error("unexpected download for saved or missing route")
			}
		}
	})
}
