package app

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/nexmoe/BeePlayer/internal/library"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/plugin"
	"github.com/nexmoe/BeePlayer/internal/ui/welcome"
	"github.com/nexmoe/BeePlayer/internal/vfs"
)

const openStreamID = "org.beeplayer.openstream"

func openStreamApp(t *testing.T) *Application {
	t.Helper()
	root := os.Getenv("BEEPLAYER_TEST_OPENSTREAM")
	if root == "" {
		t.Skip("set BEEPLAYER_TEST_OPENSTREAM to the plugin directory")
	}
	useBundledLibMPV(t)
	a := v2App(t, t.TempDir())
	configureV2Player(t, a)
	if strings.HasSuffix(root, ".beeplugin") {
		installed, err := a.Plugins.InstallPackage(root)
		checkPluginE2E(t, err)
		checkPluginE2E(t, a.Plugins.Enable(installed.Manifest.Identifier))
	} else {
		_, err := a.Plugins.LoadDevelopment(root)
		checkPluginE2E(t, err)
	}
	return a
}

func openStreamSource(t *testing.T, a *Application, mode, url string) *vfs.PluginSource {
	t.Helper()
	s, err := a.AddVFSSource(t.Context(), welcome.SourceConfig{Kind: welcome.SourcePlugin, Name: mode, PluginID: openStreamID, PluginFields: map[string]string{"mode": mode, "url": url}})
	checkPluginE2E(t, err)
	if url != "" && (s.SecretRef == "" || strings.Contains(s.ConfigJSON, url) || strings.Contains(s.Endpoint, url)) {
		t.Fatal("custom subscription address was stored in plaintext")
	}
	p, err := a.sourceProvider(t.Context(), s.ID)
	checkPluginE2E(t, err)
	return p.(*vfs.PluginSource)
}

func playOpenStream(t *testing.T, a *Application, p *vfs.PluginSource, path string, timeout time.Duration) {
	t.Helper()
	checkPluginE2E(t, a.PlayVFS(t.Context(), p.ID(), path))
	waitOpenStream(t, a, path, timeout)
}

func waitOpenStream(t *testing.T, a *Application, path string, timeout time.Duration) {
	t.Helper()
	core := a.Players.Active()
	if core == nil {
		t.Fatal("no player")
	}
	changes := make(chan struct{}, 1)
	defer core.Info.OnChange(func() {
		select {
		case changes <- struct{}{}:
		default:
		}
	})()
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	for {
		s := core.Info.Snapshot()
		if s.State == model.StatePlaying && s.Position > 0 && s.VideoCodec != "" {
			t.Logf("%s playing %s at %.2fs", path, s.VideoCodec, s.Position)
			return
		}
		select {
		case <-timer.C:
			t.Fatalf("%s did not play: %s, position %.2f, codec %q", path, s.State, s.Position, s.VideoCodec)
		case <-changes:
		}
	}
}

// Surface: real checkout, isolated data directory, generated media and libmpv.
func TestOpenStreamSources(t *testing.T) {
	if os.Getenv("BEEPLAYER_TEST_OPENSTREAM") == "" {
		t.Skip("set BEEPLAYER_TEST_OPENSTREAM to the plugin directory")
	}
	// Given an HLS stream, an M3U subscription, and a CMS serving a regular MP4.
	dir := t.TempDir()
	encoder, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip(err)
	}
	cmd := exec.CommandContext(t.Context(), encoder, "-loglevel", "error", "-f", "lavfi", "-i", "testsrc2=size=320x180:rate=24:duration=15", "-c:v", "libx264", "-preset", "ultrafast", "-g", "48", "-movflags", "+faststart", "film.mp4")
	cmd.Dir = dir
	if b, e := cmd.CombinedOutput(); e != nil {
		t.Fatal(e, string(b))
	}
	cmd = exec.CommandContext(t.Context(), encoder, "-loglevel", "error", "-i", "film.mp4", "-c", "copy", "-hls_time", "2", "-hls_playlist_type", "vod", "live.m3u8")
	cmd.Dir = dir
	if b, e := cmd.CombinedOutput(); e != nil {
		t.Fatal(e, string(b))
	}
	mux := http.NewServeMux()
	mux.Handle("/", http.FileServer(http.Dir(dir)))
	mux.HandleFunc("/lists/tv.m3u", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintln(w, "#EXTM3U\n#EXTINF:-1 group-title=\"News\" tvg-logo=\"../tv.png\",City, TV\n#EXTVLCOPT:http-user-agent=OpenStream-Test\n#EXTVLCOPT:http-referrer=https://example.org/player\n../live.m3u8?key=1")
	})
	mux.HandleFunc("/cms", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if q.Get("api") != "one" {
			http.Error(w, "missing api parameter", 400)
			return
		}
		if q.Get("ac") == "list" {
			fmt.Fprint(w, `{"code":1,"class":[{"type_id":2,"type_name":"Movies"}]}`)
			return
		}
		if q.Get("wd") != "City" && q.Get("t") != "2" && q.Get("ids") != "7" && q.Get("ids") != "8" {
			http.Error(w, "missing parameter", 400)
			return
		}
		vod := map[string]any{"type_id": 2, "vod_id": 7, "vod_name": "City", "vod_pic": "/cover.jpg",
			"vod_year": "2025", "vod_content": "<p>A city.</p>", "vod_play_url": "HD$http://" + r.Host + "/film.mp4"}
		if q.Get("pg") == "2" || q.Get("ids") == "8" {
			vod["vod_name"] = "Country"
			vod["vod_id"] = 8
			vod["vod_play_url"] = "HD$/film.mp4"
		}
		json.NewEncoder(w).Encode(map[string]any{"code": 1, "pagecount": 2, "list": []any{vod}})
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	t.Run("user scans the built-in catalog without external metadata requests", func(t *testing.T) {
		// Given the built-in catalog.
		a := openStreamApp(t)
		p := openStreamSource(t, a, "builtin", "")
		// When the user explicitly scans both directories.
		result, err := a.ScanSource(t.Context(), p.ID())
		checkPluginE2E(t, err)
		// Then all seven entries are usable and retain the provider metadata.
		if result.Visited != 7 || len(result.ItemIDs) != 7 || result.ScrapeErr != nil {
			t.Fatalf("unexpected scan: %+v", result)
		}
		hits, err := a.Library.Search(t.Context(), "Sintel", 10)
		checkPluginE2E(t, err)
		if len(hits) != 1 || hits[0].Item.Year != 2010 || hits[0].Item.Creator != "Blender Foundation" || hits[0].Item.PosterKey == "" {
			t.Fatalf("missing film metadata: %+v", hits)
		}
	})
	t.Run("user opens a standalone HLS manifest as a single video", func(t *testing.T) {
		a := openStreamApp(t)
		p := openStreamSource(t, a, "m3u", srv.URL+"/live.m3u8?key=1")
		// When opening a VOD manifest directly, then segments are never listed as channels.
		rows, err := p.List(t.Context(), "")
		checkPluginE2E(t, err)
		if len(rows) != 1 || rows[0].IsDir || rows[0].Live {
			t.Fatalf("HLS video: %+v", rows)
		}
		stream, err := p.ResolvePlaybackStream(t.Context(), rows[0].Path)
		checkPluginE2E(t, err)
		if !stream.Direct || stream.URL != srv.URL+"/live.m3u8?key=1" {
			t.Fatal("manifest URL lost")
		}
		playOpenStream(t, a, p, rows[0].Path, 10*time.Second)
	})
	t.Run("user searches a relative M3U entry and plays it after a reload", func(t *testing.T) {
		a := openStreamApp(t)
		p := openStreamSource(t, a, "m3u", srv.URL+"/lists/tv.m3u")
		// When searching a subscription and restarting the plugin.
		rows, err := p.Search(t.Context(), "City")
		checkPluginE2E(t, err)
		if len(rows) != 1 || rows[0].Name != "City, TV" || rows[0].ArtworkURL != srv.URL+"/tv.png" || !rows[0].Live {
			t.Fatalf("channel: %+v", rows)
		}
		checkPluginE2E(t, a.Plugins.HotReload(openStreamID, plugin.ReloadSoft))
		// Then both the resolved media and its headers are preserved.
		stream, err := p.ResolvePlaybackStream(t.Context(), rows[0].Path)
		checkPluginE2E(t, err)
		if stream.URL != srv.URL+"/live.m3u8?key=1" || stream.Headers.Get("User-Agent") != "OpenStream-Test" || stream.Headers.Get("Referer") != "https://example.org/player" {
			t.Fatal("lost headers or relative path")
		}
		playOpenStream(t, a, p, rows[0].Path, 10*time.Second)
	})
	t.Run("user opens a CMS search result and plays an MP4 with no advertised size", func(t *testing.T) {
		a := openStreamApp(t)
		p := openStreamSource(t, a, "cms", srv.URL+"/cms?api=one")
		// When browsing and searching the same title.
		rows, err := p.Search(t.Context(), "City")
		checkPluginE2E(t, err)
		if len(rows) != 1 || !rows[0].IsDir {
			t.Fatalf("search: %+v", rows)
		}
		episodes, err := p.List(t.Context(), rows[0].Path)
		checkPluginE2E(t, err)
		if len(episodes) != 1 {
			t.Fatalf("episodes: %+v", episodes)
		}
		path := episodes[0].Path
		checkPluginE2E(t, a.Plugins.HotReload(openStreamID, plugin.ReloadSoft))
		// Then the episode can be resolved with an empty cache, played and indexed.
		stream, err := p.ResolvePlaybackStream(t.Context(), path)
		checkPluginE2E(t, err)
		if !stream.Direct || stream.URL != srv.URL+"/film.mp4" {
			t.Errorf("unplayable CMS stream: %+v", stream)
		}
		items, err := p.List(t.Context(), "t-2")
		checkPluginE2E(t, err)
		if len(items) != 2 || items[0].ArtworkURL != srv.URL+"/cover.jpg" {
			t.Errorf("missing poster: %+v", items)
		}
		_, err = a.ScanSource(t.Context(), p.ID())
		checkPluginE2E(t, err)
		hits, err := a.Library.Search(t.Context(), "City", 10)
		checkPluginE2E(t, err)
		if len(hits) != 1 || hits[0].Item.Year != 2025 || hits[0].Item.Overview != "A city." || hits[0].Item.PosterKey != srv.URL+"/cover.jpg" {
			t.Fatalf("missing CMS metadata: %+v", hits)
		}
		more, err := a.Library.Search(t.Context(), "Country", 10)
		checkPluginE2E(t, err)
		if len(more) != 1 {
			t.Fatalf("missing page two: %+v", more)
		}
		// A rename with an empty secret keeps the old query, including after restore.
		row, err := a.UpdateVFSSource(t.Context(), p.ID(), welcome.SourceConfig{
			Kind: welcome.SourcePlugin, Name: "Edited", PluginID: openStreamID,
			PluginFields: map[string]string{"mode": "cms", "url": ""},
		})
		checkPluginE2E(t, err)
		a.VFSRegistry.Remove(row.ID)
		checkPluginE2E(t, a.Plugins.HotReload(openStreamID, plugin.ReloadSoft))
		checkPluginE2E(t, a.PlayMediaItem(t.Context(), hits[0].Item.ID, ""))
		waitOpenStream(t, a, path, 10*time.Second)
	})
}

// Surface: opt-in remote playback. Each subtest starts with an isolated profile.
func TestOpenStreamPublicPlayback(t *testing.T) {
	if os.Getenv("BEEPLAYER_TEST_REMOTE_PLAYBACK") != "1" {
		t.Skip("set BEEPLAYER_TEST_REMOTE_PLAYBACK=1 for remote playback")
	}
	for _, key := range []string{"open-cinema/big-buck-bunny.mp4", "open-cinema/sintel.mp4", "open-cinema/tears-of-steel.mp4", "open-cinema/elephants-dream.mp4", "hls-streams/mux-demo.m3u8", "hls-streams/apple-bipbop.m3u8", "hls-streams/tears-of-steel.m3u8", "iptv_zho"} {
		t.Run("user plays "+key, func(t *testing.T) {
			// Given a built-in public source.
			a := openStreamApp(t)
			mode := "builtin"
			if key == "iptv_zho" {
				mode = key
			}
			p := openStreamSource(t, a, mode, "")
			// When selecting the movie or live channel, then mpv decodes video.
			path := key
			if mode == "iptv_zho" {
				rows, err := p.Search(t.Context(), "CCTV+ 1")
				if err != nil {
					for _, record := range a.Plugins.QueryDiag(plugin.DiagFilter{PluginID: openStreamID, Limit: 8}) {
						t.Logf("%s %s %v in %.1fms", record.Source, record.Msg, record.Fields, record.DurationMs)
					}
				}
				checkPluginE2E(t, err)
				if len(rows) == 0 {
					t.Fatal("missing channel")
				}
				path = rows[0].Path
			}
			item, err := p.Stat(t.Context(), path)
			checkPluginE2E(t, err)
			if strings.HasPrefix(path, "open-cinema/") {
				t.Run("poster", func(t *testing.T) {
					_, err := a.Library.Artwork.Get(t.Context(), item.ArtworkURL, library.ArtworkCard)
					checkPluginE2E(t, err)
				})
			}
			playOpenStream(t, a, p, path, 75*time.Second)
		})
	}
}
