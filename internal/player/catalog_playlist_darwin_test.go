//go:build darwin

package player

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/nexmoe/BeePlayer/internal/config"
)

// Exercise the actual on_load hook, including the native HLS fallback when
// prefetch is disabled. Each episode needs distinct, per-file request headers.
func TestCatalogPlaylistHLS(t *testing.T) {
	dir := t.TempDir()
	behaviorTestClip(t, filepath.Join(dir, "index.m3u8"),
		"-f", "lavfi", "-i", "testsrc2=size=128x72:rate=10:duration=10",
		"-c:v", "libx264", "-preset", "ultrafast", "-g", "20", "-hls_time", "2", "-hls_playlist_type", "vod")
	for _, tc := range []struct {
		name    string
		count   int
		preload bool
	}{
		{"gateway", 5, true}, {"native", 5, false}, {"single", 1, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := behaviorTestManager(t)
			setBehaviorPref(t, m, config.KeyPauseWhenOpen, true)
			setBehaviorPref(t, m, config.KeyAutoSearchOnlineSub, false)
			setBehaviorPref(t, m, config.KeyEnableCache, tc.preload)
			setBehaviorPref(t, m, config.KeyHLSPreload, tc.preload)
			var denied atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				ep, name, ok := strings.Cut(strings.TrimPrefix(r.URL.Path, "/"), "/")
				if !ok || r.Header.Get("Referer") != "https://example.org/"+ep || r.UserAgent() != "Player/"+ep || r.Header.Get("X-Episode") != ep+",v1" {
					denied.Add(1)
					http.Error(w, "missing headers", http.StatusForbidden)
					return
				}
				if name == "index.m3u8" {
					w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
				}
				http.ServeFile(w, r, filepath.Join(dir, name))
			}))
			t.Cleanup(srv.Close)
			items := make([]TrackedPlaylistItem, tc.count)
			for i := range items {
				ep := fmt.Sprintf("ep-%d", i+1)
				items[i] = TrackedPlaylistItem{
					PlaylistKey: "beeplayer-vfs:?catalog=catalog%3Ashow&path=show%2F" + ep + "&source=online",
					Title:       fmt.Sprintf("S01E%02d · 第%d集", i+1, i+1),
					Subtitle:    "Test series", ArtworkKey: "poster-" + ep,
					SeriesID: "series", EpisodeID: ep, IsNetwork: true,
					Duration: 10, Progress: float64(i),
					Resolve: func(context.Context) (TrackedMedia, error) {
						return TrackedMedia{
							URL: srv.URL + "/" + ep + "/index.m3u8", DirectStream: true, HLS: true, Resume: float64(i),
							HTTPHeaders: http.Header{"Referer": {"https://example.org/" + ep}, "User-Agent": {"Player/" + ep}, "X-Episode": {ep + ",v1"}},
						}, nil
					},
				}
			}
			c := startOffscreenSubtitleCore(t, m)
			start := tc.count / 2
			initial, err := items[start].Resolve(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			if err := c.OpenTrackedPlaylist(items, start, initial); err != nil {
				t.Fatal(err)
			}
			var gen uint64
			for j := 0; j < tc.count; j++ {
				idx := (j + start) % tc.count
				if j > 0 {
					if err := c.PlayPlaylistIndex(idx); err != nil {
						t.Fatal(err)
					}
				}
				waitBehavior(t, c, func(s Snapshot) bool {
					return denied.Load() != 0 || s.PlaybackGeneration > gen &&
						s.CurrentPlaylistIndex == idx && len(s.Playlist) == len(items) &&
						s.Playlist[idx].IsPlaying && (idx == 0 || s.Position >= float64(idx)-.3)
				})
				if denied.Load() != 0 {
					t.Fatalf("episode %d requested without its headers", idx+1)
				}
				s := c.Info.Snapshot()
				gen = s.PlaybackGeneration
				c.hls.mu.Lock()
				usingProxy := c.hls.session != nil && c.hls.source == s.CurrentURL
				c.hls.mu.Unlock()
				if usingProxy != tc.preload || s.Title != items[idx].Title || s.CurrentURL != srv.URL+"/"+items[idx].EpisodeID+"/index.m3u8" {
					t.Fatalf("wrong current item: proxy=%t title=%q url=%q", usingProxy, s.Title, s.CurrentURL)
				}
				for i, row := range s.Playlist {
					if row.Filename != items[i].PlaylistKey || row.Title != items[i].Title || row.ArtworkKey != items[i].ArtworkKey || row.Subtitle != items[i].Subtitle || !row.IsNetwork {
						t.Fatalf("episode %d metadata: %+v", i+1, row)
					}
				}
			}
		})
	}
}
