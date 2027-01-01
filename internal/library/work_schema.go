package library

import (
	"encoding/json"
	"fmt"

	"github.com/egoist/mygo/plugins/sqlite"
	"github.com/nexmoe/BeePlayer/internal/vfs"
)

// Source rows remain the owners of files, playback routes and FTS. A work
// survives their removal, including when a catalog snapshot expires.
func migrateWorks(tx *sqlite.Tx) error {
	for _, stmt := range []string{
		`CREATE INDEX IF NOT EXISTS catalog_links_item ON catalog_links(item_id)`,
		`CREATE TABLE works (
			id TEXT PRIMARY KEY, item TEXT NOT NULL, updated_at INTEGER NOT NULL,
			manual INTEGER NOT NULL, projected INTEGER NOT NULL, translations TEXT NOT NULL DEFAULT '')`,
		workTranslationsIndex,
		`CREATE INDEX works_projected ON works(id) WHERE projected=1`,
		`CREATE INDEX works_edited ON works(id) WHERE manual=1`,
		`CREATE TABLE work_aliases (
			alias TEXT PRIMARY KEY, work_id TEXT NOT NULL REFERENCES works(id) ON DELETE CASCADE, source_id TEXT NOT NULL DEFAULT '', shared INTEGER NOT NULL DEFAULT 0)`,
		`CREATE INDEX work_aliases_by_work ON work_aliases(work_id,alias)`,
		`CREATE INDEX work_aliases_shared ON work_aliases(work_id) WHERE shared=1`,
		`CREATE TABLE work_keys (
			lookup TEXT NOT NULL, work_id TEXT NOT NULL REFERENCES works(id) ON DELETE CASCADE,
			PRIMARY KEY(lookup,work_id)) WITHOUT ROWID`,
		`CREATE INDEX work_keys_by_work ON work_keys(work_id)`,
		`CREATE TABLE work_episodes (
			work_id TEXT NOT NULL REFERENCES works(id) ON DELETE CASCADE,
			season INTEGER NOT NULL, episode INTEGER NOT NULL, metadata TEXT NOT NULL,
			PRIMARY KEY(work_id,season,episode)) WITHOUT ROWID`,
		`CREATE TABLE work_pending (
			kind TEXT NOT NULL, alias TEXT NOT NULL, PRIMARY KEY(kind,alias)) WITHOUT ROWID`,
		`CREATE INDEX work_aliases_source ON work_aliases(source_id)`,
		`CREATE TRIGGER work_source_revision AFTER UPDATE OF updated_at,sync_rev ON sources
		WHEN NEW.updated_at<>OLD.updated_at OR NEW.sync_rev<>OLD.sync_rev BEGIN
			DELETE FROM works WHERE id IN (SELECT work_id FROM work_aliases WHERE source_id=NEW.id)
				AND NOT EXISTS(SELECT 1 FROM work_aliases a WHERE a.work_id=works.id AND a.source_id<>NEW.id);
			DELETE FROM work_aliases WHERE source_id=NEW.id;
		END`,
		`INSERT INTO work_pending SELECT 'index',id FROM media_items WHERE kind IN ('series','movie')`,
		`INSERT INTO work_pending SELECT 'catalog',id FROM catalog_items`,
	} {
		if _, err := tx.Execute(stmt); err != nil {
			return err
		}
	}
	// Triggering on source writes covers scanner batches, scraper transactions
	// and checkpoint imports, even when they bypass PutMediaItem/PutEpisode.
	for _, t := range []struct{ table, kind, column, condition string }{
		{"media_items", "index", "id", "WHEN NEW.kind IN ('series','movie')"},
		{"episodes", "index", "series_id", ""},
		{"catalog_links", "index", "item_id", ""},
		{"catalog_items", "catalog", "id", ""},
	} {
		for _, op := range []string{"INSERT", "UPDATE"} {
			condition := t.condition
			if op == "UPDATE" && t.table == "catalog_items" {
				// A playback tick re-saves its card even when only progress changed.
				condition = "WHEN NEW.card_json<>OLD.card_json OR NEW.source_id<>OLD.source_id"
			}
			if op == "UPDATE" && t.table == "catalog_links" {
				condition = "WHEN NEW.item_id<>OLD.item_id"
			}
			stmt := fmt.Sprintf(`CREATE TRIGGER work_%s_%s AFTER %s ON %s %s BEGIN
				INSERT INTO work_pending VALUES ('%s',NEW.%s) ON CONFLICT DO NOTHING;
			END`, t.table, op, op, t.table, condition, t.kind, t.column)
			if _, err := tx.Execute(stmt); err != nil {
				return err
			}
		}
	}
	// Opened details and manual selections can exist without a favorite or
	// a checkpoint. Recover them before the device-local cache evicts them.
	rows, err := tx.Query(`SELECT d.source_id,d.detail,d.saved_at FROM catalog_details d
		JOIN sources s ON s.id=d.source_id AND s.updated_at=d.source_updated AND s.sync_rev=d.source_revision
		ORDER BY d.saved_at`)
	if err != nil {
		return err
	}
	for _, r := range rows.Values {
		var d vfs.CatalogDetail
		if json.Unmarshal([]byte(readText(r[1])), &d) == nil {
			if err := saveWorkDetailTx(tx, readText(r[0]), d, readTime(r[2].(int64))); err != nil {
				return err
			}
		}
	}
	choices, err := tx.Query("SELECT 1 FROM sqlite_master WHERE type='table' AND name='catalog_scrape_choices'")
	if err != nil || len(choices.Values) == 0 {
		return err
	}
	if err := migrateWorkChoices(tx); err != nil {
		return err
	}
	_, err = tx.Execute("DROP TABLE catalog_scrape_choices")
	return err
}

func materializeWorksTx(tx *sqlite.Tx) error {
	rows, err := tx.Query("SELECT kind,alias FROM work_pending ORDER BY kind,alias")
	if err != nil || len(rows.Values) == 0 {
		return err
	}
	for _, row := range rows.Values {
		alias := readText(row[1])
		if readText(row[0]) == "catalog" {
			cards, err := tx.Query("SELECT source_id,card_json FROM catalog_items WHERE id=?", alias)
			if err != nil {
				return err
			}
			if len(cards.Values) == 0 {
				continue
			}
			r := cards.Values[0]
			var c vfs.CatalogCard
			if json.Unmarshal([]byte(readText(r[1])), &c) != nil || CatalogItemID(readText(r[0]), c.ID) != alias {
				continue
			}
			// A playback/favorite header provides an alias, not an opened work.
			if err := saveCatalogHeaderTx(tx, readText(r[0]), c); err != nil {
				return err
			}
			continue
		}
		candidates, err := txList(tx, items, "WHERE id=?", alias)
		if err != nil {
			return err
		}
		if len(candidates) == 0 {
			continue
		}
		if err := materializeIndexedWorkTx(tx, candidates[0]); err != nil {
			return err
		}
	}
	_, err = tx.Execute("DELETE FROM work_pending")
	return err
}

const workTranslationsIndex = `CREATE INDEX works_translated ON works(id) WHERE translations<>''`

// Version 9 kept only the active scrape. Seed it once so a second language,
// a lock edit or a checkpoint import cannot erase it before the first read.
func migrateWorkTranslations(tx *sqlite.Tx) error {
	if _, err := tx.Execute("ALTER TABLE works ADD COLUMN translations TEXT NOT NULL DEFAULT ''"); err != nil {
		return err
	}
	if _, err := tx.Execute(workTranslationsIndex); err != nil {
		return err
	}
	works, err := listWorksTx(tx, "WHERE instr(w.item,'scrapeLanguage')>0")
	if err != nil {
		return err
	}
	for i := range works {
		w := &works[i]
		w.seedTranslations()
		if err := storeWorkTx(tx, *w); err != nil {
			return err
		}
	}
	return nil
}

// A checkpoint or direct index write can replace the source row before any
// reader consumed its pending translation. Save only the affected rows here.
func preserveIndexedTranslationsTx(tx *sqlite.Tx, bindings string, args ...any) error {
	rows, err := txList(tx, items, "WHERE id IN (SELECT alias FROM work_pending WHERE kind='index' AND alias IN ("+bindings+")) AND instr(metadata_json,'scrapeLanguage')>0", args...)
	if err != nil {
		return err
	}
	for _, item := range rows {
		if err := materializeIndexedWorkTx(tx, item); err != nil {
			return err
		}
	}
	return nil
}

func materializeIndexedWorkTx(tx *sqlite.Tx, item MediaItem) error {
	alias := item.ID
	if !eligibleWork(item) {
		return nil
	}
	var eps []Episode
	var err error
	if item.Kind == "series" {
		eps, err = txList(tx, episodes, "WHERE series_id=? ORDER BY season_num,episode_num", alias)
		if err != nil {
			return err
		}
	}
	links, err := tx.Query("SELECT catalog_id FROM catalog_links WHERE item_id=?", alias)
	if err != nil {
		return err
	}
	aliases := []string{alias}
	for _, l := range links.Values {
		aliases = append(aliases, readText(l[0]))
	}
	if c := DecodeMediaMetadata(item.MetadataJSON).CatalogID; c != "" {
		aliases = append(aliases, c)
	}
	if _, err := putWorkTx(tx, Work{Item: item, Episodes: eps, Aliases: aliases, UpdatedAt: item.UpdatedAt}, false); err != nil {
		return err
	}
	return nil
}
