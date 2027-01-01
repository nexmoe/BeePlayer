//go:build (darwin && !ios) || windows || (linux && !android)

package render

import (
	"errors"
	"fmt"
	"unsafe"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/logger"
	"github.com/nexmoe/BeePlayer/internal/mpv"
)

// fallbackSurface handles failures after the native backend has been created.
type fallbackSurface struct {
	primary FrameSurface
	lib     *mpv.Library
	handle  uintptr
	ctrl    *mpv.Controller
	signal  chan struct{}
	// Retain the last native pictures through shutdown, including D3D handles
	// that MyGo may still need to open to display a previously returned frame.
	retired FrameSurface
	hdr     bool
}

func (s *fallbackSurface) supportsHDR() bool {
	h, ok := s.primary.(hdrSurface)
	return ok && h.supportsHDR()
}

func (s *fallbackSurface) setHDR(enabled bool, output *nativePresenter) {
	if h, ok := s.primary.(hdrSurface); ok {
		h.setHDR(enabled, output)
		s.hdr = enabled
	}
}

func (s *fallbackSurface) Update() uint64 {
	if s.primary != nil {
		return s.primary.Update()
	}
	return 0
}

func (s *fallbackSurface) Skip() {
	if s.primary != nil {
		s.primary.Skip()
	}
}

func (s *fallbackSurface) ReportSwap() {
	if s.primary != nil {
		s.primary.ReportSwap()
	}
}

type retireableSurface interface {
	retire()
}

func (s *fallbackSurface) Render(w, h, slot int) (ui.VideoPicture, error) {
	if s.primary == nil {
		return ui.VideoPicture{}, errors.New("render surface unavailable")
	}
	pic, err := s.primary.Render(w, h, slot)
	if err == nil || s.retired != nil || s.hdr || !validSurfaceSize(w, h) {
		return pic, err
	}
	logger.Logf(logger.General, logger.LevelWarning, "native video rendering failed; switching to BGRA: %v", err)
	vid := s.ctrl.VideoTrackID()
	s.retired = s.primary
	if surface, ok := s.primary.(retireableSurface); ok {
		surface.retire()
	} else {
		s.primary.Close()
	}
	sw, e := newSoftwareSurface(s.lib, s.handle, s.signal)
	if e != nil {
		s.primary = nil
		return ui.VideoPicture{}, fmt.Errorf("native render failed (%v); software fallback: %w", err, e)
	}
	s.primary = sw
	// Freeing the previous render context deselects its video track. Ask the
	// client to reselect that same track once the software context is ready.
	if vid > 0 {
		if rc := s.lib.SetPropertyAsync(s.handle, 0, "vid", mpv.FormatInt64, unsafe.Pointer(&vid)); rc < 0 {
			return ui.VideoPicture{}, fmt.Errorf("restore video track after fallback: %d", rc)
		}
	}
	s.primary.Update()
	return s.primary.Render(w, h, slot)
}

func (s *fallbackSurface) Close() {
	if s.primary != nil {
		s.primary.Close()
	}
	if s.retired != nil {
		s.retired.Close()
	}
}

func (s *fallbackSurface) timings() string {
	if backend, ok := s.primary.(interface{ timings() string }); ok {
		return backend.timings()
	}
	return ""
}

func (s *fallbackSurface) releasePool() {
	if backend, ok := s.primary.(interface{ releasePool() }); ok {
		backend.releasePool()
	}
}
