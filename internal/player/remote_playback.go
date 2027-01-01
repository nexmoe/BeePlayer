package player

import (
	"math"
	"sync/atomic"

	"github.com/nexmoe/BeePlayer/internal/model"
)

type RemoteStatus struct {
	Position, Duration float64
	Paused             bool
}

// RemotePlayback supplies the transport and playback clock for one loaded item.
// The decoder stays paused so playback can return to it without reopening the file.
type RemotePlayback struct {
	core    *Core
	media   segmentPlayback
	command func(action string, seconds float64) error
	status  atomic.Pointer[RemoteStatus]
}

func (c *Core) AttachRemotePlayback(url string, generation uint64, status RemoteStatus, command func(string, float64) error) *RemotePlayback {
	p := &RemotePlayback{core: c, media: segmentPlayback{url: url, generation: generation}, command: command}
	p.status.Store(&status)
	if command == nil || !p.media.matches(c.Info.published()) || !c.remote.CompareAndSwap(nil, p) {
		return nil
	}
	c.PauseSilent()
	c.Info.notifyPlaybackView()
	return p
}

func (c *Core) remotePlayback() *RemotePlayback {
	if p := c.remote.Load(); p != nil && p.media.matches(c.Info.published()) {
		return p
	}
	return nil
}

func (c *Core) PlaybackSnapshot() Snapshot {
	s := c.Info.Snapshot()
	return c.applyRemoteOverlay(s)
}

// PlaybackView returns a read-only snapshot with any active remote-playback
// overlay applied, without cloning underlying slices. Callers must not mutate
// slice elements.
func (c *Core) PlaybackView() Snapshot {
	return c.applyRemoteOverlay(*c.Info.published())
}

func (c *Core) applyRemoteOverlay(s Snapshot) Snapshot {
	if p := c.remote.Load(); p != nil && p.media.matches(&s) {
		status := p.status.Load()
		s.ExternalPlayback = true
		s.Position = status.Position
		if status.Duration > 0 {
			s.Duration = status.Duration
		}
		if s.Duration > 0 {
			s.Position = min(s.Position, s.Duration)
		}
		s.Remaining = max(0, s.Duration-s.Position)
		s.CacheDuration, s.CacheUsed, s.DemuxCacheDuration = 0, 0, 0
		s.Buffering, s.PausedForCache = false, false
		s.State = model.StatePlaying
		if status.Paused {
			s.State = model.StatePaused
		}
	}
	return s
}

func (p *RemotePlayback) Update(status RemoteStatus) {
	if *p.status.Swap(&status) != status && p.core.remote.Load() == p {
		p.core.Info.notifyPlaybackView()
	}
}

func (p *RemotePlayback) Detach(continueLocally bool) {
	c := p.core
	if !c.remote.CompareAndSwap(p, nil) {
		return
	}
	if continueLocally && p.media.matches(c.Info.published()) {
		status := p.status.Load()
		if c.requireMPV() == nil && c.Info.canSeek() && !math.IsNaN(status.Position) && !math.IsInf(status.Position, 0) {
			// The guarded seek is discarded if another item enters the decoder.
			_ = c.enqueueSeek(seekRequest{seconds: status.Position, mode: "absolute+exact", playback: &p.media})
		}
		if !status.Paused && p.media.matches(c.Info.published()) {
			_ = c.Resume()
		}
	}
	c.Info.notifyPlaybackView()
}

func (p *PlaybackInfo) notifyPlaybackView() {
	p.mu.RLock()
	listeners := p.listenersSlice
	p.mu.RUnlock()
	for _, listener := range listeners {
		listener()
	}
}
