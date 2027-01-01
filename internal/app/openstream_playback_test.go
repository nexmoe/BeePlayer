package app

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/library"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/player"
	"github.com/nexmoe/BeePlayer/internal/plugin"
	appui "github.com/nexmoe/BeePlayer/internal/ui"
	"github.com/nexmoe/BeePlayer/internal/ui/mainwin"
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

func assertOpenStreamTitle(t *testing.T, a *Application, want string) {
	t.Helper()
	s := a.Players.Active().Info.Snapshot()
	for _, preferTags := range []bool{true, false} {
		if got := s.DisplayTitle(preferTags); got != want {
			t.Fatalf("player title = %q, want %q (prefer media tags %v)", got, want, preferTags)
		}
	}
	// Mount the observed playback state without attaching a second renderer
	// to the active libmpv session.
	core := player.NewCore(1, player.CoreDeps{Config: a.Config})
	core.Info.Update(func(snap *player.Snapshot) { *snap = s })
	win := mainwin.New(core, a.Config, nil, appui.AppActions{})
	defer win.Close()
	tt := ui.NewTester(win.View, 960, 540)
	defer tt.Close()
	tt.SetTitleBar(ui.TitleBar{Height: 38, Left: 78, ControlsLeft: 20})
	tt.Frame()
	if bounds, ok := tt.Find("Window Title"); !ok || bounds.W <= 0 || !tt.HasText(want) {
		t.Fatalf("missing window title %q, bounds %+v", want, bounds)
	}
	t.Logf("rendered title: %s", want)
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
	// The same transport stream with an open playlist has no fixed end. mpv
	// may still report a duration based on the segments currently buffered.
	vod, err := os.ReadFile(dir + "/live.m3u8")
	checkPluginE2E(t, err)
	rolling := strings.NewReplacer("#EXT-X-ENDLIST", "", "#EXT-X-PLAYLIST-TYPE:VOD", "").Replace(string(vod))
	checkPluginE2E(t, os.WriteFile(dir+"/rolling.m3u8", []byte(rolling), 0600))
	mux := http.NewServeMux()
	mux.Handle("/", http.FileServer(http.Dir(dir)))
	mux.HandleFunc("/lists/tv.m3u", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintln(w, "#EXTM3U\n#EXTINF:-1 group-title=\"News\" tvg-logo=\"../tv.png\",City, TV\n#EXTVLCOPT:http-user-agent=OpenStream-Test\n#EXTVLCOPT:http-referrer=https://example.org/player\n../live.m3u8?key=1")
	})
	mux.HandleFunc("/cms", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if q.Get("api") != "one" && q.Get("api") != "hls" {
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
			"vod_actor": "Kai,Lin", "vod_director": "D", "vod_duration": "01:32:15", "vod_score": "7.8", "vod_area": "Japan", "vod_class": "Drama,City", "vod_pic_slide": "/wide.jpg", "vod_lang": "Japanese",
			"vod_year": "2025", "vod_content": "<p>A city.</p>", "vod_play_url": "HD$http://" + r.Host + "/film.mp4"}
		if q.Get("pg") == "2" || q.Get("ids") == "8" {
			vod["vod_name"] = "Country"
			vod["vod_id"] = 8
			vod["vod_play_url"] = "HD$/film.mp4"
		}
		if q.Get("api") == "hls" {
			vod["vod_play_url"] = "HD$http://" + r.Host + "/live.m3u8"
		}
		json.NewEncoder(w).Encode(map[string]any{"code": 1, "pagecount": 2, "list": []any{vod}})
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	t.Run("user opens a live HLS URL without a false timeline and can still seek in a movie", func(t *testing.T) {
		// Given two HLS playlists with identical segments and different end conditions.
		a := openStreamApp(t)
		// When playing the open stream directly without a plugin hint.
		if a.Players.OpenURLs([]string{srv.URL + "/rolling.m3u8"}, false) != 1 {
			t.Fatal("live URL rejected")
		}
		waitOpenStream(t, a, "rolling", 10*time.Second)
		c := a.Players.Active()
		// Then the live stream uses a short recovery delay and the next
		// on-demand playlist gets its own buffering policy.
		if wait, err := c.MPV.GetDouble("options/cache-pause-wait"); err != nil || wait != 1 {
			t.Fatalf("live recovery: %.1fs (%v)", wait, err)
		}
		if url, _ := c.MPV.GetString("stream-open-filename"); url != srv.URL+"/rolling.m3u8" {
			t.Error("rolling playlist routed through the VOD queue")
		}
		if disk, _ := c.MPV.GetFlag("options/cache-on-disk"); disk {
			t.Error("live stream is caching to disk")
		}
		// Neither the buffered window nor a keyboard jump becomes playback progress.
		if s := c.Info.Snapshot(); !s.Live || s.CanSeek() || s.Duration != 0 || c.SeekBy(5) != player.ErrNotSeekable || c.SeekFromSlider(10) != player.ErrNotSeekable {
			t.Errorf("live stream offered a seek, duration %v", s.Duration)
		}
		checkPluginE2E(t, c.OpenTrackedMedia(player.TrackedMedia{URL: srv.URL + "/live.m3u8", DirectStream: true}))
		waitOpenStream(t, a, "on demand", 10*time.Second)
		if wait, err := c.MPV.GetDouble("options/cache-pause-wait"); err != nil || wait != 8 {
			t.Fatalf("on-demand recovery: %.1fs (%v)", wait, err)
		}
		if s := c.Info.Snapshot(); s.Live || !s.CanSeek() || s.Duration < 14 || s.Duration > 16 {
			t.Fatalf("missing on-demand timeline: %v", s.Duration)
		}
		if u, _ := c.MPV.GetString("stream-open-filename"); !strings.HasPrefix(u, "http://127.0.0.1:") || strings.HasPrefix(u, srv.URL+"/") || c.Info.Snapshot().CurrentURL != srv.URL+"/live.m3u8" {
			t.Fatal("VOD prefetch path missing or leaked into playback state")
		}
		checkPluginE2E(t, c.SeekFromSlider(8))
		waitForPlayback(t, c, func(s player.Snapshot) bool {
			pos, err := c.MPV.GetDouble("time-pos")
			return err == nil && pos >= 8 && !s.Seeking
		})
	})
	t.Run("user switches back to native HLS playback without disk caching", func(t *testing.T) {
		// Given a movie currently using a private HLS session.
		a := openStreamApp(t)
		url := srv.URL + "/live.m3u8"
		if a.Players.OpenURLs([]string{url}, false) != 1 {
			t.Fatal("could not start VOD")
		}
		waitOpenStream(t, a, "prefetched movie", 10*time.Second)
		c := a.Players.Active()
		session, err := c.MPV.GetString("stream-open-filename")
		checkPluginE2E(t, err)
		if session == url || !strings.HasPrefix(session, "http://127.0.0.1:") {
			t.Fatal("missing private session")
		}
		// When disabling the two optimizations and playing the next movie.
		checkPluginE2E(t, a.Config.Set(config.KeyHLSPreload, false))
		checkPluginE2E(t, a.Config.Set(config.KeyDiskBuffer, false))
		gen := c.Info.Snapshot().PlaybackGeneration
		next := url + "?next=1"
		checkPluginE2E(t, c.Open(next))
		waitForPlayback(t, c, func(s player.Snapshot) bool {
			return s.PlaybackGeneration > gen && s.State == model.StatePlaying && s.Position > 0
		})
		// Then the old server is gone and the new file uses native playback.
		if target, _ := c.MPV.GetString("stream-open-filename"); target != next {
			t.Error("prefetch remained enabled")
		}
		if disk, err := c.MPV.GetFlag("options/cache-on-disk"); disk || err != nil {
			t.Errorf("disk option %v (%v)", disk, err)
		}
		client := http.Client{Timeout: time.Second}
		if resp, err := client.Get(session); err == nil {
			resp.Body.Close()
			t.Error("previous session remained available")
		}
	})
	t.Run("user reopens a channel without resuming the previous broadcast or marking it watched", func(t *testing.T) {
		// Given a real live subscription and a stale bookmark created by an older player.
		a := openStreamApp(t)
		ctx := t.Context()
		src := openStreamSource(t, a, "m3u", srv.URL+"/rolling.m3u8")
		_, err := a.ScanSource(ctx, src.ID())
		checkPluginE2E(t, err)
		file, err := a.LibraryDB.FindMediaFile(ctx, src.ID(), "stream.m3u8")
		checkPluginE2E(t, err)
		checkPluginE2E(t, a.LibraryDB.PutWatchProgress(ctx, library.WatchProgress{MediaKey: file.ID, PositionSec: 42, DurationSec: 88, LastPlayedAt: time.Now()}))
		lib := welcomeLibrary{welcomeBridge{app: a}}
		if rows := lib.ContinueWatching(); len(rows) != 0 {
			t.Fatalf("live entry under Continue Watching: %v", rows)
		}
		// When opening, pausing and resuming the channel from the library.
		checkPluginE2E(t, a.PlayMediaItem(ctx, file.ItemID, ""))
		waitOpenStream(t, a, "channel", 10*time.Second)
		c := a.Players.Active()
		checkPluginE2E(t, c.Pause())
		waitForPlayback(t, c, func(s player.Snapshot) bool { return s.State == model.StatePaused })
		checkPluginE2E(t, c.Resume())
		waitForPlayback(t, c, func(s player.Snapshot) bool { return s.State == model.StatePlaying })
		// Then the old position is gone, and only the recent playback date survives.
		if s := c.Info.Snapshot(); !s.Live || s.CanSeek() || s.Position >= 42 || s.Duration != 0 {
			t.Fatalf("wrong live state: live=%t position=%v duration=%v", s.Live, s.Position, s.Duration)
		}
		waitForPlugin(t, "live history without progress", func() bool {
			p, err := a.LibraryDB.GetWatchProgress(ctx, file.ID)
			return err == nil && !p.Watched && p.PositionSec == 0 && p.DurationSec == 0 && !p.LastPlayedAt.IsZero()
		})
	})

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
		// Both poster cards and detail banners must work without an image CDN.
		lib := welcomeLibrary{welcomeBridge{app: a}}
		for _, card := range lib.ListMedia(welcome.MediaAll, false) {
			if card.Duration <= 0 || card.Overview == "" || len(card.Genres) == 0 || card.PluginLibrary == nil || len(card.PluginLibrary.Categories) == 0 {
				t.Errorf("missing catalog details for %s", card.Title)
			}
			for _, key := range []string{card.PosterKey, card.BackdropKey} {
				if !strings.HasPrefix(key, "plugin-art:") {
					t.Errorf("not bundled: %s %q", card.Title, key)
					continue
				}
				_, err := a.Library.Artwork.Get(t.Context(), key, library.ArtworkCard)
				checkPluginE2E(t, err)
			}
		}
		if film, ok := lib.GetDetail(hits[0].Item.ID); !ok || film.Runtime != 888*time.Second || !slices.Contains(film.Directors, "Colin Levy") || film.PosterKey == film.BackdropKey {
			t.Fatal("missing Sintel details")
		}
	})
	t.Run("user browses OpenStream categories and filters without losing native library controls", func(t *testing.T) {
		// Given a movie collection, a live subscription and a video-on-demand source.
		a := openStreamApp(t)
		for _, source := range []struct{ mode, url string }{{"builtin", ""}, {"m3u", srv.URL + "/lists/tv.m3u"}, {"cms", srv.URL + "/cms?api=one"}} {
			p := openStreamSource(t, a, source.mode, source.url)
			_, err := a.ScanSource(t.Context(), p.ID())
			checkPluginE2E(t, err)
		}
		w := a.newWelcomeWindow("test")
		tt := ui.NewTester(w.View(), 1400, 900)
		defer tt.Close()
		w.SelectNav(welcome.NavAllMedia)
		tt.Frame()
		click := func(label string) { t.Helper(); checkPluginE2E(t, tt.Click(label)); tt.Frame() }
		// When switching tabs, then each one has its own filters and native cards.
		click("电视直播")
		if !tt.HasText("City, TV") || tt.HasText("Sintel") || !tt.HasText("频道分组") {
			t.Fatal(tt.Texts())
		}
		click("在线点播")
		if !tt.HasText("City · HD") || tt.HasText("City, TV") || tt.HasText("语言") || tt.HasText("清晰度") || tt.HasText("流格式") {
			t.Fatal(tt.Texts())
		}
		for _, label := range []string{"开放电影", "HLS"} {
			if _, found := tt.Find(label); found {
				t.Errorf("unexpected library tab: %s", label)
			}
		}
		click(i18n.T("welcome.nav.movies"))
		if !tt.HasText("Sintel") || !tt.HasText("Elephants Dream") {
			t.Fatal(tt.Texts())
		}
		// When narrowing to a phone, the native library controls stay inside the page.
		for _, width := range []float32{390, 375} {
			tt.Resize(width, 844)
			tt.Frame()
			tt.Frame()
			for _, label := range []string{"Library source filters", "Poster Thumb Sintel", "Library Filter Panel", "Sort Library"} {
				r, found := tt.Find(label)
				if !found || r.X < 0 || r.W <= 0 || r.X+r.W > width+1 {
					t.Errorf("%s not within %.0f: %+v", label, width, r)
				}
			}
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
		assertOpenStreamTitle(t, a, "City, TV")
		_, err = a.ScanSource(t.Context(), p.ID())
		checkPluginE2E(t, err)
		cards := welcomeLibrary{welcomeBridge{app: a}}.ListMedia(welcome.MediaVideo, false)
		if len(cards) != 1 || !cards[0].Live || !slices.Contains(cards[0].Genres, "News") || cards[0].PluginLibrary == nil || cards[0].PosterKey != srv.URL+"/tv.png" {
			t.Fatal("missing channel group, category or poster")
		}
	})
	t.Run("user sees a frame on the timeline of a CMS HLS episode", func(t *testing.T) {
		a := openStreamApp(t)
		p := openStreamSource(t, a, "cms", srv.URL+"/cms?api=hls")
		rows, err := p.Search(t.Context(), "City")
		checkPluginE2E(t, err)
		if len(rows) != 1 {
			t.Fatalf("search: %+v", rows)
		}
		episodes, err := p.List(t.Context(), rows[0].Path)
		checkPluginE2E(t, err)
		if len(episodes) != 1 {
			t.Fatalf("episodes: %+v", episodes)
		}
		playOpenStream(t, a, p, episodes[0].Path, 10*time.Second)
		win := mainwin.New(a.Players.Active(), a.Config, nil, appui.AppActions{})
		defer win.Close()
		tt := ui.NewTester(win.View, 960, 540)
		defer tt.Close()
		slider, ok := tt.Find("Playback Position")
		if !ok {
			t.Fatal("missing playback timeline")
		}
		tt.MoveTo(ui.Point{X: slider.X + slider.W*0.75, Y: slider.Y + slider.H/2})
		if _, visible := tt.Find("Thumbnail Placeholder"); !visible {
			t.Fatal("missing hover preview while the frame loads")
		}
		for deadline := time.Now().Add(7 * time.Second); time.Now().Before(deadline); {
			tt.Frame()
			_, frame := tt.Find("Thumbnail Preview Frame")
			_, placeholder := tt.Find("Thumbnail Placeholder")
			if frame && !placeholder {
				return
			}
			time.Sleep(20 * time.Millisecond)
		}
		t.Fatal("hover preview did not display a frame")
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
		playOpenStream(t, a, p, path, 10*time.Second)
		assertOpenStreamTitle(t, a, "City")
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
		film, ok := welcomeLibrary{welcomeBridge{app: a}}.GetDetail(hits[0].Item.ID)
		if !ok || film.Runtime != 5535*time.Second || film.BackdropKey != srv.URL+"/wide.jpg" || !slices.Equal(film.Cast, []string{"Kai", "Lin"}) || film.Rating != 7.8 || film.PluginLibrary == nil || !slices.Contains(film.Genres, "Drama") {
			t.Fatal("missing CMS cast, artwork, runtime or filters")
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
			c := a.Players.Active()
			s := c.Info.Snapshot()
			t.Logf("live=%t seekable=%t duration=%.2fs", s.Live, s.CanSeek(), s.Duration)
			if s.Live != item.Live || !item.Live && !s.CanSeek() {
				t.Fatal("transport controls do not match the stream")
			}
			if item.Live && !s.CanSeek() {
				if s.Duration != 0 || c.SeekBy(5) != player.ErrNotSeekable {
					t.Fatal("live buffer exposed as a movie timeline")
				}
				checkPluginE2E(t, c.Pause())
				waitForPlayback(t, c, func(s player.Snapshot) bool { return s.State == model.StatePaused })
				before := c.Info.Snapshot().Position
				checkPluginE2E(t, c.Resume())
				waitForPlayback(t, c, func(s player.Snapshot) bool {
					return s.State == model.StatePlaying && s.Position > before+2 && s.Duration == 0 && !s.CanSeek()
				})
			}
		})
	}
}
