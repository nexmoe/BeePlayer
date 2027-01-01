//go:build darwin

package player

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/plugin"
	"github.com/nexmoe/BeePlayer/internal/subtitle"
	"github.com/nexmoe/BeePlayer/internal/vfs"
)

func TestUserSearchesWithAStructuredSubtitlePlugin(t *testing.T) {
	t.Run("user searches a signed stream with a plugin receiving only release metadata", func(t *testing.T) {
		// Given a real plugin instance with a subtitle in its temporary directory.
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "matched.srt"), []byte("1\n00:00:00,010 --> 00:00:02,000\n匹配到了。\n"), 0600); err != nil {
			t.Fatal(err)
		}
		registry := subtitle.NewRegistry()
		host := &SubtitlePluginHost{Registry: registry, PluginID: "test.online", TempDir: dir}
		instance, err := plugin.NewInstance(plugin.InstanceOptions{Root: dir, Subtitle: host})
		if err != nil {
			t.Fatal(err)
		}
		defer instance.Close()
		const script = `beeplayer.subtitle.registerProvider("test", {
			requestVersion: 2,
			async search(request) {
				if ("path" in request || "mediaPath" in request || request.title !== "Series" || request.episode !== 3) {
					throw new Error("unexpected request");
				}
				return [beeplayer.subtitle.item({ file: "matched.srt" }, {
					id: "series-2-3", name: "Series.S02E03.WEB-DL-TEAM.srt", language: "zh-cn",
					year: 2020, season: 2, episode: 3, format: "srt", hearingImpaired: false
				})];
			},
			async download(item) { return ["@tmp/" + item.data.file]; }
		});`
		if _, err := instance.Eval(script); err != nil {
			t.Fatal(err)
		}
		source, ok := registry.Get("plugin:test.online:test")
		if !ok {
			t.Fatal("provider unavailable")
		}
		// When the plugin searches a signed URL and downloads its selected result.
		found, err := source.Search(t.Context(), subtitle.SearchRequest{MediaPath: "https://example.test/master.m3u8?token=private", Title: "Series", Season: 2, Episode: 3})
		if err != nil || len(found) != 1 {
			t.Fatalf("plugin result = %+v, %v", found, err)
		}
		files, err := source.Download(t.Context(), found[0])
		// Then the host retains the structured match and reads the plugin's permitted file.
		if err != nil || found[0].Season != 2 || found[0].Episode != 3 || found[0].Format != "srt" ||
			!found[0].HearingImpairedKnown || found[0].HearingImpaired ||
			len(files) != 1 || files[0].Name != "matched.srt" {
			t.Fatalf("provider result = %+v, files = %+v, err = %v", found, files, err)
		}
	})
}

func TestUserLoadsAnOnlineSubtitleForUnindexedPlayback(t *testing.T) {
	t.Run("user loads the current release into the secondary subtitle slot", func(t *testing.T) {
		// Given an unindexed episode, an existing primary track and an
		// enabled subtitle source returning an exact release match.
		m := behaviorTestManager(t)
		server := onlineSubtitleFixture(t, func(w http.ResponseWriter, _ *http.Request) {
			fmt.Fprint(w, "1\n00:00:00,010 --> 00:00:01,900\n我们现在说这件事。\n")
		})
		defer server.Close()
		setOnlineSubtitleService(t, m, server)
		core := startOffscreenSubtitleCore(t, m)
		clip := onlineSubtitleClip(t, "Series.S02E03.1080p.WEB-DL-TEAM.mp4")
		openOffscreenSubtitleFile(t, core, clip)
		primary := filepath.Join(t.TempDir(), "Original.srt")
		if err := os.WriteFile(primary, []byte("1\n00:00:00,010 --> 00:00:01,900\nOriginal dialogue.\n"), 0600); err != nil {
			t.Fatal(err)
		}
		if err := core.LoadExternalSubtitle(primary); err != nil {
			t.Fatal(err)
		}
		waitBehavior(t, core, func(s Snapshot) bool { return s.SID > 0 })
		primaryID := core.Info.Snapshot().SID

		// When the user chooses the matched subtitle as the secondary track.
		found, err := core.FindOnlineSubtitles(t.Context(), subtitle.SearchRequest{Languages: []string{"zh-Hans"}}, nil)
		if err != nil || len(found.Candidates) != 1 || found.Candidates[0].Confidence != subtitle.ConfidenceHigh {
			t.Fatalf("find current release: %+v, %v", found, err)
		}
		applied, err := core.ApplyOnlineSubtitleIfUnchanged(t.Context(), found.Candidates[0].Handle, model.TrackSecondSub, 0)
		if err != nil {
			t.Fatal(err)
		}

		// Then mpv uses the requested slot and preserves the prior primary.
		now := core.Info.Snapshot()
		if now.SID != primaryID || now.SecondSID != applied.TrackID || applied.TrackID == 0 ||
			applied.Slot != "secondary" || applied.Language != "zh-Hans" {
			t.Fatalf("tracks = %d/%d, applied = %+v", now.SID, now.SecondSID, applied)
		}
	})

	t.Run("user changes episode before an online subtitle download completes", func(t *testing.T) {
		// Given a playable episode and a valid candidate whose download is waiting.
		m := behaviorTestManager(t)
		arrived := make(chan struct{})
		server := onlineSubtitleFixture(t, func(_ http.ResponseWriter, req *http.Request) {
			close(arrived)
			<-req.Context().Done()
		})
		defer server.Close()
		setOnlineSubtitleService(t, m, server)
		core := startOffscreenSubtitleCore(t, m)
		first := onlineSubtitleClip(t, "Series.S02E03.1080p.WEB-DL-TEAM.mp4")
		second := onlineSubtitleClip(t, "Series.S02E04.1080p.WEB-DL-TEAM.mp4")
		openOffscreenSubtitleFile(t, core, first)
		found, err := core.FindOnlineSubtitles(t.Context(), subtitle.SearchRequest{}, nil)
		if err != nil || len(found.Candidates) != 1 {
			t.Fatalf("search result: %+v, %v", found, err)
		}
		handle := found.Candidates[0].Handle
		out := make(chan error, 1)
		go func() {
			_, err := core.ApplyOnlineSubtitle(t.Context(), handle, model.TrackSub)
			out <- err
		}()

		// When the download starts and the user opens another episode.
		select {
		case <-arrived:
		case <-time.After(5 * time.Second):
			t.Fatal("subtitle download did not start")
		}
		openOffscreenSubtitleFile(t, core, second)

		// Then the old request is canceled, the previous candidate expires
		// and the new video has no online subtitle track.
		select {
		case err := <-out:
			if err == nil {
				t.Fatal("previous subtitle was reported as loaded")
			}
		case <-time.After(5 * time.Second):
			t.Fatal("subtitle download stayed active after the episode changed")
		}
		if _, err := core.ApplyOnlineSubtitle(t.Context(), handle, model.TrackSub); !errors.Is(err, ErrOnlineSubtitleMediaChanged) && !errors.Is(err, ErrOnlineSubtitleCandidateExpired) {
			t.Fatalf("stale result = %v", err)
		}
		if snap := core.Info.Snapshot(); snap.CurrentURL != second || len(snap.SubTracks) != 0 {
			t.Fatalf("subtitle tracks on the new episode = %+v", snap.SubTracks)
		}
	})
}

func TestUserLoadsChineseSubtitleFromSubF2M(t *testing.T) {
	if os.Getenv("BEEPLAYER_LIVE_SUBTITLE_TEST") != "1" {
		t.Skip("set BEEPLAYER_LIVE_SUBTITLE_TEST=1 to check the public service")
	}
	m := behaviorTestManager(t)
	m.Deps.Subtitles = subtitle.NewRegistry(subtitle.NewSubF2MProvider("", nil))
	cacheDir := t.TempDir()
	m.Deps.OnlineSubtitleCacheDir = func() string { return cacheDir }
	setBehaviorPref(t, m, config.KeyAutoSearchOnlineSub, false)
	core := startOffscreenSubtitleCore(t, m)
	clip := onlineSubtitleClip(t, "The.Last.of.Us.S01E03.1080p.WEB-DL.mp4")
	openOffscreenSubtitleFile(t, core, clip)

	ctx, cancel := context.WithTimeout(t.Context(), 35*time.Second)
	defer cancel()
	result, err := core.FindOnlineSubtitles(ctx, subtitle.SearchRequest{
		SourceIDs: []string{subtitle.SubF2MID}, Languages: []string{"zh-Hans", "zh-Hant"},
	}, nil)
	if err != nil || len(result.Candidates) == 0 {
		t.Fatalf("default source returned %d Chinese candidates: %v (%+v)", len(result.Candidates), err, result.Sources)
	}
	index := slices.IndexFunc(result.Candidates, func(candidate subtitle.Candidate) bool {
		return strings.HasSuffix(candidate.ID, "/3064050")
	})
	if index < 0 {
		t.Fatal("the known Chinese season pack was missing from the candidates")
	}
	applied, err := core.ApplyOnlineSubtitle(ctx, result.Candidates[index].Handle, model.TrackSub)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(applied.Language, "zh") || applied.TrackID <= 0 || core.Info.Snapshot().SID != applied.TrackID {
		t.Fatalf("libmpv did not select a validated Chinese subtitle track: %+v", applied)
	}
}

func TestUserRestoresCachedOnlineSubtitleTracks(t *testing.T) {
	t.Run("local video", func(t *testing.T) { testCachedOnlineSubtitleTracks(t, false) })
	t.Run("same gateway file under a new session URL", func(t *testing.T) { testCachedOnlineSubtitleTracks(t, true) })
}

func TestAutomaticSubtitleSearchRetriesEnglishTitleWithMovieYear(t *testing.T) {
	queries := make(chan string, 8)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		switch req.URL.Path {
		case "/sub/search":
			query := req.FormValue("q")
			queries <- query
			if query == "The Signal 2024" {
				fmt.Fprint(w, `{"status":0,"sub":{"subs":[{"id":42,"native_name":"The.Signal.2024.srt","lang":{"desc":"zh-cn"}}]}}`)
			} else {
				fmt.Fprint(w, `{"status":0,"sub":{"subs":[]}}`)
			}
		case "/sub/detail":
			fmt.Fprint(w, `{"status":0,"sub":{"subs":[{"id":42,"filename":"The.Signal.2024.srt","url":"/subtitle.srt"}]}}`)
		case "/subtitle.srt":
			fmt.Fprint(w, "1\n00:00:01,000 --> 00:00:03,000\n这个地方我们现在应该帮他们找到这条路。\n")
		default:
			http.NotFound(w, req)
		}
	}))
	t.Cleanup(server.Close)
	m := behaviorTestManager(t)
	m.Deps.Subtitles = subtitle.NewRegistry(subtitle.NewAssrtProvider(server.URL, "test-token", server.Client()))
	cache := t.TempDir()
	m.Deps.OnlineSubtitleCacheDir = func() string { return cache }
	setBehaviorPref(t, m, config.KeyOnlineSubProviders, []string{subtitle.AssrtID})
	setBehaviorPref(t, m, config.KeySubLang, "zh-Hans")
	m.Deps.ResolveSubtitleEnglishTitle = func(_ context.Context, query subtitle.SearchRequest) (string, int) {
		if query.Title != "Le Signal" || query.Year != 2024 || !slices.Equal(query.Languages, []string{"zh-Hans"}) {
			t.Errorf("metadata fallback lost the localized title, year or subtitle language: %+v", query)
			return "", 0
		}
		return "The Signal", 2024
	}
	finished := make(chan subtitle.SearchResult, 1)
	m.Deps.OnOnlineSubtitleResults = func(_ context.Context, _ *Core, _ string, result subtitle.SearchResult) { finished <- result }
	core := startOffscreenSubtitleCore(t, m)
	clip := onlineSubtitleClip(t, "Le.Signal.mp4")
	if err := core.OpenTrackedMedia(TrackedMedia{URL: clip, Title: "Le Signal", ReleaseYear: 2024, Release: func() {}}); err != nil {
		t.Fatal(err)
	}
	select {
	case result := <-finished:
		if result.Query.Title != "The Signal" || result.Query.Year != 2024 || len(result.Candidates) != 1 ||
			!slices.Equal(result.Query.Languages, []string{"zh-Hans"}) {
			t.Fatalf("unexpected fallback search result: %+v", result)
		}
	case <-time.After(8 * time.Second):
		t.Fatalf("background fallback did not finish; issued %d requests", len(queries))
	}
	if len(queries) != 3 {
		t.Fatalf("got %d subtitle requests, want three", len(queries))
	}
	if got := []string{<-queries, <-queries, <-queries}; !slices.Equal(got, []string{"Le Signal 2024", "Le Signal", "The Signal 2024"}) {
		t.Fatalf("unexpected title or year in subtitle requests: %v", got)
	}
	snap := core.Info.Snapshot()
	if len(snap.SubTracks) != 1 || snap.SID > 0 || snap.SecondSID > 0 {
		t.Fatalf("the matched subtitle was not cached as an inactive track: %+v", snap.SubTracks)
	}
}

func TestUserGetsPreparedOnlineSubtitlesWithoutTurningThemOn(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		requests.Add(1)
		switch req.URL.Path {
		case "/shows/search/Series":
			fmt.Fprint(w, `{"shows":[{"id":"series","name":"Series"}]}`)
		case "/subtitles/get/series/2/3/English":
			fmt.Fprint(w, `{"episode":{"show":"Series","season":2,"number":3},"matchingSubtitles":[{"subtitleId":"match","version":"BTW","language":"English","completed":true}]}`)
		case "/subtitles/download/match":
			fmt.Fprint(w, "1\n00:00:00,100 --> 00:00:02,000\nThis is the place where we can go with them.\n\n2\n00:00:02,100 --> 00:00:03,800\nAnd you are the one who has to be with us.\n")
		default:
			http.NotFound(w, req)
		}
	}))
	t.Cleanup(server.Close)
	cache := t.TempDir()
	m := behaviorTestManager(t)
	m.Deps.Subtitles = subtitle.NewRegistry(subtitle.NewSubVaultProvider(server.URL, server.Client()))
	m.Deps.OnlineSubtitleCacheDir = func() string { return cache }
	m.Deps.OnOnlineSubtitleResults = func(context.Context, *Core, string, subtitle.SearchResult) {}
	setBehaviorPref(t, m, config.KeyOnlineSubProviders, []string{subtitle.SubVaultID})
	setBehaviorPref(t, m, config.KeySubLang, "en")
	if !m.Deps.Config.Bool(config.KeyAutoSearchOnlineSub) || m.Deps.Config.Bool(config.KeyAutoLoadOnlineSub) {
		t.Fatal("default preferences must prepare subtitles without showing them")
	}
	core := startOffscreenSubtitleCore(t, m)
	sidecar := filepath.Join(t.TempDir(), "English.srt")
	if err := os.WriteFile(sidecar, []byte("1\n00:00:00,100 --> 00:00:02,000\nThe file already has subtitles.\n"), 0600); err != nil {
		t.Fatal(err)
	}
	embedded := behaviorTestClip(t, filepath.Join(t.TempDir(), "Series.S02E02.mkv"),
		"-f", "lavfi", "-i", "testsrc2=s=64x36:r=8:d=4", "-i", sidecar, "-c:v", "mpeg4", "-c:s", "srt")
	openOffscreenSubtitleFile(t, core, embedded)
	if core.CanAutoSearchSubtitles(embedded) || len(core.Info.Snapshot().SubTracks) == 0 {
		t.Fatal("a video with embedded subtitles should not be searched")
	}

	clip := onlineSubtitleClip(t, "Series.S02E03.mp4")
	openOffscreenSubtitleFile(t, core, clip)
	prepared := func(s Snapshot) bool {
		return len(s.SubTracks) == 1 && s.SubTracks[0].External && s.SID <= 0 && s.SecondSID <= 0
	}
	waitBehavior(t, core, prepared)
	path := core.Info.Snapshot().SubTracks[0].ExternalFilename
	if _, err := os.Stat(path); err != nil || requests.Load() != 3 {
		t.Fatalf("expected one automatically downloaded cache file, requests=%d, file error=%v", requests.Load(), err)
	}
	core.Shutdown()
	server.Close()

	offlineManager := behaviorTestManager(t)
	offlineManager.Deps.OnlineSubtitleCacheDir = func() string { return cache }
	offline := startOffscreenSubtitleCore(t, offlineManager)
	openOffscreenSubtitleFile(t, offline, clip)
	waitBehavior(t, offline, prepared)
	track := offline.Info.Snapshot().SubTracks[0]
	if track.ExternalFilename != path {
		t.Fatal("reopening did not offer the same cached subtitle")
	}
	if err := offline.SetTrack(model.TrackSub, track.ID); err != nil {
		t.Fatal(err)
	}
	openOffscreenSubtitleFile(t, offline, clip)
	waitBehavior(t, offline, func(s Snapshot) bool { return s.SID > 0 && len(s.SubTracks) == 1 })
}

func testCachedOnlineSubtitleTracks(t *testing.T, useGateway bool) {
	open := func(core *Core, path string) { openOffscreenSubtitleFile(t, core, path) }
	if useGateway {
		gateway, err := vfs.NewGateway()
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = gateway.Close() })
		open = func(core *Core, path string) {
			provider, err := vfs.NewLocal("fixture", filepath.Dir(path))
			if err != nil {
				t.Fatal(err)
			}
			session, err := gateway.Open(t.Context(), provider, filepath.Base(path))
			if err != nil {
				_ = provider.Close()
				t.Fatal(err)
			}
			before := core.Info.Snapshot()
			if session.FileVersion == "" || session.URL == before.CurrentURL {
				t.Fatal("fixture did not expose a version or open a new gateway session")
			}
			if err := core.OpenTrackedMedia(TrackedMedia{
				URL: session.URL, MediaKey: "fixture:" + path, HistoryURL: path, Loopback: true, FileVersion: session.FileVersion,
				Release: func() { _ = session.Close(); _ = provider.Close() },
			}); err != nil {
				t.Fatal(err)
			}
			waitBehavior(t, core, func(s Snapshot) bool {
				return s.PlaybackGeneration > before.PlaybackGeneration && s.CurrentURL == session.URL
			})
		}
	}
	// Given two downloads applied to distinct slots on a video outside the library.
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		switch req.URL.Path {
		case "/shows/search/Series":
			fmt.Fprint(w, `{"shows":[{"id":"series","name":"Series"}]}`)
		case "/subtitles/get/series/2/3/English":
			fmt.Fprint(w, `{"episode":{"show":"Series","season":2,"number":3},"matchingSubtitles":[{"subtitleId":"first","version":"Series.S02E03.WEB-DL-TEAM","language":"English","completed":true},{"subtitleId":"second","version":"Series.S02E03.WEB-DL-ALTERNATE","language":"English","completed":true}]}`)
		case "/subtitles/download/first", "/subtitles/download/second":
			fmt.Fprintf(w, "1\n00:00:00,010 --> 00:00:01,900\nFixture dialogue %s.\n", filepath.Base(req.URL.Path))
		default:
			http.NotFound(w, req)
		}
	}))
	t.Cleanup(server.Close)
	cache := t.TempDir()
	newManager := func() *Manager {
		m := behaviorTestManager(t)
		m.Deps.OnlineSubtitleCacheDir = func() string { return cache }
		setBehaviorPref(t, m, config.KeyAutoSearchOnlineSub, false)
		return m
	}
	m := newManager()
	m.Deps.Subtitles = subtitle.NewRegistry(subtitle.NewSubVaultProvider(server.URL, server.Client()))
	setBehaviorPref(t, m, config.KeyOnlineSubProviders, []string{subtitle.SubVaultID})
	first := startOffscreenSubtitleCore(t, m)
	clip := onlineSubtitleClip(t, "Series.S02E03.WEB-DL-TEAM.mp4")
	other := onlineSubtitleClip(t, "Series.S02E04.WEB-DL-TEAM.mp4")
	open(first, clip)
	result, err := first.FindOnlineSubtitles(t.Context(), subtitle.SearchRequest{Languages: []string{"en"}}, nil)
	if err != nil || len(result.Candidates) != 2 {
		t.Fatalf("search: %d candidates, %v (%+v)", len(result.Candidates), err, result.Sources)
	}
	primary, err := first.ApplyOnlineSubtitle(t.Context(), result.Candidates[0].Handle, model.TrackSub)
	if err != nil {
		t.Fatal(err)
	}
	secondary, err := first.ApplyOnlineSubtitle(t.Context(), result.Candidates[1].Handle, model.TrackSecondSub)
	if err != nil {
		t.Fatal(err)
	}
	first.Shutdown()
	server.Close()

	// When the app starts a new player with only the existing cache available.
	offline := startOffscreenSubtitleCore(t, newManager())
	open(offline, clip)
	selected := func(s Snapshot, path string, id int) bool {
		return id > 0 && slices.ContainsFunc(s.SubTracks, func(track model.Track) bool {
			return track.ID == id && mediaIdentity(track.ExternalFilename) == path
		})
	}
	waitBehavior(t, offline, func(s Snapshot) bool {
		return selected(s, primary.Path, s.SID) && selected(s, secondary.Path, s.SecondSID)
	})

	// Then another episode has no restored track, and explicitly switching a
	// slot off removes only that slot's association for the original video.
	open(offline, other)
	if s := offline.Info.Snapshot(); len(s.SubTracks) != 0 {
		t.Fatalf("carried cached subtitles into another episode: %+v", s.SubTracks)
	}
	open(offline, clip)
	waitBehavior(t, offline, func(s Snapshot) bool { return s.SID > 0 && s.SecondSID > 0 })
	if err := offline.SetTrack(model.TrackSub, 0); err != nil {
		t.Fatal(err)
	}
	open(offline, clip)
	waitBehavior(t, offline, func(s Snapshot) bool { return selected(s, secondary.Path, s.SecondSID) })
	if s := offline.Info.Snapshot(); s.SID != 0 || len(s.SubTracks) != 1 {
		t.Fatalf("restored an explicitly disabled track: %+v", s.SubTracks)
	}

	// Replacing the media at the same path invalidates the selection. Even for
	// the original version, a cleared cache leaves the video able to play.
	info, err := os.Stat(clip)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(clip, info.ModTime(), info.ModTime().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	open(offline, clip)
	if s := offline.Info.Snapshot(); len(s.SubTracks) != 0 {
		t.Fatalf("restored tracks for a changed media file: %+v", s.SubTracks)
	}
	if err := os.Chtimes(clip, info.ModTime(), info.ModTime()); err != nil {
		t.Fatal(err)
	}
	open(offline, clip)
	waitBehavior(t, offline, func(s Snapshot) bool { return selected(s, secondary.Path, s.SecondSID) })
	if err := os.WriteFile(secondary.Path, []byte("1\n00:00:00,010 --> 00:00:01,900\nChanged cache entry.\n"), 0600); err != nil {
		t.Fatal(err)
	}
	open(offline, clip)
	if s := offline.Info.Snapshot(); len(s.SubTracks) != 0 {
		t.Fatalf("restored a cached file whose contents had changed: %+v", s.SubTracks)
	}
	if err := os.RemoveAll(cache); err != nil {
		t.Fatal(err)
	}
	open(offline, clip)
	if s := offline.Info.Snapshot(); len(s.SubTracks) != 0 || (s.State != model.StatePaused && s.State != model.StatePlaying) {
		t.Fatalf("cleared cache interfered with playback: state %v, tracks %+v", s.State, s.SubTracks)
	}
}

func onlineSubtitleFixture(t *testing.T, serveFile http.HandlerFunc) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		switch req.URL.Path {
		case "/sub/search":
			if req.FormValue("q") != "Series" || req.Header.Get("Authorization") != "Bearer test-token" {
				http.Error(w, "invalid search", http.StatusBadRequest)
				return
			}
			fmt.Fprint(w, `{"status":0,"sub":{"subs":[{"id":42,"native_name":"Series.S02E03.1080p.WEB-DL-TEAM.srt","lang":{"desc":"zh-cn"}}]}}`)
		case "/sub/detail":
			if req.FormValue("id") != "42" || req.Header.Get("Authorization") != "Bearer test-token" {
				http.Error(w, "invalid selection", http.StatusBadRequest)
				return
			}
			fmt.Fprint(w, `{"status":0,"sub":{"subs":[{"id":42,"filename":"Series.S02E03.1080p.WEB-DL-TEAM.srt","url":"/subtitle.srt"}]}}`)
		case "/subtitle.srt":
			serveFile(w, req)
		default:
			http.NotFound(w, req)
		}
	}))
}

func setOnlineSubtitleService(t *testing.T, m *Manager, server *httptest.Server) {
	t.Helper()
	m.Deps.Subtitles = subtitle.NewRegistry(subtitle.NewAssrtProvider(server.URL, "test-token", server.Client()))
	dir := t.TempDir()
	m.Deps.OnlineSubtitleCacheDir = func() string { return dir }
	setBehaviorPref(t, m, config.KeyOnlineSubProviders, []string{subtitle.AssrtID})
	setBehaviorPref(t, m, config.KeyAutoSearchOnlineSub, false)
}

func onlineSubtitleClip(t *testing.T, filename string) string {
	t.Helper()
	return behaviorTestClip(t, filepath.Join(t.TempDir(), filename),
		"-f", "lavfi", "-i", "testsrc2=s=64x36:r=8:d=4", "-c:v", "mpeg4")
}
