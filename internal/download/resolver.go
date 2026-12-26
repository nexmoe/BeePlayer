package download

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/nexmoe/BeePlayer/internal/library"
)

type Resolver struct{ DB *library.DB }

type Resolution struct {
	SourceID, RemotePath, OriginFileID, LocalPath string
}

// Resolve selects a completed, still-present offline copy. OriginFileID
// remains the canonical key used to write progress even during offline playback.
func (r Resolver) Resolve(ctx context.Context, sourceID, name, originID string) (Resolution, error) {
	out := Resolution{SourceID: sourceID, RemotePath: name, OriginFileID: originID}
	if originID == "" {
		origin, err := r.DB.FindMediaFile(ctx, sourceID, name)
		if err == nil {
			originID = origin.ID
			if origin.IsLocalCopy && origin.OriginFileID != "" {
				originID = origin.OriginFileID
			}
			out.OriginFileID = originID
		} else if !errors.Is(err, fs.ErrNotExist) {
			return out, err
		}
	}
	if originID != "" && (sourceID == "" || name == "") {
		origin, err := r.DB.GetMediaFile(ctx, originID)
		if err == nil {
			out.SourceID, out.RemotePath = origin.SourceID, origin.Path
		} else if !errors.Is(err, fs.ErrNotExist) {
			return out, err
		}
	}
	rows, err := r.DB.CompletedDownloads(ctx, sourceID, name, originID)
	if err != nil {
		return out, err
	}
	if len(rows) == 0 && originID != "" && out.SourceID != "" && out.RemotePath != "" {
		rows, err = r.DB.CompletedDownloads(ctx, out.SourceID, out.RemotePath, "")
		if err != nil {
			return out, err
		}
	}
	checked := make(map[string]bool)
	for _, task := range rows {
		checked[task.LocalPath] = true
		valid, err := verifyCompleted(ctx, task)
		if err != nil {
			return out, err
		}
		if valid {
			out.LocalPath = task.LocalPath
			if task.OriginFileID != "" {
				out.OriginFileID = task.OriginFileID
			}
			return out, nil
		}
	}
	if originID != "" {
		copies, err := r.DB.ListLocalCopies(ctx, originID)
		if err != nil {
			return out, err
		}
		for _, copy := range copies {
			if !checked[copy.Path] && validCopy(copy.Path, copy.Size) {
				out.LocalPath = copy.Path
				break
			}
		}
	}
	return out, nil
}

func validCopy(name string, size int64) bool {
	if !filepath.IsAbs(name) || size < 0 {
		return false
	}
	info, err := os.Lstat(name)
	return err == nil && info.Mode().IsRegular() && info.Size() == size
}

func verifyCompleted(ctx context.Context, task library.Download) (bool, error) {
	if task.DoneBytes != task.TotalBytes || !validCopy(task.LocalPath, task.TotalBytes) {
		return false, nil
	}
	if task.LocalSHA256 == "" {
		return true, nil
	}
	f, err := os.Open(task.LocalPath)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return false, err
	}
	if !info.Mode().IsRegular() || info.Size() != task.TotalBytes {
		return false, nil
	}
	if info.ModTime().UnixNano() == task.LocalMTimeNS {
		return true, nil
	}
	digest, err := hashFile(ctx, f)
	return digest == task.LocalSHA256, err
}

// DeleteWatched removes opted-in offline copies and their downloaded subtitles.
func (m *Manager) DeleteWatched(ctx context.Context, sourceID, name, originID string) error {
	rows, err := m.db.CompletedDownloads(ctx, sourceID, name, originID)
	if err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, task := range rows {
		if !task.AutoDelete {
			continue
		}
		children, err := m.db.ListDownloadChildren(ctx, task.ID)
		if err != nil {
			return err
		}
		for _, child := range children {
			if m.active[child.ID] != nil {
				return errors.New("offline subtitles are still downloading")
			}
		}
		if m.active[task.ID] != nil {
			return errors.New("offline copy is still publishing")
		}
		for _, row := range append(children, task) {
			local, err := m.relative(row.LocalPath)
			if err != nil {
				return err
			}
			stage, metadata, err := stagePaths(row.ID)
			if err != nil {
				return err
			}
			paths := []string{stage, metadata}
			if row.State == StateCompleted {
				valid, err := verifyCompleted(ctx, row)
				if err != nil {
					return err
				}
				if valid {
					paths = append(paths, local)
				}
			}
			for _, filename := range paths {
				if err := m.root.Remove(filename); err != nil && !errors.Is(err, fs.ErrNotExist) {
					return err
				}
			}
		}
		if err := m.db.RemoveDownloadCopy(ctx, task.ID, copyID(task.ID)); err != nil {
			return err
		}
	}
	return nil
}
