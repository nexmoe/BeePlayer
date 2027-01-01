package library

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"math"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/egoist/mygo/plugins/sqlite"
)

const (
	SyncWatch    = "watch_progress"
	SyncFavorite = "favorite"
	SyncSource   = "source"
)

type SyncWatchValue struct {
	PositionSec  float64 `json:"position_sec"`
	DurationSec  float64 `json:"duration_sec"`
	Watched      bool    `json:"watched"`
	LastPlayedAt int64   `json:"last_played_at"`
}

// SyncSourceValue contains only the public fields that may cross devices.
type SyncSourceValue struct {
	Kind        string          `json:"kind"`
	Name        string          `json:"name"`
	Endpoint    string          `json:"endpoint,omitempty"`
	Config      json.RawMessage `json:"config,omitempty"`
	ScanEnabled bool            `json:"scan_enabled"`
}

type SyncRecord struct {
	Kind      string           `json:"kind"`
	Key       string           `json:"key"`
	UpdatedAt int64            `json:"updated_at"` // Unix microseconds
	SyncRev   int64            `json:"sync_rev"`
	Deleted   bool             `json:"deleted,omitempty"`
	Watch     *SyncWatchValue  `json:"watch,omitempty"`
	Source    *SyncSourceValue `json:"source,omitempty"`
}

func compareStamp(a, b SyncRecord) int {
	switch {
	case a.UpdatedAt < b.UpdatedAt:
		return -1
	case a.UpdatedAt > b.UpdatedAt:
		return 1
	case a.SyncRev < b.SyncRev:
		return -1
	case a.SyncRev > b.SyncRev:
		return 1
	default:
		return 0
	}
}

func compareSync(a, b SyncRecord) int {
	if cmp := compareStamp(a, b); cmp != 0 {
		return cmp
	}
	if a.Deleted != b.Deleted {
		if a.Deleted {
			return 1
		}
		return -1
	}
	left, _ := json.Marshal(a)
	right, _ := json.Marshal(b)
	return bytes.Compare(left, right)
}

func syncMediaKey(key string) string {
	return LegacyMediaKey(key)
}

var publicSourceID = regexp.MustCompile(`^[\pL\pN_.:-]{1,160}$`)

func publicEndpoint(endpoint string) bool {
	if strings.ContainsAny(endpoint, "@?#\r\n\x00") {
		return false
	}
	if strings.Contains(endpoint, "://") {
		u, err := url.Parse(endpoint)
		return err == nil && u.User == nil && u.RawQuery == "" && u.Fragment == "" && u.Hostname() != ""
	}
	return true
}

// Only known public protocol options leave the device. Free-form plugin config
// and protocol-specific authorization options stay local.
func publicSourceConfig(raw string) json.RawMessage {
	if validateSourceConfig(raw) != nil {
		return nil
	}
	var config map[string]json.RawMessage
	if json.Unmarshal([]byte(raw), &config) != nil {
		return nil
	}
	out := make(map[string]any)
	for field, value := range config {
		switch field {
		case "bucket", "region", "prefix", "share", "root", "publicBaseURL", "public_base_url", "libraryId", "library_id", "providerId", "provider_id", "port":
			var text string
			if json.Unmarshal(value, &text) == nil && publicEndpoint(text) {
				out[field] = text
			}
		case "forcePathStyle", "force_path_style", "guest", "useTLS":
			var enabled bool
			if json.Unmarshal(value, &enabled) == nil {
				out[field] = enabled
			}
		}
	}
	if len(out) == 0 {
		return nil
	}
	data, _ := json.Marshal(out)
	return data
}

func sourceRecord(v Source, rev int64) (SyncRecord, bool) {
	if !publicSourceID.MatchString(v.ID) || !publicEndpoint(v.Endpoint) {
		return SyncRecord{}, false
	}
	return SyncRecord{Kind: SyncSource, Key: v.ID, UpdatedAt: timeValue(v.UpdatedAt), SyncRev: rev,
		Source: &SyncSourceValue{v.Kind, v.Name, v.Endpoint, publicSourceConfig(v.ConfigJSON), v.ScanEnabled}}, true
}

func watchRecord(v WatchProgress) SyncRecord {
	return SyncRecord{Kind: SyncWatch, Key: syncMediaKey(v.MediaKey), UpdatedAt: timeValue(v.UpdatedAt), SyncRev: v.SyncRev,
		Watch: &SyncWatchValue{v.PositionSec, v.DurationSec, v.Watched, timeValue(v.LastPlayedAt)}}
}

func (r SyncRecord) canonical() (SyncRecord, error) {
	if r.Key == "" || len(r.Key) > 16384 || r.SyncRev < 0 || strings.ContainsRune(r.Key, 0) || r.UpdatedAt < 0 {
		return SyncRecord{}, fs.ErrInvalid
	}
	if r.Deleted && (r.Watch != nil || r.Source != nil) {
		return SyncRecord{}, fs.ErrInvalid
	}
	switch r.Kind {
	case SyncSource:
		if !publicSourceID.MatchString(r.Key) || r.Watch != nil || !r.Deleted && (r.Source == nil || !publicEndpoint(r.Source.Endpoint)) {
			return SyncRecord{}, fs.ErrInvalid
		}
		if r.Source != nil {
			source := *r.Source
			source.Config = publicSourceConfig(string(source.Config))
			r.Source = &source
		}
	case SyncWatch:
		if syncMediaKey(r.Key) != r.Key || r.Source != nil || !r.Deleted && r.Watch == nil {
			return SyncRecord{}, fs.ErrInvalid
		}
		if r.Watch != nil && (r.Watch.PositionSec < 0 || r.Watch.DurationSec < 0 ||
			math.IsNaN(r.Watch.PositionSec) || math.IsNaN(r.Watch.DurationSec) ||
			math.IsInf(r.Watch.PositionSec, 0) || math.IsInf(r.Watch.DurationSec, 0)) {
			return SyncRecord{}, fs.ErrInvalid
		}
	case SyncFavorite:
		if syncMediaKey(r.Key) != r.Key || r.Watch != nil || r.Source != nil {
			return SyncRecord{}, fs.ErrInvalid
		}
	default:
		return SyncRecord{}, fs.ErrInvalid
	}
	return r, nil
}

// ExportSyncState takes a single consistent database snapshot.
func (d *DB) ExportSyncState(ctx context.Context) ([]SyncRecord, error) {
	var state []SyncRecord
	err := d.reader().TransactionFunc(ctx, func(tx *sqlite.Tx) error {
		sourceRows, err := tx.Query("SELECT " + strings.Join(sources.columns, ",") + ",sync_rev FROM sources")
		if err != nil {
			return err
		}
		for _, row := range sourceRows.Values {
			if record, ok := sourceRecord(sources.decode(row), row[len(sources.columns)].(int64)); ok {
				state = append(state, record)
			}
		}
		watchRows, err := tx.Query("SELECT " + strings.Join(progress.columns, ",") + " FROM watch_progress")
		if err != nil {
			return err
		}
		for _, row := range watchRows.Values {
			state = append(state, watchRecord(progress.decode(row)))
		}
		favorites, err := tx.Query("SELECT media_key,updated_at,sync_rev FROM favorites")
		if err != nil {
			return err
		}
		for _, row := range favorites.Values {
			state = append(state, SyncRecord{Kind: SyncFavorite, Key: readText(row[0]), UpdatedAt: row[1].(int64), SyncRev: row[2].(int64)})
		}
		tombstones, err := tx.Query("SELECT kind,key,updated_at,sync_rev FROM sync_tombstones")
		if err != nil {
			return err
		}
		for _, row := range tombstones.Values {
			state = append(state, SyncRecord{Kind: readText(row[0]), Key: readText(row[1]), UpdatedAt: row[2].(int64), SyncRev: row[3].(int64), Deleted: true})
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	result := state[:0]
	for _, record := range state {
		if value, err := record.canonical(); err == nil {
			result = append(result, value)
		}
	}
	return result, nil
}

func currentStamp(tx *sqlite.Tx, kind, key string) (SyncRecord, error) {
	record := SyncRecord{Kind: kind, Key: key}
	table, column := syncTable(kind)
	rows, err := tx.Query("SELECT updated_at,sync_rev FROM "+table+" WHERE "+column+"=? UNION ALL "+
		"SELECT updated_at,sync_rev FROM sync_tombstones WHERE kind=? AND key=? ORDER BY updated_at DESC,sync_rev DESC LIMIT 1", key, kind, key)
	if err != nil {
		return record, err
	}
	if len(rows.Values) > 0 {
		record.UpdatedAt, record.SyncRev = rows.Values[0][0].(int64), rows.Values[0][1].(int64)
	}
	return record, nil
}

func syncTable(kind string) (string, string) {
	switch kind {
	case SyncSource:
		return "sources", "id"
	case SyncWatch:
		return "watch_progress", "media_key"
	default:
		return "favorites", "media_key"
	}
}

func nextSyncStamp(tx *sqlite.Tx, record *SyncRecord) error {
	old, err := currentStamp(tx, record.Kind, record.Key)
	if err != nil {
		return err
	}
	if record.UpdatedAt == 0 {
		record.UpdatedAt = time.Now().UnixMicro()
	}
	record.UpdatedAt = max(record.UpdatedAt, old.UpdatedAt)
	if old.SyncRev == math.MaxInt64 {
		if record.UpdatedAt == math.MaxInt64 {
			return fs.ErrInvalid
		}
		record.UpdatedAt = max(record.UpdatedAt, old.UpdatedAt+1)
		record.SyncRev = 1
	} else {
		record.SyncRev = max(record.SyncRev, old.SyncRev+1)
	}
	return nil
}

func clearTombstone(tx *sqlite.Tx, kind, key string) error {
	_, err := tx.Execute("DELETE FROM sync_tombstones WHERE kind=? AND key=?", kind, key)
	return err
}

func deleteSourceWithFTS(tx *sqlite.Tx, sourceID string) error {
	// Completed downloads belong to the offline library. Rehome them in the
	// same transaction that removes the original source and its file index.
	if _, err := tx.Execute(`INSERT OR IGNORE INTO media_files
		(id,item_id,episode_id,source_id,path,size,etag,duration_sec,codec_summary_json,is_local_copy,
		 origin_file_id,file_stem,mtime_ns,display_name,scan_assets)
		SELECT 'offline:'||d.id,f.item_id,f.episode_id,'beeplayer.offline',d.local_path,d.total_bytes,
			d.etag,coalesce(f.duration_sec,0),coalesce(f.codec_summary_json,'{}'),1,NULL,'',d.local_mtime_ns,'',''
		FROM downloads d LEFT JOIN media_files f ON f.id=d.origin_file_id
		WHERE d.source_id=? AND d.state='completed' AND d.local_sha256<>''
		AND EXISTS(SELECT 1 FROM sources WHERE id='beeplayer.offline')`, sourceID); err != nil {
		return err
	}
	if _, err := tx.Execute(`UPDATE media_files SET origin_file_id=NULL
		WHERE source_id='beeplayer.offline' AND is_local_copy=1
		AND id IN (SELECT 'offline:' || id FROM downloads WHERE source_id=? AND state='completed')`, sourceID); err != nil {
		return err
	}
	if _, err := tx.Execute(`UPDATE downloads AS d SET source_id='beeplayer.offline', origin_file_id=NULL,
		parent_id=CASE WHEN EXISTS(SELECT 1 FROM downloads p WHERE p.id=d.parent_id AND p.state='completed')
			THEN d.parent_id END
		WHERE source_id=? AND state='completed' AND EXISTS(SELECT 1 FROM sources WHERE id='beeplayer.offline')`, sourceID); err != nil {
		return err
	}
	rows, err := tx.Query("SELECT EXISTS(SELECT 1 FROM media_files WHERE source_id=?)", sourceID)
	if err != nil {
		return err
	}
	if len(rows.Values) == 0 || rows.Values[0][0].(int64) == 0 {
		_, err := tx.Execute("DELETE FROM sources WHERE id=?", sourceID)
		return err
	}

	// Keep the checkpoint addressable by its scraped item or episode after
	// the source's media-file rows are removed by the foreign key cascade.
	saved, err := tx.Query(`WITH candidates AS (
		SELECT coalesce(f.episode_id, f.item_id) AS identity,
			w.position_sec, w.duration_sec, w.watched, w.last_played_at, w.updated_at, w.sync_rev,
			row_number() OVER (PARTITION BY coalesce(f.episode_id, f.item_id)
				ORDER BY w.last_played_at DESC, w.watched DESC, w.position_sec DESC, w.media_key) AS rank
		FROM media_files f JOIN watch_progress w ON w.media_key=f.id
		WHERE f.source_id=? AND coalesce(f.episode_id, f.item_id) IS NOT NULL
	)
	SELECT c.identity,c.position_sec,c.duration_sec,c.watched,c.last_played_at,c.updated_at,c.sync_rev
	FROM candidates c LEFT JOIN watch_progress w ON w.media_key=c.identity
	WHERE c.rank=1 AND NOT EXISTS(SELECT 1 FROM sync_tombstones t
		WHERE t.kind='watch_progress' AND t.key=c.identity AND t.updated_at>=c.last_played_at)
	AND (w.media_key IS NULL OR c.last_played_at>w.last_played_at OR
		(c.last_played_at=w.last_played_at AND
		 (c.watched>w.watched OR c.watched=w.watched AND c.position_sec>w.position_sec)))`, sourceID)
	if err != nil {
		return err
	}
	for _, row := range saved.Values {
		if err := putWatchProgress(tx, progress.decode(row)); err != nil {
			return err
		}
	}

	// Collect affected items once before cascading media_files deletion.
	// Letting fts_media_files_DELETE fire per row turns deleting a large
	// source (e.g. tens of thousands of files and multi-hundred-episode
	// series) into an O(E^2) FTS5 prefix-index rebuild storm.
	if _, err := tx.Execute(`CREATE TEMP TABLE IF NOT EXISTS _del_source_fts_items (item_id TEXT PRIMARY KEY) WITHOUT ROWID`); err != nil {
		return err
	}
	if _, err := tx.Execute(`DELETE FROM _del_source_fts_items`); err != nil {
		return err
	}
	if _, err := tx.Execute(`INSERT OR IGNORE INTO _del_source_fts_items(item_id)
		SELECT f.item_id FROM media_files f
		WHERE f.source_id=? AND f.file_stem<>'' AND f.item_id IS NOT NULL
		UNION
		SELECT e.series_id FROM media_files f
		JOIN episodes e ON e.id=f.episode_id
		WHERE f.source_id=? AND f.file_stem<>'' AND f.episode_id IS NOT NULL
		UNION
		SELECT c.item_id FROM media_files o
		JOIN media_files c ON c.origin_file_id=o.id
		WHERE o.source_id=? AND c.file_stem<>'' AND c.item_id IS NOT NULL
		UNION
		SELECT e.series_id FROM media_files o
		JOIN media_files c ON c.origin_file_id=o.id
		JOIN episodes e ON e.id=c.episode_id
		WHERE o.source_id=? AND c.file_stem<>'' AND c.episode_id IS NOT NULL`,
		sourceID, sourceID, sourceID, sourceID); err != nil {
		return err
	}

	if _, err := tx.Execute(`DROP TRIGGER IF EXISTS fts_media_files_DELETE`); err != nil {
		return err
	}
	if _, err := tx.Execute("DELETE FROM sources WHERE id=?", sourceID); err != nil {
		return err
	}
	if _, err := tx.Execute(ftsMediaFilesDeleteTrigger); err != nil {
		return err
	}

	affectedRows, err := tx.Query(`SELECT COUNT(*) FROM _del_source_fts_items`)
	if err != nil {
		return err
	}
	affected := affectedRows.Values[0][0].(int64)
	if affected > 0 {
		totalRows, err := tx.Query(`SELECT COUNT(*) FROM media_items`)
		if err != nil {
			return err
		}
		total := totalRows.Values[0][0].(int64)
		if affected*4 >= total {
			if _, err := tx.Execute(`DELETE FROM media_fts`); err != nil {
				return err
			}
			if _, err := tx.Execute(`INSERT INTO media_fts(rowid,item_id,title,original_title,pinyin_full,pinyin_initials,year,file_stem,normalized,grams)
				SELECT * FROM media_fts_rows`); err != nil {
				return err
			}
		} else {
			if _, err := tx.Execute(`DELETE FROM media_fts WHERE rowid IN (
				SELECT i.rowid FROM media_items i JOIN _del_source_fts_items d ON d.item_id=i.id
			)`); err != nil {
				return err
			}
			if _, err := tx.Execute(`INSERT INTO media_fts(rowid,item_id,title,original_title,pinyin_full,pinyin_initials,year,file_stem,normalized,grams)
				SELECT * FROM media_fts_rows WHERE item_id IN (SELECT item_id FROM _del_source_fts_items)`); err != nil {
				return err
			}
		}
	}
	_, err = tx.Execute(`DELETE FROM _del_source_fts_items`)
	return err
}

func applyDeletion(tx *sqlite.Tx, record SyncRecord) error {
	if record.Kind == SyncSource {
		if err := deleteSourceWithFTS(tx, record.Key); err != nil {
			return err
		}
	} else {
		table, column := syncTable(record.Kind)
		if _, err := tx.Execute("DELETE FROM "+table+" WHERE "+column+"=?", record.Key); err != nil {
			return err
		}
	}
	_, err := tx.Execute(`INSERT INTO sync_tombstones VALUES (?,?,?,?) ON CONFLICT(kind,key)
		DO UPDATE SET updated_at=excluded.updated_at,sync_rev=excluded.sync_rev`, record.Kind, record.Key, record.UpdatedAt, record.SyncRev)
	return err
}

func (d *DB) deleteSyncable(ctx context.Context, kind, key string) error {
	if kind != SyncSource {
		key = syncMediaKey(key)
	}
	mask := CatalogAll
	switch kind {
	case SyncWatch:
		mask = CatalogProgress
	case SyncFavorite:
		mask = CatalogFavorites
	}
	return d.db.TransactionFuncTables(ctx, mask, func(tx *sqlite.Tx) error {
		record := SyncRecord{Kind: kind, Key: key, Deleted: true}
		if err := nextSyncStamp(tx, &record); err != nil {
			return err
		}
		return applyDeletion(tx, record)
	})
}

func (d *DB) SetFavorite(ctx context.Context, key string, favorite bool) error {
	key = syncMediaKey(key)
	if key == "" {
		return fs.ErrInvalid
	}
	if !favorite {
		return d.deleteSyncable(ctx, SyncFavorite, key)
	}
	return d.db.TransactionFuncTables(ctx, CatalogFavorites, func(tx *sqlite.Tx) error {
		record := SyncRecord{Kind: SyncFavorite, Key: key}
		if err := nextSyncStamp(tx, &record); err != nil {
			return err
		}
		return applyLiveSync(tx, record)
	})
}

func (d *DB) MarkWorkWatched(ctx context.Context, keys []string, play *CatalogPlayback, watched bool, duration float64) error {
	return d.db.TransactionFuncTables(ctx, CatalogProgress, func(tx *sqlite.Tx) error {
		if play != nil {
			if err := saveCatalogPlayback(tx, *play, MediaFileID(play.Record.SourceID, play.Episode.Path)); err != nil {
				return err
			}
		}
		now := time.Now()
		for _, key := range keys {
			row, err := txGet(tx, progress, "WHERE media_key=?", key)
			if err != nil && !errors.Is(err, fs.ErrNotExist) {
				return err
			}
			row.MediaKey, row.Watched, row.UpdatedAt = key, watched, now
			row.PositionSec = 0
			if watched {
				row.DurationSec = max(row.DurationSec, duration)
				row.PositionSec, row.LastPlayedAt = row.DurationSec, now
			}
			if err := putWatchProgress(tx, row); err != nil {
				return err
			}
		}
		return nil
	})
}

func (d *DB) ClearWorkProgress(ctx context.Context, keys []string) error {
	return d.db.TransactionFuncTables(ctx, CatalogProgress, func(tx *sqlite.Tx) error {
		for _, key := range keys {
			record := SyncRecord{Kind: SyncWatch, Key: syncMediaKey(key), Deleted: true}
			if err := nextSyncStamp(tx, &record); err != nil {
				return err
			}
			if err := applyDeletion(tx, record); err != nil {
				return err
			}
		}
		return nil
	})
}

const listFavoritesSQL = "SELECT media_key FROM favorites ORDER BY updated_at DESC,media_key"

func (d *DB) ListFavorites(ctx context.Context) ([]string, error) {
	return decodeFavorites(d.reader().Query(ctx, listFavoritesSQL))
}

func decodeFavorites(rows sqlite.Rows, err error) ([]string, error) {
	if err != nil {
		return nil, err
	}
	keys := make([]string, 0, len(rows.Values))
	for _, row := range rows.Values {
		keys = append(keys, readText(row[0]))
	}
	return keys, nil
}

func currentRecord(tx *sqlite.Tx, candidate SyncRecord) (SyncRecord, error) {
	old := SyncRecord{Kind: candidate.Kind, Key: candidate.Key, UpdatedAt: -1}
	rows, err := tx.Query("SELECT updated_at,sync_rev FROM sync_tombstones WHERE kind=? AND key=?", candidate.Kind, candidate.Key)
	if err != nil {
		return old, err
	}
	if len(rows.Values) > 0 {
		old.UpdatedAt, old.SyncRev, old.Deleted = rows.Values[0][0].(int64), rows.Values[0][1].(int64), true
		return old, nil
	}
	switch candidate.Kind {
	case SyncSource:
		rows, err := tx.Query("SELECT "+strings.Join(sources.columns, ",")+",sync_rev FROM sources WHERE id=?", candidate.Key)
		if err != nil {
			return old, err
		}
		if len(rows.Values) > 0 {
			row := rows.Values[0]
			source := sources.decode(row)
			if record, ok := sourceRecord(source, row[len(sources.columns)].(int64)); ok {
				return record, nil
			}
			old.UpdatedAt, old.SyncRev = timeValue(source.UpdatedAt), row[len(sources.columns)].(int64)
		}
	case SyncWatch:
		value, err := txGet(tx, progress, "WHERE media_key=?", candidate.Key)
		if errors.Is(err, fs.ErrNotExist) {
			return old, nil
		}
		return watchRecord(value), err
	case SyncFavorite:
		rows, err := tx.Query("SELECT updated_at,sync_rev FROM favorites WHERE media_key=?", candidate.Key)
		if err != nil {
			return old, err
		}
		if len(rows.Values) > 0 {
			old.UpdatedAt, old.SyncRev = rows.Values[0][0].(int64), rows.Values[0][1].(int64)
		}
	}
	return old, nil
}

func applyLiveSync(tx *sqlite.Tx, record SyncRecord) error {
	switch record.Kind {
	case SyncSource:
		previous, err := txGet(tx, sources, "WHERE id=?", record.Key)
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		val := record.Source
		config := string(val.Config)
		// Preserve local-only settings but update all keys eligible for sync.
		var local map[string]json.RawMessage
		_ = json.Unmarshal([]byte(previous.ConfigJSON), &local)
		var oldPublic, incoming map[string]json.RawMessage
		_ = json.Unmarshal(publicSourceConfig(previous.ConfigJSON), &oldPublic)
		_ = json.Unmarshal(val.Config, &incoming)
		for key := range oldPublic {
			delete(local, key)
		}
		if len(local) > 0 {
			for key, value := range incoming {
				local[key] = value
			}
			data, err := json.Marshal(local)
			if err != nil {
				return err
			}
			config = string(data)
		}
		v := Source{ID: record.Key, Kind: val.Kind, Name: val.Name, Endpoint: val.Endpoint,
			ConfigJSON: config, SecretRef: previous.SecretRef, ScanEnabled: val.ScanEnabled, UpdatedAt: readTime(record.UpdatedAt)}
		if _, err := tx.Execute(sources.upsert(), sources.values(v)...); err != nil {
			return err
		}
		if _, err := tx.Execute("UPDATE sources SET sync_rev=? WHERE id=?", record.SyncRev, record.Key); err != nil {
			return err
		}
	case SyncWatch:
		v := record.Watch
		watch := WatchProgress{MediaKey: record.Key, PositionSec: v.PositionSec, DurationSec: v.DurationSec,
			Watched: v.Watched, LastPlayedAt: readTime(v.LastPlayedAt), UpdatedAt: readTime(record.UpdatedAt), SyncRev: record.SyncRev}
		if _, err := tx.Execute(progress.upsert(), progress.values(watch)...); err != nil {
			return err
		}
	case SyncFavorite:
		if _, err := tx.Execute(`INSERT INTO favorites VALUES (?,?,?) ON CONFLICT(media_key)
			DO UPDATE SET updated_at=excluded.updated_at,sync_rev=excluded.sync_rev`, record.Key, record.UpdatedAt, record.SyncRev); err != nil {
			return err
		}
	}
	return clearTombstone(tx, record.Kind, record.Key)
}

// MergeSyncState applies a batch atomically and compares against the current
// rows inside the write transaction, including local edits made during upload.
func (d *DB) MergeSyncState(ctx context.Context, incoming []SyncRecord) error {
	return d.db.TransactionFunc(ctx, func(tx *sqlite.Tx) error {
		for _, candidate := range incoming {
			record, err := candidate.canonical()
			if err != nil {
				return err
			}
			old, err := currentRecord(tx, record)
			if err != nil {
				return err
			}
			if compareSync(record, old) <= 0 {
				continue
			}
			if record.Deleted {
				err = applyDeletion(tx, record)
			} else {
				err = applyLiveSync(tx, record)
			}
			if err != nil {
				return err
			}
		}
		return nil
	})
}

func migrateLegacySyncKeys(tx *sqlite.Tx) error {
	rows, err := tx.Query("SELECT " + strings.Join(progress.columns, ",") + " FROM watch_progress WHERE instr(media_key,'://')>0")
	if err != nil {
		return err
	}
	for _, row := range rows.Values {
		value := progress.decode(row)
		record := watchRecord(value)
		old, err := currentRecord(tx, record)
		if err != nil {
			return err
		}
		if compareSync(record, old) > 0 {
			if err := applyLiveSync(tx, record); err != nil {
				return err
			}
		}
		if _, err := tx.Execute("DELETE FROM watch_progress WHERE media_key=?", value.MediaKey); err != nil {
			return err
		}
	}
	return nil
}
