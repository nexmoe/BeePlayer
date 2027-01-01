package app

import (
	"fmt"
	"testing"

	"github.com/nexmoe/BeePlayer/internal/library"
	"github.com/nexmoe/BeePlayer/internal/ui/welcome"
)

func TestDetailScrapeShared(t *testing.T) {
	t.Run("user sees one pending lookup from both sources and can lock it from either", func(t *testing.T) {
		// Given a saved season linked to a catalog entry and a pending provider lookup.
		p := &catalogPGC{started: make(chan struct{}), canceled: make(chan struct{})}
		b, source := enrichmentCatalog(t, p)
		db, ctx := b.app.LibraryDB, t.Context()
		id := library.CatalogItemID(source, "show")
		row := library.MediaItem{ID: "indexed", Kind: "series", Title: "人生一串 第四季", Year: 2025, ExternalIDsJSON: `{"douban":"44","bilibili-pgc":"45189"}`, MetadataJSON: library.EncodeMediaMetadata(library.MediaMetadata{CatalogID: id})}
		checkPluginE2E(t, db.PutMediaItem(ctx, row))
		checkPluginE2E(t, db.PutEpisode(ctx, library.Episode{ID: "s4e1", SeriesID: row.ID, SeasonNum: 4, EpisodeNum: 1}))
		page, err := b.CatalogDetail(ctx, id, "", "", false)
		checkPluginE2E(t, err)
		waitForPluginSignal(t, "pending metadata", p.started)
		// When the user opens its indexed counterpart and retries there.
		d, ok := b.GetDetail(row.ID)
		if !ok || d.WorkID == "" || d.WorkID != page.Detail.WorkID || d.ScrapeState != welcome.DetailScraping {
			t.Fatalf("indexed detail did not share pending state with %q: %+v", page.Detail.WorkID, d)
		}
		b.RetryDetailScrape(row.ID)
		checkPluginE2E(t, b.SetScrapeLocked(row.ID, true))
		// Then locking the indexed entry cancels the catalog request and hides the spinner.
		waitForPluginSignal(t, "shared cancellation", p.canceled)
		locked, ok := b.GetDetail(id)
		if !ok || !locked.ScrapeLocked || locked.ScrapeState != 0 {
			t.Fatalf("catalog did not reflect the lock: %+v", locked)
		}
		b.EnrichOnOpen(locked)
		b.RetryDetailSeason(id, 4)
		if b.DetailScrapeState(locked, 4) != 0 {
			t.Fatal("a locked work resumed scraping")
		}
	})
}

func TestDetailScrapeSeasonIsolation(t *testing.T) {
	t.Run("user opens the fourth season without requesting or changing season one", func(t *testing.T) {
		// Given an indexed show supplied as separate seasons.
		p := &catalogPGC{}
		b, _ := enrichmentCatalog(t, p)
		db, ctx := b.app.LibraryDB, t.Context()
		meta := library.MediaMetadata{Seasons: map[int]library.SeasonMetadata{4: {Number: 4, ExternalIDs: map[string]string{"bilibili-pgc": "45189"}}}}
		row := library.MediaItem{ID: "indexed", Kind: "series", Title: "人生一串", Year: 2018, MetadataJSON: library.EncodeMediaMetadata(meta)}
		checkPluginE2E(t, db.PutMediaItem(ctx, row))
		for _, ep := range []library.Episode{{ID: "s1e1", SeriesID: row.ID, SeasonNum: 1, EpisodeNum: 1, Title: "Pilot"}, {ID: "s4e1", SeriesID: row.ID, SeasonNum: 4, EpisodeNum: 1}} {
			checkPluginE2E(t, db.PutEpisode(ctx, ep))
		}
		d, ok := b.GetDetail(row.ID)
		if !ok {
			t.Fatal("missing indexed title")
		}
		// A stale season selection must not scrape another season instead.
		b.EnrichDetailSeason(d, 3)
		if b.DetailScrapeState(d, 3) != 0 {
			t.Fatal("queued an absent season")
		}
		// When the user opens season four.
		b.EnrichDetailSeason(d, 4)
		waitForPlugin(t, "season four illustrated", func() bool {
			current, ok := b.GetDetail(row.ID)
			return ok && b.DetailScrapeState(current, 4) == welcome.DetailScraped && current.Seasons[1].Episodes[0].StillKey == "https://i0.hdslb.com/still-1.png"
		})
		// Then neither the artwork nor the completion status belongs to season one.
		d, _ = b.GetDetail(row.ID)
		if ep := d.Seasons[0].Episodes[0]; ep.Title != "Pilot" || ep.StillKey != "" || b.DetailScrapeState(d, 1) != 0 {
			t.Fatalf("untouched first season inherited the new result: %+v", ep)
		}
		// Then failure on the first season also leaves the fourth available.
		b.RetryDetailSeason(row.ID, 1)
		waitForPlugin(t, "season one failure", func() bool { return b.DetailScrapeState(d, 1) == welcome.DetailScrapeFailed })
		if b.DetailScrapeState(d, 4) != welcome.DetailScraped {
			t.Fatal("another season lost its successful result")
		}
	})
	t.Run("user opening a disabled source keeps its metadata until an explicit retry", func(t *testing.T) {
		// Given an indexed title from a source that disabled automatic lookups.
		p := &catalogStatusFilm{catalogFilmProvider: "status"}
		b, _ := enrichmentCatalog(t, p)
		row := library.MediaItem{ID: "disabled", Kind: "movie", Title: "City", Year: 2024, MetadataJSON: library.EncodeMediaMetadata(library.MediaMetadata{ScrapeDisabled: true})}
		checkPluginE2E(t, b.app.LibraryDB.PutMediaItem(t.Context(), row))
		d, ok := b.GetDetail(row.ID)
		if !ok {
			t.Fatal("missing movie")
		}
		// When the user opens the movie.
		b.EnrichOnOpen(d)
		// Then automatic work is suppressed, but the user can choose to look it up.
		if b.DetailScrapeState(d, -1) != 0 {
			t.Fatal("automatic lookup ignored source policy")
		}
		b.RetryDetailScrape(row.ID)
		waitForPlugin(t, "manual lookup", func() bool {
			d, ok := b.GetDetail(row.ID)
			return ok && d.ScrapeState == welcome.DetailScraped && d.Overview == "电影简介"
		})
		got, err := b.app.LibraryDB.GetMediaItem(t.Context(), row.ID)
		checkPluginE2E(t, err)
		if !library.DecodeMediaMetadata(got.MetadataJSON).ScrapeDisabled {
			t.Fatal("retry changed source policy")
		}
	})
}

func TestDetailScrapeHistoryEviction(t *testing.T) {
	t.Run("user can open more titles than the status cache holds and retry after an entry disappears", func(t *testing.T) {
		// Given a library larger than the recent status list, with no enabled scraper.
		a := newV2App(t, t.TempDir())
		disableV2BuiltinMetadata(t, a)
		checkPluginE2E(t, a.ensureMediaPlatform())
		b := welcomeLibrary{welcomeBridge{app: a}}
		for i := 0; i <= catalogEnrichmentLimit; i++ {
			id := fmt.Sprintf("film-%03d", i)
			checkPluginE2E(t, a.LibraryDB.PutMediaItem(t.Context(), library.MediaItem{ID: id, Kind: "movie", Title: id}))
		}
		// When each title has settled, completed status records should make room for new requests.
		var first, last *welcome.MediaDetail
		for i := 0; i <= catalogEnrichmentLimit; i++ {
			d, ok := b.GetDetail(fmt.Sprintf("film-%03d", i))
			if !ok {
				t.Fatal("missing movie")
			}
			if i == 0 {
				first = d
			}
			last = d
			b.EnrichOnOpen(d)
			waitForPlugin(t, "disabled scraper status", func() bool { return b.DetailScrapeState(d, -1) == welcome.DetailScrapeDisabled })
		}
		if b.DetailScrapeState(first, -1) != 0 {
			t.Fatal("oldest idle status was not evicted")
		}
		// Then a delayed action on the removed film cannot restart a job or change the current film.
		checkPluginE2E(t, a.LibraryDB.DeleteMediaItem(t.Context(), first.ID))
		b.EnrichOnOpen(first)
		b.RetryDetailSeason(first.ID, 0)
		b.RetryDetailSeason("catalog:removed", 0)
		if b.DetailScrapeState(first, -1) != 0 || b.DetailScrapeState(last, -1) != welcome.DetailScrapeDisabled {
			t.Fatal("status crossed movie boundaries")
		}
	})
}

// Surface: indexed show, persisted metadata and episode artwork.
func TestIndexedSeasonPrefetch(t *testing.T) {
	t.Run("user opens season one and gets artwork for a later season without selecting it", func(t *testing.T) {
		// Given an indexed show's later season has its own provider ID.
		b, _ := enrichmentCatalog(t, &catalogPGC{})
		db, ctx := b.app.LibraryDB, t.Context()
		meta := library.MediaMetadata{Seasons: map[int]library.SeasonMetadata{4: {Number: 4, ExternalIDs: map[string]string{"bilibili-pgc": "45189"}}}}
		row := library.MediaItem{ID: "prefetch", Kind: "series", Title: "人生一串", Year: 2018, MetadataJSON: library.EncodeMediaMetadata(meta)}
		checkPluginE2E(t, db.PutMediaItem(ctx, row))
		for _, ep := range []library.Episode{{ID: "pilot", SeriesID: row.ID, SeasonNum: 1, EpisodeNum: 1, Title: "Pilot"}, {ID: "later", SeriesID: row.ID, SeasonNum: 4, EpisodeNum: 1}} {
			checkPluginE2E(t, db.PutEpisode(ctx, ep))
		}
		d, ok := b.GetDetail(row.ID)
		if !ok {
			t.Fatal("missing show")
		}
		// When only the initial detail is opened.
		b.EnrichDetailOnOpen(d, 1)
		// Then the later season fills in without changing the pilot.
		waitForPlugin(t, "fourth season illustration", func() bool {
			d, ok := b.GetDetail(row.ID)
			return ok && len(d.Seasons) == 2 && d.Seasons[0].Episodes[0].Title == "Pilot" && d.Seasons[1].Episodes[0].StillKey == "https://i0.hdslb.com/still-1.png"
		})
	})
}
