package app

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/library"
	"github.com/nexmoe/BeePlayer/internal/ui/welcome"
	"github.com/nexmoe/BeePlayer/internal/vfs"
)

// Saved series headers have the series name. In a cold catalog the same
// work may only be searchable under its first season until detail loads.
func TestCatalogDetailTimeoutRecovery(t *testing.T) {
	const pluginID = "org.example.detail-timeout"
	dir := t.TempDir()
	installV2(t, dir, pluginID, false, map[string]any{
		"permissions": []string{"beeplayer-source", "network-request"}, "allowedDomains": []string{"example.org"},
	}, `
const card = (id,title="Orchard",year=2016) => ({id,title,year,mediaKind:"series"});
let retry = false;
beeplayer.vfs.registerProvider({
 id:"catalog", name:"Orchard TV", multiInstance:true, scan:false, scrape:false,
 library:{catalog:{version:1,categories:["series"]}},
 list:()=>[], stat:path=>({path}), resolveStream:path=>({direct:true,url:"https://example.org/"+path}),
 queryCatalog:()=>({items:[card("primary"),card("retry","Hill")]}),
 searchCatalog:r=>{
   if (!r.sourceItemsOnly || r.query!=="Orchard") return {items:[]};
   const rows = Array.from({length:60},(_,i)=>card("new"+i,"Orchard第五季",2025));
   rows.push(card("wrong","Orchard第二季"),card("remake","Orchard 第一季",2024),card("backup","Orchard 第一季"));
   const start=Number(r.cursor||0), end=start+r.limit;
   return {items:rows.slice(start,end),nextCursor:end<rows.length?String(end):""};
 },
 async getCatalogDetail(r) {
   if(r.id==="primary" || r.id==="retry" && !retry) {
     retry = retry || r.id==="retry";
     throw Object.defineProperty(new Error("Request failed https://example.org/private?token=hidden"),"diagReason",{value:"timeout"});
   }
   const season=r.season||1;
   return {card:card(r.id),episodes:[{path:r.id+"/one",season,episode:1,name:"Arrival"}]};
 }
});`)
	a := v2App(t, dir, pluginID)
	disableV2BuiltinMetadata(t, a)
	ctx := t.Context()
	src, err := a.AddVFSSource(ctx, welcome.SourceConfig{Name: "Orchard TV", Kind: welcome.SourcePlugin, PluginID: pluginID, ProviderKey: "catalog"})
	checkPluginE2E(t, err)
	lib := welcomeLibrary{welcomeBridge{app: a}}
	record := library.CatalogRecord{SourceID: src.ID, Card: vfs.CatalogCard{ID: "primary", MediaKind: "series", PluginMetadata: vfs.PluginMetadata{Title: "Orchard", Year: 2016}}}
	checkPluginE2E(t, a.LibraryDB.PutCatalogProgress(ctx, library.CatalogPlayback{
		Record: record, Episode: vfs.CatalogEpisode{Path: "old/one", Season: 2, Episode: 1},
	}, library.WatchProgress{MediaKey: library.MediaFileID(src.ID, "old/one"), PositionSec: 37, DurationSec: 90, LastPlayedAt: time.Now()}))
	id := library.CatalogItemID(src.ID, "primary")
	_, err = lib.CatalogDetail(ctx, id, "", "old/one", false)
	if !errors.Is(err, context.DeadlineExceeded) || strings.Contains(err.Error(), "private") {
		t.Errorf("catalog should expose only the timeout category, got %v", err)
	}
	page, anchor := lib.RecoverCatalogDetail(ctx, id, 0, "old/one", func(ctx context.Context, id string, season int) (welcome.CatalogDetailPage, error) {
		return lib.CatalogDetailSeason(ctx, id, season, "", "", false)
	})
	if anchor != "backup/one" || page.Detail.ResumeEpisode == nil || page.Detail.ResumeEpisode.SeasonNum != 2 || page.Detail.ResumeEpisode.Progress != 37*time.Second {
		t.Errorf("wrong replacement anchor or lost season/position: %q, %+v", anchor, page.Detail.ResumeEpisode)
	}
	a.media.catalog.clear()
	cached, path := lib.CachedCatalogRecovery(ctx, id, 0, "old/one")
	if !cached.Detail.CatalogCached || cached.Detail.ID != page.Detail.ID || path != anchor ||
		cached.Detail.ResumeEpisode == nil || cached.Detail.ResumeEpisode.Progress != 37*time.Second {
		t.Errorf("cached replacement did not retain the playback anchor: %q, %q, %+v", cached.Detail.ID, path, cached.Detail.ResumeEpisode)
	}

	list, err := lib.CatalogPage(ctx, src.ID, vfs.CatalogQueryRequest{}, false)
	checkPluginE2E(t, err)
	w := a.newWelcomeWindow("test")
	view := ui.NewTester(w.View(), 390, 844)
	defer view.Close()
	view.SetLocale("zh-Hans")
	defer view.SetLocale("")
	w.OpenDetail(list.Items[1].ID)
	waitForPlugin(t, "catalog failure or replacement", func() bool {
		view.Frame()
		return view.HasText(i18n.T("common.retry")) || view.HasText("Arrival")
	})
	if !view.HasText("超时") || !view.HasText("Orchard TV") || view.HasText("private") {
		t.Fatalf("unexpected detail feedback: %v", view.Texts())
	}
	// The mobile detail slides in from the right. The mock request
	// finishes before that transition, while the actions are still offscreen.
	view.Advance(500 * time.Millisecond)
	r, ok := view.Find(i18n.T("common.retry"))
	if !ok || r.X < 0 || r.X+r.W > 390 || r.Y < 0 || r.Y+r.H > 844 || r.H < 44 {
		t.Fatalf("unreachable phone action %q: %+v", i18n.T("common.retry"), r)
	}
	if view.HasText(i18n.T("welcome.detail.searchSources")) {
		t.Fatalf("unexpected search other sources button: %v", view.Texts())
	}
	checkPluginE2E(t, view.Click(i18n.T("common.retry")))
	waitForPlugin(t, "fresh detail after retry", func() bool {
		view.Frame()
		return view.HasText("Arrival") && !view.HasText("超时")
	})
}

func TestCatalogDetailProjectsIndexedLocalRoutesOnFailure(t *testing.T) {
	const pluginID = "org.example.local-fallback"
	dir := t.TempDir()
	installV2(t, dir, pluginID, false, map[string]any{
		"permissions": []string{"beeplayer-source", "network-request"}, "allowedDomains": []string{"example.org"},
	}, `
beeplayer.vfs.registerProvider({
 id:"catalog", name:"Online Feed", multiInstance:true, scan:false, scrape:false,
 library:{catalog:{version:1,categories:["movies"]}},
 list:()=>[], stat:path=>({path}), resolveStream:path=>({direct:true,url:"https://example.org/"+path}),
 queryCatalog:()=>({items:[{id:"m1",title:"Lin Chong",year:2026,mediaKind:"movie"}]}),
 getCatalogDetail:()=>{ throw Object.defineProperty(new Error("timeout"),"diagReason",{value:"timeout"}); }
});`)
	a := v2App(t, dir, pluginID)
	disableV2BuiltinMetadata(t, a)
	ctx := t.Context()
	onlineSrc, err := a.AddVFSSource(ctx, welcome.SourceConfig{Name: "Online Feed", Kind: welcome.SourcePlugin, PluginID: pluginID, ProviderKey: "catalog"})
	checkPluginE2E(t, err)
	localSrc := library.Source{ID: "local-nas", Kind: "local", Name: "Local NAS", Endpoint: dir}
	checkPluginE2E(t, a.LibraryDB.PutSource(ctx, localSrc))
	item := library.MediaItem{ID: "local-linchong", Kind: "movie", Title: "Lin Chong", Year: 2026}
	checkPluginE2E(t, a.LibraryDB.PutMediaItem(ctx, item))
	for _, f := range []library.MediaFile{
		{ID: "lf1", SourceID: localSrc.ID, ItemID: item.ID, Path: "/movies/linchong-1080p.mkv", DisplayName: "1080p.mkv", CodecSummaryJSON: `{"resolution":"1080p"}`},
		{ID: "lf2", SourceID: localSrc.ID, ItemID: item.ID, Path: "/movies/linchong-4k.mkv", DisplayName: "4k.mkv", CodecSummaryJSON: `{"resolution":"2160p"}`},
	} {
		checkPluginE2E(t, a.LibraryDB.PutMediaFile(ctx, f))
	}
	lib := welcomeLibrary{welcomeBridge{app: a}}
	list, err := lib.CatalogPage(ctx, onlineSrc.ID, vfs.CatalogQueryRequest{}, false)
	checkPluginE2E(t, err)
	header := welcome.MediaDetail{MediaCard: list.Items[0]}
	projected := lib.CatalogDetailWithProgress(&header)
	if !strings.HasPrefix(projected.PlayURL, "beeplayer-file:") || len(projected.Versions) != 2 {
		t.Fatalf("expected local routes on failed catalog detail, got playURL=%q versions=%+v", projected.PlayURL, projected.Versions)
	}
	again := lib.CatalogDetailWithProgress(projected)
	for _, v := range again.Versions {
		if strings.Contains(v.Label, "Local NAS · Local NAS") {
			t.Fatalf("duplicated source prefix on repeated projection: %q", v.Label)
		}
	}
}
