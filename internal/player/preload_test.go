package player

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/model"
)

// Surface: real libmpv, a tracked two-episode playlist, HTTP catalog, WAV and HLS.
func TestNextEpisodePlayback(t *testing.T) {
	for _, tc := range []struct {
		name     string
		seekAway bool
	}{
		{"user starts the next episode while the catalog and first HLS segment are unavailable", false},
		{"user skips back in the current episode and the speculative request is canceled", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Given a long episode, an online catalog and a just-in-time address for the next one.
			m := behaviorTestManager(t)
			setBehaviorPref(t, m, config.KeyTempStorageFolder, t.TempDir())
			file := behaviorTestClip(t, filepath.Join(t.TempDir(), "sample.wav"), "-f", "lavfi", "-i", "sine=d=42")
			dir := t.TempDir()
			if !tc.seekAway {
				behaviorTestClip(t, filepath.Join(dir, "second.m3u8"), "-f", "lavfi", "-i", "sine=d=6", "-c:a", "aac", "-hls_time", "10", "-hls_playlist_type", "vod")
			}
			live := http.FileServer(http.Dir(dir))
			started, aborted := make(chan struct{}, 1), make(chan struct{}, 1)
			var offline atomic.Bool
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if strings.HasPrefix(r.URL.Path, "/second") {
					if offline.Load() && strings.HasSuffix(r.URL.Path, ".ts") {
						http.Error(w, "segment unavailable", 503)
						return
					}
					live.ServeHTTP(w, r)
					return
				}
				if r.URL.Path != "/catalog" {
					http.ServeFile(w, r, file)
					return
				}
				if offline.Load() {
					http.Error(w, "offline", 503)
					return
				}
				if tc.seekAway {
					select {
					case started <- struct{}{}:
					default:
					}
					<-r.Context().Done()
					select {
					case aborted <- struct{}{}:
					default:
					}
					return
				}
				fmt.Fprint(w, "http://"+r.Host+"/second.m3u8")
			}))
			defer srv.Close()
			defer srv.CloseClientConnections()
			c := m.NewPlayerCoreWithOptions(map[string]string{"vo": "null", "ao": "null"})
			defer c.Shutdown()
			items := []TrackedPlaylistItem{
				{PlaylistKey: "beeplayer-file:first", Title: "Episode 1", EpisodeID: "first", SeriesID: "series", IsNetwork: true},
				{PlaylistKey: "beeplayer-file:second", Title: "Episode 2", EpisodeID: "second", SeriesID: "series", IsNetwork: true, Resolve: func(ctx context.Context) (TrackedMedia, error) {
					req, _ := http.NewRequestWithContext(ctx, "GET", srv.URL+"/catalog", nil)
					resp, err := http.DefaultClient.Do(req)
					if err != nil {
						return TrackedMedia{}, err
					}
					defer resp.Body.Close()
					if resp.StatusCode != 200 {
						return TrackedMedia{}, fmt.Errorf("catalog %d", resp.StatusCode)
					}
					raw, err := io.ReadAll(resp.Body)
					return TrackedMedia{URL: string(raw), DirectStream: true}, err
				}},
			}
			if err := c.OpenTrackedPlaylist(items, 0, TrackedMedia{URL: srv.URL + "/first.wav", DirectStream: true}); err != nil {
				t.Fatal(err)
			}
			waitBehavior(t, c, func(s Snapshot) bool { return s.State == model.StatePlaying && s.Position > 0 && s.CacheDuration > 15 })
			if c.episodePreloadState() != "idle" {
				t.Fatal("resolved too early")
			}
			// When watching the final seconds with enough video already buffered.
			if err := c.SeekAbsolute(32, true); err != nil {
				t.Fatal(err)
			}
			if tc.seekAway {
				select {
				case <-started:
				case <-time.After(6 * time.Second):
					t.Fatal("no background request")
				}
				if err := c.SeekAbsolute(2, true); err != nil {
					t.Fatal(err)
				}
				// Then the catalog request must not compete with the new playhead.
				select {
				case <-aborted:
				case <-time.After(4 * time.Second):
					t.Fatal("request remained in flight")
				}
				if s := c.Info.Snapshot(); s.CurrentURL != srv.URL+"/first.wav" {
					t.Fatal("seek changed episode")
				}
				return
			}
			waitBehavior(t, c, func(s Snapshot) bool {
				return c.episodePreloadState() == "ready" && s.CurrentURL == srv.URL+"/first.wav"
			})
			if StreamDiskCache(m.Deps.Config).Bytes() == 0 {
				t.Fatal("opening HLS segment was not prepared")
			}
			offline.Store(true)
			// Then the next episode starts from its cached bytes without the catalog or segment origin.
			if err := c.PlaylistNext(); err != nil {
				t.Fatal(err)
			}
			waitBehavior(t, c, func(s Snapshot) bool {
				return s.State == model.StatePlaying && s.CurrentURL == srv.URL+"/second.m3u8" && s.Position > 0 && s.Position < 5
			})
		})
	}
}
