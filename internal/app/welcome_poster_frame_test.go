package app

import (
	"net/http"
	"net/http/httptest"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/nexmoe/BeePlayer/internal/ffmpeg"
	"github.com/nexmoe/BeePlayer/internal/model"
)

func TestWelcomeHistoryPosterExtractsAndCachesStreamFrame(t *testing.T) {
	a := newV2App(t, t.TempDir())
	disableV2BuiltinMetadata(t, a)
	checkPluginE2E(t, a.ensureMediaPlatform())
	cache, err := ffmpeg.NewThumbnailCache(t.TempDir(), 16)
	if err != nil {
		t.Fatal(err)
	}
	a.ThumbnailCache = cache
	a.FFmpeg = ffmpeg.NewController()

	// Create a valid 1-second MP4 using FFmpeg CLI or skip if unavailable.
	ffmpegBin, err := exec.LookPath("ffmpeg")
	if err != nil && !a.FFmpeg.InProcess {
		t.Skip("ffmpeg not available")
	}
	mp4Path := filepath.Join(t.TempDir(), "sample.mp4")
	if ffmpegBin != "" {
		cmd := exec.CommandContext(t.Context(), ffmpegBin,
			"-y", "-hide_banner", "-loglevel", "error",
			"-f", "lavfi", "-i", "color=green:size=160x90:rate=12:duration=1",
			"-c:v", "mpeg4", "-pix_fmt", "yuv420p", mp4Path,
		)
		if out, runErr := cmd.CombinedOutput(); runErr != nil {
			t.Skipf("ffmpeg sample generation skipped: %v (%s)", runErr, out)
		}
	} else {
		t.Skip("ffmpeg binary not available to generate sample MP4")
	}

	// 1. Local file extraction + cache hit
	localThumb, ok := a.loadWelcomeHistoryPoster(t.Context(), model.HistoryEntry{
		URL:      mp4Path,
		Name:     "悲惨世界",
		Duration: time.Second,
	})
	if !ok || localThumb.Width <= 0 || localThumb.Height <= 0 || len(localThumb.RGBA) == 0 {
		t.Fatalf("expected local frame extracted, got ok=%v thumb=%dx%d", ok, localThumb.Width, localThumb.Height)
	}

	// 2. HTTP stream extraction + disk cache hit after server closes
	hits := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		http.ServeFile(w, r, mp4Path)
	}))
	streamURL := srv.URL + "/les-mis.mp4"
	streamThumb, ok := a.loadWelcomeHistoryPoster(t.Context(), model.HistoryEntry{
		URL:       streamURL,
		Name:      "悲惨世界",
		IsNetwork: true,
	})
	srv.Close()
	if !ok || streamThumb.Width <= 0 || streamThumb.Height <= 0 || len(streamThumb.RGBA) == 0 {
		t.Fatalf("expected HTTP stream frame extracted, got ok=%v thumb=%dx%d", ok, streamThumb.Width, streamThumb.Height)
	}
	if hits == 0 {
		t.Fatal("expected HTTP stream request on first extraction")
	}

	// Second call with server closed must succeed from ThumbnailCache.
	cachedThumb, ok := a.loadWelcomeHistoryPoster(t.Context(), model.HistoryEntry{
		URL:       streamURL,
		Name:      "悲惨世界",
		IsNetwork: true,
	})
	if !ok || cachedThumb.Width != streamThumb.Width || cachedThumb.Height != streamThumb.Height {
		t.Fatalf("expected cached stream poster after server close, got ok=%v thumb=%dx%d", ok, cachedThumb.Width, cachedThumb.Height)
	}
}
