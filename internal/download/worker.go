package download

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/nexmoe/BeePlayer/internal/library"
	"github.com/nexmoe/BeePlayer/internal/vfs"
)

const checkpointInterval = 1 << 20

type partial struct {
	TaskID    string `json:"taskID"`
	ETag      string `json:"etag"`
	Size      int64  `json:"size"`
	DoneBytes int64  `json:"doneBytes"`
	SHA256    string `json:"sha256,omitempty"`
}

func newTaskID() string { return rand.Text() }

func (m *Manager) relative(filename string) (string, error) {
	name, err := filepath.Rel(m.directory, filename)
	if err != nil || name == "." || !filepath.IsLocal(name) {
		return "", fs.ErrInvalid
	}
	return name, nil
}

const stagingDirectory = ".beeplayer-parts"

func stagePaths(id string) (string, string, error) {
	name, err := filepath.Localize(id)
	if err != nil || filepath.Base(name) != name || name == "." {
		return "", "", fs.ErrInvalid
	}
	stage := filepath.Join(stagingDirectory, name+".part")
	return stage, stage + ".json", nil
}

func (m *Manager) execute(ctx context.Context, p vfs.Provider, task library.Download, limiter *tokenBucket) {
	task.State, task.Error = StateRunning, ""
	if err := m.db.PutDownload(ctx, task); err != nil {
		return
	}
	err := m.download(ctx, p, &task, limiter)
	if err == nil {
		return
	}
	switch {
	case ctx.Err() != nil:
		task.State, task.Error = StateQueued, ""
	case task.DoneBytes > 0:
		task.State, task.Error = StateInterrupted, "remote transfer interrupted"
	default:
		task.State, task.Error = StateFailed, "download failed before transfer completed"
	}
	// Persist state after playback cancellation and application shutdown.
	save, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = m.db.PutDownload(save, task)
}

func (m *Manager) loadPartial(root *os.Root, filename string) (partial, error) {
	f, err := root.Open(filename)
	if err != nil {
		return partial{}, err
	}
	defer f.Close()
	var out partial
	err = json.NewDecoder(io.LimitReader(f, 8192)).Decode(&out)
	return out, err
}

func (m *Manager) savePartial(root *os.Root, filename string, v partial) error {
	temp := filename + "." + rand.Text() + ".tmp"
	f, err := root.OpenFile(temp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	defer root.Remove(temp)
	err = json.NewEncoder(f).Encode(v)
	if err == nil {
		err = f.Sync()
	}
	err = errors.Join(err, f.Close())
	if err != nil {
		return err
	}
	return root.Rename(temp, filename)
}

func (m *Manager) download(ctx context.Context, p vfs.Provider, task *library.Download, shared *tokenBucket) error {
	root, err := m.openRoot(true)
	if err != nil {
		return err
	}
	final, err := m.relative(task.LocalPath)
	if err != nil {
		return err
	}
	if err = root.MkdirAll(filepath.Dir(final), 0700); err != nil {
		return err
	}
	stage, metadata, err := stagePaths(task.ID)
	if err != nil {
		return err
	}
	if err = root.MkdirAll(stagingDirectory, 0700); err != nil {
		return err
	}
	rec, metaErr := m.loadPartial(root, metadata)
	// Recover a rename committed immediately before a crash or DB failure,
	// using the durable digest without contacting an offline source.
	if rec.TaskID == task.ID && rec.SHA256 != "" && rec.DoneBytes == rec.Size {
		if matches, err := m.matchFile(ctx, root, final, rec); err != nil {
			return err
		} else if matches {
			return m.complete(ctx, root, task, final, stage, metadata, rec)
		}
	}
	e, err := p.Stat(ctx, task.RemotePath)
	if err != nil {
		return err
	}
	if e.IsDir || e.Live {
		return fs.ErrInvalid
	}
	_, plugin := p.(*vfs.PluginSource)
	if plugin && task.ParentID == "" {
		// A virtual entry can have size zero in Stat. The validated HTTP
		// response is authoritative and is checked again during transfer.
		pluginObject(&e, task.Route, task.TotalBytes)
	}
	if _, err = root.Lstat(final); err == nil {
		return fs.ErrExist
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	canResume := metaErr == nil && rec.TaskID == task.ID && e.ETag != "" && !strings.HasPrefix(e.ETag, "W/") &&
		e.Size >= 0 && rec.ETag == e.ETag && rec.Size == e.Size && rec.DoneBytes >= 0 && rec.DoneBytes <= rec.Size
	// A regular staging file is always owned by this manager. Reject links
	// so a pre-existing path cannot change the file we intend to publish.
	info, statErr := root.Lstat(stage)
	if statErr == nil && !info.Mode().IsRegular() {
		return fs.ErrInvalid
	}
	if statErr != nil && !errors.Is(statErr, fs.ErrNotExist) {
		return statErr
	}
	if !canResume || info == nil || info.Size() < rec.DoneBytes {
		rec = partial{TaskID: task.ID, ETag: e.ETag, Size: e.Size}
	}
	f, err := root.OpenFile(stage, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return err
	}
	defer f.Close()
	if err = f.Truncate(rec.DoneBytes); err != nil {
		return err
	}
	if _, err = f.Seek(rec.DoneBytes, io.SeekStart); err != nil {
		return err
	}
	rec.SHA256 = ""
	task.ETag, task.TotalBytes, task.DoneBytes = rec.ETag, rec.Size, rec.DoneBytes
	checkpoint := func() error {
		if err := f.Sync(); err != nil {
			return err
		}
		if err := m.savePartial(root, metadata, rec); err != nil {
			return err
		}
		task.DoneBytes, task.TotalBytes = rec.DoneBytes, rec.Size
		return nil
	}
	if err = checkpoint(); err != nil {
		return err
	}
	if err = m.db.PutDownload(ctx, *task); err != nil {
		return err
	}
	if rec.Size < 0 || rec.DoneBytes < rec.Size {
		err = m.transfer(ctx, p, task, f, &rec, shared, func() error {
			if err := checkpoint(); err != nil {
				return err
			}
			if err := m.db.PutDownload(ctx, *task); err != nil {
				return err
			}
			if m.opts.OnProgress != nil {
				m.opts.OnProgress()
			}
			return nil
		})
		if err != nil {
			return errors.Join(err, checkpoint())
		}
	}
	latest, err := p.Stat(ctx, task.RemotePath)
	if err != nil {
		return errors.Join(err, checkpoint())
	}
	if plugin && task.ParentID == "" {
		pluginObject(&latest, task.Route, rec.Size)
	}
	if latest.Live || latest.IsDir || latest.ETag != e.ETag || latest.Size >= 0 && latest.Size != rec.DoneBytes {
		rec.DoneBytes = 0
		if err = f.Truncate(0); err != nil {
			return err
		}
		return errors.Join(errors.New("remote file changed during download"), checkpoint())
	}
	rec.Size = rec.DoneBytes
	if err = checkpoint(); err != nil {
		return err
	}
	if _, err = f.Seek(0, io.SeekStart); err != nil {
		return err
	}
	rec.SHA256, err = hashFile(ctx, f)
	if err != nil {
		return err
	}
	if err = f.Close(); err != nil {
		return err
	}
	if err = m.savePartial(root, metadata, rec); err != nil {
		return err
	}
	// Enqueued destinations are unique in the DB. A no-replace hard link
	// also prevents an unrelated file appearing during transfer from being overwritten.
	if err = root.Link(stage, final); err != nil {
		return err
	}
	if err = root.Remove(stage); err != nil {
		return err
	}
	return m.complete(ctx, root, task, final, stage, metadata, rec)
}

func hashFile(ctx context.Context, r io.Reader) (string, error) {
	hash := sha256.New()
	buf := make([]byte, 256<<10)
	for {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		n, err := r.Read(buf)
		if n > 0 {
			hash.Write(buf[:n])
		}
		if err == io.EOF {
			return hex.EncodeToString(hash.Sum(nil)), nil
		}
		if err != nil {
			return "", err
		}
		if n == 0 {
			return "", io.ErrNoProgress
		}
	}
}

func (m *Manager) matchFile(ctx context.Context, root *os.Root, name string, rec partial) (bool, error) {
	info, err := root.Lstat(name)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if !info.Mode().IsRegular() || info.Size() != rec.Size {
		return false, nil
	}
	f, err := root.Open(name)
	if err != nil {
		return false, err
	}
	defer f.Close()
	hash, err := hashFile(ctx, f)
	return hash == rec.SHA256, err
}

func (m *Manager) complete(ctx context.Context, root *os.Root, task *library.Download, final, stage, metadata string, rec partial) error {
	finished := *task
	finished.State, finished.Error = StateCompleted, ""
	finished.DoneBytes, finished.TotalBytes, finished.ETag = rec.Size, rec.Size, rec.ETag
	info, err := root.Lstat(final)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || info.Size() != rec.Size {
		return fs.ErrInvalid
	}
	finished.LocalSHA256, finished.LocalMTimeNS = rec.SHA256, info.ModTime().UnixNano()
	var copy *library.MediaFile
	if task.OriginFileID != "" {
		origin, err := m.db.GetMediaFile(ctx, task.OriginFileID)
		if err != nil {
			return err
		}
		copy = &library.MediaFile{ID: copyID(task.ID), ItemID: origin.ItemID, EpisodeID: origin.EpisodeID, SourceID: offlineSource,
			Path: task.LocalPath, Size: rec.Size, ETag: rec.ETag, DurationSec: origin.DurationSec, CodecSummaryJSON: origin.CodecSummaryJSON,
			IsLocalCopy: true, OriginFileID: origin.ID}
	}
	if err := m.db.CompleteDownload(ctx, finished, copy); err != nil {
		return err
	}
	*task = finished
	_ = root.Remove(stage)
	_ = root.Remove(metadata)
	return nil
}

func copyID(id string) string { return "offline:" + id }

func (m *Manager) transfer(ctx context.Context, p vfs.Provider, task *library.Download, f *os.File, rec *partial, shared *tokenBucket, checkpoint func() error) (err error) {
	var stream vfs.ReadSeekCloser
	var size int64
	ctx = vfs.WithExpectedETag(ctx, rec.ETag)
	if ps, ok := p.(*vfs.PluginSource); ok && task.ParentID == "" {
		stream, size, err = ps.OpenDownloadRange(ctx, task.RemotePath, task.Route, rec.DoneBytes, -1)
	} else {
		stream, size, err = p.OpenRange(ctx, task.RemotePath, rec.DoneBytes, -1)
	}
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, stream.Close()) }()
	if size >= 0 {
		if rec.Size >= 0 && size != rec.Size {
			return errors.New("remote size changed")
		}
		rec.Size = size
	}
	perTask := newLimiter(task.SpeedLimit)
	bufferSize := 32 << 10
	for _, limiter := range []*tokenBucket{shared, perTask} {
		if limiter != nil {
			bufferSize = min(bufferSize, limiter.burst)
		}
	}
	buf := make([]byte, bufferSize)
	atCheckpoint := rec.DoneBytes
	nextCheckpoint := time.Now().Add(2 * time.Second)
	for rec.Size < 0 || rec.DoneBytes < rec.Size {
		if err := ctx.Err(); err != nil {
			return err
		}
		want := len(buf)
		if rec.Size >= 0 {
			want = int(min(int64(want), rec.Size-rec.DoneBytes))
		}
		n, readErr := stream.Read(buf[:want])
		for _, limiter := range []*tokenBucket{perTask, shared} {
			if limiter != nil && n > 0 {
				if err := limiter.take(ctx, n); err != nil {
					return err
				}
			}
		}
		written, err := f.Write(buf[:n])
		rec.DoneBytes += int64(written)
		if err != nil {
			return err
		}
		if written != n {
			return io.ErrShortWrite
		}
		if rec.DoneBytes-atCheckpoint >= checkpointInterval || time.Now().After(nextCheckpoint) {
			if err := checkpoint(); err != nil {
				return err
			}
			atCheckpoint = rec.DoneBytes
			nextCheckpoint = time.Now().Add(2 * time.Second)
		}
		switch {
		case readErr == io.EOF:
			if rec.Size >= 0 && rec.DoneBytes != rec.Size {
				return io.ErrUnexpectedEOF
			}
			return nil
		case readErr != nil:
			return readErr
		case n == 0:
			return fmt.Errorf("offline provider: %w", io.ErrNoProgress)
		}
	}
	return nil
}
