package player

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/hls"
)

func TestHLSFilterAccessDenied(t *testing.T) {
	m := behaviorTestManager(t)
	setBehaviorPref(t, m, config.KeyEnableCache, false)
	var loads, blocked atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/index.m3u8" {
			blocked.Add(1)
			http.Error(w, "forbidden", 403)
			return
		}
		loads.Add(1)
		fmt.Fprint(w, "#EXTM3U\n#EXT-X-TARGETDURATION:8\n#EXTINF:8,\nblocked.ts\n#EXT-X-ENDLIST\n")
	}))
	defer srv.Close()
	c := m.NewPlayerCoreWithOptions(map[string]string{"vo": "null", "ao": "null"})
	defer c.Shutdown()
	if err := c.Start(); err != nil {
		t.Fatal(err)
	}
	unloaded := make(chan struct{}, 1)
	if c.MPV.AddHook("filter-access", "on_unload", 10, func(done func()) {
		defer done()
		select {
		case unloaded <- struct{}{}:
		default:
		}
	}) == 0 {
		t.Fatal("cannot observe failed load")
	}
	err := c.OpenTrackedMedia(TrackedMedia{
		URL: srv.URL + "/index.m3u8", DirectStream: true, HLS: true, AdFilter: &hls.AdFilter{},
		AllowsStreamURL: func(raw string) bool { return strings.HasSuffix(raw, "/index.m3u8") },
	})
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-unloaded:
	case <-time.After(5 * time.Second):
		t.Fatal("denied playlist did not stop")
	}
	if loads.Load() != 1 || blocked.Load() != 0 {
		t.Fatalf("mpv retried denied source: %d loads, %d blocked requests", loads.Load(), blocked.Load())
	}
}
