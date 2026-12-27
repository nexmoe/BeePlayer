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
	mu          sync.Mutex
	entry       model.HistoryEntry
	playlistKey string
	lastSaved   time.Time
	paused      bool
	closed      bool
	tracked     *TrackedMedia
	watched     bool
}

func (c *Core) historyStore() *config.HistoryStore {
	if c.manager == nil || !c.manager.Deps.Config.Bool(config.KeyRecordPlaybackHistory) {
		return nil
	}
	return c.manager.Deps.History
}

func (c *Core) recordLoadedFile(location string, paused bool) *TrackedMedia {
	store := c.historyStore()
	c.behavior.openMu.Lock()
	identity := mediaIdentity(location)
	automatic := !c.behavior.manual[identity]
	c.behavior.openMu.Unlock()
	tracked := c.takePendingMedia(identity)
	if store == nil && tracked == nil {
		return nil
	}
	h := &c.history
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed {
		if tracked != nil {
			tracked.Close()
		}
		return nil
	}
	h.tracked = tracked
	h.playlistKey = location
	entryURL := location
	if tracked != nil && tracked.URL != "" {
		entryURL = tracked.URL
		if tracked.PlaylistKey != "" {
			h.playlistKey = tracked.PlaylistKey
		}
	}
	h.entry = model.HistoryEntry{
		URL:                   entryURL,
		Date:                  time.Now(),
		IsNetwork:             localPath(entryURL) == "",
		AutomaticPlaylistItem: automatic,
	}
	h.paused, h.watched = paused, false
	h.lastSaved = time.Time{}
	if seconds, err := c.MPV.GetDouble("duration"); err == nil {
		h.entry.Duration, _ = historyTime(seconds)
	}
	if seconds, err := c.MPV.GetDouble("time-pos"); err == nil {
		h.entry.Progress, _ = historyTime(seconds)
	}
	if tracked != nil && tracked.Resume > h.entry.Progress.Seconds() {
		h.entry.Progress = time.Duration(tracked.Resume * float64(time.Second))
	}
	h.save(store, false, false)
	return tracked
}

func (c *Core) recordHistoryProperty(name string, value any) {
	switch name {
	case "duration", "time-pos", "pause", "eof-reached":
	default:
		return
	}
	store := c.historyStore()
	h := &c.history
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.entry.URL == "" {
		return
	}
	switch name {
	case "eof-reached":
		if reached, _ := value.(bool); reached && h.tracked != nil && !h.watched {
			h.watched = true
			h.entry.Progress = max(h.entry.Progress, h.entry.Duration)
			h.save(store, true, false)
		}
	case "duration":
		if duration, ok := historyTime(value); ok && duration != h.entry.Duration {
			h.entry.Duration = duration
			h.save(store, false, false)
		}
	case "time-pos":
		if position, ok := historyTime(value); ok {
			h.entry.Progress = position
			if h.paused || time.Since(h.lastSaved) >= historyCheckpointInterval {
				h.save(store, false, false)
			}
		}
	case "pause":
		if paused, ok := value.(bool); ok {
			h.paused = paused
			if paused {
				h.save(store, false, false)
			}
		}
	}
}

func (c *Core) markCurrentHistoryWatched() {
	store := c.historyStore()
	h := &c.history
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.entry.URL == "" || h.watched {
		return
	}
	h.watched = true
	if h.entry.Duration > 0 {
		h.entry.Progress = max(h.entry.Progress, h.entry.Duration)
	}
	h.save(store, true, false)
}

func (c *Core) finishHistoryFile(shuttingDown bool) {
	c.finishHistoryFileWithReason(shuttingDown, false)
}

func (c *Core) finishHistoryFileWithReason(shuttingDown, completedEOF bool) bool {
	h := &c.history
	h.mu.Lock()
	defer h.mu.Unlock()
	offline := h.tracked != nil && h.tracked.OfflineCopy
	if h.entry.URL != "" {
		if completedEOF && h.entry.Duration > 0 {
			h.entry.Progress = h.entry.Duration
		}
		h.save(c.historyStore(), completedEOF || h.watched, true)
		if h.tracked != nil {
			h.tracked.Close()
			h.tracked = nil
		}
		h.playlistKey = ""
		h.entry = model.HistoryEntry{}
	}
	h.closed = h.closed || shuttingDown
	return offline
}

func (h *playbackHistory) save(store *config.HistoryStore, watched, final bool) {
	if h.tracked != nil {
		if h.tracked.Progress != nil {
			h.tracked.Progress(TrackedProgress{Position: h.entry.Progress.Seconds(), Duration: h.entry.Duration.Seconds(),
				Paused: h.paused, Watched: watched, Final: final})
		}
		h.lastSaved = time.Now()
		return
	}
	if store == nil {
		return
	}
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
