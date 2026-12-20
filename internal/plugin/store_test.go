package plugin

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

func TestStore(t *testing.T) {
	t.Run("user reads a catalog in IINA format", func(t *testing.T) {
		// Given an HTTP server publishing the IINA catalog format.
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(`[{"id":"org.example.test","name":"Test","url":"https://github.com/example/test","desc":"Description"}]`))
		}))
		defer srv.Close()
		// When the client fetches the catalog.
		entries, err := (StoreClient{URL: srv.URL, Client: srv.Client()}).Fetch(context.Background())
		// Then the plugin's identity and description are available.
		if err != nil {
			t.Fatal(err)
		}
		if len(entries) != 1 || entries[0].ID != "org.example.test" || entries[0].Description != "Description" {
			t.Fatalf("unexpected catalog: %#v", entries)
		}
	})

	t.Run("github repo URL helpers parse and format cleanly", func(t *testing.T) {
		cases := []struct {
			raw     string
			slug    string
			ok      bool
			browse  string
			display string
		}{
			{
				raw:     "https://github.com/iina/plugin-online-media",
				slug:    "iina/plugin-online-media",
				ok:      true,
				browse:  "https://github.com/iina/plugin-online-media",
				display: "github.com/iina/plugin-online-media",
			},
			{
				raw:     "https://github.com/ozykhan/iina-airplay.git/",
				slug:    "ozykhan/iina-airplay",
				ok:      true,
				browse:  "https://github.com/ozykhan/iina-airplay",
				display: "github.com/ozykhan/iina-airplay",
			},
			{
				raw:     "iina/plugin-opensub",
				slug:    "iina/plugin-opensub",
				ok:      true,
				browse:  "https://github.com/iina/plugin-opensub",
				display: "github.com/iina/plugin-opensub",
			},
			{
				raw:     "https://git.notfire.cc/notfire/iina-listenbrainz",
				slug:    "",
				ok:      false,
				browse:  "https://git.notfire.cc/notfire/iina-listenbrainz",
				display: "git.notfire.cc/notfire/iina-listenbrainz",
			},
			{
				raw:     "https://github.com/roody102/iina-auto-crop/archive/HEAD.zip",
				slug:    "",
				ok:      false,
				browse:  "https://github.com/roody102/iina-auto-crop/archive/HEAD.zip",
				display: "github.com/roody102/iina-auto-crop/archive/HEAD.zip",
			},
		}
		for _, tc := range cases {
			slug, ok := GitHubRepoSlug(tc.raw)
			if slug != tc.slug || ok != tc.ok {
				t.Errorf("GitHubRepoSlug(%q) = (%q, %v), want (%q, %v)", tc.raw, slug, ok, tc.slug, tc.ok)
			}
			if got := RepoBrowseURL(tc.raw); got != tc.browse {
				t.Errorf("RepoBrowseURL(%q) = %q, want %q", tc.raw, got, tc.browse)
			}
			if got := RepoDisplayAddress(tc.raw); got != tc.display {
				t.Errorf("RepoDisplayAddress(%q) = %q, want %q", tc.raw, got, tc.display)
			}
		}
	})

	t.Run("batched GitHub stars fetch splits large lists and handles duplicates", func(t *testing.T) {
		var calls atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/search/repositories" {
				http.NotFound(w, r)
				return
			}
			calls.Add(1)
			q := r.URL.Query().Get("q")
			if !strings.HasPrefix(q, "fork:true ") {
				t.Errorf("expected fork:true prefix in query, got %q", q)
			}
			type item struct {
				FullName        string `json:"full_name"`
				StargazersCount int    `json:"stargazers_count"`
			}
			var items []item
			for _, field := range strings.Fields(q) {
				if slug, ok := strings.CutPrefix(field, "repo:"); ok {
					items = append(items, item{FullName: slug, StargazersCount: len(slug) * 3})
				}
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"items": items})
		}))
		defer srv.Close()

		var inputs []string
		for i := range 25 {
			inputs = append(inputs, fmt.Sprintf("https://github.com/owner%d/plugin-%d", i, i))
		}
		// Duplicate with different case + non-GitHub URL should be ignored cleanly.
		inputs = append(inputs, "OWNER0/PLUGIN-0", "https://git.notfire.cc/notfire/iina-listenbrainz")

		client := StoreClient{GitHubAPIBase: srv.URL, Client: srv.Client()}
		stars, err := client.FetchGitHubStars(context.Background(), inputs)
		if err != nil {
			t.Fatal(err)
		}
		if got := calls.Load(); got != 2 {
			t.Fatalf("expected 2 batched API calls for 25 repos, got %d", got)
		}
		if len(stars) != 25 {
			t.Fatalf("expected 25 star entries, got %d", len(stars))
		}
		wantSlug := "owner0/plugin-0"
		if got := stars[wantSlug]; got != len(wantSlug)*3 {
			t.Fatalf("stars[%q] = %d, want %d", wantSlug, got, len(wantSlug)*3)
		}
	})

	t.Run("rate limit returns partial stars and error without failing earlier batches", func(t *testing.T) {
		var calls atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if calls.Add(1) == 2 {
				http.Error(w, "rate limit exceeded", http.StatusForbidden)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"items": []map[string]any{{"full_name": "iina/plugin-online-media", "stargazers_count": 51}},
			})
		}))
		defer srv.Close()

		var inputs []string
		inputs = append(inputs, "https://github.com/iina/plugin-online-media")
		for i := range 22 {
			inputs = append(inputs, fmt.Sprintf("https://github.com/org/repo-%02d", i))
		}
		client := StoreClient{GitHubAPIBase: srv.URL, Client: srv.Client()}
		stars, err := client.FetchGitHubStars(context.Background(), inputs)
		if err == nil || !strings.Contains(err.Error(), "rate limited") {
			t.Fatalf("expected rate limited error, got %v", err)
		}
		if stars["iina/plugin-online-media"] != 51 {
			t.Fatalf("expected partial stars from batch 1 to be preserved, got %#v", stars)
		}
	})
}
