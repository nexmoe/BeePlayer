package welcome

import (
	"context"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/ui/studio"
)

func TestDetailIgnoresUnchangedLibraryRefresh(t *testing.T) {
	w, lib, id := makeDetailPerfWindow(t, false, 8, 0, 0)
	tt := ui.NewTester(w.View(), 1200, 900)
	t.Cleanup(tt.Close)
	t.Cleanup(w.Close)
	tt.Frame()
	w.OpenDetail(id)
	tt.Advance(time.Second)
	tt.Frame()

	before := len(tt.Remakes())
	w.Refresh()
	tt.Frame()
	for _, remake := range tt.Remakes()[before:] {
		if remake.Remade() && (strings.Contains(remake.At, "/welcome/detail.go:") || strings.Contains(remake.At, "/welcome/detail_similar.go:")) {
			t.Errorf("unchanged detail rebuilt %d nodes at %s", remake.Made, remake.At)
		}
	}

	lib.mu.Lock()
	lib.details[id].Overview = "Updated synopsis for the current series."
	lib.mu.Unlock()
	w.Refresh()
	waitUntilWelcome(t, tt, func() bool {
		return tt.HasText("Updated synopsis for the current series.")
	}, "updated synopsis")
	assertReactiveClean(t, tt)
}

func TestCatalogDetailProgressiveBatchLoading(t *testing.T) {
	src := catalogFixtureSource("os", "shows")
	w, f, tt := catalogFixture(t, 1280, []CatalogSource{src}, nil)
	nextCatalogCall(t, f.requests)

	// Minimal preview card (no genres/year/rating/overview/cast/seasons yet).
	card := MediaCard{
		ID: "catalog:os:prog-show", CatalogID: "catalog:os:prog-show", CatalogItemID: "prog-show",
		CatalogRevision: 1, SourceID: src.ID, SourceName: src.Name, Kind: MediaSeries, Title: "Progressive Saga",
	}
	f.details[card.ID] = &MediaDetail{MediaCard: card}

	var played string
	w.OnOpenURL = func(u string) { played = u }
	w.OpenDetail(card.ID)
	tt.Frame()

	first := nextCatalogCall(t, f.detailsRequested)

	// Wave 0: Full set of zero-CLS skeletons must appear immediately while Batch 1 is in flight.
	for _, label := range []string{
		"Detail Meta Primary Skeleton",
		"Detail Meta Secondary Skeleton",
		"Detail Overview Skeleton",
		"Detail Play Loading Capsule",
		"Detail Route Loading Pill",
		"Detail Season Section Skeleton",
		"Detail Episodes Skeleton",
		"Detail Cast Skeleton",
		"Detail Footer Skeleton",
	} {
		if _, ok := tt.Find(label); !ok {
			t.Fatalf("wave 0: missing skeleton %q", label)
		}
	}

	makeEps := func(count int) []Episode {
		out := make([]Episode, count)
		for i := range count {
			n := i + 1
			out[i] = Episode{
				ID: fmt.Sprintf("ep-%d", n), SeasonNum: 1, EpisodeNum: n,
				Title:      fmt.Sprintf("Chapter %d", n),
				Overview:   fmt.Sprintf("Summary for episode %d.", n),
				PlayURL:    fmt.Sprintf("beeplayer-vfs:?e=%d", n),
				RemotePath: fmt.Sprintf("s1/ep-%d", n),
				Versions:   []MediaVersion{{ID: fmt.Sprintf("v-%d", n), Label: "Main Route", PlayURL: fmt.Sprintf("beeplayer-vfs:?e=%d", n)}},
			}
		}
		return out
	}

	makeDetail := func(eps []Episode) MediaDetail {
		return MediaDetail{
			MediaCard: MediaCard{
				ID: card.ID, CatalogID: card.ID, CatalogItemID: card.CatalogItemID, CatalogRevision: 1,
				SourceID: src.ID, SourceName: src.Name, Kind: MediaSeries, Title: "Progressive Saga",
				Year: 2026, Rating: 8.9, Genres: []string{"Sci-Fi", "Drama"}, Countries: []string{"US"}, BackdropKey: "series-backdrop",
			},
			Overview:  "A richly plotted sci-fi epic loaded progressively across multiple batches.",
			Status:    "Returning Series",
			Genres:    []string{"Sci-Fi", "Drama"},
			Countries: []string{"US"},
			Cast:      []string{"Actor One", "Actor Two"},
			Seasons:   []Season{{Number: 1, DisplayTitle: "Season 1", Episodes: eps}},
		}
	}

	// Wave 1: Batch 1 arrives (12 episodes, NextCursor: "p2") while Batch 2 is STILL pending!
	batch1Eps := makeEps(12)
	first.reply <- CatalogDetailPage{
		DefaultSeason: 1,
		NextCursor:    "p2",
		Detail:        makeDetail(batch1Eps),
	}
	second := nextCatalogCall(t, f.detailsRequested)
	if second.cursor != "p2" {
		t.Fatalf("expected second batch cursor p2, got %+v", second)
	}

	// Before Batch 2 even responds, Batch 1 MUST already be rendered AND playable!
	waitUntilWelcome(t, tt, func() bool {
		return tt.HasText("1. Chapter 1") && tt.HasText("A richly plotted sci-fi epic")
	}, "batch 1 rendered before batch 2 replies")
	w.Refresh()
	tt.Frame()
	if got := w.detailBackdrop.Peek().artKey; got != "series-backdrop" {
		t.Fatalf("backdrop during pagination = %q, want the displayed page's backdrop", got)
	}

	for _, gone := range []string{"Detail Overview Skeleton", "Detail Play Loading Capsule", "Detail Season Section Skeleton", "Detail Cast Skeleton", "Detail Footer Skeleton"} {
		if _, ok := tt.Find(gone); ok {
			t.Fatalf("wave 1: skeleton %q should be replaced by Batch 1 content", gone)
		}
	}
	if _, ok := tt.Find("Detail Episodes Loading More"); !ok {
		t.Fatal("wave 1: expected trailing loading-more indicator while Batch 2 is in flight")
	}

	// Play CTA must already work during Batch 2 pagination.
	cta := detailPlayCTALabelForSeason(&MediaDetail{MediaCard: card, Seasons: []Season{{Number: 1, Episodes: batch1Eps}}}, &Season{Number: 1, Episodes: batch1Eps})
	if err := tt.Click(cta); err != nil {
		t.Fatalf("click Play CTA during pagination: %v", err)
	}
	if played != batch1Eps[0].PlayURL {
		t.Fatalf("played = %q, want %q", played, batch1Eps[0].PlayURL)
	}

	// Wave 2: Batch 2 arrives (24 episodes, NextCursor: "p3") -> still paginating.
	batch2 := makeDetail(makeEps(24))
	batch2.Seasons[0].Episodes[0].StillKey = "episode-one-still"
	second.reply <- CatalogDetailPage{
		DefaultSeason: 1,
		NextCursor:    "p3",
		Detail:        batch2,
	}
	third := nextCatalogCall(t, f.detailsRequested)
	if third.cursor != "p3" {
		t.Fatalf("expected third batch cursor p3, got %+v", third)
	}
	waitUntilWelcome(t, tt, func() bool {
		return tt.HasText(i18n.Tf("welcome.detail.loadingMoreEpisodesCount", map[string]any{"count": 24}))
	}, "batch 2 progress indicator updated to 24 episodes")
	if got := w.detailBackdrop.Peek().artKey; got != "episode-one-still" {
		t.Fatalf("backdrop after episode artwork arrives = %q, want episode-one-still", got)
	}

	// Wave 3: Final Batch arrives (36 episodes, NextCursor: "") -> Large Episode Navigator settles, loading indicator clears.
	third.reply <- CatalogDetailPage{
		DefaultSeason: 1,
		NextCursor:    "",
		Detail:        makeDetail(makeEps(36)),
	}
	waitUntilWelcome(t, tt, func() bool {
		_, navOK := tt.Find("Detail Large Episode Navigator")
		_, moreOK := tt.Find("Detail Episodes Loading More")
		return navOK && !moreOK
	}, "final batch settled into Large Episode Navigator without loading-more banner")
	assertReactiveClean(t, tt)
}

func TestCatalogDetailProgressiveAnchorResume(t *testing.T) {
	src := catalogFixtureSource("os", "shows")
	w, f, tt := catalogFixture(t, 1280, []CatalogSource{src}, nil)
	nextCatalogCall(t, f.requests)

	card := MediaCard{
		ID: "catalog:os:anchor-show", CatalogID: "catalog:os:anchor-show", CatalogItemID: "anchor-show",
		CatalogRevision: 1, SourceID: src.ID, SourceName: src.Name, Kind: MediaSeries, Title: "Long Running Show",
	}
	f.details[card.ID] = &MediaDetail{MediaCard: card, RemotePath: "s2/ep120"}

	w.OpenDetail(card.ID)
	tt.Frame()

	anchorReq := nextCatalogCall(t, f.detailsRequested)
	if anchorReq.anchor != "s2/ep120" {
		t.Fatalf("expected anchor s2/ep120, got %+v", anchorReq)
	}

	ep120 := Episode{
		ID: "ep-120", SeasonNum: 2, EpisodeNum: 120, Title: "The Climax",
		Progress: 12 * time.Minute, RemotePath: "s2/ep120", PlayURL: "beeplayer-vfs:?s=2&e=120",
	}
	anchorReq.reply <- CatalogDetailPage{
		DefaultSeason: 2,
		Detail: MediaDetail{
			MediaCard: card,
			Overview:  "Resolved immediately from anchor response.",
			Seasons:   []Season{{Number: 2, Episodes: []Episode{ep120}}},
		},
	}

	// Next request fetches page 1 of season 2; hold it open to verify anchor Batch 1 already rendered!
	page1Req := nextCatalogCall(t, f.detailsRequested)
	if page1Req.cursor != "" || page1Req.anchor != "" {
		t.Fatalf("expected page 1 backfill request, got %+v", page1Req)
	}

	resumeLabel := detailPlayCTALabelForEpisode(&MediaDetail{MediaCard: card}, &ep120)
	waitUntilWelcome(t, tt, func() bool {
		return tt.HasText("Resolved immediately from anchor response.") && tt.HasText(resumeLabel)
	}, "anchor batch 1 resume CTA rendered before page 1 completes")

	// Page 1 returns episodes 1..30 (without ep120 yet) and cursor "p2".
	// Resume CTA MUST stay pinned to S2 E120 without flickering!
	var page1Eps []Episode
	for i := 1; i <= 30; i++ {
		page1Eps = append(page1Eps, Episode{
			ID: fmt.Sprintf("ep-%d", i), SeasonNum: 2, EpisodeNum: i,
			Title: fmt.Sprintf("Episode %d", i), RemotePath: fmt.Sprintf("s2/ep%d", i), PlayURL: fmt.Sprintf("beeplayer-vfs:?s=2&e=%d", i),
		})
	}
	page1Req.reply <- CatalogDetailPage{
		DefaultSeason: 2,
		NextCursor:    "p2",
		Detail: MediaDetail{
			MediaCard: card,
			Overview:  "Resolved immediately from anchor response.",
			Seasons:   []Season{{Number: 2, Episodes: page1Eps}},
		},
	}
	page2Req := nextCatalogCall(t, f.detailsRequested)
	waitUntilWelcome(t, tt, func() bool {
		_, navOK := tt.Find("Detail Large Episode Navigator")
		_, moreOK := tt.Find("Detail Episodes Loading More")
		return navOK && moreOK && tt.HasText(resumeLabel)
	}, "page 1 rendered with preserved resume CTA while page 2 loads")

	// Final page delivers ep120 and clears pagination banner.
	allEps := append(page1Eps, ep120)
	page2Req.reply <- CatalogDetailPage{
		DefaultSeason: 2,
		Detail: MediaDetail{
			MediaCard: card,
			Overview:  "Resolved immediately from anchor response.",
			Seasons:   []Season{{Number: 2, Episodes: allEps}},
		},
	}
	waitUntilWelcome(t, tt, func() bool {
		_, moreOK := tt.Find("Detail Episodes Loading More")
		return !moreOK && tt.HasText(resumeLabel)
	}, "final page completed cleanly")
	assertReactiveClean(t, tt)
}

func TestDetailScrapingShowsSkeletonsForMissingMetadata(t *testing.T) {
	det := &MediaDetail{
		MediaCard:   MediaCard{ID: "unscraped-1", Kind: MediaSeries, Title: "Unscraped Drama"},
		ScrapeState: DetailScraping,
		Seasons: []Season{{
			Number: 1,
			Episodes: []Episode{{
				ID: "u-ep1", SeasonNum: 1, EpisodeNum: 1, Title: "Episode 1", PlayURL: "beeplayer-file:u-ep1",
			}},
		}},
	}
	lib := &stubLibrary{details: map[string]*MediaDetail{det.ID: det}}
	w := New(WelcomeDeps{Library: lib})
	tt := ui.NewTester(w.View(), 1200, 900)
	defer tt.Close()
	defer w.Close()
	tt.Frame()

	w.OpenDetail(det.ID)
	tt.Frame()
	tt.Advance(450 * time.Millisecond)
	tt.Frame()

	for _, label := range []string{"Detail Meta Primary Skeleton", "Detail Overview Skeleton", "Detail Cast Skeleton"} {
		if _, ok := tt.Find(label); !ok {
			t.Fatalf("expected %q while DetailScraping is active and metadata is missing", label)
		}
	}

	// Simulate scrape completion arriving.
	lib.mu.Lock()
	det.ScrapeState = DetailScraped
	det.Year = 2025
	det.Genres = []string{"Drama"}
	det.Overview = "Scraped synopsis now available."
	det.CastMembers = []CastMember{{Name: "Lead Actor", Character: "Protagonist"}}
	lib.mu.Unlock()
	w.Refresh()
	tt.Frame()

	for _, label := range []string{"Detail Meta Primary Skeleton", "Detail Overview Skeleton", "Detail Cast Skeleton"} {
		if _, ok := tt.Find(label); ok {
			t.Fatalf("did not expect %q after scrape completed", label)
		}
	}
	if !tt.HasText("Scraped synopsis now available.") || !tt.HasText("Lead Actor") {
		t.Fatal("expected scraped overview and cast to render")
	}
	assertReactiveClean(t, tt)
}

func TestLargeSeasonUnloadedUsesNavigatorSkeleton(t *testing.T) {
	src := catalogFixtureSource("os", "shows")
	w, f, tt := catalogFixture(t, 1280, []CatalogSource{src}, nil)
	nextCatalogCall(t, f.requests)

	card := MediaCard{
		ID: "catalog:os:big-season", CatalogID: "catalog:os:big-season", CatalogItemID: "big-season",
		CatalogRevision: 1, SourceID: src.ID, SourceName: src.Name, Kind: MediaSeries, Title: "Long Anime",
	}
	f.details[card.ID] = &MediaDetail{
		MediaCard:     card,
		CatalogCached: true,
		Overview:      "Cached season 1.",
		Seasons: []Season{
			{Number: 1, Episodes: []Episode{{ID: "s1e1", SeasonNum: 1, EpisodeNum: 1, Title: "Ep 1", PlayURL: "p1"}}},
			{Number: 2, EpisodeCount: 120, CatalogUnloaded: true},
		},
	}

	w.OpenDetail(card.ID)
	tt.Frame()
	tt.Advance(500 * time.Millisecond)

	tab2 := i18n.Tf("welcome.detail.seasonNum", map[string]any{"num": 2})
	if err := tt.Click(tab2); err != nil {
		t.Fatalf("click %q: %v", tab2, err)
	}
	tt.Frame()
	req := nextCatalogCall(t, f.detailsRequested)
	if req.season != 2 {
		t.Fatalf("expected season 2 request, got %+v", req)
	}
	if _, ok := tt.Find("Detail Episodes Skeleton"); !ok {
		t.Fatal("expected large-season Detail Episodes Skeleton while loading 120-episode season")
	}
	_ = tt.Image()
	assertReactiveClean(t, tt)
}

func TestDetailProgressiveShelfAndCardsWindowing(t *testing.T) {
	// 1. Short horizontal episode shelf (24 eps) mounts initial batch (10), deferring Ep 11..24 until horizontal scroll.
	w, _, id := makeDetailPerfWindow(t, false, 24, 20, 20)
	tt := ui.NewTester(w.View(), 1200, 900)
	defer tt.Close()
	defer w.Close()
	tt.Frame()

	w.openDetailFrom(id, "poster:home:"+id)
	tt.Frame()
	tt.Advance(500 * time.Millisecond)
	tt.Frame()

	if _, ok := tt.Find("Episode Title S01E01"); !ok {
		t.Fatal("expected Episode Title S01E01 in initial horizontal batch")
	}
	if _, ok := tt.Find("Episode Title S01E10"); !ok {
		t.Fatal("expected Episode Title S01E10 in initial horizontal batch")
	}
	if _, ok := tt.Find("Episode Title S01E11"); ok {
		t.Fatal("expected Episode Title S01E11 deferred until horizontal scroll")
	}

	epScroll := w.scrollFor("shelf:detail:episodes:" + id + ":s1")
	epScroll.ScrollTo(epScroll.MaxX(), 0)
	tt.Frame()
	if _, ok := tt.Find("Episode Title S01E11"); !ok {
		t.Fatal("expected Episode Title S01E11 mounted after scrolling episode shelf right")
	}
	assertReactiveClean(t, tt)

	// 2. Large season Cards view (50 eps on active page) mounts Batch 1 (12 cards) and avoids firing 50 artwork requests up front.
	cfg, hist, lib, srcs, dls := makeFullFixture(t)
	conan := makeLargeSeriesFixture(60, true)
	for i := range conan.Seasons[0].Episodes {
		conan.Seasons[0].Episodes[i].StillKey = fmt.Sprintf("conan-still-%03d", i+1)
	}
	lib.details[conan.ID] = conan

	var artReqCount atomic.Int32
	bmp := makeHighContrastStripesBitmap(160, 90, 8, color.RGBA{96, 165, 250, 255}, color.RGBA{15, 23, 42, 255})
	wLarge := New(WelcomeDeps{
		Config:    cfg,
		History:   hist,
		Library:   lib,
		Sources:   srcs,
		Downloads: dls,
		ArtworkLoader: func(_ context.Context, _ string) (*ui.Bitmap, bool) {
			artReqCount.Add(1)
			return bmp, true
		},
	})
	ttLarge := ui.NewTester(wLarge.View(), 1200, 900)
	defer ttLarge.Close()
	defer wLarge.Close()
	ttLarge.Frame()
	wLarge.OpenDetail(conan.ID)
	ttLarge.Frame()
	ttLarge.Advance(500 * time.Millisecond)

	// Switch to page 0 (1–50) and Cards view.
	if err := ttLarge.Click("Episode Range 1–50"); err != nil {
		t.Fatalf("click range 1-50: %v", err)
	}
	ttLarge.Frame()
	artReqCount.Store(0)
	if err := ttLarge.Click("Episode View Cards"); err != nil {
		t.Fatalf("click Cards view: %v", err)
	}
	ttLarge.Frame()

	if _, ok := ttLarge.Find("Episode Title S01E01"); !ok {
		t.Fatal("expected S01E01 in Batch 1 of Cards grid")
	}
	if _, ok := ttLarge.Find("Episode Title S01E12"); !ok {
		t.Fatal("expected S01E12 in Batch 1 of Cards grid")
	}
	if _, ok := ttLarge.Find("Episode Title S01E25"); ok {
		t.Fatal("expected S01E25 deferred until vertical scroll in Cards grid")
	}

	// Scroll down to trigger Batch 2.
	detailScroll := wLarge.scrollFor("detail")
	detailScroll.ScrollTo(0, detailScroll.MaxY())
	ttLarge.Frame()
	if _, ok := ttLarge.Find("Episode Title S01E24"); !ok {
		t.Fatal("expected Batch 2 (S01E24) mounted after scrolling vertically")
	}
	assertReactiveClean(t, ttLarge)
}

func TestDetailSkeletonShimmerRasterAcrossThemes(t *testing.T) {
	for _, dark := range []bool{false, true} {
		sc := studio.LightColors
		if dark {
			sc = studio.DarkColors
		}
		colors := func() studio.Colors { return sc }
		tt := ui.NewTester(func() {
			ui.Column().Style(style.Width(style.Fill), style.Gap(16)).Children(func() {
				renderDetailPrimaryMetaSkeleton(true, colors)
				renderDetailSecondaryMetaSkeleton(true, colors)
				renderDetailOverviewSkeleton(true, colors)
				renderDetailActionLoadingSkeleton(&MediaDetail{MediaCard: MediaCard{Kind: MediaSeries}}, true, colors, "Loading…")
				renderDetailEpisodesSectionSkeleton(colors)
				renderDetailCastSkeleton(colors)
				renderDetailFooterSkeleton(colors)
			})
		}, 1080, 900)
		tt.SetDark(dark)
		tt.Frame()
		_ = tt.Image()
		tt.Advance(250 * time.Millisecond)
		tt.Frame()
		_ = tt.Image()
		assertReactiveClean(t, tt)
		tt.Close()
	}
}

func TestRenderDetailProgressiveSnapshots(t *testing.T) {
	outDir := os.Getenv("BEEPLAYER_RENDER_DETAIL_SKELETON_SNAPSHOTS")
	if outDir == "" {
		t.Skip("set BEEPLAYER_RENDER_DETAIL_SKELETON_SNAPSHOTS=/path/to/dir to render visual PNG snapshots")
	}
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		t.Fatal(err)
	}
	prevLocale := i18n.Locale()
	i18n.ApplyLocale("zh-Hans")
	t.Cleanup(func() { i18n.ApplyLocale(prevLocale) })

	savePNG := func(name string, img *image.RGBA) {
		t.Helper()
		f, err := os.Create(filepath.Join(outDir, name))
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		if err := png.Encode(f, img); err != nil {
			t.Fatal(err)
		}
	}

	backdropBmp := makeGradientBitmap(960, 540, color.RGBA{18, 32, 58, 255}, color.RGBA{56, 98, 152, 255}, color.RGBA{180, 210, 240, 255})
	posterBmp := makeGradientBitmap(320, 480, color.RGBA{24, 42, 74, 255}, color.RGBA{72, 126, 184, 255}, color.RGBA{196, 222, 248, 255})

	for _, theme := range []struct {
		name string
		val  config.Theme
		dark bool
	}{
		{"dark", config.ThemeDark, true},
		{"light", config.ThemeLight, false},
	} {
		src := catalogFixtureSource("os", "shows")
		cfg, _, _, _, _ := makeFullFixture(t)
		_ = cfg.Set(config.KeyThemeMaterial, theme.val)
		f := &fixtureCatalog{
			stubLibrary:      &stubLibrary{details: map[string]*MediaDetail{}},
			sources:          []CatalogSource{src},
			requests:         make(chan catalogCall, 16),
			detailsRequested: make(chan catalogDetailCall, 16),
		}
		card := MediaCard{
			ID: "catalog:os:snap", CatalogID: "catalog:os:snap", CatalogItemID: "snap",
			CatalogRevision: 1, SourceID: src.ID, SourceName: src.Name, Kind: MediaSeries,
			Title: "星际漫游：深空编年史", PosterKey: "snap-poster", BackdropKey: "snap-backdrop",
		}
		f.details[card.ID] = &MediaDetail{MediaCard: card}
		w := New(WelcomeDeps{
			Config:  cfg,
			Library: f,
			ArtworkLoader: func(_ context.Context, key string) (*ui.Bitmap, bool) {
				if key == "snap-backdrop" {
					return backdropBmp, true
				}
				return posterBmp, true
			},
			HeroArtworkLoader: func(_ context.Context, key string) (*ui.Bitmap, bool) {
				if key == "snap-backdrop" {
					return backdropBmp, true
				}
				return posterBmp, true
			},
		})
		w.putPosterLocked("art:snap-poster", posterBmp)
		w.putPosterLocked("hero:snap-backdrop", backdropBmp)

		tt := ui.NewTester(w.View(), 1280, 960)
		tt.SetDark(theme.dark)
		tt.SetLocale("zh-Hans")
		tt.Frame()
		w.OpenDetail(card.ID)
		tt.Frame()
		first := nextCatalogCall(t, f.detailsRequested)
		tt.Advance(420 * time.Millisecond)
		tt.Frame()
		savePNG(theme.name+"_wave0_skeleton.png", tt.Image())

		// Wave 1: Batch 1 arrives (4 eps, NextCursor: "p2") while Batch 2 is in flight.
		eps := make([]Episode, 4)
		for i := range eps {
			eps[i] = Episode{
				ID: fmt.Sprintf("e-%d", i+1), SeasonNum: 1, EpisodeNum: i + 1,
				Title:      fmt.Sprintf("星海序章 %d", i+1),
				Overview:   "探索团队穿越虫洞后首次接收到来自未知星域的脉冲信号。",
				StillKey:   "snap-backdrop",
				Runtime:    48 * time.Minute,
				PlayURL:    fmt.Sprintf("beeplayer-vfs:?e=%d", i+1),
				RemotePath: fmt.Sprintf("s1/e%d", i+1),
				Versions:   []MediaVersion{{ID: fmt.Sprintf("v-%d", i+1), Label: "4K 蓝光线路", PlayURL: fmt.Sprintf("beeplayer-vfs:?e=%d", i+1)}},
			}
		}
		first.reply <- CatalogDetailPage{
			DefaultSeason: 1,
			NextCursor:    "p2",
			Detail: MediaDetail{
				MediaCard: MediaCard{
					ID: card.ID, CatalogID: card.ID, CatalogItemID: "snap", CatalogRevision: 1,
					SourceID: src.ID, SourceName: src.Name, Kind: MediaSeries, Title: card.Title,
					Year: 2026, Rating: 8.9, Genres: []string{"科幻", "悬疑", "冒险"},
					Countries: []string{"US"}, PosterKey: "snap-poster", BackdropKey: "snap-backdrop",
				},
				Overview:  "二十二世纪末，深空科考船『远航号』跨越可观测边界，在失落星团中逐步揭开远古文明留下的时空回响。",
				Status:    "Returning Series",
				Genres:    []string{"科幻", "悬疑", "冒险"},
				Countries: []string{"US"},
				Runtime:   48 * time.Minute,
				CastMembers: []CastMember{
					{Name: "林远航", Character: "舰长"},
					{Name: "苏清岚", Character: "天体物理学家"},
					{Name: "陈默", Character: "领航员"},
				},
				Seasons: []Season{
					{Number: 1, DisplayTitle: "第一季", Episodes: eps},
					{Number: 2, DisplayTitle: "第二季", EpisodeCount: 120, CatalogUnloaded: true},
				},
			},
		}
		_ = nextCatalogCall(t, f.detailsRequested)
		waitUntilWelcome(t, tt, func() bool { return tt.HasText("1. 星海序章 1") }, "wave 1 rendered")
		tt.Advance(350 * time.Millisecond)
		tt.Frame()
		savePNG(theme.name+"_wave1_progressive.png", tt.Image())

		tt.Close()
		w.Close()
	}
}

func TestDetailLegacyActorRoleRendersLocalizedCastLabel(t *testing.T) {
	det := &MediaDetail{
		MediaCard: MediaCard{
			ID:    "movie-legacy-actor",
			Kind:  MediaMovie,
			Title: "Legacy Cast Movie",
			Year:  2024,
		},
		Overview: "Overview",
		CastMembers: []CastMember{
			{Name: "梶原岳人", Role: "Actor"},
			{Name: "岛崎信长", Character: "尤诺", Role: "cast"},
			{Name: "吉原达矢", Role: "director"},
		},
	}
	lib := &stubLibrary{details: map[string]*MediaDetail{det.ID: det}}
	w := New(WelcomeDeps{Library: lib})
	tt := ui.NewTester(w.View(), 1280, 900)
	defer tt.Close()
	defer w.Close()
	tt.Frame()

	w.OpenDetail(det.ID)
	tt.Frame()

	if tt.HasText("Actor") {
		t.Fatal("expected raw English 'Actor' role to be localized instead of displayed verbatim")
	}
	if !tt.HasText("梶原岳人") || !tt.HasText("吉原达矢") {
		t.Fatal("expected cast and director names to render")
	}
	assertReactiveClean(t, tt)
}
