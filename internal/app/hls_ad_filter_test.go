package app

import (
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/library"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/ui/welcome"
	"github.com/nexmoe/BeePlayer/internal/vfs"
)

// Surface: JS provider, library scan and online detail entry points, native
// libmpv, real multiplexed HLS and two local CDNs with distinct ad policies.
func TestHLSAdFilterPlayback(t *testing.T) {
	useBundledLibMPV(t)
	encoder, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip(err)
	}
	assets := t.TempDir()
	cmd := exec.CommandContext(t.Context(), encoder, "-v", "error", "-f", "lavfi", "-i", "testsrc2=size=320x180:rate=24:duration=20",
		"-f", "lavfi", "-i", "sine=d=20", "-c:a", "aac", "-c:v", "libx264", "-preset", "ultrafast", "-g", "48", "-hls_time", "2", "-hls_playlist_type", "vod", "film.m3u8")
	cmd.Dir = assets
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatal(err, string(out))
	}
	data, err := os.ReadFile(filepath.Join(assets, "film.m3u8"))
	checkPluginE2E(t, err)
	for _, tc := range []struct {
		name                            string
		index, cache, preload, recovery bool
	}{
		{"index without preload", true, true, false, false},
		{"catalog without cache", false, false, true, false},
		{"catalog failover", false, true, true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var ads atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				route, file, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, "/"), "/")
				switch {
				case file == "film.m3u8":
					w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
					fmt.Fprint(w, strings.Replace(string(data), "film0.ts\n", "film0.ts\n#EXTINF:2,\ninsert/"+route+".ts\n", 1))
					return
				case strings.HasPrefix(file, "insert/"):
					ads.Add(1)
					http.Error(w, "insert requested", 500)
					return
				case tc.recovery && route == "fast" && file != "film0.ts" && file != "film1.ts":
					select {
					case <-r.Context().Done():
					case <-time.After(13 * time.Second):
					}
					return
				case route == "backup" && file == "film0.ts":
					select {
					case <-r.Context().Done():
						return
					case <-time.After(120 * time.Millisecond):
					}
				}
				http.ServeFile(w, r, filepath.Join(assets, file))
			}))
			defer srv.Close()
			const id = "org.example.adfilter"
			script := fmt.Sprintf(`const card={id:"feature",mediaKind:"movie",title:"Catalog feature"};
			const route=name=>({
				url:%q+"/"+name+"/film.m3u8",format:"hls",sourceGroup:"film",sourceLabel:name,language:"en",
				adFilter:{adPaths:["/"+name+"/insert/"],fingerprints:[],foreignBlockMaxSeconds:0}
			});
			let stale=true;
			beeplayer.vfs.registerProvider({
				id:"movies",name:"Movies",multiInstance:true,scan:false,scrape:false,
				library:{catalog:{version:1,categories:["movies"]}},
				list:()=>[],listForScan:()=>[{path:"indexed",name:"Indexed feature",mediaKind:"movie"}],
				stat:path=>({path,name:"Film",mediaKind:"movie"}),
				queryCatalog:()=>({items:[card]}),
				getCatalogDetail:()=>({card,episodes:[{name:"Film",path:"online"}]}),
				resolveStream:()=>{
					if(stale){stale=false;return {url:%q+"/expired/film.m3u8",expiresAt:1};}
					const result=route("fast");
					if(%t)result.alternatives=[route("backup")];
					return result;
				}
			});`, srv.URL, srv.URL, tc.recovery)
			dir := t.TempDir()
			installV2(t, dir, id, true, map[string]any{"permissions": []string{"beeplayer-source", "network-request"}, "allowedDomains": []string{"127.0.0.1"}}, script)
			a := v2App(t, dir, id)
			configureV2Player(t, a)
			disableV2BuiltinMetadata(t, a)
			checkPluginE2E(t, a.Config.Set(config.KeyEnableCache, tc.cache))
			checkPluginE2E(t, a.Config.Set(config.KeyHLSPreload, tc.preload))
			checkPluginE2E(t, a.Config.Set(config.KeyCachePauseWait, 1.0))
			checkPluginE2E(t, a.Config.Set(config.KeyTempStorageFolder, t.TempDir()))
			ctx := t.Context()
			src, err := a.AddVFSSource(ctx, welcome.SourceConfig{Kind: welcome.SourcePlugin, Name: "Movies", PluginID: id})
			checkPluginE2E(t, err)
			var file library.MediaFile
			if tc.index {
				_, err = a.ScanSource(ctx, src.ID)
				checkPluginE2E(t, err)
				file, err = a.LibraryDB.FindMediaFile(ctx, src.ID, "indexed")
				checkPluginE2E(t, err)
			} else {
				lib := welcomeLibrary{welcomeBridge{app: a}}
				page, err := lib.CatalogPage(ctx, src.ID, vfs.CatalogQueryRequest{Category: "all", Limit: 30}, false)
				checkPluginE2E(t, err)
				if len(page.Items) != 1 {
					t.Fatal("catalog card missing")
				}
				detail, err := lib.CatalogDetail(ctx, page.Items[0].ID, "", "", false)
				checkPluginE2E(t, err)
				u, err := url.Parse(detail.Detail.PlayURL)
				checkPluginE2E(t, err)
				ctx, err = a.catalogPlaybackContext(ctx, u)
				checkPluginE2E(t, err)
				file = library.MediaFile{SourceID: src.ID, Path: u.Query().Get("path")}
				if file.Path != "online" {
					t.Fatal("online entry path missing")
				}
			}
			media, err := a.buildTrackedMedia(ctx, file)
			checkPluginE2E(t, err)
			if media.AdFilter == nil || !strings.HasSuffix(media.URL, "/fast/film.m3u8") ||
				(tc.recovery && (media.Routes.Status().Alternatives != 1 || media.Routes.ExpectedTimeline == [32]byte{})) {
				media.Close()
				t.Fatalf("missing per-source rules or recovery proof: %+v", media.Routes.Status())
			}
			c := a.Players.NewPlayerCoreWithOptions(nil)
			defer c.Shutdown()
			checkPluginE2E(t, c.OpenTrackedMedia(media))
			if !awaitPluginCondition(15*time.Second, func() bool {
				s := c.Info.Snapshot()
				return s.State == model.StatePlaying && !s.Seeking && s.Position > 0 && math.Abs(s.Duration-20) < .25 &&
					(!tc.recovery || s.Quality.Switches == 1 && s.Quality.Route == "backup")
			}) {
				s := c.Info.Snapshot()
				t.Fatalf("playback state=%v position=%.2f duration=%.2f route=%s switches=%d insertRequests=%d", s.State, s.Position, s.Duration, s.Quality.Route, s.Quality.Switches, ads.Load())
			}
			checkPluginE2E(t, c.SeekAbsolute(12, true))
			if !awaitPluginCondition(6*time.Second, func() bool {
				s := c.Info.Snapshot()
				sync, err := c.MPV.GetDouble("avsync")
				return s.State == model.StatePlaying && !s.Seeking && s.Position >= 12 && s.Position < 15 && err == nil && math.Abs(sync) < .15
			}) || ads.Load() != 0 {
				s := c.Info.Snapshot()
				t.Fatalf("seek position=%.2f AV sync=%.2f insertRequests=%d", s.Position, s.AVSync, ads.Load())
			}
		})
	}
}
