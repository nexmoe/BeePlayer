package player

import (
	"context"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/ffmpeg"
	"github.com/nexmoe/BeePlayer/internal/logger"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/mpv"
	"github.com/nexmoe/BeePlayer/internal/subtitle"
	"golang.org/x/text/language"
)

type workerState struct {
	mu              sync.Mutex
	generation      uint64
	cancel          context.CancelFunc
	ctx             context.Context
	playlistChanged chan struct{}
	wg              sync.WaitGroup
	closed          bool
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
	playlistChanged := make(chan struct{}, 1)
	c.workers.playlistChanged = playlistChanged
	c.workers.wg.Go(func() { c.watchPlaylistMetadata(ctx, ticket, playlistChanged) })
	for _, fn := range []func(context.Context, uint64, string){c.loadRelatedFiles, c.generateThumbnails, c.loadMediaMetadata, c.inspectPlayback, c.scanDovi} {
		c.workers.wg.Add(1)
		go func(f func(context.Context, uint64, string)) { defer c.workers.wg.Done(); f(ctx, ticket, path) }(fn)
	}
	c.workers.mu.Unlock()
}

type cancellableDoviReader struct {
	context.Context
	file *os.File
}

func (r cancellableDoviReader) Read(p []byte) (int, error) {
	if err := r.Context.Err(); err != nil {
		return 0, err
	}
	return r.file.Read(p)
}

func (c *Core) scanDovi(ctx context.Context, ticket uint64, location string) {
	path := localPath(location)
	if path == "" || ctx.Err() != nil {
		return
	}
	// Avoid opening FIFOs and device nodes, which can block before fstat.
	stat, err := os.Stat(path)
	if err != nil || !stat.Mode().IsRegular() {
		return
	}
	file, err := os.Open(path)
	if err != nil {
		return
	}
	defer file.Close()
	stat, err = file.Stat()
	if err != nil || !stat.Mode().IsRegular() {
		return
	}
	info, err := mpv.ScanDovi(cancellableDoviReader{ctx, file}, 12<<20)
	if err != nil || info.Profile == 0 || ctx.Err() != nil {
		return
	}
	// Serialize the ticket check and update with worker cancellation. Deliver
	// listeners after releasing the worker lock to avoid callback deadlocks.
	c.workers.mu.Lock()
	var notify func()
	if !c.workers.closed && c.workers.generation == ticket && ctx.Err() == nil {
		notify = c.Info.update(func(s *Snapshot) {
			// Container configuration, when available, is authoritative over
			// the RPU's inferred profile.
			if s.DoviProfile == 0 || s.DoviProfile == info.Profile {
				s.DoviProfile, s.DoviEL = info.Profile, info.EL
			}
			s.HDRFormat = "Dolby Vision"
			s.VideoHDR = true
		})
	}
	c.workers.mu.Unlock()
	if notify != nil {
		notify()
	}
}
func (c *Core) ticketValid(ticket uint64) bool {
	c.workers.mu.Lock()
	defer c.workers.mu.Unlock()
	return !c.workers.closed && c.workers.generation == ticket
}
func localPath(raw string) string {
	if filepath.IsAbs(raw) || filepath.VolumeName(raw) != "" || !strings.Contains(raw, ":") {
		return raw
	}
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	if u.Scheme == "" {
		return raw
	}
	if !strings.EqualFold(u.Scheme, "file") || (u.Host != "" && !strings.EqualFold(u.Host, "localhost")) {
		return ""
	}
	path := u.Path
	if runtime.GOOS == "windows" && len(path) > 2 && path[0] == '/' && path[2] == ':' {
		path = path[1:]
	}
	return filepath.FromSlash(path)
}
func (c *Core) loadRelatedFiles(ctx context.Context, ticket uint64, path string) {
	c.autoAddSiblings(ctx, ticket, path)
	c.autoLoadFilesInFolder(ctx, ticket, path)
	c.autoSearchSubtitles(ctx, ticket, path)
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
	list := result.Subtitles[filepath.Clean(path)]
	if len(list) == 0 {
		return
	}
	c.subtitleMu.Lock()
	defer c.subtitleMu.Unlock()

	node, _ := c.MPV.GetNode("track-list")
	tracks, _ := mpv.DecodeTracks(node)
	loaded := make(map[string]bool)
	c.lifecycleMu.Lock()
	for _, track := range tracks {
		if track.Type != model.TrackSub || !track.External || track.ExternalFilename == "" {
			continue
		}
		filename := mediaIdentity(track.ExternalFilename)
		loaded[filename] = true
		if source := c.convertedSubtitles[filepath.Dir(filename)]; source != "" {
			loaded[source] = true
		}
	}
	c.lifecycleMu.Unlock()

	identity := mediaIdentity(path)
	generation := c.Info.Snapshot().PlaybackGeneration
	var addedIDs []int
	existingIDs := make(map[int]bool, len(tracks))
	for _, tr := range tracks {
		if tr.Type == model.TrackSub {
			existingIDs[tr.ID] = true
		}
	}
	for _, subPath := range list {
		if ctx.Err() != nil || !c.ticketValid(ticket) {
			return
		}
		filename := mediaIdentity(subPath)
		if loaded[filename] {
			continue
		}
		title, lang := inferSubtitleLangAndTitle(path, subPath)

		// Serialize each add with explicit opens, allowing a switch between files.
		c.behavior.openMu.Lock()
		current, err := c.MPV.GetString("path")
		if err != nil || mediaIdentity(current) != identity || ctx.Err() != nil || !c.ticketValid(ticket) {
			c.behavior.openMu.Unlock()
			return
		}
		err = c.loadExternalSubtitle(subPath, "auto", title, lang)
		c.behavior.openMu.Unlock()
		if err == nil {
			loaded[filename] = true
		}
	}
	if ctx.Err() != nil || !c.ticketValid(ticket) {
		return
	}
	if postNode, err := c.MPV.GetNode("track-list"); err == nil {
		if postTracks, err := mpv.DecodeTracks(postNode); err == nil {
			for _, tr := range postTracks {
				if tr.Type == model.TrackSub && tr.External && !existingIDs[tr.ID] {
					addedIDs = append(addedIDs, tr.ID)
				}
			}
		}
	}
	if len(addedIDs) == 0 {
		return
	}
	if c.applyRememberedSubtitlesLocked(generation) {
		return
	}
	if c.isPrimarySubtitleExplicitlyDisabledLocked(generation) {
		return
	}
	if sid, err := c.MPV.GetInt("sid"); err != nil || sid <= 0 {
		_ = c.selectSubtitleTrackLocked("sid", "secondary-sid", "sub-visibility", addedIDs[0])
		c.syncTrackSelection()
	}
}

func inferSubtitleLangAndTitle(mediaPath, subPath string) (title, lang string) {
	mediaName := filepath.Base(mediaPath)
	mediaStem := strings.TrimSuffix(mediaName, filepath.Ext(mediaName))
	mediaStems := []string{mediaStem}
	if stripped := subtitle.StripDownloaderFormatSuffix(mediaStem); stripped != mediaStem {
		mediaStems = append(mediaStems, stripped)
	}
	subName := filepath.Base(subPath)
	subExt := filepath.Ext(subName)
	subStem := strings.TrimSuffix(subName, subExt)
	title = subName
	for _, stem := range mediaStems {
		if strings.EqualFold(stem, subStem) {
			return title, ""
		}
		if len(subStem) > len(stem) && strings.EqualFold(subStem[:len(stem)], stem) {
			suffix := subStem[len(stem):]
			if trimmed := strings.TrimLeft(suffix, ".-_ "); trimmed != "" && trimmed != suffix {
				subStem = trimmed
				title = trimmed + subExt
				break
			}
		}
	}

	parts := strings.FieldsFunc(subStem, func(r rune) bool {
		return strings.ContainsRune(". []()", r)
	})
	if len(parts) == 0 {
		return title, ""
	}
	// Try the complete tag first, then suffixes after labels such as "ai-".
	for candidate := strings.ReplaceAll(parts[len(parts)-1], "_", "-"); candidate != ""; {
		base, rest, _ := strings.Cut(candidate, "-")
		if (len(base) == 2 || len(base) == 3) && subtitle.LanguageCode(base) != "" {
			if tag, err := language.Parse(candidate); err == nil {
				return title, tag.String()
			}
		}
		candidate = rest
	}
	return title, ""
}

func (c *Core) autoAddSiblings(ctx context.Context, ticket uint64, location string) {
	cfg := c.deps.Config
	path := localPath(location)
	if cfg == nil || path == "" || !cfg.Bool(config.KeyPlaylistAutoAdd) {
		return
	}
	path = mediaIdentity(path)
	c.behavior.openMu.Lock()
	eligible := c.behavior.autoAddPath == path
	c.behavior.openMu.Unlock()
	if !eligible || ctx.Err() != nil {
		return
	}
	siblings, err := subtitle.SiblingMedia(path)
	c.behavior.openMu.Lock()
	defer c.behavior.openMu.Unlock()
	if !c.ticketValid(ticket) || c.behavior.autoAddPath != path {
		return
	}
	c.behavior.autoAddPath = ""
	if err != nil || len(siblings) < 2 || !cfg.Bool(config.KeyPlaylistAutoAdd) {
		return
	}
	count, err := c.MPV.GetInt("playlist-count")
	if err != nil || count != 1 || !c.ticketValid(ticket) {
		return
	}
	current := 0
	for _, sibling := range siblings {
		if ctx.Err() != nil || !c.ticketValid(ticket) {
			return
		}
		if sibling == path {
			current = -1
			continue
		}
		if err := c.MPV.Command("loadfile", sibling, "append"); err != nil {
			continue
		}
		if current >= 0 {
			if err := c.MovePlaylistItem(int(count), current); err != nil {
				return
			}
			current++
		}
		count++
	}
	if c.Info.Snapshot().Shuffle {
		_ = c.setPlaylistShuffle(true)
	}
}
func (c *Core) generateThumbnails(ctx context.Context, ticket uint64, path string) {
	if c.manager == nil || !c.ticketValid(ticket) {
		return
	}
	epoch := c.Info.currentThumbnailEpoch()
	deps := c.manager.Deps
	if deps.FFmpeg == nil {
		return
	}
	local := localPath(path)
	const width = ffmpeg.TimelineThumbnailPixelWidth
	var key ffmpeg.CacheKey
	var cacheable bool
	if local != "" {
		if k, err := ffmpeg.NewCacheKey(local, width); err == nil {
			key, cacheable = k, true
		} else {
			return
		}
		path = local
	}
	if cacheable && deps.ThumbnailCache != nil {
		if ts, ok, _ := deps.ThumbnailCache.LookupContext(ctx, key); ok && c.ticketValid(ticket) {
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
	if local == "" {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, 2*time.Minute)
		defer cancel()
	}
	batch, err := deps.FFmpeg.StreamThumbnails(ctx, path, width, 100, func(ts []model.Thumbnail, progress float64) {
		if ctx.Err() == nil && c.ticketValid(ticket) {
			c.Info.updateThumbnails(ts, progress, true, epoch, true)
		}
	})
	if err == nil && ctx.Err() == nil && c.ticketValid(ticket) {
		c.Info.updateThumbnails(nil, 1, true, epoch, true)
		if cacheable && deps.ThumbnailCache != nil {
			_ = deps.ThumbnailCache.StoreBatch(key, batch)
		}
	}
}
func (c *Core) schedulePlaylistProbe() {
	c.workers.mu.Lock()
	defer c.workers.mu.Unlock()
	if c.workers.closed || c.workers.ctx == nil || c.workers.ctx.Err() != nil {
		return
	}
	select {
	case c.workers.playlistChanged <- struct{}{}:
	default:
	}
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
	c.workers.mu.Lock()
	if c.workers.closed || c.workers.generation != ticket || ctx.Err() != nil {
		c.workers.mu.Unlock()
		return
	}
	notify := c.Info.update(func(s *Snapshot) {
		if info.Title != "" {
			s.Title = info.Title
		}
		s.Artist = info.Artist
		s.Album = info.Album
		s.Artwork = art
		if info.DoviProfile > 0 {
			if s.DoviProfile != 0 && s.DoviProfile != info.DoviProfile {
				s.DoviEL = ""
			}
			s.DoviProfile, s.HDRFormat, s.VideoHDR = info.DoviProfile, "Dolby Vision", true
		} else if s.DoviProfile == 0 && info.HDRFormat != "" {
			s.HDRFormat, s.VideoHDR = info.HDRFormat, true
		}
	})
	c.workers.mu.Unlock()
	if notify != nil {
		notify()
	}
}
func (c *Core) watchPlaylistMetadata(ctx context.Context, ticket uint64, changes <-chan struct{}) {
	if c.manager == nil || c.manager.Deps.FFmpeg == nil {
		return
	}
	ctrl := c.manager.Deps.FFmpeg
	for {
		updated := false
		for _, item := range c.Info.Snapshot().Playlist {
			if ctx.Err() != nil {
				return
			}
			path := localPath(item.Filename)
			if path == "" {
				continue
			}
			if c.cachedPlaylistVideoInfo(path) == nil {
				info, err := ctrl.ProbeVideoInfo(ctx, path)
				if err == nil && info != nil {
					c.cachePlaylistVideoInfo(path, info)
					updated = true
				}
			}
		}
		if ctx.Err() != nil || !c.ticketValid(ticket) {
			return
		}
		if updated {
			c.Info.Update(func(s *Snapshot) {
				for i := range s.Playlist {
					item := &s.Playlist[i]
					path := localPath(item.Filename)
					if path == "" {
						continue
					}
					if info := c.cachedPlaylistVideoInfo(path); info != nil {
						if info.Duration > 0 {
							item.Duration = info.Duration.Seconds()
						}
						if info.Artist != "" {
							item.Artist = info.Artist
						}
						// Only populate container Title tags for audio-only tracks so
						// local video filenames stay stable and never mutate on playback.
						if !info.HasVideo && item.Title == "" && info.Title != "" {
							item.Title = info.Title
						}
						if item.Progress > 0 && !item.Watched {
							item.Watched = model.IsPlaylistProgressWatched(item.Progress, item.Duration, false)
						}
					}
				}
			})
		}
		select {
		case <-ctx.Done():
			return
		case <-changes:
		}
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
	return c.searchOnlineSubtitles(ctx, c.Info.Snapshot().CurrentURL, true)
}

func (c *Core) searchOnlineSubtitles(ctx context.Context, location string, showOSD bool) ([]subtitle.Candidate, error) {
	p, err := c.subtitleProvider("")
	if err != nil {
		return nil, err
	}
	if showOSD {
		c.osd(model.OSDFindOnlineSub, "")
	}
	v, err := p.Search(ctx, subtitle.SearchRequest{MediaPath: location, Languages: strings.Split(c.manager.Deps.Config.String(config.KeySubLang), ",")})
	if !showOSD || ctx.Err() != nil {
		return v, err
	}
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
		next.resetNetworkStats()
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
		next.CacheDuration = next.DemuxCacheDuration
		getFloat("container-fps", &next.FPS)
		getInt("frame-drop-count", &next.DroppedFrames)
		getInt("file-size", &next.FileSize)
		if v, e := c.MPV.GetInt("demuxer-cache-state/total-bytes"); e == nil && v > 0 {
			next.CacheUsed = float64(v)
		} else if v, e := c.MPV.GetInt("demuxer-cache-state/fw-bytes"); e == nil && v > 0 {
			next.CacheUsed = float64(v)
		} else if v, e := c.MPV.GetInt("demuxer-cache-state/bytes"); e == nil {
			next.CacheUsed = float64(v)
		}
		if !next.IsNetworkResource {
			next.CacheSpeed = 0
		} else if v, e := c.MPV.GetInt("demuxer-cache-state/raw-input-rate"); e == nil && v >= 0 {
			next.CacheSpeed = v
		} else if v, e := c.MPV.GetInt("cache-speed"); e == nil && v >= 0 {
			next.CacheSpeed = v
		}
		if v, e := c.MPV.GetInt("cache-buffering-state"); e == nil && v >= 0 {
			next.CacheBufferingState = int(v)
		} else {
			next.CacheBufferingState = 0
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
			s.CacheSpeed = next.CacheSpeed
			s.CacheBufferingState = next.CacheBufferingState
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
