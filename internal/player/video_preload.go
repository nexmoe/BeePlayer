package player

import (
	"context"
	"os"
	"time"

	"github.com/nexmoe/BeePlayer/internal/logger"
	"github.com/nexmoe/BeePlayer/internal/mobilebridge"
	"github.com/nexmoe/BeePlayer/internal/platform"
	"github.com/nexmoe/BeePlayer/internal/playback"
)

// Only an explicitly enabled Android TV build with pending-vid can hold
// on_preloaded. This is a hint to an existing Surface. A successful API
// call alone cannot establish a mode switch or an accepted HDMI signal.
func (c *Core) preloadFrameRate(parent context.Context, s playback.Signal, caps playback.Capabilities) {
	if os.Getenv("BEEPLAYER_EXPERIMENTAL_PRELOAD_RATE") != "1" || !platform.IsTVOrBigScreen() || !mobilebridge.Available() ||
		c.manager == nil || c.manager.Active() != c || caps.DisplayID == "" || caps.RefreshHz <= 0 || s.DVProfile == 5 {
		return
	}
	fps := playback.Rate(s.FPS)
	if fps == 0 || playback.RateMatches(caps.RefreshHz, fps) {
		return
	}
	pending, err := c.MPV.GetInt("pending-vid")
	if err != nil || int(pending) != s.TrackID {
		return
	}
	duration, _ := c.MPV.GetDouble("duration")
	seekable, _ := c.MPV.GetFlag("seekable")
	if !(duration > 0) || !seekable {
		return
	}
	ctx, cancel := context.WithTimeout(parent, 750*time.Millisecond)
	defer cancel()
	if err := mobilebridge.SetFrameRate(ctx, fps); err != nil {
		return
	}
	tick := time.NewTicker(80 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			if c.manager.Active() != c {
				return
			}
			if abort, err := c.MPV.GetFlag("playback-abort"); err != nil || abort {
				return
			}
			if id, err := c.MPV.GetInt("pending-vid"); err != nil || id != pending {
				return
			}
			observed := platform.ProbeVideo(ctx, playback.Signal{})
			if observed.DisplayID != caps.DisplayID {
				return
			}
			if playback.RateMatches(observed.RefreshHz, fps) {
				logger.Logf(logger.General, logger.LevelDebug, "video player=%d preload track=%d requested=%.3f refresh=%.3f", c.ID, s.TrackID, fps, observed.RefreshHz)
				return
			}
		}
	}
}
