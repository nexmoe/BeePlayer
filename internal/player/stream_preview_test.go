package player

import (
	"context"
	"math"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/ffmpeg"
	"github.com/nexmoe/BeePlayer/internal/model"
)

func TestTimelineThumbnailForAuthenticatedHLS(t *testing.T) {
	for _, tc := range []struct {
		name      string
		preload   bool
		inProcess bool
	}{
		{name: "shared session with ffmpeg", preload: true},
		{name: "independent session with ffmpeg"},
		{name: "shared session with libav", preload: true, inProcess: true},
		{name: "independent session with libav", inProcess: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := behaviorTestManager(t)
			if tc.inProcess {
				if _, err := ffmpeg.ProbeLibraryVersions(); err != nil {
					t.Skipf("libav unavailable: %v", err)
				}
			}
			setBehaviorPref(t, m, config.KeyHLSPreload, tc.preload)
			m.Deps.FFmpeg = ffmpeg.NewController()
			m.Deps.FFmpeg.InProcess = tc.inProcess
			dir := t.TempDir()
			behaviorTestClip(t, filepath.Join(dir, "index.m3u8"),
				"-f", "lavfi", "-i", "testsrc2=size=96x54:rate=10:duration=24",
				"-c:v", "libx264", "-g", "20", "-sc_threshold", "0", "-hls_time", "2",
				"-hls_list_size", "0", "-hls_playlist_type", "vod")
			var unauthorized, lastSegment, firstSegment atomic.Int32
			var previewing atomic.Bool
			files := http.FileServer(http.Dir(dir))
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Header.Get("Referer") != "https://source.example/" {
					unauthorized.Add(1)
					w.WriteHeader(http.StatusForbidden)
					return
				}
				if r.URL.Path == "/index10.ts" {
					lastSegment.Add(1)
				}
				if r.URL.Path == "/index0.ts" && previewing.Load() && !tc.preload {
					firstSegment.Add(1)
					w.WriteHeader(http.StatusServiceUnavailable)
					return
				}
				if r.URL.Path == "/play" {
					http.ServeFile(w, r, filepath.Join(dir, "index.m3u8"))
					return
				}
				files.ServeHTTP(w, r)
			}))
			defer srv.Close()

			c := m.NewPlayerCoreWithOptions(map[string]string{"vo": "null", "ao": "null", "pause": "yes"})
			defer c.Shutdown()
			if err := c.OpenTrackedMedia(TrackedMedia{
				URL: srv.URL + "/play", HLS: tc.preload, DirectStream: true,
				HTTPHeaders:     http.Header{"Referer": {"https://source.example/"}},
				AllowsStreamURL: func(raw string) bool { return strings.HasPrefix(raw, srv.URL+"/") },
			}); err != nil {
				t.Fatal(err)
			}
			waitBehavior(t, c, func(s Snapshot) bool { return s.PlaybackGeneration > 0 && s.Duration >= 23 })
			snap := c.Info.Snapshot()
			if !c.shouldSkipRemoteThumbnails(snap.CurrentURL) || snap.ThumbnailCount != 0 {
				t.Fatal("HLS must use a preview request instead of a full timeline scan")
			}
			lastSegment.Store(0)
			previewing.Store(true)
			frames := make(chan *model.Thumbnail, 1)
			if !c.RequestTimelineThumbnail(context.Background(), snap.PlaybackGeneration, 21, func(thumb *model.Thumbnail) { frames <- thumb }) {
				t.Fatal("seekable HLS preview request rejected")
			}
			select {
			case thumb := <-frames:
				if thumb == nil {
					t.Fatal("no preview frame")
				}
				if thumb.Width == 0 || len(thumb.RGBA) == 0 || math.Abs(thumb.RealTime-21) > 0.01 {
					t.Fatalf("wrong frame at %.3fs (%dx%d)", thumb.RealTime, thumb.Width, thumb.Height)
				}
			case <-time.After(8 * time.Second):
				t.Fatal("preview frame did not arrive")
			}
			if lastSegment.Load() == 0 || unauthorized.Load() != 0 || firstSegment.Load() != 0 {
				t.Fatalf("expected a direct read from the target segment, target=%d start=%d unauthorized=%d", lastSegment.Load(), firstSegment.Load(), unauthorized.Load())
			}
		})
	}
}

func TestLocalTimelinePreviewUsesDiskCache(t *testing.T) {
	dir := t.TempDir()
	clip := behaviorTestClip(t, filepath.Join(dir, "local.mp4"), "-f", "lavfi", "-i",
		"testsrc2=size=160x90:rate=4:duration=8", "-c:v", "mpeg4", "-g", "1")
	cache, err := ffmpeg.NewThumbnailCache(filepath.Join(dir, "thumbs"), 8)
	if err != nil {
		t.Fatal(err)
	}
	manager := NewManager(ManagerDeps{FFmpeg: ffmpeg.NewController(), ThumbnailCache: cache})
	defer manager.ShutdownAll(time.Second)
	core := &Core{manager: manager}
	frame := core.localTimelineThumbnail(t.Context(), clip, 4)
	if frame == nil {
		t.Fatal("local seek did not generate a preview")
	}
	if frame.Width <= 0 || frame.Width > ffmpeg.TimelineThumbnailPixelWidth || frame.RealTime < 3.5 {
		t.Fatalf("unexpected preview dimensions %dx%d at %.3fs", frame.Width, frame.Height, frame.RealTime)
	}
	if size, err := cache.SizeBytes(); err != nil || size == 0 {
		t.Fatalf("preview was not persisted: %d bytes, %v", size, err)
	}
	cache.ClearMemoryCache()
	// A second seek in the same bucket can be served with no decoder.
	manager.Deps.FFmpeg = nil
	if cached := core.localTimelineThumbnail(t.Context(), clip, 4.9); cached == nil || cached.RealTime != frame.RealTime {
		t.Fatal("local seek did not reuse its cached preview")
	}
}
