package player

import (
	"math"
	"sync"
	"time"

	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/logger"
)

const playbackSaveDelay = 200 * time.Millisecond
const playbackMemoryHook = "beeplayer:playback-memory"

var playbackPreferenceKeys = map[string]config.Key{
	"volume": config.KeyRememberedVolume,
	"mute":   config.KeyRememberedMuted,
	"speed":  config.KeyRememberedSpeed,
}

// Windows that share a Store also share the newest values, even before the
// debounce expires. Only changed properties are queued, so closing an older
// window cannot replace the settings picked in another window.
var playbackWrites = struct {
	sync.Mutex
	pending map[*config.Store]*playbackWrite
}{pending: make(map[*config.Store]*playbackWrite)}

type playbackWrite struct {
	values map[config.Key]any
	timer  *time.Timer
}

type playbackMemory struct {
	mu              sync.Mutex
	last            map[string]any // non-nil only between playback initialization and shutdown
	transition      bool
	tempSpeedActive bool
	tempSavedSpeed  float64
	tempWasPaused   bool
}

func maxPlaybackVolume(cfg *config.Store) float64 {
	if cfg == nil {
		return 100
	}
	return math.Max(0, float64(cfg.Int(config.KeyMaxVolume)))
}

func rememberedPlayback(cfg *config.Store) (volume float64, muted bool, speed float64) {
	volume, speed = 100, 1
	if cfg == nil {
		return
	}
	playbackWrites.Lock()
	defer playbackWrites.Unlock()
	_ = cfg.JSON(config.KeyRememberedVolume, &volume)
	_ = cfg.JSON(config.KeyRememberedSpeed, &speed)
	muted = cfg.Bool(config.KeyRememberedMuted)
	if pending := playbackWrites.pending[cfg]; pending != nil {
		if value, ok := pending.values[config.KeyRememberedVolume].(float64); ok {
			volume = value
		}
		if value, ok := pending.values[config.KeyRememberedMuted].(bool); ok {
			muted = value
		}
		if value, ok := pending.values[config.KeyRememberedSpeed].(float64); ok {
			speed = value
		}
	}
	volume = math.Max(0, math.Min(maxPlaybackVolume(cfg), volume))
	if speed <= 0 || math.IsNaN(speed) || math.IsInf(speed, 0) {
		speed = 1
	}
	speed = math.Max(0.25, math.Min(16, speed))
	return
}

func initialPlaybackVolume(cfg *config.Store, remembered float64) float64 {
	if cfg != nil && cfg.Bool(config.KeyEnableInitialVolume) {
		return float64(cfg.Int(config.KeyInitialVolume))
	}
	return remembered
}

func (c *Core) playbackMemoryOptions(options map[string]string) {
	_, muted, speed := rememberedPlayback(c.deps.Config)
	options["mute"], options["speed"] = mpvFlag(muted), number(speed)
}

func (c *Core) initializePlaybackMemory() {
	m := &c.memory
	m.mu.Lock()
	m.last = make(map[string]any)
	for name := range playbackPreferenceKeys {
		if value := c.readPlaybackProperty(name); value != nil {
			m.last[name] = value
		}
	}
	volume, hasVolume := m.last["volume"].(float64)
	muted, hasMuted := m.last["mute"].(bool)
	speed, hasSpeed := m.last["speed"].(float64)
	m.mu.Unlock()

	c.Info.Update(func(s *Snapshot) {
		if hasVolume {
			s.Volume = volume
		}
		if hasMuted {
			s.Muted = muted
		}
		if hasSpeed {
			s.Speed = speed
		}
	})
}

func (c *Core) readPlaybackProperty(name string) any {
	if name == "mute" {
		if value, err := c.MPV.GetFlag(name); err == nil {
			return value
		}
	} else if value, err := c.MPV.GetDouble(name); err == nil && !math.IsNaN(value) && !math.IsInf(value, 0) && (name != "speed" || value > 0) {
		return value
	}
	return nil
}

func (c *Core) changePlaybackProperty(name string, change func() error) error {
	m := &c.memory
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := change(); err != nil {
		return err
	}
	c.capturePlaybackProperty(name)
	return nil
}

func (c *Core) observePlaybackProperty(name string, value any) any {
	if _, tracked := playbackPreferenceKeys[name]; !tracked || value == nil || c.deps.Config == nil {
		return value
	}
	m := &c.memory
	m.mu.Lock()
	defer m.mu.Unlock()
	if name == "speed" && m.tempSpeedActive {
		if live := c.readPlaybackProperty(name); live != nil {
			return live
		}
		return value
	}
	// A queued notification can refer to a value older than the one just
	// written by a slider. Read the live property before scheduling a save.
	if !m.transition {
		c.capturePlaybackProperty(name)
	}
	return m.last[name]
}

// capturePlaybackProperty requires the core's playback memory lock.
func (c *Core) capturePlaybackProperty(name string) {
	if name == "speed" && c.memory.tempSpeedActive {
		return
	}
	cfg, last := c.deps.Config, c.memory.last
	if cfg == nil || last == nil {
		return
	}
	value := c.readPlaybackProperty(name)
	previous, known := last[name]
	if value == nil || value == previous {
		return
	}
	last[name] = value
	if known {
		queuePlaybackWrite(cfg, playbackPreferenceKeys[name], value)
	}
}

func queuePlaybackWrite(cfg *config.Store, key config.Key, value any) {
	playbackWrites.Lock()
	defer playbackWrites.Unlock()
	pending := playbackWrites.pending[cfg]
	if pending == nil {
		pending = &playbackWrite{values: make(map[config.Key]any)}
		playbackWrites.pending[cfg] = pending
	} else if pending.timer != nil {
		pending.timer.Stop()
	}
	pending.values[key] = value
	var timer *time.Timer
	timer = time.AfterFunc(playbackSaveDelay, func() {
		playbackWrites.Lock()
		defer playbackWrites.Unlock()
		if pending.timer == timer {
			flushPlaybackWrite(cfg, pending)
		}
	})
	pending.timer = timer
}

// flushPlaybackWrite requires the shared playback writes lock.
func flushPlaybackWrite(cfg *config.Store, pending *playbackWrite) {
	if pending.timer != nil {
		pending.timer.Stop()
		pending.timer = nil
	}
	for key, value := range pending.values {
		if err := cfg.Set(key, value); err != nil {
			logger.Logf(logger.General, logger.LevelWarning, "Save playback preference %s: %v", key, err)
			continue
		}
		delete(pending.values, key)
	}
	if len(pending.values) == 0 {
		delete(playbackWrites.pending, cfg)
	}
}

func (c *Core) closePlaybackMemory() {
	m := &c.memory
	m.mu.Lock()
	// Catch direct mpv changes whose notifications are still queued.
	if !m.transition {
		for name := range playbackPreferenceKeys {
			c.capturePlaybackProperty(name)
		}
	}
	m.last = nil
	m.mu.Unlock()

	playbackWrites.Lock()
	defer playbackWrites.Unlock()
	if pending := playbackWrites.pending[c.deps.Config]; pending != nil {
		flushPlaybackWrite(c.deps.Config, pending)
	}
}

func (c *Core) bindPlaybackMemory() {
	for name := range playbackPreferenceKeys {
		c.removeWatchLaterOption(name)
	}
	for _, hook := range []string{"on_before_start_file", "on_unload"} {
		c.MPV.AddHook(playbackMemoryHook, hook, 0, func(done func()) {
			defer done()
			c.suspendPlaybackMemory()
		})
	}
	c.MPV.AddHook(playbackMemoryHook, "on_after_end_file", 0, func(done func()) {
		defer done()
		c.restorePlaybackMemory()
	})
}

func (c *Core) removeWatchLaterOption(name string) {
	if err := c.MPV.Command("change-list", "watch-later-options", "remove", name); err != nil {
		logger.Logf(logger.General, logger.LevelWarning, "Remove %s from watch-later options: %v", name, err)
	}
}

// mpv applies legacy watch-later values before on_load and reinstates its
// backups during unload. Keep those file-local changes out of playback memory.
func (c *Core) suspendPlaybackMemory() {
	m := &c.memory
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.transition {
		for name := range playbackPreferenceKeys {
			c.capturePlaybackProperty(name)
		}
	}
	m.transition = true
}

func (c *Core) restorePlaybackMemory() {
	m := &c.memory
	m.mu.Lock()
	defer m.mu.Unlock()
	for name, value := range m.last {
		if name == "speed" && m.tempSpeedActive {
			continue
		}
		if c.readPlaybackProperty(name) == value {
			continue
		}
		switch v := value.(type) {
		case float64:
			_ = c.MPV.SetDouble(name, v)
		case bool:
			_ = c.MPV.SetFlag(name, v)
		}
	}
	m.transition = false
}
