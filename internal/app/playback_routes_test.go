package app

import (
	"context"
	"fmt"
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
	"github.com/nexmoe/BeePlayer/internal/player"
	"github.com/nexmoe/BeePlayer/internal/ui/welcome"
	"github.com/nexmoe/BeePlayer/internal/vfs"
)

func TestCatalogPlaybackRetryRefreshesRoutes(t *testing.T) {
	useBundledLibMPV(t)
	encoder, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip(err)
	}
	clip := filepath.Join(t.TempDir(), "episode.mp4")
	data, err := exec.CommandContext(t.Context(), encoder, "-v", "error", "-f", "lavfi", "-i",
		"testsrc2=size=320x180:rate=24:duration=5", "-c:v", "libx264", clip).CombinedOutput()
	if err != nil {
		t.Fatalf("encode fixture: %v: %s", err, data)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/Working.mp4" {
			http.NotFound(w, r)
			return
		}
		http.ServeFile(w, r, clip)
	}))
	t.Cleanup(server.Close)

	const pluginID = "org.example.retry-routes"
	dir := t.TempDir()
	installV2(t, dir, pluginID, true, map[string]any{
		"permissions": []string{"beeplayer-source", "network-request"}, "allowedDomains": []string{"127.0.0.1"},
	}, fmt.Sprintf(`
	const card = {id:"show", title:"Show", mediaKind:"series"};
	globalThis.workingSite = false;
	beeplayer.vfs.registerProvider({
		id:"shows", name:"Shows", scan:false, scrape:false,
		library:{catalog:{version:1,categories:["series"]},playbackSourceFilter:"site",filters:[{id:"site",label:"Site"}]},
		queryCatalog:()=>({items:[card]}),
		getCatalogDetail:()=>({card, episodes:[
			{path:"show/1", name:"Start", season:1, episode:1},
			{path:"show/2", name:"Next", season:1, episode:2, sources:workingSite?["Primary","Backup","Working"]:["Primary","Backup"]}
		]}),
		list:()=>[], stat:path=>({path}),
		resolveStream:(path,c)=>{
			const site=c.playbackSource||"Primary";
			return {direct:true,sourceLabel:site,sourceGroup:path,url:%q+"/"+site+".mp4"};
		}
	});`, server.URL))
	a := v2App(t, dir, pluginID)
	configureV2Player(t, a)
	disableV2BuiltinMetadata(t, a)
	checkPluginE2E(t, a.Config.Set(config.KeyPauseWhenOpen, true))
	ctx := t.Context()
	b := welcomeLibrary{welcomeBridge{app: a}}
	src, err := a.AddVFSSource(ctx, welcome.SourceConfig{Kind: welcome.SourcePlugin, PluginID: pluginID, ProviderKey: "shows"})
	checkPluginE2E(t, err)
	page, err := b.CatalogPage(ctx, src.ID, vfs.CatalogQueryRequest{}, false)
	checkPluginE2E(t, err)
	card := page.Items[0]
	detail, err := b.CatalogDetail(ctx, card.ID, "", "", false)
	checkPluginE2E(t, err)
	openEpisode := func(page welcome.CatalogDetailPage) (context.Context, library.MediaFile) {
		t.Helper()
		u, err := url.Parse(page.Detail.Seasons[0].Episodes[1].PlayURL)
		checkPluginE2E(t, err)
		play, err := a.catalogPlaybackContext(ctx, u)
		checkPluginE2E(t, err)
		return play, library.MediaFile{SourceID: src.ID, Path: u.Query().Get("path")}
	}
	play, file := openEpisode(detail)
	session := play.Value(catalogSessionKey{}).(*catalogPlaybackSession)
	queue, index := a.catalogPlaylist(play, session, file)
	initial, err := a.buildTrackedMedia(play, file)
	checkPluginE2E(t, err)
	c := a.Players.NewPlayerCoreWithOptions(map[string]string{"vo": "null", "ao": "null", "force-window": "no"})
	defer c.Shutdown()
	checkPluginE2E(t, c.OpenTrackedPlaylist(queue, index, initial))
	waitForPlugin(t, "initial playback failure", func() bool {
		return c.Info.Snapshot().PlaybackFailure != nil
	})

	// The provider now offers another site. Retry must discover it before
	// anyone opens the detail or populates its background probe cache.
	_, err = a.Plugins.GlobalInstance(pluginID).Eval("workingSite = true")
	checkPluginE2E(t, err)
	failure := c.Info.Snapshot().PlaybackFailure
	checkPluginE2E(t, c.RetryPlaybackFailure(failure))
	waitForPlugin(t, "retry selects the newly listed site", func() bool {
		s := c.Info.Snapshot()
		return s.State == model.StatePaused && s.CurrentURL == server.URL+"/Working.mp4"
	})
	if s := c.Info.Snapshot(); s.CurrentPlaylistIndex != 1 || len(s.Playlist) != 2 || s.PlaybackFailure != nil {
		t.Fatalf("retry changed the playback queue: index=%d entries=%d failure=%v", s.CurrentPlaylistIndex, len(s.Playlist), s.PlaybackFailure)
	}

	detail, err = b.CatalogDetail(ctx, card.ID, "", "", true)
	checkPluginE2E(t, err)
	play, file = openEpisode(detail)
	reopened, err := a.buildTrackedMedia(play, file)
	checkPluginE2E(t, err)
	defer reopened.Close()
	if reopened.URL != c.Info.Snapshot().CurrentURL {
		t.Fatal("retry and the detail page chose different sites")
	}
}

// Surface: a real VOD in libmpv, plugin resolver, local HTTP CDNs and library.
func TestPlaybackRouteRecovery(t *testing.T) {
	useBundledLibMPV(t)
	encoder, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip(err)
	}
	dir := t.TempDir()
	cmd := exec.CommandContext(t.Context(), encoder, "-v", "error", "-f", "lavfi", "-i", "testsrc2=size=320x180:rate=24:duration=26", "-c:v", "libx264", "-preset", "ultrafast", "-g", "48", "-hls_time", "2", "-hls_playlist_type", "vod", "film.m3u8")
	cmd.Dir = dir
	if data, err := cmd.CombinedOutput(); err != nil {
		t.Fatal(err, string(data))
	}
	// Given a fast primary which hangs after four seconds and a slower but reliable copy.
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		route, file, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, "/"), "/")
		if route == "fast" && strings.HasSuffix(file, ".ts") && file != "film0.ts" && file != "film1.ts" {
			select {
			case <-r.Context().Done():
			case <-time.After(15 * time.Second):
			}
			return
		}
		if route == "slow" && file == "film0.ts" {
			select {
			case <-time.After(120 * time.Millisecond):
			case <-r.Context().Done():
				return
			}
		}
		http.ServeFile(w, r, filepath.Join(dir, file))
	}))
	defer server.Close()
	for _, playlist := range []bool{true, false} {
		t.Run(fmt.Sprintf("user continues the same episode after a network outage with playlist=%v", playlist), func(t *testing.T) {
			a := newV2App(t, t.TempDir())
			configureV2Player(t, a)
			checkPluginE2E(t, a.ensureMediaPlatform())
			checkPluginE2E(t, a.Config.Set(config.KeyCachePauseWait, 1.0))
			checkPluginE2E(t, a.Config.Set(config.KeyTempStorageFolder, t.TempDir()))
			primary := vfs.PluginStream{URL: server.URL + "/fast/film.m3u8", Direct: true, SourceGroup: "one", Language: "en", SourceLabel: "fast", Format: "hls"}
			backup := primary
			backup.URL, backup.SourceLabel = server.URL+"/slow/film.m3u8", "slow"
			primary.Alternatives = []vfs.PluginStream{backup}
			ps, err := vfs.NewPluginSource(vfs.PluginSourceOptions{ID: "test.routes", Name: "Route test",
				List:          func(context.Context, string) ([]vfs.Entry, error) { return nil, nil },
				Stat:          func(context.Context, string) (vfs.Entry, error) { return vfs.Entry{Name: "Episode 1"}, nil },
				ResolveStream: func(context.Context, string) (vfs.PluginStream, error) { return primary, nil },
				AllowsURL:     func(raw string) bool { return strings.HasPrefix(raw, server.URL+"/") },
			})
			checkPluginE2E(t, err)
			checkPluginE2E(t, a.VFSRegistry.Register(ps))
			file := library.MediaFile{SourceID: ps.ID(), Path: "ep-1.m3u8"}
			// When the user manually chooses a site it stays pinned.
			pinned, err := a.buildTrackedMedia(context.WithValue(t.Context(), playbackSourceKey{}, "fast"), file)
			checkPluginE2E(t, err)
			pinned.Close()
			if pinned.Routes.Status().Alternatives != 0 {
				t.Fatal("manual choice retained alternate sites")
			}
			// When playing on auto, the fastest route is selected.
			media, err := a.buildTrackedMedia(t.Context(), file)
			checkPluginE2E(t, err)
			if s := media.Routes.Status(); s.Label != "fast" || s.Alternatives != 1 {
				media.Close()
				t.Fatalf("unexpected routes %+v", s)
			}
			c := a.Players.NewPlayerCoreWithOptions(nil)
			defer c.Shutdown()
			if playlist {
				err = c.OpenTrackedPlaylist([]player.TrackedPlaylistItem{{PlaylistKey: "beeplayer-file:one", Title: "Episode 1", IsNetwork: true}, {PlaylistKey: "beeplayer-file:two", Title: "Episode 2", IsNetwork: true}}, 0, media)
			} else {
				err = c.OpenTrackedMedia(media)
			}
			checkPluginE2E(t, err)
			// Then the standby stream takes over near the old position without losing the playlist.
			var first, last float64
			if !awaitPluginCondition(18*time.Second, func() bool {
				s := c.Info.Snapshot()
				if s.CurrentURL == primary.URL && s.PausedForCache && s.Position > 0 {
					last = s.Position
				}
				if s.CurrentURL == backup.URL && s.State == model.StatePlaying && !s.Seeking && s.Position > 0 && first == 0 {
					first = s.Position
				}
				return s.Quality.Switches == 1 && s.Quality.Route == "slow" && s.Position > 5 && s.State == model.StatePlaying
			}) {
				s := c.Info.Snapshot()
				t.Fatalf("recovery failed: pos=%.2f duration=%.2f state=%v playingBackup=%v quality=%+v", s.Position, s.Duration, s.State, s.CurrentURL == backup.URL, s.Quality)
			}
			s := c.Info.Snapshot()
			if wantKey := library.MediaFileID(ps.ID(), file.Path); s.MediaKey != wantKey {
				t.Fatalf("MediaKey after route recovery = %q, want %q", s.MediaKey, wantKey)
			}
			if last <= 0 || first < last-.3 || first > last+.5 || (playlist && (len(s.Playlist) != 2 || s.CurrentPlaylistIndex != 0)) {
				t.Fatalf("resumed %.2f with %d playlist entries, index %d", first, len(s.Playlist), s.CurrentPlaylistIndex)
			}
			t.Logf("resumed at %.2f, %d switches, %d entries", first, s.Quality.Switches, len(s.Playlist))
		})
	}
}
