package app

import (
	"context"
	"fmt"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/library"
	"github.com/nexmoe/BeePlayer/internal/ui/welcome"
	"github.com/nexmoe/BeePlayer/internal/vfs"
)

const enrichmentPlugin = "org.example.catalog-art"

func enrichmentCatalog(t *testing.T, providers ...library.ScraperProvider) (welcomeLibrary, string) {
	t.Helper()
	dir := t.TempDir()
	installV2(t, dir, enrichmentPlugin, false, map[string]any{
		"permissions": []string{"beeplayer-source", "network-request"}, "allowedDomains": []string{"example.org"},
	}, `
	const cards = [
		{id:"show", mediaKind:"series", title:"人生一串 第四季", year:2025, rating:8.8, externalIds:{douban:"44"},
		 artworkUrl:"https://example.org/zh.jpg", backdropUrl:"https://example.org/douban.jpg"},
		{id:"film", mediaKind:"movie", title:"大城", originalTitle:"City", year:2024, artworkUrl:"https://example.org/w342/city.jpg"},
		{id:"vendor", mediaKind:"series", title:"人生一串 第四季", year:2025, externalIds:{douban:"44"}},
		{id:"screen", mediaKind:"series", title:"City", externalIds:{imdb:"tt33"}},
		{id:"live", mediaKind:"movie", title:"City", year:2024, live:true},
		{id:"video", mediaKind:"video", title:"City", year:2024}
	];
	beeplayer.vfs.registerProvider({
		id:"art", name:"Art", scan:false, scrape:false, multiInstance:true,
		configSchema:{fields:[{key:"name",type:"text",label:"Name"}]},
		library:{catalog:{version:1,categories:["series","movies","videos"]}},
		list:()=>[], stat:path=>({path}),
		resolveStream:path=>({direct:true,url:"https://example.org/play.mp4"}),
		queryCatalog:()=>({items:cards}),
		getCatalogDetail:r=>{
			const card=cards.find(c=>c.id===r.id);
			if(r.id==="screen" || r.id==="vendor")return {card,episodes:[
				{path:"catalog/"+r.id,name:"第01集",season:1,episode:1}
			]};
			if(r.id!=="show")return {card,episodes:[{path:"catalog/"+r.id,name:card.title}]};
			const season=r.season||4;
			return {card,defaultSeason:4,seasons:[
				{number:1,year:2018,displayTitle:"人生一串 第一季",loaded:season===1,externalIds:{douban:"11"}},
				{number:4,year:2025,displayTitle:"人生一串 第四季",loaded:season===4,externalIds:{douban:"44","bilibili-pgc":"45189"},
				 backdropUrl:"https://example.org/s4.jpg",cast:["主角"],rating:8.8}
			],episodes:["第01集","EP 2","E03","保留原名"].map((name,i)=>({
				name,season,episode:i+1,path:"catalog/s"+season+"/ep-"+(i+1)
			}))};
		}
	});`)
	a := v2App(t, dir, enrichmentPlugin)
	disableV2BuiltinMetadata(t, a)
	src, err := a.AddVFSSource(t.Context(), welcome.SourceConfig{Kind: welcome.SourcePlugin, PluginID: enrichmentPlugin, ProviderKey: "art"})
	checkPluginE2E(t, err)
	for _, provider := range providers {
		checkPluginE2E(t, a.Library.Scrapers.RegisterProvider(provider))
	}
	lib := welcomeLibrary{welcomeBridge{app: a}}
	page, err := lib.CatalogPage(t.Context(), src.ID, vfs.CatalogQueryRequest{}, false)
	checkPluginE2E(t, err)
	if len(page.Items) != 6 {
		t.Fatalf("catalog returned %v", page.Items)
	}
	return lib, src.ID
}

func catalogUpdates(t *testing.T, lib welcomeLibrary) <-chan struct{} {
	t.Helper()
	updates := make(chan struct{}, 1)
	t.Cleanup(lib.SubscribeData(func() {
		select {
		case updates <- struct{}{}:
		default:
		}
	}))
	return updates
}

// SubscribeData also reports unrelated index and source changes. Wait for
// a notification carrying the requested data before checking the projection.
func waitForCatalogUpdate(t *testing.T, updates <-chan struct{}, label string, ready func() bool) {
	t.Helper()
	waitForPlugin(t, label, func() bool {
		select {
		case <-updates:
			return ready()
		default:
			return false
		}
	})
}

// Exercise the real TMDB HTTP adapter, including its series/season distinction
// and image sizing. Hold the network response until the catalog is playable.
func TestOnlineCatalogEnrichTMDB(t *testing.T) {
	t.Run("user opens and switches seasons while artwork loads in the background", func(t *testing.T) {
		// Given a season-specific Douban card and a series indexed by premiere year.
		started, release := make(chan struct{}), make(chan struct{})
		var searches atomic.Int32
		var once sync.Once
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/search/tv":
				searches.Add(1)
				once.Do(func() { close(started) })
				select {
				case <-release:
				case <-r.Context().Done():
					return
				}
				year := r.URL.Query().Get("first_air_date_year")
				if r.URL.Query().Get("query") != "人生一串" || year != "2018" && year != "" {
					fmt.Fprint(w, `{"results":[]}`)
					return
				}
				fmt.Fprint(w, `{"results":[{"id":7,"name":"人生一串","first_air_date":"2018-06-20"}]}`)
			case "/tv/7":
				fmt.Fprint(w, `{"id":7,"name":"人生一串","first_air_date":"2018-06-20","poster_path":"/poster.jpg","backdrop_path":"/wide.jpg","vote_average":9.1,"tagline":"烟火人间","images":{"logos":[{"iso_639_1":null,"file_path":"/title.png"}]},"external_ids":{"imdb_id":"tt777"},"credits":{"cast":[{"name":"主角","profile_path":"/avatar.jpg"}]}}`)
			case "/tv/7/season/4":
				fmt.Fprint(w, `{"air_date":"2025-01-01","overview":"第四季简介","episodes":[{"episode_number":1,"name":"同道中人","still_path":"/4-1.jpg","overview":"第一集简介","air_date":"2025-01-01","runtime":33},{"episode_number":4,"name":"覆盖错误"}]}`)
			case "/tv/7/season/1":
				fmt.Fprint(w, `{"air_date":"2018-06-20","episodes":[{"episode_number":1,"name":"第一季首集","still_path":"/1-1.jpg"}]}`)
			default:
				t.Errorf("unexpected TMDB request %s", r.URL.Path)
				http.NotFound(w, r)
			}
		}))
		defer srv.Close()
		unblock := sync.OnceFunc(func() { close(release) })
		defer unblock()
		const image = "https://images.example.org/original/"
		tmdb, err := library.NewTMDB(library.TMDBOptions{APIKey: "fixture", BaseURL: srv.URL, ImageBaseURL: "https://images.example.org", Client: srv.Client()})
		checkPluginE2E(t, err)
		lib, source := enrichmentCatalog(t, tmdb)
		id := library.CatalogItemID(source, "show")
		updates := catalogUpdates(t, lib)
		// When the same detail is opened repeatedly before TMDB responds.
		ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
		defer cancel()
		page, err := lib.CatalogDetail(ctx, id, "", "", false)
		checkPluginE2E(t, err)
		if ctx.Err() != nil || page.Detail.PlayURL == "" || page.Detail.Seasons[1].Episodes[0].Title != "第01集" {
			t.Fatalf("initial detail delayed or incomplete: %+v", page.Detail)
		}
		cancel()
		waitForPluginSignal(t, "TMDB series lookup", started)
		var readers sync.WaitGroup
		for range 8 {
			readers.Go(func() {
				reopened, err := lib.CatalogDetail(t.Context(), id, "", "", false)
				if err != nil || reopened.Detail.PlayURL != page.Detail.PlayURL {
					t.Errorf("concurrent detail lost its playback route, err=%v", err)
				}
			})
		}
		readers.Wait()
		unblock()
		// Then a data notification refreshes both window artwork and the open session.
		waitForCatalogUpdate(t, updates, "enriched detail", func() bool { return lib.CatalogDetailWithProgress(&page.Detail).ExternalIDs["tmdb"] == "7" })
		check := func(d *welcome.MediaDetail) {
			t.Helper()
			if d == nil || d.BackdropKey != image+"wide.jpg" || d.PosterKey != "https://example.org/zh.jpg" || d.Tagline != "烟火人间" ||
				d.LogoKey != "https://images.example.org/w500/title.png" ||
				d.ExternalIDs["tmdb"] != "7" || d.MediaCard.ExternalIDs["imdb"] != "tt777" || d.ExternalIDs["douban"] != "44" ||
				len(d.CastMembers) != 1 || d.CastMembers[0].ProfileKey != image+"avatar.jpg" {
				t.Fatalf("missing series metadata: %+v", d)
			}
			for src, value := range map[string]float64{"douban": 8.8, "tmdb": 9.1} {
				if !slices.ContainsFunc(d.Ratings, func(r welcome.MediaRating) bool { return r.Source == src && r.Value == value && r.Scale == 10 }) || len(d.Ratings) != 2 {
					t.Fatalf("ratings: %+v", d.Ratings)
				}
			}
			s := d.Seasons[1]
			if s.BackdropKey != d.BackdropKey || s.PosterKey != d.PosterKey || s.Overview != "第四季简介" || len(s.CastMembers) != 1 || s.CastMembers[0].ProfileKey != image+"avatar.jpg" {
				t.Fatalf("missing season metadata: %+v", s)
			}
			ep := s.Episodes[0]
			if ep.Title != "同道中人" || ep.StillKey != image+"4-1.jpg" || ep.Overview != "第一集简介" || ep.AirDate != "2025-01-01" || ep.Runtime != 33*time.Minute ||
				ep.PlayURL != page.Detail.Seasons[1].Episodes[0].PlayURL || s.Episodes[3].Title != "保留原名" {
				t.Fatalf("episode merge: %+v", s.Episodes)
			}
		}
		got, _ := lib.GetDetail(id)
		check(got)
		check(lib.CatalogDetailWithProgress(&page.Detail))
		cached, err := lib.CatalogDetail(t.Context(), id, "", "", false)
		checkPluginE2E(t, err)
		check(&cached.Detail)
		check(lib.CatalogDetailWithProgress(&cached.Detail))
		if searches.Load() != 1 || page.Detail.ExternalIDs["tmdb"] != "" || page.Detail.Seasons[1].Episodes[0].Title != "第01集" {
			t.Fatalf("duplicate search or modified original page, searches=%d", searches.Load())
		}
		// The same episode number in season one must not reuse season four's still.
		next, err := lib.CatalogDetailSeason(t.Context(), id, 1, "", "", false)
		checkPluginE2E(t, err)
		waitForCatalogUpdate(t, updates, "first season artwork", func() bool { return lib.CatalogDetailWithProgress(&next.Detail).Seasons[0].Episodes[0].StillKey != "" })
		both := lib.CatalogDetailWithProgress(&next.Detail)
		check(both)
		if ep := both.Seasons[0].Episodes[0]; ep.Title != "第一季首集" || ep.StillKey != image+"1-1.jpg" {
			t.Fatalf("season 1 episode: %+v", ep)
		}
		// A standalone Douban season has no series premiere year. Its
		// air year must be verified against season four, not season one.
		standalone, err := lib.CatalogDetail(t.Context(), library.CatalogItemID(source, "vendor"), "", "", false)
		checkPluginE2E(t, err)
		waitForCatalogUpdate(t, updates, "standalone season artwork", func() bool {
			return lib.CatalogDetailWithProgress(&standalone.Detail).Seasons[0].Episodes[0].StillKey != ""
		})
		if ep := lib.CatalogDetailWithProgress(&standalone.Detail).Seasons[0].Episodes[0]; ep.StillKey != image+"4-1.jpg" {
			t.Fatalf("standalone season episode: %+v", ep)
		}
		items, err := lib.app.LibraryDB.ListMediaItems(t.Context())
		checkPluginE2E(t, err)
		personal, err := lib.app.LibraryDB.PersonalCatalog(t.Context())
		checkPluginE2E(t, err)
		if len(items) != 0 || len(personal.Items) != 0 {
			t.Fatal("opening a detail persisted catalog metadata")
		}
	})
}

// The PGC fixture only accepts the supplied season ID. Searching for the
// series would find season one instead. Keep its network budget observable.
type catalogPGC struct {
	searches, details, seasons atomic.Int32
	started, canceled          chan struct{}
	seasonOneOnly              bool
}

func (*catalogPGC) ID() string      { return "bilibili-pgc" }
func (*catalogPGC) Name() string    { return "PGC" }
func (*catalogPGC) Kinds() []string { return []string{"series", "movie", "video"} }
func (p *catalogPGC) Search(context.Context, library.ScrapeQuery) ([]library.ScrapeCandidate, error) {
	p.searches.Add(1)
	return []library.ScrapeCandidate{{ExternalID: "100", Title: "人生一串", Year: 2018}}, nil
}
func (p *catalogPGC) GetDetail(ctx context.Context, r library.DetailRequest) (library.ScrapeDetail, error) {
	p.details.Add(1)
	if r.ExternalID != "45189" || r.Kind != "series" {
		return library.ScrapeDetail{}, fs.ErrNotExist
	}
	if p.started != nil {
		close(p.started)
		<-ctx.Done()
		close(p.canceled)
		return library.ScrapeDetail{}, ctx.Err()
	}
	return library.ScrapeDetail{ScrapeCandidate: library.ScrapeCandidate{ExternalID: r.ExternalID, Title: "人生一串 第四季", Year: 2025, PosterURL: "https://i0.hdslb.com/cover.png"}, Rating: 9.5}, nil
}
func (p *catalogPGC) GetSeason(_ context.Context, r library.SeasonRequest) ([]library.ScrapeEpisode, error) {
	p.seasons.Add(1)
	if r.ExternalID != "45189" || r.Kind != "series" || r.Season != 4 && r.Season != 1 {
		return nil, fs.ErrNotExist
	}
	if p.seasonOneOnly && r.Season != 1 {
		return nil, nil
	}
	var episodes []library.ScrapeEpisode
	for i, title := range []string{"同道中人", "滋味", "炭火", "新名字"} {
		episodes = append(episodes, library.ScrapeEpisode{Episode: i + 1, Title: title, StillURL: fmt.Sprintf("https://i0.hdslb.com/still-%d.png", i+1)})
	}
	slices.Reverse(episodes)
	return episodes, nil
}

func TestOnlineCatalogEnrichDirectPGC(t *testing.T) {
	t.Run("user sees episode names and unique stills from a supplied season ID", func(t *testing.T) {
		// Given a localized poster and a different PGC entry per season.
		p := &catalogPGC{}
		lib, source := enrichmentCatalog(t, p)
		updates := catalogUpdates(t, lib)
		id := library.CatalogItemID(source, "show")
		// When the user opens the show and reads the detail again.
		page, err := lib.CatalogDetail(t.Context(), id, "", "", false)
		checkPluginE2E(t, err)
		waitForCatalogUpdate(t, updates, "PGC data", func() bool { return lib.CatalogDetailWithProgress(&page.Detail).ExternalIDs["bilibili-pgc"] == "45189" })
		d := lib.CatalogDetailWithProgress(&page.Detail)
		// Then only the numbered placeholders change, irrespective of response order.
		for i, title := range []string{"同道中人", "滋味", "炭火", "保留原名"} {
			ep := d.Seasons[1].Episodes[i]
			if ep.Title != title || ep.StillKey != fmt.Sprintf("https://i0.hdslb.com/still-%d.png", i+1) {
				t.Fatalf("episode %d: %+v", i+1, ep)
			}
		}
		if d.ExternalIDs["bilibili-pgc"] != "45189" || d.PosterKey != "https://example.org/zh.jpg" || d.Seasons[0].ExternalIDs["bilibili-pgc"] != "" ||
			p.searches.Load() != 0 || p.details.Load() != 1 || p.seasons.Load() != 1 {
			t.Fatalf("unexpected PGC projection or redundant requests: %+v", d)
		}
		// A new revision reuses the opaque ID, but must discard the old overlay.
		_, err = lib.app.UpdateVFSSource(t.Context(), source, welcome.SourceConfig{Kind: welcome.SourcePlugin, PluginID: enrichmentPlugin, ProviderKey: "art", PluginFields: map[string]string{"name": "new"}})
		checkPluginE2E(t, err)
		_, err = lib.CatalogPage(t.Context(), source, vfs.CatalogQueryRequest{}, false)
		checkPluginE2E(t, err)
		header, ok := lib.GetDetail(id)
		if !ok || header.CatalogRevision == page.Detail.CatalogRevision || header.ExternalIDs["bilibili-pgc"] != "" || lib.CatalogDetailWithProgress(&page.Detail).Seasons[1].Episodes[0].StillKey != "" {
			t.Fatal("metadata survived a source edit")
		}
	})
	t.Run("user removes a source while an episode lookup is pending", func(t *testing.T) {
		// Given an outstanding network request.
		p := &catalogPGC{started: make(chan struct{}), canceled: make(chan struct{})}
		lib, source := enrichmentCatalog(t, p)
		id := library.CatalogItemID(source, "show")
		_, err := lib.CatalogDetail(t.Context(), id, "", "", false)
		checkPluginE2E(t, err)
		waitForPluginSignal(t, "pending PGC request", p.started)
		// When the source is deleted.
		checkPluginE2E(t, lib.app.DeleteVFSSource(t.Context(), source))
		// Then network work stops and no detail reappears.
		waitForPluginSignal(t, "canceled PGC request", p.canceled)
		if _, ok := lib.GetDetail(id); ok {
			t.Fatal("deleted source reappeared")
		}
	})
}

type catalogFilmProvider string

func (p catalogFilmProvider) ID() string    { return string(p) }
func (p catalogFilmProvider) Name() string  { return p.ID() }
func (catalogFilmProvider) Kinds() []string { return []string{"movie", "video"} }
func (p catalogFilmProvider) Search(_ context.Context, q library.ScrapeQuery) ([]library.ScrapeCandidate, error) {
	if p == library.TMDBID {
		return []library.ScrapeCandidate{
			{ExternalID: "1", Title: "City", Year: 1970},
			{ExternalID: "2", Title: "City Lights", Year: 2024},
			{ExternalID: "3", Title: "无关电影", Year: 2024},
		}, nil
	}
	if q.Kind == "movie" && q.Title == "City" && q.Year == 2024 {
		return []library.ScrapeCandidate{{ExternalID: "88", Title: "都市", OriginalTitle: "City", Year: 2024}}, nil
	}
	return nil, nil
}
func (p catalogFilmProvider) GetDetail(_ context.Context, r library.DetailRequest) (library.ScrapeDetail, error) {
	if p == library.TMDBID {
		return library.ScrapeDetail{BackdropURL: "wrong", Tagline: "wrong"}, nil
	}
	if r.ExternalID != "88" {
		return library.ScrapeDetail{}, fs.ErrNotExist
	}
	return library.ScrapeDetail{
		ScrapeCandidate: library.ScrapeCandidate{ExternalID: "88", PosterURL: "https://example.org/full.jpg", Overview: "电影简介"},
		CastMembers:     []library.CastMember{{Name: "主演", ProfileURL: "https://example.org/face.jpg"}},
		ExternalIDs:     map[string]string{"imdb": "tt888"}, Rating: 8.2, RuntimeSec: 5400,
	}, nil
}
func (catalogFilmProvider) GetSeason(context.Context, library.SeasonRequest) ([]library.ScrapeEpisode, error) {
	return nil, fs.ErrInvalid
}

func TestOnlineCatalogEnrichMatching(t *testing.T) {
	t.Run("user sees the original title match without art from a remake or a partial title match", func(t *testing.T) {
		// Given one matching film and several convincing but unrelated results.
		lib, source := enrichmentCatalog(t, catalogFilmProvider(library.TMDBID), catalogFilmProvider(library.BangumiID))
		updates := catalogUpdates(t, lib)
		id := library.CatalogItemID(source, "film")
		// When the film opens under its localized name.
		_, err := lib.CatalogDetail(t.Context(), id, "", "", false)
		checkPluginE2E(t, err)
		waitForCatalogUpdate(t, updates, "film data", func() bool { d, ok := lib.GetDetail(id); return ok && d.ExternalIDs["bangumi"] == "88" })
		// Then the thumbnail is upgraded and only verified metadata is visible.
		d, ok := lib.GetDetail(id)
		if !ok || d.BackdropKey != "" || d.Tagline != "" || d.PosterKey != "https://example.org/full.jpg" || d.Overview != "电影简介" ||
			d.ExternalIDs["tmdb"] != "" || d.ExternalIDs["bangumi"] != "88" || d.Runtime != 90*time.Minute || len(d.CastMembers) != 1 {
			t.Fatalf("film metadata: %+v", d)
		}
	})
}

func TestOnlineCatalogEnrichLiveUpdate(t *testing.T) {
	t.Run("user sees an episode name appear without reopening the detail", func(t *testing.T) {
		// Given a TVmaze lookup by IMDb ID that is still in progress.
		release := make(chan struct{})
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/lookup/shows":
				if r.URL.Query().Get("imdb") != "tt33" {
					t.Errorf("wrong cross-provider lookup %s", r.URL)
				}
				select {
				case <-release:
					fmt.Fprint(w, `{"id":9}`)
				case <-r.Context().Done():
				}
			case "/shows/9":
				fmt.Fprint(w, `{"id":9,"name":"City"}`)
			case "/shows/9/images", "/shows/9/seasons":
				fmt.Fprint(w, "[]")
			case "/shows/9/episodes":
				fmt.Fprint(w, `[{"season":1,"number":1,"name":"First Light"}]`)
			default:
				t.Errorf("unexpected TVmaze request %s", r.URL)
				http.NotFound(w, r)
			}
		}))
		defer srv.Close()
		unblock := sync.OnceFunc(func() { close(release) })
		defer unblock()
		tv, err := library.NewTVmaze(library.TVmazeOptions{BaseURL: srv.URL, Client: srv.Client()})
		checkPluginE2E(t, err)
		lib, source := enrichmentCatalog(t, tv)
		w := lib.app.newWelcomeWindow("test")
		defer w.Close()
		view := ui.NewTester(w.View(), 1440, 980)
		defer view.Close()
		// When the user opens the native page and waits for a playable episode.
		w.OpenDetail(library.CatalogItemID(source, "screen"))
		play := i18n.Tf("welcome.detail.playEpisode", map[string]any{"season": 1, "episode": 1})
		waitForPlugin(t, "playable catalog episode", func() bool { view.Frame(); return view.HasText(play) })
		unblock()
		// Then the existing session renders the new name with a single number.
		waitForPlugin(t, "episode title in open detail", func() bool {
			view.Frame()
			return view.HasText("1. First Light") && view.HasText(play)
		})
	})
}

func TestOnlineCatalogEnrichVendor(t *testing.T) {
	t.Run("user gets PGC artwork when Douban supplies the vendor ID", func(t *testing.T) {
		// Given a series for which only Douban knows the Bilibili season.
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/api/v2/tv/44" {
				fmt.Fprint(w, `{"id":"44","title":"人生一串 第四季","vendors":[{"uri":"bilibili://pgc/season/45189"}]}`)
				return
			}
			fmt.Fprint(w, `{"photos":[]}`)
		}))
		defer srv.Close()
		douban, err := library.NewDouban(library.DoubanOptions{BaseURL: srv.URL, Client: srv.Client()})
		checkPluginE2E(t, err)
		// A PGC entry without a numbered suffix only serves season 1.
		p := &catalogPGC{seasonOneOnly: true}
		lib, source := enrichmentCatalog(t, douban, p)
		// When the catalog returns just the per-season title and Douban ID.
		id := library.CatalogItemID(source, "vendor")
		_, err = lib.CatalogDetail(t.Context(), id, "", "", false)
		checkPluginE2E(t, err)
		// Then the direct match wins over a misleading first-season search.
		waitForPlugin(t, "Bilibili cover and episode title", func() bool {
			d, ok := lib.GetDetail(id)
			return ok && d.PosterKey == "https://i0.hdslb.com/cover.png" && d.Seasons[0].Episodes[0].Title == "同道中人"
		})
		if p.searches.Load() != 0 {
			t.Fatal("PGC search ran despite a known vendor ID")
		}
	})
	t.Run("user watching live streams and web videos makes no metadata requests", func(t *testing.T) {
		// Given a provider that advertises movie, series and video support.
		p := &catalogPGC{}
		lib, source := enrichmentCatalog(t, p)
		// When the user opens both types of non-catalog programming.
		for _, item := range []string{"live", "video"} {
			_, err := lib.CatalogDetail(t.Context(), library.CatalogItemID(source, item), "", "", false)
			checkPluginE2E(t, err)
		}
		// Then neither title was sent to an external scraper.
		checkPluginE2E(t, lib.app.Shutdown())
		if p.searches.Load() != 0 || p.details.Load() != 0 {
			t.Fatal("unnecessary metadata lookup")
		}
	})
}

func TestOnlineCatalogEnrichReplaysForIndexAndAfterEviction(t *testing.T) {
	p := new(catalogPGC)
	lib, source := enrichmentCatalog(t, p)
	id := library.CatalogItemID(source, "show")
	ctx := t.Context()
	cache := &lib.app.media.catalog
	open := func(refresh bool) {
		t.Helper()
		page, err := lib.CatalogDetail(ctx, id, "", "", refresh)
		checkPluginE2E(t, err)
		waitForPlugin(t, "completion of season enrichment", func() bool {
			return lib.DetailScrapeState(&page.Detail, 4) == welcome.DetailScraped
		})
		if ep := lib.CatalogDetailWithProgress(&page.Detail).Seasons[1].Episodes[0]; ep.Title != "同道中人" || ep.StillKey != "https://i0.hdslb.com/still-1.png" {
			t.Fatalf("missing cached episode: %+v", ep)
		}
	}
	budget := func(n int32) {
		t.Helper()
		if p.searches.Load() != 0 || p.details.Load() != n || p.seasons.Load() != n {
			t.Fatalf("expected %d detail and season requests, got search=%d detail=%d season=%d", n, p.searches.Load(), p.details.Load(), p.seasons.Load())
		}
	}
	open(false)
	budget(1)
	// The view is still warm after the smaller metadata projection is evicted.
	cache.mu.Lock()
	delete(cache.works, id)
	cache.cancelCatalogJobsLocked(id)
	cache.mu.Unlock()
	hot, ok := lib.CachedCatalogDetail(ctx, id, 4, "")
	if !ok || hot.Detail.ScrapeState == welcome.DetailScraping || hot.Detail.Seasons[1].Episodes[0].Title != "同道中人" {
		t.Fatalf("hot projection did not reuse Work: ok=%v %+v", ok, hot.Detail)
	}
	budget(1)
	cache.clear()
	_, err := lib.CatalogPage(ctx, source, vfs.CatalogQueryRequest{}, false)
	checkPluginE2E(t, err)
	open(false)
	budget(1)
	open(true)
	budget(2)

	db := lib.app.LibraryDB
	items, err := db.ListMediaItems(ctx)
	checkPluginE2E(t, err)
	if len(items) != 0 {
		t.Fatal("catalog added media rows")
	}
	checkPluginE2E(t, db.PutMediaItem(ctx, library.MediaItem{ID: "indexed", Kind: "series", Title: "人生一串", ExternalIDsJSON: `{"bilibili-pgc":"45189"}`}))
	checkPluginE2E(t, db.PutEpisode(ctx, library.Episode{ID: "indexed-ep", SeriesID: "indexed", SeasonNum: 4, EpisodeNum: 1}))
	checkPluginE2E(t, lib.app.Library.ScrapeQueue.Run(ctx, "indexed"))
	ep, err := db.GetEpisode(ctx, "indexed-ep")
	checkPluginE2E(t, err)
	if ep.Title != "同道中人" || ep.StillKey != "https://i0.hdslb.com/still-1.png" {
		t.Fatalf("missing indexed episode: %+v", ep)
	}
	budget(2)
}

type catalogManualFilm struct {
	catalogFilmProvider
	calls atomic.Int32
}

func (p *catalogManualFilm) Search(ctx context.Context, r library.ScrapeQuery) ([]library.ScrapeCandidate, error) {
	if r.Title == "Corrected" {
		return []library.ScrapeCandidate{{Title: "Corrected", Year: 1999, ExternalID: "42"}}, nil
	}
	return nil, nil
}
func (p *catalogManualFilm) GetDetail(ctx context.Context, r library.DetailRequest) (library.ScrapeDetail, error) {
	p.calls.Add(1)
	if r.ExternalID != "42" {
		return library.ScrapeDetail{}, fs.ErrNotExist
	}
	return library.ScrapeDetail{ScrapeCandidate: library.ScrapeCandidate{Title: "Corrected", Year: 1999, ExternalID: "42", Overview: "Manual selection", PosterURL: "https://example.org/corrected.jpg"}}, nil
}

func TestOnlineCatalogManualRematchAndLock(t *testing.T) {
	p := &catalogManualFilm{catalogFilmProvider: "choice"}
	lib, source := enrichmentCatalog(t, p)
	ctx := t.Context()
	id := library.CatalogItemID(source, "film")
	page, err := lib.CatalogDetail(ctx, id, "", "", false)
	checkPluginE2E(t, err)
	results, err := lib.SearchRematch(ctx, id, "Corrected")
	checkPluginE2E(t, err)
	if len(results) != 1 || results[0].ExternalID != "42" {
		t.Fatalf("candidates: %+v", results)
	}
	checkPluginE2E(t, lib.ApplyRematch(ctx, id, results[0].ProviderID, results[0].ExternalID, true))
	verify := func(d *welcome.MediaDetail, locked bool) {
		t.Helper()
		if d.ScrapeLocked != locked || d.Title != "Corrected" || d.Year != 1999 || d.Overview != "Manual selection" || d.PosterKey != "https://example.org/corrected.jpg" || d.ExternalIDs["choice"] != "42" || d.PlayURL != page.Detail.PlayURL {
			t.Fatalf("manual choice: %+v", d)
		}
	}
	verify(lib.CatalogDetailWithProgress(&page.Detail), true)
	if err := lib.ApplyRematch(ctx, id, "choice", "missing", true); err == nil {
		t.Fatal("invalid selection succeeded")
	}
	lib.app.media.catalog.clear()
	_, err = lib.CatalogPage(ctx, source, vfs.CatalogQueryRequest{}, false)
	checkPluginE2E(t, err)
	reopened, err := lib.CatalogDetail(ctx, id, "", "", true)
	checkPluginE2E(t, err)
	verify(&reopened.Detail, true)
	if !lib.catalogScrapeLocked(id) || p.calls.Load() != 2 {
		t.Fatalf("lost manual lock or unexpected network calls: %d", p.calls.Load())
	}
	checkPluginE2E(t, lib.SetScrapeLocked(id, false))
	verify(lib.CatalogDetailWithProgress(&reopened.Detail), false)
	if lib.catalogScrapeLocked(id) {
		t.Fatal("unlock did not take effect")
	}
	checkPluginE2E(t, lib.SetScrapeLocked(id, true))
	items, err := lib.app.LibraryDB.ListMediaItems(ctx)
	checkPluginE2E(t, err)
	if len(items) != 0 {
		t.Fatal("manual match created a media item")
	}
	_, err = lib.app.UpdateVFSSource(ctx, source, welcome.SourceConfig{Kind: welcome.SourcePlugin, PluginID: enrichmentPlugin, ProviderKey: "art", PluginFields: map[string]string{"name": "replacement"}})
	checkPluginE2E(t, err)
	_, err = lib.CatalogPage(ctx, source, vfs.CatalogQueryRequest{}, false)
	checkPluginE2E(t, err)
	replaced, err := lib.CatalogDetail(ctx, id, "", "", false)
	checkPluginE2E(t, err)
	if replaced.Detail.ScrapeLocked || replaced.Detail.Title == "Corrected" {
		t.Fatal("manual choice leaked across source revision")
	}
}

type catalogStatusFilm struct {
	catalogFilmProvider
	fail  atomic.Bool
	calls atomic.Int32
}

func (p *catalogStatusFilm) Search(_ context.Context, r library.ScrapeQuery) ([]library.ScrapeCandidate, error) {
	return []library.ScrapeCandidate{{Title: r.Title, Year: r.Year, ExternalID: "88"}}, nil
}
func (p *catalogStatusFilm) GetDetail(ctx context.Context, r library.DetailRequest) (library.ScrapeDetail, error) {
	p.calls.Add(1)
	if p.fail.Load() {
		return library.ScrapeDetail{}, fs.ErrPermission
	}
	return p.catalogFilmProvider.GetDetail(ctx, r)
}

func TestOnlineCatalogEnrichReportsFailureAndRetry(t *testing.T) {
	p := &catalogStatusFilm{catalogFilmProvider: "status"}
	p.fail.Store(true)
	lib, source := enrichmentCatalog(t, p)
	id := library.CatalogItemID(source, "film")
	page, err := lib.CatalogDetail(t.Context(), id, "", "", false)
	checkPluginE2E(t, err)
	waitForPlugin(t, "failed metadata state", func() bool {
		d, ok := lib.GetDetail(id)
		return ok && d.ScrapeState == welcome.DetailScrapeFailed && lib.CatalogDetailWithProgress(&page.Detail).ScrapeState == welcome.DetailScrapeFailed
	})
	p.fail.Store(false)
	lib.RetryDetailScrape(id)
	waitForPlugin(t, "successful retry", func() bool {
		d := lib.CatalogDetailWithProgress(&page.Detail)
		return d.ScrapeState == welcome.DetailScraped && d.Overview == "电影简介" && d.PlayURL == page.Detail.PlayURL
	})
	lib.app.media.catalog.clear()
	_, err = lib.CatalogPage(t.Context(), source, vfs.CatalogQueryRequest{}, false)
	checkPluginE2E(t, err)
	reopened, err := lib.CatalogDetail(t.Context(), id, "", "", false)
	checkPluginE2E(t, err)
	if reopened.Detail.Overview != "电影简介" || p.calls.Load() != 2 || reopened.Detail.ScrapeState != welcome.DetailScraped {
		t.Fatalf("unexpected restart state: %+v calls=%d", reopened.Detail, p.calls.Load())
	}
}
