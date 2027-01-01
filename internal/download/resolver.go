package download

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/nexmoe/BeePlayer/internal/library"
)

type Resolver struct{ DB *library.DB }

type Resolution struct {
	Catalog                                       *library.CatalogPlayback
	SourceID, RemotePath, OriginFileID, LocalPath string
}

// DetachedCopy verifies a completed download whose original source was removed.
func (r Resolver) DetachedCopy(ctx context.Context, file library.MediaFile) (string, error) {
	id, ok := strings.CutPrefix(file.ID, "offline:")
	if !ok || !file.IsLocalCopy || file.SourceID != offlineSource || file.OriginFileID != "" {
		return "", fs.ErrInvalid
	}
	task, err := r.DB.GetDownload(ctx, id)
	if err != nil {
		return "", err
	}
	if task.SourceID != offlineSource || task.State != StateCompleted || task.LocalPath != file.Path {
		return "", fs.ErrNotExist
	}
	valid, err := verifyCompleted(ctx, task)
	if err != nil {
		return "", err
	}
	if !valid {
		return "", fs.ErrNotExist
	}
	return task.LocalPath, nil
}

// Resolve selects a completed, still-present offline copy. OriginFileID
// remains the canonical key used to write progress even during offline playback.
func (r Resolver) Resolve(ctx context.Context, sourceID, name, originID string) (Resolution, error) {
	return r.ResolveRoute(ctx, sourceID, name, originID, "")
}

// ResolveRoute requires a matching copy for explicit choices. Automatic
// playback can use any saved version of the same logical media.
func (r Resolver) ResolveRoute(ctx context.Context, sourceID, name, originID, route string) (Resolution, error) {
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
	lookupID := originID
	if route != "" && out.SourceID != "" && out.RemotePath != "" {
		// The selection may have been downloaded before its first playback
		// created the origin row, with other versions saved afterwards.
		lookupID = ""
	}
	rows, err := r.DB.CompletedDownloads(ctx, out.SourceID, out.RemotePath, lookupID)
	if err != nil {
		return out, err
	}
	if len(rows) == 0 && lookupID != "" && out.SourceID != "" && out.RemotePath != "" {
		rows, err = r.DB.CompletedDownloads(ctx, out.SourceID, out.RemotePath, "")
		if err != nil {
			return out, err
		}
	}
	checked := make(map[string]bool)
	for _, task := range rows {
		if route != "" && task.Route != route {
			continue
		}
		checked[task.LocalPath] = true
		valid, err := verifyCompleted(ctx, task)
		if err != nil {
			return out, err
		}
		if valid {
			out.LocalPath = task.LocalPath
			if play, ok := task.CatalogPlayback(); ok {
				out.Catalog = &play
			}
			if task.OriginFileID != "" {
				out.OriginFileID = task.OriginFileID
			}
			return out, nil
		}
	}
	if originID != "" && route == "" {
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
	m.control.Lock()
	defer m.control.Unlock()
	rows, err := m.db.CompletedDownloads(ctx, sourceID, name, originID)
	if err != nil {
		return err
	}
	if id, ok := strings.CutPrefix(originID, "offline:"); sourceID == offlineSource && ok {
		task, err := m.db.GetDownload(ctx, id)
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		if err == nil && task.SourceID == offlineSource && task.State == StateCompleted && task.ParentID == "" && task.LocalPath == name {
			rows = append(rows, task)
		}
	} else if originID != "" && sourceID != "" && name != "" {
		// A transfer started before its source was indexed has no origin ID.
		byPath, err := m.db.CompletedDownloads(ctx, sourceID, name, "")
		if err != nil {
			return err
		}
		for _, task := range byPath {
			if task.OriginFileID == "" {
				rows = append(rows, task)
			}
		}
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
			if err := m.removeFiles(ctx, row, true); err != nil {
				return err
			}
		}
		if err := m.db.RemoveDownloadCopy(ctx, task.ID, copyID(task.ID)); err != nil {
			return err
		}
	}
	return nil
}
