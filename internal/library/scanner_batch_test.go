package library

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nexmoe/BeePlayer/internal/vfs"
)

func batchTestScanner(t *testing.T, names ...string) (*Scanner, *vfs.Local) {
	t.Helper()
	dir := t.TempDir()
	for _, name := range names {
		writeScanFile(t, dir, name, "test")
	}
	p, err := vfs.NewLocal("batch", dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { p.Close() })
	db, err := Open(t.Context(), ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if err := db.PutSource(t.Context(), Source{ID: p.ID(), Kind: "local"}); err != nil {
		t.Fatal(err)
	}
	return &Scanner{DB: db}, p
}

func TestScanOrderedBatchesAndSkippedProbes(t *testing.T) {
	names := make([]string, 70)
	for i := range names {
		names[i] = fmt.Sprintf("Film.%03d.mkv", i)
	}
	s, p := batchTestScanner(t, names...)
	ctx := t.Context()
	var running, calls atomic.Int32
	second := make(chan struct{})
	s.Probe = func(ctx context.Context, _ vfs.Provider, entry vfs.Entry) (*ProbedMedia, error) {
		if n := running.Add(1); n > 4 {
			t.Errorf("too many concurrent probes: %d", n)
		}
		defer running.Add(-1)
		calls.Add(1)
		switch entry.Path {
		case names[0]:
			select {
			case <-second:
			case <-time.After(5 * time.Second):
				t.Error("second probe never ran concurrently")
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		case names[1]:
			close(second)
		}
		return &ProbedMedia{Title: entry.Path}, nil
	}
	var paths, ids []string
	result, err := s.Scan(ctx, p, "", func(progress ScanProgress) {
		if progress.Visited == 0 {
			return
		}
		if progress.Visited != len(paths)+1 || progress.Updated != progress.Visited {
			t.Fatalf("out of order: %+v", progress)
		}
		// A callback can query the committed row without blocking on a transaction.
		file, err := s.DB.FindMediaFile(ctx, p.ID(), progress.Path)
		if err != nil {
			t.Fatal(err)
		}
		paths = append(paths, progress.Path)
		ids = append(ids, file.ItemID)
	})
	if err != nil || !slices.Equal(paths, names) || !slices.Equal(ids, result.ItemIDs) || len(ids) != result.Updated {
		t.Fatalf("scan %+v, paths %v, err %v", result, paths, err)
	}
	if matches, err := s.DB.Search(ctx, "Film 068", 5); err != nil || len(matches) != 1 || matches[0].Item.ID != ids[68] {
		t.Fatalf("bulk FTS rows: %v, %v", matches, err)
	}
	if err := s.DB.DeleteMediaFile(ctx, MediaFileID(p.ID(), names[2])); err != nil {
		t.Fatal(err)
	}
	next, err := s.Scan(ctx, p, "", nil)
	if err != nil || next.Updated != 1 || next.Skipped != 69 || calls.Load() != 71 || !slices.Equal(next.ItemIDs, ids[2:3]) {
		t.Fatalf("rescan %+v, probes %d, err %v", next, calls.Load(), err)
	}
}

func TestScanBatchFailureRetainsOnlyCommittedPrefix(t *testing.T) {
	s, p := batchTestScanner(t, "A.mkv", "B.mkv", "C.mkv")
	ctx := t.Context()
	if _, err := s.DB.db.Execute(ctx, "CREATE TRIGGER reject_b BEFORE INSERT ON media_files WHEN NEW.path='B.mkv' BEGIN SELECT RAISE(ABORT,'reject B'); END"); err != nil {
		t.Fatal(err)
	}
	result, err := s.Scan(ctx, p, "", nil)
	if err == nil || !strings.Contains(err.Error(), "reject B") || result.Path != "B.mkv" || result.Visited != 2 || result.Updated != 1 || len(result.ItemIDs) != 1 {
		t.Fatalf("scan %+v err %v", result, err)
	}
	items, err := s.DB.ListMediaItems(ctx)
	if err != nil || len(items) != 1 || items[0].Title != "A" || items[0].ID != result.ItemIDs[0] {
		t.Fatalf("items %+v err %v", items, err)
	}
}

func TestScanBatchCanceledWorkersExit(t *testing.T) {
	s, p := batchTestScanner(t, "A.mkv", "B.mkv", "C.mkv")
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	var active atomic.Int32
	s.Probe = func(ctx context.Context, _ vfs.Provider, _ vfs.Entry) (*ProbedMedia, error) {
		active.Add(1)
		defer active.Add(-1)
		cancel()
		<-ctx.Done()
		return nil, ctx.Err()
	}
	result, err := s.Scan(ctx, p, "", nil)
	if !errors.Is(err, context.Canceled) || active.Load() != 0 || result.Updated != 0 || len(result.ItemIDs) != 0 {
		t.Fatalf("scan %+v, active %d, err %v", result, active.Load(), err)
	}
}

func TestLibrarySnapshotVersionAndEpisodeOrder(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "library.db")
	db, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for pragma, want := range map[string]int64{"synchronous": 1, "temp_store": 2, "cache_size": -32000, "busy_timeout": 5000} {
		rows, err := db.db.Query(ctx, "PRAGMA "+pragma)
		if err != nil || len(rows.Values) != 1 || rows.Values[0][0] != want {
			t.Fatalf("%s: %v %v", pragma, rows.Values, err)
		}
	}
	version := func() [2]int64 {
		t.Helper()
		v, err := db.SnapshotVersion(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	before := version()
	for _, id := range []string{"b", "a"} {
		if err := db.PutMediaItem(ctx, MediaItem{ID: id, Kind: "series"}); err != nil {
			t.Fatal(err)
		}
	}
	if version() == before {
		t.Fatal("missed same-connection updates")
	}
	other, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	before = version()
	for _, ep := range []Episode{
		{ID: "b1", SeriesID: "b", SeasonNum: 1, EpisodeNum: 1},
		{ID: "a3", SeriesID: "a", SeasonNum: 2, EpisodeNum: 1},
		{ID: "a2", SeriesID: "a", SeasonNum: 1, EpisodeNum: 2},
		{ID: "a1", SeriesID: "a", SeasonNum: 1, EpisodeNum: 1},
	} {
		if err := other.PutEpisode(ctx, ep); err != nil {
			t.Fatal(err)
		}
	}
	after := version()
	if after == before {
		t.Fatal("missed second-connection commits")
	}
	eps, err := db.ListAllEpisodes(ctx)
	if err != nil || len(eps) != 4 || eps[0].ID != "a1" || eps[1].ID != "a2" || eps[2].ID != "a3" || eps[3].ID != "b1" || version() != after {
		t.Fatalf("episodes %+v, err %v", eps, err)
	}
}
