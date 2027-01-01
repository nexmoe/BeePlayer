package app

import (
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/library"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/ui/welcome"
	"github.com/nexmoe/BeePlayer/internal/vfs"
)

func TestCatalogPlaylistFromHistory(t *testing.T) {
	dir := t.TempDir()
	installTestCatalog(t, dir)
	a := v2App(t, dir, catalogTestID)
	ctx := t.Context()
	lib := welcomeLibrary{welcomeBridge{app: a}}
	src := addCatalog(t, a, "both", "Series")
	page, err := lib.CatalogPage(ctx, src.ID, vfs.CatalogQueryRequest{}, false)
	checkPluginE2E(t, err)
	id := page.Items[0].ID
	u, err := url.Parse(catalogPlayURL(id, src.ID, "catalog/ep-2", "South"))
	checkPluginE2E(t, err)
	selected, err := a.catalogPlaybackContext(ctx, u)
	checkPluginE2E(t, err)
	file := library.MediaFile{SourceID: src.ID, Path: "catalog/ep-2"}
	key := library.MediaFileID(src.ID, "catalog/ep-1")
	checkPluginE2E(t, a.LibraryDB.PutWatchProgress(ctx, library.WatchProgress{MediaKey: key, PositionSec: 18, DurationSec: 60}))
	items, index := a.buildSeriesPlaylist(selected, file)
	if index != 1 || len(items) != 2 {
		t.Fatalf("history at %d / %d", index, len(items))
	}
	if items[0].Title != "S01E01 · One" || items[1].Title != "S01E02 · Two" || items[0].Subtitle != "Series" || items[0].Progress != 18 || items[0].Duration != 60 || items[0].EpisodeID != key || items[0].ScopeKey != items[1].ScopeKey {
		t.Fatalf("incorrect tracked items: %+v", items)
	}
	for _, item := range items {
		if strings.Contains(item.PlaylistKey, "South") || strings.Contains(item.PlaylistKey, "temporary") || !strings.HasPrefix(item.PlaylistKey, "beeplayer-vfs:") {
			t.Fatal("transient URL or route leaked to playlist")
		}
	}
	n, err := a.Plugins.GlobalInstance(catalogTestID).Eval("counts.streams")
	checkPluginE2E(t, err)
	if n != int64(0) {
		t.Fatal("queue eagerly resolved streams")
	}
	cached, _ := lib.catalogView(id)
	if len(cached.episodes) != 1 || cached.episodes[0].Path != file.Path {
		t.Fatal("playlist moved the detail cursor")
	}
	// Metadata eviction must not invalidate a player's queue. A change of
	// subscription, however, must prevent any later resolver from running.
	a.media.catalog.clear()
	first, err := items[0].Resolve(ctx)
	checkPluginE2E(t, err)
	defer first.Close()
	if !strings.Contains(first.URL, "/South.mp4") || first.EpisodeID != key || first.Title != items[0].Title || first.Resume != 18 {
		t.Fatalf("wrong episode, position or route: %s / %.2f", first.Title, first.Resume)
	}
	checkPluginE2E(t, a.Plugins.Disable(catalogTestID))
	if stale, err := items[1].Resolve(ctx); err == nil {
		stale.Close()
		t.Fatal("inactive provider resolved another episode")
	}
}

func TestCatalogPlayerSwitchSource(t *testing.T) {
	useBundledLibMPV(t)
	encoder, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip(err)
	}
	dir := t.TempDir()
	cmd := exec.CommandContext(t.Context(), encoder, "-v", "error", "-f", "lavfi", "-i", "testsrc2=size=160x90:rate=24:duration=40", "-c:v", "libx264", "-preset", "ultrafast", "-g", "48", "-hls_time", "2", "-hls_playlist_type", "vod", "index.m3u8")
	cmd.Dir = dir
	if data, err := cmd.CombinedOutput(); err != nil {
		t.Fatal(err, string(data))
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Player-Route") != strings.Split(r.URL.Path, "/")[1] {
			http.Error(w, "missing route header", 403)
			return
		}
		http.ServeFile(w, r, filepath.Join(dir, filepath.Base(r.URL.Path)))
	}))
	defer server.Close()
	const pluginID = "org.example.playlist"
	installV2(t, dir, pluginID, true, map[string]any{"permissions": []string{"beeplayer-source", "network-request"}, "allowedDomains": []string{"127.0.0.1"}}, fmt.Sprintf(`
	const card={id:"show",title:"A series",mediaKind:"series"}
	const film={id:"film",title:"A film",mediaKind:"movie"}
	const ep=n=>({season:1,episode:n,name:"第"+n+"集",path:"catalog/show/ep-"+n,sources:["North","South","Broken"]})
	beeplayer.vfs.registerProvider({
		id:"queue", name:"Queue", multiInstance:true, scan:false, scrape:false,
		library:{catalog:{version:1,categories:["series","movies"]},playbackSourceFilter:"route",filters:[{id:"route",label:"Route"}]},
		queryCatalog:()=>({items:[card,film]}),
		getCatalogDetail:r=>r.id==="film"?{card:film,episodes:[
			{path:"catalog/film/film",name:"HD",sources:["North","South"]},
			{path:"catalog/film/cut",name:"Extended",sources:["South","North"]}
		]}:r.cursor?{card,episodes:[ep(3),ep(2)],nextCursor:"next"}:{card,episodes:[ep(2),ep(1)],nextCursor:"next"},
		list:()=>[],stat:path=>({path}),resolveStream:(path,c)=>{
			const site=c.playbackSource||"North"
			if (site==="Broken") throw Error("unavailable")
			return {direct:true,sourceLabel:site,format:"hls",url:%q+"/"+site+"/"+path+"/index.m3u8",headers:{"X-Player-Route":site}}
		}
	})`, server.URL))
	a := v2App(t, dir, pluginID)
	configureV2Player(t, a)
	checkPluginE2E(t, a.Config.Set(config.KeyTempStorageFolder, t.TempDir()))
	ctx := t.Context()
	lib := welcomeLibrary{welcomeBridge{app: a}}
	src, err := a.AddVFSSource(ctx, welcome.SourceConfig{Kind: welcome.SourcePlugin, PluginID: pluginID})
	checkPluginE2E(t, err)
	page, err := lib.CatalogPage(ctx, src.ID, vfs.CatalogQueryRequest{}, false)
	checkPluginE2E(t, err)
	u, err := url.Parse(catalogPlayURL(page.Items[0].ID, src.ID, "catalog/show/ep-2", ""))
	checkPluginE2E(t, err)
	play, err := a.catalogPlaybackContext(ctx, u)
	checkPluginE2E(t, err)
	checkPluginE2E(t, a.PlayVFS(play, src.ID, u.Query().Get("path")))
	c := a.Players.Active()
	defer c.Shutdown()
	wait := func(n int, label, selected string, state model.PlayerState) {
		t.Helper()
		if !awaitPluginCondition(9*time.Second, func() bool {
			s := c.Info.Snapshot()
			options, pin, active, switching := c.PlaybackSources()
			return len(options) == 3 && pin == selected && active == label && !switching && s.State == state && s.CurrentPlaylistIndex == n-1 && len(s.Playlist) == 3 && s.Duration > 30 && !s.Seeking && strings.Contains(s.CurrentURL, fmt.Sprintf("/%s/catalog/show/ep-%d/index.m3u8", label, n))
		}) {
			s := c.Info.Snapshot()
			opt, pin, active, busy := c.PlaybackSources()
			t.Fatalf("wanted ep %d on %s. got index %d/%d state=%v title=%q duration=%.1f choices=%v selected=%q active=%q busy=%t", n, label, s.CurrentPlaylistIndex, len(s.Playlist), s.State, s.Title, s.Duration, opt, pin, active, busy)
		}
	}
	wait(2, "North", "", model.StatePlaying)
	s := c.Info.Snapshot()
	if s.DisplayTitle(true) != "A series · 第2集" || s.Playlist[1].Title != "S01E02 · 第2集" || s.Playlist[2].Subtitle != "A series" {
		t.Fatalf("bad titles %s / %+v", s.DisplayTitle(true), s.Playlist)
	}
	checkPluginE2E(t, c.Pause())
	checkPluginE2E(t, c.SeekAbsolute(13, true))
	if !awaitPluginCondition(4*time.Second, func() bool {
		s := c.Info.Snapshot()
		return s.State == model.StatePaused && !s.Seeking && math.Abs(s.Position-13) < .5
	}) {
		t.Fatal("seek failed")
	}
	// The playlist menu must work after the welcome page has evicted its
	// detail, without starting a player, changing sites or moving the playhead.
	a.media.catalog.clear()
	type measurement struct {
		id      string
		size    model.StreamSize
		network model.StreamNetworkSample
	}
	before := c.Info.Snapshot()
	results := make(chan measurement, 3)
	recommended := make(chan string, 1)
	if !c.ProbePlaybackSources(ctx, before.SourceRevision, func(id string, size model.StreamSize, network model.StreamNetworkSample) {
		results <- measurement{id, size, network}
	}, func(id, label string) { recommended <- id + "/" + label }) {
		t.Fatal("could not probe active episode")
	}
	got := make(map[string]measurement)
	for range 3 {
		select {
		case m := <-results:
			got[m.id] = m
		case <-time.After(5 * time.Second):
			t.Fatal("timed out probing source choices")
		}
	}
	for _, site := range []string{"North", "South"} {
		m := got[site]
		if m.size.Bytes <= 0 || m.size.Resolution != "90p" || m.network.TTFBMillis <= 0 || m.network.BytesPerSecond <= 0 {
			t.Fatalf("missing source details for %s: %+v", site, m)
		}
	}
	if len(got) != 3 || len(recommended) != 1 || <-recommended != "North/North" || got["Broken"].size.Bytes != 0 {
		t.Fatalf("incorrect smart or failed source measurements: %+v", got)
	}
	if after := c.Info.Snapshot(); after.State != model.StatePaused || after.PlaybackGeneration != before.PlaybackGeneration || after.CurrentURL != before.CurrentURL || math.Abs(after.Position-before.Position) > .5 {
		t.Fatal("probing changed playback")
	}
	checkPluginE2E(t, c.SwitchPlaybackSource("Broken"))
	wait(2, "North", "", model.StatePaused)
	checkPluginE2E(t, c.SwitchPlaybackSource("South"))
	wait(2, "South", "South", model.StatePaused)
	if !awaitPluginCondition(4*time.Second, func() bool { return math.Abs(c.Info.Snapshot().Position-13) < .5 }) {
		t.Fatalf("lost paused progress: %f", c.Info.Snapshot().Position)
	}
	checkPluginE2E(t, c.Resume())
	checkPluginE2E(t, c.PlaylistNext())
	wait(3, "South", "South", model.StatePlaying)
	if c.ProbePlaybackSources(ctx, before.SourceRevision, func(string, model.StreamSize, model.StreamNetworkSample) {}, nil) {
		t.Fatal("accepted stale menu after navigating to next episode")
	}
	checkPluginE2E(t, c.SwitchPlaybackSource(""))
	wait(3, "North", "", model.StatePlaying)
	checkPluginE2E(t, c.PlayPlaylistIndex(0))
	wait(1, "North", "", model.StatePlaying)

	// Editions are choices in the same movie row, even if two share a site.
	page, err = lib.CatalogPage(ctx, src.ID, vfs.CatalogQueryRequest{}, false)
	checkPluginE2E(t, err)
	filmURL, err := url.Parse(catalogPlayURL(page.Items[1].ID, src.ID, "catalog/film/film", "North"))
	checkPluginE2E(t, err)
	film, err := a.catalogPlaybackContext(ctx, filmURL)
	checkPluginE2E(t, err)
	checkPluginE2E(t, a.PlayVFS(film, src.ID, filmURL.Query().Get("path")))
	filmCore := a.Players.Active()
	if filmCore != c {
		defer filmCore.Shutdown()
	}
	waitEdition := func(path, site string) {
		t.Helper()
		if !awaitPluginCondition(5*time.Second, func() bool {
			s := filmCore.Info.Snapshot()
			options, _, active, busy := filmCore.PlaybackSources()
			return len(s.Playlist) == 1 && s.Playlist[0].Title == "A film" && len(options) == 4 && active == site && !busy && strings.Contains(s.CurrentURL, "/catalog/film/"+path+"/index.m3u8")
		}) {
			t.Fatalf("missing movie edition %s on %s", path, site)
		}
	}
	waitEdition("film", "North")
	options, _, _, _ := filmCore.PlaybackSources()
	checkPluginE2E(t, filmCore.SwitchPlaybackSource(options[2].ID))
	waitEdition("cut", "South")
	// A manual switch should leave the automatic recommendation available,
	// and the two versions of the same station must report distinct IDs.
	filmResults := make(chan string, len(options))
	preview := make(chan string, 1)
	if !filmCore.ProbePlaybackSources(ctx, filmCore.Info.Snapshot().SourceRevision, func(id string, size model.StreamSize, _ model.StreamNetworkSample) {
		if size.Bytes <= 0 {
			t.Errorf("no size for movie option %q", id)
		}
		filmResults <- id
	}, func(id, label string) { preview <- id + "/" + label }) {
		t.Fatal("could not probe pinned movie")
	}
	seen := make(map[string]bool)
	for range options {
		select {
		case id := <-filmResults:
			seen[id] = true
		case <-time.After(5 * time.Second):
			t.Fatal("missing movie source probes")
		}
	}
	for _, option := range options {
		if !seen[option.ID] {
			t.Fatalf("missing edition %s", option.Label)
		}
	}
	if len(preview) != 1 || <-preview != options[3].ID+"/North" {
		t.Fatal("manual site replaced the automatic recommendation")
	}
	waitEdition("cut", "South")
}
