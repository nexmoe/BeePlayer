package mainwin

import (
	"context"
	"math"

	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/platform"
	"github.com/nexmoe/BeePlayer/internal/player"
	"github.com/nexmoe/BeePlayer/internal/ui/components"
)

type timelinePreviewRequest struct {
	generation uint64
	bucket     float64
	index      int
	cancel     context.CancelFunc
	thumbnail  *model.Thumbnail
	status     components.ThumbnailPreviewStatus
}

func (w *MainWindow) cancelTimelinePreview() {
	if pending := w.timelinePreview; pending != nil {
		w.timelinePreview = nil
		pending.cancel()
	}
}

func (w *MainWindow) updateTimelinePreview(state *components.ThumbnailPeekState, snap player.Snapshot) {
	state.VideoWidth, state.VideoHeight = snap.VideoDisplaySize()
	state.Thumbnail, state.Status = w.timelineThumbnail(snap, state.TimeSec)
}

func (w *MainWindow) refreshTimelinePreview(previous, snap player.Snapshot) {
	if previous.PlaybackGeneration != snap.PlaybackGeneration || previous.CurrentURL != snap.CurrentURL ||
		(snap.State != model.StatePlaying && snap.State != model.StatePaused) {
		w.clearThumbnailPeek()
		return
	}
	before := w.peekStateSig.Peek()
	if !before.Visible {
		return
	}
	next := before
	if previous.ThumbnailCount != snap.ThumbnailCount || previous.ThumbnailsProgress != snap.ThumbnailsProgress ||
		previous.ThumbnailsFailed != snap.ThumbnailsFailed || previous.FileFormat != snap.FileFormat ||
		previous.IsAudioOnly != snap.IsAudioOnly || previous.Live != snap.Live || previous.CanSeek() != snap.CanSeek() {
		w.updateTimelinePreview(&next, snap)
	} else {
		next.VideoWidth, next.VideoHeight = snap.VideoDisplaySize()
	}
	if next != before {
		w.peekStateSig.Set(next)
	}
}

func (w *MainWindow) timelineThumbnail(snap player.Snapshot, sec float64) (*model.Thumbnail, components.ThumbnailPreviewStatus) {
	if w.core == nil || snap.Live || !snap.CanSeek() || snap.IsAudioOnly == model.MediaIsAudio {
		w.cancelTimelinePreview()
		return nil, components.ThumbnailPreviewHidden
	}
	thumb, index := w.core.Info.CachedThumbnailAt(sec)
	if thumb != nil {
		w.cancelTimelinePreview()
		return thumb, components.ThumbnailPreviewReady
	}
	if index >= 0 || snap.IsNetworkResource || platform.IsMobile() {
		if pending := w.requestTimelinePreview(snap, sec, index); pending != nil {
			return pending.thumbnail, pending.status
		}
	}
	if snap.ThumbnailsProgress < 1 {
		return nil, components.ThumbnailPreviewLoading
	}
	if snap.ThumbnailsFailed {
		return nil, components.ThumbnailPreviewFailed
	}
	return nil, components.ThumbnailPreviewUnavailable
}

func (w *MainWindow) requestTimelinePreview(snap player.Snapshot, sec float64, index int) *timelinePreviewRequest {
	// Pointer movement inside one time range shares the same preview request.
	bucket := math.Floor(sec / 2)
	if pending := w.timelinePreview; pending != nil && pending.generation == snap.PlaybackGeneration && pending.index == index && (index >= 0 || pending.bucket == bucket) {
		return pending
	}
	w.cancelTimelinePreview()
	ctx, cancel := context.WithCancel(context.Background())
	pending := &timelinePreviewRequest{
		generation: snap.PlaybackGeneration, bucket: bucket, index: index, cancel: cancel,
		status: components.ThumbnailPreviewLoading,
	}
	w.timelinePreview = pending
	if !w.core.RequestTimelineThumbnail(ctx, pending.generation, sec, func(thumb *model.Thumbnail) {
		w.PostToView(func() {
			state := w.peekStateSig.Peek()
			if w.timelinePreview != pending || !state.Visible || w.snapSig.Peek().PlaybackGeneration != pending.generation {
				return
			}
			pending.thumbnail = thumb
			pending.status = components.ThumbnailPreviewReady
			if thumb == nil {
				pending.status = components.ThumbnailPreviewFailed
			}
			state.Thumbnail, state.Status = pending.thumbnail, pending.status
			w.peekStateSig.Set(state)
		})
	}) {
		w.cancelTimelinePreview()
		return nil
	}
	return pending
}
