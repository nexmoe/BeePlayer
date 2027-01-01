package player

import (
	"context"
	"net/url"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/logger"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/mpv"
	"github.com/nexmoe/BeePlayer/internal/subtitle"
)

type behaviorState struct {
	openMu              sync.Mutex
	manual              map[string]bool
	autoAddPath         string
	shuffleMu           sync.Mutex
	shuffleCount        int64
	resumeMu            sync.Mutex
	resumeStart         string
	fillMu              sync.Mutex
	edgeToEdgeSuspended bool
	unsubscribe         func()
	screenshotMu        sync.Mutex
	screenshotNext      int
}

func (c *Core) bindPlaybackBehavior() {
	cfg := c.deps.Config
	if cfg == nil {
		return
	}
	applyResume := func(config.Key, any) { _ = c.MPV.SetFlag("resume-playback", resumeAnyMedia(cfg)) }
	shuffle := func(config.Key, any) { c.syncPlaybackShuffle() }
	applyFill := func(config.Key, any) { _ = c.MPV.SetDouble("panscan", c.effectiveVideoPanscan()) }
	applySubtitleMatching := func(config.Key, any) { _ = c.MPV.SetString("sub-auto", mpvSubtitleMatching(cfg)) }
	offs := []func(){
		cfg.Subscribe(config.KeyResumeLastPosition, applyResume),
		cfg.Subscribe(config.KeyResumeAudioPosition, applyResume),
		cfg.Subscribe(config.KeyVideoShuffle, shuffle),
		cfg.Subscribe(config.KeyAudioShuffle, shuffle),
		cfg.Subscribe(config.KeyEdgeToEdgeVideo, applyFill),
		cfg.Subscribe(config.KeySubtitleMatching, applySubtitleMatching),
	}
	c.behavior.unsubscribe = func() {
		for _, off := range offs {
			off()
		}
	}
	c.MPV.AddHook("playback-behavior", "on_before_start_file", 0, func(done func()) {
		defer done()
		start, _ := c.MPV.GetString("options/start")
		c.behavior.resumeMu.Lock()
		c.behavior.resumeStart = start
		c.behavior.resumeMu.Unlock()
	})
	c.MPV.AddHook("playback-behavior", "on_preloaded", 0, func(done func()) {
		defer done()
		node, _ := c.MPV.GetNode("track-list")
		tracks, _ := mpv.DecodeTracks(node)
		media := mediaAudioStatus(tracks)
		c.applyMediaRepeatPreferences(media)
		if !resumeAnyMedia(cfg) {
			return
		}
		if resumeForMedia(cfg, media) {
			// A direct URL may still have a watch-later file from an older
			// version. At this hook mpv has already opened the demuxer.
			network, _ := c.MPV.GetFlag("demuxer-via-network")
			seekable, err := c.MPV.GetFlag("seekable")
			if !network || err != nil || seekable {
				return
			}
		}
		c.behavior.resumeMu.Lock()
		start := c.behavior.resumeStart
		c.behavior.resumeMu.Unlock()
		if start == "" {
			start = "none"
		}
		// mpv reads watch-later before demuxing. Restore the original
		// start option for the media type that has resume disabled.
		_ = c.MPV.SetString("file-local-options/start", start)
	})
}

func videoPanscan(_ *config.Store) float64 {
	return 0
}

func (c *Core) effectiveVideoPanscan() float64 {
	return 0
}

// SetEdgeToEdgeSuspended temporarily disables mpv panscan cropping while an
// inward sidebar narrows the video stage, preventing side cropping without
// changing the user's persisted KeyEdgeToEdgeVideo preference.
func (c *Core) SetEdgeToEdgeSuspended(suspended bool) {
	if c == nil {
		return
	}
	c.behavior.fillMu.Lock()
	if c.behavior.edgeToEdgeSuspended == suspended {
		c.behavior.fillMu.Unlock()
		return
	}
	c.behavior.edgeToEdgeSuspended = suspended
	c.behavior.fillMu.Unlock()
	if c.MPV != nil && c.deps.Config != nil {
		_ = c.MPV.SetDouble("panscan", c.effectiveVideoPanscan())
	}
}

func mpvSubtitleMatching(cfg *config.Store) string {
	var mode config.SubtitleMatching
	if cfg.JSON(config.KeySubtitleMatching, &mode) == nil && mode == config.SubtitleMatchingMpvFuzzy {
		return "fuzzy"
	}
	return "no"
}

func (c *Core) playbackBehaviorOptions(cfg *config.Store, options map[string]string) {
	options["resume-playback"] = mpvFlag(resumeAnyMedia(cfg))
	options["sub-auto"] = mpvSubtitleMatching(cfg)
	// MyGo applies Fit to the SDR image. The native HDR layer renders to
	// the viewport through mpv, so configure that aspect fill here too.
	options["panscan"] = number(videoPanscan(cfg))
	if c.manager != nil && c.manager.Deps.WatchLaterDir != "" {
		options["watch-later-dir"] = c.manager.Deps.WatchLaterDir
	}
}

func (c *Core) saveResumePosition() {
	c.history.mu.Lock()
	tracked := c.history.tracked != nil
	c.history.mu.Unlock()
	if tracked {
		return
	}
	cfg := c.deps.Config
	snap := c.Info.published()
	if snap.Live || !snap.CanSeek() {
		return
	}
	hasResumeDir := c.deps.PreInitOptions["watch-later-dir"] != "" || c.deps.PreInitOptions["watch-later-directory"] != "" ||
		(c.manager != nil && c.manager.Deps.WatchLaterDir != "")
	if cfg != nil && hasResumeDir && resumeForMedia(cfg, snap.IsAudioOnly) &&
		(snap.State == model.StatePlaying || snap.State == model.StatePaused) {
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
	// Progress is recorded for every native clock sample. HTTP resources
	// already use the original URL as their key, including any query string.
	if strings.HasPrefix(location, "https://") || strings.HasPrefix(location, "http://") {
		return location
	}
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
			snap := *c.Info.published()
			if cfg.Bool(config.KeyUseMediaTitle) && snap.catalogTitle == "" {
				snap.MediaTitle, _ = c.MPV.GetString("media-title")
			}
			title := snap.DisplayTitle(cfg.Bool(config.KeyUseMediaTitle))
			if title != "" {
				c.osd(model.OSDFileStart, title)
			}
		}
		if cfg.Bool(config.KeyAutoSwitchToMusicMode) && c.Info.published().IsAudioOnly == model.MediaIsAudio &&
			c.manager != nil && c.manager.Deps.OnAudioLoaded != nil {
			c.manager.Deps.OnAudioLoaded(c, path)
		}
	}
}

func resumeAnyMedia(cfg *config.Store) bool {
	return cfg.Bool(config.KeyResumeLastPosition) || cfg.Bool(config.KeyResumeAudioPosition)
}

func resumeForMedia(cfg *config.Store, media model.MediaAudioStatus) bool {
	if media == model.MediaIsAudio {
		return cfg.Bool(config.KeyResumeAudioPosition)
	}
	return cfg.Bool(config.KeyResumeLastPosition)
}

func mediaAudioStatus(tracks []model.Track) model.MediaAudioStatus {
	hasAudio := false
	for _, track := range tracks {
		if track.Type == model.TrackVideo && !track.AlbumArt {
			return model.MediaNotAudio
		}
		hasAudio = hasAudio || track.Type == model.TrackAudio
	}
	if hasAudio {
		return model.MediaIsAudio
	}
	return model.MediaAudioUnknown
}

func playbackRepeatMode(cfg *config.Store, media model.MediaAudioStatus) string {
	key := config.KeyVideoRepeatMode
	if media == model.MediaIsAudio {
		key = config.KeyAudioRepeatMode
	}
	// A saved per-media selection supersedes the legacy global repeat mode.
	if !cfg.HasOverride(key) && cfg.Bool(config.KeyAutoRepeat) {
		return enumPreference(config.DefaultRepeatModePlaylist)(cfg, config.KeyDefaultRepeatMode)
	}
	return cfg.String(key)
}

func loopOption(enabled bool) string {
	if enabled {
		return "inf"
	}
	return "no"
}

func (c *Core) applyMediaRepeatPreferences(media model.MediaAudioStatus) {
	if p := c.mpvPrefs; p != nil {
		p.mu.Lock()
		if !p.closed {
			p.media = media
			for _, name := range []string{"loop-file", "loop-playlist"} {
				if _, explicit := c.deps.PreInitOptions[name]; !explicit {
					delete(p.previous, name)
				}
			}
			for _, err := range p.syncOptions("") {
				logger.Logf(logger.General, logger.LevelWarning, "Apply media playback preference: %v", err)
			}
		}
		p.mu.Unlock()
	}
}

func (c *Core) syncPlaybackShuffle() {
	snap := c.Info.published()
	if snap.IsAudioOnly == model.MediaAudioUnknown {
		return
	}
	key := config.KeyVideoShuffle
	if snap.IsAudioOnly == model.MediaIsAudio {
		key = config.KeyAudioShuffle
	}
	if err := c.setPlaylistShuffle(c.deps.Config.Bool(key)); err != nil {
		logger.Logf(logger.General, logger.LevelWarning, "Apply playlist shuffle: %v", err)
	}
}

func sliderUsesExactSeek(cfg *config.Store) bool {
	var mode config.SeekOption
	return cfg != nil && cfg.Bool(config.KeyFollowGlobalSeekTypeWhenAdjustSlider) &&
		cfg.JSON(config.KeyUseExactSeek, &mode) == nil && mode == config.SeekOptionExact
}

// CanAutoSearchSubtitles checks the loaded file still has no subtitle tracks.
func (c *Core) CanAutoSearchSubtitles(location string) bool {
	cfg := c.deps.Config
	s := c.Info.published()
	if cfg == nil || c.MPV == nil || !cfg.Bool(config.KeyAutoSearchOnlineSub) || s.CurrentURL != location ||
		s.IsAudioOnly != model.MediaNotAudio || s.Live || (s.State != model.StatePlaying && s.State != model.StatePaused) {
		return false
	}
	duration, err := c.MPV.GetDouble("duration")
	if err != nil || duration <= 0 || duration < max(0, cfg.Float(config.KeyAutoSearchThreshold))*60 ||
		!c.onlineSubtitleMPVMatches(onlineSubtitleMediaIn(s)) {
		return false
	}
	tracks, err := c.onlineSubtitleTracks()
	return err == nil && len(tracks) == 0
}

func (c *Core) autoSearchSubtitles(ctx context.Context, ticket uint64, location string) {
	if c.manager == nil || (c.manager.Deps.OnAutomaticSubtitles == nil && c.manager.Deps.OnOnlineSubtitleResults == nil) || ctx.Err() != nil ||
		!c.ticketValid(ticket) || !c.deps.Config.Bool(config.KeyAutoSearchOnlineSub) ||
		c.Info.published().IsAudioOnly != model.MediaNotAudio {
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
	for _, key := range []config.Key{config.KeyAutoSearchOnlineSub, config.KeyAutoLoadOnlineSub, config.KeyAutoSearchThreshold, config.KeyOnlineSubProvider,
		config.KeyOnlineSubProviders, config.KeyOnlineSubBilingual, config.KeyOnlineSubFormat, config.KeySubLang} {
		defer cfg.Subscribe(key, func(config.Key, any) { cancel() })()
	}
	if !c.CanAutoSearchSubtitles(location) {
		return
	}
	deps := c.manager.Deps
	if deps.OnOnlineSubtitleResults != nil {
		result, err := c.FindOnlineSubtitles(searchCtx, subtitle.SearchRequest{}, nil)
		if err != nil || searchCtx.Err() != nil || !c.ticketValid(ticket) || !c.CanAutoSearchSubtitles(location) {
			return
		}
		result = c.retryAutomaticSubtitleTitle(searchCtx, ticket, location, result)
		if len(result.Candidates) > 0 && result.Candidates[0].AutoEligible && cfg.Bool(config.KeyAutoLoadOnlineSub) && c.Info.published().SID <= 0 {
			expected := 0
			if _, err := c.applyOnlineSubtitle(searchCtx, result.Candidates[0].Handle, model.TrackSub, &expected, onlineSubtitleAutoSelect); err == nil {
				return
			}
		}
		attempts := 0
		for _, candidate := range result.Candidates {
			if attempts == 2 || searchCtx.Err() != nil || !c.ticketValid(ticket) {
				break
			}
			if !subtitle.CanPrepareOnlineCandidate(result.Query, candidate) {
				continue
			}
			attempts++
			if _, err := c.applyOnlineSubtitle(searchCtx, candidate.Handle, model.TrackSub, nil, onlineSubtitlePrepare); err == nil {
				break
			}
		}
		if searchCtx.Err() == nil && c.ticketValid(ticket) && len(result.Candidates) > 0 {
			deps.OnOnlineSubtitleResults(ctx, c, location, result)
		}
		return
	}
	if deps.PrepareSubtitleProvider != nil && deps.PrepareSubtitleProvider(searchCtx) != nil {
		return
	}
	candidates, err := c.searchOnlineSubtitles(searchCtx, location, false)
	if err == nil && len(candidates) > 0 && searchCtx.Err() == nil && c.ticketValid(ticket) && c.CanAutoSearchSubtitles(location) {
		deps.OnAutomaticSubtitles(ctx, c, location, candidates)
	}
}

func (c *Core) retryAutomaticSubtitleTitle(ctx context.Context, ticket uint64, location string, result subtitle.SearchResult) subtitle.SearchResult {
	resolve := c.manager.Deps.ResolveSubtitleEnglishTitle
	query := result.Query
	if resolve == nil || query.Title == "" || slices.ContainsFunc(result.Candidates, func(candidate subtitle.Candidate) bool {
		return candidate.AutoEligible || subtitle.CanPrepareOnlineCandidate(query, candidate)
	}) {
		return result
	}
	for _, source := range result.Sources {
		if (source.State == subtitle.SourceAvailable && source.ID != subtitle.ShooterID) ||
			(source.ID == subtitle.SubVaultID && source.State == subtitle.SourceUnsupported && query.HasSeason && query.HasEpisode && len([]rune(query.Title)) < 3) {
			query.SourceIDs = append(query.SourceIDs, source.ID)
		}
	}
	if len(query.SourceIDs) == 0 {
		return result
	}
	titleCtx, cancel := context.WithTimeout(ctx, 6*time.Second)
	title, year := resolve(titleCtx, query)
	cancel()
	if title == "" || strings.EqualFold(title, query.Title) || slices.ContainsFunc(query.Aliases, func(alias string) bool {
		return strings.EqualFold(title, alias)
	}) || ctx.Err() != nil || !c.ticketValid(ticket) || !c.CanAutoSearchSubtitles(location) {
		return result
	}
	query.Title, query.Query = title, title
	if query.Year == 0 {
		query.Year = year
	}
	retry, err := c.FindOnlineSubtitles(ctx, query, nil)
	if err != nil || len(retry.Candidates) == 0 {
		return result
	}
	for _, source := range result.Sources {
		if !slices.Contains(query.SourceIDs, source.ID) {
			retry.Sources = append(retry.Sources, source)
		}
	}
	return retry
}
