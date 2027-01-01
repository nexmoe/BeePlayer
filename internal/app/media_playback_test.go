package app

import (
	"context"
	"fmt"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/download"
	"github.com/nexmoe/BeePlayer/internal/library"
	"github.com/nexmoe/BeePlayer/internal/player"
	"github.com/nexmoe/BeePlayer/internal/ui/welcome"
	"github.com/nexmoe/BeePlayer/internal/vfs"
)

func TestResolveVFSPlaybackMergesLocalOriginSidecarsForOfflineCopy(t *testing.T) {
	ctx := t.Context()
	dataDir := t.TempDir()
	srcDir := t.TempDir()
	mediaName := "Lesson via VidBee.mp4"
	if err := os.WriteFile(filepath.Join(srcDir, mediaName), []byte("media-bytes"), 0o600); err != nil {
		t.Fatal(err)
	}

	a := newV2App(t, dataDir)
	disableV2BuiltinMetadata(t, a)
	source, err := (welcomeSources{welcomeBridge{app: a}}).AddSource(welcome.SourceConfig{
		Kind:      welcome.SourceLocal,
		Name:      "VidBee",
		LocalPath: srcDir,
	})
	checkPluginE2E(t, err)
	file := library.MediaFile{
		ID:       library.MediaFileID(source.ID, mediaName),
		SourceID: source.ID,
		Path:     mediaName,
	}
	checkPluginE2E(t, a.LibraryDB.RememberMediaFile(ctx, file))

	// Enqueue an offline copy before any sidecar exists next to the original file.
	tasks, err := a.EnqueueDownload(ctx, source.ID, mediaName)
	checkPluginE2E(t, err)
	if len(tasks) != 1 {
		t.Fatalf("expected 1 offline task, got %+v", tasks)
	}
	if !awaitPluginCondition(5*time.Second, func() bool {
		row, err := a.LibraryDB.GetDownload(ctx, tasks[0].ID)
		return err == nil && row.State == download.StateCompleted
	}) {
		t.Fatal("offline copy did not complete")
	}

	// Later, a sidecar subtitle is materialized next to the original local media file.
	subName := "Lesson via VidBee.asr-zh.vtt"
	subPath := filepath.Join(srcDir, subName)
	if err := os.WriteFile(subPath, []byte("WEBVTT\n\n00:00:00.000 --> 00:00:02.000\n你好\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	resolvedSubPath, err := filepath.EvalSymlinks(subPath)
	checkPluginE2E(t, err)

	media, _, err := a.resolveVFSPlayback(ctx, file)
	checkPluginE2E(t, err)
	defer media.Close()
	if !media.OfflineCopy || media.URL != tasks[0].LocalPath {
		t.Fatalf("expected offline copy playback, got %+v", media)
	}
	if len(media.Subtitles) != 1 || media.Subtitles[0].URL != resolvedSubPath || media.Subtitles[0].Language != "zh" {
		t.Fatalf("expected fallback origin sidecar subtitle %q, got %+v", resolvedSubPath, media.Subtitles)
	}
}

func TestScrapedMultiSeasonSeriesBuildsOrderedPlaylistAndAutoAdvances(t *testing.T) {
	ctx := t.Context()
	dataDir := t.TempDir()
	srcDir := t.TempDir()
	s1Dir := filepath.Join(srcDir, "Season 1")
	s2Dir := filepath.Join(srcDir, "Season 2")
	for _, d := range []string{s1Dir, s2Dir} {
		checkPluginE2E(t, os.MkdirAll(d, 0o755))
	}
	ep1Path := filepath.Join(s1Dir, "Show.S01E01.wav")
	ep2Path := filepath.Join(s1Dir, "Show.S01E02.wav")
	ep3Path := filepath.Join(s2Dir, "Show.S02E01.wav")
	for _, p := range []string{ep1Path, ep2Path, ep3Path} {
		checkPluginE2E(t, os.WriteFile(p, pluginE2EWave(), 0o600))
	}

	a := newV2App(t, dataDir)
	disableV2BuiltinMetadata(t, a)
	configureV2Player(t, a)
	checkPluginE2E(t, a.Config.Set(config.KeyPlaylistAutoPlayNext, true))
	checkPluginE2E(t, a.Config.Set(config.KeyKeepOpenOnFileEnd, true))

	source, err := (welcomeSources{welcomeBridge{app: a}}).AddSource(welcome.SourceConfig{
		Kind:      welcome.SourceLocal,
		Name:      "TV Library",
		LocalPath: srcDir,
	})
	checkPluginE2E(t, err)

	seriesID := "series-severance"
	checkPluginE2E(t, a.LibraryDB.PutMediaItem(ctx, library.MediaItem{
		ID:          seriesID,
		Kind:        "series",
		Title:       "Severance",
		BackdropKey: "backdrop-severance",
	}))
	eps := []struct {
		id, rel, title, still string
		season, num           int
	}{
		{"ep-101", "Season 1/Show.S01E01.wav", "Good News About Hell", "still-101", 1, 1},
		{"ep-102", "Season 1/Show.S01E02.wav", "Half Loop", "still-102", 1, 2},
		{"ep-201", "Season 2/Show.S02E01.wav", "Hello, Ms. Cobel", "still-201", 2, 1},
	}
	var ep2File library.MediaFile
	for _, ep := range eps {
		checkPluginE2E(t, a.LibraryDB.PutEpisode(ctx, library.Episode{
			ID:         ep.id,
			SeriesID:   seriesID,
			SeasonNum:  ep.season,
			EpisodeNum: ep.num,
			Title:      ep.title,
			StillKey:   ep.still,
			RuntimeSec: 2,
		}))
		mf := library.MediaFile{
			ID:          library.MediaFileID(source.ID, ep.rel),
			EpisodeID:   ep.id,
			SourceID:    source.ID,
			Path:        ep.rel,
			DurationSec: 2,
		}
		checkPluginE2E(t, a.LibraryDB.PutMediaFile(ctx, mf))
		if ep.id == "ep-102" {
			ep2File = mf
		}
	}
	checkPluginE2E(t, a.LibraryDB.PutWatchProgress(ctx, library.WatchProgress{
		MediaKey:    library.MediaFileID(source.ID, eps[0].rel),
		PositionSec: 2,
		DurationSec: 2,
		Watched:     true,
	}))

	// Playing S01E02 (Season 1 finale) must load all 3 episodes across Season 1 & Season 2
	// in order and auto-advance across seasons to S02E01 when S01E02 finishes!
	checkPluginE2E(t, a.PlayMediaItem(ctx, seriesID, "ep-102"))
	core := a.Players.Active()
	waitForPlayback(t, core, func(s player.Snapshot) bool {
		return len(s.Playlist) == 3 &&
			s.CurrentPlaylistIndex == 1 &&
			s.Title == "S01E02 · Half Loop"
	})

	snap := core.Info.Snapshot()
	if snap.Playlist[0].Title != "S01E01 · Good News About Hell" || !snap.Playlist[0].Watched ||
		snap.Playlist[1].Title != "S01E02 · Half Loop" || snap.Playlist[1].Subtitle != "Severance" ||
		snap.Playlist[2].Title != "S02E01 · Hello, Ms. Cobel" || snap.Playlist[2].ArtworkKey != "still-201" {
		t.Fatalf("unexpected scraped series playlist: %+v", snap.Playlist)
	}

	// Wait for S01E02 (2s audio clip) to finish and automatically advance into Season 2 Episode 1.
	waitForPlayback(t, core, func(s player.Snapshot) bool {
		return s.CurrentPlaylistIndex == 2 && s.Title == "S02E01 · Hello, Ms. Cobel"
	})
	if !awaitPluginCondition(5*time.Second, func() bool {
		p, err := a.LibraryDB.GetWatchProgress(ctx, ep2File.ID)
		return err == nil && p.Watched
	}) {
		t.Fatal("expected S01E02 to be marked watched in LibraryDB after EOF auto-advance")
	}
}

func TestScrapedRemoteVFSSeriesPlaylistLazyResolveAndAutoNext(t *testing.T) {
	ctx := t.Context()
	wave := pluginE2EWave()
	bucket := &v2Bucket{t: t, files: map[string][]byte{
		"Show/S01E01.wav":    wave,
		"Show/S01E02.wav":    wave,
		"Show/S01E02.en.srt": []byte("1\n00:00:00,000 --> 00:00:02,000\nHello Ep2\n"),
		"Show/S01E03.wav":    wave,
		"Show/S01E03.en.srt": []byte("1\n00:00:00,000 --> 00:00:02,000\nHello Ep3\n"),
	}}
	server := httptest.NewServer(bucket)
	defer server.Close()

	a := newV2App(t, t.TempDir())
	disableV2BuiltinMetadata(t, a)
	configureV2Player(t, a)
	checkPluginE2E(t, a.Config.Set(config.KeyLibraryAutoScan, false))
	checkPluginE2E(t, a.Config.Set(config.KeyPlaylistAutoPlayNext, true))
	checkPluginE2E(t, a.Config.Set(config.KeyKeepOpenOnFileEnd, true))

	source := addV2Bucket(t, a, server.URL)
	seriesID := "series-remote-show"
	checkPluginE2E(t, a.LibraryDB.PutMediaItem(ctx, library.MediaItem{
		ID:    seriesID,
		Kind:  "series",
		Title: "Remote Show",
	}))
	for i, title := range []string{"Pilot", "Second", "Third"} {
		epNum := i + 1
		epID := "remote-ep-" + string(rune('0'+epNum))
		rel := "Show/S01E0" + string(rune('0'+epNum)) + ".wav"
		checkPluginE2E(t, a.LibraryDB.PutEpisode(ctx, library.Episode{
			ID:         epID,
			SeriesID:   seriesID,
			SeasonNum:  1,
			EpisodeNum: epNum,
			Title:      title,
			RuntimeSec: 2,
		}))
		checkPluginE2E(t, a.LibraryDB.PutMediaFile(ctx, library.MediaFile{
			ID:          library.MediaFileID(source.ID, rel),
			EpisodeID:   epID,
			SourceID:    source.ID,
			Path:        rel,
			DurationSec: 2,
		}))
	}

	// Start via PlayVFS on Episode 2 (as from Source Browser or Library) -> must resolve series playlist!
	checkPluginE2E(t, a.PlayVFS(ctx, source.ID, "Show/S01E02.wav"))
	core := a.Players.Active()
	waitForPlayback(t, core, func(s player.Snapshot) bool {
		return len(s.Playlist) == 3 &&
			s.CurrentPlaylistIndex == 1 &&
			s.Title == "S01E02 · Second" &&
			s.DisplayTitle(true) == "Remote Show · S01E02 · Second" &&
			len(s.SubTracks) == 1
	})

	// Episode 2 finishes (2s) -> lazily resolves Episode 3 from VFS gateway with its own sidecar subtitle!
	waitForPlayback(t, core, func(s player.Snapshot) bool {
		return s.CurrentPlaylistIndex == 2 &&
			s.Title == "S01E03 · Third" &&
			s.DisplayTitle(true) == "Remote Show · S01E03 · Third" &&
			len(s.SubTracks) == 1
	})
}

func TestWelcomeSeriesCardAndDetailTargetInProgressEpisode(t *testing.T) {
	ctx := t.Context()
	a := newV2App(t, t.TempDir())
	disableV2BuiltinMetadata(t, a)
	checkPluginE2E(t, a.Config.Set(config.KeyLibraryAutoScan, false))
	checkPluginE2E(t, a.ensureMediaPlatform())

	source := library.Source{ID: "src-local", Kind: "local", Name: "Local"}
	checkPluginE2E(t, a.LibraryDB.PutSource(ctx, source))

	seriesID := "series-cyberpunk"
	checkPluginE2E(t, a.LibraryDB.PutMediaItem(ctx, library.MediaItem{
		ID:    seriesID,
		Kind:  "series",
		Title: "Cyberpunk: Edgerunners",
	}))
	epFiles := make([]library.MediaFile, 3)
	for i := range 3 {
		epNum := i + 1
		epID := "cp-s02e0" + string(rune('0'+epNum))
		rel := "Edgerunners/S02E0" + string(rune('0'+epNum)) + ".mkv"
		checkPluginE2E(t, a.LibraryDB.PutEpisode(ctx, library.Episode{
			ID:         epID,
			SeriesID:   seriesID,
			SeasonNum:  2,
			EpisodeNum: epNum,
			Title:      "Ep " + string(rune('0'+epNum)),
			RuntimeSec: 1600,
		}))
		f := library.MediaFile{
			ID:          library.MediaFileID(source.ID, rel),
			EpisodeID:   epID,
			SourceID:    source.ID,
			Path:        rel,
			DurationSec: 1600,
		}
		epFiles[i] = f
		checkPluginE2E(t, a.LibraryDB.PutMediaFile(ctx, f))
	}

	now := time.Now().Truncate(time.Second)
	checkPluginE2E(t, a.LibraryDB.PutWatchProgress(ctx, library.WatchProgress{
		MediaKey:     epFiles[0].ID,
		PositionSec:  1600,
		DurationSec:  1600,
		Watched:      true,
		LastPlayedAt: now.Add(-2 * time.Hour),
		UpdatedAt:    now.Add(-2 * time.Hour),
	}))
	checkPluginE2E(t, a.LibraryDB.PutWatchProgress(ctx, library.WatchProgress{
		MediaKey:     epFiles[2].ID,
		PositionSec:  1520,
		DurationSec:  1600,
		Watched:      false,
		LastPlayedAt: now,
		UpdatedAt:    now,
	}))

	wl := welcomeLibrary{welcomeBridge{app: a}}
	det, ok := wl.GetDetail(seriesID)
	if !ok || det == nil {
		t.Fatalf("GetDetail(%q) failed", seriesID)
	}
	wantURL := filePlayURL(epFiles[2])
	if det.PlayURL != wantURL {
		t.Fatalf("det.PlayURL = %q, want episode 3 URL %q", det.PlayURL, wantURL)
	}
	if det.CurrentSeason != 2 || det.CurrentEpisode != 3 {
		t.Fatalf("det current episode = S%dE%d, want S2E3", det.CurrentSeason, det.CurrentEpisode)
	}
	if len(det.Seasons) != 1 || len(det.Seasons[0].Episodes) != 3 {
		t.Fatalf("unexpected seasons: %+v", det.Seasons)
	}
	if got := det.Seasons[0].Episodes[2].LastPlayedAt; !got.Equal(now) {
		t.Fatalf("ep3 LastPlayedAt = %v, want %v", got, now)
	}
}

func TestWriteMediaProgressSkipsRoutineMidPlaybackRefresh(t *testing.T) {
	ctx := t.Context()
	cfg, err := config.OpenStore("")
	checkPluginE2E(t, err)
	db, err := library.Open(ctx, filepath.Join(t.TempDir(), "library.db"))
	checkPluginE2E(t, err)
	t.Cleanup(func() { _ = db.Close() })
	a := &Application{Config: cfg, LibraryDB: db}

	var notifies atomic.Int32
	unsub := a.media.changes.subscribe(func() { notifies.Add(1) })
	defer unsub()

	origin := mediaOrigin{key: "file-episode-1"}

	// 1. First progress entry must notify Welcome so Continue Watching picks it up.
	checkPluginE2E(t, a.writeMediaProgress(ctx, origin, player.TrackedProgress{
		Position: 5, Duration: 1800,
	}))
	if got := notifies.Load(); got != 1 {
		t.Fatalf("first progress notify count = %d, want 1", got)
	}

	// 2. Routine 5-second checkpoints during active playback must persist to SQLite
	// without firing a full WelcomeWindow library refresh every 5 seconds.
	for _, pos := range []float64{10, 15, 20, 25} {
		checkPluginE2E(t, a.writeMediaProgress(ctx, origin, player.TrackedProgress{
			Position: pos, Duration: 1800,
		}))
	}
	if got := notifies.Load(); got != 1 {
		t.Fatalf("routine playing checkpoints fired %d extra Welcome refreshes, want 0", got-1)
	}
	saved, err := a.LibraryDB.GetWatchProgress(ctx, origin.key)
	checkPluginE2E(t, err)
	if saved.PositionSec != 25 {
		t.Fatalf("saved position = %v, want 25", saved.PositionSec)
	}

	// 3. Pause, watched transition, and final checkpoint must notify immediately.
	checkPluginE2E(t, a.writeMediaProgress(ctx, origin, player.TrackedProgress{
		Position: 30, Duration: 1800, Paused: true,
	}))
	if got := notifies.Load(); got != 2 {
		t.Fatalf("paused progress notify count = %d, want 2", got)
	}

	checkPluginE2E(t, a.writeMediaProgress(ctx, origin, player.TrackedProgress{
		Position: 1800, Duration: 1800, Watched: true,
	}))
	if got := notifies.Load(); got != 3 {
		t.Fatalf("watched transition notify count = %d, want 3", got)
	}

	checkPluginE2E(t, a.writeMediaProgress(ctx, origin, player.TrackedProgress{
		Position: 1800, Duration: 1800, Watched: true, Final: true,
	}))
	if got := notifies.Load(); got != 4 {
		t.Fatalf("final progress notify count = %d, want 4", got)
	}

	checkPluginE2E(t, a.writeMediaProgress(ctx, origin, player.TrackedProgress{
		Position: 5, Duration: 1800, Started: true,
	}))
	if got := notifies.Load(); got != 5 {
		t.Fatalf("starting a previously played episode sent %d total notifications, want 5", got)
	}
}

func TestBuildTrackedMediaStableMediaKey(t *testing.T) {
	ctx := t.Context()
	a := newV2App(t, t.TempDir())
	checkPluginE2E(t, a.ensureMediaPlatform())

	// 1. Remote plugin source with changing transient stream URLs must keep a stable origin file ID.
	var call atomic.Int32
	ps, err := vfs.NewPluginSource(vfs.PluginSourceOptions{
		ID:   "test.catalog",
		Name: "OnlineCatalog",
		List: func(context.Context, string) ([]vfs.Entry, error) { return nil, nil },
		Stat: func(context.Context, string) (vfs.Entry, error) { return vfs.Entry{Name: "第965集"}, nil },
		ResolveStream: func(context.Context, string) (vfs.PluginStream, error) {
			n := call.Add(1)
			return vfs.PluginStream{
				URL:    fmt.Sprintf("https://cdn-%d.example.com/ep-965/index.m3u8?sig=%d", n, n),
				Direct: true,
				Format: "hls",
			}, nil
		},
		AllowsURL: func(raw string) bool { return strings.HasPrefix(raw, "https://cdn-") },
	})
	checkPluginE2E(t, err)
	checkPluginE2E(t, a.VFSRegistry.Register(ps))

	remoteFile := library.MediaFile{SourceID: ps.ID(), Path: "anime/conan/ep-965"}
	wantRemoteKey := library.MediaFileID(ps.ID(), remoteFile.Path)

	m1, err := a.buildTrackedMedia(ctx, remoteFile)
	checkPluginE2E(t, err)
	defer m1.Close()
	m2, err := a.buildTrackedMedia(ctx, remoteFile)
	checkPluginE2E(t, err)
	defer m2.Close()

	if m1.URL == m2.URL {
		t.Fatalf("expected different transient URLs, both were %q", m1.URL)
	}
	if m1.MediaKey != wantRemoteKey || m2.MediaKey != wantRemoteKey {
		t.Fatalf("remote MediaKey = (%q, %q), want %q", m1.MediaKey, m2.MediaKey, wantRemoteKey)
	}

	// 2. Local library source keeps the canonical local filesystem path so Library and Finder opens share chats.
	disableV2BuiltinMetadata(t, a)
	localDir := t.TempDir()
	localPath := filepath.Join(localDir, "talk.mp4")
	checkPluginE2E(t, os.WriteFile(localPath, []byte("fixture"), 0600))
	wantLocalPath, err := filepath.EvalSymlinks(localPath)
	checkPluginE2E(t, err)
	localSrc, err := (welcomeSources{welcomeBridge{app: a}}).AddSource(welcome.SourceConfig{
		Kind:      welcome.SourceLocal,
		Name:      "VidBee",
		LocalPath: localDir,
	})
	checkPluginE2E(t, err)

	mLocal, err := a.buildTrackedMedia(ctx, library.MediaFile{SourceID: localSrc.ID, Path: "talk.mp4"})
	checkPluginE2E(t, err)
	defer mLocal.Close()
	if mLocal.MediaKey != wantLocalPath {
		t.Fatalf("local MediaKey = %q, want %q", mLocal.MediaKey, wantLocalPath)
	}
}
