package app

import (
	"fmt"
	"os"
	"runtime"
	"testing"
	"time"

	"github.com/nexmoe/BeePlayer/internal/library"
	"github.com/nexmoe/BeePlayer/internal/ui/welcome"
)

func BenchmarkNewApplicationCold(b *testing.B) {
	root := b.TempDir()
	// Redirect the default thumbnail cache into each fresh profile.
	cacheEnv := "XDG_CACHE_HOME"
	switch runtime.GOOS {
	case "darwin":
		cacheEnv = "HOME"
	case "windows":
		cacheEnv = "LOCALAPPDATA"
	}
	b.Setenv(cacheEnv, root)
	b.Setenv("BEEPLAYER_SAFE_MODE", "0")
	b.ReportAllocs()
	b.StopTimer()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		dir, err := os.MkdirTemp(root, "profile-")
		if err != nil {
			b.Fatal(err)
		}
		if err := os.Setenv(cacheEnv, dir); err != nil {
			b.Fatal(err)
		}

		b.StartTimer()
		app, err := NewApplication(dir)
		if err != nil {
			b.Fatal(err)
		}
		err = app.Shutdown()
		b.StopTimer()
		if err != nil {
			b.Fatal(err)
		}
		if err := os.RemoveAll(dir); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkWelcomeLibraryIndex1000(b *testing.B) {
	const movies, series, episodes = 500, 50, 10
	ctx := b.Context()
	db, err := library.Open(ctx, ":memory:")
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() {
		if err := db.Close(); err != nil {
			b.Error(err)
		}
	})
	app := &Application{LibraryDB: db}
	app.media.ctx = ctx
	app.media.once.Do(func() {}) // Keep the fixture isolated from background services.
	wl := welcomeLibrary{welcomeBridge{app: app}}

	check := func(err error) {
		b.Helper()
		if err != nil {
			b.Fatal(err)
		}
	}
	source := library.Source{ID: "src", Kind: "webdav", Name: "Benchmark NAS"}
	check(db.PutSource(ctx, source))
	playedAt := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	putFile := func(itemID, episodeID string, progress bool) {
		b.Helper()
		key := firstNonempty(episodeID, itemID)
		file := library.MediaFile{ID: "file-" + key, ItemID: itemID, EpisodeID: episodeID, SourceID: source.ID,
			Path: key + ".mkv", DurationSec: 3600, Size: 1 << 30, CodecSummaryJSON: `{"Resolution":"1080p","VideoCodec":"hevc"}`}
		check(db.PutMediaFile(ctx, file))
		if progress {
			check(db.PutWatchProgress(ctx, library.WatchProgress{
				MediaKey: file.ID, PositionSec: 900, DurationSec: file.DurationSec, LastPlayedAt: playedAt,
			}))
		}
	}
	for i := range movies {
		id := fmt.Sprintf("movie-%03d", i)
		check(db.PutMediaItem(ctx, library.MediaItem{ID: id, Title: id, Kind: "movie"}))
		putFile(id, "", i%10 == 0)
	}
	for i := range series {
		id := fmt.Sprintf("series-%02d", i)
		check(db.PutMediaItem(ctx, library.MediaItem{ID: id, Title: id, Kind: "series"}))
		for j := range episodes {
			ep := library.Episode{ID: fmt.Sprintf("%s-%02d", id, j), SeriesID: id, SeasonNum: 1, EpisodeNum: j + 1}
			check(db.PutEpisode(ctx, ep))
			putFile(id, ep.ID, j == 0)
		}
	}

	b.Run("Build", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			// Discard the cache key so the real bridge rebuilds and publishes its snapshot.
			app.media.welcomeIndex.db = nil
			idx := wl.index()
			if len(idx.items) != movies+series || len(idx.episodeByID) != series*episodes ||
				len(idx.fileByID) != movies+series*episodes || len(idx.progress) != movies/10+series {
				b.Fatal("incomplete welcome index")
			}
		}
	})
	b.Run("Cached", func(b *testing.B) {
		idx := wl.index()
		b.ReportAllocs()
		for b.Loop() {
			cached := wl.index()
			if cached.episodeByID["series-00-00"] != idx.episodeByID["series-00-00"] ||
				cached.progress["file-series-00-00"].PositionSec != 900 {
				b.Fatal("changed or incomplete cached welcome index")
			}
		}
	})
	b.Run("CachedGridAndDetail", func(b *testing.B) {
		_ = wl.index()
		b.ReportAllocs()
		for b.Loop() {
			cards := wl.ListMedia(welcome.MediaAll, false)
			detail, ok := wl.GetDetail("series-00")
			if len(cards) != movies+series || !ok || len(detail.Seasons) != 1 ||
				len(detail.Seasons[0].Episodes) != episodes || detail.Seasons[0].Episodes[0].Progress != 15*time.Minute {
				b.Fatal("incomplete welcome grid or series detail")
			}
		}
	})
}
