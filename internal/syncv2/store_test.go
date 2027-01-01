package syncv2

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"sync"
	"testing"
)

// Replica is the application adapter for protocol tests. It deliberately
// exercises the public merge contract, not SQLite transaction semantics.
type replica struct {
	mu      sync.Mutex
	node    string
	seq     int64
	out     []SyncOp
	data    map[string]SyncOp
	cursors map[string]string
}

func testDevice(t *testing.T, b CloudKitBackend, id string) (*Engine, *replica) {
	t.Helper()
	s := &replica{node: id, data: map[string]SyncOp{}, cursors: map[string]string{}}
	keys, err := DeriveSubkeys(make([]byte, 32), make([]byte, 16))
	if err != nil {
		t.Fatal(err)
	}
	e, err := NewEngine(EngineOptions{Store: s, Transport: NewCloudKitTransport(b), Device: DeviceInfo{DeviceID: id}, VaultID: "test", Keys: &keys, PageSize: 1})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(e.Close)
	return e, s
}

func (s *replica) add(d Domain, n int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for range n {
		s.seq++
		kind := "favorites"
		if d == DomainLibrary {
			kind = "media_items"
		}
		op := SyncOp{ID: s.seq, Domain: d, Kind: kind, EntityKey: fmt.Sprint(s.seq), HLC: HLC{uint64(s.seq), 0, s.node}, Payload: json.RawMessage(`{"name":"sample"}`)}
		s.out = append(s.out, op)
		s.data[op.EntityKey] = op
	}
}

func (s *replica) count() int { s.mu.Lock(); defer s.mu.Unlock(); return len(s.data) }
func (s *replica) ReadOutbox(ctx context.Context, d DomainSet, n int) ([]SyncOp, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []SyncOp
	for _, op := range s.out {
		if d.Enabled(op.Domain) {
			out = append(out, op)
			if len(out) == n {
				break
			}
		}
	}
	return out, ctx.Err()
}

func (s *replica) AckOutbox(ctx context.Context, ops []SyncOp) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, op := range ops {
		s.out = slices.DeleteFunc(s.out, func(v SyncOp) bool { return op.ID == v.ID && op.HLC == v.HLC })
	}
	return ctx.Err()
}

func (s *replica) GetCursor(ctx context.Context, id, scope string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cursors[id+"/"+scope], ctx.Err()
}

func (s *replica) SetCursor(ctx context.Context, id, scope, value string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.cursors[id+"/"+scope] = value
	return ctx.Err()
}

func (s *replica) ApplyOps(ctx context.Context, ops []SyncOp) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, op := range ops {
		if ShouldApplyOp(s.data[op.EntityKey], op) {
			s.data[op.EntityKey] = op
		}
	}
	return ctx.Err()
}

func (s *replica) ExportDomainCheckpoint(ctx context.Context, d Domain, id string) (CheckpointPayload, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p := CheckpointPayload{Domain: d, SourceID: id}
	for _, op := range s.data {
		if op.Domain == d {
			p.Ops = append(p.Ops, op)
		}
	}
	return p, ctx.Err()
}

func (s *replica) ImportDomainCheckpoint(ctx context.Context, p CheckpointPayload) error {
	return s.ApplyOps(ctx, p.Ops)
}

func (s *replica) GCTombstones(ctx context.Context, before int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for k, v := range s.data {
		if v.Deleted && int64(v.HLC.PhysicalMS) < before {
			delete(s.data, k)
		}
	}
	return ctx.Err()
}

func checkBatches(t *testing.T, b CloudKitBackend, n int) {
	t.Helper()
	v, err := b.ListRecords(t.Context(), RecordBatch)
	if err != nil || len(v) != n {
		t.Fatalf("got %d batches, want %d: %v", len(v), n, err)
	}
}
