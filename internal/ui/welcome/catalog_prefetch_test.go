package welcome

import (
	"context"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/i18n"
)

// Surface: native catalog detail, lifecycle, navigation and season selection.
type prefetchCatalogCall struct {
	ctx     context.Context
	id      string
	active  int
	related []MediaCard
	publish func(MediaDetail)
}

type prefetchCatalogFixture struct {
	*cachedCatalogFixture
	prefetches chan prefetchCatalogCall
}

func newPrefetchCatalogFixture(src CatalogSource) *prefetchCatalogFixture {
	return &prefetchCatalogFixture{
		cachedCatalogFixture: newCachedCatalogFixture(src),
		prefetches:           make(chan prefetchCatalogCall, 16),
	}
}

func openPrefetchCatalog(t *testing.T, f *prefetchCatalogFixture, id string) (*WelcomeWindow, *ui.Tester) {
	t.Helper()
	w := New(WelcomeDeps{Library: f})
	tt := ui.NewTester(w.View(), 390, 844)
	t.Cleanup(tt.Close)
	t.Cleanup(w.Close)
	tt.Frame()
	w.OpenDetail(id)
	tt.Frame()
	tt.Advance(500 * time.Millisecond)
	return w, tt
}

func (f *prefetchCatalogFixture) PrefetchCatalogSeasons(ctx context.Context, id string, active int, related []MediaCard, publish func(MediaDetail)) {
	f.prefetches <- prefetchCatalogCall{
		ctx:     ctx,
		id:      id,
		active:  active,
		related: related,
		publish: publish,
	}
}

func assertNoPrefetchCall(t *testing.T, ch <-chan prefetchCatalogCall, msg string) {
	t.Helper()
	select {
	case req := <-ch:
		t.Fatalf("%s: unexpected prefetch call %+v", msg, req)
	case <-time.After(40 * time.Millisecond):
	}
}

func TestCatalogSeasonPrefetchInitialAndCacheRestore(t *testing.T) {
	t.Run("user can switch seasons while the rest load after the last page", func(t *testing.T) {
		src := catalogFixtureSource("A", "shows")
		f := newPrefetchCatalogFixture(src)
		card := MediaCard{
			ID: "catalog:north", SourceID: src.ID, SourceName: src.Name,
			Kind: MediaSeries, Title: "North", CatalogRevision: src.Revision,
		}
		f.details[card.ID] = &MediaDetail{MediaCard: card}

		w, tt := openPrefetchCatalog(t, f, card.ID)
		req := nextCatalogCall(t, f.detailsRequested)
		if req.id != card.ID || req.season != 0 {
			t.Fatalf("unexpected initial detail request: %+v", req)
		}

		// Deliver batch 1 with NextCursor: prefetch must wait until pagination finishes.
		ep1 := Episode{ID: "s1e1", SeasonNum: 1, EpisodeNum: 1, Title: "S1 Opening", RemotePath: "s1/e1", PlayURL: "play:s1e1"}
		ep2 := Episode{ID: "s1e2", SeasonNum: 1, EpisodeNum: 2, Title: "S1 Second", RemotePath: "s1/e2", PlayURL: "play:s1e2"}
		req.reply <- CatalogDetailPage{
			Detail: MediaDetail{
				MediaCard: card,
				Seasons:   []Season{{Number: 1, NextCursor: "p2", Episodes: []Episode{ep1}}},
			},
			DefaultSeason: 1,
			NextCursor:    "p2",
		}
		page2 := nextCatalogCall(t, f.detailsRequested)
		waitUntilWelcome(t, tt, func() bool { return tt.HasText("S1 Opening") }, "progressive batch 1")
		assertNoPrefetchCall(t, f.prefetches, "prefetch started during pagination")

		// Deliver final batch -> prefetch triggers exactly once.
		baseDet := MediaDetail{
			MediaCard: card,
			Seasons:   []Season{{Number: 1, Episodes: []Episode{ep1, ep2}}},
		}
		page2.reply <- CatalogDetailPage{Detail: baseDet, DefaultSeason: 1}
		waitUntilWelcome(t, tt, func() bool { return tt.HasText("S1 Second") }, "full first season")

		pf := nextCatalogCall(t, f.prefetches)
		if pf.id != card.ID || pf.active != 1 || len(pf.related) != 0 {
			t.Fatalf("unexpected prefetch args: id=%q active=%d related=%d", pf.id, pf.active, len(pf.related))
		}
		if tt.HasText(i18n.T("player.loading")) {
			t.Fatalf("page must not become busy during background prefetch")
		}

		// Repeated dataRev/rev redraws must not trigger another prefetch.
		for range 3 {
			w.Refresh()
			tt.Frame()
		}
		assertNoPrefetchCall(t, f.prefetches, "redraw re-triggered prefetch")

		// Publish #1 adds Season 2 while user is on Season 1.
		s2Ep := Episode{ID: "s2e1", SeasonNum: 2, EpisodeNum: 1, Title: "S2 Arrival", RemotePath: "s2/e1", PlayURL: "play:s2e1"}
		withS2 := baseDet
		withS2.Seasons = []Season{
			baseDet.Seasons[0],
			{Number: 2, Episodes: []Episode{s2Ep}},
		}
		pf.publish(withS2)

		s2Label := i18n.Tf("welcome.detail.seasonNum", map[string]any{"num": 2})
		waitUntilWelcome(t, tt, func() bool { return tt.HasText(s2Label) }, "prefetched season 2 tab")
		if w.detailSeason.Peek() != 1 || !tt.HasText("S1 Opening") || tt.HasText(i18n.T("player.loading")) {
			t.Fatalf("publish #1 disrupted active season 1: season=%d", w.detailSeason.Peek())
		}
		assertNoPrefetchCall(t, f.prefetches, "publish #1 re-triggered prefetch")
		if len(f.detailsRequested) != 0 {
			t.Fatalf("publish #1 caused duplicate foreground load")
		}

		// Switching to already-loaded Season 2 must not cancel prefetch or reload.
		if err := tt.Click(s2Label); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		waitUntilWelcome(t, tt, func() bool { return tt.HasText("S2 Arrival") }, "switched to loaded season 2")
		if pf.ctx.Err() != nil {
			t.Fatalf("switching to already-loaded season cancelled prefetch")
		}
		if len(f.detailsRequested) != 0 {
			t.Fatalf("switching to already-loaded season triggered network load")
		}

		// Publish #2 adds Season 3 while user is viewing Season 2; active must remain Season 2.
		s3Ep := Episode{ID: "s3e1", SeasonNum: 3, EpisodeNum: 1, Title: "S3 Finale", RemotePath: "s3/e1", PlayURL: "play:s3e1"}
		withS3 := withS2
		withS3.Seasons = append(append([]Season(nil), withS2.Seasons...), Season{Number: 3, Episodes: []Episode{s3Ep}})
		pf.publish(withS3)

		s3Label := i18n.Tf("welcome.detail.seasonNum", map[string]any{"num": 3})
		waitUntilWelcome(t, tt, func() bool { return tt.HasText(s3Label) }, "prefetched season 3 tab")
		if w.detailSeason.Peek() != 2 || !tt.HasText("S2 Arrival") {
			t.Fatalf("publish #2 reset active season: got %d", w.detailSeason.Peek())
		}
		if err := tt.Click(s3Label); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		waitUntilWelcome(t, tt, func() bool { return tt.HasText("S3 Finale") }, "switched to loaded season 3")
		if len(f.detailsRequested) != 0 {
			t.Fatalf("switching to prefetched season 3 triggered network load")
		}
		assertNoPrefetchCall(t, f.prefetches, "unexpected extra prefetch")
		assertReactiveClean(t, tt)
	})

	t.Run("user reopens a cached season and gets just one background load", func(t *testing.T) {
		for _, mode := range []string{"memory", "disk"} {
			t.Run(mode, func(t *testing.T) {
				src := catalogFixtureSource("A", "shows")
				f := newPrefetchCatalogFixture(src)
				det := cachedCatalogSeries(src)
				det.CatalogStale = false
				if mode == "memory" {
					f.details[det.ID] = &det
				} else {
					f.details[det.ID] = &MediaDetail{MediaCard: det.MediaCard, RemotePath: det.RemotePath}
					f.cached = CatalogDetailPage{Detail: det, DefaultSeason: det.CatalogDefaultSeason}
				}
				w, tt := openPrefetchCatalog(t, f, det.ID)
				if mode == "disk" {
					_ = nextCatalogCall(t, f.reads)
					waitUntilWelcome(t, tt, func() bool { return tt.HasText("Arrival") }, "disk cache restore")
				}
				pf := nextCatalogCall(t, f.prefetches)
				if pf.id != det.ID || pf.active != 2 || len(pf.related) != 0 {
					t.Fatalf("%s restore prefetch mismatch: id=%q active=%d related=%d", mode, pf.id, pf.active, len(pf.related))
				}
				for range 3 {
					w.Refresh()
					tt.Frame()
				}
				assertNoPrefetchCall(t, f.prefetches, mode+" redraw re-triggered prefetch")

				updated := det
				updated.Seasons = []Season{
					{Number: 1, Episodes: []Episode{{ID: "e1", SeasonNum: 1, EpisodeNum: 1, Title: "S1 Dawn", RemotePath: "s1/e1", PlayURL: "first"}}},
					det.Seasons[1],
				}
				pf.publish(updated)
				// Switching to Season 1 should show S1 Dawn without any network reload.
				s1Label := i18n.Tf("welcome.detail.seasonNum", map[string]any{"num": 1})
				waitUntilWelcome(t, tt, func() bool { return tt.HasText(s1Label) }, "season 1 tab")
				tt.Advance(50 * time.Millisecond)
				if err := tt.Click(s1Label); err != nil {
					t.Fatal(err)
				}
				tt.Frame()
				waitUntilWelcome(t, tt, func() bool { return tt.HasText("S1 Dawn") }, "prefetched season 1 episodes")
				if len(f.detailsRequested) != 0 {
					t.Fatalf("switching to prefetched season 1 issued foreground request")
				}
				assertReactiveClean(t, tt)
			})
		}
	})

	t.Run("user opens a movie or live series without prefetching seasons", func(t *testing.T) {
		for _, tc := range []struct {
			name string
			det  MediaDetail
		}{
			{
				name: "movie",
				det: MediaDetail{
					MediaCard:     MediaCard{ID: "catalog:movie", SourceID: "A", SourceName: "Feed A", Kind: MediaMovie, Title: "Orchard", CatalogRevision: 1, PlayURL: "stream"},
					CatalogCached: true,
				},
			},
			{
				name: "live series",
				det: MediaDetail{
					MediaCard: MediaCard{ID: "catalog:live", SourceID: "A", SourceName: "Feed A", Kind: MediaSeries, Live: true, Title: "Live Feed", CatalogRevision: 1},
					Seasons:   []Season{{Number: 1, Episodes: []Episode{{ID: "l1", SeasonNum: 1, EpisodeNum: 1, Title: "Live Ep", RemotePath: "live/1", PlayURL: "stream"}}}},
				},
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				src := catalogFixtureSource("A", "shows")
				f := newPrefetchCatalogFixture(src)
				if tc.det.Live {
					f.details[tc.det.ID] = &MediaDetail{MediaCard: tc.det.MediaCard}
				} else {
					f.details[tc.det.ID] = &tc.det
				}
				_, tt := openPrefetchCatalog(t, f, tc.det.ID)
				if tc.det.Live {
					req := nextCatalogCall(t, f.detailsRequested)
					req.reply <- CatalogDetailPage{Detail: tc.det, DefaultSeason: 1}
					waitUntilWelcome(t, tt, func() bool { return tt.HasText("Live Ep") }, "live detail loaded")
				}
				assertNoPrefetchCall(t, f.prefetches, tc.name+" triggered prefetch")
			})
		}
	})
}

func TestCatalogSeasonPrefetchSearchRelatedAndLocalSeasonRemap(t *testing.T) {
	t.Run("user keeps the selected episode and resume position when a search result gains seasons", func(t *testing.T) {
		src := catalogFixtureSource("A", "anim")
		f := newPrefetchCatalogFixture(src)
		w := New(WelcomeDeps{Library: f})
		w.pluginSearchDebounce = time.Millisecond
		w.SelectNav(NavAllMedia)
		tt := ui.NewTester(w.View(), 1200, 900)
		defer tt.Close()
		defer w.Close()
		tt.Frame()
		_ = nextCatalogCall(t, f.requests)

		s1 := MediaCard{ID: "catalog:s1", SourceID: src.ID, SourceName: src.Name, CatalogRevision: src.Revision, Kind: MediaSeries, Title: "北境", Year: 2021, ExternalIDs: map[string]string{"tmdb": "101"}}
		s2 := MediaCard{ID: "catalog:s2", SourceID: src.ID, SourceName: src.Name, CatalogRevision: src.Revision, Kind: MediaSeries, Title: "北境 第二季", Year: 2023, Position: 45 * time.Second, ProgressDur: 24 * time.Minute, LastPlayedAt: time.Unix(100, 0), ExternalIDs: map[string]string{"tmdb": "101"}}
		s3 := MediaCard{ID: "catalog:s3", SourceID: src.ID, SourceName: src.Name, CatalogRevision: src.Revision, Kind: MediaSeries, Title: "北境 第三季", Year: 2025, ExternalIDs: map[string]string{"tmdb": "101"}}
		for _, c := range []MediaCard{s1, s2, s3} {
			f.details[c.ID] = &MediaDetail{MediaCard: c}
		}

		w.searchQuery.Set("北境")
		tt.Frame()
		nextCatalogCall(t, f.requests).reply <- CatalogPage{Items: []MediaCard{s1, s2, s3}}
		waitUntilWelcome(t, tt, func() bool { return tt.HasText("Poster Title 北境") }, "grouped search card")

		if err := tt.Click("北境"); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		req := nextCatalogCall(t, f.detailsRequested)
		if req.id != s2.ID {
			t.Fatalf("expected in-progress season 2 card %q, got %q", s2.ID, req.id)
		}

		// Provider initially returns standalone entry as local Season 1 with progress on ep1.
		localEp1 := Episode{ID: "ep-s2-1", SeasonNum: 1, EpisodeNum: 1, Title: "S2 Opening", RemotePath: "s2/ep1", PlayURL: "play:s2e1", Progress: 45 * time.Second, Runtime: 24 * time.Minute}
		localEp2 := Episode{ID: "ep-s2-2", SeasonNum: 1, EpisodeNum: 2, Title: "S2 Next", RemotePath: "s2/ep2", PlayURL: "play:s2e2"}
		req.reply <- CatalogDetailPage{
			Detail: MediaDetail{
				MediaCard:     s2,
				RemotePath:    localEp1.RemotePath,
				ResumeEpisode: &localEp1,
				Seasons:       []Season{{Number: 1, Episodes: []Episode{localEp1, localEp2}}},
			},
			DefaultSeason: 1,
		}
		waitUntilWelcome(t, tt, func() bool { return tt.HasText("S2 Opening") }, "local season 1 loaded")

		pf := nextCatalogCall(t, f.prefetches)
		if pf.id != s2.ID || pf.active != 1 {
			t.Fatalf("unexpected search prefetch args: id=%q active=%d", pf.id, pf.active)
		}
		if len(pf.related) != 3 || pf.related[0].ID != s1.ID || pf.related[1].ID != s2.ID || pf.related[2].ID != s3.ID {
			t.Fatalf("expected all 3 related cards including self, got %+v", pf.related)
		}
		// Mutating the passed copy must not affect w.catalogWall.series.
		pf.related[0].Title = "mutated"
		pf.related[0].ExternalIDs["tmdb"] = "999"
		if w.catalogWall.series[s2.ID][0].card.Title != s1.Title || w.catalogWall.series[s2.ID][0].card.ExternalIDs["tmdb"] != "101" {
			t.Fatalf("related cards were not isolated copies")
		}

		// Publish merged multi-season detail where original local season 1 is now Season 2
		// and Season 1 belongs to s1/ep1, omitting progress on the published struct.
		mergedS1Ep := Episode{ID: "ep-s1-1", SeasonNum: 1, EpisodeNum: 1, Title: "S1 Genesis", RemotePath: "s1/ep1", PlayURL: "play:s1e1"}
		mergedS2Ep1 := Episode{ID: "ep-s2-1", SeasonNum: 2, EpisodeNum: 1, Title: "S2 Opening", RemotePath: "s2/ep1", PlayURL: "play:s2e1", Runtime: 24 * time.Minute}
		mergedS2Ep2 := Episode{ID: "ep-s2-2", SeasonNum: 2, EpisodeNum: 2, Title: "S2 Next", RemotePath: "s2/ep2", PlayURL: "play:s2e2"}
		mergedS3Ep := Episode{ID: "ep-s3-1", SeasonNum: 3, EpisodeNum: 1, Title: "S3 Climax", RemotePath: "s3/ep1", PlayURL: "play:s3e1"}
		pf.publish(MediaDetail{
			MediaCard: MediaCard{
				ID: s2.ID, SourceID: src.ID, SourceName: src.Name, CatalogRevision: src.Revision,
				Kind: MediaSeries, Title: s2.Title,
			},
			Seasons: []Season{
				{Number: 1, Episodes: []Episode{mergedS1Ep}},
				{Number: 2, Episodes: []Episode{mergedS2Ep1, mergedS2Ep2}},
				{Number: 3, Episodes: []Episode{mergedS3Ep}},
			},
		})

		waitUntilWelcome(t, tt, func() bool { return w.detailSeason.Peek() == 2 }, "remapped active season to 2")
		if !tt.HasText("S2 Opening") || tt.HasText("S1 Genesis") {
			t.Fatalf("remapped active season showed wrong episodes: %v", tt.Texts())
		}
		// Progress must be preserved (resume CTA still points to S2E1).
		expectedPlay := detailPlayCTALabelForEpisode(&MediaDetail{MediaCard: s2}, &Episode{
			ID: mergedS2Ep1.ID, SeasonNum: 2, EpisodeNum: 1, Progress: 45 * time.Second, Runtime: 24 * time.Minute,
		})
		if !tt.HasText(expectedPlay) {
			t.Fatalf("expected preserved resume CTA %q in %v", expectedPlay, tt.Texts())
		}

		// Season 1 and Season 3 tabs now switch in-place without opening a new card or fetching.
		s1Tab := i18n.Tf("welcome.detail.seasonNum", map[string]any{"num": 1})
		if err := tt.Click(s1Tab); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		waitUntilWelcome(t, tt, func() bool { return tt.HasText("S1 Genesis") }, "in-place switch to season 1")
		if len(f.detailsRequested) != 0 {
			t.Fatalf("switching to prefetched season 1 triggered reload")
		}

		s3Tab := i18n.Tf("welcome.detail.seasonNum", map[string]any{"num": 3})
		if err := tt.Click(s3Tab); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		waitUntilWelcome(t, tt, func() bool { return tt.HasText("S3 Climax") }, "in-place switch to season 3")
		if len(f.detailsRequested) != 0 {
			t.Fatalf("switching to prefetched season 3 triggered reload")
		}

		// Opening the same card outside search (empty cover tag) must NOT pass search related cards.
		w.PopDetail()
		tt.Frame()
		w.OpenDetail(s2.ID)
		tt.Frame()
		req2 := nextCatalogCall(t, f.detailsRequested)
		req2.reply <- CatalogDetailPage{
			Detail: MediaDetail{
				MediaCard: s2,
				Seasons:   []Season{{Number: 1, Episodes: []Episode{localEp1}}},
			},
			DefaultSeason: 1,
		}
		waitUntilWelcome(t, tt, func() bool { return tt.HasText("S2 Opening") }, "non-search reopen")
		pf2 := nextCatalogCall(t, f.prefetches)
		if len(pf2.related) != 0 {
			t.Fatalf("non-search open passed stale search related cards: %+v", pf2.related)
		}
		assertReactiveClean(t, tt)
	})

	t.Run("user stays on the same episode when an unnumbered season gets its real number", func(t *testing.T) {
		src := catalogFixtureSource("A", "shows")
		f := newPrefetchCatalogFixture(src)
		card := MediaCard{
			ID: "catalog:local0", SourceID: src.ID, SourceName: src.Name,
			Kind: MediaSeries, Title: "ZeroSeason", CatalogRevision: src.Revision,
		}
		localEp := Episode{ID: "ep-s3-1", SeasonNum: 0, EpisodeNum: 1, Title: "S3 Opening", RemotePath: "s3/ep1", PlayURL: "play:s3e1"}
		f.details[card.ID] = &MediaDetail{MediaCard: card}

		w, tt := openPrefetchCatalog(t, f, card.ID)
		req := nextCatalogCall(t, f.detailsRequested)
		req.reply <- CatalogDetailPage{
			Detail: MediaDetail{
				MediaCard: card,
				Seasons:   []Season{{Number: 0, Episodes: []Episode{localEp}}},
			},
		}
		waitUntilWelcome(t, tt, func() bool { return tt.HasText("S3 Opening") }, "local season 0 loaded")
		pf := nextCatalogCall(t, f.prefetches)
		if pf.active != 0 {
			t.Fatalf("expected active=0, got %d", pf.active)
		}
		pf.publish(MediaDetail{
			MediaCard: card,
			Seasons: []Season{
				{Number: 1, Episodes: []Episode{{ID: "ep-s1-1", SeasonNum: 1, EpisodeNum: 1, Title: "S1 One", RemotePath: "s1/ep1", PlayURL: "play:s1e1"}}},
				{Number: 3, Episodes: []Episode{{ID: "ep-s3-1", SeasonNum: 3, EpisodeNum: 1, Title: "S3 Opening", RemotePath: "s3/ep1", PlayURL: "play:s3e1"}}},
			},
		})
		waitUntilWelcome(t, tt, func() bool { return w.detailSeason.Peek() == 3 }, "remapped local season 0 to 3")
		if !tt.HasText("S3 Opening") || tt.HasText("S1 One") {
			t.Fatalf("wrong season shown after local 0 remap: %v", tt.Texts())
		}
		assertReactiveClean(t, tt)
	})
}

func TestCatalogSeasonPrefetchGuardsAndPriority(t *testing.T) {
	t.Run("user keeps the current season and pinned route when an invalid result arrives", func(t *testing.T) {
		src := catalogFixtureSource("A", "shows")
		f := newPrefetchCatalogFixture(src)
		card := MediaCard{
			ID: "catalog:guard", SourceID: src.ID, SourceName: src.Name,
			Kind: MediaSeries, Title: "Guard", CatalogRevision: src.Revision,
		}
		ep1 := Episode{
			ID: "ep1", SeasonNum: 1, EpisodeNum: 1, Title: "Original S1E1", RemotePath: "s1/e1", PlayURL: "play:a",
			Versions: []MediaVersion{
				{ID: "va", SourceID: src.ID, Label: "Site A", PlayURL: "play:a"},
				{ID: "vb", SourceID: src.ID, Label: "Site B", PlayURL: "play:b"},
			},
		}
		det := MediaDetail{
			MediaCard:     card,
			CatalogCached: true,
			Seasons:       []Season{{Number: 1, Episodes: []Episode{ep1}}},
		}
		f.details[card.ID] = &det

		w, tt := openPrefetchCatalog(t, f, card.ID)
		pf := nextCatalogCall(t, f.prefetches)

		// Pin Site B on the series.
		pinnedKey := catalogChoiceKey(ep1.Versions[1], true)
		w.episodeRoute.Set(pinnedKey)
		tt.Frame()

		s2 := Season{Number: 2, Episodes: []Episode{{ID: "ep2", SeasonNum: 2, EpisodeNum: 1, Title: "S2 Valid", RemotePath: "s2/e1", PlayURL: "play:s2"}}}

		// 1. Wrong routeID
		badID := det
		badID.ID = "catalog:other"
		badID.Seasons = []Season{det.Seasons[0], s2}
		pf.publish(badID)

		// 2. Wrong sourceID
		badSource := det
		badSource.SourceID = "B"
		badSource.Seasons = []Season{det.Seasons[0], s2}
		pf.publish(badSource)

		// 3. Wrong revision
		badRev := det
		badRev.CatalogRevision = src.Revision + 1
		badRev.Seasons = []Season{det.Seasons[0], s2}
		pf.publish(badRev)

		// 4. Corrupt active season (replaces s1/e1 with unrelated episode path)
		badActive := det
		badActive.Seasons = []Season{
			{Number: 1, Episodes: []Episode{{ID: "wrong", SeasonNum: 1, EpisodeNum: 1, Title: "Wrong Ep", RemotePath: "wrong/e1", PlayURL: "play:wrong", Versions: ep1.Versions}}},
			s2,
		}
		pf.publish(badActive)

		// 5. Drops pinned Site B route from active season
		epNoPin := ep1
		epNoPin.Versions = ep1.Versions[:1]
		badPin := det
		badPin.Seasons = []Season{{Number: 1, Episodes: []Episode{epNoPin}}, s2}
		pf.publish(badPin)

		tt.Advance(60 * time.Millisecond)
		s2Label := i18n.Tf("welcome.detail.seasonNum", map[string]any{"num": 2})
		if tt.HasText(s2Label) || tt.HasText("Wrong Ep") || !tt.HasText("Original S1E1") || w.episodeRoute.Peek() != pinnedKey {
			t.Fatalf("invalid prefetch update was applied: texts=%v pin=%q", tt.Texts(), w.episodeRoute.Peek())
		}

		// 6. Valid update keeping s1/e1 and Site B is accepted without dropping pin.
		valid := det
		valid.Seasons = []Season{det.Seasons[0], s2}
		pf.publish(valid)
		waitUntilWelcome(t, tt, func() bool { return tt.HasText(s2Label) }, "valid prefetched season 2")
		if w.episodeRoute.Peek() != pinnedKey || !tt.HasText("Original S1E1") {
			t.Fatalf("valid prefetch lost pin or active content: pin=%q", w.episodeRoute.Peek())
		}
		assertReactiveClean(t, tt)
	})

	t.Run("user can interrupt background loading by selecting a season or refreshing", func(t *testing.T) {
		src := catalogFixtureSource("A", "shows")
		f := newPrefetchCatalogFixture(src)
		card := MediaCard{
			ID: "catalog:prio", SourceID: src.ID, SourceName: src.Name,
			Kind: MediaSeries, Title: "Priority", CatalogRevision: src.Revision,
		}
		s1Ep := Episode{ID: "e1", SeasonNum: 1, EpisodeNum: 1, Title: "S1 One", RemotePath: "s1/e1", PlayURL: "play:1"}
		s2Ep := Episode{ID: "e2", SeasonNum: 2, EpisodeNum: 1, Title: "S2 Two", RemotePath: "s2/e1", PlayURL: "play:2"}
		s3Ep := Episode{ID: "e3", SeasonNum: 3, EpisodeNum: 1, Title: "S3 Three", RemotePath: "s3/e1", PlayURL: "play:3"}
		initial := MediaDetail{
			MediaCard:     card,
			CatalogCached: true,
			Seasons: []Season{
				{Number: 1, Episodes: []Episode{s1Ep}},
				{Number: 2, CatalogUnloaded: true},
			},
		}
		f.details[card.ID] = &initial

		_, tt := openPrefetchCatalog(t, f, card.ID)
		pf1 := nextCatalogCall(t, f.prefetches)
		if pf1.active != 1 {
			t.Fatalf("expected initial prefetch active=1, got %d", pf1.active)
		}

		// Click unloaded Season 2 -> foreground load cancels pf1 immediately.
		s2Label := i18n.Tf("welcome.detail.seasonNum", map[string]any{"num": 2})
		if err := tt.Click(s2Label); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		fg := nextCatalogCall(t, f.detailsRequested)
		if fg.season != 2 {
			t.Fatalf("expected foreground season 2 load, got %+v", fg)
		}
		if pf1.ctx.Err() == nil {
			t.Fatalf("foreground season load did not cancel old prefetch")
		}

		// Stale publish from pf1 must be ignored while foreground load is active.
		pf1.publish(MediaDetail{
			MediaCard: card,
			Seasons: []Season{
				{Number: 1, Episodes: []Episode{s1Ep}},
				{Number: 2, Episodes: []Episode{{ID: "stale", SeasonNum: 2, EpisodeNum: 1, Title: "Stale S2", RemotePath: "stale/e1", PlayURL: "stale"}}},
			},
		})
		tt.Advance(40 * time.Millisecond)
		if tt.HasText("Stale S2") {
			t.Fatalf("cancelled prefetch interrupted foreground load")
		}

		// Complete foreground Season 2 load -> pf2 starts with active=2.
		loadedS2 := MediaDetail{
			MediaCard: card,
			Seasons: []Season{
				{Number: 1, Episodes: []Episode{s1Ep}},
				{Number: 2, Episodes: []Episode{s2Ep}},
			},
		}
		fg.reply <- CatalogDetailPage{Detail: loadedS2, DefaultSeason: 1}
		waitUntilWelcome(t, tt, func() bool { return tt.HasText("S2 Two") }, "foreground season 2")

		pf2 := nextCatalogCall(t, f.prefetches)
		if pf2.active != 2 {
			t.Fatalf("expected resumed prefetch active=2, got %d", pf2.active)
		}

		// Manual refresh cancels pf2 and starts pf3 after refresh completes.
		if err := tt.Click(i18n.T("welcome.detail.moreActions")); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		if err := tt.Click(i18n.T("common.refresh")); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		ref := nextCatalogCall(t, f.detailsRequested)
		if !ref.refresh || ref.season != 2 {
			t.Fatalf("expected manual refresh for season 2, got %+v", ref)
		}
		if pf2.ctx.Err() == nil {
			t.Fatalf("manual refresh did not cancel old prefetch")
		}

		refreshedS2 := loadedS2
		refreshedS2.Overview = "Refreshed S2"
		ref.reply <- CatalogDetailPage{Detail: refreshedS2, DefaultSeason: 1}
		waitUntilWelcome(t, tt, func() bool { return tt.HasText("Refreshed S2") }, "manual refresh complete")
		pf3 := nextCatalogCall(t, f.prefetches)
		if pf3.active != 2 {
			t.Fatalf("expected post-refresh prefetch active=2, got %d", pf3.active)
		}
		pf3.publish(MediaDetail{
			MediaCard: card,
			Seasons: []Season{
				{Number: 1, Episodes: []Episode{s1Ep}},
				{Number: 2, Episodes: []Episode{s2Ep}},
				{Number: 3, Episodes: []Episode{s3Ep}},
			},
		})
		s3Label := i18n.Tf("welcome.detail.seasonNum", map[string]any{"num": 3})
		waitUntilWelcome(t, tt, func() bool { return tt.HasText(s3Label) }, "post-refresh prefetched season 3")
		assertReactiveClean(t, tt)
	})

	t.Run("user leaving the page or changing the source cancels pending updates", func(t *testing.T) {
		src := catalogFixtureSource("A", "shows")
		f := newPrefetchCatalogFixture(src)
		det := cachedCatalogSeries(src)
		det.CatalogStale = false
		f.details[det.ID] = &det

		w, tt := openPrefetchCatalog(t, f, det.ID)
		pf1 := nextCatalogCall(t, f.prefetches)

		// Leaving page cancels prefetch; late publish does nothing.
		w.PopDetail()
		tt.Frame()
		if pf1.ctx.Err() == nil {
			t.Fatalf("leaving detail page did not cancel prefetch")
		}
		pf1.publish(det)
		tt.Advance(30 * time.Millisecond)

		// Re-open, then bump source revision -> cancels prefetch.
		w.OpenDetail(det.ID)
		tt.Frame()
		pf2 := nextCatalogCall(t, f.prefetches)
		f.mu.Lock()
		f.sources[0].Revision++
		f.mu.Unlock()
		w.Refresh()
		tt.Frame()
		if pf2.ctx.Err() == nil {
			t.Fatalf("source revision change did not cancel prefetch")
		}
		// Drain the foreground reload triggered by revision bump before cleanup.
		_ = nextCatalogCall(t, f.detailsRequested)
	})

	t.Run("user gets stale cache revalidation before remaining seasons load", func(t *testing.T) {
		src := catalogFixtureSource("A", "shows")
		f := newPrefetchCatalogFixture(src)
		det := cachedCatalogSeries(src)
		det.CatalogStale = true
		f.details[det.ID] = &det

		_, tt := openPrefetchCatalog(t, f, det.ID)
		reval := nextCatalogCall(t, f.detailsRequested)
		if !IsCatalogRevalidation(reval.ctx) || reval.season != 2 {
			t.Fatalf("expected stale revalidation for season 2, got %+v", reval)
		}
		assertNoPrefetchCall(t, f.prefetches, "prefetch started before stale revalidation finished")

		fresh := det
		fresh.Overview = "Fresh Overview"
		fresh.CatalogCached, fresh.CatalogStale = false, false
		reval.reply <- CatalogDetailPage{Detail: fresh, DefaultSeason: 1}
		waitUntilWelcome(t, tt, func() bool { return tt.HasText("Fresh Overview") }, "revalidated detail")

		pf := nextCatalogCall(t, f.prefetches)
		if pf.id != det.ID || pf.active != 2 {
			t.Fatalf("unexpected post-revalidation prefetch: id=%q active=%d", pf.id, pf.active)
		}
		assertReactiveClean(t, tt)
	})
}
