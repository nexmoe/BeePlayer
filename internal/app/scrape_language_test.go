package app

import (
	"context"
	"sync/atomic"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/library"
	"github.com/nexmoe/BeePlayer/internal/ui/welcome"
	"github.com/nexmoe/BeePlayer/internal/vfs"
)

func TestScrapeUILanguageFollowsSystem(t *testing.T) {
	tt := ui.NewTester(func() {}, 402, 874)
	defer tt.Close()
	defer tt.SetLocale("")
	a := newV2App(t, t.TempDir())
	checkPluginE2E(t, a.Config.Set(config.KeyAppLanguage, "system"))
	for _, tc := range []struct{ locale, want string }{
		{"en-US", "en-US"}, {"zh-Hans-CN", "zh-CN"}, {"ja-JP", "ja-JP"}, {"ko-KR", "ko-KR"},
	} {
		tt.SetLocale(tc.locale)
		if got := a.scrapeLanguage(); got != tc.want {
			t.Errorf("system %q sent %q, want %q", tc.locale, got, tc.want)
		}
	}
}

func TestCatalogUILanguage(t *testing.T) {
	b, src := enrichmentCatalog(t, catalogFilmProvider(library.BangumiID))
	ctx := t.Context()
	checkPluginE2E(t, b.app.Config.Set(config.KeyAppLanguage, "zh-Hans-CN"))
	if got := b.app.scrapeLanguage(); got != "zh-CN" {
		t.Errorf("unexpected scraper locale %s", got)
	}
	checkPluginE2E(t, b.app.Config.Set(config.KeyAppLanguage, "zh-Hans"))
	id := library.CatalogItemID(src, "film")
	meta := library.MediaMetadata{ScrapeLanguage: "en-US", CastMembers: []library.CastMember{{Name: "Cast"}}}
	row := library.MediaItem{ID: "indexed", Kind: "movie", Title: "City", Year: 2024, Overview: "Old English overview", PosterKey: "https://example.org/p.jpg", BackdropKey: "https://example.org/b.jpg", MetadataJSON: library.EncodeMediaMetadata(meta), ExternalIDsJSON: `{"imdb":"tt888"}`}
	checkPluginE2E(t, b.app.LibraryDB.PutMediaItem(ctx, row))
	page, err := b.CatalogDetail(ctx, id, "", "", false)
	checkPluginE2E(t, err)
	if page.Detail.ScrapeState != welcome.DetailScraping && page.Detail.ScrapeState != welcome.DetailScraped && page.Detail.Overview != "电影简介" {
		t.Fatalf("complete English index blocked Chinese request, state %v overview %q", page.Detail.ScrapeState, page.Detail.Overview)
	}
	waitForPlugin(t, "Chinese catalog text", func() bool {
		d, ok := b.GetDetail(id)
		return ok && d.Overview == "电影简介"
	})
	old := page.Detail
	old.Overview = "Old English overview"
	d := b.CatalogDetailWithProgress(&old)
	if d.Overview != "电影简介" {
		t.Errorf("open page stayed in old language %q", d.Overview)
	}
}

func TestCatalogUILanguageProjection(t *testing.T) {
	w := library.Work{ID: "work", Item: library.MediaItem{Kind: "series", Title: "夜车", Overview: "中文简介", MetadataJSON: library.EncodeMediaMetadata(library.MediaMetadata{ScrapeLanguage: "zh-CN", Seasons: map[int]library.SeasonMetadata{1: {Overview: "第一季简介"}}})}, Episodes: []library.Episode{{SeasonNum: 1, EpisodeNum: 1, Title: "相遇", Overview: "第一集简介"}}}
	entry := projectCatalogWork(catalogView{record: library.CatalogRecord{Card: vfs.CatalogCard{MediaKind: "series"}}}, w)
	d := welcome.MediaDetail{MediaCard: welcome.MediaCard{Kind: welcome.MediaSeries, Title: "Night Train"}, Overview: "Synopsis", Seasons: []welcome.Season{{Number: 1, Overview: "Season one", Episodes: []welcome.Episode{{EpisodeNum: 1, Title: "Meeting", Overview: "Episode one"}}}}}
	entry.apply(&d)
	if d.Title != "夜车" || d.Overview != "中文简介" || d.Seasons[0].Overview != "第一季简介" || d.Seasons[0].Episodes[0].Title != "相遇" || d.Seasons[0].Episodes[0].Overview != "第一集简介" {
		t.Fatalf("English fields still won: %s %s %s %s", d.Title, d.Overview, d.Seasons[0].Overview, d.Seasons[0].Episodes[0].Title)
	}
}

func TestCatalogEnglishCreditsReplaceCatalogFallback(t *testing.T) {
	sourceCast := []welcome.CastMember{
		{Name: "约翰·史密斯", ProfileKey: "catalog/portrait"},
	}
	meta := library.MediaMetadata{ScrapeLanguage: "en-US", Seasons: map[int]library.SeasonMetadata{2: {
		Directors: []string{"Jane Doe"}, Cast: []string{"John Smith"},
		CastMembers: []library.CastMember{{Name: "John Smith", Character: "Conductor", ProfileURL: "provider/portrait"}},
	}}}
	work := library.Work{ID: "work", Item: library.MediaItem{
		Kind: "series", Title: "Night Train", MetadataJSON: library.EncodeMediaMetadata(meta),
	}}
	entry := projectCatalogWork(catalogView{}, work)
	detail := welcome.MediaDetail{MediaCard: welcome.MediaCard{Kind: welcome.MediaSeries, Title: "Night Train"},
		Seasons: []welcome.Season{{Number: 2, Directors: []string{"简·多伊"}, Cast: []string{"约翰·史密斯"}, CastMembers: sourceCast}}}
	entry.apply(&detail)
	season := detail.Seasons[0]
	if len(season.CastMembers) != 1 || season.CastMembers[0].Name != "John Smith" || season.CastMembers[0].Character != "Conductor" ||
		season.CastMembers[0].ProfileKey != "provider/portrait" || len(season.Cast) != 1 || season.Cast[0] != "John Smith" ||
		len(season.Directors) != 1 || season.Directors[0] != "Jane Doe" {
		t.Fatalf("detail retained fallback credits: %+v", season)
	}
	if sourceCast[0].Name != "约翰·史密斯" {
		t.Fatal("projection changed the cached catalog credits")
	}
}

func TestCatalogUILanguageRequests(t *testing.T) {
	dir := t.TempDir()
	const id = "org.example.locale"
	installV2(t, dir, id, false, map[string]any{"permissions": []string{"beeplayer-source"}}, `
	const card = r => ({id:"item",title:r.language==="zh-CN"?"夜车":"Night Train",year:2016,mediaKind:"movie",overview:r.language});
	beeplayer.vfs.registerProvider({
		id:"art", name:"Art", scan:false, scrape:false, multiInstance:true,
		library:{catalog:{version:1,categories:["movies"]}},
		list:()=>[], stat:path=>({path}),
		resolveStream:path=>({direct:true,url:"https://example.org/play.mp4"}),
		queryCatalog:r=>({items:[card(r)]}),
		getCatalogDetail:r=>({card:card(r),episodes:[{name:r.language,path:"film/main"}]})
	});`)
	a := v2App(t, dir, id)
	disableV2BuiltinMetadata(t, a)
	ctx := t.Context()
	src, err := a.AddVFSSource(ctx, welcome.SourceConfig{Kind: welcome.SourcePlugin, PluginID: id, ProviderKey: "art"})
	checkPluginE2E(t, err)
	b := welcomeLibrary{welcomeBridge{app: a}}
	for _, tc := range []struct{ choice, tag, title string }{{"en", "en-US", "Night Train"}, {"zh-Hans-CN", "zh-CN", "夜车"}, {"en", "en-US", "Night Train"}, {"zh-Hans", "zh-CN", "夜车"}} {
		checkPluginE2E(t, a.Config.Set(config.KeyAppLanguage, tc.choice))
		p, err := b.CatalogPage(ctx, src.ID, vfs.CatalogQueryRequest{}, false)
		checkPluginE2E(t, err)
		if len(p.Items) != 1 || p.Items[0].Title != tc.title || p.Items[0].Overview != tc.tag {
			t.Fatalf("%s list: %+v", tc.choice, p.Items)
		}
		page, err := b.CatalogDetail(ctx, p.Items[0].ID, "", "", false)
		checkPluginE2E(t, err)
		if page.Detail.Title != tc.title || page.Detail.Overview != tc.tag {
			t.Fatalf("%s detail returned %q, %q", tc.choice, page.Detail.Title, page.Detail.Overview)
		}
	}
}

type localizedFilmProvider struct {
	catalogFilmProvider
	details atomic.Int32
}

func (p *localizedFilmProvider) GetDetail(ctx context.Context, r library.DetailRequest) (library.ScrapeDetail, error) {
	p.details.Add(1)
	d, err := p.catalogFilmProvider.GetDetail(ctx, r)
	d.Title, d.OriginalTitle = "都市", "City"
	if r.Language == "en-US" {
		d.Title, d.Overview = "City", "City synopsis"
	}
	return d, err
}

func TestCatalogUILanguageManualMatch(t *testing.T) {
	p := &localizedFilmProvider{catalogFilmProvider: library.BangumiID}
	b, src := enrichmentCatalog(t, p)
	ctx := t.Context()
	id := library.CatalogItemID(src, "film")
	checkPluginE2E(t, b.app.Config.Set(config.KeyAppLanguage, "en"))
	checkPluginE2E(t, b.applyCatalogRematch(ctx, id, p.ID(), "88", false))
	checkPluginE2E(t, b.app.Config.Set(config.KeyAppLanguage, "zh-Hans"))
	_, err := b.CatalogDetail(ctx, id, "", "", false)
	checkPluginE2E(t, err)
	waitForPlugin(t, "Chinese translation for unlocked selection", func() bool {
		w, err := b.app.LibraryDB.GetWork(ctx, id)
		if err != nil {
			return false
		}
		meta := library.DecodeMediaMetadata(w.Item.MetadataJSON)
		return meta.ManualMatch && meta.ManualExternalID == "88" && meta.ScrapeLanguage == "zh-CN" && w.Item.Title == "都市" && w.Item.Overview == "电影简介"
	})
	if _, ok := b.CachedCatalogDetail(ctx, id, 0, ""); !ok {
		t.Fatal("missing localized cache")
	}
	if n := p.details.Load(); n != 2 {
		t.Errorf("got %d detail requests, expected one per language", n)
	}
}

func TestCatalogUILanguageIndexed(t *testing.T) {
	p := &localizedFilmProvider{catalogFilmProvider: library.BangumiID}
	b, _ := enrichmentCatalog(t, p)
	ctx := t.Context()
	checkPluginE2E(t, b.app.Config.Set(config.KeyAppLanguage, "zh-Hans"))
	row := library.MediaItem{ID: "indexed", Kind: "movie", Title: "City", Year: 2024, Overview: "English synopsis", MetadataJSON: library.EncodeMediaMetadata(library.MediaMetadata{ScrapeLanguage: "en-US"}), ExternalIDsJSON: `{"bangumi":"88"}`}
	checkPluginE2E(t, b.app.LibraryDB.PutMediaItem(ctx, row))
	d, ok := b.GetDetail(row.ID)
	if !ok {
		t.Fatal("missing indexed movie")
	}
	b.EnrichOnOpen(d)
	waitForPlugin(t, "indexed translation after locale change", func() bool {
		d, ok := b.GetDetail(row.ID)
		return ok && d.Title == "都市" && d.Overview == "电影简介"
	})
}
