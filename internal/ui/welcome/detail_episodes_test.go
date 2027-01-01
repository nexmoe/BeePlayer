package welcome

import (
	"context"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/ui/studio"
)

func makeLargeSeriesFixture(epCount int, genericTitles bool) *MediaDetail {
	eps := make([]Episode, epCount)
	now := time.Now()
	for i := 0; i < epCount; i++ {
		num := i + 1
		title := fmt.Sprintf("第%d集", num)
		if !genericTitles {
			title = fmt.Sprintf("Case File #%d: Mystery in Beika", num)
		}
		ep := Episode{
			ID:         fmt.Sprintf("conan-ep-%d", num),
			SeasonNum:  1,
			EpisodeNum: num,
			Title:      title,
			Runtime:    24 * time.Minute,
			PlayURL:    fmt.Sprintf("http://127.0.0.1:9999/conan/ep%04d.mkv", num),
			SourceID:   "src-nas",
			RemotePath: fmt.Sprintf("/Anime/Conan/S01E%04d.mkv", num),
		}
		if num <= 57 {
			ep.Watched = true
			ep.LastPlayedAt = now.Add(-time.Duration(60-num) * time.Hour)
		} else if num == 58 {
			ep.Progress = 11 * time.Minute
			ep.LastPlayedAt = now.Add(-10 * time.Minute)
		}
		if num == 58 || num == 59 {
			ep.IsOffline = true
		}
		eps[i] = ep
	}
	return &MediaDetail{
		ID:           "s-conan",
		Kind:         MediaSeries,
		Title:        "名侦探柯南",
		Year:         1996,
		Status:       "Returning Series",
		Genres:       []string{"动画", "悬疑", "推理"},
		Countries:    []string{"JP"},
		Rating:       9.3,
		Ratings:      []MediaRating{{Source: "douban", Value: 9.3, Scale: 10}},
		Overview:     "工藤新一被神秘黑衣组织灌下毒药后身体缩小，化名江户川柯南寄住在毛利侦探事务所，持续破解各类悬疑案件。",
		BackdropKey:  "bd-conan",
		PosterKey:    "ps-conan",
		EpisodeCount: epCount,
		WatchedCount: 57,
		Seasons: []Season{
			{
				Number:   1,
				Title:    "第 1 季",
				Episodes: eps,
			},
			{
				Number: 2,
				Title:  "剧场版特典",
				Episodes: []Episode{
					{
						ID:         "conan-sp-1",
						SeasonNum:  2,
						EpisodeNum: 1,
						Title:      "计时引爆摩天楼",
						Runtime:    94 * time.Minute,
						PlayURL:    "http://127.0.0.1:9999/conan/m01.mkv",
					},
				},
			},
		},
	}
}

func TestEpisodeDisplayTitleAndHeadline(t *testing.T) {
	cases := []struct {
		ep          Episode
		wantGeneric bool
		wantHead    string
	}{
		{Episode{SeasonNum: 1, EpisodeNum: 54, Title: "第54集"}, true, "第54集"},
		{Episode{SeasonNum: 1, EpisodeNum: 54, Title: "第 054 话"}, true, "第 054 话"},
		{Episode{SeasonNum: 1, EpisodeNum: 54, Title: "Episode 54"}, true, "Episode 54"},
		{Episode{SeasonNum: 1, EpisodeNum: 54, Title: "S01E54"}, true, "S01E54"},
		{Episode{SeasonNum: 1, EpisodeNum: 12, Title: "Episode 404"}, false, "12. Episode 404"},
		{Episode{SeasonNum: 1, EpisodeNum: 54, Title: "电玩公司杀人事件"}, false, "54. 电玩公司杀人事件"},
		{Episode{SeasonNum: 1, EpisodeNum: 1, Title: "Good News About Hell"}, false, "1. Good News About Hell"},
	}
	for _, tc := range cases {
		_, isGeneric := episodeDisplayTitle(tc.ep)
		if isGeneric != tc.wantGeneric {
			t.Errorf("episodeDisplayTitle(%+v) generic=%v, want %v", tc.ep, isGeneric, tc.wantGeneric)
		}
		if got := episodeCardHeadline(tc.ep); got != tc.wantHead {
			t.Errorf("episodeCardHeadline(%+v) = %q, want %q", tc.ep, got, tc.wantHead)
		}
	}
}

func TestLargeSeasonRangesFilterAndAutoView(t *testing.T) {
	det := makeLargeSeriesFixture(1286, true)
	season := &det.Seasons[0]

	if got := resolveEpisodeViewMode(episodeViewAuto, season.Episodes); got != episodeViewGrid {
		t.Fatalf("1286 generic episodes default view = %q, want %q", got, episodeViewGrid)
	}

	titled48 := makeLargeSeriesFixture(48, false)
	if got := resolveEpisodeViewMode(episodeViewAuto, titled48.Seasons[0].Episodes); got != episodeViewList {
		t.Fatalf("48 titled episodes default view = %q, want %q", got, episodeViewList)
	}

	titled1286 := makeLargeSeriesFixture(1286, false)
	if got := resolveEpisodeViewMode(episodeViewAuto, titled1286.Seasons[0].Episodes); got != episodeViewGrid {
		t.Fatalf("1286 titled episodes default view = %q, want %q", got, episodeViewGrid)
	}

	// Smart initial page should jump straight to page 1 (51–100) since Ep 58 is in progress.
	if page := initialEpisodePageForSeason(season, false); page != 1 {
		t.Fatalf("initialEpisodePageForSeason(asc) = %d, want 1", page)
	}

	target, _ := detailSmartTargetEpisodeInSeasons([]Season{*season})
	rangesAsc := buildEpisodeRanges(orderedSeasonEpisodes(season.Episodes, false), episodeRangePageSize, target)
	if len(rangesAsc) != 26 {
		t.Fatalf("len(rangesAsc) = %d, want 26", len(rangesAsc))
	}
	if rangesAsc[0].label != "1–50" || !rangesAsc[0].allWatched || rangesAsc[0].hasTarget {
		t.Errorf("unexpected range[0]: %+v", rangesAsc[0])
	}
	if rangesAsc[1].label != "51–100" || !rangesAsc[1].hasTarget || rangesAsc[1].allWatched {
		t.Errorf("unexpected range[1]: %+v", rangesAsc[1])
	}
	if rangesAsc[25].label != "1251–1286" || len(rangesAsc[25].episodes) != 36 {
		t.Errorf("unexpected last range: label=%q len=%d", rangesAsc[25].label, len(rangesAsc[25].episodes))
	}

	rangesDesc := buildEpisodeRanges(orderedSeasonEpisodes(season.Episodes, true), episodeRangePageSize, target)
	if rangesDesc[0].label != "1286–1237" {
		t.Errorf("rangesDesc[0].label = %q, want 1286–1237", rangesDesc[0].label)
	}

	// Filter: exact episode number prioritized first, capped at 50 results.
	matches, total := filterSeasonEpisodes(season.Episodes, "54")
	if len(matches) == 0 || matches[0].EpisodeNum != 54 {
		t.Fatalf("filter(\"54\") first match = %+v, want Ep 54", matches)
	}
	if total < 2 {
		t.Errorf("filter(\"54\") total = %d, expected partial matches like 154 too", total)
	}

	// Filter: range query "54-58"
	rangeMatches, rangeTotal := filterSeasonEpisodes(season.Episodes, "54-58")
	if rangeTotal != 5 || len(rangeMatches) != 5 || rangeMatches[0].EpisodeNum != 54 || rangeMatches[4].EpisodeNum != 58 {
		t.Fatalf("filter(\"54-58\") = len %d / total %d, want 54..58", len(rangeMatches), rangeTotal)
	}

	// Filter: Chinese episode query "第850集"
	zhMatches, _ := filterSeasonEpisodes(season.Episodes, "第850集")
	if len(zhMatches) == 0 || zhMatches[0].EpisodeNum != 850 {
		t.Fatalf("filter(\"第850集\") = %+v, want Ep 850 first", zhMatches)
	}

	// Filter: title search on titled series
	titleMatches, _ := filterSeasonEpisodes(titled48.Seasons[0].Episodes, "File #37")
	if len(titleMatches) != 1 || titleMatches[0].EpisodeNum != 37 {
		t.Fatalf("title search = %+v, want Ep 37", titleMatches)
	}
}

func TestLargeEpisodeNavigatorDesktopAndCompactUI(t *testing.T) {
	cfg, hist, lib, srcs, dls := makeFullFixture(t)
	conan := makeLargeSeriesFixture(1286, true)
	lib.details[conan.ID] = conan

	var artRequests atomic.Int32
	var playedURL string
	w := New(WelcomeDeps{
		Config:    cfg,
		History:   hist,
		Library:   lib,
		Sources:   srcs,
		Downloads: dls,
		ArtworkLoader: func(_ context.Context, key string) (*ui.Bitmap, bool) {
			artRequests.Add(1)
			return nil, false
		},
		Actions: WelcomeActions{
			PlayURL: func(url string) {
				playedURL = url
			},
		},
	})

	tt := ui.NewTester(w.View(), 1200, 900)
	t.Cleanup(tt.Close)
	tt.Frame()

	w.OpenDetail(conan.ID)
	tt.Frame()
	tt.Advance(500 * time.Millisecond)
	tt.Frame()

	// Verify auto-selected page 1 (51–100) and paged Number Grid instead of 1286-card shelf.
	if w.detailEpisodePage.Peek() != 1 {
		t.Fatalf("expected auto-selected page 1 (51–100), got %d", w.detailEpisodePage.Peek())
	}
	if _, ok := tt.Find("Detail Episodes Row"); ok {
		t.Fatal("did not expect horizontal shelf Detail Episodes Row for 1286 episodes")
	}
	nav := findUnclipped(t, tt, "Detail Large Episode Navigator")
	toolbar := findUnclipped(t, tt, "Detail Episode Toolbar")
	rangeBar := findUnclipped(t, tt, "Detail Episode Range Bar")
	grid := findUnclipped(t, tt, "Detail Episodes Number Grid")
	if _, ok := tt.Find("Detail Episode Range Select"); !ok {
		t.Fatal("expected Detail Episode Range Select dropdown for 26 ranges")
	}

	wantDetailX := SidebarRailWidth + studio.ContentPadX
	const tol float32 = 1.5
	assertDIPNear(t, "largeEp.nav.X", nav.X, wantDetailX, tol)
	assertDIPNear(t, "largeEp.toolbar.X", toolbar.X, wantDetailX, tol)
	assertDIPNear(t, "largeEp.rangeBar.X", rangeBar.X, wantDetailX, tol)
	assertDIPNear(t, "largeEp.grid.X", grid.X, wantDetailX, tol)

	// Only page 1 (51–100) is mounted, not Ep 1 or Ep 1286.
	tile51 := findUnclipped(t, tt, "Episode Tile S01E51")
	tile58 := findUnclipped(t, tt, "Episode Tile S01E58")
	if _, ok := tt.Find("Episode Tile S01E01"); ok {
		t.Fatal("did not expect Ep 1 mounted while viewing range 51–100")
	}
	if _, ok := tt.Find("Episode Tile S01E1286"); ok {
		t.Fatal("did not expect Ep 1286 mounted while viewing range 51–100")
	}
	// Multi-column matrix should be compact: 50 episodes in ~5 rows (< 320 DIP).
	if grid.H > 320 {
		t.Errorf("expected compact 50-episode number grid height <= 320 DIP, got %.1f", grid.H)
	}
	if tile51.W <= 0 || tile58.W <= 0 {
		t.Errorf("expected positive tile widths, got %.1f / %.1f", tile51.W, tile58.W)
	}

	// Clicking Ep 58 plays its PlayURL.
	if err := tt.Click("S01E58 第58集"); err != nil {
		t.Fatalf("click Ep 58 tile: %v", err)
	}
	if playedURL != conan.Seasons[0].Episodes[57].PlayURL {
		t.Fatalf("playedURL = %q, want %q", playedURL, conan.Seasons[0].Episodes[57].PlayURL)
	}

	// Switch to range 1–50 -> Locate Current Episode button appears -> click returns to 51–100.
	if err := tt.Click("Episode Range 1–50"); err != nil {
		t.Fatalf("click range 1–50: %v", err)
	}
	tt.Frame()
	if _, ok := tt.Find("Episode Tile S01E01"); !ok {
		t.Fatal("expected Ep 1 mounted after switching to 1–50")
	}
	if _, ok := tt.Find("Locate Current Episode"); !ok {
		t.Fatal("expected Locate Current Episode button when target Ep 58 is off-page")
	}
	if err := tt.Click("Locate Current Episode"); err != nil {
		t.Fatalf("click Locate Current Episode: %v", err)
	}
	tt.Frame()
	if w.detailEpisodePage.Peek() != 1 {
		t.Fatalf("expected page 1 after Locate Current Episode, got %d", w.detailEpisodePage.Peek())
	}

	// Toggle descending sort -> latest episodes (1286–1237) shown first.
	if err := tt.Click("Detail Episode Sort Order"); err != nil {
		t.Fatalf("click sort order: %v", err)
	}
	tt.Frame()
	if _, ok := tt.Find("Episode Tile S01E1286"); !ok {
		t.Fatal("expected Ep 1286 visible immediately in descending order")
	}

	// Live quick jump search: "850" -> finds Ep 850; "9999" -> empty state; clear restores.
	w.detailEpisodeQuery.Set("850")
	tt.Frame()
	if _, ok := tt.Find("Episode Tile S01E850"); !ok {
		t.Fatal("expected Ep 850 visible when searching 850")
	}
	w.detailEpisodeQuery.Set("9999")
	tt.Frame()
	if _, ok := tt.Find("Detail Episode Search Empty"); !ok {
		t.Fatal("expected empty search state for 9999")
	}
	w.scrollFor("detail").ScrollTo(0, 120)
	tt.Frame()
	if err := tt.Click("Clear Episode Search Empty"); err != nil {
		t.Fatalf("click clear search: %v", err)
	}
	tt.Frame()
	if w.detailEpisodeQuery.Peek() != "" {
		t.Fatal("expected empty query after clear")
	}

	// Switch to Compact List view -> mounts Detail Episodes Compact List.
	if err := tt.Click("Episode View Compact List"); err != nil {
		t.Fatalf("click Compact List view: %v", err)
	}
	tt.Frame()
	if _, ok := tt.Find("Detail Episodes Compact List"); !ok {
		t.Fatal("expected Detail Episodes Compact List")
	}

	// Switch to Cards view -> mounts paged Detail Episodes Card Grid without "1286. 第1286集" duplication.
	if err := tt.Click("Episode View Cards"); err != nil {
		t.Fatalf("click Cards view: %v", err)
	}
	tt.Frame()
	if _, ok := tt.Find("Detail Episodes Card Grid"); !ok {
		t.Fatal("expected Detail Episodes Card Grid")
	}
	if tt.HasText("1286. 第1286集") {
		t.Fatal("expected generic title deduplication (no '1286. 第1286集')")
	}
	if !tt.HasText("第1286集") {
		t.Fatal("expected clean headline '第1286集' in Cards view")
	}

	// Switching to Season 2 (1 episode <= 24) cleanly reverts to the horizontal shelf.
	if err := tt.Click("剧场版特典"); err != nil {
		t.Fatalf("click Season 2 tab: %v", err)
	}
	tt.Frame()
	if _, ok := tt.Find("Detail Large Episode Navigator"); ok {
		t.Fatal("did not expect Large Episode Navigator for 1-episode season")
	}
	if _, ok := tt.Find("Detail Episodes Row"); !ok {
		t.Fatal("expected standard horizontal Detail Episodes Row for short season")
	}

	assertReactiveClean(t, tt)

	// Compact / Phone viewport check (375×812).
	wPhone := New(WelcomeDeps{
		Config:    cfg,
		History:   hist,
		Library:   lib,
		Sources:   srcs,
		Downloads: dls,
	})
	ttPhone := ui.NewTester(wPhone.View(), 375, 812)
	t.Cleanup(ttPhone.Close)
	ttPhone.Frame()
	wPhone.OpenDetail(conan.ID)
	ttPhone.Frame()
	ttPhone.Advance(500 * time.Millisecond)
	ttPhone.Frame()

	for _, lbl := range []string{
		"Detail Large Episode Navigator",
		"Detail Episode Toolbar",
		"Detail Episode Range Bar",
		"Detail Episodes Number Grid",
	} {
		box := findUnclipped(t, ttPhone, lbl)
		assertWithinViewportX(t, lbl, box, 375)
	}
	assertReactiveClean(t, ttPhone)
}

func TestEpisodeActionsAreInContextMenu(t *testing.T) {
	for _, layout := range []string{"thumbnail card", "compact row"} {
		t.Run(layout, func(t *testing.T) {
			lib, downloads := &stubLibrary{}, &stubDownloads{}
			w := New(WelcomeDeps{Library: lib, Downloads: downloads})
			detail := &MediaDetail{ID: "series", Kind: MediaSeries, Title: "Test Series"}
			ep := Episode{
				ID: "pilot", SeasonNum: 1, EpisodeNum: 1, Title: "Pilot",
				PlayURL: "https://example.test/pilot.mkv", SourceID: "nas", RemotePath: "/pilot.mkv",
				Watched: layout == "compact row",
			}
			colors := func() studio.Colors { return studio.DarkColors }
			still := ui.NewSignal(artworkSlot{})
			tt := ui.NewTester(func() {
				w.poster.bind()
				if layout == "compact row" {
					w.renderEpisodeCompactRow(detail, ep, false, colors)
				} else {
					w.renderEpisodeCard(detail, ep, still, colors)
				}
			}, 640, 400)
			t.Cleanup(tt.Close)

			label := "S01E01 Pilot"
			watchLabel := i18n.T("welcome.detail.markWatched")
			if ep.Watched {
				watchLabel = i18n.T("welcome.detail.markUnwatched")
			}
			downloadLabel := i18n.T("welcome.detail.download")
			if err := tt.Hover(label); err != nil {
				t.Fatal(err)
			}
			for _, action := range []string{watchLabel, downloadLabel} {
				if _, ok := tt.Find(action + " S01E01"); ok {
					t.Fatalf("hover exposes a separate %q button", action)
				}
			}
			if err := tt.RightClick(label); err != nil {
				t.Fatal(err)
			}
			wantMenu := []string{i18n.T("welcome.spotlight.playNow"), watchLabel, downloadLabel}
			if got := tt.Menu(); !slices.Equal(got, wantMenu) {
				t.Fatalf("episode menu = %v, want %v", got, wantMenu)
			}
			if err := tt.ChooseMenuItem(watchLabel); err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(lib.watched, []string{"series:pilot"}) {
				t.Fatalf("watch action targeted %v", lib.watched)
			}
			if err := tt.RightClick(label); err != nil {
				t.Fatal(err)
			}
			if err := tt.ChooseMenuItem(downloadLabel); err != nil {
				t.Fatal(err)
			}
			waitForCondition(t, tt, "episode download", func() bool {
				tasks := downloads.ListTasks()
				return len(tasks) == 1 && tasks[0].SourceID == ep.SourceID && tasks[0].RemotePath == ep.RemotePath
			})
		})
	}
}

func TestRenderLargeEpisodeVisualSnapshots(t *testing.T) {
	outDir := os.Getenv("BEEPLAYER_RENDER_LARGE_EP_SNAPSHOTS")
	if outDir == "" {
		t.Skip("set BEEPLAYER_RENDER_LARGE_EP_SNAPSHOTS=/path/to/dir to render visual PNG snapshots")
	}
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		t.Fatal(err)
	}

	prevLocale := i18n.Locale()
	i18n.ApplyLocale("zh-Hans")
	t.Cleanup(func() { i18n.ApplyLocale(prevLocale) })

	cfg, hist, lib, srcs, dls := makeFullFixture(t)
	conan := makeLargeSeriesFixture(1286, true)
	lib.details[conan.ID] = conan

	artMap := map[string]*ui.Bitmap{
		"bd-conan": makeGradientBitmap(960, 540, color.RGBA{26, 44, 72, 255}, color.RGBA{92, 134, 186, 255}, color.RGBA{214, 228, 246, 255}),
		"ps-conan": makeGradientBitmap(320, 480, color.RGBA{22, 38, 66, 255}, color.RGBA{66, 112, 168, 255}, color.RGBA{196, 218, 242, 255}),
	}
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

	renderTheme := func(prefix string, theme config.Theme) {
		_ = cfg.Set(config.KeyThemeMaterial, theme)
		w := New(WelcomeDeps{
			Config:    cfg,
			History:   hist,
			Library:   lib,
			Sources:   srcs,
			Downloads: dls,
			ArtworkLoader: func(_ context.Context, key string) (*ui.Bitmap, bool) {
				b, ok := artMap[key]
				return b, ok
			},
		})
		w.thumbMu.Lock()
		for k, b := range artMap {
			w.posters["art:"+k] = posterCacheEntry{bmp: b}
		}
		w.thumbMu.Unlock()

		tt := ui.NewTester(w.View(), 1280, 860)
		tt.SetDark(theme == config.ThemeDark)
		tt.SetLocale("zh-Hans")
		tt.SetTitleBar(ui.TitleBar{Height: 52, Left: 78, Bottom: 30, ControlsLeft: 20})
		t.Cleanup(tt.Close)
		tt.Frame()
		w.OpenDetail(conan.ID)
		tt.Frame()
		tt.Advance(600 * time.Millisecond)
		tt.Frame()
		// Scroll down slightly so Season Tabs + Large Episode Navigator fill the frame.
		if sv := w.scrollFor("detail"); sv != nil {
			sv.ScrollTo(0, 320)
			tt.Frame()
		}
		savePNG(prefix+"_grid.png", tt.Image())

		_ = tt.Click("Episode View Compact List")
		tt.Frame()
		savePNG(prefix+"_list.png", tt.Image())

		_ = tt.Click("Episode View Cards")
		tt.Frame()
		savePNG(prefix+"_cards.png", tt.Image())
	}

	renderTheme("light", config.ThemeLight)
	renderTheme("dark", config.ThemeDark)
}
