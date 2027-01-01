package library

import (
	"context"
	"fmt"
	"testing"
)

type benchSeriesScraper struct {
	episodes int
}

func (b benchSeriesScraper) ID() string      { return "bench" }
func (b benchSeriesScraper) Name() string    { return "Bench" }
func (b benchSeriesScraper) Kinds() []string { return []string{"series"} }
func (b benchSeriesScraper) Search(context.Context, ScrapeQuery) ([]ScrapeCandidate, error) {
	return []ScrapeCandidate{{ExternalID: "show-1", Title: "Detective Show", Year: 1996}}, nil
}
func (b benchSeriesScraper) GetDetail(context.Context, DetailRequest) (ScrapeDetail, error) {
	return ScrapeDetail{
		ScrapeCandidate: ScrapeCandidate{ExternalID: "show-1", Title: "Detective Show", Year: 1996, Overview: "Long running show"},
		Rating:          9.1,
		Genres:          []string{"Mystery", "Animation"},
	}, nil
}
func (b benchSeriesScraper) GetSeason(context.Context, SeasonRequest) ([]ScrapeEpisode, error) {
	out := make([]ScrapeEpisode, b.episodes)
	for i := range out {
		out[i] = ScrapeEpisode{
			Episode:    i + 1,
			Title:      fmt.Sprintf("Case File %04d", i+1),
			Overview:   fmt.Sprintf("Detailed overview for episode %04d", i+1),
			StillURL:   fmt.Sprintf("https://img.example/ep-%04d.jpg", i+1),
			AirDate:    "2020-01-01",
			RuntimeSec: 1440,
		}
	}
	return out, nil
}

// Measures scraping a 300-episode series (like anime/long-running TV shows in online catalogs).
// Previously, every episode update fired fts_episodes_UPDATE and rebuilt the series's
// entire 300-file FTS5 prefix index 300 times (O(N^2)).
func BenchmarkScrapeSeries300Episodes(b *testing.B) {
	ctx := b.Context()
	db, err := Open(ctx, ":memory:")
	if err != nil {
		b.Fatal(err)
	}
	defer db.Close()
	if err := db.PutSource(ctx, Source{ID: "src", Kind: "plugin", Name: "OnlineCatalog"}); err != nil {
		b.Fatal(err)
	}
	if err := db.PutMediaItem(ctx, MediaItem{ID: "show-1", Kind: "series", Title: "Detective Show", Year: 1996}); err != nil {
		b.Fatal(err)
	}
	const epCount = 300
	for i := 1; i <= epCount; i++ {
		epID := fmt.Sprintf("ep-%04d", i)
		if err := db.PutEpisode(ctx, Episode{ID: epID, SeriesID: "show-1", SeasonNum: 1, EpisodeNum: i}); err != nil {
			b.Fatal(err)
		}
		if err := db.PutMediaFile(ctx, MediaFile{
			ID: fmt.Sprintf("file-%04d", i), EpisodeID: epID, SourceID: "src",
			Path: fmt.Sprintf("Show/Detective.Show.S01E%04d.1080p.mkv", i),
		}); err != nil {
			b.Fatal(err)
		}
	}
	reg := &ScraperRegistry{}
	_ = reg.RegisterProvider(benchSeriesScraper{episodes: epCount})
	q := NewScrapeQueue(db, reg, ScrapeQueueOptions{Workers: 1, Interval: 1})

	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		// Force re-update of episode titles by toggling manual rematch each iteration.
		if err := q.Rematch(ctx, "show-1", "bench", "show-1", false); err != nil {
			b.Fatal(err)
		}
		b.StopTimer()
		// Clear episode titles so the next iteration genuinely updates all 300 episodes.
		if _, err := db.db.Execute(ctx, "UPDATE episodes SET title='', overview='', still_key='' WHERE series_id='show-1'"); err != nil {
			b.Fatal(err)
		}
		b.StartTimer()
	}
}
