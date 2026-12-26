//go:build windows

package render

import (
	"fmt"
	"sync"
	"sync/atomic"
	"unsafe"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/mpv"
	"golang.org/x/sys/windows"
)

var (
	winDXGI        = windows.NewLazySystemDLL("dxgi.dll")
	winDComp       = windows.NewLazySystemDLL("dcomp.dll")
	iidFactory2    = windows.GUID{Data1: 0x50c83a1c, Data2: 0xe072, Data3: 0x4c48, Data4: [8]byte{0x87, 0xb0, 0x36, 0x30, 0xfa, 0x36, 0xa6, 0xd0}}
	iidSwapChain3  = windows.GUID{Data1: 0x94d99bdb, Data2: 0xf1f8, Data3: 0x4ab0, Data4: [8]byte{0xb2, 0x36, 0x7d, 0xa0, 0x17, 0x0e, 0xda, 0xb1}}
	iidSwapChain4  = windows.GUID{Data1: 0x3d585d5a, Data2: 0xbd4a, Data3: 0x489e, Data4: [8]byte{0xb1, 0xf4, 0x3d, 0xbc, 0xb6, 0x45, 0x2f, 0xfb}}
	iidTexture2D   = windows.GUID{Data1: 0x6f15aaf2, Data2: 0xd208, Data3: 0x4e89, Data4: [8]byte{0x9a, 0xb4, 0x48, 0x95, 0x35, 0xd3, 0x4f, 0x9c}}
	iidDCompDevice = windows.GUID{Data1: 0xc37ea93a, Data2: 0xe7aa, Data3: 0x450d, Data4: [8]byte{0xb1, 0x6f, 0x97, 0x46, 0xcb, 0x04, 0x07, 0xf3}}
)

type dxgiCompositionDesc struct {
	width, height, format, stereo                                   uint32
	samples, quality, usage, buffers, scaling, effect, alpha, flags uint32
}

type compositionUnderlay struct {
	engine       *MPVRenderEngine
	surface      *asyncSurface
	notify       func(bool)
	stop         chan struct{}
	once         sync.Once
	active       atomic.Bool
	hdrRequested atomic.Bool
	view         atomic.Uintptr

	// The render thread owns these values and every COM call.
	chain, immediate uintptr
	target           textureSlot
	w, h             int
}

var _ EmbeddedUnderlay = (*compositionUnderlay)(nil)

func NewNativeUnderlay(e *MPVRenderEngine, notify func(bool)) (UnderlayHost, error) {
	if e == nil {
		return nil, ErrUnderlayUnavailable
	}
	e.mu.Lock()
	surface := e.surface
	e.mu.Unlock()
	if surface == nil {
		return nil, ErrUnderlayUnavailable
	}
	return &compositionUnderlay{engine: e, surface: surface, notify: notify, stop: make(chan struct{})}, nil
}

func (h *compositionUnderlay) Attach(window uintptr) error {
	if window == 0 {
		return ErrUnderlayUnavailable
	}
	go h.run()
	return nil
}

func (h *compositionUnderlay) run() {
	h.engine.underlaySwitch.Lock()
	defer h.engine.underlaySwitch.Unlock()
	var attached bool
	if !h.surface.call(func(frame FrameSurface) {
		s, ok := compositionProducer(frame)
		if !ok {
			return
		}
		if err := h.open(s.device); err != nil {
			return
		}
		s.underlay = h
		attached = true
	}) || !attached {
		if h.notify != nil {
			h.notify(false)
		}
		return
	}
	// Float composition targets carry linear BT.709 even for SDR content.
	h.engine.SetHDR(true)
	h.surface.forceRedraw()
	select {
	case <-h.stop:
	case <-h.surface.done:
	}
	h.setActive(false)
	h.engine.SetHDR(false)
	h.surface.call(func(frame FrameSurface) {
		if s, ok := compositionProducer(frame); ok && s.underlay == h {
			h.release(s)
			s.underlay = nil
		}
	})
	h.surface.forceRedraw()
}

func compositionProducer(frame FrameSurface) (*d3dSurface, bool) {
	if f, ok := frame.(*fallbackSurface); ok {
		frame = f.primary
	}
	s, ok := frame.(*d3dSurface)
	return s, ok
}

func (h *compositionUnderlay) open(device uintptr) (err error) {
	defer func() {
		if err != nil {
			comRelease(&h.chain)
			comRelease(&h.immediate)
		}
	}()
	create := winDComp.NewProc("DCompositionCreateDevice")
	factoryProc := winDXGI.NewProc("CreateDXGIFactory2")
	if create.Find() != nil || factoryProc.Find() != nil {
		return ErrUnderlayUnavailable
	}
	var dcomp, factory, visual uintptr
	defer comRelease(&visual)
	defer comRelease(&dcomp)
	defer comRelease(&factory)
	if hr, _, _ := create.Call(0, uintptr(unsafe.Pointer(&iidDCompDevice)), uintptr(unsafe.Pointer(&dcomp))); int32(hr) < 0 || dcomp == 0 {
		return fmt.Errorf("%w: DCompositionCreateDevice %#x", ErrUnderlayUnavailable, uint32(hr))
	}
	if hr, _, _ := factoryProc.Call(0, uintptr(unsafe.Pointer(&iidFactory2)), uintptr(unsafe.Pointer(&factory))); int32(hr) < 0 || factory == 0 {
		return fmt.Errorf("%w: CreateDXGIFactory2 %#x", ErrUnderlayUnavailable, uint32(hr))
	}
	desc := dxgiCompositionDesc{width: 1, height: 1, format: dxgiRGBA16Float, samples: 1, usage: 0x20, buffers: 2, effect: 3, alpha: 3}
	if hr := comCall(factory, 24, device, uintptr(unsafe.Pointer(&desc)), 0, uintptr(unsafe.Pointer(&h.chain))); int32(hr) < 0 || h.chain == 0 {
		return fmt.Errorf("%w: CreateSwapChainForComposition %#x", ErrUnderlayUnavailable, uint32(hr))
	}
	if hr := comCall(dcomp, 7, uintptr(unsafe.Pointer(&visual))); int32(hr) < 0 || visual == 0 {
		return fmt.Errorf("%w: IDCompositionDevice::CreateVisual %#x", ErrUnderlayUnavailable, uint32(hr))
	}
	if hr := comCall(visual, 15, h.chain); int32(hr) < 0 {
		return fmt.Errorf("%w: IDCompositionVisual::SetContent %#x", ErrUnderlayUnavailable, uint32(hr))
	}
	if err := configureCompositionHDR(h.chain, desc.format, h.hdrRequested.Load(), nil); err != nil {
		return err
	}
	comCall(device, 40, uintptr(unsafe.Pointer(&h.immediate)))
	if h.immediate == 0 {
		return ErrUnderlayUnavailable
	}
	h.view.Store(h.chain)
	return nil
}

func configureCompositionHDR(chain uintptr, format uint32, hdr bool, metadata *dxgiHDR10) error {
	space, signal := dxgiPresentation(format, hdr, metadata)
	var sc3, sc4 uintptr
	defer comRelease(&sc3)
	defer comRelease(&sc4)
	if hr := comCall(chain, 0, uintptr(unsafe.Pointer(&iidSwapChain3)), uintptr(unsafe.Pointer(&sc3))); int32(hr) < 0 || sc3 == 0 {
		return ErrUnderlayUnavailable
	}
	var support uint32
	if hr := comCall(sc3, 37, uintptr(space), uintptr(unsafe.Pointer(&support))); int32(hr) < 0 || support&1 == 0 {
		return ErrUnderlayUnavailable
	}
	if hr := comCall(sc3, 38, uintptr(space)); int32(hr) < 0 {
		return fmt.Errorf("SetColorSpace1 %#x", uint32(hr))
	}
	if hr := comCall(chain, 0, uintptr(unsafe.Pointer(&iidSwapChain4)), uintptr(unsafe.Pointer(&sc4))); int32(hr) < 0 || sc4 == 0 {
		if signal != nil {
			return ErrUnderlayUnavailable
		}
		return nil
	}
	var kind, size uintptr
	if signal != nil {
		kind, size = 1, unsafe.Sizeof(*signal)
	}
	if hr := comCall(sc4, 40, kind, size, uintptr(unsafe.Pointer(signal))); int32(hr) < 0 {
		return fmt.Errorf("SetHDRMetaData %#x", uint32(hr))
	}
	return nil
}

func (h *compositionUnderlay) render(s *d3dSurface, w, height int) error {
	const glRGBA16F = 0x881a
	if w != h.w || height != h.h {
		h.freeTarget(s)
		if hr := comCall(h.chain, 13, 2, uintptr(w), uintptr(height), dxgiRGBA16Float, 0); int32(hr) < 0 {
			return fmt.Errorf("ResizeBuffers %#x", uint32(hr))
		}
		if err := configureCompositionHDR(h.chain, dxgiRGBA16Float, h.hdrRequested.Load(), nil); err != nil {
			return err
		}
		desc := d3dTextureDesc{width: uint32(w), height: uint32(height), mipLevels: 1, arraySize: 1, format: dxgiRGBA16Float, sampleCount: 1, bindFlags: d3dBindTarget | d3dBindShader}
		t := &h.target
		if hr := comCall(s.device, 5, uintptr(unsafe.Pointer(&desc)), 0, uintptr(unsafe.Pointer(&t.texture))); int32(hr) < 0 || t.texture == 0 {
			return ErrUnderlayUnavailable
		}
		winCall(s.api.genTextures, 1, uintptr(unsafe.Pointer(&t.name)))
		t.object = winCall(s.api.register, s.interop, t.texture, uintptr(t.name), glTexture2D, wglAccessWriteDiscard)
		if t.object == 0 {
			return ErrUnderlayUnavailable
		}
		winCall(s.api.genFBO, 1, uintptr(unsafe.Pointer(&t.fbo)))
		h.w, h.h = w, height
	}
	t := &h.target
	if winCall(s.api.lock, s.interop, 1, uintptr(unsafe.Pointer(&t.object))) == 0 {
		return ErrUnderlayUnavailable
	}
	t.locked = true
	winCall(s.api.bindFBO, glFrameBuffer, uintptr(t.fbo))
	winCall(s.api.attach, glFrameBuffer, glColorAttachment0, glTexture2D, uintptr(t.name), 0)
	if winCall(s.api.check, glFrameBuffer) != glFrameBufferComplete {
		return ErrUnderlayUnavailable
	}
	s.args.Target = mpv.OpenGLFBO{FBO: int32(t.fbo), Width: int32(w), Height: int32(height), InternalFormat: glRGBA16F}
	if rc := s.args.Render(s.lib, 16); rc < 0 {
		return fmt.Errorf("render composition frame: %d", rc)
	}
	if err := s.unlock(t); err != nil {
		return err
	}
	var back uintptr
	if hr := comCall(h.chain, 9, 0, uintptr(unsafe.Pointer(&iidTexture2D)), uintptr(unsafe.Pointer(&back))); int32(hr) < 0 || back == 0 {
		return ErrUnderlayUnavailable
	}
	comCall(h.immediate, 47, back, t.texture)
	comRelease(&back)
	if hr := comCall(h.chain, 8, 1, 0); int32(hr) < 0 {
		return fmt.Errorf("Present %#x", uint32(hr))
	}
	h.setActive(true)
	return nil
}

func (h *compositionUnderlay) freeTarget(s *d3dSurface) {
	pool := texturePool{}
	pool.slots[0] = h.target
	s.releasePool(&pool, false)
	h.target = textureSlot{}
	h.w, h.h = 0, 0
}

func (h *compositionUnderlay) release(s *d3dSurface) {
	h.setActive(false)
	h.view.Store(0)
	h.freeTarget(s)
	comRelease(&h.immediate)
	comRelease(&h.chain)
}

func (h *compositionUnderlay) setActive(v bool) {
	if h.active.Swap(v) != v {
		h.engine.setUnderlayActive(v)
		if h.notify != nil {
			h.notify(v)
		}
	}
}
func (h *compositionUnderlay) Layout(_, _, w, height, _, scale float64) {
	if scale <= 0 {
		return
	}
	width, pixelHeight := int(w*scale), int(height*scale)
	if validSurfaceSize(width, pixelHeight) {
		h.surface.resize(width, pixelHeight)
	}
}

// scRGB uses the same linear color space for SDR and HDR content.
func (h *compositionUnderlay) SetHDR(enabled bool)           { h.hdrRequested.Store(enabled) }
func (h *compositionUnderlay) Active() bool                  { return h.active.Load() }
func (h *compositionUnderlay) Close()                        { h.once.Do(func() { close(h.stop) }) }
func (h *compositionUnderlay) NativeView() uintptr           { return h.view.Load() }
func (h *compositionUnderlay) PlatformView() ui.PlatformView { return h }
