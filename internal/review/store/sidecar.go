package store

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/egoist/mygo/plugins/sqlite"
)

const sidecarVersion = 1

// Sidecar is the versioned, portable review snapshot adjacent to a media file.
type Sidecar struct {
	Version  int       `json:"version"`
	Clip     Clip      `json:"clip"`
	Subclips []Subclip `json:"subclips"`
	Markers  []Marker  `json:"markers"`
}

func SidecarPath(mediaPath string) string { return mediaPath + ".beereview.json" }

func localSidecarPath(mediaPath string) (string, error) {
	if mediaPath == "" || strings.Contains(mediaPath, "://") {
		return "", fmt.Errorf("sidecar requires a local media path: %w", fs.ErrInvalid)
	}
	return SidecarPath(filepath.Clean(mediaPath)), nil
}

// WriteSidecar atomically replaces the sidecar adjacent to mediaPath.
func WriteSidecar(mediaPath string, data Sidecar) error {
	path, err := localSidecarPath(mediaPath)
	if err != nil {
		return err
	}
	if data.Version == 0 {
		data.Version = sidecarVersion
	}
	if data.Version != sidecarVersion {
		return fmt.Errorf("unsupported review sidecar version %d", data.Version)
	}
	// Lstat permits replacing a sidecar symlink safely. If the media resolves
	// to the destination itself, replacing that directory entry would replace
	// what the caller sees as source media.
	if destination, err := os.Lstat(path); err == nil {
		if source, err := os.Stat(mediaPath); err == nil && os.SameFile(source, destination) {
			return fmt.Errorf("sidecar destination aliases the source media: %w", fs.ErrInvalid)
		}
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".beereview-*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	defer tmp.Close()

	encoder := json.NewEncoder(tmp)
	encoder.SetIndent("", "  ")
	if err := encoder.Encode(data); err != nil {
		return err
	}
	if err := tmp.Sync(); err != nil {
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

func ReadSidecar(mediaPath string) (Sidecar, error) {
	path, err := localSidecarPath(mediaPath)
	if err != nil {
		return Sidecar{}, err
	}
	file, err := os.Open(path)
	if err != nil {
		return Sidecar{}, err
	}
	defer file.Close()
	decoder := json.NewDecoder(file)
	var data Sidecar
	if err := decoder.Decode(&data); err != nil {
		return Sidecar{}, err
	}
	var trailing json.RawMessage
	if err := decoder.Decode(&trailing); err != io.EOF {
		if err == nil {
			err = fmt.Errorf("unexpected data after review sidecar")
		}
		return Sidecar{}, err
	}
	if data.Version != sidecarVersion {
		return Sidecar{}, fmt.Errorf("unsupported review sidecar version %d", data.Version)
	}
	return data, nil
}

// SyncClipToSidecar snapshots one clip and its children in a single transaction.
// An empty mediaPath uses the clip's stored path.
func (s *Store) SyncClipToSidecar(ctx context.Context, clipID, mediaPath string) error {
	data := Sidecar{Version: sidecarVersion}
	err := s.db.TransactionFunc(ctx, func(tx *sqlite.Tx) error {
		var err error
		data.Clip, err = getClip(tx.Query, "id=?", clipID)
		if err != nil {
			return err
		}
		data.Subclips, err = listSubclips(tx.Query, clipID)
		if err != nil {
			return err
		}
		data.Markers, err = listMarkers(tx.Query, clipID)
		return err
	})
	if err != nil {
		return err
	}
	if mediaPath == "" {
		mediaPath = data.Clip.Path
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return WriteSidecar(mediaPath, data)
}

// ImportSidecarIntoStore merges the snapshot into the supplied local media
// path, preserving any destination clip ID and children absent from the file.
// A conflicting child ID owned by another clip rolls back the import.
func (s *Store) ImportSidecarIntoStore(ctx context.Context, mediaPath string) (Clip, error) {
	data, err := ReadSidecar(mediaPath)
	if err != nil {
		return Clip{}, err
	}
	data.Clip.Path = mediaPath
	args, err := clipArgs(data.Clip)
	if err != nil {
		return Clip{}, err
	}
	var clip Clip
	err = s.db.TransactionFunc(ctx, func(tx *sqlite.Tx) error {
		// Prefer the identity of an existing destination over the sidecar ID.
		rows, err := tx.Query("SELECT id FROM review_clips WHERE source_id=? AND path=?", data.Clip.SourceID, mediaPath)
		if err != nil {
			return err
		}
		if len(rows.Values) != 0 {
			args[0] = rows.Values[0][0]
		}
		if _, err := tx.Execute(clipInsert+" ON CONFLICT(source_id,path) DO UPDATE SET "+clipUpdates, args...); err != nil {
			return err
		}
		clip, err = getClip(tx.Query, "source_id=? AND path=?", data.Clip.SourceID, mediaPath)
		if err != nil {
			return err
		}
		for _, child := range data.Subclips {
			if child.ID == "" || child.ClipID != data.Clip.ID {
				return fmt.Errorf("invalid sidecar subclip identity: %w", fs.ErrInvalid)
			}
			child.ClipID = clip.ID
			child.CreatedAt = stamped(child.CreatedAt)
			if err := checkSubclip(child); err != nil {
				return err
			}
			result, err := tx.Execute(subclipInsert+" ON CONFLICT(id) DO UPDATE SET "+subclipUpdates+
				" WHERE review_subclips.clip_id=excluded.clip_id", subclipArgs(child)...)
			if err != nil {
				return err
			}
			if result.Changes == 0 {
				return fmt.Errorf("sidecar subclip %q belongs to another clip", child.ID)
			}
		}
		for _, child := range data.Markers {
			if child.ID == "" || child.ClipID != data.Clip.ID {
				return fmt.Errorf("invalid sidecar marker identity: %w", fs.ErrInvalid)
			}
			child.ClipID = clip.ID
			child.CreatedAt = stamped(child.CreatedAt)
			if child.UpdatedAt.IsZero() {
				child.UpdatedAt = child.CreatedAt
			}
			child, err := prepareMarker(child)
			if err != nil {
				return err
			}
			result, err := tx.Execute(markerInsert+" ON CONFLICT(id) DO UPDATE SET "+markerUpdates+
				" WHERE review_markers.clip_id=excluded.clip_id", markerArgs(child)...)
			if err != nil {
				return err
			}
			if result.Changes == 0 {
				return fmt.Errorf("sidecar marker %q belongs to another clip", child.ID)
			}
		}
		return nil
	})
	if err != nil {
		return Clip{}, err
	}
	return clip, nil
}
