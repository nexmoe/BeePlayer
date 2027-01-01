package hls

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// Surface: HTTP playlist and segment requests. A real origin holds the first
// segment until all three lookahead requests have reached it concurrently.
func TestParallelVOD(t *testing.T) {
	t.Run("user receives a playable segment even when later segments are blocked and a seek cancels old work", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
		defer cancel()
		started := make(chan string, 20)
		stopped := make(chan string, 20)
		release := make(chan struct{})
		// Given a signed master and a relative media playlist.
		origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("Authorization") != "Bearer media" || r.URL.Query().Get("key") != "private" {
				http.Error(w, "denied", 403)
				return
			}
			switch r.URL.Path {
			case "/master.m3u8":
				fmt.Fprint(w, "#EXTM3U\n#EXT-X-STREAM-INF:BANDWIDTH=900000\nmedia/list.m3u8?key=private\n")
			case "/media/list.m3u8":
				fmt.Fprintln(w, "#EXTM3U\n#EXT-X-TARGETDURATION:4")
				for i := range 9 {
					fmt.Fprintf(w, "#EXTINF:4,\n%d.ts?key=private\n", i)
				}
				fmt.Fprintln(w, "#EXT-X-ENDLIST")
			default:
				started <- r.URL.Path
				switch r.URL.Path {
				case "/media/0.ts":
					select {
					case <-release:
					case <-r.Context().Done():
						return
					}
				case "/media/1.ts", "/media/2.ts", "/media/3.ts":
					<-r.Context().Done()
					stopped <- r.URL.Path
					return
				}
				fmt.Fprint(w, "segment "+r.URL.Path)
			}
		}))
		defer origin.Close()
		session, err := Open(ctx, origin.URL+"/master.m3u8?key=private", Options{Headers: http.Header{"Authorization": {"Bearer media"}}})
		if err != nil {
			t.Fatal(err)
		}
		defer session.Close()
		list := playlistURLs(t, session.URL)
		if len(list) == 1 {
			list = playlistURLs(t, list[0])
		}
		if len(list) != 9 {
			t.Fatalf("got %d segments", len(list))
		}
		// When the first segment is requested.
		first := make(chan string, 1)
		go func() { first <- readBody(list[0]) }()
		waitSet := func(ch chan string, ids ...int) {
			t.Helper()
			want := map[string]bool{}
			for _, id := range ids {
				want[fmt.Sprintf("/media/%d.ts", id)] = true
			}
			for len(want) > 0 {
				select {
				case name := <-ch:
					if !want[name] {
						t.Fatalf("unexpected segment %s, pending %v", name, want)
					}
					delete(want, name)
				case <-ctx.Done():
					t.Fatalf("missing parallel requests or cancellations: %v", want)
				}
			}
		}
		waitSet(started, 0, 1, 2, 3)
		close(release)
		// Then the current segment streams without waiting on future ones.
		if got := <-first; got != "segment /media/0.ts" {
			t.Fatalf("first segment: %q", got)
		}
		if got := readBody(list[8]); got != "segment /media/8.ts" {
			t.Fatalf("seek: %q", got)
		}
		waitSet(stopped, 1, 2, 3)
		session.Close()
		if got := readBody(list[8]); got != "" {
			t.Fatal("session remained accessible")
		}
	})
}

func readBody(raw string) string {
	client := http.Client{Timeout: 6 * time.Second}
	resp, err := client.Get(raw)
	if err != nil {
		return ""
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(resp.Body)
	return string(data)
}

func playlistURLs(t *testing.T, raw string) []string {
	t.Helper()
	body := readBody(raw)
	if !strings.HasPrefix(body, "#EXTM3U") || strings.Contains(body, "private") {
		t.Fatal("invalid or exposed playlist")
	}
	base, _ := url.Parse(raw)
	var locations []string
	for line := range strings.SplitSeq(body, "\n") {
		if line != "" && line[0] != '#' {
			u, err := base.Parse(line)
			if err != nil || u.Host != base.Host {
				t.Fatal("playlist escaped the private session")
			}
			locations = append(locations, u.String())
		}
	}
	return locations
}

// Surface: loopback playback HTTP, including cached byte ranges and signed URLs.
func TestPrefetchPlayback(t *testing.T) {
	t.Run("user can request a range from a prefetched segment and recover from a failed prefetch", func(t *testing.T) {
		// Given a VOD with a separate initialization segment, rotated keys
		// and a transient origin failure on the third segment.
		var hit, retry, keys atomic.Int32
		origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/stream.m3u8":
				fmt.Fprint(w, "#EXTM3U\n#EXT-X-MAP:URI=\"init.mp4\"\n#EXT-X-KEY:METHOD=AES-128,URI=\"first.key?token=private\"\n#EXTINF:3,\n0.m4s\n#EXTINF:3,\n1.m4s\n#EXT-X-KEY:METHOD=AES-128,URI=\"next.key\",IV=0x01\n#EXTINF:3,\n2.m4s\n#EXT-X-ENDLIST\n")
			case "/1.m4s":
				hit.Add(1)
				fmt.Fprint(w, "0123456789")
			case "/2.m4s":
				if retry.Add(1) == 1 {
					http.Error(w, "unavailable", 503)
					return
				}
				fmt.Fprint(w, "ok")
			case "/first.key", "/next.key":
				keys.Add(1)
				fmt.Fprint(w, "on demand")
			default:
				fmt.Fprint(w, "fixture")
			}
		}))
		defer origin.Close()
		session, err := Open(t.Context(), origin.URL+"/stream.m3u8", Options{})
		if err != nil {
			t.Fatal(err)
		}
		defer session.Close()
		body := readBody(session.URL)
		if !strings.Contains(body, `1.key",IV=0x01`) || !strings.Contains(body, "init.mp4") || strings.Contains(body, "private") {
			t.Fatal("attribute rewrite lost native playlist metadata")
		}
		list := playlistURLs(t, session.URL)
		// When the player starts, then reads just part of the next segment.
		if len(list) != 3 || readBody(list[0]) != "fixture" {
			t.Fatal("initial request failed")
		}
		req, err := http.NewRequestWithContext(t.Context(), "GET", list[1], nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Range", "bytes=2-5")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		data, err := io.ReadAll(resp.Body)
		// Then the prefetched bytes are reused and a failed request is retried on demand.
		if err != nil || resp.StatusCode != 206 || string(data) != "2345" || hit.Load() != 1 {
			t.Fatalf("range %q status %d, requests %d, error %v", data, resp.StatusCode, hit.Load(), err)
		}
		if readBody(list[2]) != "ok" || retry.Load() != 2 || keys.Load() != 0 {
			t.Fatal("unexpected retry or speculative key request")
		}
	})
}

func TestPlaylistFallback(t *testing.T) {
	for _, tc := range []struct{ name, text string }{
		{"live", "#EXTINF:2,\npart.ts"},
		{"byte range", "#EXT-X-BYTERANGE:50@0\npart.ts\n#EXT-X-ENDLIST"},
		{"alternate audio", "#EXT-X-MEDIA:TYPE=AUDIO,URI=\"audio.m3u8\"\n#EXT-X-STREAM-INF:BANDWIDTH=1200\nmovie.m3u8"},
		{"blocked segment", "#EXTINF:2,\nhttps://blocked.invalid/p.ts\n#EXT-X-ENDLIST"},
		{"blocked key", "#EXT-X-KEY:METHOD=AES-128,URI=\"https://blocked.invalid/a.key\"\npart.ts\n#EXT-X-ENDLIST"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Given a playlist outside the supported VOD subset or plugin access policy.
			origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fmt.Fprintln(w, "#EXTM3U\n"+tc.text) }))
			defer origin.Close()
			// When preparing the stream, no local playback URL should replace it.
			s, err := Open(t.Context(), origin.URL+"/index.m3u8", Options{AllowsURL: func(raw string) bool { return strings.HasPrefix(raw, origin.URL+"/") }})
			if s != nil {
				s.Close()
			}
			if err != ErrUnsupported || s != nil {
				t.Fatal("unexpected prefetch session")
			}
		})
	}
}

func TestPlaylistRequestPolicy(t *testing.T) {
	t.Run("user credentials remain on the original host across a segment redirect", func(t *testing.T) {
		// Given a signed origin and a separate CDN with no need for credentials.
		cdn := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			for _, name := range []string{"Cookie", "Authorization", "Referer", "X-Private"} {
				if r.Header.Get(name) != "" {
					t.Errorf("forwarded %s across origins", name)
				}
			}
			fmt.Fprint(w, "segment")
		}))
		defer cdn.Close()
		origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("Authorization") != "Bearer fixture" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			if r.URL.Path == "/film.m3u8" {
				fmt.Fprint(w, "#EXTM3U\n#EXTINF:4,\nsegment.ts\n#EXT-X-ENDLIST\n")
				return
			}
			http.Redirect(w, r, cdn.URL+"/segment.ts", http.StatusFound)
		}))
		defer origin.Close()
		headers := http.Header{"Cookie": {"sid=fixture"}, "Authorization": {"Bearer fixture"}, "Referer": {origin.URL}, "X-Private": {"fixture"}}
		for _, allowCDN := range []bool{true, false} {
			// When following a redirect, repeat the plugin's URL checks.
			session, err := Open(t.Context(), origin.URL+"/film.m3u8", Options{Headers: headers, AllowsURL: func(raw string) bool {
				return strings.HasPrefix(raw, origin.URL+"/") || allowCDN && strings.HasPrefix(raw, cdn.URL+"/")
			}})
			if err != nil {
				t.Fatal(err)
			}
			defer session.Close()
			// Then the segment can arrive only from an allowed CDN.
			got := readBody(playlistURLs(t, session.URL)[0])
			if (got == "segment") != allowCDN {
				t.Fatalf("unexpected redirect result, allowed=%v", allowCDN)
			}
		}
	})
}
