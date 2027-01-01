package hls

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// Surface: the session rate limit consumed by the desktop MCP endpoint.
func TestSessionNetworkLimit(t *testing.T) {
	t.Run("user imposes one temporary budget on parallel HLS transfers and clears it without restarting", func(t *testing.T) {
		// Given two segments whose combined size takes one second at 128 KiB/s.
		payload := strings.Repeat("a", 64<<10)
		origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/stream.m3u8" {
				fmt.Fprint(w, "#EXTM3U\n#EXTINF:2,\na.ts\n#EXTINF:2,\nb.ts\n#EXT-X-ENDLIST\n")
				return
			}
			fmt.Fprint(w, payload)
		}))
		defer origin.Close()
		s, err := Open(t.Context(), origin.URL+"/stream.m3u8", Options{})
		if err != nil {
			t.Fatal(err)
		}
		defer s.Close()
		list := playlistURLs(t, s.URL)
		// When an agent limits the stream and reads two segments that share a prefetch window.
		s.LimitNetwork(128 << 10)
		start := time.Now()
		for _, url := range list {
			if readBody(url) != payload {
				t.Fatal("limited download was incomplete")
			}
		}
		elapsed := time.Since(start)
		if elapsed < 980*time.Millisecond || elapsed > 4*time.Second {
			t.Fatalf("shared limit did not pace transfers: %s", elapsed)
		}
		// Then resetting the limit leaves the same session usable without a stale delay.
		s.LimitNetwork(0)
		if s.NetworkLimit() != 0 || readBody(list[0]) != payload {
			t.Fatal("failed to release the diagnostic limit")
		}
	})
}
