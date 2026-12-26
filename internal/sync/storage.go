package sync

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path"
	"regexp"
	"strings"

	"github.com/nexmoe/BeePlayer/internal/vfs"
)

var devicePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)
var snapshotName = regexp.MustCompile(`^beeplayer-sync-([a-z0-9][a-z0-9_-]{0,63})\.([01])\.json$`)

type Storage struct {
	provider vfs.WritableProvider
	folder   string
}

// NewStorage selects an existing destination folder or an object store prefix.
func NewStorage(provider vfs.Provider, folder string) (*Storage, error) {
	writer, ok := provider.(vfs.WritableProvider)
	if !ok {
		return nil, errors.New("sync destination is not writable")
	}
	folder, err := vfs.CleanPath(folder)
	if err != nil {
		return nil, err
	}
	return &Storage{writer, folder}, nil
}

func (s *Storage) list(ctx context.Context) (map[string]snapshot, error) {
	list := s.provider.List
	if store, ok := s.provider.(*vfs.S3); ok {
		list = store.ListFresh
	}
	entries, err := list(ctx, s.folder)
	if err != nil {
		return nil, err
	}
	latest := make(map[string]snapshot)
	bad := make(map[string]error)
	for _, entry := range entries {
		if entry.IsDir {
			continue
		}
		base := path.Base(entry.Path)
		match := snapshotName.FindStringSubmatch(base)
		if match == nil || entry.Path != path.Join(s.folder, base) {
			continue
		}
		snap, err := s.read(ctx, entry.Path)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			var malformed *invalidSnapshot
			if !errors.As(err, &malformed) {
				return nil, err
			}
			bad[match[1]] = err
			continue
		}
		if snap.Device != match[1] || snap.Generation%2 != uint64(match[2][0]-'0') {
			bad[match[1]] = errors.New("sync snapshot does not match its storage slot")
			continue
		}
		if old := latest[snap.Device]; snap.Generation > old.Generation {
			latest[snap.Device] = snap
		}
	}
	for device, err := range bad {
		if latest[device].Generation == 0 {
			return nil, fmt.Errorf("read sync snapshot for %s: %w", device, err)
		}
	}
	return latest, nil
}

type invalidSnapshot struct{ error }

func (e *invalidSnapshot) Unwrap() error { return e.error }

func (s *Storage) read(ctx context.Context, name string) (snapshot, error) {
	open := s.provider.OpenRange
	if store, ok := s.provider.(*vfs.S3); ok {
		open = store.OpenPrivateRange
	}
	r, size, err := open(ctx, name, 0, -1)
	if err != nil {
		return snapshot{}, err
	}
	defer r.Close()
	if size > maxSnapshotSize {
		return snapshot{}, &invalidSnapshot{errors.New("sync snapshot exceeds size limit")}
	}
	data, err := io.ReadAll(io.LimitReader(r, maxSnapshotSize+1))
	if err != nil {
		if errors.Is(err, io.ErrUnexpectedEOF) {
			return snapshot{}, &invalidSnapshot{err}
		}
		return snapshot{}, err
	}
	if len(data) > maxSnapshotSize || (size >= 0 && int64(len(data)) != size) {
		return snapshot{}, &invalidSnapshot{errors.New("invalid sync snapshot size")}
	}
	result, err := decodeSnapshot(data)
	if errors.Is(err, ErrSnapshotVersion) {
		return snapshot{}, err
	}
	if err != nil {
		return snapshot{}, &invalidSnapshot{err}
	}
	return result, nil
}

func (s *Storage) write(ctx context.Context, snap snapshot) error {
	data, err := encodeSnapshot(snap)
	if err != nil {
		return err
	}
	name := fmt.Sprintf("beeplayer-sync-%s.%d.json", snap.Device, snap.Generation%2)
	return s.provider.Put(ctx, path.Join(strings.TrimSuffix(s.folder, "/"), name), bytes.NewReader(data), int64(len(data)))
}
