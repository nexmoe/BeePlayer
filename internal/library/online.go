package library

import (
	"context"
	"encoding/json"
	"io/fs"
	"strings"

	"github.com/egoist/mygo/plugins/sqlite"
	"github.com/nexmoe/BeePlayer/internal/vfs"
)

// Only explicit user actions create snapshots. The separate links table lets
// a concurrent scan and a favorite operation agree on a canonical item key.
var onlineSchema = []string{
	`CREATE TABLE IF NOT EXISTS catalog_items (
 id TEXT PRIMARY KEY, source_id TEXT NOT NULL, card_json TEXT NOT NULL)`,
	`CREATE TABLE IF NOT EXISTS catalog_plays (
 file_id TEXT PRIMARY KEY, catalog_id TEXT NOT NULL REFERENCES catalog_items(id) ON DELETE CASCADE,
 path TEXT NOT NULL, name TEXT NOT NULL, season INTEGER NOT NULL, episode INTEGER NOT NULL)`,
	`CREATE INDEX IF NOT EXISTS catalog_plays_item ON catalog_plays(catalog_id)`,
	`CREATE TABLE IF NOT EXISTS catalog_links (
 catalog_id TEXT PRIMARY KEY, item_id TEXT NOT NULL REFERENCES media_items(id) ON DELETE CASCADE)`,
}

func CatalogItemID(source, id string) string { return libraryID("catalog", source, id) }

type CatalogRecord struct {
	SourceID string
	Card     vfs.CatalogCard
}
type CatalogPlayback struct {
	Record  CatalogRecord
	Episode vfs.CatalogEpisode
}
type PersonalCatalog struct {
	Items   map[string]CatalogRecord
	Plays   map[string]CatalogPlayback
	Indexed map[string]string
}

func (d *DB) PersonalCatalog(ctx context.Context) (PersonalCatalog, error) {
	var result PersonalCatalog
	rows, err := d.reader().Query(ctx, `SELECT i.id,i.source_id,i.card_json,p.file_id,p.path,p.name,p.season,p.episode,l.item_id
 FROM catalog_items i LEFT JOIN catalog_plays p ON p.catalog_id=i.id
 LEFT JOIN catalog_links l ON i.id=l.catalog_id
 WHERE p.file_id IS NOT NULL OR EXISTS(SELECT 1 FROM favorites f WHERE f.media_key=i.id)`)
	if err != nil || len(rows.Values) == 0 {
		return result, err
	}
	result.Items = make(map[string]CatalogRecord)
	result.Plays = make(map[string]CatalogPlayback)
	result.Indexed = make(map[string]string)
	for _, r := range rows.Values {
		id := readText(r[0])
		rec, ok := result.Items[id]
		if !ok {
			rec.SourceID = readText(r[1])
			if json.Unmarshal([]byte(readText(r[2])), &rec.Card) != nil || CatalogItemID(rec.SourceID, rec.Card.ID) != id {
				continue
			}
			result.Items[id] = rec
		}
		if r[8] != nil {
			result.Indexed[id] = readText(r[8])
		}
		if r[3] != nil {
			ep := vfs.CatalogEpisode{Path: readText(r[4]), Name: readText(r[5]), Season: int(r[6].(int64)), Episode: int(r[7].(int64))}
			result.Plays[readText(r[3])] = CatalogPlayback{rec, ep}
		}
	}
	return result, nil
}

func saveCatalogRecord(tx *sqlite.Tx, record CatalogRecord) (string, error) {
	c := record.Card
	if record.SourceID == "" || !vfs.ValidCatalogID(c.ID) || c.Title == "" {
		return "", fs.ErrInvalid
	}
	key := CatalogItemID(record.SourceID, c.ID)
	// Explicit allow-list. In particular a stream URL, private filter, episode
	// list or configuration can never become part of a saved card.
	card := syncCatalogCard(c)
	data, err := json.Marshal(card)
	if err != nil {
		return "", err
	}
	_, err = tx.Execute(`INSERT INTO catalog_items VALUES(?,?,?) ON CONFLICT(id) DO UPDATE SET card_json=excluded.card_json`, key, record.SourceID, string(data))
	return key, err
}

func catalogWorkIDs(ids map[string]string) map[string]string {
	var public map[string]string
	for _, key := range []string{"tmdb", "imdb", "douban", "tvdb", "bangumi"} {
		value := strings.TrimSpace(ids[key])
		digits := value
		if key == "imdb" {
			digits = strings.TrimPrefix(value, "tt")
		}
		if digits == "" || len(digits) > 24 || strings.Trim(digits, "0123456789") != "" {
			continue
		}
		if public == nil {
			public = make(map[string]string)
		}
		public[key] = value
	}
	return public
}

func changeCatalogFavorite(tx *sqlite.Tx, id string, on bool) error {
	record := SyncRecord{Kind: SyncFavorite, Key: id, Deleted: !on}
	if err := nextSyncStamp(tx, &record); err != nil {
		return err
	}
	if !on {
		return applyDeletion(tx, record)
	}
	return applyLiveSync(tx, record)
}

func linkCatalogItem(tx *sqlite.Tx, catalogID, item string) error {
	if _, err := tx.Execute(`INSERT INTO catalog_links VALUES(?,?) ON CONFLICT(catalog_id) DO UPDATE SET item_id=excluded.item_id`, catalogID, item); err != nil {
		return err
	}
	rows, err := tx.Query("SELECT 1 FROM favorites WHERE media_key=?", catalogID)
	if err != nil || len(rows.Values) == 0 {
		return err
	}
	if err := changeCatalogFavorite(tx, item, true); err != nil {
		return err
	}
	return changeCatalogFavorite(tx, catalogID, false)
}

func (d *DB) ToggleCatalogFavorite(ctx context.Context, r CatalogRecord) (bool, error) {
	var on bool
	err := d.db.TransactionFuncTables(ctx, CatalogFavorites, func(tx *sqlite.Tx) error {
		id := CatalogItemID(r.SourceID, r.Card.ID)
		rows, err := tx.Query("SELECT item_id FROM catalog_links WHERE catalog_id=?", id)
		if err != nil {
			return err
		}
		linked := len(rows.Values) > 0
		if linked {
			id = readText(rows.Values[0][0])
		}
		rows, err = tx.Query("SELECT 1 FROM favorites WHERE media_key=?", id)
		if err != nil {
			return err
		}
		on = len(rows.Values) == 0
		if on && !linked {
			if _, err := saveCatalogRecord(tx, r); err != nil {
				return err
			}
		}
		if err := changeCatalogFavorite(tx, id, on); err != nil {
			return err
		}
		if !on && !linked {
			_, err = tx.Execute(`DELETE FROM catalog_items WHERE id=? AND NOT EXISTS(SELECT 1 FROM catalog_plays WHERE catalog_id=?)`, id, id)
		}
		return err
	})
	return on, err
}

// ToggleWorkFavorite operates on all known IDs for a matched work. A pure
// catalog favorite retains its title snapshot even when the provider is absent.
func (d *DB) ToggleWorkFavorite(ctx context.Context, primary string, keys []string, record *CatalogRecord) (bool, error) {
	return d.setWorkFavorite(ctx, primary, keys, record, nil)
}

func (d *DB) SetWorkFavorite(ctx context.Context, primary string, keys []string, record *CatalogRecord, favorite bool) (bool, error) {
	return d.setWorkFavorite(ctx, primary, keys, record, &favorite)
}

func (d *DB) setWorkFavorite(ctx context.Context, primary string, keys []string, record *CatalogRecord, desired *bool) (bool, error) {
	var on bool
	err := d.db.TransactionFuncTables(ctx, CatalogFavorites, func(tx *sqlite.Tx) error {
		var saved []string
		hit := make(map[string]bool, len(keys))
		for _, key := range keys {
			linked, err := tx.Query("SELECT item_id FROM catalog_links WHERE catalog_id=?", key)
			if err != nil {
				return err
			}
			if len(linked.Values) > 0 {
				if primary == key {
					primary, record = readText(linked.Values[0][0]), nil
				}
				key = readText(linked.Values[0][0])
			}
			if hit[key] {
				continue
			}
			hit[key] = true
			rows, err := tx.Query("SELECT 1 FROM favorites WHERE media_key=?", key)
			if err != nil {
				return err
			}
			if len(rows.Values) != 0 {
				saved = append(saved, key)
			}
		}
		on = len(saved) == 0
		if desired != nil {
			on = *desired
			if on && len(saved) > 0 {
				return nil
			}
		}
		if !on {
			for _, key := range saved {
				if err := changeCatalogFavorite(tx, key, false); err != nil {
					return err
				}
				if _, err := tx.Execute(`DELETE FROM catalog_items WHERE id=? AND NOT EXISTS(SELECT 1 FROM catalog_plays WHERE catalog_id=?)`, key, key); err != nil {
					return err
				}
			}
			return nil
		}
		if record != nil {
			if _, err := saveCatalogRecord(tx, *record); err != nil {
				return err
			}
		}
		return changeCatalogFavorite(tx, primary, true)
	})
	return on, err
}

func saveCatalogPlayback(tx *sqlite.Tx, p CatalogPlayback, key string) error {
	e := p.Episode
	if !vfs.ValidCatalogPath(e.Path) || key != MediaFileID(p.Record.SourceID, e.Path) {
		return fs.ErrInvalid
	}
	id, err := saveCatalogRecord(tx, p.Record)
	if err != nil {
		return err
	}
	_, err = tx.Execute(`INSERT INTO catalog_plays VALUES(?,?,?,?,?,?) ON CONFLICT(file_id) DO UPDATE SET
		catalog_id=excluded.catalog_id,name=excluded.name,season=excluded.season,episode=excluded.episode`,
		key, id, e.Path, e.Name, e.Season, e.Episode)
	return err
}

// Store the current episode with its first progress write, never during resolve.
func (d *DB) PutCatalogProgress(ctx context.Context, p CatalogPlayback, v WatchProgress) error {
	return d.db.TransactionFuncTables(ctx, CatalogProgress, func(tx *sqlite.Tx) error {
		if err := saveCatalogPlayback(tx, p, v.MediaKey); err != nil {
			return err
		}
		return putWatchProgress(tx, v)
	})
}
