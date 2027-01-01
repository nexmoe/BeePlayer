package library

import (
	"context"
	"fmt"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/plugins/sqlite"
)

// user sees a coherent catalog while a commit lands between two reads.
func TestLibraryWALSnapshotAndDataVersion(t *testing.T) {
	// Given a real WAL database and its independent, read-only connection.
	ctx := t.Context()
	d, err := Open(ctx, filepath.Join(t.TempDir(), "library.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if d.readDB == nil || d.readDB == d.db.writer {
		t.Fatal("missing separate WAL reader")
	}
	if _, err := d.readDB.Execute(ctx, "DELETE FROM sources"); err == nil {
		t.Fatal("reader accepted a write")
	}
	if err := d.PutMediaItem(ctx, MediaItem{ID: "movie", Kind: "movie", Title: "Original"}); err != nil {
		t.Fatal(err)
	}
	dataVersion := func() int64 {
		t.Helper()
		rows, err := d.readDB.Query(ctx, "PRAGMA data_version")
		if err != nil {
			t.Fatal(err)
		}
		return rows.Values[0][0].(int64)
	}
	before, seq := dataVersion(), d.writeSeq.Load()
	// When the writer commits between two SELECTs on the same reader transaction.
	err = d.readDB.TransactionFunc(ctx, func(tx *sqlite.Tx) error {
		const query = "SELECT title FROM media_items WHERE id='movie'"
		first, err := tx.Query(query)
		if err != nil {
			return err
		}
		if _, err := d.db.Execute(ctx, "UPDATE media_items SET title='New' WHERE id='movie'"); err != nil {
			return err
		}
		second, err := tx.Query(query)
		if err != nil {
			return err
		}
		if first.Values[0][0] != "Original" || second.Values[0][0] != "Original" {
			return fmt.Errorf("mixed snapshot %v and %v", first.Values, second.Values)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	// Then only the next read observes the new title and reader data_version.
	after := dataVersion()
	t.Logf("reader data_version %d -> %d, local generation %d -> %d", before, after, seq, d.writeSeq.Load())
	if after <= before || d.writeSeq.Load() != seq+1 {
		t.Fatal("writer commit did not invalidate the reader snapshot")
	}
	catalog, err := d.ReadCatalog(ctx)
	if err != nil || len(catalog.Items) != 1 || catalog.Items[0].Title != "New" {
		t.Fatalf("committed catalog %+v, err %v", catalog.Items, err)
	}
}

// user keeps the same library after a failed write, then sees completed batches.
func TestLibraryWALWriteGeneration(t *testing.T) {
	// Given a committed library version.
	ctx := t.Context()
	d, err := Open(ctx, filepath.Join(t.TempDir(), "library.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	before, err := d.SnapshotVersion(ctx)
	if err != nil {
		t.Fatal(err)
	}
	// When a transaction that changed a row is rolled back.
	err = d.db.TransactionFunc(ctx, func(tx *sqlite.Tx) error {
		if _, err := tx.Execute("INSERT INTO data_migrations VALUES ('rollback')"); err != nil {
			return err
		}
		return context.Canceled
	})
	if err != context.Canceled {
		t.Fatalf("rollback: %v", err)
	}
	// Then failed writes leave the version alone, and each successful batch advances it once.
	if got, err := d.SnapshotVersion(ctx); err != nil || got != before {
		t.Fatalf("version after rollback %v, want %v, err %v", got, before, err)
	}
	if err := d.RebuildFTS(ctx); err != nil {
		t.Fatal(err)
	}
	if got, err := d.SnapshotVersion(ctx); err != nil || got[0] != before[0]+1 {
		t.Fatalf("version after rebuild %v, before %v, err %v", got, before, err)
	}
}

// user can browse and search the last committed library during a slow scan.
func TestLibraryWALReadsDuringWrite(t *testing.T) {
	// Given a searchable series, an episode and a file on disk.
	ctx := t.Context()
	d, err := Open(ctx, filepath.Join(t.TempDir(), "library.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	for _, err := range []error{
		d.PutSource(ctx, Source{ID: "catalog", Name: "Catalog", Kind: "local"}),
		d.PutMediaItem(ctx, MediaItem{ID: "show", Title: "Northern Lights", Kind: "series"}),
		d.PutEpisode(ctx, Episode{ID: "ep", SeriesID: "show", SeasonNum: 1, EpisodeNum: 1}),
		d.PutMediaFile(ctx, MediaFile{ID: "f", SourceID: "catalog", EpisodeID: "ep", Path: "show.mp4"}),
		d.SetFavorite(ctx, "show", true),
	} {
		if err != nil {
			t.Fatal(err)
		}
	}
	before, err := d.SnapshotVersion(ctx)
	if err != nil {
		t.Fatal(err)
	}

	// When an actual write and its FTS updates hold the connection for 500 ms.
	locked := make(chan time.Time, 1)
	finished := make(chan error, 1)
	go func() {
		finished <- d.db.TransactionFunc(ctx, func(tx *sqlite.Tx) error {
			if _, err := tx.Execute("UPDATE media_items SET title='Changed' WHERE id='show'"); err != nil {
				return err
			}
			locked <- time.Now()
			select {
			case <-time.After(500 * time.Millisecond):
				return nil
			case <-ctx.Done():
				return ctx.Err()
			}
		})
	}()
	var heldSince time.Time
	select {
	case err := <-finished:
		t.Fatalf("writer ended before acquiring the lock: %v", err)
	case heldSince = <-locked:
	}

	// Then all reads finish during the uncommitted write and see the old title.
	var reads sync.WaitGroup
	check := func(name string, read func() (bool, error)) {
		reads.Go(func() {
			start := time.Now()
			ok, err := read()
			elapsed := time.Since(start)
			t.Logf("%s %v", name, elapsed)
			if err != nil || !ok || elapsed >= 10*time.Millisecond {
				t.Errorf("%s: committed data = %v, err = %v, elapsed = %v, want <10ms", name, ok, err, elapsed)
			}
		})
	}
	check("ListMediaItems", func() (bool, error) {
		items, err := d.ListMediaItems(ctx)
		return len(items) == 1 && items[0].Title == "Northern Lights", err
	})
	check("ListAllEpisodes", func() (bool, error) {
		episodes, err := d.ListAllEpisodes(ctx)
		return len(episodes) == 1 && episodes[0].ID == "ep", err
	})
	check("CountMediaFilesBySource", func() (bool, error) {
		counts, err := d.CountMediaFilesBySource(ctx)
		return counts["catalog"] == 1, err
	})
	check("Search", func() (bool, error) {
		results, err := d.Search(ctx, "Northern", 10)
		return len(results) == 1 && results[0].Item.ID == "show", err
	})
	check("ListFavorites", func() (bool, error) {
		favorites, err := d.ListFavorites(ctx)
		return len(favorites) == 1 && favorites[0] == "show", err
	})
	check("SnapshotVersion", func() (bool, error) {
		v, err := d.SnapshotVersion(ctx)
		return v == before, err
	})
	check("ReadCatalog", func() (bool, error) {
		catalog, err := d.ReadCatalog(ctx)
		return len(catalog.Items) == 1 && catalog.Items[0].Title == "Northern Lights" &&
			len(catalog.Episodes) == 1 && len(catalog.Files) == 1 && len(catalog.Favorites) == 1, err
	})
	check("ExportSyncState", func() (bool, error) {
		records, err := d.ExportSyncState(ctx)
		for _, record := range records {
			if record.Kind == SyncFavorite && record.Key == "show" {
				return true, err
			}
		}
		return false, err
	})
	check("GetSource", func() (bool, error) {
		source, err := d.GetSource(ctx, "catalog")
		return source.Name == "Catalog", err
	})
	check("CompletedDownloads", func() (bool, error) {
		rows, err := d.CompletedDownloads(ctx, "catalog", "show.mp4", "f")
		return len(rows) == 0, err
	})
	reads.Wait()
	allReads := time.Since(heldSince)
	if err := <-finished; err != nil {
		t.Fatal(err)
	}
	t.Logf("all reads finished after %v, writer committed after %v", allReads, time.Since(heldSince))
	if allReads >= 500*time.Millisecond {
		t.Fatal("reads did not finish within the writer hold interval")
	}
	after, err := d.SnapshotVersion(ctx)
	if err != nil || after[0] != before[0]+1 || after[1] <= before[1] {
		t.Fatalf("version after commit %v, before %v, err %v", after, before, err)
	}
	if item, err := d.GetMediaItem(ctx, "show"); err != nil || item.Title != "Changed" {
		t.Fatalf("missing committed title %q: %v", item.Title, err)
	}
}
