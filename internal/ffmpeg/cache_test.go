package ffmpeg

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/nexmoe/BeePlayer/internal/config"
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
			// High-entropy opaque pixels keep each compressed entry between
			// one third and one half of the budget, exercising real eviction.
			const height = 320
			pixels := make([]byte, key.Width*height*4)
			random := rand.NewChaCha8([32]byte{})
			_, _ = random.Read(pixels)
			for i := 3; i < len(pixels); i += 4 {
				pixels[i] = 255
			}
			return []model.Thumbnail{{RealTime: 0.125, Width: key.Width, Height: height, RGBA: pixels}}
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
		if size, err := m.SizeBytes(); err != nil || size <= 2*(1<<20)/3 || size > 1<<20 {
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
		thumbs := []model.Thumbnail{{RealTime: 1.5, Width: 2, Height: 1, RGBA: []byte{0, 0, 0, 255, 16, 32, 64, 127}}}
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

func TestRetinaCache(t *testing.T) {
	t.Run("user revisits a full Retina timeline within the compressed cache budget", func(t *testing.T) {
		// Given a video with 100 keyframes and a cache far smaller than the decoded timeline.
		ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
		defer cancel()
		dir := t.TempDir()
		clip := filepath.Join(dir, "clip.mp4")
		makeMedia(t, ctx, "-f", "lavfi", "-i", "testsrc2=s=640x360:r=8:d=12.5", "-c:v", "mpeg4", "-g", "1", clip)
		cacheDir := filepath.Join(dir, "cache")
		cache, err := NewThumbnailCache(cacheDir, 16)
		if err != nil {
			t.Fatal(err)
		}
		key, err := NewCacheKey(clip, 640)
		if err != nil {
			t.Fatal(err)
		}
		var first model.Thumbnail
		batch, err := NewController().StreamThumbnails(ctx, clip, 640, 100, func(thumbs []model.Thumbnail, _ float64) {
			if first.RGBA == nil && len(thumbs) > 0 {
				first = thumbs[0]
			}
		})
		if err != nil {
			t.Fatal(err)
		}
		if err := cache.StoreBatch(key, batch); err != nil {
			t.Fatal(err)
		}
		// When the user reopens the video in this session and in a new session.
		reopened, err := NewThumbnailCache(cacheDir, 16)
		if err != nil {
			t.Fatal(err)
		}
		for _, c := range []*ThumbnailCache{cache, reopened} {
			got, hit, err := c.Lookup(key)
			// Then both reads return all 100 full-size previews with no re-encoding.
			if err != nil || !hit || len(got) != 100 {
				t.Fatalf("HD cache hit=%t previews=%d err=%v", hit, len(got), err)
			}
			for i, thumb := range got {
				if thumb.Width != 640 || thumb.Height != 360 || len(thumb.RGBA) != 640*360*4 || thumb.RealTime != float64(i)/8 {
					t.Fatalf("invalid cached preview %d: %dx%d at %f", i, thumb.Width, thumb.Height, thumb.RealTime)
				}
			}
			if !bytes.Equal(got[0].RGBA, first.RGBA) {
				t.Fatal("cache changed the original preview pixels")
			}
			got[0].RGBA[0] ^= 255
		}
		size, err := cache.SizeBytes()
		if err != nil || size <= 0 || size >= int64(100*640*360*4)/8 {
			t.Fatalf("compressed size=%d err=%v", size, err)
		}
		// Inspect the in-memory budget as well as disk size to catch RGBA retention.
		if bytes := cache.memorySize; bytes != size || len(cache.memory) != 1 {
			t.Fatalf("memory tier=%d bytes across %d entries, disk=%d bytes", bytes, len(cache.memory), size)
		}
		t.Logf("100 Retina JPEG previews occupy %d bytes", size)
	})

	t.Run("user upgrades with a matching-width cache entry from the old pipeline", func(t *testing.T) {
		// Given the v1 on-disk format for a video with the same requested width.
		dir := t.TempDir()
		key := CacheKey{"existing-video", 640}
		oldName := fmt.Sprintf("%x.beethumb", sha256.Sum256([]byte("640:existing-video")))
		pixels := make([]byte, 640*360*4)
		legacy := []byte("BEETHMB\x01")
		legacy = binary.LittleEndian.AppendUint32(legacy, 1)
		legacy = binary.LittleEndian.AppendUint32(legacy, 640)
		legacy = binary.LittleEndian.AppendUint32(legacy, 360)
		legacy = binary.LittleEndian.AppendUint64(legacy, 0)
		legacy = append(legacy, pixels...)
		if err := os.WriteFile(filepath.Join(dir, oldName), legacy, 0600); err != nil {
			t.Fatal(err)
		}
		cache, err := NewThumbnailCache(dir, 16)
		if err != nil {
			t.Fatal(err)
		}
		// When the upgraded player requests a preview.
		_, hit, err := cache.Lookup(key)
		// Then it sees a cache miss and can extract an HD replacement.
		if err != nil || hit {
			t.Fatalf("legacy cache hit=%t err=%v", hit, err)
		}
	})
}

func TestLookupFrame(t *testing.T) {
	dir := t.TempDir()
	cache, err := NewThumbnailCache(dir, 4)
	if err != nil {
		t.Fatal(err)
	}
	key := CacheKey{"timeline-video", 4}
	thumbs := make([]model.Thumbnail, 10)
	for i := range thumbs {
		pix := make([]byte, 4*2*4)
		for p := 0; p < len(pix); p += 4 {
			pix[p] = byte(i * 20)
			pix[p+3] = 255
		}
		thumbs[i] = model.Thumbnail{RealTime: float64(i * 10), Width: 4, Height: 2, RGBA: pix}
	}
	if err := cache.Store(key, thumbs); err != nil {
		t.Fatal(err)
	}

	cache.ClearMemoryCache()

	// Target timestamp chooses nearest cached frame.
	got, hit, err := cache.LookupFrame(context.Background(), key, 62)
	if err != nil || !hit || got.RealTime != 60 || got.RGBA[0] != 120 {
		t.Fatalf("LookupFrame(62) = (%+v, hit=%v, err=%v), want t=60 r=120", got, hit, err)
	}

	if cache.memorySize != 0 {
		t.Fatalf("a single disk lookup loaded %d bytes into the timeline cache", cache.memorySize)
	}

	// Zero target picks representative frame (~20% into timeline).
	got, hit, err = cache.LookupFrame(context.Background(), key, 0)
	if err != nil || !hit || got.RealTime != 20 || got.RGBA[0] != 40 {
		t.Fatalf("LookupFrame(0) = (%+v, hit=%v, err=%v), want t=20 r=40", got, hit, err)
	}
}

func TestConfiguredThumbnailCacheFollowsTemporaryStorage(t *testing.T) {
	cfg, err := config.OpenStore("")
	if err != nil {
		t.Fatal(err)
	}
	first, second := t.TempDir(), t.TempDir()
	setFolder := func(dir string) {
		t.Helper()
		if err := cfg.Set(config.KeyTempStorageFolder, dir); err != nil {
			t.Fatal(err)
		}
	}
	setFolder(first)
	if err := cfg.Set(config.KeyMaxThumbnailPreviewCacheSize, 0); err != nil {
		t.Fatal(err)
	}
	c, err := NewConfiguredThumbnailCache(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if got := c.limit; got != 500<<20 {
		t.Fatalf("configured cache limit = %d bytes, want 500 MiB", got)
	}
	if err := c.SetLimitMB(1); err != nil {
		t.Fatal(err)
	}
	if got := c.limit; got != 500<<20 {
		t.Fatalf("configured cache limit after setter = %d bytes, want 500 MiB", got)
	}
	manager := c.Manager()
	key := CacheKey{"clip", 1}
	preview := []model.Thumbnail{{Width: 1, Height: 1, RGBA: []byte{1, 2, 3, 255}}}
	if err := c.Store(key, preview); err != nil {
		t.Fatal(err)
	}
	setFolder(second)
	if _, ok, err := c.Lookup(key); ok || err != nil {
		t.Fatalf("preview carried over to the new folder: hit=%v err=%v", ok, err)
	}
	if size, err := manager.SizeBytes(); size != 0 || err != nil {
		t.Fatalf("new cache size = %d, %v", size, err)
	}
	if err := c.Store(key, preview); err != nil {
		t.Fatal(err)
	}
	name, _ := key.name()
	for _, dir := range []string{first, second} {
		if _, err := os.Stat(filepath.Join(dir, "thumbnails", name)); err != nil {
			t.Fatal(err)
		}
	}
	if err := manager.Clear(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(second, "thumbnails", name)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("selected entry survived Clear: %v", err)
	}
	setFolder(first)
	if _, ok, err := c.Lookup(key); !ok || err != nil {
		t.Fatalf("old folder did not retain its preview: hit=%v err=%v", ok, err)
	}
}

func TestThumbnailMemoryPressure(t *testing.T) {
	t.Run("user keeps disk previews after memory pressure", func(t *testing.T) {
		// Given a cached preview.
		c, err := NewThumbnailCache(t.TempDir(), 2)
		if err != nil {
			t.Fatal(err)
		}
		key := CacheKey{"movie", 16}
		if err := c.Store(key, []model.Thumbnail{{Width: 16, Height: 8, RGBA: make([]byte, 16*8*4)}}); err != nil {
			t.Fatal(err)
		}
		// When the app releases memory, then disk-backed data still decodes.
		c.ClearMemoryCache()
		if c.memorySize != 0 {
			t.Fatal("retained previews")
		}
		if v, ok, e := c.Lookup(key); !ok || e != nil || len(v) != 1 || v[0].Height != 8 {
			t.Fatalf("disk lookup %v %v", ok, e)
		}
	})
}
