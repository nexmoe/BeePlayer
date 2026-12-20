package player

import (
	"math"
	"sync"
	"time"

	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/model"
)

const historyCheckpointInterval = 5 * time.Second

// playbackHistory keeps progress tied to the loaded file. CurrentURL can
// already point at the next file by the time mpv reports the previous file ended.
type playbackHistory struct {
	mu        sync.Mutex
	entry     model.HistoryEntry
	lastSaved time.Time
	paused    bool
	closed    bool
}

func (c *Core) historyStore() *config.HistoryStore {
	if c.manager == nil || !c.manager.Deps.Config.Bool(config.KeyRecordPlaybackHistory) {
		return nil
	}
	return c.manager.Deps.History
}

func (c *Core) recordLoadedFile(location string, paused bool) {
	store := c.historyStore()
	if store == nil {
		return
	}
	c.behavior.openMu.Lock()
	automatic := !c.behavior.manual[mediaIdentity(location)]
	c.behavior.openMu.Unlock()
	h := &c.history
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed {
		return
	}
	h.entry = model.HistoryEntry{
		URL:                   location,
		Date:                  time.Now(),
		IsNetwork:             localPath(location) == "",
		AutomaticPlaylistItem: automatic,
	}
	h.paused = paused
	h.lastSaved = time.Time{}
	if seconds, err := c.MPV.GetDouble("duration"); err == nil {
		h.entry.Duration, _ = historyTime(seconds)
	}
	if seconds, err := c.MPV.GetDouble("time-pos"); err == nil {
		h.entry.Progress, _ = historyTime(seconds)
	}
	h.save(store)
}

func (c *Core) recordHistoryProperty(name string, value any) {
	switch name {
	case "duration", "time-pos", "pause":
	default:
		return
	}
	store := c.historyStore()
	if store == nil {
		return
	}
	h := &c.history
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.entry.URL == "" {
		return
	}
	switch name {
	case "duration":
		if duration, ok := historyTime(value); ok && duration != h.entry.Duration {
			h.entry.Duration = duration
			h.save(store)
		}
	case "time-pos":
		if position, ok := historyTime(value); ok {
			h.entry.Progress = position
			if h.paused || time.Since(h.lastSaved) >= historyCheckpointInterval {
				h.save(store)
			}
		}
	case "pause":
		if paused, ok := value.(bool); ok {
			h.paused = paused
			if paused {
				h.save(store)
			}
		}
	}
}

func (c *Core) finishHistoryFile(shuttingDown bool) {
	c.finishHistoryFileWithReason(shuttingDown, false)
}

func (c *Core) finishHistoryFileWithReason(shuttingDown, completedEOF bool) {
	h := &c.history
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.entry.URL != "" {
		if completedEOF && h.entry.Duration > 0 {
			h.entry.Progress = h.entry.Duration
		}
		if store := c.historyStore(); store != nil {
			h.save(store)
		}
		h.entry = model.HistoryEntry{}
	}
	h.closed = h.closed || shuttingDown
}

func (h *playbackHistory) save(store *config.HistoryStore) {
	var err error
	if h.lastSaved.IsZero() {
		err = store.Add(h.entry)
	} else {
		err = store.UpdateProgress(h.entry)
	}
	if err == nil {
		h.lastSaved = time.Now()
	}
}

func historyTime(value any) (time.Duration, bool) {
	seconds, ok := value.(float64)
	if !ok || math.IsNaN(seconds) || seconds < 0 || seconds >= float64(math.MaxInt64)/float64(time.Second) {
		return 0, false
	}
	return time.Duration(seconds * float64(time.Second)), true
}
