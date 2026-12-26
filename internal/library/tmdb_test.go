package library

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestTMDBMirrorSearchDetailAndSeason(t *testing.T) {
	localized := map[string]string{"zh-CN": "北极光", "en-US": "Northern Lights", "ja-JP": "北極光", "ko-KR": "오로라"}
	languages := make(chan string, 24)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		languages <- q.Get("language")
		if q.Get("api_key") != "key-with-+&" || r.Header.Get("Accept") != "application/json" {
			t.Errorf("bad TMDB request %s", r.URL.Path)
		}
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/mirror/3/search/movie":
			if q.Get("year") != "2020" || q.Get("query") != "北极 光" || q.Get("include_adult") != "false" {
				t.Error("missing movie search parameters")
			}
			io.WriteString(w, `{"results":[{"id":8,"title":"北极光","original_title":"Northern Lights","release_date":"2020-01-04"}]}`)
		case "/mirror/3/search/tv":
			if q.Get("first_air_date_year") != "2021" || q.Get("query") != "Northern Lights" {
				t.Error("missing TV search parameters")
			}
			io.WriteString(w, `{"results":[{"id":10,"name":"Northern Lights","original_name":"Northern Lights","first_air_date":"2021-01-04"}]}`)
		case "/mirror/3/movie/8":
			if q.Get("append_to_response") != "external_ids" {
				t.Error("missing external IDs request")
			}
			title := localized[q.Get("language")]
			io.WriteString(w, `{"id":8,"title":"`+title+`","original_title":"Northern Lights","release_date":"2020-01-04",
				"overview":"Summary","vote_average":8.2,"poster_path":"/poster.jpg","backdrop_path":"/backdrop.jpg","imdb_id":"tt848"}`)
		case "/mirror/3/tv/10":
			io.WriteString(w, `{"id":10,"name":"北极光","original_name":"Northern Lights","first_air_date":"2021-01-04",
				"external_ids":{"imdb_id":"tt1010","tvdb_id":55},"poster_path":"//other.test/image.jpg"}`)
		case "/mirror/3/tv/10/season/2":
			io.WriteString(w, `{"episodes":[{"episode_number":1,"name":"Beginnings","overview":"An introduction","runtime":43,
				"still_path":"/still.jpg","air_date":"2021-02-01"}]}`)
		case "/mirror/3/tv/10/season/2/episode/1":
			io.WriteString(w, `{"episode_number":1,"name":"Beginnings","runtime":43,"still_path":"/still.jpg"}`)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()
	tmdb, err := NewTMDB(TMDBOptions{APIKey: "key-with-+&", BaseURL: server.URL + "/mirror/3", ImageBaseURL: server.URL + "/images"})
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	movies, err := tmdb.Search(ctx, ScrapeQuery{Kind: "movie", Title: "北极 光", Year: 2020})
	if err != nil || len(movies) != 1 || movies[0].ExternalID != "8" || movies[0].Year != 2020 {
		t.Fatalf("movie search %+v %v", movies, err)
	}
	if language := <-languages; language != "zh-CN" {
		t.Fatalf("default language %q", language)
	}
	shows, err := tmdb.Search(ctx, ScrapeQuery{Kind: "series", Title: "Northern Lights", Year: 2021, Language: "en-US"})
	if err != nil || len(shows) != 1 || shows[0].ExternalID != "10" || shows[0].Year != 2021 {
		t.Fatalf("TV search %+v %v", shows, err)
	}
	<-languages
	for language, title := range localized {
		detail, err := tmdb.GetDetail(ctx, DetailRequest{Kind: "movie", ExternalID: "8", Language: language})
		if err != nil || detail.Title != title || detail.OriginalTitle != "Northern Lights" ||
			detail.Overview != "Summary" || detail.Rating != 8.2 || detail.ExternalIDs["imdb"] != "tt848" ||
			detail.PosterURL != server.URL+"/images/w500/poster.jpg" || detail.BackdropURL != server.URL+"/images/w1280/backdrop.jpg" {
			t.Fatalf("movie detail in %s: %+v %v", language, detail, err)
		}
		if got := <-languages; got != language {
			t.Fatalf("request language %q, want %q", got, language)
		}
	}
	request := DetailRequest{Kind: "series", ExternalID: "10", Language: "ja-JP"}
	tv, err := tmdb.GetDetail(ctx, request)
	if err != nil || tv.PosterURL != "" || tv.ExternalIDs["tvdb"] != "55" || tv.Year != 2021 {
		t.Fatalf("TV detail %+v %v", tv, err)
	}
	season := SeasonRequest{DetailRequest: request, Season: 2}
	episodes, err := tmdb.GetSeason(ctx, season)
	if err != nil || len(episodes) != 1 || episodes[0].Episode != 1 || episodes[0].RuntimeSec != 2580 ||
		episodes[0].StillURL != server.URL+"/images/w500/still.jpg" || episodes[0].AirDate != "2021-02-01" {
		t.Fatalf("season %+v %v", episodes, err)
	}
	episode, err := tmdb.GetEpisode(ctx, season, 1)
	if err != nil || episode.Title != "Beginnings" || episode.StillURL == "" {
		t.Fatalf("episode %+v %v", episode, err)
	}
	if _, err := tmdb.GetDetail(ctx, DetailRequest{Kind: "movie", ExternalID: "3"}); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("missing movie %v", err)
	}
	if _, err := tmdb.GetDetail(ctx, DetailRequest{Kind: "movie", ExternalID: "../../secret"}); !errors.Is(err, fs.ErrInvalid) {
		t.Fatalf("invalid movie ID %v", err)
	}
}

func TestTMDBFailureDoesNotDiscloseKey(t *testing.T) {
	const secret = "secret-tmdb-key"
	other := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		t.Error("TMDB forwarded request to a different origin")
	}))
	defer other.Close()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Query().Get("query") {
		case "blocked":
			http.Redirect(w, r, other.URL+"/?api_key="+secret, http.StatusTemporaryRedirect)
		case "broken":
			io.WriteString(w, `{"broken":`)
		case "limited":
			w.WriteHeader(http.StatusTooManyRequests)
		case "wait":
			<-r.Context().Done()
		}
	}))
	defer server.Close()
	tmdb, err := NewTMDB(TMDBOptions{APIKey: secret, BaseURL: server.URL})
	if err != nil {
		t.Fatal(err)
	}
	for _, query := range []string{"blocked", "broken", "limited", "wait"} {
		t.Run(query, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 150*time.Millisecond)
			defer cancel()
			_, err := tmdb.Search(ctx, ScrapeQuery{Kind: "movie", Title: query})
			if err == nil || strings.Contains(err.Error(), secret) {
				t.Fatalf("expected a redacted error, got %v", err)
			}
			if query == "wait" && !errors.Is(err, context.DeadlineExceeded) {
				t.Fatalf("HTTP request ignored deadline: %v", err)
			}
		})
	}
}
