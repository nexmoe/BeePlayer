package vfs

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/nexmoe/BeePlayer/internal/logger"
)

// Surface: provider contract and real HTTP. A single transfer at a time
// prevents the candidates competing for the bandwidth being measured.
func TestPluginPlaybackRoutes(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 6*time.Second)
	defer cancel()
	var mu sync.Mutex
	seen := map[string]bool{}
	active := 0
	cdn := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		site, name, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, "/"), "/")
		if r.Header.Get("Authorization") != "Bearer "+site {
			t.Error("shared credentials between sites")
			http.Error(w, "denied", 403)
			return
		}
		if name == "video.m3u8" {
			discontinuity := ""
			if site == "edit" {
				discontinuity = "#EXT-X-DISCONTINUITY\n"
			}
			duration := 10
			if site == "copy" {
				duration = 12
			}
			fmt.Fprintf(w, "#EXTM3U\n#EXTINF:10,\nfirst.ts\n%s#EXTINF:%d,\nsecond.ts\n#EXT-X-ENDLIST\n", discontinuity, duration)
			return
		}
		mu.Lock()
		seen[site+"/"+name] = true
		active++
		if active != 1 {
			t.Error("concurrent route measurements")
		}
		mu.Unlock()
		defer func() { mu.Lock(); active--; mu.Unlock() }()
		if site != "fast" {
			select {
			case <-time.After(75 * time.Millisecond):
			case <-r.Context().Done():
				return
			}
		}
		w.Header().Set("Content-Type", "video/mp2t")
		fmt.Fprint(w, strings.Repeat("x", 48<<10))
	}))
	defer cdn.Close()
	route := func(site, language, group string) PluginStream {
		return PluginStream{URL: cdn.URL + "/" + site + "/video.m3u8", SourceLabel: site, Language: language, SourceGroup: group, Headers: http.Header{"Authorization": {"Bearer " + site}, "Connection": {"bad"}}}
	}
	p, err := NewPluginSource(PluginSourceOptions{ID: "test", AllowsURL: func(raw string) bool { return strings.HasPrefix(raw, cdn.URL+"/") && !strings.Contains(raw, "blocked") }, List: func(context.Context, string) ([]Entry, error) { return nil, nil }, Stat: func(context.Context, string) (Entry, error) { return Entry{}, nil },
		ResolveStream: func(context.Context, string) (PluginStream, error) {
			stream := route("slow", "en", "episode-1")
			stream.Alternatives = []PluginStream{route("blocked", "en", "episode-1"), route("other", "ja", "episode-1"), route("next", "en", "episode-2"), route("fast", "en", "episode-1"), route("edit", "en", "episode-1"), route("copy", "en", "episode-1")}
			return stream, nil
		}})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	// Given matching and mismatched releases of the same episode.
	stream, err := p.ResolvePlaybackStream(ctx, "episode-1")
	if err != nil || len(stream.Alternatives) != 3 || stream.Alternatives[0].Headers.Get("Connection") != "" {
		t.Fatalf("unsafe candidate set or error: %d %v", len(stream.Alternatives), err)
	}
	if got := p.PreviewPlaybackSource(ctx, stream); got != "fast" {
		t.Fatalf("smart preview chose %q, want fast", got)
	}
	if len(p.routes.hosts) != 0 {
		t.Fatal("smart preview changed playback history")
	}
	// When the user opens automatic playback the fastest media wins, even
	// though another site is first in the manifest.
	routes := p.RankPlaybackRoutes(ctx, stream)
	if len(routes) != 2 || routes[0].Stream.SourceLabel != "fast" || routes[1].Stream.SourceLabel != "slow" {
		t.Fatalf("ranked %d sites, first %q", len(routes), routes[0].Stream.SourceLabel)
	}
	// Then only the matching timeline can be rechecked at the exact position.
	if got := p.RecoverPlaybackRoutes(ctx, routes, 13, 29); len(got) != 0 {
		t.Fatal("mismatched duration allowed")
	}
	got := p.RecoverPlaybackRoutes(ctx, routes, 13, 20)
	mu.Lock()
	defer mu.Unlock()
	if len(got) != 1 || got[0].Stream.SourceLabel != "slow" || !seen["slow/second.ts"] || len(seen) != 5 {
		t.Fatalf("probes: %v", seen)
	}
}

func TestMultiPointSelection(t *testing.T) {
	t.Run("user avoids a fast opening followed by an unreachable part of the same episode", func(t *testing.T) {
		// Given two otherwise equivalent editions. Only the opening is deliverable on the first CDN.
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if strings.HasSuffix(r.URL.Path, ".m3u8") {
				fmt.Fprintln(w, "#EXTM3U")
				for i := range 20 {
					fmt.Fprintf(w, "#EXTINF:6,\n%d.ts\n", i)
				}
				fmt.Fprintln(w, "#EXT-X-ENDLIST")
				return
			}
			if strings.HasPrefix(r.URL.Path, "/broken/") && !strings.HasSuffix(r.URL.Path, "/0.ts") {
				http.Error(w, "down", 503)
				return
			}
			if strings.HasPrefix(r.URL.Path, "/good/") {
				select {
				case <-r.Context().Done():
					return
				case <-time.After(45 * time.Millisecond):
				}
			}
			w.Header().Set("Content-Type", "video/mp2t")
			fmt.Fprint(w, strings.Repeat("z", 65536))
		}))
		defer srv.Close()
		route := func(site string) PluginStream {
			return PluginStream{URL: srv.URL + "/" + site + "/index.m3u8", SourceLabel: site, Language: "ja", SourceGroup: "series1-ep1", Direct: true}
		}
		stream := route("broken")
		stream.Alternatives = []PluginStream{route("good")}
		p, err := NewPluginSource(PluginSourceOptions{ID: "test", AllowsURL: func(raw string) bool { return strings.HasPrefix(raw, srv.URL+"/") }, List: func(context.Context, string) ([]Entry, error) { return nil, nil }, Stat: func(context.Context, string) (Entry, error) { return Entry{}, nil }, ResolveStream: func(context.Context, string) (PluginStream, error) { return stream, nil }})
		if err != nil {
			t.Fatal(err)
		}
		defer p.Close()
		// When asking for an automatic route.
		routes := p.RankPlaybackRoutes(t.Context(), stream)
		// Then the origin able to serve both the opening and later media wins.
		if len(routes) == 0 || routes[0].Stream.SourceLabel != "good" {
			t.Fatal("selected a fast but incomplete stream")
		}
	})
}

func TestSmartRouteQualityAndFluencyRanking(t *testing.T) {
	const mb = 1024 * 1024

	t.Run("user avoids a slower route with missing quality on a weak connection", func(t *testing.T) {
		// Given an encrypted playlist with no resolution and a faster HD choice.
		unknown := PlaybackRoute{score: 638194, TTFBMillis: 1021}
		hd := PlaybackRoute{height: 1080, score: 1576935, TTFBMillis: 210}
		// When neither has enough headroom for HD playback, the faster route wins.
		if comparePlaybackRoutes(hd, unknown) >= 0 {
			t.Fatal("missing resolution made the slower route appear fluent")
		}
	})

	// 1. Fluent 1080p beats faster 720p AND beats stuttering 4K (< 5 MB/s).
	routes := []PlaybackRoute{
		{Stream: PluginStream{SourceLabel: "4k-slow"}, height: 2160, score: 1.2 * mb, TTFBMillis: 40},
		{Stream: PluginStream{SourceLabel: "720p-fast"}, height: 720, score: 20 * mb, TTFBMillis: 20},
		{Stream: PluginStream{SourceLabel: "1080p-fluent"}, height: 1080, score: 5 * mb, TTFBMillis: 60},
	}
	if comparePlaybackRoutes(routes[2], routes[1]) >= 0 {
		t.Fatal("expected fluent 1080p to beat faster 720p")
	}
	if comparePlaybackRoutes(routes[2], routes[0]) >= 0 {
		t.Fatal("expected fluent 1080p to beat non-fluent 4K")
	}
	if comparePlaybackRoutes(routes[1], routes[0]) >= 0 {
		t.Fatal("expected fluent 720p to beat non-fluent 4K")
	}

	// 2. Fluent 4K (>= 5 MB/s) beats fluent 1080p.
	fluent4K := PlaybackRoute{Stream: PluginStream{SourceLabel: "4k-fluent"}, height: 2160, score: 8 * mb, TTFBMillis: 80}
	if comparePlaybackRoutes(fluent4K, routes[2]) >= 0 {
		t.Fatal("expected fluent 4K to beat fluent 1080p")
	}

	// 3. Same quality tier: faster download speed wins; within 15% speed tie, lower TTFB wins.
	hdFast := PlaybackRoute{Stream: PluginStream{SourceLabel: "1080p-faster"}, height: 1080, score: 12 * mb, TTFBMillis: 90}
	if comparePlaybackRoutes(hdFast, routes[2]) >= 0 {
		t.Fatal("expected faster 1080p (12 MB/s) to beat slower 1080p (5 MB/s)")
	}
	hdTieLowTTFB := PlaybackRoute{Stream: PluginStream{SourceLabel: "1080p-low-ttfb"}, height: 1080, score: 11 * mb, TTFBMillis: 25}
	if comparePlaybackRoutes(hdTieLowTTFB, hdFast) >= 0 {
		t.Fatal("expected lower TTFB to win within 15% speed tie")
	}

	// 4. When no route meets fluent threshold (poor network), fastest speed wins regardless of resolution.
	slow720 := PlaybackRoute{Stream: PluginStream{SourceLabel: "720p-ok"}, height: 720, score: 700 * 1024, TTFBMillis: 120}
	slow1080 := PlaybackRoute{Stream: PluginStream{SourceLabel: "1080p-slower"}, height: 1080, score: 400 * 1024, TTFBMillis: 80}
	if comparePlaybackRoutes(slow720, slow1080) >= 0 {
		t.Fatal("expected faster download speed to win when no route is fluent")
	}
}

func TestSlowSDRouteDoesNotCutOffSlowerStartingFastHDRoute(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/sd/index.m3u8":
			fmt.Fprintln(w, "#EXTM3U")
			fmt.Fprintln(w, "#EXT-X-STREAM-INF:BANDWIDTH=2000000,RESOLUTION=1280x544")
			fmt.Fprintln(w, "child.m3u8")
		case "/sd/child.m3u8":
			fmt.Fprintln(w, "#EXTM3U\n#EXTINF:10,\n0.ts\n#EXT-X-ENDLIST")
		case "/sd/0.ts":
			w.Header().Set("Content-Type", "video/mp2t")
			// Throttled transfer (~600 KiB/s over ~100ms) so it finishes early as a weak SD route.
			chunk := strings.Repeat("a", 32<<10)
			fmt.Fprint(w, chunk)
			if f, ok := w.(http.Flusher); ok {
				f.Flush()
			}
			time.Sleep(100 * time.Millisecond)
			fmt.Fprint(w, chunk)
		case "/hd/index.m3u8":
			// Simulate a slower 2-hop manifest handshake (1.2s total) followed by a fast CDN.
			time.Sleep(600 * time.Millisecond)
			fmt.Fprintln(w, "#EXTM3U")
			fmt.Fprintln(w, "#EXT-X-STREAM-INF:BANDWIDTH=3091000,RESOLUTION=1920x816")
			fmt.Fprintln(w, "child.m3u8")
		case "/hd/child.m3u8":
			time.Sleep(600 * time.Millisecond)
			fmt.Fprintln(w, "#EXTM3U\n#EXTINF:10,\n0.ts\n#EXT-X-ENDLIST")
		case "/hd/0.ts":
			w.Header().Set("Content-Type", "video/mp2t")
			fmt.Fprint(w, strings.Repeat("b", 256<<10))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	stream := PluginStream{
		URL:         srv.URL + "/sd/index.m3u8",
		SourceLabel: "U酷资源",
		Language:    "普通话",
		SourceGroup: "ep1",
		Direct:      true,
		Alternatives: []PluginStream{
			{URL: srv.URL + "/hd/index.m3u8", SourceLabel: "魔都资源", Language: "普通话", SourceGroup: "ep1", Direct: true},
		},
	}
	p, err := NewPluginSource(PluginSourceOptions{
		ID:            "test",
		AllowsURL:     func(raw string) bool { return strings.HasPrefix(raw, srv.URL+"/") },
		List:          func(context.Context, string) ([]Entry, error) { return nil, nil },
		Stat:          func(context.Context, string) (Entry, error) { return Entry{}, nil },
		ResolveStream: func(context.Context, string) (PluginStream, error) { return stream, nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()

	resolved, err := p.ResolvePlaybackStream(t.Context(), "ep1")
	if err != nil {
		t.Fatal(err)
	}
	if got := p.PreviewPlaybackSource(t.Context(), resolved); got != "魔都资源" {
		t.Fatalf("PreviewPlaybackSource chose %q, want 魔都资源", got)
	}
	routes := p.RankPlaybackRoutes(t.Context(), resolved)
	if len(routes) == 0 || routes[0].Stream.SourceLabel != "魔都资源" {
		t.Fatalf("RankPlaybackRoutes chose %+v, want 魔都资源", routes)
	}
}

func TestResolvePlaybackStreamPreservesDirectAndManyAlternatives(t *testing.T) {
	primary := PluginStream{
		URL:         "https://cdn.example/s0/index.m3u8",
		SourceLabel: "s0",
		Language:    "普通话",
		SourceGroup: "ep1",
		Direct:      true,
	}
	for i := 1; i <= 7; i++ {
		ext := "index.m3u8"
		if i == 7 {
			ext = "video.mp4"
		}
		primary.Alternatives = append(primary.Alternatives, PluginStream{
			URL:         fmt.Sprintf("https://cdn.example/s%d/%s", i, ext),
			SourceLabel: fmt.Sprintf("s%d", i),
			Language:    "普通话",
			SourceGroup: "ep1",
			Direct:      true,
		})
	}
	p, err := NewPluginSource(PluginSourceOptions{
		ID:            "test",
		AllowsURL:     func(raw string) bool { return strings.HasPrefix(raw, "https://cdn.example/") },
		List:          func(context.Context, string) ([]Entry, error) { return nil, nil },
		Stat:          func(context.Context, string) (Entry, error) { return Entry{}, nil },
		ResolveStream: func(context.Context, string) (PluginStream, error) { return primary, nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()

	got, err := p.ResolvePlaybackStream(t.Context(), "ep1")
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Alternatives) != 7 {
		t.Fatalf("expected all 7 alternatives (including direct mp4), got %d", len(got.Alternatives))
	}
}

type probeTransport func(*http.Request) (*http.Response, error)

func (f probeTransport) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

type probeReader func([]byte) (int, error)

func (f probeReader) Read(dst []byte) (int, error) { return f(dst) }

func TestSmartSegmentThroughput(t *testing.T) {
	log := logger.Default()
	defer log.SetEnabled(log.Enabled())
	log.SetEnabled(false)
	// Reproduce the displayed 74.1 KiB/s and 736 KiB/s with a controlled
	// transfer. Only the aggregate, not the individual timings, was logged.
	for _, tc := range []struct {
		name         string
		openingBytes int
		openingTime  time.Duration
		want         int64
	}{
		{"buffered intro does not count its handshake as transfer", 33388, 0, 736 << 10},
		{"two timed samples share one transfer clock", 64 << 10, 500 * time.Millisecond, (64 + 184) * 1024 * 4 / 3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				calls := 0
				client := &http.Client{Transport: probeTransport(func(req *http.Request) (*http.Response, error) {
					calls++
					reply := &http.Response{StatusCode: 200, Header: make(http.Header), Request: req}
					if req.URL.Path == "/index.m3u8" {
						reply.Body = io.NopCloser(strings.NewReader("#EXTM3U\n#EXTINF:30,\nopen.ts\n#EXTINF:60,\nmain.ts\n#EXT-X-ENDLIST\n"))
						return reply, nil
					}
					size, delay := 184<<10, 250*time.Millisecond
					if req.URL.Path == "/open.ts" {
						size, delay = tc.openingBytes, tc.openingTime
					}
					time.Sleep(440 * time.Millisecond)
					reply.ContentLength = int64(size)
					reply.Body = io.NopCloser(io.MultiReader(strings.NewReader("x"), probeReader(func(dst []byte) (int, error) {
						time.Sleep(delay)
						return min(len(dst), size-1), io.EOF
					})))
					return reply, nil
				})}
				source := &PluginSource{client: client, opts: PluginSourceOptions{AllowsURL: func(string) bool { return true }}}
				stream := PluginStream{URL: "https://example.org/index.m3u8", SourceLabel: "U酷资源"}
				_, got := source.ProbeStreamDetails(t.Context(), stream)
				if got.TTFBMillis != 440 || got.BytesPerSecond != tc.want {
					t.Fatalf("latency=%d ms throughput=%.1f KiB/s, want %.1f KiB/s", got.TTFBMillis, float64(got.BytesPerSecond)/1024, float64(tc.want)/1024)
				}
				if again := source.ProbeStreamNetwork(t.Context(), stream); again != got || calls != 3 {
					t.Fatalf("reopened menu changed sample or repeated probes: %+v calls=%d", again, calls)
				}
			})
		})
	}
}

func TestSmartFileSample(t *testing.T) {
	// Given a large progressive file, a segment, and a CDN that stalls
	// immediately after the initial transfer.
	body := make([]byte, 2<<20)
	copy(body[4:], "ftyp")
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", fmt.Sprint(len(body)))
		w.Header().Set("Content-Type", "application/octet-stream")
		switch r.URL.Path {
		case "/early-stall":
			w.Write(body[:64<<10])
			w.(http.Flusher).Flush()
			<-r.Context().Done()
		case "/stall":
			w.Write(body[:256<<10])
			w.(http.Flusher).Flush()
			<-r.Context().Done()
		case "/segment.ts":
			w.Write(make([]byte, 8))
			w.Write(body[8:])
		default:
			w.Write(body)
		}
	}))
	defer server.Close()
	source := &PluginSource{client: server.Client(), opts: PluginSourceOptions{AllowsURL: func(raw string) bool {
		return strings.HasPrefix(raw, server.URL+"/")
	}}}
	for _, tc := range []struct {
		name, path string
		want       int
	}{
		{"user gets a sustained rate for a large MP4 even without an extension", "/file", 1 << 20},
		{"user keeps the smaller transfer cap for a media segment", "/segment.ts", 256 << 10},
		{"the body deadline also bounds a read stalled before the segment cap", "/early-stall", 64 << 10},
		{"user can start before the overall deadline if a larger sample stalls", "/stall", 256 << 10},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// When the player probes the cold origin with a limited startup budget.
			ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
			defer cancel()
			route := source.probeRoute(ctx, PluginStream{URL: server.URL + tc.path}, 0)
			// Then the probe remains bounded and preserves the bytes already measured.
			if ctx.Err() != nil || route.sampleBytes != tc.want || route.score <= 0 {
				t.Fatalf("deadline=%v bytes=%d speed=%.0f", ctx.Err(), route.sampleBytes, route.score)
			}
			if tc.path == "/early-stall" && route.score > float64(tc.want)/routeSampleBodyCap.Seconds() {
				t.Fatal("excluded the stall from measured transfer time")
			}
		})
	}
}

func TestSmartResumeSamplesSavedSegment(t *testing.T) {
	t.Run("user resumes on a route serving the actual saved position", func(t *testing.T) {
		// Given one origin that plays the opening but has lost the saved segment.
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if strings.HasSuffix(r.URL.Path, ".m3u8") {
				fmt.Fprint(w, "#EXTM3U\n#EXTINF:30,\nopen.ts\n#EXTINF:30,\nearly.ts\n#EXTINF:30,\nresume.ts\n#EXT-X-ENDLIST\n")
				return
			}
			if r.URL.Path == "/broken/resume.ts" {
				http.NotFound(w, r)
				return
			}
			w.Header().Set("Content-Type", "video/mp2t")
			w.Header().Set("Content-Length", "65536")
			w.Write(make([]byte, 65536))
		}))
		defer server.Close()
		source := &PluginSource{client: server.Client(), opts: PluginSourceOptions{AllowsURL: func(raw string) bool { return strings.HasPrefix(raw, server.URL+"/") }}}
		stream := PluginStream{URL: server.URL + "/broken/index.m3u8", SourceLabel: "broken", SourceGroup: "episode", Language: "en", Direct: true}
		stream.Alternatives = []PluginStream{{URL: server.URL + "/good/index.m3u8", SourceLabel: "good", SourceGroup: "episode", Language: "en", Direct: true}}
		// When continuing the episode without opening the menu.
		routes := source.RankPlaybackRoutesAt(t.Context(), stream, 75)
		// Then the broken route is excluded and the measured segment cost is available.
		if len(routes) != 1 || routes[0].Stream.SourceLabel != "good" || routes[0].measurement.RequiredBytesPerSecond < 2184 {
			t.Fatalf("incorrect resume candidates: %+v", routes)
		}
	})
}

func TestMenuAndStartupUseSameMediaEvidence(t *testing.T) {
	var mu sync.Mutex
	hits := map[string]int{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		hits[r.URL.Path]++
		mu.Unlock()
		if strings.HasSuffix(r.URL.Path, ".m3u8") {
			fmt.Fprint(w, "#EXTM3U\n#EXTINF:30,\nstart.ts\n#EXTINF:60,\nlater.ts\n#EXT-X-ENDLIST\n")
			return
		}
		if r.URL.Path == "/broken/later.ts" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "video/mp2t")
		w.Header().Set("Content-Length", "65536")
		fmt.Fprint(w, strings.Repeat("x", 64<<10))
	}))
	defer server.Close()
	count := func(path string) int {
		mu.Lock()
		defer mu.Unlock()
		return hits[path]
	}
	source := &PluginSource{client: server.Client(), opts: PluginSourceOptions{AllowsURL: func(raw string) bool { return strings.HasPrefix(raw, server.URL+"/") }}}
	broken := PluginStream{URL: server.URL + "/broken/index.m3u8", SourceGroup: "ep", SourceLabel: "broken", Direct: true}
	good := PluginStream{URL: server.URL + "/good/index.m3u8", SourceGroup: "ep", SourceLabel: "good", Direct: true}
	menu := t.Context()
	if size, got := source.ProbeStreamDetails(menu, broken); got.BytesPerSecond != 0 || size.Bytes != 0 {
		t.Errorf("menu extrapolated an opening with an unavailable second segment: %+v %+v", got, size)
	}
	if got := source.ProbeStreamNetwork(menu, good); got.BytesPerSecond <= 0 || count("/good/later.ts") != 1 {
		t.Errorf("menu did not check both segments: %+v", got)
	}
	if len(source.routes.hosts) != 0 {
		t.Fatal("menu changed playback history")
	}
	broken.Alternatives = []PluginStream{good}
	routes := source.RankPlaybackRoutes(t.Context(), broken)
	if count("/broken/start.ts") != 1 {
		t.Error("startup repeated only the failed candidate of a completed menu comparison")
	}
	if routes[0].Stream.SourceLabel != "good" || count("/good/start.ts") != 1 {
		t.Errorf("startup did not reuse the verified menu sample, winner=%s opening requests=%d", routes[0].Stream.SourceLabel, count("/good/start.ts"))
	}
	broken.Alternatives[0].Headers = http.Header{"X-Edition": {"changed"}}
	source.RankPlaybackRoutes(t.Context(), broken)
	if count("/good/start.ts") != 2 {
		t.Errorf("changed headers must trigger another probe, got %d requests", count("/good/start.ts"))
	}
}

func TestStrong720pDoesNotCutOffFluent1080p(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, ".m3u8") {
			if strings.HasPrefix(r.URL.Path, "/hd/") {
				time.Sleep(1150 * time.Millisecond)
			}
			fmt.Fprint(w, "#EXTM3U\n#EXTINF:10,\nfirst.ts\n#EXT-X-ENDLIST\n")
			return
		}
		w.Header().Set("Content-Type", "video/mp2t")
		fmt.Fprint(w, strings.Repeat("x", 256<<10))
	}))
	defer server.Close()
	source := &PluginSource{client: server.Client(), opts: PluginSourceOptions{AllowsURL: func(raw string) bool { return strings.HasPrefix(raw, server.URL+"/") }}}
	stream := PluginStream{URL: server.URL + "/fast/index.m3u8", SourceLabel: "720p", Variants: []PluginStreamVariant{{Resolution: "720p"}}}
	stream.Alternatives = []PluginStream{{URL: server.URL + "/hd/index.m3u8", SourceLabel: "1080p", Variants: []PluginStreamVariant{{Resolution: "1080p"}}}}
	if got := source.RankPlaybackRoutes(t.Context(), stream)[0].Stream.SourceLabel; got != "1080p" {
		t.Fatalf("picked %s before HD manifest completed", got)
	}
}

func TestMenuSampleLifetime(t *testing.T) {
	// Keep the long-lived log writer out of the simulated clock's goroutines.
	log := logger.Default()
	defer log.SetEnabled(log.Enabled())
	log.SetEnabled(false)

	synctest.Test(t, func(t *testing.T) {
		// Given a measured route with unchanged playback credentials.
		source := &PluginSource{opts: PluginSourceOptions{AllowsURL: func(string) bool { return true }}}
		stream := PluginStream{URL: "https://example.com/episode.mp4"}
		source.rememberRoute(PlaybackRoute{Stream: stream, score: 1})

		// When the user reopens the menu just before the one-hour mark.
		time.Sleep(time.Hour - time.Second)
		if _, ok := source.recentRoute(stream); !ok {
			t.Fatal("menu or startup lost a measurement before one hour")
		}

		// Then both expire together without extending the lifetime on access.
		time.Sleep(time.Second)
		if _, ok := source.recentRoute(stream); ok {
			t.Fatal("menu or startup reused a measurement at one hour")
		}
	})
}

func TestResumeJoinsMixedMenuSamples(t *testing.T) {
	// Given a previous resume attempt and a detail that discovers two
	// more sites, the failed site is still part of the comparison.
	source := &PluginSource{opts: PluginSourceOptions{AllowsURL: func(string) bool { return true }}}
	site := func(label string) PluginStream {
		return PluginStream{URL: "https://example.org/" + label, SourceLabel: label, SourceGroup: "s3e1", Direct: true}
	}
	failed, best, light := site("failed"), site("modu"), site("guangsu")
	key, _ := routeSampleKey(failed)
	source.rememberRoute(PlaybackRoute{Stream: failed})
	at := source.routes.samples[key].measurement.MeasuredAt
	ctx, cancel := context.WithCancel(t.Context())
	batch := ctx
	source.ProbeStreamNetwork(batch, failed)
	for _, r := range []PlaybackRoute{
		{Stream: best, score: 943373, height: 1080, measurement: StreamNetworkSample{BytesPerSecond: 943373, TTFBMillis: 256, RequiredBytesPerSecond: 281345}},
		{Stream: light, score: 363171, measurement: StreamNetworkSample{BytesPerSecond: 363171, TTFBMillis: 282, RequiredBytesPerSecond: 155515}},
	} {
		source.rememberRoute(r)
	}
	cancel()
	// When resuming at 17:29, the same verified candidates must be usable
	// after the menu worker exits, including the earlier failed probe.
	for _, stream := range []PluginStream{failed, best, light} {
		if _, ok := source.recentRoute(stream); !ok {
			t.Fatal("missing measurement", stream.SourceLabel)
		}
	}
	if !source.routes.samples[key].measurement.MeasuredAt.Equal(at) {
		t.Fatal("joining a comparison renewed the original sample")
	}
	light.Alternatives = []PluginStream{failed, best}
	if got := source.RankPlaybackRoutesAt(t.Context(), light, 1049); got[0].Stream.SourceLabel != "modu" {
		t.Fatalf("resume ignored the menu winner: %s", got[0].Stream.SourceLabel)
	}
}

func TestSmartResumeUsesMeasuredMediaSize(t *testing.T) {
	// The faster site in the 22:07 comparison has a much lighter rendition.
	source := &PluginSource{opts: PluginSourceOptions{AllowsURL: func(string) bool { return true }}}
	small := PluginStream{URL: "https://example.org/u", SourceLabel: "U酷资源", SourceGroup: "s3e2", Direct: true}
	large := PluginStream{URL: "https://example.org/f", SourceLabel: "非凡资源", SourceGroup: "s3e2", Direct: true}
	save := func(stream PluginStream, size StreamSize, m StreamNetworkSample) {
		source.rememberRoute(PlaybackRoute{
			Stream: stream, score: float64(m.BytesPerSecond), TTFBMillis: m.TTFBMillis,
			height: m.Height, measurement: m, size: size,
		})
	}
	save(small, StreamSize{Bytes: 296429945, Estimated: true, DurationSeconds: 3008.696},
		StreamNetworkSample{Height: 1080, BytesPerSecond: 697886, TTFBMillis: 353, RequiredBytesPerSecond: 193995})
	save(large, StreamSize{Bytes: 469237760, Estimated: true, DurationSeconds: 3009.547},
		StreamNetworkSample{Height: 1080, BytesPerSecond: 609572, TTFBMillis: 567, RequiredBytesPerSecond: 259984})
	small.Alternatives = []PluginStream{large}
	if got := source.RankPlaybackRoutesAt(t.Context(), small, 1049)[0].Stream.SourceLabel; got != large.SourceLabel {
		t.Fatalf("startup ignored the measured size and picked %s", got)
	}
}

func TestMenuSamplesRequireFreshRequest(t *testing.T) {
	source := &PluginSource{opts: PluginSourceOptions{AllowsURL: func(string) bool { return true }}}
	a := PluginStream{URL: "https://example.com/a", SourceGroup: "ep1", Headers: http.Header{"Authorization": {"Bearer first"}}}
	source.rememberRoute(PlaybackRoute{Stream: a, score: 1})
	key, _ := routeSampleKey(a)
	if stored := source.routes.samples[key].Stream; stored.URL != "" || stored.Headers != nil {
		t.Fatal("cached playback credentials")
	}
	changed := a
	changed.Headers = http.Header{"Authorization": {"Bearer changed"}}
	if _, ok := source.recentRoute(changed); ok {
		t.Fatal("reused after signed headers changed")
	}
	changed = a
	changed.SourceGroup = "ep2"
	if _, ok := source.recentRoute(changed); ok {
		t.Fatal("reused across episodes")
	}
}

// Surface: real HTTP counts per media file, including the startup comparison.
func TestStartupJoinsDetailMeasurements(t *testing.T) {
	t.Run("user presses play while detail is comparing sources", func(t *testing.T) {
		// Given one complete sample, a second transfer in flight and a third
		// site the detail's two network workers have yet to reach.
		var mu sync.Mutex
		hits := map[string]int{}
		entered, release := make(chan struct{}), make(chan struct{})
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			mu.Lock()
			hits[r.URL.Path]++
			n := hits[r.URL.Path]
			mu.Unlock()
			if r.URL.Path == "/b" && n == 1 {
				close(entered)
				select {
				case <-release:
				case <-r.Context().Done():
					return
				}
			}

			w.Header().Set("Content-Length", "65536")
			w.Header().Set("Content-Type", "video/mp4")
			fmt.Fprint(w, strings.Repeat("x", 64<<10))
		}))
		defer server.Close()
		source := &PluginSource{client: server.Client(), opts: PluginSourceOptions{AllowsURL: func(raw string) bool { return strings.HasPrefix(raw, server.URL+"/") }}}
		route := func(label string) PluginStream {
			return PluginStream{URL: server.URL + "/" + label, SourceLabel: label, Direct: true, Headers: http.Header{"X-Test": {"A"}}}
		}
		a, b, c := route("a"), route("b"), route("c")
		ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
		defer cancel()
		detail := ctx
		if source.ProbeStreamNetwork(detail, a).BytesPerSecond <= 0 {
			t.Fatal("first transfer failed")
		}
		second := make(chan StreamNetworkSample, 1)
		go func() { second <- source.ProbeStreamNetwork(detail, b) }()
		select {
		case <-entered:
		case <-ctx.Done():
			t.Fatal("no second transfer")
		}
		// When startup sees the very same requests, even in a different order.
		c.Alternatives = []PluginStream{a, b}
		time.AfterFunc(40*time.Millisecond, func() { close(release) })
		ranked := source.RankPlaybackRoutesAt(ctx, c, 1049)
		if ranked[0].score <= 0 || (<-second).BytesPerSecond <= 0 {
			t.Fatal("startup or detail stalled")
		}
		// Then both surfaces can read the third result without another request.
		routeC, ok := source.recentRoute(c)
		size, sample := routeC.size, routeC.measurement
		if !ok || size.Bytes != 64<<10 || sample.BytesPerSecond <= 0 || source.ProbeStreamNetwork(detail, c) != sample {
			t.Fatalf("missing startup evidence %+v %+v", size, sample)
		}
		mu.Lock()
		defer mu.Unlock()
		if hits["/a"] != 1 || hits["/b"] != 1 || hits["/c"] != 1 {
			t.Fatalf("repeated media requests: %v", hits)
		}
		key, _ := routeSampleKey(c)
		stored := source.routes.samples[key]
		if stored.Stream.URL != "" || stored.Stream.Headers != nil {
			t.Fatal("display cache retained credentials")
		}
		changed := c
		changed.Headers = http.Header{"X-Test": {"B"}}
		if _, ok := source.recentRoute(changed); ok {
			t.Fatal("changed credentials reused startup evidence")
		}
		stored.measurement.MeasuredAt = time.Now().Add(-MenuSampleLifetime)
		source.routes.samples[key] = stored
		if _, ok := source.recentRoute(c); ok {
			t.Fatal("expired startup evidence reused")
		}
	})
	t.Run("a canceled queued probe cannot publish evidence", func(t *testing.T) {
		source := &PluginSource{opts: PluginSourceOptions{AllowsURL: func(string) bool { return true }}}
		stream := PluginStream{URL: "https://example.org/a"}
		if !enterPlaybackProbe(t.Context()) {
			t.Fatal("no slot")
		}
		defer leavePlaybackProbe()
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		source.ProbeStreamNetwork(ctx, stream)
		if _, ok := source.recentRoute(stream); ok {
			t.Fatal("reused abandoned measurement")
		}
	})
}

func TestSmartGlobalSerialProbes(t *testing.T) {
	// Two windows using different subscriptions, plus a second reader of
	// the first window. One provider's credentials never cross into another.
	var mu sync.Mutex
	var active, peak int
	hits := map[string]int{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		active++
		peak = max(peak, active)
		hits[r.URL.Path]++
		mu.Unlock()
		defer func() { mu.Lock(); active--; mu.Unlock() }()
		time.Sleep(12 * time.Millisecond)
		if strings.HasSuffix(r.URL.Path, ".m3u8") {
			fmt.Fprint(w, "#EXTM3U\n#EXTINF:30,\nstart.ts\n#EXTINF:90,\nnext.ts\n#EXT-X-ENDLIST\n")
			return
		}
		w.Header().Set("Content-Type", "video/mp2t")
		fmt.Fprint(w, strings.Repeat("m", 65536))
	}))
	defer server.Close()
	newSource := func() *PluginSource {
		return &PluginSource{client: server.Client(), opts: PluginSourceOptions{AllowsURL: func(raw string) bool { return strings.HasPrefix(raw, server.URL+"/") }}}
	}
	a, b := newSource(), newSource()
	samples := make(chan StreamNetworkSample, 3)
	start := make(chan struct{})
	for _, p := range []*PluginSource{a, b, a} {
		go func() {
			<-start
			_, sample := p.ProbeStreamDetails(t.Context(), PluginStream{URL: server.URL + "/stream.m3u8"})
			samples <- sample
		}()
	}
	close(start)
	times := map[time.Time]int{}
	for range 3 {
		select {
		case sample := <-samples:
			if sample.BytesPerSecond == 0 || sample.MeasuredAt.IsZero() {
				t.Fatalf("missing sample: %+v", sample)
			}
			times[sample.MeasuredAt]++
		case <-time.After(3 * time.Second):
			t.Fatal("comparison deadlock")
		}
	}
	mu.Lock()
	defer mu.Unlock()
	if peak != 1 || len(times) != 2 || hits["/stream.m3u8"] != 2 || hits["/start.ts"] != 2 || hits["/next.ts"] != 2 {
		t.Fatalf("concurrency=%d samples=%d requests=%v", peak, len(times), hits)
	}
}

func TestSmartOfflineMenuRecoversOnPlayback(t *testing.T) {
	// All probes failed while offline. The second origin has recovered by
	// the time the user presses play.
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/recovered" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "video/mp4")
		fmt.Fprint(w, strings.Repeat("x", 65536))
	}))
	defer server.Close()
	ps := &PluginSource{client: server.Client(), opts: PluginSourceOptions{AllowsURL: func(raw string) bool { return strings.HasPrefix(raw, server.URL+"/") }}}
	first := PluginStream{URL: server.URL + "/down", Direct: true}
	second := PluginStream{URL: server.URL + "/recovered", Direct: true}
	ps.rememberRoute(PlaybackRoute{Stream: first})
	ps.rememberRoute(PlaybackRoute{Stream: second})
	first.Alternatives = []PluginStream{second}
	if got := ps.RankPlaybackRoutes(t.Context(), first)[0]; got.Stream.URL != second.URL || got.score <= 0 {
		t.Fatal("offline comparison blocked recovery")
	}
}
