package render

import "github.com/egoist/mygo/ui"

// FrameSurface owns its render context and memory underlying pictures. Each
// slot is reserved by the publisher until both it and the consumer move on.
// All methods run on the OS thread that created the surface.
type FrameSurface interface {
	Render(width, height, slot int) (ui.VideoPicture, error)
	Skip()
	Update() uint64
	ReportSwap()
	Close()
}

func validSurfaceSize(w, h int) bool { return w > 0 && h > 0 && w <= 16384 && h <= 16384 }
