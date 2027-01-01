package player

import (
	"context"
	"math"
	"slices"

	"github.com/nexmoe/BeePlayer/internal/ffmpeg"
	"github.com/nexmoe/BeePlayer/internal/model"
)

// Protected by PlaybackInfo.mu. A 100-frame 640x360 timeline would otherwise
// retain 88 MiB in RGBA even if the user never touches the timeline. Eviction
// drops a reference, never reuses pixels that a reader might still display.
type timelinePreviews struct {
	batch  ffmpeg.ThumbnailBatch
	recent [4]struct {
		index int
		thumb *model.Thumbnail
	}
	next int
}

func (p *PlaybackInfo) publishTimeline(batch ffmpeg.ThumbnailBatch, progress float64, epoch uint64) {
	p.mu.Lock()
	if epoch != p.thumbnailEpoch {
		p.mu.Unlock()
		return
	}
	// Each prefix only appends frames. Earlier indices remain valid.
	p.timeline.batch = batch
	p.publishThumbnailsLocked(batch.Len(), progress, false)
}

// CachedThumbnailAt never decodes pixels. A nonnegative index with a nil
// thumbnail identifies a preview to request on the playback worker.
func (p *PlaybackInfo) CachedThumbnailAt(sec float64) (*model.Thumbnail, int) {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.cachedThumbnailLocked(sec)
}

func (p *PlaybackInfo) cachedThumbnailLocked(sec float64) (*model.Thumbnail, int) {
	if math.IsNaN(sec) {
		return nil, -1
	}
	if len(p.thumbnails) != 0 {
		best := 0
		for i := 1; i < len(p.thumbnails); i++ {
			if math.Abs(p.thumbnails[i].RealTime-sec) < math.Abs(p.thumbnails[best].RealTime-sec) {
				best = i
			}
		}
		return p.thumbnails[best], best
	}
	i := p.timeline.batch.Nearest(sec)
	return p.timeline.cached(i), i
}

func (t *timelinePreviews) cached(index int) *model.Thumbnail {
	for _, slot := range t.recent {
		if slot.index == index && slot.thumb != nil {
			return slot.thumb
		}
	}
	return nil
}

// ThumbnailViewAt returns a stable, read-only preview. UI callers should use
// CachedThumbnailAt and RequestTimelineThumbnail to keep misses off the UI thread.
func (p *PlaybackInfo) ThumbnailViewAt(sec float64) *model.Thumbnail {
	return p.thumbnailViewAt(context.Background(), sec)
}

func (p *PlaybackInfo) thumbnailViewAt(ctx context.Context, sec float64) *model.Thumbnail {
	p.mu.RLock()
	cached, i := p.cachedThumbnailLocked(sec)
	batch, epoch := p.timeline.batch, p.thumbnailEpoch
	p.mu.RUnlock()
	if cached != nil || i < 0 {
		return cached
	}
	thumb, err := batch.Decode(ctx, i)
	if err != nil {
		return nil
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if ctx.Err() != nil || p.thumbnailEpoch != epoch {
		return nil
	}
	t := &p.timeline
	if existing := t.cached(i); existing != nil {
		return existing
	}
	slot := &t.recent[t.next]
	slot.index, slot.thumb = i, &thumb
	t.next = (t.next + 1) % len(t.recent)
	return &thumb
}

// ThumbnailAt returns pixels the caller may modify independently.
func (p *PlaybackInfo) ThumbnailAt(sec float64) *model.Thumbnail {
	view := p.ThumbnailViewAt(sec)
	if view == nil {
		return nil
	}
	thumb := *view
	thumb.RGBA = slices.Clone(thumb.RGBA)
	return &thumb
}
