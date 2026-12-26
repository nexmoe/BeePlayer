// Package sync exchanges library state through a user-configured VFS folder.
package sync

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"slices"
	"strings"

	"github.com/nexmoe/BeePlayer/internal/library"
)

const SnapshotVersion = 1

var ErrSnapshotVersion = errors.New("unsupported sync snapshot version")

const maxSnapshotSize = 32 << 20

type snapshot struct {
	Version    int                  `json:"version"`
	Device     string               `json:"device"`
	Generation uint64               `json:"generation"`
	Records    []library.SyncRecord `json:"records"`
}

type snapshotEnvelope struct {
	Checksum string          `json:"sha256"`
	Payload  json.RawMessage `json:"snapshot"`
}

func encodeSnapshot(s snapshot) ([]byte, error) {
	payload, err := json.Marshal(s)
	if err != nil {
		return nil, err
	}
	hash := sha256.Sum256(payload)
	data, err := json.Marshal(snapshotEnvelope{hex.EncodeToString(hash[:]), payload})
	if len(data) > maxSnapshotSize {
		return nil, errors.New("sync snapshot exceeds size limit")
	}
	return data, err
}

func decodeSnapshot(data []byte) (snapshot, error) {
	var env snapshotEnvelope
	if err := decodeStrict(data, &env); err != nil {
		return snapshot{}, err
	}
	hash := sha256.Sum256(env.Payload)
	if hex.EncodeToString(hash[:]) != env.Checksum {
		return snapshot{}, errors.New("invalid sync snapshot checksum")
	}
	var version struct{ Version int }
	if json.Unmarshal(env.Payload, &version) != nil {
		return snapshot{}, errors.New("invalid sync snapshot JSON")
	}
	if version.Version != SnapshotVersion {
		return snapshot{}, ErrSnapshotVersion
	}
	var s snapshot
	if err := decodeStrict(env.Payload, &s); err != nil {
		return snapshot{}, err
	}
	if !devicePattern.MatchString(s.Device) || s.Generation == 0 {
		return snapshot{}, errors.New("invalid sync snapshot")
	}
	return s, nil
}

func decodeStrict(data []byte, out any) error {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if dec.Decode(out) != nil || dec.Decode(new(any)) != io.EOF {
		return errors.New("invalid sync snapshot JSON")
	}
	return nil
}

func orderedRecords(records []library.SyncRecord) []library.SyncRecord {
	if len(records) == 0 {
		return []library.SyncRecord{}
	}
	slices.SortFunc(records, func(a, b library.SyncRecord) int {
		if cmp := strings.Compare(a.Kind, b.Kind); cmp != 0 {
			return cmp
		}
		return strings.Compare(a.Key, b.Key)
	})
	return records
}
