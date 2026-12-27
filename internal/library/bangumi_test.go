package library

import (
	"context"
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
	"time"

	"github.com/nexmoe/BeePlayer/internal/netutil"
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
		case "/mirror/v0/subjects/71/characters":
			assertBuiltinScraperRequest(t, r, http.MethodGet)
			io.WriteString(w, `[
				{"id":2,"name":"粉川利美","relation":"配角","actors":[{"id":20,"name":"大塚明夫","images":{"medium":"https://img.example/otsuka.jpg"}}]},
				{"id":1,"name":"千叶敦子","relation":"主角","actors":[
					{"id":10,"name":"林原めぐみ","images":{"medium":"https://img.example/hayashibara.jpg"}},
					{"id":11,"name":"Cindy Robinson","images":{"medium":"https://img.example/cindy.jpg"}}
				]},
				{"id":3,"name":"无声优角色","relation":"客串","actors":[]}
			]`)
		case "/mirror/v0/subjects/71/persons":
			assertBuiltinScraperRequest(t, r, http.MethodGet)
			io.WriteString(w, `[
				{"id":100,"name":"今敏","relation":"导演","images":{"medium":"https://img.example/kon.jpg"}},
				{"id":101,"name":"平沢進","relation":"音乐","images":{"medium":"https://img.example/hirasawa.jpg"}}
			]`)
		case "/mirror/v0/subjects/71/subjects":
			assertBuiltinScraperRequest(t, r, http.MethodGet)
			io.WriteString(w, `[
				{"id":70,"type":2,"relation":"前传"},
				{"id":72,"type":2,"relation":"续集"}
			]`)
		case "/mirror/v0/subjects/72/subjects":
			assertBuiltinScraperRequest(t, r, http.MethodGet)
			io.WriteString(w, `[]`)
		case "/mirror/v0/episodes":
			assertBuiltinScraperRequest(t, r, http.MethodGet)
			query := r.URL.Query()
			if query.Get("type") != "0" || query.Get("limit") != "100" {
				t.Errorf("episode query: %v", query)
			}
			pageStarts.Add(1)
			if query.Get("subject_id") == "72" {
				io.WriteString(w, `{"total":1,"data":[{"ep":1,"name":"S2 Ep1","name_cn":"第二季第一集","desc":"Sequel plot","airdate":"2007-01-01","duration":"24m"}]}`)
				return
			}
			if query.Get("subject_id") != "71" {
				t.Errorf("unexpected subject_id: %v", query)
				http.NotFound(w, r)
				return
			}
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
	wantCast := []string{"林原めぐみ", "大塚明夫"}
	wantDirectors := []string{"今敏"}
	wantCastMembers := []CastMember{
		{Name: "林原めぐみ", Character: "千叶敦子", Role: "cast", ProfileURL: "https://img.example/hayashibara.jpg"},
		{Name: "大塚明夫", Character: "粉川利美", Role: "cast", ProfileURL: "https://img.example/otsuka.jpg"},
		{Name: "今敏", Role: "director", ProfileURL: "https://img.example/kon.jpg"},
	}
	if err != nil || detail.ScrapeCandidate != want || detail.Rating != 8.2 || !maps.Equal(detail.ExternalIDs, map[string]string{BangumiID: "71"}) ||
		!slices.Equal(detail.Cast, wantCast) || !slices.Equal(detail.Directors, wantDirectors) || !slices.Equal(detail.CastMembers, wantCastMembers) {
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
	wantS2 := []ScrapeEpisode{
		{Episode: 1, Title: "第二季第一集", Overview: "Sequel plot", AirDate: "2007-01-01", RuntimeSec: 1440},
	}
	if err != nil || !slices.Equal(episodes, wantS2) || pageStarts.Load() != 3 {
		t.Fatalf("season 2 returned %+v, %v after %d requests", episodes, err, pageStarts.Load())
	}
	episodes, err = provider.GetSeason(ctx, SeasonRequest{req, 3})
	if err != nil || episodes != nil || pageStarts.Load() != 3 {
		t.Fatalf("missing season 3 returned %+v, %v after %d requests", episodes, err, pageStarts.Load())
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

func TestBuiltinScraperHonorsProxyPreference(t *testing.T) {
	var proxied atomic.Int32
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		proxied.Add(1)
		if r.Host != "bangumi.test" || r.URL.Path != "/v0/search/subjects" {
			t.Errorf("unexpected proxied request: host=%q url=%s", r.Host, r.URL)
			http.NotFound(w, r)
			return
		}
		io.WriteString(w, `{"data":[{"id":841,"name":"パプリカ","name_cn":"红辣椒","date":"2006-11-25"}]}`)
	}))
	defer proxy.Close()
	t.Cleanup(netutil.BindProxyPreference(func() string { return proxy.URL }))

	provider, err := NewBangumi(BangumiOptions{BaseURL: "http://bangumi.test"})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	candidates, err := provider.Search(ctx, ScrapeQuery{Kind: "movie", Title: "红辣椒", Language: "zh-CN"})
	if err != nil {
		t.Fatalf("expected proxied Bangumi search to succeed, got %v (proxy hits=%d)", err, proxied.Load())
	}
	if proxied.Load() != 1 || len(candidates) != 1 || candidates[0].ExternalID != "841" || candidates[0].Title != "红辣椒" {
		t.Fatalf("unexpected proxied candidates: %+v (proxy hits=%d)", candidates, proxied.Load())
	}
}

func TestBangumiSeasonDetailResolvesSameUniverseSequelAndDirectSeason(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v0/subjects/309311":
			io.WriteString(w, `{"id":309311,"name":"Cyberpunk: Edgerunners","name_cn":"赛博朋克：边缘行者","date":"2022-09-13","summary":"David story","images":{"large":"https://lain.bgm.tv/pic/cover/l/39/83/309311_dJU58.jpg"},"rating":{"score":8.3},"meta_tags":["科幻","日本"]}`)
		case "/v0/subjects/309311/characters":
			io.WriteString(w, `[{"id":1,"name":"David","relation":"主角","actors":[{"id":10,"name":"KENN"}]}]`)
		case "/v0/subjects/309311/persons":
			io.WriteString(w, `[{"id":100,"name":"今石洋之","relation":"导演"}]`)
		case "/v0/subjects/309311/subjects":
			io.WriteString(w, `[
				{"id":65759,"type":4,"relation":"游戏","name":"Cyberpunk 2077","name_cn":"赛博朋克 2077"},
				{"id":513878,"type":2,"relation":"相同世界观","name":"Cyberpunk: Edgerunners 2","name_cn":"赛博朋克：边缘行者 2"}
			]`)
		case "/v0/subjects/513878":
			io.WriteString(w, `{"id":513878,"name":"Cyberpunk: Edgerunners 2","name_cn":"赛博朋克：边缘行者 2","date":"2026-10-20","summary":"Weak and D story","images":{"large":"https://lain.bgm.tv/pic/cover/l/db/94/513878_5f77g.jpg"},"rating":{"score":5.4},"meta_tags":["科幻","战斗"]}`)
		case "/v0/subjects/513878/characters":
			io.WriteString(w, `[
				{"id":2,"name":"Weak Kingsley","relation":"主角","actors":[{"id":20,"name":"利根健太朗"}]},
				{"id":3,"name":"D","relation":"主角","actors":[{"id":21,"name":"内山昂輝"}]}
			]`)
		case "/v0/subjects/513878/persons":
			io.WriteString(w, `[{"id":200,"name":"五十嵐海","relation":"导演"}]`)
		case "/v0/subjects/513878/subjects":
			io.WriteString(w, `[{"id":309311,"type":2,"relation":"相同世界观","name":"Cyberpunk: Edgerunners","name_cn":"赛博朋克：边缘行者"}]`)
		case "/v0/episodes":
			switch r.URL.Query().Get("subject_id") {
			case "513878":
				io.WriteString(w, `{"total":1,"data":[{"ep":1,"name":"Last chance for a slow dance","name_cn":"最后一支慢舞","airdate":"2026-10-20","duration":"28m"}]}`)
			default:
				http.NotFound(w, r)
			}
		default:
			t.Errorf("unexpected Bangumi request: %s", r.URL)
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	provider, err := NewBangumi(BangumiOptions{BaseURL: server.URL, Client: server.Client()})
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()

	if _, err := provider.GetDetail(ctx, DetailRequest{Kind: "series", ExternalID: "309311", Language: "zh-CN"}); err != nil {
		t.Fatal(err)
	}
	season2, err := provider.GetSeasonDetail(ctx, SeasonRequest{DetailRequest: DetailRequest{Kind: "series", ExternalID: "309311", Language: "zh-CN"}, Season: 2})
	if err != nil {
		t.Fatal(err)
	}
	if season2.Detail.Title != "赛博朋克：边缘行者 2" || season2.Detail.Year != 2026 || season2.Detail.Rating != 5.4 ||
		season2.Detail.Overview != "Weak and D story" || season2.Detail.ExternalIDs[BangumiID] != "513878" ||
		!slices.Equal(season2.Detail.Directors, []string{"五十嵐海"}) ||
		!slices.Equal(season2.Detail.Cast, []string{"利根健太朗", "内山昂輝"}) {
		t.Fatalf("unexpected Season 2 detail: %+v", season2.Detail)
	}
	if len(season2.Episodes) != 1 || season2.Episodes[0].Title != "最后一支慢舞" {
		t.Fatalf("unexpected Season 2 episodes: %+v", season2.Episodes)
	}

	directS2, err := provider.GetSeasonDetail(ctx, SeasonRequest{DetailRequest: DetailRequest{Kind: "series", ExternalID: "513878", Language: "zh-CN"}, Season: 2})
	if err != nil {
		t.Fatal(err)
	}
	if directS2.Detail.Title != "赛博朋克：边缘行者 2" || len(directS2.Episodes) != 1 || directS2.Episodes[0].Title != "最后一支慢舞" {
		t.Fatalf("unexpected direct Season 2 result: %+v", directS2)
	}
}
