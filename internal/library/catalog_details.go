package library

import (
	"context"
	"encoding/json"
	"io/fs"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/plugins/sqlite"
	"github.com/nexmoe/BeePlayer/internal/vfs"
)

// Source-specific season snapshots retain the episode-to-path association.
// Public metadata is merged into the shared work in the same transaction.
// Age only controls revalidation. A failed refresh cannot erase a season.
const catalogDetailsSchema = `CREATE TABLE IF NOT EXISTS catalog_details (
		source_id TEXT NOT NULL REFERENCES sources(id) ON DELETE CASCADE,
		source_updated INTEGER NOT NULL, source_revision INTEGER NOT NULL, provider TEXT NOT NULL,
		item_id TEXT NOT NULL, season INTEGER NOT NULL, language TEXT NOT NULL,
		saved_at INTEGER NOT NULL, detail TEXT NOT NULL,
		is_default INTEGER NOT NULL, recovered_from TEXT NOT NULL DEFAULT '',
		PRIMARY KEY(source_id, item_id, season, language)
	)`

type CatalogDetailKey struct {
	SourceID, Provider, ItemID, Language string
	UpdatedAt                            time.Time
	Revision                             int64
	Season                               int
}

// UpdatedAt is not unique: saving a copy of an existing source advances
// sync_rev even if its timestamp hasn't changed.
func (d *DB) CatalogKey(ctx context.Context, sourceID, provider, itemID, language string) (CatalogDetailKey, error) {
	rows, err := d.reader().Query(ctx, "SELECT updated_at,sync_rev FROM sources WHERE id=?", sourceID)
	if err != nil {
		return CatalogDetailKey{}, err
	}
	if len(rows.Values) != 1 {
		return CatalogDetailKey{}, fs.ErrNotExist
	}
	return CatalogDetailKey{SourceID: sourceID, Provider: provider, ItemID: itemID, Language: language,
		UpdatedAt: readTime(rows.Values[0][0].(int64)), Revision: rows.Values[0][1].(int64)}, nil
}

const catalogDetailMaxBytes = 8 << 20 // Same per-view ceiling as the in-memory catalog.

func catalogDetailIDs(ids map[string]string) map[string]string {
	out := catalogWorkIDs(ids)
	if pgc := ids["bilibili-pgc"]; pgc != "" {
		if n, err := strconv.ParseUint(pgc, 10, 64); err == nil && n > 0 {
			if out == nil {
				out = map[string]string{}
			}
			out["bilibili-pgc"] = pgc
		}
	}
	return out
}

func publicCatalogArtwork(raw string) string {
	if safeSyncURL(raw) {
		return raw
	}
	return ""
}

func cleanCatalogSeason(key CatalogDetailKey, detail vfs.CatalogDetail) (vfs.CatalogDetail, error) {
	if key.SourceID == "" || key.Provider == "" || key.Season < 0 || detail.Card.Live || detail.Card.ID != key.ItemID || !vfs.ValidCatalogID(key.ItemID) ||
		detail.NextCursor != "" || detail.UnavailableReason != "" || len(detail.Episodes) == 0 {
		return vfs.CatalogDetail{}, fs.ErrInvalid
	}
	// Only durable relative paths are useful for resolving an episode later.
	// Never persist site lists, private filters, signed artwork or pagination.
	detail.Card.Filters = nil
	detail.Card.ArtworkURL = publicCatalogArtwork(detail.Card.ArtworkURL)
	detail.Card.BackdropURL = publicCatalogArtwork(detail.Card.BackdropURL)
	detail.Card.ExternalIDs = catalogDetailIDs(detail.Card.ExternalIDs)
	detail.Seasons = slices.Clone(detail.Seasons)
	for i := range detail.Seasons {
		s := &detail.Seasons[i]
		if len(s.ListingIDs) > 20 || slices.ContainsFunc(s.ListingIDs, func(id string) bool { return !vfs.ValidCatalogID(id) }) {
			return vfs.CatalogDetail{}, fs.ErrInvalid
		}
		s.Loaded = s.Number == key.Season
		s.ArtworkURL = publicCatalogArtwork(s.ArtworkURL)
		s.BackdropURL = publicCatalogArtwork(s.BackdropURL)
		s.ExternalIDs = catalogDetailIDs(s.ExternalIDs)
	}
	detail.Episodes = slices.Clone(detail.Episodes)
	for i := range detail.Episodes {
		ep := &detail.Episodes[i]
		if !vfs.ValidCatalogPath(ep.Path) || key.Season > 0 && ep.Season != key.Season {
			return vfs.CatalogDetail{}, fs.ErrInvalid
		}
		ep.Sources = nil
		ep.ArtworkURL = publicCatalogArtwork(ep.ArtworkURL)
	}
	return detail, nil
}

func (d *DB) SaveCatalogDetail(ctx context.Context, key CatalogDetailKey, input vfs.CatalogDetail) error {
	detail, err := cleanCatalogSeason(key, input)
	if err != nil {
		return err
	}
	return d.db.TransactionFuncTablesDynamic(ctx, func(tx *sqlite.Tx) (CatalogMask, error) {
		return storeCatalogSeasonTx(tx, key, detail, time.Now())
	})
}

func storeCatalogSeasonTx(tx *sqlite.Tx, key CatalogDetailKey, detail vfs.CatalogDetail, saved time.Time) (CatalogMask, error) {
	data, err := json.Marshal(detail)
	if err != nil {
		return 0, err
	}
	if len(data) > catalogDetailMaxBytes {
		return 0, fs.ErrInvalid
	}
	// A source edit can race the network reply. A late response or stale
	// sync operation must change neither the routes nor the public work.
	result, err := tx.Execute(`INSERT INTO catalog_details
		(source_id,source_updated,source_revision,provider,item_id,season,language,saved_at,detail,is_default)
		SELECT id,updated_at,sync_rev,?,?,?,?,?,?,? FROM sources WHERE id=? AND updated_at=? AND sync_rev=?
		ON CONFLICT(source_id,item_id,season,language) DO UPDATE SET
		source_updated=excluded.source_updated, source_revision=excluded.source_revision, provider=excluded.provider,
		saved_at=excluded.saved_at,detail=excluded.detail,is_default=excluded.is_default,
		recovered_from=CASE WHEN source_revision=excluded.source_revision AND provider=excluded.provider
			THEN recovered_from ELSE '' END
		WHERE source_revision<>excluded.source_revision OR saved_at<excluded.saved_at`,
		key.Provider, key.ItemID, key.Season, key.Language, timeValue(saved), string(data), key.Season == 0 || detail.DefaultSeason == key.Season,
		key.SourceID, timeValue(key.UpdatedAt), key.Revision)
	if err != nil || result.Changes == 0 {
		return 0, err
	}
	if detail.Card.MediaKind == "movie" || detail.Card.MediaKind == "series" {
		if err := saveWorkDetailTx(tx, key.SourceID, detail, saved); err != nil {
			return 0, err
		}
	}
	return CatalogWorks, nil
}

func (d *DB) CachedCatalogDetail(ctx context.Context, key CatalogDetailKey) (vfs.CatalogDetail, bool) {
	detail, _, ok := d.StoredCatalogDetail(ctx, key)
	return detail, ok
}

func (d *DB) StoredCatalogDetail(ctx context.Context, key CatalogDetailKey) (detail vfs.CatalogDetail, stale, ok bool) {
	// Season zero requests the newest default. An older standalone listing
	// must not shadow its subsequently assembled numbered season.
	rows, err := d.reader().Query(ctx, `SELECT c.detail,c.saved_at FROM catalog_details c
		JOIN sources s ON s.id=c.source_id AND s.updated_at=c.source_updated AND s.sync_rev=c.source_revision
		WHERE c.source_id=? AND c.source_updated=? AND c.source_revision=? AND c.provider=? AND c.item_id=? AND c.language=?
		AND (c.season=? OR c.season=0 OR (?=0 AND c.is_default=1))
		ORDER BY (c.season=? AND c.season<>0) DESC, c.saved_at DESC LIMIT 1`,
		key.SourceID, timeValue(key.UpdatedAt), key.Revision, key.Provider, key.ItemID, key.Language,
		key.Season, key.Season, key.Season)
	if err != nil || len(rows.Values) == 0 {
		return vfs.CatalogDetail{}, false, false
	}
	raw := readText(rows.Values[0][0])
	if len(raw) > catalogDetailMaxBytes || json.Unmarshal([]byte(raw), &detail) != nil ||
		detail.Card.ID != key.ItemID || detail.Card.Live || detail.NextCursor != "" ||
		detail.UnavailableReason != "" || len(detail.Episodes) == 0 {
		return vfs.CatalogDetail{}, false, false
	}
	return detail, time.Since(readTime(rows.Values[0][1].(int64))) >= ScrapeFreshness, true
}

// Only a successful, validated substitution can create a hint. Keep it on
// the replacement so a source change invalidates the hint.
func (k CatalogDetailKey) recoveryKey() string {
	k.Season = 0
	data, _ := json.Marshal(k)
	return string(data)
}

func (d *DB) RememberCatalogRecovery(ctx context.Context, original, replacement CatalogDetailKey) error {
	return d.db.TransactionFuncTables(ctx, 0, func(tx *sqlite.Tx) error {
		_, err := tx.Execute(`UPDATE catalog_details SET recovered_from=? WHERE source_id=? AND source_updated=? AND source_revision=?
			AND provider=? AND item_id=? AND language=? AND season=?`,
			original.recoveryKey(), replacement.SourceID, timeValue(replacement.UpdatedAt), replacement.Revision, replacement.Provider,
			replacement.ItemID, replacement.Language, replacement.Season)
		return err
	})
}

func (d *DB) CatalogRecovery(ctx context.Context, original CatalogDetailKey) (source, item string) {
	rows, err := d.reader().Query(ctx, `SELECT source_id,item_id FROM catalog_details c
		WHERE recovered_from=? AND (season=0 OR season=? OR (?=0 AND is_default=1))
		AND NOT EXISTS (SELECT 1 FROM catalog_details old WHERE old.source_id=? AND old.item_id=?
		AND old.source_updated=? AND old.source_revision=? AND old.provider=? AND old.language=? AND old.saved_at>=c.saved_at
		AND (old.season=0 OR old.season=c.season))
		ORDER BY saved_at DESC LIMIT 1`, original.recoveryKey(), original.Season, original.Season,
		original.SourceID, original.ItemID,
		timeValue(original.UpdatedAt), original.Revision, original.Provider, original.Language)
	if err != nil || len(rows.Values) == 0 {
		return "", ""
	}
	return readText(rows.Values[0][0]), readText(rows.Values[0][1])
}

// CatalogReferences contains navigation handles, not playback URLs. An opened
// work is addressable after restart even without a favorite or a watch record.
// Its seasons are read and validated lazily against the installed plugin.
type CatalogReference struct{ SourceID, ItemID string }

func (d *DB) CatalogReferences(ctx context.Context) (map[string]CatalogReference, error) {
	rows, err := d.reader().Query(ctx, `SELECT DISTINCT c.source_id,c.item_id FROM catalog_details c JOIN sources s
		ON s.id=c.source_id AND s.updated_at=c.source_updated AND s.sync_rev=c.source_revision`)
	if err != nil {
		return nil, err
	}
	out := make(map[string]CatalogReference, len(rows.Values))
	for _, row := range rows.Values {
		r := CatalogReference{readText(row[0]), readText(row[1])}
		out[CatalogItemID(r.SourceID, r.ItemID)] = r
	}
	return out, nil
}

// ClearDevCatalogDetails removes local-only @dev: catalog snapshots for a
// plugin when a development checkout is reloaded or unloaded.
func (d *DB) ClearDevCatalogDetails(ctx context.Context, pluginID string) error {
	pluginID = strings.TrimSpace(pluginID)
	if pluginID == "" {
		return nil
	}
	escaped := url.PathEscape(pluginID)
	return d.db.TransactionFuncTables(ctx, 0, func(tx *sqlite.Tx) error {
		_, err := tx.Execute("DELETE FROM catalog_details WHERE provider LIKE ? OR provider LIKE ?",
			escaped+"/%@dev:%", pluginID+"/%@dev:%")
		return err
	})
}
