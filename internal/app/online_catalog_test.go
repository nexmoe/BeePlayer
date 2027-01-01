package app

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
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
	waitForPlugin(t, "automatically loaded second episode", hasText("Two"))
	loaded, ok := lib.catalogView(card.ID)
	if !ok || len(loaded.episodes) != 2 || !view.HasText("One") || view.HasText("More episodes") {
		t.Fatal("detail did not automatically load both episode pages")
	}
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
	waitForPlugin(t, "resume action for the second episode", hasText(resume))
	var played string
	w.OnOpenURL = func(raw string) { played = raw }
	checkPluginE2E(t, view.Click(resume))
	if want := catalogPlayURL(card.ID, src.ID, "catalog/ep-2", ""); played != want {
		t.Fatalf("resume opens %q, want %q", played, want)
	}
	// The open detail retains its loaded pages even if the shared cache evicts them.
	a.media.catalog.clear()
	origin := mediaOrigin{key: library.MediaFileID(src.ID, episodes[1].Path)}
	checkPluginE2E(t, a.writeMediaProgress(ctx, origin, player.TrackedProgress{Position: 25, Duration: 90, Paused: true}))
	resume = i18n.Tf("welcome.detail.resumeEpisode", map[string]any{"season": 1, "episode": 2, "time": "00:25"})
	waitForPlugin(t, "updated resume action after cache eviction", hasText(resume))
	w.PopDetail()
	view.Frame()
	w.OpenDetail(card.ID)
	waitForPlugin(t, "first page after reopening from the last episode", hasText("One"))
	if !view.HasText("Two") || !view.HasText(resume) {
		t.Fatal("reopening the detail lost the latest episode or resume action")
	}
}

func TestCatalogResumesScrapedEpisodeAfterSourceRemoval(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	installTestCatalog(t, dir)
	a := v2App(t, dir, catalogTestID)
	replacement := addCatalog(t, a, "both", "Orchard（中配）")
	b := welcomeLibrary{welcomeBridge{app: a}}
	page, err := b.CatalogPage(ctx, replacement.ID, vfs.CatalogQueryRequest{Category: "series"}, false)
	checkPluginE2E(t, err)
	card := page.Items[0]
	const oldSource, itemID, episodeID, fileID = "old-provider", "orchard-dubbed", "orchard-dubbed-2", "old-route"
	checkPluginE2E(t, a.LibraryDB.PutSource(ctx, library.Source{ID: oldSource, Kind: "local", Name: "Old source"}))
	checkPluginE2E(t, a.LibraryDB.PutMediaItem(ctx, library.MediaItem{ID: itemID, Kind: "series", Title: "Orchard（中配）", ExternalIDsJSON: `{"tmdb":"9"}`}))
	checkPluginE2E(t, a.LibraryDB.PutEpisode(ctx, library.Episode{ID: episodeID, SeriesID: itemID, SeasonNum: 1, EpisodeNum: 2}))
	checkPluginE2E(t, a.LibraryDB.PutMediaFile(ctx, library.MediaFile{ID: fileID, SourceID: oldSource, EpisodeID: episodeID, Path: "old-2.mkv"}))
	now := time.Now()
	checkPluginE2E(t, a.LibraryDB.PutWatchProgress(ctx, library.WatchProgress{
		MediaKey: fileID, PositionSec: 37, DurationSec: 90, LastPlayedAt: now,
	}))
	checkPluginE2E(t, a.LibraryDB.DeleteSource(ctx, oldSource))
	archived, err := a.LibraryDB.GetWatchProgress(ctx, episodeID)
	checkPluginE2E(t, err)
	if archived.PositionSec != 37 {
		t.Fatalf("archived episode progress = %v", archived.PositionSec)
	}
	if !slices.ContainsFunc(b.ContinueWatching(), func(item welcome.ContinueItem) bool {
		return item.MediaID == itemID && item.EpisodeNum == 2 && item.Position == 37*time.Second && item.URL == ""
	}) {
		t.Fatal("the archived checkpoint disappeared from Continue Watching")
	}
	original := library.CatalogPlayback{
		Record: library.CatalogRecord{SourceID: "original-audio", Card: vfs.CatalogCard{
			ID: "original", MediaKind: "series", ExternalIDs: map[string]string{"tmdb": "9"},
			PluginMetadata: vfs.PluginMetadata{Title: "Orchard"},
		}},
		Episode: vfs.CatalogEpisode{Path: "different/ep-2", Season: 1, Episode: 2},
	}
	checkPluginE2E(t, a.LibraryDB.PutCatalogProgress(ctx, original, library.WatchProgress{
		MediaKey:    library.MediaFileID(original.Record.SourceID, original.Episode.Path),
		PositionSec: 55, DurationSec: 90, LastPlayedAt: now.Add(time.Second),
	}))
	first, err := b.CatalogDetail(ctx, card.ID, "", "", false)
	checkPluginE2E(t, err)
	last, err := b.CatalogDetail(ctx, card.ID, first.NextCursor, "", false)
	checkPluginE2E(t, err)
	d := b.CatalogDetailWithProgress(&last.Detail)
	want := catalogPlayURL(card.ID, replacement.ID, "catalog/ep-2", "")
	if d.ResumeEpisode == nil || d.ResumeEpisode.EpisodeNum != 2 || d.ResumeEpisode.Progress != 37*time.Second || d.PlayURL != want {
		t.Fatalf("replacement detail did not resume the original dubbed episode: %+v", d.ResumeEpisode)
	}
	parsed, err := url.Parse(want)
	checkPluginE2E(t, err)
	playCtx, err := a.catalogPlaybackContext(ctx, parsed)
	checkPluginE2E(t, err)
	file := library.MediaFile{SourceID: replacement.ID, Path: "catalog/ep-2"}
	session := playCtx.Value(catalogSessionKey{}).(*catalogPlaybackSession)
	queue, start := a.catalogPlaylist(playCtx, session, file)
	if start < 0 || queue[start].Progress != 37 {
		t.Fatalf("replacement playlist missed the checkpoint: index %d", start)
	}
	media, err := a.buildTrackedMedia(playCtx, file)
	checkPluginE2E(t, err)
	defer media.Close()
	if media.Resume != 37 {
		t.Fatalf("replacement opened at %v seconds, want 37", media.Resume)
	}
}

func TestCatalogPersonalStateFollowsReplacementSource(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	installTestCatalog(t, dir)
	a := v2App(t, dir, catalogTestID)
	b := welcomeLibrary{welcomeBridge{app: a}}
	old := addCatalog(t, a, "both", "Orchard（中配）")
	replacement := addCatalog(t, a, "both", "Orchard国语版")
	oldPage, err := b.CatalogPage(ctx, old.ID, vfs.CatalogQueryRequest{Category: "series"}, false)
	checkPluginE2E(t, err)
	oldID := oldPage.Items[0].ID
	if on, err := b.ToggleFavorite(oldID); !on || err != nil {
		t.Fatalf("initial favorite = %v, %v", on, err)
	}
	page, err := b.CatalogDetail(ctx, oldID, "", "", false)
	checkPluginE2E(t, err)
	_, err = b.CatalogDetail(ctx, oldID, page.NextCursor, "", false)
	checkPluginE2E(t, err)
	legacyPath := "catalog/ep-2"
	legacyKey := library.MediaFileID(old.ID, legacyPath)
	checkPluginE2E(t, b.MarkWatched(oldID, legacyKey, true))
	langs := watchLanguages{Audio: "zh", Sub: "en"}
	checkPluginE2E(t, a.SyncV2.remember(ctx, legacyKey, langs))
	checkPluginE2E(t, a.DeleteVFSSource(ctx, old.ID))

	newPage, err := b.CatalogPage(ctx, replacement.ID, vfs.CatalogQueryRequest{Category: "series"}, false)
	checkPluginE2E(t, err)
	newCard := newPage.Items[0]
	if !newCard.Favorite || b.ResolveArchivedCatalogDetail(ctx, oldID) != newCard.ID {
		t.Fatal("the favorite did not follow its replacement")
	}
	legacyURL := catalogPlayURL(oldID, old.ID, legacyPath, "")
	u, err := url.Parse(legacyURL)
	checkPluginE2E(t, err)
	idx := b.indexPtr()
	m := historyPersonalMedia(idx, u)
	candidates := b.matchingCatalogRoutes(idx, m.work)
	if len(candidates) != 1 || candidates[0].id != newCard.ID {
		t.Fatalf("wrong history replacements: %d", len(candidates))
	}
	resolved, err := b.historyEpisode(ctx, m, candidates[0])
	checkPluginE2E(t, err)
	if resolved.Path != legacyPath || resolved.Episode != 2 {
		t.Fatalf("history rerouted to the wrong episode: %+v", resolved)
	}
	info := b.ResolveHistoryMetadata([]string{legacyURL})[legacyURL]
	if !info.HideFromContinue {
		t.Fatal("a marked watched episode leaked back into Continue Watching through history")
	}
	newKey := library.MediaFileID(replacement.ID, resolved.Path)
	newMedia := personalCatalogMedia(library.CatalogPlayback{Record: candidates[0].view.record, Episode: resolved})
	if got := a.SyncV2.preferredTrackLanguages(ctx, idx.languagePreferenceKeys(newMedia, newKey), newKey); got != langs {
		t.Fatalf("replacement language preference = %+v", got)
	}
	checkPluginE2E(t, b.MarkWatched(newCard.ID, newKey, false))
	for _, key := range []string{legacyKey, newKey} {
		p, err := a.LibraryDB.GetWatchProgress(ctx, key)
		checkPluginE2E(t, err)
		if p.Watched || p.PositionSec != 0 {
			t.Fatalf("old playback checkpoint remained after marking unwatched: %+v", p)
		}
	}
	checkPluginE2E(t, b.RemoveContinue(newKey))
	for _, key := range []string{legacyKey, newKey} {
		if _, err := a.LibraryDB.GetWatchProgress(ctx, key); !errors.Is(err, fs.ErrNotExist) {
			t.Fatalf("checkpoint still exists after removal: %s: %v", key, err)
		}
	}
	if on, err := b.ToggleFavorite(newCard.ID); on || err != nil {
		t.Fatalf("clearing the favorite from the replacement = %v, %v", on, err)
	}
	favorites, err := a.LibraryDB.ListFavorites(ctx)
	checkPluginE2E(t, err)
	if len(favorites) != 0 {
		t.Fatalf("stale favorites remain: %v", favorites)
	}
}

func installTestCatalog(t *testing.T, dir string) {
	t.Helper()
	installTestCatalogForWork(t, dir, "9")
}

func installTestCatalogForWork(t *testing.T, dir, tmdb string) {
	t.Helper()
	installV2(t, dir, catalogTestID, false, map[string]any{"permissions": []string{"beeplayer-source", "network-request", "ui-slots", "ui-modify"}, "allowedDomains": []string{"example.org"}}, `
 globalThis.counts={scans:0,details:0,streams:0,removed:""};
 function provider(id){
  const card=c=>({id:"item:with:colons",mediaKind:"series",title:c.config.name||id,artworkUrl:"https://example.org/cover?secret=bad",categories:["animation"],filters:{route:["North","South"]},externalIds:{tmdb:`+strconv.Quote(tmdb)+`}});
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
	// Count this plugin's subscriptions independently of Home-only catalogs.
	subscriptions := func(lib welcomeLibrary) []welcome.CatalogSource {
		return slices.DeleteFunc(lib.CatalogSources(), func(src welcome.CatalogSource) bool {
			return src.Schema.Catalog != nil && src.Schema.Catalog.HomeOnly
		})
	}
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
		if len(subscriptions(lib)) != 5 {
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
		checkPluginE2E(t, a.Plugins.Uninstall(catalogTestID))
		if len(subscriptions(lib)) != 0 {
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
	for _, key := range []string{"applecms", "drpy", "iptv", "opencinema"} {
		t.Run(key, func(t *testing.T) { testCatalogPackage(t, root, key) })
	}
}

func testCatalogPackage(t *testing.T, root, key string) {
	a := v2App(t, t.TempDir())
	id := "org.beeplayer." + key
	const version = "1.0.0"
	installed, err := a.Plugins.InstallPackage(filepath.Join(root, id+"-"+version+".beeplugin"))
	checkPluginE2E(t, err)
	checkPluginE2E(t, a.Plugins.PrepareInstalled(installed.Manifest.Identifier))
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
	page, err := lib.CatalogPage(ctx, row.ID, vfs.CatalogQueryRequest{Category: "all", Query: "海贼王", Limit: 20}, false)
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
	if !strings.HasPrefix(stream.URL, "https://media.example.org/") {
		t.Fatal("wrong stream")
	}
	t.Log("loaded", detail.Detail.EpisodeCount, "episodes")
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

func TestOnlineCatalogMultiSeasonDetail(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	const pluginID = "org.example.multiseason"
	installV2(t, dir, pluginID, false, map[string]any{"permissions": []string{"beeplayer-source", "network-request"}, "allowedDomains": []string{"example.org"}}, `
 globalThis.seasonRequests = [];
 beeplayer.vfs.registerProvider({
  id: "multi", name: "MultiSeason", scan: false, scrape: false,
  configSchema: { fields: [] },
  library: {
   catalog: { version: 1, categories: ["series"] },
   playbackSourceFilter: "route",
   filters: [{ id: "route", label: "线路" }],
  },
  list: () => [],
  stat: path => ({ path }),
  resolveStream: path => ({ direct: true, url: "https://example.org/" + path + ".m3u8" }),
  queryCatalog: () => ({ items: [{ id: "douban:37090480", mediaKind: "series", title: "十三邀 第九季", year: 2026, rating: 8.8, externalIds: { douban: "37090480" } }] }),
  getCatalogDetail: (req) => {
   seasonRequests.push(req.season || 0);
   const season = req.season || 9;
   const seasons = [
    { number: 1, displayTitle: "十三邀 第一季", year: 2016, rating: 8.4, overview: season === 1 ? "第一季详情简介" : "", externalIds: { douban: "26801784" }, loaded: season === 1 },
    { number: 8, displayTitle: "十三邀 第八季", year: 2024, rating: 9.2, overview: season === 8 ? "第八季详情简介" : "", externalIds: { douban: "36969257" }, loaded: season === 8 },
    { number: 9, displayTitle: "十三邀 第九季", year: 2026, rating: 8.8, overview: "第九季详情简介", externalIds: { douban: "37090480" }, loaded: season === 9 },
   ];
   const epBySeason = {
    1: [{ path: "catalog/douban:26801784/ep-1", name: "第01集", season: 1, episode: 1, sources: ["非凡资源"] }],
    8: [{ path: "catalog/douban:36969257/ep-1", name: "许知远重访许倬云", season: 8, episode: 1, sources: ["量子资源"] }],
    9: [
     { path: "catalog/douban:37090480/ep-1", name: "第01集", season: 9, episode: 1, sources: ["量子资源", "红牛资源"] },
     { path: "catalog/douban:37090480/ep-14", name: "第14集", season: 9, episode: 14, sources: ["红牛资源"] },
    ],
   };
   return {
    card: { id: "douban:37090480", mediaKind: "series", title: "十三邀", year: 2026, rating: 8.8, overview: "第九季详情简介", externalIds: { douban: "37090480" } },
    defaultSeason: 9,
    seasons,
    episodes: epBySeason[season] || [],
   };
  },
 });
 `)
	a := v2App(t, dir, pluginID)
	src, err := a.AddVFSSource(ctx, welcome.SourceConfig{Kind: welcome.SourcePlugin, PluginID: pluginID, ProviderKey: "multi"})
	checkPluginE2E(t, err)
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

	playS9 := i18n.Tf("welcome.detail.playEpisode", map[string]any{"season": 9, "episode": 1})
	waitForPlugin(t, "season 9 default selection", hasText(playS9))
	if !view.HasText("十三邀 第九季") {
		t.Fatal("expected hero title to resolve to Season 9 display title")
	}
	tab8 := i18n.Tf("welcome.detail.seasonNum", map[string]any{"num": 8})
	tab1 := i18n.Tf("welcome.detail.seasonNum", map[string]any{"num": 1})
	if !view.HasText(tab8) || !view.HasText(tab1) {
		t.Fatalf("expected consolidated season tabs %q and %q", tab1, tab8)
	}
	if view.HasText(i18n.Tf("welcome.detail.seasonNum", map[string]any{"num": 0})) {
		t.Fatal("unexpected Season 0 tab")
	}

	// Switching to Season 8 triggers on-demand loading and updates hero + CTA + episodes.
	checkPluginE2E(t, view.Click(tab8))
	playS8 := i18n.Tf("welcome.detail.playEpisode", map[string]any{"season": 8, "episode": 1})
	waitForPlugin(t, "season 8 lazy load", hasText(playS8))
	if !view.HasText("十三邀 第八季") || !view.HasText("第八季详情简介") {
		t.Fatal("expected hero metadata to update for Season 8")
	}
	if !view.HasText("1. 许知远重访许倬云") {
		t.Fatal("expected Season 8 episode title to render")
	}

	// Switching back to Season 9 uses the already-loaded episodes without losing them.
	tab9 := i18n.Tf("welcome.detail.seasonNum", map[string]any{"num": 9})
	checkPluginE2E(t, view.Click(tab9))
	waitForPlugin(t, "switch back to season 9", hasText(playS9))
	if !view.HasText("十三邀 第九季") {
		t.Fatal("expected Season 9 title after switching back")
	}
}
