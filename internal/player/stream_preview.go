package player

import (
	"context"
	"math"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/nexmoe/BeePlayer/internal/ffmpeg"
	"github.com/nexmoe/BeePlayer/internal/hls"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/platform"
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

func mobileHTTPPreview(raw string) bool {
	if !platform.IsMobile() {
		return false
	}
	u, err := url.Parse(raw)
	return err == nil && u.Hostname() != "" && (u.Scheme == "http" || u.Scheme == "https")
}

// RequestTimelineThumbnail debounces a seekable preview in the current
// playback scope. The caller cancels view requests when the hover target moves.
// done runs on the worker with nil if extraction failed.
func (c *Core) RequestTimelineThumbnail(view context.Context, generation uint64, sec float64, done func(*model.Thumbnail)) bool {
	snap := c.Info.published()
	if c.manager == nil || c.manager.Deps.FFmpeg == nil || snap.PlaybackGeneration != generation ||
		snap.Live || !snap.CanSeek() || snap.IsAudioOnly == model.MediaIsAudio ||
		(snap.State != model.StatePlaying && snap.State != model.StatePaused) ||
		sec < 0 || math.IsNaN(sec) || math.IsInf(sec, 0) || done == nil || view.Err() != nil {
		return false
	}
	raw := snap.CurrentURL
	indexed := snap.ThumbnailCount > 0
	var local string
	if (indexed || platform.IsMobile()) && !snap.IsNetworkResource {
		local = localPath(raw)
	}
	media := c.previewTrackedMedia(raw)
	c.hls.mu.Lock()
	session := c.hls.session
	if c.hls.source != raw {
		session = nil
	}
	c.hls.mu.Unlock()
	hlsStream := session != nil || isHLSStream(raw, snap.FileFormat, media)
	if !indexed && local == "" && (!snap.IsNetworkResource || !hlsStream && !mobileHTTPPreview(raw)) {
		return false
	}
	c.workers.mu.Lock()
	defer c.workers.mu.Unlock()
	parent, slot := c.workers.ctx, c.workers.previewSlot
	if c.workers.closed || parent == nil || parent.Err() != nil || c.Info.published().PlaybackGeneration != generation {
		return false
	}
	if !indexed {
		sec = min(sec, max(0, snap.Duration-0.2))
	}
	c.workers.wg.Go(func() {
		ctx, cancel := context.WithCancel(parent)
		defer cancel()
		stop := context.AfterFunc(view, cancel)
		defer stop()
		// In-memory previews need no network debounce. Use the same
		// cancellable slot so a flick never starts parallel JPEG decoders.
		if !indexed {
			timer := time.NewTimer(160 * time.Millisecond)
			defer timer.Stop()
			select {
			case <-ctx.Done():
				return
			case <-timer.C:
			}
		}
		select {
		case <-ctx.Done():
			return
		case slot <- struct{}{}:
			defer func() { <-slot }()
		}
		extractCtx, finish := context.WithTimeout(ctx, 5*time.Second)
		defer finish()
		var thumb *model.Thumbnail
		if indexed {
			thumb = c.Info.thumbnailViewAt(extractCtx, sec)
			if thumb == nil && local != "" && extractCtx.Err() == nil {
				// Recover a damaged cached frame directly from the source.
				thumb = c.localTimelineThumbnail(extractCtx, local, sec)
			}
		} else {
			// Give playback priority while it replenishes its forward cache. A
			// stationary pointer can still get a preview once playback recovers.
			recheck := time.NewTicker(150 * time.Millisecond)
			defer recheck.Stop()
			for extractCtx.Err() == nil {
				current := c.Info.published()
				if current.PlaybackGeneration != generation || current.CurrentURL != raw || current.Live {
					break
				}
				if !current.PausedForCache {
					switch {
					case local != "":
						thumb = c.localTimelineThumbnail(extractCtx, local, sec)
					case hlsStream:
						thumb = c.extractStreamThumbnail(extractCtx, raw, media, session, sec)
					default:
						if frame, err := c.manager.Deps.FFmpeg.ExtractStreamThumbnail(extractCtx, raw, ffmpeg.TimelineThumbnailPixelWidth, sec); err == nil {
							thumb = &frame
						}
					}
					break
				}
				select {
				case <-extractCtx.Done():
				case <-recheck.C:
				}
			}
		}
		current := c.Info.published()
		if ctx.Err() == nil && view.Err() == nil && current.PlaybackGeneration == generation && current.CurrentURL == raw {
			done(thumb)
		}
	})
	return true
}

func (c *Core) localTimelineThumbnail(ctx context.Context, path string, sec float64) *model.Thumbnail {
	deps := c.manager.Deps
	const width = ffmpeg.TimelineThumbnailPixelWidth
	key, err := ffmpeg.NewCacheKey(path, width)
	if err != nil {
		return nil
	}
	cache := deps.ThumbnailCache
	if cache != nil {
		// Reuse a timeline generated before the phone switched to on-demand
		// previews. LookupFrame treats zero as a request for the default poster.
		if thumb, hit, _ := cache.LookupFrame(ctx, key, max(sec, math.SmallestNonzeroFloat64)); hit {
			return &thumb
		}
		key.FileHash += ":seek:" + strconv.FormatFloat(math.Floor(sec/2), 'f', 0, 64)
		if thumb, hit, _ := cache.LookupFrame(ctx, key, 0); hit {
			return &thumb
		}
	}
	thumb, batch, err := deps.FFmpeg.ExtractPoster(ctx, path, width, sec)
	if err != nil {
		return nil
	}
	if cache != nil && ctx.Err() == nil {
		_ = cache.StoreBatch(key, batch)
	}
	return &thumb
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
