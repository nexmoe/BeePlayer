package app

import (
	"context"
	"net/url"
	"testing"
	"time"

	"github.com/nexmoe/BeePlayer/internal/library"
	"github.com/nexmoe/BeePlayer/internal/vfs"
)

func TestWorkPlaylistAcrossIndexedAndCatalogRoutes(t *testing.T) {
	dir := t.TempDir()
	installTestCatalog(t, dir)
	a := v2App(t, dir, catalogTestID)
	disableV2BuiltinMetadata(t, a)
	ctx := t.Context()
	b := welcomeLibrary{welcomeBridge{app: a}}
	src := addCatalog(t, a, "both", "Adventure")
	page, err := b.CatalogPage(ctx, src.ID, vfs.CatalogQueryRequest{Category: "series"}, false)
	checkPluginE2E(t, err)
	id := page.Items[0].ID
	first, err := b.CatalogDetail(ctx, id, "", "", false)
	checkPluginE2E(t, err)
	_, err = b.CatalogDetail(ctx, id, first.NextCursor, "", false)
	checkPluginE2E(t, err)
	db := a.LibraryDB
	checkPluginE2E(t, db.PutSource(ctx, library.Source{ID: "disk", Kind: "local", Name: "Local", Endpoint: t.TempDir()}))
	checkPluginE2E(t, db.PutMediaItem(ctx, library.MediaItem{ID: "indexed", Kind: "series", Title: "Adventure", ExternalIDsJSON: `{"tmdb":"9"}`}))
	checkPluginE2E(t, db.PutEpisode(ctx, library.Episode{ID: "third", SeriesID: "indexed", SeasonNum: 1, EpisodeNum: 3, Title: "Three"}))
	f := library.MediaFile{ID: library.MediaFileID("disk", "three.mkv"), SourceID: "disk", EpisodeID: "third", Path: "three.mkv"}
	checkPluginE2E(t, db.PutMediaFile(ctx, f))
	checkPluginE2E(t, db.PutWatchProgress(ctx, library.WatchProgress{MediaKey: f.ID, PositionSec: 17, DurationSec: 90, LastPlayedAt: time.Now()}))
	a.media.catalog.clear()
	w, err := db.GetWork(ctx, "indexed")
	checkPluginE2E(t, err)
	if len(w.Episodes) != 3 {
		t.Fatalf("wanted three episodes, got %+v", w)
	}
	t.Run("user opens the indexed episode and sees the cached online episodes", func(t *testing.T) {
		// Given a local episode 3 with progress and an evicted online season.
		// Exclude the fixture's unrelated auto-registered provider, which also advertises TMDB 9.
		if other := a.VFSRegistry.Remove("single"); other != nil {
			defer a.VFSRegistry.Replace(other)
		}
		// When the indexed detail discovers the other routes twice.
		b.DiscoverIndexedDetailRoutes(ctx, "indexed", 1)
		b.DiscoverIndexedDetailRoutes(ctx, "indexed", 1)
		d, ok := b.GetDetail("indexed")
		// Then the detail and queue agree without another detail request.
		if !ok || d.EpisodeCount != 3 || len(d.Seasons) != 1 || len(d.Seasons[0].Episodes) != 3 {
			t.Fatalf("missing online episodes: %+v", d)
		}
		eps := d.Seasons[0].Episodes
		if eps[0].EpisodeNum != 1 || eps[0].SourceID != src.ID || eps[1].EpisodeNum != 2 ||
			eps[2].ID != "third" || d.ResumeEpisode != &eps[2] || d.ResumeEpisode.Progress != 17*time.Second {
			t.Fatalf("wrong episode order or resume target: %+v / %+v", eps, d.ResumeEpisode)
		}
	})
	a.media.catalog.clear()
	indexed, i := a.buildSeriesPlaylist(ctx, f)
	if i != 2 || len(indexed) != 3 || indexed[i].Progress != 17 || indexed[0].Title != "S01E01 · One" {
		t.Fatalf("indexed playlist %d: %+v", i, indexed)
	}
	u, err := url.Parse(catalogPlayURL(id, src.ID, "catalog/ep-2", ""))
	checkPluginE2E(t, err)
	c, err := a.catalogPlaybackContext(ctx, u)
	checkPluginE2E(t, err)
	online, j := a.buildSeriesPlaylist(c, library.MediaFile{SourceID: src.ID, Path: "catalog/ep-2"})
	if j != 1 || len(online) != 3 {
		t.Fatalf("catalog playlist %d: %+v", j, online)
	}
	for n, row := range indexed {
		if online[n].Title != row.Title || online[n].Progress != row.Progress || online[n].ScopeKey != "series:"+w.ID || online[n].ScopeKey != row.ScopeKey {
			t.Fatalf("different queues at %d: %+v / %+v", n, row, online[n])
		}
	}
	pinned, _ := a.buildSeriesPlaylist(context.WithValue(ctx, pinnedPlaybackKey{}, true), f)
	if len(pinned) != 1 || pinned[0].EpisodeID != f.EpisodeID {
		t.Fatal("manual source selection was lost")
	}
	count, err := a.Plugins.GlobalInstance(catalogTestID).Eval("String(counts.details)+'/'+String(counts.streams)")
	checkPluginE2E(t, err)
	if count != "2/0" {
		t.Fatalf("playlists re-requested previously loaded episodes or streams: %v", count)
	}
}
