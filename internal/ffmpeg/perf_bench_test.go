package ffmpeg

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/nexmoe/BeePlayer/internal/model"
)

func benchmarkTimeline(b *testing.B) (*ThumbnailCache, CacheKey, []model.Thumbnail) {
	b.Helper()
	c, err := NewThumbnailCache(b.TempDir(), 32)
	if err != nil {
		b.Fatal(err)
	}
	const w, h = 320, 180
	frames := make([]model.Thumbnail, 24)
	for i := range frames {
		pixels := make([]byte, w*h*4)
		for p := 0; p < len(pixels); p += 4 {
			x, y := p/4%w, p/4/w
			pixels[p], pixels[p+1], pixels[p+2], pixels[p+3] = byte(x+i), byte(y+i), byte(x*y/32), 255
		}
		frames[i] = model.Thumbnail{Width: w, Height: h, RealTime: float64(i), RGBA: pixels}
	}
	return c, CacheKey{"benchmark", w}, frames
}

func BenchmarkThumbnailCacheLookupParallel(b *testing.B) {
	c, key, frames := benchmarkTimeline(b)
	if err := c.Store(key, frames); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	for b.Loop() {
		got, hit, err := c.LookupContext(b.Context(), key)
		if err != nil || !hit || len(got) != len(frames) {
			b.Fatalf("timeline hit=%v count=%d err=%v", hit, len(got), err)
		}
	}
}

func BenchmarkThumbnailCacheStore(b *testing.B) {
	c, key, frames := benchmarkTimeline(b)
	b.ReportAllocs()
	for b.Loop() {
		if err := c.Store(key, frames); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkDecodePixelsRGBA(b *testing.B) {
	img := image.NewRGBA(image.Rect(0, 0, 640, 360))
	for i := 3; i < len(img.Pix); i += 4 {
		img.Pix[i] = 255
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	for b.Loop() {
		if _, _, _, err := decodePixels(b.Context(), bytes.NewReader(buf.Bytes()), 640); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkThumbnailColorOptionsCached(b *testing.B) {
	bin, err := findExecutable("ffmpeg")
	if err != nil {
		b.Skip(err)
	}
	c, video := NewController(), &stream{ColorTransfer: "smpte2084"}
	// Some FFmpeg distributions lack both supported HDR conversion paths.
	graph, _, probeErr := c.thumbnailColorOptions(b.Context(), bin, video)
	if probeErr != nil && !strings.Contains(probeErr.Error(), "HDR thumbnail conversion requires") {
		b.Fatal(probeErr)
	}
	b.ReportAllocs()
	for b.Loop() {
		got, _, err := c.thumbnailColorOptions(b.Context(), bin, video)
		if got != graph || (probeErr == nil) != (err == nil) {
			b.Fatalf("inconsistent conversion %q: %v", got, err)
		}
	}
}

func TestThumbnailToolChanges(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX executable fixture")
	}
	t.Run("user switches tools and upgrades the HDR converter in place", func(t *testing.T) {
		// Given two installed tools with different filter lists.
		a, b := t.TempDir(), t.TempDir()
		const name = "bee-test-video-converter"
		install := func(dir, filters string) string {
			path := filepath.Join(dir, name)
			if err := os.WriteFile(path, []byte("#!/bin/sh\nprintf '%s\\n' '"+filters+"'\n"), 0700); err != nil {
				t.Fatal(err)
			}
			return path
		}
		c := NewController()
		video := &stream{ColorTransfer: "smpte2084"}
		first := install(a, "... zscale\n... tonemap")
		second := install(b, "... libplacebo")
		// When PATH changes and the second executable is later replaced.
		check := func(dir, path, want string) {
			t.Helper()
			t.Setenv("PATH", dir)
			bin, err := findExecutable(name)
			if err != nil || bin != path {
				t.Fatalf("resolved %q: %v", bin, err)
			}
			graph, _, err := c.thumbnailColorOptions(t.Context(), bin, video)
			if err != nil || !strings.Contains(graph, want) {
				t.Fatalf("graph=%q, want %s: %v", graph, want, err)
			}
		}
		check(a, first, "zscale")
		check(b, second, "libplacebo")
		install(b, "... zscale\n... tonemap")
		// Then the current tool determines the conversion, and cancellation still wins on hits.
		check(b, second, "zscale")
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		if _, _, err := c.thumbnailColorOptions(ctx, second, video); !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
	})
}

func TestTimelineRecovery(t *testing.T) {
	t.Run("user cancels a timeline, reopens it and recovers from damaged compressed data", func(t *testing.T) {
		// Given distinct previews in a timeline longer than the worker count.
		c, err := NewThumbnailCache(t.TempDir(), 1)
		if err != nil {
			t.Fatal(err)
		}
		key := CacheKey{"order", 1}
		frames := make([]model.Thumbnail, 64)
		for i := range frames {
			frames[i] = model.Thumbnail{Width: 1, Height: 1, RealTime: float64(i), RGBA: []byte{byte(i), 0, 0, 255}}
		}
		if err := c.Store(key, frames); err != nil {
			t.Fatal(err)
		}
		// When a cancelled request is followed by a fresh one.
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		if _, hit, err := c.LookupContext(ctx, key); hit || !errors.Is(err, context.Canceled) {
			t.Fatalf("cancel hit=%t err=%v", hit, err)
		}
		got, hit, err := c.Lookup(key)
		if !hit || err != nil || len(got) != len(frames) {
			t.Fatalf("hit=%t count=%d err=%v", hit, len(got), err)
		}
		// Then pixels remain in order, and a corrupt replacement is discarded.
		for i, f := range got {
			if f.RealTime != float64(i) || !bytes.Equal(f.RGBA, frames[i].RGBA) {
				t.Fatalf("frame %d = %+v", i, f)
			}
		}
		bad := ThumbnailBatch{width: 1, frames: []thumbnailFrame{{width: 1, height: 1, data: []byte("invalid zlib")}}}
		if err := c.StoreBatch(key, bad); err != nil {
			t.Fatal(err)
		}
		if _, hit, err := c.Lookup(key); hit || err != nil {
			t.Fatalf("corrupt hit=%v err=%v", hit, err)
		}
		if size, err := c.SizeBytes(); size != 0 || err != nil {
			t.Fatalf("corrupt bytes=%d err=%v", size, err)
		}
	})
}
