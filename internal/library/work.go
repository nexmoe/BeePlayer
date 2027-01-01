package library

import (
	"context"
	"encoding/json"
	"io/fs"
	"time"

	"github.com/egoist/mygo/plugins/sqlite"
)

// Work stores reusable metadata. Aliases identify indexed items or catalog
// cards. Episode IDs are scoped to the work and are never playback keys.
type Work struct {
	ID           string                     `json:"id"`
	Item         MediaItem                  `json:"item"`
	Translations map[string]WorkTranslation `json:"translations,omitempty"`
	Episodes     []Episode                  `json:"episodes,omitempty"`
	Aliases      []string                   `json:"aliases,omitempty"`
	UpdatedAt    time.Time                  `json:"updatedAt"`
}

func eligibleWork(item MediaItem) bool {
	return (item.Kind == "movie" || item.Kind == "series") && item.Title != "" && !DecodeMediaMetadata(item.MetadataJSON).Live
}

// Pending writes belong to the transaction that changed the source. An
// on-demand materialization must not itself invalidate the catalog snapshot.
func (d *DB) readWorks(ctx context.Context, fn func(*sqlite.Tx) error) error {
	// Keep ordinary reads on the WAL reader so browsing doesn't wait on an
	// unrelated scanner transaction. Check for pending work in the same snapshot.
	var pending bool
	err := d.reader().TransactionFunc(ctx, func(tx *sqlite.Tx) error {
		rows, err := tx.Query("SELECT 1 FROM work_pending LIMIT 1")
		if err != nil {
			return err
		}
		pending = len(rows.Values) > 0
		if pending {
			return nil
		}
		return fn(tx)
	})
	if err != nil || !pending {
		return err
	}
	// Commit a successful materialization even if the requested alias wasn't
	// found. Only a real write should advance the WAL snapshot counter.
	var readErr error
	err = d.db.writer.TransactionFunc(ctx, func(tx *sqlite.Tx) error {
		rows, err := tx.Query("SELECT 1 FROM work_pending LIMIT 1")
		if err != nil {
			return err
		}
		pending = len(rows.Values) > 0
		if pending {
			if err := materializeWorksTx(tx); err != nil {
				return err
			}
		}
		readErr = fn(tx)
		return nil
	})
	if err != nil {
		return err
	}
	if pending {
		d.recordTrackedWrite(0)
	}
	return readErr
}

func (d *DB) GetWork(ctx context.Context, alias string) (w Work, err error) {
	err = d.readWorks(ctx, func(tx *sqlite.Tx) error {
		w, err = getWorkTx(tx, alias)
		return err
	})
	return
}

func (d *DB) FindWork(ctx context.Context, item MediaItem) (w Work, err error) {
	err = d.readWorks(ctx, func(tx *sqlite.Tx) error {
		w, err = findWorkTx(tx, item, "")
		return err
	})
	return
}

func (d *DB) WorkAliases(ctx context.Context) (map[string]string, error) {
	aliases := map[string]string{}
	err := d.readWorks(ctx, func(tx *sqlite.Tx) error {
		rows, err := tx.Query("SELECT alias,work_id FROM work_aliases")
		if err != nil {
			return err
		}
		for _, r := range rows.Values {
			aliases[readText(r[0])] = readText(r[1])
		}
		return nil
	})
	return aliases, err
}

func (d *DB) ListWorks(ctx context.Context) ([]Work, error) { return d.listWorks(ctx, "") }
func (d *DB) WorkProjections(ctx context.Context) ([]Work, error) {
	return d.listWorks(ctx, projectedWorkFilter)
}

// WorkProjectionHeaders loads projected works and aliases without decoding
// work_episodes so cold startup avoids unmarshaling tens of thousands of
// episode records that are only needed when opening a single series detail.
func (d *DB) WorkProjectionHeaders(ctx context.Context) (out []Work, err error) {
	err = d.readWorks(ctx, func(tx *sqlite.Tx) error {
		out, err = listWorksHeadersTx(tx, projectedWorkFilter)
		return err
	})
	return
}

// WorkEpisodes loads the stored episode metadata for a single work ID.
func (d *DB) WorkEpisodes(ctx context.Context, workID string) ([]Episode, error) {
	if workID == "" {
		return nil, nil
	}
	var out []Episode
	err := d.readWorks(ctx, func(tx *sqlite.Tx) error {
		rows, err := tx.Query("SELECT metadata FROM work_episodes WHERE work_id=? ORDER BY season,episode", workID)
		if err != nil || len(rows.Values) == 0 {
			return err
		}
		out = make([]Episode, len(rows.Values))
		for i, r := range rows.Values {
			if err := json.Unmarshal([]byte(readText(r[0])), &out[i]); err != nil {
				return err
			}
		}
		return nil
	})
	return out, err
}

func (d *DB) listWorks(ctx context.Context, filter string) (out []Work, err error) {
	err = d.readWorks(ctx, func(tx *sqlite.Tx) error {
		out, err = listWorksTx(tx, filter)
		return err
	})
	return
}

func (d *DB) PutWork(ctx context.Context, alias string, item MediaItem, episodes []Episode) (Work, error) {
	return d.writeWork(ctx, alias, item, episodes, nil, false)
}

func (d *DB) PutCatalogWork(ctx context.Context, key CatalogDetailKey, item MediaItem, episodes []Episode) (Work, error) {
	return d.writeWork(ctx, CatalogItemID(key.SourceID, key.ItemID), item, episodes, &key, false)
}

func (d *DB) RematchCatalogWork(ctx context.Context, key CatalogDetailKey, item MediaItem, episodes []Episode) (Work, error) {
	return d.writeWork(ctx, CatalogItemID(key.SourceID, key.ItemID), item, episodes, &key, true)
}

func (d *DB) RematchWork(ctx context.Context, alias string, item MediaItem, episodes []Episode) (Work, error) {
	return d.writeWork(ctx, alias, item, episodes, nil, true)
}

func (d *DB) writeWork(ctx context.Context, alias string, item MediaItem, episodes []Episode, key *CatalogDetailKey, manual bool) (w Work, err error) {
	if alias == "" || !eligibleWork(item) {
		return Work{}, fs.ErrInvalid
	}
	err = d.db.TransactionFuncTables(ctx, CatalogWorks, func(tx *sqlite.Tx) error {
		if key != nil {
			rows, e := tx.Query("SELECT 1 FROM sources WHERE id=? AND updated_at=? AND sync_rev=?", key.SourceID, timeValue(key.UpdatedAt), key.Revision)
			if e != nil {
				return e
			}
			if len(rows.Values) == 0 {
				return fs.ErrClosed
			}
		}
		if e := materializeWorksTx(tx); e != nil {
			return e
		}
		if manual {
			meta := DecodeMediaMetadata(item.MetadataJSON)
			item.UpdatedAt = time.Now().UTC()
			meta.ManualMatch, meta.ScrapeEditedAt = true, timeValue(item.UpdatedAt)
			item.MetadataJSON = EncodeMediaMetadata(meta)
		}
		w, err = putWorkTx(tx, Work{Item: item, Episodes: episodes, Aliases: []string{alias}, UpdatedAt: item.UpdatedAt}, manual)
		if err == nil && key != nil {
			err = bindCatalogWorkTx(tx, alias, key.SourceID)
		}
		if err == nil {
			err = shareWorkAliasTx(tx, alias)
		}
		return err
	})
	return
}

func (d *DB) SetWorkScrapeLocked(ctx context.Context, alias string, lock bool) error {
	return d.db.TransactionFuncTables(ctx, CatalogWorks|CatalogItems, func(tx *sqlite.Tx) error {
		if err := materializeWorksTx(tx); err != nil {
			return err
		}
		w, err := getWorkTx(tx, alias)
		if err != nil {
			return err
		}
		m := DecodeMediaMetadata(w.Item.MetadataJSON)
		w.UpdatedAt = time.Now().UTC()
		m.ScrapeEditedAt = timeValue(w.UpdatedAt)
		w.Item.MetadataJSON = EncodeMediaMetadata(m)
		w.Item.ScrapeLocked = lock
		w.Item.UpdatedAt = w.UpdatedAt
		if err := projectWorkLockTx(tx, w); err != nil {
			return err
		}
		// A lock edit doesn't change the episode list or any lookup keys.
		raw, err := json.Marshal(w.Item)
		if err != nil {
			return err
		}
		_, err = tx.Execute("UPDATE works SET item=?,updated_at=?,manual=1,projected=1 WHERE id=?", string(raw), m.ScrapeEditedAt, w.ID)
		return err
	})
}

// The scanner filters by media_items.scrape_locked before the scraper runs.
// Project explicit edits in the same transaction, including remote unlocks.
func projectWorkLockTx(tx *sqlite.Tx, w Work) error {
	edit := DecodeMediaMetadata(w.Item.MetadataJSON).ScrapeEditedAt
	if edit <= 0 {
		return nil
	}
	for _, alias := range w.Aliases {
		rows, err := txList(tx, items, "WHERE id=?", alias)
		if err != nil {
			return err
		}
		if len(rows) == 0 {
			continue
		}
		item := rows[0]
		m := DecodeMediaMetadata(item.MetadataJSON)
		if m.ScrapeEditedAt > edit || m.ScrapeEditedAt == edit && item.ScrapeLocked == w.Item.ScrapeLocked {
			continue
		}
		if m.ScrapeLanguage != "" && m.ScrapedAt == 0 {
			// Legacy indexed rows may lack even an item timestamp. Keep the
			// translation's first materialization time across lock edits.
			saved := w.Translations[m.ScrapeLanguage].Metadata
			m.ScrapedAt = saved.ScrapedAt
			m.SeasonScrapedAt = saved.SeasonScrapedAt
		}
		m.ScrapeEditedAt = edit
		if _, err := tx.Execute("UPDATE media_items SET scrape_locked=?,updated_at=MAX(updated_at,?),metadata_json=? WHERE id=?", w.Item.ScrapeLocked, edit, EncodeMediaMetadata(m), alias); err != nil {
			return err
		}
	}
	return nil
}
