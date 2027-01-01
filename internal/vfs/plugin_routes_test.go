package vfs

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

// Surface: provider contract and real HTTP. Hold each media body until all
// eligible candidates reach their first segment, ruling out serial probing.
func TestPluginPlaybackRoutes(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 6*time.Second)
	defer cancel()
	var mu sync.Mutex
	seen := map[string]bool{}
	all := make(chan struct{})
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
		if len(seen) == 4 {
			select {
			case <-all:
			default:
				close(all)
			}
		}
		mu.Unlock()
		select {
		case <-all:
		case <-ctx.Done():
			return
		case <-r.Context().Done():
			return
		}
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
