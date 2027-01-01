package player

import (
	"fmt"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nexmoe/BeePlayer/internal/ffmpeg"
	"github.com/nexmoe/BeePlayer/internal/logger"
)

func TestPlaybackSessionLog(t *testing.T) {
	t.Run("user can diagnose opening and closing a movie without disclosing its name", func(t *testing.T) {
		// Given the session logger and an actual local movie.
		m := behaviorTestManager(t)
		path := behaviorTestClip(t, filepath.Join(t.TempDir(), "private-movie.mp4"), "-f", "lavfi", "-i", "testsrc2=size=160x90:rate=10:duration=12", "-c:v", "mpeg4")
		bin, err := exec.LookPath("ffmpeg")
		if err != nil {
			t.Fatal(err)
		}
		m.Deps.FFmpeg = &ffmpeg.Controller{FFmpeg: bin}
		c := m.NewPlayerCoreWithOptions(map[string]string{"ao": "null", "vo": "null"})
		log := logger.Default()
		log.SetSessionEvents(true)
		defer log.SetSessionEvents(false)
		events := make(chan string, 10)
		defer log.Subscribe(func(e logger.Entry) {
			if strings.HasPrefix(e.Message, "event=playback.") {
				select {
				case events <- e.Message:
				default:
				}
			}
		})()
		// When the user starts playback and closes the player after indexing.
		if c.OpenURLs([]string{path}) != 1 {
			t.Fatal("could not open movie")
		}
		waitBehavior(t, c, func(s Snapshot) bool { return s.ThumbnailsProgress == 1 && s.ThumbnailCount > 0 })
		gen := c.Info.Published().PlaybackGeneration
		c.Shutdown()
		// Then each milestone appears once with the same playback generation.
		want := map[string]string{"playback.ready": "startup_ms=", "playback.timeline": "encoded_bytes=", "playback.summary": "dropped_frames="}
		for len(want) > 0 {
			select {
			case msg := <-events:
				if strings.Contains(msg, "private-movie") || strings.Contains(msg, filepath.Dir(path)) {
					t.Fatal("playback log exposed the source")
				}
				name := strings.TrimPrefix(strings.Fields(msg)[0], "event=")
				field, ok := want[name]
				if !ok {
					continue
				}
				if !strings.Contains(msg, fmt.Sprintf("player=%d generation=%d ", c.ID, gen)) || !strings.Contains(msg, field) {
					t.Fatal(msg)
				}
				t.Log(msg)
				delete(want, name)
			case <-time.After(time.Second):
				t.Fatalf("missing session metrics: %v", want)
			}
		}
	})
}
