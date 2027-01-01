package app

import (
	"fmt"
	"os"
	"reflect"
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

func TestLazyEpisodesAndWorkProjectionEquivalence(t *testing.T) {
	ctx := t.Context()
	db, err := library.Open(ctx, ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })

	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	check(db.PutSource(ctx, library.Source{ID: "src", Kind: "local", Name: "Local"}))
	// Active series with files & watch progress.
	check(db.PutMediaItem(ctx, library.MediaItem{ID: "s-active", Title: "Active Series", Kind: "series", Year: 2025}))
	for j := 1; j <= 4; j++ {
		ep := library.Episode{ID: fmt.Sprintf("s-active-e%d", j), SeriesID: "s-active", SeasonNum: 1, EpisodeNum: j, Title: fmt.Sprintf("Ep %d", j)}
		check(db.PutEpisode(ctx, ep))
		check(db.PutMediaFile(ctx, library.MediaFile{ID: "f-" + ep.ID, ItemID: "s-active", EpisodeID: ep.ID, SourceID: "src", Path: ep.ID + ".mkv", DurationSec: 1800}))
	}
	check(db.PutWatchProgress(ctx, library.WatchProgress{MediaKey: "f-s-active-e1", PositionSec: 600, DurationSec: 1800, LastPlayedAt: time.Date(2026, 2, 1, 10, 0, 0, 0, time.UTC)}))

	// Inactive metadata-only series (single season > 1) with no files or progress.
	s2Meta := library.EncodeMediaMetadata(library.MediaMetadata{
		Seasons: map[int]library.SeasonMetadata{2: {Number: 2, Title: "Season 2", Overview: "S2 overview"}},
	})
	check(db.PutMediaItem(ctx, library.MediaItem{ID: "s-inactive", Title: "Inactive Series", Kind: "series", Year: 2024, MetadataJSON: s2Meta}))
	for j := 1; j <= 6; j++ {
		ep := library.Episode{ID: fmt.Sprintf("s-inactive-e%d", j), SeriesID: "s-inactive", SeasonNum: 2, EpisodeNum: j, Title: fmt.Sprintf("S2 Ep %d", j)}
		check(db.PutEpisode(ctx, ep))
	}

	// Projected work with work_episodes (loaded lazily via WorkProjectionHeaders + WorkEpisodes).
	workItem := library.MediaItem{
		ID: "s-active", Kind: "series", Title: "Localized Active Series", Year: 2025,
		MetadataJSON: library.EncodeMediaMetadata(library.MediaMetadata{ScrapeLanguage: "zh-CN", ManualMatch: true}),
	}
	workEps := []library.Episode{{SeriesID: "s-active", SeasonNum: 1, EpisodeNum: 1, Title: "第一集", StillKey: "still-1"}}
	if _, err := db.PutWork(ctx, "s-active", workItem, workEps); err != nil {
		t.Fatal(err)
	}

	runMode := func(threshold int) ([]welcome.MediaCard, *welcome.MediaDetail, *welcome.MediaDetail, library.PlaybackEntry) {
		prev := lazyEpisodeThreshold
		lazyEpisodeThreshold = threshold
		t.Cleanup(func() { lazyEpisodeThreshold = prev })

		a := &Application{LibraryDB: db}
		a.media.ctx = ctx
		a.media.once.Do(func() {})
		wl := welcomeLibrary{welcomeBridge{app: a}}

		idx, ok := loadWelcomeIndexForLanguage(ctx, db, "zh-CN")
		if !ok {
			t.Fatalf("loadWelcomeIndexForLanguage failed for threshold=%d", threshold)
		}
		if threshold > 0 && !idx.episodesLazy {
			t.Fatal("expected episodesLazy=true")
		}
		if threshold == 0 && idx.episodesLazy {
			t.Fatal("expected episodesLazy=false")
		}
		a.media.welcomeIndex.db = db
		a.media.welcomeIndex.snapshot = &idx
		a.media.welcomeIndex.published.Store(&idx)

		cards := wl.ListMedia(welcome.MediaAll, false)
		detActive, ok1 := wl.GetDetail("s-active")
		detInactive, ok2 := wl.GetDetail("s-inactive")
		if !ok1 || !ok2 {
			t.Fatalf("GetDetail missing: active=%v inactive=%v", ok1, ok2)
		}
		disp := idx.displayPlayback(library.PlaybackEntry{
			Item:    library.MediaItem{ID: "s-active", Kind: "series", Title: "Active Series"},
			Episode: &library.Episode{ID: "s-active-e1", SeriesID: "s-active", SeasonNum: 1, EpisodeNum: 1, Title: "Ep 1"},
		})
		return cards, detActive, detInactive, disp
	}

	eagerCards, eagerActive, eagerInactive, eagerDisp := runMode(0)
	lazyCards, lazyActive, lazyInactive, lazyDisp := runMode(1)

	if !reflect.DeepEqual(eagerCards, lazyCards) {
		t.Fatalf("cards mismatch:\neager=%+v\nlazy =%+v", eagerCards, lazyCards)
	}
	if !reflect.DeepEqual(eagerActive, lazyActive) {
		t.Fatalf("active detail mismatch:\neager=%+v\nlazy =%+v", eagerActive, lazyActive)
	}
	if !reflect.DeepEqual(eagerInactive, lazyInactive) {
		t.Fatalf("inactive detail mismatch:\neager=%+v\nlazy =%+v", eagerInactive, lazyInactive)
	}
	if !reflect.DeepEqual(eagerDisp, lazyDisp) {
		t.Fatalf("displayPlayback mismatch:\neager=%+v\nlazy =%+v", eagerDisp, lazyDisp)
	}
	if lazyDisp.Episode == nil || lazyDisp.Episode.Title != "第一集" || lazyDisp.Episode.StillKey != "still-1" {
		t.Fatalf("lazy work episodes not applied: %+v", lazyDisp.Episode)
	}
}

func TestStartupPipelinedCoreAndWait(t *testing.T) {
	dir := t.TempDir()
	a, err := newApplicationCore(dir, false)
	if err != nil {
		t.Fatal(err)
	}
	a.startupAsync.Store(true)
	a.startStartupPlugins()
	mediaDone := make(chan error, 1)
	go func() {
		mediaDone <- a.ensureMediaPlatform()
	}()
	if err := a.waitStartupPlugins(t.Context()); err != nil {
		t.Fatalf("waitStartupPlugins: %v", err)
	}
	if err := <-mediaDone; err != nil {
		t.Fatalf("prewarm ensureMediaPlatform: %v", err)
	}
	if err := a.Shutdown(); err != nil {
		t.Fatalf("Shutdown: %v", err)
	}
}
