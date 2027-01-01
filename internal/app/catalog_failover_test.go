package app

import (
	"errors"
	"fmt"
	"net/url"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/library"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/plugin"
	"github.com/nexmoe/BeePlayer/internal/ui/welcome"
	"github.com/nexmoe/BeePlayer/internal/vfs"
)

func TestCatalogFailoverKeepsDubbedEpisode(t *testing.T) {
	for _, scenario := range []struct {
		name, plugin, card, path string
		primaryMissingEpisode    bool
	}{
		{"another card from the same provider", "org.example.primary", "alternate", "alternate/end", false},
		{"the original card still has other episodes", "org.example.primary", "alternate", "alternate/end", true},
		{"a different plugin", "org.example.secondary", "remote", "remote/end", false},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			const primary = "org.example.primary"
			ctx := t.Context()
			dir := t.TempDir()
			register := func(id, script string) {
				installV2(t, dir, id, false, map[string]any{
					"permissions": []string{"beeplayer-source", "network-request"}, "allowedDomains": []string{"example.org"},
				}, `
const card = (id, title = "Orchard（中配）") => ({id, mediaKind: "series", title, year: 1996, externalIds: {tmdb: "9"}});
const original = card("original", "Orchard");
const provider = (searchCatalog, getCatalogDetail) => beeplayer.vfs.registerProvider({
 id: "catalog", name: "Catalog", multiInstance: true, scan: false, scrape: false,
 library: {catalog: {version: 1, categories: ["series"]}},
 list: () => [], stat: path => ({path}),
 resolveStream: path => {
  if (path === "legacy/path") throw Error("unavailable");
  return {direct: true, url: "https://example.org/" + path + ".mp4"};
 },
 searchCatalog, getCatalogDetail,
});
const episode = (id, cursor) => ({name: cursor ? "Last case" : "First case", path: id + (cursor ? "/end" : "/start"), season: 1, episode: cursor ? 966 : 1});
`+script)
			}
			plugins := []string{primary}
			if scenario.plugin == primary {
				register(primary, fmt.Sprintf(`provider(r => ({items: r.sourceItemsOnly ? [card("broken"), original, card("alternate")] : [original]}), r => {
 if (r.id === "broken" && %t) {
  return r.anchorPath ? {card:card(r.id), episodes:[], unavailableReason:"Episode unavailable"}
    : {card:card(r.id), episodes:[episode(r.id, false)]};
 }
 if (r.id === "broken" || r.id === "original") throw Error("unavailable");
 return {card: card(r.id), episodes: [episode(r.id, r.cursor || r.anchorPath)], nextCursor: r.cursor || r.anchorPath ? "" : "tail"};
});`, scenario.primaryMissingEpisode))
			} else {
				register(primary, `provider(() => ({items: [card("broken")]}), () => {throw Error("unavailable")});`)
				register(scenario.plugin, `provider(() => ({items: [original, card("remote")]}), r => {
 if (r.id === "original") throw Error("wrong edition");
 return {card: card(r.id), episodes: [episode(r.id, r.cursor || r.anchorPath)], nextCursor: r.cursor || r.anchorPath ? "" : "tail"};
});`)
				plugins = append(plugins, scenario.plugin)
			}
			a := v2App(t, dir, plugins...)
			add := func(id string) library.Source {
				row, err := a.AddVFSSource(ctx, welcome.SourceConfig{Kind: welcome.SourcePlugin, PluginID: id, ProviderKey: "catalog"})
				if err != nil {
					t.Fatalf("add %s (%v): %v, %v", id, a.Plugins.State(id), err, a.Plugins.DiagLog.QueryDiag(plugin.DiagFilter{PluginID: id}))
				}
				return row
			}
			old := add(primary)
			alternate := old
			if scenario.plugin != primary {
				alternate = add(scenario.plugin)
			}
			record := library.CatalogRecord{SourceID: old.ID, Card: vfs.CatalogCard{
				ID: "broken", MediaKind: "series", ExternalIDs: map[string]string{"tmdb": "9"},
				PluginMetadata: vfs.PluginMetadata{Title: "Orchard（中配）", Year: 1996},
			}}
			checkPluginE2E(t, a.LibraryDB.PutCatalogProgress(ctx, library.CatalogPlayback{
				Record: record, Episode: vfs.CatalogEpisode{Path: "legacy/path", Season: 1, Episode: 966},
			}, library.WatchProgress{MediaKey: library.MediaFileID(old.ID, "legacy/path"), PositionSec: 37, DurationSec: 90, LastPlayedAt: time.Now()}))
			oldID := library.CatalogItemID(old.ID, "broken")
			want := catalogPlayURL(library.CatalogItemID(alternate.ID, scenario.card), alternate.ID, scenario.path, "")

			a.Players.Deps.NewMPV = newReviewDecoder
			oldURL, err := url.Parse(catalogPlayURL(oldID, old.ID, "legacy/path", "Pinned"))
			checkPluginE2E(t, err)
			if err := a.playWelcomeMedia(ctx, oldURL); !errors.Is(err, model.ErrPlaybackSourceUnavailable) {
				t.Fatalf("expected a pinned source error, got %v", err)
			}
			oldURL, err = url.Parse(catalogPlayURL(oldID, old.ID, "legacy/path", ""))
			checkPluginE2E(t, err)
			pinned, err := url.Parse(model.PinPlaybackSource(oldURL.String()))
			checkPluginE2E(t, err)
			if err := a.playWelcomeMedia(ctx, pinned); !errors.Is(err, model.ErrPlaybackSourceUnavailable) {
				t.Fatalf("expected the selected catalog entry to fail without switching: %v", err)
			}
			checkPluginE2E(t, a.playWelcomeMedia(ctx, oldURL))
			snap := a.Players.Active().Info.Snapshot()
			if snap.EpisodeID != library.MediaFileID(alternate.ID, scenario.path) ||
				snap.CurrentURL != "https://example.org/"+scenario.path+".mp4" {
				t.Fatalf("old history URL opened %q (%q)", snap.EpisodeID, snap.CurrentURL)
			}
			a.media.catalog.clear()

			oldView, ok := (welcomeLibrary{welcomeBridge{app: a}}).catalogView(oldID)
			if !ok {
				t.Fatal("missing saved catalog identity")
			}
			ep := vfs.CatalogEpisode{Path: "legacy/path", Season: 1, Episode: 966}
			oldView.episodes = []vfs.CatalogEpisode{ep}
			queue := &catalogPlaybackSession{view: oldView, selection: &playbackSelection{choice: sourceChoice{site: "Pinned", pinned: true}}}
			items, start := a.catalogPlaylist(queue.withEpisode(ctx, ep, ""), queue, library.MediaFile{SourceID: old.ID, Path: ep.Path})
			if start < 0 {
				t.Fatal("missing queued episode")
			}
			if media, err := items[start].Resolve(ctx); err == nil {
				media.Close()
				t.Fatal("queue switched when the pinned site lacked this episode")
			}
			queue.selection.set(sourceChoice{})
			queued, err := items[start].Resolve(ctx)
			checkPluginE2E(t, err)
			queued.Close()
			if queued.URL != snap.CurrentURL || queued.Resume != 37 || queued.PlaylistKey != oldURL.String() {
				t.Fatalf("queued episode opened %q at %.1fs with key %q", queued.URL, queued.Resume, queued.PlaylistKey)
			}
			a.media.catalog.clear()

			w := a.newWelcomeWindow("test")
			view := ui.NewTester(w.View(), 1440, 980)
			defer view.Close()
			w.OpenDetail(oldID)
			resume := i18n.Tf("welcome.detail.resumeEpisode", map[string]any{"season": 1, "episode": 966, "time": "00:37"})
			waitForPlugin(t, "resuming the matching dubbed edition on another route", func() bool {
				view.Frame()
				return view.HasText(resume) && view.HasText("First case") && view.HasText("Last case")
			})
			var played string
			w.OnOpenURL = func(raw string) { played = raw }
			checkPluginE2E(t, view.Click(resume))
			if played != want {
				t.Fatalf("resume URL = %q, want %q", played, want)
			}
			u, err := url.Parse(played)
			checkPluginE2E(t, err)
			playCtx, err := a.catalogPlaybackContext(ctx, u)
			checkPluginE2E(t, err)
			media, err := a.buildTrackedMedia(playCtx, library.MediaFile{SourceID: alternate.ID, Path: scenario.path})
			checkPluginE2E(t, err)
			defer media.Close()
			if media.Resume != 37 || media.URL != "https://example.org/"+scenario.path+".mp4" {
				t.Fatalf("opened %q at %.1fs", media.URL, media.Resume)
			}
		})
	}
}

func TestCatalogDetailDiscoversRoutesForMatchingEdition(t *testing.T) {
	dir := t.TempDir()
	const pluginID = "org.example.independent-sites"
	installV2(t, dir, pluginID, true, map[string]any{"permissions": []string{"beeplayer-source", "network-request"}, "allowedDomains": []string{"example.org"}}, `
const card = id => ({id, mediaKind:"series", title:id === "original" ? "Orchard" : "Orchard（中配）", year:1996, externalIds:{tmdb:"9"}});
beeplayer.vfs.registerProvider({
 id:"catalog", name:"Independent sites", multiInstance:true, scan:false, scrape:false,
 library:{catalog:{version:1,categories:["series"]},playbackSourceFilter:"route",filters:[{id:"route",label:"Route"}]},
 list:()=>[], stat:path=>({path}), resolveStream:(path,c)=>({direct:true,url:"https://example.org/"+path, sourceLabel:c.playbackSource}),
 queryCatalog:()=>({items:[card("primary")]}),
 searchCatalog:r=>({items:r.sourceItemsOnly ? [card("primary"),card("backup"),card("original"),card("unnamed")] : [card("primary")]}),
 getCatalogDetail:r=>({
   card:{...card(r.id),overview:r.id === "backup" ? "Shared synopsis" : ""},
   seasons:r.id === "backup" ? [{number:1,loaded:r.season===1},{number:2,loaded:r.season===2,episodeCount:1}] : [],
   defaultSeason:1,
   episodes:r.season === 2 ? [{name:"Next season",path:"backup/next",season:2,episode:1,sources:["backup"]}] : [
     {name:"Case 967",path:r.id+"/967",season:1,episode:967,sources:r.id==="unnamed"?[]:[r.id]},
     ...(r.id === "backup" ? [
       {name:"Case 966",path:"backup/966",season:1,episode:966,sources:["backup"]}
     ] : [])
   ]
 })
});`)
	a := v2App(t, dir, pluginID)
	ctx := t.Context()
	src, err := a.AddVFSSource(ctx, welcome.SourceConfig{Kind: welcome.SourcePlugin, PluginID: pluginID, ProviderKey: "catalog"})
	checkPluginE2E(t, err)
	lib := welcomeLibrary{welcomeBridge{app: a}}
	page, err := lib.CatalogPage(ctx, src.ID, vfs.CatalogQueryRequest{}, false)
	checkPluginE2E(t, err)
	id := page.Items[0].ID
	detail, err := lib.CatalogDetail(ctx, id, "", "", false)
	checkPluginE2E(t, err)
	lib.DiscoverCatalogDetailRoutes(ctx, id, 1)
	first := lib.CatalogDetailWithProgress(&detail.Detail)
	if len(first.Seasons) != 2 || first.Seasons[1].Number != 2 || first.Seasons[1].EpisodeCount != 1 || len(first.Seasons[1].Episodes) != 0 {
		t.Fatalf("missing season tab or eager load: %+v", first.Seasons)
	}
	// Reopen the cached detail and select the season that only the other card offers.
	w := a.newWelcomeWindow("test")
	view := ui.NewTester(w.View(), 402, 874)
	defer view.Close()
	w.OpenDetail(id)
	tab := i18n.Tf("welcome.detail.seasonNum", map[string]any{"num": 2})
	waitForPlugin(t, "merged season tab", func() bool {
		view.Frame()
		return view.HasText(tab)
	})
	// Finish the detail transition before hit testing the compact viewport.
	view.Advance(500 * time.Millisecond)
	if r, ok := view.Find(tab); ok && r.Y+r.H > 810 {
		view.Scroll(ui.Point{X: 200, Y: 460}, 0, r.Y-560)
		view.Frame()
	}
	checkPluginE2E(t, view.Click(tab))
	play := i18n.Tf("welcome.detail.playEpisode", map[string]any{"season": 2, "episode": 1})
	waitForPlugin(t, "play action on the additional season", func() bool {
		view.Frame()
		return view.HasText(play)
	})
	var played string
	w.OnOpenURL = func(raw string) { played = raw }
	checkPluginE2E(t, view.Click(play))
	if want := catalogPlayURL(library.CatalogItemID(src.ID, "backup"), src.ID, "backup/next", ""); played != want {
		t.Fatalf("wrong default playback route: got %q, want %q", played, want)
	}
	merged := lib.CatalogDetailWithProgress(&detail.Detail)
	t.Run("user gets missing episodes and seasons on the original detail", func(t *testing.T) {
		// Given the primary has only episode 967 and a different edition is also available.
		// When the open detail receives a progress update after automatic discovery.
		again := lib.CatalogDetailWithProgress(&detail.Detail)
		// Then each episode occurs once, in order, and keeps its own playback identity.
		for _, d := range []*welcome.MediaDetail{merged, again} {
			if d.ID != id || len(d.Seasons) != 2 || len(d.Seasons[0].Episodes) != 2 || len(d.Seasons[1].Episodes) != 1 ||
				d.EpisodeCount != 3 || d.UnwatchedCount != 3 || d.Overview != "Shared synopsis" {
				t.Fatalf("incomplete work: %q, %d episodes, %d unwatched in %d seasons", d.Overview, d.EpisodeCount, d.UnwatchedCount, len(d.Seasons))
			}
			first, next := d.Seasons[0].Episodes[0], d.Seasons[1].Episodes[0]
			if first.EpisodeNum != 966 || first.ID != library.MediaFileID(src.ID, "backup/966") ||
				first.PlayURL != catalogPlayURL(library.CatalogItemID(src.ID, "backup"), src.ID, "backup/966", "") ||
				next.SeasonNum != 2 || next.EpisodeNum != 1 || next.RemotePath != "backup/next" {
				t.Fatalf("wrong playback paths: %+v, %+v", first, next)
			}
		}
		if detail.Detail.EpisodeCount != 1 || len(detail.Detail.Seasons) != 1 || len(detail.Detail.Seasons[0].Episodes[0].Versions) != 1 {
			t.Fatal("merging mutated the provider page")
		}
	})
	if t.Failed() {
		return
	}
	// The plugin's other card with no site list must not create a third route.
	ep := merged.Seasons[0].Episodes[1]
	if len(ep.Versions) != 2 || ep.Versions[0].Label != "primary" || ep.Versions[1].Label != "backup" || ep.PlayURL != detail.Detail.Seasons[0].Episodes[0].PlayURL {
		t.Fatalf("unexpected routes on E967: %+v", ep.Versions)
	}
	selected, err := url.Parse(ep.Versions[1].PlayURL)
	checkPluginE2E(t, err)
	playCtx, err := a.catalogPlaybackContext(ctx, selected)
	checkPluginE2E(t, err)
	media, err := a.buildTrackedMedia(playCtx, library.MediaFile{SourceID: src.ID, Path: "backup/967"})
	checkPluginE2E(t, err)
	defer media.Close()
	if !media.SourcePinned || media.URL != "https://example.org/backup/967" {
		t.Fatalf("picked the wrong route: %q", media.URL)
	}
}
