package library

import (
	"encoding/json"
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
			if got := r.URL.Query().Get("embed"); got != "cast" {
				t.Errorf("shows/6 embed query = %q, want cast", got)
			}
			io.WriteString(w, `{"id":6,"name":"Northern & Lights","language":"English","premiered":"2019-05-01",
				"summary":"<p>A <b>bright</b> night &amp; a dream.</p>","image":{"original":"https://img.example/original.jpg","medium":"https://img.example/medium.jpg"},
				"rating":{"average":8.7},"externals":{"imdb":"tt12345","thetvdb":123},
				"_embedded":{"cast":[
					{"person":{"name":"Actor One","image":{"original":"https://img.example/a1.jpg"}},"character":{"name":"Hero"}},
					{"person":{"name":"Actor One","image":{"medium":"https://img.example/a1-dup.jpg"}},"character":{"name":"Hero Clone"}},
					{"person":{"name":"Actor Two","image":{"medium":"https://img.example/a2.jpg"}},"character":{"name":"Sidekick"}}
				]}}`)
		case "/shows/6/images":
			io.WriteString(w, `[
				{"type":"poster","main":true,"resolutions":{"original":{"url":"https://img.example/poster-hi.jpg","width":680,"height":1000}}},
				{"type":"background","main":false,"resolutions":{"original":{"url":"https://img.example/bg-small.jpg","width":1280,"height":720}}},
				{"type":"background","main":true,"resolutions":{"original":{"url":"https://img.example/bg-hd.jpg","width":1920,"height":1080}}},
				{"type":"typography","resolutions":{"original":{"url":"https://img.example/title.png","width":800,"height":200}}}
			]`)
		case "/shows/7":
			io.WriteString(w, `{"id":7,"rating":{"average":null},"externals":{"imdb":null,"thetvdb":null}}`)
		case "/shows/7/images":
			io.WriteString(w, `[]`)
		case "/lookup/shows":
			if r.URL.Query().Get("imdb") == "tt12345" || r.URL.Query().Get("thetvdb") == "123" {
				io.WriteString(w, `{"id":6}`)
				return
			}
			http.NotFound(w, r)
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
	req := DetailRequest{Kind: "series", ExternalID: "6", Language: "en-US"}
	detail, err := provider.GetDetail(ctx, req)
	want.PosterURL = "https://img.example/original.jpg"
	wantCast := []string{"Actor One", "Actor Two"}
	wantCastMembers := []CastMember{
		{Name: "Actor One", Character: "Hero", Role: "cast", ProfileURL: "https://img.example/a1.jpg"},
		{Name: "Actor Two", Character: "Sidekick", Role: "cast", ProfileURL: "https://img.example/a2.jpg"},
	}
	if err != nil || detail.ScrapeCandidate != want || detail.Rating != 0 || len(detail.Ratings) != 0 || detail.BackdropURL != "https://img.example/bg-hd.jpg" ||
		detail.LogoURL != "" ||
		!maps.Equal(detail.ExternalIDs, map[string]string{TVmazeID: "6", "imdb": "tt12345", "tvdb": "123"}) ||
		!slices.Equal(detail.Cast, wantCast) || !slices.Equal(detail.CastMembers, wantCastMembers) {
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
	if extID, err := provider.LookupExternalID(ctx, "series", map[string]string{"imdb": "tt12345"}, ""); err != nil || extID != "6" {
		t.Fatalf("imdb lookup = %q, %v", extID, err)
	}
	if extID, err := provider.LookupExternalID(ctx, "series", map[string]string{"tvdb": "123"}, ""); err != nil || extID != "6" {
		t.Fatalf("tvdb lookup = %q, %v", extID, err)
	}
	if extID, err := provider.LookupExternalID(ctx, "series", map[string]string{"imdb": "tt99999"}, ""); err != nil || extID != "" {
		t.Fatalf("missing lookup = %q, %v", extID, err)
	}

	// Replies written by older releases still contain the original scalar score.
	db := openWorkTest(t, ":memory:")
	queue := NewScrapeQueue(db, new(ScraperRegistry), ScrapeQueueOptions{Interval: -1})
	legacy := ScrapeDetail{ScrapeCandidate: ScrapeCandidate{ExternalID: "6", Title: "Cached title"}, Rating: 8.7}
	legacy.LogoURL = "https://static.tvmaze.com/uploads/images/original_untouched/title.png"
	_, err = scrapeRequest(ctx, queue, provider, "detail", req, func() (ScrapeDetail, error) {
		return legacy, nil
	}, cacheableDetail)
	if err != nil {
		t.Fatal(err)
	}
	cached, err := queue.ProviderDetail(ctx, provider, req)
	if err != nil || cached.Title != legacy.Title || cached.Rating != 0 || cached.LogoURL != "" {
		t.Fatalf("cached detail returned %+v, %v", cached, err)
	}
}

func TestTVmazeLegacyMetadataIsExcludedFromCatalogAndWorks(t *testing.T) {
	ctx := t.Context()
	db := openWorkTest(t, ":memory:")
	const ids = `{"tvmaze":"6","imdb":"tt12345","tmdb":"7"}`
	item := MediaItem{ID: "show", Kind: "series", Title: "Northern Lights", ExternalIDsJSON: ids}
	if err := db.PutMediaItem(ctx, item); err != nil {
		t.Fatal(err)
	}
	work, err := db.GetWork(ctx, item.ID)
	if err != nil {
		t.Fatal(err)
	}
	tvmaze := MediaRating{Source: TVmazeID, Value: 8.7, Scale: 10}
	tmdb := MediaRating{Source: TMDBID, Value: 7.5, Scale: 10}
	meta := MediaMetadata{
		LogoURL: "https://static.tvmaze.com/uploads/images/original_untouched/title.png",
		Ratings: []MediaRating{tvmaze, tmdb},
		Seasons: map[int]SeasonMetadata{1: {Title: "Premiere", Rating: tvmaze.Value, Ratings: []MediaRating{tvmaze}}},
	}
	item.Rating, item.MetadataJSON = tvmaze.Value, EncodeMediaMetadata(meta)
	if _, err := db.db.Execute(ctx, "UPDATE media_items SET rating=?, metadata_json=? WHERE id=?", item.Rating, item.MetadataJSON, item.ID); err != nil {
		t.Fatal(err)
	}
	work.Item.Rating, work.Item.MetadataJSON = item.Rating, item.MetadataJSON
	itemJSON, err := json.Marshal(work.Item)
	if err != nil {
		t.Fatal(err)
	}
	translations, err := json.Marshal(map[string]WorkTranslation{"en": {Title: item.Title, Metadata: meta}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.db.Execute(ctx, "UPDATE works SET item=?, translations=? WHERE id=?", string(itemJSON), string(translations), work.ID); err != nil {
		t.Fatal(err)
	}
	check := func(got MediaItem) {
		t.Helper()
		meta := DecodeMediaMetadata(got.MetadataJSON)
		season := meta.Seasons[1]
		if got.Rating != tmdb.Value || !slices.Equal(meta.Ratings, []MediaRating{tmdb}) || meta.LogoURL != "" ||
			season.Rating != 0 || len(season.Ratings) != 0 || season.Title != "Premiere" || decodeExternalIDs(got.ExternalIDsJSON)[TVmazeID] != "6" {
			t.Fatalf("legacy item returned %+v", got)
		}
	}
	got, err := db.GetMediaItem(ctx, item.ID)
	if err != nil {
		t.Fatal(err)
	}
	check(got)
	catalog, err := db.ReadCatalog(ctx)
	if err != nil || len(catalog.Items) != 1 {
		t.Fatalf("catalog returned %+v, %v", catalog.Items, err)
	}
	check(catalog.Items[0])
	work, err = db.GetWork(ctx, work.ID)
	if err != nil {
		t.Fatal(err)
	}
	check(work.Localized("en").Item)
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

func TestTVmazeGetSeasonDetail(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/shows/48945/seasons":
			io.WriteString(w, `[
				{"id":1,"number":1,"name":"","premiereDate":"2022-09-13","image":null,"summary":null},
				{"id":2,"number":2,"name":"Edgerunners 2","premiereDate":"2026-10-20","image":{"original":"https://img.example/s2-poster.jpg"},"summary":"<p>Season 2 plot</p>"}
			]`)
		case "/shows/48945/episodes":
			io.WriteString(w, `[{"season":2,"number":1,"name":"Last Chance","airdate":"2026-10-20","runtime":28,"image":{"original":"https://img.example/s2e1.jpg"}}]`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	provider, err := NewTVmaze(TVmazeOptions{BaseURL: server.URL, Client: server.Client()})
	if err != nil {
		t.Fatal(err)
	}
	sc, err := provider.GetSeasonDetail(t.Context(), SeasonRequest{DetailRequest: DetailRequest{Kind: "series", ExternalID: "48945"}, Season: 2})
	if err != nil {
		t.Fatal(err)
	}
	if sc.Detail.Title != "Edgerunners 2" || sc.Detail.Year != 2026 || sc.AirDate != "2026-10-20" ||
		sc.Detail.Overview != "Season 2 plot" || sc.Detail.PosterURL != "https://img.example/s2-poster.jpg" ||
		len(sc.Episodes) != 1 || sc.Episodes[0].StillURL != "https://img.example/s2e1.jpg" {
		t.Fatalf("unexpected TVmaze season detail: %+v", sc)
	}
}

// Calendar seasons can restart their episode numbers every January. Isolate
// ambiguous dates here because the live catalog changes every week.
func TestCalendarEpisodeStills(t *testing.T) {
	t.Run("user finds a translated series and gets only unambiguous episode images from the matching air dates", func(t *testing.T) {
		// Given a translated series and a catalog using calendar years for seasons.
		const show = `{"id":5429,"name":"Detective Conan","premiered":"1996-01-08"}`
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/search/shows":
				io.WriteString(w, `[{"show":`+show+`}]`)
			case "/shows/5429/akas":
				io.WriteString(w, `[{"name":"名侦探柯南"}]`)
			case "/shows/5429":
				io.WriteString(w, show)
			case "/shows/5429/episodes":
				io.WriteString(w, `[
			{"season":1996,"number":1,"airdate":"1996-01-08","image":{"original":"https://img.example/one.jpg"}},
			{"season":1997,"number":1,"airdate":"1997-01-13","image":{"original":"https://img.example/forty-three.jpg"}},
			{"season":1997,"number":2,"airdate":"1997-01-20","image":{"original":"https://img.example/a.jpg"}},
			{"season":1997,"number":3,"airdate":"1997-01-20","image":{"original":"https://img.example/b.jpg"}}]`)
			default:
				io.WriteString(w, `[]`)
			}
		}))
		defer server.Close()
		ctx := t.Context()
		db, err := Open(ctx, ":memory:")
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		s := NewService(db, nil, nil, nil, ScrapeQueueOptions{Interval: -1})
		p, err := NewTVmaze(TVmazeOptions{BaseURL: server.URL})
		if err != nil {
			t.Fatal(err)
		}
		if err = s.Scrapers.RegisterProvider(p); err != nil {
			t.Fatal(err)
		}
		if err = db.PutMediaItem(ctx, MediaItem{ID: "series", Kind: "series", Title: "名侦探柯南", LocalTitle: true, Year: 1996}); err != nil {
			t.Fatal(err)
		}
		for _, ep := range []Episode{
			{ID: "1", EpisodeNum: 1, AirDate: "1996-01-08"}, {ID: "43", EpisodeNum: 43, AirDate: "1997-01-13"},
			{ID: "44", EpisodeNum: 44, AirDate: "1997-01-20"}, {ID: "45", EpisodeNum: 45},
		} {
			ep.SeriesID, ep.SeasonNum = "series", 1
			if err = db.PutEpisode(ctx, ep); err != nil {
				t.Fatal(err)
			}
		}
		// When the series is enriched.
		if err = s.ScrapeQueue.Run(ctx, "series"); err != nil {
			t.Fatal(err)
		}
		// Then year boundaries do not reset the number or assign an unrelated still.
		rows, err := db.ListEpisodes(ctx, "series")
		if err != nil || len(rows) != 4 || rows[0].StillKey != "https://img.example/one.jpg" || rows[1].StillKey != "https://img.example/forty-three.jpg" || rows[2].StillKey != "" || rows[3].StillKey != "" {
			t.Fatalf("wrong episode artwork: %+v (%v)", rows, err)
		}
	})
}
