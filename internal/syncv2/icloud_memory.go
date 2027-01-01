package syncv2

import (
	"bytes"
	"context"
	"slices"
	"strconv"
	"strings"
	"sync"
)

// MemoryCloudKitBackend represents one private database shared by devices.
// Its change log contains record names only, never copies of large assets.
type MemoryCloudKitBackend struct {
	mu        sync.Mutex
	records   map[string]CKRecord
	changes   []string
	latest    map[string]int
	epoch     int
	listeners map[uint64]func()
	next      uint64
}

func NewMemoryCloudKitBackend() *MemoryCloudKitBackend {
	return &MemoryCloudKitBackend{records: map[string]CKRecord{}, latest: map[string]int{}, listeners: map[uint64]func(){}}
}

func (b *MemoryCloudKitBackend) Available(ctx context.Context) error { return ctx.Err() }
func (b *MemoryCloudKitBackend) FetchRecord(ctx context.Context, name string) (CKRecord, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return CKRecord{}, err
	}
	r, ok := b.records[name]
	if !ok {
		return CKRecord{}, ErrRecordNotFound
	}
	r.Data = bytes.Clone(r.Data)
	r.Asset = bytes.Clone(r.Asset)
	return r, nil
}

func inlineRecord(r CKRecord) CKRecord { r.Data = bytes.Clone(r.Data); r.Asset = nil; return r }
func (b *MemoryCloudKitBackend) ListRecords(ctx context.Context, kinds ...string) ([]CKRecord, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	var out []CKRecord
	for _, r := range b.records {
		if slices.Contains(kinds, r.RecordType) {
			out = append(out, inlineRecord(r))
		}
	}
	slices.SortFunc(out, func(a, b CKRecord) int { return strings.Compare(a.RecordName, b.RecordName) })
	return out, nil
}

func (b *MemoryCloudKitBackend) changed(name string) {
	b.changes = append(b.changes, name)
	b.latest[name] = len(b.changes)
}

func (b *MemoryCloudKitBackend) notify() {
	b.mu.Lock()
	callbacks := make([]func(), 0, len(b.listeners))
	for _, fn := range b.listeners {
		callbacks = append(callbacks, fn)
	}
	b.mu.Unlock()
	for _, fn := range callbacks {
		fn()
	}
}

func (b *MemoryCloudKitBackend) SaveRecord(ctx context.Context, r CKRecord) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	b.mu.Lock()
	if old, ok := b.records[r.RecordName]; ok {
		if old.RecordType != r.RecordType || r.RecordType == RecordVaultMeta || r.RecordType == RecordBatch {
			b.mu.Unlock()
			if r.RecordType == RecordBatch && old.RecordType == r.RecordType && bytes.Equal(old.Data, r.Data) {
				return nil
			}
			return ErrRecordConflict
		}
		if r.RecordType == RecordCheckpoint {
			if err := checkCheckpointUpdate(old, r); err != nil {
				b.mu.Unlock()
				return err
			}
		}
	}
	r.Data = bytes.Clone(r.Data)
	r.Asset = bytes.Clone(r.Asset)
	b.records[r.RecordName] = r
	b.changed(r.RecordName)
	b.mu.Unlock()
	b.notify()
	return nil
}

func (b *MemoryCloudKitBackend) DeleteRecord(ctx context.Context, name string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	b.mu.Lock()
	if _, ok := b.records[name]; !ok {
		b.mu.Unlock()
		return ErrRecordNotFound
	}
	delete(b.records, name)
	b.changed(name)
	b.mu.Unlock()
	b.notify()
	return nil
}

func (b *MemoryCloudKitBackend) FetchChanges(ctx context.Context, token string, limit int) (CKChanges, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return CKChanges{}, err
	}
	start := 0
	if token != "" {
		n, err := strconv.Atoi(token)
		if err != nil || n < b.epoch || n-b.epoch > len(b.changes) {
			return CKChanges{}, ErrTokenExpired
		}
		start = n - b.epoch
	}
	if limit <= 0 {
		limit = 100
	}
	end := start + min(limit, len(b.changes)-start)
	page := CKChanges{Token: strconv.Itoa(b.epoch + end), More: end < len(b.changes)}
	for i := start; i < end; i++ {
		name := b.changes[i]
		if r, ok := b.records[name]; ok && b.latest[name] == i+1 {
			page.Records = append(page.Records, inlineRecord(r))
		}
	}
	return page, nil
}

func (b *MemoryCloudKitBackend) Subscribe(ctx context.Context, fn func()) (func(), error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	b.mu.Lock()
	b.next++
	id := b.next
	b.listeners[id] = fn
	b.mu.Unlock()
	remove := func() { b.mu.Lock(); delete(b.listeners, id); b.mu.Unlock() }
	stop := context.AfterFunc(ctx, remove)
	return func() { stop(); remove() }, nil
}

func (b *MemoryCloudKitBackend) ResetZone(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	b.mu.Lock()
	b.epoch += len(b.changes) + 1
	b.changes = nil
	clear(b.records)
	clear(b.latest)
	b.mu.Unlock()
	b.notify()
	return nil
}
