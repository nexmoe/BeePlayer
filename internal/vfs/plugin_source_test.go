package vfs

import (
	"context"
	"errors"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestPluginSourceResolvePlaybackStreamAndSearch(t *testing.T) {
	p, err := NewPluginSource(PluginSourceOptions{
		ID:        "plug-hls",
		Name:      "HLS Plugin",
		AllowsURL: func(raw string) bool { return strings.HasPrefix(raw, "https://cdn.example.com/") },
		List:      func(context.Context, string) ([]Entry, error) { return nil, nil },
		Stat:      func(context.Context, string) (Entry, error) { return Entry{Path: "show/ep1.m3u8"}, nil },
		ResolveStream: func(_ context.Context, name string) (PluginStream, error) {
			if name == "blocked.m3u8" {
				return PluginStream{URL: "https://evil.example.net/stream.m3u8"}, nil
			}
			return PluginStream{
				URL: "https://cdn.example.com/live/master.m3u8",
				Headers: http.Header{
					"Referer":       {"https://cdn.example.com/watch"},
					"Authorization": {"Bearer secret"},
					"Host":          {"spoofed.local"},
				},
				Variants: []PluginStreamVariant{
					{Label: "1080p", URL: "https://cdn.example.com/live/1080p.m3u8"},
					{Label: "evil", URL: "https://evil.example.net/1080p.m3u8"},
				},
			}, nil
		},
		Search: func(_ context.Context, q string) ([]Entry, error) {
			return []Entry{
				{Path: "movies/" + q + ".mkv", Name: q + ".mkv"},
				{Path: "../escape.mkv", Name: "escape"},
			}, nil
		},
	})
	if err != nil {
		t.Fatalf("NewPluginSource: %v", err)
	}
	defer p.Close()

	// .m3u8 auto-enables Direct playback, filters forbidden Host header, and filters disallowed variants.
	stream, err := p.ResolvePlaybackStream(t.Context(), "show/ep1.m3u8")
	if err != nil {
		t.Fatalf("ResolvePlaybackStream: %v", err)
	}
	if !stream.Direct {
		t.Fatal("expected .m3u8 stream to set Direct = true")
	}
	if stream.Headers.Get("Host") != "" {
		t.Fatalf("expected forbidden Host header to be stripped, got %q", stream.Headers.Get("Host"))
	}
	if stream.Headers.Get("Referer") != "https://cdn.example.com/watch" {
		t.Fatalf("expected Referer header preserved, got %q", stream.Headers.Get("Referer"))
	}
	if len(stream.Variants) != 1 || stream.Variants[0].Label != "1080p" {
		t.Fatalf("expected only allowed variant 1080p, got %+v", stream.Variants)
	}

	// Disallowed URL still rejected with fs.ErrPermission.
	if _, err := p.ResolvePlaybackStream(t.Context(), "blocked.m3u8"); !errors.Is(err, fs.ErrPermission) {
		t.Fatalf("blocked stream err = %v, want fs.ErrPermission", err)
	}

	// Search filters invalid/escaping paths and normalizes SourceID.
	hits, err := p.Search(t.Context(), "dune")
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	if len(hits) != 1 || hits[0].Path != "movies/dune.mkv" || hits[0].SourceID != "plug-hls" {
		t.Fatalf("unexpected search hits: %+v", hits)
	}
}

func TestPluginSourcePreserveRefererRedirect(t *testing.T) {
	var seenReferer string
	cdn := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seenReferer = r.Header.Get("Referer")
		w.Header().Set("Accept-Ranges", "bytes")
		w.Header().Set("Content-Length", "5")
		if r.Method == http.MethodHead {
			w.WriteHeader(http.StatusOK)
			return
		}
		_, _ = w.Write([]byte("hello"))
	}))
	defer cdn.Close()

	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, cdn.URL+"/video.mp4", http.StatusFound)
	}))
	defer origin.Close()

	p, err := NewPluginSource(PluginSourceOptions{
		ID:        "plug-ref",
		Name:      "Referer Plugin",
		AllowsURL: func(raw string) bool { return strings.HasPrefix(raw, origin.URL) || strings.HasPrefix(raw, cdn.URL) },
		List:      func(context.Context, string) ([]Entry, error) { return nil, nil },
		Stat:      func(context.Context, string) (Entry, error) { return Entry{Path: "v.mp4"}, nil },
		ResolveStream: func(context.Context, string) (PluginStream, error) {
			return PluginStream{
				URL:             origin.URL + "/redirect",
				Headers:         http.Header{"Referer": {"https://player.example.com/"}},
				PreserveReferer: true,
			}, nil
		},
	})
	if err != nil {
		t.Fatalf("NewPluginSource: %v", err)
	}
	defer p.Close()

	rc, size, err := p.OpenRange(t.Context(), "v.mp4", 0, -1)
	if err != nil {
		t.Fatalf("OpenRange: %v", err)
	}
	_ = rc.Close()
	if size != 5 {
		t.Fatalf("size = %d, want 5", size)
	}
	if seenReferer != "https://player.example.com/" {
		t.Fatalf("seenReferer = %q, want %q", seenReferer, "https://player.example.com/")
	}
}
