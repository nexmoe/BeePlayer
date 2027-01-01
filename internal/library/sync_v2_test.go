package library

import (
	"bytes"
	"compress/zlib"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/plugins/sqlite"
	"github.com/nexmoe/BeePlayer/internal/vfs"
)

func openSyncV2TestDB(t *testing.T, location string) *DB {
	t.Helper()
	db, err := Open(t.Context(), location)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Error(err)
		}
	})
	return db
}

func requireSyncV2OK(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func TestSyncV2MigratesVersionSeven(t *testing.T) {
	ctx := t.Context()
	filename := filepath.Join(t.TempDir(), "v7.sqlite")
	legacy, err := sqlite.Open(ctx, filename, sqlite.OpenOptions{})
	requireSyncV2OK(t, err)
	err = legacy.TransactionFunc(ctx, func(tx *sqlite.Tx) error {
		for _, query := range schema {
			if _, err := tx.Execute(query); err != nil {
				return err
			}
		}
		if err := migrateLibraryIndex(tx); err != nil {
			return err
		}
		for _, column := range []string{"creator", "platform", "source_url", "metadata_json"} {
			if _, err := tx.Execute("ALTER TABLE media_items ADD COLUMN " + column + " TEXT NOT NULL DEFAULT ''"); err != nil {
				return err
			}
		}
		if err := createFTSTriggers(tx); err != nil {
			return err
		}
		for _, query := range onlineSchema {
			if _, err := tx.Execute(query); err != nil {
				return err
			}
		}
		for _, query := range []string{
			`CREATE TABLE schema_versions(version INTEGER PRIMARY KEY NOT NULL)`,
			`INSERT INTO schema_versions VALUES (7)`,
			`INSERT INTO media_items(id,kind,title,original_title,sort_title,year,overview,rating,poster_key,backdrop_key,
				external_ids_json,scrape_locked,added_at,updated_at,pinyin_full,pinyin_initials)
				VALUES ('movie','movie','Legacy Movie','','',2002,'',0,'art','','',0,1,1,'','')`,
			`INSERT INTO catalog_items VALUES ('card','online','{}')`,
		} {
			if _, err := tx.Execute(query); err != nil {
				return err
			}
		}
		return nil
	})
	requireSyncV2OK(t, errors.Join(err, legacy.Close()))

	db := openSyncV2TestDB(t, filename)
	rows, err := db.reader().Query(ctx, "SELECT MAX(version) FROM schema_versions")
	requireSyncV2OK(t, err)
	if version := rows.Values[0][0]; version != int64(schemaVersion) {
		t.Fatalf("schema version = %v, want %d", version, schemaVersion)
	}
	item, err := db.GetMediaItem(ctx, "movie")
	requireSyncV2OK(t, err)
	if item.Title != "Legacy Movie" || item.PosterKey != "art" || item.PosterFallbackURL != "" {
		t.Fatalf("migrated item = %+v", item)
	}
	rows, err = db.reader().Query(ctx, "SELECT id FROM catalog_items")
	requireSyncV2OK(t, err)
	if len(rows.Values) != 1 || rows.Values[0][0] != "card" {
		t.Fatalf("migrated catalog rows = %v", rows.Values)
	}
	work, err := db.GetWork(ctx, item.ID)
	requireSyncV2OK(t, err)
	if work.Item.Title != item.Title || work.ID == item.ID {
		t.Fatalf("migrated work = %+v", work)
	}
	item.PosterFallbackURL = "https://example.test/poster.jpg"
	requireSyncV2OK(t, db.PutMediaItem(ctx, item))
	catalog, err := db.ReadCatalogMasked(ctx, CatalogItems)
	requireSyncV2OK(t, err)
	if len(catalog.Items) != 1 || catalog.Items[0].PosterFallbackURL != item.PosterFallbackURL {
		t.Fatalf("catalog item poster fallback = %+v", catalog.Items)
	}
}

func TestSyncV2OutboxCursorAndTombstones(t *testing.T) {
	ctx := t.Context()
	filename := filepath.Join(t.TempDir(), "sync.sqlite")
	db := openSyncV2TestDB(t, filename)

	op := OutboxEntry{Domain: SyncDomainPlayback, Kind: SyncKindWatch, EntityKey: "one", HLC: "01", Payload: []byte("first")}
	requireSyncV2OK(t, db.EnqueueSyncOp(ctx, op))
	inFlight, err := db.ListSyncOutbox(ctx, 1)
	requireSyncV2OK(t, err)
	if len(inFlight) != 1 {
		t.Fatalf("in-flight entries = %+v", inFlight)
	}
	op.HLC, op.Payload = "02", []byte("replacement")
	requireSyncV2OK(t, db.EnqueueSyncOp(ctx, op))
	favorite := OutboxEntry{Domain: op.Domain, Kind: SyncKindFavorite, EntityKey: op.EntityKey, HLC: "02", Deleted: true}
	requireSyncV2OK(t, db.EnqueueSyncOp(ctx, favorite))
	requireSyncV2OK(t, db.EnqueueSyncOp(ctx, inFlight[0]))
	count, err := db.CountSyncOutbox(ctx)
	requireSyncV2OK(t, err)
	if count != 2 {
		t.Fatalf("coalesced outbox count = %d, want 2", count)
	}
	requireSyncV2OK(t, db.AckSyncOutbox(ctx, inFlight[0].ID))
	requireSyncV2OK(t, db.DeleteSyncOutboxKeys(ctx, inFlight))
	batch, err := db.ListSyncOutbox(ctx, 0)
	requireSyncV2OK(t, err)
	if len(batch) != 2 || batch[0].ID <= inFlight[0].ID || batch[0].HLC != op.HLC ||
		!bytes.Equal(batch[0].Payload, op.Payload) || !batch[1].Deleted || len(batch[1].Payload) != 0 {
		t.Fatalf("pending batch = %+v", batch)
	}
	requireSyncV2OK(t, db.DeleteSyncOutboxKeys(ctx, batch[1:]))
	requireSyncV2OK(t, db.AckSyncOutbox(ctx, batch[0].ID))
	count, err = db.CountSyncOutbox(ctx)
	requireSyncV2OK(t, err)
	if count != 0 {
		t.Fatalf("acknowledged outbox count = %d", count)
	}

	requireSyncV2OK(t, db.SetSyncCursor(ctx, "icloud", "playback", "first"))
	requireSyncV2OK(t, db.SetSyncCursor(ctx, "icloud", "playback", "next"))
	requireSyncV2OK(t, db.SetSyncCursor(ctx, "icloud", "library", "other"))
	now := time.Now()
	cutoff := now.Add(-SyncTombstoneRetention).UnixMilli()
	requireSyncV2OK(t, db.RecordSyncTombstoneV2(ctx, op.Domain, op.Kind, "old", "02", cutoff-1))
	requireSyncV2OK(t, db.RecordSyncTombstoneV2(ctx, op.Domain, op.Kind, "recent", "02", cutoff))
	requireSyncV2OK(t, db.RecordSyncTombstoneV2(ctx, op.Domain, op.Kind, "recent", "01", cutoff-10))
	requireSyncV2OK(t, db.Close())

	db = openSyncV2TestDB(t, filename)
	for _, tt := range []struct{ transport, scope, want string }{
		{"icloud", "playback", "next"}, {"icloud", "library", "other"}, {"other", "playback", ""},
	} {
		got, err := db.GetSyncCursor(ctx, tt.transport, tt.scope)
		requireSyncV2OK(t, err)
		if got != tt.want {
			t.Errorf("cursor (%s, %s) = %q, want %q", tt.transport, tt.scope, got, tt.want)
		}
	}
	removed, err := db.GCTombstonesV2(ctx, cutoff)
	requireSyncV2OK(t, err)
	if removed != 1 {
		t.Fatalf("tombstones removed = %d, want 1", removed)
	}
	if _, ok, err := db.GetSyncTombstoneV2(ctx, op.Domain, op.Kind, "old"); err != nil || ok {
		t.Fatalf("old tombstone exists = %v, err = %v", ok, err)
	}
	tomb, ok, err := db.GetSyncTombstoneV2(ctx, op.Domain, op.Kind, "recent")
	requireSyncV2OK(t, err)
	if !ok || tomb.HLC != "02" || tomb.DeletedAtMS != cutoff {
		t.Fatalf("recent tombstone = %+v, exists = %v", tomb, ok)
	}
}

func TestSyncV2PlaybackRoundTrip(t *testing.T) {
	ctx := t.Context()
	src := openSyncV2TestDB(t, ":memory:")
	filename := filepath.Join(t.TempDir(), "playback.sqlite")
	dst := openSyncV2TestDB(t, filename)
	card := vfs.CatalogCard{ID: "show", MediaKind: "series", Categories: []string{"Drama"},
		PluginMetadata: vfs.PluginMetadata{Title: "Online Show", ArtworkURL: "https://art.example.test/clean.jpg"}}
	record := CatalogRecord{SourceID: "online", Card: card}
	catalogID := CatalogItemID(record.SourceID, card.ID)
	episode := vfs.CatalogEpisode{Path: "show/s01e02", Name: "Second episode", Season: 1, Episode: 2,
		Sources: []string{"https://stream.example.test/watch?signed=secret"}}
	key := MediaFileID(record.SourceID, episode.Path)
	requireSyncV2OK(t, src.PutCatalogProgress(ctx, CatalogPlayback{record, episode}, WatchProgress{
		MediaKey: key, PositionSec: 2530, DurationSec: 3600, LastPlayedAt: time.Now(),
	}))
	on, err := src.ToggleCatalogFavorite(ctx, record)
	requireSyncV2OK(t, err)
	if !on {
		t.Fatal("catalog favorite was not added")
	}
	requireSyncV2OK(t, src.PutWatchProgress(ctx, WatchProgress{MediaKey: "/private/home/movies/local.mkv", PositionSec: 5}))
	// Model an earlier catalog row carrying fields that saveCatalogRecord
	// would now discard. The export boundary must sanitize them again.
	_, err = src.db.Execute(ctx, "UPDATE catalog_items SET card_json=? WHERE id=?",
		`{"id":"show","mediaKind":"series","title":"Online Show","categories":["Drama"],"artworkUrl":"https://art.example.test/clean.jpg","backdropUrl":"https://stream.example.test/back?token=secret","streamUrl":"https://stream.example.test/watch?signed=secret","filters":{"private":["secret"]}}`, catalogID)
	requireSyncV2OK(t, err)
	entries, err := src.ExportPlayback(ctx)
	requireSyncV2OK(t, err)
	if len(entries) != 4 {
		t.Fatalf("playback entry count = %d, want 4", len(entries))
	}
	for _, entry := range entries {
		if strings.Contains(string(entry.Payload), "secret") || strings.Contains(entry.EntityKey, "private") {
			t.Fatalf("playback entry exposed local or transient data: %+v", entry)
		}
	}
	// A signed artwork URL received from a peer is discarded on apply.
	var incoming syncCatalogItem
	requireSyncV2OK(t, json.Unmarshal(entries[0].Payload, &incoming))
	incoming.Card.ArtworkURL = "https://art.example.test/clean.jpg?token=secret"
	entries[0].Payload, err = json.Marshal(incoming)
	requireSyncV2OK(t, err)
	slices.Reverse(entries)
	requireSyncV2OK(t, dst.ApplyPlayback(ctx, entries))
	restored, err := dst.PersonalCatalog(ctx)
	requireSyncV2OK(t, err)
	watch, err := dst.GetWatchProgress(ctx, key)
	requireSyncV2OK(t, err)
	favorites, err := dst.ListFavorites(ctx)
	requireSyncV2OK(t, err)
	if restored.Items[catalogID].Card.Title != card.Title || restored.Plays[key].Episode.Episode != 2 ||
		restored.Items[catalogID].Card.ArtworkURL != "" || watch.PositionSec != 2530 ||
		!slices.Equal(favorites, []string{catalogID}) {
		t.Fatalf("restored playback: catalog=%+v, watch=%+v, favorites=%v", restored, watch, favorites)
	}
	requireSyncV2OK(t, dst.Close())
	dst = openSyncV2TestDB(t, filename)
	out, err := dst.ExportPlayback(ctx)
	requireSyncV2OK(t, err)
	for _, entry := range entries {
		if !slices.ContainsFunc(out, func(op OutboxEntry) bool {
			return op.Kind == entry.Kind && op.EntityKey == entry.EntityKey && op.HLC == entry.HLC
		}) {
			t.Fatalf("round trip lost exact HLC for %s: %s", entry.Kind, entry.HLC)
		}
	}
}

func TestSyncV2PlaybackWatchMerge(t *testing.T) {
	ctx := t.Context()
	db := openSyncV2TestDB(t, ":memory:")
	stamp := func(ms int64, logical int, node string) string {
		return fmt.Sprintf("%016x-%04x-%s", ms, logical, node)
	}
	const initial = 1_700_000_000_000
	high := WatchProgress{MediaKey: "file:movie", PositionSec: 2530, DurationSec: 2600, Watched: true}
	low := WatchProgress{MediaKey: high.MediaKey, PositionSec: 3, DurationSec: high.DurationSec}
	requireSyncV2OK(t, db.ApplyPlaybackWatch(ctx, high, stamp(initial, 0, "a")))
	requireSyncV2OK(t, db.ApplyPlaybackWatch(ctx, low, stamp(initial+60_000, 0, "b")))
	requireSyncV2OK(t, db.ApplyPlaybackWatch(ctx, low, stamp(initial-1, 0, "z")))
	watch, err := db.GetWatchProgress(ctx, high.MediaKey)
	requireSyncV2OK(t, err)
	if !watch.Watched || watch.PositionSec != high.PositionSec {
		t.Fatalf("watch guard lost completed progress: %+v", watch)
	}

	reverse := openSyncV2TestDB(t, ":memory:")
	requireSyncV2OK(t, reverse.ApplyPlaybackWatch(ctx, low, stamp(initial+60_000, 0, "b")))
	requireSyncV2OK(t, reverse.ApplyPlaybackWatch(ctx, high, stamp(initial, 0, "a")))
	watch, err = reverse.GetWatchProgress(ctx, high.MediaKey)
	requireSyncV2OK(t, err)
	if !watch.Watched || watch.PositionSec != high.PositionSec {
		t.Fatalf("watch merge depends on arrival order: %+v", watch)
	}

	latest := stamp(initial+60_001, 5, "a")
	requireSyncV2OK(t, db.ApplyPlaybackWatch(ctx, low, latest))
	low.PositionSec = 20
	requireSyncV2OK(t, db.ApplyPlaybackWatch(ctx, low, stamp(initial+60_001, 4, "z")))
	watch, err = db.GetWatchProgress(ctx, high.MediaKey)
	requireSyncV2OK(t, err)
	if watch.Watched || watch.PositionSec != 3 {
		t.Fatalf("watch should accept the reset outside the guard window: %+v", watch)
	}
	deleted := OutboxEntry{Domain: SyncDomainPlayback, Kind: SyncKindWatch, EntityKey: high.MediaKey, HLC: latest, Deleted: true}
	requireSyncV2OK(t, db.ApplyPlayback(ctx, []OutboxEntry{deleted}))
	requireSyncV2OK(t, db.ApplyPlaybackWatch(ctx, high, latest))
	if _, err := db.GetWatchProgress(ctx, high.MediaKey); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("live row won a tied deletion: %v", err)
	}
	newer := stamp(initial+60_001, 5, "b")
	requireSyncV2OK(t, db.ApplyPlaybackWatch(ctx, high, newer))
	ops, err := db.ExportPlayback(ctx)
	requireSyncV2OK(t, err)
	if len(ops) != 1 || ops[0].Deleted || ops[0].HLC != newer {
		t.Fatalf("newer live revision was not exported: %+v", ops)
	}
}

func TestSyncV2LibrarySourceFiltering(t *testing.T) {
	ctx := t.Context()
	db := openSyncV2TestDB(t, ":memory:")
	dest := openSyncV2TestDB(t, ":memory:")
	for _, tt := range []struct {
		kind   string
		config bool
		index  bool
	}{
		{"local", false, false},
		{"emby", true, false}, {"jellyfin", true, false}, {"plex", true, false}, {"fnos", true, false},
		{"catalog", true, false},
		{"plugin", true, true}, {"plugin:provider", true, true},
		{"smb", true, true}, {"webdav", true, true}, {"s3", true, true}, {"r2", true, true},
		{"ftp", true, true}, {"sftp", true, true}, {"nfs", true, true}, {"http", true, true}, {"https", true, true},
		{"", false, false},
	} {
		if IsConfigSyncableSourceKind(tt.kind) != tt.config || IsIndexSyncableSourceKind(tt.kind) != tt.index {
			t.Errorf("unexpected sync policy for %q", tt.kind)
		}
		if tt.kind == "" {
			continue
		}
		source := Source{ID: tt.kind, Kind: tt.kind, Name: tt.kind, Endpoint: "https://nas.example.test", SecretRef: "keychain-only"}
		if tt.kind == "plugin" {
			source.ConfigJSON = `{"pluginId":"example.catalog","providerKey":"catalog","pluginFields":{"mode":"cms","url":"https://plugin.example.test","key":"private"}}`
		}
		requireSyncV2OK(t, db.PutSource(ctx, source))
		idx, err := db.ExportLibraryIndexCheckpoint(ctx, source.ID)
		if tt.index {
			requireSyncV2OK(t, err)
			if idx.SourceID != source.ID || idx.SourceKind != source.Kind {
				t.Errorf("wrong source checkpoint: %+v", idx)
			}
		} else if !errors.Is(err, fs.ErrInvalid) || idx.SourceID != "" {
			t.Errorf("exported non-index-syncable source %q: %+v, %v", tt.kind, idx, err)
		}
	}
	requireSyncV2OK(t, dest.PutSource(ctx, Source{ID: "plugin", Kind: "plugin", UpdatedAt: time.Unix(1, 0),
		SecretRef: "destination-keychain", ConfigJSON: `{"pluginFields":{"mode":"old","deviceOption":"keep"}}`}))
	entries, err := db.ExportLibrarySources(ctx)
	requireSyncV2OK(t, err)
	if len(entries) != 16 {
		t.Fatalf("source entries = %d, want 16", len(entries))
	}
	for _, entry := range entries {
		if entry.EntityKey == "local" || bytes.Contains(entry.Payload, []byte("keychain-only")) || bytes.Contains(entry.Payload, []byte("private")) {
			t.Fatalf("source export leaked local configuration: %s", entry.Payload)
		}
		if entry.EntityKey == "plugin" {
			var public SyncSourceValue
			requireSyncV2OK(t, json.Unmarshal(entry.Payload, &public))
			public.Config = json.RawMessage(`{"pluginId":"example.catalog","providerKey":"catalog","password":"attack",
				"secret_ref":"attack","pluginFields":{"mode":"cms","url":"https://plugin.example.test","password":"attack","key":"attack"}}`)
			entry.Payload, err = json.Marshal(public)
			requireSyncV2OK(t, err)
		}
		requireSyncV2OK(t, dest.ApplyLibrarySource(ctx, entry))
	}
	plugin, err := dest.GetSource(ctx, "plugin")
	requireSyncV2OK(t, err)
	var cfg vfs.SourceConfig
	requireSyncV2OK(t, json.Unmarshal([]byte(plugin.ConfigJSON), &cfg))
	if plugin.SecretRef != "destination-keychain" || strings.Contains(plugin.ConfigJSON, "attack") ||
		cfg.PluginID != "example.catalog" || cfg.ProviderKey != "catalog" || cfg.PluginFields["mode"] != "cms" ||
		cfg.PluginFields["url"] != "https://plugin.example.test" || cfg.PluginFields["deviceOption"] != "keep" {
		t.Fatalf("restored plugin source = %+v", plugin)
	}
	localPayload := []byte(`{"kind":"local","name":"Local","endpoint":"/private/home"}`)
	err = dest.ApplyLibrarySource(ctx, OutboxEntry{Domain: SyncDomainLibrary, Kind: SyncKindSource, EntityKey: "local",
		HLC: legacyHLC(time.Now().UnixMicro(), 0), Payload: localPayload})
	if !errors.Is(err, fs.ErrInvalid) {
		t.Fatalf("accepted local source payload: %v", err)
	}
	requireSyncV2OK(t, dest.PutSource(ctx, Source{ID: "local", Kind: "local"}))
	err = dest.ApplyLibrarySource(ctx, OutboxEntry{Domain: SyncDomainLibrary, Kind: SyncKindSource, EntityKey: "local",
		HLC: legacyHLC(time.Now().UnixMicro(), 0), Deleted: true})
	if !errors.Is(err, fs.ErrInvalid) {
		t.Fatalf("accepted a remote delete of a local source: %v", err)
	}
}

func TestSyncV2LibraryCheckpointScopeAndScrapePriority(t *testing.T) {
	ctx := t.Context()
	src := openSyncV2TestDB(t, ":memory:")
	dst := openSyncV2TestDB(t, ":memory:")
	for _, db := range []*DB{src, dst} {
		requireSyncV2OK(t, db.PutSource(ctx, Source{ID: "nas", Kind: "smb", SecretRef: "local-ref", ScanEnabled: true}))
		requireSyncV2OK(t, db.PutSource(ctx, Source{ID: "other", Kind: "local"}))
	}
	fallback := "https://art.example.test/poster.jpg"
	requireSyncV2OK(t, src.PutMediaItem(ctx, MediaItem{ID: "movie", Kind: "movie", Title: "Remote movie",
		PosterFallbackURL: fallback, scrapePending: true, PinyinFull: "legacy derived search data"}))
	requireSyncV2OK(t, src.PutMediaItem(ctx, MediaItem{ID: "local-side", Kind: "movie", Title: "Local-only", scrapePending: true}))
	requireSyncV2OK(t, src.PutMediaItem(ctx, MediaItem{ID: "separate", Kind: "movie", Title: "Separate remote movie", PosterFallbackURL: fallback, scrapePending: true}))
	requireSyncV2OK(t, src.PutMediaFile(ctx, MediaFile{ID: "file-one", ItemID: "movie", SourceID: "nas", Path: "movie.mkv"}))
	requireSyncV2OK(t, src.PutMediaFile(ctx, MediaFile{ID: "file-two", ItemID: "separate", SourceID: "nas", Path: "separate.mkv"}))
	requireSyncV2OK(t, src.PutMediaFile(ctx, MediaFile{ID: "file-copy", ItemID: "local-side", SourceID: "nas", Path: "copy.mkv", IsLocalCopy: true, OriginFileID: "file-one"}))
	requireSyncV2OK(t, src.PutMediaFile(ctx, MediaFile{ID: "file-other", ItemID: "local-side", SourceID: "other", Path: "other.mkv"}))
	requireSyncV2OK(t, dst.PutMediaItem(ctx, MediaItem{ID: "movie", Kind: "movie", Title: "My manual title", ScrapeLocked: true, scrapePending: true}))
	requireSyncV2OK(t, dst.PutMediaItem(ctx, MediaItem{ID: "local-side", Kind: "movie", Title: "Untouched", scrapePending: true}))
	requireSyncV2OK(t, dst.PutMediaFile(ctx, MediaFile{ID: "file-other", ItemID: "local-side", SourceID: "other", Path: "other.mkv"}))

	idx, err := src.ExportLibraryIndexCheckpoint(ctx, "nas")
	requireSyncV2OK(t, err)
	if len(idx.Items) != 2 || len(idx.Files) != 2 || len(idx.Episodes) != 0 {
		t.Fatalf("wrong checkpoint scope: %+v", idx)
	}
	raw, err := json.Marshal(idx)
	requireSyncV2OK(t, err)
	for _, excluded := range []string{"is_local_copy", "origin_file_id", "local-side", "derived_pinyin", "derived_initials", "normalized", "grams", "scrape_pending", "legacy derived search data", "local-ref"} {
		if bytes.Contains(raw, []byte(excluded)) {
			t.Errorf("checkpoint includes %q: %s", excluded, raw)
		}
	}
	requireSyncV2OK(t, dst.ImportLibraryIndexCheckpoint(ctx, idx))
	for id, want := range map[string]struct {
		title, poster   string
		locked, pending bool
	}{
		"movie":      {"My manual title", "", true, false},
		"local-side": {"Untouched", "", false, true},
		"separate":   {"Separate remote movie", fallback, false, false},
	} {
		item, err := dst.GetMediaItem(ctx, id)
		requireSyncV2OK(t, err)
		if item.Title != want.title || item.ScrapeLocked != want.locked || item.ScrapePending() != want.pending || item.PosterFallbackURL != want.poster {
			t.Errorf("item %q = %+v, want %+v", id, item, want)
		}
	}
	// A cross-source file collision fails the whole transaction, including
	// any earlier metadata updates and the temporary FTS trigger changes.
	idx.Items[1].Title = "Must roll back"
	idx.Files[1].ID = "file-other"
	if err := dst.ImportLibraryIndexCheckpoint(ctx, idx); !errors.Is(err, fs.ErrInvalid) {
		t.Fatalf("expected source identity conflict, got %v", err)
	}
	item, err := dst.GetMediaItem(ctx, "separate")
	requireSyncV2OK(t, err)
	if item.Title != "Separate remote movie" {
		t.Fatalf("failed checkpoint modified item: %+v", item)
	}
	item.Title = "New searchable title"
	requireSyncV2OK(t, dst.PutMediaItem(ctx, item))
	rows, err := dst.reader().Query(ctx, "SELECT item_id FROM media_fts WHERE media_fts MATCH 'searchable'")
	requireSyncV2OK(t, err)
	if len(rows.Values) != 1 || rows.Values[0][0] != item.ID {
		t.Fatalf("FTS trigger stopped after a rolled back checkpoint: %+v", rows.Values)
	}
}

func TestSyncV2LibraryCheckpointLarge(t *testing.T) {
	ctx := t.Context()
	src := openSyncV2TestDB(t, filepath.Join(t.TempDir(), "desktop.sqlite"))
	dst := openSyncV2TestDB(t, filepath.Join(t.TempDir(), "receiver.sqlite"))
	requireSyncV2OK(t, src.PutSource(ctx, Source{ID: "nas", Kind: "smb", Endpoint: "nas.example.test"}))
	const movies, series, episodesPerSeries = 1000, 100, 50
	requireSyncV2OK(t, src.db.TransactionFunc(ctx, func(tx *sqlite.Tx) error {
		if err := dropFTSTriggers(tx); err != nil {
			return err
		}
		for n := range movies + series {
			kind := "movie"
			if n >= movies {
				kind = "series"
			}
			id := fmt.Sprintf("%s-%04d", kind, n)
			title := fmt.Sprintf("Feature Number %04d", n)
			if n == 0 {
				title = "無間道"
			}
			item := MediaItem{ID: id, Kind: kind, Title: title, Year: 2000 + n%30, Overview: "A title with scraped metadata",
				PosterKey: "poster-" + id, BackdropKey: "backdrop-" + id, PosterFallbackURL: "https://art.example.test/" + id + ".jpg",
				ExternalIDsJSON: fmt.Sprintf(`{"tmdb":"%d"}`, n+10000), MetadataJSON: `{"genres":["Drama"]}`, scrapePending: true}
			if _, err := tx.Execute(items.insert(), items.values(item)...); err != nil {
				return err
			}
			for ep := range episodesPerSeries {
				f := MediaFile{SourceID: "nas", ItemID: id, Path: id + ".mkv", Size: 2_000_000_000, DurationSec: 4200,
					CodecSummaryJSON: `{"video":"hevc","audio":"aac","width":1920,"height":1080}`}
				if kind == "series" {
					e := Episode{ID: fmt.Sprintf("%s-ep-%02d", id, ep), SeriesID: id, SeasonNum: 1, EpisodeNum: ep + 1,
						Title: fmt.Sprintf("Episode %02d", ep+1), Overview: "Episode overview", RuntimeSec: 2700, StillKey: fmt.Sprintf("still-%s-%02d", id, ep)}
					if _, err := tx.Execute(episodes.insert(), episodes.values(e)...); err != nil {
						return err
					}
					f.ItemID, f.EpisodeID, f.Path = "", e.ID, id+"/"+e.ID+".mkv"
				}
				f.ID = MediaFileID(f.SourceID, f.Path)
				if _, err := tx.Execute(files.insert(), files.values(f)...); err != nil {
					return err
				}
				if kind == "movie" {
					break
				}
			}
		}
		return createFTSTriggers(tx)
	}))
	idx, err := src.ExportLibraryIndexCheckpoint(ctx, "nas")
	requireSyncV2OK(t, err)
	if len(idx.Items) != movies+series || len(idx.Episodes) != series*episodesPerSeries || len(idx.Files) != movies+series*episodesPerSeries {
		t.Fatalf("checkpoint counts: %d items, %d episodes, %d files", len(idx.Items), len(idx.Episodes), len(idx.Files))
	}
	var compressed bytes.Buffer
	writer := zlib.NewWriter(&compressed)
	requireSyncV2OK(t, json.NewEncoder(writer).Encode(idx))
	requireSyncV2OK(t, writer.Close())
	size := compressed.Len()
	reader, err := zlib.NewReader(bytes.NewReader(compressed.Bytes()))
	requireSyncV2OK(t, err)
	var decoded LibrarySourceIndex
	requireSyncV2OK(t, json.NewDecoder(reader).Decode(&decoded))
	requireSyncV2OK(t, reader.Close())
	start := time.Now()
	requireSyncV2OK(t, dst.ImportLibraryIndexCheckpoint(ctx, decoded))
	elapsed := time.Since(start)
	t.Logf("1,000 movies + 5,000 episodes: %d bytes zlib, import + FTS %s", size, elapsed)
	if size > 4_000_000 || elapsed >= time.Second {
		t.Fatalf("checkpoint exceeded acceptance thresholds: %d bytes, %s", size, elapsed)
	}

	rows, err := dst.reader().Query(ctx, `SELECT item_id FROM media_fts WHERE media_fts MATCH 'wujiandao'`)
	requireSyncV2OK(t, err)
	if len(rows.Values) != 1 || rows.Values[0][0] != "movie-0000" {
		t.Fatalf("FTS pinyin results: %v", rows.Values)
	}
	rows, err = dst.reader().Query(ctx, `SELECT item_id FROM media_fts WHERE media_fts MATCH '"series-1099-ep-49"'`)
	requireSyncV2OK(t, err)
	if len(rows.Values) != 1 || rows.Values[0][0] != "series-1099" {
		t.Fatalf("FTS episode filename results: %v", rows.Values)
	}
	hits, err := dst.Search(ctx, "wjd", 2)
	requireSyncV2OK(t, err)
	if len(hits) != 1 || hits[0].Item.ID != "movie-0000" {
		t.Fatalf("library search results: %+v", hits)
	}
	rows, err = dst.reader().Query(ctx, "SELECT count(*), sum(scrape_pending) FROM media_items")
	requireSyncV2OK(t, err)
	if rows.Values[0][0] != int64(movies+series) || rows.Values[0][1] != int64(0) {
		t.Fatalf("imported item and pending counts: %v", rows.Values)
	}
	config, err := dst.ExportLibrarySources(ctx)
	requireSyncV2OK(t, err)
	if len(config) != 0 {
		t.Fatalf("receiver published a checkpoint placeholder: %+v", config)
	}
	config, err = src.ExportLibrarySources(ctx)
	requireSyncV2OK(t, err)
	if len(config) != 1 {
		t.Fatalf("desktop source config = %+v", config)
	}
	requireSyncV2OK(t, dst.ApplyLibrarySource(ctx, config[0]))
	source, err := dst.GetSource(ctx, "nas")
	requireSyncV2OK(t, err)
	if source.Endpoint != "nas.example.test" {
		t.Fatalf("source configuration did not complete checkpoint placeholder: %+v", source)
	}
}
