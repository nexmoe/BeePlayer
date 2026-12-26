package sync

import (
	"bytes"
	"context"
	"encoding/json"
	"io/fs"
	"maps"
	"math"
	"slices"

	"github.com/nexmoe/BeePlayer/internal/library"
)

type Syncer struct {
	db      *library.DB
	storage *Storage
	device  string
	gate    chan struct{}
}

// New uses a stable device identifier. Allocate a distinct identifier for each
// installation and reuse its Syncer across runs targeting the same destination.
func New(db *library.DB, storage *Storage, deviceID string) (*Syncer, error) {
	if db == nil || storage == nil || !devicePattern.MatchString(deviceID) {
		return nil, fs.ErrInvalid
	}
	return &Syncer{db: db, storage: storage, device: deviceID, gate: make(chan struct{}, 1)}, nil
}

// Sync downloads each device's most recent complete snapshot, merges the rows,
// and publishes the local result. Separate device objects avoid concurrent
// writers overwriting each other. Alternating slots keep the previous complete
// snapshot available if a connection fails during a write.
func (s *Syncer) Sync(ctx context.Context) error {
	select {
	case s.gate <- struct{}{}:
		defer func() { <-s.gate }()
	case <-ctx.Done():
		return ctx.Err()
	}
	remote, err := s.storage.list(ctx)
	if err != nil {
		return err
	}
	local := remote[s.device]
	var incoming []library.SyncRecord
	for _, device := range slices.Sorted(maps.Keys(remote)) {
		incoming = append(incoming, remote[device].Records...)
	}
	if len(incoming) > 0 {
		if err := s.db.MergeSyncState(ctx, incoming); err != nil {
			return err
		}
	}
	records, err := s.db.ExportSyncState(ctx)
	if err != nil {
		return err
	}
	records = orderedRecords(records)
	if local.Generation > 0 {
		previous, err := json.Marshal(orderedRecords(local.Records))
		if err != nil {
			return err
		}
		current, err := json.Marshal(records)
		if err != nil {
			return err
		}
		if bytes.Equal(previous, current) {
			return nil
		}
	}
	if local.Generation == math.MaxUint64 {
		return fs.ErrInvalid
	}
	return s.storage.write(ctx, snapshot{SnapshotVersion, s.device, local.Generation + 1, records})
}
