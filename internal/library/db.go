// Package library stores BeePlayer media metadata, watch progress and offline downloads.
package library

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo/plugins/sqlite"
)

type DB struct{ db *sqlite.DB }

type Options struct {
	// HistoryPath optionally imports an existing history.json on open.
	HistoryPath string
}

func Open(ctx context.Context, filename string, options ...Options) (*DB, error) {
	if filename == "" {
		return nil, fs.ErrInvalid
	}
	if filename != ":memory:" {
		if err := os.MkdirAll(filepath.Dir(filename), 0700); err != nil {
			return nil, err
		}
	}
	database, err := sqlite.Open(ctx, filename, sqlite.OpenOptions{})
	if err != nil {
		return nil, err
	}
	defer func() {
		if err != nil {
			database.Close()
		}
	}()
	if _, err = database.Query(ctx, `PRAGMA journal_mode=WAL`); err != nil {
		return nil, err
	}
	if _, err = database.Execute(ctx, `PRAGMA foreign_keys=ON`); err != nil {
		return nil, err
	}
	for _, pragma := range []string{
		"PRAGMA synchronous=NORMAL",
		"PRAGMA temp_store=MEMORY",
		"PRAGMA cache_size=-32000",
		"PRAGMA mmap_size=268435456",
		"PRAGMA busy_timeout=5000",
	} {
		if _, err = database.Query(ctx, pragma); err != nil {
			return nil, err
		}
	}
	if err = migrateSchema(ctx, database); err != nil {
		return nil, err
	}
	d := &DB{database}
	if err = d.migrateSeriesSeasonMetadata(ctx); err != nil {
		return nil, err
	}
	for _, opts := range options {
		if opts.HistoryPath != "" {
			if err = d.MigrateHistory(ctx, opts.HistoryPath); err != nil {
				return nil, err
			}
		}
	}
	return d, nil
}

func (d *DB) Close() error { return d.db.Close() }

// SnapshotVersion covers writes on this connection (including triggers,
// sync and scraper transactions) and commits from other connections. Only
// compare versions obtained from the same DB.
func (d *DB) SnapshotVersion(ctx context.Context) ([2]int64, error) {
	rows, err := d.db.Query(ctx, "SELECT total_changes(), data_version FROM pragma_data_version")
	if err != nil {
		return [2]int64{}, err
	}
	row := rows.Values[0]
	return [2]int64{row[0].(int64), row[1].(int64)}, nil
}

type Source struct {
	ID, Kind, Name, Endpoint, ConfigJSON, SecretRef string
	ScanEnabled                                     bool
	UpdatedAt                                       time.Time
}

type CastMember struct {
	Name       string `json:"name"`
	Character  string `json:"character,omitempty"`
	Role       string `json:"role,omitempty"`
	ProfileURL string `json:"profileUrl,omitempty"`
}

type MediaRating struct {
	Source string  `json:"source"`
	Value  float64 `json:"value"`
	Scale  float64 `json:"scale,omitempty"`
	Votes  int     `json:"votes,omitempty"`
	Label  string  `json:"label,omitempty"`
}

type SeasonMetadata struct {
	Number        int               `json:"number"`
	Title         string            `json:"title,omitempty"`
	OriginalTitle string            `json:"originalTitle,omitempty"`
	Year          int               `json:"year,omitempty"`
	AirDate       string            `json:"airDate,omitempty"`
	Overview      string            `json:"overview,omitempty"`
	PosterURL     string            `json:"posterUrl,omitempty"`
	BackdropURL   string            `json:"backdropUrl,omitempty"`
	Rating        float64           `json:"rating,omitempty"`
	Ratings       []MediaRating     `json:"ratings,omitempty"`
	Genres        []string          `json:"genres,omitempty"`
	Status        string            `json:"status,omitempty"`
	Countries     []string          `json:"countries,omitempty"`
	RuntimeSec    float64           `json:"runtimeSec,omitempty"`
	Directors     []string          `json:"directors,omitempty"`
	Cast          []string          `json:"cast,omitempty"`
	CastMembers   []CastMember      `json:"castMembers,omitempty"`
	ExternalIDs   map[string]string `json:"externalIds,omitempty"`
}

type MediaMetadata struct {
	Live        bool                   `json:"live,omitempty"`
	Genres      []string               `json:"genres,omitempty"`
	Status      string                 `json:"status,omitempty"`
	Countries   []string               `json:"countries,omitempty"`
	RuntimeSec  float64                `json:"runtimeSec,omitempty"`
	Directors   []string               `json:"directors,omitempty"`
	Cast        []string               `json:"cast,omitempty"`
	CastMembers []CastMember           `json:"castMembers,omitempty"`
	Tagline     string                 `json:"tagline,omitempty"`
	Ratings     []MediaRating          `json:"ratings,omitempty"`
	Seasons     map[int]SeasonMetadata `json:"seasons,omitempty"`
}

func DecodeMediaMetadata(raw string) MediaMetadata {
	if strings.TrimSpace(raw) == "" {
		return MediaMetadata{}
	}
	var m MediaMetadata
	_ = json.Unmarshal([]byte(raw), &m)
	return m
}

func EncodeMediaMetadata(m MediaMetadata) string {
	if !m.Live && len(m.Genres) == 0 && m.Status == "" && len(m.Countries) == 0 &&
		m.RuntimeSec <= 0 && len(m.Directors) == 0 && len(m.Cast) == 0 &&
		len(m.CastMembers) == 0 && m.Tagline == "" && len(m.Ratings) == 0 &&
		len(m.Seasons) == 0 {
		return ""
	}
	raw, err := json.Marshal(m)
	if err != nil {
		return ""
	}
	return string(raw)
}

type MediaItem struct {
	ID, Kind, Title, OriginalTitle, SortTitle string
	Creator, Platform, SourceURL              string
	Year                                      int
	Overview                                  string
	Rating                                    float64
	PosterKey, BackdropKey, ExternalIDsJSON   string
	MetadataJSON                              string
	ScrapeLocked, LocalTitle                  bool
	AddedAt, UpdatedAt                        time.Time
	PinyinFull, PinyinInitials                string
	scrapePending                             bool
}

// ScrapePending reports whether the item is still waiting for metadata scraping.
func (m MediaItem) ScrapePending() bool { return m.scrapePending }

type Episode struct {
	ID, SeriesID              string
	SeasonNum, EpisodeNum     int
	Title, Overview, StillKey string
	RuntimeSec                float64
	AirDate                   string
}

type MediaFile struct {
	ID, ItemID, EpisodeID, SourceID, Path string
	DisplayName                           string
	Size                                  int64
	ModTime                               time.Time
	ETag                                  string
	DurationSec                           float64
	CodecSummaryJSON                      string
	IsLocalCopy                           bool
	OriginFileID                          string
	scanAssets                            string
}

type WatchProgress struct {
	MediaKey                 string
	PositionSec, DurationSec float64
	Watched                  bool
	LastPlayedAt, UpdatedAt  time.Time
	SyncRev                  int64
}

type Download struct {
	ID, SourceID, RemotePath, LocalPath string
	TotalBytes, DoneBytes               int64
	State, ETag                         string
	SpeedLimit                          int64
	Error, OriginFileID                 string
	AutoDelete                          bool
	ParentID                            string
	LocalSHA256                         string
	LocalMTimeNS                        int64
}

func nullable(s string) any {
	if s == "" {
		return nil
	}
	return s
}

func timeValue(t time.Time) int64 {
	if t.IsZero() {
		return 0
	}
	return t.UnixMicro()
}

func readTime(value int64) time.Time {
	if value == 0 {
		return time.Time{}
	}
	return time.UnixMicro(value).UTC()
}

func readText(value any) string {
	text, _ := value.(string)
	return text
}

type table[T any] struct {
	name    string
	columns []string
	values  func(T) []any
	decode  func([]any) T

	selectPrefix, insertSQL, upsertSQL, deleteSQL, getSQL string
	selects                                               sync.Map // static list/lookup suffix -> complete SQL
}

func newTable[T any](t *table[T]) *table[T] {
	columns := strings.Join(t.columns, ",")
	args := strings.TrimSuffix(strings.Repeat("?,", len(t.columns)), ",")
	updates := make([]string, 0, len(t.columns)-1)
	for _, column := range t.columns[1:] {
		updates = append(updates, column+"=excluded."+column)
	}
	key := t.columns[0]
	where := "WHERE " + key + "=?"
	t.selectPrefix = "SELECT " + columns + " FROM " + t.name + " "
	t.getSQL = t.selectPrefix + where
	t.selects.Store(where, t.getSQL)
	t.deleteSQL = "DELETE FROM " + t.name + " " + where
	t.insertSQL = "INSERT INTO " + t.name + "(" + columns + ") VALUES (" + args + ")"
	t.upsertSQL = t.insertSQL + " ON CONFLICT(" + key + ") DO UPDATE SET " + strings.Join(updates, ",")
	return t
}

func (t *table[T]) upsert() string { return t.upsertSQL }
func (t *table[T]) insert() string { return t.insertSQL }

// Callers use constant suffixes and bind all variable data as arguments.
func (t *table[T]) selectSQL(suffix string) string {
	if query, ok := t.selects.Load(suffix); ok {
		return query.(string)
	}
	query := t.selectPrefix + suffix
	t.selects.Store(suffix, query)
	return query
}

func (t *table[T]) put(ctx context.Context, d *DB, v T) error {
	_, err := d.db.Execute(ctx, t.upsert(), t.values(v)...)
	return err
}

func (t *table[T]) list(ctx context.Context, d *DB, suffix string, args ...any) ([]T, error) {
	rows, err := d.db.Query(ctx, t.selectSQL(suffix), args...)
	if err != nil {
		return nil, err
	}
	out := make([]T, 0, len(rows.Values))
	for _, row := range rows.Values {
		out = append(out, t.decode(row))
	}
	return out, nil
}

func (t *table[T]) get(ctx context.Context, d *DB, id string) (T, error) {
	rows, err := d.db.Query(ctx, t.getSQL, id)
	if err == nil && len(rows.Values) > 0 {
		return t.decode(rows.Values[0]), nil
	}
	var zero T
	if err == nil {
		err = fs.ErrNotExist
	}
	return zero, err
}

func (t *table[T]) remove(ctx context.Context, d *DB, id string) error {
	_, err := d.db.Execute(ctx, t.deleteSQL, id)
	return err
}

var sources = newTable(&table[Source]{
	name:    "sources",
	columns: strings.Fields("id kind name endpoint config_json secret_ref scan_enabled updated_at"),
	values: func(v Source) []any {
		return []any{v.ID, v.Kind, v.Name, v.Endpoint, v.ConfigJSON, v.SecretRef, v.ScanEnabled, timeValue(v.UpdatedAt)}
	},
	decode: func(r []any) Source {
		return Source{
			ID: readText(r[0]), Kind: readText(r[1]), Name: readText(r[2]), Endpoint: readText(r[3]), ConfigJSON: readText(r[4]),
			SecretRef: readText(r[5]), ScanEnabled: r[6].(int64) != 0, UpdatedAt: readTime(r[7].(int64)),
		}
	},
})

var items = newTable(&table[MediaItem]{
	name:    "media_items",
	columns: strings.Fields("id kind title original_title sort_title year overview rating poster_key backdrop_key external_ids_json scrape_locked added_at updated_at pinyin_full pinyin_initials normalized grams derived_pinyin derived_initials local_title scrape_pending creator platform source_url metadata_json"),
	values: func(v MediaItem) []any {
		full, initials, normalized, grams := itemIndex(v)
		return []any{v.ID, v.Kind, v.Title, v.OriginalTitle, v.SortTitle, v.Year, v.Overview, v.Rating, v.PosterKey, v.BackdropKey, v.ExternalIDsJSON, v.ScrapeLocked, timeValue(v.AddedAt), timeValue(v.UpdatedAt), v.PinyinFull, v.PinyinInitials, normalized, grams, full, initials, v.LocalTitle, v.scrapePending, v.Creator, v.Platform, v.SourceURL, v.MetadataJSON}
	},
	decode: func(r []any) MediaItem {
		return MediaItem{
			ID: readText(r[0]), Kind: readText(r[1]), Title: readText(r[2]), OriginalTitle: readText(r[3]), SortTitle: readText(r[4]), Year: int(r[5].(int64)),
			Overview: readText(r[6]), Rating: r[7].(float64), PosterKey: readText(r[8]), BackdropKey: readText(r[9]), ExternalIDsJSON: readText(r[10]),
			ScrapeLocked: r[11].(int64) != 0, AddedAt: readTime(r[12].(int64)), UpdatedAt: readTime(r[13].(int64)),
			PinyinFull: readText(r[14]), PinyinInitials: readText(r[15]), LocalTitle: r[20].(int64) != 0, scrapePending: r[21].(int64) != 0,
			Creator: readText(r[22]), Platform: readText(r[23]), SourceURL: readText(r[24]), MetadataJSON: readText(r[25]),
		}
	},
})

var episodes = newTable(&table[Episode]{
	name:    "episodes",
	columns: strings.Fields("id series_id season_num episode_num title overview still_key runtime_sec air_date"),
	values: func(v Episode) []any {
		return []any{v.ID, v.SeriesID, v.SeasonNum, v.EpisodeNum, v.Title, v.Overview, v.StillKey, v.RuntimeSec, v.AirDate}
	},
	decode: func(r []any) Episode {
		return Episode{ID: readText(r[0]), SeriesID: readText(r[1]), SeasonNum: int(r[2].(int64)), EpisodeNum: int(r[3].(int64)), Title: readText(r[4]), Overview: readText(r[5]), StillKey: readText(r[6]), RuntimeSec: r[7].(float64), AirDate: readText(r[8])}
	},
})

var files = newTable(&table[MediaFile]{
	name:    "media_files",
	columns: strings.Fields("id item_id episode_id source_id path size etag duration_sec codec_summary_json is_local_copy origin_file_id file_stem mtime_ns display_name scan_assets"),
	values: func(v MediaFile) []any {
		filename := firstText(v.DisplayName, path.Base(filepath.ToSlash(v.Path)))
		stem := strings.TrimSuffix(filename, path.Ext(filename))
		return []any{v.ID, nullable(v.ItemID), nullable(v.EpisodeID), v.SourceID, v.Path, v.Size, v.ETag, v.DurationSec, v.CodecSummaryJSON, v.IsLocalCopy, nullable(v.OriginFileID), stem, mtimeValue(v.ModTime), v.DisplayName, v.scanAssets}
	},
	decode: func(r []any) MediaFile {
		return MediaFile{
			ID: readText(r[0]), ItemID: readText(r[1]), EpisodeID: readText(r[2]), SourceID: readText(r[3]), Path: readText(r[4]),
			Size: r[5].(int64), ETag: readText(r[6]), DurationSec: r[7].(float64), CodecSummaryJSON: readText(r[8]), IsLocalCopy: r[9].(int64) != 0, OriginFileID: readText(r[10]), ModTime: readMtime(r[12].(int64)), DisplayName: readText(r[13]), scanAssets: readText(r[14]),
		}
	},
})

var progress = newTable(&table[WatchProgress]{
	name:    "watch_progress",
	columns: strings.Fields("media_key position_sec duration_sec watched last_played_at updated_at sync_rev"),
	values: func(v WatchProgress) []any {
		return []any{v.MediaKey, v.PositionSec, v.DurationSec, v.Watched, timeValue(v.LastPlayedAt), timeValue(v.UpdatedAt), v.SyncRev}
	},
	decode: func(r []any) WatchProgress {
		return WatchProgress{
			MediaKey: readText(r[0]), PositionSec: r[1].(float64), DurationSec: r[2].(float64), Watched: r[3].(int64) != 0,
			LastPlayedAt: readTime(r[4].(int64)), UpdatedAt: readTime(r[5].(int64)), SyncRev: r[6].(int64),
		}
	},
})

var downloads = newTable(&table[Download]{
	name:    "downloads",
	columns: strings.Fields("id source_id remote_path local_path total_bytes done_bytes state etag speed_limit error origin_file_id auto_delete parent_id local_sha256 local_mtime_ns"),
	values: func(v Download) []any {
		return []any{v.ID, v.SourceID, v.RemotePath, v.LocalPath, v.TotalBytes, v.DoneBytes, v.State, v.ETag, v.SpeedLimit, v.Error, nullable(v.OriginFileID), v.AutoDelete, nullable(v.ParentID), v.LocalSHA256, v.LocalMTimeNS}
	},
	decode: func(r []any) Download {
		return Download{
			ID: readText(r[0]), SourceID: readText(r[1]), RemotePath: readText(r[2]), LocalPath: readText(r[3]),
			TotalBytes: r[4].(int64), DoneBytes: r[5].(int64), State: readText(r[6]), ETag: readText(r[7]),
			SpeedLimit: r[8].(int64), Error: readText(r[9]), OriginFileID: readText(r[10]), AutoDelete: r[11].(int64) != 0, ParentID: readText(r[12]), LocalSHA256: readText(r[13]), LocalMTimeNS: r[14].(int64),
		}
	},
})

func (d *DB) PutSource(ctx context.Context, v Source) error {
	// Protocol constructors accept credentials separately from public options.
	// Reject credential-bearing URLs here as a second line of defense.
	if strings.Contains(v.Endpoint, "://") {
		u, err := url.Parse(v.Endpoint)
		if err != nil || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
			return errors.New("source endpoint must omit credentials and query parameters")
		}
	}
	if v.UpdatedAt.IsZero() {
		v.UpdatedAt = time.Now()
	}
	if err := validateSourceConfig(v.ConfigJSON); err != nil {
		return err
	}
	return d.db.TransactionFunc(ctx, func(tx *sqlite.Tx) error {
		record := SyncRecord{Kind: SyncSource, Key: v.ID, UpdatedAt: timeValue(v.UpdatedAt)}
		if err := nextSyncStamp(tx, &record); err != nil {
			return err
		}
		v.UpdatedAt = readTime(record.UpdatedAt)
		if _, err := tx.Execute(sources.upsert(), sources.values(v)...); err != nil {
			return err
		}
		if _, err := tx.Execute("UPDATE sources SET sync_rev=? WHERE id=?", record.SyncRev, v.ID); err != nil {
			return err
		}
		return clearTombstone(tx, SyncSource, v.ID)
	})
}

func (d *DB) GetSource(ctx context.Context, id string) (Source, error) {
	return sources.get(ctx, d, id)
}
func (d *DB) ListSources(ctx context.Context) ([]Source, error) {
	return sources.list(ctx, d, "ORDER BY name,id")
}
func (d *DB) DeleteSource(ctx context.Context, id string) error {
	return d.deleteSyncable(ctx, SyncSource, id)
}

func (d *DB) PutMediaItem(ctx context.Context, v MediaItem) error { return items.put(ctx, d, v) }
func (d *DB) GetMediaItem(ctx context.Context, id string) (MediaItem, error) {
	return items.get(ctx, d, id)
}
func (d *DB) ListMediaItems(ctx context.Context) ([]MediaItem, error) {
	return items.list(ctx, d, "ORDER BY sort_title,title,id")
}
func (d *DB) DeleteMediaItem(ctx context.Context, id string) error { return items.remove(ctx, d, id) }

func (d *DB) PutEpisode(ctx context.Context, v Episode) error { return episodes.put(ctx, d, v) }
func (d *DB) GetEpisode(ctx context.Context, id string) (Episode, error) {
	return episodes.get(ctx, d, id)
}
func (d *DB) ListEpisodes(ctx context.Context, seriesID string) ([]Episode, error) {
	return episodes.list(ctx, d, "WHERE series_id=? ORDER BY season_num,episode_num", seriesID)
}

// ListAllEpisodes returns episodes grouped by series and in playback order.
func (d *DB) ListAllEpisodes(ctx context.Context) ([]Episode, error) {
	return episodes.list(ctx, d, "ORDER BY series_id, season_num, episode_num")
}
func (d *DB) DeleteEpisode(ctx context.Context, id string) error { return episodes.remove(ctx, d, id) }

func (d *DB) PutMediaFile(ctx context.Context, v MediaFile) error { return files.put(ctx, d, v) }

var rememberFileSQL = files.insert() + " ON CONFLICT DO NOTHING"

// RememberMediaFile gives an unscanned entry a progress key without
// overwriting metadata if a scanner indexes it concurrently.
func (d *DB) RememberMediaFile(ctx context.Context, v MediaFile) error {
	_, err := d.db.Execute(ctx, rememberFileSQL, files.values(v)...)
	return err
}

func (d *DB) GetMediaFile(ctx context.Context, id string) (MediaFile, error) {
	return files.get(ctx, d, id)
}
func (d *DB) FindMediaFile(ctx context.Context, sourceID, name string) (MediaFile, error) {
	found, err := files.list(ctx, d, "WHERE source_id=? AND path=?", sourceID, name)
	if err != nil {
		return MediaFile{}, err
	}
	if len(found) == 0 {
		return MediaFile{}, fs.ErrNotExist
	}
	return found[0], nil
}
func (d *DB) ListMediaFiles(ctx context.Context, sourceID string) ([]MediaFile, error) {
	return files.list(ctx, d, "WHERE source_id=? ORDER BY path", sourceID)
}
func (d *DB) ListAllMediaFiles(ctx context.Context) ([]MediaFile, error) {
	return files.list(ctx, d, "ORDER BY path,id")
}

func (d *DB) ListSeriesMediaFiles(ctx context.Context, seriesID string) ([]MediaFile, error) {
	return files.list(ctx, d, "WHERE episode_id IN (SELECT id FROM episodes WHERE series_id=?) ORDER BY path,id", seriesID)
}

func (d *DB) ListLocalCopies(ctx context.Context, originID string) ([]MediaFile, error) {
	return files.list(ctx, d, "WHERE origin_file_id=? AND is_local_copy=1 ORDER BY id", originID)
}
func (d *DB) DeleteMediaFile(ctx context.Context, id string) error { return files.remove(ctx, d, id) }

func (d *DB) PutWatchProgress(ctx context.Context, v WatchProgress) error {
	return d.db.TransactionFunc(ctx, func(tx *sqlite.Tx) error {
		record := watchRecord(v)
		if err := nextSyncStamp(tx, &record); err != nil {
			return err
		}
		record, err := record.canonical()
		if err != nil {
			return err
		}
		return applyLiveSync(tx, record)
	})
}
func (d *DB) GetWatchProgress(ctx context.Context, key string) (WatchProgress, error) {
	return progress.get(ctx, d, key)
}
func (d *DB) ListWatchProgress(ctx context.Context) ([]WatchProgress, error) {
	return progress.list(ctx, d, "ORDER BY last_played_at DESC,media_key")
}
func (d *DB) DeleteWatchProgress(ctx context.Context, key string) error {
	return d.deleteSyncable(ctx, SyncWatch, key)
}

func (d *DB) PutDownload(ctx context.Context, v Download) error { return downloads.put(ctx, d, v) }
func (d *DB) GetDownload(ctx context.Context, id string) (Download, error) {
	return downloads.get(ctx, d, id)
}
func (d *DB) ListDownloads(ctx context.Context) ([]Download, error) {
	return downloads.list(ctx, d, "ORDER BY rowid")
}
func (d *DB) ListDownloadChildren(ctx context.Context, id string) ([]Download, error) {
	return downloads.list(ctx, d, "WHERE parent_id=? ORDER BY rowid", id)
}
func (d *DB) DeleteDownload(ctx context.Context, id string) error {
	return downloads.remove(ctx, d, id)
}

// InsertDownloads atomically enqueues a batch, preserving the parent-before-child order.
func (d *DB) InsertDownloads(ctx context.Context, batch []Download) error {
	statements := make([]sqlite.Statement, 0, len(batch))
	for _, v := range batch {
		statements = append(statements, sqlite.Statement{SQL: downloads.insert(), Args: downloads.values(v)})
	}
	_, err := d.db.Transaction(ctx, statements)
	return err
}

func (d *DB) CompletedDownloads(ctx context.Context, sourceID, name, originID string) ([]Download, error) {
	if originID != "" {
		return downloads.list(ctx, d, "WHERE origin_file_id=? AND state='completed' AND parent_id IS NULL ORDER BY rowid DESC", originID)
	}
	return downloads.list(ctx, d, "WHERE source_id=? AND remote_path=? AND state='completed' AND parent_id IS NULL ORDER BY rowid DESC", sourceID, name)
}

// CompleteDownload commits the task and its optional library mapping together.
func (d *DB) CompleteDownload(ctx context.Context, task Download, copy *MediaFile) error {
	batch := []sqlite.Statement{{SQL: downloads.upsert(), Args: downloads.values(task)}}
	if copy != nil {
		batch = append(batch, sqlite.Statement{SQL: files.upsert(), Args: files.values(*copy)})
	}
	_, err := d.db.Transaction(ctx, batch)
	return err
}

func (d *DB) RemoveDownloadCopy(ctx context.Context, id, copyID string) error {
	_, err := d.db.Transaction(ctx, []sqlite.Statement{
		{SQL: "DELETE FROM media_files WHERE id=? AND is_local_copy=1", Args: []any{copyID}},
		{SQL: "DELETE FROM downloads WHERE id=?", Args: []any{id}},
	})
	return err
}

func (d *DB) RebuildFTS(ctx context.Context) error {
	_, err := d.db.Transaction(ctx, []sqlite.Statement{
		{SQL: "DELETE FROM media_fts"},
		{SQL: "INSERT INTO media_fts(rowid,item_id,title,original_title,pinyin_full,pinyin_initials,year,file_stem,normalized,grams) SELECT * FROM media_fts_rows"},
	})
	return err
}

func mtimeValue(value time.Time) int64 {
	if value.IsZero() {
		return 0
	}
	return value.UnixNano()
}

func readMtime(value int64) time.Time {
	if value == 0 {
		return time.Time{}
	}
	return time.Unix(0, value).UTC()
}

func txGet[T any](tx *sqlite.Tx, t *table[T], suffix string, args ...any) (T, error) {
	var zero T
	rows, err := tx.Query(t.selectSQL(suffix), args...)
	if err != nil {
		return zero, err
	}
	if len(rows.Values) == 0 {
		return zero, fs.ErrNotExist
	}
	return t.decode(rows.Values[0]), nil
}
