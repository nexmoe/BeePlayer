package ffmpeg

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/nexmoe/BeePlayer/internal/model"
)

func TestCache(t *testing.T) {
	t.Run("user revisits a video across sessions and cache pressure evicts the least recent entry", func(t *testing.T) {
		// Given two widths and a cache that can hold two entries.
		dir := t.TempDir()
		c, err := NewThumbnailCache(dir, 1)
		if err != nil {
			t.Fatal(err)
		}
		a, b, d := CacheKey{"video-a", 384}, CacheKey{"video-a", 385}, CacheKey{"video-b", 384}
		thumb := func(key CacheKey) []model.Thumbnail {
			return []model.Thumbnail{{RealTime: 0.125, Width: key.Width, Height: 256, RGBA: bytes.Repeat([]byte{6, 7, 8, 255}, key.Width*256)}}
		}
		for _, k := range []CacheKey{a, b} {
			if err := c.Store(k, thumb(k)); err != nil {
				t.Fatal(err)
			}
		}
		// When a new session reads the older width and then generates previews for another video.
		c, err = NewThumbnailCache(dir, 1)
		if err != nil {
			t.Fatal(err)
		}
		got, ok, err := c.Lookup(a)
		if err != nil || !ok || !reflect.DeepEqual(got, thumb(a)) {
			t.Fatalf("reopened cache hit=%v err=%v", ok, err)
		}
		got[0].RGBA[0] = 99
		if err := c.Store(d, thumb(d)); err != nil {
			t.Fatal(err)
		}
		// Then the recently viewed width survives, its pixels are intact, and disk usage stays in budget.
		if _, ok, err := c.Lookup(b); err != nil || ok {
			t.Fatalf("old width hit=%v err=%v", ok, err)
		}
		if got, ok, err := c.Lookup(a); err != nil || !ok || !reflect.DeepEqual(got, thumb(a)) {
			t.Fatalf("recent width hit=%v err=%v", ok, err)
		}
		m := c.Manager()
		if size, err := m.SizeBytes(); err != nil || size < 2*384*256*4 || size > 1<<20 {
			t.Fatalf("cache size %d: %v", size, err)
		}
		if err := m.Clear(); err != nil {
			t.Fatal(err)
		}
		if size, err := c.SizeBytes(); err != nil || size != 0 {
			t.Fatalf("cache cleared size=%d err=%v", size, err)
		}
		if _, ok, err := c.Lookup(a); err != nil || ok {
			t.Fatalf("memory retained a cleared entry: hit=%v err=%v", ok, err)
		}
	})
	t.Run("user replaces a video and stale cache keys are invalidated", func(t *testing.T) {
		// Given a file at a stable path.
		path := filepath.Join(t.TempDir(), "clip.mp4")
		if err := os.WriteFile(path, []byte("first"), 0600); err != nil {
			t.Fatal(err)
		}
		a, err := NewCacheKey(path, 32)
		if err != nil {
			t.Fatal(err)
		}
		// When the file is replaced with a newer version.
		if err := os.WriteFile(path, []byte("other"), 0600); err != nil {
			t.Fatal(err)
		}
		now := time.Now().Add(time.Hour)
		if err := os.Chtimes(path, now, now); err != nil {
			t.Fatal(err)
		}
		b, err := NewCacheKey(path, 32)
		// Then the old key cannot select the new file's thumbnails.
		if err != nil || a == b || b.Width != 32 {
			t.Fatalf("keys %v %v: %v", a, b, err)
		}
		if _, err := NewCacheKey(path+"-missing", 32); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("missing file: %v", err)
		}
	})
}

func TestCacheRecovery(t *testing.T) {
	t.Run("user regenerates thumbnails after a disk entry is truncated", func(t *testing.T) {
		// Given one persisted thumbnail that was damaged on disk.
		dir := t.TempDir()
		m, err := NewCacheManager(dir, 1)
		if err != nil {
			t.Fatal(err)
		}
		c := m.Cache()
		key := CacheKey{"recover-video", 2}
		thumbs := []model.Thumbnail{{RealTime: 1.5, Width: 2, Height: 1, RGBA: []byte{0, 0, 0, 255, 16, 32, 64, 255}}}
		if err := c.Store(key, thumbs); err != nil {
			t.Fatal(err)
		}
		files, err := os.ReadDir(dir)
		if err != nil || len(files) != 1 {
			t.Fatalf("cache contains %d files: %v", len(files), err)
		}
		if err := os.Truncate(filepath.Join(dir, files[0].Name()), 13); err != nil {
			t.Fatal(err)
		}
		// When the user opens the video before and after regeneration.
		if _, hit, err := c.Lookup(key); hit || err != nil {
			t.Fatalf("damaged cache hit=%v err=%v", hit, err)
		}
		if err := c.Store(key, thumbs); err != nil {
			t.Fatal(err)
		}
		// Then a bad entry never reaches the player and regeneration restores it.
		if got, hit, err := c.Lookup(key); !hit || err != nil || !reflect.DeepEqual(got, thumbs) {
			t.Fatalf("repaired cache hit=%v err=%v", hit, err)
		}
	})
}

func TestCacheLimits(t *testing.T) {
	t.Run("user disables the cache without blocking thumbnail generation", func(t *testing.T) {
		// Given a disabled thumbnail cache.
		c, err := NewThumbnailCache(t.TempDir(), 0)
		if err != nil {
			t.Fatal(err)
		}
		key := CacheKey{"clip", 1}
		// When BeePlayer attempts to store valid and invalid previews.
		if err := c.Store(key, []model.Thumbnail{{Width: 1, Height: 1, RGBA: []byte{0, 0, 0, 255}}}); err != nil {
			t.Fatal(err)
		}
		if err := c.Store(key, []model.Thumbnail{{Width: 1, Height: 1}}); err == nil {
			t.Fatal("invalid pixels accepted")
		}
		// Then the valid previews are usable by the caller without creating disk entries.
		if size, err := c.SizeBytes(); err != nil || size != 0 {
			t.Fatalf("disabled cache size=%d err=%v", size, err)
		}
		if _, ok, err := c.Lookup(key); ok || err != nil {
			t.Fatalf("disabled cache hit=%v err=%v", ok, err)
		}
	})
}
