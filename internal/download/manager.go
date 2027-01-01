// Package download manages restartable offline copies of VFS media.
package download

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/nexmoe/BeePlayer/internal/library"
	"github.com/nexmoe/BeePlayer/internal/vfs"
)

const (
	StateQueued      = "queued"
	StateRunning     = "running"
	StatePaused      = "paused"
	StateCancelled   = "cancelled"
	StateCompleted   = "completed"
	StateInterrupted = "interrupted"
	StateFailed      = "failed"
)

const offlineSource = "beeplayer.offline"

type Options struct {
	// Called after durable worker writes. Completion includes failure and cancellation.
	OnFinished             func()
	OnProgress             func()
	Root                   string
	MaxConcurrent          int
	GlobalBytesPerSecond   int64
	ContinueDuringPlayback bool
	PlaybackActive         bool
}

type EnqueueOptions struct {
	Route               string
	Catalog             *library.CatalogPlayback
	Destination         string
	OriginFileID        string
	BytesPerSecond      int64
	AutoDeleteOnWatched bool
}

type activeDownload struct {
	cancel context.CancelFunc
	done   chan struct{}
}

type Manager struct {
	db         *library.DB
	providers  *vfs.Registry
	opts       Options
	rootMu     sync.Mutex
	root       *os.Root
	rootClosed bool
	directory  string
	limiter    *tokenBucket
	ctx        context.Context
	cancel     context.CancelFunc
	wake       chan struct{}
	mu         sync.Mutex
	active     map[string]*activeDownload
	blocked    map[string]bool
	control    sync.Mutex
	playing    bool
	work       sync.WaitGroup
	closeOnce  sync.Once
	closeErr   error
}

func NewManager(ctx context.Context, db *library.DB, providers *vfs.Registry, opts Options) (*Manager, error) {
	if db == nil || providers == nil || opts.Root == "" || opts.GlobalBytesPerSecond < 0 {
		return nil, fs.ErrInvalid
	}
	if opts.MaxConcurrent <= 0 {
		opts.MaxConcurrent = 2
	}
	directory, err := filepath.Abs(opts.Root)
	if err != nil {
		return nil, err
	}
	life, cancel := context.WithCancel(context.Background())
	m := &Manager{db: db, providers: providers, opts: opts, directory: directory,
		limiter: newLimiter(opts.GlobalBytesPerSecond), playing: opts.PlaybackActive, ctx: life, cancel: cancel, wake: make(chan struct{}, 1), active: make(map[string]*activeDownload), blocked: make(map[string]bool)}
	if err := m.recoverQueue(ctx); err != nil {
		cancel()
		return nil, err
	}
	m.work.Go(m.schedule)
	m.signal()
	return m, nil
}

// openRoot lazily opens the download directory so app startup never touches
// protected folders like ~/Downloads until a download actually accesses disk.
func (m *Manager) openRoot(create bool) (*os.Root, error) {
	m.rootMu.Lock()
	if m.rootClosed || m.ctx.Err() != nil {
		m.rootMu.Unlock()
		return nil, fs.ErrClosed
	}
	if m.root != nil {
		root := m.root
		m.rootMu.Unlock()
		return root, nil
	}
	m.rootMu.Unlock()

	if create {
		if err := os.MkdirAll(m.directory, 0700); err != nil {
			return nil, err
		}
	}
	root, err := os.OpenRoot(m.directory)
	if err != nil {
		if !create && errors.Is(err, fs.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}

	m.rootMu.Lock()
	if m.rootClosed || m.ctx.Err() != nil {
		m.rootMu.Unlock()
		_ = root.Close()
		return nil, fs.ErrClosed
	}
	if m.root != nil {
		existing := m.root
		m.rootMu.Unlock()
		_ = root.Close()
		return existing, nil
	}
	m.root = root
	m.rootMu.Unlock()
	return root, nil
}

func (m *Manager) recoverQueue(ctx context.Context) error {
	source, err := m.db.GetSource(ctx, offlineSource)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		if err = m.db.PutSource(ctx, library.Source{ID: offlineSource, Kind: string(vfs.SourceLocal), Name: "Offline downloads", Endpoint: m.directory}); err != nil {
			return err
		}
	case err != nil:
		return err
	case source.Kind != string(vfs.SourceLocal):
		return errors.New("offline source ID conflicts with an existing source")
	}
	rows, err := m.db.ListDownloads(ctx)
	if err != nil {
		return err
	}
	for _, task := range rows {
		if task.State == StateRunning || task.State == StateInterrupted {
			task.State, task.Error = StateQueued, ""
			if err := m.db.PutDownload(ctx, task); err != nil {
				return err
			}
		}
	}
	return nil
}

func (m *Manager) signal() {
	select {
	case m.wake <- struct{}{}:
	default:
	}
}

func (m *Manager) Close() error {
	m.closeOnce.Do(func() {
		m.cancel()
		m.work.Wait()
		m.control.Lock()
		m.rootMu.Lock()
		m.rootClosed = true
		root := m.root
		m.root = nil
		m.rootMu.Unlock()
		m.control.Unlock()
		if root != nil {
			m.closeErr = root.Close()
		}
	})
	return m.closeErr
}

func (m *Manager) SetPlaybackActive(active bool) {
	m.mu.Lock()
	m.playing = active
	if active && !m.opts.ContinueDuringPlayback {
		for _, work := range m.active {
			work.cancel()
		}
	}
	m.mu.Unlock()
	m.signal()
}

// SetLimits updates the queue's worker count and shared rate budget.
func (m *Manager) SetLimits(concurrency int, bytesPerSecond int64) {
	if concurrency <= 0 {
		concurrency = 2
	}
	m.mu.Lock()
	if m.opts.GlobalBytesPerSecond != bytesPerSecond {
		m.limiter = newLimiter(bytesPerSecond)
		m.opts.GlobalBytesPerSecond = bytesPerSecond
		for _, work := range m.active {
			work.cancel()
		}
	}
	m.opts.MaxConcurrent = concurrency
	m.mu.Unlock()
	m.signal()
}

// Wake schedules queued tasks after a source is added to the registry.
// HasActive includes tasks still releasing their provider after cancellation.
func (m *Manager) HasActive() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.active) > 0
}

func (m *Manager) Wake() { m.signal() }

func (m *Manager) schedule() {
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-m.ctx.Done():
			return
		case <-ticker.C:
		case <-m.wake:
		}
		m.mu.Lock()
		rows, err := m.db.ListDownloads(m.ctx)
		if err != nil {
			m.mu.Unlock()
			continue
		}
		for _, task := range rows {
			if m.ctx.Err() != nil || m.playing && !m.opts.ContinueDuringPlayback || len(m.active) >= m.opts.MaxConcurrent {
				break
			}
			if task.State != StateQueued || m.active[task.ID] != nil || m.blocked[task.ID] {
				continue
			}
			p, ok := m.providers.Get(task.SourceID)
			if !ok {
				continue
			}
			worker, cancel := context.WithCancel(m.ctx)
			active := &activeDownload{cancel: cancel, done: make(chan struct{})}
			m.active[task.ID] = active
			limiter := m.limiter
			m.work.Go(func() {
				defer func() {
					cancel()
					m.mu.Lock()
					delete(m.active, task.ID)
					close(active.done)
					m.mu.Unlock()
					m.signal()
					if m.ctx.Err() == nil && m.opts.OnFinished != nil {
						m.opts.OnFinished()
					}
				}()
				m.execute(worker, p, task, limiter)
			})
		}
		m.mu.Unlock()
	}
}

// Retry queues an interrupted download and preserves its verified checkpoint.
func (m *Manager) Retry(ctx context.Context, id string) error {
	m.control.Lock()
	defer m.control.Unlock()
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.ctx.Err() != nil {
		return fs.ErrClosed
	}
	if m.active[id] != nil {
		return errors.New("download is active")
	}
	task, err := m.db.GetDownload(ctx, id)
	if err != nil {
		return err
	}
	if task.State == StateCompleted {
		return fs.ErrExist
	}
	task.State, task.Error = StateQueued, ""
	if err = m.db.PutDownload(ctx, task); err != nil {
		return err
	}
	m.signal()
	return nil
}

type selection struct {
	entry    vfs.Entry
	relative string
}

func safeComponent(name string) string {
	name = strings.Map(func(r rune) rune {
		if r < 32 || strings.ContainsRune(`<>:"/\|?*`, r) {
			return '_'
		}
		return r
	}, name)
	name = strings.TrimRight(name, ". ")
	if name == "" {
		return "media"
	}
	stem, _, _ := strings.Cut(strings.ToUpper(name), ".")
	switch stem {
	case "CON", "PRN", "AUX", "NUL", "COM1", "COM2", "COM3", "COM4", "COM5", "COM6", "COM7", "COM8", "COM9", "LPT1", "LPT2", "LPT3", "LPT4", "LPT5", "LPT6", "LPT7", "LPT8", "LPT9":
		return "_" + name
	}
	return name
}

func (m *Manager) Enqueue(ctx context.Context, sourceID, name string, opts EnqueueOptions) ([]library.Download, error) {
	if m.ctx.Err() != nil {
		return nil, fs.ErrClosed
	}
	if opts.BytesPerSecond < 0 {
		return nil, fs.ErrInvalid
	}
	p, ok := m.providers.Get(sourceID)
	if !ok {
		return nil, fs.ErrNotExist
	}
	initial, err := p.Stat(ctx, name)
	if err != nil {
		return nil, err
	}
	var catalogJSON string
	if opts.Catalog != nil {
		if opts.Catalog.Record.SourceID != sourceID || opts.Catalog.Episode.Path != name || initial.IsDir {
			return nil, fs.ErrInvalid
		}
		catalogJSON, err = library.DownloadCatalogJSON(*opts.Catalog)
		if err != nil {
			return nil, err
		}
	}
	if opts.OriginFileID != "" {
		origin, err := m.db.GetMediaFile(ctx, opts.OriginFileID)
		if err != nil {
			return nil, err
		}
		if initial.IsDir || origin.SourceID != sourceID || origin.Path != name || origin.IsLocalCopy {
			return nil, fs.ErrInvalid
		}
	}
	dest := opts.Destination
	if dest == "" {
		label := initial.Name
		if label == "" || label == "." || label == "/" {
			label = path.Base(name)
		}
		if opts.Catalog != nil || opts.Route != "" {
			// Virtual entries often share a display name across seasons or
			// versions. Include the stable path and route in their destination.
			key := library.MediaFileID(sourceID, name+"\x00"+opts.Route)
			if opts.Catalog != nil {
				label = opts.Catalog.Record.Card.Title
			}
			if len([]rune(label)) > 48 {
				label = string([]rune(label)[:48])
			}
			dest = path.Join(safeComponent(sourceID), key[len(key)-16:], safeComponent(label))
		} else if initial.IsDir && (name == "" || name == "/" || name == ".") {
			dest = safeComponent(sourceID)
		} else {
			dest = path.Join(safeComponent(sourceID), safeComponent(label))
		}
	}
	dest, err = vfs.CleanPath(dest)
	top, _, _ := strings.Cut(dest, "/")
	if err != nil || dest == "" || strings.EqualFold(top, stagingDirectory) {
		return nil, fs.ErrInvalid
	}
	if _, err = filepath.Localize(dest); err != nil {
		return nil, err
	}
	pending := []selection{{initial, dest}}
	if pending[0].entry.Path == "" && !initial.IsDir {
		pending[0].entry.Path = name
	}
	visited := make(map[string]bool)
	var chosen []selection
	for len(pending) > 0 {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		s := pending[len(pending)-1]
		pending = pending[:len(pending)-1]
		if !s.entry.IsDir {
			if _, mediaServer := p.(vfs.MediaServerProvider); mediaServer && s.entry.Path != initial.Path {
				e, err := p.Stat(ctx, s.entry.Path)
				if err != nil {
					return nil, err
				}
				if e.IsDir {
					return nil, fs.ErrInvalid
				}
				s.entry = e
				s.relative = path.Join(path.Dir(s.relative), safeComponent(e.Name))
			}
			if err := checkEntry(ctx, p, &s.entry, opts.Route); err != nil {
				return nil, err
			}
			chosen = append(chosen, s)
			continue
		}
		if visited[s.entry.Path] {
			continue
		}
		visited[s.entry.Path] = true
		children, err := p.List(ctx, s.entry.Path)
		if err != nil {
			return nil, err
		}
		for i := len(children) - 1; i >= 0; i-- {
			row := children[i]
			if row.Path == "" || row.Path == s.entry.Path {
				continue
			}
			pending = append(pending, selection{row, path.Join(s.relative, safeComponent(row.Name))})
		}
	}
	var batch []library.Download
	paths := make(map[string]string)
	appendTask := func(row vfs.Entry, relative, origin, parent string) (library.Download, error) {
		native, err := filepath.Localize(relative)
		if err != nil {
			return library.Download{}, err
		}
		key := strings.ToLower(native)
		if existing, ok := paths[key]; ok {
			if existing == row.Path {
				return library.Download{}, nil
			}
			return library.Download{}, errors.New("offline files have conflicting destination names")
		}
		paths[key] = row.Path
		task := library.Download{ID: newTaskID(), SourceID: sourceID, RemotePath: row.Path,
			LocalPath: filepath.Join(m.directory, native), TotalBytes: row.Size, ETag: row.ETag, State: StateQueued,
			SpeedLimit: opts.BytesPerSecond, OriginFileID: origin, AutoDelete: opts.AutoDeleteOnWatched, ParentID: parent}
		if parent == "" {
			task.Route, task.CatalogJSON = opts.Route, catalogJSON
		}
		if p.Kind() == vfs.SourcePlugin && !vfs.ValidCatalogPath(task.RemotePath) {
			return library.Download{}, fs.ErrInvalid
		}
		batch = append(batch, task)
		return task, nil
	}
	isSubtitle := func(e vfs.Entry) bool {
		switch strings.ToLower(path.Ext(e.Name)) {
		case ".ass", ".srt", ".vtt", ".ssa", ".sup", ".sub":
			return true
		}
		return e.MediaKind == "subtitle"
	}
	for _, s := range chosen {
		if isSubtitle(s.entry) {
			continue
		}
		origin := ""
		if !initial.IsDir {
			origin = opts.OriginFileID
		}
		if origin == "" {
			file, err := m.db.FindMediaFile(ctx, sourceID, s.entry.Path)
			if err == nil {
				origin = file.ID
			} else if !errors.Is(err, fs.ErrNotExist) {
				return nil, err
			}
		}
		task, err := appendTask(s.entry, s.relative, origin, "")
		if err != nil {
			return nil, err
		}
		if task.ID == "" {
			continue
		}
		if opts.Catalog == nil && s.entry.MediaKind != "video" && s.entry.MediaKind != "audio" {
			switch strings.ToLower(path.Ext(s.entry.Name)) {
			case ".mkv", ".mp4", ".mov", ".avi", ".m2ts", ".ts", ".webm", ".m4v", ".strm", ".mpg", ".mpeg", ".wmv", ".mp3", ".flac", ".wav", ".m4a":
			default:
				continue
			}
		}
		sidecars, err := vfs.FindSidecars(ctx, p, s.entry.Path)
		if err != nil {
			return nil, err
		}
		for _, sub := range sidecars {
			subtitleName := offlineSubtitleName(s.entry.Name, s.relative, sub)
			_, err := appendTask(sub.Entry, path.Join(path.Dir(s.relative), subtitleName), "", task.ID)
			if err != nil {
				return nil, err
			}
		}
	}
	for _, s := range chosen {
		if !isSubtitle(s.entry) {
			continue
		}
		if _, err := appendTask(s.entry, s.relative, "", ""); err != nil {
			return nil, err
		}
	}
	if err := m.db.InsertDownloads(ctx, batch); err != nil {
		return nil, err
	}
	m.signal()
	return batch, nil
}

// Keep language and forced-track suffixes if a user renames the downloaded
// video, so local playback can discover its subtitles by the new stem.
func offlineSubtitleName(originalName, destination string, sub vfs.Sidecar) string {
	stem := strings.TrimSuffix(path.Base(destination), path.Ext(destination))
	orig := strings.TrimSuffix(originalName, path.Ext(originalName))
	name := sub.Entry.Name
	for _, matchOrig := range []string{orig, vfs.StripDownloaderFormatSuffix(orig)} {
		if matchOrig != "" && len(name) > len(matchOrig) && name[len(matchOrig)] == '.' && strings.EqualFold(name[:len(matchOrig)], matchOrig) {
			return safeComponent(stem + name[len(matchOrig):])
		}
	}
	if name == "" {
		name = safeComponent(sub.Language) + ".srt"
	}
	return safeComponent(stem + "." + name)
}
