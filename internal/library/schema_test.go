package library

import (
	"errors"
	"io/fs"
	"path/filepath"
	"strings"
	"testing"

	"github.com/egoist/mygo/plugins/sqlite"
)

func TestMigrateVersionOneLibrary(t *testing.T) {
	ctx := t.Context()
	filename := filepath.Join(t.TempDir(), "library.db")
	old, err := sqlite.Open(ctx, filename, sqlite.OpenOptions{})
	if err != nil {
		t.Fatal(err)
	}
	err = old.TransactionFunc(ctx, func(tx *sqlite.Tx) error {
		for _, query := range schema {
			if _, err := tx.Execute(query); err != nil {
				return err
			}
		}
		for _, query := range []string{
			`CREATE TABLE schema_versions(version INTEGER PRIMARY KEY NOT NULL)`,
			`INSERT INTO schema_versions VALUES (1)`,
			`INSERT INTO media_items VALUES ('old','movie','無間道','Infernal Affairs','',2002,'',0.0,'','','',0,1,1,'','')`,
			`INSERT INTO media_fts SELECT * FROM media_fts_rows`,
			`INSERT INTO watch_progress VALUES ('https://user:password@host/path?token=private',12.0,24.0,0,1,1,5)`,
		} {
			if _, err := tx.Execute(query); err != nil {
				return err
			}
		}
		return nil
	})
	if err = errors.Join(err, old.Close()); err != nil {
		t.Fatal(err)
	}
	db, err := Open(ctx, filename)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	results, err := db.Search(ctx, "wjd", 1)
	if err != nil || len(results) != 1 || results[0].Item.ID != "old" {
		t.Fatalf("migrated legacy index %+v, %v", results, err)
	}
	rawKey := "https://user:password@host/path?token=private"
	if _, err := db.GetWatchProgress(ctx, rawKey); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("found a plaintext legacy key: %v", err)
	}
	got, err := db.GetWatchProgress(ctx, LegacyMediaKey(rawKey))
	if err != nil || got.PositionSec != 12 || got.SyncRev != 5 {
		t.Fatalf("migrated playback progress %+v, %v", got, err)
	}
}

func TestMigrateVersionTwoWebVideoFields(t *testing.T) {
	ctx := t.Context()
	filename := filepath.Join(t.TempDir(), "library.db")
	legacy, err := sqlite.Open(ctx, filename, sqlite.OpenOptions{})
	if err != nil {
		t.Fatal(err)
	}
	err = legacy.TransactionFunc(ctx, func(tx *sqlite.Tx) error {
		for _, query := range schema {
			if _, err := tx.Execute(query); err != nil {
				return err
			}
		}
		if err := migrateLibraryIndex(tx); err != nil {
			return err
		}
		if err := createFTSTriggers(tx); err != nil {
			return err
		}
		for _, stmt := range []string{
			`CREATE TABLE schema_versions(version INTEGER PRIMARY KEY NOT NULL)`,
			`INSERT INTO schema_versions VALUES (2)`,
			`INSERT INTO media_items(id,kind,title,original_title,sort_title,year,overview,rating,poster_key,backdrop_key,
				external_ids_json,scrape_locked,added_at,updated_at,pinyin_full,pinyin_initials)
				VALUES ('old','movie','Existing title','','',2026,'',0,'','','{"bilibili":"BV1ab2cD3eFg"}',0,1,1,'','')`,
		} {
			if _, err := tx.Execute(stmt); err != nil {
				return err
			}
		}
		return nil
	})
	if err = errors.Join(err, legacy.Close()); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		db, err := Open(ctx, filename)
		if err != nil {
			t.Fatal(err)
		}
		rows, err := db.Search(ctx, "BV1ab2cD3eFg", 2)
		if err != nil || len(rows) != 1 || rows[0].Item.ID != "old" || rows[0].Item.Title != "Existing title" {
			t.Fatalf("version 2 row wasn't preserved and reindexed: %+v, %v", rows, err)
		}
		if err := db.Close(); err != nil {
			t.Fatal(err)
		}
	}
}

func TestMigrateVersionThreeAddsMetadataJSON(t *testing.T) {
	ctx := t.Context()
	filename := filepath.Join(t.TempDir(), "library_v3.db")
	legacy, err := sqlite.Open(ctx, filename, sqlite.OpenOptions{})
	if err != nil {
		t.Fatal(err)
	}
	err = legacy.TransactionFunc(ctx, func(tx *sqlite.Tx) error {
		for _, query := range schema {
			if _, err := tx.Execute(query); err != nil {
				return err
			}
		}
		if err := migrateLibraryIndex(tx); err != nil {
			return err
		}
		if err := createFTSTriggers(tx); err != nil {
			return err
		}
		for _, stmt := range []string{
			`ALTER TABLE media_items ADD COLUMN creator TEXT NOT NULL DEFAULT ''`,
			`ALTER TABLE media_items ADD COLUMN platform TEXT NOT NULL DEFAULT ''`,
			`ALTER TABLE media_items ADD COLUMN source_url TEXT NOT NULL DEFAULT ''`,
			`CREATE TABLE schema_versions(version INTEGER PRIMARY KEY NOT NULL)`,
			`INSERT INTO schema_versions VALUES (3)`,
			`INSERT INTO media_items(id,kind,title,original_title,sort_title,year,overview,rating,poster_key,backdrop_key,
				external_ids_json,scrape_locked,added_at,updated_at,pinyin_full,pinyin_initials)
				VALUES ('s-1','series','骗世同盟','El Club','',2026,'Overview',6.2,'','','{"imdb":"tt123"}',0,1,1,'','')`,
		} {
			if _, err := tx.Execute(stmt); err != nil {
				return err
			}
		}
		return nil
	})
	if err = errors.Join(err, legacy.Close()); err != nil {
		t.Fatal(err)
	}

	db, err := Open(ctx, filename)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	got, err := db.GetMediaItem(ctx, "s-1")
	if err != nil {
		t.Fatal(err)
	}
	if got.Title != "骗世同盟" || got.MetadataJSON != "" {
		t.Fatalf("unexpected migrated row: %+v", got)
	}
	got.MetadataJSON = EncodeMediaMetadata(MediaMetadata{
		Genres:     []string{"剧情", "犯罪"},
		Status:     "Returning Series",
		Countries:  []string{"BR"},
		RuntimeSec: 56 * 60,
		Directors:  []string{"Director A"},
		Cast:       []string{"Actor A", "Actor B"},
	})
	if err := db.PutMediaItem(ctx, got); err != nil {
		t.Fatal(err)
	}
	reloaded, err := db.GetMediaItem(ctx, "s-1")
	if err != nil {
		t.Fatal(err)
	}
	meta := DecodeMediaMetadata(reloaded.MetadataJSON)
	if meta.Status != "Returning Series" || len(meta.Genres) != 2 || len(meta.Countries) != 1 || meta.Countries[0] != "BR" || meta.RuntimeSec != 56*60 {
		t.Fatalf("metadata round-trip mismatch: %+v", meta)
	}
}

func TestMigrateVersionFourAddsSourceCopyIndex(t *testing.T) {
	ctx := t.Context()
	filename := filepath.Join(t.TempDir(), "library_v4.db")
	legacy, err := sqlite.Open(ctx, filename, sqlite.OpenOptions{})
	if err != nil {
		t.Fatal(err)
	}
	err = legacy.TransactionFunc(ctx, func(tx *sqlite.Tx) error {
		for _, query := range schema {
			if strings.Contains(query, "media_files_source_copy") {
				continue
			}
			if _, err := tx.Execute(query); err != nil {
				return err
			}
		}
		if err := migrateLibraryIndex(tx); err != nil {
			return err
		}
		if err := createFTSTriggers(tx); err != nil {
			return err
		}
		for _, stmt := range []string{
			`ALTER TABLE media_items ADD COLUMN creator TEXT NOT NULL DEFAULT ''`,
			`ALTER TABLE media_items ADD COLUMN platform TEXT NOT NULL DEFAULT ''`,
			`ALTER TABLE media_items ADD COLUMN source_url TEXT NOT NULL DEFAULT ''`,
			`ALTER TABLE media_items ADD COLUMN metadata_json TEXT NOT NULL DEFAULT ''`,
			`CREATE TABLE schema_versions(version INTEGER PRIMARY KEY NOT NULL)`,
			`INSERT INTO schema_versions VALUES (4)`,
		} {
			if _, err := tx.Execute(stmt); err != nil {
				return err
			}
		}
		return nil
	})
	if err = errors.Join(err, legacy.Close()); err != nil {
		t.Fatal(err)
	}

	db, err := Open(ctx, filename)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	rows, err := db.reader().Query(ctx, "EXPLAIN QUERY PLAN SELECT source_id, COUNT(*) FROM media_files WHERE is_local_copy=0 GROUP BY source_id")
	if err != nil {
		t.Fatal(err)
	}
	var plan strings.Builder
	for _, row := range rows.Values {
		for _, col := range row {
			if s, ok := col.(string); ok {
				plan.WriteString(s)
				plan.WriteByte('\n')
			}
		}
	}
	if !strings.Contains(plan.String(), "media_files_source_copy") {
		t.Fatalf("expected CountMediaFilesBySource to use covering index media_files_source_copy, plan:\n%s", plan.String())
	}
}

func TestMigrateVersionFiveUpgradesFTSTriggers(t *testing.T) {
	ctx := t.Context()
	filename := filepath.Join(t.TempDir(), "library_v5.db")
	legacy, err := sqlite.Open(ctx, filename, sqlite.OpenOptions{})
	if err != nil {
		t.Fatal(err)
	}
	err = legacy.TransactionFunc(ctx, func(tx *sqlite.Tx) error {
		for _, query := range schema {
			if _, err := tx.Execute(query); err != nil {
				return err
			}
		}
		if err := migrateLibraryIndex(tx); err != nil {
			return err
		}
		for _, stmt := range []string{
			`ALTER TABLE media_items ADD COLUMN creator TEXT NOT NULL DEFAULT ''`,
			`ALTER TABLE media_items ADD COLUMN platform TEXT NOT NULL DEFAULT ''`,
			`ALTER TABLE media_items ADD COLUMN source_url TEXT NOT NULL DEFAULT ''`,
			`ALTER TABLE media_items ADD COLUMN metadata_json TEXT NOT NULL DEFAULT ''`,
			`CREATE TRIGGER fts_episodes_INSERT AFTER INSERT ON episodes BEGIN SELECT 1; END`,
			`CREATE TRIGGER fts_episodes_UPDATE AFTER UPDATE ON episodes BEGIN SELECT 1; END`,
			`CREATE TABLE schema_versions(version INTEGER PRIMARY KEY NOT NULL)`,
			`INSERT INTO schema_versions VALUES (5)`,
		} {
			if _, err := tx.Execute(stmt); err != nil {
				return err
			}
		}
		return nil
	})
	if err = errors.Join(err, legacy.Close()); err != nil {
		t.Fatal(err)
	}

	db, err := Open(ctx, filename)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	rows, err := db.reader().Query(ctx, "SELECT name, sql FROM sqlite_master WHERE type='trigger' AND name LIKE 'fts_%'")
	if err != nil {
		t.Fatal(err)
	}
	triggers := make(map[string]string, len(rows.Values))
	for _, r := range rows.Values {
		triggers[readText(r[0])] = readText(r[1])
	}
	if _, exists := triggers["fts_episodes_INSERT"]; exists {
		t.Fatalf("expected v6 migration to drop fts_episodes_INSERT trigger")
	}
	if sql := triggers["fts_episodes_UPDATE"]; !strings.Contains(sql, "OF series_id") {
		t.Fatalf("expected v6 fts_episodes_UPDATE to guard on OF series_id, got: %s", sql)
	}
	if sql := triggers["fts_media_items_UPDATE"]; !strings.Contains(sql, "WHEN ") {
		t.Fatalf("expected v6 fts_media_items_UPDATE to guard with WHEN clause, got: %s", sql)
	}

	// Verify FTS search still updates accurately on title changes and file renames.
	if err := db.PutSource(ctx, Source{ID: "s1", Kind: "local", Name: "Local"}); err != nil {
		t.Fatal(err)
	}
	if err := db.PutMediaItem(ctx, MediaItem{ID: "ser-1", Kind: "series", Title: "Initial Show", Year: 2024}); err != nil {
		t.Fatal(err)
	}
	if err := db.PutEpisode(ctx, Episode{ID: "ep-1", SeriesID: "ser-1", SeasonNum: 1, EpisodeNum: 1}); err != nil {
		t.Fatal(err)
	}
	if err := db.PutMediaFile(ctx, MediaFile{ID: "f-1", EpisodeID: "ep-1", SourceID: "s1", Path: "PilotEpisode.mkv"}); err != nil {
		t.Fatal(err)
	}
	hits, err := db.Search(ctx, "PilotEpisode", 5)
	if err != nil || len(hits) != 1 || hits[0].Item.ID != "ser-1" {
		t.Fatalf("expected FTS hit for episode file stem, got %+v, %v", hits, err)
	}
	if err := db.PutMediaItem(ctx, MediaItem{ID: "ser-1", Kind: "series", Title: "Renamed Masterpiece", Year: 2024}); err != nil {
		t.Fatal(err)
	}
	hits, err = db.Search(ctx, "Renamed Masterpiece", 5)
	if err != nil || len(hits) != 1 || hits[0].Item.ID != "ser-1" {
		t.Fatalf("expected FTS hit after title update, got %+v, %v", hits, err)
	}
}
