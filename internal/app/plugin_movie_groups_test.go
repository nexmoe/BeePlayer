package app

import (
	"context"
	"net/url"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/library"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/ui/welcome"
	"github.com/nexmoe/BeePlayer/internal/vfs"
)

func testMovieSelector(t *testing.T, a *Application, det *welcome.MediaDetail) {
	t.Helper()
	w := a.newWelcomeWindow("test")
	tt := ui.NewTester(w.View(), 1360, 920)
	defer tt.Close()
	w.SelectNav(welcome.NavAllMedia)
	tt.Frame()
	w.OpenDetail(det.ID)
	tt.Frame()
	tt.Frame()
	var picked string
	w.OnOpenURL = func(raw string) { picked = raw }
	for _, v := range det.Versions {
		checkPluginE2E(t, tt.Click(i18n.T("welcome.detail.version")))
		tt.Frame()
		checkPluginE2E(t, tt.Click(v.Label))
		tt.Frame()
		picked = ""
		checkPluginE2E(t, tt.Click(i18n.T("welcome.detail.play")))
		want := v.PlayURL
		if !v.Automatic {
			want = model.PinPlaybackSource(want)
		}
		if picked != want {
			t.Fatalf("selection ignored for %s", v.Label)
		}
		tt.Frame()
	}
}

func TestPluginMovieGroups(t *testing.T) {
	// The same title can return different routes between refreshes.
	idx := welcomeLibraryIndex{
		itemByID: map[string]*library.MediaItem{}, files: map[string][]library.MediaFile{},
		progress: map[string]library.WatchProgress{"old": {PositionSec: 12}},
	}
	providers := map[string]bool{"demo/catalog": true}
	add := func(id, source string, year int, sites ...string) {
		class := &vfs.PluginClassification{Provider: "demo/catalog", Filters: []vfs.PluginLibraryFilter{{Values: sites}}}
		item := library.MediaItem{ID: id, Kind: "movie", Title: "City", Year: year, MetadataJSON: library.EncodeMediaMetadata(library.MediaMetadata{PluginLibrary: class})}
		idx.items = append(idx.items, item)
		idx.itemByID[id] = &item
		idx.files[id] = []library.MediaFile{{SourceID: source, ID: id, ItemID: id}}
	}
	add("old", "first", 2026, "A")
	add("new", "first", 2026, "A", "B")
	add("remake", "first", 1999, "C")
	add("other", "second", 2026, "B")
	idx.movies = idx.buildMovieGroups()
	if idx.movieGroup("old") != nil {
		t.Fatal("an unrelated provider was grouped")
	}
	idx.providers = libraryProviders{"demo/catalog": {GroupMoviesByTitleYear: true}}
	if g := idx.movieGroup("new"); g == nil || g.item.ID != "old" || len(g.members) != 2 {
		t.Fatal("lost in-progress version")
	}
	idx.items[1].ExternalIDsJSON = `{"test":"42"}`
	idx.movies = idx.buildMovieGroups()
	if g := idx.movieGroup("old"); g == nil || g.item.ID != "new" || g.files[0].ID != "old" {
		t.Fatal("switching versions lost matched metadata or playback progress")
	}
	var hits []library.SearchResult
	for _, item := range idx.items {
		hits = append(hits, library.SearchResult{Item: item})
	}
	got := idx.groupMovieHits(hits, providers)
	if len(got) != 3 || got[0].Item.ID != "new" || len(idx.files) != 4 || len(idx.items) != 4 {
		t.Fatal("unexpected group or modified index")
	}
}

type catalogMovieScraper struct{}

func (catalogMovieScraper) ID() string      { return "catalog-fixture" }
func (catalogMovieScraper) Name() string    { return "Catalog fixture" }
func (catalogMovieScraper) Kinds() []string { return []string{"movie"} }
func (catalogMovieScraper) Search(_ context.Context, q library.ScrapeQuery) ([]library.ScrapeCandidate, error) {
	if q.Title != "City" || q.Year != 2026 {
		return nil, nil
	}
	return []library.ScrapeCandidate{{Title: "大城", Year: q.Year, ExternalID: "42"}}, nil
}
func (catalogMovieScraper) GetDetail(_ context.Context, req library.DetailRequest) (library.ScrapeDetail, error) {
	return library.ScrapeDetail{ScrapeCandidate: library.ScrapeCandidate{Title: "大城", OriginalTitle: "City", Year: 2026, ExternalID: req.ExternalID, Overview: "A detailed story."}, RuntimeSec: 6100, Cast: []string{"Actress"}, Rating: 8.5}, nil
}
func (catalogMovieScraper) GetSeason(context.Context, library.SeasonRequest) ([]library.ScrapeEpisode, error) {
	return nil, nil
}

func TestCatalogMovieVersionsAndEnrichment(t *testing.T) {
	const id = "org.example.editions"
	const script = `beeplayer.vfs.registerProvider({
		id:"films", name:"Films",multiInstance:true,scan:false,scrape:false,
		library:{groupMoviesByTitleYear:true,playbackSourceFilter:"site",scrapeOnOpen:true,
			categories:[{id:"film",label:"Online"},{id:"extra",label:"Extras"}],
			filters:[{id:"site",label:"Site"},{id:"language",label:"Language"}]},
		list:()=>[
			{path:"film",name:"City",mediaKind:"movie",categories:["film"],filters:{site:["A","B"],language:["普通话"]}},
			{path:"alt",name:"City粤语版",mediaKind:"movie",categories:["extra"],filters:{site:["B"],language:["粤语"]}},
			{path:"prev",name:"City (750p HLS)",mediaKind:"movie",categories:["film"],filters:{site:["B"],language:["普通话"]}}],
		getMetadata:path=>({year:2026,genres:["Drama"]}),
		stat:path=>({path}),resolveStream:(path,ctx)=>({direct:true,url:"https://example.com/"+path+"/"+(ctx.playbackSource||"default")+".mp4"})
	})`
	ctx := t.Context()
	dir := t.TempDir()
	installV2(t, dir, id, true, map[string]any{"permissions": []string{"beeplayer-source", "network-request"}, "allowedDomains": []string{"example.com"}}, script)
	a := v2App(t, dir, id)
	src, err := a.AddVFSSource(ctx, welcome.SourceConfig{Kind: welcome.SourcePlugin, Name: "Demo", PluginID: id})
	checkPluginE2E(t, err)
	for _, provider := range a.Library.Scrapers.List() {
		checkPluginE2E(t, a.Library.Scrapers.UnregisterProvider(provider.ID()))
	}
	checkPluginE2E(t, a.Library.Scrapers.RegisterProvider(catalogMovieScraper{}))
	_, err = a.ScanSource(ctx, src.ID)
	checkPluginE2E(t, err)
	lib := welcomeLibrary{welcomeBridge{app: a}}
	cards := lib.ListMedia(welcome.MediaMovie, false)
	if len(cards) != 1 || !cards[0].MultipleSources || cards[0].Title != "City" || len(cards[0].PluginLibrary.Categories) != 2 || len(lib.Search("粤语版")) != 1 {
		t.Fatalf("merged cards: %+v", cards)
	}
	det, ok := lib.GetDetail(cards[0].ID)
	if !ok || len(det.Versions) != 5 || len(det.ExternalIDs) != 0 {
		t.Fatalf("versions before scrape: %+v", det)
	}
	testMovieSelector(t, a, det)
	waitForPlugin(t, "missing fields filled", func() bool {
		got, _ := lib.GetDetail(det.ID)
		return got != nil && got.Overview == "A detailed story." && len(got.Cast) == 1 && got.Runtime == 6100*time.Second && len(got.Genres) > 0 && got.Genres[0] == "Drama" && len(got.Versions) == len(det.Versions)
	})
	foundPinned := false
	for _, v := range det.Versions {
		u, err := url.Parse(v.PlayURL)
		checkPluginE2E(t, err)
		if u.Query().Get("playbackSource") != "B" {
			continue
		}
		foundPinned = true
		file, err := a.LibraryDB.GetMediaFile(ctx, u.Opaque)
		checkPluginE2E(t, err)
		media, _, err := a.resolveVFSPlayback(context.WithValue(ctx, playbackSourceKey{}, "B"), file)
		checkPluginE2E(t, err)
		media.Release()
		if media.URL != "https://example.com/film/B.mp4" {
			t.Fatal("selected route did not reach the provider")
		}
		automatic, _, err := a.resolveVFSPlayback(ctx, file)
		checkPluginE2E(t, err)
		automatic.Release()
		if automatic.URL != "https://example.com/film/default.mp4" {
			t.Fatal("manual choice leaked into automatic playback")
		}
	}
	if !foundPinned {
		t.Fatal("missing pinned site B")
	}
	checkPluginE2E(t, lib.SetScrapeLocked(det.ID, true))
	locked, ok := lib.GetDetail(det.ID)
	if !ok || !locked.ScrapeLocked || len(locked.Versions) != len(det.Versions) {
		t.Fatal("locking metadata split movie versions")
	}
	checkPluginE2E(t, lib.SetScrapeLocked(det.ID, false))
	checkPluginE2E(t, a.ApplyRematch(ctx, det.ID, "catalog-fixture", "42", true))
	after, ok := lib.GetDetail(det.ID)
	if !ok || !after.ScrapeLocked || after.Title != "大城" || len(after.Versions) != len(det.Versions) || len(lib.ListMedia(welcome.MediaMovie, false)) != 1 {
		t.Fatalf("manual match split editions: %+v", after)
	}
}
