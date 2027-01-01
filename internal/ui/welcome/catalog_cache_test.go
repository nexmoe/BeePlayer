package welcome

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/vfs"
)

func TestCatalogDetailFailureFeedback(t *testing.T) {
	for _, tc := range []struct {
		err error
		key string
	}{
		{context.DeadlineExceeded, "welcome.detail.timeout"},
		{vfs.ErrCatalogNetwork, "welcome.detail.connection"},
		{fs.ErrInvalid, "welcome.detail.invalid"},
		{errRepeatedEpisodeCursor, "welcome.detail.invalid"},
		{fs.ErrClosed, "welcome.detail.unavailable"},
		{fs.ErrNotExist, "welcome.detail.unavailable"},
		{errors.New("provider failure"), "welcome.detail.failed"},
	} {
		err := fmt.Errorf("https://example.org/private?token=hidden: %w", tc.err)
		if got := catalogDetailFailure(err); got != i18n.T(tc.key) {
			t.Errorf("unexpected feedback for %v: %q", tc.err, got)
		}
	}
}

type cachedCatalogFixture struct {
	*fixtureCatalog
	cached      CatalogDetailPage
	recovery    bool
	reads       chan catalogDetailCall
	discoveries chan int
	enriched    []string
	retried     []string
	retrySeason int
}

func newCachedCatalogFixture(src CatalogSource) *cachedCatalogFixture {
	return &cachedCatalogFixture{
		fixtureCatalog: &fixtureCatalog{
			stubLibrary: &stubLibrary{details: map[string]*MediaDetail{}}, sources: []CatalogSource{src},
			requests: make(chan catalogCall, 32), detailsRequested: make(chan catalogDetailCall, 32),
		},
		reads: make(chan catalogDetailCall, 8), discoveries: make(chan int, 8),
	}
}

func (f *cachedCatalogFixture) EnrichOnOpen(detail *MediaDetail) {
	f.enriched = append(f.enriched, detail.ID)
}

func (f *cachedCatalogFixture) RetryCatalogDetailScrape(id string, season int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.retried = append(f.retried, id)
	f.retrySeason = season
	f.details[id].ScrapeState = DetailScraping
}

func (f *cachedCatalogFixture) CachedCatalogRecovery(ctx context.Context, id string, season int, anchor string) (CatalogDetailPage, string) {
	if !f.recovery {
		return CatalogDetailPage{}, ""
	}
	f.reads <- catalogDetailCall{ctx: ctx, id: id, season: season, anchor: anchor}
	return f.cached, f.cached.Detail.RemotePath
}

func (f *cachedCatalogFixture) CachedCatalogDetail(ctx context.Context, id string, season int, anchor string) (CatalogDetailPage, bool) {
	f.reads <- catalogDetailCall{ctx: ctx, id: id, season: season, anchor: anchor}
	return f.cached, f.cached.Detail.ID == id
}

func (f *cachedCatalogFixture) DiscoverCatalogDetailRoutes(_ context.Context, _ string, season int) {
	f.discoveries <- season
}

func cachedCatalogSeries(src CatalogSource) MediaDetail {
	ep := Episode{ID: "e2", Title: "Arrival", SeasonNum: 2, EpisodeNum: 3, Progress: 37 * time.Second, RemotePath: "s2/e3", PlayURL: "stream"}
	return MediaDetail{
		MediaCard: MediaCard{ID: "catalog:orchard", SourceID: src.ID, SourceName: src.Name, Kind: MediaSeries, Title: "Orchard", CatalogRevision: src.Revision},
		Overview:  "Saved overview", CatalogCached: true, CatalogDefaultSeason: 1, RemotePath: ep.RemotePath, ResumeEpisode: &ep,
		Seasons: []Season{{Number: 1, CatalogUnloaded: true}, {Number: 2, Episodes: []Episode{ep}}},
	}
}

func TestCatalogDetailCacheValidation(t *testing.T) {
	src := catalogFixtureSource("A", "shows")
	for _, tc := range []struct {
		name   string
		change func(*MediaDetail)
		want   bool
	}{
		{"resume over default", func(*MediaDetail) {}, true},
		{"no resume and default loaded", func(d *MediaDetail) { d.ResumeEpisode = nil; d.RemotePath = ""; d.CatalogDefaultSeason = 2 }, true},
		{"unloaded default", func(d *MediaDetail) { d.ResumeEpisode = nil; d.RemotePath = "" }, false},
		{"absent default", func(d *MediaDetail) {
			d.ResumeEpisode = nil
			d.RemotePath = ""
			d.CatalogDefaultSeason = 3
			d.Seasons = d.Seasons[1:]
		}, false},
		{"foreign id", func(d *MediaDetail) { d.ID = "catalog:other" }, false},
		{"foreign source", func(d *MediaDetail) { d.SourceID = "other" }, false},
		{"revision changed", func(d *MediaDetail) { d.CatalogRevision++ }, false},
		{"metadata only", func(d *MediaDetail) { d.CatalogCached = false }, false},
		{"live", func(d *MediaDetail) { d.Live = true }, false},
		{"missing resume", func(d *MediaDetail) { d.RemotePath = "missing" }, false},
		{"pagination unfinished", func(d *MediaDetail) { d.Seasons[1].NextCursor = "more" }, false},
		{"unavailable", func(d *MediaDetail) { d.Seasons[1].UnavailableReason = "gone" }, false},
		{"movie", func(d *MediaDetail) { d.Kind = MediaMovie; d.Seasons = nil; d.PlayURL = "stream" }, true},
		{"movie without stream", func(d *MediaDetail) { d.Kind = MediaMovie; d.Seasons = nil }, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := cachedCatalogSeries(src)
			session := catalogDetailSession{routeID: d.ID, source: src.ID, revision: src.Revision}
			tc.change(&d)
			session.anchor = d.RemotePath
			if got := session.canRestore(&d, 2); got != tc.want {
				t.Errorf("canRestore = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestCatalogDetailCacheAndRefresh(t *testing.T) {
	for _, path := range []string{"memory", "disk", "recovery"} {
		t.Run(path, func(t *testing.T) {
			src := catalogFixtureSource("A", "shows")
			det := cachedCatalogSeries(src)
			originalID, originalAnchor := det.ID, det.RemotePath
			f := newCachedCatalogFixture(src)
			if path == "memory" {
				det.Seasons[0] = Season{Number: 1, Episodes: []Episode{{ID: "e1", SeasonNum: 1, EpisodeNum: 1, Title: "Opening", PlayURL: "first"}}}
				f.details[det.ID] = &det
			} else {
				header := &MediaDetail{MediaCard: det.MediaCard, RemotePath: det.RemotePath}
				if path == "recovery" {
					backup := catalogFixtureSource("B", "shows")
					f.sources = append(f.sources, backup)
					f.recovery = true
					originalAnchor, header.RemotePath = "old/e3", "old/e3"
					det = cachedCatalogSeries(backup)
					det.ID = "catalog:backup"
					f.details[det.ID] = &det
				}
				f.details[originalID] = header
				f.cached = CatalogDetailPage{Detail: det, DefaultSeason: det.CatalogDefaultSeason}
			}
			w := New(WelcomeDeps{Library: f})
			tt := ui.NewTester(w.View(), 390, 844)
			defer tt.Close()
			defer w.Close()
			tt.Frame()
			w.OpenDetail(originalID)
			tt.Frame()
			if path != "memory" {
				read := nextCatalogCall(t, f.reads)
				if read.id != originalID || read.season != 0 || read.anchor != originalAnchor {
					t.Fatalf("wrong disk request: %+v", read)
				}
				waitUntilWelcome(t, tt, func() bool { return tt.HasText("Arrival") }, "restored episode")
			}
			tt.Advance(500 * time.Millisecond)
			play := detailPlayCTALabelForEpisode(&det, det.ResumeEpisode)
			checkSaved := func() {
				t.Helper()
				if !tt.HasText(play) || !tt.HasText("Arrival") || !tt.HasText(det.Overview) || w.detailSeason.Peek() != 2 {
					t.Fatalf("lost saved episodes or resume position: %v", tt.Texts())
				}
			}
			checkSaved()
			if path == "recovery" && !tt.HasText(i18n.Tf("welcome.detail.usingBackup", map[string]any{"source": det.SourceName})) {
				t.Fatal("replacement source not disclosed")
			}
			if len(f.reads)+len(f.detailsRequested)+len(f.discoveries) != 0 {
				t.Fatal("unnecessary request on cache hit")
			}
			if path == "memory" {
				for _, season := range []int{1, 2} {
					label := i18n.Tf("welcome.detail.seasonNum", map[string]any{"num": season})
					if err := tt.Click(label); err != nil {
						t.Fatal(err)
					}
					tt.Frame()
					if got := nextCatalogCall(t, f.discoveries); got != season || len(f.detailsRequested)+len(f.reads) != 0 {
						t.Fatalf("switching to cached season %d discovered %d or reloaded episodes", season, got)
					}
				}
			}
			more := i18n.T("welcome.detail.moreActions")
			refresh := i18n.T("common.refresh")
			if tt.HasText(refresh) {
				t.Fatal("expected refresh merged into more actions menu")
			}
			clickMoreRefresh := func() {
				t.Helper()
				if r, ok := tt.Find(more); !ok || r.X < 0 || r.X+r.W > 390 || r.Y < 0 || r.Y+r.H > 844 || r.H < 44 {
					t.Fatalf("unreachable more actions %+v", r)
				}
				if err := tt.Click(more); err != nil {
					t.Fatal(err)
				}
				tt.Frame()
				if r, ok := tt.Find(refresh); !ok || r.X < 0 || r.X+r.W > 390 || r.Y < 0 || r.Y+r.H > 844 {
					t.Fatalf("unreachable refresh action %+v", r)
				}
				if err := tt.Click(refresh); err != nil {
					t.Fatal(err)
				}
				tt.Frame()
			}
			clickMoreRefresh()
			req := nextCatalogCall(t, f.detailsRequested)
			if req.id != det.ID || req.season != 2 || !req.refresh || req.anchor != "" || len(f.reads) > 0 {
				t.Fatalf("wrong refresh: %+v", req)
			}
			checkSaved()
			if _, ok := tt.Find(i18n.T("common.refreshing")); !ok {
				t.Fatal("missing refresh feedback")
			}
			partial := det
			partial.Overview = "Incomplete"
			partial.CatalogCached = false
			req.reply <- CatalogDetailPage{Detail: partial, NextCursor: "next"}
			close(nextCatalogCall(t, f.detailsRequested).reply)
			retry := i18n.T("common.retry")
			waitUntilWelcome(t, tt, func() bool { return tt.HasText(retry) }, "refresh retry")
			checkSaved()
			if !tt.HasText(i18n.T("welcome.detail.loadedAvailable")) {
				t.Fatal("missing saved detail feedback")
			}
			if err := tt.Click(retry); err != nil {
				t.Fatal(err)
			}
			req = nextCatalogCall(t, f.detailsRequested)
			if req.season != 2 || !req.refresh {
				t.Fatalf("wrong retry: %+v", req)
			}
			fresh := det
			fresh.CatalogCached = false
			fresh.Overview = "Updated overview"
			req.reply <- CatalogDetailPage{Detail: fresh}
			waitUntilWelcome(t, tt, func() bool { return tt.HasText(fresh.Overview) && !tt.HasText(retry) }, "fresh details")
			if season := nextCatalogCall(t, f.discoveries); season != 2 {
				t.Fatalf("discovery for wrong season %d", season)
			}
			clickMoreRefresh()
			req = nextCatalogCall(t, f.detailsRequested)
			req.reply <- CatalogDetailPage{Detail: fresh}
			waitUntilWelcome(t, tt, func() bool { return len(f.discoveries) == 1 }, "rediscover after refresh")
			assertReactiveClean(t, tt)
		})
	}
}

func TestCatalogDetailFailureOmitsSearchOtherSources(t *testing.T) {
	src := catalogFixtureSource("A", "shows")
	w, f, tt := catalogFixture(t, 390, []CatalogSource{src, catalogFixtureSource("B", "shows")}, nil)
	det := cachedCatalogSeries(src)
	det.CatalogCached = false
	det.Seasons = nil
	f.details[det.ID] = &det
	w.selectCatalogSource(src.ID)
	w.OpenDetail(det.ID)
	tt.Frame()
	close(nextCatalogCall(t, f.detailsRequested).reply)
	retry := i18n.T("common.retry")
	waitUntilWelcome(t, tt, func() bool { return tt.HasText(retry) }, "retry action")
	tt.Advance(500 * time.Millisecond)
	if !tt.HasText(det.Overview) {
		t.Fatal("lost metadata on fetch failure")
	}
	if tt.HasText(i18n.T("welcome.detail.searchSources")) {
		t.Fatal("unexpected search other sources button")
	}
	assertReactiveClean(t, tt)
}

func TestCatalogDetailPlayableWithProjectedLocalVersion(t *testing.T) {
	d := &catalogDetailSession{
		loaded: true,
		reason: "暂无可用在线线路",
		detail: &MediaDetail{
			MediaCard: MediaCard{ID: "catalog:src:1", Kind: MediaMovie, Title: "Film"},
		},
	}
	if d.playableForDetail(d.detail, nil) {
		t.Fatal("movie without online or local version should not be playable")
	}
	projected := *d.detail
	projected.PlayURL = "beeplayer-file:/local/film.mkv"
	projected.Versions = []MediaVersion{{ID: "f1", Label: "Local", PlayURL: projected.PlayURL}}
	if !d.playableForDetail(&projected, nil) {
		t.Fatal("projected local version should make detail playable even when online route is unavailable")
	}
}

func TestCatalogDetailMatchActionsOnPhone(t *testing.T) {
	for _, kind := range []MediaKind{MediaMovie, MediaSeries} {
		t.Run(string(kind), func(t *testing.T) {
			const width = 320
			src := catalogFixtureSource("A", "shows")
			w, f, tt := catalogFixture(t, width, []CatalogSource{src}, nil)
			w.deps.Downloads = &stubDownloads{}
			w.deps.Actions.OpenExternalURL = func(string) {}
			det := cachedCatalogSeries(src)
			det.Kind = kind
			det.SourceURL = "https://example.org/show"
			if kind == MediaMovie {
				det.PlayURL = "stream"
				det.ResumeEpisode = nil
				det.Seasons = nil
			}
			f.details[det.ID] = &det
			w.OpenDetail(det.ID)
			tt.Frame()
			tt.Advance(500 * time.Millisecond)
			click := func(label string) {
				t.Helper()
				r, ok := tt.Find(label)
				if !ok || r.X < 0 || r.X+r.W > width || r.Y < 0 || r.Y+r.H > 760 {
					t.Fatalf("unreachable %q: %+v; %v", label, r, tt.Texts())
				}
				if err := tt.Click(label); err != nil {
					t.Fatal(err)
				}
				tt.Frame()
			}
			more := i18n.T("welcome.detail.moreActions")
			click(more)
			if slices.Contains(tt.Texts(), i18n.T("welcome.detail.download")) || tt.HasText(i18n.T("welcome.detail.openSourceURL")) {
				t.Fatalf("unsupported catalog actions %v", tt.Texts())
			}
			click(i18n.T("welcome.detail.lockMatch"))
			waitUntilWelcome(t, tt, func() bool { return tt.HasText(i18n.T("welcome.detail.matchLocked")) }, "match locked")
			click(more)
			if !tt.HasText(i18n.T("welcome.detail.unlockMatch")) {
				t.Fatal("missing unlock action")
			}
			click(i18n.T("welcome.detail.rematch"))
			if !w.rematchOpen.Peek() || w.rematchMediaID.Peek() != det.ID || len(f.detailsRequested) > 0 {
				t.Fatal("rematch did not target cached catalog entry")
			}
			assertReactiveClean(t, tt)
		})
	}
}

func TestCatalogDetailCachedSnapshotHydratesSourcesOnMenuOpen(t *testing.T) {
	src := catalogFixtureSource("A", "shows")
	det := cachedCatalogSeries(src)
	// Disk snapshots intentionally strip ep.Sources, leaving ep.Versions empty
	// while CatalogCached is true and CatalogStale is false (< 12h).
	det.CatalogCached = true
	det.CatalogStale = false
	det.Seasons[1].Episodes[0].Versions = nil

	f := newCachedCatalogFixture(src)
	f.details[det.ID] = &MediaDetail{MediaCard: det.MediaCard, RemotePath: det.RemotePath}
	f.cached = CatalogDetailPage{Detail: det, DefaultSeason: det.CatalogDefaultSeason}

	var played []string
	w := New(WelcomeDeps{
		Library: f,
		Actions: WelcomeActions{PlayURL: func(raw string) { played = append(played, raw) }},
	})
	tt := ui.NewTester(w.View(), 390, 844)
	defer tt.Close()
	defer w.Close()
	tt.Frame()
	w.OpenDetail(det.ID)
	tt.Frame()

	_ = nextCatalogCall(t, f.reads)
	waitUntilWelcome(t, tt, func() bool { return tt.HasText("Arrival") }, "restored episode")
	tt.Advance(500 * time.Millisecond)

	// Opening a fresh cached detail must not eagerly query the plugin.
	if len(f.detailsRequested) != 0 {
		t.Fatalf("unexpected eager detail request on cache hit: %d", len(f.detailsRequested))
	}
	// Source selector must still be visible so the user can pick a route.
	verLabel := i18n.T("welcome.detail.version")
	if _, ok := tt.Find(verLabel); !ok {
		t.Fatalf("expected source selector %q on cached catalog detail; texts=%v", verLabel, tt.Texts())
	}

	// Opening the source selector lazily hydrates live routes from the plugin.
	if err := tt.Click(verLabel); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	req := nextCatalogCall(t, f.detailsRequested)
	if !req.refresh || !IsCatalogRevalidation(req.ctx) || req.season != 2 {
		t.Fatalf("unexpected lazy source hydration request: %+v", req)
	}

	hydrated := det
	hydrated.CatalogCached = false
	hydrated.Seasons = slices.Clone(det.Seasons)
	hydrated.Seasons[1].Episodes = slices.Clone(det.Seasons[1].Episodes)
	hydrated.Seasons[1].Episodes[0].Versions = []MediaVersion{
		{ID: "v-modu", Label: "魔都资源", SourceID: src.ID, SourceName: src.Name, PlayURL: "beeplayer-vfs:?source=A&path=s2/e3&route=modu"},
		{ID: "v-ffzy", Label: "非凡资源", SourceID: src.ID, SourceName: src.Name, PlayURL: "beeplayer-vfs:?source=A&path=s2/e3&route=ffzy"},
	}
	resumed := hydrated.Seasons[1].Episodes[0]
	hydrated.ResumeEpisode = &resumed
	req.reply <- CatalogDetailPage{Detail: hydrated, DefaultSeason: hydrated.CatalogDefaultSeason}

	waitUntilWelcome(t, tt, func() bool { return tt.HasText("非凡资源") && tt.HasText("魔都资源") }, "hydrated live sources in open popup")
	if err := tt.Click("非凡资源"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Frame()

	playLabel := detailPlayCTALabelForEpisode(&hydrated, &hydrated.Seasons[1].Episodes[0])
	if err := tt.Click(playLabel); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	wantPlay := model.PinPlaybackSource("beeplayer-vfs:?source=A&path=s2/e3&route=ffzy")
	if len(played) != 1 || played[0] != wantPlay {
		t.Fatalf("expected pinned playback %q, got %v", wantPlay, played)
	}
	assertReactiveClean(t, tt)
}

func TestDetailMenusStayOpenAcrossDataRefresh(t *testing.T) {
	src := catalogFixtureSource("A", "shows")
	det := cachedCatalogSeries(src)
	det.CatalogCached = true
	det.CatalogStale = false
	det.ScrapeState = DetailScraping
	det.Seasons[1].Episodes[0].Versions = []MediaVersion{
		{ID: "v-lzi", Label: "量子资源", SourceID: src.ID, SourceName: src.Name, PlayURL: "beeplayer-vfs:?source=A&path=s2/e3&route=lzi"},
		{ID: "v-modu", Label: "魔都资源", SourceID: src.ID, SourceName: src.Name, PlayURL: "beeplayer-vfs:?source=A&path=s2/e3&route=modu"},
	}
	resumed := det.Seasons[1].Episodes[0]
	det.ResumeEpisode = &resumed

	f := newCachedCatalogFixture(src)
	f.details[det.ID] = &det
	w, tt := openCachedCatalog(t, f, det.ID)

	// Open the source selector menu.
	verLabel := i18n.T("welcome.detail.version")
	if err := tt.Click(verLabel); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText("量子资源") || !tt.HasText("魔都资源") {
		t.Fatalf("expected source menu items visible, got %v", tt.Texts())
	}

	// Simulate background scrape/artwork updates that bump w.dataRev while the menu is open.
	if err := tt.Focus("魔都资源"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.Focused("魔都资源") {
		t.Fatal("could not focus the second source before refresh")
	}
	f.mu.Lock()
	det.ScrapeState = DetailScraped
	det.Overview = "Updated overview after background artwork sync"
	f.mu.Unlock()
	w.Refresh()
	tt.Frame()
	w.Refresh()
	tt.Frame()

	// The source menu must remain open and interactive.
	if !tt.Focused("魔都资源") {
		t.Fatal("background refresh recreated the menu and reset the focused source")
	}
	if !tt.HasText("量子资源") || !tt.HasText("魔都资源") {
		t.Fatalf("source menu closed unexpectedly after background Refresh; texts=%v", tt.Texts())
	}
	if err := tt.Click("魔都资源"); err != nil {
		t.Fatalf("failed to select option after background Refresh: %v", err)
	}
	tt.Frame()
	if got := w.episodeRoute.Peek(); got != src.ID+"\x00魔都资源" {
		t.Fatalf("expected selected route %q, got %q", src.ID+"\x00魔都资源", got)
	}

	// Open the more-actions menu and verify background Refresh keeps it open too.
	if err := tt.Click(i18n.T("welcome.detail.moreActions")); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	refreshLabel := i18n.T("common.refresh")
	if !tt.HasText(refreshLabel) {
		t.Fatalf("expected more-actions menu item %q visible, got %v", refreshLabel, tt.Texts())
	}
	w.Refresh()
	tt.Frame()
	if !tt.HasText(refreshLabel) {
		t.Fatalf("more-actions menu closed unexpectedly after background Refresh; texts=%v", tt.Texts())
	}
	assertReactiveClean(t, tt)
}
