package app

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/library"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/player"
	"github.com/nexmoe/BeePlayer/internal/vfs"
)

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
