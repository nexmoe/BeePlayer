package app

import (
	"context"
	"net/url"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/library"
	"github.com/nexmoe/BeePlayer/internal/ui/welcome"
	"github.com/nexmoe/BeePlayer/internal/vfs"
)

// Surface: native detail, independent JS catalog, isolated SQLite profile.
func TestIndependentCatalogSeasonPrefetch(t *testing.T) {
	t.Run("user opens a standalone season and gets the complete series before touching another tab", func(t *testing.T) {
		// Given a plugin that knows only individual items and restarts numbering on each part.
		lib, id := independentCatalog(t)
		a := lib.app
		// When opening part two directly, without a grouped search wall.
		w := a.newWelcomeWindow("test")
		tt := ui.NewTester(w.View(), 1440, 960)
		defer tt.Close()
		w.OpenDetail(id)
		tab := func(n int) string { return i18n.Tf("welcome.detail.seasonNum", map[string]any{"num": n}) }
		// Then the other two seasons and every page arrive without clicking.
		waitForPlugin(t, "all three seasons with native tabs", func() bool {
			tt.Frame()
			v, ok := lib.catalogView(id)
			return ok && v.covers(1, "p0/2") && v.covers(2, "p1/1") && v.covers(3, "p3/2") && tt.HasText(tab(3))
		})
		d, ok := lib.GetDetail(id)
		if !ok || len(d.Seasons) != 3 || !d.Seasons[1].CombinedParts || d.CatalogDefaultSeason != 2 || !tt.HasText("Journey p2-1") {
			t.Fatalf("lost the selected season during background discovery %v, %#v", tt.Texts(), d)
		}
		if d.Seasons[0].Overview != "Summary p0" || d.Seasons[1].Overview != "Summary p1" || d.Seasons[2].Overview != "Summary p3" {
			t.Fatalf("season metadata crossed listing boundaries %q, %q, %q", d.Seasons[0].Overview, d.Seasons[1].Overview, d.Seasons[2].Overview)
		}
		episodes := d.Seasons[1].Episodes
		if len(episodes) != 5 || episodes[0].RemotePath != "p1/1" || !episodes[1].Special || episodes[1].RemotePath != "p1/0" || episodes[3].RemotePath != "p2/1" || episodes[3].EpisodeNum != 3 || episodes[4].EpisodeNum != 4 {
			t.Fatalf("incorrect broadcast order or paths %#v", episodes)
		}
		// The third regular episode starts after the SP in the playlist and
		// retains the path of the first local episode in the second part.
		target, err := url.Parse(episodes[3].PlayURL)
		checkPluginE2E(t, err)
		playCtx, err := a.catalogPlaybackContext(t.Context(), target)
		checkPluginE2E(t, err)
		session := playCtx.Value(catalogSessionKey{}).(*catalogPlaybackSession)
		queue, start := a.catalogPlaylist(playCtx, session, library.MediaFile{SourceID: d.SourceID, Path: "p2/1"})
		if len(queue) != 5 || start != 3 {
			t.Fatalf("playback queue has %d rows and starts at %d", len(queue), start)
		}
		checkPluginE2E(t, tt.Click(tab(3)))
		waitForPlugin(t, "third season ready", func() bool { tt.Frame(); return tt.HasText("Journey p3-2") })
		fresh, err := lib.CatalogDetailSeason(t.Context(), id, 2, "", "", true)
		checkPluginE2E(t, err)
		if len(fresh.Detail.Seasons) != 3 || len(fresh.Detail.Seasons[1].Episodes) != 5 {
			t.Fatal("refresh lost the assembled season")
		}
	})
}

func independentCatalog(t *testing.T) (welcomeLibrary, string) {
	t.Helper()
	dir := t.TempDir()
	const plugin = "org.example.independent"
	installV2(t, dir, plugin, false, map[string]any{"permissions": []string{"beeplayer-source", "network-request"}, "allowedDomains": []string{"example.org"}}, `
const shows=["北境旅人 第一季","北境旅人 第二季 Part 1","北境旅人 第二季 Part 2","北境旅人 第三季"].map((title,i)=>({title,mediaKind:"series",id:"p"+i,year:2021+i,overview:"Summary p"+i}));
beeplayer.vfs.registerProvider({
 id:"simple", name:"Independent", scan:false,scrape:false,configSchema:{fields:[]},
 library:{catalog:{version:1,categories:["series"]}},
 list:()=>[], stat:path=>({path}), resolveStream:path=>({direct:true,url:"https://example.org/"+path+".m3u8"}),
 searchCatalog:({query})=>({items:shows.filter(s=>s.title.includes(query))}),
 getCatalogDetail:({id,cursor,season})=>{
   if(season>1)throw Error("unknown season");
   const card=shows.find(s=>s.id===id);
   const ep=(n,name,day)=>({path:id+"/"+n,name:name||("Journey "+id+"-"+n),season:1,episode:n,airDate:card.year+"-01-0"+day});
   if(id==="p3")return cursor?{card,episodes:[ep(2,"",2)]}:{card,episodes:[ep(1,"",1)],nextCursor:"more"};
   const episodes=[ep(1,"",1),ep(2,"",3)];
   if(id==="p1")episodes.push({...ep(0,"特别篇 SP",2),season:0});
   return {card,episodes};
 }
});
`)
	a := v2App(t, dir, plugin)
	src, err := a.AddVFSSource(t.Context(), welcome.SourceConfig{Kind: welcome.SourcePlugin, PluginID: plugin, ProviderKey: "simple"})
	checkPluginE2E(t, err)
	lib := welcomeLibrary{welcomeBridge{app: a}}
	page, err := lib.CatalogPage(t.Context(), src.ID, vfs.CatalogQueryRequest{Category: "all", Query: "北境旅人 第二季 Part 2"}, false)
	checkPluginE2E(t, err)
	id := page.Items[0].ID
	return lib, id
}

func TestCatalogListingRestore(t *testing.T) {
	t.Run("user reopens an assembled season after the memory cache expires", func(t *testing.T) {
		// Given a directly opened listing, without a search wall or metadata IDs.
		lib, id := independentCatalog(t)
		ctx := t.Context()
		_, err := lib.CatalogDetail(ctx, id, "", "", false)
		checkPluginE2E(t, err)
		var updates []welcome.MediaDetail
		lib.PrefetchCatalogSeasons(ctx, id, 1, nil, func(d welcome.MediaDetail) { updates = append(updates, d) })
		v, ok := lib.catalogView(id)
		if !ok || len(updates) != 3 || !v.covers(1, "p0/1") || !v.covers(2, "p2/1") || !v.covers(3, "p3/2") {
			t.Fatalf("unexpected series after %d updates, seasons %+v, episodes %+v", len(updates), v.seasons, v.episodes)
		}
		anchored, err := lib.CatalogDetail(ctx, id, "", "p3/2", false)
		checkPluginE2E(t, err)
		if anchored.Detail.Seasons[2].Episodes[1].RemotePath != "p3/2" {
			t.Fatal("playback reload lost the non-default season")
		}
		// When the in-memory view is discarded, the saved season is still playable.
		lib.app.media.catalog.clear()
		page, err := lib.CatalogPage(ctx, v.source.ID, vfs.CatalogQueryRequest{Category: "all", Query: "北境旅人 第二季 Part 2"}, false)
		checkPluginE2E(t, err)
		cached, ok := lib.CachedCatalogDetail(ctx, page.Items[0].ID, 0, "")
		if !ok || cached.DefaultSeason != 2 || len(cached.Detail.Seasons[0].Episodes) != 5 {
			t.Fatalf("cold restore failed %+v", cached.Detail.Seasons)
		}
		// Then refresh uses the individual listing IDs, including the original part one.
		fresh, err := lib.CatalogDetailSeason(ctx, id, 2, "", "", true)
		checkPluginE2E(t, err)
		if len(fresh.Detail.Seasons[0].Episodes) != 5 {
			t.Fatal("lost the first part after refresh")
		}
	})
}
func TestNativeCatalogBackgroundSeasons(t *testing.T) {
	t.Run("user keeps the current season and receives later ones past an unavailable and a looping season", func(t *testing.T) {
		// Given a native multi-season plugin whose second season has no stream.
		dir := t.TempDir()
		const plugin = "org.example.native-seasons"
		installV2(t, dir, plugin, false, map[string]any{"permissions": []string{"beeplayer-source", "network-request"}, "allowedDomains": []string{"example.org"}}, `
const card={title:"Independent Show",mediaKind:"series",id:"all"};
beeplayer.vfs.registerProvider({
 id:"simple", name:"Native", scan:false,scrape:false,configSchema:{fields:[]},
 library:{catalog:{version:1,categories:["series"]}},
 list:()=>[],stat:path=>({path}), resolveStream:path=>({direct:true,url:"https://example.org/"+path+".m3u8"}),
 queryCatalog:()=>({items:[card]}),
 getCatalogDetail:({season})=>{
    season=season||1;
    const seasons=[1,2,3,4].map(number=>({number,loaded:season===number,overview:season===number?"Summary "+number:""}));
    if (season===2) return {card,defaultSeason:1,seasons,episodes:[],unavailableReason:"pending"};
    return {card,defaultSeason:1,seasons,episodes:[{path:"one/"+season,name:"Arrival",season:season===4?0:season,episode:1}],nextCursor:season===3?"loop":""};
 }
});
`)
		a := v2App(t, dir, plugin)
		src, err := a.AddVFSSource(t.Context(), welcome.SourceConfig{Kind: welcome.SourcePlugin, PluginID: plugin, ProviderKey: "simple"})
		checkPluginE2E(t, err)
		lib := welcomeLibrary{welcomeBridge{app: a}}
		ctx := t.Context()
		page, err := lib.CatalogPage(ctx, src.ID, vfs.CatalogQueryRequest{Category: "series"}, false)
		checkPluginE2E(t, err)
		id := page.Items[0].ID
		_, err = lib.CatalogDetail(ctx, id, "", "", false)
		checkPluginE2E(t, err)
		// When the user leaves before the background job starts, nothing is published.
		closed, cancel := context.WithCancel(ctx)
		cancel()
		lib.PrefetchCatalogSeasons(closed, id, 1, nil, func(welcome.MediaDetail) { t.Fatal("closed detail received a season") })
		// Then a fresh open can still finish season four without clearing season one.
		var updates []welcome.MediaDetail
		lib.PrefetchCatalogSeasons(ctx, id, 1, nil, func(d welcome.MediaDetail) { updates = append(updates, d) })
		if len(updates) != 1 {
			t.Fatalf("got %d updates", len(updates))
		}
		ss := updates[0].Seasons
		if len(ss) != 4 || len(ss[0].Episodes) != 1 || !ss[1].CatalogUnloaded || !ss[2].CatalogUnloaded || ss[3].Overview != "Summary 4" || len(ss[3].Episodes) != 1 {
			t.Fatalf("wrong seasons %+v", ss)
		}
	})
}

func TestConcurrentCatalogSeasonHydration(t *testing.T) {
	// Given that a route refresh for season one started before the user had season two.
	b, row, _ := multiSourceCatalog(t)
	ctx := t.Context()
	_, err := b.CatalogPage(ctx, row.ID, vfs.CatalogQueryRequest{}, false)
	checkPluginE2E(t, err)
	id := library.CatalogItemID(row.ID, "series")
	_, err = b.CatalogDetailSeason(ctx, id, 1, "", "", false)
	checkPluginE2E(t, err)
	old, _ := b.catalogView(id)
	_, source, _ := b.app.activeCatalog(row.ID)
	// When season two finishes first and the stale first-season response arrives last.
	_, err = b.CatalogDetailSeason(ctx, id, 2, "", "", false)
	checkPluginE2E(t, err)
	first := old.seasonDetail(1)
	page, err := b.applyCatalogDetail(ctx, id, old, source, first, catalogLoad{season: 1, refresh: true, enrich: true, restored: true})
	checkPluginE2E(t, err)
	// Then the new view and subsequent cold opens both keep the second season playable.
	current, _ := b.catalogView(id)
	if !current.covers(2, "catalog/s2/ep-1") || len(page.Detail.Seasons) != 2 || len(page.Detail.Seasons[1].Episodes) != 1 {
		t.Fatalf("late route response lost a season, retained %v", current.completeSeasons)
	}
}
