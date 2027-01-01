//go:build darwin

package ffmpeg

import (
	"bytes"
	"context"
	"errors"
	"image/jpeg"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"

	"github.com/nexmoe/BeePlayer/internal/model"
)

func colorMovie(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "红 blue #1.mp4")
	makeMedia(t, t.Context(), "-f", "lavfi", "-i", "color=red:s=320x180:r=25:d=1", "-f", "lavfi", "-i", "color=blue:s=320x180:r=25:d=1", "-filter_complex", "[0:v][1:v]concat=n=2:v=1:a=0", "-c:v", "libx264", "-threads", "1", "-g", "5", "-preset", "ultrafast", path)
	return path
}

func TestNativePosterTime(t *testing.T) {
	t.Run("user seeks between red and blue scenes and reopens a poster", func(t *testing.T) {
		// Given a real two-scene source with a hard cut at one second.
		path := colorMovie(t)
		for _, at := range []float64{0, 1.4} {
			// When the user requests the poster and the compressed cache entry.
			var thumb model.Thumbnail
			frame, err := nativePoster(t.Context(), path, 160, at, &thumb)
			if err != nil {
				t.Fatalf("native %.2fs: %v", at, err)
			}
			img, err := jpeg.Decode(bytes.NewReader(frame.data))
			if err != nil {
				t.Fatal(err)
			}
			// Then CMTime selects the correct scene, in both RGBA and JPEG.
			if math.Abs(frame.timestamp-at) > .51 || thumb.RealTime != frame.timestamp || thumb.Width != 160 || thumb.Height != 90 || len(thumb.RGBA) != 160*90*4 || img.Bounds().Dx() != 160 || img.Bounds().Dy() != 90 {
				t.Fatalf("time %.3f, dimensions %dx%d / %v", frame.timestamp, thumb.Width, thumb.Height, img.Bounds())
			}
			r, _, b, _ := img.At(80, 45).RGBA()
			red, blue := thumb.RGBA[0], thumb.RGBA[2]
			if at == 0 && (r>>8 < 200 || b>>8 > 40 || red < 200 || blue > 40) || at > 1 && (b>>8 < 200 || r>>8 > 40 || blue < 200 || red > 40) || thumb.RGBA[3] != 255 {
				t.Fatalf("at %.2f got R/B %d/%d JPEG, %v RGBA", at, r>>8, b>>8, thumb.RGBA[:4])
			}
			data, err := NewController().ExtractPosterJPEG(t.Context(), path, 160, at)
			if err != nil || !bytes.Equal(data, frame.data) {
				t.Fatalf("library JPEG differs at %.2f: %v", at, err)
			}
		}
	})
}

func TestNativePosterInvalid(t *testing.T) {
	t.Run("user previews a broken movie or one containing only audio", func(t *testing.T) {
		// Given an invalid asset and an audio track in an ISO container.
		dir := t.TempDir()
		bad := compatFile(t, dir, "corrupt.mp4", []byte("incomplete movie"))
		sound := filepath.Join(dir, "sound.m4a")
		makeMedia(t, t.Context(), "-f", "lavfi", "-i", compatTone, "-c:a", "aac", sound)
		// When either file is opened, or the caller cancels.
		for _, path := range []string{bad, sound} {
			frame, err := nativePoster(t.Context(), path, 80, 0, nil)
			// Then there is no partial image and the CLI can retry.
			if !errors.Is(err, errNativeFallback) || len(frame.data) != 0 {
				t.Fatalf("%s: %v", path, err)
			}
		}
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		if _, err := nativePoster(ctx, sound, 80, 0, nil); !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
	})
}

func posterMemory(t *testing.T) (int64, int, uint64) {
	t.Helper()
	runtime.GC()
	var stats runtime.MemStats
	runtime.ReadMemStats(&stats)
	out, err := exec.Command("/bin/ps", "-o", "rss=", "-p", strconv.Itoa(os.Getpid())).Output()
	if err != nil {
		t.Fatal(err)
	}
	rss, err := strconv.ParseInt(strings.TrimSpace(string(out)), 10, 64)
	if err != nil {
		t.Fatal(err)
	}
	return rss * 1024, runtime.NumGoroutine(), stats.HeapAlloc
}

func TestNativePosterMemory(t *testing.T) {
	t.Run("user repeatedly loads and releases 100 library previews", func(t *testing.T) {
		// Given a warmed framework and decoder pool.
		path := colorMovie(t)
		load := func(i int) {
			var thumb model.Thumbnail
			f, err := nativePoster(t.Context(), path, 320, float64(i%10)/10, &thumb)
			if err != nil || len(thumb.RGBA) != 320*180*4 || artworkMIME(f.data) != "image/jpeg" {
				t.Fatalf("poster %d: %v", i, err)
			}
		}
		for i := range 10 {
			load(i)
		}
		rss, g, heap := posterMemory(t)
		// When the user browses 100 posters without retaining them.
		for i := range 100 {
			load(i)
		}
		endRSS, endG, endHeap := posterMemory(t)
		// Then no Go workers accumulate and both native and Go memory stay bounded.
		t.Logf("100 posters: RSS %+d KiB, heap %+d KiB, goroutines %d -> %d", (endRSS-rss)/1024, (int64(endHeap)-int64(heap))/1024, g, endG)
		if endG > g+1 || endHeap > heap+4<<20 || endRSS > rss+32<<20 {
			t.Fatal("poster memory or worker growth exceeds warm decoder allowance")
		}
	})
}

func TestNativePosterGeometry(t *testing.T) {
	for _, tc := range []struct {
		name, filter string
		w, h         int
	}{
		{"rotated", "", 36, 64},
		{"anamorphic", "setsar=4/3", 64, 36},
		{"portrait", "transpose=1", 36, 64},
		{"pq", "setparams=color_primaries=bt2020:colorspace=bt2020nc:color_trc=smpte2084", 64, 36},
		{"hlg", "setparams=color_primaries=bt2020:colorspace=bt2020nc:color_trc=arib-std-b67", 64, 36},
		{"single", "", 64, 36},
	} {
		t.Run("user opens a "+tc.name+" poster", func(t *testing.T) {
			// Given a source with a rotation, non-square pixels, HDR or just one frame.
			dir := t.TempDir()
			path := filepath.Join(dir, "source.mp4")
			size := "160x90"
			if tc.name == "anamorphic" {
				size = "96x72"
			}
			args := []string{"-f", "lavfi", "-i", "testsrc2=s=" + size + ":r=25:d=1", "-c:v", "libx264", "-preset", "ultrafast"}
			if tc.filter != "" {
				args = append(args, "-vf", tc.filter)
			}
			if tc.name == "single" {
				args = append(args, "-frames:v", "1")
			}
			makeMedia(t, t.Context(), append(args, path)...)
			if tc.name == "rotated" {
				src := path
				path = filepath.Join(dir, "portrait.mp4")
				makeMedia(t, t.Context(), "-display_rotation", "90", "-i", src, "-c", "copy", path)
			}
			// When AVFoundation generates the image with presentation transforms applied.
			p, _, err := probeNative(t.Context(), path, false)
			if err != nil {
				t.Fatal(err)
			}
			video, _, _ := p.tracks()
			if video == nil || tc.name == "rotated" && video.rotation%180 != 90 || tc.name == "pq" && video.ColorTransfer != "smpte2084" || tc.name == "hlg" && video.ColorTransfer != "arib-std-b67" {
				t.Fatalf("track: %+v", video)
			}
			var thumb model.Thumbnail
			frame, err := nativePoster(t.Context(), path, 64, 0, &thumb)
			if err != nil {
				t.Fatal(err)
			}
			config, err := jpeg.DecodeConfig(bytes.NewReader(frame.data))
			// Then the cached and displayed previews fit the same square-pixel rectangle.
			if err != nil || thumb.Width != tc.w || thumb.Height != tc.h || config.Width != tc.w || config.Height != tc.h {
				t.Fatalf("RGBA %dx%d JPEG %dx%d: %v", thumb.Width, thumb.Height, config.Width, config.Height, err)
			}
		})
	}
}
