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
	card := vfs.CatalogCard{ID: c.ID, MediaKind: c.MediaKind, Live: c.Live, Categories: c.Categories, PluginMetadata: vfs.PluginMetadata{
		Title: c.Title, OriginalTitle: c.OriginalTitle, Year: c.Year, Rating: c.Rating, Genres: c.Genres, Countries: c.Countries, RuntimeSec: c.RuntimeSec,
	}}
	if !strings.ContainsAny(c.ArtworkURL, "?#@") {
		card.ArtworkURL = c.ArtworkURL
	}
	data, err := json.Marshal(card)
	if err != nil {
		return "", err
	}
	_, err = tx.Execute(`INSERT INTO catalog_items VALUES(?,?,?) ON CONFLICT(id) DO UPDATE SET card_json=excluded.card_json`, key, record.SourceID, string(data))
	return key, err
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

// Store the current episode with its first progress write, never during resolve.
func (d *DB) PutCatalogProgress(ctx context.Context, p CatalogPlayback, v WatchProgress) error {
	e := p.Episode
	if !vfs.ValidCatalogPath(e.Path) || v.MediaKey != MediaFileID(p.Record.SourceID, e.Path) {
		return fs.ErrInvalid
	}
	return d.db.TransactionFuncTables(ctx, CatalogProgress, func(tx *sqlite.Tx) error {
		id, err := saveCatalogRecord(tx, p.Record)
		if err != nil {
			return err
		}
		if _, err = tx.Execute(`INSERT INTO catalog_plays VALUES(?,?,?,?,?,?) ON CONFLICT(file_id) DO UPDATE SET catalog_id=excluded.catalog_id,name=excluded.name,season=excluded.season,episode=excluded.episode`, v.MediaKey, id, e.Path, e.Name, e.Season, e.Episode); err != nil {
			return err
		}
		return putWatchProgress(tx, v)
	})
}
