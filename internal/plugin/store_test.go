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
	t.Run("user reads a catalog in the legacy format", func(t *testing.T) {
		// Given an HTTP server publishing the legacy catalog format.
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
				raw:     "https://github.com/test-catalog/plugin-online-media",
				slug:    "test-catalog/plugin-online-media",
				ok:      true,
				browse:  "https://github.com/test-catalog/plugin-online-media",
				display: "github.com/test-catalog/plugin-online-media",
			},
			{
				raw:     "https://github.com/test-owner/airplay.git/",
				slug:    "test-owner/airplay",
				ok:      true,
				browse:  "https://github.com/test-owner/airplay",
				display: "github.com/test-owner/airplay",
			},
			{
				raw:     "test-catalog/plugin-opensub",
				slug:    "test-catalog/plugin-opensub",
				ok:      true,
				browse:  "https://github.com/test-catalog/plugin-opensub",
				display: "github.com/test-catalog/plugin-opensub",
			},
			{
				raw:     "https://git.notfire.cc/test-owner/listenbrainz",
				slug:    "",
				ok:      false,
				browse:  "https://git.notfire.cc/test-owner/listenbrainz",
				display: "git.notfire.cc/test-owner/listenbrainz",
			},
			{
				raw:     "https://github.com/test-owner/auto-crop/archive/HEAD.zip",
				slug:    "",
				ok:      false,
				browse:  "https://github.com/test-owner/auto-crop/archive/HEAD.zip",
				display: "github.com/test-owner/auto-crop/archive/HEAD.zip",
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
		inputs = append(inputs, "OWNER0/PLUGIN-0", "https://git.notfire.cc/test-owner/listenbrainz")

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
				"items": []map[string]any{{"full_name": "test-catalog/plugin-online-media", "stargazers_count": 51}},
			})
		}))
		defer srv.Close()

		var inputs []string
		inputs = append(inputs, "https://github.com/test-catalog/plugin-online-media")
		for i := range 22 {
			inputs = append(inputs, fmt.Sprintf("https://github.com/org/repo-%02d", i))
		}
		client := StoreClient{GitHubAPIBase: srv.URL, Client: srv.Client()}
		stars, err := client.FetchGitHubStars(context.Background(), inputs)
		if err == nil || !strings.Contains(err.Error(), "rate limited") {
			t.Fatalf("expected rate limited error, got %v", err)
		}
		if stars["test-catalog/plugin-online-media"] != 51 {
			t.Fatalf("expected partial stars from batch 1 to be preserved, got %#v", stars)
		}
	})

	t.Run("FetchGitHubRepoStats merges search metadata and release downloads", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/search/repositories":
				_ = json.NewEncoder(w).Encode(map[string]any{
					"items": []map[string]any{
						{
							"full_name":        "test-owner/jellyfin",
							"stargazers_count": 1240,
							"forks_count":      84,
							"pushed_at":        "2026-04-10T12:00:00Z",
							"owner":            map[string]any{"login": "mhajder"},
							"license":          map[string]any{"spdx_id": "MIT", "name": "MIT License"},
						},
						{
							"full_name":        "test-catalog/plugin-online-media",
							"stargazers_count": 51,
							"forks_count":      14,
							"pushed_at":        "2026-03-01T08:00:00Z",
							"owner":            map[string]any{"login": "test-catalog"},
							"license":          map[string]any{"spdx_id": "NOASSERTION", "name": "Other"},
						},
					},
				})
			case "/repos/test-owner/jellyfin/releases":
				_ = json.NewEncoder(w).Encode([]map[string]any{
					{
						"tag_name":     "v1.5.0-beta.1",
						"prerelease":   true,
						"published_at": "2026-04-11T00:00:00Z",
						"assets":       []map[string]any{{"download_count": 120}},
					},
					{
						"tag_name":     "v1.4.2",
						"prerelease":   false,
						"published_at": "2026-04-08T00:00:00Z",
						"assets": []map[string]any{
							{"download_count": 10000},
							{"download_count": 2330},
						},
					},
					{
						"tag_name": "v1.4.1",
						"draft":    true,
						"assets":   []map[string]any{{"download_count": 9999}},
					},
				})
			case "/repos/test-catalog/plugin-online-media/releases":
				_ = json.NewEncoder(w).Encode([]map[string]any{})
			default:
				http.NotFound(w, r)
			}
		}))
		defer srv.Close()

		client := StoreClient{GitHubAPIBase: srv.URL, Client: srv.Client()}
		stats, err := client.FetchGitHubRepoStats(context.Background(), []string{
			"https://github.com/test-owner/jellyfin",
			"https://github.com/test-catalog/plugin-online-media",
		})
		if err != nil {
			t.Fatalf("FetchGitHubRepoStats: %v", err)
		}
		jf, ok := stats["test-owner/jellyfin"]
		if !ok {
			t.Fatalf("missing test-owner/jellyfin stats: %#v", stats)
		}
		if !jf.HasStars || jf.Stars != 1240 {
			t.Errorf("Stars = (%d, %v), want (1240, true)", jf.Stars, jf.HasStars)
		}
		if !jf.HasDownloads || jf.Downloads != 12450 {
			t.Errorf("Downloads = (%d, %v), want (12450, true)", jf.Downloads, jf.HasDownloads)
		}
		if !jf.HasForks || jf.Forks != 84 {
			t.Errorf("Forks = (%d, %v), want (84, true)", jf.Forks, jf.HasForks)
		}
		if jf.LatestVersion != "v1.4.2" {
			t.Errorf("LatestVersion = %q, want %q", jf.LatestVersion, "v1.4.2")
		}
		if jf.License != "MIT" {
			t.Errorf("License = %q, want MIT", jf.License)
		}
		if jf.Author != "mhajder" {
			t.Errorf("Author = %q, want mhajder", jf.Author)
		}
		if jf.UpdatedAt.IsZero() {
			t.Error("expected non-zero UpdatedAt")
		}

		om := stats["test-catalog/plugin-online-media"]
		if om.HasDownloads {
			t.Errorf("repo with empty releases should not set HasDownloads, got %+v", om)
		}
		if om.License != "" {
			t.Errorf("NOASSERTION/Other license should be omitted, got %q", om.License)
		}
	})

	t.Run("StoreEntry parses optional catalog metadata into FallbackStats", func(t *testing.T) {
		raw := `[{"id":"org.bee.demo","name":"Demo","url":"https://example.com/demo","desc":"Demo","author":"BeeTeam","version":"v2.1.0","stars":320,"downloads":45600,"forks":19,"license":"Apache-2.0","updatedAt":"2026-04-12"}]`
		var entries []StoreEntry
		if err := json.Unmarshal([]byte(raw), &entries); err != nil {
			t.Fatal(err)
		}
		st := entries[0].FallbackStats()
		if !st.HasStars || st.Stars != 320 || !st.HasDownloads || st.Downloads != 45600 || !st.HasForks || st.Forks != 19 {
			t.Fatalf("unexpected FallbackStats: %+v", st)
		}
		if st.LatestVersion != "v2.1.0" || st.License != "Apache-2.0" || st.Author != "BeeTeam" || st.UpdatedAt.IsZero() {
			t.Fatalf("unexpected FallbackStats strings/time: %+v", st)
		}
	})

	t.Run("rate-limited GitHub API falls back seamlessly to ungh proxy", func(t *testing.T) {
		ghSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.Error(w, "API rate limit exceeded", http.StatusForbidden)
		}))
		defer ghSrv.Close()

		unghSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/repos/test-owner/jellyfin":
				_ = json.NewEncoder(w).Encode(map[string]any{
					"repo": map[string]any{
						"repo":     "test-owner/jellyfin",
						"stars":    102,
						"forks":    12,
						"pushedAt": "2026-12-20T12:04:11Z",
					},
				})
			case "/repos/test-owner/jellyfin/releases":
				_ = json.NewEncoder(w).Encode(map[string]any{
					"releases": []map[string]any{
						{
							"tag":         "v0.11.0",
							"draft":       false,
							"prerelease":  false,
							"publishedAt": "2026-12-19T21:45:57Z",
							"assets":      []map[string]any{{"downloadCount": 4266}},
						},
					},
				})
			default:
				http.NotFound(w, r)
			}
		}))
		defer unghSrv.Close()

		client := StoreClient{
			GitHubAPIBase: ghSrv.URL,
			UnghAPIBase:   unghSrv.URL,
			Client:        ghSrv.Client(),
		}
		stats, err := client.FetchGitHubRepoStats(context.Background(), []string{"https://github.com/test-owner/jellyfin"})
		if err != nil {
			t.Fatalf("expected fallback to succeed without error, got %v", err)
		}
		st := stats["test-owner/jellyfin"]
		if !st.HasStars || st.Stars != 102 || !st.HasDownloads || st.Downloads != 4266 || !st.HasForks || st.Forks != 12 || st.LatestVersion != "v0.11.0" {
			t.Fatalf("unexpected fallback stats: %+v", st)
		}
	})
}
