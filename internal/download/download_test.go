package download

import (
	"bytes"
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nexmoe/BeePlayer/internal/library"
	"github.com/nexmoe/BeePlayer/internal/vfs"
)

type downloadObject struct {
	body []byte
	tag  string
}
type downloadOpen struct {
	name   string
	offset int64
}
type downloadFixture struct {
	mu      sync.Mutex
	files   map[string]downloadObject
	opens   []downloadOpen
	failAt  int64
	blockAt int64
	blocked chan struct{}
}

func (p *downloadFixture) ID() string         { return "remote" }
func (*downloadFixture) Kind() vfs.SourceKind { return vfs.SourceS3 }
func (*downloadFixture) Close() error         { return nil }

func (p *downloadFixture) Stat(ctx context.Context, name string) (vfs.Entry, error) {
	if err := ctx.Err(); err != nil {
		return vfs.Entry{}, err
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if file, ok := p.files[name]; ok {
		kind := "video"
		if path.Ext(name) == ".srt" {
			kind = "subtitle"
		}
		return vfs.Entry{SourceID: p.ID(), Path: name, Name: path.Base(name), Size: int64(len(file.body)), ETag: file.tag, MediaKind: kind}, nil
	}
	for key := range p.files {
		if name == "" || strings.HasPrefix(key, name+"/") {
			return vfs.Entry{SourceID: p.ID(), Path: name, Name: path.Base(name), IsDir: true}, nil
		}
	}
	return vfs.Entry{}, fs.ErrNotExist
}

func (p *downloadFixture) List(ctx context.Context, name string) ([]vfs.Entry, error) {
	p.mu.Lock()
	children := make(map[string]bool)
	prefix := ""
	if name != "" {
		prefix = name + "/"
	}
	for key := range p.files {
		if rest, ok := strings.CutPrefix(key, prefix); ok {
			first, _, _ := strings.Cut(rest, "/")
			children[path.Join(name, first)] = true
		}
	}
	p.mu.Unlock()
	var rows []vfs.Entry
	for child := range children {
		e, err := p.Stat(ctx, child)
		if err != nil {
			return nil, err
		}
		rows = append(rows, e)
	}
	return rows, nil
}

type fixtureStream struct {
	*bytes.Reader
	ctx     context.Context
	max     int64
	fail    bool
	blocked chan struct{}
}

func (r *fixtureStream) Read(b []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	if r.max == 0 && r.fail {
		return 0, errors.New("fixture network disconnected")
	}
	if r.max == 0 && r.blocked != nil {
		select {
		case r.blocked <- struct{}{}:
		default:
		}
		<-r.ctx.Done()
		return 0, r.ctx.Err()
	}
	if r.max > 0 {
		b = b[:min(int64(len(b)), r.max)]
	}
	n, err := r.Reader.Read(b)
	if r.max > 0 {
		r.max -= int64(n)
	}
	return n, err
}
func (*fixtureStream) Close() error { return nil }

func (p *downloadFixture) OpenRange(ctx context.Context, name string, offset, length int64) (vfs.ReadSeekCloser, int64, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	f, ok := p.files[name]
	if !ok {
		return nil, 0, fs.ErrNotExist
	}
	p.opens = append(p.opens, downloadOpen{name, offset})
	total := int64(len(f.body))
	if offset < 0 || offset > total {
		return nil, total, fs.ErrInvalid
	}
	end := total
	if length >= 0 {
		end = min(end, offset+length)
	}
	reader := &fixtureStream{Reader: bytes.NewReader(f.body[offset:end]), ctx: ctx, max: -1}
	if p.failAt > 0 {
		reader.max, reader.fail = p.failAt, true
	}
	if p.blockAt > 0 {
		reader.max, reader.blocked = p.blockAt, p.blocked
	}
	return reader, total, nil
}

func waitTask(t *testing.T, d *library.DB, id, state string) library.Download {
	t.Helper()
	deadline := time.Now().Add(6 * time.Second)
	var task library.Download
	for time.Now().Before(deadline) {
		var err error
		task, err = d.GetDownload(t.Context(), id)
		if err != nil {
			t.Fatal(err)
		}
		if task.State == state {
			return task
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("task %s never reached %s: %+v", id, state, task)
	return task
}

func downloadDB(t *testing.T, dbPath string, p *downloadFixture) (*library.DB, *vfs.Registry) {
	t.Helper()
	db, err := library.Open(t.Context(), dbPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if err = db.PutSource(t.Context(), library.Source{ID: p.ID(), Kind: string(p.Kind()), Name: "Fixture"}); err != nil {
		t.Fatal(err)
	}
	registry := new(vfs.Registry)
	if err = registry.Register(p); err != nil {
		t.Fatal(err)
	}
	return db, registry
}

func TestDownloadResumeAcrossRestartAndRejectChangedETag(t *testing.T) {
	for _, changed := range []bool{false, true} {
		name := "same ETag"
		if changed {
			name = "changed ETag"
		}
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			dbPath := filepath.Join(dir, "db")
			original := bytes.Repeat([]byte("original"), 200000)
			p := &downloadFixture{files: map[string]downloadObject{"Film.mkv": {original, `"original"`}}, failAt: 123456}
			db, registry := downloadDB(t, dbPath, p)
			m, err := NewManager(t.Context(), db, registry, Options{Root: filepath.Join(dir, "offline")})
			if err != nil {
				t.Fatal(err)
			}
			defer m.Close()
			rows, err := m.Enqueue(t.Context(), p.ID(), "Film.mkv", EnqueueOptions{})
			if err != nil || len(rows) != 1 {
				t.Fatalf("queue %v %v", rows, err)
			}
			task := waitTask(t, db, rows[0].ID, StateInterrupted)
			if task.DoneBytes != 123456 {
				t.Fatalf("checkpoint %+v", task)
			}
			if err = m.Close(); err != nil {
				t.Fatal(err)
			}
			if err = db.Close(); err != nil {
				t.Fatal(err)
			}
			stage, metadata, err := stagePaths(task.ID)
			if err != nil {
				t.Fatal(err)
			}
			stage = filepath.Join(dir, "offline", stage)
			metadata = filepath.Join(dir, "offline", metadata)
			info, err := os.Stat(stage)
			if err != nil || info.Size() != task.DoneBytes {
				t.Fatalf("staging file %v %v", info, err)
			}
			part, err := os.OpenFile(stage, os.O_WRONLY|os.O_APPEND, 0600)
			if err != nil {
				t.Fatal(err)
			}
			if _, err = part.WriteString("unchecked crash tail"); err != nil {
				t.Fatal(err)
			}
			part.Close()
			p.mu.Lock()
			p.failAt = 0
			wantOffset := task.DoneBytes
			wantData := original
			wantTag := task.ETag
			if changed {
				wantData = bytes.Repeat([]byte("replaced"), 200000)
				wantTag = `"replacement"`
				p.files["Film.mkv"] = downloadObject{wantData, wantTag}
				wantOffset = 0
			}
			p.mu.Unlock()
			db, registry = downloadDB(t, dbPath, p)
			m2, err := NewManager(t.Context(), db, registry, Options{Root: filepath.Join(dir, "offline")})
			if err != nil {
				t.Fatal(err)
			}
			defer m2.Close()
			final := waitTask(t, db, task.ID, StateCompleted)
			p.mu.Lock()
			opens := append([]downloadOpen(nil), p.opens...)
			p.mu.Unlock()
			if len(opens) != 2 || opens[1].offset != wantOffset {
				t.Fatalf("resume ranges %+v, expected %d", opens, wantOffset)
			}
			output, err := os.ReadFile(final.LocalPath)
			if err != nil || !bytes.Equal(output, wantData) || final.ETag != wantTag || final.DoneBytes != int64(len(wantData)) {
				t.Fatalf("completed file: bytes=%d, error=%v, task=%+v", len(output), err, final)
			}
			if _, err := os.Stat(metadata); !errors.Is(err, fs.ErrNotExist) {
				t.Errorf("checkpoint remained: %v", err)
			}
		})
	}
}

func TestDownloadPlaybackPauseSeasonSidecarsResolveAndDelete(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	p := &downloadFixture{
		files: map[string]downloadObject{
			"Season/episode.mkv":       {bytes.Repeat([]byte("abc"), 75000), `"episode"`},
			"Season/episode.en.srt":    {[]byte("English subtitles"), `"sub"`},
			"Season/nested/second.mkv": {[]byte("episode two"), `"two"`},
		},
		blockAt: 16000, blocked: make(chan struct{}, 1),
	}
	db, registry := downloadDB(t, filepath.Join(dir, "db"), p)
	if err := db.PutMediaFile(ctx, library.MediaFile{ID: "origin", SourceID: p.ID(), Path: "Season/episode.mkv"}); err != nil {
		t.Fatal(err)
	}
	m, err := NewManager(ctx, db, registry, Options{Root: filepath.Join(dir, "offline"), MaxConcurrent: 1})
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	m.SetPlaybackActive(true)
	tasks, err := m.Enqueue(ctx, p.ID(), "Season", EnqueueOptions{AutoDeleteOnWatched: true})
	if err != nil || len(tasks) != 3 {
		t.Fatalf("tasks %+v %v", tasks, err)
	}
	var film, sub library.Download
	for _, task := range tasks {
		if task.RemotePath == "Season/episode.mkv" {
			film = task
		}
		if strings.HasSuffix(task.RemotePath, ".srt") {
			sub = task
		}
	}
	if film.ID == "" || film.OriginFileID != "origin" || sub.ParentID != film.ID {
		t.Fatalf("tasks %+v", tasks)
	}
	m.SetPlaybackActive(false)
	select {
	case <-p.blocked:
	case <-time.After(5 * time.Second):
		t.Fatal("worker never opened a stream")
	}
	m.SetPlaybackActive(true)
	paused := waitTask(t, db, film.ID, StateQueued)
	if paused.DoneBytes != 16000 {
		t.Fatalf("pause checkpoint %+v", paused)
	}
	p.mu.Lock()
	p.blockAt = 0
	p.mu.Unlock()
	m.SetPlaybackActive(false)
	for _, task := range tasks {
		waitTask(t, db, task.ID, StateCompleted)
	}
	r := Resolver{DB: db}
	got, err := r.Resolve(ctx, "", "", "origin")
	if err != nil || got.OriginFileID != "origin" || got.LocalPath != film.LocalPath || got.RemotePath != film.RemotePath {
		t.Fatalf("resolve %+v %v", got, err)
	}
	if copies, err := db.ListLocalCopies(ctx, "origin"); err != nil || len(copies) != 1 || copies[0].Path != film.LocalPath {
		t.Fatalf("copies %+v %v", copies, err)
	}
	registry.Remove(p.ID())
	got, err = r.Resolve(ctx, p.ID(), film.RemotePath, "")
	if err != nil || got.OriginFileID != "origin" || got.LocalPath != film.LocalPath {
		t.Fatalf("offline resolve %+v %v", got, err)
	}
	deadline := time.Now().Add(time.Second)
	for {
		err = m.DeleteWatched(ctx, p.ID(), film.RemotePath, "origin")
		if err == nil || time.Now().After(deadline) {
			break
		}
		time.Sleep(time.Millisecond)
	}
	if err != nil {
		t.Fatal(err)
	}
	for _, task := range []library.Download{film, sub} {
		if _, err := os.Stat(task.LocalPath); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("file was not deleted: %v", err)
		}
	}
	got, err = r.Resolve(ctx, p.ID(), film.RemotePath, "")
	if err != nil || got.LocalPath != "" || got.OriginFileID != "origin" {
		t.Fatalf("resolve without copy %+v %v", got, err)
	}
}

func TestDownloadBandwidthLimits(t *testing.T) {
	dir := t.TempDir()
	p := &downloadFixture{files: map[string]downloadObject{"small.mkv": {bytes.Repeat([]byte("a"), 1024), `"small"`}}}
	db, registry := downloadDB(t, filepath.Join(dir, "db"), p)
	m, err := NewManager(t.Context(), db, registry, Options{Root: filepath.Join(dir, "offline"), GlobalBytesPerSecond: 2048})
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	start := time.Now()
	tasks, err := m.Enqueue(t.Context(), p.ID(), "small.mkv", EnqueueOptions{BytesPerSecond: 2048})
	if err != nil {
		t.Fatal(err)
	}
	waitTask(t, db, tasks[0].ID, StateCompleted)
	if elapsed := time.Since(start); elapsed < 225*time.Millisecond {
		t.Fatalf("limiter bypassed in %s", elapsed)
	}
}

var _ io.Reader = (*fixtureStream)(nil)

func TestResolverRejectsModifiedCopyWithTheSameSize(t *testing.T) {
	dir := t.TempDir()
	ctx := t.Context()
	p := &downloadFixture{files: map[string]downloadObject{"movie.mkv": {[]byte("original"), `"original"`}}}
	d, registry := downloadDB(t, filepath.Join(dir, "db"), p)
	if err := d.PutMediaFile(ctx, library.MediaFile{ID: "origin", SourceID: p.ID(), Path: "movie.mkv"}); err != nil {
		t.Fatal(err)
	}
	m, err := NewManager(ctx, d, registry, Options{Root: filepath.Join(dir, "offline")})
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	tasks, err := m.Enqueue(ctx, p.ID(), "movie.mkv", EnqueueOptions{})
	if err != nil || len(tasks) != 1 {
		t.Fatalf("enqueue %+v %v", tasks, err)
	}
	task := waitTask(t, d, tasks[0].ID, StateCompleted)
	if err := os.WriteFile(task.LocalPath, []byte("tampered"), 0600); err != nil {
		t.Fatal(err)
	}
	later := time.Now().Add(time.Minute)
	if err := os.Chtimes(task.LocalPath, later, later); err != nil {
		t.Fatal(err)
	}
	got, err := (Resolver{DB: d}).Resolve(ctx, p.ID(), "movie.mkv", "")
	if err != nil || got.LocalPath != "" || got.OriginFileID != "origin" {
		t.Fatalf("resolve after modification %+v %v", got, err)
	}
}

func TestDownloadFormatSuffixSidecarNaming(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	p := &downloadFixture{
		files: map[string]downloadObject{
			"Clip via VidBee.f100027.mp4": {[]byte("video"), `"v"`},
			"Clip via VidBee.ai-zh.srt":   {[]byte("subtitle"), `"s"`},
		},
	}
	db, registry := downloadDB(t, filepath.Join(dir, "db"), p)
	m, err := NewManager(ctx, db, registry, Options{Root: filepath.Join(dir, "offline")})
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	tasks, err := m.Enqueue(ctx, p.ID(), "Clip via VidBee.f100027.mp4", EnqueueOptions{})
	if err != nil || len(tasks) != 2 {
		t.Fatalf("enqueue %+v %v", tasks, err)
	}
	for _, task := range tasks {
		waitTask(t, db, task.ID, StateCompleted)
	}
	wantSub := "Clip via VidBee.f100027.ai-zh.srt"
	if got := filepath.Base(tasks[1].LocalPath); got != wantSub {
		t.Fatalf("offline subtitle name = %q, want %q", got, wantSub)
	}
}

func TestDownloadManagerLazyOpensRoot(t *testing.T) {
	t.Run("does not touch download directory until a transfer runs", func(t *testing.T) {
		ctx := t.Context()
		dir := t.TempDir()
		rootDir := filepath.Join(dir, "lazy-offline")
		p := &downloadFixture{files: map[string]downloadObject{"clip.mkv": {[]byte("hello offline"), `"clip"`}}}
		db, registry := downloadDB(t, filepath.Join(dir, "db"), p)

		m, err := NewManager(ctx, db, registry, Options{Root: rootDir, PlaybackActive: true})
		if err != nil {
			t.Fatalf("NewManager: %v", err)
		}
		defer m.Close()

		if _, err := os.Stat(rootDir); !errors.Is(err, fs.ErrNotExist) {
			t.Fatalf("NewManager touched download dir early: %v", err)
		}

		// Cancelling and deleting a queued task before any disk write should not create the directory.
		tasks, err := m.Enqueue(ctx, p.ID(), "clip.mkv", EnqueueOptions{})
		if err != nil || len(tasks) != 1 {
			t.Fatalf("enqueue: %+v %v", tasks, err)
		}
		if err := m.Cancel(ctx, tasks[0].ID); err != nil {
			t.Fatalf("cancel: %v", err)
		}
		if err := m.Delete(ctx, tasks[0].ID); err != nil {
			t.Fatalf("delete: %v", err)
		}
		if _, err := os.Stat(rootDir); !errors.Is(err, fs.ErrNotExist) {
			t.Fatalf("cancel/delete created download dir: %v", err)
		}

		// Running an actual download lazily creates and opens the root directory.
		tasks, err = m.Enqueue(ctx, p.ID(), "clip.mkv", EnqueueOptions{})
		if err != nil || len(tasks) != 1 {
			t.Fatalf("enqueue second: %+v %v", tasks, err)
		}
		m.SetPlaybackActive(false)
		saved := waitTask(t, db, tasks[0].ID, StateCompleted)
		got, err := os.ReadFile(saved.LocalPath)
		if err != nil || string(got) != "hello offline" {
			t.Fatalf("downloaded file = %q, err = %v", got, err)
		}
	})

	t.Run("unusable root fails transfer instead of failing manager startup", func(t *testing.T) {
		ctx := t.Context()
		dir := t.TempDir()
		blocker := filepath.Join(dir, "not-a-dir")
		if err := os.WriteFile(blocker, []byte("file"), 0600); err != nil {
			t.Fatal(err)
		}
		p := &downloadFixture{files: map[string]downloadObject{"clip.mkv": {[]byte("hello"), `"clip"`}}}
		db, registry := downloadDB(t, filepath.Join(dir, "db"), p)

		m, err := NewManager(ctx, db, registry, Options{Root: blocker})
		if err != nil {
			t.Fatalf("NewManager should succeed lazily even if root is unusable: %v", err)
		}
		defer m.Close()

		tasks, err := m.Enqueue(ctx, p.ID(), "clip.mkv", EnqueueOptions{})
		if err != nil || len(tasks) != 1 {
			t.Fatalf("enqueue: %+v %v", tasks, err)
		}
		failed := waitTask(t, db, tasks[0].ID, StateFailed)
		if failed.Error == "" {
			t.Fatalf("expected failure reason, got %+v", failed)
		}
	})
}
