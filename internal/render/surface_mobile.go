//go:build ios || android

package render

import (
	"github.com/nexmoe/BeePlayer/internal/logger"
	"github.com/nexmoe/BeePlayer/internal/mpv"
)

func newPlatformSurface(lib *mpv.Library, handle uintptr, _ *mpv.Controller, signal chan struct{}) (FrameSurface, error) {
	logger.Logf(logger.General, logger.LevelDebug, "video render backend: mobile software surface")
	return newSoftwareSurface(lib, handle, signal)
}
