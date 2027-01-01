package app

import (
	"context"
	"encoding/json"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/library"
	"github.com/nexmoe/BeePlayer/internal/player"
	"github.com/nexmoe/BeePlayer/internal/ui/welcome"
	"github.com/nexmoe/BeePlayer/internal/vfs"
)

const catalogTestID = "org.example.two-catalogs"

func TestOpenCatalogDetailFollowsPlaybackProgress(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	installTestCatalog(t, dir)
	a := v2App(t, dir, catalogTestID)
	a.media.welcomeIndex.setAsyncMode(true)
	src := addCatalog(t, a, "both", "Playback Progress")
	lib := welcomeLibrary{welcomeBridge{app: a}}
	page, err := lib.CatalogPage(ctx, src.ID, vfs.CatalogQueryRequest{Category: "series"}, false)
	checkPluginE2E(t, err)
	card := page.Items[0]

	w := a.newWelcomeWindow("test")
	view := ui.NewTester(w.View(), 1440, 980)
	defer view.Close()
	w.OpenDetail(card.ID)
	hasText := func(label string) func() bool {
		return func() bool {
			view.Frame()
			return view.HasText(label)
		}
	}
	waitForPlugin(t, "episode pagination", hasText("More episodes"))
	loaded, ok := lib.catalogView(card.ID)
	if !ok || len(loaded.episodes) != 1 {
		t.Fatal("missing first episode page")
	}
	// The player fetches episode pages independently of the open detail.
	episodes := a.playlistEpisodes(ctx, loaded)
	if len(episodes) != 2 {
		t.Fatal("missing second episode in the player queue")
	}
	// The outgoing episode's worker can finish its SQLite write after the next episode starts.
	now := time.Now()
	for i, checkpoint := range []player.TrackedProgress{
		{Position: 15, Duration: 90, Started: true, RecordedAt: now},
		{Position: 90, Duration: 90, Watched: true, Final: true, RecordedAt: now.Add(-time.Second)},
	} {
		ep := episodes[1-i]
		origin := mediaOrigin{key: library.MediaFileID(src.ID, ep.Path), catalog: &library.CatalogPlayback{Record: loaded.record, Episode: ep}}
		checkPluginE2E(t, a.writeMediaProgress(ctx, origin, checkpoint))
	}
	waitForPlugin(t, "both playback checkpoints in the library snapshot", func() bool {
		progress := lib.indexPtr().progress
		return progress[library.MediaFileID(src.ID, episodes[0].Path)].Watched &&
			progress[library.MediaFileID(src.ID, episodes[1].Path)].PositionSec == 15
	})
	resume := i18n.Tf("welcome.detail.resumeEpisode", map[string]any{"season": 1, "episode": 2, "time": "00:15"})
	waitForPlugin(t, "resume action before loading the second page", hasText(resume))
	var played string
	w.OnOpenURL = func(raw string) { played = raw }
	checkPluginE2E(t, view.Click(resume))
	if want := catalogPlayURL(card.ID, src.ID, "catalog/ep-2", ""); played != want {
		t.Fatalf("resume opens %q, want %q", played, want)
	}
	checkPluginE2E(t, view.Click("More episodes"))
	waitForPlugin(t, "second episode", hasText("Two"))

	// The open detail retains its loaded pages even if the shared cache evicts them.
	a.media.catalog.clear()
	origin := mediaOrigin{key: library.MediaFileID(src.ID, episodes[1].Path)}
	checkPluginE2E(t, a.writeMediaProgress(ctx, origin, player.TrackedProgress{Position: 25, Duration: 90, Paused: true}))
	resume = i18n.Tf("welcome.detail.resumeEpisode", map[string]any{"season": 1, "episode": 2, "time": "00:25"})
	waitForPlugin(t, "updated resume action after cache eviction", hasText(resume))
}

func installTestCatalog(t *testing.T, dir string) {
	t.Helper()
	installV2(t, dir, catalogTestID, false, map[string]any{"permissions": []string{"beeplayer-source", "network-request", "ui-slots", "ui-modify"}, "allowedDomains": []string{"example.org"}}, `
 globalThis.counts={scans:0,details:0,streams:0,removed:""};
 function provider(id){
  const card=c=>({id:"item:with:colons",mediaKind:"series",title:c.config.name||id,artworkUrl:"https://example.org/cover?secret=bad",categories:["animation"],filters:{route:["North","South"]},externalIds:{tmdb:"9"}});
  const page=(r,c)=>({items:[card(c),{id:"bad",mediaKind:"video",title:"bad",rating:20}],nextCursor:String(Number(r.cursor||0)+1),facets:{genres:["冒险"]}});
  const p={id,name:id,multiInstance:id!=="single",scan:false,scrape:false,configSchema:{fields:[{key:"name",type:"text",label:"Name"}]},
   library:{catalog:{version:1,categories:["series","category:animation"],sorts:["year",{id:"sort:hot",label:"热门"}]},
    playbackSourceFilter:"route",categories:[{id:"animation",label:"动画"}],filters:[{id:"route",label:"线路"}],
    layout:{preset:"minimal",slots:{"welcome.library.tabs":[{id:"anime",label:"动漫",kind:"insert",category:"category:animation",sharedKey:"anime"}]}}},
   list:()=>{counts.scans++;throw Error("must never scan the catalog")},stat:path=>({path}),
   resolveStream:(path,c)=>{counts.streams++; return {direct:true,url:"https://example.org/"+(c.playbackSource||"automatic")+".mp4?sig=temporary"}},
   getCatalogDetail:async(r,c)=>{counts.details++;let second=!!r.cursor||r.anchorPath==="catalog/ep-2";
    return {card:card(c),episodes:[{name:"invalid",path:"https://bad/1?token=foo"},{name:second?"Two":"One",path:second?"catalog/ep-2":"catalog/ep-1",season:1,episode:second?2:1,sources:["North","South"]}],nextCursor:second?"":"second"}},
   onDelete:c=>{counts.removed=id},
  };
  if(id!=="search")p.queryCatalog=page;
  if(id!=="browse")p.searchCatalog=(r,c)=>{if(!r.query||!c.sourceId)throw Error("missing request");return page(r,c)};
  if(id==="hybrid")p.listForScan=()=>[{name:"Port",path:"port",mediaKind:"movie",catalogId:"item:with:colons"}];
  beeplayer.vfs.registerProvider(p);
 }
 ["single","both","browse","search","hybrid"].forEach(provider);
 `)
}
func addCatalog(t *testing.T, a *Application, key, title string) library.Source {
	t.Helper()
	row, err := a.AddVFSSource(t.Context(), welcome.SourceConfig{Kind: welcome.SourcePlugin, PluginID: catalogTestID, ProviderKey: key, PluginFields: map[string]string{"name": title}})
	checkPluginE2E(t, err)
	return row
}

func TestOnlineCatalog(t *testing.T) {
	dir := t.TempDir()
	installTestCatalog(t, dir)
	var savedID, source string
	t.Run("browse and persist a single play", func(t *testing.T) {
		ctx := t.Context()
		a := v2App(t, dir, catalogTestID)
		lib := welcomeLibrary{welcomeBridge{app: a}}
		if _, err := a.AddVFSSource(ctx, welcome.SourceConfig{Kind: welcome.SourcePlugin, PluginID: catalogTestID}); err == nil {
			t.Fatal("ambiguous legacy provider")
		}
		single := addCatalog(t, a, "single", "single-config")
		first := addCatalog(t, a, "both", "海贼王")
		second := addCatalog(t, a, "both", "第二账号")
		browse := addCatalog(t, a, "browse", "browse")
		search := addCatalog(t, a, "search", "search")
		if len(lib.CatalogSources()) != 5 {
			t.Fatalf("active subscriptions: %+v", lib.CatalogSources())
		}
		for _, s := range []library.Source{single, first, second, browse, search} {
			_, err := a.ScanSource(ctx, s.ID)
			checkPluginE2E(t, err)
		}
		_ = a.ScanAllSources(ctx)
		req := vfs.CatalogQueryRequest{Category: "category:animation", Query: "海贼王", Sort: "sort:hot"}
		if _, err := lib.CatalogPage(ctx, browse.ID, req, false); err == nil {
			t.Fatal("browse-only received search")
		}
		if _, err := lib.CatalogPage(ctx, search.ID, vfs.CatalogQueryRequest{}, false); err == nil {
			t.Fatal("search-only received browse")
		}
		for _, c := range []struct {
			row   library.Source
			title string
		}{{first, "海贼王"}, {second, "第二账号"}, {single, "single-config"}} {
			page, err := lib.CatalogPage(ctx, c.row.ID, req, false)
			checkPluginE2E(t, err)
			if len(page.Items) != 1 || page.Items[0].Title != c.title || page.Items[0].ID == savedID {
				t.Fatalf("incorrect page: %+v", page)
			}
			if c.row.ID == first.ID {
				source = first.ID
				savedID = page.Items[0].ID
			}
		}
		preview, ok := lib.GetDetail(savedID)
		if !ok {
			t.Fatal("missing header")
		}
		a.media.catalog.clear()
		lib.RestoreCatalogHeader(preview.MediaCard)
		if _, ok := lib.GetDetail(savedID); !ok {
			t.Fatal("evicted card cannot be opened")
		}
		for i := 0; i < 100; i++ {
			req.Cursor = strconv.Itoa(i)
			page, err := lib.CatalogPage(ctx, source, req, false)
			checkPluginE2E(t, err)
			if len(page.Items) != 1 || page.NextCursor != strconv.Itoa(i+1) {
				t.Fatal(page)
			}
		}
		d, err := lib.CatalogDetail(ctx, savedID, "", "", false)
		checkPluginE2E(t, err)
		if d.NextCursor != "second" || d.Detail.EpisodeCount != 1 {
			t.Fatal(d)
		}
		d, err = lib.CatalogDetail(ctx, savedID, d.NextCursor, "", false)
		checkPluginE2E(t, err)
		if d.Detail.EpisodeCount != 2 || len(d.Detail.Seasons) != 1 {
			t.Fatal(d)
		}
		c, err := a.LibraryDB.ReadCatalog(ctx)
		checkPluginE2E(t, err)
		if len(c.Items)+len(c.Files)+len(c.Episodes)+len(c.Progress)+len(c.Favorites) != 0 {
			t.Fatal("browse wrote media records")
		}
		v, err := a.Plugins.GlobalInstance(catalogTestID).Eval("counts.scans+counts.streams")
		checkPluginE2E(t, err)
		if v != int64(0) {
			t.Fatal("unexpected scan/resolve", v)
		}
		on, err := lib.ToggleFavorite(savedID)
		checkPluginE2E(t, err)
		if !on || len(lib.ListMedia(welcome.MediaSeries, true)) != 1 {
			t.Fatal("missing favorite")
		}
		ep := d.Detail.Seasons[0].Episodes[1]
		if len(ep.Versions) != 2 {
			t.Fatal(ep)
		}
		u, err := url.Parse(ep.Versions[1].PlayURL)
		checkPluginE2E(t, err)
		playback, err := a.catalogPlaybackContext(ctx, u)
		checkPluginE2E(t, err)
		file := library.MediaFile{SourceID: source, Path: ep.RemotePath}
		media, err := a.buildTrackedMedia(playback, file)
		checkPluginE2E(t, err)
		if !strings.Contains(media.URL, "/South.mp4") {
			media.Close()
			t.Fatal("wrong pinned route")
		}
		media.Progress(player.TrackedProgress{Duration: 90, Position: 15, Final: true})
		media.Close()
		until := time.Now().Add(3 * time.Second)
		for {
			if p, e := a.LibraryDB.GetWatchProgress(ctx, ep.ID); e == nil && p.PositionSec == 15 {
				break
			}
			if time.Now().After(until) {
				t.Fatal("missing episode progress")
			}
			time.Sleep(time.Millisecond * 10)
		}
		records, err := a.LibraryDB.PersonalCatalog(ctx)
		checkPluginE2E(t, err)
		data, _ := json.Marshal(records)
		if len(records.Items) != 1 || len(records.Plays) != 1 || strings.Contains(string(data), "secret=") || strings.Contains(string(data), "temporary") || strings.Contains(string(data), "South") {
			t.Fatal(string(data))
		}
		checkPluginE2E(t, a.DeleteVFSSource(ctx, search.ID))
		v, err = a.Plugins.GlobalInstance(catalogTestID).Eval("counts.removed")
		checkPluginE2E(t, err)
		if v != "search" {
			t.Fatal("wrong delete callback", v)
		}
	})
	t.Run("restart and resume same episode", func(t *testing.T) {
		a := v2App(t, dir, catalogTestID)
		ctx := t.Context()
		lib := welcomeLibrary{welcomeBridge{app: a}}
		checkPluginE2E(t, a.ensureMediaPlatform())
		_, err := a.sourceProvider(ctx, source)
		checkPluginE2E(t, err)
		d, ok := lib.GetDetail(savedID)
		if !ok || !d.Favorite || d.RemotePath != "catalog/ep-2" || d.Position != 15*time.Second {
			t.Fatalf("restored detail: %+v", d)
		}
		if recent := lib.ContinueWatching(); !slices.ContainsFunc(recent, func(it welcome.ContinueItem) bool { return it.MediaID == savedID && it.EpisodeNum == 2 }) {
			t.Fatal(recent)
		}
		full, err := lib.CatalogDetail(ctx, savedID, "", d.RemotePath, false)
		checkPluginE2E(t, err)
		if full.Detail.EpisodeCount != 1 || full.Detail.Seasons[0].Episodes[0].EpisodeNum != 2 {
			t.Fatal(full)
		}
		checkPluginE2E(t, a.Plugins.Disable(catalogTestID))
		if len(lib.CatalogSources()) != 0 {
			t.Fatal("disabled source still visible")
		}
		if d, ok := lib.GetDetail(savedID); !ok || !d.Favorite || d.PlayURL != "" {
			t.Fatal("offline favorite lost", d)
		}
	})
}

func TestHybridCatalog(t *testing.T) {
	dir := t.TempDir()
	installTestCatalog(t, dir)
	a := v2App(t, dir, catalogTestID)
	lib := welcomeLibrary{welcomeBridge{app: a}}
	row := addCatalog(t, a, "hybrid", "Port")
	p, err := lib.CatalogPage(t.Context(), row.ID, vfs.CatalogQueryRequest{}, false)
	checkPluginE2E(t, err)
	id := p.Items[0].ID
	_, err = lib.ToggleFavorite(id)
	checkPluginE2E(t, err)
	_, err = a.ScanSource(t.Context(), row.ID)
	checkPluginE2E(t, err)
	cards := lib.ListMedia(welcome.MediaAll, true)
	if len(cards) != 1 || cards[0].ID == id || cards[0].CatalogID != id {
		t.Fatal(cards)
	}
	off, err := lib.ToggleFavorite(id)
	if off || err != nil {
		t.Fatal("duplicate favorite", err)
	}
}

func TestOnlineCatalogPluginPackages(t *testing.T) {
	root := os.Getenv("BEEPLAYER_TEST_CATALOG_PACKAGES")
	if root == "" {
		t.Skip("set BEEPLAYER_TEST_CATALOG_PACKAGES to a directory of packaged protocol plugins")
	}
	for _, key := range []string{"openstream", "applecms", "drpy", "iptv", "opencinema"} {
		t.Run(key, func(t *testing.T) { testCatalogPackage(t, root, key) })
	}
}

func testCatalogPackage(t *testing.T, root, key string) {
	a := v2App(t, t.TempDir())
	id := "org.beeplayer." + key
	version := "1.0.0"
	if key == "openstream" {
		version = "2.0.0"
	}
	installed, err := a.Plugins.InstallPackage(filepath.Join(root, id+"-"+version+".beeplugin"))
	checkPluginE2E(t, err)
	checkPluginE2E(t, a.Plugins.Enable(installed.Manifest.Identifier))
	ctx := t.Context()
	testPackagedCatalog(t, ctx, a, id, key)
}

func testPackagedCatalog(t *testing.T, ctx context.Context, a *Application, id, key string) {
	t.Helper()
	inst := a.Plugins.GlobalInstance(id)
	if inst == nil {
		t.Fatal("missing plugin instance")
	}
	_, err := inst.Eval(`globalThis.testCalls=0;
 beeplayer.http.get=async function(url,opts){
  testCalls++;
  const target={id:"1428175",title:"海贼王",genres:["动画"],type:"tv",year:"1999",rating:{value:9.5}};
  if(url.includes("iptv-org.github.io"))return {statusCode:200,text:"#EXTM3U\n#EXTINF:-1 group-title=\"新闻\",Channel 1\nhttps://media.example.org/live.m3u8\n",headers:{}};
  let data;
  if(url.includes("douban.com")){
   const tag=opts.params && opts.params.tags;
   if(url.includes("/subject_collection/tv_hot/"))data={subject_collection_items:[{...target,title:"热播剧集"}]};
   else if(url.includes("/subject_collection/movie_showing/"))data={subject_collection_items:[{...target,id:"1003",type:"movie",title:"影院新片"}]};
   else if(url.includes("/subject_collection/tv_animation/"))data={subject_collection_items:[{...target,id:"1004",title:"人气动画"}]};
   else if(tag==="纪录片")data={items:[{...target,id:"1001",title:"地球脉动",genres:["纪录片"]}]};
   else if(tag==="少儿"||tag==="亲子")data={items:[{...target,id:"1002",title:"小小探险家",genres:["动画","儿童"]},target]};
   else data=(url.includes("search/movie")||url.includes("recommend"))?{items:[{target_type:"tv",target}]}:target;
  }
  else if(url.includes("lzcaiji") && opts.params.t==="37")data={list:[{vod_id:201,vod_name:"足球决赛",type_name:"足球"}]};
  else if(url.includes("ffzyapi") && opts.params.t==="36")data={list:[{vod_id:202,vod_name:"夏日来信",type_name:"短剧"}]};
  else if(url.includes("dongpian9.com")){
   if(url.includes("/browse/"))data={cards:[{id:"abc",title:"海贼王"}]};
   else if(url.includes("/episodes"))data={episodes:[{token:"private",title:"第1集"}]};
   else if(url.includes("/resolve/"))data={line_options:[{resolved:true,default_priority:true,url_kind:"hls",url:"https://media.example.org/index.m3u8"}]};
   else data={title:"海贼王",year:1999};
  }
  else if(url.includes("lzcaiji")||url.includes("ffzyapi")||url.includes("cms.example"))data={page:1,pagecount:1,list:[{vod_id:url.includes("lzcaiji")?101:102,vod_name:"海贼王",vod_year:"1999",type_name:"日本动漫",vod_lang:"日语",vod_play_from:"m3u8",vod_play_url:"第1集$https://media.example.org/1.m3u8#第2集$https://media.example.org/2.m3u8"}]};
  else throw Error("offline");
  return {data,text:JSON.stringify(data),statusCode:200,headers:{}};
 };void 0`)
	checkPluginE2E(t, err)
	fields := map[string]string{}
	switch key {
	case "applecms":
		fields["url"] = "https://cms.example/api.php/provide/vod/"
	case "drpy":
		fields["rule"] = "dongpiandi"
	case "iptv":
		fields["mode"] = "iptv_zho"
	}
	row, err := a.AddVFSSource(ctx, welcome.SourceConfig{Kind: welcome.SourcePlugin, PluginID: id, ProviderKey: key, PluginFields: fields})
	checkPluginE2E(t, err)
	p, err := a.sourceProvider(ctx, row.ID)
	checkPluginE2E(t, err)
	if key == "iptv" || key == "opencinema" {
		_, err = a.ScanSource(ctx, row.ID)
		checkPluginE2E(t, err)
		files, err := a.LibraryDB.ListMediaFiles(ctx, row.ID)
		checkPluginE2E(t, err)
		if len(files) == 0 {
			t.Fatal("empty index")
		}
		t.Log("indexed files", len(files))
		return
	}
	if row.ScanEnabled || vfs.ScanAllowed(p) {
		t.Fatal("online provider allowed scan")
	}
	lib := welcomeLibrary{welcomeBridge{app: a}}
	category := "all"
	if key == "openstream" {
		category = "category:anime"
	}
	page, err := lib.CatalogPage(ctx, row.ID, vfs.CatalogQueryRequest{Category: category, Query: "海贼王", Limit: 20}, false)
	checkPluginE2E(t, err)
	if len(page.Items) != 1 || page.Items[0].Title != "海贼王" {
		t.Fatal(page)
	}
	detail, err := lib.CatalogDetail(ctx, page.Items[0].ID, "", "", false)
	checkPluginE2E(t, err)
	u, err := url.Parse(detail.Detail.PlayURL)
	checkPluginE2E(t, err)
	if u.Query().Get("path") == "" {
		t.Fatalf("empty path: %s", detail.UnavailableReason)
	}
	playback, err := a.catalogPlaybackContext(ctx, u)
	checkPluginE2E(t, err)
	stream, err := p.(*vfs.PluginSource).ResolvePlaybackStream(playback, u.Query().Get("path"))
	checkPluginE2E(t, err)
	if !strings.HasPrefix(stream.URL, "https://media.example.org/") || key == "openstream" && stream.AdFilter == nil {
		t.Fatal("wrong stream or missing route filter")
	}
	t.Log("loaded", detail.Detail.EpisodeCount, "episodes")
	if key == "openstream" {
		// Exercise the actual app bridge, layout and packaged provider together.
		a.media.catalog.clear()
		w := a.newWelcomeWindow("test")
		defer w.Close()
		w.SelectNav(welcome.NavHome)
		tt := ui.NewTester(w.View(), 1100, 780)
		defer tt.Close()
		wait := func(label string) {
			t.Helper()
			until := time.Now().Add(3 * time.Second)
			for time.Now().Before(until) {
				tt.Frame()
				if tt.HasText(label) {
					return
				}
				time.Sleep(10 * time.Millisecond)
			}
			t.Fatalf("missing %s in library: %v", label, tt.Texts())
		}
		wait("最近热播")
		wait("热播剧集")
		wait("影院热映")
		wait("影院新片")
		wait("热门动漫")
		wait("人气动画")
		w.SelectNav(welcome.NavAllMedia)
		wait("综艺")
		if tt.HasText("最近热播") || tt.HasText("影院热映") || tt.HasText("热门动漫") {
			t.Fatal("home sections leaked into library tabs")
		}
		for _, sample := range []struct{ tab, title string }{
			{"体育", "足球决赛"}, {"短剧", "夏日来信"}, {"纪录片", "地球脉动"}, {"少儿", "小小探险家"},
		} {
			wait(sample.tab)
			checkPluginE2E(t, tt.Click(sample.tab))
			wait(sample.title)
		}
		wait("动漫")
		checkPluginE2E(t, tt.Click("动漫"))
		wait("海贼王")
		checkPluginE2E(t, tt.Click("海贼王"))
		until := time.Now().Add(3 * time.Second)
		for time.Now().Before(until) {
			tt.Frame()
			if d, ok := lib.GetDetail(page.Items[0].ID); ok && d.EpisodeCount == 2 {
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatal("native detail did not load episodes")
	}
}

// Opt in separately. The hermetic package tests above never consult a remote service.
func TestOpenStreamOnlineDiscovery(t *testing.T) {
	root := os.Getenv("BEEPLAYER_TEST_LIVE_CATALOG")
	if root == "" {
		t.Skip("set BEEPLAYER_TEST_LIVE_CATALOG to a packaged OpenStream 2.x plugin")
	}
	a := v2App(t, t.TempDir())
	installed, err := a.Plugins.InstallPackage(root)
	checkPluginE2E(t, err)
	id := installed.Manifest.Identifier
	checkPluginE2E(t, a.Plugins.Enable(id))
	ctx := t.Context()
	row, err := a.AddVFSSource(ctx, welcome.SourceConfig{Kind: welcome.SourcePlugin, PluginID: id})
	checkPluginE2E(t, err)
	lib := welcomeLibrary{welcomeBridge{app: a}}
	for _, chart := range []struct {
		category string
		kind     welcome.MediaKind
	}{{"category:trending", welcome.MediaSeries}, {"category:nowplaying", welcome.MediaMovie}, {"category:animehot", welcome.MediaSeries}} {
		start := time.Now()
		page, err := lib.CatalogPage(ctx, row.ID, vfs.CatalogQueryRequest{Category: chart.category, Limit: 5}, false)
		checkPluginE2E(t, err)
		t.Logf("%s %d cards in %s", chart.category, len(page.Items), time.Since(start).Round(time.Millisecond))
		if len(page.Items) == 0 || len(page.Items) > 5 {
			t.Errorf("%s returned %d cards", chart.category, len(page.Items))
		}
		for _, item := range page.Items {
			if item.Title == "" || item.Kind != chart.kind || item.PosterKey == "" {
				t.Errorf("%s returned unexpected %s card %q", chart.category, item.Kind, item.Title)
			}
		}
	}
	for _, category := range []string{"movies", "series", "category:anime", "category:shows",
		"category:sports", "category:shorts", "category:documentary", "category:kids"} {
		start := time.Now()
		page, err := lib.CatalogPage(ctx, row.ID, vfs.CatalogQueryRequest{Category: category}, false)
		t.Logf("%s %d cards in %s", category, len(page.Items), time.Since(start).Round(time.Millisecond))
		if err != nil || len(page.Items) == 0 {
			t.Errorf("%s returned no results (%v)", category, err)
		}
		if id, custom := strings.CutPrefix(category, "category:"); custom {
			for _, item := range page.Items {
				if item.PluginLibrary == nil || !slices.ContainsFunc(item.PluginLibrary.Categories, func(c vfs.PluginLibraryField) bool { return c.ID == id }) {
					t.Errorf("%s returned an unrelated card %q", category, item.Title)
					break
				}
			}
		}
	}
	start := time.Now()
	page, err := lib.CatalogPage(ctx, row.ID, vfs.CatalogQueryRequest{Category: "category:anime", Query: "海贼王"}, false)
	checkPluginE2E(t, err)
	t.Logf("search %d cards in %s", len(page.Items), time.Since(start).Round(time.Millisecond))
	for _, item := range page.Items {
		if item.Title != "海贼王" && item.Title != "航海王" {
			continue
		}
		start = time.Now()
		detail, err := lib.CatalogDetail(ctx, item.ID, "", "", false)
		checkPluginE2E(t, err)
		t.Logf("detail year %d, %d episodes on first page, has next page %t in %s", item.Year, detail.Detail.EpisodeCount, detail.NextCursor != "", time.Since(start).Round(time.Millisecond))
		if detail.Detail.EpisodeCount == 0 {
			t.Fatal("no playable episodes")
		}
		return
	}
	t.Fatal("missing anime")
}

func TestCatalogReconfiguration(t *testing.T) {
	dir := t.TempDir()
	installTestCatalog(t, dir)
	a := v2App(t, dir, catalogTestID)
	src := addCatalog(t, a, "both", "first")
	lib := welcomeLibrary{welcomeBridge{app: a}}
	ctx := t.Context()
	read := func(title string) string {
		t.Helper()
		p, err := lib.CatalogPage(ctx, src.ID, vfs.CatalogQueryRequest{}, false)
		checkPluginE2E(t, err)
		if len(p.Items) != 1 || p.Items[0].Title != title {
			t.Fatal(p)
		}
		return p.Items[0].ID
	}
	id := read("first")
	_, old, _ := a.activeCatalog(src.ID)
	_, err := a.UpdateVFSSource(ctx, src.ID, welcome.SourceConfig{Kind: welcome.SourcePlugin, PluginID: catalogTestID, ProviderKey: "both", PluginFields: map[string]string{"name": "second"}})
	checkPluginE2E(t, err)
	if _, ok := lib.GetDetail(id); ok {
		t.Fatal("stale preview after edit")
	}
	if read("second") != id {
		t.Fatal("configuration changed stable work identity")
	}
	_, edited, _ := a.activeCatalog(src.ID)
	if edited.Revision == old.Revision {
		t.Fatal("missing revision on edit")
	}
	checkPluginE2E(t, a.Plugins.Reload(catalogTestID))
	_, reloaded, ok := a.activeCatalog(src.ID)
	if !ok || edited.Revision == reloaded.Revision {
		t.Fatal("missing revision on plugin reload")
	}
	read("second")
	checkPluginE2E(t, a.DeleteVFSSource(ctx, src.ID))
	if _, ok := lib.GetDetail(id); ok {
		t.Fatal("stale preview after deletion")
	}
}

func TestCatalogLegacyMigration(t *testing.T) {
	root := os.Getenv("BEEPLAYER_TEST_CATALOG_PACKAGES")
	if root == "" {
		t.Skip("set BEEPLAYER_TEST_CATALOG_PACKAGES to a catalog plugin build")
	}
	a := v2App(t, t.TempDir())
	ctx := t.Context()
	old, _, err := a.Plugins.InstallOrUpgradePackage(filepath.Join(root, "org.beeplayer.openstream-1.5.6.beeplugin"))
	checkPluginE2E(t, err)
	id := old.Manifest.Identifier
	row, err := a.AddVFSSource(ctx, welcome.SourceConfig{Kind: welcome.SourcePlugin, PluginID: id, PluginFields: map[string]string{"mode": "cms", "url": "https://cms.example.org/private"}})
	checkPluginE2E(t, err)
	if row.SecretRef == "" || strings.Contains(row.ConfigJSON, "private") {
		t.Fatal("legacy credentials leaked")
	}
	upgraded, changed, err := a.Plugins.InstallOrUpgradePackage(filepath.Join(root, "org.beeplayer.openstream-2.0.0.beeplugin"))
	checkPluginE2E(t, err)
	if !changed || upgraded.Manifest.Version != "2.0.0" {
		t.Fatal("failed to upgrade")
	}
	ws := welcomeSources{welcomeBridge{app: a}}
	status := ws.sourceItem(row)
	if status.Status != welcome.SourceError || !strings.Contains(status.LastError, "AppleCMS") {
		t.Fatalf("missing migration notice: %q", status.LastError)
	}
	if _, _, ok := a.activeCatalog(row.ID); ok {
		t.Fatal("deprecated mode receiving queries")
	}
	_, err = a.UpdateVFSSource(ctx, row.ID, welcome.SourceConfig{Kind: welcome.SourcePlugin, PluginID: id, ProviderKey: "openstream"})
	if err == nil {
		t.Fatal("silently lost old mode")
	}
	original, err := a.LibraryDB.GetSource(ctx, row.ID)
	checkPluginE2E(t, err)
	if original.ConfigJSON != row.ConfigJSON || original.SecretRef != row.SecretRef {
		t.Fatal("upgrade overwrote subscription")
	}
}

func TestCatalogRetireOnlyUnreferenced(t *testing.T) {
	idx := welcomeLibraryIndex{sourceRows: []library.Source{{ID: "plugin", Kind: "plugin", ConfigJSON: `{"pluginId":"org.example","pluginFields":{"mode":"old"}}`}},
		itemByID: map[string]*library.MediaItem{}, favorites: map[string]bool{"starred": true},
		progress:  map[string]library.WatchProgress{"watch-file": {PositionSec: 32}},
		downloads: []library.Download{{OriginFileID: "download-file"}},
	}
	for _, id := range []string{"old", "starred", "watch", "download", "edited", "mixed"} {
		idx.itemByID[id] = &library.MediaItem{ID: id, LocalTitle: id == "edited"}
		idx.allFiles = append(idx.allFiles, library.MediaFile{ID: id + "-file", ItemID: id, SourceID: "plugin", Path: id})
	}
	idx.allFiles = append(idx.allFiles, library.MediaFile{ID: "other", ItemID: "mixed", SourceID: "other"})
	hidden := idx.retiredCatalogItems(libraryProviders{"org.example/provider": {Catalog: &vfs.CatalogSchema{Version: 1}, Migrations: &vfs.LibraryMigrations{Field: "mode", RetiredScan: []string{"old"}}}})
	if len(hidden) != 1 || !hidden["old"] {
		t.Fatal(hidden)
	}
}
