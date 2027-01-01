package hls

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nexmoe/BeePlayer/internal/logger"
)

func TestAdFilterSession(t *testing.T) {
	const original = adHeader + adFirst + adInsert + adLast
	var ads, media atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/single.m3u8":
			fmt.Fprintln(w, "#EXTM3U\n#EXT-X-STREAM-INF:BANDWIDTH=900000\nprogram/list.m3u8")
		case "/multi.m3u8":
			fmt.Fprintln(w, "#EXTM3U\n#EXT-X-STREAM-INF:BANDWIDTH=900000\nprogram/list.m3u8\n#EXT-X-STREAM-INF:BANDWIDTH=800000\nother/list.m3u8")
		case "/matched.m3u8":
			fmt.Fprintln(w, "#EXTM3U\n#EXT-X-STREAM-INF:BANDWIDTH=900000\nprogram/list.m3u8\n#EXT-X-STREAM-INF:BANDWIDTH=800000\nlow/list.m3u8")
		case "/other/list.m3u8":
			fmt.Fprint(w, strings.Replace(original, "#EXTINF:45,", "#EXTINF:43,", 1))
		case "/program/list.m3u8", "/low/list.m3u8":
			fmt.Fprint(w, original)
		case "/insert/ad.ts":
			ads.Add(1)
			http.Error(w, "unexpected ad request", 500)
		default:
			media.Add(1)
			fmt.Fprint(w, r.URL.Path)
		}
	}))
	defer srv.Close()
	rules := &AdFilter{AdPaths: []string{"/insert/"}}
	cache := SharedDiskCache(t.TempDir(), 1<<20, nil)
	for _, file := range []string{"/program/list.m3u8", "/single.m3u8", "/multi.m3u8", "/matched.m3u8"} {
		t.Run(file, func(t *testing.T) {
			opts := Options{AdFilter: rules, DisablePrefetch: true, Cache: cache}
			before := media.Load()
			WarmFirst(t.Context(), srv.URL+file, opts)
			s, err := Open(t.Context(), srv.URL+file, opts)
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			if s.opts.Cache != nil || s.Stats().Target != 1 || media.Load() != before {
				t.Fatal("filtering enabled speculative transfers")
			}
			list := playlistURLs(t, s.URL)
			if file == "/matched.m3u8" {
				if len(list) != 2 || s.TimelineID == [32]byte{} {
					t.Fatal("matching variants left unverified")
				}
				for i, child := range list {
					parts := playlistURLs(t, child)
					if len(parts) != 2 || !strings.Contains(parts[1], fmt.Sprintf("/%d/1.ts", i)) {
						t.Fatal("matched variants lost a splice or shared a segment index")
					}
				}
				return
			}
			if file == "/multi.m3u8" {
				if len(list) != 2 || s.TimelineID != [32]byte{} {
					t.Fatal("unverified variants merged")
				}
				for _, child := range list {
					if len(playlistURLs(t, child)) != 3 {
						t.Fatal("variant edited independently")
					}
				}
				return
			}
			if file == "/single.m3u8" {
				list = playlistURLs(t, list[0])
			}
			if len(list) != 2 || readBody(list[0]) != "/program/a.ts" || media.Load() != before+1 {
				t.Fatal("invalid or speculative segment request")
			}
			s.Update(1, 3, false)
			if readBody(list[1]) != "/program/b.ts" || media.Load() != before+2 || ads.Load() != 0 || s.Stats().Target != 1 {
				t.Fatal("wrong segment after seek")
			}
			p := s.variants[0].media
			u, _ := url.Parse(srv.URL + "/program/list.m3u8")
			result := FilterPlaylist(strings.TrimSpace(original), u, rules)
			if s.TimelineID != result.TimelineID() || !slices.Equal(p.durations, []float64{45, 45}) ||
				p.cacheIdentity == cacheIdentity(strings.TrimSpace(original), u) || p.cacheIdentity != cacheIdentity(result.Text, u) {
				t.Fatal("identity or durations computed before filtering")
			}
			body := string(p.body)
			if strings.Contains(body, "confidential") || strings.Contains(body, srv.URL) || strings.Count(body, adCut) != 1 {
				t.Fatal("leaked private URL or lost discontinuity")
			}
		})
	}
}

func TestFilteredManifestAccess(t *testing.T) {
	for _, tc := range []struct{ name, block string }{
		{"removed uri", adInsert},
		{"encrypted before removed uri", "#EXT-X-KEY:METHOD=AES-128,URI=\"key\"\n" + adInsert},
		{"key", "#EXT-X-KEY:METHOD=AES-128,URI=\"/insert/key\"\n"},
		{"malformed key", "#EXT-X-KEY:METHOD=AES-128,URI=/insert/key\n"},
		{"external subtitle", "#EXT-X-MEDIA:TYPE=SUBTITLES,URI=\"/insert/sub.m3u8\"\n"},
		{"invalid path", "../insert/not-allowed.ts\n"},
		{"redirect", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if tc.block == "" {
					http.Redirect(w, r, "/insert/movie.m3u8", 302)
					return
				}
				fmt.Fprint(w, adHeader+adFirst+tc.block+adLast)
			}))
			defer srv.Close()
			s, err := Open(t.Context(), srv.URL+"/program/film.m3u8", Options{
				AllowsURL: func(raw string) bool { return strings.HasPrefix(raw, srv.URL+"/program/") },
				AdFilter:  &AdFilter{AdPaths: []string{"/insert/"}},
			})
			if s != nil {
				s.Close()
			}
			if err != ErrDenied {
				t.Fatalf("denied URL eligible for native fallback: %v", err)
			}
		})
	}
}

func TestFilterSessionShutdownAndDiagnostics(t *testing.T) {
	var reported atomic.Int32
	unsubscribe := logger.Default().Subscribe(func(e logger.Entry) {
		if !strings.Contains(e.Message, "HLS adFilter") {
			return
		}
		if strings.Contains(e.Message, "private") || strings.Contains(e.Message, "confidential") || strings.Contains(e.Message, "http") {
			t.Error("filter diagnostics leaked credentials or URLs")
		}
		if strings.Contains(e.Message, "removedSegments=1") && strings.Contains(e.Message, "evidence=[path]") {
			reported.Add(1)
		}
	})
	defer unsubscribe()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, adHeader+adFirst+adInsert+adLast)
	}))
	defer srv.Close()
	for range 10 {
		s, err := Open(t.Context(), srv.URL+"/program/film.m3u8?signature=private", Options{AdFilter: &AdFilter{AdPaths: []string{"/insert/"}}})
		if err != nil {
			t.Fatal(err)
		}
		playlistURLs(t, s.URL)
		s.Close()
		select {
		case <-s.ctx.Done():
		case <-time.After(time.Second):
			t.Fatal("session was not canceled")
		}
		if resp, err := http.Get(s.URL); err == nil {
			resp.Body.Close()
			t.Fatal("session listener still accepting requests after shutdown")
		}
	}
	if reported.Load() != 10 {
		t.Fatalf("incomplete filter diagnostics: %d", reported.Load())
	}
}
