package welcome

import (
	"math"
	"strings"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/platform"
	"github.com/nexmoe/BeePlayer/internal/ui/studio"
)

func TestMediaCardProgressRatio(t *testing.T) {
	movieInProgress := MediaCard{
		Kind:        MediaMovie,
		Unwatched:   true,
		Position:    30 * time.Minute,
		ProgressDur: 100 * time.Minute,
	}
	if got := movieInProgress.ProgressRatio(); math.Abs(float64(got-0.3)) > 1e-4 {
		t.Fatalf("movie ProgressRatio = %v, want 0.3", got)
	}

	movieWatched := MediaCard{
		Kind:        MediaMovie,
		Watched:     true,
		Position:    100 * time.Minute,
		ProgressDur: 100 * time.Minute,
	}
	if got := movieWatched.ProgressRatio(); got != 0 {
		t.Fatalf("watched movie ProgressRatio = %v, want 0", got)
	}

	seriesMidEp := MediaCard{
		Kind:           MediaSeries,
		EpisodeCount:   10,
		WatchedCount:   2,
		UnwatchedCount: 8,
		Unwatched:      true,
		CurrentSeason:  1,
		CurrentEpisode: 3,
		Position:       12 * time.Minute,
		ProgressDur:    24 * time.Minute,
	}
	if got := seriesMidEp.EpisodeProgressRatio(); math.Abs(float64(got-0.5)) > 1e-4 {
		t.Fatalf("series EpisodeProgressRatio = %v, want 0.5", got)
	}
	if got := seriesMidEp.ProgressRatio(); math.Abs(float64(got-0.25)) > 1e-4 {
		t.Fatalf("series ProgressRatio = %v, want 0.25", got)
	}

	seriesBetweenEps := MediaCard{
		Kind:           MediaSeries,
		EpisodeCount:   10,
		WatchedCount:   3,
		UnwatchedCount: 7,
		Unwatched:      true,
		CurrentSeason:  1,
		CurrentEpisode: 4,
	}
	if got := seriesBetweenEps.ProgressRatio(); math.Abs(float64(got-0.3)) > 1e-4 {
		t.Fatalf("between-episode series ProgressRatio = %v, want 0.3", got)
	}

	seriesWatched := MediaCard{
		Kind:         MediaSeries,
		EpisodeCount: 10,
		WatchedCount: 10,
		Watched:      true,
	}
	if got := seriesWatched.ProgressRatio(); got != 0 {
		t.Fatalf("watched series ProgressRatio = %v, want 0", got)
	}
}

func TestFormatMediaCardStatus(t *testing.T) {
	// Verify zh-Hans translations directly via i18n.In.
	if got := i18n.In("zh-Hans", "welcome.card.episodeNum", map[string]any{"episode": 3}); got != "第3集" {
		t.Fatalf("zh-Hans episodeNum = %q, want %q", got, "第3集")
	}
	if got := i18n.In("zh-Hans", "welcome.card.progressPct", map[string]any{"pct": 40}); got != "已看 40%" {
		t.Fatalf("zh-Hans progressPct = %q, want %q", got, "已看 40%")
	}
	if got := i18n.In("zh-Hans", "welcome.card.watched"); got != "已看完" {
		t.Fatalf("zh-Hans watched = %q, want %q", got, "已看完")
	}

	// Series mid-episode (Season 1)
	txt, active := formatMediaCardStatus(MediaCard{
		Kind:           MediaSeries,
		EpisodeCount:   10,
		WatchedCount:   2,
		UnwatchedCount: 8,
		CurrentSeason:  1,
		CurrentEpisode: 3,
		Position:       10 * time.Minute,
		ProgressDur:    25 * time.Minute,
	})
	wantEp3 := i18n.Tf("welcome.card.episodeNum", map[string]any{"episode": 3}) + " · 40%"
	if !active || txt != wantEp3 {
		t.Fatalf("series S1 mid-ep = (%q, %v), want (%q, true)", txt, active, wantEp3)
	}

	// Series mid-episode (Season 2)
	txt, active = formatMediaCardStatus(MediaCard{
		Kind:           MediaSeries,
		EpisodeCount:   20,
		WatchedCount:   12,
		UnwatchedCount: 8,
		CurrentSeason:  2,
		CurrentEpisode: 3,
		Position:       10 * time.Minute,
		ProgressDur:    20 * time.Minute,
	})
	if !active || txt != "S2E3 · 50%" {
		t.Fatalf("series S2 mid-ep = (%q, %v), want (%q, true)", txt, active, "S2E3 · 50%")
	}

	// Series between episodes
	txt, active = formatMediaCardStatus(MediaCard{
		Kind:           MediaSeries,
		EpisodeCount:   10,
		WatchedCount:   2,
		UnwatchedCount: 8,
		CurrentSeason:  1,
		CurrentEpisode: 3,
	})
	wantBetween := i18n.Tf("welcome.card.episodeNum", map[string]any{"episode": 3}) + " · 2/10"
	if !active || txt != wantBetween {
		t.Fatalf("series between eps = (%q, %v), want (%q, true)", txt, active, wantBetween)
	}

	// Series all watched
	txt, active = formatMediaCardStatus(MediaCard{
		Kind:         MediaSeries,
		EpisodeCount: 10,
		WatchedCount: 10,
		Watched:      true,
	})
	wantSeriesWatched := i18n.T("welcome.card.watched") + " · " + i18n.Tf("welcome.card.totalEpisodes", map[string]any{"count": 10})
	if active || txt != wantSeriesWatched {
		t.Fatalf("series watched = (%q, %v), want (%q, false)", txt, active, wantSeriesWatched)
	}

	// Movie in progress
	txt, active = formatMediaCardStatus(MediaCard{
		Kind:        MediaMovie,
		Unwatched:   true,
		Position:    30 * time.Minute,
		ProgressDur: 100 * time.Minute,
	})
	wantMoviePrefix := i18n.Tf("welcome.card.progressPct", map[string]any{"pct": 30}) + " · "
	if !active || !strings.HasPrefix(txt, wantMoviePrefix) {
		t.Fatalf("movie in-progress = (%q, %v), want prefix %q", txt, active, wantMoviePrefix)
	}

	// Movie watched
	txt, active = formatMediaCardStatus(MediaCard{
		Kind:    MediaMovie,
		Watched: true,
	})
	if active || txt != i18n.T("welcome.card.watched") {
		t.Fatalf("movie watched = (%q, %v), want (%q, false)", txt, active, i18n.T("welcome.card.watched"))
	}

	// Unstarted returns empty
	txt, active = formatMediaCardStatus(MediaCard{
		Kind:           MediaSeries,
		EpisodeCount:   10,
		UnwatchedCount: 10,
		Unwatched:      true,
	})
	if active || txt != "" {
		t.Fatalf("unstarted series = (%q, %v), want empty", txt, active)
	}
}

func TestPosterAndVideoCardsRenderPlaybackProgress(t *testing.T) {
	prevLocale := i18n.Locale()
	t.Cleanup(func() { i18n.ApplyLocale(prevLocale) })
	i18n.ApplyLocale("zh-Hans")

	cfg, hist, lib, srcs, dls := makeFullFixture(t)
	now := time.Now()
	lib.mu.Lock()
	lib.cards = []MediaCard{
		{
			ID:             "series-progress",
			Kind:           MediaSeries,
			Title:          "赛博朋克：边缘行者",
			Year:           2022,
			Genres:         []string{"科幻"},
			Rating:         8.3,
			EpisodeCount:   10,
			WatchedCount:   2,
			UnwatchedCount: 8,
			Unwatched:      true,
			CurrentSeason:  1,
			CurrentEpisode: 3,
			EpisodeCode:    "S01E03",
			Position:       10 * time.Minute,
			ProgressDur:    25 * time.Minute,
			AddedAt:        now.Add(-1 * time.Hour),
		},
		{
			ID:        "movie-watched",
			Kind:      MediaMovie,
			Title:     "Paprika Western",
			Year:      2006,
			Tags:      []string{"4K"},
			Watched:   true,
			Unwatched: false,
			AddedAt:   now.Add(-2 * time.Hour),
		},
		{
			ID:          "video-progress",
			Kind:        MediaVideo,
			Title:       "HDR Demo Clip",
			Year:        2025,
			Creator:     "Demo Studio",
			Duration:    20 * time.Minute,
			Position:    5 * time.Minute,
			ProgressDur: 20 * time.Minute,
			Unwatched:   true,
			AddedAt:     now.Add(-3 * time.Hour),
		},
	}
	lib.mu.Unlock()

	w := New(WelcomeDeps{
		Config:    cfg,
		History:   hist,
		Library:   lib,
		Sources:   srcs,
		Downloads: dls,
		Version:   "test",
	})
	w.SelectNav(NavAllMedia)

	tt := ui.NewTester(w.View(), 1200, 900)
	t.Cleanup(tt.Close)
	tt.Frame()

	if _, ok := tt.Find("Poster Progress 赛博朋克：边缘行者"); !ok {
		t.Fatalf("expected progress bar on in-progress series poster card")
	}
	if _, ok := tt.Find("Poster Progress Text 赛博朋克：边缘行者"); !ok {
		t.Fatalf("expected progress text on in-progress series poster card")
	}
	if _, ok := tt.Find("Watched Badge Paprika Western"); !ok {
		t.Fatalf("expected watched badge on watched movie poster card")
	}
	if _, ok := tt.Find("Poster Progress Paprika Western"); ok {
		t.Fatalf("did not expect progress bar on watched movie poster card")
	}
	if _, ok := tt.Find("Video Progress HDR Demo Clip"); !ok {
		t.Fatalf("expected progress bar on in-progress video card")
	}
	if _, ok := tt.Find("Video Progress Text HDR Demo Clip"); !ok {
		t.Fatalf("expected progress text on in-progress video card")
	}
}

func TestCoverPlayIndicatorRulesAndLiquidGlass(t *testing.T) {
	resetBigScreenPlatform(t)
	cfg, hist, lib, srcs, dls := makeFullFixture(t)
	lib.mu.Lock()
	lib.cards = append(lib.cards, MediaCard{
		ID:       "v-hdr",
		Kind:     MediaVideo,
		Title:    "HDR Demo Clip",
		Duration: 12 * time.Minute,
		Watched:  true,
		AddedAt:  time.Now().Add(-30 * time.Minute),
	})
	lib.mu.Unlock()
	w := New(WelcomeDeps{
		Config:    cfg,
		History:   hist,
		Library:   lib,
		Sources:   srcs,
		Downloads: dls,
		Version:   "test",
	})
	mounted := ui.NewSignal(false)
	view := w.View()
	tt := ui.NewTester(func() { ui.Show(mounted.Get, view) }, 1200, 900)
	t.Cleanup(tt.Close)
	tt.SetNativeGlass(true)
	tt.SetLocale("en")
	mounted.Set(true)
	tt.Frame()

	assertNoPlayOverlay := func(ctx string) {
		t.Helper()
		for _, info := range tt.AccessAll() {
			if strings.Contains(info.Name, "Play Overlay") {
				t.Fatalf("%s: unexpected play overlay %q on detail card", ctx, info.Name)
			}
		}
	}

	// 1. Continue Hero card (Home): only playable expanded card gets Liquid Glass play overlay.
	if err := tt.Hover("Continue Severance"); err != nil {
		t.Fatalf("hover Continue Severance: %v", err)
	}
	tt.Advance(250 * time.Millisecond)
	r, ok := tt.Find("Continue Hero Play Overlay Severance")
	if !ok || r.W != 42 || r.H != 42 {
		t.Fatalf("expected 42x42 Continue Hero Play Overlay Severance, got (%+v, %v)", r, ok)
	}
	glassImg := tt.Image()
	if sample := glassImg.RGBAAt(int(r.Center().X), int(r.Y+7)); sample.A != 255 {
		t.Fatalf("play indicator punched through the cover instead of drawing glass over it: %v", sample)
	}
	centerPx := glassImg.RGBAAt(int(r.X+r.W/2), int(r.Y+r.H/2))
	if centerPx.R < 200 || centerPx.G < 200 || centerPx.B < 200 {
		t.Fatalf("expected crisp white play glyph at center of Liquid Glass overlay, got %+v", centerPx)
	}

	// Non-playable Continue Hero card (falls back to Detail) must NOT have play overlay.
	lib.mu.Lock()
	lib.cont[0].URL = ""
	lib.mu.Unlock()
	w.Refresh()
	tt.Advance(50 * time.Millisecond)
	tt.Frame()
	if _, ok := tt.Find("Continue Hero Play Overlay Severance"); ok {
		t.Fatalf("did not expect play overlay when Continue card falls back to detail page")
	}

	// 2. Poster & Video cards (All Media -> open Detail): MUST NOT have play overlay even on hover.
	w.SelectNav(NavAllMedia)
	tt.Frame()
	tt.Advance(300 * time.Millisecond)

	if err := tt.Hover("Dune: Part Two"); err != nil {
		t.Fatalf("hover poster card: %v", err)
	}
	tt.Advance(250 * time.Millisecond)
	assertNoPlayOverlay("posterCard hovered")

	w.SelectNav(NavVideos)
	tt.Frame()
	tt.Advance(300 * time.Millisecond)
	if err := tt.Hover("HDR Demo Clip"); err != nil {
		t.Fatalf("hover video card: %v", err)
	}
	tt.Advance(250 * time.Millisecond)
	assertNoPlayOverlay("videoWideCard hovered")

	// 3. Recents grid card (opens Player): MUST have Liquid Glass play overlay.
	w.SelectNav(NavRecents)
	tt.Frame()
	tt.Advance(300 * time.Millisecond)
	if err := tt.Hover("LocalClip.mp4"); err != nil {
		t.Fatalf("hover recent card: %v", err)
	}
	tt.Advance(250 * time.Millisecond)
	if r, ok := tt.Find("Recent Play Overlay LocalClip.mp4"); !ok || r.W != 38 || r.H != 38 {
		t.Fatalf("expected 38x38 Recent Play Overlay LocalClip.mp4, got (%+v, %v)", r, ok)
	}

	// 4. Downloads completed card (opens Player): MUST have Liquid Glass play overlay.
	w.SelectNav(NavDownloads)
	tt.Frame()
	tt.Advance(300 * time.Millisecond)
	if err := tt.Hover("Play Severance S01E01"); err != nil {
		t.Fatalf("hover completed download card: %v", err)
	}
	tt.Advance(250 * time.Millisecond)
	if r, ok := tt.Find("Download Play Overlay Severance S01E01"); !ok || r.W != 38 || r.H != 38 {
		t.Fatalf("expected 38x38 Download Play Overlay Severance S01E01, got (%+v, %v)", r, ok)
	}

	// 5. Detail Episode card (opens Player): MUST have Liquid Glass play overlay + unified watched badge.
	w.OpenDetail("s-severance")
	tt.Frame()
	tt.Advance(400 * time.Millisecond)
	if err := tt.Hover("S01E01 Good News About Hell"); err != nil {
		t.Fatalf("hover episode card: %v", err)
	}
	tt.Advance(250 * time.Millisecond)
	epOverlay, ok := tt.Find("Episode Play Overlay S01E01")
	if !ok || epOverlay.W != 38 || epOverlay.H != 38 {
		t.Fatalf("expected 38x38 Episode Play Overlay S01E01, got (%+v, %v)", epOverlay, ok)
	}
	if _, ok := tt.Find("Episode Watched Badge S01E01"); !ok {
		t.Fatalf("expected Episode Watched Badge S01E01 on watched episode")
	}
	epGlassImg := tt.Image()

	// 6. Reduced glass fallback renders distinct surface while keeping play overlay functional.
	w.SetReducedGlass(true)
	tt.Frame()
	if r, ok := tt.Find("Episode Play Overlay S01E01"); !ok || r.W != 38 || r.H != 38 {
		t.Fatalf("expected fallback Episode Play Overlay S01E01 with reduced glass, got (%+v, %v)", r, ok)
	}
	epReducedImg := tt.Image()
	sampleX, sampleY := int(epOverlay.X+epOverlay.W/2), int(epOverlay.Y+4)
	if epGlassImg.RGBAAt(sampleX, sampleY) == epReducedImg.RGBAAt(sampleX, sampleY) {
		t.Fatalf("expected Liquid Glass overlay pixel at (%d,%d) to differ from reduced-glass fallback", sampleX, sampleY)
	}

	// 7. Big Screen mode hides hover play overlay.
	platform.SetBigScreenMode(true)
	tt.Frame()
	tt.Frame()
	if _, ok := tt.Find("Episode Play Overlay S01E01"); ok {
		t.Fatalf("expected Episode Play Overlay S01E01 hidden in Big Screen mode")
	}

	assertReactiveClean(t, tt)
}

func TestContinueWideCardPlayOverlayCondition(t *testing.T) {
	cfg, hist, lib, srcs, dls := makeFullFixture(t)
	w := New(WelcomeDeps{
		Config:    cfg,
		History:   hist,
		Library:   lib,
		Sources:   srcs,
		Downloads: dls,
	})

	renderItems := func(items []ContinueItem) *ui.Tester {
		tt := ui.NewTester(func() {
			ui.Row().Style(s.Gap(16), s.Padding(16)).Children(func() {
				colors := func() studio.Colors { return studio.DarkColors }
				for _, it := range items {
					w.continueWideCard(t.Context(), it, colors)
				}
			})
		}, 800, 600)
		tt.Frame()
		return tt
	}

	items := []ContinueItem{
		{ID: "playable", Title: "Playable Item", URL: "http://127.0.0.1:9999/a.mkv", Position: 10 * time.Second, Duration: time.Minute},
		{ID: "detail-only", MediaID: "m-dune", Title: "Detail Fallback Item", URL: "", Position: 10 * time.Second, Duration: time.Minute},
	}
	tt := renderItems(items)
	t.Cleanup(tt.Close)

	if err := tt.Hover("Continue Playable Item"); err != nil {
		t.Fatalf("hover playable continueWideCard: %v", err)
	}
	tt.Advance(250 * time.Millisecond)
	if r, ok := tt.Find("Continue Play Overlay Playable Item"); !ok || r.W != 42 || r.H != 42 {
		t.Fatalf("expected 42x42 Continue Play Overlay Playable Item, got (%+v, %v)", r, ok)
	}
	if _, ok := tt.Find("Continue Play Overlay Detail Fallback Item"); ok {
		t.Fatalf("did not expect play overlay on detail-fallback continueWideCard")
	}
}
