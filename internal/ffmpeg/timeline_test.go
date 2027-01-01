package ffmpeg

import (
	"bytes"
	"context"
	"errors"
	"math"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/nexmoe/BeePlayer/internal/model"
)

func TestCompressedTimeline(t *testing.T) {
	t.Run("user sees the same pixels during indexing and after reopening from disk", func(t *testing.T) {
		// Given a seekable clip with one keyframe per second.
		path := filepath.Join(t.TempDir(), "film.mp4")
		makeMedia(t, t.Context(), "-f", "lavfi", "-i", "testsrc2=size=160x90:rate=1:duration=12", "-c:v", "mpeg4", "-g", "1", path)
		bin, err := findExecutable("ffmpeg")
		if err != nil {
			t.Fatal(err)
		}
		ff := &Controller{FFmpeg: bin}
		cache, err := NewThumbnailCache(t.TempDir(), 4)
		if err != nil {
			t.Fatal(err)
		}
		key := CacheKey{"movie", 160}
		// When previews arrive progressively, keep an early prefix alive.
		var first ThumbnailBatch
		var progress float64
		batch, err := ff.StreamTimeline(t.Context(), path, key.Width, 12, func(prefix ThumbnailBatch, fraction float64) {
			if prefix.Len() == 1 {
				first = prefix
			}
			if fraction < progress || fraction > 1 {
				t.Errorf("progress regressed from %g to %g", progress, fraction)
			}
			progress = fraction
		})
		if err != nil || batch.Len() != 12 || first.Len() != 1 || progress != 1 || batch.EncodedBytes() <= first.EncodedBytes() {
			t.Fatalf("prefix=%d frames=%d progress=%v err=%v", first.Len(), batch.Len(), progress, err)
		}
		if err := cache.StoreBatch(key, batch); err != nil {
			t.Fatal(err)
		}
		cache.ClearMemoryCache()
		disk, hit, err := cache.LookupTimeline(t.Context(), key)
		if err != nil || !hit || disk.Nearest(0) != 0 || disk.Nearest(5.5) != 5 || disk.Nearest(math.NaN()) != -1 {
			t.Fatalf("invalid disk index %d, hit=%v err=%v", disk.Len(), hit, err)
		}
		// Then the old batch API and on-demand decoder agree for every frame.
		all, hit, err := cache.Lookup(key)
		if err != nil || !hit || len(all) != 12 {
			t.Fatalf("batch read: %v %v", hit, err)
		}
		for i, want := range all {
			got, err := disk.Decode(t.Context(), i)
			if err != nil || !reflect.DeepEqual(got, want) {
				t.Fatalf("changed frame %d: %v", i, err)
			}
		}
		initial, err := first.Decode(t.Context(), 0)
		if err != nil || !bytes.Equal(initial.RGBA, all[0].RGBA) {
			t.Fatal("first preview changed")
		}
		if _, err := first.Decode(t.Context(), 1); err == nil {
			t.Fatal("old prefix can see appended previews")
		}
		// When the user changes films mid-pass, no final cache entry is returned.
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		stopped, err := ff.StreamTimeline(ctx, path, key.Width, 12, func(ThumbnailBatch, float64) { cancel() })
		if !errors.Is(err, context.Canceled) || stopped.Len() != 0 {
			t.Fatalf("cancelled pass: %d frames, %v", stopped.Len(), err)
		}
	})

	t.Run("user replaces a damaged timeline while an earlier preview is pending", func(t *testing.T) {
		// Given JPEG framing with a damaged body, discovered only when decoding.
		cache, err := NewThumbnailCache(t.TempDir(), 1)
		if err != nil {
			t.Fatal(err)
		}
		key := CacheKey{"movie", 1}
		bad := ThumbnailBatch{width: 1, frames: []thumbnailFrame{{data: []byte{0xff, 0xd8, 0x01, 0xff, 0xd9}}}}
		if err := cache.StoreBatch(key, bad); err != nil {
			t.Fatal(err)
		}
		pending, hit, err := cache.LookupTimeline(t.Context(), key)
		if !hit || err != nil {
			t.Fatalf("load damaged entry: hit=%v err=%v", hit, err)
		}
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		if _, err := pending.Decode(ctx, 0); !errors.Is(err, context.Canceled) {
			t.Fatalf("cancellation: %v", err)
		}
		if _, hit, err := cache.LookupTimeline(t.Context(), key); !hit || err != nil {
			t.Fatal("cancel removed timeline")
		}
		// When a fresh timeline replaces it before the old decode completes.
		valid := model.Thumbnail{Width: 1, Height: 2, RGBA: []byte{1, 2, 3, 255, 4, 5, 6, 255}}
		if err := cache.Store(key, []model.Thumbnail{valid}); err != nil {
			t.Fatal(err)
		}
		if _, err := pending.Decode(t.Context(), 0); err == nil {
			t.Fatal("damaged frame decoded")
		}
		// Then the replacement remains on disk and legacy portrait pixels are intact.
		cache.ClearMemoryCache()
		replacement, hit, err := cache.LookupTimeline(t.Context(), key)
		if !hit || err != nil {
			t.Fatalf("replacement missing: %v", err)
		}
		got, err := replacement.Decode(t.Context(), 0)
		if err != nil || !reflect.DeepEqual(got, valid) {
			t.Fatalf("portrait: %v %v", got, err)
		}
		// A corrupt current revision is removed, including truncated framing.
		for _, data := range [][]byte{bad.frames[0].data, {0xff, 0xd8}} {
			damaged := ThumbnailBatch{width: 1, frames: []thumbnailFrame{{data: data}}}
			if err := cache.StoreBatch(key, damaged); err != nil {
				t.Fatal(err)
			}
			index, hit, err := cache.LookupTimeline(t.Context(), key)
			if err != nil || hit != (len(data) > 2) {
				t.Fatalf("damaged index: %v %v", hit, err)
			}
			if hit {
				if _, err := index.Decode(t.Context(), 0); err == nil {
					t.Fatal("corrupt frame decoded")
				}
			}
			if size, err := cache.SizeBytes(); err != nil || size != 0 {
				t.Fatalf("corrupt file remains: %d %v", size, err)
			}
		}
	})
}
