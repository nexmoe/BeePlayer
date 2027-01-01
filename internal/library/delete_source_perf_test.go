package library

import (
	"context"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/plugins/sqlite"
)

func populateLargeSource(tb testing.TB, db *DB, sourceID string, movies, seriesCount, epsPerSeries int) {
	tb.Helper()
	ctx := tb.Context()
	if err := db.PutSource(ctx, Source{ID: sourceID, Kind: "plugin", Name: "OnlineCatalog"}); err != nil {
		tb.Fatal(err)
	}
	err := db.db.TransactionFunc(ctx, func(tx *sqlite.Tx) error {
		if err := dropFTSTriggers(tx); err != nil {
			return err
		}
		for i := range movies {
			id := fmt.Sprintf("%s-movie-%05d", sourceID, i)
			it := MediaItem{ID: id, Kind: "movie", Title: fmt.Sprintf("Movie Title %05d 测试电影", i), Year: 2020}
			if _, err := tx.Execute(items.insert(), items.values(it)...); err != nil {
				return err
			}
			f := MediaFile{
				ID:       fmt.Sprintf("%s-mfile-%05d", sourceID, i),
				ItemID:   id,
				SourceID: sourceID,
				Path:     fmt.Sprintf("movies/Movie.Title.%05d.1080p.mkv", i),
			}
			if _, err := tx.Execute(files.insert(), files.values(f)...); err != nil {
				return err
			}
		}
		for s := range seriesCount {
			sid := fmt.Sprintf("%s-series-%04d", sourceID, s)
			it := MediaItem{ID: sid, Kind: "series", Title: fmt.Sprintf("Series Show %04d 连续剧", s), Year: 2022}
			if _, err := tx.Execute(items.insert(), items.values(it)...); err != nil {
				return err
			}
			for e := range epsPerSeries {
				eid := fmt.Sprintf("%s-ep-%04d-%03d", sourceID, s, e)
				ep := Episode{ID: eid, SeriesID: sid, SeasonNum: 1, EpisodeNum: e + 1, Title: fmt.Sprintf("Episode %d", e+1)}
				if _, err := tx.Execute(episodes.insert(), episodes.values(ep)...); err != nil {
					return err
				}
				f := MediaFile{
					ID:        fmt.Sprintf("%s-efile-%04d-%03d", sourceID, s, e),
					EpisodeID: eid,
					SourceID:  sourceID,
					Path:      fmt.Sprintf("series/Show.%04d/Show.%04d.S01E%03d.1080p.mkv", s, s, e+1),
				}
				if _, err := tx.Execute(files.insert(), files.values(f)...); err != nil {
					return err
				}
			}
		}
		if _, err := tx.Execute(`DELETE FROM media_fts`); err != nil {
			return err
		}
		if _, err := tx.Execute(`INSERT INTO media_fts(rowid,item_id,title,original_title,pinyin_full,pinyin_initials,year,file_stem,normalized,grams) SELECT * FROM media_fts_rows`); err != nil {
			return err
		}
		return createFTSTriggers(tx)
	})
	if err != nil {
		tb.Fatal(err)
	}
}

func TestDeleteSourceMaintainsFTSAndAvoidsTriggerStorm(t *testing.T) {
	ctx := t.Context()
	db, err := Open(ctx, filepath.Join(t.TempDir(), "library.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	assertFTSCount := func(query string, want int) {
		t.Helper()
		rows, err := db.db.Query(ctx, "SELECT item_id FROM media_fts WHERE media_fts MATCH ?", query)
		if err != nil {
			t.Fatalf("FTS query %q: %v", query, err)
		}
		if len(rows.Values) != want {
			t.Fatalf("FTS %q matched %d rows, want %d (%v)", query, len(rows.Values), want, rows.Values)
		}
	}

	// Base large source + offline local copy source + secondary small source.
	populateLargeSource(t, db, "large-catalog", 2000, 40, 150) // 8,000 files incl. 150-ep series
	for _, src := range []Source{
		{ID: "beeplayer.offline", Kind: "local", Name: "Offline"},
		{ID: "keep-src", Kind: "local", Name: "Keep"},
		{ID: "small-src", Kind: "webdav", Name: "Small"},
	} {
		if err := db.PutSource(ctx, src); err != nil {
			t.Fatal(err)
		}
	}

	// Shared movie present on both small-src and keep-src, plus a local copy referencing small-src.
	if err := db.PutMediaItem(ctx, MediaItem{ID: "shared-movie", Kind: "movie", Title: "Shared Horizon", Year: 2024}); err != nil {
		t.Fatal(err)
	}
	if err := db.PutMediaFile(ctx, MediaFile{ID: "small-origin", ItemID: "shared-movie", SourceID: "small-src", Path: "SmallOriginToken.mkv"}); err != nil {
		t.Fatal(err)
	}
	if err := db.PutMediaFile(ctx, MediaFile{ID: "offline-copy", ItemID: "shared-movie", SourceID: "beeplayer.offline", Path: "OfflineCopyToken.mkv", IsLocalCopy: true, OriginFileID: "small-origin"}); err != nil {
		t.Fatal(err)
	}
	if err := db.PutMediaFile(ctx, MediaFile{ID: "keep-file", ItemID: "shared-movie", SourceID: "keep-src", Path: "KeepSurvivorToken.mkv"}); err != nil {
		t.Fatal(err)
	}
	// Unique file on keep-src to test single-file delete trigger after bulk delete.
	if err := db.PutMediaItem(ctx, MediaItem{ID: "keep-only", Kind: "movie", Title: "Keeper Film", Year: 2025}); err != nil {
		t.Fatal(err)
	}
	if err := db.PutMediaFile(ctx, MediaFile{ID: "keep-only-file", ItemID: "keep-only", SourceID: "keep-src", Path: "KeepOnlyStemToken.mkv"}); err != nil {
		t.Fatal(err)
	}

	assertFTSCount("SmallOriginToken", 1)
	assertFTSCount("OfflineCopyToken", 1)
	assertFTSCount("KeepSurvivorToken", 1)

	// 1. Delete small-src (targeted FTS refresh path: affected*4 < total).
	if err := db.DeleteSource(ctx, "small-src"); err != nil {
		t.Fatalf("DeleteSource(small-src): %v", err)
	}
	assertFTSCount("SmallOriginToken", 0)
	assertFTSCount("OfflineCopyToken", 0)
	assertFTSCount("KeepSurvivorToken", 1)
	assertFTSCount("Horizon", 1)

	// 2. Delete large catalog source (bulk FTS refresh path: affected*4 >= total).
	delCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	start := time.Now()
	if err := db.DeleteSource(delCtx, "large-catalog"); err != nil {
		t.Fatalf("DeleteSource(large-catalog): %v", err)
	}
	if elapsed := time.Since(start); elapsed > 5*time.Second {
		t.Fatalf("DeleteSource(8,000 files) took %v, expected <5s", elapsed)
	}
	assertFTSCount("S01E150", 0)
	assertFTSCount("KeepSurvivorToken", 1)
	assertFTSCount("KeepOnlyStemToken", 1)

	// 3. Verify fts_media_files_DELETE trigger was restored and still works on normal file deletion.
	if err := db.DeleteMediaFile(ctx, "keep-only-file"); err != nil {
		t.Fatalf("DeleteMediaFile: %v", err)
	}
	assertFTSCount("KeepOnlyStemToken", 0)
	assertFTSCount("Keeper", 1)
}
