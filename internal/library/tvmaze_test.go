package library

import (
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
)

func TestTVmazeSearchDetailAndSeason(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assertBuiltinScraperRequest(t, r, http.MethodGet)
		switch r.URL.Path {
		case "/search/shows":
			if query := r.URL.Query().Get("q"); query != "Northern & Lights" {
				t.Errorf("search query = %q", query)
			}
			io.WriteString(w, `[{"show":{"id":6,"name":"Northern & Lights","premiered":"2019-05-01",
				"summary":"<p>A <b>bright</b> night &amp; a dream.</p>","image":{"medium":"https://img.example/medium.jpg"}}},
				{"show":{"id":7,"name":"Sparse","premiered":null,"summary":null,"image":null}},{"show":null}]`)
		case "/shows/6":
			io.WriteString(w, `{"id":6,"name":"Northern & Lights","premiered":"2019-05-01",
				"summary":"<p>A <b>bright</b> night &amp; a dream.</p>","image":{"original":"https://img.example/original.jpg","medium":"https://img.example/medium.jpg"},
				"rating":{"average":8.7},"externals":{"imdb":"tt12345","thetvdb":123}}`)
		case "/shows/7":
			io.WriteString(w, `{"id":7,"rating":{"average":null},"externals":{"imdb":null,"thetvdb":null}}`)
		case "/shows/6/episodes":
			io.WriteString(w, `[
				{"season":1,"number":1,"name":"Wrong season"},
				{"season":2,"number":1,"name":"New season","summary":"<p>One</p><p>Two</p>","airdate":"2020-08-10","runtime":45,
					"image":{"original":"https://img.example/still.jpg","medium":"https://img.example/small.jpg"}},
				{"season":2,"number":2,"name":"Second","runtime":null,"image":{"medium":"https://img.example/small.jpg"}},
				{"season":2,"number":null,"name":"Unnumbered special"}]`)
		default:
			t.Errorf("unexpected request %s", r.URL)
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	provider, err := NewTVmaze(TVmazeOptions{BaseURL: server.URL, Client: server.Client()})
	if err != nil {
		t.Fatal(err)
	}
	if provider.ID() != TVmazeID || provider.Name() != "TVmaze" || !slices.Equal(provider.Kinds(), []string{"series"}) {
		t.Fatalf("provider identity: %s %s %v", provider.ID(), provider.Name(), provider.Kinds())
	}
	ctx := t.Context()
	candidates, err := provider.Search(ctx, ScrapeQuery{Kind: "series", Title: "Northern & Lights"})
	want := ScrapeCandidate{ExternalID: "6", Title: "Northern & Lights", Year: 2019,
		Overview: "A bright night & a dream.", PosterURL: "https://img.example/medium.jpg"}
	if err != nil || !slices.Equal(candidates, []ScrapeCandidate{want, {ExternalID: "7", Title: "Sparse"}}) {
		t.Fatalf("search returned %+v, %v", candidates, err)
	}
	req := DetailRequest{Kind: "series", ExternalID: "6"}
	detail, err := provider.GetDetail(ctx, req)
	want.PosterURL = "https://img.example/original.jpg"
	if err != nil || detail.ScrapeCandidate != want || detail.Rating != 8.7 ||
		!maps.Equal(detail.ExternalIDs, map[string]string{TVmazeID: "6", "imdb": "tt12345", "tvdb": "123"}) {
		t.Fatalf("detail returned %+v, %v", detail, err)
	}
	sparse, err := provider.GetDetail(ctx, DetailRequest{ExternalID: "7"})
	if err != nil || sparse.Rating != 0 || !maps.Equal(sparse.ExternalIDs, map[string]string{TVmazeID: "7"}) {
		t.Fatalf("sparse detail returned %+v, %v", sparse, err)
	}
	episodes, err := provider.GetSeason(ctx, SeasonRequest{req, 2})
	wantEpisodes := []ScrapeEpisode{
		{Episode: 1, Title: "New season", Overview: "One Two", StillURL: "https://img.example/still.jpg", AirDate: "2020-08-10", RuntimeSec: 2700},
		{Episode: 2, Title: "Second", StillURL: "https://img.example/small.jpg"},
	}
	if err != nil || !slices.Equal(episodes, wantEpisodes) {
		t.Fatalf("episodes returned %+v, %v", episodes, err)
	}
}

func TestStripHTMLTags(t *testing.T) {
	for raw, want := range map[string]string{
		"": "",
		"\n<p>A&nbsp;<em>bright</em> light</p><p>Then <span>darkness</span>.</p>":                      "A bright light Then darkness.",
		`<p data-note=">">2 < 3 &amp; &lt;literal&gt; <!-- hidden --> Bee<b>Player</b><BR /> Done</p>`: "2 < 3 & <literal> BeePlayer Done",
		"\tAlready   plain\n": "Already plain",
	} {
		if got := stripHTMLTags(raw); got != want {
			t.Errorf("stripHTMLTags(%q) = %q, want %q", raw, got, want)
		}
	}
}
