package library

import (
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
	"time"
)

func TestEnglishCatalogTitle(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		query := r.URL.Query()
		switch r.URL.Path {
		case "/search/tv":
			if query.Get("query") != "夜车" || query.Get("language") != "zh-CN" || query.Get("first_air_date_year") != "" {
				t.Errorf("unexpected series search: %s", r.URL)
			}
			io.WriteString(w, `{"results":[{"id":12,"name":"夜车","first_air_date":"2020-02-01"}]}`)
		case "/tv/12":
			if query.Get("language") != "en-US" {
				t.Errorf("unexpected detail language: %s", r.URL)
			}
			io.WriteString(w, `{"id":12,"name":"Night Train","first_air_date":"2020-02-01"}`)
		case "/tv/12/season/5":
			io.WriteString(w, `{"id":16,"name":"Season 5","air_date":"2025-02-01"}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	provider, err := NewTMDB(TMDBOptions{BaseURL: server.URL, APIKey: "test"})
	if err != nil {
		t.Fatal(err)
	}
	registry := new(ScraperRegistry)
	if err := registry.RegisterProvider(provider); err != nil {
		t.Fatal(err)
	}
	q := NewScrapeQueue(openWorkTest(t, ":memory:"), registry, ScrapeQueueOptions{Interval: -1})
	ctx := t.Context()
	for _, tc := range []struct {
		year int
		ids  map[string]string
		want string
	}{
		{2025, nil, "Night Train"},
		{2024, nil, ""},
		{0, map[string]string{TMDBID: "12"}, "Night Train"},
	} {
		if got := q.EnglishCatalogTitle(ctx, "series", "夜车 第五季", tc.year, tc.ids); got != tc.want {
			t.Errorf("year %d, IDs %v: got %q, want %q", tc.year, tc.ids, got, tc.want)
		}
	}
}

func TestEnglishCatalogTitleUsesLinkedProviderWithoutTMDB(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/lookup/shows":
			if r.URL.Query().Get("imdb") != "tt1234" {
				t.Errorf("unexpected external ID: %s", r.URL)
			}
			io.WriteString(w, `{"id":12}`)
		case "/shows/12":
			io.WriteString(w, `{"id":12,"name":"Night Train","premiered":"2020-02-01","externals":{"imdb":"tt1234"}}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	provider, err := NewTVmaze(TVmazeOptions{BaseURL: server.URL})
	if err != nil {
		t.Fatal(err)
	}
	registry := new(ScraperRegistry)
	if err := registry.RegisterProvider(provider); err != nil {
		t.Fatal(err)
	}
	q := NewScrapeQueue(openWorkTest(t, ":memory:"), registry, ScrapeQueueOptions{Interval: -1})
	if got := q.EnglishCatalogTitle(t.Context(), "series", "夜车 第五季", 2025, map[string]string{"imdb": "tt1234"}); got != "Night Train" {
		t.Errorf("linked English title = %q", got)
	}
}

func TestScrapeUILanguage(t *testing.T) {
	ctx := t.Context()
	db := openWorkTest(t, ":memory:")
	registry := new(ScraperRegistry)
	for _, data := range []struct{ id, title, overview, episode, season, genre string }{
		{"first", "Night Train", "English overview", "The meeting", "The journey", "Drama"},
		{"second", "夜车", "中文简介", "相遇", "旅程", "剧情"},
	} {
		p := seasonDetailTestScraper{
			mergeTestScraper: mergeTestScraper{testScraper: testScraper{id: data.id, kind: "series"}, detail: ScrapeDetail{
				ScrapeCandidate: ScrapeCandidate{Title: data.title, OriginalTitle: "Night Train", Overview: data.overview}, Genres: []string{data.genre}}},
			seasonDetails: map[int]ScrapeSeason{1: {Detail: ScrapeDetail{ScrapeCandidate: ScrapeCandidate{Title: data.season, Overview: data.overview}}, Episodes: []ScrapeEpisode{{Episode: 1, Title: data.episode, Overview: data.overview}}}},
		}
		if err := registry.RegisterProvider(p); err != nil {
			t.Fatal(err)
		}
	}
	item := MediaItem{ID: "night", Kind: "series", Title: "Night Train", ExternalIDsJSON: `{"first":"1","second":"2"}`}
	ep := Episode{ID: "n1", SeriesID: item.ID, SeasonNum: 1, EpisodeNum: 1}
	if err := db.PutMediaItem(ctx, item); err != nil {
		t.Fatal(err)
	}
	if err := db.PutEpisode(ctx, ep); err != nil {
		t.Fatal(err)
	}
	lang := "zh-CN"
	q := NewScrapeQueue(db, registry, ScrapeQueueOptions{LanguageFunc: func() string { return lang }, Interval: -1})
	for _, l := range []string{"zh-CN", "en-US", "zh-CN"} {
		lang = l
		if err := q.Run(ctx, item.ID); err != nil {
			t.Fatal(err)
		}
		got, err := db.GetMediaItem(ctx, item.ID)
		if err != nil {
			t.Fatal(err)
		}
		e, err := db.GetEpisode(ctx, ep.ID)
		if err != nil {
			t.Fatal(err)
		}
		m := DecodeMediaMetadata(got.MetadataJSON)
		if lang == "zh-CN" && (got.Title != "夜车" || got.Overview != "中文简介" || m.Seasons[1].Title != "旅程" || m.Seasons[1].Overview != "中文简介" || e.Title != "相遇" || e.Overview != "中文简介" || len(m.Genres) != 1 || m.Genres[0] != "剧情") {
			t.Errorf("Chinese UI got %q, %q, %q, %q, %v", got.Title, got.Overview, m.Seasons[1].Title, e.Title, m.Genres)
		}
		if lang == "en-US" && (got.Title != "Night Train" || got.Overview != "English overview" || e.Title != "The meeting") {
			t.Errorf("English UI got %q, %q", got.Title, e.Title)
		}
		if got.OriginalTitle != "Night Train" || m.ScrapeLanguage != lang {
			t.Error("original title or language tag changed")
		}
	}
}

func TestEnglishScrapeLocalizesSeasonCredits(t *testing.T) {
	// A known Douban subject wins over a TMDB lookup by match confidence.
	// That should not make Chinese credits outrank English ones.
	q := NewScrapeQueue(openWorkTest(t, ":memory:"), new(ScraperRegistry), ScrapeQueueOptions{Interval: -1})
	item := MediaItem{Kind: "series", Title: "Night Train"}
	matches := []scrapeMatch{}
	for _, tc := range []struct {
		id, name, director, character string
	}{
		{DoubanID, "约翰·史密斯", "简·多伊", "列车员"},
		{TMDBID, "John Smith", "Jane Doe", "Conductor"},
	} {
		d := ScrapeDetail{
			Directors: []string{tc.director}, Cast: []string{tc.name},
			CastMembers: []CastMember{{Name: tc.name, Character: tc.character, ProfileURL: tc.id + "/portrait"}},
		}
		matches = append(matches, scrapeMatch{
			provider: testScraper{id: tc.id, kind: "series"},
			request:  DetailRequest{Kind: "series", Language: "en-US"}, detail: d,
			season: &ScrapeSeason{Detail: d},
		})
	}
	input := CatalogScrape{Item: item, Language: "en-US", Primary: true}
	input.Season.Number = 2
	apply, err := q.buildScrape(t.Context(), scrapeTarget{item: item, catalog: &input}, []Episode{{SeasonNum: 2, EpisodeNum: 1}}, matches, false, false)
	if err != nil {
		t.Fatal(err)
	}
	row, _ := apply(item, nil)
	meta := DecodeMediaMetadata(row.MetadataJSON)
	check := func(label string, directors, cast []string, members []CastMember) {
		t.Helper()
		if !slices.Equal(directors, []string{"Jane Doe"}) || !slices.Equal(cast, []string{"John Smith"}) ||
			len(members) != 1 || members[0].Name != "John Smith" || members[0].Character != "Conductor" || members[0].ProfileURL != "tmdb/portrait" {
			t.Errorf("%s credits: %v, %v, %+v", label, directors, cast, members)
		}
	}
	check("series", meta.Directors, meta.Cast, meta.CastMembers)
	s := meta.Seasons[2]
	check("season", s.Directors, s.Cast, s.CastMembers)
}

func TestScrapeUILanguageCatalogTitles(t *testing.T) {
	ctx := t.Context()
	db := openWorkTest(t, ":memory:")
	registry := new(ScraperRegistry)
	p := mergeTestScraper{testScraper: testScraper{id: "first", kind: "movie"}, detail: ScrapeDetail{ScrapeCandidate: ScrapeCandidate{Title: "夜车", OriginalTitle: "Night Train", Overview: "中文简介"}}}
	if err := registry.RegisterProvider(p); err != nil {
		t.Fatal(err)
	}
	q := NewScrapeQueue(db, registry, ScrapeQueueOptions{Interval: -1})
	row := MediaItem{ID: "local", Title: "Night Train", LocalTitle: true, Kind: "movie", ExternalIDsJSON: `{"first":"1"}`}
	for _, tc := range []struct{ title, want string }{{"Night Train", "夜车"}, {"Night Train (国配)", "Night Train (国配)"}, {"我的译名", "我的译名"}} {
		input := CatalogScrape{Item: row, Language: "zh-CN", Primary: true}
		input.Item.Title = tc.title
		item, _, err := q.ScrapeCatalog(ctx, input)
		if err != nil || item.Title != tc.want {
			t.Errorf("got %q for %q, want %q, %v", item.Title, tc.title, tc.want, err)
		}
	}
	if err := db.PutMediaItem(ctx, row); err != nil {
		t.Fatal(err)
	}
	q.options.Language = "zh-CN"
	if err := q.Run(ctx, row.ID); err != nil {
		t.Fatal(err)
	}
	if got, err := db.GetMediaItem(ctx, row.ID); err != nil || got.Title != row.Title {
		t.Errorf("NFO title lost %q, %v", got.Title, err)
	}
}

func TestScrapeUILanguageLegacyFallback(t *testing.T) {
	meta := MediaMetadata{ScrapeLanguage: "zh-CN"}
	w := Work{Item: MediaItem{Kind: "movie", Overview: "Only English", MetadataJSON: EncodeMediaMetadata(meta)}}
	if w.ScrapeCovers("zh-CN", nil) {
		t.Fatal("legacy English text blocked Chinese request")
	}
	meta.LocalizedMerge = true
	meta.ScrapedAt = time.Now().UnixMicro()
	w.Item.MetadataJSON = EncodeMediaMetadata(meta)
	if !w.ScrapeCovers("zh-CN", nil) {
		t.Fatal("English-only provider was requested again")
	}
	if w.ScrapeCovers("en-US", nil) {
		t.Fatal("language change was ignored")
	}
	w.Item.ScrapeLocked = true
	if !w.ScrapeCovers("en-US", nil) {
		t.Fatal("user lock ignored")
	}
}

func TestEnglishScrapeCoversOldCreditsOnce(t *testing.T) {
	meta := MediaMetadata{ScrapeLanguage: "en-US", LocalizedMerge: true, ScrapedAt: time.Now().UnixMicro(),
		ScrapedSeasons: []int{2}, Seasons: map[int]SeasonMetadata{2: {Directors: []string{"简·多伊"}}}}
	meta.SeasonScrapedAt = map[int]int64{2: meta.ScrapedAt}
	item := MediaItem{Kind: "series", Overview: "English overview", MetadataJSON: EncodeMediaMetadata(meta)}
	work := Work{Item: item}
	episodes := []Episode{{SeasonNum: 2, EpisodeNum: 1}}
	if work.ScrapeCovers("en-US", episodes) {
		t.Fatal("old credits blocked the season localization request")
	}
	season := meta.Seasons[2]
	season.LocalizedCredits = true
	meta.Seasons[2] = season
	work.Item.MetadataJSON = EncodeMediaMetadata(meta)
	if !work.ScrapeCovers("en-US", episodes) {
		t.Fatal("original credits still available after a localized attempt caused another request")
	}
}
