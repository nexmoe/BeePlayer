package app

import (
	"os"
	"strings"
	"testing"
	"time"

	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/ui/welcome"
)

// Surface: native OpenStream catalog, a remote episode and real libmpv.
func TestOpenStreamPauseBuffer(t *testing.T) {
	if os.Getenv("BEEPLAYER_TEST_CATALOG") != "1" || os.Getenv("BEEPLAYER_TEST_REMOTE_PLAYBACK") != "1" {
		t.Skip("requires remote episode playback")
	}
	t.Run("user pauses a streamed episode to build a reserve and then resumes", func(t *testing.T) {
		// Given an episode opened from the indexed subscription, including lazy URL resolution.
		a := openStreamApp(t)
		p := openStreamSource(t, a, "aggregate", "")
		waitSavedCatalog(t, a, p.ID())
		lib := welcomeLibrary{welcomeBridge{app: a}}
		var id string
		for _, card := range lib.ListMedia(welcome.MediaSeries, false) {
			if card.Title == "名侦探柯南" {
				id = card.ID
				break
			}
		}
		if id == "" {
			t.Skip("the episode is no longer listed in the remote feed")
		}
		episodes, err := a.LibraryDB.ListEpisodes(t.Context(), id)
		checkPluginE2E(t, err)
		if len(episodes) == 0 {
			t.Fatal("missing episodes")
		}
		checkPluginE2E(t, a.PlayMediaItem(t.Context(), id, episodes[0].ID))
		waitOpenStream(t, a, "episode 1", 45*time.Second)
		c := a.Players.Active()
		// When the user pauses, the network continues downloading while the position stays fixed.
		limit, err := c.MPV.GetInt("options/demuxer-max-bytes")
		checkPluginE2E(t, err)
		wait, err := c.MPV.GetDouble("options/cache-pause-wait")
		checkPluginE2E(t, err)
		prebuffer, err := c.MPV.GetFlag("options/cache-pause-initial")
		checkPluginE2E(t, err)
		ahead, err := c.MPV.GetDouble("options/cache-secs")
		checkPluginE2E(t, err)
		t.Logf("network prebuffer=%v, cap=%d MiB, recovery=%.1fs, read-ahead=%.1fs", prebuffer, limit>>20, wait, ahead)
		if !prebuffer || limit != 2<<30 || wait != 8 || ahead < 300 {
			t.Fatal("episode did not get the network profile")
		}
		checkPluginE2E(t, c.Pause())
		waitForPlugin(t, "paused episode", func() bool { return c.Info.Snapshot().State == model.StatePaused })
		stream, _ := c.MPV.GetString("stream-open-filename")
		t.Logf("parallel HLS session=%v", strings.HasPrefix(stream, "http://127.0.0.1:"))
		before := c.Info.Snapshot()
		started := time.Now()
		t.Logf("pause at %.2fs with %.2fs cached", before.Position, before.CacheDuration)
		mark := 60.0
		heartbeat := time.Now()
		if !awaitPluginCondition(8*time.Minute, func() bool {
			s := c.Info.Snapshot()
			if time.Since(heartbeat) > 10*time.Second {
				heartbeat = time.Now()
				t.Logf("progress %.1fs, state %s, %.1fs cached, quality %+v", s.Position, s.State, s.CacheDuration, s.Quality)
			}
			if s.CacheDuration >= mark {
				t.Logf("paused at %.2fs, buffered %.2fs (%.1f MiB)", s.Position, s.CacheDuration, s.CacheUsed/(1<<20))
				mark += 60
			}
			return s.CacheDuration >= 300 && s.CacheUsed > before.CacheUsed && s.State == model.StatePaused
		}) {
			s := c.Info.Snapshot()
			t.Fatalf("paused buffer reached %.2fs, %.1f MiB at %.2fs", s.CacheDuration, s.CacheUsed/(1<<20), s.Position)
		}
		after := c.Info.Snapshot()
		elapsed := time.Since(started)
		t.Logf("stream quality %+v", after.Quality)
		if after.Quality.Target > 0 && after.Quality.Consumption < 1024 {
			t.Error("missing media consumption estimate")
		}
		if after.Quality.TargetSeconds != 600 {
			t.Errorf("pause reserve target %d", after.Quality.TargetSeconds)
		}
		node, err := c.MPV.GetNode("demuxer-cache-state")
		checkPluginE2E(t, err)
		state, _ := node.(map[string]any)
		disk, _ := state["file-cache-bytes"].(int64)
		t.Logf("temporary disk data %.1f MiB", float64(disk)/(1<<20))
		if disk <= 0 {
			t.Fatal("no packets cached to disk")
		}
		t.Logf("while paused at %.2fs: %.2fs cached, %.1f MiB after %.1fs", after.Position, after.CacheDuration, after.CacheUsed/(1<<20), elapsed.Seconds())
		if after.Position > before.Position+.2 {
			t.Fatal("playhead moved while paused")
		}
		// Then playback can advance through the accumulated reserve without a stall.
		checkPluginE2E(t, c.Resume())
		waitForPlugin(t, "playback from the reserve", func() bool {
			s := c.Info.Snapshot()
			return !s.Buffering && s.State == model.StatePlaying && s.Position >= after.Position+5 && s.Quality.TargetSeconds == 330
		})
	})
}
