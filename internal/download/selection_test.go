package download

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/nexmoe/BeePlayer/internal/library"
	"github.com/nexmoe/BeePlayer/internal/vfs"
)

// Surface: the offline queue with a real file provider, destination and SQLite database.
func TestDownloadSelectionRecovery(t *testing.T) {
	ctx := t.Context()
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	srcDir := t.TempDir()
	const name = "film.mp4"
	src, err := vfs.NewLocal("server", srcDir)
	check(err)
	defer src.Close()
	providers := new(vfs.Registry)
	check(providers.Register(src))
	db, err := library.Open(ctx, filepath.Join(t.TempDir(), "db"))
	check(err)
	defer db.Close()
	check(db.PutSource(ctx, library.Source{ID: src.ID(), Name: "Films", Kind: "local", Endpoint: srcDir}))
	check(db.PutMediaItem(ctx, library.MediaItem{ID: "film", Kind: "movie", Title: "Night Train"}))
	check(db.PutMediaFile(ctx, library.MediaFile{ID: "origin", SourceID: src.ID(), ItemID: "film", Path: name}))
	finished := make(chan struct{}, 2)
	root := t.TempDir()
	m, err := NewManager(ctx, db, providers, Options{Root: root, PlaybackActive: true, OnFinished: func() { finished <- struct{}{} }})
	check(err)
	defer m.Close()
	waitForState := func(id, state string) library.Download {
		t.Helper()
		select {
		case <-finished:
		case <-time.After(5 * time.Second):
			t.Fatalf("no notification for %s", state)
		}
		task, err := db.GetDownload(ctx, id)
		check(err)
		if task.State != state {
			t.Fatalf("after notification wanted %s, got %s", state, task.State)
		}
		return task
	}
	file := filepath.Join(srcDir, name)
	data := bytes.Repeat([]byte("media"), 200)
	check(os.WriteFile(file, data, 0600))
	t.Run("user cannot accidentally download a stale selection or overwrite another location", func(t *testing.T) {
		// Given a file with one indexed identity.
		check(CheckMedia(ctx, src, name, ""))
		check(os.WriteFile(filepath.Join(srcDir, "live.m3u8"), []byte("#EXTM3U"), 0600))
		for _, invalid := range []string{"live.m3u8", "gone.mp4", ""} {
			if CheckMedia(ctx, src, invalid, "") == nil {
				t.Errorf("unexpected downloadable file %q", invalid)
			}
		}
		// When an old menu supplies an incompatible route or a missing file.
		for _, o := range []EnqueueOptions{{Route: "missing"}, {OriginFileID: "missing"}, {Destination: "../escape"}, {Destination: ".beeplayer-parts/partial"}, {Catalog: &library.CatalogPlayback{}}} {
			if _, err := m.Enqueue(ctx, src.ID(), name, o); err == nil {
				t.Errorf("invalid selection queued: %+v", o)
			}
		}
		if _, err := m.Enqueue(ctx, src.ID(), "gone.mp4", EnqueueOptions{}); !errors.Is(err, fs.ErrNotExist) {
			t.Fatalf("missing media: %v", err)
		}
		if _, err := m.Enqueue(ctx, src.ID(), "live.m3u8", EnqueueOptions{OriginFileID: "origin"}); !errors.Is(err, fs.ErrInvalid) {
			t.Error("file was switched after the menu opened")
		}
		if _, err := m.Enqueue(ctx, "gone", name, EnqueueOptions{}); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("removed source: %v", err)
		}
		// Then no tasks remain.
		rows, err := db.ListDownloads(ctx)
		check(err)
		if len(rows) != 0 {
			t.Errorf("unexpected tasks: %v", rows)
		}
	})
	t.Run("user watches an auto-delete film that was downloaded before indexing", func(t *testing.T) {
		// Given a movie with no index entry, saved with auto-delete enabled.
		const path = "later.mp4"
		check(os.WriteFile(filepath.Join(srcDir, path), data, 0600))
		queued, err := m.Enqueue(ctx, src.ID(), path, EnqueueOptions{AutoDeleteOnWatched: true})
		check(err)
		m.SetLimits(0, 1<<20)
		m.SetPlaybackActive(false)
		defer m.SetPlaybackActive(true)
		saved := waitForState(queued[0].ID, StateCompleted)
		// When a later scan creates the indexed file, playback must find the original copy.
		check(db.PutMediaFile(ctx, library.MediaFile{ID: "later", SourceID: src.ID(), Path: path}))
		local, err := (Resolver{DB: db}).Resolve(ctx, src.ID(), path, "later")
		check(err)
		if local.LocalPath != saved.LocalPath {
			t.Fatal("late index lost the offline file")
		}
		// Then finishing playback removes just this copy, even if a second window reports it too.
		check(m.DeleteWatched(ctx, src.ID(), path, "later"))
		check(m.DeleteWatched(ctx, src.ID(), path, ""))
		if _, err := os.Stat(local.LocalPath); !errors.Is(err, fs.ErrNotExist) {
			t.Fatal("movie kept after opting in to auto-delete")
		}
		if err := m.Retry(ctx, saved.ID); !errors.Is(err, fs.ErrNotExist) {
			t.Fatal("deleted transfer could still be retried")
		}
	})
	t.Run("user retries a queued movie after losing the source and keeps the copy when the source is later removed", func(t *testing.T) {
		// Given playback has suspended the queue, and the file goes away after selection.
		rows, err := m.Enqueue(ctx, src.ID(), name, EnqueueOptions{OriginFileID: "origin"})
		check(err)
		if len(rows) != 1 {
			t.Fatalf("wanted one movie, got %d", len(rows))
		}
		id := rows[0].ID
		check(os.Remove(file))
		m.SetPlaybackActive(false)
		failed := waitForState(id, StateFailed)
		if failed.Error == "" || failed.DoneBytes != 0 {
			t.Fatalf("unexpected failure: %+v", failed)
		}
		// When the file returns and the user retries, both state changes reach the view.
		check(os.WriteFile(file, data, 0600))
		check(m.Retry(ctx, id))
		saved := waitForState(id, StateCompleted)
		if saved.Error != "" || saved.DoneBytes != int64(len(data)) {
			t.Fatal("stale error after retry")
		}
		if err := m.Retry(ctx, id); !errors.Is(err, fs.ErrExist) {
			t.Fatalf("completed copy queued twice: %v", err)
		}
		r := Resolver{DB: db}
		out, err := r.Resolve(ctx, "", "", "origin")
		check(err)
		if out.LocalPath != saved.LocalPath {
			t.Fatal("indexed file lost its verified copy")
		}
		// Then the detached movie can be verified independently, even after removing the source.
		check(db.DeleteSource(ctx, src.ID()))
		copy, err := db.GetMediaFile(ctx, copyID(id))
		check(err)
		local, err := r.DetachedCopy(ctx, copy)
		check(err)
		if local != saved.LocalPath {
			t.Fatalf("wrong offline copy: %s", local)
		}
		check(m.DeleteWatched(ctx, offlineSource, local, copy.ID))
		check(m.DeleteWatched(ctx, offlineSource, local, "offline:gone"))
		if _, err := os.Stat(local); err != nil {
			t.Fatal("watching deleted a copy without auto-delete")
		}
		other := copy
		other.Path += "-another"
		if _, err := r.DetachedCopy(ctx, other); !errors.Is(err, fs.ErrNotExist) {
			t.Fatal("wrong destination accepted")
		}
		check(os.Remove(local))
		if _, err := r.DetachedCopy(ctx, copy); !errors.Is(err, fs.ErrNotExist) {
			t.Fatal("missing movie offered as playable")
		}
		check(m.Delete(ctx, id))
		if _, err := r.DetachedCopy(ctx, copy); !errors.Is(err, fs.ErrNotExist) {
			t.Fatal("deleted task available")
		}
		other.IsLocalCopy = false
		if _, err := r.DetachedCopy(ctx, other); !errors.Is(err, fs.ErrInvalid) {
			t.Fatal("ordinary file treated as detached")
		}
		check(m.Close())
		if err := m.Retry(ctx, id); !errors.Is(err, fs.ErrClosed) {
			t.Fatal("retry accepted after shutdown")
		}
		if _, err := m.Enqueue(ctx, src.ID(), name, EnqueueOptions{}); !errors.Is(err, fs.ErrClosed) {
			t.Fatal("enqueue accepted after shutdown")
		}
	})
}
