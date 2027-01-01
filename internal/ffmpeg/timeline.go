package ffmpeg

import (
	"context"
	"math"

	"github.com/nexmoe/BeePlayer/internal/model"
)

// StreamTimeline publishes immutable prefixes of the same compressed frames
// written to the persistent cache. Appending never changes an earlier prefix.
func (c *Controller) StreamTimeline(ctx context.Context, path string, width, count int, publish func(ThumbnailBatch, float64)) (ThumbnailBatch, error) {
	return c.streamThumbnails(ctx, path, width, count, nil, publish)
}

func (b ThumbnailBatch) Len() int { return len(b.frames) }

func (b ThumbnailBatch) EncodedBytes() int {
	total := 0
	for _, frame := range b.frames {
		total += len(frame.data)
	}
	return total
}

// Nearest uses the first frame on ties, including at the start of the movie.
// Cache files may contain duplicate or non-monotonic timestamps.
func (b ThumbnailBatch) Nearest(sec float64) int {
	if len(b.frames) == 0 || math.IsNaN(sec) {
		return -1
	}
	best := 0
	for i := 1; i < len(b.frames); i++ {
		if math.Abs(b.frames[i].timestamp-sec) < math.Abs(b.frames[best].timestamp-sec) {
			best = i
		}
	}
	return best
}

// Decode returns independent pixels. A late failure can invalidate only the
// cache revision this timeline came from, never a replacement or a cancelled read.
func (b ThumbnailBatch) Decode(ctx context.Context, index int) (model.Thumbnail, error) {
	if err := ctx.Err(); err != nil {
		return model.Thumbnail{}, err
	}
	if index < 0 || index >= len(b.frames) {
		return model.Thumbnail{}, errInvalidCache
	}
	thumb, err := b.frames[index].decode(ctx, b.width)
	if err != nil && b.invalidate != nil && ctx.Err() == nil {
		b.invalidate(ctx)
	}
	return thumb, err
}

// LookupTimeline reuses the compressed memory tier and the disk LRU. Check
// framing here and defer entropy decoding until a frame is actually requested.
func (c *ThumbnailCache) LookupTimeline(ctx context.Context, key CacheKey) (ThumbnailBatch, bool, error) {
	name, err := key.name()
	if err != nil {
		return ThumbnailBatch{}, false, err
	}
	entry, err := c.loadFrames(ctx, name, nil)
	if err != nil || len(entry.frames) == 0 {
		return ThumbnailBatch{}, false, err
	}
	valid := true
	for _, f := range entry.frames {
		if f.width == 0 && f.height == 0 {
			n := len(f.data)
			valid = n >= 4 && f.data[0] == 0xff && f.data[1] == 0xd8 && f.data[n-2] == 0xff && f.data[n-1] == 0xd9
		} else {
			_, valid = pixelBytes(f.width, f.height)
			valid = valid && f.width == key.Width
		}
		if !valid {
			break
		}
	}
	if hit, err := c.finishLookup(ctx, name, &entry, valid, true); !hit {
		return ThumbnailBatch{}, false, err
	}
	return ThumbnailBatch{width: key.Width, frames: entry.frames, invalidate: func(ctx context.Context) {
		_, _ = c.finishLookup(ctx, name, &entry, false, false)
	}}, true, nil
}
