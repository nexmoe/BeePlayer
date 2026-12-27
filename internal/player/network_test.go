package player

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"
)

// Surface: native playback
func TestNetworkPlayback(t *testing.T) {
	t.Run("user sees live download speed and no stale rate after switching to local playback", func(t *testing.T) {
		// Given a remote stream with a sustained rate and a local copy.
		m := behaviorTestManager(t)
		dir := t.TempDir()
		file := behaviorTestClip(t, filepath.Join(dir, "rate.wav"), "-f", "lavfi", "-i", "sine=d=120")
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.ServeFile(&pacedWriter{ResponseWriter: w, done: r.Context().Done()}, r, file)
		}))
		defer srv.Close()
		c := m.NewPlayerCoreWithOptions(map[string]string{"vo": "null", "ao": "null", "cache": "yes", "cache-pause": "no"})
		defer c.Shutdown()
		// When the remote file begins playing.
		if err := c.Open(srv.URL + "/rate.wav"); err != nil {
			t.Fatal(err)
		}
		// Then the measured rate is positive and is cleared immediately on a local open.
		waitBehavior(t, c, func(s Snapshot) bool { return s.IsNetworkResource && s.CacheSpeed > 0 })
		if err := c.Open(file); err != nil {
			t.Fatal(err)
		}
		if s := c.Info.Snapshot(); s.IsNetworkResource || s.CacheSpeed != 0 {
			t.Fatalf("local playback reports %d B/s", s.CacheSpeed)
		}
	})
}

// Pace the HTTP payload so mpv can sample throughput before reaching EOF.
type pacedWriter struct {
	http.ResponseWriter
	done <-chan struct{}
}

func (w *pacedWriter) Write(p []byte) (int, error) {
	select {
	case <-w.done:
		return 0, http.ErrAbortHandler
	case <-time.After(time.Second / 30):
		return w.ResponseWriter.Write(p)
	}
}
