//go:build windows

package render

import (
	"errors"
	"fmt"
	"runtime"
	"strings"
	"syscall"
	"unsafe"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/video"
	"github.com/nexmoe/BeePlayer/internal/logger"
	"github.com/nexmoe/BeePlayer/internal/mpv"
	"golang.org/x/sys/windows"
)

var (
	winGL        = windows.NewLazySystemDLL("opengl32.dll")
	winD3D11     = windows.NewLazySystemDLL("d3d11.dll")
	winUser      = windows.NewLazySystemDLL("user32.dll")
	winGDI       = windows.NewLazySystemDLL("gdi32.dll")
	wglGetProc   = winGL.NewProc("wglGetProcAddress")
	wglCreate    = winGL.NewProc("wglCreateContext")
	wglMake      = winGL.NewProc("wglMakeCurrent")
	wglDelete    = winGL.NewProc("wglDeleteContext")
	iidResource1 = windows.GUID{Data1: 0x30961379, Data2: 0x4609, Data3: 0x4A41, Data4: [8]byte{0x99, 0x8E, 0x54, 0xFE, 0x56, 0x7E, 0xE0, 0xC1}}
	iidKeyed     = windows.GUID{Data1: 0x9D8E1289, Data2: 0xD7B3, Data3: 0x465F, Data4: [8]byte{0x81, 0x26, 0x25, 0x0E, 0x34, 0x9A, 0xF8, 0x5D}}
)

const (
	d3dDriverHardware     = 1
	d3dBGRASupport        = 0x20
	d3dSDKVersion         = 7
	dxgiBGRA8             = 87
	d3dBindTarget         = 0x20
	d3dBindShader         = 0x08
	d3dSharedKeyedMutex   = 0x100
	d3dSharedNTHandle     = 0x800
	dxgiSharedReadWrite   = 0x80000001
	wglAccessWriteDiscard = 2
	glTexture2D           = 0x0de1
	glFrameBuffer         = 0x8d40
	glColorAttachment0    = 0x8ce0
	glFrameBufferComplete = 0x8cd5
	glRGBA8               = 0x8058
)

type winPixelFormat struct {
	size, version                                                                       uint16
	flags                                                                               uint32
	pixelType, colorBits, redBits, redShift, greenBits, greenShift, blueBits, blueShift uint8
	alphaBits, alphaShift, accumBits, accumRed, accumGreen, accumBlue, accumAlpha       uint8
	depthBits, stencilBits, auxBuffers, layerType, reserved                             uint8
	layerMask, visibleMask, damageMask                                                  uint32
}

type d3dTextureDesc struct {
	width, height, mipLevels, arraySize, format                        uint32
	sampleCount, sampleQuality, usage, bindFlags, cpuAccess, miscFlags uint32
}

type textureSlot struct {
	texture, mutex   uintptr
	handle           windows.Handle
	object           uintptr
	name, fbo        uint32
	locked, acquired bool
	picture          ui.VideoPicture
}

type texturePool struct {
	w, h  int
	slots [frameSlots]textureSlot
}

type wglInterop struct {
	closeDevice, register, unregister, lock, unlock                        uintptr
	genTextures, deleteTextures, genFBO, deleteFBO, bindFBO, attach, check uintptr
}

type d3dSurface struct {
	lib             *mpv.Library
	context, id     uintptr
	window, dc, gl  uintptr
	device, interop uintptr
	api             wglInterop
	args            mpv.OpenGLRenderArgs
	pool            texturePool
	retiredTextures []windows.Handle
	underlay        *compositionUnderlay
	hdr             bool
}

func newPlatformSurface(lib *mpv.Library, handle uintptr, ctrl *mpv.Controller, signal chan struct{}) (FrameSurface, error) {
	s, err := newD3DSurface(lib, handle, signal)
	if err != nil {
		logger.Logf(logger.General, logger.LevelDebug, "D3D11/WGL unavailable; using software rendering: %v", err)
		return newSoftwareSurface(lib, handle, signal)
	}
	logger.Logf(logger.General, logger.LevelDebug, "video render backend: D3D11/WGL shared textures")
	return &fallbackSurface{primary: s, lib: lib, handle: handle, ctrl: ctrl, signal: signal}, nil
}

//go:uintptrescapes
func winCall(fn uintptr, args ...uintptr) uintptr {
	r, _, _ := syscall.SyscallN(fn, args...)
	return r
}

//go:uintptrescapes
func comCall(obj uintptr, index int, args ...uintptr) uintptr {
	table := *(*uintptr)(foreignPointer(obj))
	method := *(*uintptr)(unsafe.Add(foreignPointer(table), index*int(unsafe.Sizeof(table))))
	var callArgs [10]uintptr
	callArgs[0] = obj
	n := copy(callArgs[1:], args)
	r, _, _ := syscall.SyscallN(method, callArgs[:n+1]...)
	return r
}

func comRelease(obj *uintptr) {
	if *obj != 0 {
		comCall(*obj, 2)
		*obj = 0
	}
}

func wglProc(name *byte) uintptr {
	p, _, _ := wglGetProc.Call(uintptr(unsafe.Pointer(name)))
	if p > 3 && p != ^uintptr(0) {
		return p
	}
	proc := winGL.NewProc(windows.BytePtrToString(name))
	if proc.Find() != nil {
		return 0
	}
	return proc.Addr()
}

func findWGL(name string) uintptr {
	p, _ := windows.BytePtrFromString(name)
	addr := wglProc(p)
	runtime.KeepAlive(p)
	return addr
}

var windowsGLGetProc = syscall.NewCallback(func(_ uintptr, name uintptr) uintptr {
	if name == 0 {
		return 0
	}
	return wglProc((*byte)(foreignPointer(name)))
})

func (s *d3dSurface) createWGL() error {
	// A hidden bootstrap HWND gives WGL a pixel format. It is never shown,
	// and GL draws only to registered textures, never to the window.
	class, _ := windows.UTF16PtrFromString("STATIC")
	s.window, _, _ = winUser.NewProc("CreateWindowExW").Call(0, uintptr(unsafe.Pointer(class)), 0,
		0x80000000, 0, 0, 1, 1, 0, 0, 0, 0) // WS_POPUP without WS_VISIBLE
	runtime.KeepAlive(class)
	if s.window == 0 {
		return errors.New("create WGL bootstrap window")
	}
	s.dc, _, _ = winUser.NewProc("GetDC").Call(s.window)
	if s.dc == 0 {
		return errors.New("get WGL device context")
	}
	pfd := winPixelFormat{version: 1, flags: 0x24, colorBits: 32, alphaBits: 8}
	pfd.size = uint16(unsafe.Sizeof(pfd))
	index, _, _ := winGDI.NewProc("ChoosePixelFormat").Call(s.dc, uintptr(unsafe.Pointer(&pfd)))
	if index == 0 {
		return errors.New("choose WGL pixel format")
	}
	ok, _, _ := winGDI.NewProc("SetPixelFormat").Call(s.dc, index, uintptr(unsafe.Pointer(&pfd)))
	runtime.KeepAlive(&pfd)
	if ok == 0 {
		return errors.New("set WGL pixel format")
	}
	s.gl, _, _ = wglCreate.Call(s.dc)
	if s.gl == 0 {
		return errors.New("create WGL context")
	}
	if ok, _, _ = wglMake.Call(s.dc, s.gl); ok == 0 {
		return errors.New("make WGL context current")
	}
	return nil
}

func (s *d3dSurface) openInterop() error {
	extensions := findWGL("wglGetExtensionsStringARB")
	if extensions == 0 {
		return errors.New("WGL extension enumeration unavailable")
	}
	names := (*byte)(foreignPointer(winCall(extensions, s.dc)))
	if names == nil || !strings.Contains(" "+windows.BytePtrToString(names)+" ", " WGL_NV_DX_interop2 ") {
		return errors.New("WGL_NV_DX_interop2 unavailable")
	}
	for _, binding := range []struct {
		dst  *uintptr
		name string
	}{
		{&s.api.closeDevice, "wglDXCloseDeviceNV"}, {&s.api.register, "wglDXRegisterObjectNV"},
		{&s.api.unregister, "wglDXUnregisterObjectNV"}, {&s.api.lock, "wglDXLockObjectsNV"},
		{&s.api.unlock, "wglDXUnlockObjectsNV"}, {&s.api.genTextures, "glGenTextures"},
		{&s.api.deleteTextures, "glDeleteTextures"}, {&s.api.genFBO, "glGenFramebuffers"},
		{&s.api.deleteFBO, "glDeleteFramebuffers"}, {&s.api.bindFBO, "glBindFramebuffer"},
		{&s.api.attach, "glFramebufferTexture2D"}, {&s.api.check, "glCheckFramebufferStatus"},
	} {
		*binding.dst = findWGL(binding.name)
		if *binding.dst == 0 {
			return fmt.Errorf("%s unavailable", binding.name)
		}
	}
	open := findWGL("wglDXOpenDeviceNV")
	if open == 0 {
		return errors.New("wglDXOpenDeviceNV unavailable")
	}
	s.interop = winCall(open, s.device)
	if s.interop == 0 {
		return errors.New("open D3D11 device in WGL")
	}
	return nil
}

func newD3DSurface(lib *mpv.Library, handle uintptr, signal chan struct{}) (_ *d3dSurface, err error) {
	s := &d3dSurface{lib: lib, id: uintptr(callbackID.Add(1))}
	defer func() {
		if err != nil {
			s.Close()
		}
	}()
	if err = s.createWGL(); err != nil {
		return nil, err
	}
	create := winD3D11.NewProc("D3D11CreateDevice")
	if err = create.Find(); err != nil {
		return nil, err
	}
	hr, _, _ := create.Call(0, d3dDriverHardware, 0, d3dBGRASupport, 0, 0, d3dSDKVersion,
		uintptr(unsafe.Pointer(&s.device)), 0, 0)
	if int32(hr) < 0 || s.device == 0 {
		return nil, fmt.Errorf("D3D11CreateDevice: %#x", uint32(hr))
	}
	if err = s.openInterop(); err != nil {
		return nil, err
	}
	// Confirm registration and locking on this driver before consuming mpv's
	// single render context. The first actual viewport replaces this pool.
	if err = s.allocate(16, 16); err != nil {
		return nil, err
	}
	s.releasePool(&s.pool, false)
	var rc int32
	s.context, rc = lib.CreateOpenGLRenderContext(handle, windowsGLGetProc)
	if rc < 0 {
		return nil, fmt.Errorf("create WGL mpv render context: %d", rc)
	}
	s.args.Init(s.context)
	surfaceCallbacks.Store(s.id, signal)
	lib.RenderContextSetUpdateCallback(s.context, renderCallback, s.id)
	return s, nil
}

func (s *d3dSurface) allocate(w, h int) error {
	pool := texturePool{w: w, h: h}
	for i := range pool.slots {
		if err := s.createSlot(&pool.slots[i], w, h); err != nil {
			s.releasePool(&pool, false)
			return err
		}
	}
	s.releasePool(&s.pool, true)
	s.pool = pool
	return nil
}

func (s *d3dSurface) createSlot(slot *textureSlot, w, h int) error {
	// SHARED and SHARED_KEYEDMUTEX are mutually exclusive. MyGo imports NT
	// handles via OpenSharedResource1 and acquires the keyed mutex on key 0.
	desc := d3dTextureDesc{width: uint32(w), height: uint32(h), mipLevels: 1, arraySize: 1,
		format: dxgiBGRA8, sampleCount: 1, bindFlags: d3dBindTarget | d3dBindShader,
		miscFlags: d3dSharedNTHandle | d3dSharedKeyedMutex}
	if hr := comCall(s.device, 5, uintptr(unsafe.Pointer(&desc)), 0, uintptr(unsafe.Pointer(&slot.texture))); int32(hr) < 0 {
		return fmt.Errorf("create shared D3D11 texture: %#x", uint32(hr))
	}
	var resource uintptr
	if hr := comCall(slot.texture, 0, uintptr(unsafe.Pointer(&iidResource1)), uintptr(unsafe.Pointer(&resource))); int32(hr) < 0 {
		return fmt.Errorf("query IDXGIResource1: %#x", uint32(hr))
	}
	defer comRelease(&resource)
	if hr := comCall(resource, 13, 0, dxgiSharedReadWrite, 0, uintptr(unsafe.Pointer(&slot.handle))); int32(hr) < 0 {
		return fmt.Errorf("create D3D11 shared NT handle: %#x", uint32(hr))
	}
	if hr := comCall(slot.texture, 0, uintptr(unsafe.Pointer(&iidKeyed)), uintptr(unsafe.Pointer(&slot.mutex))); int32(hr) < 0 {
		return fmt.Errorf("query IDXGIKeyedMutex: %#x", uint32(hr))
	}
	winCall(s.api.genTextures, 1, uintptr(unsafe.Pointer(&slot.name)))
	if slot.name == 0 {
		return errors.New("allocate WGL texture name")
	}
	slot.object = winCall(s.api.register, s.interop, slot.texture, uintptr(slot.name), glTexture2D, wglAccessWriteDiscard)
	if slot.object == 0 {
		return errors.New("register D3D11 texture in WGL")
	}
	if err := s.lock(slot); err != nil {
		return err
	}
	winCall(s.api.genFBO, 1, uintptr(unsafe.Pointer(&slot.fbo)))
	if slot.fbo == 0 {
		return errors.Join(errors.New("allocate WGL framebuffer"), s.unlock(slot))
	}
	winCall(s.api.bindFBO, glFrameBuffer, uintptr(slot.fbo))
	winCall(s.api.attach, glFrameBuffer, glColorAttachment0, glTexture2D, uintptr(slot.name), 0)
	status := winCall(s.api.check, glFrameBuffer)
	err := s.unlock(slot)
	if status != glFrameBufferComplete {
		return fmt.Errorf("incomplete WGL framebuffer: %#x", status)
	}
	slot.picture = video.PictureD3D11(video.ShareTexture(uintptr(slot.handle)), w, h, nil)
	return err
}

func (s *d3dSurface) lock(slot *textureSlot) error {
	if hr := comCall(slot.mutex, 8, 0, 16); hr != 0 {
		return fmt.Errorf("acquire shared texture key 0: %#x", uint32(hr))
	}
	slot.acquired = true
	if winCall(s.api.lock, s.interop, 1, uintptr(unsafe.Pointer(&slot.object))) == 0 {
		_ = s.unlock(slot)
		return errors.New("lock WGL shared texture")
	}
	slot.locked = true
	return nil
}

func (s *d3dSurface) unlock(slot *textureSlot) error {
	var err error
	if slot.locked {
		if winCall(s.api.unlock, s.interop, 1, uintptr(unsafe.Pointer(&slot.object))) == 0 {
			err = errors.New("unlock WGL shared texture")
		} else {
			slot.locked = false
		}
	}
	if slot.acquired {
		if hr := comCall(slot.mutex, 9, 0); hr != 0 {
			err = errors.Join(err, fmt.Errorf("release shared texture key 0: %#x", uint32(hr)))
		} else {
			slot.acquired = false
		}
	}
	return err
}

func (s *d3dSurface) Update() uint64 { return s.args.Update(s.lib) }
func (s *d3dSurface) Skip()          { s.args.Skip(s.lib) }
func (s *d3dSurface) ReportSwap()    { s.args.ReportSwap(s.lib) }

func (s *d3dSurface) supportsHDR() bool                       { return true }
func (s *d3dSurface) setHDR(enabled bool, _ *nativePresenter) { s.hdr = enabled }

func (s *d3dSurface) Render(w, h, index int) (ui.VideoPicture, error) {
	if !validSurfaceSize(w, h) {
		return ui.VideoPicture{}, errors.New("invalid surface size")
	}
	if host := s.underlay; host != nil && s.hdr {
		if err := host.render(s, w, h); err == nil {
			return ui.VideoPicture{}, nil
		} else {
			host.release(s)
			s.underlay = nil
			host.Close()
			if host.notify != nil {
				host.notify(false)
			}
			logger.Logf(logger.General, logger.LevelDebug, "DirectComposition video unavailable: %v", err)
			// The render worker restores the color options before drawing
			// another shared frame. Keep the last valid SDR picture meanwhile.
			return ui.VideoPicture{}, err
		}
	}

	if s.pool.w != w || s.pool.h != h {
		if err := s.allocate(w, h); err != nil {
			return ui.VideoPicture{}, err
		}
	}
	slot := &s.pool.slots[index]
	if err := s.lock(slot); err != nil {
		return ui.VideoPicture{}, err
	}
	s.args.Target = mpv.OpenGLFBO{FBO: int32(slot.fbo), Width: int32(w), Height: int32(h), InternalFormat: glRGBA8}
	rc := s.args.Render(s.lib, 8)
	// NV_DX_interop2 orders GL writes before D3D access at unlock. The
	// keyed mutex then allows MyGo's device to sample the same texture.
	err := s.unlock(slot)
	if rc < 0 {
		err = errors.Join(err, fmt.Errorf("render WGL frame: %d", rc))
	}
	return slot.picture, err
}

func (s *d3dSurface) releasePool(pool *texturePool, keepHandles bool) {
	for i := range pool.slots {
		slot := &pool.slots[i]
		_ = s.unlock(slot)
		if slot.fbo != 0 {
			winCall(s.api.deleteFBO, 1, uintptr(unsafe.Pointer(&slot.fbo)))
		}
		if slot.object != 0 {
			winCall(s.api.unregister, s.interop, slot.object)
		}
		if slot.name != 0 {
			winCall(s.api.deleteTextures, 1, uintptr(unsafe.Pointer(&slot.name)))
		}
		if slot.handle != 0 {
			if keepHandles {
				s.retiredTextures = append(s.retiredTextures, slot.handle)
			} else {
				_ = windows.CloseHandle(slot.handle)
			}
		}
		comRelease(&slot.mutex)
		comRelease(&slot.texture)
	}
	*pool = texturePool{}
}

func (s *d3dSurface) retire() {
	if s.underlay != nil {
		s.underlay.release(s)
		s.underlay = nil
	}
	if s.context != 0 {
		s.lib.RenderContextSetUpdateCallback(s.context, 0, 0)
		surfaceCallbacks.Delete(s.id)
		s.lib.RenderContextFree(s.context)
		s.context = 0
	}
	s.releasePool(&s.pool, true)
	if s.interop != 0 {
		winCall(s.api.closeDevice, s.interop)
		s.interop = 0
	}
	comRelease(&s.device)
	if s.gl != 0 {
		wglMake.Call(0, 0)
		wglDelete.Call(s.gl)
		s.gl = 0
	}
	if s.dc != 0 {
		winUser.NewProc("ReleaseDC").Call(s.window, s.dc)
		s.dc = 0
	}
	if s.window != 0 {
		winUser.NewProc("DestroyWindow").Call(s.window)
		s.window = 0
	}
}

func (s *d3dSurface) Close() {
	s.retire()
	for _, handle := range s.retiredTextures {
		_ = windows.CloseHandle(handle)
	}
	s.retiredTextures = nil
}
