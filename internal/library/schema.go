package library

import (
	"context"
	"fmt"
	"strings"

	"github.com/egoist/mygo/plugins/sqlite"
)

const schemaVersion = 1

var schema = []string{
	`CREATE TABLE sources (
		id TEXT PRIMARY KEY NOT NULL, kind TEXT NOT NULL, name TEXT NOT NULL,
		endpoint TEXT NOT NULL, config_json TEXT NOT NULL, secret_ref TEXT NOT NULL,
		scan_enabled INTEGER NOT NULL, updated_at INTEGER NOT NULL
	)`,
	`CREATE TABLE media_items (
		id TEXT PRIMARY KEY NOT NULL, kind TEXT NOT NULL, title TEXT NOT NULL,
		original_title TEXT NOT NULL, sort_title TEXT NOT NULL, year INTEGER NOT NULL,
		overview TEXT NOT NULL, rating REAL NOT NULL, poster_key TEXT NOT NULL,
		backdrop_key TEXT NOT NULL, external_ids_json TEXT NOT NULL, scrape_locked INTEGER NOT NULL,
		added_at INTEGER NOT NULL, updated_at INTEGER NOT NULL,
		pinyin_full TEXT NOT NULL, pinyin_initials TEXT NOT NULL
	)`,
	`CREATE TABLE episodes (
		id TEXT PRIMARY KEY NOT NULL, series_id TEXT NOT NULL REFERENCES media_items(id) ON DELETE CASCADE,
		season_num INTEGER NOT NULL, episode_num INTEGER NOT NULL, title TEXT NOT NULL, overview TEXT NOT NULL,
		still_key TEXT NOT NULL, runtime_sec REAL NOT NULL, air_date TEXT NOT NULL,
		UNIQUE(series_id, season_num, episode_num)
	)`,
	`CREATE TABLE media_files (
		id TEXT PRIMARY KEY NOT NULL, item_id TEXT REFERENCES media_items(id) ON DELETE CASCADE,
		episode_id TEXT REFERENCES episodes(id) ON DELETE CASCADE,
		source_id TEXT NOT NULL REFERENCES sources(id) ON DELETE CASCADE,
		path TEXT NOT NULL, size INTEGER NOT NULL, etag TEXT NOT NULL, duration_sec REAL NOT NULL,
		codec_summary_json TEXT NOT NULL, is_local_copy INTEGER NOT NULL,
		origin_file_id TEXT REFERENCES media_files(id) ON DELETE CASCADE, file_stem TEXT NOT NULL,
		UNIQUE(source_id,path),
		CHECK (origin_file_id IS NULL OR origin_file_id <> id)
	)`,
	`CREATE INDEX media_files_origin ON media_files(origin_file_id, is_local_copy)`,
	`CREATE INDEX media_files_item ON media_files(item_id)`,
	`CREATE INDEX media_files_episode ON media_files(episode_id)`,
	`CREATE TABLE watch_progress (
		media_key TEXT PRIMARY KEY NOT NULL, position_sec REAL NOT NULL, duration_sec REAL NOT NULL,
		watched INTEGER NOT NULL, last_played_at INTEGER NOT NULL, updated_at INTEGER NOT NULL,
		sync_rev INTEGER NOT NULL
	)`,
	`CREATE INDEX watch_progress_recency ON watch_progress(last_played_at DESC)`,
	`CREATE TABLE downloads (
		id TEXT PRIMARY KEY NOT NULL, source_id TEXT NOT NULL REFERENCES sources(id) ON DELETE CASCADE,
		remote_path TEXT NOT NULL, local_path TEXT NOT NULL UNIQUE,
		total_bytes INTEGER NOT NULL, done_bytes INTEGER NOT NULL, state TEXT NOT NULL,
		etag TEXT NOT NULL, speed_limit INTEGER NOT NULL, error TEXT NOT NULL,
		origin_file_id TEXT REFERENCES media_files(id) ON DELETE SET NULL,
		auto_delete INTEGER NOT NULL, parent_id TEXT REFERENCES downloads(id) ON DELETE CASCADE,
		local_sha256 TEXT NOT NULL, local_mtime_ns INTEGER NOT NULL
	)`,
	`CREATE INDEX downloads_remote ON downloads(source_id, remote_path, state)`,
	`CREATE INDEX downloads_origin ON downloads(origin_file_id, state)`,
	`CREATE INDEX downloads_parent ON downloads(parent_id)`,
	`CREATE VIRTUAL TABLE media_fts USING fts5(item_id UNINDEXED, title, original_title, pinyin_full, pinyin_initials, year, file_stem)`,
	`CREATE VIEW media_fts_rows AS
		SELECT i.id AS item_id, i.title, i.original_title, i.pinyin_full, i.pinyin_initials,
		i.year, COALESCE((
			SELECT group_concat(f.file_stem,' ') FROM media_files f
			LEFT JOIN episodes e ON e.id=f.episode_id
			WHERE f.item_id=i.id OR e.series_id=i.id
		),'') AS file_stem FROM media_items i`,
	`CREATE TABLE data_migrations (name TEXT PRIMARY KEY NOT NULL)`,
}

func migrateSchema(ctx context.Context, database *sqlite.DB) error {
	return database.TransactionFunc(ctx, func(tx *sqlite.Tx) error {
		if _, err := tx.Execute(`CREATE TABLE IF NOT EXISTS schema_versions (version INTEGER PRIMARY KEY NOT NULL)`); err != nil {
			return err
		}
		rows, err := tx.Query(`SELECT COALESCE(MAX(version),0) FROM schema_versions`)
		if err != nil {
			return err
		}
		version := rows.Values[0][0].(int64)
		switch version {
		case schemaVersion:
			return nil
		case 0:
			for _, query := range schema {
				if _, err := tx.Execute(query); err != nil {
					return err
				}
			}
			if err := createFTSTriggers(tx); err != nil {
				return err
			}
			_, err := tx.Execute(`INSERT INTO schema_versions VALUES (?)`, schemaVersion)
			return err
		default:
			return fmt.Errorf("unsupported media library schema version %d", version)
		}
	})
}

func createFTSTriggers(tx *sqlite.Tx) error {
	// Both old and new item IDs must be refreshed when a file or episode moves.
	tables := []struct{ table, affected string }{
		{"media_items", "%[1]s.id"},
		{"episodes", "%[1]s.series_id"},
		{"media_files", "%[1]s.item_id, (SELECT series_id FROM episodes WHERE id=%[1]s.episode_id)"},
	}
	for _, table := range tables {
		for _, action := range []struct{ op, rows string }{
			{"INSERT", "NEW"}, {"UPDATE", "OLD NEW"}, {"DELETE", "OLD"},
		} {
			var refs string
			for _, row := range strings.Fields(action.rows) {
				if refs != "" {
					refs += ", "
				}
				refs += fmt.Sprintf(table.affected, row)
			}
			sql := fmt.Sprintf(`CREATE TRIGGER fts_%s_%s AFTER %s ON %s BEGIN
				DELETE FROM media_fts WHERE item_id IN (%s);
				INSERT INTO media_fts SELECT * FROM media_fts_rows WHERE item_id IN (%s);
			END`, table.table, action.op, action.op, table.table, refs, refs)
			if _, err := tx.Execute(sql); err != nil {
				return err
			}
		}
	}
	return nil
}
