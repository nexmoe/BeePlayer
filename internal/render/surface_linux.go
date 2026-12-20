//go:build linux

package render

import "github.com/nexmoe/BeePlayer/internal/mpv"

func newPlatformSurface(lib *mpv.Library, handle uintptr, _ *mpv.Controller, signal chan struct{}) (FrameSurface, error) {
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
