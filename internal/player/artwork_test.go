package player

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func makeTinyArtworkPNG(t *testing.T) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 8, 8))
	for y := 0; y < 8; y++ {
		for x := 0; x < 8; x++ {
			img.Set(x, y, color.RGBA{R: 180, G: 90, B: 220, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestSidecarAndYTDLArtworkResolution(t *testing.T) {
	pngBytes := makeTinyArtworkPNG(t)

	t.Run("local sidecar cover image next to audio file", func(t *testing.T) {
		dir := t.TempDir()
		audio := filepath.Join(dir, "ep179.m4a")
		if err := os.WriteFile(audio, []byte("fake"), 0600); err != nil {
			t.Fatal(err)
		}
		cover := filepath.Join(dir, "ep179.png")
		if err := os.WriteFile(cover, pngBytes, 0600); err != nil {
			t.Fatal(err)
		}
		got := readLocalSidecarArtwork(audio)
		if !bytes.Equal(got, pngBytes) {
			t.Fatalf("readLocalSidecarArtwork mismatch: got %d bytes, want %d", len(got), len(pngBytes))
		}
	})

	t.Run("folder cover fallback for audio files", func(t *testing.T) {
		dir := t.TempDir()
		audio := filepath.Join(dir, "01-track.flac")
		if err := os.WriteFile(audio, []byte("fake"), 0600); err != nil {
			t.Fatal(err)
		}
		cover := filepath.Join(dir, "cover.png")
		if err := os.WriteFile(cover, pngBytes, 0600); err != nil {
			t.Fatal(err)
		}
		got := readLocalSidecarArtwork(audio)
		if !bytes.Equal(got, pngBytes) {
			t.Fatalf("folder cover fallback mismatch: got %d bytes, want %d", len(got), len(pngBytes))
		}
	})

	t.Run("yt-dlp subprocess JSON metadata extraction", func(t *testing.T) {
		node := map[string]any{
			"stdout": `{"title":"179: 蒸馏风暴","channel":"小宇宙播客","album":"科技漫谈","thumbnail":"https://image.xyzcdn.net/cover.webp"}`,
		}
		meta, ok := parseYTDLNodeMetadata(node)
		if !ok {
			t.Fatal("expected parseYTDLNodeMetadata to succeed")
		}
		if meta.Title != "179: 蒸馏风暴" || meta.Artist != "小宇宙播客" || meta.Album != "科技漫谈" || meta.ThumbnailURL != "https://image.xyzcdn.net/cover.webp" {
			t.Fatalf("unexpected parsed ytdl metadata: %+v", meta)
		}
	})

	t.Run("remote thumbnail HTTP fetch validates image bytes", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(pngBytes)
		}))
		defer srv.Close()

		got, err := fetchRemoteArtworkBytes(context.Background(), srv.URL+"/cover.png")
		if err != nil {
			t.Fatalf("fetchRemoteArtworkBytes: %v", err)
		}
		if !bytes.Equal(got, pngBytes) {
			t.Fatalf("fetched bytes mismatch: got %d, want %d", len(got), len(pngBytes))
		}
	})
}
