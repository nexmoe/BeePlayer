//go:build darwin && !ios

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
	pixelFormat                  func(uintptr) uint32
	attach                       func(uintptr, uintptr, uintptr, uint32)
	attachment                   func(uintptr, uintptr, *uint32) uintptr
	colorSpace                   uintptr
	colorSpaceKey                uintptr
	primariesKey, primaries709   uintptr
	transferKey, transferLinear  uintptr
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
		purego.RegisterLibFunc(&coreVideo.pixelFormat, cv, "CVPixelBufferGetPixelFormatType")
		purego.RegisterLibFunc(&coreVideo.attach, cv, "CVBufferSetAttachment")
		purego.RegisterLibFunc(&coreVideo.attachment, cv, "CVBufferGetAttachment")
		constant := func(lib uintptr, name string) uintptr {
			p, err := purego.Dlsym(lib, name)
			if err != nil {
				panic(err)
			}
			return *(*uintptr)(foreignPointer(p))
		}
		coreVideo.colorSpaceKey = constant(cv, "kCVImageBufferCGColorSpaceKey")
		coreVideo.primariesKey = constant(cv, "kCVImageBufferColorPrimariesKey")
		coreVideo.primaries709 = constant(cv, "kCVImageBufferColorPrimaries_ITU_R_709_2")
		coreVideo.transferKey = constant(cv, "kCVImageBufferTransferFunctionKey")
		coreVideo.transferLinear = constant(cv, "kCVImageBufferTransferFunction_Linear")
		cg, err := purego.Dlopen("/System/Library/Frameworks/CoreGraphics.framework/CoreGraphics", purego.RTLD_NOW|purego.RTLD_LOCAL)
		if err != nil {
			coreVideo.err = err
			return
		}
		var createColorSpace func(uintptr) uintptr
		purego.RegisterLibFunc(&createColorSpace, cg, "CGColorSpaceCreateWithName")
		coreVideo.colorSpace = createColorSpace(constant(cg, "kCGColorSpaceExtendedLinearSRGB"))
		if coreVideo.colorSpace == 0 {
			coreVideo.err = errors.New("create extended linear sRGB color space")
			return
		}
		purego.RegisterLibFunc(&coreVideo.dictCreate, cf, "CFDictionaryCreateMutable")
		purego.RegisterLibFunc(&coreVideo.dictSet, cf, "CFDictionarySetValue")
		purego.RegisterLibFunc(&coreVideo.cfRelease, cf, "CFRelease")
		p, e := purego.Dlsym(cv, "kCVPixelBufferIOSurfacePropertiesKey")
		if e != nil {
			coreVideo.err = e
			return
		}
		coreVideo.surfaceKey = *(*uintptr)(foreignPointer(p))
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

const (
	cvBGRA     = 0x42475241 // kCVPixelFormatType_32BGRA
	cvRGBAHalf = 0x52476841 // kCVPixelFormatType_64RGBAHalf ('RGhA')
)

type pixelBufferPool struct {
	pool          [frameSlots]uintptr
	width, height int
}

func newPlatformSurface(lib *mpv.Library, handle uintptr, ctrl *mpv.Controller, signal chan struct{}) (FrameSurface, error) {
	gl, err := newGLSurface(lib, handle, signal)
	if err == nil {
		logger.Logf(logger.General, logger.LevelDebug, "video render backend: CGL/IOSurface")
		return &fallbackSurface{primary: gl, lib: lib, handle: handle, ctrl: ctrl, signal: signal}, nil
	}
	logger.Logf(logger.General, logger.LevelWarning, "CGL/IOSurface unavailable; using software rendering: %v", err)
	return newPixelBufferSurface(lib, handle, signal)
}

type pixelBufferSurface struct {
	sw       *SoftwareSurface
	pool     pixelBufferPool
	pictures [frameSlots]ui.VideoPicture
}

func newPixelBufferSurface(lib *mpv.Library, handle uintptr, signal chan struct{}) (FrameSurface, error) {
	sw, err := newSoftwareSurface(lib, handle, signal)
	if err != nil {
		return nil, err
	}
	if loadPixelBuffers() != nil {
		return sw, nil
	}
	return &pixelBufferSurface{sw: sw}, nil
}

func (s *pixelBufferSurface) Update() uint64 { return s.sw.Update() }
func (s *pixelBufferSurface) Skip()          { s.sw.Skip() }
func (s *pixelBufferSurface) ReportSwap()    { s.sw.ReportSwap() }
func (s *pixelBufferPool) freePool() {
	for i, p := range s.pool {
		if p != 0 {
			coreVideo.release(p)
			s.pool[i] = 0
		}
	}
}
func (s *pixelBufferPool) allocate(w, h int, format uint32) error {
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
		rc := coreVideo.create(0, uintptr(w), uintptr(h), format, attrs, &s.pool[i])
		if rc != 0 || s.pool[i] == 0 || coreVideo.ioSurface(s.pool[i]) == 0 {
			s.freePool()
			return fmt.Errorf("create IOSurface pixel buffer: %d", rc)
		}
		if format == cvRGBAHalf {
			coreVideo.attach(s.pool[i], coreVideo.primariesKey, coreVideo.primaries709, 1)
			coreVideo.attach(s.pool[i], coreVideo.transferKey, coreVideo.transferLinear, 1)
			coreVideo.attach(s.pool[i], coreVideo.colorSpaceKey, coreVideo.colorSpace, 1)
		}
	}
	s.width = w
	s.height = h
	return nil
}
func (s *pixelBufferSurface) Render(w, h, slot int) (ui.VideoPicture, error) {
	if !validSurfaceSize(w, h) {
		return ui.VideoPicture{}, errors.New("invalid surface size")
	}
	if s.pool.width != w || s.pool.height != h {
		if err := s.pool.allocate(w, h, cvBGRA); err != nil {
			return s.sw.Render(w, h, slot)
		}
		for i, p := range s.pool.pool {
			s.pictures[i] = video.PicturePixelBuffer(p)
		}
	}
	p := s.pool.pool[slot]
	if coreVideo.lock(p, 0) != 0 {
		return s.sw.Render(w, h, slot)
	}
	base := coreVideo.base(p)
	stride := int(coreVideo.stride(p))
	if base == nil || stride < w*4 {
		coreVideo.unlock(p, 0)
		return s.sw.Render(w, h, slot)
	}
	pix := unsafe.Slice((*byte)(base), stride*h)
	err := s.sw.renderInto(pix, w, h, stride)
	coreVideo.unlock(p, 0)
	if err != nil {
		return ui.VideoPicture{}, err
	}
	return s.pictures[slot], nil
}

func (s *pixelBufferSurface) Close() {
	s.pool.freePool()
	s.pictures = [frameSlots]ui.VideoPicture{}
	s.sw.Close()
}
