package welcome

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/i18n"
)

func openCachedCatalog(t *testing.T, f *cachedCatalogFixture, id string) (*WelcomeWindow, *ui.Tester) {
	t.Helper()
	w := New(WelcomeDeps{Library: f})
	tt := ui.NewTester(w.View(), 390, 844)
	t.Cleanup(tt.Close)
	t.Cleanup(w.Close)
	tt.Frame()
	w.OpenDetail(id)
	tt.Frame()
	tt.Advance(500 * time.Millisecond)
	return w, tt
}

func TestCatalogDetailStaleRevalidation(t *testing.T) {
	for _, scenario := range []string{"memory", "disk", "unavailable", "failure", "switch", "close"} {
		t.Run(scenario, func(t *testing.T) {
			src := catalogFixtureSource("A", "shows")
			f := newCachedCatalogFixture(src)
			det := cachedCatalogSeries(src)
			det.CatalogStale = true
			if scenario == "disk" {
				f.details[det.ID] = &MediaDetail{MediaCard: det.MediaCard, RemotePath: det.RemotePath}
				f.cached = CatalogDetailPage{Detail: det, DefaultSeason: det.CatalogDefaultSeason}
			} else {
				if scenario == "switch" {
					det.Seasons[0] = Season{Number: 1, Episodes: []Episode{{ID: "e1", SeasonNum: 1, EpisodeNum: 1, Title: "Opening", PlayURL: "first"}}}
				}
				f.details[det.ID] = &det
			}
			w, tt := openCachedCatalog(t, f, det.ID)
			if scenario == "disk" {
				_ = nextCatalogCall(t, f.reads)
				waitUntilWelcome(t, tt, func() bool { return tt.HasText("Arrival") }, "stale disk snapshot")
			}
			req := nextCatalogCall(t, f.detailsRequested)
			if !req.refresh || !IsCatalogRevalidation(req.ctx) || req.season != 2 || req.anchor != "" || len(f.enriched) > 0 {
				t.Fatalf("unexpected validation %+v, separate metadata calls: %v", req, f.enriched)
			}
			checkAvailable := func() {
				t.Helper()
				if !tt.HasText("Arrival") || !tt.HasText(det.Overview) || !tt.HasText(detailPlayCTALabelForEpisode(&det, det.ResumeEpisode)) || w.detailSeason.Peek() != 2 {
					t.Fatalf("snapshot unavailable during refresh: %v", tt.Texts())
				}
			}
			checkQuiet := func() {
				t.Helper()
				for range 3 {
					w.Refresh()
					tt.Frame()
				}
				if len(f.detailsRequested)+len(f.discoveries)+len(f.reads) > 0 {
					t.Fatal("redraw restarted a lookup")
				}
			}
			checkAvailable()
			checkQuiet()
			switch scenario {
			case "close":
				w.PopDetail()
				tt.Frame()
				if req.ctx.Err() == nil {
					t.Fatal("close did not cancel revalidation")
				}
				return
			case "switch":
				if err := tt.Click(i18n.Tf("welcome.detail.seasonNum", map[string]any{"num": 1})); err != nil {
					t.Fatal(err)
				}
				tt.Frame()
				if req.ctx.Err() == nil || !tt.HasText("Opening") || w.detailSeason.Peek() != 1 {
					t.Fatal("season switch left old revalidation active")
				}
				if got := nextCatalogCall(t, f.discoveries); got != 1 {
					t.Fatalf("discovery for season %d", got)
				}
				checkQuiet()
				return
			case "failure", "unavailable":
				if scenario == "failure" {
					close(req.reply)
				} else {
					req.reply <- CatalogDetailPage{UnavailableReason: "unavailable"}
				}
				waitUntilWelcome(t, tt, func() bool { return tt.HasText(i18n.T("welcome.detail.loadedAvailable")) }, "retained snapshot feedback")
				checkAvailable()
				checkQuiet()
				if err := tt.Click(i18n.T("common.retry")); err != nil {
					t.Fatal(err)
				}
				req = nextCatalogCall(t, f.detailsRequested)
				if !req.refresh || IsCatalogRevalidation(req.ctx) || req.season != 2 {
					t.Fatalf("wrong manual retry: %+v", req)
				}
			}
			updated := det
			updated.Overview = "New overview"
			updated.CatalogCached, updated.CatalogStale = false, false
			req.reply <- CatalogDetailPage{Detail: updated}
			waitUntilWelcome(t, tt, func() bool { return tt.HasText(updated.Overview) }, "refreshed snapshot")
			if scenario == "failure" || scenario == "unavailable" {
				if got := nextCatalogCall(t, f.discoveries); got != 2 {
					t.Fatalf("manual refresh discovered season %d", got)
				}
			}
			checkQuiet()
			assertReactiveClean(t, tt)
		})
	}
}

func TestCatalogDetailScrapeStatus(t *testing.T) {
	for _, kind := range []MediaKind{MediaMovie, MediaSeries} {
		t.Run(string(kind), func(t *testing.T) {
			src := catalogFixtureSource("A", "shows")
			f := newCachedCatalogFixture(src)
			det := cachedCatalogSeries(src)
			det.Kind = kind
			if kind == MediaMovie {
				det.Seasons = nil
				det.ResumeEpisode = nil
				det.PlayURL = "stream"
			} else {
				det.Seasons[0] = Season{Number: 1, Episodes: []Episode{{ID: "e1", SeasonNum: 1, EpisodeNum: 1, Title: "Opening", StillKey: "first"}}}
			}
			det.ScrapeState = DetailScrapeFailed
			f.details[det.ID] = &det
			w, tt := openCachedCatalog(t, f, det.ID)
			if !tt.HasText(i18n.T("welcome.detail.scrapeFailed")) {
				t.Fatal("catalog metadata failure hidden")
			}
			retry := i18n.T("welcome.detail.scrapeRetry")
			if r, ok := tt.Find(retry); !ok || r.X < 0 || r.X+r.W > 390 || r.Y < 0 || r.Y+r.H > 844 || r.H < 43.9 {
				t.Fatalf("unreachable metadata retry: %+v", r)
			}
			if err := tt.Click(retry); err != nil {
				t.Fatal(err)
			}
			waitUntilWelcome(t, tt, func() bool { return tt.HasText(i18n.T("welcome.detail.scraping")) }, "metadata progress")
			if tt.HasExactText(retry) || len(f.retried) != 1 || f.retried[0] != det.ID {
				t.Fatal("retry did not start exactly one metadata lookup")
			}
			if kind == MediaSeries && f.retrySeason != 2 || kind == MediaMovie && f.retrySeason != 0 {
				t.Fatalf("metadata retry used the wrong season: %d", f.retrySeason)
			}
			for _, tc := range []struct {
				state DetailScrapeState
				key   string
			}{{DetailScrapeNoMatch, "scrapeNoMatch"}, {DetailScrapeDisabled, "scrapeDisabled"}, {DetailScraped, "scrapeDone"}} {
				f.mu.Lock()
				det.ScrapeState = tc.state
				f.mu.Unlock()
				w.Refresh()
				if kind == MediaMovie && tc.state == DetailScraped {
					waitUntilWelcome(t, tt, func() bool {
						return !tt.HasText(i18n.T("welcome.detail.scrapeDisabled")) && !tt.HasText(i18n.T("welcome.detail.scrapeDone"))
					}, "hidden complete scrape status")
					continue
				}
				text := i18n.T("welcome.detail." + tc.key)
				if kind == MediaSeries && tc.state == DetailScraped {
					text = i18n.Tf("welcome.detail.episodeArtwork", map[string]any{"found": 0, "total": 1})
				}
				waitUntilWelcome(t, tt, func() bool { return tt.HasText(text) }, text)
			}
			if len(f.detailsRequested)+len(f.discoveries)+len(f.reads) > 0 || len(f.enriched) != 1 || !tt.HasText(det.Overview) {
				t.Fatal("metadata update reset the detail session")
			}
			assertReactiveClean(t, tt)
		})
	}
}

func TestCatalogDetailRevalidationKeepsMoviePin(t *testing.T) {
	src := catalogFixtureSource("A", "movies")
	f := newCachedCatalogFixture(src)
	det := MediaDetail{
		MediaCard:  MediaCard{ID: "catalog:film", Title: "The Orchard", Kind: MediaMovie, SourceID: src.ID, SourceName: src.Name, CatalogRevision: src.Revision, PlayURL: "auto"},
		RemotePath: "movie", CatalogCached: true, CatalogStale: true,
		Versions: []MediaVersion{{ID: "a", Label: "Site A", PlayURL: "streamA"}, {ID: "b", Label: "Site B", PlayURL: "streamB"}},
	}
	f.details[det.ID] = &det
	w, tt := openCachedCatalog(t, f, det.ID)
	req := nextCatalogCall(t, f.detailsRequested)
	if req.season != 0 || req.anchor != "" || !IsCatalogRevalidation(req.ctx) {
		t.Fatalf("unexpected movie lookup: %+v", req)
	}
	if err := tt.Click(i18n.T("welcome.detail.version")); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click("Site B"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	updated := det
	updated.CatalogCached, updated.CatalogStale = false, false
	updated.Versions = det.Versions[:1]
	req.reply <- CatalogDetailPage{Detail: updated}
	waitUntilWelcome(t, tt, func() bool { return tt.HasText(i18n.T("welcome.detail.loadedAvailable")) }, "missing pinned version feedback")
	if w.detailVersion.Peek() != "b" || !tt.HasText("Site B") {
		t.Fatal("validation replaced the selected movie source")
	}
	if err := tt.Click(i18n.T("common.retry")); err != nil {
		t.Fatal(err)
	}
	retry := nextCatalogCall(t, f.detailsRequested)
	if !retry.refresh || retry.anchor != "" || IsCatalogRevalidation(retry.ctx) {
		t.Fatalf("unexpected manual request: %+v", retry)
	}
	updated.Versions = det.Versions
	updated.Overview = "Fresh movie"
	retry.reply <- CatalogDetailPage{Detail: updated}
	waitUntilWelcome(t, tt, func() bool { return tt.HasText(updated.Overview) }, "manual movie update")
	if w.detailVersion.Peek() != "b" || len(f.detailsRequested)+len(f.discoveries)+len(f.reads) > 0 {
		t.Fatal("manual retry lost its pin or started another lookup")
	}
	assertReactiveClean(t, tt)
}
