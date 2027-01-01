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
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo/plugins/sqlite"
	"github.com/nexmoe/BeePlayer/internal/vfs"
)

// CatalogMask tracks changes to raw catalog tables and the separate work projection.
type CatalogMask uint8

const (
	CatalogItems CatalogMask = 1 << iota
	CatalogFiles
	CatalogEpisodes
	CatalogProgress
	CatalogSources
	CatalogFavorites
	CatalogDownloads
	CatalogWorks

	CatalogAll CatalogMask = CatalogItems | CatalogFiles | CatalogEpisodes |
		CatalogProgress | CatalogSources | CatalogFavorites | CatalogDownloads | CatalogWorks
)

const catalogTableCount = 8

// CatalogVersion extends SnapshotVersion with per-table write counters so
// caches can reload only the catalog tables touched since their last snapshot.
type CatalogVersion struct {
	Seq     [2]int64
	Tracked uint64
	Tables  [catalogTableCount]uint64
}

// DirtyTables returns the subset of catalog tables modified between prev and
// next. If an untagged or external write occurred, it conservatively returns
// CatalogAll.
func DirtyTables(prev, next CatalogVersion) CatalogMask {
	if prev == next {
		return 0
	}
	if next.Seq[0] <= prev.Seq[0] {
		return CatalogAll
	}
	deltaSeq := uint64(next.Seq[0] - prev.Seq[0])
	if next.Tracked < prev.Tracked || next.Tracked-prev.Tracked != deltaSeq {
		return CatalogAll
	}
	var mask CatalogMask
	for i := range next.Tables {
		if next.Tables[i] != prev.Tables[i] {
			mask |= 1 << i
		}
	}
	return mask
}

type DB struct {
	db            librarySQL
	readDB        *sqlite.DB
	writeSeq      atomic.Uint64
	trackedWrites atomic.Uint64
	tableSeqs     [catalogTableCount]atomic.Uint64

	searchMu  sync.RWMutex
	searchIdx *memSearchIndex
}

func (d *DB) recordTrackedWrite(mask CatalogMask) {
	if mask != 0 {
		for i := range d.tableSeqs {
			if mask&(1<<i) != 0 {
				d.tableSeqs[i].Add(1)
			}
		}
	}
	d.trackedWrites.Add(1)
	d.writeSeq.Add(1)
}

// All library writes, including scanner batches and scraper transactions,
// pass through this boundary. Bump the generation only after a successful
// commit. Queries inside a write transaction continue to use its sqlite.Tx.
type librarySQL struct {
	writer *sqlite.DB
	owner  *DB
}

func (s librarySQL) Query(ctx context.Context, query string, args ...any) (sqlite.Rows, error) {
	return s.owner.reader().Query(ctx, query, args...)
}

func (s librarySQL) Execute(ctx context.Context, query string, args ...any) (sqlite.Result, error) {
	result, err := s.writer.Execute(ctx, query, args...)
	if err == nil {
		s.owner.writeSeq.Add(1)
	}
	return result, err
}

func (s librarySQL) ExecuteTables(ctx context.Context, mask CatalogMask, query string, args ...any) (sqlite.Result, error) {
	result, err := s.writer.Execute(ctx, query, args...)
	if err == nil {
		s.owner.recordTrackedWrite(mask)
	}
	return result, err
}

func (s librarySQL) Transaction(ctx context.Context, statements []sqlite.Statement) ([]sqlite.Result, error) {
	results, err := s.writer.Transaction(ctx, statements)
	if err == nil {
		s.owner.writeSeq.Add(1)
	}
	return results, err
}

func (s librarySQL) TransactionTables(ctx context.Context, mask CatalogMask, statements []sqlite.Statement) ([]sqlite.Result, error) {
	results, err := s.writer.Transaction(ctx, statements)
	if err == nil {
		s.owner.recordTrackedWrite(mask)
	}
	return results, err
}

func (s librarySQL) TransactionFunc(ctx context.Context, fn func(*sqlite.Tx) error) error {
	err := s.writer.TransactionFunc(ctx, fn)
	if err == nil {
		s.owner.writeSeq.Add(1)
	}
	return err
}

func (s librarySQL) TransactionFuncTables(ctx context.Context, mask CatalogMask, fn func(*sqlite.Tx) error) error {
	err := s.writer.TransactionFunc(ctx, fn)
	if err == nil {
		s.owner.recordTrackedWrite(mask)
	}
	return err
}

func (s librarySQL) TransactionFuncTablesDynamic(ctx context.Context, fn func(*sqlite.Tx) (CatalogMask, error)) error {
	var mask CatalogMask
	err := s.writer.TransactionFunc(ctx, func(tx *sqlite.Tx) error {
		var err error
		mask, err = fn(tx)
		return err
	})
	if err == nil {
		s.owner.recordTrackedWrite(mask)
	}
	return err
}

func (d *DB) reader() *sqlite.DB {
	if d.readDB != nil {
		return d.readDB
	}
	return d.db.writer
}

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
	d := &DB{}
	d.db = librarySQL{writer: database, owner: d}
	defer func() {
		if err != nil {
			d.Close()
		}
	}()
	if _, err = database.Query(ctx, `PRAGMA journal_mode=WAL`); err != nil {
		return nil, err
	}
	if _, err = database.Execute(ctx, `PRAGMA foreign_keys=ON`); err != nil {
		return nil, err
	}
	if err = configureConnection(ctx, database); err != nil {
		return nil, err
	}
	if err = migrateSchema(ctx, database); err != nil {
		return nil, err
	}
	// MyGo serializes operations on each handle. A separate WAL reader can
	// keep serving committed data while the scanner updates the FTS index.
	if filename != ":memory:" {
		d.readDB, err = sqlite.Open(ctx, filename, sqlite.OpenOptions{ReadOnly: true, BusyTimeout: 5 * time.Second})
		if err != nil {
			return nil, err
		}
		if err = configureConnection(ctx, d.readDB); err != nil {
			return nil, err
		}
	}
	doneMigrations := make(map[string]bool, 4)
	if rows, err := d.db.Query(ctx, `SELECT name FROM data_migrations`); err == nil {
		for _, r := range rows.Values {
			doneMigrations[readText(r[0])] = true
		}
	}
	if !doneMigrations[seasonMetadataMigration] {
		if err = d.migrateSeriesSeasonMetadata(ctx); err != nil {
			return nil, err
		}
	}
	if !doneMigrations[localPersonalVideoMigration] {
		if err = d.migrateLocalPersonalVideos(ctx); err != nil {
			return nil, err
		}
	}
	for _, opts := range options {
		if opts.HistoryPath != "" && !doneMigrations[historyMigration] {
			if err = d.MigrateHistory(ctx, opts.HistoryPath); err != nil {
				return nil, err
			}
		}
	}
	return d, nil
}

func configureConnection(ctx context.Context, db *sqlite.DB) error {
	for _, pragma := range []string{
		"PRAGMA synchronous=NORMAL",
		"PRAGMA temp_store=MEMORY",
		"PRAGMA cache_size=-32000",
		"PRAGMA mmap_size=268435456",
		"PRAGMA busy_timeout=5000",
	} {
		if _, err := db.Query(ctx, pragma); err != nil {
			return err
		}
	}
	return nil
}

func (d *DB) Close() error {
	d.searchMu.Lock()
	d.searchIdx = nil
	d.searchMu.Unlock()
	var err error
	if d.readDB != nil {
		err = d.readDB.Close()
	}
	return errors.Join(err, d.db.writer.Close())
}

// SnapshotVersion is local to this DB. The WAL reader sees commits by both
// our writer and external connections through its own data_version. A private
// in-memory database cannot be modified externally and tracks every committed
// write through writeSeq.
func (d *DB) SnapshotVersion(ctx context.Context) ([2]int64, error) {
	v, err := d.CatalogSnapshotVersion(ctx)
	if err != nil {
		return [2]int64{}, err
	}
	return v.Seq, nil
}

// CatalogSnapshotVersion captures the database snapshot version along with
// per-table write counters for incremental catalog reloads.
func (d *DB) CatalogSnapshotVersion(ctx context.Context) (CatalogVersion, error) {
	var v CatalogVersion
	if d.readDB != nil {
		seq := d.writeSeq.Load()
		tracked := d.trackedWrites.Load()
		for i := range d.tableSeqs {
			v.Tables[i] = d.tableSeqs[i].Load()
		}
		rows, err := d.reader().Query(ctx, "PRAGMA data_version")
		if err != nil {
			return CatalogVersion{}, err
		}
		v.Seq = [2]int64{int64(seq), rows.Values[0][0].(int64)}
		v.Tracked = tracked
		return v, nil
	}
	if err := ctx.Err(); err != nil {
		return CatalogVersion{}, err
	}
	v.Seq = [2]int64{int64(d.writeSeq.Load()), 1}
	v.Tracked = d.trackedWrites.Load()
	for i := range d.tableSeqs {
		v.Tables[i] = d.tableSeqs[i].Load()
	}
	return v, nil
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
	Number           int               `json:"number"`
	Title            string            `json:"title,omitempty"`
	OriginalTitle    string            `json:"originalTitle,omitempty"`
	Year             int               `json:"year,omitempty"`
	AirDate          string            `json:"airDate,omitempty"`
	Overview         string            `json:"overview,omitempty"`
	PosterURL        string            `json:"posterUrl,omitempty"`
	BackdropURL      string            `json:"backdropUrl,omitempty"`
	Rating           float64           `json:"rating,omitempty"`
	Ratings          []MediaRating     `json:"ratings,omitempty"`
	Genres           []string          `json:"genres,omitempty"`
	Status           string            `json:"status,omitempty"`
	Countries        []string          `json:"countries,omitempty"`
	RuntimeSec       float64           `json:"runtimeSec,omitempty"`
	Directors        []string          `json:"directors,omitempty"`
	Cast             []string          `json:"cast,omitempty"`
	CastMembers      []CastMember      `json:"castMembers,omitempty"`
	LocalizedCredits bool              `json:"localizedCredits,omitempty"`
	ExternalIDs      map[string]string `json:"externalIds,omitempty"`
}

type MediaMetadata struct {
	ScrapeDisabled   bool                      `json:"scrapeDisabled,omitempty"` // Source policy, local to this indexed item.
	ScrapedAt        int64                     `json:"scrapedAt,omitempty"`      // Unix microseconds, independent of edits and rescans.
	SeasonScrapedAt  map[int]int64             `json:"seasonScrapedAt,omitempty"`
	LocalizedMerge   bool                      `json:"localizedMerge,omitempty"`
	LocalizedCredits bool                      `json:"localizedCredits,omitempty"`
	LogoURL          string                    `json:"logoUrl,omitempty"`
	StillURLs        []string                  `json:"stillUrls,omitempty"`
	LocalLogoKey     string                    `json:"localLogoKey,omitempty"`
	TMDBLogoChecked  bool                      `json:"tmdbLogoChecked,omitempty"`
	ScrapeLanguage   string                    `json:"scrapeLanguage,omitempty"`
	ScrapedSeasons   []int                     `json:"scrapedSeasons,omitempty"`
	ManualMatch      bool                      `json:"manualMatch,omitempty"`
	ManualProvider   string                    `json:"manualProvider,omitempty"`
	ManualExternalID string                    `json:"manualExternalId,omitempty"`
	ScrapeEditedAt   int64                     `json:"scrapeEditedAt,omitempty"`
	CatalogID        string                    `json:"catalogId,omitempty"`
	PluginTitle      string                    `json:"pluginTitle,omitempty"`
	PluginYear       int                       `json:"pluginYear,omitempty"`
	PluginLibrary    *vfs.PluginClassification `json:"pluginLibrary,omitempty"`
	Live             bool                      `json:"live,omitempty"`
	Genres           []string                  `json:"genres,omitempty"`
	Status           string                    `json:"status,omitempty"`
	Countries        []string                  `json:"countries,omitempty"`
	RuntimeSec       float64                   `json:"runtimeSec,omitempty"`
	Directors        []string                  `json:"directors,omitempty"`
	Cast             []string                  `json:"cast,omitempty"`
	CastMembers      []CastMember              `json:"castMembers,omitempty"`
	Tagline          string                    `json:"tagline,omitempty"`
	Ratings          []MediaRating             `json:"ratings,omitempty"`
	Seasons          map[int]SeasonMetadata    `json:"seasons,omitempty"`
}

func DecodeMediaMetadata(raw string) MediaMetadata {
	if len(raw) == 0 || raw == "{}" {
		return MediaMetadata{}
	}
	if strings.TrimSpace(raw) == "" {
		return MediaMetadata{}
	}
	var m MediaMetadata
	_ = json.Unmarshal([]byte(raw), &m)
	return m
}

func EncodeMediaMetadata(m MediaMetadata) string {
	if !m.ScrapeDisabled && m.ScrapedAt == 0 && len(m.SeasonScrapedAt) == 0 && !m.LocalizedMerge && !m.LocalizedCredits && m.ScrapeLanguage == "" && len(m.ScrapedSeasons) == 0 && !m.ManualMatch && m.ManualProvider == "" && m.ManualExternalID == "" && m.ScrapeEditedAt == 0 && m.CatalogID == "" && m.PluginLibrary == nil && !m.Live && len(m.Genres) == 0 && m.Status == "" && len(m.Countries) == 0 &&
		m.RuntimeSec <= 0 && len(m.Directors) == 0 && len(m.Cast) == 0 &&
		len(m.CastMembers) == 0 && m.Tagline == "" && len(m.Ratings) == 0 &&
		len(m.Seasons) == 0 && len(m.StillURLs) == 0 && m.LogoURL == "" && m.LocalLogoKey == "" && !m.TMDBLogoChecked {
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
	MetadataJSON, PosterFallbackURL           string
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
	Route                               string
	CatalogJSON                         string `json:"-"`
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
	name       string
	columns    []string
	selectCols []string
	values     func(T) []any
	decode     func([]any) T

	selectPrefix, insertSQL, upsertSQL, deleteSQL, getSQL string
	selects                                               sync.Map // static list/lookup suffix -> complete SQL
	inserts                                               sync.Map // bounded scan batch size -> multi-row INSERT
}

func newTable[T any](t *table[T]) *table[T] {
	if len(t.selectCols) == 0 {
		t.selectCols = t.columns
	}
	columns := strings.Join(t.columns, ",")
	selectColumns := strings.Join(t.selectCols, ",")
	args := strings.TrimSuffix(strings.Repeat("?,", len(t.columns)), ",")
	updates := make([]string, 0, len(t.columns)-1)
	for _, column := range t.columns[1:] {
		updates = append(updates, column+"=excluded."+column)
	}
	key := t.columns[0]
	where := "WHERE " + key + "=?"
	t.selectPrefix = "SELECT " + selectColumns + " FROM " + t.name + " "
	t.getSQL = t.selectPrefix + where
	t.selects.Store(where, t.getSQL)
	t.deleteSQL = "DELETE FROM " + t.name + " " + where
	t.insertSQL = "INSERT INTO " + t.name + "(" + columns + ") VALUES (" + args + ")"
	t.upsertSQL = t.insertSQL + " ON CONFLICT(" + key + ") DO UPDATE SET " + strings.Join(updates, ",")
	return t
}

func (t *table[T]) upsert() string { return t.upsertSQL }
func (t *table[T]) insert() string { return t.insertSQL }

func (t *table[T]) insertMany(n int) string {
	if query, ok := t.inserts.Load(n); ok {
		return query.(string)
	}
	_, params, _ := strings.Cut(t.insertSQL, " VALUES ")
	query := t.insertSQL + strings.Repeat(","+params, n-1)
	t.inserts.Store(n, query)
	return query
}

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

func (t *table[T]) putTable(ctx context.Context, d *DB, mask CatalogMask, v T) error {
	_, err := d.db.ExecuteTables(ctx, mask, t.upsert(), t.values(v)...)
	return err
}

func (t *table[T]) removeTable(ctx context.Context, d *DB, mask CatalogMask, id string) error {
	_, err := d.db.ExecuteTables(ctx, mask, t.deleteSQL, id)
	return err
}

func (t *table[T]) list(ctx context.Context, d *DB, suffix string, args ...any) ([]T, error) {
	return t.decodeRows(d.reader().Query(ctx, t.selectSQL(suffix), args...))
}

func (t *table[T]) decodeRows(rows sqlite.Rows, err error) ([]T, error) {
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
	rows, err := d.reader().Query(ctx, t.getSQL, id)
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
	name:       "media_items",
	columns:    strings.Fields("id kind title original_title sort_title year overview rating poster_key backdrop_key external_ids_json scrape_locked added_at updated_at pinyin_full pinyin_initials normalized grams derived_pinyin derived_initials local_title scrape_pending creator platform source_url metadata_json poster_fallback_url"),
	selectCols: strings.Fields("id kind title original_title sort_title year overview rating poster_key backdrop_key external_ids_json scrape_locked added_at updated_at pinyin_full pinyin_initials local_title scrape_pending creator platform source_url metadata_json poster_fallback_url"),
	values: func(v MediaItem) []any {
		v.removeLegacyTVmazeMetadata()
		full, initials, normalized, grams := itemIndex(v)
		return []any{v.ID, v.Kind, v.Title, v.OriginalTitle, v.SortTitle, v.Year, v.Overview, v.Rating, v.PosterKey, v.BackdropKey, v.ExternalIDsJSON, v.ScrapeLocked, timeValue(v.AddedAt), timeValue(v.UpdatedAt), v.PinyinFull, v.PinyinInitials, normalized, grams, full, initials, v.LocalTitle, v.scrapePending, v.Creator, v.Platform, v.SourceURL, v.MetadataJSON, v.PosterFallbackURL}
	},
	decode: func(r []any) MediaItem {
		item := MediaItem{
			ID: readText(r[0]), Kind: readText(r[1]), Title: readText(r[2]), OriginalTitle: readText(r[3]), SortTitle: readText(r[4]), Year: int(r[5].(int64)),
			Overview: readText(r[6]), Rating: r[7].(float64), PosterKey: readText(r[8]), BackdropKey: readText(r[9]), ExternalIDsJSON: readText(r[10]),
			ScrapeLocked: r[11].(int64) != 0, AddedAt: readTime(r[12].(int64)), UpdatedAt: readTime(r[13].(int64)),
			PinyinFull: readText(r[14]), PinyinInitials: readText(r[15]), LocalTitle: r[16].(int64) != 0, scrapePending: r[17].(int64) != 0,
			Creator: readText(r[18]), Platform: readText(r[19]), SourceURL: readText(r[20]), MetadataJSON: readText(r[21]), PosterFallbackURL: readText(r[22]),
		}
		item.removeLegacyTVmazeMetadata()
		return item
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
	name:       "media_files",
	columns:    strings.Fields("id item_id episode_id source_id path size etag duration_sec codec_summary_json is_local_copy origin_file_id file_stem mtime_ns display_name scan_assets"),
	selectCols: strings.Fields("id item_id episode_id source_id path size etag duration_sec codec_summary_json is_local_copy origin_file_id mtime_ns display_name scan_assets"),
	values: func(v MediaFile) []any {
		filename := firstText(v.DisplayName, path.Base(filepath.ToSlash(v.Path)))
		stem := strings.TrimSuffix(filename, path.Ext(filename))
		return []any{v.ID, nullable(v.ItemID), nullable(v.EpisodeID), v.SourceID, v.Path, v.Size, v.ETag, v.DurationSec, v.CodecSummaryJSON, v.IsLocalCopy, nullable(v.OriginFileID), stem, mtimeValue(v.ModTime), v.DisplayName, v.scanAssets}
	},
	decode: func(r []any) MediaFile {
		return MediaFile{
			ID: readText(r[0]), ItemID: readText(r[1]), EpisodeID: readText(r[2]), SourceID: readText(r[3]), Path: readText(r[4]),
			Size: r[5].(int64), ETag: readText(r[6]), DurationSec: r[7].(float64), CodecSummaryJSON: readText(r[8]), IsLocalCopy: r[9].(int64) != 0, OriginFileID: readText(r[10]), ModTime: readMtime(r[11].(int64)), DisplayName: readText(r[12]), scanAssets: readText(r[13]),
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
	columns: strings.Fields("id source_id remote_path local_path total_bytes done_bytes state etag speed_limit error origin_file_id auto_delete parent_id local_sha256 local_mtime_ns route catalog_json"),
	values: func(v Download) []any {
		return []any{v.ID, v.SourceID, v.RemotePath, v.LocalPath, v.TotalBytes, v.DoneBytes, v.State, v.ETag, v.SpeedLimit, v.Error, nullable(v.OriginFileID), v.AutoDelete, nullable(v.ParentID), v.LocalSHA256, v.LocalMTimeNS, v.Route, v.CatalogJSON}
	},
	decode: func(r []any) Download {
		return Download{
			ID: readText(r[0]), SourceID: readText(r[1]), RemotePath: readText(r[2]), LocalPath: readText(r[3]),
			TotalBytes: r[4].(int64), DoneBytes: r[5].(int64), State: readText(r[6]), ETag: readText(r[7]),
			SpeedLimit: r[8].(int64), Error: readText(r[9]), OriginFileID: readText(r[10]), AutoDelete: r[11].(int64) != 0, ParentID: readText(r[12]), LocalSHA256: readText(r[13]), LocalMTimeNS: r[14].(int64),
			Route: readText(r[15]), CatalogJSON: readText(r[16]),
		}
	},
})

const (
	itemsOrder     = "ORDER BY sort_title,title,id"
	filesOrder     = "ORDER BY path,id"
	episodesOrder  = "ORDER BY series_id, season_num, episode_num"
	progressOrder  = "ORDER BY last_played_at DESC,media_key"
	sourcesOrder   = "ORDER BY name,id"
	downloadsOrder = "ORDER BY rowid"
)

// EpisodeSummary holds per-series aggregate counts for fast catalog index builds
// when the database has too many episodes to eagerly load at cold start.
type EpisodeSummary struct {
	SeriesID  string
	Count     int
	MinSeason int
	MaxSeason int
}

// CatalogSnapshot contains the ordered rows needed to build the Welcome
// index. All seven lists come from one committed version of the database.
type CatalogSnapshot struct {
	Items           []MediaItem
	Files           []MediaFile
	Episodes        []Episode
	EpisodesLazy    bool
	EpisodeSummary  []EpisodeSummary
	Progress        []WatchProgress
	RemovedProgress []string
	Sources         []Source
	Favorites       []string
	Downloads       []Download
}

const (
	catalogItemsSQL          = "SELECT id,kind,title,original_title,sort_title,year,overview,rating,poster_key,backdrop_key,external_ids_json,scrape_locked,added_at,scrape_pending,creator,platform,source_url,metadata_json,poster_fallback_url FROM media_items"
	catalogFilesSQL          = "SELECT id,item_id,episode_id,source_id,path,size,duration_sec,codec_summary_json,is_local_copy,origin_file_id,mtime_ns,display_name FROM media_files"
	catalogEpsSQL            = "SELECT id,series_id,season_num,episode_num,title,overview,still_key,runtime_sec,air_date FROM episodes"
	catalogEpSummarySQL      = "SELECT series_id,COUNT(*),MIN(season_num),MAX(season_num) FROM episodes GROUP BY series_id"
	catalogActiveEpisodesSQL = `SELECT id,series_id,season_num,episode_num,title,overview,still_key,runtime_sec,air_date FROM episodes WHERE series_id IN (
		SELECT DISTINCT item_id FROM media_files WHERE item_id IS NOT NULL AND item_id<>''
		UNION
		SELECT DISTINCT e.series_id FROM episodes e WHERE e.id IN (SELECT episode_id FROM media_files WHERE episode_id IS NOT NULL AND episode_id<>'')
		UNION
		SELECT DISTINCT e.series_id FROM episodes e WHERE e.id IN (SELECT media_key FROM watch_progress)
	)`
	catalogProgressSQL = `SELECT media_key,position_sec,duration_sec,watched,last_played_at,updated_at,sync_rev,0
		FROM watch_progress UNION ALL SELECT key,0.0,0.0,0,0,updated_at,sync_rev,1
		FROM sync_tombstones WHERE kind='watch_progress' ORDER BY last_played_at DESC,media_key`
)

func (s *CatalogSnapshot) readProgress(rows sqlite.Rows, err error) error {
	if err != nil {
		return err
	}
	for _, row := range rows.Values {
		if row[7].(int64) != 0 {
			s.RemovedProgress = append(s.RemovedProgress, readText(row[0]))
		} else {
			s.Progress = append(s.Progress, progress.decode(row))
		}
	}
	return nil
}

func decodeCatalogItems(rows sqlite.Rows, err error) ([]MediaItem, error) {
	if err != nil {
		return nil, err
	}
	out := make([]MediaItem, len(rows.Values))
	for i, r := range rows.Values {
		out[i] = MediaItem{
			ID: readText(r[0]), Kind: readText(r[1]), Title: readText(r[2]), OriginalTitle: readText(r[3]),
			SortTitle: readText(r[4]), Year: int(r[5].(int64)), Overview: readText(r[6]), Rating: r[7].(float64),
			PosterKey: readText(r[8]), BackdropKey: readText(r[9]), ExternalIDsJSON: readText(r[10]),
			ScrapeLocked: r[11].(int64) != 0, AddedAt: readTime(r[12].(int64)), scrapePending: r[13].(int64) != 0,
			Creator: readText(r[14]), Platform: readText(r[15]), SourceURL: readText(r[16]), MetadataJSON: readText(r[17]), PosterFallbackURL: readText(r[18]),
		}
		out[i].removeLegacyTVmazeMetadata()
	}
	slices.SortFunc(out, func(a, b MediaItem) int {
		if c := strings.Compare(a.SortTitle, b.SortTitle); c != 0 {
			return c
		}
		if c := strings.Compare(a.Title, b.Title); c != 0 {
			return c
		}
		return strings.Compare(a.ID, b.ID)
	})
	return out, nil
}

func decodeCatalogFiles(rows sqlite.Rows, err error) ([]MediaFile, error) {
	if err != nil {
		return nil, err
	}
	out := make([]MediaFile, len(rows.Values))
	for i, r := range rows.Values {
		out[i] = MediaFile{
			ID: readText(r[0]), ItemID: readText(r[1]), EpisodeID: readText(r[2]), SourceID: readText(r[3]),
			Path: readText(r[4]), Size: r[5].(int64), DurationSec: r[6].(float64), CodecSummaryJSON: readText(r[7]),
			IsLocalCopy: r[8].(int64) != 0, OriginFileID: readText(r[9]), ModTime: readMtime(r[10].(int64)),
			DisplayName: readText(r[11]),
		}
	}
	slices.SortFunc(out, func(a, b MediaFile) int {
		if c := strings.Compare(a.Path, b.Path); c != 0 {
			return c
		}
		return strings.Compare(a.ID, b.ID)
	})
	return out, nil
}

func decodeCatalogEpisodes(rows sqlite.Rows, err error) ([]Episode, error) {
	if err != nil {
		return nil, err
	}
	out := make([]Episode, len(rows.Values))
	for i, r := range rows.Values {
		out[i] = Episode{
			ID: readText(r[0]), SeriesID: readText(r[1]), SeasonNum: int(r[2].(int64)), EpisodeNum: int(r[3].(int64)),
			Title: readText(r[4]), Overview: readText(r[5]), StillKey: readText(r[6]), RuntimeSec: r[7].(float64),
			AirDate: readText(r[8]),
		}
	}
	slices.SortFunc(out, func(a, b Episode) int {
		if c := strings.Compare(a.SeriesID, b.SeriesID); c != 0 {
			return c
		}
		if a.SeasonNum != b.SeasonNum {
			if a.SeasonNum < b.SeasonNum {
				return -1
			}
			return 1
		}
		if a.EpisodeNum < b.EpisodeNum {
			return -1
		}
		if a.EpisodeNum > b.EpisodeNum {
			return 1
		}
		return 0
	})
	return out, nil
}

func (d *DB) ReadCatalog(ctx context.Context) (CatalogSnapshot, error) {
	return d.ReadCatalogMasked(ctx, CatalogAll)
}

// ReadCatalogMasked loads only the tables selected by mask from a consistent
// snapshot of the database.
func (d *DB) ReadCatalogMasked(ctx context.Context, mask CatalogMask) (CatalogSnapshot, error) {
	return d.ReadCatalogFast(ctx, mask, 0)
}

func decodeEpisodeSummaries(rows sqlite.Rows, err error) ([]EpisodeSummary, error) {
	if err != nil {
		return nil, err
	}
	out := make([]EpisodeSummary, len(rows.Values))
	for i, r := range rows.Values {
		out[i] = EpisodeSummary{
			SeriesID:  readText(r[0]),
			Count:     int(r[1].(int64)),
			MinSeason: int(r[2].(int64)),
			MaxSeason: int(r[3].(int64)),
		}
	}
	return out, nil
}

func readCatalogEpisodesTx(query func(string, ...any) (sqlite.Rows, error), lazyThreshold int, snapshot *CatalogSnapshot) error {
	if lazyThreshold > 0 {
		rows, err := query("SELECT COUNT(*) FROM episodes")
		if err != nil {
			return err
		}
		var total int64
		if len(rows.Values) > 0 {
			total = rows.Values[0][0].(int64)
		}
		if total > int64(lazyThreshold) {
			snapshot.EpisodesLazy = true
			if snapshot.EpisodeSummary, err = decodeEpisodeSummaries(query(catalogEpSummarySQL)); err != nil {
				return err
			}
			snapshot.Episodes, err = decodeCatalogEpisodes(query(catalogActiveEpisodesSQL))
			return err
		}
	}
	var err error
	snapshot.Episodes, err = decodeCatalogEpisodes(query(catalogEpsSQL))
	return err
}

// ReadCatalogFast loads catalog tables selected by mask. When lazyThreshold > 0
// and the episodes table exceeds lazyThreshold rows, it loads per-series counts
// plus episodes for series with files or watch progress so cold start avoids
// marshaling tens of thousands of inactive episode rows across SQLite FFI.
func (d *DB) ReadCatalogFast(ctx context.Context, mask CatalogMask, lazyThreshold int) (CatalogSnapshot, error) {
	mask &= CatalogAll &^ CatalogWorks // WorkProjections reads the normalized metadata separately.
	if mask == 0 {
		return CatalogSnapshot{}, ctx.Err()
	}
	var snapshot CatalogSnapshot
	// Fast path: a single SELECT is already atomic in SQLite WAL mode and
	// avoids BEGIN/COMMIT FFI round trips on hot incremental reloads.
	if mask&(mask-1) == 0 && !(mask == CatalogEpisodes && lazyThreshold > 0) {
		r := d.reader()
		var err error
		switch mask {
		case CatalogItems:
			snapshot.Items, err = decodeCatalogItems(r.Query(ctx, catalogItemsSQL))
		case CatalogFiles:
			snapshot.Files, err = decodeCatalogFiles(r.Query(ctx, catalogFilesSQL))
		case CatalogEpisodes:
			snapshot.Episodes, err = decodeCatalogEpisodes(r.Query(ctx, catalogEpsSQL))
		case CatalogProgress:
			err = snapshot.readProgress(r.Query(ctx, catalogProgressSQL))
		case CatalogSources:
			snapshot.Sources, err = sources.decodeRows(r.Query(ctx, sources.selectSQL(sourcesOrder)))
		case CatalogFavorites:
			snapshot.Favorites, err = decodeFavorites(r.Query(ctx, listFavoritesSQL))
		case CatalogDownloads:
			snapshot.Downloads, err = downloads.decodeRows(r.Query(ctx, downloads.selectSQL(downloadsOrder)))
		}
		if err != nil {
			return CatalogSnapshot{}, err
		}
		return snapshot, nil
	}
	err := d.reader().TransactionFunc(ctx, func(tx *sqlite.Tx) error {
		var err error
		// Sequential table scans + in-memory Go sorting avoid SQLite's multi-MB
		// temp B-tree sorts and random secondary-index lookups on large catalogs.
		if mask&CatalogItems != 0 {
			if snapshot.Items, err = decodeCatalogItems(tx.Query(catalogItemsSQL)); err != nil {
				return err
			}
		}
		if mask&CatalogFiles != 0 {
			if snapshot.Files, err = decodeCatalogFiles(tx.Query(catalogFilesSQL)); err != nil {
				return err
			}
		}
		if mask&CatalogEpisodes != 0 {
			if err = readCatalogEpisodesTx(tx.Query, lazyThreshold, &snapshot); err != nil {
				return err
			}
		}
		if mask&CatalogProgress != 0 {
			if err = snapshot.readProgress(tx.Query(catalogProgressSQL)); err != nil {
				return err
			}
		}
		if mask&CatalogSources != 0 {
			if snapshot.Sources, err = sources.decodeRows(tx.Query(sources.selectSQL(sourcesOrder))); err != nil {
				return err
			}
		}
		if mask&CatalogFavorites != 0 {
			if snapshot.Favorites, err = decodeFavorites(tx.Query(listFavoritesSQL)); err != nil {
				return err
			}
		}
		if mask&CatalogDownloads != 0 {
			snapshot.Downloads, err = downloads.decodeRows(tx.Query(downloads.selectSQL(downloadsOrder)))
		}
		return err
	})
	if err != nil {
		return CatalogSnapshot{}, err
	}
	return snapshot, nil
}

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
	return d.db.TransactionFuncTables(ctx, CatalogSources, func(tx *sqlite.Tx) error {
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
	return sources.list(ctx, d, sourcesOrder)
}
func (d *DB) DeleteSource(ctx context.Context, id string) error {
	return d.deleteSyncable(ctx, SyncSource, id)
}

func (d *DB) PutMediaItem(ctx context.Context, v MediaItem) error {
	if !strings.Contains(v.MetadataJSON, "scrapeLanguage") {
		return items.putTable(ctx, d, CatalogItems, v)
	}
	return d.db.TransactionFuncTables(ctx, CatalogItems|CatalogWorks, func(tx *sqlite.Tx) error {
		if err := preserveIndexedTranslationsTx(tx, "?", v.ID); err != nil {
			return err
		}
		_, err := tx.Execute(items.upsert(), items.values(v)...)
		return err
	})
}
func (d *DB) GetMediaItem(ctx context.Context, id string) (MediaItem, error) {
	return items.get(ctx, d, id)
}
func (d *DB) ListMediaItems(ctx context.Context) ([]MediaItem, error) {
	return items.list(ctx, d, itemsOrder)
}
func (d *DB) DeleteMediaItem(ctx context.Context, id string) error { return items.remove(ctx, d, id) }

func (d *DB) PutEpisode(ctx context.Context, v Episode) error {
	return episodes.putTable(ctx, d, CatalogEpisodes, v)
}
func (d *DB) GetEpisode(ctx context.Context, id string) (Episode, error) {
	return episodes.get(ctx, d, id)
}
func (d *DB) ListEpisodes(ctx context.Context, seriesID string) ([]Episode, error) {
	return episodes.list(ctx, d, "WHERE series_id=? ORDER BY season_num,episode_num", seriesID)
}

// ListAllEpisodes returns episodes grouped by series and in playback order.
func (d *DB) ListAllEpisodes(ctx context.Context) ([]Episode, error) {
	return episodes.list(ctx, d, episodesOrder)
}
func (d *DB) DeleteEpisode(ctx context.Context, id string) error { return episodes.remove(ctx, d, id) }

func (d *DB) PutMediaFile(ctx context.Context, v MediaFile) error {
	return files.putTable(ctx, d, CatalogFiles, v)
}

var rememberFileSQL = files.insert() + " ON CONFLICT DO NOTHING"

// RememberMediaFile gives an unscanned entry a progress key without
// overwriting metadata if a scanner indexes it concurrently.
func (d *DB) RememberMediaFile(ctx context.Context, v MediaFile) error {
	_, err := d.db.ExecuteTables(ctx, CatalogFiles, rememberFileSQL, files.values(v)...)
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
	return files.list(ctx, d, filesOrder)
}

// CountMediaFilesBySource counts originals without decoding individual files.
// Sources with no originals have the map's zero value.
func (d *DB) CountMediaFilesBySource(ctx context.Context) (map[string]int, error) {
	rows, err := d.reader().Query(ctx, "SELECT source_id, COUNT(*) FROM media_files WHERE is_local_copy=0 GROUP BY source_id")
	if err != nil {
		return nil, err
	}
	counts := make(map[string]int, len(rows.Values))
	for _, row := range rows.Values {
		counts[row[0].(string)] = int(row[1].(int64))
	}
	return counts, nil
}

func (d *DB) ListSeriesMediaFiles(ctx context.Context, seriesID string) ([]MediaFile, error) {
	return files.list(ctx, d, "WHERE episode_id IN (SELECT id FROM episodes WHERE series_id=?) ORDER BY path,id", seriesID)
}

func (d *DB) ListLocalCopies(ctx context.Context, originID string) ([]MediaFile, error) {
	return files.list(ctx, d, "WHERE origin_file_id=? AND is_local_copy=1 ORDER BY id", originID)
}
func (d *DB) DeleteMediaFile(ctx context.Context, id string) error { return files.remove(ctx, d, id) }

func (d *DB) PutWatchProgress(ctx context.Context, v WatchProgress) error {
	return d.db.TransactionFuncTables(ctx, CatalogProgress, func(tx *sqlite.Tx) error {
		return putWatchProgress(tx, v)
	})
}

// PutIndexedWatchProgress keeps the per-file checkpoint and its scraped
// episode or movie checkpoint in the same transaction.
func (d *DB) PutIndexedWatchProgress(ctx context.Context, v WatchProgress, workID string) error {
	return d.db.TransactionFuncTables(ctx, CatalogProgress, func(tx *sqlite.Tx) error {
		if err := putWatchProgress(tx, v); err != nil {
			return err
		}
		if workID == "" || workID == v.MediaKey {
			return nil
		}
		old, err := txGet(tx, progress, "WHERE media_key=?", workID)
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		if old.LastPlayedAt.After(v.LastPlayedAt) {
			return nil
		}
		v.MediaKey, v.SyncRev = workID, 0
		return putWatchProgress(tx, v)
	})
}

func putWatchProgress(tx *sqlite.Tx, v WatchProgress) error {
	record := watchRecord(v)
	if err := nextSyncStamp(tx, &record); err != nil {
		return err
	}
	record, err := record.canonical()
	if err != nil {
		return err
	}
	return applyLiveSync(tx, record)
}
func (d *DB) GetWatchProgress(ctx context.Context, key string) (WatchProgress, error) {
	return progress.get(ctx, d, key)
}
func (d *DB) ListWatchProgress(ctx context.Context) ([]WatchProgress, error) {
	return progress.list(ctx, d, progressOrder)
}
func (d *DB) DeleteWatchProgress(ctx context.Context, key string) error {
	return d.deleteSyncable(ctx, SyncWatch, key)
}

func (d *DB) PutDownload(ctx context.Context, v Download) error {
	return downloads.putTable(ctx, d, CatalogDownloads, v)
}
func (d *DB) GetDownload(ctx context.Context, id string) (Download, error) {
	return downloads.get(ctx, d, id)
}
func (d *DB) ListDownloads(ctx context.Context) ([]Download, error) {
	return downloads.list(ctx, d, downloadsOrder)
}
func (d *DB) ListDownloadChildren(ctx context.Context, id string) ([]Download, error) {
	return downloads.list(ctx, d, "WHERE parent_id=? ORDER BY rowid", id)
}
func (d *DB) DeleteDownload(ctx context.Context, id string) error {
	return downloads.removeTable(ctx, d, CatalogDownloads, id)
}

// InsertDownloads atomically enqueues a batch, preserving the parent-before-child order.
func (d *DB) InsertDownloads(ctx context.Context, batch []Download) error {
	statements := make([]sqlite.Statement, 0, len(batch))
	for _, v := range batch {
		statements = append(statements, sqlite.Statement{SQL: downloads.insert(), Args: downloads.values(v)})
	}
	_, err := d.db.TransactionTables(ctx, CatalogDownloads, statements)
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
	mask := CatalogDownloads
	if copy != nil {
		batch = append(batch, sqlite.Statement{SQL: files.upsert(), Args: files.values(*copy)})
		mask |= CatalogFiles
	}
	_, err := d.db.TransactionTables(ctx, mask, batch)
	return err
}

func (d *DB) RemoveDownloadCopy(ctx context.Context, id, copyID string) error {
	_, err := d.db.TransactionTables(ctx, CatalogDownloads|CatalogFiles, []sqlite.Statement{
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

func txList[T any](tx *sqlite.Tx, t *table[T], suffix string, args ...any) ([]T, error) {
	return t.decodeRows(tx.Query(t.selectSQL(suffix), args...))
}
