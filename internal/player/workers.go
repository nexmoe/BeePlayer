package player

import (
	"context"
	"errors"
	"net/url"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/ffmpeg"
	"github.com/nexmoe/BeePlayer/internal/logger"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/subtitle"
)

type workerState struct {
	mu         sync.Mutex
	generation uint64
	cancel     context.CancelFunc
	ctx        context.Context
	wg         sync.WaitGroup
	closed     bool
}

func (c *Core) cancelWorkers(close bool) {
	c.workers.mu.Lock()
	c.workers.generation++
	if c.workers.cancel != nil {
		c.workers.cancel()
		c.workers.cancel = nil
	}
	if close {
		c.workers.closed = true
	}
	c.workers.mu.Unlock()
	if close {
		c.workers.wg.Wait()
	}
}
func (c *Core) beginWorkers() {
	c.workers.mu.Lock()
	if c.workers.closed {
		c.workers.mu.Unlock()
		return
	}
	if c.workers.cancel != nil {
		c.workers.cancel()
	}
	c.workers.generation++
	ticket := c.workers.generation
	ctx, cancel := context.WithCancel(context.Background())
	c.workers.cancel = cancel
	c.workers.ctx = ctx
	path := c.Info.Snapshot().CurrentURL
	for _, fn := range []func(context.Context, uint64, string){c.autoLoadFilesInFolder, c.generateThumbnails, c.probePlaylistMetadata, c.loadMediaMetadata, c.inspectPlayback} {
		c.workers.wg.Add(1)
		go func(f func(context.Context, uint64, string)) { defer c.workers.wg.Done(); f(ctx, ticket, path) }(fn)
	}
	c.workers.mu.Unlock()
}
func (c *Core) ticketValid(ticket uint64) bool {
	c.workers.mu.Lock()
	defer c.workers.mu.Unlock()
	return !c.workers.closed && c.workers.generation == ticket
}
func localPath(raw string) string {
	if runtime.GOOS == "windows" && filepath.IsAbs(raw) {
		return raw
	}
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	if u.Scheme == "" {
		return raw
	}
	if u.Scheme != "file" || (u.Host != "" && u.Host != "localhost") {
		return ""
	}
	path := u.Path
	if runtime.GOOS == "windows" && len(path) > 2 && path[0] == '/' && path[2] == ':' {
		path = path[1:]
	}
	return filepath.FromSlash(path)
}
func (c *Core) autoLoadFilesInFolder(ctx context.Context, ticket uint64, path string) {
	if c.manager == nil {
		return
	}
	path = localPath(path)
	if path == "" {
		return
	}
	cfg := c.manager.Deps.Config
	var mode config.IINAAutoLoadAction
	if cfg.JSON(config.KeySubAutoLoadIINA, &mode) == nil && mode != config.IINAAutoLoadActionIina {
		return
	}
	matcher := subtitle.AutoFileMatcher{SearchPaths: strings.Split(cfg.String(config.KeySubAutoLoadSearchPath), ":"), PreferredLanguages: strings.Split(cfg.String(config.KeySubLang), ","), PriorityStrings: strings.Split(cfg.String(config.KeySubAutoLoadPriorityString), ",")}
	result, err := matcher.Match(path)
	if err != nil || ctx.Err() != nil || !c.ticketValid(ticket) {
		return
	}
	if list := result.Subtitles[path]; len(list) > 0 {
		_ = c.LoadExternalSubtitle(list[0])
	}
	if len(c.Info.Snapshot().Playlist) > 1 {
		return
	}
	for _, p := range result.Queue {
		if ctx.Err() != nil || !c.ticketValid(ticket) {
			return
		}
		if p != path {
			_ = c.AppendToPlaylist(p)
		}
	}
}
func (c *Core) generateThumbnails(ctx context.Context, ticket uint64, path string) {
	if c.manager == nil || !c.ticketValid(ticket) {
		return
	}
	epoch := c.Info.currentThumbnailEpoch()
	deps := c.manager.Deps
	if deps.FFmpeg == nil || !deps.Config.Bool(config.KeyEnableThumbnailPreview) {
		return
	}
	path = localPath(path)
	if path == "" {
		return
	}
	width := deps.Config.Int(config.KeyThumbnailWidth)
	key, err := ffmpeg.NewCacheKey(path, width)
	if err != nil {
		return
	}
	if deps.ThumbnailCache != nil {
		if ts, ok, _ := deps.ThumbnailCache.Lookup(key); ok && c.ticketValid(ticket) {
			c.Info.updateThumbnails(ts, 1, false, epoch, true)
			return
		}
	}
	// Let initial playback settle before starting a cold-cache decode pass.
	timer := time.NewTimer(500 * time.Millisecond)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return
	case <-timer.C:
	}
	thumbs, err := deps.FFmpeg.GenerateThumbnails(ctx, path, width, 100, func(ts []model.Thumbnail, progress float64) {
		if ctx.Err() == nil && c.ticketValid(ticket) {
			c.Info.updateThumbnails(ts, progress, true, epoch, true)
		}
	})
	if err == nil && ctx.Err() == nil && c.ticketValid(ticket) {
		c.Info.updateThumbnails(nil, 1, true, epoch, true)
		if deps.ThumbnailCache != nil {
			_ = deps.ThumbnailCache.Store(key, thumbs)
		}
	}
}
func (c *Core) schedulePlaylistProbe() {
	c.workers.mu.Lock()
	if c.workers.closed || c.workers.ctx == nil || c.workers.ctx.Err() != nil {
		c.workers.mu.Unlock()
		return
	}
	ctx, ticket := c.workers.ctx, c.workers.generation
	c.workers.wg.Add(1)
	go func() { defer c.workers.wg.Done(); c.probePlaylistMetadata(ctx, ticket, "") }()
	c.workers.mu.Unlock()
}
func (c *Core) loadMediaMetadata(ctx context.Context, ticket uint64, path string) {
	if c.manager == nil || c.manager.Deps.FFmpeg == nil {
		return
	}
	path = localPath(path)
	if path == "" {
		return
	}
	decoder := c.manager.Deps.FFmpeg
	info, err := decoder.ProbeVideoInfo(ctx, path)
	if err != nil || ctx.Err() != nil || !c.ticketValid(ticket) {
		return
	}
	art, _, _ := decoder.ReadArtwork(ctx, path)
	if ctx.Err() != nil || !c.ticketValid(ticket) {
		return
	}
	c.Info.Update(func(s *Snapshot) {
		if info.Title != "" {
			s.Title = info.Title
		}
		s.Artist = info.Artist
		s.Album = info.Album
		s.Artwork = art
	})
}
func (c *Core) probePlaylistMetadata(ctx context.Context, ticket uint64, _ string) {
	if c.manager == nil {
		return
	}
	ctrl := c.manager.Deps.FFmpeg
	if ctrl == nil {
		return
	}
	for _, item := range c.Info.Snapshot().Playlist {
		path := localPath(item.Filename)
		if path == "" {
			continue
		}
		info, err := ctrl.ProbeVideoInfo(ctx, path)
		if err != nil || ctx.Err() != nil || !c.ticketValid(ticket) {
			continue
		}
		c.Info.Update(func(s *Snapshot) {
			for i := range s.Playlist {
				if s.Playlist[i].Filename == item.Filename {
					s.Playlist[i].Duration = info.Duration.Seconds()
					if s.Playlist[i].Title == "" {
						s.Playlist[i].Title = info.Title
					}
				}
			}
		})
	}
}
func (c *Core) subtitleProvider(id string) (subtitle.Provider, error) {
	if c.manager == nil || c.manager.Deps.Subtitles == nil {
		return nil, errors.New("subtitle registry unavailable")
	}
	if id == "" {
		id = c.manager.Deps.Config.String(config.KeyOnlineSubProvider)
	}
	p, ok := c.manager.Deps.Subtitles.Get(id)
	if !ok {
		return nil, errors.New("subtitle provider unavailable")
	}
	return p, nil
}
func (c *Core) SearchOnlineSubtitles(ctx context.Context) ([]subtitle.Candidate, error) {
	p, err := c.subtitleProvider("")
	if err != nil {
		return nil, err
	}
	c.osd(model.OSDFindOnlineSub, "")
	v, err := p.Search(ctx, subtitle.SearchRequest{MediaPath: c.Info.Snapshot().CurrentURL, Languages: strings.Split(c.manager.Deps.Config.String(config.KeySubLang), ",")})
	if err != nil {
		c.osd(model.OSDNetworkError, err.Error())
	} else if len(v) == 0 {
		c.osd(model.OSDNoSubFound, "")
	}
	return v, err
}
func (c *Core) DownloadOnlineSubtitle(ctx context.Context, candidate subtitle.Candidate) error {
	p, err := c.subtitleProvider(candidate.ProviderID)
	if err != nil {
		return err
	}
	paths, err := subtitle.DownloadTo(ctx, p, candidate, "")
	if err != nil {
		c.osd(model.OSDNetworkError, err.Error())
		return err
	}
	for _, path := range paths {
		if err = c.LoadExternalSubtitle(path); err != nil {
			return err
		}
	}
	c.osd(model.OSDDownloadedSub, candidate.Name)
	return nil
}

// inspectPlayback polls telemetry not exposed by Controller.ObserveProperties.
func (c *Core) inspectPlayback(ctx context.Context, ticket uint64, _ string) {
	refresh := func() {
		if !c.ticketValid(ticket) {
			return
		}
		old := c.Info.Snapshot()
		next := old
		getString := func(name string, dst *string) {
			if v, e := c.MPV.GetString(name); e == nil {
				*dst = v
			}
		}
		getFloat := func(name string, dst *float64) {
			if v, e := c.MPV.GetDouble(name); e == nil {
				*dst = v
			}
		}
		getInt := func(name string, dst *int64) {
			if v, e := c.MPV.GetInt(name); e == nil {
				*dst = v
			}
		}
		getBool := func(name string, dst *bool) {
			if v, e := c.MPV.GetFlag(name); e == nil {
				*dst = v
			}
		}
		getString("video-codec", &next.VideoCodec)
		getString("audio-codec-name", &next.AudioCodec)
		getString("hwdec-current", &next.HWDecCurrent)
		getString("file-format", &next.FileFormat)
		getString("audio-params/channels", &next.Channels)
		getString("audio-device", &next.CurrentAudioDevice)
		getFloat("estimated-vf-fps", &next.EstimatedFPS)
		getFloat("avsync", &next.AVSync)
		getFloat("demuxer-cache-duration", &next.DemuxCacheDuration)
		getFloat("demuxer-cache-time", &next.CacheDuration)
		getFloat("container-fps", &next.FPS)
		getInt("frame-drop-count", &next.DroppedFrames)
		getInt("file-size", &next.FileSize)
		if v, e := c.MPV.GetInt("demuxer-cache-state/bytes"); e == nil {
			next.CacheUsed = float64(v)
		}
		getInt("video-bitrate", &next.VideoBitrate)
		getInt("audio-bitrate", &next.AudioBitrate)
		getBool("paused-for-cache", &next.PausedForCache)
		next.Buffering = next.PausedForCache
		if v, e := c.MPV.GetInt("audio-params/samplerate"); e == nil {
			next.SampleRate = int(v)
		}
		if v, e := c.MPV.GetInt("playlist-pos"); e == nil {
			next.CurrentPlaylistIndex = int(v)
		}
		if raw, e := c.MPV.GetNode("metadata"); e == nil {
			if m, ok := raw.(map[string]any); ok {
				if v, ok := m["artist"].(string); ok {
					next.Artist = v
				}
				if v, ok := m["album"].(string); ok {
					next.Album = v
				}
			}
		}
		if ctx.Err() != nil || !c.ticketValid(ticket) {
			return
		}
		if next.VideoCodec != "" && (next.VideoCodec != old.VideoCodec || next.HWDecCurrent != old.HWDecCurrent || next.DisplayWidth != old.DisplayWidth || next.DisplayHeight != old.DisplayHeight) {
			hwdec, _ := c.MPV.GetString("hwdec")
			logger.Logf(logger.General, logger.LevelDebug, "player %d video: codec=%s size=%dx%d hwdec=%s hwdec-current=%s fps=%.2f dropped=%d", c.ID, next.VideoCodec, next.DisplayWidth, next.DisplayHeight, hwdec, next.HWDecCurrent, next.FPS, next.DroppedFrames)
		}
		c.Info.Update(func(s *Snapshot) {
			s.VideoCodec = next.VideoCodec
			s.AudioCodec = next.AudioCodec
			s.HWDecCurrent = next.HWDecCurrent
			s.FileFormat = next.FileFormat
			s.Channels = next.Channels
			s.CurrentAudioDevice = next.CurrentAudioDevice
			s.EstimatedFPS = next.EstimatedFPS
			s.AVSync = next.AVSync
			s.DemuxCacheDuration = next.DemuxCacheDuration
			s.CacheDuration = next.CacheDuration
			s.FPS = next.FPS
			s.DroppedFrames = next.DroppedFrames
			s.FileSize = next.FileSize
			s.CacheUsed = next.CacheUsed
			s.VideoBitrate = next.VideoBitrate
			s.AudioBitrate = next.AudioBitrate
			s.PausedForCache = next.PausedForCache
			s.Buffering = next.Buffering
			s.SampleRate = next.SampleRate
			s.CurrentPlaylistIndex = next.CurrentPlaylistIndex
			s.Artist = next.Artist
			s.Album = next.Album
		})
	}
	refresh()
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			refresh()
		}
	}
}
