package player

import (
	"context"
	"math"
	"net/url"
	"strings"
	"time"

	"github.com/nexmoe/BeePlayer/internal/ffmpeg"
	"github.com/nexmoe/BeePlayer/internal/hls"
	"github.com/nexmoe/BeePlayer/internal/model"
)

func (c *Core) previewTrackedMedia(raw string) *TrackedMedia {
	c.history.mu.Lock()
	defer c.history.mu.Unlock()
	if media := c.history.tracked; media != nil && media.URL == raw {
		return media
	}
	return nil
}

func isHLSStream(raw, format string, media *TrackedMedia) bool {
	if media != nil && media.HLS || strings.Contains(strings.ToLower(format), "hls") {
		return true
	}
	u, err := url.Parse(raw)
	return err == nil && strings.HasSuffix(strings.ToLower(u.Path), ".m3u8")
}

// RequestTimelineThumbnail debounces a seekable HLS preview in the current
// playback scope. The caller cancels view requests when the hover target moves.
// done runs on the worker with nil if extraction failed.
func (c *Core) RequestTimelineThumbnail(view context.Context, generation uint64, sec float64, done func(*model.Thumbnail)) bool {
	snap := c.Info.published()
	if c.manager == nil || c.manager.Deps.FFmpeg == nil || snap.PlaybackGeneration != generation ||
		!snap.IsNetworkResource || snap.Live || !snap.CanSeek() || snap.IsAudioOnly == model.MediaIsAudio ||
		(snap.State != model.StatePlaying && snap.State != model.StatePaused) ||
		sec < 0 || math.IsNaN(sec) || math.IsInf(sec, 0) || done == nil || view.Err() != nil {
		return false
	}
	raw := snap.CurrentURL
	media := c.previewTrackedMedia(raw)
	c.hls.mu.Lock()
	session := c.hls.session
	if c.hls.source != raw {
		session = nil
	}
	c.hls.mu.Unlock()
	if session == nil && !isHLSStream(raw, snap.FileFormat, media) {
		return false
	}
	c.workers.mu.Lock()
	defer c.workers.mu.Unlock()
	parent, slot := c.workers.ctx, c.workers.previewSlot
	if c.workers.closed || parent == nil || parent.Err() != nil || c.Info.published().PlaybackGeneration != generation {
		return false
	}
	sec = min(sec, max(0, snap.Duration-0.2))
	c.workers.wg.Go(func() {
		ctx, cancel := context.WithCancel(parent)
		defer cancel()
		stop := context.AfterFunc(view, cancel)
		defer stop()
		timer := time.NewTimer(160 * time.Millisecond)
		defer timer.Stop()
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
		}
		select {
		case <-ctx.Done():
			return
		case slot <- struct{}{}:
			defer func() { <-slot }()
		}
		extractCtx, finish := context.WithTimeout(ctx, 5*time.Second)
		defer finish()
		// Give playback priority while it replenishes its forward cache. A
		// stationary pointer can still get a preview once playback recovers.
		recheck := time.NewTicker(150 * time.Millisecond)
		defer recheck.Stop()
		var thumb *model.Thumbnail
		for extractCtx.Err() == nil {
			current := c.Info.published()
			if current.PlaybackGeneration != generation || current.CurrentURL != raw || current.Live {
				break
			}
			if !current.PausedForCache {
				thumb = c.extractStreamThumbnail(extractCtx, raw, media, session, sec)
				break
			}
			select {
			case <-extractCtx.Done():
			case <-recheck.C:
			}
		}
		current := c.Info.published()
		if ctx.Err() == nil && view.Err() == nil && current.PlaybackGeneration == generation && current.CurrentURL == raw {
			done(thumb)
		}
	})
	return true
}

func (c *Core) extractStreamThumbnail(ctx context.Context, raw string, media *TrackedMedia, session *hls.Session, sec float64) *model.Thumbnail {
	if session == nil {
		opts, ok := c.hlsOptionsFor(media, true)
		if !ok {
			return nil
		}
		var err error
		session, err = hls.Open(ctx, raw, opts)
		if err != nil {
			return nil
		}
		defer session.Close()
	}
	ff := c.manager.Deps.FFmpeg
	if location, offset := session.PreviewSegmentAt(sec); location != "" {
		if thumb, err := ff.ExtractStreamThumbnail(ctx, location, ffmpeg.TimelineThumbnailPixelWidth, offset); err == nil {
			thumb.RealTime += sec - offset
			return &thumb
		}
	}
	thumb, err := ff.ExtractStreamThumbnail(ctx, session.PreviewURL(), ffmpeg.TimelineThumbnailPixelWidth, sec)
	if err != nil {
		return nil
	}
	return &thumb
}
