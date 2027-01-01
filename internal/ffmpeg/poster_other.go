//go:build !darwin

package ffmpeg

import (
	"context"

	"github.com/nexmoe/BeePlayer/internal/model"
)

func nativePoster(context.Context, string, int, float64, *model.Thumbnail) (thumbnailFrame, error) {
	return thumbnailFrame{}, errNativeFallback
}
