package app

import (
	"fmt"
	"testing"
	"time"

	"github.com/nexmoe/BeePlayer/internal/catalog"
	"github.com/nexmoe/BeePlayer/internal/library"
	"github.com/nexmoe/BeePlayer/internal/vfs"
)

func makeDetailPerfFixture(tb testing.TB, itemCount, catalogCount, episodeCount int) (welcomeLibrary, string, string) {
	tb.Helper()
	ctx := tb.Context()
	db, err := library.Open(ctx, ":memory:")
	if err != nil {
		tb.Fatal(err)
	}
	tb.Cleanup(func() { db.Close() })

	a := &Application{LibraryDB: db}
	a.media.ctx = ctx
	a.media.once.Do(func() {})
	a.VFSRegistry = &a.media.sources
	if err := db.PutSource(ctx, library.Source{ID: "nas", Kind: "smb", Name: "NAS"}); err != nil {
		tb.Fatal(err)
	}
	if err := db.PutSource(ctx, library.Source{ID: "nas2", Kind: "webdav", Name: "WebDAV"}); err != nil {
		tb.Fatal(err)
	}

	// Populate realistic scraped library items (movies & series with ExternalIDsJSON + MetadataJSON).
	for i := range itemCount {
		id := fmt.Sprintf("item-%04d", i)
		kind := "movie"
		if i%3 == 0 {
			kind = "series"
		}
		meta := library.MediaMetadata{
			Genres:         []string{"Sci-Fi", "Drama", "Action"},
			Countries:      []string{"US"},
			Directors:      []string{"Director Name"},
			Cast:           []string{"Actor A", "Actor B", "Actor C"},
			RuntimeSec:     5400,
			Status:         "Released",
			ScrapeLanguage: "zh-CN",
		}
		ext := fmt.Sprintf(`{"tmdb":"%d","imdb":"tt%07d"}`, 10000+i, 1000000+i)
		if err := db.PutMediaItem(ctx, library.MediaItem{
			ID:              id,
			Kind:            kind,
			Title:           fmt.Sprintf("Cinema Title %04d", i),
			OriginalTitle:   fmt.Sprintf("Original Title %04d", i),
			Year:            2000 + (i % 26),
			Rating:          8.2,
			Overview:        "A detailed synopsis of the work.",
			PosterKey:       fmt.Sprintf("poster-%04d", i),
			BackdropKey:     fmt.Sprintf("backdrop-%04d", i),
			ExternalIDsJSON: ext,
			MetadataJSON:    library.EncodeMediaMetadata(meta),
		}); err != nil {
			tb.Fatal(err)
		}
		if kind == "movie" {
			if err := db.PutMediaFile(ctx, library.MediaFile{
				ID:               "file-" + id,
				ItemID:           id,
				SourceID:         "nas",
				Path:             fmt.Sprintf("/movies/%s.mkv", id),
				Size:             4 << 30,
				DurationSec:      5400,
				CodecSummaryJSON: `{"videoCodec":"HEVC","audioCodec":"EAC3","resolution":"2160p","hdrFormat":"HDR10"}`,
			}); err != nil {
				tb.Fatal(err)
			}
		}
	}

	// Add a matching secondary copy of item-0000 (series) on nas2 so multi-source matching is exercised.
	seriesID := "item-0000"
	matchSeriesID := "item-match-series"
	if err := db.PutMediaItem(ctx, library.MediaItem{
		ID:              matchSeriesID,
		Kind:            "series",
		Title:           "Cinema Title 0000",
		OriginalTitle:   "Original Title 0000",
		Year:            2000,
		Rating:          8.5,
		Overview:        "Matched overview from second source.",
		ExternalIDsJSON: `{"tmdb":"10000","imdb":"tt1000000"}`,
		MetadataJSON:    library.EncodeMediaMetadata(library.MediaMetadata{ScrapeLanguage: "zh-CN"}),
	}); err != nil {
		tb.Fatal(err)
	}
	for ep := 1; ep <= episodeCount; ep++ {
		epID := fmt.Sprintf("%s-s1e%03d", seriesID, ep)
		if err := db.PutEpisode(ctx, library.Episode{
			ID:         epID,
			SeriesID:   seriesID,
			SeasonNum:  1,
			EpisodeNum: ep,
			Title:      fmt.Sprintf("Episode %d", ep),
			Overview:   "Episode synopsis text.",
			StillKey:   fmt.Sprintf("still-%03d", ep),
			RuntimeSec: 2700,
		}); err != nil {
			tb.Fatal(err)
		}
		if err := db.PutMediaFile(ctx, library.MediaFile{
			ID:               "f-" + epID,
			ItemID:           seriesID,
			EpisodeID:        epID,
			SourceID:         "nas",
			Path:             fmt.Sprintf("/series/s01e%03d.mkv", ep),
			Size:             1 << 30,
			DurationSec:      2700,
			CodecSummaryJSON: `{"videoCodec":"HEVC","audioCodec":"AAC","resolution":"1080p"}`,
		}); err != nil {
			tb.Fatal(err)
		}
		mEpID := fmt.Sprintf("%s-s1e%03d", matchSeriesID, ep)
		if err := db.PutEpisode(ctx, library.Episode{
			ID:         mEpID,
			SeriesID:   matchSeriesID,
			SeasonNum:  1,
			EpisodeNum: ep,
			Title:      fmt.Sprintf("Episode %d", ep),
			StillKey:   fmt.Sprintf("still-%03d", ep),
			RuntimeSec: 2700,
		}); err != nil {
			tb.Fatal(err)
		}
		if err := db.PutMediaFile(ctx, library.MediaFile{
			ID:        "f-" + mEpID,
			ItemID:    matchSeriesID,
			EpisodeID: mEpID,
			SourceID:  "nas2",
			Path:      fmt.Sprintf("/series2/s01e%03d.mkv", ep),
			Size:      1 << 30,
		}); err != nil {
			tb.Fatal(err)
		}
	}

	// Populate bounded in-memory catalog cache (e.g., 2,000 browsed plugin cards).
	a.media.catalog.mu.Lock()
	for i := range catalogCount {
		cid := library.CatalogItemID("plugin-src", fmt.Sprintf("cat-%04d", i))
		kind := "movie"
		if i%2 == 0 {
			kind = "series"
		}
		v := catalogView{
			source:   catalog.Source{ID: "plugin-src", Provider: "org.test/cat", Revision: 1},
			language: "zh-CN",
			record: library.CatalogRecord{
				SourceID: "plugin-src",
				Card: vfs.CatalogCard{
					ID:          fmt.Sprintf("cat-%04d", i),
					MediaKind:   kind,
					ExternalIDs: map[string]string{"tmdb": fmt.Sprintf("%d", 50000+i)},
					PluginMetadata: vfs.PluginMetadata{
						Title:         fmt.Sprintf("Catalog Show %04d", i),
						OriginalTitle: fmt.Sprintf("Catalog Orig %04d", i),
						Year:          2010 + (i % 16),
					},
				},
			},
		}
		a.media.catalog.saveLocked(cid, v)
	}
	a.media.catalog.mu.Unlock()

	lib := welcomeLibrary{welcomeBridge{app: a}}
	// Warm the immutable library snapshot once (simulating an already-open Welcome window).
	_ = lib.indexPtr()
	return lib, seriesID, "item-0001"
}

func TestDetailMatchIndexEquivalence(t *testing.T) {
	lib, seriesID, movieID := makeDetailPerfFixture(t, 200, 200, 12)
	idx := lib.indexPtr()

	// Compare indexed O(1) lookup against unindexed fallback scan on both series (with match) and movie (no match).
	unindexed := *idx
	unindexed.detailMatchCache = nil

	for _, id := range []string{seriesID, movieID} {
		row := idx.itemByID[id]
		if row == nil {
			t.Fatalf("missing item %s", id)
		}
		target := itemDetailIdentity(*row)
		got := idx.matchingDetailItems(target, id, "")
		want := unindexed.matchingDetailItems(target, id, "")
		if len(got) != len(want) {
			t.Fatalf("%s: indexed matches=%d, want %d", id, len(got), len(want))
		}
		for i := range got {
			if got[i].row.ID != want[i].row.ID {
				t.Fatalf("%s: match[%d]=%s, want %s", id, i, got[i].row.ID, want[i].row.ID)
			}
		}
	}

	// Verify multi-source series detail includes merged versions from both sources.
	det, ok := lib.GetDetail(seriesID)
	if !ok || det == nil || len(det.Seasons) != 1 || len(det.Seasons[0].Episodes) != 12 {
		t.Fatalf("unexpected series detail: ok=%v det=%v", ok, det)
	}
	if got := len(det.Seasons[0].Episodes[0].Versions); got != 2 {
		t.Fatalf("expected 2 merged versions on episode 1, got %d", got)
	}
}

func BenchmarkWelcomeLibraryGetDetailMovie2000(b *testing.B) {
	lib, _, movieID := makeDetailPerfFixture(b, 2000, 2000, 24)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		det, ok := lib.GetDetail(movieID)
		if !ok || det == nil {
			b.Fatal("missing movie detail")
		}
	}
}

func BenchmarkWelcomeLibraryGetDetailSeries2000x300Eps(b *testing.B) {
	lib, seriesID, _ := makeDetailPerfFixture(b, 2000, 2000, 300)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		det, ok := lib.GetDetail(seriesID)
		if !ok || det == nil || len(det.Seasons) == 0 || len(det.Seasons[0].Episodes) != 300 {
			b.Fatal("missing series detail")
		}
	}
}

func BenchmarkCatalogSaveLocked(b *testing.B) {
	var state catalogState
	v := catalogView{
		source:   catalog.Source{ID: "plugin-src", Provider: "org.test/cat", Revision: 1},
		language: "zh-CN",
		record: library.CatalogRecord{
			SourceID: "plugin-src",
			Card: vfs.CatalogCard{
				ID:          "cat-1",
				MediaKind:   "series",
				ExternalIDs: map[string]string{"tmdb": "12345"},
				PluginMetadata: vfs.PluginMetadata{
					Title:    "Benchmark Series",
					Overview: "Overview text for benchmarking saveLocked.",
					Year:     2024,
				},
			},
		},
		episodes: make([]vfs.CatalogEpisode, 100),
	}
	for i := range v.episodes {
		v.episodes[i] = vfs.CatalogEpisode{
			Season: 1, Episode: i + 1, Name: fmt.Sprintf("Episode %d", i+1), Path: fmt.Sprintf("/ep/%d", i+1),
		}
	}
	_ = time.Now()
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		state.saveLocked("catalog:plugin-src:cat-1", v)
	}
}
