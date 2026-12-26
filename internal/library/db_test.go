package library

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/nexmoe/BeePlayer/internal/model"
)

func TestDatabaseSchemaAndCRUD(t *testing.T) {
	ctx := t.Context()
	d, err := Open(ctx, filepath.Join(t.TempDir(), "library.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	for pragma, want := range map[string]any{"journal_mode": "wal", "foreign_keys": int64(1)} {
		rows, err := d.db.Query(ctx, "PRAGMA "+pragma)
		if err != nil || len(rows.Values) != 1 || rows.Values[0][0] != want {
			t.Fatalf("%s: %v, %v", pragma, rows.Values, err)
		}
	}
	if err := d.PutMediaFile(ctx, MediaFile{ID: "bad", SourceID: "missing"}); err == nil {
		t.Fatal("foreign key not enforced")
	}
	source := Source{ID: "nas", Kind: "smb", Name: "NAS", ConfigJSON: `{"share":"media"}`, SecretRef: "nas-credentials", ScanEnabled: true}
	if err := d.PutSource(ctx, source); err != nil {
		t.Fatal(err)
	}
	if got, err := d.GetSource(ctx, source.ID); err != nil || !got.ScanEnabled || got.SecretRef != source.SecretRef || got.UpdatedAt.IsZero() {
		t.Fatalf("%+v %v", got, err)
	}
	if err := d.PutSource(ctx, Source{ID: "leak", ConfigJSON: `{"options":{"password":"hidden"}}`}); err == nil {
		t.Fatal("stored credential")
	}
	item := MediaItem{ID: "series", Kind: "series", Title: "Northern Lights", PinyinFull: "beiguang", Year: 2020, Rating: 8}
	episode := Episode{ID: "ep", SeriesID: item.ID, SeasonNum: 2, EpisodeNum: 3, RuntimeSec: 2400}
	file := MediaFile{ID: "file", SourceID: source.ID, EpisodeID: episode.ID, Path: "show/unique-stem.mkv", Size: 500, ETag: `"s3"`}
	task := Download{ID: "task", SourceID: source.ID, RemotePath: file.Path, LocalPath: "localfile", State: "queued", OriginFileID: file.ID}
	now := time.Now().UTC().Truncate(time.Microsecond)
	watch := WatchProgress{MediaKey: file.ID, PositionSec: 11.5, DurationSec: 20, LastPlayedAt: now, UpdatedAt: now, SyncRev: 7}
	for _, err := range []error{d.PutMediaItem(ctx, item), d.PutEpisode(ctx, episode), d.PutMediaFile(ctx, file), d.PutWatchProgress(ctx, watch), d.PutDownload(ctx, task)} {
		if err != nil {
			t.Fatal(err)
		}
	}
	if got, err := d.GetMediaItem(ctx, item.ID); err != nil || got != item {
		t.Fatalf("%+v %v", got, err)
	}
	if got, err := d.GetEpisode(ctx, episode.ID); err != nil || got != episode {
		t.Fatalf("%+v %v", got, err)
	}
	if got, err := d.FindMediaFile(ctx, source.ID, file.Path); err != nil || got != file {
		t.Fatalf("%+v %v", got, err)
	}
	if got, err := d.GetWatchProgress(ctx, file.ID); err != nil || got != watch {
		t.Fatalf("%+v %v", got, err)
	}
	if got, err := d.GetDownload(ctx, task.ID); err != nil || got != task {
		t.Fatalf("%+v %v", got, err)
	}
	assertMatch := func(query string, want int) {
		t.Helper()
		rows, err := d.db.Query(ctx, "SELECT item_id FROM media_fts WHERE media_fts MATCH ?", query)
		if err != nil || len(rows.Values) != want {
			t.Fatalf("FTS %q: %+v %v", query, rows.Values, err)
		}
	}
	assertMatch("beiguang", 1)
	assertMatch("stem", 1)
	item.Title = "Southern Sky"
	if err := d.PutMediaItem(ctx, item); err != nil {
		t.Fatal(err)
	}
	assertMatch("Northern", 0)
	assertMatch("Southern", 1)
	if err := d.DeleteEpisode(ctx, episode.ID); err != nil {
		t.Fatal(err)
	}
	assertMatch("stem", 0)
	if got, err := d.GetDownload(ctx, task.ID); err != nil || got.OriginFileID != "" {
		t.Fatalf("origin: %+v %v", got, err)
	}
	if err := d.DeleteMediaItem(ctx, item.ID); err != nil {
		t.Fatal(err)
	}
	assertMatch("Southern", 0)
	if err := d.DeleteWatchProgress(ctx, file.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := d.GetWatchProgress(ctx, file.ID); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal(err)
	}
	if err := d.DeleteSource(ctx, source.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := d.GetDownload(ctx, task.ID); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal(err)
	}
}

func TestHistoryMigrationIsAtomicAndOneTime(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	dbPath, history := filepath.Join(dir, "library.db"), filepath.Join(dir, "history.json")
	d, err := Open(ctx, dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	now := time.Now().UTC().Truncate(time.Microsecond)
	if err = d.PutWatchProgress(ctx, WatchProgress{MediaKey: "existing.mp4", PositionSec: 33}); err != nil {
		t.Fatal(err)
	}
	privateURL := "https://user:password@nas.example/video?api_key=secret"
	entries := []model.HistoryEntry{
		{URL: "existing.mp4", Progress: 12 * time.Second, Date: now},
		{URL: "new.mp4", Progress: 5 * time.Second, Date: now.Add(-time.Hour)},
		{URL: "new.mp4", Progress: 25 * time.Second, Duration: 25 * time.Second, Date: now},
		{URL: privateURL, Progress: 8 * time.Second, Date: now},
	}
	data, _ := json.Marshal(entries)
	if err = os.WriteFile(history, data, 0600); err != nil {
		t.Fatal(err)
	}
	if err = d.MigrateHistory(ctx, history); err != nil {
		t.Fatal(err)
	}
	got, err := d.GetWatchProgress(ctx, "new.mp4")
	if err != nil || !got.Watched || got.PositionSec != 25 || got.LastPlayedAt != now || got.SyncRev != 1 {
		t.Fatalf("%+v %v", got, err)
	}
	got, err = d.GetWatchProgress(ctx, "existing.mp4")
	if err != nil || got.PositionSec != 33 {
		t.Fatalf("%+v %v", got, err)
	}
	if _, err = d.GetWatchProgress(ctx, LegacyMediaKey(privateURL)); err != nil {
		t.Fatal(err)
	}
	if _, err = d.GetWatchProgress(ctx, privateURL); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal(err)
	}
	left, err := os.ReadFile(history)
	if err != nil || string(left) != string(data) {
		t.Fatal("migration changed legacy file")
	}
	if err = d.DeleteWatchProgress(ctx, "new.mp4"); err != nil {
		t.Fatal(err)
	}
	if err = d.Close(); err != nil {
		t.Fatal(err)
	}
	d2, err := Open(ctx, dbPath, Options{HistoryPath: history})
	if err != nil {
		t.Fatal(err)
	}
	defer d2.Close()
	if _, err = d2.GetWatchProgress(ctx, "new.mp4"); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal(err)
	}
}
