package player

import (
	"context"
	"math"
	"net/url"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/hls"
	"github.com/nexmoe/BeePlayer/internal/model"
)

// StreamDiskCache is also available to storage controls when playback caching
// is disabled, so previously saved segments can still be inspected or cleared.
func StreamDiskCache(cfg *config.Store) *hls.DiskCache {
	if cfg == nil {
		return nil
	}
	dir := config.ConfiguredStorageFolder(cfg, config.StorageTemp)
	if dir == "" {
		return nil
	}
	budget := int64(cfg.Int(config.KeyStreamDiskBudgetMB)) << 20
	return hls.SharedDiskCache(filepath.Join(dir, "hls-segments"), budget, bufferSpaceAvailable)
}

func streamCacheForPlayback(cfg *config.Store) *hls.DiskCache {
	if cfg == nil || !cfg.Bool(config.KeyEnableCache) || !cfg.Bool(config.KeyDiskBuffer) || cfg.Int(config.KeyStreamDiskBudgetMB) <= 0 {
		return nil
	}
	return StreamDiskCache(cfg)
}

// Only one successor may hold resources. Ownership transfers to on_load
// exactly once, or cancellation closes it without ever recording progress.
type episodePreload struct {
	mu  sync.Mutex
	job *episodeJob
}

type episodeJob struct {
	generation uint64
	key, state string
	cancel     context.CancelFunc
	media      *TrackedMedia
	expiry     *time.Timer
}

func (c *Core) episodePreloadState() string {
	p := &c.preload
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.job == nil {
		return "idle"
	}
	return p.job.state
}

func (c *Core) takeEpisodePreload(key string) *TrackedMedia {
	p := &c.preload
	p.mu.Lock()
	job := p.job
	p.job = nil
	p.mu.Unlock()
	if job == nil {
		return nil
	}
	job.cancel()
	if job.expiry != nil {
		job.expiry.Stop()
	}
	if job.media != nil {
		expiry := job.media.ExpiresAt
		if key == job.key && key != "" && (expiry == 0 || expiry > time.Now().Unix()) && c.deps.Config.Bool(config.KeyPreloadNext) && c.deps.Config.Bool(config.KeyEnableCache) {
			return job.media
		}
		job.media.Close()
	}
	return nil
}

func (c *Core) cancelEpisodePreload() { c.takeEpisodePreload("") }

func (c *Core) nextEpisode(s Snapshot) (TrackedPlaylistItem, bool) {
	cfg := c.deps.Config
	i := s.CurrentPlaylistIndex
	if cfg == nil || !cfg.Bool(config.KeyPreloadNext) || !cfg.Bool(config.KeyPlaylistAutoPlayNext) || !cfg.Bool(config.KeyEnableCache) ||
		s.Live || s.Shuffle || s.FileLoop || s.Seeking || s.PausedForCache || !s.IsNetworkResource || s.State != model.StatePlaying ||
		i < 0 || i+1 >= len(s.Playlist) || s.Duration < 15 || s.Position <= 0 {
		return TrackedPlaylistItem{}, false
	}
	// Only use spare bandwidth once at least the next 15 seconds of the
	// current episode (or nearly all remaining media) are already buffered.
	remaining := s.Duration - s.Position
	speed := max(1, s.Speed)
	if remaining < 0 || remaining > math.Min(60*speed, s.Duration/4) || s.CacheDuration < math.Min(15*speed, math.Max(0, remaining-1)) {
		return TrackedPlaylistItem{}, false
	}
	current, ok := c.trackedItemForKey(s.Playlist[i].Filename)
	if !ok || current.SeriesID == "" {
		return TrackedPlaylistItem{}, false
	}
	next, ok := c.trackedItemForKey(s.Playlist[i+1].Filename)
	return next, ok && next.SeriesID == current.SeriesID && next.EpisodeID != "" && next.EpisodeID != current.EpisodeID && next.IsNetwork && next.Resolve != nil
}

func (c *Core) updateEpisodePreload(parent context.Context, s Snapshot) {
	if parent.Err() != nil {
		return
	}
	item, ok := c.nextEpisode(s)
	if !ok {
		c.cancelEpisodePreload()
		return
	}
	key := mediaIdentity(item.PlaylistKey)
	p := &c.preload
	p.mu.Lock()
	if p.job != nil && p.job.generation == s.PlaybackGeneration && p.job.key == key {
		p.mu.Unlock()
		return
	}
	p.mu.Unlock()
	c.cancelEpisodePreload()
	if s.Duration-s.Position < 2 {
		return
	}
	c.workers.mu.Lock()
	defer c.workers.mu.Unlock()
	if parent.Err() != nil || c.workers.closed {
		return
	}
	ctx, cancel := context.WithTimeout(parent, 15*time.Second)
	job := &episodeJob{generation: s.PlaybackGeneration, key: key, state: "resolving", cancel: cancel}
	p.mu.Lock()
	p.job = job
	p.mu.Unlock()
	c.workers.wg.Go(func() {
		defer cancel()
		// A seek may complete between two telemetry samples.
		unsubscribe := c.Info.OnChange(func() {
			c.Info.mu.RLock()
			seeking := c.Info.pendingSeek != nil || c.Info.state.Seeking
			c.Info.mu.RUnlock()
			if seeking {
				cancel()
			}
		})
		defer unsubscribe()
		media, err := item.Resolve(ctx)
		if err == nil && !media.Live && media.URL != "" && ctx.Err() == nil {
			c.warmEpisode(ctx, &media)
			p.mu.Lock()
			if p.job == job && ctx.Err() == nil {
				job.media = &media
				job.state = "ready"
				job.expiry = time.AfterFunc(90*time.Second, func() {
					p.mu.Lock()
					if p.job != job {
						p.mu.Unlock()
						return
					}
					p.job = nil
					p.mu.Unlock()
					media.Close()
				})
				p.mu.Unlock()
				return
			}
			p.mu.Unlock()
		}
		media.Close()
		p.mu.Lock()
		if p.job == job {
			if ctx.Err() == context.Canceled {
				p.job = nil
			} else {
				job.state = "failed"
			}
		}
		p.mu.Unlock()
	})
}

func (c *Core) warmEpisode(ctx context.Context, media *TrackedMedia) {
	if !c.deps.Config.Bool(config.KeyHLSPreload) || media.Resume > 0 {
		return
	}
	u, err := url.Parse(media.URL)
	if err != nil || !media.HLS && !strings.HasSuffix(strings.ToLower(u.Path), ".m3u8") {
		return
	}
	opts, ok := c.hlsOptions(media)
	if !ok || opts.Cache == nil {
		return
	}
	warm, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	hls.WarmFirst(warm, media.URL, opts)
}
