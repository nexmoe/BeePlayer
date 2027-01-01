package app

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/nexmoe/BeePlayer/internal/library"
	"github.com/nexmoe/BeePlayer/internal/ui/welcome"
	"github.com/nexmoe/BeePlayer/internal/vfs"
)

type progressiveFastProvider struct {
	id     string
	detail library.ScrapeDetail
	season library.ScrapeSeason
}

func (p *progressiveFastProvider) ID() string      { return p.id }
func (p *progressiveFastProvider) Name() string    { return p.id }
func (p *progressiveFastProvider) Kinds() []string { return []string{"movie", "series"} }
func (p *progressiveFastProvider) Search(_ context.Context, _ library.ScrapeQuery) ([]library.ScrapeCandidate, error) {
	return []library.ScrapeCandidate{{ExternalID: p.detail.ExternalID, Title: p.detail.Title, Year: p.detail.Year}}, nil
}
func (p *progressiveFastProvider) GetDetail(_ context.Context, _ library.DetailRequest) (library.ScrapeDetail, error) {
	return p.detail, nil
}
func (p *progressiveFastProvider) GetSeason(_ context.Context, _ library.SeasonRequest) ([]library.ScrapeEpisode, error) {
	return p.season.Episodes, nil
}

type progressiveGatedProvider struct {
	id      string
	started chan struct{}
	release chan struct{}
	detail  library.ScrapeDetail
	season  library.ScrapeSeason
}

func (p *progressiveGatedProvider) ID() string      { return p.id }
func (p *progressiveGatedProvider) Name() string    { return p.id }
func (p *progressiveGatedProvider) Kinds() []string { return []string{"movie", "series"} }
func (p *progressiveGatedProvider) Search(ctx context.Context, _ library.ScrapeQuery) ([]library.ScrapeCandidate, error) {
	select {
	case p.started <- struct{}{}:
	default:
	}
	select {
	case <-p.release:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	return []library.ScrapeCandidate{{ExternalID: p.detail.ExternalID, Title: p.detail.Title, Year: p.detail.Year}}, nil
}
func (p *progressiveGatedProvider) GetDetail(ctx context.Context, _ library.DetailRequest) (library.ScrapeDetail, error) {
	select {
	case p.started <- struct{}{}:
	default:
	}
	select {
	case <-p.release:
	case <-ctx.Done():
		return library.ScrapeDetail{}, ctx.Err()
	}
	return p.detail, nil
}
func (p *progressiveGatedProvider) GetSeason(_ context.Context, _ library.SeasonRequest) ([]library.ScrapeEpisode, error) {
	return p.season.Episodes, nil
}

func TestProgressiveScrapeEmitsFirstProviderBeforeSecondFinishes(t *testing.T) {
	t.Run("indexed detail shows fast provider metadata while slow provider is still running", func(t *testing.T) {
		fast := &progressiveFastProvider{
			id: library.TMDBID,
			detail: library.ScrapeDetail{
				ExternalID:  "9001",
				Title:       "Progressive Odyssey",
				Year:        2026,
				Overview:    "Fast TMDB overview available immediately.",
				BackdropURL: "https://image.tmdb.org/t/p/original/fast-backdrop.jpg",
				PosterURL:   "https://image.tmdb.org/t/p/original/fast-poster.jpg",
				Rating:      8.4,
				Genres:      []string{"Sci-Fi"},
				CastMembers: []library.CastMember{{Name: "Alice Star", Character: "Captain", Role: "cast"}},
			},
			season: library.ScrapeSeason{
				Episodes: []library.ScrapeEpisode{{
					Episode:  1,
					Title:    "First Light",
					Overview: "Fast episode synopsis.",
					StillURL: "https://image.tmdb.org/t/p/original/ep1.jpg",
				}},
			},
		}
		slow := &progressiveGatedProvider{
			id:      library.DoubanID,
			started: make(chan struct{}, 2),
			release: make(chan struct{}),
			detail: library.ScrapeDetail{
				ExternalID: "3600001",
				Title:      "Progressive Odyssey",
				Year:       2026,
				Rating:     9.1,
				Ratings:    []library.MediaRating{{Source: library.DoubanID, Value: 9.1, Scale: 10}},
			},
		}

		b, _ := enrichmentCatalog(t, fast, slow)
		a := b.app

		ctx := t.Context()
		checkPluginE2E(t, a.LibraryDB.PutMediaItem(ctx, library.MediaItem{
			ID: "indexed-prog", Kind: "series", Title: "Progressive Odyssey", Year: 2026,
		}))
		checkPluginE2E(t, a.LibraryDB.PutEpisode(ctx, library.Episode{
			ID: "indexed-prog-s1e1", SeriesID: "indexed-prog", SeasonNum: 1, EpisodeNum: 1, Title: "Episode 1",
		}))

		d, ok := b.GetDetail("indexed-prog")
		if !ok {
			t.Fatal("missing indexed item")
		}
		b.EnrichDetailSeason(d, 1)

		// Wait until slow provider has started (which means fast provider already completed).
		waitForPluginSignal(t, "slow provider started", slow.started)

		// Batch 1 preview from fast provider must ALREADY be visible while DetailScraping is active.
		waitForPlugin(t, "batch 1 progressive scrape preview", func() bool {
			cur, ok := b.GetDetail("indexed-prog")
			return ok &&
				cur.ScrapeState == welcome.DetailScraping &&
				cur.Overview == fast.detail.Overview &&
				cur.BackdropKey == fast.detail.BackdropURL &&
				len(cur.CastMembers) == 1 &&
				len(cur.Seasons) == 1 &&
				cur.Seasons[0].Episodes[0].StillKey == fast.season.Episodes[0].StillURL
		})

		// Release slow provider and verify Batch 2 merges Douban rating and settles to DetailScraped.
		close(slow.release)
		waitForPlugin(t, "batch 2 final merged scrape", func() bool {
			cur, ok := b.GetDetail("indexed-prog")
			if !ok || cur.ScrapeState != welcome.DetailScraped {
				return false
			}
			return slices.ContainsFunc(cur.Ratings, func(r welcome.MediaRating) bool {
				return r.Source == library.DoubanID && r.Value == 9.1
			})
		})
	})

	t.Run("catalog detail shows fast provider metadata while slow provider is still running", func(t *testing.T) {
		fast := &progressiveFastProvider{
			id: library.TMDBID,
			detail: library.ScrapeDetail{
				ScrapeCandidate: library.ScrapeCandidate{
					ExternalID: "9002",
					Title:      "人生一串",
					Year:       2018,
					Overview:   "Fast TMDB catalog overview.",
					PosterURL:  "https://image.tmdb.org/t/p/original/cat-poster.jpg",
				},
				BackdropURL: "https://image.tmdb.org/t/p/original/cat-bg.jpg",
				Rating:      8.6,
				ExternalIDs: map[string]string{"imdb": "tt9990002"},
				CastMembers: []library.CastMember{{Name: "Host A", Role: "cast"}},
			},
			season: library.ScrapeSeason{
				Episodes: []library.ScrapeEpisode{{
					Episode:  1,
					Title:    "人间烟火",
					Overview: "Episode 1 synopsis.",
					AirDate:  "2025-01-01",
					StillURL: "https://image.tmdb.org/t/p/original/cat-ep1.jpg",
				}},
			},
		}
		slow := &progressiveGatedProvider{
			id:      library.OMDbID,
			started: make(chan struct{}, 2),
			release: make(chan struct{}),
			detail: library.ScrapeDetail{
				ScrapeCandidate: library.ScrapeCandidate{
					ExternalID: "tt9990002",
					Title:      "人生一串",
					Year:       2025,
				},
				Ratings: []library.MediaRating{{Source: "imdb", Value: 8.9, Scale: 10}},
			},
		}

		b, source := enrichmentCatalog(t, fast, slow)
		id := library.CatalogItemID(source, "show")

		page, err := b.CatalogDetail(t.Context(), id, "", "", false)
		checkPluginE2E(t, err)

		waitForPluginSignal(t, "slow catalog provider started", slow.started)

		// Batch 1 preview from fast provider must ALREADY project onto CatalogDetailWithProgress while scraping.
		waitForPlugin(t, "catalog batch 1 preview", func() bool {
			cur := b.CatalogDetailWithProgress(&page.Detail)
			return cur.ScrapeState == welcome.DetailScraping &&
				cur.Overview == fast.detail.Overview &&
				len(cur.CastMembers) == 1 &&
				cur.BackdropKey == fast.detail.BackdropURL
		})

		close(slow.release)
		waitForPlugin(t, "catalog batch 2 finalized", func() bool {
			cur := b.CatalogDetailWithProgress(&page.Detail)
			if cur.ScrapeState != welcome.DetailScraped {
				return false
			}
			return slices.ContainsFunc(cur.Ratings, func(r welcome.MediaRating) bool {
				return r.Source == "imdb" && r.Value == 8.9
			})
		})
	})
}

func TestDiscoverDetailRoutesNotifiesProgressivelyPerPage(t *testing.T) {
	const pluginID = "org.example.progressive-routes"
	dir := t.TempDir()
	installV2(t, dir, pluginID, false, map[string]any{
		"permissions": []string{"beeplayer-source"},
	}, `
beeplayer.vfs.registerProvider({
 id:"catalog", name:"Paged Routes", multiInstance:true, scan:false, scrape:false,
 library:{catalog:{version:1,categories:["series"]}},
 list:()=>[], stat:path=>({path}), resolveStream:path=>({direct:true,url:"https://example.org/"+path}),
 queryCatalog:()=>({items:[{id:"s1",title:"Paged Show",year:2025,mediaKind:"series"}]}),
 searchCatalog:()=>({items:[{id:"s1",title:"Paged Show",year:2025,mediaKind:"series"}]}),
 async getCatalogDetail(r) {
   if (!r.cursor) {
     return {
       card:{id:"s1",title:"Paged Show",year:2025,mediaKind:"series"},
       episodes:[{path:"ep-1",season:1,episode:1,name:"Ep 1"}],
       nextCursor:"page-2"
     };
   }
   await new Promise(res => setTimeout(res, 120));
   return {
     card:{id:"s1",title:"Paged Show",year:2025,mediaKind:"series"},
     episodes:[{path:"ep-2",season:1,episode:2,name:"Ep 2"}]
   };
 }
});`)
	a := v2App(t, dir, pluginID)
	disableV2BuiltinMetadata(t, a)
	ctx := t.Context()
	_, err := a.AddVFSSource(ctx, welcome.SourceConfig{Name: "Paged Routes", Kind: welcome.SourcePlugin, PluginID: pluginID, ProviderKey: "catalog"})
	checkPluginE2E(t, err)
	checkPluginE2E(t, a.LibraryDB.PutMediaItem(ctx, library.MediaItem{ID: "local-paged", Kind: "series", Title: "Paged Show", Year: 2025}))
	checkPluginE2E(t, a.LibraryDB.PutEpisode(ctx, library.Episode{ID: "local-ep-1", SeriesID: "local-paged", SeasonNum: 1, EpisodeNum: 1, Title: "Ep 1"}))

	b := welcomeLibrary{welcomeBridge{app: a}}
	sawBatch1BeforeBatch2 := false
	done := make(chan struct{})
	unsub := b.Subscribe(func() {
		d, ok := b.GetDetail("local-paged")
		if !ok || len(d.Seasons) == 0 {
			return
		}
		eps := d.Seasons[0].Episodes
		if len(eps) == 1 && len(eps[0].Versions) > 0 {
			sawBatch1BeforeBatch2 = true
		}
	})
	defer unsub()

	go func() {
		b.DiscoverIndexedDetailRoutes(ctx, "local-paged", 1)
		close(done)
	}()

	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("DiscoverIndexedDetailRoutes timed out")
	}
	if !sawBatch1BeforeBatch2 {
		t.Fatal("expected UI notification with Batch 1 route before Page 2 completed")
	}
	d, ok := b.GetDetail("local-paged")
	if !ok || len(d.Seasons) == 0 || len(d.Seasons[0].Episodes) != 2 {
		t.Fatalf("expected 2 episodes after full progressive route discovery, got %+v", d)
	}
}

func TestDetailScrapeRequestHealsLegacyPortraitlessCast(t *testing.T) {
	now := time.Now()
	makeReq := func(cast []library.CastMember) detailScrapeRequest {
		meta := library.MediaMetadata{
			ScrapeLanguage: "zh-CN",
			LocalizedMerge: true,
			ScrapedAt:      now.UnixMicro(),
			CastMembers:    cast,
		}
		row := library.MediaItem{
			ID:              "movie-1",
			Kind:            "movie",
			Title:           "黑色五叶草",
			Overview:        "魔法世界的热血冒险故事。",
			PosterKey:       "https://img.doubanio.com/poster.jpg",
			BackdropKey:     "https://img.doubanio.com/backdrop.jpg",
			ExternalIDsJSON: `{"douban":"27063402"}`,
			MetadataJSON:    library.EncodeMediaMetadata(meta),
			UpdatedAt:       now,
		}
		idx := welcomeLibraryIndex{}
		dm := idx.libraryDetailMetadata([]detailMatch{{row: row, meta: meta, ids: map[string]string{"douban": "27063402"}}}, false)
		return detailScrapeRequest{
			id:       row.ID,
			language: "zh-CN",
			saved:    library.Work{ID: "work-1", Item: row, UpdatedAt: now},
			metadata: dm,
		}
	}

	legacy := makeReq([]library.CastMember{{Name: "梶原岳人", Role: "Actor"}})
	if legacy.metadata.header.CastMembers[0].Role != "cast" {
		t.Fatalf("expected display projection to normalize legacy Actor role to cast, got %+v", legacy.metadata.header.CastMembers)
	}
	if legacy.covered() {
		t.Fatal("expected legacy portrait-less Actor item to NOT be covered so it triggers one-time portrait healing")
	}

	healed := makeReq([]library.CastMember{{Name: "梶原岳人", Role: "cast"}})
	if !healed.covered() {
		t.Fatal("expected normalized cast item to be covered without repeated re-scrapes")
	}

	withPortrait := makeReq([]library.CastMember{{Name: "梶原岳人", Role: "Actor", ProfileURL: "https://img2.doubanio.com/asta.jpg"}})
	if !withPortrait.covered() {
		t.Fatal("expected item that already has portraits to remain covered")
	}
}

func TestCatalogMoviePreEnrichmentOverlapsSlowDetail(t *testing.T) {
	const pluginID = "org.example.slow-movie-detail"
	dir := t.TempDir()
	installV2(t, dir, pluginID, false, map[string]any{
		"permissions": []string{"beeplayer-source"},
	}, `
beeplayer.vfs.registerProvider({
 id:"catalog", name:"Slow Movie", multiInstance:true, scan:false, scrape:false,
 library:{catalog:{version:1,categories:["movies"]}},
 list:()=>[], stat:path=>({path}), resolveStream:path=>({direct:true,url:"https://example.org/"+path}),
 queryCatalog:()=>({items:[{id:"m1",title:"沙丘3",year:2026,mediaKind:"movie",externalIds:{douban:"36787273"}}]}),
 async getCatalogDetail(r) {
   await new Promise(res => setTimeout(res, 450));
   return {
     card:{id:"m1",title:"沙丘3",year:2026,mediaKind:"movie",externalIds:{douban:"36787273"}},
     episodes:[{path:"m1/main",name:"正片"}]
   };
 }
});`)
	a := v2App(t, dir, pluginID)
	disableV2BuiltinMetadata(t, a)
	ctx := t.Context()
	src, err := a.AddVFSSource(ctx, welcome.SourceConfig{Name: "Slow Movie", Kind: welcome.SourcePlugin, PluginID: pluginID, ProviderKey: "catalog"})
	checkPluginE2E(t, err)

	fastDouban := &progressiveFastProvider{
		id: library.DoubanID,
		detail: library.ScrapeDetail{
			ScrapeCandidate: library.ScrapeCandidate{
				ExternalID: "36787273",
				Title:      "沙丘3",
				Year:       2026,
				Overview:   "保罗·厄崔迪统治帝国的史诗终章。",
				PosterURL:  "https://img9.doubanio.com/view/photo/l/public/p1.jpg",
			},
			BackdropURL: "https://img3.doubanio.com/view/photo/l/public/bg.jpg",
			CastMembers: []library.CastMember{{Name: "提莫西·查拉梅", Character: "保罗", Role: "cast", ProfileURL: "https://img2.doubanio.com/view/personage/m/public/p1.jpg"}},
		},
	}
	checkPluginE2E(t, a.Library.Scrapers.RegisterProvider(fastDouban))

	b := welcomeLibrary{welcomeBridge{app: a}}
	page, err := b.CatalogPage(ctx, src.ID, vfs.CatalogQueryRequest{Category: "movies"}, false)
	checkPluginE2E(t, err)
	id := page.Items[0].ID

	detailDone := make(chan error, 1)
	go func() {
		_, err := b.CatalogDetail(ctx, id, "", "", false)
		detailDone <- err
	}()

	// Movie metadata must finish scraping and appear on GetDetail BEFORE the 450ms plugin detail returns.
	waitForPlugin(t, "movie metadata enriched before slow GetCatalogDetail returned", func() bool {
		select {
		case err := <-detailDone:
			t.Fatalf("GetCatalogDetail finished before pre-enrichment completed (err=%v)", err)
		default:
		}
		d, ok := b.GetDetail(id)
		return ok && d.Overview == fastDouban.detail.Overview && len(d.CastMembers) == 1
	})

	select {
	case err := <-detailDone:
		checkPluginE2E(t, err)
	case <-time.After(5 * time.Second):
		t.Fatal("CatalogDetail timed out")
	}
}
