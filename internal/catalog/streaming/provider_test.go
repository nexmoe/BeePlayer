package streaming_test

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"slices"
	"strings"
	"testing"

	"github.com/nexmoe/BeePlayer/internal/catalog"
	"github.com/nexmoe/BeePlayer/internal/catalog/streaming"
	"github.com/nexmoe/BeePlayer/internal/vfs"
)

func newSource(t *testing.T, kind vfs.SourceKind) *streaming.Provider {
	t.Helper()
	p, err := streaming.New("platform", vfs.SourceConfig{Kind: kind})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { p.Close() })
	return p
}

func TestStreamingCatalog(t *testing.T) {
	for _, tc := range []struct {
		brand                 vfs.SourceKind
		id, imdb, en, zh, url string
	}{
		{vfs.SourceNetflix, "tv/66732", "tt4574334", "Stranger Things", "怪奇物语", "https://www.netflix.com/title/80057281"},
		{vfs.SourceAppleTV, "tv/95396", "tt11280740", "Severance", "人生切割术", "https://tv.apple.com/show/umc.cmc.1srk2goyh2q2zdxcx605w8vtx"},
		{vfs.SourceAppleTV, "movie/776503", "tt10366460", "CODA", "健听女孩", "https://tv.apple.com/movie/umc.cmc.3eh9r5iz32ggdm4ccvw5igiir"},
		{vfs.SourceDisneyPlus, "tv/82856", "tt8111088", "The Mandalorian", "曼达洛人", "https://www.disneyplus.com/browse/entity-422f6dcc-226f-44e7-98d4-22de69b31cf3"},
	} {
		t.Run(tc.en, func(t *testing.T) {
			// Given only the built-in platform, without credentials or user accounts.
			p := newSource(t, tc.brand)
			caps, ok := p.CatalogCapabilities()
			if !ok || !caps.Browse || !caps.Search || caps.Revision == 0 || caps.Schema.Validate() != nil || vfs.ScanAllowed(p) || len(caps.Schema.Layout.Slots["welcome.home.sections"]) != 1 {
				t.Fatal(caps)
			}
			// When searching in either language or by external ID.
			for _, query := range []string{strings.ToLower(tc.en), tc.zh, tc.imdb} {
				page, err := p.SearchCatalog(t.Context(), vfs.CatalogSearchRequest{Query: query, Language: "zh-Hans"})
				if err != nil || !slices.ContainsFunc(page.Items, func(c vfs.CatalogCard) bool { return c.ID == tc.id && c.Title == tc.zh && c.OriginalTitle == tc.en }) {
					t.Fatalf("missing %q from %d results: %v", query, len(page.Items), err)
				}
			}
			d, err := p.GetCatalogDetail(t.Context(), vfs.CatalogDetailRequest{ID: tc.id})
			if err != nil || d.Card.Title != tc.en || d.Card.ExternalIDs["imdb"] != tc.imdb || len(d.Episodes) != 0 || d.UnavailableReason != "" {
				t.Fatal(d, err)
			}
			raw, _ := json.Marshal(d)
			if strings.Contains(string(raw), "https://") {
				t.Fatal("platform URL escaped into a serialized card")
			}
			// Then the only handoff is the official title page for this work.
			for _, key := range []string{"imdb", "tmdb"} {
				c, err := p.LookupExternal(t.Context(), d.Card.MediaKind, map[string]string{key: d.Card.ExternalIDs[key]})
				if err != nil || c.ID != tc.id {
					t.Fatal(c, err)
				}
				link, err := p.ResolveExternal(t.Context(), c.ID)
				if err != nil || link != tc.url {
					t.Fatal(link, err)
				}
			}
			old, err := p.GetCatalogDetail(t.Context(), vfs.CatalogDetailRequest{ID: tc.imdb})
			if err != nil || old.Card.ID != tc.imdb {
				t.Fatal("legacy favorite", old, err)
			}
		})
	}
}

func TestStreamingPages(t *testing.T) {
	p := newSource(t, vfs.SourceNetflix)
	caps, _ := p.CatalogCapabilities()
	var c catalog.Coordinator
	src := catalog.Source{ID: p.ID(), Provider: caps.Provider, Revision: caps.Revision}
	// A small wall page must not skip a match when the user requests more.
	for _, q := range []string{"", "stranger"} {
		req := vfs.CatalogQueryRequest{Category: "series", Limit: 1, Query: q}
		var ids []string
		for range 2 {
			page, err := c.Page(t.Context(), src, p, req, false)
			if err != nil || len(page.Items) != 1 || page.Items[0].MediaKind != "series" || page.NextCursor == "" {
				t.Fatal(page, err)
			}
			ids = append(ids, page.Items[0].ID)
			req.Cursor = page.NextCursor
		}
		req.Limit, req.Cursor = 2, ""
		page, err := c.Page(t.Context(), src, p, req, false)
		if err != nil || len(page.Items) != 2 || ids[0] == ids[1] || ids[0] != page.Items[0].ID || ids[1] != page.Items[1].ID {
			t.Fatal(ids, page, err)
		}
	}
	page, err := p.QueryCatalog(t.Context(), vfs.CatalogQueryRequest{Category: "movies", Year: 2022, Sort: "title"})
	if err != nil || len(page.Items) < 2 {
		t.Fatal(page, err)
	}
	for i, item := range page.Items {
		if item.MediaKind != "movie" || item.Year != 2022 || i > 0 && page.Items[i-1].Title > item.Title {
			t.Fatal(item)
		}
	}
	for _, cursor := range []string{"no", "-1", "0", "1:", "01", "9999999"} {
		if _, err := p.QueryCatalog(t.Context(), vfs.CatalogQueryRequest{Cursor: cursor}); !errors.Is(err, fs.ErrInvalid) {
			t.Errorf("accepted cursor %q", cursor)
		}
	}
}

func TestStreamingBoundaries(t *testing.T) {
	p := newSource(t, vfs.SourceNetflix)
	ctx := t.Context()
	// Forged work references, conflicting identities and file access must fail.
	for _, ids := range []map[string]string{{"tmdb": "66732", "imdb": "tt11280740"}, {"tmdb": "../66732"}, {"imdb": "tv/66732"}, {"title": "Stranger Things"}} {
		if _, err := p.LookupExternal(ctx, "series", ids); err == nil {
			t.Fatal(ids)
		}
	}
	if _, err := p.LookupExternal(ctx, "movie", map[string]string{"imdb": "tt4574334"}); err == nil {
		t.Fatal("TV series matched as movie")
	}
	for _, id := range []string{"tv/0", "../title", "https://www.netflix.com/title/80057281", "80057281", "tv/66732?redirect=true"} {
		if link, err := p.ResolveExternal(ctx, id); err == nil || link != "" {
			t.Fatal(id, link)
		}
	}
	_, listErr := p.List(ctx, "")
	_, statErr := p.Stat(ctx, "tv/66732")
	_, _, rangeErr := p.OpenRange(ctx, "tv/66732", 0, -1)
	for _, err := range []error{listErr, statErr, rangeErr} {
		if !errors.Is(err, errors.ErrUnsupported) {
			t.Fatal(err)
		}
	}
	if _, err := p.GetCatalogDetail(ctx, vfs.CatalogDetailRequest{ID: "tv/66732", AnchorPath: "file.mp4"}); !errors.Is(err, fs.ErrInvalid) {
		t.Fatal(err)
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := p.ResolveExternal(cancelled, "tv/66732"); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	p.Close()
	if _, err := p.ResolveExternal(ctx, "tv/66732"); !errors.Is(err, fs.ErrClosed) {
		t.Fatal(err)
	}
	if _, ok := p.CatalogCapabilities(); ok {
		t.Fatal("closed source still active")
	}
}

func TestLegacyMarket(t *testing.T) {
	p, err := streaming.New("apple", vfs.SourceConfig{Kind: vfs.SourceAppleTV, Market: "HK"})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	page, err := p.ResolveExternal(t.Context(), "tv/95396")
	if err != nil || !strings.HasPrefix(page, "https://tv.apple.com/hk/show/") {
		t.Fatal(page, err)
	}
	if _, err = streaming.New("apple", vfs.SourceConfig{Kind: vfs.SourceAppleTV, Market: "us/../"}); !errors.Is(err, fs.ErrInvalid) {
		t.Fatal(err)
	}
}
