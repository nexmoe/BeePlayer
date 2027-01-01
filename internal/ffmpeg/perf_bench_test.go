package ffmpeg

import (
	"bytes"
	"compress/zlib"
	"context"
	"encoding/base64"
	"errors"
	"image"
	"image/jpeg"
	"image/png"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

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
		stamp := time.Unix(1_700_000_000, 0)
		if err := os.Chtimes(second, stamp, stamp); err != nil {
			t.Fatal(err)
		}
		check(b, second, "libplacebo")
		install(b, "... zscale\n... tonemap")
		if err := os.Chtimes(second, stamp, stamp); err != nil {
			t.Fatal(err)
		}
		check(b, second, "zscale") // Only the size changed.
		install(b, "... libplacebo        ")
		stamp = stamp.Add(time.Hour)
		if err := os.Chtimes(second, stamp, stamp); err != nil {
			t.Fatal(err)
		}
		// Then the current tool determines the conversion, and cancellation still wins on hits.
		check(b, second, "libplacebo") // Only the mtime changed.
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

func TestConcurrentCacheRevisions(t *testing.T) {
	t.Run("user replaces a timeline while several previews are being read", func(t *testing.T) {
		// Given two complete, distinguishable revisions of the same timeline.
		c, err := NewThumbnailCache(t.TempDir(), 2)
		if err != nil {
			t.Fatal(err)
		}
		key := CacheKey{"shared", 32}
		frames := func(value byte) []model.Thumbnail {
			out := make([]model.Thumbnail, 12)
			for i := range out {
				out[i] = model.Thumbnail{RealTime: float64(i), Width: 32, Height: 16, RGBA: bytes.Repeat([]byte{value}, 32*16*4)}
			}
			return out
		}
		a, b := frames(1), frames(2)
		if err := c.Store(key, a); err != nil {
			t.Fatal(err)
		}
		// When reads and replacements overlap.
		var wg sync.WaitGroup
		for range 3 {
			wg.Go(func() {
				for range 8 {
					got, hit, err := c.Lookup(key)
					if !hit || err != nil || len(got) != len(a) {
						t.Errorf("hit=%v count=%d err=%v", hit, len(got), err)
						return
					}
					// Then a single lookup never mixes two revisions.
					for i, f := range got {
						if f.RealTime != float64(i) || !bytes.Equal(f.RGBA, got[0].RGBA) {
							t.Errorf("inconsistent frame %d", i)
							return
						}
					}
				}
			})
		}
		for range 4 {
			for _, revision := range [][]model.Thumbnail{a, b} {
				if err := c.Store(key, revision); err != nil {
					t.Error(err)
				}
			}
		}
		wg.Wait()
		if f, hit, err := c.LookupFrame(t.Context(), key, 1); !hit || err != nil || !bytes.Equal(f.RGBA, b[1].RGBA) {
			t.Fatalf("stale replacement hit=%v err=%v", hit, err)
		}
	})
	t.Run("user frees disk space externally and lowers the cache limit", func(t *testing.T) {
		// Given two persisted previews and an external cache manager.
		dir := t.TempDir()
		c, err := NewThumbnailCache(dir, 2)
		if err != nil {
			t.Fatal(err)
		}
		a, b := CacheKey{"a", 1}, CacheKey{"b", 1}
		preview := []model.Thumbnail{{Width: 1, Height: 1, RGBA: []byte{1, 2, 3, 255}}}
		for _, key := range []CacheKey{a, b} {
			if err := c.Store(key, preview); err != nil {
				t.Fatal(err)
			}
		}
		// When one file disappears and the other grows in place.
		nameA, _ := a.name()
		nameB, _ := b.name()
		if err := os.Remove(filepath.Join(dir, nameA)); err != nil {
			t.Fatal(err)
		}
		if err := os.Truncate(filepath.Join(dir, nameB), 1500000); err != nil {
			t.Fatal(err)
		}
		// Then persisted size and quota enforcement follow disk reality.
		if size, err := c.SizeBytes(); size != 1500000 || err != nil {
			t.Fatalf("size=%d err=%v", size, err)
		}
		if err := c.SetLimitMB(1); err != nil {
			t.Fatal(err)
		}
		if size, err := c.SizeBytes(); size != 0 || err != nil {
			t.Fatalf("size=%d err=%v", size, err)
		}
		if _, hit, err := c.Lookup(a); hit || err != nil {
			t.Fatalf("removed file hit=%t err=%v", hit, err)
		}
	})
}

// Zlib-compressed FFmpeg fixture for offline runs.
const benchMP4 = "eJzMU1twE1UY/s7Zza1NLWkDpJ0gaRtsy2CmSWMpjI5p8VIdXkDBy+iM2+yGRrIkzW6XllGHS1XsG4q35gVQtPhWrVp9CloUdEYHRIH6IPWC1SfqHR9c52w32ZDqjDo64znnz/n+S77zf7tnAQQS6lAmqaRlgILtSSUdEbR4WM5EwwCciawkAeQzWRRUAO9Le4fXekZAfXN5xC50wtl6YuE4c+/A/3+dB+DoGg2s3DmYn4exUBHeZ8GdFjxgwbwFzxdhDhYMWNDizVm8OYs3Z/HmLN6cxTtq8Y4GQv9+vzZdTqc1AClZ6xNx2eBmAW4WBCDFGMqchX6sAP54UICOq1lhK4B71K3GmdxCNm62GCnL/JnPziXsZ4J5CEqiqgDwSylFNUtIkdfgoq2ymBTYpyCL5dojhm2aYhhX94mpbCGjJUWpgNncnBSldI+wTUxJrIaclpPbEgC8mtwnlrUZFOdzfjErJcwYa8U9kE0F5mvJfkXtTQGYVFSl0BSrGWPfZol/2SQxTKAHMIwt4l0vaPGO9lA4FG6LBFLJ3sFIR9RMGsun6wBCghZfR7rzbn0GS7d0593TNvtDD/AxgEMMcO85VjFGwPd9UH0cwKKMoGTM81lP3l41az7cKyYLvIqqKiV91hnvHPAqqlIaZ+ZXVCVeFqsz90FFVXaYOZjxDwFU/sfmVdR42jyT9dgG0OkBURUAekqW2G7MhtJLIYvJrJDJpAqXgt2uw8n5mxc8oqYZoV8UjD8zUqwXtETh7QB0KJ7WsgDtN2uqWI1+Vv8Uw3Da7Q67zelwOFwuZ4XbW+WurHTX1dRWe5fVL79yWb3fHwiGmgONq5r8/pbVravawtFodHnzmus6I9eG2qMR4nK53JVuX1WVL9Lgb4j87aHn4XHCBx9HGkE9hPMQfYocAoiNGKMgmVCOt9kdTldF5SJQwnGU52w2ngfIg4Ry4D22moZwl712g+Bo7PdGdu076GzqHj+6eOPJi8H23uxuV8WSpb66+hVXNbe0roxe07G6c83adTfceNPNPbfcetvtmzbfceddd8dFKbGlL3m/og5o2weHduwZfviRR/c+NvL4E/uffOrpZ54dPfTc84dfeHHsyEsvvzLx6muvT77x5ltvTx17593jJ9479dHpjz85c/bc9MznX3z51YWvZ7/5du6773/48aeff7n0KwFHCClVVKLHA0ooz3O8g+khdDsI5Ty8rSFsr+na4BD6axsju5ze7n0Hx4+6mto3Xlzcmz1ZsSQYnVkxxyQZiv6aoN3/SFFRUFGPPg03R0A9nAfX49JvIy0HaIlV6+d+HwA++QFZ"

// Zlib-compressed FFmpeg fixture for offline runs.
const benchMKV = "eJzM1F9IU28YwPHnfbffLw1DjDKJyFE35sWcJhJexLvjRknOicdZCFFz5RSzoqO2MOK828kttaYolH9AbSKGwwz7P2gHQpgIEQRJEbSI6iZK68K6yTjufSnXbRc9nJv3w8vhe57Btlpfh0JCO0XCMkXCF6oXvtIUwRtocjafOSU1OgU/1QsXKc4SZTcCbfTjGbbBZjWq7H3Um2mLdIqTyubSG3VimI4mTplVU41imH62RbrESWVj1WO3GPai9sRxmxhpFMNefcfHxNtAhL8/Ws9cVPG0teXlLtzypQvEJneVOVvrinYb8435poKD5jVHaaz7lQ1uZpuubIqHt9v75mcyLZcCJEhW36Z9D+mJKg3z34enWLV3gSJpNnBupY2OlY9IQxR23BnytZw8FqDQHqw+Yquw7ivMKxXteebqEh9FO9/6FFxbA/GeaS8iD+ntAYod04rjAUWOTxT4MjCA6/o4EtS0lTewxS2oaS//+//CeT0B0AEBSPPNrp9AoK9/kh7TFktoVOmvfvdCkoZdquyO9VtDfmt5id1irbT4136i9Nyldrp+Jbtjo79f7itztrr4ZcOJhlpPQVHh6p2AxVFpriq1l1v8vSZTsfbkG018ILvkbotwNqocyGkKfqAQIs8ogAwA88cDSnFGB+CsJRXI+z2Qsmvuz1k43PLvP/FQkEKO9gOtMw8YcmWPqkEFA2Jk4GFwlMMIA5lDjMEIh0UGKgOUxSDOgSRgEDjUMzBw6GbAO9B9BrwDxRnwDpzCgHdgEwPegQ8x4B1YTnQM8A48wYB34KcMeAf+lrQPnSFpH7r9SfvQnU7ah+5a0j50Kgtb7dD+Ta5GlR+pNZcjwRkK9zqWKVry4g2LNPXnAIeAwpc="

// The offline inputs are real one-second FFmpeg H.264 color clips, with
// the MP4 carrying an attached JPEG. They also seed malformed-header tests.
func offlineMovie(t testing.TB, ext string) []byte {
	t.Helper()
	encoded := benchMP4
	if ext == "mkv" {
		encoded = benchMKV
	}
	z, err := zlib.NewReader(base64.NewDecoder(base64.StdEncoding, strings.NewReader(encoded)))
	if err != nil {
		t.Fatal(err)
	}
	defer z.Close()
	data, err := io.ReadAll(z)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// Create the media once, before b.Loop starts timing. Each measurement then
// opens the file from scratch, including discovery-free CLI process startup.
func benchmarkMovie(b *testing.B, ext string, art bool) string {
	b.Helper()
	dir := b.TempDir()
	path := filepath.Join(dir, "library."+ext)
	bin, err := findExecutable("ffmpeg")
	if err != nil {
		data := offlineMovie(b, ext)
		if err = os.WriteFile(path, data, 0600); err != nil {
			b.Fatal(err)
		}
		return path
	}
	args := []string{"-v", "error", "-nostdin", "-f", "lavfi", "-i", "testsrc2=s=320x180:r=25:d=1"}
	if art {
		cover := filepath.Join(dir, "cover.jpg")
		var buf bytes.Buffer
		if err := jpeg.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 256, 256)), nil); err != nil {
			b.Fatal(err)
		}
		if err := os.WriteFile(cover, buf.Bytes(), 0600); err != nil {
			b.Fatal(err)
		}
		args = append(args, "-i", cover, "-map", "0:v", "-map", "1:v", "-c:v:1", "copy", "-disposition:v:1", "attached_pic")
	}
	args = append(args, "-c:v:0", "libx264", "-preset", "ultrafast", "-threads:v:0", "1", "-g", "5", path)
	if out, err := exec.CommandContext(b.Context(), bin, args...).CombinedOutput(); err != nil {
		b.Fatalf("encode %s: %v %s", ext, err, out)
	}
	return path
}

func benchmarkTools(b *testing.B, cli, decode bool) *Controller {
	b.Helper()
	c := NewController()
	if cli {
		var err error
		if c.FFprobe, err = findExecutable("ffprobe"); err != nil {
			b.Skip(err)
		}
		if decode {
			if c.FFmpeg, err = findExecutable("ffmpeg"); err != nil {
				b.Skip(err)
			}
		}
	}
	return c
}

func benchmarkProbe(b *testing.B, ext string, cli bool) {
	c := benchmarkTools(b, cli, false)
	path := benchmarkMovie(b, ext, false)
	if !cli {
		if _, _, err := probeNative(b.Context(), path, false); err != nil {
			b.Fatal(err)
		}
	}
	b.ReportAllocs()
	for b.Loop() {
		m, err := c.ProbeMediaMetadata(b.Context(), path)
		if err != nil || m.Width != 320 || m.Height != 180 || m.VideoCodec != "h264" || m.DurationSec != 1 {
			b.Fatalf("probe %+v: %v", m, err)
		}
	}
}
func BenchmarkProbeMP4_Native(b *testing.B)  { benchmarkProbe(b, "mp4", false) }
func BenchmarkProbeMP4_FFprobe(b *testing.B) { benchmarkProbe(b, "mp4", true) }
func BenchmarkProbeMKV_Native(b *testing.B)  { benchmarkProbe(b, "mkv", false) }
func BenchmarkProbeMKV_FFprobe(b *testing.B) { benchmarkProbe(b, "mkv", true) }

func benchmarkArtwork(b *testing.B, cli bool) {
	c := benchmarkTools(b, cli, true)
	path := benchmarkMovie(b, "mp4", true)
	if !cli {
		if _, data, err := probeNative(b.Context(), path, true); err != nil || artworkMIME(data) != "image/jpeg" {
			b.Fatalf("native cover: %v", err)
		}
	}
	b.ReportAllocs()
	for b.Loop() {
		data, mime, err := c.ReadArtwork(b.Context(), path)
		if err != nil || mime != "image/jpeg" || len(data) < 100 {
			b.Fatalf("cover %s: %v", mime, err)
		}
	}
}
func BenchmarkReadArtwork_Native(b *testing.B) { benchmarkArtwork(b, false) }
func BenchmarkReadArtwork_FFmpeg(b *testing.B) { benchmarkArtwork(b, true) }

func benchmarkPoster(b *testing.B, cli bool) {
	if !cli && runtime.GOOS != "darwin" {
		b.Skip("AVFoundation requires macOS")
	}
	c := benchmarkTools(b, cli, true)
	path := benchmarkMovie(b, "mp4", false)
	if !cli {
		if _, err := nativePoster(b.Context(), path, 160, 0, nil); err != nil {
			b.Fatal(err)
		}
	}
	b.ReportAllocs()
	for b.Loop() {
		thumb, batch, err := c.ExtractPoster(b.Context(), path, 160, 0)
		if err != nil || thumb.Width != 160 || thumb.Height != 90 || len(thumb.RGBA) != 160*90*4 || len(batch.frames) != 1 {
			b.Fatalf("poster %dx%d: %v", thumb.Width, thumb.Height, err)
		}
	}
}
func BenchmarkExtractPosterMP4_Native(b *testing.B) { benchmarkPoster(b, false) }
func BenchmarkExtractPosterMP4_FFmpeg(b *testing.B) { benchmarkPoster(b, true) }

// Both fixtures contain one independently decodable frame per requested
// preview. At 33 fps the 10-frame GOP is just over the 0.3s selection
// interval, avoiding floating point round-off at exact interval boundaries.
func BenchmarkStreamThumbnails20_MP4(b *testing.B) {
	benchmarkStreamThumbnails(b, "testsrc2=s=1920x1080:r=33:d=6", "10", 20)
}

func BenchmarkStreamThumbnails60_MP4(b *testing.B) {
	benchmarkStreamThumbnails(b, "testsrc2=s=1920x1080:r=30:d=30", "15", 60)
}

func benchmarkStreamThumbnails(b *testing.B, source, gop string, count int) {
	b.Helper()
	bin, err := findExecutable("ffmpeg")
	if err != nil {
		b.Skip(err)
	}
	path := filepath.Join(b.TempDir(), "timeline.mp4")
	cmd := exec.CommandContext(b.Context(), bin, "-v", "error", "-nostdin", "-f", "lavfi", "-i", source,
		"-c:v", "libx264", "-preset", "ultrafast", "-threads:v", "4", "-g", gop, "-sc_threshold", "0", path)
	if out, err := cmd.CombinedOutput(); err != nil {
		b.Fatalf("create 1080p timeline: %v %s", err, out)
	}
	// Keep the local header reader enabled for both paths. The CLI override
	// selects the encoder without adding a separate ffprobe process.
	c := &Controller{FFmpeg: bin}
	b.Run("FFmpeg", func(b *testing.B) {
		benchmarkPreviewDelivery(b, c, path, count)
	})
}

func benchmarkPreviewDelivery(b *testing.B, c *Controller, path string, count int) {
	b.Helper()
	b.ReportAllocs()
	for b.Loop() {
		seen, last, progress := 0, -1.0, 0.0
		batch, err := c.StreamThumbnails(b.Context(), path, TimelineThumbnailPixelWidth, count, func(ts []model.Thumbnail, p float64) {
			if p <= progress || p > 1 {
				b.Fatalf("progress %v after %v", p, progress)
			}
			progress = p
			for _, f := range ts {
				if f.RealTime <= last || f.Width != 640 || f.Height != 360 || len(f.RGBA) != 640*360*4 {
					b.Fatalf("preview %d at %g after %g, %dx%d", seen, f.RealTime, last, f.Width, f.Height)
				}
				last = f.RealTime
				seen++
			}
		})
		if err != nil || len(batch.frames) != count || seen != count || progress != 1 {
			b.Fatalf("cached %d, delivered %d/%d, progress %g: %v", len(batch.frames), seen, count, progress, err)
		}
	}
}

func TestStreamingPreviewOrder(t *testing.T) {
	t.Run("user cancels a preview and reopens a complete timeline in playback order", func(t *testing.T) {
		// Given a clip with more distinct timestamps than the decoder pool.
		path := filepath.Join(t.TempDir(), "timeline.mp4")
		makeMedia(t, t.Context(), "-f", "lavfi", "-i", "testsrc2=s=640x360:r=8:d=3",
			"-c:v", "libx264", "-preset", "ultrafast", "-g", "1", path)
		bin, err := findExecutable("ffmpeg")
		if err != nil {
			t.Fatal(err)
		}
		c := &Controller{FFmpeg: bin}
		const count, width = 24, 320
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		// When the user switches files after three frames, then reopens this clip.
		seen := 0
		partial, err := c.StreamThumbnails(ctx, path, width, count, func(ts []model.Thumbnail, _ float64) {
			seen += len(ts)
			if seen == 3 {
				cancel()
			}
		})
		if !errors.Is(err, context.Canceled) || seen != 3 || len(partial.frames) != 0 {
			t.Fatalf("cancelled preview: delivered %d, cached %d, err %v", seen, len(partial.frames), err)
		}
		var live []model.Thumbnail
		batch, err := c.StreamThumbnails(t.Context(), path, width, count, func(ts []model.Thumbnail, p float64) {
			live = append(live, ts...)
			if p != float64(len(live))/count {
				t.Errorf("progress %g at frame %d", p, len(live))
			}
		})
		if err != nil || len(live) != count {
			t.Fatalf("delivered %d: %v", len(live), err)
		}
		// Then a fresh cache yields the exact same pixels at every original timestamp.
		dir := t.TempDir()
		cache, err := NewThumbnailCache(dir, 4)
		if err != nil {
			t.Fatal(err)
		}
		key := CacheKey{"timeline", width}
		if err := cache.StoreBatch(key, batch); err != nil {
			t.Fatal(err)
		}
		cold, err := NewThumbnailCache(dir, 4)
		if err != nil {
			t.Fatal(err)
		}
		cached, hit, err := cold.LookupContext(t.Context(), key)
		if err != nil || !hit || len(cached) != count {
			t.Fatalf("cached %d, hit=%v: %v", len(cached), hit, err)
		}
		for i, f := range cached {
			if f.RealTime != float64(i)/8 || live[i].RealTime != f.RealTime || f.Width != width || f.Height != 180 || !bytes.Equal(f.RGBA, live[i].RGBA) {
				t.Fatalf("mismatched preview %d, live %g, cached %g", i, live[i].RealTime, f.RealTime)
			}
		}
	})
}
