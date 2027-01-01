package app

import (
	"context"
	"net/url"
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/library"
	"github.com/nexmoe/BeePlayer/internal/ui/welcome"
	"github.com/nexmoe/BeePlayer/internal/vfs"
)

// Surface: native detail, plugin provider, persisted season snapshots and playback queue.
func TestCatalogJoinedSeasonResume(t *testing.T) {
	t.Run("user reopens a joined season after a partial fallback was remembered", func(t *testing.T) {
		// Given a full series and a newer fallback that only offers the first two seasons.
		const pluginID = "org.example.joined-resume"
		dir := t.TempDir()
		installV2(t, dir, pluginID, false, map[string]any{
			"permissions": []string{"beeplayer-source", "network-request"}, "allowedDomains": []string{"example.org"},
		}, `
const card = id => ({id,title:"Orchard",year:2016,mediaKind:"series"});
let thirdLoaded=false;
beeplayer.vfs.registerProvider({
 id:"catalog", name:"Orchard", scan:false, scrape:false,
 library:{catalog:{version:1,categories:["series"]}},
 list:()=>[], stat:path=>({path}), resolveStream:path=>({direct:true,url:"https://example.org/"+path}),
 queryCatalog:()=>({items:[card("full"), card("fallback")]}),
 getCatalogDetail:({id,season=1})=>{
   season=season||1;
   const full=id==="full";
   const seasons=(full?[1,2,3]:[1,2]).map(number=>({number,loaded:number===season,combinedParts:full && number===1}));
   if(full && season===2 && !thirdLoaded) return {card:card(id),seasons,defaultSeason:1,episodes:[],unavailableReason:"temporary"};
   if(full && season===3) thirdLoaded=true;
   const ep=(episode,name,path)=>({path:path||id+"/"+season+"/"+episode,season,episode,name});
   const episodes=season===1?[ep(1,"Start"),ep(2,"Arrival",full?"part2/1":"fallback/2"),full?{...ep(0,"OVA"),special:true}:ep(3,"第3集")]:
     season===2 && full?[ep(1,"Hills"),ep(2,"Lake")]:[ep(1,season===3?"Return":"Hills")];
   return {card:card(id),seasons,defaultSeason:1,episodes};
 }
});`)
		a := v2App(t, dir, pluginID)
		disableV2BuiltinMetadata(t, a)
		ctx := t.Context()
		src, err := a.AddVFSSource(ctx, welcome.SourceConfig{Name: "Orchard", Kind: welcome.SourcePlugin, PluginID: pluginID, ProviderKey: "catalog"})
		checkPluginE2E(t, err)
		lib := welcomeLibrary{welcomeBridge{app: a}}
		_, err = lib.CatalogPage(ctx, src.ID, vfs.CatalogQueryRequest{}, false)
		checkPluginE2E(t, err)
		id := library.CatalogItemID(src.ID, "full")
		original, _ := lib.catalogView(id)
		const oldPath = "full/2"
		checkPluginE2E(t, a.LibraryDB.PutCatalogProgress(ctx, library.CatalogPlayback{
			Record: original.record, Episode: vfs.CatalogEpisode{Path: oldPath, Season: 1, Episode: 2, Name: "Arrival"},
		}, library.WatchProgress{MediaKey: library.MediaFileID(src.ID, oldPath), PositionSec: 37, DurationSec: 90, LastPlayedAt: time.Now()}))
		save := func(item string) library.CatalogDetailKey {
			t.Helper()
			target := library.CatalogItemID(src.ID, item)
			_, err := lib.CatalogDetail(ctx, target, "", "", false)
			checkPluginE2E(t, err)
			v, _ := lib.catalogView(target)
			k := lib.catalogSnapshotKey(ctx, v)
			k.Season = 1
			return k
		}
		from, to := save("full"), save("fallback")
		checkPluginE2E(t, a.LibraryDB.RememberCatalogRecovery(ctx, from, to))
		if _, item := a.LibraryDB.CatalogRecovery(ctx, from); item != "fallback" {
			t.Fatal("missing recovery fixture")
		}
		// When an initial live request returns the joined list without the legacy path.
		page, path := lib.RecoverCatalogDetail(ctx, id, 0, oldPath, func(context.Context, string, int) (welcome.CatalogDetailPage, error) {
			t.Fatal("unexpected alternate lookup")
			return welcome.CatalogDetailPage{}, nil
		})
		if page.Detail.ID != id || path != "part2/1" {
			t.Fatalf("failed to locate joined episode %q %q", page.Detail.ID, path)
		}
		// Then a cold open fills every season without a click, including the
		// second season which was unavailable until the third had loaded.
		a.media.catalog.clear()
		w := a.newWelcomeWindow("test")
		tt := ui.NewTester(w.View(), 1440, 960)
		defer tt.Close()
		w.OpenDetail(id)
		tab := i18n.Tf("welcome.detail.seasonNum", map[string]any{"num": 3})
		waitForPlugin(t, "complete original series", func() bool {
			tt.Frame()
			v, ok := lib.catalogView(id)
			return ok && v.covers(2, "full/2/2") && v.covers(3, "full/3/1") && tt.HasText(tab)
		})
		// The other listing counts the same special as an undated "Episode 3".
		// Restoring its routes must not add it to the joined season a second time.
		if _, ok := lib.CachedCatalogDetail(ctx, library.CatalogItemID(src.ID, "fallback"), 1, ""); !ok {
			t.Fatal("failed to restore secondary listing")
		}
		d, ok := lib.GetDetail(id)
		if !ok {
			t.Fatal("original detail missing")
		}
		d = lib.CatalogDetailWithProgress(d)
		tt.Frame()
		if !tt.HasText("2 + 1 SP") {
			t.Error("incorrect regular or special count on the season tab")
		}
		if d.ResumeEpisode == nil || d.ResumeEpisode.Progress != 37*time.Second || d.RemotePath != "part2/1" || d.CurrentEpisode != 2 || d.CurrentSeason != 1 || len(d.Seasons) != 3 {
			t.Fatalf("wrong resume after prefetch %+v", d.ResumeEpisode)
		}
		if got := len(d.Seasons[0].Episodes); got != 3 {
			t.Errorf("expected two episodes and one special, got %d rows", got)
		}
		target, err := url.Parse(d.PlayURL)
		checkPluginE2E(t, err)
		playCtx, err := a.catalogPlaybackContext(ctx, target)
		checkPluginE2E(t, err)
		session := playCtx.Value(catalogSessionKey{}).(*catalogPlaybackSession)
		queue, start := a.catalogPlaylist(playCtx, session, library.MediaFile{SourceID: src.ID, Path: d.RemotePath})
		if len(queue) != 3 || start != 1 || queue[start].Progress != 37 {
			t.Fatalf("wrong resume queue, start %d, length %d", start, len(queue))
		}
		checkPluginE2E(t, tt.Click(tab))
		waitForPlugin(t, "playable third season", func() bool { tt.Frame(); return tt.HasText("Return") })
	})
}

func TestCatalogJoinedSeasonIdentity(t *testing.T) {
	t.Run("user keeps the original episode if the replacement is ambiguous", func(t *testing.T) {
		// Given an old season-wide path and a newly combined season.
		record := library.CatalogRecord{SourceID: "stream", Card: vfs.CatalogCard{ID: "series", MediaKind: "series"}}
		old := library.CatalogPlayback{Record: record, Episode: vfs.CatalogEpisode{Season: 2, Episode: 2, Path: "old", Name: "Arrival"}}
		fresh := vfs.CatalogEpisode{Season: 2, Episode: 2, Path: "new", Name: "Arrival"}
		// When checking a possible replacement, then only a unique and named match wins.
		for _, reason := range []string{"match", "surviving path", "wrong title", "generic", "other card", "other season", "special", "ambiguous", "partial", "unjoined"} {
			play := old
			v := catalogView{record: record, opened: true, seasons: []vfs.CatalogSeason{{Number: 2, CombinedParts: true}}, episodes: []vfs.CatalogEpisode{fresh}}
			want := ""
			switch reason {
			case "match":
				want = fresh.Path
			case "surviving path":
				v.episodes = append(v.episodes, vfs.CatalogEpisode{Season: 2, Episode: 14, Path: old.Episode.Path, Name: "Arrival"})
			case "wrong title":
				play.Episode.Name = "Departure"
			case "generic":
				play.Episode.Name = "第2集"
				v.episodes[0].Name = play.Episode.Name
			case "other card":
				play.Record.Card.ID = "other"
			case "other season":
				play.Episode.Season = 1
			case "special":
				v.episodes[0].Special = true
			case "ambiguous":
				v.episodes = append(v.episodes, vfs.CatalogEpisode{Season: 2, Episode: 2, Path: "second", Name: "Arrival"})
			case "partial":
				v.nextCursor = "more"
			case "unjoined":
				v.seasons[0].CombinedParts = false
			}
			if got := v.joinedEpisodePath(play); got != want {
				t.Errorf("%s, got %q, want %q", reason, got, want)
			}
		}
	})
	t.Run("user can still see new episodes and fill gaps from other listings", func(t *testing.T) {
		// Given a joined season with two regular episodes and one special.
		primary := catalogView{opened: true, seasons: []vfs.CatalogSeason{{Number: 1, CombinedParts: true}}, episodes: []vfs.CatalogEpisode{
			{Season: 1, Episode: 1}, {Season: 1, Episode: 2}, {Season: 1, Special: true},
		}}
		primary.source.ID = "stream"
		// When an alternate listing is added, then only an ambiguous extra is suppressed.
		for _, reason := range []string{"alias", "named", "dated", "longer run", "another source", "gap"} {
			v := primary
			v.episodes = slices.Clone(primary.episodes)
			other := catalogView{source: v.source, episodes: []vfs.CatalogEpisode{
				{Season: 1, Episode: 1}, {Season: 1, Episode: 2}, {Season: 1, Episode: 3, Path: "third", Name: "Episode 3"},
			}}
			switch reason {
			case "named":
				other.episodes[2].Name = "Return"
			case "dated":
				other.episodes[2].AirDate = "2021-02-21"
			case "longer run":
				other.episodes = append(other.episodes, vfs.CatalogEpisode{Season: 1, Episode: 4})
			case "another source":
				other.source.ID = "another"
			case "gap":
				v.episodes[1].Episode = 4
			}
			if v.duplicateSpecialRoutes(other)["third"] != (reason == "alias") {
				t.Errorf("incorrect suppression for %s", reason)
			}
		}
	})
}
