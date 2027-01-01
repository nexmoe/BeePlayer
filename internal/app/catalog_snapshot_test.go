package app

import (
	"net/url"
	"testing"
	"time"

	"github.com/nexmoe/BeePlayer/internal/library"
	"github.com/nexmoe/BeePlayer/internal/vfs"
)

func TestCatalogSnapshotAcrossRestart(t *testing.T) {
	dir := t.TempDir()
	installTestCatalog(t, dir)
	var id, source string
	const anchor = "catalog/ep-2"
	t.Run("save complete season only", func(t *testing.T) {
		a := v2App(t, dir, catalogTestID)
		disableV2BuiltinMetadata(t, a)
		ctx := t.Context()
		source = addCatalog(t, a, "both", "Adventure").ID
		b := welcomeLibrary{welcomeBridge{app: a}}
		page, err := b.CatalogPage(ctx, source, vfs.CatalogQueryRequest{Category: "series"}, false)
		checkPluginE2E(t, err)
		id = page.Items[0].ID
		if on, err := b.ToggleFavorite(id); !on || err != nil {
			t.Fatal("favorite", err)
		}
		_, err = b.CatalogDetail(ctx, id, "", anchor, false)
		checkPluginE2E(t, err)
		if _, hit := b.CachedCatalogDetail(ctx, id, 0, anchor); hit {
			t.Fatal("an anchored page was treated as complete")
		}
		first, err := b.CatalogDetail(ctx, id, "", "", false)
		checkPluginE2E(t, err)
		if _, hit := b.CachedCatalogDetail(ctx, id, 0, ""); hit {
			t.Fatal("first page was treated as complete")
		}
		last, err := b.CatalogDetail(ctx, id, first.NextCursor, "", false)
		checkPluginE2E(t, err)
		if last.Detail.CatalogCached || last.Detail.EpisodeCount != 2 || last.Detail.RemotePath != "" {
			t.Fatalf("unexpected initial detail: %+v", last.Detail)
		}
		v, ok := b.catalogView(id)
		if !ok || !v.covers(1, anchor) {
			t.Fatal("incomplete hot result")
		}
		checkPluginE2E(t, a.LibraryDB.PutCatalogProgress(ctx, library.CatalogPlayback{Record: v.record, Episode: v.episodes[1]}, library.WatchProgress{MediaKey: library.MediaFileID(source, anchor), PositionSec: 37, DurationSec: 90, LastPlayedAt: time.Now()}))
	})
	t.Run("cold detail and playback", func(t *testing.T) {
		a := v2App(t, dir, catalogTestID)
		disableV2BuiltinMetadata(t, a)
		ctx := t.Context()
		checkPluginE2E(t, a.ensureMediaPlatform())
		_, err := a.sourceProvider(ctx, source)
		checkPluginE2E(t, err)
		b := welcomeLibrary{welcomeBridge{app: a}}
		for _, request := range []struct {
			season int
			anchor string
		}{{1, "missing"}, {2, ""}} {
			if _, hit := b.CachedCatalogDetail(ctx, id, request.season, request.anchor); hit {
				t.Fatal("restored wrong season/anchor")
			}
		}
		p, hit := b.CachedCatalogDetail(ctx, id, 0, anchor)
		if !hit || !p.Detail.CatalogCached || !p.Detail.Favorite || p.Detail.EpisodeCount != 2 || p.Detail.ResumeEpisode == nil || p.Detail.ResumeEpisode.EpisodeNum != 2 || p.Detail.ResumeEpisode.Progress != 37*time.Second {
			t.Fatalf("cold restore hit=%v episode count=%v resume=%+v", hit, p.Detail.EpisodeCount, p.Detail.ResumeEpisode)
		}
		if len(p.Detail.Seasons[0].Episodes[0].Versions) != 0 {
			t.Fatal("persisted private site list")
		}
		b.app.media.catalog.clear()
		u, err := url.Parse(p.Detail.PlayURL)
		checkPluginE2E(t, err)
		playback, err := a.catalogPlaybackContext(ctx, u)
		checkPluginE2E(t, err)
		session := playback.Value(catalogSessionKey{}).(*catalogPlaybackSession)
		queue, start := a.catalogPlaylist(playback, session, library.MediaFile{SourceID: source, Path: anchor})
		if start != 1 || len(queue) != 2 || queue[start].Progress != 37 {
			t.Fatalf("wrong playlist %d/%d", start, len(queue))
		}
		counts, err := a.Plugins.GlobalInstance(catalogTestID).Eval("String(counts.details)+'/'+String(counts.streams)")
		checkPluginE2E(t, err)
		if counts != "0/0" {
			t.Fatalf("cold restore called a provider %v", counts)
		}
		media, err := queue[start].Resolve(ctx)
		checkPluginE2E(t, err)
		media.Close()
		counts, err = a.Plugins.GlobalInstance(catalogTestID).Eval("String(counts.streams)")
		checkPluginE2E(t, err)
		if counts != "1" {
			t.Fatalf("playback should resolve a fresh stream: %v", counts)
		}
		first, err := b.CatalogDetail(ctx, id, "", "", true)
		checkPluginE2E(t, err)
		if first.Detail.CatalogCached || first.NextCursor == "" {
			t.Fatal("refresh returned a snapshot")
		}
		_, hit = b.CachedCatalogDetail(ctx, id, 0, anchor)
		if !hit {
			t.Fatal("incomplete refresh erased last good snapshot")
		}
		checkPluginE2E(t, a.Plugins.Uninstall(catalogTestID))
		if _, hit := b.CachedCatalogDetail(ctx, id, 0, anchor); hit {
			t.Fatal("disabled provider still restored")
		}
	})
}

func TestCatalogSnapshotDefaultSeason(t *testing.T) {
	v := catalogView{opened: true, defaultSeason: 9, episodes: []vfs.CatalogEpisode{{Season: 1, Path: "old"}}}
	if v.covers(0, "") || !v.covers(0, "old") {
		t.Fatal("confused a loaded season with the default season")
	}
	v.episodes = append(v.episodes, vfs.CatalogEpisode{Season: 9, Path: "new"})
	if !v.covers(0, "") {
		t.Fatal("missing default season")
	}
}

func TestCatalogSnapshotWithLibraryMatches(t *testing.T) {
	// Given an online show with matching library metadata, and a film
	// with a playable local copy. SQLite deliberately omits the site lists.
	lib, src, _ := multiSourceCatalog(t)
	ctx := t.Context()
	local := library.Source{ID: "local", Name: "Local files", Kind: "local"}
	addMultiSourceItem(t, lib.app.LibraryDB, local, "series", "Orchard", "show", true)
	addMultiSourceItem(t, lib.app.LibraryDB, local, "movie", "City", "film", true)
	page, err := lib.CatalogPage(ctx, src.ID, vfs.CatalogQueryRequest{}, false)
	checkPluginE2E(t, err)
	for _, card := range page.Items[:2] {
		t.Run(card.Title, func(t *testing.T) {
			lib.RestoreCatalogHeader(card)
			_, err := lib.CatalogDetail(ctx, card.ID, "", "", false)
			checkPluginE2E(t, err)
			// When reopening the saved detail without its in-memory routes.
			lib.app.media.catalog.clear()
			lib.RestoreCatalogHeader(card)
			saved, hit := lib.CachedCatalogDetail(ctx, card.ID, 0, "")
			if !hit || !saved.Detail.CatalogCached {
				t.Fatal("expected a restored snapshot")
			}
			// Then Smart keeps the default URL and only actual files or sites
			// get a separate row. A metadata match cannot invent a site.
			d := lib.CatalogDetailWithProgress(&saved.Detail)
			if len(d.Seasons) != 0 {
				ep := d.Seasons[0].Episodes[0]
				if ep.PlayURL == "" || len(ep.Versions) != 0 {
					t.Fatalf("unexpected cached episode choices: %+v", ep.Versions)
				}
			} else if d.PlayURL == "" || len(d.Versions) != 1 || d.Versions[0].SourceID != local.ID {
				t.Fatalf("unexpected cached film choices: %+v", d.Versions)
			}
		})
	}
}

func TestCatalogPlaylistAndHistoryReuseDetailMetadata(t *testing.T) {
	b, source, scraper := multiSourceCatalog(t)
	ctx := t.Context()
	a := b.app
	indexed := addMultiSourceItem(t, a.LibraryDB, library.Source{ID: "local", Name: "Files", Kind: "local"}, "series", "Orchard", "orchard", true, 1)
	_, err := b.CatalogPage(ctx, source.ID, vfs.CatalogQueryRequest{}, false)
	checkPluginE2E(t, err)
	id := library.CatalogItemID(source.ID, "series")
	page, err := b.CatalogDetail(ctx, id, "", "", false)
	checkPluginE2E(t, err)
	if b.rematchTarget(id) != indexed.ID {
		t.Fatal("trusted catalog ID lost indexed correction target")
	}
	checkPluginE2E(t, b.SetScrapeLocked(id, true))
	if !b.CatalogDetailWithProgress(&page.Detail).ScrapeLocked {
		t.Fatal("open catalog did not reflect indexed lock")
	}
	u, err := url.Parse(catalogPlayURL(id, source.ID, "catalog/s1/ep-1", ""))
	checkPluginE2E(t, err)
	c, err := a.catalogPlaybackContext(ctx, u)
	checkPluginE2E(t, err)
	session := c.Value(catalogSessionKey{}).(*catalogPlaybackSession)
	file := library.MediaFile{SourceID: source.ID, Path: "catalog/s1/ep-1"}
	queue, index := a.catalogPlaylist(c, session, file)
	if index != 0 || len(queue) != 2 || queue[0].Title != "S01E01 · Harvest 1" || queue[0].ArtworkKey != "local-orchard-s1e1-still" {
		t.Fatalf("player differed from indexed detail: %d %+v", index, queue)
	}
	media, err := queue[0].Resolve(ctx)
	checkPluginE2E(t, err)
	defer media.Close()
	if media.Title != queue[0].Title || media.ArtworkKey != queue[0].ArtworkKey || media.HistoryURL != u.String() || scraper.season.Load() != 0 {
		t.Fatalf("history/playlist projection mismatch: %q %q %q", media.Title, media.ArtworkKey, media.HistoryURL)
	}
}
