package library

import (
	"errors"
	"io/fs"
	"path/filepath"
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
