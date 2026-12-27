package welcome

import (
	"math"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/i18n"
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
