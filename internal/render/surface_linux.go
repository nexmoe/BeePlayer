//go:build linux && !android

package render

import (
	"github.com/nexmoe/BeePlayer/internal/logger"
	"github.com/nexmoe/BeePlayer/internal/mpv"
	"os"
)

func newPlatformSurface(lib *mpv.Library, handle uintptr, ctrl *mpv.Controller, signal chan struct{}) (FrameSurface, error) {
	if linuxGraphicalSession(os.Getenv("DISPLAY"), os.Getenv("WAYLAND_DISPLAY")) {
		s, err := newEGLSurface(lib, handle, signal)
		if err == nil {
			logger.Logf(logger.General, logger.LevelDebug, "video render backend: EGL/OpenGL with BGRA readback")
			return &fallbackSurface{primary: s, lib: lib, handle: handle, ctrl: ctrl, signal: signal}, nil
		}
		logger.Logf(logger.General, logger.LevelDebug, "EGL video rendering unavailable; using software: %v", err)
	}
	return newSoftwareSurface(lib, handle, signal)
}

// DMABufPlane describes a plane owned by a future DMA-BUF producer. The file
// descriptor remains owned by the producer through presentation.
type DMABufPlane struct {
	FD             int
	Offset, Stride uint32
	Modifier       uint64
}

// DMABufImporter is the extension point for an EGLImage or other GPU importer.
// Implementations must provide explicit producer/consumer synchronization.
type DMABufImporter interface {
	Import(width, height int, format uint32, planes []DMABufPlane) (FrameSurface, error)
}
