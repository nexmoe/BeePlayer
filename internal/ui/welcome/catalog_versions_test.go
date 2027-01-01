package welcome

import (
	"context"
	"testing"

	"github.com/egoist/mygo/ui"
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
				stubLibrary:      &stubLibrary{details: map[string]*MediaDetail{det.ID: &det}},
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
			waitUntilWelcome(t, tt, func() bool { _, ok := tt.Find("Version"); return ok }, "version selector")
			version := findUnclipped(t, tt, "Version")
			play := findButtonUnclipped(t, tt, detailPlayCTALabelForSeason(&det, detailSeasonByNumber(&det, 1)))
			favorite := findButtonUnclipped(t, tt, i18n.T("welcome.detail.favorite"))
			if version.H != play.H || version.H != favorite.H {
				t.Fatalf("action heights differ: version=%g, play=%g, favorite=%g", version.H, play.H, favorite.H)
			}
			if len(f.probed) != 0 {
				t.Fatal("probed before menu open")
			}
			for range 2 {
				if err := tt.Click("Version"); err != nil {
					t.Fatal(err)
				}
				waitUntilWelcome(t, tt, func() bool {
					return tt.HasExactText("Smart") && tt.HasText("1080p · ≈2.0 GiB") && tt.HasExactText("720p") &&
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
