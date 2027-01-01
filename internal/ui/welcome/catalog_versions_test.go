package welcome

import (
	"context"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/vfs"
)

type probeCatalogLibrary struct {
	*fixtureCatalog
	probeCtx context.Context
	probed   []MediaVersion
}

func (f *probeCatalogLibrary) ProbeVersionSizes(ctx context.Context, versions []MediaVersion, report func(string, vfs.StreamSize)) {
	f.probeCtx = ctx
	f.probed = append(f.probed, versions...)
	for _, v := range versions {
		switch v.Label {
		case "Route A":
			report(v.ID, vfs.StreamSize{Resolution: "1080p", Bytes: 2 << 30, Estimated: true})
		case "Route B":
			report(v.ID, vfs.StreamSize{Resolution: "720p"})
		default:
			report(v.ID, vfs.StreamSize{Resolution: "720p–1080p", Bytes: 1 << 30, UpperBytes: 2 << 30, Estimated: true})
		}
	}
}

func (f *probeCatalogLibrary) ProbeVersionDetails(ctx context.Context, versions []MediaVersion, report func(string, vfs.StreamSize, vfs.StreamNetworkSample)) {
	f.ProbeVersionSizes(ctx, versions, func(id string, size vfs.StreamSize) {
		var network vfs.StreamNetworkSample
		if id == "v1" {
			network = vfs.StreamNetworkSample{TTFBMillis: 180, BytesPerSecond: 3 << 20}
		}
		report(id, size, network)
	})
}

func (f *probeCatalogLibrary) PreviewSmartSource(_ context.Context, _ MediaVersion, report func(string)) {
	report("Route A")
}

func TestCatalogVersionInfoOnOpen(t *testing.T) {
	for _, kind := range []MediaKind{MediaMovie, MediaSeries} {
		t.Run(string(kind), func(t *testing.T) {
			det := MediaDetail{MediaCard: MediaCard{ID: "catalog:show", Title: "Test", SourceID: "A", Kind: kind}, SourceKind: SourcePlugin, RemotePath: "episode/2"}
			det.PlayURL = "auto"
			versions := []MediaVersion{
				{ID: "local", Label: "Local", SourceKind: SourceLocal, SourceID: "local", PlayURL: "beeplayer-file:local", Resolution: "2160p", Size: 4 << 30},
				{ID: "v1", Label: "Route A", SourceKind: SourcePlugin, SourceID: "A", Path: det.RemotePath, PlayURL: "first"},
				{ID: "v2", Label: "Route B", SourceKind: SourcePlugin, SourceID: "A", Path: det.RemotePath, PlayURL: "second"},
			}
			if kind == MediaMovie {
				det.Versions = versions
			} else {
				det.Seasons = []Season{{Number: 1, Episodes: []Episode{
					{ID: "p1", SeasonNum: 1, EpisodeNum: 1, RemotePath: "episode/1", PlayURL: "other", Versions: []MediaVersion{{ID: "wrong", Label: "Route A", SourceKind: SourcePlugin, PlayURL: "wrong"}}},
					{ID: "p2", SeasonNum: 1, EpisodeNum: 2, RemotePath: det.RemotePath, PlayURL: det.PlayURL, SourceID: "A", SourceKind: SourcePlugin, Versions: versions},
				}}}
			}
			f := &probeCatalogLibrary{fixtureCatalog: &fixtureCatalog{
				stubLibrary: &stubLibrary{details: map[string]*MediaDetail{
					det.ID: {MediaCard: det.MediaCard, SourceKind: det.SourceKind, RemotePath: det.RemotePath},
				}},
				sources:          []CatalogSource{catalogFixtureSource("A", "anim")},
				detailsRequested: make(chan catalogDetailCall, 2),
			}}
			w := New(WelcomeDeps{Library: f})
			t.Cleanup(w.Close)
			w.OpenDetail(det.ID)
			tt := ui.NewTester(w.View(), 1100, 780)
			t.Cleanup(tt.Close)
			tt.Frame()
			nextCatalogCall(t, f.detailsRequested).reply <- CatalogDetailPage{Detail: det}
			if kind == MediaSeries {
				nextCatalogCall(t, f.detailsRequested).reply <- CatalogDetailPage{Detail: det}
			}
			waitUntilWelcome(t, tt, func() bool { _, ok := tt.Find("Version"); return ok }, "version selector")
			version := findUnclipped(t, tt, "Version")
			play := findButtonUnclipped(t, tt, detailPlayCTALabelForSeason(&det, detailSeasonByNumber(&det, 1)))
			favorite := findButtonUnclipped(t, tt, i18n.T("welcome.detail.favorite"))
			if version.H != play.H || version.H != favorite.H {
				t.Fatalf("action heights differ: version=%g, play=%g, favorite=%g", version.H, play.H, favorite.H)
			}
			// Given a detail at rest, the current episode is already being measured.
			waitUntilWelcome(t, tt, func() bool { return len(f.probed) == 3 }, "background comparison before opening the menu")
			// When opening twice, both views must use the original measurements.
			for range 2 {
				if err := tt.Click("Version"); err != nil {
					t.Fatal(err)
				}
				waitUntilWelcome(t, tt, func() bool {
					return tt.HasExactText("Smart") && tt.HasExactText("2160p · 4.0 GiB") && tt.HasText("1080p · ≈2.0 GiB") && tt.HasExactText("720p") &&
						tt.HasExactText("180 ms") && tt.HasExactText("3.0 MiB/s") &&
						tt.HasExactText("Recommended · Route A") && tt.HasExactText(i18n.T("playbackSource.recommended")) &&
						tt.HasExactText("Test unavailable")
				}, "quality, size and network measurements per route")
				quality := findUnclipped(t, tt, "1080p · ≈2.0 GiB")
				latency := findUnclipped(t, tt, "180 ms")
				speed := findUnclipped(t, tt, "3.0 MiB/s")
				if quality.X+quality.W > latency.X || latency.X+latency.W > speed.X || latency.Y != speed.Y {
					t.Fatalf("metrics and metadata are not in separate aligned columns: %v %v %v", quality, latency, speed)
				}
				if len(f.probed) != 3 || f.probed[0].PlayURL != "auto" || f.probed[1].ID != "v1" || f.probed[2].ID != "v2" {
					t.Fatalf("unrelated probe or duplicate: %+v", f.probed)
				}
				if err := tt.Click("Route A"); err != nil {
					t.Fatal(err)
				}
				tt.Frame()
				tt.Frame()
			}
			var played string
			w.OnOpenURL = func(raw string) { played = raw }
			w.playDetailMediaForSeason(&det, detailSeasonByNumber(&det, 1))
			if played != "first" {
				t.Fatalf("probe changed route selection: %s", played)
			}
			updated := det
			updated.CatalogRevision++
			newChoices, _ := catalogVersionChoices(&updated, detailSeasonByNumber(&updated, 1))
			if newChoices[0].ID == f.probed[0].ID {
				t.Fatal("automatic route reused a measurement across source revisions")
			}
			w.PopDetail()
			tt.Frame()
			waitUntilWelcome(t, tt, func() bool { return f.probeCtx.Err() != nil }, "cancel pending probes on close")
			assertReactiveClean(t, tt)
		})
	}
}

func TestCatalogVersionSelectMatchesHeroActionButtons(t *testing.T) {
	for _, tc := range []struct {
		name  string
		theme config.Theme
	}{
		{name: "light", theme: config.ThemeLight},
		{name: "dark", theme: config.ThemeDark},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg, err := config.OpenStore("")
			if err != nil {
				t.Fatal(err)
			}
			_ = cfg.Set(config.KeyThemeMaterial, tc.theme)
			det := MediaDetail{
				MediaCard:  MediaCard{ID: "catalog:series", Title: "Stranger Things", SourceID: "A", Kind: MediaSeries},
				Overview:   "Hawkins is placed under military quarantine while the search for Eleven intensifies.",
				SourceKind: SourcePlugin,
				RemotePath: "s5/e1",
				Seasons: []Season{{
					Number: 5,
					Episodes: []Episode{{
						ID:         "s5e1",
						SeasonNum:  5,
						EpisodeNum: 1,
						RemotePath: "s5/e1",
						PlayURL:    "auto",
						Versions: []MediaVersion{
							{ID: "v1", Label: "Route A", SourceKind: SourcePlugin, SourceID: "A", Path: "s5/e1", PlayURL: "first"},
							{ID: "v2", Label: "Route B", SourceKind: SourcePlugin, SourceID: "A", Path: "s5/e1", PlayURL: "second"},
						},
					}},
				}},
			}
			det.PlayURL = "auto"
			f := &probeCatalogLibrary{fixtureCatalog: &fixtureCatalog{
				stubLibrary:      &stubLibrary{details: map[string]*MediaDetail{det.ID: &det}},
				sources:          []CatalogSource{catalogFixtureSource("A", "drama")},
				detailsRequested: make(chan catalogDetailCall, 2),
			}}
			w := New(WelcomeDeps{Config: cfg, Library: f})
			t.Cleanup(w.Close)
			w.OpenDetail(det.ID)
			tt := ui.NewTester(w.View(), 1100, 780)
			t.Cleanup(tt.Close)
			tt.SetDark(tc.theme == config.ThemeDark)
			tt.Frame()
			nextCatalogCall(t, f.detailsRequested).reply <- CatalogDetailPage{Detail: det}
			nextCatalogCall(t, f.detailsRequested).reply <- CatalogDetailPage{Detail: det}
			waitUntilWelcome(t, tt, func() bool { _, ok := tt.Find("Version"); return ok }, "version selector")
			tt.Frame()

			play := findButtonUnclipped(t, tt, detailPlayCTALabelForSeason(&det, detailSeasonByNumber(&det, 5)))
			version := findUnclipped(t, tt, "Version")
			favorite := findButtonUnclipped(t, tt, i18n.T("welcome.detail.favorite"))

			if version.H != play.H || version.H != favorite.H {
				t.Fatalf("resting action heights differ: version=%g, play=%g, favorite=%g", version.H, play.H, favorite.H)
			}
			if version.W >= 120 {
				t.Fatalf("expected compact content-hugging select width for short label Smart, got %.1f", version.W)
			}

			glassImage := tt.Image()
			w.SetReducedGlass(true)
			tt.Advance(250 * time.Millisecond)
			fallbackImage := tt.Image()
			for _, button := range []ui.Rect{play, version, favorite} {
				x, y := int(button.Center().X), int(button.Y+8)
				if glassImage.RGBAAt(x, y) == fallbackImage.RGBAAt(x, y) {
					t.Fatalf("expected Liquid Glass to paint a different surface from the fallback at %+v", button)
				}
			}
			if tc.theme == config.ThemeLight {
				luma := func(button ui.Rect) float64 {
					c := glassImage.RGBAAt(int(button.Center().X), int(button.Y+8))
					return 0.299*float64(c.R) + 0.587*float64(c.G) + 0.114*float64(c.B)
				}
				selectLuma, favoriteLuma := luma(version), luma(favorite)
				if min(selectLuma, favoriteLuma) < 165 || max(selectLuma, favoriteLuma)-min(selectLuma, favoriteLuma) > 12 {
					t.Fatalf("expected matching light glass surfaces for dark labels: select=%.1f favorite=%.1f", selectLuma, favoriteLuma)
				}
			}
			w.SetReducedGlass(false)
			tt.Advance(250 * time.Millisecond)

			// Click open and select Smart so the trigger retains focus, verifying height stays locked.
			if err := tt.Click("Version"); err != nil {
				t.Fatal(err)
			}
			tt.Frame()
			tt.Frame()
			if err := tt.Click("Smart"); err != nil {
				t.Fatal(err)
			}
			tt.Frame()
			tt.Frame()

			versionAfter := findUnclipped(t, tt, "Version")
			if versionAfter.H != play.H || versionAfter.Y != play.Y {
				t.Fatalf("focused select drifted after click: version=(y=%g,h=%g) play=(y=%g,h=%g)", versionAfter.Y, versionAfter.H, play.Y, play.H)
			}
			assertReactiveClean(t, tt)
		})
	}
}

type incrementalProbeLibrary struct {
	*stubLibrary
	reports map[string]func(string, vfs.StreamSize, vfs.StreamNetworkSample)
	counts  map[string]int
}

func (f *incrementalProbeLibrary) ProbeVersionDetails(_ context.Context, versions []MediaVersion, report func(string, vfs.StreamSize, vfs.StreamNetworkSample)) {
	for _, v := range versions {
		if v.Automatic {
			report(v.ID, vfs.StreamSize{}, vfs.StreamNetworkSample{})
			continue
		}
		f.reports[v.ID] = report
		f.counts[v.ID]++
	}
}

func TestDetailSourceMenuDuringProbes(t *testing.T) {
	det := MediaDetail{
		MediaCard:  MediaCard{ID: "indexed-show", Title: "Show", SourceID: "A", Kind: MediaSeries},
		SourceKind: SourcePlugin, RemotePath: "ep/1",
	}
	det.PlayURL = "auto"
	site := func(label string) MediaVersion {
		return MediaVersion{ID: label, Label: label, SourceID: "A", SourceKind: SourcePlugin, Path: det.RemotePath, PlayURL: label}
	}
	ep := Episode{ID: "ep1", SeasonNum: 1, EpisodeNum: 1, SourceID: "A", SourceKind: SourcePlugin, RemotePath: det.RemotePath, PlayURL: "auto",
		Versions: []MediaVersion{site("红牛资源"), site("光速资源"), site("懂片帝")}}
	det.Seasons = []Season{{Number: 1, Episodes: []Episode{ep}}}
	f := &incrementalProbeLibrary{
		stubLibrary: &stubLibrary{details: map[string]*MediaDetail{det.ID: &det}},
		reports:     make(map[string]func(string, vfs.StreamSize, vfs.StreamNetworkSample)), counts: make(map[string]int),
	}
	w := New(WelcomeDeps{Library: f})
	defer w.Close()
	w.OpenDetail(det.ID)
	tt := ui.NewTester(w.View(), 1100, 780)
	defer tt.Close()
	tt.Frame()
	waitUntilWelcome(t, tt, func() bool { return len(f.reports) == 3 }, "background measurements")
	open := func() {
		t.Helper()
		if err := tt.Click(i18n.T("welcome.detail.version")); err != nil {
			t.Fatal(err)
		}
		tt.Advance(200 * time.Millisecond)
		tt.Frame()
	}
	open()
	if err := tt.Focus("光速资源"); err != nil {
		t.Fatal(err)
	}
	// Each result can change the sort order, and artwork or plugin refreshes
	// can land in the same frame. Reopening a fresh menu would reset focus.
	for i, name := range []string{"红牛资源", "光速资源", "懂片帝"} {
		f.reports[name](name, vfs.StreamSize{Resolution: "1080p"}, vfs.StreamNetworkSample{TTFBMillis: 818, BytesPerSecond: int64(i+1) << 20})
		if i == 1 {
			f.mu.Lock()
			ep.Versions = append(ep.Versions, site("量子资源"))
			det.Seasons = []Season{{Number: 1, Episodes: []Episode{ep}}}
			f.mu.Unlock()
			w.Refresh()
		}
		if i == 2 {
			w.bumpPluginRev()
		}
		for range 4 {
			tt.Advance(40 * time.Millisecond)
			tt.Frame()
			if !tt.Focused("光速资源") || !tt.HasText("818 ms") {
				t.Fatalf("menu lost focus or measurements after %s: %v", name, tt.Texts())
			}
		}
	}
	if !tt.HasExactText("量子资源") || f.reports["量子资源"] == nil {
		t.Fatal("new site was not added and measured in the open menu")
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	f.reports["量子资源"]("量子资源", vfs.StreamSize{Resolution: "1080p"}, vfs.StreamNetworkSample{TTFBMillis: 123, BytesPerSecond: 8 << 20})
	w.Refresh()
	tt.Advance(400 * time.Millisecond)
	tt.Frame()
	if tt.HasText("量子资源") || tt.HasText("123 ms") {
		t.Fatal("a late measurement reopened the dismissed menu")
	}
	open()
	want := i18n.Tf("playbackSource.recommendation", map[string]any{"source": "量子资源"})
	waitUntilWelcome(t, tt, func() bool { return tt.HasExactText(want) && tt.HasText("123 ms") }, "final result on reopen")
	for id, count := range f.counts {
		if count != 1 {
			t.Fatalf("measured %s %d times", id, count)
		}
	}
	assertReactiveClean(t, tt)
}

type stagedProbeLibrary struct {
	*fixtureCatalog
	releaseFast chan struct{}
}

func (f *stagedProbeLibrary) ProbeVersionDetails(ctx context.Context, versions []MediaVersion, report func(string, vfs.StreamSize, vfs.StreamNetworkSample)) {
	for _, v := range versions {
		switch v.ID {
		case "v-slow":
			report(v.ID, vfs.StreamSize{Bytes: 326 << 20, Estimated: true}, vfs.StreamNetworkSample{TTFBMillis: 273, BytesPerSecond: 762 << 10})
		case "v-fast":
			go func(id string) {
				select {
				case <-f.releaseFast:
					report(id, vfs.StreamSize{Resolution: "720p", Bytes: 430 << 20}, vfs.StreamNetworkSample{TTFBMillis: 170, BytesPerSecond: 11 << 20})
				case <-ctx.Done():
				}
			}(v.ID)
		default:
			report(v.ID, vfs.StreamSize{}, vfs.StreamNetworkSample{})
		}
	}
}

func (f *stagedProbeLibrary) PreviewSmartSource(_ context.Context, _ MediaVersion, report func(string)) {
	// Simulate backend returning an early slow winner before the fast route completes.
	report("红牛资源")
}

func TestCatalogSmartRecommendationWaitsForAllProbesAndMatchesTopRanked(t *testing.T) {
	det := MediaDetail{
		MediaCard:  MediaCard{ID: "catalog:stranger", Title: "Stranger", SourceID: "A", Kind: MediaMovie},
		SourceKind: SourcePlugin,
		RemotePath: "ep/1",
		Versions: []MediaVersion{
			{ID: "v-slow", Label: "红牛资源", SourceKind: SourcePlugin, SourceID: "A", Path: "ep/1", PlayURL: "slow"},
			{ID: "v-fast", Label: "懂片帝", SourceKind: SourcePlugin, SourceID: "A", Path: "ep/1", PlayURL: "fast"},
		},
	}
	det.PlayURL = "auto"

	f := &stagedProbeLibrary{
		fixtureCatalog: &fixtureCatalog{
			stubLibrary: &stubLibrary{details: map[string]*MediaDetail{
				det.ID: {MediaCard: det.MediaCard, SourceKind: det.SourceKind, RemotePath: det.RemotePath},
			}},
			sources:          []CatalogSource{catalogFixtureSource("A", "shows")},
			detailsRequested: make(chan catalogDetailCall, 2),
		},
		releaseFast: make(chan struct{}),
	}
	w := New(WelcomeDeps{Library: f})
	defer w.Close()
	w.OpenDetail(det.ID)
	tt := ui.NewTester(w.View(), 1100, 780)
	defer tt.Close()
	tt.Frame()
	nextCatalogCall(t, f.detailsRequested).reply <- CatalogDetailPage{Detail: det}
	waitUntilWelcome(t, tt, func() bool { _, ok := tt.Find(i18n.T("welcome.detail.version")); return ok }, "version selector")

	if err := tt.Click(i18n.T("welcome.detail.version")); err != nil {
		t.Fatal(err)
	}
	waitUntilWelcome(t, tt, func() bool { return tt.HasText("762.0 KiB/s") }, "slow source probed")

	// While 懂片帝 is still probing, SmartRow must NOT prematurely recommend 红牛资源.
	if tt.HasText("红牛资源") && tt.HasExactText(i18n.T("playbackSource.recommended")) {
		t.Fatalf("prematurely marked slow source as recommended while fast source was still probing: %v", tt.Texts())
	}

	// Once 懂片帝 finishes probing, Smart recommendation must select 懂片帝 (720p, 11 MiB/s).
	close(f.releaseFast)
	wantRec := i18n.Tf("playbackSource.recommendation", map[string]any{"source": "懂片帝"})
	waitUntilWelcome(t, tt, func() bool {
		return tt.HasExactText(wantRec) && tt.HasExactText(i18n.T("playbackSource.recommended"))
	}, "smart recommendation updates to fastest HD source")
	assertReactiveClean(t, tt)
}

type sizeComparisonCatalog struct{ *fixtureCatalog }

func (f *sizeComparisonCatalog) ProbeVersionDetails(_ context.Context, versions []MediaVersion, report func(string, vfs.StreamSize, vfs.StreamNetworkSample)) {
	for _, v := range versions {
		switch v.ID {
		case "u":
			report(v.ID, vfs.StreamSize{Resolution: "1080p", Bytes: 296429945, Estimated: true, DurationSeconds: 3008.696},
				vfs.StreamNetworkSample{TTFBMillis: 353, BytesPerSecond: 697886, RequiredBytesPerSecond: 193995})
		case "f":
			report(v.ID, vfs.StreamSize{Resolution: "1080p", Bytes: 469237760, Estimated: true, DurationSeconds: 3009.547},
				vfs.StreamNetworkSample{TTFBMillis: 567, BytesPerSecond: 609572, RequiredBytesPerSecond: 259984})
		default:
			report(v.ID, vfs.StreamSize{}, vfs.StreamNetworkSample{})
		}
	}
}

func TestCatalogSmartSizeComparison(t *testing.T) {
	det := MediaDetail{
		MediaCard:  MediaCard{ID: "catalog:size", Title: "Test", SourceID: "A", Kind: MediaMovie},
		SourceKind: SourcePlugin, RemotePath: "ep/2",
		Versions: []MediaVersion{
			{ID: "u", Label: "U酷资源", SourceKind: SourcePlugin, SourceID: "A", Path: "ep/2", PlayURL: "u"},
			{ID: "f", Label: "非凡资源", SourceKind: SourcePlugin, SourceID: "A", Path: "ep/2", PlayURL: "f"},
		},
	}
	det.PlayURL = "auto"
	f := &sizeComparisonCatalog{&fixtureCatalog{
		stubLibrary: &stubLibrary{details: map[string]*MediaDetail{
			det.ID: {MediaCard: det.MediaCard, SourceKind: det.SourceKind, RemotePath: det.RemotePath},
		}},
		sources:          []CatalogSource{catalogFixtureSource("A", "shows")},
		detailsRequested: make(chan catalogDetailCall, 2),
	}}
	w := New(WelcomeDeps{Library: f})
	defer w.Close()
	w.OpenDetail(det.ID)
	tt := ui.NewTester(w.View(), 1100, 780)
	defer tt.Close()
	tt.Frame()
	nextCatalogCall(t, f.detailsRequested).reply <- CatalogDetailPage{Detail: det}
	waitUntilWelcome(t, tt, func() bool { _, ok := tt.Find(i18n.T("welcome.detail.version")); return ok }, "version selector")
	if err := tt.Click(i18n.T("welcome.detail.version")); err != nil {
		t.Fatal(err)
	}
	want := i18n.Tf("playbackSource.recommendation", map[string]any{"source": "非凡资源"})
	waitUntilWelcome(t, tt, func() bool {
		return tt.HasExactText(want) && tt.HasExactText("1080p · ≈447.5 MiB") && tt.HasExactText("1080p · ≈282.7 MiB")
	}, "higher bitrate 1080p recommendation")
	assertReactiveClean(t, tt)
}

type cachedProbeCatalog struct {
	*cachedCatalogFixture
	probed []MediaVersion
}

func (f *cachedProbeCatalog) ProbeVersionDetails(_ context.Context, versions []MediaVersion, report func(string, vfs.StreamSize, vfs.StreamNetworkSample)) {
	f.probed = append(f.probed, versions...)
	for _, v := range versions {
		report(v.ID, vfs.StreamSize{Resolution: "720p"}, vfs.StreamNetworkSample{TTFBMillis: 83, BytesPerSecond: 2 << 20})
	}
}

func TestCatalogSmartComparisonRestoredDetail(t *testing.T) {
	t.Run("user waits on a cached detail before opening the selector", func(t *testing.T) {
		// Given a restored resume episode without sites. Another episode
		// already has a site from the same plugin.
		src := catalogFixtureSource("A", "shows")
		det := cachedCatalogSeries(src)
		det.Seasons[1].Episodes = append(det.Seasons[1].Episodes, Episode{
			ID: "later", SeasonNum: 2, EpisodeNum: 4, RemotePath: "s2/e4",
			Versions: []MediaVersion{{ID: "later-A", SourceID: src.ID, SourceKind: SourcePlugin,
				Path: "s2/e4", Label: "Route A", PlayURL: "beeplayer-vfs:?catalog=catalog:orchard&source=A&path=s2/e4&route=A"}},
		})
		f := &cachedProbeCatalog{cachedCatalogFixture: newCachedCatalogFixture(src)}
		f.details[det.ID] = &MediaDetail{MediaCard: det.MediaCard, RemotePath: det.RemotePath}
		f.cached = CatalogDetailPage{Detail: det, DefaultSeason: det.CatalogDefaultSeason}
		w := New(WelcomeDeps{Library: f})
		defer w.Close()
		tt := ui.NewTester(w.View(), 1100, 780)
		defer tt.Close()
		tt.Frame()
		w.OpenDetail(det.ID)
		tt.Frame()
		_ = nextCatalogCall(t, f.reads)
		// When the detail becomes visible, the live list must load without a click.
		waitUntilWelcome(t, tt, func() bool { return len(f.detailsRequested) > 0 }, "background site list for restored episode")
		req := nextCatalogCall(t, f.detailsRequested)
		if !req.refresh || req.season != 2 {
			t.Fatalf("unexpected background request: %+v", req)
		}
		live := cachedCatalogSeries(src)
		live.CatalogCached = false
		ep := &live.Seasons[1].Episodes[0]
		ep.SourceID, ep.SourceKind = src.ID, SourcePlugin
		ep.Versions = []MediaVersion{
			{ID: "A1", SourceID: src.ID, SourceKind: SourcePlugin, Path: ep.RemotePath, Label: "Route A", PlayURL: "route-a"},
			{ID: "B1", SourceID: src.ID, SourceKind: SourcePlugin, Path: ep.RemotePath, Label: "Route B", PlayURL: "route-b"},
		}
		live.ResumeEpisode = ep
		req.reply <- CatalogDetailPage{Detail: live, DefaultSeason: live.CatalogDefaultSeason}
		waitUntilWelcome(t, tt, func() bool { return len(f.probed) >= 3 }, "measured resume episode before opening")
		// Then opening the selector only reveals the completed comparison.
		if err := tt.Click(i18n.T("welcome.detail.version")); err != nil {
			t.Fatal(err)
		}
		waitUntilWelcome(t, tt, func() bool { return tt.HasExactText("83 ms") && tt.HasExactText("2.0 MiB/s") }, "cached source metrics")
		if len(f.probed) != 3 || len(f.detailsRequested) != 0 || f.probed[0].Path != ep.RemotePath {
			t.Fatalf("duplicated or wrong episode: %+v", f.probed)
		}
		assertReactiveClean(t, tt)
	})
}

func TestCatalogSourceLoadRequiresTargetSite(t *testing.T) {
	// Given a cached film with a default edition and a sibling card
	// supplied by the same plugin.
	det := MediaDetail{
		MediaCard:     MediaCard{ID: "catalog:film", SourceID: "A", Kind: MediaMovie},
		CatalogCached: true, RemotePath: "movie",
		Versions: []MediaVersion{
			{SourceID: "A", Label: "影汇", PlayURL: "beeplayer-vfs:?catalog=catalog:film&source=A&path=movie"},
			{SourceID: "A", Label: "Other", PlayURL: "beeplayer-vfs:?catalog=catalog:other&source=A&path=movie&route=B"},
			{SourceID: "A", Label: "Other cut", PlayURL: "beeplayer-vfs:?catalog=catalog:film&source=A&path=other&route=C"},
		},
	}
	if !catalogDetailNeedsSourceLoad(&det, nil) {
		t.Fatal("a provider name or another edition suppressed site discovery")
	}
	// When the actual site arrives, a repeat visit can use it as-is.
	det.Versions = append(det.Versions, MediaVersion{SourceID: "A", Label: "光速资源",
		PlayURL: "beeplayer-vfs:?catalog=catalog:film&source=A&path=movie&route=guangsu"})
	if catalogDetailNeedsSourceLoad(&det, nil) {
		t.Fatal("a known site triggered a second lookup")
	}
}

func TestCatalogSmartComparisonDuringDiscovery(t *testing.T) {
	t.Run("user stays on a detail while six editions arrive", func(t *testing.T) {
		// Given a target with two measured sites and a third still pending.
		f := &probeCatalogLibrary{}
		w := New(WelcomeDeps{Library: f})
		defer w.Close()
		var sizes *versionSizes
		tt := ui.NewTester(func() { w.poster.bind(); sizes = newVersionSizes(t.Context()) }, 420, 360)
		defer tt.Close()
		tt.Frame()
		auto := MediaVersion{ID: "auto", Automatic: true, SourceKind: SourcePlugin, SourceID: "primary", Path: "ep1", PlayURL: "auto"}
		versions := []MediaVersion{auto}
		for _, id := range []string{"v1", "v2", "v3"} {
			v := auto
			v.ID, v.PlayURL, v.Automatic = id, id, false
			versions = append(versions, v)
		}
		// When each new discovery rerenders the selector before callbacks run.
		for _, id := range []string{"episode-b", "episode-c", "episode-d", "episode-e", "episode-f", "episode-g"} {
			sizes.loadVersions(w, versions, auto.ID)
			v := auto
			v.ID, v.PlayURL, v.Path, v.Automatic = id, id, id, false
			versions = append(versions, v)
		}
		sizes.loadVersions(w, versions, auto.ID)
		waitUntilWelcome(t, tt, func() bool { info := sizes.networkInfo("episode-g").Peek(); return info != nil && !info.pending }, "discovered editions")
		sizes.loadVersions(w, versions, auto.ID)
		tt.Frame()
		tt.Frame()
		// Then each entry went through resolution once and extras stay manual.
		counts := map[string]int{}
		for _, v := range f.probed {
			counts[v.ID]++
		}
		for _, v := range versions {
			if counts[v.ID] != 1 {
				t.Fatalf("repeated discovery probes: %v", counts)
			}
		}
		if !sizes.networkInfo("episode-g").Peek().sample.ManualOnly || sizes.networkInfo("v1").Peek().sample.BytesPerSecond == 0 {
			t.Fatal("discovery replaced the primary result or promoted a different edition")
		}
		assertReactiveClean(t, tt)
	})
}
