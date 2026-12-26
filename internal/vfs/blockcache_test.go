package vfs

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
)

func TestBlockCacheDeduplicatesAndEvictsLRU(t *testing.T) {
	cache := newBlockCache(8)
	ctx := t.Context()
	entered, release := make(chan struct{}), make(chan struct{})
	var calls atomic.Int32
	key := blockKey{"stream", 0}
	load := func() ([]byte, error) {
		if calls.Add(1) == 1 {
			close(entered)
		}
		<-release
		return []byte("AAAA"), nil
	}
	var wg sync.WaitGroup
	for i := 0; i < 10; i++ {
		wg.Go(func() {
			data, err := cache.get(ctx, ctx, key, load)
			if err != nil || string(data) != "AAAA" {
				t.Errorf("read %q %v", data, err)
			}
		})
	}
	<-entered
	wait, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := cache.get(wait, ctx, key, load); err != context.Canceled {
		t.Fatalf("canceled waiter: %v", err)
	}
	close(release)
	wg.Wait()
	read := func(number int64, s string) {
		t.Helper()
		_, err := cache.get(ctx, ctx, blockKey{"stream", number}, func() ([]byte, error) { return []byte(s), nil })
		if err != nil {
			t.Fatal(err)
		}
	}
	read(1, "BBBB")
	if _, err := cache.get(ctx, ctx, key, load); err != nil {
		t.Fatal(err)
	}
	read(2, "CCCC")
	cache.mu.Lock()
	if cache.used != 8 || cache.blocks[key] == nil || cache.blocks[blockKey{"stream", 1}] != nil {
		t.Error("LRU did not evict the least recently read block")
	}
	cache.mu.Unlock()
	if calls.Load() != 1 {
		t.Fatalf("shared reads resulted in %d fills", calls.Load())
	}
	cache.forget("stream")
	if cache.used != 0 {
		t.Fatalf("bytes retained: %d", cache.used)
	}
}

func TestBlockCacheReadAheadAndAdaptiveBlockSizes(t *testing.T) {
	for kind, bounds := range map[SourceKind][2]int64{SourceSMB: {256 << 10, 512 << 10}, SourceNFS: {256 << 10, 512 << 10}, SourceS3: {1 << 20, 2 << 20}, SourceWebDAV: {1 << 20, 2 << 20}} {
		if n := blockSize(kind); n < bounds[0] || n > bounds[1] {
			t.Errorf("%s uses %d-byte blocks", kind, n)
		}
	}
	cache := newBlockCache(4)
	ctx := t.Context()
	key := blockKey{"ahead", 1}
	pending, _ := cache.start(ctx, key, func() ([]byte, error) { return []byte("pref"), nil }, true)
	if pending == nil {
		t.Fatal("read ahead did not start")
	}
	<-pending.done
	got, err := cache.get(ctx, ctx, key, func() ([]byte, error) { t.Error("prefetch did not populate the cache"); return nil, nil })
	if err != nil || string(got) != "pref" {
		t.Fatalf("%q %v", got, err)
	}
}
