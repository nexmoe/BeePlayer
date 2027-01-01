package player

import (
	"net/url"
	"os"
	"path/filepath"
	"strconv"

	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/platform"
)

// One policy per loaded file. Count transitions, not the number of telemetry
// ticks during a single outage. Stable time advances only with the playhead.
type recoveryPolicy struct {
	last, stable            float64
	playing, pausedForCache bool
	stalls                  int
}

func (p *recoveryPolicy) sample(s Snapshot, base float64) float64 {
	if s.Live || !s.IsNetworkResource || base <= 0 {
		*p = recoveryPolicy{}
		return base
	}
	delta := s.Position - p.last
	p.last = s.Position
	switch {
	case s.Seeking || delta < 0 || delta > 5 || s.State != model.StatePlaying:
		p.playing = false
	case s.PausedForCache:
		if !p.pausedForCache && p.playing {
			p.stalls++
			p.stable = 0
		}
	case s.Position > 0:
		p.playing = true
		p.stable += delta
		if p.stable >= 120 {
			p.stalls = 0
		}
	}
	p.pausedForCache = s.PausedForCache
	switch {
	case p.stalls >= 3:
		return max(base, 30)
	case p.stalls == 2:
		return max(base, 15)
	default:
		return base
	}
}

type bufferTuning struct {
	recoveryPolicy
	manageWait, manageAhead, manageBack bool
	ahead                               int
	back                                int64
	liveStalls                          int
	liveStable                          float64
	applied                             float64
	diskDir                             string
}

func (c *Core) canTune(name string) bool {
	if _, ok := c.deps.PreInitOptions[name]; ok || c.mpvPrefs == nil {
		return false
	}
	options, err := c.mpvPrefs.userOptions()
	_, override := options[name]
	return err == nil && !override
}

func (c *Core) startBufferTuning(s Snapshot) bufferTuning {
	var b bufferTuning
	cfg := c.deps.Config
	if cfg == nil || !s.IsNetworkResource || !cfg.Bool(config.KeyEnableCache) {
		return b
	}
	b.manageWait = c.canTune("cache-pause-wait")
	b.applied = cfg.Float(config.KeyCachePauseWait)
	if s.Live {
		if !cfg.HasOverride(config.KeyCachePauseWait) {
			b.applied = 1
		}
		return b
	}
	b.manageAhead = c.canTune("cache-secs")
	b.manageBack = c.canTune("demuxer-max-back-bytes")
	b.back = -1
	b.ahead = cfg.Int(config.KeySecPrefech)
	if !cfg.Bool(config.KeyDiskBuffer) || !c.canTune("cache-on-disk") || !c.canTune("demuxer-cache-dir") || cfg.Int(config.KeyDefaultCacheSize) <= 0 {
		return b
	}
	dir := filepath.Join(config.ConfiguredStorageFolder(cfg, config.StorageTemp), "streaming")
	if os.MkdirAll(dir, 0700) != nil || !bufferSpaceAvailable(dir) {
		return b
	}
	// Keep mpv's immediate unlink behavior: a crash cannot leave a media
	// file behind. A failed directory or cache option leaves RAM playback.
	if c.MPV.SetString("file-local-options/demuxer-cache-dir", dir) == nil && c.MPV.SetString("file-local-options/cache-on-disk", "yes") == nil {
		b.diskDir = dir
	}
	return b
}

func (b *bufferTuning) update(c *Core, s *Snapshot, cache networkCache) {
	cfg := c.deps.Config
	if cfg == nil || !s.IsNetworkResource {
		return
	}
	if s.Live {
		b.liveUpdate(c, s, cfg)
		return
	}
	// The native disk cache is append-only. Stop appending at the configured
	// budget or low disk space. Already buffered packets remain playable.
	if b.diskDir != "" && (cache.disk >= int64(cfg.Int(config.KeyDefaultCacheSize))*1024 || !cfg.Bool(config.KeyEnableCache) || !cfg.Bool(config.KeyDiskBuffer) || !bufferSpaceAvailable(b.diskDir)) {
		_ = c.MPV.SetString("file-local-options/cache-on-disk", "no")
		b.diskDir = ""
	}
	if cfg.Bool(config.KeyEnableCache) {
		b.adjustReadAhead(c, s, cfg, cache)
	}
	if !b.manageWait || c.quickStart.Load() {
		return
	}
	wait := cfg.Float(config.KeyCachePauseWait)
	if cfg.Bool(config.KeyEnableCache) && cfg.Bool(config.KeyAdaptiveBuffer) {
		wait = b.sample(*s, wait)
	} else {
		b.recoveryPolicy = recoveryPolicy{}
	}
	if wait != b.applied && c.canTune("cache-pause-wait") {
		if c.MPV.SetString("file-local-options/cache-pause-wait", number(wait)) == nil {
			b.applied = wait
		}
	}
	s.Quality.Recovery = b.applied
}

// The initial threshold is temporary. Restore the user's rebuffer setting
// when mpv signals the first playback restart, before subsequent underruns.
func (c *Core) beginQuickStart(raw string) {
	cfg := c.deps.Config
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || cfg == nil || !cfg.Bool(config.KeyEnableCache) || !cfg.Bool(config.KeyCachePauseInitial) || !c.canTune("cache-pause-wait") {
		return
	}
	startup := float64(max(0, min(120, cfg.Int(config.KeyStartupSeconds))))
	if !cfg.HasOverride(config.KeyStartupSeconds) {
		startup = min(startup, cfg.Float(config.KeyCachePauseWait))
	}
	if c.MPV.SetString("file-local-options/cache-pause-wait", number(startup)) == nil {
		c.quickStart.Store(true)
	}
}
func (c *Core) endQuickStart() {
	if !c.quickStart.Swap(false) || c.Info.published().Live || !c.canTune("cache-pause-wait") {
		return
	}
	_ = c.MPV.SetString("file-local-options/cache-pause-wait", number(c.deps.Config.Float(config.KeyCachePauseWait)))
}

// Live playback targets a short distance behind the live edge. Grow the
// reserve after a real interruption, then shrink at the next recovery after
// a minute of stable playback. Never seek a non-seekable broadcast.
func (b *bufferTuning) liveUpdate(c *Core, s *Snapshot, cfg *config.Store) {
	if !b.manageWait || cfg.HasOverride(config.KeyCachePauseWait) {
		return
	}
	if s.Quality.Stalls > b.liveStalls {
		b.liveStalls = s.Quality.Stalls
		b.stalls = min(3, b.stalls+1)
		b.liveStable = 0
	} else if delta := s.Position - b.last; s.State == model.StatePlaying && !s.Seeking && !s.PausedForCache && delta > 0 && delta <= 5 {
		b.liveStable += delta
		if b.liveStable >= 60 {
			b.stalls = 0
		}
	}
	b.last = s.Position
	if !cfg.Bool(config.KeyAdaptiveBuffer) || !cfg.Bool(config.KeyEnableCache) {
		b.stalls = 0
	}
	wait := [...]float64{1, 2, 4, 6}[b.stalls]
	if wait != b.applied && c.canTune("cache-pause-wait") && c.MPV.SetString("file-local-options/cache-pause-wait", number(wait)) == nil {
		b.applied = wait
	}
	s.Quality.Recovery = b.applied
}

func (b *bufferTuning) adjustReadAhead(c *Core, s *Snapshot, cfg *config.Store, cache networkCache) {
	ahead := max(0, cfg.Int(config.KeySecPrefech))
	// Preserve existing custom time caps until the user sets a pause target.
	if s.State == model.StatePaused && (cfg.HasOverride(config.KeyPausedReadAhead) || !cfg.HasOverride(config.KeySecPrefech)) {
		ahead = max(ahead, min(86400, cfg.Int(config.KeyPausedReadAhead)))
	}
	if s.Quality.AtRisk && cfg.Bool(config.KeyAdaptiveBuffer) && !cfg.HasOverride(config.KeySecPrefech) {
		ahead = max(ahead, 450)
	}
	if b.manageAhead && b.ahead != ahead && c.canTune("cache-secs") && c.MPV.SetString("file-local-options/cache-secs", strconv.Itoa(ahead)) == nil {
		// Increasing cache-secs doesn't restart a demuxer that is already
		// idle. Ask for the same video frame once if we need more data.
		if ahead > b.ahead && cache.idle && !cache.eof && s.CacheDuration+1 < float64(ahead) {
			c.wakePausedVideo(s)
		}
		b.ahead = ahead
	}
	if b.manageAhead {
		s.Quality.TargetSeconds = b.ahead
	}
	// mpv specifies rewind in bytes. Round up and avoid resetting it on
	// every VBR sample. Leave the native default for an unknown media rate.
	if !b.manageBack {
		return
	}
	seconds := int64(max(0, min(600, cfg.Int(config.KeyRewindSeconds))))
	if s.Quality.Consumption <= 0 && seconds > 0 {
		return
	}
	bytesPerSec := int64(float64(s.Quality.Consumption) / max(.1, s.Speed))
	maxBackMiB := int64(512)
	if platform.IsMobile() {
		maxBackMiB = mobileDemuxBackMiB
	}
	back := min((seconds*bytesPerSec+(1<<20)-1)>>20, maxBackMiB)
	if limit := cfg.Int(config.KeyDefaultCacheSize) / 1024; limit > 0 {
		back = min(back, int64(limit))
	}
	if back == b.back || b.back > 0 && back > 0 && back > b.back*3/4 && back < b.back*5/4 {
		return
	}
	if c.canTune("demuxer-max-back-bytes") && c.MPV.SetString("file-local-options/demuxer-max-back-bytes", strconv.FormatInt(back, 10)+"MiB") == nil {
		b.back = back
	}
}

func (c *Core) wakePausedVideo(s *Snapshot) {
	// With audio alone, reinitializing the output while paused can
	// subtract the old device latency from the playback clock.
	if s.IsAudioOnly != model.MediaNotAudio || s.State != model.StatePaused || !s.CanSeek() ||
		s.Seeking || s.Position <= 0 || s.CacheDuration <= 0 || s.Position+s.CacheDuration+1 >= s.Duration {
		return
	}
	if paused, err := c.MPV.GetFlag("pause"); err != nil || !paused {
		return
	}
	pos, err := c.MPV.GetDouble("time-pos")
	if err != nil || pos <= 0 {
		return
	}
	if current := c.Info.published(); current.PlaybackGeneration == s.PlaybackGeneration &&
		current.State == model.StatePaused && !current.Seeking && current.Position == s.Position {
		_ = c.MPV.Command("seek", number(pos), "absolute+exact")
	}
}
