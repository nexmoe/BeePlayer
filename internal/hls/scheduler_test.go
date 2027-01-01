package hls

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// Surface: real loopback HLS playback against an HTTP origin.
func TestSegmentRecovery(t *testing.T) {
	t.Run("user can play a segment with a slow first body byte", func(t *testing.T) {
		var attempts atomic.Int32
		origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/movie.m3u8" {
				fmt.Fprint(w, "#EXTM3U\n#EXTINF:4,\nmedia.ts\n#EXT-X-ENDLIST\n")
				return
			}
			if attempts.Add(1) == 1 {
				w.(http.Flusher).Flush()
				select {
				case <-time.After(idleLimit + 300*time.Millisecond):
				case <-r.Context().Done():
					return
				}
			}
			fmt.Fprint(w, "ready")
		}))
		defer origin.Close()
		s, err := Open(t.Context(), origin.URL+"/movie.m3u8", Options{})
		if err != nil {
			t.Fatal(err)
		}
		defer s.Close()
		if got := readBody(playlistURLs(t, s.URL)[0]); got != "ready" || attempts.Load() != 1 {
			t.Fatalf("got %q in %d requests, want one request", got, attempts.Load())
		}
	})
	t.Run("user can recover from repeated server errors while prefetch backs off", func(t *testing.T) {
		var attempts atomic.Int32
		started, stopped := make(chan struct{}, 3), make(chan struct{}, 3)
		origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/movie.m3u8":
				fmt.Fprint(w, "#EXTM3U\n#EXTINF:4,\n0.ts\n#EXTINF:4,\n1.ts\n#EXTINF:4,\n2.ts\n#EXTINF:4,\n3.ts\n#EXT-X-ENDLIST\n")
			case "/0.ts":
				switch attempts.Add(1) {
				case 1:
					for range 3 {
						select {
						case <-started:
						case <-r.Context().Done():
							return
						}
					}
					w.WriteHeader(http.StatusInternalServerError)
				case 2:
					w.WriteHeader(http.StatusBadGateway)
				case 3:
					w.WriteHeader(http.StatusServiceUnavailable)
				default:
					fmt.Fprint(w, "ready")
				}
			default:
				started <- struct{}{}
				<-r.Context().Done()
				stopped <- struct{}{}
			}
		}))
		defer origin.Close()
		s, err := Open(t.Context(), origin.URL+"/movie.m3u8", Options{})
		if err != nil {
			t.Fatal(err)
		}
		defer s.Close()
		if got := readBody(playlistURLs(t, s.URL)[0]); got != "ready" {
			t.Fatalf("segment did not recover: %q", got)
		}
		s.Update(0, 1.25, false)
		if stats := s.Stats(); stats.Retries != 3 || stats.Target != 1 {
			t.Fatalf("want three retries and a foreground-only target, got %+v", stats)
		}
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()
		for range 3 {
			select {
			case <-stopped:
			case <-ctx.Done():
				t.Fatal("unfinished prefetch was not canceled")
			}
		}
	})
	t.Run("user can play a segment even if the first response stops midway", func(t *testing.T) {
		// Given a VOD whose first transfer breaks after a partial body.
		var online atomic.Bool
		origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/movie.m3u8" {
				fmt.Fprint(w, "#EXTM3U\n#EXTINF:4,\nmedia.ts\n#EXT-X-ENDLIST\n")
				return
			}
			w.Header().Set("Content-Length", "12")
			if !online.Swap(true) {
				fmt.Fprint(w, "start")
				return
			}
			fmt.Fprint(w, "start-finish")
		}))
		defer origin.Close()
		session, err := Open(t.Context(), origin.URL+"/movie.m3u8", Options{})
		if err != nil {
			t.Fatal(err)
		}
		defer session.Close()
		// When the first segment is requested.
		got := readBody(playlistURLs(t, session.URL)[0])
		// Then the returned segment is complete, never a concatenation of two partial responses.
		if got != "start-finish" {
			t.Fatalf("incomplete segment %q", got)
		}
		if rate := session.Stats().MediaBitrate; rate != 24 {
			t.Fatalf("12 bytes over 4 seconds, got %d bit/s", rate)
		}
	})
	t.Run("user can resume before the remote timeout when a segment stops receiving data", func(t *testing.T) {
		// Given a previously available segment from a VOD that stops mid-body.
		var stopped atomic.Bool
		origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/index.m3u8" {
				fmt.Fprint(w, "#EXTM3U\n#EXTINF:3,\na.ts\n#EXT-X-ENDLIST\n")
				return
			}
			if !stopped.Swap(true) {
				fmt.Fprint(w, "partial")
				w.(http.Flusher).Flush()
				<-r.Context().Done()
				return
			}
			fmt.Fprint(w, "ready")
		}))
		defer origin.Close()
		s, err := Open(t.Context(), origin.URL+"/index.m3u8", Options{})
		if err != nil {
			t.Fatal(err)
		}
		defer s.Close()
		// When the player requests this segment on a bounded play deadline.
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()
		req, err := http.NewRequestWithContext(ctx, "GET", playlistURLs(t, s.URL)[0], nil)
		if err != nil {
			t.Fatal(err)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		data, err := io.ReadAll(resp.Body)
		// Then the connection recovers without exposing the incomplete first body.
		if err != nil || strings.TrimSpace(string(data)) != "ready" {
			t.Fatalf("response %q: %v", data, err)
		}
	})
}

func TestAdaptiveWindow(t *testing.T) {
	t.Run("user can pause to increase read ahead and resume without overloading an origin", func(t *testing.T) {
		// Given a finite playlist with a limited origin and enough segments to observe parallelism.
		started, stopped := make(chan string, 20), make(chan string, 20)
		origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/film.m3u8":
				fmt.Fprintln(w, "#EXTM3U")
				for i := range 9 {
					fmt.Fprintf(w, "#EXTINF:3,\n%d.ts\n", i)
				}
				fmt.Fprintln(w, "#EXT-X-ENDLIST")
			case "/0.ts":
				fmt.Fprint(w, "first")
			case "/8.ts":
				w.Header().Set("Retry-After", "5")
				w.WriteHeader(http.StatusTooManyRequests)
			default:
				started <- r.URL.Path
				<-r.Context().Done()
				stopped <- r.URL.Path
			}
		}))
		defer origin.Close()
		s, err := Open(t.Context(), origin.URL+"/film.m3u8", Options{})
		if err != nil {
			t.Fatal(err)
		}
		defer s.Close()
		list := playlistURLs(t, s.URL)
		await := func(events chan string, want int) {
			t.Helper()
			ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
			defer cancel()
			for i := range want {
				select {
				case <-events:
				case <-ctx.Done():
					t.Fatalf("saw %d of %d transfers", i, want)
				}
			}
		}
		// When the user pauses, then resumes with a full reserve.
		s.Update(158, 1, true)
		if got := readBody(list[0]); got != "first" {
			t.Fatal(got)
		}
		await(started, 5)
		s.Update(158, 1, false)
		await(stopped, 4)
		// Then the window shrinks; a subsequent limit response suspends all speculation.
		if got := s.Stats().Target; got != 2 {
			t.Fatalf("healthy target %d", got)
		}
		s.Update(8, 2, false)
		if got := s.Stats().Target; got != 6 {
			t.Fatalf("falling reserve target %d", got)
		}
		if got := readBody(list[8]); got != "" {
			t.Fatal("unexpected media on rate limit")
		}
		s.Update(4, 2, true)
		if stats := s.Stats(); stats.Target != 1 || stats.Retries != 0 {
			t.Fatalf("rate limit ignored %+v", stats)
		}
	})
}

func TestAdaptiveRendition(t *testing.T) {
	for _, row := range []struct {
		name            string
		off, misaligned bool
	}{
		{"user can raise quality with a healthy reserve and lower it on a falling reserve", false, false},
		{"user plays the original renditions when manual quality is selected", true, false},
		{"user avoids a switch to the wrong timeline", false, true},
	} {
		t.Run(row.name, func(t *testing.T) {
			// Given a master offering independent transport streams at two bitrates.
			origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/master.m3u8":
					fmt.Fprintln(w, "#EXTM3U\n#EXT-X-INDEPENDENT-SEGMENTS")
					for i, id := range []string{"lo", "hi"} {
						fmt.Fprintf(w, "#EXT-X-STREAM-INF:BANDWIDTH=%d,CODECS=\"avc1.42e01f,mp4a.40.2\"\n/%s/index.m3u8\n", (i+1)*300000, id)
					}
				case "/lo/index.m3u8", "/hi/index.m3u8":
					fmt.Fprintln(w, "#EXTM3U")
					if row.misaligned && strings.Contains(r.URL.Path, "/hi/") {
						fmt.Fprintln(w, "#EXT-X-MEDIA-SEQUENCE:10")
					}
					for i := range 18 {
						fmt.Fprintf(w, "#EXTINF:4.00,\n%d.ts\n", i)
					}
					fmt.Fprintln(w, "#EXT-X-ENDLIST")
				default:
					fmt.Fprint(w, r.URL.Path, strings.Repeat(".", 64<<10))
				}
			}))
			defer origin.Close()
			s, err := Open(t.Context(), origin.URL+"/master.m3u8", Options{DisableABR: row.off})
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			// When the user plays the item with a healthy buffer.
			list := playlistURLs(t, s.URL)
			s.Update(160, 1, false)
			if row.off || row.misaligned {
				// Then the original alternatives remain distinct, with no automatic switch.
				if len(list) != 2 || s.Stats().Bitrate != 0 {
					t.Fatal("unsafe or unwanted ladder")
				}
				return
			}
			if len(list) != 18 {
				t.Fatal("compatible variants not exposed as a single stream")
			}
			high := false
			for i := range 10 {
				got := readBody(list[i])
				if !strings.HasPrefix(got, fmt.Sprintf("/lo/%d.ts", i)) && !strings.HasPrefix(got, fmt.Sprintf("/hi/%d.ts", i)) {
					t.Fatalf("segment %d did not match the requested time", i)
				}
				high = high || strings.HasPrefix(got, "/hi/")
			}
			// Then higher quality was delivered, but a falling buffer triggers a timely reduction.
			if !high || s.Stats().Bitrate != 600000 {
				t.Fatalf("no healthy upgrade: %+v", s.Stats())
			}
			s.Update(5, 2, false)
			if got := readBody(list[10]); !strings.HasPrefix(got, "/lo/10.ts") || s.Stats().Switches != 2 {
				t.Fatalf("quality did not fall in time: %+v", s.Stats())
			}
		})
	}
}

func TestSegmentMirror(t *testing.T) {
	t.Run("user receives the same segment from a mirror and the stuck transfer is cancelled", func(t *testing.T) {
		// Given equivalent streams with a stalled origin and a working mirror.
		stopped := make(chan struct{}, 1)
		origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/master.m3u8":
				fmt.Fprintln(w, "#EXTM3U\n#EXT-X-INDEPENDENT-SEGMENTS")
				for _, id := range []string{"primary", "mirror"} {
					fmt.Fprintf(w, "#EXT-X-STREAM-INF:BANDWIDTH=600000,CODECS=\"avc1.42e01f,mp4a.40.2\"\n/%s/index.m3u8\n", id)
				}
			case "/primary/index.m3u8", "/mirror/index.m3u8":
				fmt.Fprintln(w, "#EXTM3U\n#EXTINF:4,\n0.ts\n#EXT-X-ENDLIST")
			case "/primary/0.ts":
				<-r.Context().Done()
				stopped <- struct{}{}
			case "/mirror/0.ts":
				fmt.Fprint(w, "mirror")
			}
		}))
		defer origin.Close()
		s, err := Open(t.Context(), origin.URL+"/master.m3u8", Options{})
		if err != nil {
			t.Fatal(err)
		}
		defer s.Close()
		// When the player is waiting for the first segment.
		got := readBody(playlistURLs(t, s.URL)[0])
		// Then the mirror serves it and no additional request is necessary.
		if got != "mirror" || s.Stats().Retries != 1 {
			t.Fatalf("got %q %+v", got, s.Stats())
		}
		select {
		case <-stopped:
		case <-time.After(time.Second):
			t.Fatal("loser was not canceled")
		}
	})
}

func TestProgressiveHLSStartup(t *testing.T) {
	t.Run("user can decode the beginning of the first segment while its tail is still in transit", func(t *testing.T) {
		// Given a remote single-bitrate segment with a fast prefix and a stalled tail.
		release := make(chan struct{})
		origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/index.m3u8" {
				fmt.Fprint(w, "#EXTM3U\n#EXTINF:8,\nclip.ts\n#EXT-X-ENDLIST\n")
				return
			}
			w.Header().Set("Content-Length", "131072")
			fmt.Fprint(w, strings.Repeat("a", 64<<10))
			w.(http.Flusher).Flush()
			select {
			case <-release:
			case <-r.Context().Done():
				return
			}
			fmt.Fprint(w, strings.Repeat("b", 64<<10))
		}))
		defer origin.Close()
		s, err := Open(t.Context(), origin.URL+"/index.m3u8", Options{})
		if err != nil {
			t.Fatal(err)
		}
		defer s.Close()
		// When the demuxer asks for the beginning without an explicit end offset.
		ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
		defer cancel()
		req, err := http.NewRequestWithContext(ctx, "GET", playlistURLs(t, s.URL)[0], nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Range", "bytes=0-")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		// Then the head arrives before the server releases the tail and the resulting body is exact.
		prefix := make([]byte, 4096)
		if _, err := io.ReadFull(resp.Body, prefix); err != nil || string(prefix) != strings.Repeat("a", len(prefix)) {
			t.Fatalf("prefix: %v", err)
		}
		close(release)
		body, err := io.ReadAll(resp.Body)
		if err != nil || resp.StatusCode != 206 || string(body) != strings.Repeat("a", 60<<10)+strings.Repeat("b", 64<<10) {
			t.Fatalf("body length=%d status=%d error=%v", len(body), resp.StatusCode, err)
		}
	})
}

func TestStartupDisconnect(t *testing.T) {
	for _, tc := range []struct {
		name    string
		prefix  string
		recover bool
	}{
		{"user recovers from an interrupted startup without replaying the first bytes", "a", true},
		{"user never receives a splice when an origin changes media during a retry", "c", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Given a complete first block, then a premature disconnect during playback.
			var available atomic.Bool
			prefix := strings.Repeat("a", 64<<10)
			tail := strings.Repeat("b", 64<<10)
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/master.m3u8" {
					fmt.Fprint(w, "#EXTM3U\n#EXTINF:5,\nstart.ts\n#EXT-X-ENDLIST\n")
					return
				}
				w.Header().Set("Content-Length", "131072")
				if !available.Swap(true) {
					fmt.Fprint(w, prefix)
					return
				}
				fmt.Fprint(w, strings.Repeat(tc.prefix, 64<<10)+tail)
			}))
			defer srv.Close()
			s, err := Open(t.Context(), srv.URL+"/master.m3u8", Options{})
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			// When the player receives a retry for this exact same segment.
			got := readBody(playlistURLs(t, s.URL)[0])
			// Then append bytes only if the entire already-visible prefix matches.
			want := prefix
			if tc.recover {
				want += tail
			}
			if got != want || s.Stats().Retries != 1 {
				t.Fatalf("received %d bytes, expected %d, %+v", len(got), len(want), s.Stats())
			}
		})
	}
}
