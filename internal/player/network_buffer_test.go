package player

import (
	"math"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync"
	"testing"

	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/model"
)

// Surface: real libmpv, tracked network playlist, range-capable HTTP server.
func TestNetworkReadAhead(t *testing.T) {
	t.Run("user pauses a fast remote episode and buffers five minutes beyond the original 512 MiB budget", func(t *testing.T) {
		// Given a high bitrate remote program, with the server holding back the body after startup.
		m := behaviorTestManager(t)
		setBehaviorPref(t, m, config.KeyTempStorageFolder, t.TempDir())
		file := behaviorTestClip(t, filepath.Join(t.TempDir(), "episode.wav"), "-f", "lavfi", "-i", "anullsrc=r=192000:cl=5.1:d=355", "-c:a", "pcm_s16le")
		ready := make(chan struct{})
		release := sync.OnceFunc(func() { close(ready) })
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.ServeFile(&heldResponse{ResponseWriter: w, step: 48 << 20, gates: []chan struct{}{ready}, r: r}, r, file)
		}))
		defer srv.Close()
		c := m.NewPlayerCoreWithOptions(map[string]string{"vo": "null", "ao": "null"})
		defer c.Shutdown()
		defer release()
		const key = "beeplayer-file:episode-1"
		if err := c.OpenTrackedPlaylist([]TrackedPlaylistItem{{PlaylistKey: key, Title: "Episode 1", IsNetwork: true}, {PlaylistKey: "beeplayer-file:episode-2", Title: "Episode 2", IsNetwork: true}}, 0, TrackedMedia{URL: srv.URL + "/episode.wav", DirectStream: true}); err != nil {
			t.Fatal(err)
		}
		waitBehavior(t, c, func(s Snapshot) bool { return s.State == model.StatePlaying && s.Position > 0 })
		// When the user pauses playback and allows the network to deliver the rest.
		if err := c.Pause(); err != nil {
			t.Fatal(err)
		}
		waitBehavior(t, c, func(s Snapshot) bool { return s.State == model.StatePaused })
		before := c.Info.Snapshot()
		release()
		// Then at least 300 seconds of 2.30 MB/s material are ready with no movement of the playhead.
		defer func() {
			if t.Failed() {
				s := c.Info.Snapshot()
				budget, _ := c.MPV.GetInt("options/demuxer-max-bytes")
				t.Logf("network=%v live=%v paused=%.2fs cached=%.2fs cap=%d MiB cache=%+v", s.IsNetworkResource, s.Live, s.Position, s.CacheDuration, budget>>20, c.readNetworkCache())
			}
		}()
		waitBehavior(t, c, func(s Snapshot) bool { return s.CacheDuration >= 300 && s.CacheUsed > 640<<20 })
		after := c.Info.Snapshot()
		t.Logf("paused at %.2fs, buffered %.2fs (%.1f MiB)", after.Position, after.CacheDuration, after.CacheUsed/(1<<20))
		node, err := c.MPV.GetNode("demuxer-cache-state")
		if err != nil {
			t.Fatal(err)
		}
		disk := nodeInt64(node.(map[string]any)["file-cache-bytes"])
		t.Logf("disk cache %.1f MiB", float64(disk)/(1<<20))
		if disk < 500<<20 {
			t.Fatal("the paused episode did not use disk for read-ahead")
		}
		if inspector := c.ReadInspector(); inspector.CacheBytes <= 640<<20 || inspector.DemuxCacheDuration < 300 {
			t.Fatal("the inspector did not show the accumulated reserve")
		}
		if after.State != model.StatePaused || after.Position > before.Position+.1 || after.CacheDuration <= before.CacheDuration {
			t.Fatal("pause did not maintain a forward buffer")
		}
		if wait, err := c.MPV.GetDouble("options/cache-pause-wait"); err != nil || wait < 6 {
			t.Fatalf("stalls recover with only %.1fs buffered: %v", wait, err)
		}
		if err := c.Resume(); err != nil {
			t.Fatal(err)
		}
		waitBehavior(t, c, func(s Snapshot) bool { return s.State == model.StatePlaying && s.Position > after.Position+.2 })
		if err := c.Open(file); err != nil {
			t.Fatal(err)
		}
		waitBehavior(t, c, func(s Snapshot) bool { return s.State == model.StatePlaying && !s.IsNetworkResource })
		if disk, err := c.MPV.GetFlag("options/cache-on-disk"); err != nil || disk {
			t.Errorf("local file inherited disk policy: %v %v", disk, err)
		}
		if localBytes, err := c.MPV.GetInt("options/demuxer-max-bytes"); err != nil || localBytes != 150<<20 {
			t.Fatalf("local file inherited network cap: %d, %v", localBytes, err)
		}
	})
	t.Run("user keeps custom network preferences", func(t *testing.T) {
		// Given a constrained network profile.
		m := behaviorTestManager(t)
		setBehaviorPref(t, m, config.KeyDefaultCacheSize, 10240)
		setBehaviorPref(t, m, config.KeyCachePauseWait, 2.5)
		// When the player starts.
		c := m.NewPlayerCoreWithOptions(map[string]string{"vo": "null", "ao": "null"})
		defer c.Shutdown()
		if err := c.Start(); err != nil {
			t.Fatal(err)
		}
		// Then explicit limits win.
		maxBytes, _ := c.MPV.GetInt("options/demuxer-max-bytes")
		wait, _ := c.MPV.GetDouble("options/cache-pause-wait")
		if maxBytes != 10<<20 || wait != 2.5 {
			t.Fatalf("overridden preferences: %d, %.1f", maxBytes, wait)
		}
	})
}

type heldResponse struct {
	http.ResponseWriter
	step  int
	gates []chan struct{}
	r     *http.Request
	sent  int
}

func (w *heldResponse) Write(p []byte) (int, error) {
	if i := w.sent / w.step; i > 0 && i <= len(w.gates) {
		select {
		case <-w.gates[i-1]:
		case <-w.r.Context().Done():
			return 0, http.ErrAbortHandler
		}
	}
	n, err := w.ResponseWriter.Write(p)
	w.sent += n
	return n, err
}

// Surface: hold a real audio stream at two successive byte offsets so the
// player actually runs out of packets before allowing the origin to resume.
func TestAdaptiveNetworkRecovery(t *testing.T) {
	t.Run("user gets a longer recovery buffer on the second interruption", func(t *testing.T) {
		// Given a finite network file and a short initial recovery setting.
		m := behaviorTestManager(t)
		setBehaviorPref(t, m, config.KeyTempStorageFolder, t.TempDir())
		setBehaviorPref(t, m, config.KeyCachePauseWait, 2.0)
		file := behaviorTestClip(t, filepath.Join(t.TempDir(), "recovery.wav"), "-f", "lavfi", "-i", "anullsrc=r=96000:cl=5.1:d=45", "-c:a", "pcm_s16le")
		gates := []chan struct{}{make(chan struct{}), make(chan struct{})}
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.ServeFile(&heldResponse{ResponseWriter: w, gates: gates, step: 5 << 20, r: r}, r, file)
		}))
		defer srv.Close()
		c := m.NewPlayerCoreWithOptions(map[string]string{"vo": "null", "ao": "null"})
		defer c.Shutdown()
		if err := c.Open(srv.URL + "/recovery.wav"); err != nil {
			t.Fatal(err)
		}
		// When the server stalls twice with successful playback in between.
		for i, want := range []float64{2, 15} {
			waitBehavior(t, c, func(s Snapshot) bool { return s.PausedForCache && s.Position > float64(i*4+1) })
			wait, err := c.MPV.GetDouble("options/cache-pause-wait")
			before := c.Info.Snapshot()
			t.Logf("stall %d at %.2fs, wait %.1fs, playing=%v seeking=%v live=%v", i+1, before.Position, wait, before.State == model.StatePlaying, before.Seeking, before.Live)
			if err != nil || wait != want {
				t.Errorf("stall %d recovery: %v, want %v (%v)", i+1, wait, want, err)
			}
			close(gates[i])
			// Then the player resumes and the playhead advances.
			waitBehavior(t, c, func(s Snapshot) bool { return !s.PausedForCache && s.Position > before.Position+.3 })
		}
	})
}

func TestNetworkReserveTargets(t *testing.T) {
	t.Run("user pauses beyond the five minute playback target and rewinds without network access", func(t *testing.T) {
		// Given an eleven minute VOD served by a range-capable origin.
		m := behaviorTestManager(t)
		setBehaviorPref(t, m, config.KeyTempStorageFolder, t.TempDir())
		file := behaviorTestClip(t, filepath.Join(t.TempDir(), "reserve.mkv"), "-f", "lavfi", "-i", "testsrc2=s=64x36:r=25:d=670", "-f", "lavfi", "-i", "anullsrc=r=44100:cl=stereo:d=670", "-c:v", "mpeg4", "-g", "25", "-c:a", "pcm_s16le")
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.ServeFile(w, r, file) }))
		defer srv.Close()
		c := m.NewPlayerCoreWithOptions(map[string]string{"vo": "null", "ao": "null"})
		defer c.Shutdown()
		if err := c.Open(srv.URL + "/reserve.mkv"); err != nil {
			t.Fatal(err)
		}
		waitBehavior(t, c, func(s Snapshot) bool {
			return s.State == model.StatePlaying && s.Position > 0 && s.CacheDuration >= 300
		})
		// When pausing after the original reserve is already full.
		if err := c.Pause(); err != nil {
			t.Fatal(err)
		}
		waitBehavior(t, c, func(s Snapshot) bool { return s.State == model.StatePaused })
		pausedAt := c.Info.Snapshot().Position
		pausedNative, err := c.MPV.GetDouble("time-pos")
		if err != nil {
			t.Fatal(err)
		}
		defer func() {
			s := c.Info.Snapshot()
			t.Logf("position %.2f, buffer %.2f, target %d, consumption %d", s.Position, s.CacheDuration, s.Quality.TargetSeconds, s.Quality.Consumption)
		}()
		waitBehavior(t, c, func(s Snapshot) bool {
			return s.State == model.StatePaused && s.Quality.TargetSeconds == 600 && s.CacheDuration >= 595
		})
		after := c.Info.Snapshot()
		native, err := c.MPV.GetDouble("time-pos")
		if err != nil {
			t.Fatal(err)
		}
		t.Logf("paused time-pos %.3f -> %.3f", pausedNative, native)
		if math.Abs(after.Position-pausedAt) > .1 || math.Abs(native-pausedNative) > .001 {
			t.Fatalf("pause moved from %.3f to %.3f", pausedAt, after.Position)
		}
		t.Logf("pause buffer %.2fs at %.3fs (was %.3fs)", after.CacheDuration, after.Position, pausedAt)
		// Then it can resume on the smaller target and seek back inside the reserve after the origin closes.
		srv.CloseClientConnections()
		srv.Close()
		if err := c.Resume(); err != nil {
			t.Fatal(err)
		}
		waitBehavior(t, c, func(s Snapshot) bool { return s.Quality.TargetSeconds == 330 && s.Position > 1 })
		if err := c.SeekTo(110); err != nil {
			t.Fatal(err)
		}
		waitBehavior(t, c, func(s Snapshot) bool { return !s.Seeking && s.Position > 110 })
		if err := c.SeekTo(15); err != nil {
			t.Fatal(err)
		}
		waitBehavior(t, c, func(s Snapshot) bool { return !s.Seeking && s.Position > 15 && s.Position < 20 && !s.PausedForCache })
	})
	t.Run("user pauses audio with an idle cache without resetting the output clock", func(t *testing.T) {
		// Given a full forward reserve and an audio device with its own latency.
		m := behaviorTestManager(t)
		setBehaviorPref(t, m, config.KeyTempStorageFolder, t.TempDir())
		file := behaviorTestClip(t, filepath.Join(t.TempDir(), "audio.wav"), "-f", "lavfi", "-i", "anullsrc=r=44100:cl=stereo:d=670", "-c:a", "pcm_s16le")
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.ServeFile(w, r, file) }))
		defer srv.Close()
		c := m.NewPlayerCoreWithOptions(map[string]string{"vo": "null", "ao": "null"})
		defer c.Shutdown()
		if err := c.Open(srv.URL + "/audio.wav"); err != nil {
			t.Fatal(err)
		}
		waitBehavior(t, c, func(s Snapshot) bool {
			return s.State == model.StatePlaying && s.Position > 0 && s.CacheDuration >= 329
		})
		// When pausing changes the read-ahead target.
		if err := c.Pause(); err != nil {
			t.Fatal(err)
		}
		waitBehavior(t, c, func(s Snapshot) bool { return s.State == model.StatePaused })
		before, err := c.MPV.GetDouble("time-pos")
		if err != nil {
			t.Fatal(err)
		}
		waitBehavior(t, c, func(s Snapshot) bool { return s.Quality.TargetSeconds == 600 })
		// Then the decoder clock and the existing buffered audio stay available.
		after, err := c.MPV.GetDouble("time-pos")
		if err != nil || math.Abs(after-before) > .001 || c.Info.Snapshot().CacheDuration < 300 {
			t.Fatalf("audio moved from %.3fs to %.3fs: %v", before, after, err)
		}
	})
	t.Run("user recovers from a stalled live stream with a short reserve", func(t *testing.T) {
		// Given a channel with no explicit recovery override.
		m := behaviorTestManager(t)
		file := behaviorTestClip(t, filepath.Join(t.TempDir(), "channel.wav"), "-f", "lavfi", "-i", "anullsrc=r=96000:cl=5.1:d=18", "-c:a", "pcm_s16le")
		gate := make(chan struct{})
		release := sync.OnceFunc(func() { close(gate) })
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.ServeFile(&heldResponse{ResponseWriter: w, gates: []chan struct{}{gate}, step: 5 << 20, r: r}, r, file)
		}))
		defer srv.Close()
		c := m.NewPlayerCoreWithOptions(map[string]string{"vo": "null", "ao": "null"})
		defer c.Shutdown()
		defer release()
		// When the current channel stalls after playback has started.
		if err := c.OpenTrackedMedia(TrackedMedia{URL: srv.URL + "/channel.wav", Live: true, DirectStream: true}); err != nil {
			t.Fatal(err)
		}
		waitBehavior(t, c, func(s Snapshot) bool { return s.Live && s.PausedForCache && s.Position > 1 })
		// Then it waits for only two seconds of live content and continues without disk caching.
		s := c.Info.Snapshot()
		if s.Quality.Recovery != 2 || s.Quality.Stalls != 1 || s.Quality.DiskBytes != 0 {
			t.Fatalf("live quality %+v", s.Quality)
		}
		release()
		waitBehavior(t, c, func(next Snapshot) bool { return !next.PausedForCache && next.Position > s.Position+.2 })
	})
}
