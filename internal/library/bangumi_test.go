package library

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
)

func assertBuiltinScraperRequest(t *testing.T, r *http.Request, method string) {
	t.Helper()
	if r.Method != method || r.Header.Get("User-Agent") != "BeePlayer/0.2 (+https://beeplayer.org)" ||
		r.Header.Get("Accept") != "application/json" || r.Header.Get("Authorization") != "" || r.Header.Get("Cookie") != "" {
		t.Errorf("unexpected request: %s %s %+v", r.Method, r.URL, r.Header)
	}
}

func TestBangumiSearchDetailAndEpisodePagination(t *testing.T) {
	var pageStarts atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/mirror/v0/search/subjects":
			assertBuiltinScraperRequest(t, r, http.MethodPost)
			var request struct {
				Keyword string
				Filter  struct{ Type []int }
			}
			if err := json.NewDecoder(r.Body).Decode(&request); err != nil || request.Keyword != "红辣椒" ||
				!slices.Equal(request.Filter.Type, []int{2}) || r.Header.Get("Content-Type") != "application/json" {
				t.Errorf("search request %+v: %v", request, err)
			}
			io.WriteString(w, `{"data":[{"id":71,"name":"パプリカ","name_cn":"红辣椒","date":"2006-11-25","summary":"A dream",
				"images":{"large":"https://img.example/large.jpg","common":"https://img.example/common.jpg"}}]}`)
		case "/mirror/v0/subjects/71":
			assertBuiltinScraperRequest(t, r, http.MethodGet)
			io.WriteString(w, `{"id":71,"name":"パプリカ","name_cn":"红辣椒","date":"2006-11-25","summary":"A dream",
				"images":{"common":"https://img.example/common.jpg"},"rating":{"score":8.2}}`)
		case "/mirror/v0/episodes":
			assertBuiltinScraperRequest(t, r, http.MethodGet)
			query := r.URL.Query()
			if query.Get("subject_id") != "71" || query.Get("type") != "0" || query.Get("limit") != "100" {
				t.Errorf("episode query: %v", query)
			}
			pageStarts.Add(1)
			switch query.Get("offset") {
			case "":
				io.WriteString(w, `{"total":4,"data":[
					{"ep":1,"sort":9,"name":"夢","name_cn":"梦","desc":"Set-up","airdate":"2006-11-25","duration_seconds":1401,"duration":"20m"},
					{"sort":2,"name":"二","duration":"00:24:00"}]}`)
			case "2":
				io.WriteString(w, `{"total":4,"data":[{"ep":3,"name":"三","duration":"24m"},{"ep":4,"duration":"invalid"}]}`)
			default:
				t.Errorf("unexpected offset: %v", query)
				http.NotFound(w, r)
			}
		default:
			t.Errorf("unexpected request: %v", r.URL)
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	provider, err := NewBangumi(BangumiOptions{BaseURL: server.URL + "/mirror"})
	if err != nil {
		t.Fatal(err)
	}
	if provider.ID() != BangumiID || provider.Name() != "Bangumi" || !slices.Equal(provider.Kinds(), []string{"movie", "series"}) {
		t.Fatalf("provider identity: %s %s %v", provider.ID(), provider.Name(), provider.Kinds())
	}
	ctx := t.Context()
	candidates, err := provider.Search(ctx, ScrapeQuery{Kind: "movie", Title: "红辣椒", Language: "zh-TW"})
	want := ScrapeCandidate{"71", "红辣椒", "パプリカ", 2006, "A dream", "https://img.example/large.jpg"}
	if err != nil || !slices.Equal(candidates, []ScrapeCandidate{want}) {
		t.Fatalf("search returned %+v, %v", candidates, err)
	}
	req := DetailRequest{Kind: "series", ExternalID: "71", Language: "ja"}
	detail, err := provider.GetDetail(ctx, req)
	want.Title, want.PosterURL = "パプリカ", "https://img.example/common.jpg"
	if err != nil || detail.ScrapeCandidate != want || detail.Rating != 8.2 || !maps.Equal(detail.ExternalIDs, map[string]string{BangumiID: "71"}) {
		t.Fatalf("detail returned %+v, %v", detail, err)
	}

	req.Language = "zh-CN"
	episodes, err := provider.GetSeason(ctx, SeasonRequest{req, 1})
	wantEpisodes := []ScrapeEpisode{
		{Episode: 1, Title: "梦", Overview: "Set-up", AirDate: "2006-11-25", RuntimeSec: 1401},
		{Episode: 2, Title: "二", RuntimeSec: 1440},
		{Episode: 3, Title: "三", RuntimeSec: 1440},
		{Episode: 4},
	}
	if err != nil || !slices.Equal(episodes, wantEpisodes) {
		t.Fatalf("episodes returned %+v, %v", episodes, err)
	}
	episodes, err = provider.GetSeason(ctx, SeasonRequest{req, 2})
	if err != nil || episodes != nil || pageStarts.Load() != 2 {
		t.Fatalf("later season returned %+v, %v after %d requests", episodes, err, pageStarts.Load())
	}
}

func TestBangumiLegacySearchFallback(t *testing.T) {
	for _, status := range []int{http.StatusNotFound, http.StatusMethodNotAllowed, http.StatusNoContent, http.StatusOK} {
		t.Run(fmt.Sprint(status), func(t *testing.T) {
			const title = "梦/星 ?"
			var calls atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				if r.URL.Path == "/v0/search/subjects" {
					assertBuiltinScraperRequest(t, r, http.MethodPost)
					w.WriteHeader(status)
					if status == http.StatusOK {
						io.WriteString(w, `{"data":[]}`)
					}
					return
				}
				assertBuiltinScraperRequest(t, r, http.MethodGet)
				query := r.URL.Query()
				if r.URL.Path != "/search/subject/"+title || !strings.Contains(r.URL.EscapedPath(), "%2F") ||
					query.Get("type") != "2" || query.Get("responseGroup") != "medium" {
					t.Errorf("legacy search request: %v", r.URL)
				}
				io.WriteString(w, `{"list":[{"id":3,"name":"Dream","name_cn":"","air_date":"2001-01-01","image":"https://img.example/dream.jpg"}]}`)
			}))
			defer server.Close()
			provider, err := NewBangumi(BangumiOptions{BaseURL: server.URL, Client: server.Client()})
			if err != nil {
				t.Fatal(err)
			}
			candidates, err := provider.Search(t.Context(), ScrapeQuery{Title: title, Language: "zh"})
			want := ScrapeCandidate{ExternalID: "3", Title: "Dream", OriginalTitle: "Dream", Year: 2001, PosterURL: "https://img.example/dream.jpg"}
			if err != nil || !slices.Equal(candidates, []ScrapeCandidate{want}) || calls.Load() != 2 {
				t.Fatalf("fallback returned %+v, %v after %d requests", candidates, err, calls.Load())
			}
		})
	}
}

func TestBuiltinScraperHTTPFailures(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
		body   string
		want   error
	}{
		{"missing", http.StatusNotFound, "private response", fs.ErrNotExist},
		{"rate limited", http.StatusTooManyRequests, "private response", scraperHTTPStatus(http.StatusTooManyRequests)},
		{"invalid JSON", http.StatusOK, `{"name":"private response"}!`, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				w.WriteHeader(tc.status)
				io.WriteString(w, tc.body)
			}))
			defer server.Close()
			bangumi, err := NewBangumi(BangumiOptions{BaseURL: server.URL})
			if err != nil {
				t.Fatal(err)
			}
			tvmaze, err := NewTVmaze(TVmazeOptions{BaseURL: server.URL})
			if err != nil {
				t.Fatal(err)
			}
			itunes, err := NewITunes(ITunesOptions{BaseURL: server.URL})
			if err != nil {
				t.Fatal(err)
			}
			for _, provider := range []ScraperProvider{bangumi, tvmaze, itunes} {
				start := calls.Load()
				_, err := provider.GetDetail(t.Context(), DetailRequest{Kind: "series", ExternalID: "3", Language: "en"})
				if err == nil || (tc.want != nil && !errors.Is(err, tc.want)) || strings.Contains(err.Error(), "private response") ||
					calls.Load() != start+1 {
					t.Errorf("%s detail error: %v after %d requests", provider.ID(), err, calls.Load()-start)
				}
				_, err = provider.Search(t.Context(), ScrapeQuery{Kind: "series", Title: "private title", Language: "ja"})
				if tc.status == http.StatusNotFound {
					if err != nil {
						t.Errorf("%s search for missing title: %v", provider.ID(), err)
					}
				} else if err == nil || (tc.want != nil && !errors.Is(err, tc.want)) ||
					strings.Contains(err.Error(), "private") || calls.Load() != start+2 {
					t.Errorf("%s search error: %v after %d requests", provider.ID(), err, calls.Load()-start)
				}
			}
		})
	}
}

func TestBuiltinScraperRejectsCredentialsAndCrossOriginRedirects(t *testing.T) {
	var redirected atomic.Int32
	destination := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { redirected.Add(1) }))
	defer destination.Close()
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, destination.URL, http.StatusTemporaryRedirect)
	}))
	defer origin.Close()
	if _, err := NewBangumi(BangumiOptions{BaseURL: "https://user:private@example.com"}); err == nil || strings.Contains(err.Error(), "private") {
		t.Fatalf("credentialed mirror error: %v", err)
	}
	provider, err := NewBangumi(BangumiOptions{BaseURL: origin.URL})
	if err != nil {
		t.Fatal(err)
	}
	_, err = provider.Search(t.Context(), ScrapeQuery{Title: "private title"})
	if err == nil || strings.Contains(err.Error(), "private") || redirected.Load() != 0 {
		t.Fatalf("redirect error: %v, destination reached %d times", err, redirected.Load())
	}
}
