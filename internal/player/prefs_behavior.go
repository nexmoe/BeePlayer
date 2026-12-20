package player

import (
	"context"
	"net/url"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/logger"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/mpv"
)

type behaviorState struct {
	openMu         sync.Mutex
	manual         map[string]bool
	autoAddPath    string
	unsubscribe    func()
	screenshotMu   sync.Mutex
	screenshotNext int
}

func (c *Core) bindPlaybackBehavior() {
	cfg := c.deps.Config
	if cfg == nil {
		return
	}
	applyResume := func(config.Key, any) { _ = c.MPV.SetFlag("resume-playback", cfg.Bool(config.KeyResumeLastPosition)) }
	applyFill := func(config.Key, any) { _ = c.MPV.SetDouble("panscan", videoPanscan(cfg)) }
	applySubtitleMatching := func(config.Key, any) { _ = c.MPV.SetString("sub-auto", mpvSubtitleMatching(cfg)) }
	offs := []func(){
		cfg.Subscribe(config.KeyResumeLastPosition, applyResume),
		cfg.Subscribe(config.KeyEdgeToEdgeVideo, applyFill),
		cfg.Subscribe(config.KeySubAutoLoadIINA, applySubtitleMatching),
	}
	c.behavior.unsubscribe = func() {
		for _, off := range offs {
			off()
		}
	}
}

func videoPanscan(cfg *config.Store) float64 {
	if cfg.Bool(config.KeyEdgeToEdgeVideo) {
		return 1
	}
	return 0
}

func mpvSubtitleMatching(cfg *config.Store) string {
	var mode config.IINAAutoLoadAction
	if cfg.JSON(config.KeySubAutoLoadIINA, &mode) == nil && mode == config.IINAAutoLoadActionMpvFuzzy {
		return "fuzzy"
	}
	return "no"
}

func (c *Core) playbackBehaviorOptions(cfg *config.Store, options map[string]string) {
	options["resume-playback"] = mpvFlag(cfg.Bool(config.KeyResumeLastPosition))
	options["sub-auto"] = mpvSubtitleMatching(cfg)
	// MyGo applies Fit to the SDR image. The native HDR layer renders to
	// the viewport through mpv, so configure that aspect fill here too.
	options["panscan"] = number(videoPanscan(cfg))
	if c.manager != nil && c.manager.Deps.WatchLaterDir != "" {
		options["watch-later-dir"] = c.manager.Deps.WatchLaterDir
	}
}

func (c *Core) saveResumePosition() {
	cfg := c.deps.Config
	state := c.Info.Snapshot().State
	hasResumeDir := c.deps.PreInitOptions["watch-later-dir"] != "" || c.deps.PreInitOptions["watch-later-directory"] != "" ||
		(c.manager != nil && c.manager.Deps.WatchLaterDir != "")
	if cfg != nil && hasResumeDir && cfg.Bool(config.KeyResumeLastPosition) &&
		(state == model.StatePlaying || state == model.StatePaused) {
		if err := c.MPV.WriteWatchLaterConfig(); err != nil {
			logger.Logf(logger.General, logger.LevelDebug, "save playback resume position: %v", err)
		}
	}
}

func (c *Core) openBehavior(urls []string) {
	c.behavior.manual = make(map[string]bool, len(urls))
	c.behavior.autoAddPath = ""
	for _, location := range urls {
		if location != "" {
			c.behavior.manual[mediaIdentity(location)] = true
		}
	}
	if len(c.behavior.manual) == 1 && len(urls) == 1 && c.deps.Config != nil && c.deps.Config.Bool(config.KeyPlaylistAutoAdd) {
		c.behavior.autoAddPath = mediaIdentity(urls[0])
	}
	c.saveResumePosition()
}

func mediaIdentity(location string) string {
	if path := localPath(location); path != "" {
		if abs, err := filepath.Abs(path); err == nil {
			return abs
		}
	}
	return location
}

func mediaFilename(location string) string {
	if path := localPath(location); path != "" {
		return filepath.Base(path)
	}
	if u, err := url.Parse(location); err == nil {
		if name := filepath.Base(u.Path); name != "." && name != "/" {
			return name
		}
		return u.Hostname()
	}
	return ""
}

func (c *Core) fileLoadedBehavior(path string) {
	if cfg := c.deps.Config; cfg != nil {
		if !cfg.Bool(config.KeyDisableOSDFileStartMsg) {
			title, _ := c.MPV.GetString("media-title")
			if strings.TrimSpace(title) == "" {
				title = mediaFilename(path)
			}
			if title != "" {
				c.osd(model.OSDFileStart, title)
			}
		}
		if cfg.Bool(config.KeyAutoSwitchToMusicMode) && c.Info.Snapshot().IsAudioOnly == model.MediaIsAudio &&
			c.manager != nil && c.manager.Deps.OnAudioLoaded != nil {
			c.manager.Deps.OnAudioLoaded(c, path)
		}
	}
}

func sliderUsesExactSeek(cfg *config.Store) bool {
	var mode config.SeekOption
	return cfg != nil && cfg.Bool(config.KeyFollowGlobalSeekTypeWhenAdjustSlider) &&
		cfg.JSON(config.KeyUseExactSeek, &mode) == nil && mode == config.SeekOptionExact
}

// CanAutoSearchSubtitles rechecks the live playback state before displaying results.
func (c *Core) CanAutoSearchSubtitles(location string) bool {
	cfg := c.deps.Config
	s := c.Info.Snapshot()
	if cfg == nil || !cfg.Bool(config.KeyAutoSearchOnlineSub) || s.CurrentURL != location ||
		s.IsAudioOnly != model.MediaNotAudio || (s.State != model.StatePlaying && s.State != model.StatePaused) {
		return false
	}
	path, pathErr := c.MPV.GetString("path")
	duration, err := c.MPV.GetDouble("duration")
	if pathErr != nil || path != location || err != nil || duration <= 0 || duration < max(0, cfg.Float(config.KeyAutoSearchThreshold))*60 {
		return false
	}
	sid, _ := c.MPV.GetInt("sid")
	secondarySID, _ := c.MPV.GetInt("secondary-sid")
	if sid > 0 || secondarySID > 0 {
		return false
	}
	node, err := c.MPV.GetNode("track-list")
	if err != nil {
		return false
	}
	tracks, err := mpv.DecodeTracks(node)
	if err != nil {
		return false
	}
	for _, track := range tracks {
		if track.Type == model.TrackSub {
			return false
		}
	}
	return true
}

func (c *Core) autoSearchSubtitles(ctx context.Context, ticket uint64, location string) {
	if c.manager == nil || c.manager.Deps.OnAutomaticSubtitles == nil || ctx.Err() != nil ||
		!c.ticketValid(ticket) || !c.deps.Config.Bool(config.KeyAutoSearchOnlineSub) ||
		c.Info.Snapshot().IsAudioOnly != model.MediaNotAudio {
		return
	}
	// Give embedded and external tracks time to settle and ignore quick skips.
	delay := time.NewTimer(500 * time.Millisecond)
	defer delay.Stop()
	select {
	case <-ctx.Done():
		return
	case <-delay.C:
	}
	// One search per loaded file. The file context also gates delivery of
	// results queued on the UI thread.
	searchCtx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	cfg := c.deps.Config
	for _, key := range []config.Key{config.KeyAutoSearchOnlineSub, config.KeyAutoSearchThreshold, config.KeyOnlineSubProvider, config.KeySubLang} {
		defer cfg.Subscribe(key, func(config.Key, any) { cancel() })()
	}
	if !c.CanAutoSearchSubtitles(location) {
		return
	}
	deps := c.manager.Deps
	if deps.PrepareSubtitleProvider != nil && deps.PrepareSubtitleProvider(searchCtx) != nil {
		return
	}
	candidates, err := c.searchOnlineSubtitles(searchCtx, location, false)
	if err == nil && len(candidates) > 0 && searchCtx.Err() == nil && c.ticketValid(ticket) && c.CanAutoSearchSubtitles(location) {
		deps.OnAutomaticSubtitles(ctx, c, location, candidates)
	}
}
