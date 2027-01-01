package library

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/nexmoe/BeePlayer/internal/series"
	"github.com/nexmoe/BeePlayer/internal/vfs"
)

func TestDetailScrapeCoverage(t *testing.T) {
	t.Run("user can fill missing movie artwork after a partial lookup expires", func(t *testing.T) {
		// Given a verified movie whose provider previously omitted the backdrop.
		movie := Work{UpdatedAt: time.Now().Add(-2 * ScrapeFreshness), Item: MediaItem{
			Kind: "movie", Title: "City", Overview: "A city story", ExternalIDsJSON: `{"tmdb":"88"}`, PosterKey: "poster",
			MetadataJSON: EncodeMediaMetadata(MediaMetadata{ScrapeLanguage: "en-US", LocalizedMerge: true, CastMembers: []CastMember{{Name: "Actor"}}}),
		}}
		// When the user reopens that film, then the missing backdrop merits another lookup.
		if movie.ScrapeCovers("en-US", nil) {
			t.Fatal("old incomplete movie blocked enrichment")
		}
		// Then a complete result stays usable even after the reply cache expires.
		movie.Item.BackdropKey = "wide"
		if !movie.ScrapeCovers("en-US", nil) {
			t.Fatal("complete movie expired with the provider cache")
		}
	})
}

func TestIndexedScrapeSeason(t *testing.T) {
	t.Run("user retries only the current season and retains other seasons and local artwork", func(t *testing.T) {
		// Given a local two-season series with sidecar artwork and one prior lookup.
		ctx := t.Context()
		db := openWorkTest(t, ":memory:")
		reg := new(ScraperRegistry)
		provider := seasonDetailTestScraper{
			mergeTestScraper: mergeTestScraper{testScraper: testScraper{id: TMDBID, kind: "series"}, detail: ScrapeDetail{
				ScrapeCandidate: ScrapeCandidate{Title: "City", Overview: "Series overview", PosterURL: "https://example.org/remote.jpg"}}},
			seasonDetails: map[int]ScrapeSeason{
				1: {Detail: ScrapeDetail{ScrapeCandidate: ScrapeCandidate{Overview: "Spoiler"}}, Episodes: []ScrapeEpisode{{Episode: 1, Title: "Spoiler"}}},
				2: {Detail: ScrapeDetail{ScrapeCandidate: ScrapeCandidate{Overview: "Second season"}}, Episodes: []ScrapeEpisode{{Episode: 1, Title: "Return"}}},
			},
		}
		if err := reg.RegisterProvider(provider); err != nil {
			t.Fatal(err)
		}
		q := NewScrapeQueue(db, reg, ScrapeQueueOptions{Language: "en-US", Interval: -1})
		meta := MediaMetadata{ScrapeLanguage: "en-US", ScrapedSeasons: []int{1}, Seasons: map[int]SeasonMetadata{1: {Number: 1, Overview: "First season"}}}
		item := MediaItem{ID: "show", Kind: "series", Title: "NFO Title", LocalTitle: true, PosterKey: "vfs:poster", ExternalIDsJSON: `{"tmdb":"11"}`, MetadataJSON: EncodeMediaMetadata(meta)}
		if err := db.PutMediaItem(ctx, item); err != nil {
			t.Fatal(err)
		}
		for _, ep := range []Episode{{ID: "one", SeriesID: "show", SeasonNum: 1, EpisodeNum: 1, Title: "Pilot"}, {ID: "two", SeriesID: "show", SeasonNum: 2, EpisodeNum: 1}} {
			if err := db.PutEpisode(ctx, ep); err != nil {
				t.Fatal(err)
			}
		}
		// When the user retries the second season.
		if _, err := q.ScrapeIndexedDetail(WithScrapeRefresh(ctx), item.ID, "en-US", 2); err != nil {
			t.Fatal(err)
		}
		// Then the selected episode updates without changing the first season or NFO.
		got, err := db.GetMediaItem(ctx, item.ID)
		if err != nil {
			t.Fatal(err)
		}
		m := DecodeMediaMetadata(got.MetadataJSON)
		eps, err := db.ListEpisodes(ctx, item.ID)
		if err != nil || len(eps) != 2 || eps[0].Title != "Pilot" || eps[1].Title != "Return" || m.Seasons[1].Overview != "First season" || m.Seasons[2].Overview != "Second season" || got.Title != item.Title || got.PosterKey != item.PosterKey {
			t.Fatalf("after season retry: %+v, %+v, %v", got, eps, err)
		}
	})
}

func TestIndexedScrapeSeasonSubject(t *testing.T) {
	t.Run("user loads a secondary season without changing the original series subject", func(t *testing.T) {
		// Given a show with distinct Douban entries for the first two seasons.
		ctx := t.Context()
		db := openWorkTest(t, ":memory:")
		reg := new(ScraperRegistry)
		p := mergeTestScraper{testScraper: testScraper{id: DoubanID, kind: "series"}, detail: ScrapeDetail{ScrapeCandidate: ScrapeCandidate{Title: "Second", ExternalID: "22"}}, episodes: []ScrapeEpisode{{Episode: 1, Title: "Return"}}}
		if err := reg.RegisterProvider(p); err != nil {
			t.Fatal(err)
		}
		q := NewScrapeQueue(db, reg, ScrapeQueueOptions{Language: "en-US", Interval: -1})
		meta := MediaMetadata{Seasons: map[int]SeasonMetadata{2: {Number: 2, ExternalIDs: map[string]string{DoubanID: "22"}}}}
		item := MediaItem{ID: "show", Kind: "series", Title: "City", ExternalIDsJSON: `{"douban":"11"}`, MetadataJSON: EncodeMediaMetadata(meta)}
		if err := db.PutMediaItem(ctx, item); err != nil {
			t.Fatal(err)
		}
		for _, ep := range []Episode{{ID: "one", SeriesID: "show", SeasonNum: 1, EpisodeNum: 1}, {ID: "two", SeriesID: "show", SeasonNum: 2, EpisodeNum: 1}} {
			if err := db.PutEpisode(ctx, ep); err != nil {
				t.Fatal(err)
			}
		}
		// When the user opens the second season.
		if _, err := q.ScrapeIndexedDetail(ctx, item.ID, "en-US", 2); err != nil {
			t.Fatal(err)
		}
		// Then the series keeps its original ID while the episode uses the second subject.
		got, err := db.GetMediaItem(ctx, item.ID)
		if err != nil {
			t.Fatal(err)
		}
		two, err := db.GetEpisode(ctx, "two")
		if err != nil || got.Title != item.Title || got.ExternalIDsJSON != item.ExternalIDsJSON || two.Title != "Return" || DecodeMediaMetadata(got.MetadataJSON).Seasons[2].ExternalIDs[DoubanID] != "22" {
			t.Fatalf("series %q %s, episode %q: %v", got.Title, got.ExternalIDsJSON, two.Title, err)
		}
	})
}

func TestScrapePartialFreshness(t *testing.T) {
	t.Run("user can revisit an expired season immediately after opening another season", func(t *testing.T) {
		// Given an incomplete first season and a recently retrieved second season.
		now := time.Now()
		meta := MediaMetadata{ScrapeLanguage: "en-US", LocalizedMerge: true, ScrapedAt: now.UnixMicro(), ScrapedSeasons: []int{1, 2},
			SeasonScrapedAt: map[int]int64{1: now.Add(-2 * ScrapeFreshness).UnixMicro(), 2: now.UnixMicro()}}
		w := Work{Item: MediaItem{Kind: "series", Title: "City", MetadataJSON: EncodeMediaMetadata(meta)}, UpdatedAt: now}
		// When the user returns to both seasons after the last edit.
		first := w.ScrapeCovers("en-US", []Episode{{SeasonNum: 1, EpisodeNum: 1}})
		second := w.ScrapeCovers("en-US", []Episode{{SeasonNum: 2, EpisodeNum: 1}})
		// Then only season two benefits from the cooldown.
		if first || !second {
			t.Fatalf("unexpected coverage: season one=%v, season two=%v", first, second)
		}
	})
}

func TestIndexedScrapeConcurrentSeasons(t *testing.T) {
	t.Run("user opens another season before the first lookup finishes and keeps both results", func(t *testing.T) {
		// Given two local seasons and a metadata provider still loading the first.
		ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
		defer cancel()
		db := openWorkTest(t, ":memory:")
		started := make(chan struct{})
		release := make(chan struct{})
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/tv/7":
				fmt.Fprint(w, `{"id":7,"name":"City","overview":"Series overview"}`)
			case "/tv/7/season/1":
				close(started)
				select {
				case <-release:
				case <-r.Context().Done():
					return
				}
				fmt.Fprint(w, `{"overview":"First season","episodes":[{"episode_number":1,"name":"Pilot"}]}`)
			case "/tv/7/season/2":
				fmt.Fprint(w, `{"overview":"Second season","episodes":[{"episode_number":1,"name":"Return"}]}`)
			default:
				http.NotFound(w, r)
			}
		}))
		defer server.Close()
		unblock := sync.OnceFunc(func() { close(release) })
		defer unblock()
		p, err := NewTMDB(TMDBOptions{APIKey: "test", BaseURL: server.URL, Client: server.Client()})
		if err != nil {
			t.Fatal(err)
		}
		reg := new(ScraperRegistry)
		if err := reg.RegisterProvider(p); err != nil {
			t.Fatal(err)
		}
		q := NewScrapeQueue(db, reg, ScrapeQueueOptions{Language: "en-US", Interval: -1})
		item := MediaItem{ID: "show", Kind: "series", Title: "City", ExternalIDsJSON: `{"tmdb":"7"}`}
		if err := db.PutMediaItem(ctx, item); err != nil {
			t.Fatal(err)
		}
		for _, ep := range []Episode{{ID: "one", SeriesID: "show", SeasonNum: 1, EpisodeNum: 1}, {ID: "two", SeriesID: "show", SeasonNum: 2, EpisodeNum: 1}} {
			if err := db.PutEpisode(ctx, ep); err != nil {
				t.Fatal(err)
			}
		}
		// When the second request succeeds before the first returns.
		result := make(chan error, 1)
		go func() { _, err := q.ScrapeIndexedDetail(ctx, item.ID, "en-US", 1); result <- err }()
		select {
		case <-started:
		case err := <-result:
			t.Fatalf("season one returned early: %v", err)
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
		if _, err := q.ScrapeIndexedDetail(ctx, item.ID, "en-US", 2); err != nil {
			t.Fatal(err)
		}
		unblock()
		if err := <-result; err != nil {
			t.Fatal(err)
		}
		// Then both seasons are available on the same work with their correct episodes.
		w, err := db.GetWork(ctx, item.ID)
		if err != nil {
			t.Fatal(err)
		}
		w = w.Localized("en-US")
		m := DecodeMediaMetadata(w.Item.MetadataJSON)
		if len(w.Episodes) != 2 || w.Episodes[0].Title != "Pilot" || w.Episodes[1].Title != "Return" || m.Seasons[1].Overview != "First season" || m.Seasons[2].Overview != "Second season" {
			t.Fatalf("concurrent results lost: %s, %+v", w.Item.MetadataJSON, w.Episodes)
		}
	})
}

type barrierProvider struct {
	id         string
	entered    chan struct{}
	release    chan struct{}
	onSearch   func()
	detail     ScrapeDetail
	externalID string
}

func (p *barrierProvider) ID() string      { return p.id }
func (p *barrierProvider) Name() string    { return p.id }
func (p *barrierProvider) Kinds() []string { return []string{"movie"} }
func (p *barrierProvider) Search(ctx context.Context, _ ScrapeQuery) ([]ScrapeCandidate, error) {
	if p.onSearch != nil {
		p.onSearch()
	}
	if p.entered != nil {
		close(p.entered)
	}
	if p.release != nil {
		select {
		case <-p.release:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	return []ScrapeCandidate{{ExternalID: p.externalID, Title: p.detail.Title, Year: p.detail.Year}}, nil
}
func (p *barrierProvider) GetDetail(_ context.Context, _ DetailRequest) (ScrapeDetail, error) {
	return p.detail, nil
}
func (p *barrierProvider) GetSeason(_ context.Context, _ SeasonRequest) ([]ScrapeEpisode, error) {
	return nil, nil
}

func TestResolveScrapesRunsIndependentProvidersConcurrently(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	db, err := Open(ctx, ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	// Seed provider has a direct ID and runs first; secondary providers run in parallel.
	seed := &barrierProvider{
		id:         DoubanID,
		externalID: "36778103",
		detail: ScrapeDetail{
			ScrapeCandidate: ScrapeCandidate{ExternalID: "36778103", Title: "悲惨世界", OriginalTitle: "Les Misérables", Year: 2026, Overview: "中文简介"},
			ExternalIDs:     map[string]string{DoubanID: "36778103", "imdb": "tt12345"},
		},
	}
	enteredA, enteredB := make(chan struct{}), make(chan struct{})
	releaseBoth := make(chan struct{})
	pA := &barrierProvider{
		id:         BangumiID,
		entered:    enteredA,
		release:    releaseBoth,
		externalID: "101",
		detail: ScrapeDetail{
			ScrapeCandidate: ScrapeCandidate{ExternalID: "101", Title: "悲惨世界", Year: 2026},
			Ratings:         []MediaRating{{Source: BangumiID, Value: 8.1, Scale: 10}},
		},
	}
	pB := &barrierProvider{
		id:         ITunesID,
		entered:    enteredB,
		release:    releaseBoth,
		externalID: "202",
		detail: ScrapeDetail{
			ScrapeCandidate: ScrapeCandidate{ExternalID: "202", Title: "Les Misérables", Year: 2026},
			Ratings:         []MediaRating{{Source: ITunesID, Value: 8.4, Scale: 10}},
		},
	}

	reg := new(ScraperRegistry)
	for _, p := range []ScraperProvider{seed, pA, pB} {
		if err := reg.RegisterProvider(p); err != nil {
			t.Fatal(err)
		}
	}
	q := NewScrapeQueue(db, reg, ScrapeQueueOptions{Language: "zh-CN", Interval: -1})

	var partialCount int
	done := make(chan []scrapeMatch, 1)
	go func() {
		matches, err := q.resolveScrapesWithProgress(ctx, scrapeTarget{
			item: MediaItem{Kind: "movie", Title: "悲惨世界", Year: 2026, ExternalIDsJSON: `{"douban":"36778103"}`},
		}, func(partial []scrapeMatch) {
			if len(partial) == 1 && partial[0].provider.ID() == DoubanID {
				partialCount++
			}
		})
		if err != nil {
			t.Errorf("resolveScrapesWithProgress: %v", err)
		}
		done <- matches
	}()

	// Both secondary providers MUST reach their barrier simultaneously without releasing either one.
	select {
	case <-enteredA:
	case <-ctx.Done():
		t.Fatal("provider A did not start concurrently")
	}
	select {
	case <-enteredB:
	case <-ctx.Done():
		t.Fatal("provider B did not start concurrently while provider A was blocked")
	}
	close(releaseBoth)

	matches := <-done
	if len(matches) != 3 {
		t.Fatalf("expected 3 matches, got %d", len(matches))
	}
	if partialCount == 0 {
		t.Fatal("expected seed provider to emit partial preview before secondary wave finished")
	}
}

func TestParseSeriesTitleAndCatalogWorkSeason(t *testing.T) {
	cases := []struct {
		title     string
		wantBase  string
		wantSsn   int
		wantPart  int
		wantHas   bool
		wantLocal int
	}{
		{"无职转生：到了异世界就拿出真本事", "无职转生：到了异世界就拿出真本事", 1, 0, false, 1},
		{"无职转生：到了异世界就拿出真本事 Part.2", "无职转生：到了异世界就拿出真本事", 1, 2, false, 1},
		{"无职转生Ⅱ 到了异世界就拿出真本事 Part.1", "无职转生 到了异世界就拿出真本事", 2, 1, true, 2},
		{"无职转生Ⅱ 到了异世界就拿出真本事 Part 2", "无职转生 到了异世界就拿出真本事", 2, 2, true, 2},
		{"无职转生Ⅲ 到了异世界就拿出真本事", "无职转生 到了异世界就拿出真本事", 3, 0, true, 3},
		{"無職転生Ⅱ ～異世界行ったら本気だす～", "無職転生 ～異世界行ったら本気だす～", 2, 0, true, 2},
		{"无职转生 第二季 ～到了异世界就拿出真本事～", "无职转生 ～到了异世界就拿出真本事～", 2, 0, true, 2},
		{"Mushoku Tensei II: Jobless Reincarnation - Part 2", "Mushoku Tensei Jobless Reincarnation", 2, 2, true, 2},
		{"怪奇物语 第四季", "怪奇物语", 4, 0, true, 4},
		{"Station 19", "Station 19", 1, 0, false, 1},
		{"星海 II 归途 Part 2", "星海 归途", 2, 2, true, 2},
		{"星海 第二季 归途 第2クール", "星海 归途", 2, 2, true, 2},
		{"CIVIL", "CIVIL", 1, 0, false, 1},
		{"MIAMI", "MIAMI", 1, 0, false, 1},
	}
	for _, tc := range cases {
		base, ssn, part, has := series.ParseTitle(tc.title)
		if base != tc.wantBase || ssn != tc.wantSsn || part != tc.wantPart || has != tc.wantHas {
			t.Errorf("series.ParseTitle(%q) = (%q, %d, %d, %v), want (%q, %d, %d, %v)",
				tc.title, base, ssn, part, has, tc.wantBase, tc.wantSsn, tc.wantPart, tc.wantHas)
		}
		if got := CatalogWorkSeason(tc.title, 1); got != tc.wantLocal {
			t.Errorf("CatalogWorkSeason(%q, 1) = %d, want %d", tc.title, got, tc.wantLocal)
		}
	}
}

func TestScrapeCatalogMatchesSplitCourAndInfixRomanTMDB(t *testing.T) {
	ctx := t.Context()
	db := openWorkTest(t, ":memory:")
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/search/tv":
			q := r.URL.Query().Get("query")
			if r.URL.Query().Get("first_air_date_year") != "" {
				// Standalone later seasons / split cours should not pin first_air_date_year to 2023/2024/2026.
				fmt.Fprint(w, `{"results":[]}`)
				return
			}
			if q == "无职转生 到了异世界就拿出真本事" || q == "无职转生：到了异世界就拿出真本事" || q == "無職転生 ～異世界行ったら本気だす～" {
				fmt.Fprint(w, `{"results":[{"id":94664,"name":"无职转生～到了异世界就拿出真本事～","original_name":"無職転生 ～異世界行ったら本気だす～","first_air_date":"2021-01-11"}]}`)
				return
			}
			fmt.Fprint(w, `{"results":[]}`)
		case "/tv/94664":
			fmt.Fprint(w, `{"id":94664,"name":"无职转生～到了异世界就拿出真本事～","original_name":"無職転生 ～異世界行ったら本気だす～","first_air_date":"2021-01-11","overview":"系列简介","vote_average":8.4}`)
		case "/tv/94664/season/1":
			fmt.Fprint(w, `{"air_date":"2021-01-11","overview":"第一季简介","episodes":[{"episode_number":1,"name":"无职转生","air_date":"2021-01-11"},{"episode_number":11,"air_date":"2021-03-22"},{"episode_number":12,"name":"拥有魔眼的女人","air_date":"2021-10-04"}]}`)
		case "/tv/94664/season/2":
			fmt.Fprint(w, `{"air_date":"2023-07-03","overview":"第二季简介","episodes":[{"episode_number":1,"name":"失意的魔术师","air_date":"2023-07-10"},{"episode_number":12,"air_date":"2023-09-25"},{"episode_number":13,"name":"梦想之家","air_date":"2024-04-08"}]}`)
		case "/tv/94664/season/3":
			fmt.Fprint(w, `{"air_date":"2026-07-01","overview":"第三季简介","episodes":[{"episode_number":1,"name":"燃烧吧，狂犬","air_date":"2026-07-01"}]}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	tmdb, err := NewTMDB(TMDBOptions{APIKey: "test", BaseURL: server.URL, Client: server.Client()})
	if err != nil {
		t.Fatal(err)
	}
	reg := new(ScraperRegistry)
	if err := reg.RegisterProvider(tmdb); err != nil {
		t.Fatal(err)
	}
	q := NewScrapeQueue(db, reg, ScrapeQueueOptions{Language: "zh-CN", Interval: -1})

	cases := []struct {
		name         string
		title        string
		origTitle    string
		year         int
		season       int
		wantOverview string
	}{
		{"S1 Part 2", "无职转生：到了异世界就拿出真本事 Part.2", "無職転生～異世界行ったら本気だす～ 第2クール", 2021, 1, "第一季简介"},
		{"S2 Part 1", "无职转生Ⅱ 到了异世界就拿出真本事 Part.1", "無職転生Ⅱ ～異世界行ったら本気だす～", 2023, 2, "第二季简介"},
		{"S2 Part 2", "无职转生Ⅱ 到了异世界就拿出真本事 Part 2", "無職転生Ⅱ ～異世界行ったら本気だす～ 第2クール", 2024, 2, "第二季简介"},
		{"S3", "无职转生Ⅲ 到了异世界就拿出真本事", "無職転生Ⅲ ～異世界行ったら本気だす～", 2026, 3, "第三季简介"},
	}
	for _, tc := range cases {
		t.Run("user opens "+tc.name, func(t *testing.T) {
			// Given an independently numbered part and a provider numbering the entire season.
			// When the catalog loads the first episode of this part.
			item, episodes, err := q.ScrapeCatalog(ctx, CatalogScrape{
				Item:     MediaItem{Kind: "series", Title: tc.title, OriginalTitle: tc.origTitle, Year: tc.year, LocalTitle: true},
				Season:   vfs.CatalogSeason{Number: tc.season, Year: tc.year},
				Episodes: []Episode{{SeasonNum: tc.season, EpisodeNum: 1}},
				Language: "zh-CN",
				Primary:  true,
			})
			if err != nil {
				t.Fatalf("ScrapeCatalog(%s): %v", tc.name, err)
			}
			// Then both the series and the episode must match, without changing the source number.
			if tc.name == "S2 Part 2" || tc.name == "S1 Part 2" {
				want := map[int]string{1: "2021-10-04", 2: "2024-04-08"}[tc.season]
				if len(episodes) != 1 || episodes[0].EpisodeNum != 1 || episodes[0].AirDate != want {
					t.Fatalf("first episode of split season %d: want local #1, date %s, got %+v", tc.season, want, episodes)
				}
			}
			ids := decodeExternalIDs(item.ExternalIDsJSON)
			if ids[TMDBID] != "94664" {
				t.Fatalf("expected tmdb=94664, got ids=%v", ids)
			}
			meta := DecodeMediaMetadata(item.MetadataJSON)
			if meta.Seasons[tc.season].Overview != tc.wantOverview {
				t.Fatalf("season %d overview = %q, want %q", tc.season, meta.Seasons[tc.season].Overview, tc.wantOverview)
			}
		})
	}
}
