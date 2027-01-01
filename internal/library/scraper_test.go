package library

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"slices"
	"testing"

	"github.com/nexmoe/BeePlayer/internal/vfs"
)

type testScraper struct {
	scannerScraper
	id, kind string
	search   func(ScrapeQuery) ([]ScrapeCandidate, error)
}

func (p testScraper) ID() string      { return p.id }
func (p testScraper) Kinds() []string { return []string{p.kind} }
func (p testScraper) Search(_ context.Context, query ScrapeQuery) ([]ScrapeCandidate, error) {
	return p.search(query)
}

func TestScrapeDetailJSON(t *testing.T) {
	want := ScrapeDetail{
		ScrapeCandidate: ScrapeCandidate{
			ExternalID: "7", Title: "Title", OriginalTitle: "Original", Year: 2020,
			Overview: "Summary", PosterURL: "https://images.example/poster.jpg",
		},
		Rating: 8, BackdropURL: "https://images.example/backdrop.jpg", ExternalIDs: map[string]string{"imdb": "tt777"},
	}
	raw, err := json.Marshal(want)
	if err != nil {
		t.Fatal(err)
	}
	var detail ScrapeDetail
	if err := json.Unmarshal(raw, &detail); err != nil || !reflect.DeepEqual(detail, want) {
		t.Fatalf("detail round trip: %+v, %v", detail, err)
	}
	var candidate ScrapeCandidate
	if err := json.Unmarshal(raw, &candidate); err != nil || candidate != want.ScrapeCandidate {
		t.Fatalf("embedded candidate round trip: %+v, %v", candidate, err)
	}
}

func TestSearchMetadataMergesRanksAndHandlesProviderErrors(t *testing.T) {
	ctx := t.Context()
	db, err := Open(ctx, ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	item := MediaItem{ID: "movie", Kind: "movie", Title: "Northern Lights", Year: 2020}
	if err := db.PutMediaItem(ctx, item); err != nil {
		t.Fatal(err)
	}
	locale := "ja-JP"
	service := NewService(db, nil, nil, nil, ScrapeQueueOptions{Interval: -1, LanguageFunc: func() string { return locale }})
	register := func(provider testScraper) {
		t.Helper()
		if err := service.Scrapers.RegisterProvider(provider); err != nil {
			t.Fatal(err)
		}
	}
	assertNoScrapers := func() {
		t.Helper()
		if results, err := service.SearchMetadata(ctx, item.ID, ""); !errors.Is(err, ErrNoScrapers) || results != nil {
			t.Fatalf("expected no scrapers, got %+v, %v", results, err)
		}
	}
	assertNoScrapers()
	register(testScraper{id: "series-only", kind: "series"})
	assertNoScrapers()

	firstFailure, secondFailure := errors.New("first failure"), errors.New("second failure")
	for id, failure := range map[string]error{"broken-a": firstFailure, "broken-b": secondFailure} {
		register(testScraper{id: id, kind: "movie", search: func(ScrapeQuery) ([]ScrapeCandidate, error) {
			return nil, failure
		}})
	}
	if _, err := service.SearchMetadata(ctx, item.ID, ""); !errors.Is(err, firstFailure) || !errors.Is(err, secondFailure) {
		t.Fatalf("expected joined provider errors, got %v", err)
	}

	var requests []ScrapeQuery
	register(testScraper{id: "alpha", kind: "movie", search: func(query ScrapeQuery) ([]ScrapeCandidate, error) {
		requests = append(requests, query)
		return []ScrapeCandidate{
			{ExternalID: "2", Title: "Northern Lights", Year: 2020},
			{ExternalID: "1", Title: "Localized title", OriginalTitle: "Northern Lights", Year: 2020,
				Overview: "Summary", PosterURL: "https://images.example/poster.jpg"},
			{ExternalID: "3", Title: "Northern Lights", Year: 2022},
			{ExternalID: "4", Title: "Southern Lights", Year: 2022},
		}, nil
	}})
	register(testScraper{id: "beta", kind: "movie", search: func(ScrapeQuery) ([]ScrapeCandidate, error) {
		return []ScrapeCandidate{{ExternalID: "1", Title: "Northern Lights", Year: 2020}}, nil
	}})
	results, err := service.SearchMetadata(ctx, item.ID, "  ")
	if err != nil || len(results) != 5 {
		t.Fatalf("merged candidates %+v, %v", results, err)
	}
	for i, want := range []struct {
		provider, id string
		score        int
	}{{"alpha", "1", 115}, {"alpha", "2", 115}, {"beta", "1", 115}, {"alpha", "3", 65}, {"alpha", "4", -35}} {
		got := results[i]
		if got.ProviderID != want.provider || got.ExternalID != want.id || got.Score != want.score {
			t.Errorf("rank %d: got %+v, want %+v", i, got, want)
		}
	}
	if best := results[0]; best.ProviderName != "Demo" || best.Overview != "Summary" ||
		best.PosterURL != "https://images.example/poster.jpg" || best.OriginalTitle != item.Title {
		t.Fatalf("incomplete candidate: %+v", best)
	}
	locale = "ko-KR"
	results, err = service.SearchMetadata(ctx, item.ID, " Southern Lights ")
	if err != nil || len(results) != 5 || results[0].ExternalID != "4" || results[0].Score != 100 {
		t.Fatalf("changed title candidates %+v, %v", results, err)
	}
	_, err = service.SearchMetadata(ctx, item.ID, "northern lights")
	if err != nil {
		t.Fatal(err)
	}
	if want := []ScrapeQuery{
		{Kind: "movie", Title: item.Title, Year: 2020, Language: "ja-JP"},
		{Kind: "movie", Title: "Southern Lights", Language: "ko-KR"},
		{Kind: "movie", Title: "northern lights", Year: 2020, Language: "ko-KR"},
	}; !slices.Equal(requests, want) {
		t.Fatalf("search requests %+v, want %+v", requests, want)
	}
}

func TestScanAndPendingScrapeProgress(t *testing.T) {
	ctx := t.Context()
	db, err := Open(ctx, ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	dir := t.TempDir()
	writeScanFile(t, dir, "Northern Lights.mp4", "movie")
	writeScanFile(t, dir, "Southern Lights.mp4", "another movie")
	source, err := vfs.NewLocal("source", dir)
	if err != nil {
		t.Fatal(err)
	}
	defer source.Close()
	service := NewService(db, nil, nil, nil, ScrapeQueueOptions{Workers: 2, Interval: -1})
	if err := service.Sources.Register(source); err != nil {
		t.Fatal(err)
	}
	if err := db.PutSource(ctx, Source{ID: source.ID(), Kind: "local"}); err != nil {
		t.Fatal(err)
	}
	if err := db.PutMediaItem(ctx, MediaItem{ID: "locked", Kind: "movie", Title: "Locked", ScrapeLocked: true, scrapePending: true}); err != nil {
		t.Fatal(err)
	}
	if err := db.PutMediaItem(ctx, MediaItem{ID: "unattached", Kind: "movie", Title: "Unattached", scrapePending: true}); err != nil {
		t.Fatal(err)
	}
	if err := service.ScrapePending(ctx, "", func(ScanProgress) { t.Error("reported progress without any providers") }); err != nil {
		t.Fatal(err)
	}
	if err := service.Scrapers.RegisterProvider(testScraper{id: "demo", kind: "movie", search: func(query ScrapeQuery) ([]ScrapeCandidate, error) {
		return []ScrapeCandidate{{ExternalID: query.Title, Title: query.Title}}, nil
	}}); err != nil {
		t.Fatal(err)
	}
	var events []ScanProgress
	result, err := service.Scan(ctx, source.ID(), "", func(progress ScanProgress) { events = append(events, progress) })
	if err != nil {
		t.Fatal(err)
	}
	if len(events) < 4 || events[0].Phase != "scanning" {
		t.Fatalf("missing scan progress: %+v", events)
	}
	titles := make(map[string]bool)
	scraping := events[len(events)-3:]
	for done, event := range scraping {
		if event.Phase != "scraping" || event.ScrapeDone != done || event.ScrapeTotal != 2 ||
			event.Directories != result.Directories || event.Visited != 2 || event.Updated != 2 || event.Skipped != 0 {
			t.Fatalf("scrape event %d: %+v", done, event)
		}
		titles[event.CurrentTitle] = true
	}
	if len(titles) != 3 || !titles[""] || !titles["Northern Lights"] || !titles["Southern Lights"] {
		t.Fatalf("scrape titles %+v", titles)
	}

	events = nil
	if err := service.ScrapePending(ctx, "", func(progress ScanProgress) { events = append(events, progress) }); err != nil {
		t.Fatal(err)
	}
	if len(events) != 2 || events[0] != (ScanProgress{Phase: "scraping", ScrapeTotal: 1}) ||
		events[1] != (ScanProgress{Phase: "scraping", ScrapeDone: 1, ScrapeTotal: 1, CurrentTitle: "Unattached"}) {
		t.Fatalf("all-source progress: %+v", events)
	}
	locked, err := db.GetMediaItem(ctx, "locked")
	if err != nil || !locked.scrapePending || locked.Overview != "" {
		t.Fatalf("locked item changed: %+v, %v", locked, err)
	}
}

func TestScraperPriorityOrdersSearchAndPreservesScores(t *testing.T) {
	var registry ScraperRegistry
	var searched []string
	for _, id := range []string{TVmazeID, "z.plugin", ITunesID, BangumiID, "a.plugin", TMDBID} {
		provider := testScraper{id: id, kind: "series", search: func(query ScrapeQuery) ([]ScrapeCandidate, error) {
			searched = append(searched, id)
			title := query.Title
			if id == ITunesID {
				title += " Season"
			}
			return []ScrapeCandidate{{ExternalID: "1", Title: title}}, nil
		}}
		if err := registry.RegisterProvider(provider); err != nil {
			t.Fatal(err)
		}
	}

	configured := []string{ITunesID, " a.plugin ", TMDBID, "unknown", ITunesID}
	for _, tc := range []struct {
		name    string
		options ScrapeQueueOptions
		order   []string
	}{
		{"default", ScrapeQueueOptions{}, []string{TMDBID, BangumiID, TVmazeID, ITunesID, "a.plugin", "z.plugin"}},
		{"partial", ScrapeQueueOptions{Priority: configured}, []string{TMDBID, ITunesID, "a.plugin", BangumiID, TVmazeID, "z.plugin"}},
		{"live", ScrapeQueueOptions{Priority: configured, PriorityFunc: func() []string { return []string{TVmazeID} }},
			[]string{TMDBID, TVmazeID, BangumiID, ITunesID, "a.plugin", "z.plugin"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			searched = nil
			queue := NewScrapeQueue(nil, &registry, tc.options)
			results, err := queue.SearchCandidates(t.Context(), "series", "Northern Lights", 0)
			if err != nil || !slices.Equal(searched, tc.order) {
				t.Fatalf("providers searched in order %v, want %v: %v", searched, tc.order, err)
			}
			wantRanked := slices.DeleteFunc(slices.Clone(tc.order), func(id string) bool { return id == ITunesID })
			wantRanked = append(wantRanked, ITunesID)
			var ranked []string
			for _, candidate := range results {
				ranked = append(ranked, candidate.ProviderID)
			}
			if !slices.Equal(ranked, wantRanked) {
				t.Fatalf("providers ranked in order %v, want %v", ranked, wantRanked)
			}
		})
	}
}

type mergeTestScraper struct {
	testScraper
	detail   ScrapeDetail
	episodes []ScrapeEpisode
}

func (p mergeTestScraper) GetDetail(context.Context, DetailRequest) (ScrapeDetail, error) {
	return p.detail, nil
}

func (p mergeTestScraper) GetSeason(context.Context, SeasonRequest) ([]ScrapeEpisode, error) {
	return p.episodes, nil
}

func TestScrapePriorityMergesDetailsAndEpisodes(t *testing.T) {
	ctx := t.Context()
	db, err := Open(ctx, ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var registry ScraperRegistry
	tmdb := mergeTestScraper{
		testScraper: testScraper{id: TMDBID, kind: "series", search: func(q ScrapeQuery) ([]ScrapeCandidate, error) {
			if q.Title == "Paper Lantern" {
				return []ScrapeCandidate{{ExternalID: "1", Title: "Paper Lantern II"}}, nil
			}
			return []ScrapeCandidate{{ExternalID: "1", Title: "Lantern"}}, nil
		}},
		detail: ScrapeDetail{
			ScrapeCandidate: ScrapeCandidate{Title: "TMDB Lantern", PosterURL: "tmdb poster"},
			BackdropURL:     "tmdb backdrop",
		},
		episodes: []ScrapeEpisode{{Episode: 1, Title: "TMDB premiere"}},
	}
	bangumi := mergeTestScraper{
		testScraper: testScraper{id: BangumiID, kind: "series", search: func(q ScrapeQuery) ([]ScrapeCandidate, error) {
			return []ScrapeCandidate{{ExternalID: "2", Title: "Chinese title", OriginalTitle: q.Title}}, nil
		}},
		detail: ScrapeDetail{
			ScrapeCandidate: ScrapeCandidate{Title: "Bangumi Lantern", PosterURL: "bangumi poster", Overview: "Bangumi overview"},
			Rating:          8.7,
		},
		episodes: []ScrapeEpisode{{Episode: 1, Title: "Bangumi premiere", Overview: "Bangumi episode", RuntimeSec: 1440}},
	}
	tvmaze := mergeTestScraper{
		testScraper: testScraper{id: TVmazeID, kind: "series", search: func(q ScrapeQuery) ([]ScrapeCandidate, error) {
			return []ScrapeCandidate{{ExternalID: "3", Title: q.Title}}, nil
		}},
		detail:   ScrapeDetail{ScrapeCandidate: ScrapeCandidate{Title: "TVmaze Lantern", PosterURL: "tvmaze poster"}},
		episodes: []ScrapeEpisode{{Episode: 1, StillURL: "tvmaze still"}},
	}
	for _, p := range []ScraperProvider{bangumi, tvmaze, tmdb} {
		if err := registry.RegisterProvider(p); err != nil {
			t.Fatal(err)
		}
	}
	var priority []string
	queue := NewScrapeQueue(db, &registry, ScrapeQueueOptions{Interval: -1, PriorityFunc: func() []string { return priority }})
	for _, tc := range []struct {
		id, title, wantTitle, wantPoster string
	}{
		{"equal", "Lantern", "TMDB Lantern", "tmdb poster"},
		{"higher score", "Paper Lantern", "Bangumi Lantern", "bangumi poster"},
		{"unconfigured", "Lantern", "TVmaze Lantern", "tvmaze poster"},
	} {
		t.Run(tc.id, func(t *testing.T) {
			if tc.id == "unconfigured" {
				if err := registry.UnregisterProvider(TMDBID); err != nil {
					t.Fatal(err)
				}
				priority = []string{TVmazeID}
			}
			item := MediaItem{ID: tc.id, Kind: "series", Title: tc.title, scrapePending: true}
			if err := db.PutMediaItem(ctx, item); err != nil {
				t.Fatal(err)
			}
			episode := Episode{ID: tc.id + "-episode", SeriesID: item.ID, SeasonNum: 1, EpisodeNum: 1}
			if err := db.PutEpisode(ctx, episode); err != nil {
				t.Fatal(err)
			}
			if err := queue.Run(ctx, item.ID); err != nil {
				t.Fatal(err)
			}
			item, err := db.GetMediaItem(ctx, item.ID)
			if err != nil || item.Title != tc.wantTitle || item.PosterKey != tc.wantPoster ||
				item.Overview != "Bangumi overview" || item.Rating != 8.7 || item.ScrapePending() {
				t.Fatalf("merged detail %+v, %v", item, err)
			}
			if tc.id != "unconfigured" && item.BackdropKey != "tmdb backdrop" {
				t.Errorf("missing TMDB backdrop: %+v", item)
			}
			wantEpisodeTitle := "Bangumi premiere"
			if tc.id == "equal" {
				wantEpisodeTitle = "TMDB premiere"
			}
			ep, err := db.GetEpisode(ctx, episode.ID)
			if err != nil || ep.Title != wantEpisodeTitle || ep.Overview != "Bangumi episode" || ep.RuntimeSec != 1440 || ep.StillKey != "tvmaze still" {
				t.Fatalf("merged episode %+v, %v", ep, err)
			}
		})
	}
}

func TestCandidateScoreCJK(t *testing.T) {
	for _, tc := range []struct {
		query, title, original string
		want                   int
	}{
		{"红辣椒", "红辣椒", "パプリカ", 100},
		{"红辣椒", "パプリカ", "红・辣 椒", 100},
		{"パプリカ", "红辣椒", "パ プ・リカ", 100},
		{"映像研", "映像研には手を出すな！", "", 72},
		{"红辣 椒 劇場版", "パプリカ", "红辣椒", 72},
		{"红辣椒", "Northern Lights", "", 0},
		{"Red Pepper", "RedPepper", "", 75},
	} {
		if got := candidateScore(ScrapeQuery{Title: tc.query}, ScrapeCandidate{Title: tc.title, OriginalTitle: tc.original}); got != tc.want {
			t.Errorf("score for %q vs %q / %q = %d, want %d", tc.query, tc.title, tc.original, got, tc.want)
		}
	}
}

func TestScanSucceedsWhenMetadataScraperFails(t *testing.T) {
	ctx := t.Context()
	db, err := Open(ctx, ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	dir := t.TempDir()
	writeScanFile(t, dir, "红辣椒 (2006)/红辣椒 (2006).mp4", "movie")
	source, err := vfs.NewLocal("torrent", dir)
	if err != nil {
		t.Fatal(err)
	}
	defer source.Close()
	service := NewService(db, nil, nil, nil, ScrapeQueueOptions{Interval: -1})
	if err := service.Sources.Register(source); err != nil {
		t.Fatal(err)
	}
	if err := db.PutSource(ctx, Source{ID: source.ID(), Kind: "local"}); err != nil {
		t.Fatal(err)
	}
	if err := service.Scrapers.RegisterProvider(testScraper{
		id: BangumiID, kind: "movie",
		search: func(ScrapeQuery) ([]ScrapeCandidate, error) {
			return nil, context.DeadlineExceeded
		},
	}); err != nil {
		t.Fatal(err)
	}
	result, err := service.Scan(ctx, source.ID(), "", nil)
	if err != nil {
		t.Fatalf("expected scan to succeed despite metadata scraper timeout, got %v", err)
	}
	if result.Updated != 1 || len(result.ItemIDs) != 1 || !errors.Is(result.ScrapeErr, context.DeadlineExceeded) {
		t.Fatalf("unexpected scan result: %+v", result)
	}
	item, err := db.GetMediaItem(ctx, result.ItemIDs[0])
	if err != nil || !item.ScrapePending() {
		t.Fatalf("expected item to remain pending scrape after failure: %+v, %v", item, err)
	}

	// Caller cancellation during scraping must still propagate.
	cancelled, cancel := context.WithCancel(ctx)
	if err := service.Scrapers.ReplaceProvider(testScraper{
		id: BangumiID, kind: "movie",
		search: func(ScrapeQuery) ([]ScrapeCandidate, error) {
			cancel()
			return nil, context.Canceled
		},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := service.Scan(cancelled, source.ID(), "", nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled on cancelled scan, got %v", err)
	}
}

type hybridLookupScraper struct {
	mergeTestScraper
	seasons map[int][]ScrapeEpisode
	lookup  func(kind string, externalIDs map[string]string) string
}

func (p hybridLookupScraper) GetSeason(_ context.Context, req SeasonRequest) ([]ScrapeEpisode, error) {
	return p.seasons[req.Season], nil
}

func (p hybridLookupScraper) LookupExternalID(_ context.Context, kind string, externalIDs map[string]string, _ string) (string, error) {
	if p.lookup == nil {
		return "", nil
	}
	return p.lookup(kind, externalIDs), nil
}

func TestHybridScrapeAndRematchEnrichAcrossProvidersAndSeasons(t *testing.T) {
	ctx := t.Context()
	db, err := Open(ctx, ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	var registry ScraperRegistry
	// TVmaze only matches English title (misses Chinese in pass 1, matched in pass 2 via OriginalTitle)
	// and supplies Season 2 stills + overview + status + countries.
	tvmaze := hybridLookupScraper{
		mergeTestScraper: mergeTestScraper{
			testScraper: testScraper{id: TVmazeID, kind: "series", search: func(q ScrapeQuery) ([]ScrapeCandidate, error) {
				if q.Title == "Cyberpunk: Edgerunners" {
					return []ScrapeCandidate{{ExternalID: "tv-1", Title: "Cyberpunk: Edgerunners", Year: 2022}}, nil
				}
				return nil, nil
			}},
			detail: ScrapeDetail{
				ScrapeCandidate: ScrapeCandidate{ExternalID: "tv-1", Title: "Cyberpunk: Edgerunners", Year: 2022, PosterURL: "tvmaze-poster"},
				Status:          "Ended",
				Countries:       []string{"JP"},
				ExternalIDs:     map[string]string{TVmazeID: "tv-1", "imdb": "tt12590266"},
			},
		},
		seasons: map[int][]ScrapeEpisode{
			2: {{Episode: 1, Title: "Last Chance for a Slow Dance", Overview: "TVmaze S2E1 overview", StillURL: "https://img.example/s2e1.jpg", RuntimeSec: 1620}},
		},
	}
	// TMDB resolves directly via IMDb ID discovered from TVmaze (even if search returns nothing)
	// and supplies BackdropURL.
	tmdb := hybridLookupScraper{
		mergeTestScraper: mergeTestScraper{
			testScraper: testScraper{id: TMDBID, kind: "series", search: func(q ScrapeQuery) ([]ScrapeCandidate, error) {
				return nil, nil
			}},
			detail: ScrapeDetail{
				ScrapeCandidate: ScrapeCandidate{ExternalID: "tmdb-1", Title: "赛博朋克：边缘行者", OriginalTitle: "Cyberpunk: Edgerunners", Year: 2022},
				BackdropURL:     "https://img.example/backdrop.jpg",
				ExternalIDs:     map[string]string{TMDBID: "tmdb-1", "imdb": "tt12590266"},
			},
		},
		lookup: func(kind string, ids map[string]string) string {
			if kind == "series" && ids["imdb"] == "tt12590266" {
				return "tmdb-1"
			}
			return ""
		},
	}
	// Bangumi matches Chinese title and supplies Chinese overview, Bangumi rating, cast & S2 Chinese title (no still).
	bangumi := hybridLookupScraper{
		mergeTestScraper: mergeTestScraper{
			testScraper: testScraper{id: BangumiID, kind: "series", search: func(q ScrapeQuery) ([]ScrapeCandidate, error) {
				if q.Title == "赛博朋克：边缘行者" {
					return []ScrapeCandidate{{ExternalID: "bgm-1", Title: "赛博朋克：边缘行者", OriginalTitle: "Cyberpunk: Edgerunners", Year: 2022}}, nil
				}
				return nil, nil
			}},
			detail: ScrapeDetail{
				ScrapeCandidate: ScrapeCandidate{ExternalID: "bgm-1", Title: "赛博朋克：边缘行者", OriginalTitle: "Cyberpunk: Edgerunners", Year: 2022, Overview: "Bangumi简介", PosterURL: "bangumi-poster"},
				Rating:          8.3,
				Directors:       []string{"今石洋之"},
				Cast:            []string{"KENN"},
				CastMembers:     []CastMember{{Name: "KENN", Character: "大卫", Role: "cast", ProfileURL: "https://img.example/kenn.jpg"}},
				ExternalIDs:     map[string]string{BangumiID: "bgm-1"},
			},
		},
		seasons: map[int][]ScrapeEpisode{
			2: {{Episode: 1, Title: "慢舞的最后机会", RuntimeSec: 1620}},
		},
	}
	for _, p := range []ScraperProvider{tmdb, bangumi, tvmaze} {
		if err := registry.RegisterProvider(p); err != nil {
			t.Fatal(err)
		}
	}

	queue := NewScrapeQueue(db, &registry, ScrapeQueueOptions{Interval: -1})

	// 1. Auto-scrape with Chinese title: Pass 1 matches Bangumi -> Pass 2 enriches TVmaze (via OriginalTitle) and TMDB (via IMDb lookup).
	item := MediaItem{ID: "edgerunners", Kind: "series", Title: "赛博朋克：边缘行者", scrapePending: true}
	if err := db.PutMediaItem(ctx, item); err != nil {
		t.Fatal(err)
	}
	ep := Episode{ID: "edgerunners-s2e1", SeriesID: item.ID, SeasonNum: 2, EpisodeNum: 1}
	if err := db.PutEpisode(ctx, ep); err != nil {
		t.Fatal(err)
	}
	if err := queue.Run(ctx, item.ID); err != nil {
		t.Fatal(err)
	}
	gotItem, err := db.GetMediaItem(ctx, item.ID)
	if err != nil {
		t.Fatal(err)
	}
	meta := DecodeMediaMetadata(gotItem.MetadataJSON)
	if gotItem.Title != "赛博朋克：边缘行者" || gotItem.Overview != "Bangumi简介" || gotItem.BackdropKey != "https://img.example/backdrop.jpg" ||
		meta.Status != "Ended" || !slices.Equal(meta.Countries, []string{"JP"}) || !slices.Equal(meta.Cast, []string{"KENN"}) {
		t.Fatalf("hybrid auto-scrape did not merge across providers: item=%+v meta=%+v", gotItem, meta)
	}
	gotEp, err := db.GetEpisode(ctx, ep.ID)
	if err != nil {
		t.Fatal(err)
	}
	if gotEp.Title != "慢舞的最后机会" || gotEp.Overview != "TVmaze S2E1 overview" || gotEp.StillKey != "https://img.example/s2e1.jpg" {
		t.Fatalf("hybrid auto-scrape did not merge S2E1 fields: %+v", gotEp)
	}

	// 2. Manual Rematch to Bangumi: keeps Bangumi as primary while enriching Backdrop, Status, Countries & S2E1 Still/Overview from TVmaze+TMDB.
	rematchItem := MediaItem{ID: "edgerunners-rematch", Kind: "series", Title: "Unknown Folder"}
	if err := db.PutMediaItem(ctx, rematchItem); err != nil {
		t.Fatal(err)
	}
	rematchEp := Episode{ID: "edgerunners-rematch-s2e1", SeriesID: rematchItem.ID, SeasonNum: 2, EpisodeNum: 1}
	if err := db.PutEpisode(ctx, rematchEp); err != nil {
		t.Fatal(err)
	}
	if err := queue.Rematch(ctx, rematchItem.ID, BangumiID, "bgm-1", true); err != nil {
		t.Fatal(err)
	}
	gotRematch, err := db.GetMediaItem(ctx, rematchItem.ID)
	if err != nil {
		t.Fatal(err)
	}
	rematchMeta := DecodeMediaMetadata(gotRematch.MetadataJSON)
	if !gotRematch.ScrapeLocked || gotRematch.PosterKey != "bangumi-poster" || gotRematch.BackdropKey != "https://img.example/backdrop.jpg" ||
		rematchMeta.Status != "Ended" || len(rematchMeta.CastMembers) != 1 {
		t.Fatalf("hybrid rematch did not enrich primary match: item=%+v meta=%+v", gotRematch, rematchMeta)
	}
	gotRematchEp, err := db.GetEpisode(ctx, rematchEp.ID)
	if err != nil {
		t.Fatal(err)
	}
	if gotRematchEp.Title != "慢舞的最后机会" || gotRematchEp.Overview != "TVmaze S2E1 overview" || gotRematchEp.StillKey != "https://img.example/s2e1.jpg" {
		t.Fatalf("hybrid rematch did not merge S2E1 fields: %+v", gotRematchEp)
	}
}

type seasonDetailTestScraper struct {
	mergeTestScraper
	seasonDetails map[int]ScrapeSeason
}

func (p seasonDetailTestScraper) GetSeasonDetail(_ context.Context, req SeasonRequest) (ScrapeSeason, error) {
	return p.seasonDetails[req.Season], nil
}

func TestScrapeSavesPerSeasonMetadataAndUpgradesCJKTitle(t *testing.T) {
	ctx := t.Context()
	db, err := Open(ctx, ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	var registry ScraperRegistry
	tmdb := seasonDetailTestScraper{
		mergeTestScraper: mergeTestScraper{
			testScraper: testScraper{id: TMDBID, kind: "series", search: func(ScrapeQuery) ([]ScrapeCandidate, error) {
				return []ScrapeCandidate{{ExternalID: "105248", Title: "赛博朋克：边缘行者", OriginalTitle: "Cyberpunk: Edgerunners", Year: 2022}}, nil
			}},
			detail: ScrapeDetail{
				ScrapeCandidate: ScrapeCandidate{ExternalID: "105248", Title: "赛博朋克：边缘行者", OriginalTitle: "Cyberpunk: Edgerunners", Year: 2022, Overview: "Season 1 overview"},
				Rating:          8.5,
			},
		},
		seasonDetails: map[int]ScrapeSeason{
			2: {
				Detail: ScrapeDetail{
					ScrapeCandidate: ScrapeCandidate{ExternalID: "105248", Title: "第 2 季", Year: 2026},
					Rating:          7.1,
				},
				AirDate:  "2026-10-20",
				Episodes: []ScrapeEpisode{{Episode: 1, StillURL: "https://img.example/s2e1-still.jpg", RuntimeSec: 1680}},
			},
		},
	}
	bangumi := seasonDetailTestScraper{
		mergeTestScraper: mergeTestScraper{
			testScraper: testScraper{id: BangumiID, kind: "series", search: func(ScrapeQuery) ([]ScrapeCandidate, error) {
				return []ScrapeCandidate{{ExternalID: "309311", Title: "赛博朋克：边缘行者", OriginalTitle: "Cyberpunk: Edgerunners", Year: 2022}}, nil
			}},
			detail: ScrapeDetail{
				ScrapeCandidate: ScrapeCandidate{ExternalID: "309311", Title: "赛博朋克：边缘行者", OriginalTitle: "Cyberpunk: Edgerunners", Year: 2022, Overview: "S1 BGM overview"},
				Rating:          8.3,
				ExternalIDs:     map[string]string{BangumiID: "309311"},
			},
		},
		seasonDetails: map[int]ScrapeSeason{
			2: {
				Detail: ScrapeDetail{
					ScrapeCandidate: ScrapeCandidate{
						ExternalID:    "513878",
						Title:         "赛博朋克：边缘行者 2",
						OriginalTitle: "Cyberpunk: Edgerunners 2",
						Year:          2026,
						Overview:      "微克与D的故事",
						PosterURL:     "https://img.example/s2-bgm.jpg",
					},
					Rating:      5.4,
					Directors:   []string{"五十嵐海"},
					Cast:        []string{"利根健太朗"},
					CastMembers: []CastMember{{Name: "利根健太朗", Character: "Weak Kingsley", Role: "cast"}},
					ExternalIDs: map[string]string{BangumiID: "513878"},
				},
				AirDate:  "2026-10-20",
				Episodes: []ScrapeEpisode{{Episode: 1, Title: "最后一支慢舞", AirDate: "2026-10-20", RuntimeSec: 1680}},
			},
		},
	}
	if err := registry.RegisterProvider(tmdb); err != nil {
		t.Fatal(err)
	}
	if err := registry.RegisterProvider(bangumi); err != nil {
		t.Fatal(err)
	}

	item := MediaItem{ID: "edge", Kind: "series", Title: "Cyberpunk: Edgerunners", scrapePending: true}
	if err := db.PutMediaItem(ctx, item); err != nil {
		t.Fatal(err)
	}
	// Pre-populate an English fallback episode title to verify auto-upgrade to CJK title.
	ep := Episode{ID: "edge-s2e1", SeriesID: item.ID, SeasonNum: 2, EpisodeNum: 1, Title: "Last Chance for a Slow Dance"}
	if err := db.PutEpisode(ctx, ep); err != nil {
		t.Fatal(err)
	}

	queue := NewScrapeQueue(db, &registry, ScrapeQueueOptions{Interval: -1, Language: "zh-CN"})
	if err := queue.Run(ctx, item.ID); err != nil {
		t.Fatal(err)
	}

	gotItem, err := db.GetMediaItem(ctx, item.ID)
	if err != nil {
		t.Fatal(err)
	}
	meta := DecodeMediaMetadata(gotItem.MetadataJSON)
	s2, ok := meta.Seasons[2]
	if !ok {
		t.Fatalf("expected Season 2 metadata to be saved, got meta=%+v", meta)
	}
	// Non-generic Bangumi title "赛博朋克：边缘行者 2" wins over generic TMDB "第 2 季".
	if s2.Title != "赛博朋克：边缘行者 2" || s2.Year != 2026 || s2.Overview != "微克与D的故事" ||
		s2.PosterURL != "https://img.example/s2-bgm.jpg" || s2.ExternalIDs[BangumiID] != "513878" ||
		!slices.Equal(s2.Directors, []string{"五十嵐海"}) || len(s2.Ratings) != 2 {
		t.Fatalf("unexpected Season 2 metadata: %+v", s2)
	}
	gotEp, err := db.GetEpisode(ctx, ep.ID)
	if err != nil {
		t.Fatal(err)
	}
	if gotEp.Title != "最后一支慢舞" || gotEp.StillKey != "https://img.example/s2e1-still.jpg" {
		t.Fatalf("expected localized CJK episode title + TMDB still, got %+v", gotEp)
	}
}

func TestScrapeClearsPendingWhenAnotherProviderMatchesDespiteProviderError(t *testing.T) {
	ctx := t.Context()
	db, err := Open(ctx, ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	service := NewService(db, nil, nil, nil, ScrapeQueueOptions{Interval: -1})
	// Higher-priority provider fails with HTTP 400 while lower-priority provider succeeds.
	if err := service.Scrapers.RegisterProvider(testScraper{
		id: DoubanID, kind: "series",
		search: func(ScrapeQuery) ([]ScrapeCandidate, error) {
			return nil, scraperHTTPStatus(400)
		},
	}); err != nil {
		t.Fatal(err)
	}
	if err := service.Scrapers.RegisterProvider(mergeTestScraper{
		testScraper: testScraper{id: BangumiID, kind: "series", search: func(q ScrapeQuery) ([]ScrapeCandidate, error) {
			return []ScrapeCandidate{{ExternalID: "309311", Title: "赛博朋克：边缘行者", Year: 2022}}, nil
		}},
		detail: ScrapeDetail{
			ScrapeCandidate: ScrapeCandidate{ExternalID: "309311", Title: "赛博朋克：边缘行者", Year: 2022, Overview: "Bangumi简介"},
			Rating:          8.3,
		},
	}); err != nil {
		t.Fatal(err)
	}

	item := MediaItem{ID: "edgerunners", Kind: "series", Title: "赛博朋克：边缘行者", Year: 2022, scrapePending: true}
	if err := db.PutMediaItem(ctx, item); err != nil {
		t.Fatal(err)
	}

	err = service.ScrapeQueue.Run(ctx, item.ID)
	if err == nil || !errors.Is(err, scraperHTTPStatus(400)) {
		t.Fatalf("expected provider warning error to be reported, got %v", err)
	}
	got, err := db.GetMediaItem(ctx, item.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Overview != "Bangumi简介" || got.Rating != 8.3 {
		t.Fatalf("expected Bangumi metadata to be saved, got %+v", got)
	}
	if got.ScrapePending() {
		t.Fatalf("expected scrape_pending to be cleared once another provider matched, got %+v", got)
	}
	if err := service.ScrapePending(ctx, "", func(ScanProgress) {
		t.Error("expected no pending items left to scrape on subsequent runs")
	}); err != nil {
		t.Fatal(err)
	}
}
