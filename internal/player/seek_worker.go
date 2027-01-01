package player

import (
	"errors"
	"strings"

	"github.com/nexmoe/BeePlayer/internal/logger"
	"github.com/nexmoe/BeePlayer/internal/model"
)

type seekRequest struct {
	seconds  float64
	mode     string
	pause    *bool
	nextItem bool
	playback *segmentPlayback
	notice   string
}

// enqueueSeek keeps UI input independent of libmpv's dispatch lock. Consecutive
// absolute targets supersede older ones; relative deltas are accumulated.
func (c *Core) enqueueSeek(req seekRequest) error {
	c.seekMu.Lock()
	if c.seekClosed {
		c.seekMu.Unlock()
		return errors.New("player is shutting down")
	}
	var notify func()
	if req.playback != nil {
		if req.nextItem {
			snap := c.Info.Snapshot()
			if !req.playback.matches(&snap) {
				c.seekMu.Unlock()
				return errors.New("playback changed before segment advance")
			}
		} else {
			notify = c.Info.beginSeek(req.seconds, req.playback)
			if notify == nil {
				c.seekMu.Unlock()
				return errors.New("playback changed before segment seek")
			}
		}
	}
	if c.seekWake == nil {
		c.seekWake = make(chan struct{}, 1)
		go c.runSeekWorker(c.seekWake)
	}
	n := len(c.seekPending)
	plain := req.pause == nil && req.playback == nil
	if plain && n > 0 && c.seekPending[n-1].pause == nil && c.seekPending[n-1].playback == nil {
		old := &c.seekPending[n-1]
		if strings.HasPrefix(req.mode, "relative") {
			req.seconds += old.seconds
			if strings.HasPrefix(old.mode, "absolute") {
				switch req.mode {
				case "relative+exact":
					req.mode = "absolute+exact"
				case "relative+keyframes":
					req.mode = "absolute+keyframes"
				default:
					req.mode = "absolute" + req.mode[len("relative"):]
				}
			}
		}
		*old = req
	} else {
		c.seekPending = append(c.seekPending, req)
	}
	if plain {
		if strings.HasPrefix(req.mode, "absolute") {
			notify = c.Info.beginSeek(req.seconds, nil)
		} else {
			c.Info.clearPendingSeek()
		}
	}
	// A non-empty queue already has a wake pending or a worker taking the lock.
	if n == 0 {
		select {
		case c.seekWake <- struct{}{}:
		default:
		}
	}
	c.seekMu.Unlock()
	if notify != nil {
		notify()
	}
	return nil
}

func (c *Core) runSeekWorker(wake <-chan struct{}) {
	for range wake {
		c.seekMu.Lock()
		var req *seekRequest
		if len(c.seekPending) > 0 {
			r := c.seekPending[0]
			c.seekPending[0] = seekRequest{}
			if len(c.seekPending) == 1 {
				c.seekPending = c.seekPending[:0]
			} else {
				c.seekPending = c.seekPending[1:]
			}
			req = &r
		}
		if len(c.seekPending) > 0 {
			select {
			case c.seekWake <- struct{}{}:
			default:
			}
		}
		closed := c.seekClosed
		c.seekMu.Unlock()
		if closed {
			return
		}
		if req != nil {
			var err error
			if req.playback != nil {
				err = c.runSegmentSeek(*req)
			} else if req.pause != nil {
				v := "no"
				if *req.pause {
					v = "yes"
				}
				err = c.MPV.Command("set", "pause", v)
			} else {
				err = c.MPV.Command("seek", number(req.seconds), req.mode)
			}
			if err != nil {
				logger.Logf(logger.General, logger.LevelWarning, "seek: %v", err)
			}
		}
	}
}

func (c *Core) runSegmentSeek(req seekRequest) error {
	c.behavior.openMu.Lock()
	snapshot := c.Info.Snapshot()
	if !req.playback.matches(&snapshot) {
		c.behavior.openMu.Unlock()
		return nil
	}
	var err error
	if req.nextItem {
		c.markCurrentHistoryWatched()
		c.flushCurrentPlaylistProgress(true)
		err = c.MPV.PlaylistNext()
	} else {
		err = c.MPV.Command("seek", number(req.seconds), req.mode)
	}
	c.behavior.openMu.Unlock()
	if err == nil && req.notice != "" {
		c.osd(model.OSDCustom, req.notice)
	}
	return err
}
func (c *Core) stopSeekWorker() {
	c.seekMu.Lock()
	defer c.seekMu.Unlock()
	c.seekClosed = true
	c.seekPending = nil
	if c.seekWake != nil {
		close(c.seekWake)
	}
}

// SetScrubbingPaused preserves the user's pause state without blocking input.
func (c *Core) SetScrubbingPaused(paused bool) error {
	if err := c.requireMPV(); err != nil {
		return err
	}
	return c.enqueueSeek(seekRequest{pause: &paused})
}
