package library

import (
	"bytes"
	"context"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
)

func TestArtworkLazyIndexMemoryOwnershipAndClear(t *testing.T) {
	var picture bytes.Buffer
	if err := png.Encode(&picture, image.NewRGBA(image.Rect(0, 0, 8, 8))); err != nil {
		t.Fatal(err)
	}
	var loads atomic.Int32
	opts := ArtworkOptions{Directory: t.TempDir(), QuotaBytes: 2 * int64(picture.Len()),
		FrameLoader: func(context.Context, string, string) ([]byte, error) {
			loads.Add(1)
			return picture.Bytes(), nil
		},
	}
	ctx := t.Context()
	open := func() *ArtworkCache {
		t.Helper()
		c, err := OpenArtworkCache(opts)
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	c := open()
	get := func(name string) []byte {
		t.Helper()
		got, err := c.Get(ctx, "frame:source/"+name, ArtworkOriginal)
		if err != nil || !bytes.Equal(got, picture.Bytes()) {
			t.Fatalf("%s: %v, %v", name, got, err)
		}
		return got
	}
	get("one")[0] = 0
	get("two")
	get("one")[1] = 0
	get("one")
	if loads.Load() != 2 || c.totalBytes != opts.QuotaBytes || c.memory.Len() != 2 {
		t.Fatalf("loads %d, bytes %d, memory %d", loads.Load(), c.totalBytes, c.memory.Len())
	}
	c = open()
	if c.indexed || c.disk.Len() != 0 {
		t.Fatal("eager disk index")
	}
	get("one")
	if c.indexed {
		t.Fatal("disk hit enumerated the cache")
	}
	get("three")
	get("one")
	if loads.Load() != 3 || !c.indexed || c.totalBytes != opts.QuotaBytes || c.disk.Len() != 2 {
		t.Fatalf("unexpected disk index after lazy eviction: loads %d, bytes %d, entries %d", loads.Load(), c.totalBytes, c.disk.Len())
	}
	// The oldest entry must be absent from memory as well as disk.
	get("two")
	if loads.Load() != 4 {
		t.Fatal("evicted object was still cached")
	}
	if err := c.Clear(); err != nil {
		t.Fatal(err)
	}
	if c.memoryBytes != 0 || c.totalBytes != 0 || len(c.entries) != 0 || c.memory.Len() != 0 || c.disk.Len() != 0 {
		t.Fatal("clear retained cached data")
	}
	get("one")
	if loads.Load() != 5 {
		t.Fatal("clear did not evict memory")
	}
}

func TestArtworkMemoryBudget(t *testing.T) {
	c := &ArtworkCache{entries: make(map[string]*artworkEntry)}
	data := make([]byte, artworkMemoryLimit/2)
	a := c.remember("a", data)
	b := c.remember("b", data)
	c.remember("a", data)
	c.remember("c", data)
	if a.memory == nil || b.memory != nil || b.data != nil || c.memoryBytes != artworkMemoryLimit || c.disk.Len() != 3 {
		t.Fatalf("memory entries %d, bytes %d, disk entries %d", c.memory.Len(), c.memoryBytes, c.disk.Len())
	}
}

func TestArtworkClearDuringLoad(t *testing.T) {
	var picture bytes.Buffer
	if err := png.Encode(&picture, image.NewRGBA(image.Rect(0, 0, 8, 8))); err != nil {
		t.Fatal(err)
	}
	started, resume := make(chan struct{}), make(chan struct{})
	c, err := OpenArtworkCache(ArtworkOptions{Directory: t.TempDir(), FrameLoader: func(context.Context, string, string) ([]byte, error) {
		close(started)
		<-resume
		return picture.Bytes(), nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		_, err := c.Get(t.Context(), "frame:source/one", ArtworkOriginal)
		done <- err
	}()
	<-started
	err = c.Clear()
	close(resume)
	if err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	list, err := os.ReadDir(filepath.Join(c.Directory(), string(ArtworkOriginal)))
	if err != nil || len(list) != 0 || len(c.entries) != 0 {
		t.Fatalf("stale load repopulated cache: %v, %v", list, err)
	}
}
