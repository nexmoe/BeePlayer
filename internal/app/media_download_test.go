package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/ipc"
	"github.com/nexmoe/BeePlayer/internal/library"
	"github.com/nexmoe/BeePlayer/internal/ui/welcome"
	"github.com/nexmoe/BeePlayer/internal/vfs"
)

// Surface: native detail and Downloads bridge, JS catalog, HTTP Range, SQLite and offline playback.
func TestCatalogOfflineMedia(t *testing.T) {
	ctx := t.Context()
	audio := pluginE2EWave()
	probeStarted := make(chan struct{}, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer offline-secret" || r.URL.Query().Get("sig") != "temporary-signature" {
			http.Error(w, "denied", 403)
			return
		}
		if r.URL.Path == "/slow.wav" {
			select {
			case probeStarted <- struct{}{}:
			default:
			}
			<-r.Context().Done()
			return
		}
		if r.URL.Path == "/redirect.wav" {
			http.Redirect(w, r, "/live.m3u8?sig=temporary-signature", http.StatusTemporaryRedirect)
			return
		}
		if r.URL.Path == "/live.m3u8" {
			w.Header().Set("Content-Type", "application/octet-stream")
			http.ServeContent(w, r, "playlist", time.Time{}, bytes.NewReader(audio))
			return
		}
		if r.URL.Path == "/wrong.wav" {
			w.Header().Set("Content-Type", "video/mp4")
			fmt.Fprint(w, "#EXTM3U\n#EXTINF:3,\nout.ts\n")
			return
		}
		if r.URL.Path != "/file.wav" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "audio/wav")
		http.ServeContent(w, r, "file.wav", time.Time{}, bytes.NewReader(audio))
	}))
	t.Cleanup(server.Close)
	dir := t.TempDir()
	const pluginID = "org.example.downloads"
	installV2(t, dir, pluginID, true, map[string]any{"permissions": []string{"beeplayer-source", "network-request"}, "allowedDomains": []string{"127.0.0.1"}}, fmt.Sprintf(`
    const card=id=>({id,title:"Title "+id,mediaKind:id,year:2022});
    const entry=(path,n)=>({path,name:"Episode "+n,season:1,episode:n,sources:["File","Live"]});
    beeplayer.vfs.registerProvider({
      id:"archive",name:"Archive",multiInstance:true,scan:false,scrape:false,
      library:{catalog:{version:1,categories:["movies","series"]},playbackSourceFilter:"route",filters:[{id:"route",label:"Route"}]},
      queryCatalog:()=>({items:[card("movie"),card("series")]}),
      getCatalogDetail:r=>({card:card(r.id),episodes:r.id==="movie"?[entry("movie",1)]:[entry("series/1",1),entry("series/2",2)]}),
      list:()=>{throw Error("catalog navigation has no filesystem")},stat:path=>({path,live:path==="live"}),
      resolveStream:(path,c)=>{
        if(path==="offline")throw new Error("unavailable");
        const route=c.playbackSource||((path==="movie"||path==="mcp.wav")?"File":"Live");
        const name=path==="redirect"?"redirect.wav":path==="slow"?"slow.wav":path==="wrong"?"wrong.wav":route==="Live"?"feed.m3u8":"file.wav";
        return {url:%q+"/"+name+"?sig=temporary-signature",headers:{Authorization:"Bearer offline-secret"},direct:true,sourceLabel:route}
      }
    })`, server.URL))
	a := v2App(t, dir, pluginID)
	checkPluginE2E(t, a.Config.Set(config.KeyDownloadDir, t.TempDir()))
	disableV2BuiltinMetadata(t, a)
	src, err := a.AddVFSSource(ctx, welcome.SourceConfig{Kind: welcome.SourcePlugin, Name: "Archive", PluginID: pluginID})
	checkPluginE2E(t, err)
	lib := welcomeLibrary{welcomeBridge{app: a}}
	downloads := welcomeDownloads{lib.welcomeBridge}
	t.Run("user cannot queue live channels or save playlists as offline files", func(t *testing.T) {
		// Given a live channel, an adaptive playlist and a playlist disguised as media.
		for _, name := range []string{"live", "feed", "wrong", "playlist.mpd", "redirect"} {
			// When attempting to queue each directly.
			if _, err := a.EnqueueDownload(ctx, src.ID, name); !errors.Is(err, fs.ErrInvalid) {
				t.Errorf("wanted invalid media for %s, got %v", name, err)
			}
		}
		// Then no unusable offline copies appear.
		rows, err := a.LibraryDB.ListDownloads(ctx)
		checkPluginE2E(t, err)
		if len(rows) != 0 {
			t.Fatalf("unexpected tasks: %+v", rows)
		}
	})
	t.Run("user cannot download stale or malformed links from a previous detail", func(t *testing.T) {
		// Given a valid source but an invalid or no longer accessible selection.
		for _, raw := range []string{"%", "https://example.invalid/film", "beeplayer-file:gone", catalogPlayURL("catalog:gone", src.ID, "gone", "File"), sourcePlayURL(src.ID, "../gone")} {
			// When the user retries the same link after navigation.
			if downloads.CanDownload(ctx, raw, src.ID, "") || downloads.EnqueueMedia(ctx, raw, src.ID, "", "") == nil {
				t.Errorf("accepted invalid selection %q", raw)
			}
		}
		if downloads.CanDownload(ctx, sourcePlayURL(src.ID, "offline"), src.ID, "offline") {
			t.Error("offline source still offered")
		}
		// Then no download was added and the original file remains available.
		if downloads.ActiveCount() != 0 || !downloads.CanDownload(ctx, "", src.ID, "movie") {
			t.Fatal("stale selection affected the current file")
		}
	})
	t.Run("user dismisses a slow probe without leaving any downloads", func(t *testing.T) {
		// Given a server holding open a request for an opaque media file.
		probe, cancel := context.WithCancel(ctx)
		defer cancel()
		result := make(chan bool, 1)
		go func() { result <- downloads.CanDownload(probe, sourcePlayURL(src.ID, "slow"), src.ID, "slow") }()
		select {
		case <-probeStarted:
		case <-time.After(3 * time.Second):
			t.Fatal("server did not receive media probe")
		}
		// When the user dismisses the menu.
		cancel()
		// Then the outstanding operation exits without a task.
		select {
		case ok := <-result:
			if ok || len(downloads.ListTasks()) != 0 {
				t.Fatal("cancelled request became a download")
			}
		case <-time.After(3 * time.Second):
			t.Fatal("probe ignored cancellation")
		}
	})
	page, err := lib.CatalogPage(ctx, src.ID, vfs.CatalogQueryRequest{}, false)
	checkPluginE2E(t, err)
	if len(page.Items) != 2 {
		t.Fatalf("expected both titles: %+v", page.Items)
	}
	for _, card := range page.Items {
		t.Run("user downloads and reopens a catalog "+string(card.Kind)+" without a scan", func(t *testing.T) {
			// Given a movie file and a second episode whose default route is a playlist.
			d, err := lib.CatalogDetail(ctx, card.ID, "", "", false)
			checkPluginE2E(t, err)
			raw, name := d.Detail.PlayURL, d.Detail.RemotePath
			if card.Kind == welcome.MediaSeries {
				ep := d.Detail.Seasons[0].Episodes[1]
				raw, name = ep.PlayURL, ep.RemotePath
				if downloads.CanDownload(ctx, raw, src.ID, name) {
					t.Fatal("default playlist offered")
				}
				raw = catalogPlayURL(card.ID, src.ID, name, "File")
			}
			if !downloads.CanDownload(ctx, raw, src.ID, name) || downloads.CanDownload(ctx, raw, src.ID, name+"-other") || downloads.CanDownload(ctx, raw, src.ID+"-other", name) {
				t.Fatal("incorrect availability for selected file")
			}
			// When the queue is suspended during playback, the controls must update the open page.
			a.Downloads.SetPlaybackActive(true)
			defer a.Downloads.SetPlaybackActive(false)
			checkPluginE2E(t, downloads.EnqueueMedia(ctx, raw, src.ID, name, card.Title))
			var id string
			for _, row := range downloads.ListTasks() {
				if row.RemotePath == name {
					id = row.ID
				}
			}
			if id == "" || downloads.ActiveCount() != 1 || !lib.CatalogDetailWithProgress(&d.Detail).IsDownloading {
				t.Fatal("queued selection not shown")
			}
			checkPluginE2E(t, downloads.Pause(id))
			if lib.CatalogDetailWithProgress(&d.Detail).IsDownloading {
				t.Fatal("paused file marked as downloading")
			}
			checkPluginE2E(t, downloads.Resume(id))
			a.Downloads.SetPlaybackActive(false)
			var task welcome.DownloadTaskView
			waitForPlugin(t, "file available offline", func() bool {
				for _, row := range downloads.ListTasks() {
					if row.RemotePath == name {
						task = row
						return row.State == welcome.DownloadCompleted
					}
				}
				return false
			})
			data, err := os.ReadFile(task.LocalPath)
			checkPluginE2E(t, err)
			if !bytes.Equal(data, audio) || task.TotalBytes != int64(len(audio)) || task.DoneBytes != task.TotalBytes || task.MediaID != card.ID || task.Title != card.Title {
				t.Fatalf("wrong file or details: %+v", task)
			}
			rows, err := a.LibraryDB.ListDownloads(ctx)
			checkPluginE2E(t, err)
			if strings.Contains(fmt.Sprint(rows), "temporary-signature") || strings.Contains(fmt.Sprint(rows), "offline-secret") {
				t.Fatal("stored credentials")
			}
			// Then a pinned download only marks that route as available offline.
			if card.Kind == welcome.MediaSeries {
				updated := lib.CatalogDetailWithProgress(&d.Detail)
				ep := updated.Seasons[0].Episodes[1]
				if !ep.IsOffline || len(ep.Versions) != 2 || !ep.Versions[0].IsLocalCopy || ep.Versions[1].IsLocalCopy {
					t.Errorf("offline copy on wrong route: %+v", ep.Versions)
				}
				if d.Detail.Seasons[0].Episodes[1].Versions[0].IsLocalCopy {
					t.Error("refresh changed an immutable detail")
				}
			}
			// Then opening from Downloads restores the original episode and shared progress key.
			u, err := url.Parse(task.PlayURL)
			checkPluginE2E(t, err)
			if card.Kind == welcome.MediaSeries && (u.Query().Get("route") != "File" || task.Route != "File" || task.Subtitle != "S1 E2 · Episode 2") {
				t.Fatalf("lost route or episode: %+v", task)
			}
			play, err := a.catalogPlaybackContext(ctx, u)
			checkPluginE2E(t, err)
			m, err := a.buildTrackedMedia(play, library.MediaFile{SourceID: src.ID, Path: name})
			checkPluginE2E(t, err)
			defer m.Close()
			if !m.OfflineCopy || m.URL != task.LocalPath || m.MediaKey != library.MediaFileID(src.ID, name) || u.Query().Get("catalog") != card.ID {
				t.Fatalf("wrong offline playback: %q %q", m.URL, m.MediaKey)
			}
		})
	}
	t.Run("user downloads a pinned indexed movie and cannot silently switch to a removed route", func(t *testing.T) {
		// Given a scanned movie whose automatic route is an HLS playlist.
		p := &vfs.PluginClassification{Provider: pluginID + "/archive", Filters: []vfs.PluginLibraryFilter{
			{PluginLibraryField: vfs.PluginLibraryField{ID: "route", Label: "Route"}, Values: []string{"File", "Live"}},
		}}
		item := library.MediaItem{ID: "indexed", Kind: "movie", Title: "Evening", MetadataJSON: library.EncodeMediaMetadata(library.MediaMetadata{PluginLibrary: p})}
		f := library.MediaFile{ID: library.MediaFileID(src.ID, "indexed"), ItemID: item.ID, SourceID: src.ID, Path: "indexed"}
		checkPluginE2E(t, a.LibraryDB.PutMediaItem(ctx, item))
		checkPluginE2E(t, a.LibraryDB.PutMediaFile(ctx, f))
		// When choosing the direct file version on the indexed detail.
		d, ok := lib.GetDetail(item.ID)
		if !ok || len(d.Versions) != 3 {
			t.Fatalf("missing indexed movie versions: %+v", d)
		}
		raw := filePlayURL(f) + "?playbackSource=File"
		for _, bad := range []string{filePlayURL(f), filePlayURL(f) + "?playbackSource=Live", filePlayURL(f) + "?playbackSource=Removed", filePlayURL(f) + "?route=File"} {
			if downloads.CanDownload(ctx, bad, src.ID, f.Path) {
				t.Errorf("invalid route offered: %s", bad)
			}
		}
		if !downloads.CanDownload(ctx, raw, src.ID, f.Path) {
			t.Fatal("valid indexed file route was rejected")
		}
		checkPluginE2E(t, downloads.EnqueueMedia(ctx, raw, src.ID, f.Path, item.Title))
		// Then only the selected route is saved, and it can be removed independently.
		var task welcome.DownloadTaskView
		waitForPlugin(t, "pinned movie", func() bool {
			for _, dl := range downloads.ListTasks() {
				if dl.RemotePath == f.Path {
					task = dl
					return dl.State == welcome.DownloadCompleted
				}
			}
			return false
		})
		if task.PlayURL != raw || task.Route != "File" {
			t.Fatalf("wrong pinned download: %+v", task)
		}
		checkPluginE2E(t, downloads.Delete(task.ID))
	})
	t.Run("user sees corrected titles in Downloads without changing the saved route", func(t *testing.T) {
		// Given a downloaded second episode whose provider supplied a placeholder title.
		var before welcome.DownloadTaskView
		for _, row := range downloads.ListTasks() {
			if row.RemotePath == "series/2" {
				before = row
			}
		}
		// When the user corrects the match in the current metadata language.
		_, err := a.LibraryDB.RematchWork(ctx, before.MediaID, library.MediaItem{
			Kind: "series", Title: "Orchard", ScrapeLocked: true,
			MetadataJSON: library.EncodeMediaMetadata(library.MediaMetadata{ScrapeLanguage: a.scrapeLanguage()}),
		}, []library.Episode{{SeasonNum: 1, EpisodeNum: 2, Title: "Nightfall"}})
		checkPluginE2E(t, err)
		// Then the updated title and episode identify the same saved file and station.
		for _, row := range downloads.ListTasks() {
			if row.ID == before.ID {
				if row.Title != "Orchard" || row.Subtitle != "S1 E2 · Nightfall" || row.PlayURL != before.PlayURL || row.LocalPath != before.LocalPath {
					t.Fatalf("download after correction: %+v", row)
				}
				return
			}
		}
		t.Fatal("download missing after correction")
	})
	t.Run("MCP downloads report completion and support cancellation", func(t *testing.T) {
		call := func(method string, p ipc.DesktopParams) desktopRow {
			t.Helper()
			params, err := json.Marshal(p)
			checkPluginE2E(t, err)
			response, _ := a.handleDev(ctx, ipc.DevRequest{Method: method, Params: params, MCP: true})
			if !response.OK {
				t.Fatalf("%s: %+v", method, response)
			}
			var data desktopRow
			checkPluginE2E(t, json.Unmarshal(response.Data, &data))
			return data
		}
		started := call("download_start", ipc.DesktopParams{SourceID: src.ID, Path: "mcp.wav"})
		id := started["downloads"].([]any)[0].(map[string]any)["downloadId"].(string)
		t.Cleanup(func() {
			// This parent test restarts the app itself. The task is removed below on success.
			if !a.closing.Load() {
				if _, err := a.LibraryDB.GetDownload(ctx, id); err == nil {
					_ = a.Downloads.Delete(ctx, id)
				}
			}
		})
		waitForPlugin(t, "MCP download completion", func() bool {
			task := call("download_get", ipc.DesktopParams{DownloadID: id})["download"].(map[string]any)
			return task["state"] == "completed" && task["doneBytes"] == float64(len(audio))
		})
		checkPluginE2E(t, a.Downloads.Delete(ctx, id))
		const paused = "mcp-paused-fixture"
		checkPluginE2E(t, a.LibraryDB.PutDownload(ctx, library.Download{ID: paused, SourceID: src.ID, RemotePath: "paused.wav", State: "paused"}))
		call("download_control", ipc.DesktopParams{DownloadID: paused, Action: "cancel"})
		if task := call("download_get", ipc.DesktopParams{DownloadID: paused})["download"].(map[string]any); task["state"] != "cancelled" {
			t.Fatalf("download was not cancelled: %+v", task)
		}
		checkPluginE2E(t, a.Downloads.Delete(ctx, paused))
	})
	t.Run("user reopens a saved episode after restart without the network", func(t *testing.T) {
		// Given no previous playback progress, a stopped server, and no live detail session.
		plays, err := a.LibraryDB.PersonalCatalog(ctx)
		checkPluginE2E(t, err)
		if len(plays.Plays) != 0 {
			t.Fatal("downloading created fake history")
		}
		checkPluginE2E(t, a.Shutdown())
		// A late click from the discarded window must not reactivate the old source.
		raw := sourcePlayURL(src.ID, "movie")
		if downloads.CanDownload(ctx, raw, src.ID, "movie") || downloads.EnqueueMedia(ctx, raw, src.ID, "movie", "Movie") == nil {
			t.Fatal("closed window started a transfer")
		}
		server.Close()
		restarted := v2App(t, dir, pluginID)
		checkPluginE2E(t, restarted.ensureMediaPlatform())
		rows := (welcomeDownloads{welcomeBridge{app: restarted}}).ListTasks()
		if len(rows) != 2 {
			t.Fatalf("expected exactly two downloads, got %d", len(rows))
		}
		// When opening the second episode from Downloads after restart.
		var task welcome.DownloadTaskView
		for _, r := range rows {
			if r.RemotePath == "series/2" {
				task = r
			}
		}
		u, err := url.Parse(task.PlayURL)
		checkPluginE2E(t, err)
		play, err := restarted.catalogPlaybackContext(ctx, u)
		checkPluginE2E(t, err)
		m, err := restarted.buildTrackedMedia(play, library.MediaFile{SourceID: src.ID, Path: task.RemotePath})
		checkPluginE2E(t, err)
		defer m.Close()
		// Then it opens its own bytes and episode key, and another pinned site cannot use them.
		if !m.OfflineCopy || m.URL != task.LocalPath || m.EpisodeID != library.MediaFileID(src.ID, "series/2") || m.SeriesID != task.MediaID {
			t.Fatalf("wrong reopened episode %q %q", m.SeriesID, m.EpisodeID)
		}
		other, err := restarted.DownloadResolver.ResolveRoute(ctx, src.ID, task.RemotePath, m.MediaKey, "Live")
		checkPluginE2E(t, err)
		if other.LocalPath != "" {
			t.Fatal("other pinned route reused the downloaded bytes")
		}
	})
}
