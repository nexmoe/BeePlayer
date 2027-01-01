package app

import (
	"context"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"github.com/egoist/mygo/plugins/sqlite"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/download"
	"github.com/nexmoe/BeePlayer/internal/library"
	"github.com/nexmoe/BeePlayer/internal/plugin"
	"github.com/nexmoe/BeePlayer/internal/pluginui"
	"github.com/nexmoe/BeePlayer/internal/ui/welcome"
	"github.com/nexmoe/BeePlayer/internal/vfs"
)

func welcomeSources1600(tb testing.TB, filename string) welcomeSources {
	tb.Helper()
	ctx := tb.Context()
	db, err := library.Open(ctx, filename)
	if err != nil {
		tb.Fatal(err)
	}
	tb.Cleanup(func() { db.Close() })
	a := &Application{LibraryDB: db}
	a.media.ctx = ctx
	a.media.once.Do(func() {}) // Keep the fixture isolated from background scans.
	a.VFSRegistry = &a.media.sources
	for _, id := range []string{"a", "b", "empty"} {
		if err := db.PutSource(ctx, library.Source{ID: id, Kind: "webdav", Name: id}); err != nil {
			tb.Fatal(err)
		}
	}
	for i := range 1600 {
		id := fmt.Sprintf("video-%04d", i)
		source := "a"
		if i >= 1000 {
			source = "b"
		}
		if err := db.PutMediaItem(ctx, library.MediaItem{ID: id, Title: id, Kind: "video"}); err != nil {
			tb.Fatal(err)
		}
		if err := db.PutMediaFile(ctx, library.MediaFile{
			ID: id, ItemID: id, SourceID: source, Path: id + ".mp4", IsLocalCopy: i%10 == 0,
		}); err != nil {
			tb.Fatal(err)
		}
	}
	return welcomeSources{welcomeBridge{app: a}}
}

// user sees the number of originals in each source, including empty sources.
func TestWelcomeListSources1600(t *testing.T) {
	// Given 1,600 files, every tenth file an offline copy.
	sources := welcomeSources1600(t, ":memory:")
	// When the user opens Sources.
	got := sources.ListSources()
	// Then each source appears once and local copies are excluded.
	want := map[string]int{"a": 900, "b": 540, "empty": 0}
	for _, src := range got {
		if count, ok := want[src.ID]; !ok || src.ItemCount != count {
			t.Fatalf("source %q has %d files, remaining expected counts %v", src.ID, src.ItemCount, want)
		}
		delete(want, src.ID)
	}
	if len(want) != 0 {
		t.Fatalf("missing sources %v", want)
	}
}

// user opens a large library mid-scan and sees the next commit on refresh.
func TestWelcomeWALCatalogRefresh(t *testing.T) {
	// Given a real file-backed catalog and a separate writer with no UI notifier.
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "library.db")
	sources := welcomeSources1600(t, path)
	lib := welcomeLibrary{sources.welcomeBridge}
	writer, err := sqlite.Open(ctx, path, sqlite.OpenOptions{})
	checkPluginE2E(t, err)
	defer writer.Close()

	// When the writer changes a title and removes its file in the same batch.
	const id = "video-0001"
	var before welcomeLibraryIndex
	err = writer.TransactionFunc(ctx, func(tx *sqlite.Tx) error {
		if _, err := tx.Execute("UPDATE media_items SET title='Renamed' WHERE id=?", id); err != nil {
			return err
		}
		if _, err := tx.Execute("DELETE FROM media_files WHERE id=?", id); err != nil {
			return err
		}
		before = lib.index()
		if item := before.itemByID[id]; item == nil || item.Title != id || before.fileByID[id] == nil || len(before.items) != 1600 {
			return fmt.Errorf("incomplete pre-commit library for %s", id)
		}
		if lib.index().itemByID[id] != before.itemByID[id] {
			return fmt.Errorf("uncommitted write invalidated the cached library")
		}
		return nil
	})
	checkPluginE2E(t, err)
	// Then both changes appear together and the new version can be reused.
	after := lib.index()
	if item := after.itemByID[id]; item == nil || item.Title != "Renamed" || after.fileByID[id] != nil {
		t.Fatal("library missed a committed change")
	}
	if lib.index().itemByID[id] != after.itemByID[id] || before.itemByID[id].Title != id {
		t.Fatal("snapshot was replaced without a commit or mutated in place")
	}
}

func BenchmarkWelcomeListSources1600(b *testing.B) {
	sources := welcomeSources1600(b, ":memory:")
	b.ReportAllocs()
	for b.Loop() {
		if rows := sources.ListSources(); len(rows) != 3 || rows[0].ItemCount != 900 {
			b.Fatal("incomplete source list")
		}
	}
}

// user finds the first 50 originals in path and ID order with current download badges.
func TestWelcomeSearchFilesMatchesCachedSnapshot(t *testing.T) {
	// Given 1,600 indexed files, a path shared by two sources and downloads
	// identified by either their original file or their source and path.
	sources := welcomeSources1600(t, ":memory:")
	db, ctx := sources.app.LibraryDB, t.Context()
	checkPluginE2E(t, db.PutMediaFile(ctx, library.MediaFile{
		ID: "alpha", SourceID: "b", Path: "video-0001.mp4", DisplayName: "Other copy", Size: 123,
	}))
	for _, dl := range []library.Download{
		{ID: "one", SourceID: "a", OriginFileID: "video-0001", State: download.StateCompleted},
		{ID: "two", SourceID: "b", RemotePath: "video-0001.mp4", State: download.StateQueued},
		{ID: "three", SourceID: "a", RemotePath: "video-0002.mp4", State: download.StateCompleted},
		{ID: "four", SourceID: "a", OriginFileID: "video-0002", State: download.StateRunning},
		{ID: "child", SourceID: "a", ParentID: "one", OriginFileID: "video-0003", State: download.StateCompleted},
	} {
		dl.LocalPath = dl.ID + ".mp4"
		checkPluginE2E(t, db.PutDownload(ctx, dl))
	}
	lib := welcomeLibrary{sources.welcomeBridge}
	before := lib.index()

	// When the user searches twice, including mixed case and surrounding whitespace.
	got := sources.SearchFiles("  ViDEo-  ")
	if len(got) != 50 || !slices.Equal(got, sources.SearchFiles("video-")) {
		t.Fatalf("expected 50 stable hits, got %d", len(got))
	}
	// Then local copies are skipped, paths break ties by ID and each badge
	// reflects the correct source. The same snapshot serves both queries.
	if got[0].Name != "Other copy" || got[0].Size != 123 || got[0].SourceID != "b" ||
		got[0].IsOffline || !got[0].IsDownloading || !got[1].IsOffline || got[1].IsDownloading ||
		!got[2].IsOffline || !got[2].IsDownloading || got[3].IsOffline {
		t.Fatalf("wrong order, metadata or badges: %+v", got[:4])
	}
	for i, hit := range got[1:] {
		id := fmt.Sprintf("video-%04d", i+1+i/9)
		if hit.Path != id+".mp4" || hit.Name != hit.Path || hit.PlayURL != "beeplayer-file:"+id {
			t.Fatalf("hit %d = %+v, want original %s", i+1, hit, id)
		}
	}
	if before.fileByID["alpha"] != lib.index().fileByID["alpha"] || len(sources.SearchFiles("  ")) != 0 {
		t.Fatal("unchanged catalog was replaced or blank search returned files")
	}
	checkPluginE2E(t, db.DeleteDownload(ctx, "two"))
	if rows := sources.SearchFiles("0001.mp4"); len(rows) != 2 || rows[0].IsDownloading {
		t.Fatalf("stale download status after commit: %+v", rows)
	}
}

func BenchmarkWelcomeSearchFiles1600(b *testing.B) {
	sources := welcomeSources1600(b, ":memory:")
	_ = (welcomeLibrary{sources.welcomeBridge}).index()
	b.ReportAllocs()
	for b.Loop() {
		// A single match at the very end forces a full pass over the snapshot.
		if hits := sources.SearchFiles("1599.MP4"); len(hits) != 1 || hits[0].Path != "video-1599.mp4" {
			b.Fatal("missing final file")
		}
	}
}

// user gets results in slot order, even when one catalog times out and
// another finishes first. A new query cancels all outstanding catalogs.
func TestWelcomePluginSearchProviders(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		// Given a real slot registry with mixed live and static contributions.
		a := &Application{PluginSlots: pluginui.NewSlotRegistry(), pluginHosts: &pluginHostsV2{ctx: t.Context()}}
		hits := make(chan string, 12)
		for _, id := range []string{"slow", "static", "timeout", "fast"} {
			m := pluginui.SlotMutation{ID: id, PluginID: id, SlotID: pluginui.SlotWelcomeSearchProviders, Kind: pluginui.MutationInsert}
			if id == "static" {
				m.Surface.Meta = map[string]any{"items": []any{map[string]any{"title": "static"}}}
			} else {
				a.pluginHosts.register(&pluginBinding{
					kind: "search", key: id, call: plugin.HostCall{PluginID: id, Instance: "global"},
					invoke: func(ctx context.Context, args ...any) (any, error) {
						hits <- id
						delay := map[string]time.Duration{"slow": time.Second, "fast": time.Millisecond, "timeout": time.Minute}[id]
						select {
						case <-ctx.Done():
							return nil, ctx.Err()
						case <-time.After(delay):
							return []any{map[string]any{"title": id}}, nil
						}
					},
				}, nil)
			}
			checkPluginE2E(t, a.PluginSlots.RegisterMutation(m))
		}

		// When the user waits for a complete search, virtual time advances
		// only to the timeout of the slowest provider.
		start := time.Now()
		groups := a.pluginSearchProviders("dune")
		// Then a timeout omits that provider without losing successful groups.
		if elapsed := time.Since(start); elapsed != 8*time.Second || len(groups) != 3 {
			t.Fatalf("provider search took %v, got %+v", elapsed, groups)
		}
		for i, id := range []string{"slow", "static", "fast"} {
			if g := groups[i]; g.PluginID != id || len(g.Items) != 1 || g.Items[0].Title != id {
				t.Fatalf("unexpected search order: %+v", groups)
			}
		}
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		start = time.Now()
		time.AfterFunc(10*time.Millisecond, cancel)
		if stale := a.pluginSearchProvidersCtx(ctx, "du"); stale != nil || time.Since(start) != 10*time.Millisecond {
			t.Fatalf("cancelled search returned %+v after %v", stale, time.Since(start))
		}
		synctest.Wait()
		for len(hits) != 0 {
			<-hits
		}
		filtered := a.searchPluginProviders(t.Context(), "dune", "fast")
		if len(filtered) != 1 || filtered[0].status != "matched" || len(hits) != 1 || <-hits != "fast" {
			t.Fatalf("targeted search called other plugins or failed: %+v", filtered)
		}
		timedOut := a.searchPluginProviders(t.Context(), "dune", "timeout")
		if len(timedOut) != 1 || timedOut[0].status != "timeout" {
			t.Fatalf("MCP search omitted provider timeout: %+v", timedOut)
		}
	})
}

// Surface: desktop Library, SQLite and the JavaScript plugin runtime.
// user sees an indexed file before both kinds of live plugin results.
func TestWelcomeSearchWithLivePluginSource(t *testing.T) {
	// Given a plugin providing both a search slot and an unscanned VFS catalog.
	dir := t.TempDir()
	const id = "org.example.live-search"
	installV2(t, dir, id, false, map[string]any{
		"permissions":    []string{"ui-modify", "beeplayer-source", "network-request"},
		"allowedDomains": []string{"cdn.example.com"},
	}, `
	beeplayer.ui.modifySlot({id:"catalog", slot:"welcome.search.providers", title:"Catalog",
		search: ({query}) => [{title:query+" encyclopedia"}]});
	beeplayer.vfs.registerProvider({
		id:"files", name:"Files", multiInstance:true, scan:false, list:()=>[], stat:path=>({path}),
		resolveStream:path=>({url:"https://cdn.example.com/"+path}),
		search:query=>[{path:"indexed-"+query+".mkv"}, {path:"live-"+query+".mkv"}]
	});`)
	a := v2App(t, dir, id)
	source, err := a.AddVFSSource(t.Context(), welcome.SourceConfig{
		Kind: welcome.SourcePlugin, Name: "Files", PluginID: id,
	})
	checkPluginE2E(t, err)
	checkPluginE2E(t, a.LibraryDB.PutMediaFile(t.Context(), library.MediaFile{
		ID: "indexed", SourceID: source.ID, Path: "indexed-dune.mkv", DisplayName: "Local Dune",
	}))

	// When typing into the actual Library field, the first frame contains
	// the indexed match, without invoking either live API synchronously.
	w := a.newWelcomeWindow("test")
	w.SelectNav(welcome.NavAllMedia)
	tt := ui.NewTester(w.View(), 1080, 720)
	defer tt.Close()
	w.OpenLibrarySearch()
	tt.Type("Dune")
	if !tt.HasExactText("Local Dune") || tt.HasText("live-dune.mkv") || tt.HasText("Dune encyclopedia") {
		t.Fatalf("unexpected first search frame: %v", tt.Texts())
	}
	// Then the two live providers complete and the indexed file wins the path collision.
	waitForPlugin(t, "both live search results", func() bool {
		tt.Frame()
		return tt.HasExactText("live-dune.mkv") && tt.HasExactText("Dune encyclopedia")
	})
	if !tt.HasExactText("Local Dune") || tt.HasExactText("Search File Title indexed-dune.mkv") {
		t.Fatalf("duplicate or missing indexed file: %v", tt.Texts())
	}
}

// Measure the whole opening path with SQLite behind both providers. The empty
// slot registry is important: it used to trigger a full file read per card.
func BenchmarkWelcomeLibraryFirstFrame1600(b *testing.B) {
	sources := welcomeSources1600(b, ":memory:")
	a := sources.app
	a.Library = library.NewService(a.LibraryDB, a.VFSRegistry, nil, nil, library.ScrapeQueueOptions{})
	deps := welcome.WelcomeDeps{
		Library: welcomeLibrary{sources.welcomeBridge}, Sources: sources, PluginSlots: pluginui.NewSlotRegistry(),
	}
	b.ReportAllocs()
	for b.Loop() {
		w := welcome.New(deps)
		w.SelectNav(welcome.NavAllMedia)
		tt := ui.NewTester(w.View(), 1080, 720)
		_, ok := tt.Find("video-0001")
		tt.Close()
		if !ok {
			b.Fatal("video missing from Library")
		}
	}
}

// Measure uncached reads of 1,600 items while a write is still in progress.
func BenchmarkWelcomeLibraryWALDuringWrite1600(b *testing.B) {
	path := filepath.Join(b.TempDir(), "library.db")
	sources := welcomeSources1600(b, path)
	writer, err := sqlite.Open(b.Context(), path, sqlite.OpenOptions{})
	if err != nil {
		b.Fatal(err)
	}
	defer writer.Close()
	b.ReportAllocs()
	err = writer.TransactionFunc(b.Context(), func(tx *sqlite.Tx) error {
		if _, err := tx.Execute("UPDATE media_items SET title='Pending' WHERE id='video-0001'"); err != nil {
			return err
		}
		for b.Loop() {
			idx, ok := loadWelcomeIndex(b.Context(), sources.app.LibraryDB)
			if !ok || len(idx.items) != 1600 || idx.itemByID["video-0001"].Title != "video-0001" {
				b.Fatal("inconsistent library")
			}
		}
		return nil
	})
	if err != nil {
		b.Fatal(err)
	}
}

// An empty metadata catalog lets the real scraper queue finish each movie
// after a single search, with no external network or credentials.
type emptyMovieCatalog struct{}

func (emptyMovieCatalog) ID() string      { return "empty" }
func (emptyMovieCatalog) Name() string    { return "Empty Catalog" }
func (emptyMovieCatalog) Kinds() []string { return []string{"movie"} }
func (emptyMovieCatalog) Search(context.Context, library.ScrapeQuery) ([]library.ScrapeCandidate, error) {
	return nil, nil
}
func (emptyMovieCatalog) GetDetail(context.Context, library.DetailRequest) (library.ScrapeDetail, error) {
	return library.ScrapeDetail{}, fs.ErrNotExist
}
func (emptyMovieCatalog) GetSeason(context.Context, library.SeasonRequest) ([]library.ScrapeEpisode, error) {
	return nil, fs.ErrNotExist
}

// user sees the start, half-second updates and completion of a metadata scrape.
func TestWelcomeScrapeProgress(t *testing.T) {
	// Given 13 pending movies discovered by a real scan without metadata.
	dir := t.TempDir()
	for i := range 13 {
		name := fmt.Sprintf("Movie %c (2024).mp4", 'A'+i)
		if err := os.WriteFile(filepath.Join(dir, name), []byte("video"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	ctx := t.Context()
	source, err := vfs.NewLocal("movies", dir)
	checkPluginE2E(t, err)
	defer source.Close()
	db, err := library.Open(ctx, ":memory:")
	checkPluginE2E(t, err)
	defer db.Close()
	a := &Application{LibraryDB: db}
	a.Library = library.NewService(db, nil, nil, nil, library.ScrapeQueueOptions{Workers: 1, Interval: 100 * time.Millisecond})
	checkPluginE2E(t, a.Library.Sources.Register(source))
	checkPluginE2E(t, db.PutSource(ctx, library.Source{ID: source.ID(), Kind: "local"}))
	_, err = a.Library.Scan(ctx, source.ID(), "", nil)
	checkPluginE2E(t, err)
	checkPluginE2E(t, a.Library.Scrapers.RegisterProvider(emptyMovieCatalog{}))

	// When the queue processes one movie every 100 ms on a virtual clock.
	var updates []int
	off := a.media.changes.subscribe(func() {
		if progress, active := a.GlobalScrapeProgress(); active {
			updates = append(updates, progress.ScrapeDone)
		} else {
			updates = append(updates, -1)
		}
	})
	defer off()
	synctest.Test(t, func(t *testing.T) {
		checkPluginE2E(t, a.scrapePendingAll(t.Context(), false))
	})
	// Then movie 1 completed at time zero, 6 and 11 at the two ticks, and
	// 13 at 1.2 seconds. The last notification clears the progress banner.
	if want := []int{0, 6, 11, 13, -1}; !slices.Equal(updates, want) {
		t.Fatalf("scrape progress %v, want %v", updates, want)
	}
}
