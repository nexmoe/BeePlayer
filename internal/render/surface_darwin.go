//go:build darwin

package render

import (
	"errors"
	"fmt"
	"sync"
	"unsafe"

	"github.com/ebitengine/purego"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/video"
	"github.com/nexmoe/BeePlayer/internal/logger"
	"github.com/nexmoe/BeePlayer/internal/mpv"
)

var coreVideo struct {
	once                         sync.Once
	err                          error
	create                       func(uintptr, uintptr, uintptr, uint32, uintptr, *uintptr) int32
	lock                         func(uintptr, uint64) int32
	unlock                       func(uintptr, uint64) int32
	base                         func(uintptr) unsafe.Pointer
	stride                       func(uintptr) uintptr
	ioSurface                    func(uintptr) uintptr
	release                      func(uintptr)
	dictCreate                   func(uintptr, uintptr, uintptr, uintptr) uintptr
	dictSet                      func(uintptr, uintptr, uintptr)
	cfRelease                    func(uintptr)
	surfaceKey                   uintptr
	keyCallbacks, valueCallbacks uintptr
}

func loadPixelBuffers() error {
	coreVideo.once.Do(func() {
		defer func() {
			if r := recover(); r != nil {
				coreVideo.err = fmt.Errorf("load CoreVideo: %v", r)
			}
		}()
		cv, err := purego.Dlopen("/System/Library/Frameworks/CoreVideo.framework/CoreVideo", purego.RTLD_NOW|purego.RTLD_LOCAL)
		if err != nil {
			coreVideo.err = err
			return
		}
		cf, err := purego.Dlopen("/System/Library/Frameworks/CoreFoundation.framework/CoreFoundation", purego.RTLD_NOW|purego.RTLD_LOCAL)
		if err != nil {
			coreVideo.err = err
			return
		}
		purego.RegisterLibFunc(&coreVideo.create, cv, "CVPixelBufferCreate")
		purego.RegisterLibFunc(&coreVideo.lock, cv, "CVPixelBufferLockBaseAddress")
		purego.RegisterLibFunc(&coreVideo.unlock, cv, "CVPixelBufferUnlockBaseAddress")
		purego.RegisterLibFunc(&coreVideo.base, cv, "CVPixelBufferGetBaseAddress")
		purego.RegisterLibFunc(&coreVideo.stride, cv, "CVPixelBufferGetBytesPerRow")
		purego.RegisterLibFunc(&coreVideo.ioSurface, cv, "CVPixelBufferGetIOSurface")
		purego.RegisterLibFunc(&coreVideo.release, cv, "CVBufferRelease")
		purego.RegisterLibFunc(&coreVideo.dictCreate, cf, "CFDictionaryCreateMutable")
		purego.RegisterLibFunc(&coreVideo.dictSet, cf, "CFDictionarySetValue")
		purego.RegisterLibFunc(&coreVideo.cfRelease, cf, "CFRelease")
		p, e := purego.Dlsym(cv, "kCVPixelBufferIOSurfacePropertiesKey")
		if e != nil {
			coreVideo.err = e
			return
		}
		coreVideo.surfaceKey = *(*uintptr)(*(*unsafe.Pointer)(unsafe.Pointer(&p)))
		coreVideo.keyCallbacks, e = purego.Dlsym(cf, "kCFTypeDictionaryKeyCallBacks")
		if e != nil {
			coreVideo.err = e
			return
		}
		coreVideo.valueCallbacks, e = purego.Dlsym(cf, "kCFTypeDictionaryValueCallBacks")
		if e != nil {
			coreVideo.err = e
			return
		}
	})
	return coreVideo.err
}

// pixelBufferSurface uses a triple-buffered IOSurface pool. libmpv writes via
// its SW renderer; MyGo's Metal compositor consumes each IOSurface directly.
type pixelBufferSurface struct {
	sw                   *SoftwareSurface
	pool                 [3]uintptr
	width, height, index int
}

func newPlatformSurface(lib *mpv.Library, handle uintptr, wake func()) (FrameSurface, error) {
	gl, err := newGLSurface(lib, handle, wake)
	if err == nil {
		logger.Logf(logger.General, logger.LevelDebug, "video render backend: CGL/IOSurface")
		return &fallbackSurface{primary: gl, lib: lib, handle: handle, wake: wake}, nil
	}
	logger.Logf(logger.General, logger.LevelWarning, "CGL/IOSurface unavailable; using software rendering: %v", err)
	sw, err := NewSoftwareSurface(lib, handle, wake)
	if err != nil {
		return nil, err
	}
	if loadPixelBuffers() != nil {
		return sw, nil
	}
	return &pixelBufferSurface{sw: sw}, nil
}

// fallbackSurface switches to software if the GL context cannot bind an
// IOSurface or render on the active device.
type fallbackSurface struct {
	primary  FrameSurface
	lib      *mpv.Library
	handle   uintptr
	wake     func()
	software bool
}

func (s *fallbackSurface) Update() uint64 {
	if s.primary == nil {
		return 0
	}
	return s.primary.Update()
}
func (s *fallbackSurface) Render(w, h int) (ui.VideoPicture, error) {
	if s.primary == nil {
		return ui.VideoPicture{}, errors.New("render surface unavailable")
	}
	pic, err := s.primary.Render(w, h)
	if err == nil || s.software || w <= 0 || h <= 0 || w > 16384 || h > 16384 {
		return pic, err
	}
	logger.Logf(logger.General, logger.LevelWarning, "CGL/IOSurface rendering failed; switching to software: %v", err)
	s.primary.Close()
	s.primary = nil
	sw, e := NewSoftwareSurface(s.lib, s.handle, s.wake)
	if e != nil {
		return ui.VideoPicture{}, fmt.Errorf("OpenGL render failed (%v); software fallback: %w", err, e)
	}
	s.primary = sw
	s.software = true
	s.primary.Update()
	return s.primary.Render(w, h)
}
func (s *fallbackSurface) Close() {
	if s.primary != nil {
		s.primary.Close()
		s.primary = nil
	}
}

func (s *pixelBufferSurface) Update() uint64 { return s.sw.Update() }
func (s *pixelBufferSurface) freePool() {
	for i, p := range s.pool {
		if p != 0 {
			coreVideo.release(p)
			s.pool[i] = 0
		}
	}
}
func (s *pixelBufferSurface) allocate(w, h int) error {
	s.freePool()
	s.width = 0
	s.height = 0
	attrs := coreVideo.dictCreate(0, 0, coreVideo.keyCallbacks, coreVideo.valueCallbacks)
	if attrs == 0 {
		return errors.New("create pixel buffer attributes")
	}
	defer coreVideo.cfRelease(attrs)
	surfaceAttrs := coreVideo.dictCreate(0, 0, coreVideo.keyCallbacks, coreVideo.valueCallbacks)
	if surfaceAttrs == 0 {
		return errors.New("create IOSurface attributes")
	}
	defer coreVideo.cfRelease(surfaceAttrs)
	coreVideo.dictSet(attrs, coreVideo.surfaceKey, surfaceAttrs)
	for i := range s.pool {
		rc := coreVideo.create(0, uintptr(w), uintptr(h), 0x42475241, attrs, &s.pool[i])
		if rc != 0 || s.pool[i] == 0 || coreVideo.ioSurface(s.pool[i]) == 0 {
			s.freePool()
			return fmt.Errorf("create IOSurface pixel buffer: %d", rc)
		}
	}
	s.width = w
	s.height = h
	return nil
}
func (s *pixelBufferSurface) Render(w, h int) (ui.VideoPicture, error) {
	if w <= 0 || h <= 0 || w > 16384 || h > 16384 {
		return ui.VideoPicture{}, errors.New("invalid surface size")
	}
	if (s.width != w || s.height != h) && s.allocate(w, h) != nil {
		return s.sw.Render(w, h)
	}
	s.index = (s.index + 1) % len(s.pool)
	p := s.pool[s.index]
	if coreVideo.lock(p, 0) != 0 {
		return s.sw.Render(w, h)
	}
	base := coreVideo.base(p)
	stride := int(coreVideo.stride(p))
	if base == nil || stride < w*4 {
		coreVideo.unlock(p, 0)
		return s.sw.Render(w, h)
	}
	pix := unsafe.Slice((*byte)(base), stride*h)
	err := s.sw.renderInto(pix, w, h, stride)
	coreVideo.unlock(p, 0)
	if err != nil {
		return ui.VideoPicture{}, err
	}
	return video.PicturePixelBuffer(p), nil
}
func (s *pixelBufferSurface) Close() { s.freePool(); s.sw.Close() }
