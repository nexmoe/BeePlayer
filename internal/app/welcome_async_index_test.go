package app

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/nexmoe/BeePlayer/internal/download"
	"github.com/nexmoe/BeePlayer/internal/library"
	"github.com/nexmoe/BeePlayer/internal/plugin"
	"github.com/nexmoe/BeePlayer/internal/ui/welcome"
	"github.com/nexmoe/BeePlayer/internal/vfs"
)

// ActiveCount() is called on EVERY WelcomeWindow dataRev tick from the left sidebar rail.
// When there are no downloads (or when the catalog snapshot is already loaded), it must not
// re-query all media_files and media_items from SQLite on the main UI thread.
func TestWelcomeDownloadsActiveCountAvoidsFullCatalogScan(t *testing.T) {
	sources := welcomeSources1600(t, ":memory:")
	a := sources.app
	wl := welcomeLibrary{sources.welcomeBridge}
	wd := welcomeDownloads{sources.welcomeBridge}

	// Warm the cached catalog snapshot once.
	_ = wl.indexPtr()

	allocs := testing.AllocsPerRun(5, func() {
		if got := wd.ActiveCount(); got != 0 {
			t.Fatalf("ActiveCount = %d, want 0", got)
		}
	})
	// Previously ActiveCount() called ListTasks() -> ListAllMediaFiles + ListMediaItems,
	// allocating >5,000 objects per call on a 1,600-file catalog.
	if allocs > 50 {
		t.Fatalf("ActiveCount allocated %.0f objects/call (re-scanning SQLite instead of using cached index)", allocs)
	}

	// Verify ActiveCount and ListTasks still reflect running/queued/completed downloads accurately.
	ctx := t.Context()
	checkPluginE2E(t, a.LibraryDB.PutDownload(ctx, library.Download{
		ID: "dl-1", SourceID: "a", OriginFileID: "video-0001", RemotePath: "video-0001.mp4", LocalPath: "dl-1.mp4",
		State: download.StateRunning, DoneBytes: 50, TotalBytes: 100,
	}))
	checkPluginE2E(t, a.LibraryDB.PutDownload(ctx, library.Download{
		ID: "dl-2", SourceID: "a", OriginFileID: "video-0002", RemotePath: "video-0002.mp4", LocalPath: "dl-2.mp4",
		State: download.StateQueued,
	}))
	checkPluginE2E(t, a.LibraryDB.PutDownload(ctx, library.Download{
		ID: "dl-child", ParentID: "dl-1", SourceID: "a", OriginFileID: "video-0003", RemotePath: "video-0003.mp4", LocalPath: "dl-child.mp4",
		State: download.StateRunning,
	}))
	if got := wd.ActiveCount(); got != 2 {
		t.Fatalf("ActiveCount = %d, want 2", got)
	}
	tasks := wd.ListTasks()
	if len(tasks) != 2 || tasks[0].SourceName != "a" || tasks[0].MediaID == "" {
		t.Fatalf("unexpected download tasks: %+v", tasks)
	}
}

// In desktop UI mode (async welcome index enabled), all heavy SQLite catalog reads and
// card/index builds must happen on an independent background goroutine so neither the
// Welcome window nor the playback window ever stalls on the main UI thread.
func TestWelcomeAsyncIndexNeverBlocksMainThread(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	db, err := library.Open(ctx, ":memory:")
	checkPluginE2E(t, err)
	defer db.Close()

	a := &Application{LibraryDB: db}
	a.media.ctx = ctx
	a.media.cancel = cancel
	a.media.once.Do(func() {})
	a.VFSRegistry = &a.media.sources
	a.Library = library.NewService(db, a.VFSRegistry, nil, nil, library.ScrapeQueueOptions{})
	checkPluginE2E(t, db.PutSource(ctx, library.Source{ID: "src-1", Kind: "plugin", Name: "OpenStream", ConfigJSON: `{"pluginId":"org.beeplayer.openstream"}`}))
	checkPluginE2E(t, db.PutMediaItem(ctx, library.MediaItem{ID: "item-1", Kind: "movie", Title: "Initial Movie"}))
	checkPluginE2E(t, db.PutMediaFile(ctx, library.MediaFile{ID: "file-1", ItemID: "item-1", SourceID: "src-1", Path: "m1.mp4"}))

	wl := welcomeLibrary{welcomeBridge{app: a}}
	ws := welcomeSources{welcomeBridge{app: a}}
	wd := welcomeDownloads{welcomeBridge{app: a}}

	// Enable async background data-processing mode and publish an initial snapshot.
	a.media.welcomeIndex.setAsyncMode(true)
	a.media.welcomeIndex.scheduleRebuild(a, true)
	waitForPlugin(t, "initial async snapshot", func() bool {
		return len(wl.ListMedia(welcome.MediaAll, false)) == 1
	})

	// Simulate a slow background catalog reload (like an 82MB SQLite DB mid-scan).
	rebuildStarted := make(chan struct{}, 1)
	releaseRebuild := make(chan struct{})
	a.media.welcomeIndex.setBuildHook(func() {
		select {
		case rebuildStarted <- struct{}{}:
		default:
		}
		<-releaseRebuild
	})

	// Commit new data to SQLite and trigger a background rebuild.
	checkPluginE2E(t, db.PutMediaItem(ctx, library.MediaItem{ID: "item-2", Kind: "movie", Title: "Scanned Movie"}))
	checkPluginE2E(t, db.PutMediaFile(ctx, library.MediaFile{ID: "file-2", ItemID: "item-2", SourceID: "src-1", Path: "m2.mp4"}))

	notified := make(chan struct{}, 8)
	unsub := a.media.changes.subscribe(func() {
		select {
		case notified <- struct{}{}:
		default:
		}
	})
	defer unsub()

	a.media.welcomeIndex.scheduleRebuild(a, true)
	select {
	case <-rebuildStarted:
	case <-time.After(2 * time.Second):
		t.Fatal("background rebuild worker did not start")
	}

	// While the background worker is blocked reading SQLite, EVERY main-thread Welcome read
	// must return immediately (< 20ms) using the previous immutable snapshot.
	start := time.Now()
	srcs := ws.ListSources()
	cards := wl.ListMedia(welcome.MediaAll, false)
	recent := wl.RecentlyAdded(16)
	cont := wl.ContinueWatching()
	_ = cont
	st := wl.ScraperStatus()
	_ = st
	active := wd.ActiveCount()
	tasks := wd.ListTasks()
	_ = tasks
	elapsed := time.Since(start)

	if elapsed > 20*time.Millisecond {
		close(releaseRebuild)
		t.Fatalf("main-thread Welcome reads blocked for %v while background worker was rebuilding", elapsed)
	}
	if len(srcs) != 1 || len(cards) != 1 || len(recent) != 1 || active != 0 {
		close(releaseRebuild)
		t.Fatalf("unexpected stale-while-revalidate snapshot: srcs=%d cards=%d recent=%d active=%d", len(srcs), len(cards), len(recent), active)
	}

	// Release the background worker; once it finishes, the new snapshot is published and UI is notified.
	close(releaseRebuild)
	waitForPlugin(t, "updated async snapshot", func() bool {
		return len(wl.ListMedia(welcome.MediaAll, false)) == 2
	})
	select {
	case <-notified:
	case <-time.After(time.Second):
		t.Fatal("expected UI notification after background snapshot publication")
	}
	cancel()
	a.media.work.Wait()
}

// With a plugin library provider registered (e.g. OpenStream), ListMedia and RecentlyAdded
// must still reuse cached cards instead of re-decoding every item's MetadataJSON on each call.
func TestWelcomeListMediaWithPluginProvidersCachesCards(t *testing.T) {
	sources := welcomeSources1600(t, ":memory:")
	a := sources.app
	a.pluginHosts = &pluginHostsV2{ctx: t.Context()}
	a.pluginHosts.register(&pluginBinding{
		kind: "source",
		key:  "catalog",
		call: plugin.HostCall{PluginID: "org.beeplayer.openstream", Instance: "global"},
		data: pluginSourceMeta{
			pluginID: "org.beeplayer.openstream",
			key:      "catalog",
			library:  vfs.PluginLibrarySchema{GroupMoviesByTitleYear: true},
		},
	}, nil)

	wl := welcomeLibrary{sources.welcomeBridge}
	cards1 := wl.ListMedia(welcome.MediaAll, false)
	if len(cards1) != 1600 {
		t.Fatalf("got %d cards, want 1600", len(cards1))
	}

	// Second call on the same snapshot should reuse cached cards (very few allocations).
	allocs := testing.AllocsPerRun(5, func() {
		got := wl.RecentlyAdded(16)
		if len(got) != 16 {
			t.Fatalf("RecentlyAdded = %d, want 16", len(got))
		}
	})
	if allocs > 50 {
		t.Fatalf("RecentlyAdded with plugin provider allocated %.0f objects/call (not cached); want <= 50", allocs)
	}
	_ = fmt.Sprintf("allocs=%.0f", allocs)
}

func TestWelcomeIncrementalCatalogReload(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	db, err := library.Open(ctx, ":memory:")
	checkPluginE2E(t, err)
	defer db.Close()

	a := &Application{LibraryDB: db}
	a.media.ctx = ctx
	a.media.cancel = cancel
	a.media.once.Do(func() {})
	a.VFSRegistry = &a.media.sources
	a.Library = library.NewService(db, a.VFSRegistry, nil, nil, library.ScrapeQueueOptions{})
	checkPluginE2E(t, db.PutSource(ctx, library.Source{ID: "s1", Kind: "local", Name: "Local"}))
	checkPluginE2E(t, db.PutMediaItem(ctx, library.MediaItem{
		ID: "m1", Kind: "movie", Title: "Movie One", SortTitle: "Movie One", Year: 2024,
		MetadataJSON: `{"genres":["Drama"],"runtimeSec":5400}`,
	}))
	checkPluginE2E(t, db.PutMediaItem(ctx, library.MediaItem{
		ID: "m2", Kind: "movie", Title: "Movie Two", SortTitle: "Movie Two", Year: 2024,
		MetadataJSON: `{"genres":["Action"],"runtimeSec":6000}`,
	}))
	checkPluginE2E(t, db.PutMediaFile(ctx, library.MediaFile{ID: "f1", ItemID: "m1", SourceID: "s1", Path: "m1.mp4", Size: 100}))
	checkPluginE2E(t, db.PutMediaFile(ctx, library.MediaFile{ID: "f2", ItemID: "m2", SourceID: "s1", Path: "m2.mp4", Size: 200}))

	if !a.media.welcomeIndex.rebuildOnce(a, ctx) {
		t.Fatal("initial rebuildOnce returned false")
	}
	snap1 := a.media.welcomeIndex.published.Load()
	if snap1 == nil || len(snap1.items) != 2 || len(snap1.allFiles) != 2 {
		t.Fatalf("unexpected initial snapshot: %+v", snap1)
	}
	filesPtr1 := &snap1.allFiles[0]

	// 1. Updating a single movie (CatalogItems only) must reuse allFiles and update only m1's card.
	checkPluginE2E(t, db.PutMediaItem(ctx, library.MediaItem{
		ID: "m1", Kind: "movie", Title: "Movie One Scraped", SortTitle: "Movie One Scraped", Year: 2024,
		Overview: "Scraped summary", PosterKey: "https://img/p1.jpg",
		MetadataJSON: `{"genres":["Drama","Sci-Fi"],"runtimeSec":5400}`,
	}))
	if !a.media.welcomeIndex.rebuildOnce(a, ctx) {
		t.Fatal("rebuildOnce after PutMediaItem returned false")
	}
	snap2 := a.media.welcomeIndex.published.Load()
	if &snap2.allFiles[0] != filesPtr1 {
		t.Fatal("expected incremental CatalogItems reload to reuse allFiles backing array")
	}
	wl := welcomeLibrary{welcomeBridge{app: a}}
	a.media.welcomeIndex.setAsyncMode(true)
	cards := wl.ListMedia(welcome.MediaAll, false)
	if len(cards) != 2 || cards[0].Title != "Movie One Scraped" || cards[0].PosterKey != "https://img/p1.jpg" || cards[1].Title != "Movie Two" {
		t.Fatalf("unexpected cards after CatalogItems incremental reload: %+v", cards)
	}

	// 2. Updating watch progress (CatalogProgress only) must reuse allFiles and items and update card progress.
	itemsPtr2 := &snap2.items[0]
	checkPluginE2E(t, db.PutWatchProgress(ctx, library.WatchProgress{
		MediaKey: "f1", PositionSec: 1200, DurationSec: 5400, LastPlayedAt: time.Now(),
	}))
	if !a.media.welcomeIndex.rebuildOnce(a, ctx) {
		t.Fatal("rebuildOnce after PutWatchProgress returned false")
	}
	snap3 := a.media.welcomeIndex.published.Load()
	if &snap3.allFiles[0] != filesPtr1 || &snap3.items[0] != itemsPtr2 {
		t.Fatal("expected incremental CatalogProgress reload to reuse allFiles and items")
	}
	cards = wl.ListMedia(welcome.MediaAll, false)
	if cards[0].Position != 1200*time.Second || cards[1].Position != 0 {
		t.Fatalf("unexpected progress on cards: c0=%v c1=%v", cards[0].Position, cards[1].Position)
	}

	// 3. Toggling a favorite (CatalogFavorites only) must update favorite flag while reusing items/files.
	checkPluginE2E(t, db.SetFavorite(ctx, "m2", true))
	if !a.media.welcomeIndex.rebuildOnce(a, ctx) {
		t.Fatal("rebuildOnce after SetFavorite returned false")
	}
	snap4 := a.media.welcomeIndex.published.Load()
	if &snap4.allFiles[0] != filesPtr1 || &snap4.items[0] != itemsPtr2 {
		t.Fatal("expected incremental CatalogFavorites reload to reuse allFiles and items")
	}
	favs := wl.ListMedia(welcome.MediaAll, true)
	if len(favs) != 1 || favs[0].ID != "m2" || !favs[0].Favorite {
		t.Fatalf("unexpected favorites after incremental reload: %+v", favs)
	}

	// 4. Adding a download (CatalogDownloads only) must populate fileBySourcePath lazily.
	checkPluginE2E(t, db.PutDownload(ctx, library.Download{
		ID: "dl-1", SourceID: "s1", OriginFileID: "f1", RemotePath: "m1.mp4", LocalPath: "local/m1.mp4",
		State: download.StateRunning, TotalBytes: 100, DoneBytes: 50,
	}))
	if !a.media.welcomeIndex.rebuildOnce(a, ctx) {
		t.Fatal("rebuildOnce after PutDownload returned false")
	}
	snap5 := a.media.welcomeIndex.published.Load()
	if &snap5.allFiles[0] != filesPtr1 || snap5.activeDownloads != 1 || snap5.fileBySourcePath == nil {
		t.Fatalf("unexpected download incremental reload: active=%d fileBySourcePath=%v", snap5.activeDownloads, snap5.fileBySourcePath != nil)
	}
}

func TestMediaChangesSplitsDataAndProgressListeners(t *testing.T) {
	var changes mediaChanges
	var dataCalls, progressCalls, allCalls int
	offData := changes.subscribeData(func() { dataCalls++ })
	offProg := changes.subscribeProgress(func() { progressCalls++ })
	offAll := changes.subscribe(func() { allCalls++ })
	defer offData()
	defer offProg()
	defer offAll()

	changes.notifyProgress()
	if dataCalls != 0 || progressCalls != 1 || allCalls != 1 {
		t.Fatalf("after notifyProgress: data=%d progress=%d all=%d", dataCalls, progressCalls, allCalls)
	}
	changes.notifyUI()
	if dataCalls != 1 || progressCalls != 1 || allCalls != 2 {
		t.Fatalf("after notifyUI: data=%d progress=%d all=%d", dataCalls, progressCalls, allCalls)
	}
	changes.notify()
	if dataCalls != 2 || progressCalls != 1 || allCalls != 3 {
		t.Fatalf("after notify: data=%d progress=%d all=%d", dataCalls, progressCalls, allCalls)
	}
}

func seedRealisticCatalogForBench(b *testing.B, movieCount, seriesCount, epsPerSeries int) (*Application, *library.DB) {
	b.Helper()
	ctx := b.Context()
	db, err := library.Open(ctx, ":memory:")
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() { _ = db.Close() })
	if err := db.PutSource(ctx, library.Source{ID: "src", Kind: "plugin", Name: "OpenStream", ConfigJSON: `{"pluginId":"org.beeplayer.openstream"}`}); err != nil {
		b.Fatal(err)
	}
	metaJSON := `{"genres":["Drama","Sci-Fi"],"status":"Released","countries":["US"],"runtimeSec":7200,"directors":["Director"],"cast":["Actor A","Actor B"],"ratings":[{"source":"tmdb","value":8.2,"scale":10}]}`
	for i := range movieCount {
		id := fmt.Sprintf("movie-%04d", i)
		if err := db.PutMediaItem(ctx, library.MediaItem{
			ID: id, Kind: "movie", Title: fmt.Sprintf("Movie %04d", i), SortTitle: fmt.Sprintf("Movie %04d", i),
			Year: 2020 + (i % 6), Overview: "A feature film overview.", Rating: 8.0,
			PosterKey: fmt.Sprintf("https://img/%s.jpg", id), MetadataJSON: metaJSON, AddedAt: time.Unix(int64(1700000000+i), 0).UTC(),
		}); err != nil {
			b.Fatal(err)
		}
		if err := db.PutMediaFile(ctx, library.MediaFile{
			ID: fmt.Sprintf("mfile-%04d", i), ItemID: id, SourceID: "src", Path: fmt.Sprintf("movies/%s.mkv", id), Size: 2_000_000_000,
		}); err != nil {
			b.Fatal(err)
		}
	}
	for s := range seriesCount {
		sid := fmt.Sprintf("series-%04d", s)
		if err := db.PutMediaItem(ctx, library.MediaItem{
			ID: sid, Kind: "series", Title: fmt.Sprintf("Series %04d", s), SortTitle: fmt.Sprintf("Series %04d", s),
			Year: 2022, Overview: "A television series.", Rating: 8.5,
			PosterKey: fmt.Sprintf("https://img/%s.jpg", sid), MetadataJSON: metaJSON, AddedAt: time.Unix(int64(1700010000+s), 0).UTC(),
		}); err != nil {
			b.Fatal(err)
		}
		for e := 1; e <= epsPerSeries; e++ {
			eid := fmt.Sprintf("%s-e%03d", sid, e)
			if err := db.PutEpisode(ctx, library.Episode{
				ID: eid, SeriesID: sid, SeasonNum: 1, EpisodeNum: e, Title: fmt.Sprintf("Ep %d", e), RuntimeSec: 2700,
			}); err != nil {
				b.Fatal(err)
			}
			if err := db.PutMediaFile(ctx, library.MediaFile{
				ID: fmt.Sprintf("efile-%s", eid), EpisodeID: eid, SourceID: "src", Path: fmt.Sprintf("series/%s/S01E%03d.mkv", sid, e), Size: 1_000_000_000,
			}); err != nil {
				b.Fatal(err)
			}
		}
	}
	a := &Application{LibraryDB: db}
	a.media.ctx = ctx
	a.media.once.Do(func() {})
	a.VFSRegistry = &a.media.sources
	a.Library = library.NewService(db, a.VFSRegistry, nil, nil, library.ScrapeQueueOptions{})
	if !a.media.welcomeIndex.rebuildOnce(a, ctx) {
		b.Fatal("initial rebuildOnce failed")
	}
	return a, db
}

func BenchmarkWelcomeReloadComparison(b *testing.B) {
	// Realistic mixed catalog: 1,000 movies + 200 series x 30 episodes = 1,200 items, 6,000 episodes, 7,000 files.
	a, db := seedRealisticCatalogForBench(b, 1000, 200, 30)
	ctx := b.Context()

	b.Run("FullReload", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			out, ok := loadWelcomeIndex(ctx, db)
			if !ok {
				b.Fatal("loadWelcomeIndex failed")
			}
			out.prebuildCards(nil)
		}
	})

	b.Run("IncrementalAfterMovieScrape", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			b.StopTimer()
			if err := db.PutMediaItem(ctx, library.MediaItem{
				ID: "movie-0000", Kind: "movie", Title: "Movie 0000", SortTitle: "Movie 0000",
				Year: 2024, Overview: fmt.Sprintf("Scraped %d", i), Rating: 8.7,
				PosterKey: fmt.Sprintf("https://img/scraped-%d.jpg", i),
				MetadataJSON: `{"genres":["Drama","Thriller"],"runtimeSec":7200}`,
				AddedAt: time.Unix(1700000000, 0).UTC(),
			}); err != nil {
				b.Fatal(err)
			}
			b.StartTimer()
			if !a.media.welcomeIndex.rebuildOnce(a, ctx) {
				b.Fatal("rebuildOnce returned false")
			}
		}
	})

	b.Run("IncrementalAfterWatchProgress", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			b.StopTimer()
			if err := db.PutWatchProgress(ctx, library.WatchProgress{
				MediaKey: "mfile-0000", PositionSec: float64(10 + i), DurationSec: 7200, LastPlayedAt: time.Unix(int64(1700050000+i), 0).UTC(),
			}); err != nil {
				b.Fatal(err)
			}
			b.StartTimer()
			if !a.media.welcomeIndex.rebuildOnce(a, ctx) {
				b.Fatal("rebuildOnce returned false")
			}
		}
	})

	b.Run("IncrementalAfterFavorite", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			b.StopTimer()
			if err := db.SetFavorite(ctx, "movie-0000", i%2 == 0); err != nil {
				b.Fatal(err)
			}
			b.StartTimer()
			if !a.media.welcomeIndex.rebuildOnce(a, ctx) {
				b.Fatal("rebuildOnce returned false")
			}
		}
	})
}
