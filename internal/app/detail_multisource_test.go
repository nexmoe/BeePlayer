package app

import (
	"context"
	"fmt"
	"io/fs"
	"net/url"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/library"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/ui/welcome"
	"github.com/nexmoe/BeePlayer/internal/vfs"
)

func TestMultiSourceDetailIdentity(t *testing.T) {
	for _, tc := range []struct {
		name      string
		candidate library.MediaItem
		want      bool
	}{
		{"canonical ID across titles and dates", library.MediaItem{Kind: "movie", Title: "Different title", Year: 2000, ExternalIDsJSON: `{"tmdb":"7"}`}, true},
		{"conflicting ID overrides shared ID", library.MediaItem{Kind: "movie", Title: "City", Year: 2024, ExternalIDsJSON: `{"tmdb":"7","imdb":"tt99"}`}, false},
		{"conflicting ID overrides same title and year", library.MediaItem{Kind: "movie", Title: "City", Year: 2024, ExternalIDsJSON: `{"tmdb":"8"}`}, false},
		{"normalized original title", library.MediaItem{Kind: "movie", OriginalTitle: "  ＣＩＴＹ ", Year: 2024}, true},
		{"remake", library.MediaItem{Kind: "movie", Title: "City", Year: 1950}, false},
		{"unknown year", library.MediaItem{Kind: "movie", Title: "City"}, false},
		{"different kind", library.MediaItem{Kind: "series", Title: "City", Year: 2024, ExternalIDsJSON: `{"tmdb":"7"}`}, false},
		{"noncanonical ID alone", library.MediaItem{Kind: "movie", ExternalIDsJSON: `{"tvmaze":"12"}`}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			target := itemDetailIdentity(library.MediaItem{Kind: "movie", Title: "City", Year: 2024, ExternalIDsJSON: `{"tmdb":"7","imdb":"tt7","tvmaze":"12"}`})
			if ok, _ := target.match(itemDetailIdentity(tc.candidate)); ok != tc.want {
				t.Fatalf("matched = %v, want %v", ok, tc.want)
			}
		})
	}
}

type multiSourceScraper struct {
	search, detail, season atomic.Int32
}

func (*multiSourceScraper) ID() string      { return library.TMDBID }
func (*multiSourceScraper) Name() string    { return "TMDB fixture" }
func (*multiSourceScraper) Kinds() []string { return []string{"movie", "series"} }
func (p *multiSourceScraper) Search(_ context.Context, q library.ScrapeQuery) ([]library.ScrapeCandidate, error) {
	p.search.Add(1)
	return []library.ScrapeCandidate{{Title: q.Title, Year: q.Year, ExternalID: "33"}}, nil
}
func (p *multiSourceScraper) GetDetail(_ context.Context, r library.DetailRequest) (library.ScrapeDetail, error) {
	p.detail.Add(1)
	return library.ScrapeDetail{ScrapeCandidate: library.ScrapeCandidate{ExternalID: r.ExternalID, Overview: "Network overview"}}, nil
}
func (p *multiSourceScraper) GetSeason(_ context.Context, r library.SeasonRequest) ([]library.ScrapeEpisode, error) {
	p.season.Add(1)
	return []library.ScrapeEpisode{{Episode: 1, Title: "Network episode", Overview: "Network episode overview"}}, nil
}

func multiSourceCatalog(t *testing.T) (welcomeLibrary, library.Source, *multiSourceScraper) {
	t.Helper()
	const pluginID = "org.example.detail-multisource"
	dir := t.TempDir()
	installV2(t, dir, pluginID, false, map[string]any{
		"permissions": []string{"beeplayer-source", "network-request"}, "allowedDomains": []string{"example.org"},
	}, `
	const cards = [
		{id:"movie", mediaKind:"movie", title:"City", year:2024},
		{id:"series", mediaKind:"series", title:"Orchard", year:2024, externalIds:{tmdb:"22"}},
		{id:"fresh", mediaKind:"movie", title:"Fresh", year:2026},
	];
	beeplayer.vfs.registerProvider({
		id:"routes", name:"Online catalog", scan:false, scrape:false,
		library:{scrapeOnOpen:true,playbackSourceFilter:"route",filters:[{id:"route",label:"Route"}],catalog:{version:1,categories:["movies","series"]}},
		list:()=>[], stat:path=>({path}),
		resolveStream:path=>({direct:true,url:"https://example.org/play.mp4"}),
		queryCatalog:()=>({items:cards}),
		searchCatalog:r=>({items:cards.filter(c=>c.title===r.query)}),
		getCatalogDetail:r=>{
			const card=cards.find(c=>c.id===r.id);
			if(r.id!=="series")return {card,episodes:[{path:"catalog/"+r.id,name:card.title,sources:["Route A","Route B"]}]};
			const season=r.season||1;
			return {card,defaultSeason:1,seasons:[
				{number:1,loaded:season===1,episodeCount:2},{number:2,loaded:season===2,episodeCount:1}
			],episodes:(season===1?[1,2]:[1]).map(episode=>({
				path:"catalog/s"+season+"/ep-"+episode,name:"Episode "+episode,season,episode,sources:["Route A"]
			}))};
		}
	});`)
	a := v2App(t, dir, pluginID)
	disableV2BuiltinMetadata(t, a)
	src, err := a.AddVFSSource(t.Context(), welcome.SourceConfig{Kind: welcome.SourcePlugin, PluginID: pluginID, ProviderKey: "routes"})
	checkPluginE2E(t, err)
	scraper := new(multiSourceScraper)
	checkPluginE2E(t, a.Library.Scrapers.RegisterProvider(scraper))
	return welcomeLibrary{welcomeBridge{app: a}}, src, scraper
}

func addMultiSourceItem(t *testing.T, db *library.DB, src library.Source, kind, title, suffix string, scraped bool, seasons ...int) library.MediaItem {
	t.Helper()
	ctx := t.Context()
	checkPluginE2E(t, db.PutSource(ctx, src))
	id := src.ID + "-" + suffix
	row := library.MediaItem{ID: id, Kind: kind, Title: title, Year: 2024}
	if scraped {
		row.OriginalTitle, row.Overview, row.PosterKey, row.BackdropKey = title+" Original", "Library overview", "poster-key", "backdrop-key"
		row.ExternalIDsJSON = `{"tmdb":"11","imdb":"tt11"}`
		if kind == "series" {
			row.ExternalIDsJSON = `{"tmdb":"22","imdb":"tt22"}`
		}
		row.MetadataJSON = library.EncodeMediaMetadata(library.MediaMetadata{
			Tagline: "Library tagline", RuntimeSec: 5400, Status: "Ended", Genres: []string{"Drama"}, Countries: []string{"US"},
			Directors: []string{"Director"}, Cast: []string{"Actor"},
			CastMembers: []library.CastMember{{Name: "Actor", ProfileURL: "avatar-key"}},
			Ratings:     []library.MediaRating{{Source: "tmdb", Value: 8}},
			Seasons:     map[int]library.SeasonMetadata{1: {Title: "First Harvest", Overview: "Library season", AirDate: "2024-02-01", PosterURL: "season-poster"}},
		})
	}
	checkPluginE2E(t, db.PutMediaItem(ctx, row))
	addFile := func(key, episodeID string) {
		resolution, bytes := "1080p", int64(2<<30)
		if src.Kind == string(welcome.SourceEmby) {
			resolution, bytes = "2160p", 4<<30
		}
		checkPluginE2E(t, db.PutMediaFile(ctx, library.MediaFile{
			ID: key, ItemID: id, EpisodeID: episodeID, SourceID: src.ID, Path: key + ".mkv", Size: bytes, DurationSec: 5400,
			CodecSummaryJSON: fmt.Sprintf(`{"resolution":%q,"videoCodec":"HEVC","audioCodec":"AAC","hdrFormat":"HDR"}`, resolution),
		}))
	}
	if kind == "movie" {
		addFile(id+"-file", "")
	}
	for _, season := range seasons {
		count := 2
		if season == 2 {
			count = 1
		}
		for ep := 1; ep <= count; ep++ {
			key := fmt.Sprintf("%s-s%de%d", id, season, ep)
			e := library.Episode{ID: key, SeriesID: id, SeasonNum: season, EpisodeNum: ep, Title: fmt.Sprintf("Episode %d", ep)}
			if scraped && season == 1 {
				e.Title, e.StillKey, e.Overview, e.AirDate = fmt.Sprintf("Harvest %d", ep), key+"-still", "Library episode", "2024-02-01"
			}
			checkPluginE2E(t, db.PutEpisode(ctx, e))
			addFile(key+"-file", key)
		}
	}
	return row
}

func TestMultiSourceCatalogAndIndexedDetail(t *testing.T) {
	lib, src, scraper := multiSourceCatalog(t)
	a, ctx := lib.app, t.Context()
	sources := []library.Source{
		{ID: "local", Name: "Local files", Kind: "local"}, {ID: "emby", Name: "Emby", Kind: "emby"}, {ID: "dav", Name: "WebDAV", Kind: "webdav"},
		{ID: "smb", Name: "SMB", Kind: "smb"}, {ID: "nfs", Name: "NFS", Kind: "nfs"},
		{ID: "jf", Name: "Jellyfin", Kind: "jellyfin"}, {ID: "plex", Name: "Plex", Kind: "plex"}, {ID: "fnos", Name: "FNOS", Kind: "fnos"},
	}
	for i, source := range sources {
		addMultiSourceItem(t, a.LibraryDB, source, "movie", "City", "city", i == 0)
		if i < 3 {
			seasons := []int{1}
			if i == 0 {
				seasons = append(seasons, 2)
			}
			addMultiSourceItem(t, a.LibraryDB, source, "series", "Orchard", "orchard", i == 0, seasons...)
		}
	}
	addMultiSourceItem(t, a.LibraryDB, src, "movie", "City", "same-catalog", false)
	checkPluginE2E(t, a.LibraryDB.PutSource(ctx, library.Source{ID: "offline", Kind: "local", Name: "Offline copies"}))
	checkPluginE2E(t, a.LibraryDB.PutMediaFile(ctx, library.MediaFile{
		ID: "downloaded-city", ItemID: "local-city", OriginFileID: "local-city-file", SourceID: "offline", IsLocalCopy: true,
		Path: "City.mkv", Size: 2 << 30, CodecSummaryJSON: `{"resolution":"1080p"}`,
	}))

	// Discover the online movie from the indexed entry before opening the catalog provider.
	lib.DiscoverIndexedDetailRoutes(ctx, "local-city", 1)
	indexed, ok := lib.GetDetail("local-city")
	if !ok || !slices.ContainsFunc(indexed.Versions, func(v welcome.MediaVersion) bool { return v.Label == src.Name+" · Route A" }) {
		t.Fatalf("online routes missing from indexed-first movie detail: %+v", indexed)
	}
	page, err := lib.CatalogPage(ctx, src.ID, vfs.CatalogQueryRequest{}, false)
	checkPluginE2E(t, err)
	movie, err := lib.CatalogDetail(ctx, page.Items[0].ID, "", "", false)
	checkPluginE2E(t, err)
	if len(movie.Detail.Versions) != len(sources)+3 {
		t.Fatalf("movie versions = %+v", movie.Detail.Versions)
	}
	for i, v := range movie.Detail.Versions {
		if i >= len(sources)+1 {
			if !strings.HasPrefix(v.PlayURL, "beeplayer-vfs:") {
				t.Fatalf("expected online route after indexed rows: %+v", v)
			}
			continue
		}
		u, err := url.Parse(v.PlayURL)
		checkPluginE2E(t, err)
		if u.Scheme != "beeplayer-file" || v.Size <= 0 || v.Resolution == "" || v.SourceName == "" || v.SourceID == src.ID {
			t.Fatalf("incomplete indexed version: %+v", v)
		}
		_, err = a.LibraryDB.GetMediaFile(ctx, u.Opaque)
		checkPluginE2E(t, err)
		if _, _, err = lib.resolveVersionStream(ctx, v); err != fs.ErrInvalid {
			t.Fatalf("indexed file reached stream probe: %v", err)
		}
		if v.ID == "downloaded-city" && !v.IsLocalCopy {
			t.Fatal("offline copy lost its offline flag")
		}
	}
	d := movie.Detail
	if d.ExternalIDs["tmdb"] != "11" || d.PosterKey != "poster-key" || d.BackdropKey != "backdrop-key" ||
		d.Overview != "Library overview" || d.Tagline != "Library tagline" || d.Runtime != 90*time.Minute ||
		d.Status != "Ended" || len(d.Genres) != 1 || len(d.Countries) != 1 || len(d.Directors) != 1 || len(d.Cast) != 1 ||
		len(d.CastMembers) != 1 || d.CastMembers[0].ProfileKey != "avatar-key" || len(d.Ratings) != 1 {
		t.Fatalf("incomplete movie metadata projection: %+v", d)
	}
	series, err := lib.CatalogDetail(ctx, page.Items[1].ID, "", "", false)
	checkPluginE2E(t, err)
	s1, s2 := series.Detail.Seasons[0], series.Detail.Seasons[1]
	if s1.DisplayTitle != "First Harvest" || s1.AirDate != "2024-02-01" || s1.Overview != "Library season" ||
		len(s1.Episodes) != 2 || len(s2.Episodes) != 1 || !strings.HasPrefix(s2.Episodes[0].PlayURL, "beeplayer-file:") {
		t.Fatalf("incomplete series projection: %+v", series.Detail.Seasons)
	}
	for _, ep := range s1.Episodes {
		if ep.Title != fmt.Sprintf("Harvest %d", ep.EpisodeNum) || ep.StillKey == "" || ep.AirDate == "" ||
			ep.Overview != "Library episode" || len(ep.Versions) != 4 {
			t.Fatalf("incomplete episode projection: %+v", ep)
		}
		for i, v := range ep.Versions[:3] {
			if !strings.Contains(v.PlayURL, fmt.Sprintf("-s1e%d-", ep.EpisodeNum)) || v.Size == 0 || v.Resolution == "" {
				t.Fatalf("wrong episode file %d: %+v", i, v)
			}
		}
	}
	a.media.catalog.mu.Lock()
	jobs := len(a.media.catalog.jobs)
	a.media.catalog.mu.Unlock()
	if jobs != 0 || scraper.search.Load() != 0 || scraper.detail.Load() != 0 || scraper.season.Load() != 0 {
		t.Fatalf("complete LibraryDB metadata scheduled scraping: jobs=%d search=%d detail=%d season=%d",
			jobs, scraper.search.Load(), scraper.detail.Load(), scraper.season.Load())
	}

	lib.DiscoverIndexedDetailRoutes(ctx, "emby-orchard", 1)
	for _, source := range sources[:3] {
		indexed, ok := lib.GetDetail(source.ID + "-city")
		if !ok || len(indexed.Versions) < len(sources)+3 || indexed.Overview != d.Overview {
			t.Fatalf("incomplete indexed movie from %s: %+v", source.Name, indexed)
		}
		indexed, ok = lib.GetDetail(source.ID + "-orchard")
		if !ok || len(indexed.Seasons) != 2 || len(indexed.Seasons[0].Episodes[0].Versions) != 4 ||
			indexed.Seasons[0].Episodes[0].Title != "Harvest 1" {
			t.Fatalf("incomplete indexed series from %s: %+v", source.Name, indexed)
		}
	}

	_, err = lib.CatalogDetailSeason(ctx, series.Detail.ID, 2, "", "", false)
	checkPluginE2E(t, err)
	waitForPlugin(t, "enrichment for the missing season", func() bool { return scraper.season.Load() == 1 })
	if scraper.search.Load() != 0 || scraper.detail.Load() != 1 {
		t.Fatal("missing season did not reuse the library's series ID")
	}
	_, err = lib.CatalogDetail(ctx, page.Items[2].ID, "", "", false)
	checkPluginE2E(t, err)
	waitForPlugin(t, "enrichment for an unscraped movie", func() bool { return scraper.search.Load() == 1 && scraper.detail.Load() == 2 })
}

func TestMultiSourceDetailSelectorPlayback(t *testing.T) {
	lib, src, _ := multiSourceCatalog(t)
	a, ctx := lib.app, t.Context()
	for _, source := range []library.Source{{ID: "local", Name: "Local files", Kind: "local"}, {ID: "emby", Name: "Emby", Kind: "emby"}} {
		addMultiSourceItem(t, a.LibraryDB, source, "movie", "City", "city", true)
		addMultiSourceItem(t, a.LibraryDB, source, "series", "Orchard", "orchard", true, 1)
	}
	page, err := lib.CatalogPage(ctx, src.ID, vfs.CatalogQueryRequest{}, false)
	checkPluginE2E(t, err)
	for _, test := range []struct {
		id, label, play, want, smart string
	}{
		{page.Items[0].ID, "Emby · 2160p HDR", i18n.T("welcome.detail.play"), "beeplayer-file:emby-city-file", catalogPlayURL(page.Items[0].ID, src.ID, "catalog/movie", "")},
		{page.Items[1].ID, "Emby", i18n.Tf("welcome.detail.playEpisode", map[string]any{"season": 1, "episode": 1}), "beeplayer-file:emby-orchard-s1e1-file", catalogPlayURL(page.Items[1].ID, src.ID, "catalog/s1/ep-1", "")},
		{"local-city", "Emby · 2160p HDR", i18n.T("welcome.detail.play"), "beeplayer-file:emby-city-file", "beeplayer-file:local-city-file"},
		{"local-orchard", "Emby", i18n.Tf("welcome.detail.playEpisode", map[string]any{"season": 1, "episode": 1}), "beeplayer-file:emby-orchard-s1e1-file", "beeplayer-file:local-orchard-s1e1-file"},
	} {
		t.Run(test.id, func(t *testing.T) {
			w := a.newWelcomeWindow("test")
			defer w.Close()
			tt := ui.NewTester(w.View(), 1440, 980)
			defer tt.Close()
			w.OpenDetail(test.id)
			var url string
			w.OnOpenURL = func(raw string) { url = raw }
			waitForPlugin(t, "Smart playback through the default route", func() bool {
				tt.Frame()
				_, ok := tt.Find(i18n.T("welcome.detail.version"))
				if !ok || !tt.HasExactText("Smart") || !tt.HasExactText(test.play) {
					return false
				}
				return tt.Click(test.play) == nil && url == test.smart
			})
			checkPluginE2E(t, tt.Click(i18n.T("welcome.detail.version")))
			tt.Frame()
			if !tt.HasExactText("2160p · 4.0 GiB") {
				t.Fatalf("known resolution and size missing: %v", tt.Texts())
			}
			checkPluginE2E(t, tt.Click(test.label))
			tt.Frame()
			checkPluginE2E(t, tt.Click(test.play))
			if want := model.PinPlaybackSource(test.want); url != want {
				t.Fatalf("selected file played %q, want %q", url, want)
			}
		})
	}
}

func TestMultiSourceIndexedDetailReusesScrape(t *testing.T) {
	lib, src, scraper := multiSourceCatalog(t)
	db, ctx := lib.app.LibraryDB, t.Context()
	addMultiSourceItem(t, db, library.Source{ID: "local", Name: "Local files", Kind: "local"}, "movie", "City", "city", true)
	row := addMultiSourceItem(t, db, src, "movie", "City", "indexed", false)
	_, catalogSource, ok := lib.app.activeCatalog(src.ID)
	if !ok || !lib.app.libraryProviders()[catalogSource.Provider].ScrapeOnOpen {
		t.Fatal("fixture source must allow scraping on open")
	}
	row.MetadataJSON = library.EncodeMediaMetadata(library.MediaMetadata{PluginLibrary: &vfs.PluginClassification{Provider: catalogSource.Provider}})
	checkPluginE2E(t, db.PutMediaItem(ctx, row))
	detail, ok := lib.GetDetail(row.ID)
	if !ok || detail.Overview != "Library overview" || detail.ExternalIDs["tmdb"] != "11" {
		t.Fatalf("indexed plugin detail did not reuse the local scrape: %+v", detail)
	}
	lib.EnrichOnOpen(detail)
	if lib.DetailScrapeState(detail, -1) == welcome.DetailScraping ||
		scraper.search.Load() != 0 || scraper.detail.Load() != 0 || scraper.season.Load() != 0 {
		t.Fatal("opening the indexed plugin copy scheduled a redundant scrape")
	}
}
