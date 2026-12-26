package sync

import (
	"context"
	"fmt"
	"io/fs"
	"path"

	"github.com/nexmoe/BeePlayer/internal/library"
	"github.com/nexmoe/BeePlayer/internal/vfs"
)

// Service resolves the current destination on each run, including after edits.
type Service struct {
	DB      *library.DB
	Sources *vfs.Registry
	Device  string
	mu      chan struct{}
}

func NewService(db *library.DB, sources *vfs.Registry, device string) *Service {
	return &Service{DB: db, Sources: sources, Device: device, mu: make(chan struct{}, 1)}
}

// Sync uses the directory of snapshotPath for the per-device snapshot slots.
func (s *Service) Sync(ctx context.Context, sourceID, snapshotPath string) error {
	select {
	case s.mu <- struct{}{}:
		defer func() { <-s.mu }()
	case <-ctx.Done():
		return ctx.Err()
	}
	provider, ok := s.Sources.Get(sourceID)
	if !ok {
		return fmt.Errorf("sync source %q: %w", sourceID, fs.ErrNotExist)
	}
	name, err := vfs.CleanPath(snapshotPath)
	if err != nil || name == "" {
		return fs.ErrInvalid
	}
	storage, err := NewStorage(provider, path.Dir(name))
	if err != nil {
		return err
	}
	syncer, err := New(s.DB, storage, s.Device)
	if err != nil {
		return err
	}
	return syncer.Sync(ctx)
}
