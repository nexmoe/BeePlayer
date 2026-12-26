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
