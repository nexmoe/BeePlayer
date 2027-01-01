package player

import (
	"math"
	"sync"
	"time"

	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/model"
)

const historyCheckpointInterval = 5 * time.Second

type pendingHistorySave struct {
	store *config.HistoryStore
	entry model.HistoryEntry
	add   bool
}

// playbackHistory keeps progress tied to the loaded file. CurrentURL can
// already point at the next file by the time mpv reports the previous file ended.
type playbackHistory struct {
	mu          sync.Mutex
	entry       model.HistoryEntry
	playlistKey string
	lastSaved   time.Time
	recorded    bool
	paused      bool
	closed      bool
	tracked     *TrackedMedia
	watched     bool
	live        bool

	saveMu       sync.Mutex
	saveCond     *sync.Cond
	saveStarted  bool
	saveStopping bool
	saveInFlight bool
	pending      []pendingHistorySave
}

func (c *Core) historyStore() *config.HistoryStore {
	if c.manager == nil || !c.manager.Deps.Config.Bool(config.KeyRecordPlaybackHistory) {
		return nil
	}
	return c.manager.Deps.History
}

func (c *Core) beginLoadedFile(location string, paused *bool) *TrackedMedia {
	store := c.historyStore()
	c.behavior.openMu.Lock()
	identity := mediaIdentity(location)
	automatic := !c.behavior.manual[identity]
	c.behavior.openMu.Unlock()
	// openURLs publishes the tracked item before releasing openMu.
	tracked := c.takePendingMedia(identity)
	if tracked != nil && tracked.routePaused != nil && *paused != *tracked.routePaused {
		if c.MPV.SetFlag("pause", *tracked.routePaused) == nil {
			*paused = *tracked.routePaused
		}
	}
	live, disabled := c.streamCapabilities(location, tracked)
	if live {
		c.applyShortBuffer()
	}
	c.Info.Update(func(s *Snapshot) {
		s.Live, s.SeekDisabled = live, disabled
		if live && disabled {
			s.Duration = 0
		}
		if live {
			for i := range s.Playlist {
				item := &s.Playlist[i]
				if item.IsCurrent || item.IsPlaying {
					item.Duration, item.Progress, item.Watched = 0, 0, false
				}
			}
		}
	})
	if tracked != nil && (live || disabled) {
		tracked.Resume = 0
	}
	if store == nil && tracked == nil && !live {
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
	h.entry = model.HistoryEntry{
		URL:                   location,
		Date:                  time.Now(),
		AutomaticPlaylistItem: automatic,
	}
	if tracked != nil {
		if tracked.PlaylistKey != "" {
			h.playlistKey = tracked.PlaylistKey
		}
		if tracked.HistoryURL != "" {
			h.entry.URL = tracked.HistoryURL
		} else if tracked.URL != "" {
			h.entry.URL = tracked.URL
		}
		h.entry.Name = tracked.Title
		if h.entry.Name == "" {
			h.entry.Name = tracked.HistoryName
		}
		h.entry.SourceName = tracked.HistorySource
	}
	h.entry.IsNetwork = localPath(h.entry.URL) == ""
	h.paused, h.watched = *paused, false
	h.live = live
	h.lastSaved = time.Time{}
	h.recorded = false
	if live {
		// Keep one recent entry without persisting a moving timestamp or an EOF.
		h.save(store, false, false)
		return tracked
	}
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
	if h.entry.URL == "" || h.live {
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
	if h.entry.URL == "" || h.watched || h.live {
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
	offline := h.tracked != nil && h.tracked.OfflineCopy
	if h.entry.URL != "" {
		if completedEOF && h.entry.Duration > 0 {
			h.entry.Progress = h.entry.Duration
		}
		if !h.live {
			h.save(c.historyStore(), completedEOF || h.watched, true)
		}
		if h.tracked != nil {
			h.tracked.Close()
			h.tracked = nil
		}
		h.playlistKey = ""
		h.live = false
		h.entry = model.HistoryEntry{}
	}
	h.closed = h.closed || shuttingDown
	h.mu.Unlock()
	h.drainSaves(shuttingDown)
	return offline
}

func (h *playbackHistory) save(store *config.HistoryStore, watched, final bool) {
	if h.tracked != nil && h.tracked.Progress != nil {
		h.tracked.Progress(TrackedProgress{Live: h.live, Position: h.entry.Progress.Seconds(), Duration: h.entry.Duration.Seconds(),
			Paused: h.paused, Watched: watched, Final: final, Started: h.lastSaved.IsZero(), RecordedAt: time.Now()})
		h.lastSaved = time.Now()
	}
	if store == nil || (h.tracked != nil && h.tracked.Loopback && h.tracked.HistoryURL == "") {
		return
	}
	if !h.recorded {
		var aliases []string
		if h.tracked != nil {
			aliases = h.tracked.HistoryAliases
		}
		if err := store.Add(h.entry, aliases...); err == nil {
			h.recorded = true
			h.lastSaved = time.Now()
		}
		return
	}
	// Persist periodic and final UpdateProgress writes asynchronously so disk
	// fsync never blocks mpv's event dispatch goroutine. finishHistoryFile
	// drains the queue before returning so final checkpoints stay synchronous.
	h.enqueueSave(pendingHistorySave{store: store, entry: h.entry})
	h.lastSaved = time.Now()
}

func (h *playbackHistory) enqueueSave(item pendingHistorySave) {
	h.saveMu.Lock()
	if h.saveCond == nil {
		h.saveCond = sync.NewCond(&h.saveMu)
	}
	if !h.saveStarted {
		h.saveStarted = true
		h.saveStopping = false
		go h.runSaveWorker()
	}
	if n := len(h.pending); n > 0 {
		last := &h.pending[n-1]
		if last.store == item.store && last.entry.URL == item.entry.URL && last.entry.Date.Equal(item.entry.Date) && !last.add && !item.add {
			last.entry = item.entry
			h.saveCond.Signal()
			h.saveMu.Unlock()
			return
		}
	}
	h.pending = append(h.pending, item)
	h.saveCond.Signal()
	h.saveMu.Unlock()
}

func (h *playbackHistory) runSaveWorker() {
	for {
		h.saveMu.Lock()
		for len(h.pending) == 0 && !h.saveStopping {
			h.saveCond.Wait()
		}
		if len(h.pending) == 0 && h.saveStopping {
			h.saveStarted = false
			h.saveCond.Broadcast()
			h.saveMu.Unlock()
			return
		}
		item := h.pending[0]
		copy(h.pending, h.pending[1:])
		h.pending[len(h.pending)-1] = pendingHistorySave{}
		h.pending = h.pending[:len(h.pending)-1]
		h.saveInFlight = true
		h.saveMu.Unlock()

		if item.add {
			_ = item.store.Add(item.entry)
		} else {
			_ = item.store.UpdateProgress(item.entry)
		}

		h.saveMu.Lock()
		h.saveInFlight = false
		if len(h.pending) == 0 {
			h.saveCond.Broadcast()
		}
		h.saveMu.Unlock()
	}
}

func (h *playbackHistory) drainSaves(shutdown bool) {
	h.saveMu.Lock()
	defer h.saveMu.Unlock()
	if !h.saveStarted && len(h.pending) == 0 && !h.saveInFlight {
		return
	}
	if shutdown {
		h.saveStopping = true
		h.saveCond.Broadcast()
	}
	for len(h.pending) > 0 || h.saveInFlight || (shutdown && h.saveStarted) {
		h.saveCond.Wait()
	}
}

func historyTime(value any) (time.Duration, bool) {
	seconds, ok := value.(float64)
	if !ok || math.IsNaN(seconds) || seconds < 0 || seconds >= float64(math.MaxInt64)/float64(time.Second) {
		return 0, false
	}
	return time.Duration(seconds * float64(time.Second)), true
}

// BackgroundCheckpoint captures the loaded media without copying artwork or
// polling mpv. Library items have a separate progress sink and may have
// short-lived playback URLs, so only their stable library record is updated.
func (c *Core) BackgroundCheckpoint() model.HistoryEntry {
	h := &c.history
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed || h.live || h.entry.URL == "" {
		return model.HistoryEntry{}
	}
	if h.tracked != nil {
		h.save(nil, h.watched, false)
		return model.HistoryEntry{}
	}
	return h.entry
}
