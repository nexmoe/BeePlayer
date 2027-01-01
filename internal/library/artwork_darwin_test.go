//go:build darwin

package library

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"image"
	"image/color"
	"image/draw"
	"image/jpeg"
	"image/png"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"testing"
)

func TestDownsampleArtworkJPEGSkipsAlphaAndBoundsDecode(t *testing.T) {
	var encoded bytes.Buffer
	if err := jpeg.Encode(&encoded, image.NewRGBA(image.Rect(0, 0, 2400, 1200)), nil); err != nil {
		t.Fatal(err)
	}
	jpegData := encoded.Bytes()
	display := DownsampleArtworkJPEG(jpegData, 720)
	size, format, err := image.DecodeConfig(bytes.NewReader(display))
	if err != nil || format != "jpeg" || size.Width != 720 || size.Height != 360 {
		t.Fatalf("display artwork = %s %+v, err=%v", format, size, err)
	}
	encoded.Reset()
	logo := image.NewNRGBA(image.Rect(0, 0, 24, 12))
	logo.SetNRGBA(12, 6, color.NRGBA{R: 255, A: 127})
	if err := png.Encode(&encoded, logo); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(DownsampleArtworkJPEG(encoded.Bytes(), 8), encoded.Bytes()) {
		t.Fatal("transparent artwork must keep its original encoding")
	}
}

func twoColorArtwork(t *testing.T, format string) []byte {
	t.Helper()
	if format == "WebP" {
		// A 32x16 lossless WebP with the same red and blue halves.
		data, err := base64.StdEncoding.DecodeString("UklGRjgAAABXRUJQVlA4TCwAAAAvH8ADAB8wCwISwitPzZWAhMj/A4b4Z/4DN5gJZNI2pR4rfbL2R/Q/qgn8Ag==")
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	pic := image.NewRGBA(image.Rect(0, 0, 800, 400))
	draw.Draw(pic, image.Rect(0, 0, 400, 400), image.NewUniform(color.RGBA{R: 255, A: 255}), image.Point{}, draw.Src)
	draw.Draw(pic, image.Rect(400, 0, 800, 400), image.NewUniform(color.RGBA{B: 255, A: 255}), image.Point{}, draw.Src)
	var buf bytes.Buffer
	if format == "PNG" {
		if err := png.Encode(&buf, pic); err != nil {
			t.Fatal(err)
		}
	} else if err := jpeg.Encode(&buf, pic, nil); err != nil {
		t.Fatal(err)
	}
	if format == "rotated JPEG" {
		// APP1 with little-endian TIFF orientation 6 (90 degrees clockwise).
		exif := []byte("\xff\xd8\xff\xe1\x00\x22Exif\x00\x00II\x2a\x00\x08\x00\x00\x00\x01\x00\x12\x01\x03\x00\x01\x00\x00\x00\x06\x00\x00\x00\x00\x00\x00\x00")
		return append(exif, buf.Bytes()[2:]...)
	}
	return buf.Bytes()
}

func TestArtworkThumbnail(t *testing.T) {
	for _, format := range []string{"JPEG", "PNG", "rotated JPEG", "WebP"} {
		t.Run("user sees the original colors and orientation of a "+format+" preview", func(t *testing.T) {
			// Given artwork with a 2:1 aspect ratio and distinct halves.
			src := twoColorArtwork(t, format)
			w, h := 160, 80
			switch format {
			case "rotated JPEG":
				w, h = h, w
			case "WebP":
				w, h = 16, 8
			}
			// When a smaller preview is requested.
			out, err := resizeArtworkTo(src, max(w, h), 84)
			if err != nil {
				t.Fatal(err)
			}
			// Then the JPEG is correctly oriented, sized and non-blank.
			img, err := jpeg.Decode(bytes.NewReader(out))
			if err != nil {
				t.Fatal(err)
			}
			if img.Bounds() != image.Rect(0, 0, w, h) {
				t.Fatalf("preview %v, want %dx%d", img.Bounds(), w, h)
			}
			r1, _, b1, _ := img.At(w/4, h/4).RGBA()
			r2, _, b2, _ := img.At(w*3/4, h*3/4).RGBA()
			if r1>>8 < 180 || b1>>8 > 70 || b2>>8 < 180 || r2>>8 > 70 {
				t.Fatalf("expected red then blue, got R/B %d/%d and %d/%d", r1>>8, b1>>8, r2>>8, b2>>8)
			}
		})
	}

	t.Run("user keeps a small original and rejects corrupt or oversized artwork", func(t *testing.T) {
		// Given a JPEG, a truncated scan and a header declaring over 32 MP.
		src := twoColorArtwork(t, "JPEG")
		huge := bytes.Clone(src)
		sof := bytes.Index(huge, []byte{0xff, 0xc0})
		if sof < 0 {
			t.Fatal("missing JPEG SOF")
		}
		binary.BigEndian.PutUint16(huge[sof+5:], 4001)
		binary.BigEndian.PutUint16(huge[sof+7:], 8000)
		// When a preview would fit without resizing.
		out, err := resizeArtworkTo(src, 800, 84)
		// Then the original survives byte-for-byte and bad inputs never produce previews.
		if err != nil || !bytes.Equal(out, src) {
			t.Fatalf("original changed: %v", err)
		}
		picture := twoColorArtwork(t, "PNG")
		for _, data := range [][]byte{nil, []byte("corrupt"), src[:len(src)/2], picture[:len(picture)/2], huge} {
			if out, err := resizeArtworkTo(data, 160, 84); err == nil || out != nil {
				t.Fatalf("accepted invalid %d-byte artwork", len(data))
			}
		}
	})

	t.Run("user retains both the original PNG and a preview in a small cache", func(t *testing.T) {
		// Given a compressible texture and room for two copies of the original.
		pic := image.NewRGBA(image.Rect(0, 0, 800, 500))
		for y := range 500 {
			for x := range 800 {
				pic.SetRGBA(x, y, color.RGBA{R: byte(x * y), G: byte(x + y), B: byte(y), A: 255})
			}
		}
		var src bytes.Buffer
		if err := png.Encode(&src, pic); err != nil {
			t.Fatal(err)
		}
		// When the cache requests a 480-pixel preview.
		out, err := resizeArtworkForCache(src.Bytes(), 480, 84, 2*int64(src.Len()))
		if err != nil {
			t.Fatal(err)
		}
		// Then the JPEG fits alongside the PNG at full preview resolution.
		cfg, err := jpeg.DecodeConfig(bytes.NewReader(out))
		if err != nil || cfg.Width != 480 || cfg.Height != 300 || len(out) > src.Len() {
			t.Fatalf("preview %+v, %d bytes for %d-byte original: %v", cfg, len(out), src.Len(), err)
		}
	})
}

func artworkMemory(t *testing.T) (int64, int64, int) {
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
	return rss * 1024, int64(stats.HeapAlloc), runtime.NumGoroutine()
}

func TestArtworkThumbnailMemory(t *testing.T) {
	t.Run("user browses 200 previews without accumulating memory or workers", func(t *testing.T) {
		// Given a warmed decoder and a discarded preview on every iteration.
		src := twoColorArtwork(t, "JPEG")
		load := func() {
			out, ok := resizeArtworkNative(src, 320, 84)
			if !ok {
				t.Fatal("ImageIO failed to generate the preview")
			}
			cfg, err := jpeg.DecodeConfig(bytes.NewReader(out))
			if err != nil || cfg.Width != 320 || cfg.Height != 160 {
				t.Fatalf("preview %+v: %v", cfg, err)
			}
		}
		for range 10 {
			load()
		}
		rss, heap, workers := artworkMemory(t)
		// When the user browses another 200 images.
		for range 200 {
			load()
		}
		endRSS, endHeap, endWorkers := artworkMemory(t)
		// Then no workers accumulate, and native and Go memory stay bounded.
		t.Logf("RSS %+d KiB, heap %+d KiB, goroutines %d -> %d", (endRSS-rss)/1024, (endHeap-heap)/1024, workers, endWorkers)
		if endWorkers > workers || endHeap-heap > 2<<20 || endRSS-rss > 32<<20 {
			t.Fatal("artwork memory or worker growth exceeds warmed allowance")
		}
	})
}
