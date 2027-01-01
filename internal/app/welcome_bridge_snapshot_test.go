package app

import (
	"fmt"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/download"
	"github.com/nexmoe/BeePlayer/internal/library"
	"github.com/nexmoe/BeePlayer/internal/ui/welcome"
	"github.com/nexmoe/BeePlayer/internal/vfs"
)

func TestApplySeasonMetadataToCardPreservesSeriesRatings(t *testing.T) {
	card := welcome.MediaCard{
		Title:  "名侦探柯南",
		Rating: 9.2,
		Ratings: []welcome.MediaRating{
			{Source: "douban", Value: 9.2, Scale: 10},
			{Source: "bangumi", Value: 7.5, Scale: 10},
		},
	}
	sm := library.SeasonMetadata{
		Number: 2,
		Title:  "名侦探柯南 2",
		Rating: 6.8,
		Ratings: []library.MediaRating{
			{Source: "bangumi", Value: 6.8, Scale: 10},
		},
	}
	applySeasonMetadataToCard(&card, library.MediaItem{Title: "名侦探柯南"}, sm, 2)
	if len(card.Ratings) != 2 || card.Ratings[0].Source != "douban" || card.Ratings[0].Value != 9.2 ||
		card.Ratings[1].Source != "bangumi" || card.Ratings[1].Value != 6.8 {
		t.Fatalf("card.Ratings = %+v, want [douban:9.2 bangumi:6.8]", card.Ratings)
	}
}

func TestWelcomeSnapshotDirectWritesAndOfflineIdentity(t *testing.T) {
	a := newV2App(t, t.TempDir())
	disableV2BuiltinMetadata(t, a)
	checkPluginE2E(t, a.Config.Set(config.KeyLibraryAutoScan, false))
	checkPluginE2E(t, a.ensureMediaPlatform())
	wl := welcomeLibrary{welcomeBridge{app: a}}
	ctx, db := t.Context(), a.LibraryDB
	source := library.Source{ID: "src", Kind: "webdav", Name: "NAS"}
	item := library.MediaItem{ID: "series", Kind: "series", Title: "Original"}
	episode := library.Episode{ID: "ep", SeriesID: item.ID, SeasonNum: 1, EpisodeNum: 2}
	file := library.MediaFile{ID: "file", SourceID: source.ID, EpisodeID: episode.ID, Path: "S01E02.mkv"}
	checkPluginE2E(t, db.PutSource(ctx, source))
	checkPluginE2E(t, db.PutMediaItem(ctx, item))
	checkPluginE2E(t, db.PutEpisode(ctx, episode))
	checkPluginE2E(t, db.PutMediaFile(ctx, file))
	before := wl.index()
	if before.itemByID[item.ID] == nil || wl.index().itemByID[item.ID] != before.itemByID[item.ID] {
		t.Fatal("unchanged reads didn't reuse the snapshot")
	}
	// No media notification between these writes and the corresponding reads.
	item.Title = "Renamed"
	checkPluginE2E(t, db.PutMediaItem(ctx, item))
	if detail, ok := wl.GetDetail(item.ID); !ok || detail.Title != "Renamed" || before.itemByID[item.ID].Title != "Original" {
		t.Fatalf("detail %+v, original %+v", detail, before.itemByID[item.ID])
	}
	checkPluginE2E(t, db.SetFavorite(ctx, item.ID, true))
	if !wl.index().favorites[item.ID] {
		t.Fatal("favorite change was missed")
	}
	episode.Title = "Second"
	checkPluginE2E(t, db.PutEpisode(ctx, episode))
	checkPluginE2E(t, db.PutWatchProgress(ctx, library.WatchProgress{MediaKey: file.ID, PositionSec: 50, DurationSec: 100, LastPlayedAt: time.Now()}))
	dl := library.Download{ID: "dl", SourceID: source.ID, RemotePath: file.Path, LocalPath: "path", State: download.StateCompleted}
	checkPluginE2E(t, db.PutDownload(ctx, dl))
	entries := wl.ContinueWatching()
	if len(entries) != 1 || entries[0].IsOffline || entries[0].Subtitle != "Second" || entries[0].Title != "Renamed" {
		t.Fatalf("unexpected path-only match %+v", entries)
	}
	dl.OriginFileID = file.ID
	checkPluginE2E(t, db.PutDownload(ctx, dl))
	source.Name = "Office"
	checkPluginE2E(t, db.PutSource(ctx, source))
	entries = wl.ContinueWatching()
	if len(entries) != 1 || !entries[0].IsOffline || entries[0].SourceName != "Office" || entries[0].Position != 50*time.Second {
		t.Fatalf("stale resume data %+v", entries)
	}
	checkPluginE2E(t, db.DeleteMediaItem(ctx, item.ID))
	if _, ok := wl.GetDetail(item.ID); ok {
		t.Fatal("deleted item remained in snapshot")
	}
}

func TestWelcomeLibraryHidesIndexedPluginMediaAfterSourceRemoval(t *testing.T) {
	a := newV2App(t, t.TempDir())
	checkPluginE2E(t, a.Config.Set(config.KeyLibraryAutoScan, false))
	checkPluginE2E(t, a.ensureMediaPlatform())
	ctx, db := t.Context(), a.LibraryDB
	wl := welcomeLibrary{welcomeBridge{app: a}}
	source := library.Source{ID: "test-source", Kind: "plugin", Name: "Test catalog"}
	item := library.MediaItem{ID: "test-movie", Kind: "movie", Title: "Test Movie",
		MetadataJSON: library.EncodeMediaMetadata(library.MediaMetadata{
			PluginLibrary: &vfs.PluginClassification{Provider: "org.example/films"},
		}),
	}
	file := library.MediaFile{ID: "test-file", ItemID: item.ID, SourceID: source.ID, Path: "film.mp4"}
	checkPluginE2E(t, db.PutSource(ctx, source))
	checkPluginE2E(t, db.PutMediaItem(ctx, item))
	checkPluginE2E(t, db.PutMediaFile(ctx, file))
	if cards := wl.RecentlyAdded(16); len(cards) != 1 || cards[0].ID != item.ID {
		t.Fatalf("recently added with a source = %+v", cards)
	}
	checkPluginE2E(t, a.DeleteVFSSource(ctx, source.ID))
	for label, cards := range map[string][]welcome.MediaCard{
		"recently added": wl.RecentlyAdded(16),
		"movies":         wl.ListMedia(welcome.MediaMovie, false),
		"search":         wl.Search(item.Title),
	} {
		if len(cards) != 0 {
			t.Errorf("%s after source removal = %+v", label, cards)
		}
	}
	w := welcome.New(welcome.WelcomeDeps{Config: a.Config, Library: wl, Sources: welcomeSources{wl.welcomeBridge}})
	view := ui.NewTester(w.View(), 1400, 900)
	t.Cleanup(view.Close)
	view.Frame()
	if _, found := view.Find("Empty Home Onboarding"); !found || view.HasText(item.Title) {
		t.Fatalf("home after source removal = %v", view.Texts())
	}
	_, err := db.GetMediaItem(ctx, item.ID)
	checkPluginE2E(t, err)
	checkPluginE2E(t, db.PutSource(ctx, source))
	checkPluginE2E(t, db.PutMediaFile(ctx, file))
	if cards := wl.RecentlyAdded(16); len(cards) != 1 || cards[0].ID != item.ID {
		t.Fatalf("recently added after reindexing = %+v", cards)
	}
}

// Measure a full read and an unchanged read of the same 1,000-episode library.
func BenchmarkWelcomeLibraryIndex(b *testing.B) {
	ctx := b.Context()
	db, err := library.Open(ctx, ":memory:")
	if err != nil {
		b.Fatal(err)
	}
	defer db.Close()
	a := &Application{LibraryDB: db}
	a.media.ctx = ctx
	a.media.once.Do(func() {}) // use the fixture DB without starting background services
	wl := welcomeLibrary{welcomeBridge{app: a}}
	for i := range 50 {
		id := fmt.Sprintf("series-%02d", i)
		if err := db.PutMediaItem(ctx, library.MediaItem{ID: id, Title: id, Kind: "series"}); err != nil {
			b.Fatal(err)
		}
		for j := range 20 {
			if err := db.PutEpisode(ctx, library.Episode{ID: fmt.Sprintf("%s-%02d", id, j), SeriesID: id, SeasonNum: 1, EpisodeNum: j + 1}); err != nil {
				b.Fatal(err)
			}
		}
	}
	b.Run("Reload", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			idx, ok := loadWelcomeIndex(ctx, db)
			if !ok || len(idx.episodeByID) != 1000 {
				b.Fatal("incomplete index")
			}
		}
	})
	b.Run("Cached", func(b *testing.B) {
		_ = wl.index()
		b.ReportAllocs()
		for b.Loop() {
			if len(wl.index().episodeByID) != 1000 {
				b.Fatal("incomplete index")
			}
		}
	})
}
