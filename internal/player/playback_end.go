package player

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"

	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/logger"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/mpv"
)

// mpv_end_file_reason values from libmpv's client API.
const (
	endFileEOF   = 0
	endFileError = 4
)

type loadedMedia struct {
	path    string
	info    os.FileInfo
	entryID int64
}

func captureLoadedMedia(location string) loadedMedia {
	path := localPath(location)
	if path == "" {
		return loadedMedia{}
	}
	path, err := filepath.Abs(path)
	if err != nil {
		return loadedMedia{}
	}
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() {
		return loadedMedia{}
	}
	return loadedMedia{path: path, info: info}
}

// Hold mpv between files until the ordered event dispatcher has processed
// END_FILE. mpv can then advance normally or honor a user-selected stop.
func (c *Core) bindPlaybackEnd() {
	c.MPV.AddHook("playback-end", "on_preloaded", 0, func(done func()) {
		defer done()
		// The path property may already be gone when FILE_LOADED is dispatched
		// for very short media. Capture the file while the demuxer is ready.
		path, _ := c.MPV.GetString("path")
		media := captureLoadedMedia(path)
		if media.info != nil {
			if pos, err := c.MPV.GetInt("playlist-pos"); err == nil && pos >= 0 {
				media.entryID, _ = c.MPV.GetInt(fmt.Sprintf("playlist/%d/id", pos))
			}
		}
		c.loadedMediaMu.Lock()
		c.loadedMedia = media
		c.loadedMediaMu.Unlock()
	})
	id := c.MPV.AddHook("playback-end", "on_after_end_file", 0, func(done func()) {
		select {
		case c.endFileContinue <- done:
		case <-c.playbackHooksDone:
			done()
		}
	})
	c.endFileHook.Store(id)
}

func (c *Core) handlePlaybackEnd(e mpv.Event, offline bool, failure PlaybackFailure) {
	c.loadedMediaMu.Lock()
	media := c.loadedMedia
	c.loadedMedia = loadedMedia{}
	c.loadedMediaMu.Unlock()
	cfg := c.deps.Config
	switch e.Reason {
	case endFileError:
		policy := cfg.String(config.KeyOnPlaybackError)
		if failure.sourcePinned && failure.Network {
			policy = config.PlaybackErrorShow
		}
		switch policy {
		case config.PlaybackErrorSkip:
			// mpv advances once when the failed entry is released.
		case config.PlaybackErrorClose:
			_ = c.MPV.Command("stop", "keep-playlist")
			c.requestPlaybackClose()
		case config.PlaybackErrorIgnore:
			_ = c.MPV.Command("stop", "keep-playlist")
		default:
			_ = c.MPV.Command("stop", "keep-playlist")
			c.Info.Update(func(s *Snapshot) {
				if s.State == model.StateIdle {
					s.PlaybackFailure = &failure
				}
			})
		}
	case endFileEOF:
		if !offline && cfg.Bool(config.KeyTrashFileOnFinish) && e.PlaylistEntryID != 0 && e.PlaylistEntryID == media.entryID {
			c.trashFinishedMedia(media)
		}
		if !cfg.Bool(config.KeyPlaylistAutoPlayNext) {
			_ = c.MPV.Command("stop", "keep-playlist")
		} else {
			pos, posErr := c.MPV.GetInt("playlist-pos")
			count, countErr := c.MPV.GetInt("playlist-count")
			loop, _ := c.MPV.GetString("loop-playlist")
			if (posErr == nil && countErr == nil && pos+1 < count) ||
				(loop != "" && loop != "no" && loop != "0" && loop != "1") {
				return
			}
		}
		if !cfg.Bool(config.KeyKeepOpenOnFileEnd) {
			c.requestPlaybackClose()
		}
	}
}

// PlaybackFailure remains visible while the failed item is idle.
type PlaybackFailure struct {
	Title        string
	Network      bool
	sourcePinned bool
	entryID      int64
}

func (f *PlaybackFailure) CanRetry() bool {
	return f != nil && f.entryID != 0
}

func (c *Core) capturePlaybackFailure(id int64) PlaybackFailure {
	snap := c.Info.Snapshot()
	failure := PlaybackFailure{Title: snap.Title, Network: snap.IsNetworkResource}
	node, _ := c.MPV.GetNode("playlist")
	_, filename, found := mpv.FindPlaylistEntry(node, id)
	if found {
		failure.entryID = id
		if item, ok := c.trackedItemForKey(filename); ok {
			failure.Network = failure.Network || item.IsNetwork
			failure.sourcePinned = item.SourcePinned != nil && item.SourcePinned()
		}
		if title := c.trackedTitle(filename); title != "" {
			failure.Title = title
		} else if name := mediaFilename(filename); name != "" {
			failure.Title = name
		}
	}
	c.history.mu.Lock()
	if media := c.history.tracked; media != nil {
		failure.sourcePinned = failure.sourcePinned || media.SourcePinned
	}
	c.history.mu.Unlock()
	c.pendingMediaMu.Lock()
	if media := c.pendingMedia; media != nil && ((found && (media.URL == filename || media.PlaylistKey == filename)) || (!found && media.URL == snap.CurrentURL)) {
		failure.sourcePinned = failure.sourcePinned || media.SourcePinned
		failure.Network = failure.Network || localPath(media.URL) == ""
	}
	c.pendingMediaMu.Unlock()
	return failure
}

// RetryPlaybackFailure plays the same playlist entry, even if it moved since
// failing. Tracked episodes resolve through the normal on_load hook again.
func (c *Core) RetryPlaybackFailure(failure *PlaybackFailure) error {
	c.behavior.openMu.Lock()
	defer c.behavior.openMu.Unlock()
	snap := c.Info.Snapshot()
	if !failure.CanRetry() || snap.PlaybackFailure != failure || snap.State != model.StateIdle || c.MPV == nil {
		return os.ErrNotExist
	}
	node, err := c.MPV.GetNode("playlist")
	if err != nil {
		return err
	}
	index, filename, ok := mpv.FindPlaylistEntry(node, failure.entryID)
	if !ok {
		return os.ErrNotExist
	}
	if _, tracked := c.trackedItemForKey(filename); tracked {
		c.trackedPlaylist.mu.Lock()
		c.trackedPlaylist.retryID = failure.entryID
		c.trackedPlaylist.mu.Unlock()
	}
	if err := c.MPV.Command("playlist-play-index", stringInt(index)); err != nil {
		c.trackedPlaylist.mu.Lock()
		c.trackedPlaylist.retryID = 0
		c.trackedPlaylist.mu.Unlock()
		return err
	}
	return nil
}

func (c *Core) hasNextPlaylistItem() bool {
	if c.MPV != nil {
		pos, posErr := c.MPV.GetInt("playlist-pos")
		count, countErr := c.MPV.GetInt("playlist-count")
		loop, _ := c.MPV.GetString("loop-playlist")
		if posErr == nil && countErr == nil && count > 0 {
			if pos >= 0 && pos+1 < count {
				return true
			}
			return count > 1 && loop != "" && loop != "no" && loop != "0" && loop != "1"
		}
	}
	snap := c.Info.Snapshot()
	return snapshotHasNextPlaylistItem(&snap)
}

func snapshotHasNextPlaylistItem(s *Snapshot) bool {
	if s == nil || len(s.Playlist) <= 1 {
		return false
	}
	idx := s.CurrentPlaylistIndex
	if idx < 0 || idx >= len(s.Playlist) {
		for i, it := range s.Playlist {
			if it.IsCurrent || it.IsPlaying {
				idx = i
				break
			}
		}
	}
	return (idx >= 0 && idx+1 < len(s.Playlist)) || s.PlaylistLoop
}

func (c *Core) shouldAutoPlayNext() bool {
	return c.deps.Config != nil && c.deps.Config.Bool(config.KeyPlaylistAutoPlayNext) && c.hasNextPlaylistItem()
}

func (c *Core) handlePausedAtEOF() {
	if c.MPV == nil || !c.shouldAutoPlayNext() {
		return
	}
	c.markCurrentHistoryWatched()
	c.flushCurrentPlaylistProgress(true)
	_ = c.MPV.PlaylistNext()
}

func (c *Core) requestPlaybackClose() {
	if c.manager != nil && c.manager.Deps.OnPlaybackClose != nil {
		c.manager.Deps.OnPlaybackClose(c)
	}
}

func (c *Core) trashFinishedMedia(media loadedMedia) {
	if media.info == nil || c.manager == nil || c.manager.Deps.Extras == nil {
		return
	}
	info, err := os.Lstat(media.path)
	if err != nil || !info.Mode().IsRegular() || !os.SameFile(media.info, info) {
		return
	}
	move := c.manager.Deps.Extras.MoveToTrash
	if runtime.GOOS == "windows" {
		err = recycleWithRecovery(media, move)
	} else {
		err = move(media.path)
	}
	if err != nil {
		logger.Logf(logger.General, logger.LevelWarning, "Move finished media to Trash: %v", err)
		c.Info.EmitOSD(model.OSDMessage{Type: model.OSDCustom, Text: "Could not move the finished file to Trash"})
	}
}

// On Windows the shell can report that it deleted the file even when asked to
// recycle it. Keep a hard link until the operation confirms it used the bin.
func recycleWithRecovery(media loadedMedia, recycle func(string) error) error {
	dir, err := os.MkdirTemp(filepath.Dir(media.path), ".beeplayer-trash-*")
	if err != nil {
		return err
	}
	defer os.Remove(dir)
	recovery := filepath.Join(dir, filepath.Base(media.path))
	if err := os.Link(media.path, recovery); err != nil {
		return err
	}
	info, err := os.Lstat(recovery)
	if err != nil || !os.SameFile(media.info, info) {
		_ = os.Remove(recovery)
		return errors.New("finished file changed before it could be recycled")
	}
	if err := recycle(media.path); err != nil {
		original, statErr := os.Lstat(media.path)
		if statErr != nil || !os.SameFile(original, media.info) {
			if restoreErr := os.Link(recovery, media.path); restoreErr != nil {
				return fmt.Errorf("recycle failed (%w), file preserved at %s after restore failed (%w)", err, recovery, restoreErr)
			}
		}
		return errors.Join(err, os.Remove(recovery))
	}
	return os.Remove(recovery)
}
