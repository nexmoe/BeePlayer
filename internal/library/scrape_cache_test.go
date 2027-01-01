package library

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type cachedScraper struct {
	searches, details, seasons atomic.Int32
	fail                       atomic.Bool
}

func (*cachedScraper) ID() string      { return "cached" }
func (*cachedScraper) Name() string    { return "Cached" }
func (*cachedScraper) Kinds() []string { return []string{"series"} }
func (p *cachedScraper) Search(_ context.Context, r ScrapeQuery) ([]ScrapeCandidate, error) {
	p.searches.Add(1)
	return []ScrapeCandidate{{ExternalID: "42", Title: r.Title, Year: r.Year, Overview: "discarded preview", PosterURL: "https://a.example/cover?token=secret"}}, nil
}
func (p *cachedScraper) GetDetail(_ context.Context, r DetailRequest) (ScrapeDetail, error) {
	p.details.Add(1)
	if p.fail.Load() {
		return ScrapeDetail{}, fs.ErrNotExist
	}
	return ScrapeDetail{
		ScrapeCandidate: ScrapeCandidate{ExternalID: r.ExternalID, Title: "Orchard", Year: 2025, Overview: r.Language, PosterURL: "https://a.example/cover.jpg"},
		BackdropURL:     "https://user:secret@a.example/wide.jpg",
		LogoURL:         "https://a.example/title.png?token=secret",
		CastMembers:     []CastMember{{Name: "Actor", ProfileURL: "https://a.example/profile.jpg?token=secret"}},
		ExternalIDs:     map[string]string{"imdb": "tt42", "bad": "token=secret", "apiKey": "secret"},
	}, nil
}
func (p *cachedScraper) GetSeason(_ context.Context, r SeasonRequest) ([]ScrapeEpisode, error) {
	p.seasons.Add(1)
	return []ScrapeEpisode{{Episode: 1, Title: "Apple", StillURL: "https://a.example/apple.jpg"}, {Episode: 2, Title: "Pear", StillURL: "https://a.example/pear.jpg#secret"}}, nil
}

func TestScrapeCacheReopensForIndexAndIsolatesRequests(t *testing.T) {
	ctx := t.Context()
	p := &cachedScraper{}
	registry := new(ScraperRegistry)
	if err := registry.RegisterProvider(p); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(t.TempDir(), "library.db")
	open := func() *ScrapeQueue {
		t.Helper()
		db, err := Open(ctx, file)
		if err != nil {
			t.Fatal(err)
		}
		return NewScrapeQueue(db, registry, ScrapeQueueOptions{Interval: -1, Language: "en"})
	}
	q := open()
	query := ScrapeQuery{Kind: "series", Title: "Orchard", Year: 2025, Language: "en"}
	detail := DetailRequest{Kind: "series", ExternalID: "42", Language: "en"}
	season := SeasonRequest{DetailRequest: detail, Season: 1}
	rows, err := q.SearchProvider(ctx, p, query)
	if err != nil || len(rows) != 1 {
		t.Fatalf("search: %v, %v", rows, err)
	}
	d, err := q.ProviderDetail(ctx, p, detail)
	if err != nil || !strings.Contains(d.CastMembers[0].ProfileURL, "secret") || d.ExternalIDs["bad"] == "" {
		t.Fatalf("live response changed: %+v, %v", d, err)
	}
	s, err := q.ProviderSeason(ctx, p, season)
	if err != nil || !strings.Contains(s.Episodes[1].StillURL, "secret") {
		t.Fatalf("live season changed: %+v, %v", s, err)
	}
	if err := q.db.Close(); err != nil {
		t.Fatal(err)
	}

	q = open()
	defer q.db.Close()
	raw, err := q.db.reader().Query(ctx, "SELECT payload FROM scrape_cache")
	if err != nil || len(raw.Values) != 3 {
		t.Fatalf("saved cache: %+v, %v", raw, err)
	}
	for _, row := range raw.Values {
		if data := readText(row[0]); strings.Contains(data, "secret") || strings.Contains(data, "discarded preview") {
			t.Fatalf("unsafe payload: %s", data)
		}
	}
	items, err := q.db.ListMediaItems(ctx)
	if err != nil || len(items) != 0 {
		t.Fatalf("a lookup created library items: %v, %v", items, err)
	}
	if err := q.db.PutMediaItem(ctx, MediaItem{ID: "show", Kind: query.Kind, Title: query.Title, Year: query.Year}); err != nil {
		t.Fatal(err)
	}
	if err := q.db.PutEpisode(ctx, Episode{ID: "ep", SeriesID: "show", SeasonNum: 1, EpisodeNum: 1}); err != nil {
		t.Fatal(err)
	}
	if err := q.Run(ctx, "show"); err != nil {
		t.Fatal(err)
	}
	item, err := q.db.GetMediaItem(ctx, "show")
	if err != nil || item.Overview != "en" || item.PosterKey != d.PosterURL || item.BackdropKey != "" {
		t.Fatalf("indexed header: %+v, %v", item, err)
	}
	episode, err := q.db.GetEpisode(ctx, "ep")
	if err != nil || episode.StillKey != s.Episodes[0].StillURL || episode.Title != "Apple" {
		t.Fatalf("indexed episode: %+v, %v", episode, err)
	}
	if p.searches.Load() != 1 || p.details.Load() != 1 || p.seasons.Load() != 1 {
		t.Fatalf("refetched cached data: search=%d detail=%d season=%d", p.searches.Load(), p.details.Load(), p.seasons.Load())
	}

	localized := detail
	localized.Language = "ko"
	got, err := q.ProviderDetail(ctx, p, localized)
	if err != nil || got.Overview != "ko" || p.details.Load() != 2 {
		t.Fatalf("language isolation: %+v, %v", got, err)
	}
	season.Season = 2
	if _, err := q.ProviderSeason(ctx, p, season); err != nil || p.seasons.Load() != 2 {
		t.Fatalf("season isolation: %d, %v", p.seasons.Load(), err)
	}
	p.fail.Store(true)
	if _, err := q.ProviderDetail(WithScrapeRefresh(ctx), p, detail); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("refresh: %v", err)
	}
	got, err = q.ProviderDetail(ctx, p, detail)
	if err != nil || got.Overview != "en" || p.details.Load() != 3 {
		t.Fatalf("failed refresh replaced known metadata: %+v, %v", got, err)
	}
	p.fail.Store(false)
	if err := q.Rematch(ctx, "show", p.ID(), detail.ExternalID, true); err != nil || p.details.Load() != 4 {
		t.Fatalf("rematch skipped live request: %d, %v", p.details.Load(), err)
	}
	if err := q.Run(WithScrapeRefresh(ctx), "show"); err != nil || p.details.Load() != 4 {
		t.Fatalf("locked item was scraped: %d, %v", p.details.Load(), err)
	}
}

func TestScrapeCacheSerializesMisses(t *testing.T) {
	ctx := t.Context()
	db, err := Open(ctx, ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	q := NewScrapeQueue(db, new(ScraperRegistry), ScrapeQueueOptions{Interval: -1})
	p := new(cachedScraper)
	var readers sync.WaitGroup
	for range 12 {
		readers.Go(func() {
			d, err := q.ProviderDetail(ctx, p, DetailRequest{Kind: "series", ExternalID: "42", Language: "en"})
			if err != nil || d.Overview != "en" {
				t.Errorf("detail: %+v, %v", d, err)
			}
		})
	}
	readers.Wait()
	if got := p.details.Load(); got != 1 {
		t.Fatalf("concurrent requests = %d", got)
	}
}

const catalogChoiceSchema = `CREATE TABLE IF NOT EXISTS catalog_scrape_choices (
	source_id TEXT NOT NULL REFERENCES sources(id) ON DELETE CASCADE,
	source_updated INTEGER NOT NULL, source_rev INTEGER NOT NULL, provider TEXT NOT NULL,
	item_id TEXT NOT NULL, choice TEXT NOT NULL,
	PRIMARY KEY(source_id, item_id)
)`

// SaveCatalogChoice creates a version-8 fixture for migration tests.
func (d *DB) SaveCatalogChoice(ctx context.Context, key CatalogDetailKey, c CatalogScrapeChoice) error {
	if _, err := d.db.Execute(ctx, catalogChoiceSchema); err != nil {
		return err
	}
	raw, err := json.Marshal(c)
	if err != nil {
		return err
	}
	_, err = d.db.Execute(ctx, "INSERT INTO catalog_scrape_choices VALUES(?,?,?,?,?,?)", key.SourceID, timeValue(key.UpdatedAt), key.Revision, key.Provider, key.ItemID, string(raw))
	return err
}

func TestCatalogWorkRejectsStaleSourceAndPrivateFields(t *testing.T) {
	ctx := t.Context()
	db, err := Open(ctx, ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := db.PutSource(ctx, Source{ID: "demo", Kind: "plugin", Name: "First"}); err != nil {
		t.Fatal(err)
	}
	src, err := db.GetSource(ctx, "demo")
	if err != nil {
		t.Fatal(err)
	}
	key, err := db.CatalogKey(ctx, src.ID, "provider", "item", "en")
	if err != nil {
		t.Fatal(err)
	}
	p := new(cachedScraper)
	reg := new(ScraperRegistry)
	if err := reg.RegisterProvider(p); err != nil {
		t.Fatal(err)
	}
	q := NewScrapeQueue(db, reg, ScrapeQueueOptions{Language: "en", Interval: -1})
	input := CatalogScrape{Item: MediaItem{Kind: "series", Title: "Orchard", Year: 2025, ExternalIDsJSON: `{"filter":"secret"}`},
		Language: "en", Primary: true, Provider: p.ID(), ExternalID: "42", Lock: true, Episodes: []Episode{{SeasonNum: 1, EpisodeNum: 1}, {SeasonNum: 1, EpisodeNum: 2}}}
	input.Season.Number = 1
	item, eps, err := q.ScrapeCatalog(ctx, input)
	if err != nil {
		t.Fatal(err)
	}
	saved, err := db.RematchCatalogWork(ctx, key, item, eps)
	if err != nil || !saved.Item.ScrapeLocked || len(saved.Episodes) != 2 || saved.Item.PosterKey != "https://a.example/cover.jpg" || saved.Episodes[0].StillKey != "https://a.example/apple.jpg" {
		t.Fatalf("lost selection: %+v, %v", saved, err)
	}
	raw, err := json.Marshal(saved)
	if err != nil || strings.Contains(string(raw), "secret") {
		t.Fatal("unsafe work", err)
	}
	src.Name = "Second"
	if err := db.PutSource(ctx, src); err != nil {
		t.Fatal(err)
	}
	if _, err := db.RematchCatalogWork(ctx, key, item, eps); !errors.Is(err, fs.ErrClosed) {
		t.Fatalf("stale caller: %v", err)
	}
	if saved, err := db.GetWork(ctx, CatalogItemID(key.SourceID, key.ItemID)); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("reused stale lock: %+v %v", saved, err)
	}
}

func TestScrapeCacheSeparatesMirrors(t *testing.T) {
	ctx := t.Context()
	db, err := Open(ctx, ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	q := NewScrapeQueue(db, new(ScraperRegistry), ScrapeQueueOptions{Interval: -1})
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		io.WriteString(w, `{"id":42,"name":"Orchard","poster_path":"/cover.jpg"}`)
	}))
	defer server.Close()
	check := func(base, images, token string, want int32) {
		t.Helper()
		p, err := NewTMDB(TMDBOptions{APIKey: token, BaseURL: server.URL + base, ImageBaseURL: images, Client: server.Client()})
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(p.ScrapeCacheScope(), token) {
			t.Fatal("provider scope includes a credential")
		}
		d, err := q.ProviderDetail(ctx, p, DetailRequest{Kind: "series", ExternalID: "42", Language: "en"})
		if err != nil || !strings.HasPrefix(d.PosterURL, images+"/") || requests.Load() != want {
			t.Fatalf("mirror cache: %s, calls=%d, %v", d.PosterURL, requests.Load(), err)
		}
	}
	check("/a", "https://a.example", "credential-one", 1)
	check("/a", "https://a.example", "credential-two", 1)
	check("/b", "https://a.example", "credential-two", 2)
	check("/b", "https://b.example", "credential-two", 3)
}

func TestScrapeWorkSurvivesReplyEvictionAndRestarts(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "works.sqlite")
	provider := new(cachedScraper)
	reg := new(ScraperRegistry)
	if err := reg.RegisterProvider(provider); err != nil {
		t.Fatal(err)
	}
	open := func() *ScrapeQueue {
		t.Helper()
		db, err := Open(ctx, path)
		if err != nil {
			t.Fatal(err)
		}
		return NewScrapeQueue(db, reg, ScrapeQueueOptions{Language: "en", Interval: -1})
	}
	q := open()
	if err := q.db.PutSource(ctx, Source{ID: "catalog", Kind: "plugin", Name: "catalog"}); err != nil {
		t.Fatal(err)
	}
	key, err := q.db.CatalogKey(ctx, "catalog", "demo", "orchard", "en")
	if err != nil {
		t.Fatal(err)
	}
	input := CatalogScrape{
		Item:     MediaItem{Kind: "series", Title: "Orchard", Year: 2025},
		Episodes: []Episode{{SeasonNum: 1, EpisodeNum: 1}},
		Primary:  true, Language: "en",
	}
	input.Season.Number = 1
	item, eps, err := q.ScrapeCatalog(ctx, input)
	if err != nil {
		t.Fatal(err)
	}
	work, err := q.db.PutCatalogWork(ctx, key, item, eps)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := q.db.db.Execute(ctx, "DELETE FROM scrape_cache"); err != nil {
		t.Fatal(err)
	}
	if err := q.db.Close(); err != nil {
		t.Fatal(err)
	}

	q = open()
	defer q.db.Close()
	provider.fail.Store(true)
	if err := q.db.PutMediaItem(ctx, MediaItem{ID: "other-source", Kind: "series", Title: "Translated title", ExternalIDsJSON: `{"imdb":"tt42"}`}); err != nil {
		t.Fatal(err)
	}
	if err := q.db.PutEpisode(ctx, Episode{ID: "local-ep", SeriesID: "other-source", SeasonNum: 1, EpisodeNum: 1}); err != nil {
		t.Fatal(err)
	}
	if err := q.Run(ctx, "other-source"); err != nil {
		t.Fatal(err)
	}
	got, err := q.db.GetMediaItem(ctx, "other-source")
	if err != nil || got.Overview != "en" || got.PosterKey != "https://a.example/cover.jpg" {
		t.Fatalf("missing work metadata: %+v, %v", got, err)
	}
	ep, err := q.db.GetEpisode(ctx, "local-ep")
	if err != nil || ep.Title != "Apple" || ep.StillKey != "https://a.example/apple.jpg" {
		t.Fatalf("missing work episode: %+v, %v", ep, err)
	}
	other, err := q.db.GetWork(ctx, "other-source")
	if err != nil || other.ID != work.ID {
		t.Fatalf("split work: %v %v %v", work.ID, other.ID, err)
	}
	if provider.searches.Load() != 1 || provider.details.Load() != 1 || provider.seasons.Load() != 1 {
		t.Fatalf("re-fetched metadata after restart: search=%d detail=%d season=%d", provider.searches.Load(), provider.details.Load(), provider.seasons.Load())
	}
	if err := q.db.SetWorkScrapeLocked(ctx, CatalogItemID(key.SourceID, key.ItemID), true); err != nil {
		t.Fatal(err)
	}
	got, err = q.db.GetMediaItem(ctx, "other-source")
	if err != nil || !got.ScrapeLocked {
		t.Fatalf("catalog lock not propagated: %+v, %v", got, err)
	}
}

func TestScrapeWorkCoverage(t *testing.T) {
	request := []Episode{{SeasonNum: 2, EpisodeNum: 1}}
	w := Work{Item: MediaItem{Kind: "series", Overview: "剧情", PosterKey: "poster", BackdropKey: "wide", ExternalIDsJSON: `{"tmdb":"7"}`, MetadataJSON: EncodeMediaMetadata(MediaMetadata{ScrapeLanguage: "zh", ScrapedSeasons: []int{2}, CastMembers: []CastMember{{Name: "演员"}}})}, UpdatedAt: time.Now()}
	if !w.ScrapeCovers("zh", request) || w.ScrapeCovers("ja", request) || w.ScrapeCovers("zh", []Episode{{SeasonNum: 1, EpisodeNum: 1}}) {
		t.Fatal("work language or episode coverage mismatch")
	}
	w.UpdatedAt = time.Now().Add(-2 * ScrapeFreshness)
	if w.ScrapeCovers("zh", request) {
		t.Fatal("incomplete old season blocked a new lookup")
	}
	w.Episodes = []Episode{{SeasonNum: 2, EpisodeNum: 1, Title: "Arrival", StillKey: "https://a.example/ep.jpg"}}
	if !w.ScrapeCovers("zh", request) {
		t.Fatal("complete work expired with provider cache")
	}
	w.Item.ScrapeLocked = true
	if !w.ScrapeCovers("ja", request) {
		t.Fatal("lock lost on language change")
	}
}

func TestCatalogSeasonIDStaysWithSeason(t *testing.T) {
	ctx := t.Context()
	db, err := Open(ctx, ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	reg := new(ScraperRegistry)
	p := mergeTestScraper{testScraper: testScraper{id: DoubanID, kind: "series"}, detail: ScrapeDetail{ScrapeCandidate: ScrapeCandidate{Title: "First", ExternalID: "11"}}, episodes: []ScrapeEpisode{{Episode: 1, Title: "Pilot"}}}
	if err := reg.RegisterProvider(p); err != nil {
		t.Fatal(err)
	}
	q := NewScrapeQueue(db, reg, ScrapeQueueOptions{Interval: -1})
	input := CatalogScrape{Item: MediaItem{Kind: "series", Title: "Fourth", ExternalIDsJSON: `{"douban":"44"}`}, Episodes: []Episode{{SeasonNum: 1, EpisodeNum: 1}}, Language: "zh"}
	input.Season.Number = 1
	input.Season.ExternalIDs = map[string]string{DoubanID: "11"}
	item, episodes, err := q.ScrapeCatalog(ctx, input)
	if err != nil || decodeExternalIDs(item.ExternalIDsJSON)[DoubanID] != "44" || DecodeMediaMetadata(item.MetadataJSON).Seasons[1].ExternalIDs[DoubanID] != "11" || len(episodes) != 1 || episodes[0].Title != "Pilot" {
		t.Fatalf("cross-season identity mismatch: %+v %+v %v", item, episodes, err)
	}
}
