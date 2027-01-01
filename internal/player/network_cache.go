package player

import (
	"strconv"

	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/logger"
	"github.com/nexmoe/BeePlayer/internal/platform"
)

const (
	mobileDemuxForwardMiB = 96
	mobileDemuxBackMiB    = 24
)

// The storage preference is also the disk cache quota. Cap the in-memory
// queue independently on mobile, including when opening the disk cache fails.
func demuxerForwardPreference(kib int, mobile bool) string {
	if mobile && (kib <= 0 || kib > mobileDemuxForwardMiB*1024) {
		kib = mobileDemuxForwardMiB * 1024
	}
	if kib <= 0 {
		return ""
	}
	return strconv.Itoa(kib) + "KiB"
}

// mpv exposes the cache state as a node map. On some libmpv builds the
// individual slash-separated properties are unavailable even during playback.
type networkCache struct {
	bytes, forwardBytes, rate, disk int64
	idle, eof                       bool
}

func (c *Core) readNetworkCache() networkCache {
	node, _ := c.MPV.GetNode("demuxer-cache-state")
	state, _ := node.(map[string]any)
	forward := max(0, nodeInt64(state["fw-bytes"]))
	used := nodeInt64(state["total-bytes"])
	if used <= 0 {
		used = max(forward, nodeInt64(state["bytes"]))
	}
	rate, ok := nodeInt64OK(state["raw-input-rate"])
	if !ok {
		rate, _ = c.MPV.GetInt("cache-speed")
	}
	disk := max(0, nodeInt64(state["file-cache-bytes"]))
	idle, _ := state["idle"].(bool)
	eof, _ := state["eof"].(bool)
	return networkCache{
		bytes: max(0, used) + disk, forwardBytes: forward, rate: c.hls.speed(max(0, rate)),
		disk: disk, idle: idle, eof: eof,
	}
}

// Keep the original budget for local files and short recovery for live
// streams. File-local values disappear when transitioning to the next item.
func (c *Core) applyShortBuffer() {
	p := c.mpvPrefs
	if p == nil || !p.cfg.Bool(config.KeyEnableCache) {
		return
	}
	raw, _ := p.userOptions()
	setDefault := func(name, value string, key config.Key) {
		if _, ok := raw[name]; ok {
			return
		}
		if _, ok := c.deps.PreInitOptions[name]; ok || p.cfg.HasOverride(key) {
			return
		}
		if err := c.MPV.SetString("file-local-options/"+name, value); err != nil {
			logger.Logf(logger.General, logger.LevelWarning, "set %s for local or live media: %v", name, err)
		}
	}
	setDefault("demuxer-max-bytes", demuxerForwardPreference(150*1024, platform.IsMobile()), config.KeyDefaultCacheSize)
	setDefault("cache-secs", "36000", config.KeySecPrefech)
	setDefault("cache-pause-wait", "1", config.KeyCachePauseWait)
	setDefault("cache-pause-initial", "no", config.KeyCachePauseInitial)
}
