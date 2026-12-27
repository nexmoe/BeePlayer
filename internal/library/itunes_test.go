package library

import (
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
)

func TestITunesSearchLookupAndStorefrontFallback(t *testing.T) {
	const movie = `{"wrapperType":"track","kind":"feature-movie","trackId":11,"trackName":"A & B",
		"releaseDate":"2006-11-25T00:00:00Z","longDescription":"Long description","shortDescription":"Short description",
		"artworkUrl100":"https://img.example/movie/100x100bb.jpg?token=100x100bb"}`
	const season = `{"wrapperType":"collection","collectionId":22,"artistName":"Network",
		"collectionName":"Lantern, Season 2","releaseDate":"2023-09-01","longDescription":"From the second season",
		"artworkUrl100":"https://img.example/show/100x100.png"}`
	type requestLog struct{ path, country, entity string }
	calls := make(chan requestLog, 20)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assertBuiltinScraperRequest(t, r, http.MethodGet)
		q := r.URL.Query()
		country, entity := q.Get("country"), q.Get("entity")
		calls <- requestLog{r.URL.Path, country, entity}
		switch {
		case r.URL.Path == "/search" && entity == "movie":
			if q.Get("term") != "A & B" || q.Get("media") != "movie" || q.Get("limit") != "10" {
				t.Errorf("movie search query: %v", q)
			}
			if country == "cn" {
				io.WriteString(w, `{"resultCount":0,"results":[]}`)
			} else {
				io.WriteString(w, `{"resultCount":1,"results":[`+movie+`]}`)
			}
		case r.URL.Path == "/search" && entity == "tvSeason":
			if q.Get("term") != "Lantern" || q.Get("media") != "tvShow" || q.Get("limit") != "10" {
				t.Errorf("series search query: %v", q)
			}
			io.WriteString(w, `{"resultCount":2,"results":[`+season+`,
				{"collectionId":23,"collectionName":"Localized bundle","artistName":"Lantern"}]}`)
		case r.URL.Path == "/lookup" && q.Get("id") == "11" && entity == "":
			if country == "cn" {
				http.NotFound(w, r)
			} else {
				io.WriteString(w, `{"results":[{"trackId":99,"trackName":"Wrong movie"},`+movie+`]}`)
			}
		case r.URL.Path == "/lookup" && q.Get("id") == "22" && entity == "":
			io.WriteString(w, `{"results":[`+season+`]}`)
		case r.URL.Path == "/lookup" && q.Get("id") == "22" && entity == "tvEpisode":
			if country == "kr" {
				io.WriteString(w, `{"results":[`+season+`]}`)
			} else {
				io.WriteString(w, `{"results":[`+season+`,
					{"wrapperType":"track","kind":"tv-episode","trackNumber":3,"trackName":"Nightfall","shortDescription":"Episode synopsis",
						"releaseDate":"2023-09-01T00:00:00Z","trackTimeMillis":1450123},
					{"wrapperType":"track","kind":"tv-episode","trackNumber":4,"collectionId":22,"trackName":"Dawn","longDescription":"Long synopsis"},
					{"wrapperType":"track","kind":"feature-movie","trackNumber":7},
					{"wrapperType":"collection","kind":"tv-episode","trackNumber":8},
					{"wrapperType":"track","kind":"tv-episode","trackNumber":9,"collectionId":99}]}`)
			}
		default:
			t.Errorf("unexpected request %s", r.URL)
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	provider, err := NewITunes(ITunesOptions{BaseURL: server.URL, Client: server.Client()})
	if err != nil {
		t.Fatal(err)
	}
	if provider.ID() != ITunesID || provider.Name() != "Apple TV" || !slices.Equal(provider.Kinds(), []string{"movie", "series"}) {
		t.Fatalf("provider identity: %s %s %v", provider.ID(), provider.Name(), provider.Kinds())
	}
	ctx := t.Context()
	movieCandidates, err := provider.Search(ctx, ScrapeQuery{Kind: "movie", Title: "A & B", Language: "zh-Hans"})
	wantMovie := ScrapeCandidate{ExternalID: "11", Title: "A & B", Year: 2006, Overview: "Long description", PosterURL: "https://img.example/movie/1200x1200bb.jpg?token=100x100bb"}
	if err != nil || !slices.Equal(movieCandidates, []ScrapeCandidate{wantMovie}) {
		t.Fatalf("movie search returned %+v, %v", movieCandidates, err)
	}
	showCandidates, err := provider.Search(ctx, ScrapeQuery{Kind: "series", Title: "Lantern", Language: "zh-Hant-TW"})
	wantSeason := ScrapeCandidate{ExternalID: "22", Title: "Lantern", Year: 2023, Overview: "From the second season", PosterURL: "https://img.example/show/1200x1200bb.png"}
	if err != nil || !slices.Equal(showCandidates, []ScrapeCandidate{wantSeason, {ExternalID: "23", Title: "Lantern"}}) {
		t.Fatalf("series search returned %+v, %v", showCandidates, err)
	}
	for _, tc := range []struct {
		kind, language string
		want           ScrapeCandidate
	}{{"movie", "zh-CN", wantMovie}, {"series", "ja-JP", wantSeason}} {
		detail, err := provider.GetDetail(ctx, DetailRequest{Kind: tc.kind, ExternalID: tc.want.ExternalID, Language: tc.language})
		if err != nil || detail.ScrapeCandidate != tc.want || !maps.Equal(detail.ExternalIDs, map[string]string{ITunesID: tc.want.ExternalID}) {
			t.Fatalf("%s lookup returned %+v, %v", tc.kind, detail, err)
		}
	}
	req := DetailRequest{Kind: "series", ExternalID: "22", Language: "ko"}
	episodes, err := provider.GetSeason(ctx, SeasonRequest{req, 2})
	wantEpisodes := []ScrapeEpisode{
		{Episode: 3, Title: "Nightfall", Overview: "Episode synopsis", AirDate: "2023-09-01T00:00:00Z", RuntimeSec: 1450.123},
		{Episode: 4, Title: "Dawn", Overview: "Long synopsis"},
	}
	if err != nil || !slices.Equal(episodes, wantEpisodes) {
		t.Fatalf("episodes returned %+v, %v", episodes, err)
	}
	episodes, err = provider.GetSeason(ctx, SeasonRequest{req, 1})
	if err != nil || len(episodes) > 0 {
		t.Fatalf("other season returned %+v, %v", episodes, err)
	}
	close(calls)
	var got []requestLog
	for call := range calls {
		got = append(got, call)
	}
	wantCalls := []requestLog{
		{"/search", "cn", "movie"}, {"/search", "us", "movie"}, {"/search", "tw", "tvSeason"},
		{"/lookup", "cn", ""}, {"/lookup", "us", ""}, {"/lookup", "jp", ""},
		{"/lookup", "kr", "tvEpisode"}, {"/lookup", "us", "tvEpisode"}, {"/lookup", "kr", "tvEpisode"},
	}
	if !slices.Equal(got, wantCalls) {
		t.Fatalf("requests %+v, want %+v", got, wantCalls)
	}
}

func TestITunesHelpers(t *testing.T) {
	for locale, country := range map[string]string{
		"": "us", "en-GB": "us", "zh-CN": "cn", "ZH-hans": "cn", "zh-TW": "tw",
		"zh-Hant": "tw", "ja": "jp", "ko-KR": "kr",
	} {
		want := []string{country}
		if country != "us" {
			want = append(want, "us")
		}
		if got := iTunesCountries(locale); !slices.Equal(got, want) {
			t.Errorf("countries for %q: %v, want %v", locale, got, want)
		}
	}
	for raw, want := range map[string]string{
		"https://img.example/100x100bb/100x100bb-85.jpg":       "https://img.example/100x100bb/100x100bb-85.jpg",
		"https://img.example/A%20B/100x100bb.jpg?crop=100x100": "https://img.example/A%20B/1200x1200bb.jpg?crop=100x100",
		"https://img.example/100x100.webp":                     "https://img.example/1200x1200bb.webp",
		"https://img.example/100x100bb":                        "https://img.example/1200x1200bb",
		"https://user:password@img.example/100x100.webp":       "",
		"": "",
	} {
		if got := upscaleITunesArtwork(raw); got != want {
			t.Errorf("artwork %q: %q, want %q", raw, got, want)
		}
	}
	for raw, want := range map[string]string{
		"Lantern – Season 2": "Lantern", "Lantern (Season 2)": "Lantern",
		"Lantern 第 2 季": "Lantern", "Lantern": "Lantern",
		"ランタン シーズン2": "ランタン", "랜턴 시즌 2": "랜턴",
	} {
		if got, _ := splitITunesSeason(raw); got != want {
			t.Errorf("season title %q: %q, want %q", raw, got, want)
		}
	}
}
