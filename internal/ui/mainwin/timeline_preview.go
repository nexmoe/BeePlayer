package mainwin

import (
	"context"
	"math"

	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/player"
)

type timelinePreviewRequest struct {
	generation uint64
	bucket     float64
	cancel     context.CancelFunc
	thumbnail  *model.Thumbnail
}

func (w *MainWindow) cancelTimelinePreview() {
	if pending := w.timelinePreview; pending != nil {
		w.timelinePreview = nil
		pending.cancel()
	}
}

func (w *MainWindow) timelineThumbnail(snap player.Snapshot, sec float64) *model.Thumbnail {
	if w.core == nil {
		return nil
	}
	if thumb := w.core.Info.ThumbnailAt(sec); thumb != nil {
		w.cancelTimelinePreview()
		return thumb
	}
	if !snap.IsNetworkResource || snap.Live || !snap.CanSeek() {
		return nil
	}
	// Pointer movement inside one time range shares the same preview request.
	bucket := math.Floor(sec / 2)
	if pending := w.timelinePreview; pending != nil && pending.generation == snap.PlaybackGeneration && pending.bucket == bucket {
		return pending.thumbnail
	}
	w.cancelTimelinePreview()
	ctx, cancel := context.WithCancel(context.Background())
	pending := &timelinePreviewRequest{generation: snap.PlaybackGeneration, bucket: bucket, cancel: cancel}
	w.timelinePreview = pending
	if !w.core.RequestTimelineThumbnail(ctx, pending.generation, sec, func(thumb *model.Thumbnail) {
		if thumb == nil {
			return
		}
		w.PostToView(func() {
			state := w.peekStateSig.Peek()
			if w.timelinePreview != pending || !state.Visible || w.snapSig.Peek().PlaybackGeneration != pending.generation {
				return
			}
			pending.thumbnail = thumb
			state.Thumbnail = thumb
			w.peekStateSig.Set(state)
		})
	}) {
		cancel()
	}
	return nil
}
