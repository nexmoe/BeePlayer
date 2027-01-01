package vfs

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestFilteredPlaybackRoutes(t *testing.T) {
	var advertisements, second, changed atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		site, name, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, "/"), "/")
		switch name {
		case "list.m3u8":
			a, b := 45, 45
			if site == "edit" || site == "slow" && changed.Load() != 0 {
				a, b = 46, 44
			}
			fmt.Fprintf(w, "#EXTM3U\n#EXTINF:%d,\nfirst.ts\n#EXTINF:3,\ninsert/%s.ts\n#EXTINF:%d,\nsecond.ts\n#EXT-X-ENDLIST\n", a, site, b)
			return
		case "first.ts":
			if site == "slow" {
				select {
				case <-time.After(65 * time.Millisecond):
				case <-r.Context().Done():
					return
				}
			}
		case "second.ts":
			second.Add(1)
		default:
			advertisements.Add(1)
		}
		w.Header().Set("Content-Type", "video/mp2t")
		fmt.Fprint(w, strings.Repeat("x", 8192))
	}))
	defer srv.Close()
	route := func(name string) PluginStream {
		return PluginStream{
			URL: srv.URL + "/" + name + "/list.m3u8", SourceGroup: "episode", SourceLabel: name, Language: "ja",
			AdFilter: &HLSAdFilter{AdPaths: []string{"/" + name + "/insert/"}},
		}
	}
	primary := route("fast")
	primary.Alternatives = []PluginStream{route("slow"), route("edit")}
	ps, err := NewPluginSource(PluginSourceOptions{
		ID:            "test.filtered",
		List:          func(context.Context, string) ([]Entry, error) { return nil, nil },
		Stat:          func(context.Context, string) (Entry, error) { return Entry{}, nil },
		ResolveStream: func(context.Context, string) (PluginStream, error) { return primary, nil },
		AllowsURL:     func(raw string) bool { return strings.HasPrefix(raw, srv.URL+"/") },
	})
	if err != nil {
		t.Fatal(err)
	}
	defer ps.Close()
	// Each CDN uses its own insert path. An equal-length alternate with a
	// different splice time is not eligible even when it happens to be faster.
	fast := ps.probeRoute(t.Context(), primary, 0)
	good := ps.probeRoute(t.Context(), route("slow"), 0)
	edit := ps.probeRoute(t.Context(), route("edit"), 0)
	if fast.duration != 90 || fast.TimelineID == [32]byte{} || !fast.matches(good, 90) || fast.matches(edit, 90) ||
		len(fast.cuts) != 1 || fast.cuts[0] != 45 {
		t.Fatal("incorrect presentation timeline")
	}
	// 46 seconds lies inside the insert on the original manifest.
	got := ps.RecoverPlaybackRoutes(t.Context(), []PlaybackRoute{fast, good, edit}, 46, 90)
	if len(got) != 1 || got[0].Stream.SourceLabel != "slow" || second.Load() != 1 || advertisements.Load() != 0 {
		t.Fatal("sampled the wrong segment or failed to keep the backup policy")
	}
	changed.Store(1)
	if len(ps.RecoverPlaybackRoutes(t.Context(), []PlaybackRoute{fast, good}, 46, 90)) != 0 {
		t.Fatal("recovered after an edit")
	}
}

func TestExpiredPlaybackRulesRefreshed(t *testing.T) {
	calls := 0
	ps, err := NewPluginSource(PluginSourceOptions{
		ID:   "test.expiration",
		List: func(context.Context, string) ([]Entry, error) { return nil, nil },
		Stat: func(context.Context, string) (Entry, error) { return Entry{}, nil },
		ResolveStream: func(context.Context, string) (PluginStream, error) {
			calls++
			if calls == 1 {
				return PluginStream{URL: "https://media.test/old.m3u8", ExpiresAt: 1, AdFilter: &HLSAdFilter{AdPaths: []string{"/old/"}}}, nil
			}
			return PluginStream{URL: "https://media.test/new.m3u8", ExpiresAt: time.Now().Unix() + 600, AdFilter: &HLSAdFilter{AdPaths: []string{"/fresh/"}}}, nil
		},
		AllowsURL: func(raw string) bool { return strings.HasPrefix(raw, "https://media.test/") },
	})
	if err != nil {
		t.Fatal(err)
	}
	defer ps.Close()
	s, err := ps.ResolvePlaybackStream(t.Context(), "movie")
	if err != nil || calls != 2 || !strings.HasSuffix(s.URL, "new.m3u8") || s.AdFilter == nil || s.AdFilter.AdPaths[0] != "/fresh/" {
		t.Fatalf("incorrect refreshed policy after %d calls: %v", calls, err)
	}
}
