// Package bridge defines the open review synchronization contract.
package bridge

import (
	"context"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"
	"sync"
)

type ReviewAnnotation struct {
	ID             string  `json:"id"`
	FrameNum       int64   `json:"frame_num"`
	TimeSec        float64 `json:"time_sec"`
	DurationFrames int64   `json:"duration_frames"`
	Author         string  `json:"author"`
	Category       string  `json:"category"`
	Color          string  `json:"color"`
	Body           string  `json:"body"`
	DrawingJSON    string  `json:"drawing_json,omitempty"`
	Resolved       bool    `json:"resolved"`
	UpdatedAt      int64   `json:"updated_at"`
}

type SyncEventKind string

const (
	SyncAnnotationCreated SyncEventKind = "annotation.created"
	SyncAnnotationUpdated SyncEventKind = "annotation.updated"
	SyncAnnotationDeleted SyncEventKind = "annotation.deleted"
)

// SyncEvent identifies deletions by Annotation.ID.
type SyncEvent struct {
	Kind       SyncEventKind    `json:"kind"`
	AssetRef   string           `json:"asset_ref"`
	Annotation ReviewAnnotation `json:"annotation"`
}

type ReviewProvider interface {
	ID() string
	Name() string
	PullAnnotations(ctx context.Context, assetRef string) ([]ReviewAnnotation, error)
	PushAnnotation(ctx context.Context, assetRef string, note ReviewAnnotation) error
	WatchRoom(ctx context.Context, roomID string, onEvent func(SyncEvent)) error
}

// Registry is safe for concurrent use. Its zero value is ready to use.
// Provider code is never invoked while the registry lock is held.
type Registry struct {
	mu        sync.RWMutex
	providers map[string]ReviewProvider
}

func (r *Registry) Register(p ReviewProvider) error {
	if p == nil || reflect.ValueOf(p).Kind() == reflect.Pointer && reflect.ValueOf(p).IsNil() {
		return fmt.Errorf("nil review provider")
	}
	id := p.ID()
	if id == "" || strings.TrimSpace(id) != id {
		return fmt.Errorf("invalid review provider ID %q", id)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.providers[id]; ok {
		return fmt.Errorf("review provider %q already registered", id)
	}
	if r.providers == nil {
		r.providers = make(map[string]ReviewProvider)
	}
	r.providers[id] = p
	return nil
}

func (r *Registry) Unregister(id string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	_, ok := r.providers[id]
	delete(r.providers, id)
	return ok
}

func (r *Registry) Get(id string) (ReviewProvider, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	p, ok := r.providers[id]
	return p, ok
}

// List returns a snapshot in provider ID order.
func (r *Registry) List() []ReviewProvider {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]ReviewProvider, 0, len(r.providers))
	for _, id := range slices.Sorted(maps.Keys(r.providers)) {
		out = append(out, r.providers[id])
	}
	return out
}
