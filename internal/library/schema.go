package library

import (
	"context"
	"fmt"

	"github.com/egoist/mygo/plugins/sqlite"
)

const schemaVersion = 11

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
	`CREATE INDEX media_files_source_copy ON media_files(is_local_copy, source_id)`,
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
	// Fast path: avoid opening a write transaction and running DDL statements
	// when the database is already at the current schema version.
	if rows, err := database.Query(ctx, `SELECT
		(SELECT COALESCE(MAX(version), 0) FROM schema_versions),
		(SELECT count(*) FROM sqlite_master WHERE type='table' AND name IN ('scrape_cache','catalog_details'))`); err == nil && len(rows.Values) == 1 {
		if ver, ok1 := rows.Values[0][0].(int64); ok1 {
			if aux, ok2 := rows.Values[0][1].(int64); ok2 && ver == schemaVersion && aux == 2 {
				return nil
			}
		}
	}
	return database.TransactionFunc(ctx, func(tx *sqlite.Tx) error {
		if _, err := tx.Execute(`CREATE TABLE IF NOT EXISTS schema_versions (version INTEGER PRIMARY KEY NOT NULL)`); err != nil {
			return err
		}
		rows, err := tx.Query(`SELECT COALESCE(MAX(version),0) FROM schema_versions`)
		if err != nil {
			return err
		}
		version := rows.Values[0][0].(int64)
		if version > schemaVersion {
			return fmt.Errorf("unsupported media library schema version %d", version)
		}
		if version == 0 {
			for _, query := range schema {
				if _, err := tx.Execute(query); err != nil {
					return err
				}
			}
		}
		if version < 2 {
			if err := migrateLibraryIndex(tx); err != nil {
				return err
			}
		}
		if version < 3 {
			for _, column := range []string{"creator", "platform", "source_url"} {
				if _, err := tx.Execute("ALTER TABLE media_items ADD COLUMN " + column + " TEXT NOT NULL DEFAULT ''"); err != nil {
					return err
				}
			}
		}
		if version < 4 {
			if _, err := tx.Execute("ALTER TABLE media_items ADD COLUMN metadata_json TEXT NOT NULL DEFAULT ''"); err != nil {
				return err
			}
		}
		if version < 5 {
			if _, err := tx.Execute("CREATE INDEX IF NOT EXISTS media_files_source_copy ON media_files(is_local_copy, source_id)"); err != nil {
				return err
			}
		}
		if version < 6 && version >= 2 {
			if err := recreateFTSTriggers(tx); err != nil {
				return err
			}
		}
		if version < 7 {
			for _, stmt := range onlineSchema {
				if _, err := tx.Execute(stmt); err != nil {
					return err
				}
			}
		}
		if version < 8 {
			if err := migrateSyncV2(tx); err != nil {
				return err
			}
		}
		if version < 3 {
			// Version 2 already has triggers that refresh FTS when these
			// derived fields change. Earlier versions populate FTS below.
			if err := reindexMediaItems(tx); err != nil {
				return err
			}
			if version < 2 {
				if _, err := tx.Execute(`INSERT INTO media_fts(rowid,item_id,title,original_title,pinyin_full,pinyin_initials,year,file_stem,normalized,grams)
					SELECT * FROM media_fts_rows`); err != nil {
					return err
				}
				if err := createFTSTriggers(tx); err != nil {
					return err
				}
			}
		}
		// Device-local metadata tables are additive for existing libraries.
		for _, stmt := range []string{scrapeCacheSchema, catalogDetailsSchema} {
			if _, err := tx.Execute(stmt); err != nil {
				return err
			}
		}
		if version < 9 {
			if err := migrateWorks(tx); err != nil {
				return err
			}
		}
		if version == 9 {
			if err := migrateWorkTranslations(tx); err != nil {
				return err
			}
		}
		if version < 11 {
			for _, column := range []string{"route", "catalog_json"} {
				if _, err := tx.Execute("ALTER TABLE downloads ADD COLUMN " + column + " TEXT NOT NULL DEFAULT ''"); err != nil {
					return err
				}
			}
		}
		if version < schemaVersion {
			_, err := tx.Execute(`INSERT INTO schema_versions VALUES (?)`, schemaVersion)
			return err
		}
		return nil
	})
}

func migrateSyncV2(tx *sqlite.Tx) error {
	for _, stmt := range []string{
		`ALTER TABLE media_items ADD COLUMN poster_fallback_url TEXT NOT NULL DEFAULT ''`,
		`CREATE TABLE IF NOT EXISTS sync_outbox (
			id INTEGER PRIMARY KEY AUTOINCREMENT, domain TEXT NOT NULL, kind TEXT NOT NULL,
			entity_key TEXT NOT NULL, hlc TEXT NOT NULL, deleted INTEGER NOT NULL DEFAULT 0, payload BLOB,
			UNIQUE(domain, kind, entity_key)
		)`,
		`CREATE TABLE IF NOT EXISTS sync_cursors (
			transport_id TEXT NOT NULL, scope TEXT NOT NULL, cursor_value TEXT NOT NULL,
			updated_at INTEGER NOT NULL, PRIMARY KEY(transport_id, scope)
		)`,
		`CREATE TABLE IF NOT EXISTS sync_tombstones_v2 (
			domain TEXT NOT NULL, kind TEXT NOT NULL, entity_key TEXT NOT NULL,
			hlc TEXT NOT NULL, deleted_at_ms INTEGER NOT NULL, PRIMARY KEY(domain, kind, entity_key)
		)`,
		// Live rows need to retain their full HLC across imports and restarts.
		// The legacy stamp identifies the row version to which the HLC belongs.
		`CREATE TABLE sync_live_clocks_v2 (
			domain TEXT NOT NULL, kind TEXT NOT NULL, entity_key TEXT NOT NULL, hlc TEXT NOT NULL,
			updated_at INTEGER NOT NULL, sync_rev INTEGER NOT NULL, PRIMARY KEY(domain, kind, entity_key)
		)`,
	} {
		if _, err := tx.Execute(stmt); err != nil {
			return err
		}
	}
	// Catalog rows have no legacy revision. Give local writes a clock here;
	// the apply transaction replaces it with the exact remote HLC.
	for _, entry := range []struct{ table, key, changed string }{
		{"catalog_items", "id", "OLD.card_json IS NOT NEW.card_json"},
		{"catalog_plays", "file_id", "OLD.catalog_id IS NOT NEW.catalog_id OR OLD.path IS NOT NEW.path OR OLD.name IS NOT NEW.name OR OLD.season IS NOT NEW.season OR OLD.episode IS NOT NEW.episode"},
	} {
		for _, event := range []string{"INSERT", "UPDATE"} {
			when := ""
			if event == "UPDATE" {
				when = " WHEN " + entry.changed
			}
			query := fmt.Sprintf(`CREATE TRIGGER sync_v2_%s_%s AFTER %s ON %s%s BEGIN
				INSERT INTO sync_live_clocks_v2
				SELECT 'playback','%s',NEW.%s,printf('%%016x-0000-catalog',ms),ms,0
				FROM (SELECT CAST(unixepoch('subsec') * 1000 AS INTEGER) AS ms) WHERE true
				ON CONFLICT(domain,kind,entity_key) DO UPDATE SET
					hlc=printf('%%016x-0000-catalog',max(excluded.updated_at,updated_at+1)),
					updated_at=max(excluded.updated_at,updated_at+1);
			END`, entry.table, event, event, entry.table, when, entry.table, entry.key)
			if _, err := tx.Execute(query); err != nil {
				return err
			}
		}
		if _, err := tx.Execute(fmt.Sprintf(`CREATE TRIGGER sync_v2_%s_DELETE AFTER DELETE ON %s BEGIN
			DELETE FROM sync_live_clocks_v2 WHERE domain='playback' AND kind='%s' AND entity_key=OLD.%s;
		END`, entry.table, entry.table, entry.table, entry.key)); err != nil {
			return err
		}
	}
	return nil
}

func dropFTSTriggers(tx *sqlite.Tx) error {
	for _, table := range []string{"media_items", "episodes", "media_files"} {
		for _, op := range []string{"INSERT", "UPDATE", "DELETE"} {
			if _, err := tx.Execute("DROP TRIGGER IF EXISTS fts_" + table + "_" + op); err != nil {
				return err
			}
		}
	}
	return nil
}

func recreateFTSTriggers(tx *sqlite.Tx) error {
	if err := dropFTSTriggers(tx); err != nil {
		return err
	}
	return createFTSTriggers(tx)
}

const ftsMediaFilesDeleteTrigger = `CREATE TRIGGER fts_media_files_DELETE AFTER DELETE ON media_files
		WHEN OLD.file_stem <> ''
		BEGIN
			DELETE FROM media_fts WHERE rowid IN (SELECT rowid FROM media_items WHERE id = COALESCE(OLD.item_id, (SELECT series_id FROM episodes WHERE id=OLD.episode_id)));
			INSERT INTO media_fts(rowid,item_id,title,original_title,pinyin_full,pinyin_initials,year,file_stem,normalized,grams)
			SELECT * FROM media_fts_rows WHERE item_id = COALESCE(OLD.item_id, (SELECT series_id FROM episodes WHERE id=OLD.episode_id));
		END`

func createFTSTriggers(tx *sqlite.Tx) error {
	// Guard every FTS trigger so metadata/episode/file writes that do not alter
	// indexed search columns (e.g. scraping episode titles/overviews/stills or
	// item ratings/posters/metadata_json) avoid O(N^2) FTS5 prefix rebuilds.
	triggers := []string{
		`CREATE TRIGGER fts_media_items_INSERT AFTER INSERT ON media_items BEGIN
			INSERT INTO media_fts(rowid,item_id,title,original_title,pinyin_full,pinyin_initials,year,file_stem,normalized,grams)
			VALUES (NEW.rowid,NEW.id,NEW.title,NEW.original_title,NEW.derived_pinyin,NEW.derived_initials,NEW.year,'',NEW.normalized,NEW.grams);
		END`,
		`CREATE TRIGGER fts_media_items_UPDATE AFTER UPDATE OF id,title,original_title,derived_pinyin,derived_initials,year,normalized,grams ON media_items
		WHEN OLD.id IS NOT NEW.id OR OLD.title IS NOT NEW.title OR OLD.original_title IS NOT NEW.original_title
			OR OLD.derived_pinyin IS NOT NEW.derived_pinyin OR OLD.derived_initials IS NOT NEW.derived_initials
			OR OLD.year IS NOT NEW.year OR OLD.normalized IS NOT NEW.normalized OR OLD.grams IS NOT NEW.grams
		BEGIN
			DELETE FROM media_fts WHERE rowid IN (SELECT rowid FROM media_items WHERE id IN (OLD.id, NEW.id));
			INSERT INTO media_fts(rowid,item_id,title,original_title,pinyin_full,pinyin_initials,year,file_stem,normalized,grams)
			SELECT * FROM media_fts_rows WHERE item_id IN (OLD.id, NEW.id);
		END`,
		`CREATE TRIGGER fts_media_items_DELETE AFTER DELETE ON media_items BEGIN
			DELETE FROM media_fts WHERE rowid=OLD.rowid;
		END`,
		// A newly inserted episode cannot yet be referenced by media_files (FKs are ON),
		// so only series reassignment and deletion can affect media_fts_rows.
		`CREATE TRIGGER fts_episodes_UPDATE AFTER UPDATE OF series_id ON episodes
		WHEN OLD.series_id IS NOT NEW.series_id
		BEGIN
			DELETE FROM media_fts WHERE rowid IN (SELECT rowid FROM media_items WHERE id IN (OLD.series_id, NEW.series_id));
			INSERT INTO media_fts(rowid,item_id,title,original_title,pinyin_full,pinyin_initials,year,file_stem,normalized,grams)
			SELECT * FROM media_fts_rows WHERE item_id IN (OLD.series_id, NEW.series_id);
		END`,
		`CREATE TRIGGER fts_episodes_DELETE AFTER DELETE ON episodes BEGIN
			DELETE FROM media_fts WHERE rowid IN (SELECT rowid FROM media_items WHERE id = OLD.series_id);
			INSERT INTO media_fts(rowid,item_id,title,original_title,pinyin_full,pinyin_initials,year,file_stem,normalized,grams)
			SELECT * FROM media_fts_rows WHERE item_id = OLD.series_id;
		END`,
		`CREATE TRIGGER fts_media_files_INSERT AFTER INSERT ON media_files
		WHEN NEW.file_stem <> ''
		BEGIN
			DELETE FROM media_fts WHERE rowid IN (SELECT rowid FROM media_items WHERE id = COALESCE(NEW.item_id, (SELECT series_id FROM episodes WHERE id=NEW.episode_id)));
			INSERT INTO media_fts(rowid,item_id,title,original_title,pinyin_full,pinyin_initials,year,file_stem,normalized,grams)
			SELECT * FROM media_fts_rows WHERE item_id = COALESCE(NEW.item_id, (SELECT series_id FROM episodes WHERE id=NEW.episode_id));
		END`,
		`CREATE TRIGGER fts_media_files_UPDATE AFTER UPDATE OF item_id,episode_id,file_stem ON media_files
		WHEN OLD.item_id IS NOT NEW.item_id OR OLD.episode_id IS NOT NEW.episode_id OR OLD.file_stem IS NOT NEW.file_stem
		BEGIN
			DELETE FROM media_fts WHERE rowid IN (SELECT rowid FROM media_items WHERE id IN (
				OLD.item_id, (SELECT series_id FROM episodes WHERE id=OLD.episode_id),
				NEW.item_id, (SELECT series_id FROM episodes WHERE id=NEW.episode_id)
			));
			INSERT INTO media_fts(rowid,item_id,title,original_title,pinyin_full,pinyin_initials,year,file_stem,normalized,grams)
			SELECT * FROM media_fts_rows WHERE item_id IN (
				OLD.item_id, (SELECT series_id FROM episodes WHERE id=OLD.episode_id),
				NEW.item_id, (SELECT series_id FROM episodes WHERE id=NEW.episode_id)
			);
		END`,
		ftsMediaFilesDeleteTrigger,
	}
	for _, sql := range triggers {
		if _, err := tx.Execute(sql); err != nil {
			return err
		}
	}
	return nil
}

func migrateLibraryIndex(tx *sqlite.Tx) error {
	for _, table := range []string{"media_items", "episodes", "media_files"} {
		for _, op := range []string{"INSERT", "UPDATE", "DELETE"} {
			if _, err := tx.Execute("DROP TRIGGER IF EXISTS fts_" + table + "_" + op); err != nil {
				return err
			}
		}
	}
	for _, stmt := range []string{
		`DROP VIEW media_fts_rows`,
		`DROP TABLE media_fts`,
		`ALTER TABLE media_files ADD COLUMN mtime_ns INTEGER NOT NULL DEFAULT 0`,
		`ALTER TABLE media_files ADD COLUMN display_name TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE media_files ADD COLUMN scan_assets TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE media_items ADD COLUMN local_title INTEGER NOT NULL DEFAULT 0`,
		`ALTER TABLE media_items ADD COLUMN scrape_pending INTEGER NOT NULL DEFAULT 1`,
		`ALTER TABLE media_items ADD COLUMN normalized TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE media_items ADD COLUMN grams TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE media_items ADD COLUMN derived_pinyin TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE media_items ADD COLUMN derived_initials TEXT NOT NULL DEFAULT ''`,
		`CREATE VIRTUAL TABLE media_fts USING fts5(item_id UNINDEXED, title, original_title,
			pinyin_full, pinyin_initials, year, file_stem, normalized, grams, prefix='2 3 4')`,
		`CREATE VIEW media_fts_rows AS
			SELECT i.rowid, i.id AS item_id, i.title, i.original_title, i.derived_pinyin,
			i.derived_initials, i.year, COALESCE((
				SELECT group_concat(file_stem,' ') FROM (
					SELECT f.file_stem FROM media_files f WHERE f.item_id=i.id
					UNION ALL
					SELECT f.file_stem FROM episodes e JOIN media_files f ON f.episode_id=e.id WHERE e.series_id=i.id AND (f.item_id IS NULL OR f.item_id<>i.id)
				)
			),'') AS file_stem, i.normalized, i.grams FROM media_items i`,
		`CREATE TABLE favorites (media_key TEXT PRIMARY KEY NOT NULL, updated_at INTEGER NOT NULL, sync_rev INTEGER NOT NULL)`,
		`ALTER TABLE sources ADD COLUMN sync_rev INTEGER NOT NULL DEFAULT 0`,
		`CREATE TABLE sync_tombstones (
			kind TEXT NOT NULL, key TEXT NOT NULL, updated_at INTEGER NOT NULL, sync_rev INTEGER NOT NULL,
			PRIMARY KEY(kind,key)
		)`,
	} {
		if _, err := tx.Execute(stmt); err != nil {
			return err
		}
	}
	return migrateLegacySyncKeys(tx)
}

func reindexMediaItems(tx *sqlite.Tx) error {
	rows, err := tx.Query(items.selectSQL(""))
	if err != nil {
		return err
	}
	for _, row := range rows.Values {
		item := items.decode(row)
		full, initials, normalized, grams := itemIndex(item)
		if _, err := tx.Execute(`UPDATE media_items SET normalized=?,grams=?,derived_pinyin=?,derived_initials=? WHERE id=?`,
			normalized, grams, full, initials, item.ID); err != nil {
			return err
		}
	}
	return nil
}
