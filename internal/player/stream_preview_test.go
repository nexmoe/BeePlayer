package player

import (
	"context"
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
	for _, preload := range []bool{true, false} {
		name := "native playback"
		if preload {
			name = "shared playback session"
		}
		t.Run(name, func(t *testing.T) {
			m := behaviorTestManager(t)
			setBehaviorPref(t, m, config.KeyHLSPreload, preload)
			m.Deps.FFmpeg = ffmpeg.NewController()
			dir := t.TempDir()
			behaviorTestClip(t, filepath.Join(dir, "index.m3u8"),
				"-f", "lavfi", "-i", "testsrc2=size=96x54:rate=10:duration=24",
				"-c:v", "libx264", "-g", "20", "-sc_threshold", "0", "-hls_time", "2",
				"-hls_list_size", "0", "-hls_playlist_type", "vod")
			var unauthorized, lastSegment atomic.Int32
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
				URL: srv.URL + "/play", HLS: preload, DirectStream: true,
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
			frames := make(chan *model.Thumbnail, 1)
			if !c.RequestTimelineThumbnail(context.Background(), snap.PlaybackGeneration, 21, func(thumb *model.Thumbnail) { frames <- thumb }) {
				t.Fatal("seekable HLS preview request rejected")
			}
			select {
			case thumb := <-frames:
				if thumb == nil || thumb.Width == 0 || len(thumb.RGBA) == 0 || thumb.RealTime != 21 {
					t.Fatal("expected a decoded frame at the requested time")
				}
			case <-time.After(8 * time.Second):
				t.Fatal("preview frame did not arrive")
			}
			if lastSegment.Load() == 0 || unauthorized.Load() != 0 {
				t.Fatalf("wanted a seek into the authenticated stream, late segment requests=%d unauthorized=%d", lastSegment.Load(), unauthorized.Load())
			}
		})
	}
}
