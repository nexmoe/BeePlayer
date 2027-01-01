package library

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"math"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/plugins/sqlite"
	"github.com/nexmoe/BeePlayer/internal/vfs"
)

const (
	SyncDomainPlayback  = "playback"
	SyncDomainLibrary   = "library"
	SyncKindWatch       = "watch_progress"
	SyncKindFavorite    = "favorites"
	SyncKindCatalog     = "catalog_items"
	SyncKindCatalogPlay = "catalog_plays"
	SyncKindSource      = "sources"

	SyncTombstoneRetention = 90 * 24 * time.Hour
)

// OutboxEntry represents one entity revision. ID is local to the outbox.
type OutboxEntry struct {
	ID        int64  `json:"-"`
	Domain    string `json:"domain"`
	Kind      string `json:"kind"`
	EntityKey string `json:"entity_key"`
	HLC       string `json:"hlc"`
	Deleted   bool   `json:"deleted,omitempty"`
	Payload   []byte `json:"payload,omitempty"`
}

type TombstoneV2 struct {
	Domain      string
	Kind        string
	EntityKey   string
	HLC         string
	DeletedAtMS int64
}

func (d *DB) EnqueueSyncOp(ctx context.Context, entry OutboxEntry) error {
	// Move the replacement to the tail. An acknowledgment for an older batch
	// must leave replacements written while that batch was in flight.
	_, err := d.db.writer.Execute(ctx, `INSERT INTO sync_outbox(domain,kind,entity_key,hlc,deleted,payload)
		VALUES(?,?,?,?,?,?) ON CONFLICT(domain,kind,entity_key)
		DO UPDATE SET id=excluded.id,hlc=excluded.hlc,deleted=excluded.deleted,payload=excluded.payload
		WHERE excluded.hlc>sync_outbox.hlc OR
			(excluded.hlc=sync_outbox.hlc AND excluded.deleted>=sync_outbox.deleted)`,
		entry.Domain, entry.Kind, entry.EntityKey, entry.HLC, entry.Deleted, entry.Payload)
	return err
}

// ListSyncOutbox returns entries in acknowledgment order. A nonpositive limit
// returns all pending entries.
func (d *DB) ListSyncOutbox(ctx context.Context, limit int) ([]OutboxEntry, error) {
	if limit <= 0 {
		limit = -1
	}
	rows, err := d.reader().Query(ctx, `SELECT id,domain,kind,entity_key,hlc,deleted,payload
		FROM sync_outbox ORDER BY id LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	entries := make([]OutboxEntry, 0, len(rows.Values))
	for _, row := range rows.Values {
		payload, _ := row[6].([]byte)
		entries = append(entries, OutboxEntry{ID: row[0].(int64), Domain: readText(row[1]), Kind: readText(row[2]),
			EntityKey: readText(row[3]), HLC: readText(row[4]), Deleted: row[5].(int64) != 0, Payload: payload})
	}
	return entries, nil
}

func (d *DB) CountSyncOutbox(ctx context.Context) (int, error) {
	rows, err := d.reader().Query(ctx, "SELECT COUNT(*) FROM sync_outbox")
	if err != nil {
		return 0, err
	}
	return int(rows.Values[0][0].(int64)), nil
}

func (d *DB) AckSyncOutbox(ctx context.Context, maxID int64) error {
	_, err := d.db.writer.Execute(ctx, "DELETE FROM sync_outbox WHERE id<=?", maxID)
	return err
}

// DeleteSyncOutboxKeys acknowledges selected entries from a partial upload.
func (d *DB) DeleteSyncOutboxKeys(ctx context.Context, entries []OutboxEntry) error {
	if len(entries) == 0 {
		return nil
	}
	return d.db.writer.TransactionFunc(ctx, func(tx *sqlite.Tx) error {
		for _, entry := range entries {
			if _, err := tx.Execute(`DELETE FROM sync_outbox WHERE domain=? AND kind=? AND entity_key=?
				AND hlc=? AND deleted=? AND (?=0 OR id=?)`,
				entry.Domain, entry.Kind, entry.EntityKey, entry.HLC, entry.Deleted, entry.ID, entry.ID); err != nil {
				return err
			}
		}
		return nil
	})
}

// GetSyncCursor returns an empty string when no cursor has been saved.
func (d *DB) GetSyncCursor(ctx context.Context, transportID, scope string) (string, error) {
	rows, err := d.reader().Query(ctx, "SELECT cursor_value FROM sync_cursors WHERE transport_id=? AND scope=?", transportID, scope)
	if err != nil || len(rows.Values) == 0 {
		return "", err
	}
	return readText(rows.Values[0][0]), nil
}

func (d *DB) SetSyncCursor(ctx context.Context, transportID, scope, value string) error {
	_, err := d.db.writer.Execute(ctx, `INSERT INTO sync_cursors VALUES(?,?,?,?)
		ON CONFLICT(transport_id,scope) DO UPDATE SET cursor_value=excluded.cursor_value,updated_at=excluded.updated_at`,
		transportID, scope, value, time.Now().UnixMilli())
	return err
}

const upsertTombstoneV2 = `INSERT INTO sync_tombstones_v2 VALUES(?,?,?,?,?)
	ON CONFLICT(domain,kind,entity_key) DO UPDATE SET hlc=excluded.hlc,deleted_at_ms=excluded.deleted_at_ms
	WHERE excluded.hlc>sync_tombstones_v2.hlc`

func (d *DB) RecordSyncTombstoneV2(ctx context.Context, domain, kind, key, hlc string, deletedAtMS int64) error {
	_, err := d.db.writer.Execute(ctx, upsertTombstoneV2, domain, kind, key, hlc, deletedAtMS)
	return err
}

func (d *DB) GetSyncTombstoneV2(ctx context.Context, domain, kind, key string) (TombstoneV2, bool, error) {
	rows, err := d.reader().Query(ctx, `SELECT hlc,deleted_at_ms FROM sync_tombstones_v2
		WHERE domain=? AND kind=? AND entity_key=?`, domain, kind, key)
	if err != nil || len(rows.Values) == 0 {
		return TombstoneV2{}, false, err
	}
	return TombstoneV2{domain, kind, key, readText(rows.Values[0][0]), rows.Values[0][1].(int64)}, true, nil
}

func (d *DB) GCTombstonesV2(ctx context.Context, cutoffMS int64) (int64, error) {
	result, err := d.db.writer.Execute(ctx, "DELETE FROM sync_tombstones_v2 WHERE deleted_at_ms<?", cutoffMS)
	return result.Changes, err
}

var syncV2HLC = regexp.MustCompile(`^[0-9a-f]{16}-[0-9a-f]{4}-[a-z0-9][a-z0-9_-]{0,31}$`)

func syncPhysicalMS(hlc string) int64 {
	ms, _ := strconv.ParseInt(hlc[:16], 16, 64)
	return ms
}

func legacyHLC(updatedAt, rev int64) string {
	updatedAt = max(0, updatedAt)
	logical := updatedAt%1000*64 + min(max(0, rev), 63)
	return fmt.Sprintf("%016x-%04x-legacy", updatedAt/1000, logical)
}

type syncEntityID struct{ kind, key string }

type syncClock struct {
	hlc                string
	updatedAt, syncRev int64
}

func readSyncClocks(tx *sqlite.Tx, domain string) (map[syncEntityID]syncClock, error) {
	rows, err := tx.Query("SELECT kind,entity_key,hlc,updated_at,sync_rev FROM sync_live_clocks_v2 WHERE domain=?", domain)
	if err != nil {
		return nil, err
	}
	clocks := make(map[syncEntityID]syncClock, len(rows.Values))
	for _, row := range rows.Values {
		clocks[syncEntityID{readText(row[0]), readText(row[1])}] = syncClock{readText(row[2]), row[3].(int64), row[4].(int64)}
	}
	return clocks, nil
}

func (clock syncClock) resolve(updatedAt, rev int64) string {
	if clock.hlc != "" && clock.updatedAt == updatedAt && clock.syncRev == rev {
		return clock.hlc
	}
	return legacyHLC(updatedAt, rev)
}

func validPlaybackKey(key string) bool {
	// Legacy history can leave a local pathname in watch_progress or favorites.
	return strings.TrimSpace(key) != "" && len(key) <= 16384 && !strings.ContainsAny(key, "/\\\x00")
}

type syncCatalogPlay struct {
	CatalogID string `json:"catalog_id"`
	Path      string `json:"path"`
	Name      string `json:"name"`
	Season    int    `json:"season,omitempty"`
	Episode   int    `json:"episode,omitempty"`
}

type syncCatalogItem struct {
	SourceID string          `json:"source_id"`
	Card     vfs.CatalogCard `json:"card"`
}

// syncCatalogCard mirrors the persisted allowlist in saveCatalogRecord and is
// applied on both sides of sync, including rows from older databases.
func syncCatalogCard(c vfs.CatalogCard) vfs.CatalogCard {
	card := vfs.CatalogCard{ID: c.ID, MediaKind: c.MediaKind, Live: c.Live, Categories: c.Categories, ExternalIDs: catalogWorkIDs(c.ExternalIDs),
		PluginMetadata: vfs.PluginMetadata{Title: c.Title, OriginalTitle: c.OriginalTitle, Year: c.Year,
			Rating: c.Rating, Genres: c.Genres, Countries: c.Countries, RuntimeSec: c.RuntimeSec}}
	if safeSyncURL(c.ArtworkURL) {
		card.ArtworkURL = c.ArtworkURL
	}
	return card
}

func safeSyncURL(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && (u.Scheme == "http" || u.Scheme == "https") && publicEndpoint(raw)
}

func catalogSyncIdentity(id string, item syncCatalogItem) bool {
	return publicSourceID.MatchString(item.SourceID) && vfs.ValidCatalogID(item.Card.ID) &&
		item.Card.Title != "" && CatalogItemID(item.SourceID, item.Card.ID) == id
}

// addSyncV2Tombstones merges deletes with the exported live revisions.
func addSyncV2Tombstones(tx *sqlite.Tx, domain string, entries map[syncEntityID]OutboxEntry) error {
	rows, err := tx.Query(`SELECT kind,entity_key,hlc FROM sync_tombstones_v2 WHERE domain=?`, domain)
	if err != nil {
		return err
	}
	for _, row := range rows.Values {
		kind, key, hlc := readText(row[0]), readText(row[1]), readText(row[2])
		if domain == SyncDomainPlayback && (!validPlaybackKey(key) || !isPlaybackKind(kind)) ||
			domain == SyncDomainLibrary && (kind != SyncKindSource || !publicSourceID.MatchString(key)) {
			continue
		}
		id := syncEntityID{kind, key}
		if hlc >= entries[id].HLC {
			entries[id] = OutboxEntry{Domain: domain, Kind: kind, EntityKey: key, HLC: hlc, Deleted: true}
		}
	}
	return nil
}

func isPlaybackKind(kind string) bool {
	switch kind {
	case SyncKindWatch, SyncKindFavorite, SyncKindCatalog, SyncKindCatalogPlay:
		return true
	default:
		return false
	}
}

func sortedSyncEntries(entries map[syncEntityID]OutboxEntry, kinds ...string) []OutboxEntry {
	result := make([]OutboxEntry, 0, len(entries))
	for _, kind := range kinds {
		start := len(result)
		for _, entry := range entries {
			if entry.Kind == kind {
				result = append(result, entry)
			}
		}
		slices.SortFunc(result[start:], func(a, b OutboxEntry) int { return strings.Compare(a.EntityKey, b.EntityKey) })
	}
	return result
}

// ExportPlayback returns a consistent snapshot, with catalog items before the
// play records that refer to them and with portable playback keys only.
func (d *DB) ExportPlayback(ctx context.Context) ([]OutboxEntry, error) {
	entries := make(map[syncEntityID]OutboxEntry)
	err := d.db.writer.TransactionFunc(ctx, func(tx *sqlite.Tx) error {
		clocks, err := readSyncClocks(tx, SyncDomainPlayback)
		if err != nil {
			return err
		}
		add := func(kind, key string, updatedAt, rev int64, value any) error {
			id := syncEntityID{kind, key}
			var payload []byte
			if value != nil {
				var err error
				payload, err = json.Marshal(value)
				if err != nil {
					return err
				}
			}
			clock := clocks[id]
			hlc := clock.resolve(updatedAt, rev)
			if legacySyncKind(kind) == "" && clock.hlc != "" {
				hlc = clock.hlc
			}
			entries[id] = OutboxEntry{Domain: SyncDomainPlayback, Kind: kind, EntityKey: key, HLC: hlc, Payload: payload}
			return nil
		}
		watch, err := txList(tx, progress, "")
		if err != nil {
			return err
		}
		for _, row := range watch {
			if validPlaybackKey(row.MediaKey) {
				record := watchRecord(row)
				if err := add(SyncKindWatch, row.MediaKey, record.UpdatedAt, record.SyncRev, record.Watch); err != nil {
					return err
				}
			}
		}
		favorites, err := tx.Query("SELECT media_key,updated_at,sync_rev FROM favorites")
		if err != nil {
			return err
		}
		for _, row := range favorites.Values {
			if key := readText(row[0]); validPlaybackKey(key) {
				if err := add(SyncKindFavorite, key, row[1].(int64), row[2].(int64), nil); err != nil {
					return err
				}
			}
		}
		cards, err := tx.Query("SELECT id,source_id,card_json FROM catalog_items")
		if err != nil {
			return err
		}
		catalogSources := make(map[string]string, len(cards.Values))
		for _, row := range cards.Values {
			id := readText(row[0])
			card := syncCatalogItem{SourceID: readText(row[1])}
			if json.Unmarshal([]byte(readText(row[2])), &card.Card) != nil || !catalogSyncIdentity(id, card) {
				continue
			}
			card.Card = syncCatalogCard(card.Card)
			if err := add(SyncKindCatalog, id, 0, 0, card); err != nil {
				return err
			}
			catalogSources[id] = card.SourceID
		}
		plays, err := tx.Query("SELECT file_id,catalog_id,path,name,season,episode FROM catalog_plays")
		if err != nil {
			return err
		}
		for _, row := range plays.Values {
			key, catalogID, path := readText(row[0]), readText(row[1]), readText(row[2])
			if sourceID := catalogSources[catalogID]; sourceID != "" && vfs.ValidCatalogPath(path) && MediaFileID(sourceID, path) == key {
				value := syncCatalogPlay{catalogID, path, readText(row[3]), int(row[4].(int64)), int(row[5].(int64))}
				if err := add(SyncKindCatalogPlay, key, 0, 0, value); err != nil {
					return err
				}
			}
		}
		return addSyncV2Tombstones(tx, SyncDomainPlayback, entries)
	})
	if err != nil {
		return nil, err
	}
	return sortedSyncEntries(entries, SyncKindCatalog, SyncKindCatalogPlay, SyncKindWatch, SyncKindFavorite), nil
}

func legacySyncKind(kind string) string {
	switch kind {
	case SyncKindWatch:
		return SyncWatch
	case SyncKindFavorite:
		return SyncFavorite
	case SyncKindSource:
		return SyncSource
	default:
		return ""
	}
}

func readSyncRevision(tx *sqlite.Tx, entry OutboxEntry) (string, bool, SyncRecord, error) {
	legacy := SyncRecord{UpdatedAt: -1}
	var hlc string
	if kind := legacySyncKind(entry.Kind); kind != "" {
		var err error
		legacy, err = currentRecord(tx, SyncRecord{Kind: kind, Key: entry.EntityKey})
		if err != nil {
			return "", false, legacy, err
		}
	}
	query := `SELECT hlc,updated_at,sync_rev FROM sync_live_clocks_v2 WHERE domain=? AND kind=? AND entity_key=?`
	rows, err := tx.Query(query, entry.Domain, entry.Kind, entry.EntityKey)
	if err != nil {
		return "", false, legacy, err
	}
	if legacy.UpdatedAt >= 0 {
		hlc = legacyHLC(legacy.UpdatedAt, legacy.SyncRev)
	}
	if len(rows.Values) != 0 {
		row := rows.Values[0]
		if legacySyncKind(entry.Kind) == "" || !legacy.Deleted && row[1].(int64) == legacy.UpdatedAt && row[2].(int64) == legacy.SyncRev {
			hlc = readText(row[0])
		}
	}
	rows, err = tx.Query(`SELECT hlc FROM sync_tombstones_v2 WHERE domain=? AND kind=? AND entity_key=?`, entry.Domain, entry.Kind, entry.EntityKey)
	if err != nil {
		return "", false, legacy, err
	}
	if len(rows.Values) != 0 {
		tombstone := readText(rows.Values[0][0])
		// A v2 delete also has a v1 representation for existing callers.
		// Its synthesized clock does not supersede the exact deletion clock.
		if legacy.Deleted || tombstone >= hlc {
			return tombstone, true, legacy, nil
		}
	}
	return hlc, legacy.Deleted, legacy, nil
}

func writeSyncRevision(tx *sqlite.Tx, entry OutboxEntry, legacy SyncRecord) error {
	if entry.Deleted {
		if _, err := tx.Execute(`DELETE FROM sync_live_clocks_v2 WHERE domain=? AND kind=? AND entity_key=?`,
			entry.Domain, entry.Kind, entry.EntityKey); err != nil {
			return err
		}
		_, err := tx.Execute(upsertTombstoneV2, entry.Domain, entry.Kind, entry.EntityKey, entry.HLC, time.Now().UnixMilli())
		return err
	}
	if _, err := tx.Execute(`DELETE FROM sync_tombstones_v2 WHERE domain=? AND kind=? AND entity_key=?`,
		entry.Domain, entry.Kind, entry.EntityKey); err != nil {
		return err
	}
	_, err := tx.Execute(`INSERT INTO sync_live_clocks_v2 VALUES(?,?,?,?,?,?)
		ON CONFLICT(domain,kind,entity_key) DO UPDATE SET hlc=excluded.hlc,updated_at=excluded.updated_at,sync_rev=excluded.sync_rev`,
		entry.Domain, entry.Kind, entry.EntityKey, entry.HLC, legacy.UpdatedAt, legacy.SyncRev)
	return err
}

func validDomainEntry(entry OutboxEntry) bool {
	return syncV2HLC.MatchString(entry.HLC) && syncPhysicalMS(entry.HLC) <= math.MaxInt64/1000 &&
		(!entry.Deleted || len(entry.Payload) == 0)
}

func winsRevision(entry OutboxEntry, previous string, wasDeleted bool) bool {
	return entry.HLC > previous || entry.HLC == previous && entry.Deleted && !wasDeleted
}

func protectsWatch(older, newer *SyncWatchValue, deltaMS int64) bool {
	// A position past the first 30 seconds is clearly beyond a sub-15-second
	// start, while a completed watch is meaningful at any saved position.
	return older != nil && newer != nil && deltaMS <= 60_000 && !newer.Watched &&
		newer.PositionSec < 15 && (older.Watched || older.PositionSec >= 30)
}

// ApplyPlaybackWatch merges a live watch revision using the playback guard.
func (d *DB) ApplyPlaybackWatch(ctx context.Context, watch WatchProgress, hlc string) error {
	record := watchRecord(watch)
	payload, err := json.Marshal(record.Watch)
	if err != nil {
		return err
	}
	return d.ApplyPlayback(ctx, []OutboxEntry{{Domain: SyncDomainPlayback, Kind: SyncKindWatch,
		EntityKey: record.Key, HLC: hlc, Payload: payload}})
}

// ApplyPlayback applies one batch atomically. Parent catalog records are
// handled before their plays, regardless of the incoming order.
func (d *DB) ApplyPlayback(ctx context.Context, entries []OutboxEntry) error {
	for _, entry := range entries {
		if entry.Domain != SyncDomainPlayback || !isPlaybackKind(entry.Kind) || !validPlaybackKey(entry.EntityKey) || !validDomainEntry(entry) {
			return fmt.Errorf("invalid playback sync entry: %w", fs.ErrInvalid)
		}
	}
	return d.db.TransactionFuncTablesDynamic(ctx, func(tx *sqlite.Tx) (CatalogMask, error) {
		var mask CatalogMask
		for _, kind := range []string{SyncKindCatalog, SyncKindCatalogPlay, SyncKindWatch, SyncKindFavorite} {
			for _, entry := range entries {
				if entry.Kind != kind {
					continue
				}
				changed, err := applyPlaybackEntry(tx, entry)
				if err != nil {
					return 0, fmt.Errorf("apply %s %q: %w", entry.Kind, entry.EntityKey, err)
				}
				mask |= changed
			}
		}
		return mask, nil
	})
}

func applyPlaybackEntry(tx *sqlite.Tx, entry OutboxEntry) (CatalogMask, error) {
	previous, wasDeleted, old, err := readSyncRevision(tx, entry)
	if err != nil {
		return 0, err
	}
	record := SyncRecord{Kind: legacySyncKind(entry.Kind), Key: entry.EntityKey, Deleted: entry.Deleted,
		UpdatedAt: syncPhysicalMS(entry.HLC) * 1000}
	if entry.Kind == SyncKindWatch && !entry.Deleted {
		if err := json.Unmarshal(entry.Payload, &record.Watch); err != nil {
			return 0, err
		}
		if _, err := record.canonical(); err != nil {
			return 0, err
		}
	}

	wins := winsRevision(entry, previous, wasDeleted)
	if record.Watch != nil && !wasDeleted && old.Watch != nil {
		delta := syncPhysicalMS(entry.HLC) - syncPhysicalMS(previous)
		switch {
		case wins && protectsWatch(old.Watch, record.Watch, delta):
			return 0, nil
		case entry.HLC < previous && protectsWatch(record.Watch, old.Watch, -delta):
			wins = true
		}
	}
	if !wins {
		return 0, nil
	}

	var mask CatalogMask
	switch entry.Kind {
	case SyncKindWatch, SyncKindFavorite:
		mask = CatalogProgress
		if entry.Kind == SyncKindFavorite {
			mask = CatalogFavorites
		}
		if err := nextSyncStamp(tx, &record); err != nil {
			return 0, err
		}
		if record.Deleted {
			err = applyDeletion(tx, record)
		} else {
			err = applyLiveSync(tx, record)
		}
	case SyncKindCatalog:
		mask = CatalogFavorites | CatalogProgress
		err = applySyncCatalogItem(tx, entry)
	case SyncKindCatalogPlay:
		mask = CatalogProgress
		err = applySyncCatalogPlay(tx, entry)
		if errors.Is(err, errDeletedCatalogParent) {
			return 0, nil
		}
	}
	if err != nil {
		return 0, err
	}
	if record.Kind == "" {
		record.UpdatedAt = syncPhysicalMS(entry.HLC)
	}
	return mask, writeSyncRevision(tx, entry, record)
}

func applySyncCatalogItem(tx *sqlite.Tx, entry OutboxEntry) error {
	if entry.Deleted {
		_, err := tx.Execute("DELETE FROM catalog_items WHERE id=?", entry.EntityKey)
		return err
	}
	var item syncCatalogItem
	if err := json.Unmarshal(entry.Payload, &item); err != nil {
		return err
	}
	if !catalogSyncIdentity(entry.EntityKey, item) {
		return fs.ErrInvalid
	}
	if _, err := saveCatalogRecord(tx, CatalogRecord{item.SourceID, syncCatalogCard(item.Card)}); err != nil {
		return err
	}
	return nil
}

var errDeletedCatalogParent = errors.New("catalog parent was deleted")

func applySyncCatalogPlay(tx *sqlite.Tx, entry OutboxEntry) error {
	if entry.Deleted {
		_, err := tx.Execute("DELETE FROM catalog_plays WHERE file_id=?", entry.EntityKey)
		return err
	}
	var play syncCatalogPlay
	if err := json.Unmarshal(entry.Payload, &play); err != nil {
		return err
	}
	rows, err := tx.Query("SELECT source_id FROM catalog_items WHERE id=?", play.CatalogID)
	if err != nil {
		return err
	}
	if len(rows.Values) == 0 {
		// A play cannot resurrect a deleted parent.
		tomb, err := tx.Query(`SELECT 1 FROM sync_tombstones_v2 WHERE domain=? AND kind=? AND entity_key=?`,
			SyncDomainPlayback, SyncKindCatalog, play.CatalogID)
		if err != nil {
			return err
		}
		if len(tomb.Values) != 0 {
			return errDeletedCatalogParent
		}
		return fmt.Errorf("catalog item %q: %w", play.CatalogID, fs.ErrNotExist)
	}
	if !vfs.ValidCatalogPath(play.Path) || entry.EntityKey != MediaFileID(readText(rows.Values[0][0]), play.Path) {
		return fs.ErrInvalid
	}
	_, err = tx.Execute(`INSERT INTO catalog_plays VALUES(?,?,?,?,?,?) ON CONFLICT(file_id) DO UPDATE SET
		catalog_id=excluded.catalog_id,path=excluded.path,name=excluded.name,season=excluded.season,episode=excluded.episode`,
		entry.EntityKey, play.CatalogID, play.Path, play.Name, play.Season, play.Episode)
	return err
}

// IsIndexSyncableSourceKind identifies sources whose indexes are built by BeePlayer.
func IsIndexSyncableSourceKind(kind string) bool {
	switch kind {
	case "smb", "webdav", "s3", "r2", "ftp", "sftp", "nfs", "http", "https", "plugin":
		return true
	default:
		return vfs.SourceKind(kind).IsWebDAVDrive() || vfs.SourceKind(kind).IsNASShare() || strings.HasPrefix(kind, "plugin:") && len(kind) > len("plugin:")
	}
}

// IsConfigSyncableSourceKind identifies connection configurations that can
// cross devices, including server and plugin sources with their own catalogs.
func IsConfigSyncableSourceKind(kind string) bool {
	return kind == "catalog" || vfs.SourceKind(kind).IsMediaServer() || IsIndexSyncableSourceKind(kind)
}

func publicLibrarySourceConfig(raw, kind string) map[string]json.RawMessage {
	allowed := make(map[string]json.RawMessage)
	var config map[string]json.RawMessage
	if json.Unmarshal([]byte(raw), &config) != nil {
		return allowed
	}
	if vfs.SourceKind(kind).IsWebDAVDrive() || vfs.SourceKind(kind).IsNASShare() {
		// Folder names are plain paths. Stripping URL punctuation from one could
		// silently turn a scoped scan into a scan of the whole account.
		var folder string
		if json.Unmarshal(config["root"], &folder) == nil && !strings.Contains(folder, "://") {
			if _, err := vfs.CleanPath(folder); err == nil {
				allowed["root"] = config["root"]
			}
		}
		if b := string(config["browseOnly"]); b == "true" || b == "false" {
			allowed["browseOnly"] = config["browseOnly"]
		}
		keys := []string{"url", "pluginId"}
		if vfs.SourceKind(kind).IsNASShare() {
			keys = []string{"host", "port", "pluginId"}
			var share string
			if json.Unmarshal(config["share"], &share) == nil && vfs.ValidNASShare(share) {
				allowed["share"] = config["share"]
			}
		}
		for _, key := range keys {
			var value string
			if json.Unmarshal(config[key], &value) == nil && publicEndpoint(value) {
				allowed[key] = config[key]
			}
		}
		return allowed
	}
	for _, field := range []string{"bucket", "region", "prefix", "share", "root", "publicBaseURL",
		"public_base_url", "libraryId", "library_id", "providerId", "provider_id", "port",
		"host", "endpoint", "url", "pluginId", "providerKey"} {
		var value string
		if json.Unmarshal(config[field], &value) == nil && publicEndpoint(value) {
			allowed[field] = config[field]
		}
	}
	for _, field := range []string{"forcePathStyle", "force_path_style", "guest", "useTLS"} {
		if value := string(config[field]); value == "true" || value == "false" {
			allowed[field] = config[field]
		}
	}
	if kind == "plugin" || kind == "catalog" || strings.HasPrefix(kind, "plugin:") {
		// Plugins can assign arbitrary keys to credentials. Only known, public
		// source options can be applied without a plugin schema.
		var fields map[string]string
		if json.Unmarshal(config["pluginFields"], &fields) == nil {
			public := make(map[string]string)
			for _, key := range []string{"mode", "name", "summary", "folder", "root", "url", "host", "endpoint", "region", "language", "libraryId"} {
				if value, ok := fields[key]; ok && publicEndpoint(value) &&
					(!strings.Contains(value, "://") || safeSyncURL(value)) &&
					!strings.HasPrefix(value, "/") && !strings.Contains(value, "\\") {
					public[key] = value
				}
			}
			if len(public) > 0 {
				allowed["pluginFields"], _ = json.Marshal(public)
			}
		}
	}
	return allowed
}

// ExportLibrarySources exports public configuration independently of the index.
func (d *DB) ExportLibrarySources(ctx context.Context) ([]OutboxEntry, error) {
	entries := make(map[syncEntityID]OutboxEntry)
	err := d.db.writer.TransactionFunc(ctx, func(tx *sqlite.Tx) error {
		clocks, err := readSyncClocks(tx, SyncDomainLibrary)
		if err != nil {
			return err
		}
		rows, err := tx.Query("SELECT " + strings.Join(sources.columns, ",") + ",sync_rev FROM sources")
		if err != nil {
			return err
		}
		for _, row := range rows.Values {
			source := sources.decode(row)
			rev := row[len(sources.columns)].(int64)
			if !IsConfigSyncableSourceKind(source.Kind) || !publicSourceID.MatchString(source.ID) || !publicEndpoint(source.Endpoint) {
				continue
			}
			if source.UpdatedAt.IsZero() && rev == 0 {
				continue // The checkpoint placeholder is waiting for configuration.
			}
			config, err := json.Marshal(publicLibrarySourceConfig(source.ConfigJSON, source.Kind))
			if err != nil {
				return err
			}
			value := SyncSourceValue{Kind: source.Kind, Name: source.Name, Endpoint: source.Endpoint, Config: config, ScanEnabled: source.ScanEnabled}
			payload, err := json.Marshal(value)
			if err != nil {
				return err
			}
			id := syncEntityID{SyncKindSource, source.ID}
			entries[id] = OutboxEntry{Domain: SyncDomainLibrary, Kind: id.kind, EntityKey: id.key, Payload: payload,
				HLC: clocks[id].resolve(timeValue(source.UpdatedAt), rev)}
		}
		return addSyncV2Tombstones(tx, SyncDomainLibrary, entries)
	})
	if err != nil {
		return nil, err
	}
	return sortedSyncEntries(entries, SyncKindSource), nil
}

// ApplyLibrarySource merges one network source revision and preserves this
// device's credential reference and local-only configuration.
func (d *DB) ApplyLibrarySource(ctx context.Context, entry OutboxEntry) error {
	if entry.Domain != SyncDomainLibrary || entry.Kind != SyncKindSource ||
		!publicSourceID.MatchString(entry.EntityKey) || !validDomainEntry(entry) {
		return fmt.Errorf("invalid source sync entry: %w", fs.ErrInvalid)
	}
	var incoming SyncSourceValue
	if !entry.Deleted {
		if err := json.Unmarshal(entry.Payload, &incoming); err != nil {
			return err
		}
		if !IsConfigSyncableSourceKind(incoming.Kind) || !publicEndpoint(incoming.Endpoint) {
			return fmt.Errorf("invalid sync source kind or endpoint: %w", fs.ErrInvalid)
		}
	}
	return d.db.TransactionFuncTablesDynamic(ctx, func(tx *sqlite.Tx) (CatalogMask, error) {
		local, err := txGet(tx, sources, "WHERE id=?", entry.EntityKey)
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return 0, err
		}
		if local.ID != "" && (!IsConfigSyncableSourceKind(local.Kind) || !entry.Deleted && local.Kind != incoming.Kind) {
			return 0, fmt.Errorf("source %q conflicts with existing kind %q: %w", local.ID, local.Kind, fs.ErrInvalid)
		}
		previous, wasDeleted, _, err := readSyncRevision(tx, entry)
		if err != nil || !winsRevision(entry, previous, wasDeleted) {
			return 0, err
		}
		record := SyncRecord{Kind: SyncSource, Key: entry.EntityKey, Deleted: entry.Deleted,
			UpdatedAt: syncPhysicalMS(entry.HLC) * 1000}
		if err := nextSyncStamp(tx, &record); err != nil {
			return 0, err
		}
		if entry.Deleted {
			if err := applyDeletion(tx, record); err != nil {
				return 0, err
			}
			return CatalogAll, writeSyncRevision(tx, entry, record)
		}
		config, err := mergePublicLibrarySourceConfig(local, incoming)
		if err != nil {
			return 0, err
		}
		value := Source{ID: entry.EntityKey, Kind: incoming.Kind, Name: incoming.Name, Endpoint: incoming.Endpoint,
			ConfigJSON: config, SecretRef: local.SecretRef, ScanEnabled: incoming.ScanEnabled, UpdatedAt: readTime(record.UpdatedAt)}
		if vfs.SourceKind(value.Kind).LocalCredentialsOnly() {
			var cfg vfs.SourceConfig
			if config != "" {
				if err := json.Unmarshal([]byte(config), &cfg); err != nil {
					return 0, err
				}
			}
			if vfs.SourceKind(value.Kind).IsNASShare() {
				var prev vfs.SourceConfig
				_ = json.Unmarshal([]byte(local.ConfigJSON), &prev)
				if cfg.Host != incoming.Endpoint || cfg.Share == "" {
					return 0, fs.ErrInvalid
				}
				if cfg.Port != prev.Port {
					value.SecretRef = ""
				}
			} else if cfg.URL != "" && cfg.URL != incoming.Endpoint {
				return 0, fs.ErrInvalid
			}
			// An account credential belongs to its original destination.
			if value.Endpoint != local.Endpoint {
				value.SecretRef = ""
			}
			if cfg.BrowseOnly {
				value.ScanEnabled = false
			}
		}
		if _, err := tx.Execute(sources.upsert(), sources.values(value)...); err != nil {
			return 0, err
		}
		if _, err := tx.Execute("UPDATE sources SET sync_rev=? WHERE id=?", record.SyncRev, value.ID); err != nil {
			return 0, err
		}
		if err := clearTombstone(tx, SyncSource, value.ID); err != nil {
			return 0, err
		}
		return CatalogSources, writeSyncRevision(tx, entry, record)
	})
}

func mergePublicLibrarySourceConfig(local Source, incoming SyncSourceValue) (string, error) {
	var config map[string]json.RawMessage
	_ = json.Unmarshal([]byte(local.ConfigJSON), &config)
	if config == nil {
		config = make(map[string]json.RawMessage)
	}
	oldPublic := publicLibrarySourceConfig(local.ConfigJSON, local.Kind)
	newPublic := publicLibrarySourceConfig(string(incoming.Config), incoming.Kind)

	// Preserve unsynced plugin fields even when the public subset changes.
	var fields, oldFields, newFields map[string]string
	_ = json.Unmarshal(config["pluginFields"], &fields)
	_ = json.Unmarshal(oldPublic["pluginFields"], &oldFields)
	_ = json.Unmarshal(newPublic["pluginFields"], &newFields)
	if len(oldFields)+len(newFields) > 0 {
		if fields == nil {
			fields = make(map[string]string)
		}
		for key := range oldFields {
			delete(fields, key)
		}
		for key, value := range newFields {
			fields[key] = value
		}
		if len(fields) > 0 {
			config["pluginFields"], _ = json.Marshal(fields)
		} else {
			delete(config, "pluginFields")
		}
	}
	delete(oldPublic, "pluginFields")
	delete(newPublic, "pluginFields")
	for key := range oldPublic {
		delete(config, key)
	}
	for key, value := range newPublic {
		config[key] = value
	}
	if len(config) == 0 {
		return "", nil
	}
	data, err := json.Marshal(config)
	return string(data), err
}

// LibrarySourceIndex is a source-scoped checkpoint. It carries the kind so
// a receiver can stage an index before receiving the connection configuration.
type LibrarySourceIndex struct {
	SourceID   string                `json:"source_id"`
	SourceKind string                `json:"source_kind"`
	Items      []LibraryIndexItem    `json:"media_items"`
	Episodes   []LibraryIndexEpisode `json:"episodes"`
	Files      []LibraryIndexFile    `json:"media_files"`
}

type LibraryIndexItem struct {
	ID                string  `json:"id"`
	Kind              string  `json:"kind"`
	Title             string  `json:"title"`
	OriginalTitle     string  `json:"original_title,omitempty"`
	SortTitle         string  `json:"sort_title,omitempty"`
	Year              int     `json:"year,omitempty"`
	Overview          string  `json:"overview,omitempty"`
	Rating            float64 `json:"rating,omitempty"`
	PosterKey         string  `json:"poster_key,omitempty"`
	PosterFallbackURL string  `json:"poster_fallback_url,omitempty"`
	BackdropKey       string  `json:"backdrop_key,omitempty"`
	ExternalIDsJSON   string  `json:"external_ids_json,omitempty"`
	MetadataJSON      string  `json:"metadata_json,omitempty"`
	Creator           string  `json:"creator,omitempty"`
	Platform          string  `json:"platform,omitempty"`
	SourceURL         string  `json:"source_url,omitempty"`
	ScrapeLocked      bool    `json:"scrape_locked,omitempty"`
	LocalTitle        bool    `json:"local_title,omitempty"`
	AddedAt           int64   `json:"added_at,omitempty"`   // Unix microseconds
	UpdatedAt         int64   `json:"updated_at,omitempty"` // Unix microseconds
}

type LibraryIndexEpisode struct {
	ID         string  `json:"id"`
	SeriesID   string  `json:"series_id"`
	SeasonNum  int     `json:"season_num"`
	EpisodeNum int     `json:"episode_num"`
	Title      string  `json:"title,omitempty"`
	Overview   string  `json:"overview,omitempty"`
	StillKey   string  `json:"still_key,omitempty"`
	RuntimeSec float64 `json:"runtime_sec,omitempty"`
	AirDate    string  `json:"air_date,omitempty"`
}

type LibraryIndexFile struct {
	ID               string  `json:"id"`
	ItemID           string  `json:"item_id,omitempty"`
	EpisodeID        string  `json:"episode_id,omitempty"`
	Path             string  `json:"path"`
	DisplayName      string  `json:"display_name,omitempty"`
	Size             int64   `json:"size,omitempty"`
	MTimeNS          int64   `json:"mtime_ns,omitempty"`
	ETag             string  `json:"etag,omitempty"`
	DurationSec      float64 `json:"duration_sec,omitempty"`
	CodecSummaryJSON string  `json:"codec_summary_json,omitempty"`
}

func portableArtworkURL(raw string) string {
	if safeSyncURL(raw) {
		return raw
	}
	return ""
}

// Source indexes also carry the scanner's sidecar and frame references.
// Preserve those relative references and their version, but never a signed URL.
func portableIndexArtwork(key string) string {
	if key == "" || publicSourceID.MatchString(key) {
		return key
	}
	scheme, path, _ := strings.Cut(key, ":")
	if scheme != "vfs" && scheme != "embedded" && scheme != "frame" {
		return portableArtworkURL(key)
	}
	path, version, _ := strings.Cut(path, "?")
	source, name, _ := strings.Cut(path, "/")
	unescaped, err := url.PathUnescape(name)
	if err != nil || source == "" || unescaped == "" || strings.ContainsAny(unescaped, "?#") || strings.Contains(unescaped, "://") {
		return ""
	}
	if clean, err := vfs.CleanPath(unescaped); err != nil || clean != unescaped {
		return ""
	}
	if version != "" && (!strings.HasPrefix(version, "v=") || !publicSourceID.MatchString(version[2:])) {
		return ""
	}
	return key
}

func portableIndexMetadata(raw string) string {
	if raw == "" {
		return ""
	}
	source := DecodeMediaMetadata(raw)
	m := portableWorkMetadata(source)
	m.ScrapeDisabled, m.CatalogID = source.ScrapeDisabled, source.CatalogID
	m.LocalLogoKey = portableIndexArtwork(source.LocalLogoKey)
	m.PluginLibrary, m.PluginTitle, m.PluginYear = source.PluginLibrary, source.PluginTitle, source.PluginYear
	return EncodeMediaMetadata(m)
}

// ExportLibraryIndexCheckpoint projects only the files of the requested source
// and the episodes and items reachable from those files.
func (d *DB) ExportLibraryIndexCheckpoint(ctx context.Context, sourceID string) (LibrarySourceIndex, error) {
	var index LibrarySourceIndex
	err := d.db.writer.TransactionFunc(ctx, func(tx *sqlite.Tx) error {
		source, err := txGet(tx, sources, "WHERE id=?", sourceID)
		if err != nil {
			return err
		}
		if !IsIndexSyncableSourceKind(source.Kind) {
			return fmt.Errorf("source %q (%s) does not support index sync: %w", sourceID, source.Kind, fs.ErrInvalid)
		}
		index.SourceID, index.SourceKind = source.ID, source.Kind
		fileRows, err := txList(tx, files, "WHERE source_id=? AND is_local_copy=0 AND origin_file_id IS NULL ORDER BY id", sourceID)
		if err != nil {
			return err
		}
		for _, f := range fileRows {
			index.Files = append(index.Files, LibraryIndexFile{
				ID: f.ID, ItemID: f.ItemID, EpisodeID: f.EpisodeID, Path: f.Path, DisplayName: f.DisplayName,
				Size: f.Size, MTimeNS: mtimeValue(f.ModTime), ETag: f.ETag, DurationSec: f.DurationSec, CodecSummaryJSON: f.CodecSummaryJSON,
			})
		}
		episodeRows, err := txList(tx, episodes, `WHERE id IN (
			SELECT episode_id FROM media_files WHERE source_id=? AND is_local_copy=0 AND origin_file_id IS NULL
		) ORDER BY id`, sourceID)
		if err != nil {
			return err
		}
		for _, e := range episodeRows {
			e.StillKey = portableIndexArtwork(e.StillKey)
			index.Episodes = append(index.Episodes, LibraryIndexEpisode(e))
		}
		itemRows, err := txList(tx, items, `WHERE id IN (
			SELECT item_id FROM media_files WHERE source_id=? AND is_local_copy=0 AND origin_file_id IS NULL
			UNION
			SELECT e.series_id FROM media_files f JOIN episodes e ON e.id=f.episode_id
			WHERE f.source_id=? AND f.is_local_copy=0 AND f.origin_file_id IS NULL
		) ORDER BY id`, sourceID, sourceID)
		if err != nil {
			return err
		}
		for _, i := range itemRows {
			index.Items = append(index.Items, LibraryIndexItem{
				ID: i.ID, Kind: i.Kind, Title: i.Title, OriginalTitle: i.OriginalTitle, SortTitle: i.SortTitle,
				Year: i.Year, Overview: i.Overview, Rating: i.Rating, PosterKey: portableIndexArtwork(i.PosterKey),
				PosterFallbackURL: portableArtworkURL(i.PosterFallbackURL), BackdropKey: portableIndexArtwork(i.BackdropKey),
				ExternalIDsJSON: i.ExternalIDsJSON, MetadataJSON: portableIndexMetadata(i.MetadataJSON), Creator: i.Creator, Platform: i.Platform,
				SourceURL: portableArtworkURL(i.SourceURL), ScrapeLocked: i.ScrapeLocked, LocalTitle: i.LocalTitle,
				AddedAt: timeValue(i.AddedAt), UpdatedAt: timeValue(i.UpdatedAt),
			})
		}
		return nil
	})
	if err != nil {
		return LibrarySourceIndex{}, err
	}
	return index, nil
}

type indexBatch[T any] struct {
	table         *table[T]
	entries       []T
	conflictGuard string
}

func (b indexBatch[T]) write(tx *sqlite.Tx, requireAll bool) error {
	_, conflict, _ := strings.Cut(b.table.upsert(), " ON CONFLICT")
	// Keep well below SQLite's parameter limit even for a fully populated item.
	for chunk := range slices.Chunk(b.entries, 32) {
		args := make([]any, 0, len(chunk)*len(b.table.columns))
		for _, row := range chunk {
			args = append(args, b.table.values(row)...)
		}
		result, err := tx.Execute(b.table.insertMany(len(chunk))+" ON CONFLICT"+conflict+b.conflictGuard, args...)
		if err != nil {
			return err
		}
		if requireAll && result.Changes != int64(len(chunk)) {
			return fmt.Errorf("conflicting checkpoint identity in %s: %w", b.table.name, fs.ErrInvalid)
		}
	}
	return nil
}

// ImportLibraryIndexCheckpoint merges one source's checkpoint atomically and
// refreshes the affected FTS rows once per item.
func (d *DB) ImportLibraryIndexCheckpoint(ctx context.Context, index LibrarySourceIndex) error {
	if !publicSourceID.MatchString(index.SourceID) || index.SourceKind != "" && !IsIndexSyncableSourceKind(index.SourceKind) {
		return fmt.Errorf("source %q (%s) does not support index sync: %w", index.SourceID, index.SourceKind, fs.ErrInvalid)
	}
	importItems := make([]MediaItem, 0, len(index.Items))
	itemIDs := make(map[string]bool, len(index.Items))
	for _, i := range index.Items {
		if i.ID == "" || itemIDs[i.ID] {
			return fmt.Errorf("invalid checkpoint item %q: %w", i.ID, fs.ErrInvalid)
		}
		itemIDs[i.ID] = true
		importItems = append(importItems, MediaItem{
			ID: i.ID, Kind: i.Kind, Title: i.Title, OriginalTitle: i.OriginalTitle, SortTitle: i.SortTitle,
			Year: i.Year, Overview: i.Overview, Rating: i.Rating, PosterKey: portableIndexArtwork(i.PosterKey),
			PosterFallbackURL: portableArtworkURL(i.PosterFallbackURL), BackdropKey: portableIndexArtwork(i.BackdropKey),
			ExternalIDsJSON: i.ExternalIDsJSON, MetadataJSON: portableIndexMetadata(i.MetadataJSON), Creator: i.Creator, Platform: i.Platform,
			SourceURL: portableArtworkURL(i.SourceURL), ScrapeLocked: i.ScrapeLocked, LocalTitle: i.LocalTitle,
			AddedAt: readTime(i.AddedAt), UpdatedAt: readTime(i.UpdatedAt), scrapePending: false,
		})
	}
	importEpisodes := make([]Episode, 0, len(index.Episodes))
	episodeIDs := make(map[string]bool, len(index.Episodes))
	for _, e := range index.Episodes {
		if e.ID == "" || episodeIDs[e.ID] || !itemIDs[e.SeriesID] {
			return fmt.Errorf("invalid checkpoint episode %q: %w", e.ID, fs.ErrInvalid)
		}
		episodeIDs[e.ID] = true
		e.StillKey = portableIndexArtwork(e.StillKey)
		importEpisodes = append(importEpisodes, Episode(e))
	}
	importFiles := make([]MediaFile, 0, len(index.Files))
	fileIDs := make(map[string]bool, len(index.Files))
	for _, f := range index.Files {
		clean, err := vfs.CleanPath(f.Path)
		if f.ID == "" || fileIDs[f.ID] || f.Path == "" || err != nil || clean != f.Path ||
			(f.ItemID != "" && !itemIDs[f.ItemID]) || (f.EpisodeID != "" && !episodeIDs[f.EpisodeID]) {
			return fmt.Errorf("invalid checkpoint file %q: %w", f.ID, fs.ErrInvalid)
		}
		fileIDs[f.ID] = true
		importFiles = append(importFiles, MediaFile{ID: f.ID, ItemID: f.ItemID, EpisodeID: f.EpisodeID, SourceID: index.SourceID,
			Path: f.Path, DisplayName: f.DisplayName, Size: f.Size, ModTime: readMtime(f.MTimeNS), ETag: f.ETag,
			DurationSec: f.DurationSec, CodecSummaryJSON: f.CodecSummaryJSON})
	}
	return d.db.TransactionFuncTables(ctx, CatalogSources|CatalogItems|CatalogEpisodes|CatalogFiles, func(tx *sqlite.Tx) error {
		if err := ensureCheckpointSource(tx, index); err != nil {
			return err
		}
		return importCheckpointRows(tx, index.SourceID, importItems, importEpisodes, importFiles)
	})
}

func ensureCheckpointSource(tx *sqlite.Tx, index LibrarySourceIndex) error {
	source, err := txGet(tx, sources, "WHERE id=?", index.SourceID)
	if errors.Is(err, fs.ErrNotExist) && IsIndexSyncableSourceKind(index.SourceKind) {
		deleted, err := tx.Query(`SELECT 1 FROM sync_tombstones_v2 WHERE domain=? AND kind=? AND entity_key=?
			UNION ALL SELECT 1 FROM sync_tombstones WHERE kind=? AND key=? LIMIT 1`,
			SyncDomainLibrary, SyncKindSource, index.SourceID, SyncSource, index.SourceID)
		if err != nil {
			return err
		}
		if len(deleted.Values) != 0 {
			return fmt.Errorf("source %q was deleted: %w", index.SourceID, fs.ErrNotExist)
		}
		// The placeholder is disabled until normal source configuration arrives.
		_, err = tx.Execute(sources.insert(), sources.values(Source{ID: index.SourceID, Kind: index.SourceKind, Name: index.SourceID})...)
		return err
	}
	if err != nil {
		return err
	}
	if !IsIndexSyncableSourceKind(source.Kind) || index.SourceKind != "" && index.SourceKind != source.Kind {
		return fmt.Errorf("source %q (%s) does not match the index checkpoint: %w", source.ID, source.Kind, fs.ErrInvalid)
	}
	return nil
}

func importCheckpointRows(tx *sqlite.Tx, sourceID string, itemRows []MediaItem, episodeRows []Episode, fileRows []MediaFile) error {
	if err := dropFTSTriggers(tx); err != nil {
		return err
	}
	if _, err := tx.Execute(`CREATE TEMP TABLE _checkpoint_fts_items (id TEXT PRIMARY KEY) WITHOUT ROWID`); err != nil {
		return err
	}
	// Keep the previous owners of files in the refresh set in case a file
	// was reassigned to a different item by the scanner.
	if _, err := tx.Execute(`INSERT OR IGNORE INTO _checkpoint_fts_items
		SELECT f.item_id FROM media_files f WHERE f.source_id=? AND f.item_id IS NOT NULL
		UNION ALL
		SELECT e.series_id FROM media_files f JOIN episodes e ON e.id=f.episode_id WHERE f.source_id=?`,
		sourceID, sourceID); err != nil {
		return err
	}
	for chunk := range slices.Chunk(itemRows, 200) {
		args := make([]any, 0, len(chunk))
		for _, row := range chunk {
			args = append(args, row.ID)
		}
		bindings := strings.Repeat("?,", len(chunk)-1) + "?"
		if err := preserveIndexedTranslationsTx(tx, bindings, args...); err != nil {
			return err
		}
		// Clear pending even for existing locked items whose metadata is kept.
		if _, err := tx.Execute("UPDATE media_items SET scrape_pending=0 WHERE scrape_pending<>0 AND id IN ("+bindings+")", args...); err != nil {
			return err
		}
		values := strings.Repeat("(?),", len(chunk)-1) + "(?)"
		if _, err := tx.Execute("INSERT OR IGNORE INTO _checkpoint_fts_items VALUES "+values, args...); err != nil {
			return err
		}
	}
	itemBatch := indexBatch[MediaItem]{items, itemRows, " WHERE media_items.scrape_locked=0 OR excluded.scrape_locked=1"}
	if err := itemBatch.write(tx, false); err != nil {
		return err
	}
	episodeBatch := indexBatch[Episode]{episodes, episodeRows,
		" WHERE episodes.series_id=excluded.series_id AND episodes.season_num=excluded.season_num AND episodes.episode_num=excluded.episode_num"}
	if err := episodeBatch.write(tx, true); err != nil {
		return err
	}
	fileBatch := indexBatch[MediaFile]{files, fileRows, " WHERE media_files.source_id=excluded.source_id AND media_files.is_local_copy=0 AND media_files.origin_file_id IS NULL"}
	if err := fileBatch.write(tx, true); err != nil {
		return err
	}
	for _, query := range []string{
		`DELETE FROM media_fts WHERE rowid IN (SELECT i.rowid FROM media_items i JOIN _checkpoint_fts_items c ON c.id=i.id)`,
		`INSERT INTO media_fts(rowid,item_id,title,original_title,pinyin_full,pinyin_initials,year,file_stem,normalized,grams)
			SELECT * FROM media_fts_rows WHERE item_id IN (SELECT id FROM _checkpoint_fts_items)`,
		`DROP TABLE _checkpoint_fts_items`,
	} {
		if _, err := tx.Execute(query); err != nil {
			return err
		}
	}
	return createFTSTriggers(tx)
}
