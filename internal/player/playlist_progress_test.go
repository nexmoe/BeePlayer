package player

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/mpv"
)

func TestPlaylistMetadataStableTitleAndNoWipeOnSwitch(t *testing.T) {
	dir := t.TempDir()
	videoPath := filepath.Join(dir, "01-opening.mp4")
	m3uVideoPath := filepath.Join(dir, "02-m3u-titled.mp4")
	audioPath := filepath.Join(dir, "03-theme.flac")
	streamURL := "https://example.com/live/channel.m3u8"

	c := NewCore(1, CoreDeps{})
	c.cachePlaylistVideoInfo(videoPath, &model.VideoInfo{
		Path:     videoPath,
		Title:    "Muxer Junk Container Title",
		Duration: 1200 * time.Second,
		HasVideo: true,
		HasAudio: true,
	})
	c.cachePlaylistVideoInfo(audioPath, &model.VideoInfo{
		Path:     audioPath,
		Title:    "Night Drive",
		Artist:   "Northwind Audio",
		Duration: 243 * time.Second,
		HasVideo: false,
		HasAudio: true,
	})

	// Initial playlist before playback starts:
	// - videoPath has no title (just filename)
	// - m3uVideoPath has an explicit pre-load title (e.g. M3U #EXTINF)
	// - audioPath has no title yet from mpv (populated from cached ID3 tags)
	// - streamURL has a stream title
	initial := []model.PlaylistItem{
		{Filename: videoPath},
		{Filename: m3uVideoPath, Title: "Episode 2 (M3U)"},
		{Filename: audioPath},
		{Filename: streamURL, Title: "Live Keynote", IsNetwork: true},
	}
	enriched1 := c.enrichPlaylist(initial, nil)

	if enriched1[0].Title != "" {
		t.Fatalf("local video title should stay empty (filename), got %q", enriched1[0].Title)
	}
	if enriched1[0].Duration != 1200 {
		t.Fatalf("local video cached duration = %v, want 1200", enriched1[0].Duration)
	}
	if enriched1[1].Title != "Episode 2 (M3U)" {
		t.Fatalf("explicit M3U title = %q, want %q", enriched1[1].Title, "Episode 2 (M3U)")
	}
	if enriched1[2].Title != "Night Drive" || enriched1[2].Artist != "Northwind Audio" || enriched1[2].Duration != 243 {
		t.Fatalf("audio metadata not applied: %+v", enriched1[2])
	}
	if enriched1[3].Title != "Live Keynote" {
		t.Fatalf("network stream title = %q, want %q", enriched1[3].Title, "Live Keynote")
	}

	// Simulate entering playback of videoPath: mpv demuxes the file and suddenly injects
	// the embedded container title into playlist[0], while omitting Duration/Artist for every item.
	afterPlay := []model.PlaylistItem{
		{Filename: videoPath, Title: "Muxer Junk Container Title", IsCurrent: true, IsPlaying: true},
		{Filename: m3uVideoPath},
		{Filename: audioPath},
		{Filename: streamURL, Title: "Live Keynote", IsNetwork: true},
	}
	enriched2 := c.enrichPlaylist(afterPlay, enriched1)

	if enriched2[0].Title != "" {
		t.Fatalf("local video title mutated after entering playback: got %q, want empty (stable filename)", enriched2[0].Title)
	}
	if enriched2[0].Duration != 1200 {
		t.Fatalf("duration wiped on track switch: got %v, want 1200", enriched2[0].Duration)
	}
	if enriched2[1].Title != "Episode 2 (M3U)" {
		t.Fatalf("explicit M3U title lost on switch: got %q", enriched2[1].Title)
	}
	if enriched2[2].Title != "Night Drive" || enriched2[2].Artist != "Northwind Audio" || enriched2[2].Duration != 243 {
		t.Fatalf("audio metadata wiped on switch: %+v", enriched2[2])
	}

	// Simulate switching AWAY from videoPath to m3uVideoPath: mpv retains the demuxed
	// container title on the previously-played videoPath even after IsCurrent becomes false!
	// videoPath must STILL keep its stable filename (empty Title) and never flip to container tag.
	afterSwitchAway := []model.PlaylistItem{
		{Filename: videoPath, Title: "Muxer Junk Container Title", IsCurrent: false, IsPlaying: false},
		{Filename: m3uVideoPath, Title: "Episode 2 (M3U)", IsCurrent: true, IsPlaying: true},
		{Filename: audioPath},
		{Filename: streamURL, Title: "Live Keynote", IsNetwork: true},
	}
	enriched3 := c.enrichPlaylist(afterSwitchAway, enriched2)
	if enriched3[0].Title != "" {
		t.Fatalf("local video title mutated after switching away (leftover mpv tag): got %q, want empty", enriched3[0].Title)
	}
	if enriched3[1].Title != "Episode 2 (M3U)" {
		t.Fatalf("explicit M3U title = %q, want %q", enriched3[1].Title, "Episode 2 (M3U)")
	}

	// Directly opened local video (IsCurrent=true from the very first observation) must also
	// keep its stable filename after switching away while mpv retains its demuxed container tag.
	directVideo := filepath.Join(dir, "direct-open.mp4")
	directCore := NewCore(2, CoreDeps{})
	d1 := directCore.enrichPlaylist([]model.PlaylistItem{
		{Filename: directVideo, Title: "Demuxed Title", IsCurrent: true, IsPlaying: true},
		{Filename: m3uVideoPath},
	}, nil)
	if d1[0].Title != "" {
		t.Fatalf("direct-open local video title while current = %q, want empty", d1[0].Title)
	}
	d2 := directCore.enrichPlaylist([]model.PlaylistItem{
		{Filename: directVideo, Title: "Demuxed Title", IsCurrent: false, IsPlaying: false},
		{Filename: m3uVideoPath, IsCurrent: true, IsPlaying: true},
	}, d1)
	if d2[0].Title != "" {
		t.Fatalf("direct-open local video title mutated after switching away: got %q, want empty", d2[0].Title)
	}
}

func TestPlaylistProgressPersistenceAndActions(t *testing.T) {
	dir := t.TempDir()
	histPath := filepath.Join(dir, "history.json")
	watchLaterDir := filepath.Join(dir, "watch_later")
	if err := os.MkdirAll(watchLaterDir, 0o700); err != nil {
		t.Fatal(err)
	}
	ep1 := filepath.Join(dir, "ep01.mp4")
	ep2 := filepath.Join(dir, "ep02.mp4")
	ep3 := filepath.Join(dir, "ep03.mp4")

	cfg, err := config.OpenStore("")
	if err != nil {
		t.Fatal(err)
	}
	hist, err := config.OpenHistoryStore(histPath)
	if err != nil {
		t.Fatal(err)
	}
	// Pre-populate persisted history: ep1 watched (~98%), ep2 halfway (50%).
	if err := hist.Add(model.HistoryEntry{
		URL:      ep1,
		Duration: 1000 * time.Second,
		Progress: 985 * time.Second,
	}); err != nil {
		t.Fatal(err)
	}
	if err := hist.Add(model.HistoryEntry{
		URL:      ep2,
		Duration: 600 * time.Second,
		Progress: 300 * time.Second,
	}); err != nil {
		t.Fatal(err)
	}

	m := NewManager(ManagerDeps{
		Config:        cfg,
		History:       hist,
		WatchLaterDir: watchLaterDir,
		NewMPV:        func() *mpv.Controller { return nil },
	})
	c := m.NewPlayerCore()
	t.Cleanup(c.Shutdown)

	// 1. Playlist hydration from persisted HistoryStore restores Progress, Duration, and Watched.
	hydrated := c.enrichPlaylist([]model.PlaylistItem{
		{Filename: ep1},
		{Filename: ep2},
		{Filename: ep3, Duration: 400, IsCurrent: true, IsPlaying: true},
	}, nil)
	c.Info.Update(func(s *Snapshot) {
		s.CurrentURL = ep3
		s.Duration = 400
		s.Position = 120
		s.Playlist = hydrated
	})

	snap := c.Info.Snapshot()
	if !snap.Playlist[0].Watched || snap.Playlist[0].Progress != 985 || snap.Playlist[0].Duration != 1000 {
		t.Fatalf("ep1 not hydrated as watched: %+v", snap.Playlist[0])
	}
	if snap.Playlist[1].Watched || snap.Playlist[1].Progress != 300 || snap.Playlist[1].Duration != 600 {
		t.Fatalf("ep2 not hydrated at 50%%: %+v", snap.Playlist[1])
	}

	// 2. Live time-pos updates record progress and survive flushing on track switch.
	c.propertyChanged("time-pos", float64(180))
	c.flushCurrentPlaylistProgress(false)
	snap = c.Info.Snapshot()
	if snap.Playlist[2].Progress != 180 || snap.Playlist[2].Watched {
		t.Fatalf("ep3 progress after flush = %+v, want progress=180 watched=false", snap.Playlist[2])
	}

	// 3. Natural EOF marks item as watched with full duration.
	c.flushCurrentPlaylistProgress(true)
	snap = c.Info.Snapshot()
	if !snap.Playlist[2].Watched || snap.Playlist[2].Progress != 400 {
		t.Fatalf("ep3 after EOF = %+v, want progress=400 watched=true", snap.Playlist[2])
	}

	// 4. ResetPlaylistItemProgress clears snapshot, HistoryStore progress, and watch-later file.
	resumeFile := filepath.Join(watchLaterDir, InspectorWatchLaterHash(ep2, false))
	if err := os.WriteFile(resumeFile, []byte("start=300\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	c.ResetPlaylistItemProgress(1)
	snap = c.Info.Snapshot()
	if snap.Playlist[1].Progress != 0 || snap.Playlist[1].Watched {
		t.Fatalf("ep2 after ResetPlaylistItemProgress = %+v, want 0/false", snap.Playlist[1])
	}
	if _, err := os.Stat(resumeFile); !os.IsNotExist(err) {
		t.Fatalf("expected watch-later file removed on reset, err=%v", err)
	}
	for _, he := range hist.Entries() {
		if mediaIdentity(he.URL) == mediaIdentity(ep2) && he.Progress != 0 {
			t.Fatalf("expected HistoryStore progress reset to 0 for ep2, got %v", he.Progress)
		}
	}

	// 5. MarkPlaylistItemWatched marks ep2 watched in snapshot and HistoryStore.
	c.MarkPlaylistItemWatched(1)
	snap = c.Info.Snapshot()
	if !snap.Playlist[1].Watched || snap.Playlist[1].Progress != 600 {
		t.Fatalf("ep2 after MarkPlaylistItemWatched = %+v, want progress=600 watched=true", snap.Playlist[1])
	}
}
