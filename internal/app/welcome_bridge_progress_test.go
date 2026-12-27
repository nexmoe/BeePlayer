package app

import (
	"testing"
	"time"

	"github.com/nexmoe/BeePlayer/internal/library"
	"github.com/nexmoe/BeePlayer/internal/ui/welcome"
)

func TestWelcomeLibraryIndexCardPlaybackProgress(t *testing.T) {
	now := time.Now().Truncate(time.Second)

	makeIndex := func() welcomeLibraryIndex {
		return welcomeLibraryIndex{
			files: map[string][]library.MediaFile{
				"ep-1":    {{ID: "f-ep-1", EpisodeID: "ep-1", SourceID: "src-1", Path: "/s/e01.mkv", DurationSec: 1500}},
				"ep-2":    {{ID: "f-ep-2", EpisodeID: "ep-2", SourceID: "src-1", Path: "/s/e02.mkv", DurationSec: 1500}},
				"ep-3":    {{ID: "f-ep-3", EpisodeID: "ep-3", SourceID: "src-1", Path: "/s/e03.mkv", DurationSec: 1500}},
				"movie-1": {{ID: "f-m-1", ItemID: "movie-1", SourceID: "src-1", Path: "/m/movie.mkv", DurationSec: 6000}},
			},
			episodes: map[string][]library.Episode{
				"series-1": {
					{ID: "ep-1", SeriesID: "series-1", SeasonNum: 1, EpisodeNum: 1, RuntimeSec: 1500},
					{ID: "ep-2", SeriesID: "series-1", SeasonNum: 1, EpisodeNum: 2, RuntimeSec: 1500},
					{ID: "ep-3", SeriesID: "series-1", SeasonNum: 1, EpisodeNum: 3, RuntimeSec: 1500},
				},
			},
			progress: map[string]library.WatchProgress{},
			sources: map[string]library.Source{
				"src-1": {ID: "src-1", Name: "Local", Kind: "local"},
			},
			favorites:             map[string]bool{},
			completedByFile:       map[string]library.Download{},
			completedBySourcePath: map[sourcePathKey]library.Download{},
			activeByFile:          map[string]bool{},
			activeBySourcePath:    map[sourcePathKey]bool{},
		}
	}

	seriesItem := library.MediaItem{ID: "series-1", Kind: string(welcome.MediaSeries), Title: "Edgerunners"}
	movieItem := library.MediaItem{ID: "movie-1", Kind: string(welcome.MediaMovie), Title: "Paprika Western"}

	t.Run("unstarted series populates unwatched count", func(t *testing.T) {
		idx := makeIndex()
		card := idx.card(seriesItem, "")
		if card.EpisodeCount != 3 || card.UnwatchedCount != 3 || card.WatchedCount != 0 {
			t.Fatalf("counts = (%d total, %d unwatched, %d watched), want (3, 3, 0)", card.EpisodeCount, card.UnwatchedCount, card.WatchedCount)
		}
		if !card.Unwatched || card.Watched {
			t.Fatalf("flags = (Unwatched=%v, Watched=%v), want (true, false)", card.Unwatched, card.Watched)
		}
	})

	t.Run("series mid-episode populates active episode and position", func(t *testing.T) {
		idx := makeIndex()
		idx.progress["f-ep-1"] = library.WatchProgress{MediaKey: "f-ep-1", Watched: true, DurationSec: 1500, PositionSec: 1500, LastPlayedAt: now.Add(-2 * time.Hour)}
		idx.progress["f-ep-2"] = library.WatchProgress{MediaKey: "f-ep-2", Watched: false, DurationSec: 1500, PositionSec: 600, LastPlayedAt: now.Add(-1 * time.Hour)}

		card := idx.card(seriesItem, "")
		if card.WatchedCount != 1 || card.UnwatchedCount != 2 {
			t.Fatalf("counts = (watched=%d, unwatched=%d), want (1, 2)", card.WatchedCount, card.UnwatchedCount)
		}
		if card.CurrentSeason != 1 || card.CurrentEpisode != 2 || card.EpisodeCode != "S01E02" {
			t.Fatalf("current ep = (S%dE%d %q), want (S1E2 S01E02)", card.CurrentSeason, card.CurrentEpisode, card.EpisodeCode)
		}
		if card.Position != 600*time.Second || card.ProgressDur != 1500*time.Second {
			t.Fatalf("progress = (%v / %v), want (10m / 25m)", card.Position, card.ProgressDur)
		}
	})

	t.Run("series between episodes populates next-up episode", func(t *testing.T) {
		idx := makeIndex()
		idx.progress["f-ep-1"] = library.WatchProgress{MediaKey: "f-ep-1", Watched: true, LastPlayedAt: now.Add(-1 * time.Hour)}

		card := idx.card(seriesItem, "")
		if card.WatchedCount != 1 || card.UnwatchedCount != 2 {
			t.Fatalf("counts = (watched=%d, unwatched=%d), want (1, 2)", card.WatchedCount, card.UnwatchedCount)
		}
		if card.CurrentSeason != 1 || card.CurrentEpisode != 2 || card.EpisodeCode != "S01E02" {
			t.Fatalf("next ep = (S%dE%d %q), want (S1E2 S01E02)", card.CurrentSeason, card.CurrentEpisode, card.EpisodeCode)
		}
		if card.Position != 0 {
			t.Fatalf("Position = %v, want 0", card.Position)
		}
	})

	t.Run("fully watched series marks card watched", func(t *testing.T) {
		idx := makeIndex()
		idx.progress["f-ep-1"] = library.WatchProgress{MediaKey: "f-ep-1", Watched: true, LastPlayedAt: now}
		idx.progress["f-ep-2"] = library.WatchProgress{MediaKey: "f-ep-2", Watched: true, LastPlayedAt: now}
		idx.progress["f-ep-3"] = library.WatchProgress{MediaKey: "f-ep-3", Watched: true, LastPlayedAt: now}

		card := idx.card(seriesItem, "")
		if !card.Watched || card.Unwatched || card.UnwatchedCount != 0 || card.WatchedCount != 3 {
			t.Fatalf("watched series = (Watched=%v, Unwatched=%v, UnwatchedCount=%d, WatchedCount=%d)", card.Watched, card.Unwatched, card.UnwatchedCount, card.WatchedCount)
		}
	})

	t.Run("movie in-progress and watched via file progress", func(t *testing.T) {
		idx := makeIndex()
		idx.progress["f-m-1"] = library.WatchProgress{MediaKey: "f-m-1", PositionSec: 1800, DurationSec: 6000, LastPlayedAt: now}

		card := idx.card(movieItem, "")
		if card.Watched || !card.Unwatched {
			t.Fatalf("in-progress movie flags = (Watched=%v, Unwatched=%v), want (false, true)", card.Watched, card.Unwatched)
		}
		if card.Position != 1800*time.Second || card.ProgressDur != 6000*time.Second {
			t.Fatalf("movie progress = (%v / %v), want (30m / 100m)", card.Position, card.ProgressDur)
		}

		idx.progress["f-m-1"] = library.WatchProgress{MediaKey: "f-m-1", Watched: true, PositionSec: 6000, DurationSec: 6000, LastPlayedAt: now}
		card = idx.card(movieItem, "")
		if !card.Watched || card.Unwatched || card.Position != 0 {
			t.Fatalf("watched movie = (Watched=%v, Unwatched=%v, Position=%v), want (true, false, 0)", card.Watched, card.Unwatched, card.Position)
		}
	})
}
