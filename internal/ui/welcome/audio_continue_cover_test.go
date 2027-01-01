package welcome

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/ffmpeg"
	"github.com/nexmoe/BeePlayer/internal/model"
)

func makeTestAudioCoverPNG(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.Set(x, y, color.RGBA{R: 210, G: 85, B: 60, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestContinueWatchingAudioUsesLocalPathAndAudioArtwork(t *testing.T) {
	dir := t.TempDir()
	mp3Path := filepath.Join(dir, "179-episode.mp3")
	if err := os.WriteFile(mp3Path, []byte("not-a-real-mp3"), 0600); err != nil {
		t.Fatal(err)
	}
	coverPath := filepath.Join(dir, "179-episode.png")
	if err := os.WriteFile(coverPath, makeTestAudioCoverPNG(t, 1000, 1000), 0600); err != nil {
		t.Fatal(err)
	}

	cfg, err := config.OpenStore("")
	if err != nil {
		t.Fatal(err)
	}
	lib := &stubLibrary{
		cont: []ContinueItem{
			{
				ID:         "file:ep179",
				MediaID:    "file:ep179",
				Title:      "179: 蒸馏风暴",
				SourceID:   "vidbee",
				SourceName: "VidBee",
				SourceKind: SourceLocal,
				URL:        "beeplayer-file:file:ep179",
				LocalPath:  mp3Path,
				Position:   21 * time.Second,
				Duration:   49 * time.Minute,
				Remaining:  48 * time.Minute,
				IsLocal:    true,
			},
		},
	}

	w := New(WelcomeDeps{
		Config:  cfg,
		Library: lib,
	})
	w.SetThumbnailProvider(&ffmpeg.Controller{}, nil)

	// Direct loadHistoryPoster check: audio file resolves sidecar cover and scales to <= 720px.
	thumb, ok := w.loadHistoryPoster(context.Background(), model.HistoryEntry{URL: mp3Path})
	if !ok {
		t.Fatal("expected loadHistoryPoster to load audio sidecar cover")
	}
	if thumb.Width != 720 || thumb.Height != 720 {
		t.Fatalf("scaled audio cover = %dx%d, want 720x720", thumb.Width, thumb.Height)
	}
	if realMP3 := os.Getenv("BEEPLAYER_REAL_MP3"); realMP3 != "" {
		realThumb, realOK := w.loadHistoryPoster(context.Background(), model.HistoryEntry{URL: realMP3})
		if !realOK || realThumb.Width <= 0 || realThumb.Height <= 0 {
			t.Fatalf("real MP3 cover failed to load: ok=%v size=%dx%d", realOK, realThumb.Width, realThumb.Height)
		}
		t.Logf("real MP3 embedded cover loaded cleanly: %dx%d", realThumb.Width, realThumb.Height)
	}

	// Home Continue Watching card with beeplayer-file URL must resolve via LocalPath and render Continue Image.
	tt := ui.NewTester(w.View(), 1080, 720)
	t.Cleanup(tt.Close)

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		tt.Frame()
		if _, found := tt.Find("Continue Image 179: 蒸馏风暴"); found {
			return
		}
		time.Sleep(15 * time.Millisecond)
	}
	t.Fatal("expected Continue Watching card for beeplayer-file audio item to render its cover image")
}
