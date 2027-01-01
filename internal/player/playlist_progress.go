package player

import (
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/model"
)

type playlistProgressRecord struct {
	progress float64
	duration float64
	watched  bool
	cleared  bool
}

type playlistState struct {
	mu             sync.Mutex
	probed         map[string]*model.VideoInfo
	progress       map[string]playlistProgressRecord
	explicitTitles map[string]string
	seenLocal      map[string]bool
	historyUnsub   func()
}

func isAudioFilename(raw string) bool {
	ext := strings.TrimPrefix(strings.ToLower(filepath.Ext(raw)), ".")
	return ext != "" && slices.Contains(model.AudioExtensions, ext)
}

func isLocalVideoFilename(raw string) bool {
	if raw == "" || localPath(raw) == "" {
		return false
	}
	return !isAudioFilename(raw)
}

func (c *Core) playlistHistoryStore() *config.HistoryStore {
	if c.manager == nil {
		return nil
	}
	return c.manager.Deps.History
}

func (c *Core) bindPlaylistHistorySubscription() {
	store := c.playlistHistoryStore()
	if store == nil {
		return
	}
	unsub := store.Subscribe(func(recentChanged bool) {
		if !recentChanged {
			return
		}
		// Refresh playlist progress when history entries are deleted or cleared externally.
		c.refreshPlaylistProgressFromHistory()
	})
	c.playlistMeta.mu.Lock()
	old := c.playlistMeta.historyUnsub
	c.playlistMeta.historyUnsub = unsub
	c.playlistMeta.mu.Unlock()
	if old != nil {
		old()
	}
}

func (c *Core) unbindPlaylistHistorySubscription() {
	c.playlistMeta.mu.Lock()
	unsub := c.playlistMeta.historyUnsub
	c.playlistMeta.historyUnsub = nil
	c.playlistMeta.mu.Unlock()
	if unsub != nil {
		unsub()
	}
}

func (c *Core) cachePlaylistVideoInfo(path string, info *model.VideoInfo) {
	if path == "" || info == nil {
		return
	}
	id := mediaIdentity(path)
	c.playlistMeta.mu.Lock()
	if c.playlistMeta.probed == nil {
		c.playlistMeta.probed = make(map[string]*model.VideoInfo)
	}
	c.playlistMeta.probed[id] = info
	c.playlistMeta.mu.Unlock()
}

func (c *Core) cachedPlaylistVideoInfo(path string) *model.VideoInfo {
	if path == "" {
		return nil
	}
	id := mediaIdentity(path)
	c.playlistMeta.mu.Lock()
	defer c.playlistMeta.mu.Unlock()
	return c.playlistMeta.probed[id]
}

// recordPlaylistProgress records live or final playback progress for location in Core's
// session cache so playlist items immediately reflect progress without blinking on switch.
func (c *Core) recordPlaylistProgress(location string, pos, dur float64, markWatched bool) {
	if location == "" {
		return
	}
	if math.IsNaN(pos) || math.IsInf(pos, 0) || pos < 0 {
		pos = 0
	}
	if math.IsNaN(dur) || math.IsInf(dur, 0) || dur < 0 {
		dur = 0
	}
	id := mediaIdentity(location)
	c.playlistMeta.mu.Lock()
	if c.playlistMeta.progress == nil {
		c.playlistMeta.progress = make(map[string]playlistProgressRecord)
	}
	rec := c.playlistMeta.progress[id]
	if dur > 0 {
		rec.duration = dur
	} else if rec.duration > 0 {
		dur = rec.duration
	}
	if markWatched {
		rec.watched = true
		if dur > 0 {
			rec.progress = dur
		} else if pos > rec.progress {
			rec.progress = pos
		}
		rec.cleared = false
	} else if pos > 0 {
		rec.progress = pos
		rec.watched = model.IsPlaylistProgressWatched(pos, dur, false)
		rec.cleared = false
	}
	c.playlistMeta.progress[id] = rec
	c.playlistMeta.mu.Unlock()
}

func (c *Core) activePlaylistLocation(snap Snapshot) string {
	c.history.mu.Lock()
	key := c.history.playlistKey
	c.history.mu.Unlock()
	if key != "" {
		return key
	}
	for _, it := range snap.Playlist {
		if it.IsCurrent || it.IsPlaying {
			return it.Filename
		}
	}
	return snap.CurrentURL
}

func (c *Core) playlistHistoryEntry(item model.PlaylistItem) model.HistoryEntry {
	c.history.mu.Lock()
	defer c.history.mu.Unlock()
	if tracked := c.history.tracked; tracked != nil && c.history.entry.URL != "" &&
		(mediaIdentity(c.history.playlistKey) == mediaIdentity(item.Filename) ||
			mediaIdentity(tracked.URL) == mediaIdentity(item.Filename)) {
		return c.history.entry
	}
	return model.HistoryEntry{URL: item.Filename, Name: item.Title, IsNetwork: item.IsNetwork}
}

// flushCurrentPlaylistProgress commits the active snapshot's playback position to both
// Core's in-session cache and snapshot.Playlist so the departing item retains exact progress.
func (c *Core) flushCurrentPlaylistProgress(markWatched bool) {
	snap := c.Info.published()
	if snap.Live {
		return
	}
	loc := c.activePlaylistLocation(*snap)
	if loc == "" {
		return
	}
	pos := snap.Position
	dur := snap.Duration
	if dur <= 0 {
		id := mediaIdentity(loc)
		for _, it := range snap.Playlist {
			if mediaIdentity(it.Filename) == id && it.Duration > 0 {
				dur = it.Duration
				break
			}
		}
	}
	if !markWatched && pos <= 0 {
		return
	}
	c.recordPlaylistProgress(loc, pos, dur, markWatched)
	c.syncPlaylistProgressToSnapshot(loc)
}

func (c *Core) syncPlaylistProgressToSnapshot(location string) {
	if location == "" {
		return
	}
	id := mediaIdentity(location)
	c.playlistMeta.mu.Lock()
	rec, ok := c.playlistMeta.progress[id]
	c.playlistMeta.mu.Unlock()
	if !ok {
		return
	}
	c.Info.updateScalars(true, func(s *Snapshot) {
		s.Playlist = slices.Clone(s.Playlist)
		for i := range s.Playlist {
			if mediaIdentity(s.Playlist[i].Filename) != id {
				continue
			}
			if rec.duration > 0 && s.Playlist[i].Duration <= 0 {
				s.Playlist[i].Duration = rec.duration
			}
			s.Playlist[i].Progress = rec.progress
			s.Playlist[i].Watched = rec.watched
		}
	})
}

func (c *Core) historyProgressMap() map[string]model.HistoryEntry {
	store := c.playlistHistoryStore()
	if store == nil {
		return nil
	}
	entries := store.Entries()
	if len(entries) == 0 {
		return nil
	}
	out := make(map[string]model.HistoryEntry, len(entries))
	for _, e := range entries {
		id := mediaIdentity(e.URL)
		if _, exists := out[id]; !exists {
			out[id] = e
		}
	}
	return out
}

func (c *Core) refreshPlaylistProgressFromHistory() {
	histMap := c.historyProgressMap()
	c.playlistMeta.mu.Lock()
	// Clear session entries that were wiped externally from history so UI reflects HistoryStore.Clear().
	if len(histMap) == 0 {
		for k, rec := range c.playlistMeta.progress {
			rec.progress = 0
			rec.watched = false
			rec.cleared = true
			c.playlistMeta.progress[k] = rec
		}
	}
	progressSnap := make(map[string]playlistProgressRecord, len(c.playlistMeta.progress))
	for k, v := range c.playlistMeta.progress {
		progressSnap[k] = v
	}
	c.playlistMeta.mu.Unlock()

	c.Info.updateScalars(true, func(s *Snapshot) {
		s.Playlist = slices.Clone(s.Playlist)
		for i := range s.Playlist {
			id := mediaIdentity(s.Playlist[i].Filename)
			if he, ok := histMap[id]; ok {
				dur := s.Playlist[i].Duration
				if dur <= 0 && he.Duration > 0 {
					dur = he.Duration.Seconds()
					s.Playlist[i].Duration = dur
				}
				prog := he.Progress.Seconds()
				s.Playlist[i].Progress = prog
				s.Playlist[i].Watched = model.IsPlaylistProgressWatched(prog, dur, false)
			} else if rec, ok := progressSnap[id]; ok && !rec.cleared {
				s.Playlist[i].Progress = rec.progress
				s.Playlist[i].Watched = rec.watched
			} else {
				s.Playlist[i].Progress = 0
				s.Playlist[i].Watched = false
			}
		}
	})
}

// enrichPlaylist merges persisted FFprobe metadata, stable titles (preventing local video
// filenames from mutating into container tags upon playback), and recorded playback progress
// into a fresh mpv playlist slice before publishing it to PlaybackInfo.
func (c *Core) enrichPlaylist(items []model.PlaylistItem, prev []model.PlaylistItem) []model.PlaylistItem {
	if len(items) == 0 {
		return items
	}
	histMap := c.historyProgressMap()
	prevByID := make(map[string]model.PlaylistItem, len(prev))
	for _, p := range prev {
		prevByID[mediaIdentity(p.Filename)] = p
	}

	c.trackedPlaylist.mu.Lock()
	trackedItems := make(map[string]TrackedPlaylistItem, len(c.trackedPlaylist.items))
	for k, v := range c.trackedPlaylist.items {
		trackedItems[k] = v
	}
	c.trackedPlaylist.mu.Unlock()

	c.playlistMeta.mu.Lock()
	if c.playlistMeta.explicitTitles == nil {
		c.playlistMeta.explicitTitles = make(map[string]string)
	}
	if c.playlistMeta.seenLocal == nil {
		c.playlistMeta.seenLocal = make(map[string]bool)
	}
	for i := range items {
		it := &items[i]
		id := mediaIdentity(it.Filename)
		isLocalVideo := isLocalVideoFilename(it.Filename)
		trackedItem, hasTracked := trackedItems[id]

		// Preserve explicit titles supplied on the very first unloaded observation
		// (e.g. M3U #EXTINF) or scraped library titles, and never let mpv's late
		// demuxed container title tag replace a local video's stable title.
		if hasTracked {
			if strings.TrimSpace(trackedItem.Title) != "" {
				it.Title = trackedItem.Title
			}
			if strings.TrimSpace(trackedItem.Subtitle) != "" {
				it.Subtitle = trackedItem.Subtitle
			}
			if strings.TrimSpace(trackedItem.ArtworkKey) != "" {
				it.ArtworkKey = trackedItem.ArtworkKey
			}
			it.IsNetwork = trackedItem.IsNetwork
			if it.Duration <= 0 && trackedItem.Duration > 0 {
				it.Duration = trackedItem.Duration
			}
		} else if isLocalVideo {
			if !c.playlistMeta.seenLocal[id] {
				c.playlistMeta.seenLocal[id] = true
				if !it.IsCurrent && !it.IsPlaying && strings.TrimSpace(it.Title) != "" {
					c.playlistMeta.explicitTitles[id] = it.Title
				}
			}
			if exp, ok := c.playlistMeta.explicitTitles[id]; ok {
				it.Title = exp
			} else {
				it.Title = ""
			}
		} else if it.Title == "" {
			if p, ok := prevByID[id]; ok && p.Title != "" {
				it.Title = p.Title
			}
		}
		if !hasTracked {
			if p, ok := prevByID[id]; ok {
				if it.Subtitle == "" {
					it.Subtitle = p.Subtitle
				}
				if it.ArtworkKey == "" {
					it.ArtworkKey = p.ArtworkKey
				}
			}
		}

		// Merge cached FFprobe metadata so Duration & Artist never blink away on track switch.
		if info := c.playlistMeta.probed[id]; info != nil {
			if it.Duration <= 0 && info.Duration > 0 {
				it.Duration = info.Duration.Seconds()
			}
			if it.Artist == "" && info.Artist != "" {
				it.Artist = info.Artist
			}
			// Only fill probed container Title for audio-only files (ID3/Vorbis tags),
			// never overwriting local video filenames.
			if !isLocalVideo && !info.HasVideo && it.Title == "" && info.Title != "" {
				it.Title = info.Title
			}
		}
		if p, ok := prevByID[id]; ok {
			if it.Duration <= 0 && p.Duration > 0 {
				it.Duration = p.Duration
			}
			if it.Artist == "" && p.Artist != "" {
				it.Artist = p.Artist
			}
		}

		// Hydrate playback progress from live session cache first, falling back to persisted history.
		if rec, ok := c.playlistMeta.progress[id]; ok {
			if rec.cleared {
				it.Progress = 0
				it.Watched = false
			} else {
				if it.Duration <= 0 && rec.duration > 0 {
					it.Duration = rec.duration
				}
				it.Progress = rec.progress
				it.Watched = rec.watched || model.IsPlaylistProgressWatched(rec.progress, it.Duration, false)
			}
		} else if he, ok := histMap[id]; ok {
			if it.Duration <= 0 && he.Duration > 0 {
				it.Duration = he.Duration.Seconds()
			}
			prog := he.Progress.Seconds()
			it.Progress = prog
			it.Watched = model.IsPlaylistProgressWatched(prog, it.Duration, false)
		} else if p, ok := prevByID[id]; ok {
			it.Progress = p.Progress
			it.Watched = p.Watched
		}
	}
	c.playlistMeta.mu.Unlock()
	return items
}

// ResetPlaylistItemProgress clears recorded playback progress and watched state for item i,
// persisting the reset to HistoryStore and removing any mpv watch-later resume file.
func (c *Core) ResetPlaylistItemProgress(index int) {
	snap := c.Info.published()
	if index < 0 || index >= len(snap.Playlist) {
		return
	}
	item := snap.Playlist[index]
	id := mediaIdentity(item.Filename)

	c.playlistMeta.mu.Lock()
	if c.playlistMeta.progress == nil {
		c.playlistMeta.progress = make(map[string]playlistProgressRecord)
	}
	c.playlistMeta.progress[id] = playlistProgressRecord{
		duration: item.Duration,
		cleared:  true,
	}
	c.playlistMeta.mu.Unlock()

	c.Info.updateScalars(true, func(s *Snapshot) {
		s.Playlist = slices.Clone(s.Playlist)
		if index >= 0 && index < len(s.Playlist) && mediaIdentity(s.Playlist[index].Filename) == id {
			s.Playlist[index].Progress = 0
			s.Playlist[index].Watched = false
		}
	})

	if store := c.playlistHistoryStore(); store != nil {
		historyID := mediaIdentity(c.playlistHistoryEntry(item).URL)
		for _, e := range store.Entries() {
			if mediaIdentity(e.URL) == historyID {
				e.Progress = 0
				_ = store.UpdateProgress(e)
				break
			}
		}
	}
	if c.manager != nil && c.manager.Deps.WatchLaterDir != "" {
		hash := InspectorWatchLaterHash(item.Filename, item.IsNetwork)
		if hash != "" {
			_ = os.Remove(filepath.Join(c.manager.Deps.WatchLaterDir, hash))
		}
	}
}

// MarkPlaylistItemWatched marks playlist item i as completely watched in both session
// state and HistoryStore.
func (c *Core) MarkPlaylistItemWatched(index int) {
	snap := c.Info.published()
	if index < 0 || index >= len(snap.Playlist) {
		return
	}
	item := snap.Playlist[index]
	dur := item.Duration
	if (item.IsCurrent || item.IsPlaying) && snap.Duration > 0 {
		dur = snap.Duration
	}
	id := mediaIdentity(item.Filename)

	c.playlistMeta.mu.Lock()
	if c.playlistMeta.progress == nil {
		c.playlistMeta.progress = make(map[string]playlistProgressRecord)
	}
	c.playlistMeta.progress[id] = playlistProgressRecord{
		progress: dur,
		duration: dur,
		watched:  true,
	}
	c.playlistMeta.mu.Unlock()

	c.Info.updateScalars(true, func(s *Snapshot) {
		s.Playlist = slices.Clone(s.Playlist)
		if index >= 0 && index < len(s.Playlist) && mediaIdentity(s.Playlist[index].Filename) == id {
			if dur > 0 {
				s.Playlist[index].Duration = dur
				s.Playlist[index].Progress = dur
			}
			s.Playlist[index].Watched = true
		}
	})

	if store := c.historyStore(); store != nil {
		entry := c.playlistHistoryEntry(item)
		historyID := mediaIdentity(entry.URL)
		var matched bool
		for _, e := range store.Entries() {
			if mediaIdentity(e.URL) == historyID {
				if dur > 0 {
					e.Duration = time.Duration(dur * float64(time.Second))
					e.Progress = e.Duration
				}
				_ = store.UpdateProgress(e)
				matched = true
				break
			}
		}
		if !matched && dur > 0 {
			entry.Date = time.Now()
			entry.Duration = time.Duration(dur * float64(time.Second))
			entry.Progress = entry.Duration
			_ = store.Add(entry)
		}
	}
}
