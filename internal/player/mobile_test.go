package player

import (
	"testing"
	"time"

	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/model"
)

func TestMobilePlaybackOptions(t *testing.T) {
	t.Run("user cannot re-enable yt-dlp through imported desktop settings on mobile", func(t *testing.T) {
		// Given explicit options, when the final player options are applied,
		// then mobile disables the resolver even with an override and desktop preserves it.
		for _, mobile := range []bool{true, false} {
			opts := map[string]string{"ytdl": "yes", "hwdec": "auto"}
			optional := map[string]string{"ytdl": "yes"}
			applyMobileOptions(opts, optional, mobile)
			if opts["hwdec"] != "auto" || mobile && (opts["ytdl"] != "" || optional["ytdl"] != "no") || !mobile && opts["ytdl"] != "yes" {
				t.Errorf("mobile=%v options=%v optional=%v", mobile, opts, optional)
			}
		}
	})
}

func TestBackgroundCheckpoint(t *testing.T) {
	t.Run("user backgrounds playback between progress writes", func(t *testing.T) {
		// Given a loaded video with a checkpoint that has not yet been flushed.
		c := new(Core)
		c.history.entry = model.HistoryEntry{URL: "/library/movie.mp4", Date: time.Now(), Progress: 45 * time.Second, Duration: 90 * time.Second}
		// When the application backgrounds, then the exact position is available
		// without calling the player, and no checkpoint is exported for a live stream.
		if entry := c.BackgroundCheckpoint(); entry != c.history.entry {
			t.Fatalf("unexpected checkpoint %+v", entry)
		}
		c.history.live = true
		if entry := c.BackgroundCheckpoint(); entry.URL != "" {
			t.Fatal("live checkpoint retained")
		}
	})
}

func TestMobileDemuxerMemoryBudget(t *testing.T) {
	for _, tc := range []struct {
		name   string
		kib    int
		mobile bool
		want   string
	}{
		{"mobile default", config.DefaultNetworkCacheKiB, true, "98304KiB"},
		{"mobile smaller preference", 16 * 1024, true, "16384KiB"},
		{"mobile native default", 0, true, "98304KiB"},
		{"desktop default", config.DefaultNetworkCacheKiB, false, "2097152KiB"},
		{"desktop native default", 0, false, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			opts := map[string]string{}
			if forward := demuxerForwardPreference(tc.kib, tc.mobile); forward != "" {
				opts["demuxer-max-bytes"] = forward
			}
			applyMobileOptions(opts, map[string]string{}, tc.mobile)
			if got := opts["demuxer-max-bytes"]; got != tc.want {
				t.Errorf("forward queue = %q, want %q", got, tc.want)
			}
			if tc.mobile && opts["demuxer-max-back-bytes"] != "24MiB" {
				t.Errorf("rewind queue = %q, want 24MiB", opts["demuxer-max-back-bytes"])
			}
		})
	}
}
