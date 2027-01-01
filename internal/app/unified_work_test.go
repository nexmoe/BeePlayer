package app

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/library"
	"github.com/nexmoe/BeePlayer/internal/syncv2"
	"github.com/nexmoe/BeePlayer/internal/ui/welcome"
	"github.com/nexmoe/BeePlayer/internal/vfs"
)

// surface: native library, details, playback and sync
func putTranslatedSeries(t *testing.T, a *Application, lang string) string {
	t.Helper()
	ctx := t.Context()
	k, err := a.LibraryDB.CatalogKey(ctx, "shows", "test/film@1", "night", lang)
	checkPluginE2E(t, err)
	title, overview, episode := "Night Train", "City lights", "Departure"
	if lang == "zh-CN" {
		title, overview, episode = "夜车", "城市灯火", "出发"
	}
	k.Season = 1
	checkPluginE2E(t, a.LibraryDB.SaveCatalogDetail(ctx, k, vfs.CatalogDetail{
		Card:          vfs.CatalogCard{ID: k.ItemID, MediaKind: "series", ExternalIDs: map[string]string{"tmdb": "136"}, PluginMetadata: vfs.PluginMetadata{Title: title, OriginalTitle: "Night Train", Year: 2016}},
		DefaultSeason: 1, Seasons: []vfs.CatalogSeason{{Number: 1}}, Episodes: []vfs.CatalogEpisode{{Season: 1, Episode: 1, Path: "series/one.mp4", Name: episode}},
	}))
	m := library.MediaMetadata{ScrapeLanguage: lang, LocalizedMerge: true, ScrapedSeasons: []int{1}}
	row := library.MediaItem{Kind: "series", Title: title, OriginalTitle: "Night Train", Year: 2016, Overview: overview, ExternalIDsJSON: `{"tmdb":"136"}`, MetadataJSON: library.EncodeMediaMetadata(m), UpdatedAt: time.Now().UTC()}
	_, err = a.LibraryDB.PutCatalogWork(ctx, k, row, []library.Episode{{SeasonNum: 1, EpisodeNum: 1, Title: episode, StillKey: "https://example.org/1.jpg"}})
	checkPluginE2E(t, err)
	return library.CatalogItemID(k.SourceID, k.ItemID)
}

func TestUnifiedWorkLanguage(t *testing.T) {
	t.Run("user sees the same localized episode on the shelf, in details and in the player after switching languages offline", func(t *testing.T) {
		// Given a file and an online entry matched to the same TV series, with two saved translations.
		ctx := t.Context()
		a := newV2App(t, t.TempDir())
		disableV2BuiltinMetadata(t, a)
		checkPluginE2E(t, a.ensureMediaPlatform())
		db := a.LibraryDB
		checkPluginE2E(t, db.PutSource(ctx, library.Source{ID: "shows", Name: "Shows", Kind: "catalog"}))
		checkPluginE2E(t, db.PutSource(ctx, library.Source{ID: "disk", Name: "Disk", Kind: "local", Endpoint: t.TempDir()}))
		checkPluginE2E(t, db.PutMediaItem(ctx, library.MediaItem{ID: "show", Kind: "series", Title: "Night Train", Year: 2016, ExternalIDsJSON: `{"tmdb":"136"}`}))
		checkPluginE2E(t, db.PutEpisode(ctx, library.Episode{ID: "start", SeriesID: "show", SeasonNum: 1, EpisodeNum: 1, Title: "Departure"}))
		f := library.MediaFile{ID: library.MediaFileID("disk", "test.mkv"), SourceID: "disk", Path: "test.mkv", EpisodeID: "start"}
		checkPluginE2E(t, db.PutMediaFile(ctx, f))
		checkPluginE2E(t, db.PutWatchProgress(ctx, library.WatchProgress{MediaKey: f.ID, PositionSec: 21, DurationSec: 1000, LastPlayedAt: time.Now()}))
		putTranslatedSeries(t, a, "zh-CN")
		putTranslatedSeries(t, a, "en-US")
		b := welcomeLibrary{welcomeBridge{app: a}}
		// When the user changes language with no metadata provider enabled.
		for _, tc := range []struct{ locale, title, overview, ep string }{{"zh-Hans", "夜车", "城市灯火", "出发"}, {"en", "Night Train", "City lights", "Departure"}, {"zh-Hans", "夜车", "城市灯火", "出发"}} {
			checkPluginE2E(t, a.Config.Set(config.KeyAppLanguage, tc.locale))
			// Then every surface uses that language while keeping the position and playable file.
			cards := b.ListMedia(welcome.MediaSeries, false)
			if len(cards) != 1 || cards[0].Title != tc.title || cards[0].Overview != tc.overview {
				t.Errorf("%s shelf: %+v", tc.locale, cards)
			}
			d, ok := b.GetDetail("show")
			if !ok || d.Title != tc.title || d.Overview != tc.overview || len(d.Seasons) != 1 || len(d.Seasons[0].Episodes) != 1 || d.Seasons[0].Episodes[0].Title != tc.ep {
				t.Errorf("%s detail: %+v", tc.locale, d)
			}
			q, i := a.buildSeriesPlaylist(ctx, f)
			if i != 0 || len(q) != 1 || q[0].Title != "S01E01 · "+tc.ep || q[0].Progress != 21 {
				t.Errorf("%s playlist: %+v", tc.locale, q)
			}
			cont := b.ContinueWatching()
			if len(cont) != 1 || cont[0].Title != tc.title || cont[0].Position != 21*time.Second {
				t.Errorf("%s continue: %+v", tc.locale, cont)
			}
		}
	})
}

func TestUnifiedWorkSyncLanguages(t *testing.T) {
	t.Run("user keeps the Chinese and English editions of the same metadata when two offline devices sync", func(t *testing.T) {
		// Given two independent libraries connected to the same test account.
		ctx := t.Context()
		cloud := syncv2.NewMemoryCloudKitBackend()
		a, b := newSyncV2App(t, cloud), newSyncV2App(t, cloud)
		checkPluginE2E(t, a.LibraryDB.PutSource(ctx, library.Source{ID: "shows", Name: "Shows", Kind: "catalog"}))
		checkPluginE2E(t, a.SyncV2.SyncNow(ctx))
		checkPluginE2E(t, b.SyncV2.SyncNow(ctx))
		id := putTranslatedSeries(t, a, "zh-CN")
		putTranslatedSeries(t, b, "en-US")
		// When both devices sync their local changes and a third device joins.
		for _, device := range []*Application{b, a, b, a, b} {
			checkPluginE2E(t, device.SyncV2.SyncNow(ctx))
		}
		c := newSyncV2App(t, cloud)
		checkPluginE2E(t, c.SyncV2.SyncNow(ctx))
		// Then each device can read both translations offline and further syncs stay quiet.
		for _, device := range []*Application{a, b, c} {
			lib := welcomeLibrary{welcomeBridge{app: device}}
			for _, pair := range [][2]string{{"zh-Hans", "夜车"}, {"en", "Night Train"}} {
				checkPluginE2E(t, device.Config.Set(config.KeyAppLanguage, pair[0]))
				got, ok := lib.GetDetail(id)
				if !ok || got.Title != pair[1] {
					t.Errorf("wanted offline title %s, got %+v", pair[1], got)
				}
			}
		}
		// Changing the app language also writes settings, independent of the library.
		libraryBatches := func() int {
			records, err := cloud.ListRecords(ctx, syncv2.RecordBatch)
			checkPluginE2E(t, err)
			var n int
			for _, r := range records {
				var batch syncv2.DeltaBatch
				checkPluginE2E(t, json.Unmarshal(r.Data, &batch))
				if batch.Domain == syncv2.DomainLibrary {
					n++
				}
			}
			return n
		}
		before := libraryBatches()
		for _, device := range []*Application{a, b, c} {
			checkPluginE2E(t, device.SyncV2.SyncNow(ctx))
		}
		if after := libraryBatches(); before != after {
			t.Errorf("unchanged libraries emitted %d extra batches", after-before)
		}
	})
}

func TestUnifiedWorkLockedLanguage(t *testing.T) {
	t.Run("user switches languages with a locked movie still open and both translations saved", func(t *testing.T) {
		// Given the in-memory projection of a locked English match and a saved Chinese translation.
		w := library.Work{ID: "film", Item: library.MediaItem{
			Title: "Night Train", Kind: "movie", ScrapeLocked: true, MetadataJSON: library.EncodeMediaMetadata(library.MediaMetadata{ScrapeLanguage: "en-US", ManualMatch: true}),
		}, Translations: map[string]library.WorkTranslation{"zh-CN": {Title: "夜车", Metadata: library.MediaMetadata{ScrapeLanguage: "zh-CN"}}}}
		view := catalogView{language: "zh-CN", enriched: projectCatalogWork(catalogView{}, w)}
		idx := welcomeLibraryIndex{}
		d := welcome.MediaDetail{MediaCard: welcome.MediaCard{ID: "film", Kind: welcome.MediaMovie}}
		// When the open view changes language without a new scrape.
		idx.applyWorkDetail(&d, view)
		// Then the lock and identity remain, and the original cached English projection is intact.
		if d.Title != "夜车" || !d.ScrapeLocked || d.WorkID != w.ID || view.enriched.work.Item.Title != "Night Train" {
			t.Errorf("wrong projection %q locked %t work %q", d.Title, d.ScrapeLocked, d.WorkID)
		}
	})
}

func TestUnifiedWorkLanguagePending(t *testing.T) {
	t.Run("user changes language before an English movie response arrives", func(t *testing.T) {
		// Given the English provider request is still pending.
		started, release := make(chan struct{}), make(chan struct{})
		start := sync.OnceFunc(func() { close(started) })
		unblock := sync.OnceFunc(func() { close(release) })
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/movie/7" {
				http.NotFound(w, r)
				return
			}
			if r.URL.Query().Get("language") == "zh-CN" {
				fmt.Fprint(w, `{"id":7,"title":"夜车","overview":"城市灯火"}`)
				return
			}
			start()
			select {
			case <-release:
			case <-r.Context().Done():
				return
			}
			fmt.Fprint(w, `{"id":7,"title":"Night Train","overview":"City lights"}`)
		}))
		defer srv.Close()
		defer unblock()
		a := newV2App(t, t.TempDir())
		disableV2BuiltinMetadata(t, a)
		ctx := t.Context()
		checkPluginE2E(t, a.Config.Set(config.KeyAppLanguage, "en"))
		checkPluginE2E(t, a.Config.Set(config.KeyTmdbMirrorURL, srv.URL))
		checkPluginE2E(t, a.Secrets.Set(config.TMDBAPIKeySecret, []byte("fixture")))
		checkPluginE2E(t, a.ensureMediaPlatform())
		b := welcomeLibrary{welcomeBridge{app: a}}
		row := library.MediaItem{ID: "waiting", Kind: "movie", Title: "Night Train", ExternalIDsJSON: `{"tmdb":"7"}`}
		checkPluginE2E(t, b.app.LibraryDB.PutMediaItem(ctx, row))
		d, ok := b.GetDetail(row.ID)
		if !ok {
			t.Fatal("missing movie")
		}
		b.EnrichOnOpen(d)
		waitForPluginSignal(t, "pending English request", started)
		// When the visible language changes before the first request can finish.
		checkPluginE2E(t, b.app.Config.Set(config.KeyAppLanguage, "zh-Hans"))
		b.EnrichOnOpen(d)
		unblock()
		// Then the screen and persistent work contain the Chinese response.
		waitForPlugin(t, "Chinese response", func() bool {
			got, ok := b.GetDetail(row.ID)
			return ok && got.ScrapeState == welcome.DetailScraped && got.Title == "夜车" && got.Overview == "城市灯火"
		})
		work, err := b.app.LibraryDB.GetWork(ctx, row.ID)
		checkPluginE2E(t, err)
		if work.Localized("zh-CN").Item.Title != "夜车" {
			t.Fatal("old response replaced the new translation")
		}
	})
}
