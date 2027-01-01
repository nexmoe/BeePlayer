package render

import (
	"github.com/nexmoe/BeePlayer/internal/logger"
	"github.com/nexmoe/BeePlayer/internal/mpv"
)

func newPlatformSurface(lib *mpv.Library, handle uintptr, _ *mpv.Controller, signal chan struct{}) (FrameSurface, error) {
	surface, err := newPixelBufferSurface(lib, handle, signal)
	if err != nil {
		return nil, err
	}
	if _, ok := surface.(*pixelBufferSurface); ok {
		logger.Logf(logger.General, logger.LevelDebug, "video render backend: software/IOSurface")
	} else {
		logger.Logf(logger.General, logger.LevelDebug, "video render backend: mobile software surface")
	}
	return surface, nil
}
