package player

import (
	"context"

	"github.com/nexmoe/BeePlayer/internal/ffmpeg"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/mpv"
)

type videoTarget struct {
	videoIdentity
	generation, revision uint64
	path                 string
	single               bool
}

func (s *Snapshot) videoTarget() videoTarget {
	t := s.videoTrack.current
	if t.id <= 0 || t.external || s.VID != t.id || s.VideoSignal.TrackID != t.id {
		return videoTarget{}
	}
	return videoTarget{videoIdentity: t.videoIdentity, generation: s.PlaybackGeneration, revision: s.VideoSignal.Revision,
		path: s.playingPath, single: len(s.videoTrack.tracks) == 1 && s.videoTrack.tracks[0].id == t.id}
}

// FileLoaded launches both the file metadata and RPU workers. A later video
// selection only needs to re-probe technical metadata, never artwork or titles.
func (c *Core) startTrackProbe() {
	c.workers.mu.Lock()
	defer c.workers.mu.Unlock()
	if c.workers.trackCancel != nil {
		c.workers.trackCancel()
		c.workers.trackCancel = nil
	}
	s := c.Info.published()
	target := s.videoTarget()
	if target.path == "" || (s.State != model.StatePaused && s.State != model.StatePlaying) || c.workers.closed || c.workers.ctx == nil || c.workers.ctx.Err() != nil {
		return
	}
	ctx, cancel := context.WithCancel(c.workers.ctx)
	c.workers.trackCancel = cancel
	ticket := c.workers.generation
	c.workers.wg.Go(func() {
		c.probeVideoTrack(ctx, ticket, target)
		c.scanVideoTrack(ctx, ticket, target)
	})
}

func (c *Core) probeVideoTrack(ctx context.Context, ticket uint64, target videoTarget) {
	if target.path == "" || c.manager == nil || c.manager.Deps.FFmpeg == nil || ctx.Err() != nil {
		return
	}
	_, streams, err := c.manager.Deps.FFmpeg.ProbePlaybackInfo(ctx, target.path)
	if err == nil {
		c.publishVideoEvidence(ctx, ticket, target, streams, mpv.DoviInfo{})
	}
}

func (t videoTarget) match(streams []ffmpeg.VideoStreamInfo) (ffmpeg.VideoStreamInfo, bool) {
	for _, v := range streams {
		if t.codec != "" && v.Codec != t.codec {
			continue
		}
		if t.indexed && t.index == v.Index || !t.indexed && t.single && len(streams) == 1 {
			return v, true
		}
	}
	return ffmpeg.VideoStreamInfo{}, false
}

// Serialize cancellation and publication. The playback generation alone
// cannot detect A → B → A or a new START_FILE before FILE_LOADED.
func (c *Core) publishVideoEvidence(ctx context.Context, ticket uint64, target videoTarget, streams []ffmpeg.VideoStreamInfo, scan mpv.DoviInfo) {
	if target.id <= 0 || target.path == "" || ctx.Err() != nil {
		return
	}
	probe, matched := target.match(streams)
	if !matched && (!target.single || scan.Profile == 0) {
		return
	}
	// A vid change can already be live while the property event is queued.
	if s := c.Info.published(); c.MPV != nil && (s.State == model.StatePlaying || s.State == model.StatePaused) {
		if vid, err := c.MPV.GetInt("vid"); err != nil || int(vid) != target.id {
			return
		}
	}
	c.workers.mu.Lock()
	var notify func()
	var changed bool
	if !c.workers.closed && c.workers.generation == ticket && ctx.Err() == nil && c.Info.published().videoTarget() == target {
		notify = c.Info.update(func(s *Snapshot) {
			if s.videoTarget() != target {
				return
			}
			before := s.VideoSignal
			if matched {
				s.videoTrack.probe = probe
			}
			if target.single && scan.Profile != 0 {
				s.videoTrack.scan = scan
			}
			s.mergeVideoSignal()
			changed = s.VideoSignal != before
		})
	}
	c.workers.mu.Unlock()
	if notify != nil {
		notify()
	}
	if changed {
		c.videoSignalChanged()
	}
}
