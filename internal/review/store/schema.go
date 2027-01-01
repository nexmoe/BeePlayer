// Package store persists local Pro Review metadata independently of the media library.
package store

import (
	"context"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/egoist/mygo/plugins/sqlite"
)

type Store struct{ db *sqlite.DB }

func Open(path string) (*Store, error) {
	if path == "" {
		return nil, fs.ErrInvalid
	}
	if path != ":memory:" {
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			return nil, err
		}
	}
	db, err := sqlite.Open(context.Background(), path, sqlite.OpenOptions{})
	if err != nil {
		return nil, err
	}
	s, err := OpenDB(db)
	if err != nil {
		_ = db.Close()
	}
	return s, err
}

// OpenDB initializes the review schema on an existing connection. On success,
// Close closes the supplied connection. On failure the caller still owns it.
func OpenDB(db *sqlite.DB) (*Store, error) {
	if db == nil {
		return nil, fs.ErrInvalid
	}
	ctx := context.Background()
	mode, err := db.Query(ctx, "PRAGMA journal_mode=WAL")
	if err != nil {
		return nil, err
	}
	if journal := mode.Values[0][0].(string); journal != "wal" && journal != "memory" {
		return nil, fmt.Errorf("review store requires WAL, got %q", journal)
	}
	if _, err := db.Execute(ctx, "PRAGMA foreign_keys=ON"); err != nil {
		return nil, err
	}
	for _, pragma := range []string{
		"PRAGMA synchronous=NORMAL",
		"PRAGMA temp_store=MEMORY",
		"PRAGMA cache_size=-32000",
		"PRAGMA mmap_size=268435456",
		"PRAGMA busy_timeout=5000",
	} {
		if _, err := db.Query(ctx, pragma); err != nil {
			return nil, err
		}
	}
	if err := migrate(ctx, db); err != nil {
		return nil, err
	}
	return &Store{db: db}, nil
}

func (s *Store) Close() error { return s.db.Close() }

const schemaVersion = 1

var schemaV1 = []string{
	`CREATE TABLE review_clips (
		id TEXT PRIMARY KEY NOT NULL,
		source_id TEXT NOT NULL,
		path TEXT NOT NULL,
		file_size INTEGER NOT NULL,
		mtime_ns INTEGER NOT NULL,
		reel_name TEXT NOT NULL DEFAULT '',
		start_tc TEXT NOT NULL DEFAULT '',
		fps_num INTEGER NOT NULL DEFAULT 0,
		fps_den INTEGER NOT NULL DEFAULT 1,
		drop_frame INTEGER NOT NULL DEFAULT 0,
		tech_meta_json TEXT NOT NULL DEFAULT '{}',
		rating INTEGER NOT NULL DEFAULT 0,
		color_label TEXT NOT NULL DEFAULT '',
		rejected INTEGER NOT NULL DEFAULT 0,
		assigned_lut TEXT NOT NULL DEFAULT '',
		notes TEXT NOT NULL DEFAULT '',
		updated_at INTEGER NOT NULL,
		UNIQUE(source_id,path)
	)`,
	`CREATE TABLE review_subclips (
		id TEXT PRIMARY KEY NOT NULL,
		clip_id TEXT NOT NULL REFERENCES review_clips(id) ON DELETE CASCADE,
		name TEXT NOT NULL DEFAULT '',
		in_sec REAL NOT NULL,
		out_sec REAL NOT NULL,
		in_frame INTEGER NOT NULL,
		out_frame INTEGER NOT NULL,
		color_label TEXT NOT NULL DEFAULT '',
		notes TEXT NOT NULL DEFAULT '',
		created_at INTEGER NOT NULL
	)`,
	`CREATE TABLE review_markers (
		id TEXT PRIMARY KEY NOT NULL,
		clip_id TEXT NOT NULL REFERENCES review_clips(id) ON DELETE CASCADE,
		time_sec REAL NOT NULL,
		frame_num INTEGER NOT NULL,
		duration_frames INTEGER NOT NULL DEFAULT 1,
		color_label TEXT NOT NULL DEFAULT 'blue',
		category TEXT NOT NULL DEFAULT 'note',
		author TEXT NOT NULL DEFAULT '',
		body TEXT NOT NULL DEFAULT '',
		drawing_json TEXT NOT NULL DEFAULT '',
		resolved INTEGER NOT NULL DEFAULT 0,
		created_at INTEGER NOT NULL,
		updated_at INTEGER NOT NULL
	)`,
	`CREATE INDEX review_subclips_clip ON review_subclips(clip_id,in_sec,in_frame,id)`,
	`CREATE INDEX review_markers_clip ON review_markers(clip_id,time_sec,frame_num,id)`,
}

func migrate(ctx context.Context, db *sqlite.DB) error {
	return db.TransactionFunc(ctx, func(tx *sqlite.Tx) error {
		if _, err := tx.Execute(`CREATE TABLE IF NOT EXISTS review_schema_versions (version INTEGER PRIMARY KEY NOT NULL)`); err != nil {
			return err
		}
		rows, err := tx.Query(`SELECT COALESCE(MAX(version),0) FROM review_schema_versions`)
		if err != nil {
			return err
		}
		version := rows.Values[0][0].(int64)
		if version > schemaVersion {
			return fmt.Errorf("unsupported review schema version %d", version)
		}
		if version == 0 {
			for _, stmt := range schemaV1 {
				if _, err := tx.Execute(stmt); err != nil {
					return err
				}
			}
			_, err := tx.Execute(`INSERT INTO review_schema_versions VALUES (?)`, schemaVersion)
			return err
		}
		return nil
	})
}
