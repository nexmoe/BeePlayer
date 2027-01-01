//go:build linux && !android

package render

import (
	"errors"
	"fmt"
	"os"
	"runtime"
	"sync"
	"unsafe"

	"github.com/ebitengine/purego"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/video"
	"github.com/nexmoe/BeePlayer/internal/mpv"
)

// The EGL context and every render operation are owned by asyncSurface's
// locked render thread. MyGo currently consumes CPU BGRA on Linux, so this
// path uses a GPU FBO and explicit readback; it is not a DMA-BUF zero-copy
// or native HDR presenter.
var eglAPI struct {
	once              sync.Once
	err               error
	egl, gl           uintptr
	wayland           uintptr
	getDisplay        func(uintptr) uintptr
	initialize        func(uintptr, *int32, *int32) uint32
	terminate         func(uintptr) uint32
	bindAPI           func(uint32) uint32
	chooseConfig      func(uintptr, *int32, *uintptr, int32, *int32) uint32
	createPbuffer     func(uintptr, uintptr, *int32) uintptr
	createContext     func(uintptr, uintptr, uintptr, *int32) uintptr
	makeCurrent       func(uintptr, uintptr, uintptr, uintptr) uint32
	destroyContext    func(uintptr, uintptr) uint32
	destroySurface    func(uintptr, uintptr) uint32
	getProc           func(*byte) uintptr
	platformDisplay   func(uint32, uintptr, *int32) uintptr
	waylandConnect    func(*byte) uintptr
	waylandDisconnect func(uintptr)
	genTextures       func(int32, *uint32)
	deleteTextures    func(int32, *uint32)
	bindTexture       func(uint32, uint32)
	texParameter      func(uint32, uint32, int32)
	texImage          func(uint32, int32, int32, int32, int32, int32, uint32, uint32, uintptr)
	genFBO            func(int32, *uint32)
	deleteFBO         func(int32, *uint32)
	bindFBO           func(uint32, uint32)
	bindBuffer        func(uint32, uint32)
	attach            func(uint32, uint32, uint32, uint32, int32)
	check             func(uint32) uint32
	readPixels        func(int32, int32, int32, int32, uint32, uint32, unsafe.Pointer)
	pixelStore        func(uint32, int32)
	getError          func() uint32
	getString         func(uint32) uintptr
}

var linuxGLGetProc = purego.NewCallback(func(_ uintptr, name *byte) uintptr {
	if name == nil {
		return 0
	}
	p := eglAPI.getProc(name)
	if p == 0 && eglAPI.gl != 0 {
		p, _ = purego.Dlsym(eglAPI.gl, cStringFromPointer(name))
	}
	return p
})

func cStringFromPointer(p *byte) string {
	if p == nil {
		return ""
	}
	n := 0
	for n < 4096 && *(*byte)(unsafe.Add(unsafe.Pointer(p), n)) != 0 {
		n++
	}
	return string(unsafe.Slice(p, n))
}

func loadEGL() error {
	eglAPI.once.Do(func() {
		defer func() {
			if p := recover(); p != nil {
				eglAPI.err = fmt.Errorf("load EGL: %v", p)
			}
		}()
		var err error
		eglAPI.egl, err = purego.Dlopen("libEGL.so.1", purego.RTLD_NOW|purego.RTLD_LOCAL)
		if err != nil {
			eglAPI.err = err
			return
		}
		eglAPI.gl, _ = purego.Dlopen("libGL.so.1", purego.RTLD_NOW|purego.RTLD_LOCAL)
		purego.RegisterLibFunc(&eglAPI.getDisplay, eglAPI.egl, "eglGetDisplay")
		purego.RegisterLibFunc(&eglAPI.initialize, eglAPI.egl, "eglInitialize")
		purego.RegisterLibFunc(&eglAPI.terminate, eglAPI.egl, "eglTerminate")
		purego.RegisterLibFunc(&eglAPI.bindAPI, eglAPI.egl, "eglBindAPI")
		purego.RegisterLibFunc(&eglAPI.chooseConfig, eglAPI.egl, "eglChooseConfig")
		purego.RegisterLibFunc(&eglAPI.createPbuffer, eglAPI.egl, "eglCreatePbufferSurface")
		purego.RegisterLibFunc(&eglAPI.createContext, eglAPI.egl, "eglCreateContext")
		purego.RegisterLibFunc(&eglAPI.makeCurrent, eglAPI.egl, "eglMakeCurrent")
		purego.RegisterLibFunc(&eglAPI.destroyContext, eglAPI.egl, "eglDestroyContext")
		purego.RegisterLibFunc(&eglAPI.destroySurface, eglAPI.egl, "eglDestroySurface")
		purego.RegisterLibFunc(&eglAPI.getProc, eglAPI.egl, "eglGetProcAddress")
		if wl, e := purego.Dlopen("libwayland-client.so.0", purego.RTLD_NOW|purego.RTLD_LOCAL); e == nil {
			if connect, e1 := purego.Dlsym(wl, "wl_display_connect"); e1 == nil {
				if disconnect, e2 := purego.Dlsym(wl, "wl_display_disconnect"); e2 == nil {
					name := []byte("eglGetPlatformDisplayEXT\x00")
					if platform := eglAPI.getProc(&name[0]); platform != 0 {
						eglAPI.wayland = wl
						purego.RegisterFunc(&eglAPI.waylandConnect, connect)
						purego.RegisterFunc(&eglAPI.waylandDisconnect, disconnect)
						purego.RegisterFunc(&eglAPI.platformDisplay, platform)
					}
				}
			}
		}
	})
	return eglAPI.err
}

func loadLinuxGL() (err error) {
	defer func() {
		if p := recover(); p != nil {
			err = fmt.Errorf("load OpenGL: %v", p)
		}
	}()
	for _, binding := range []struct {
		name   string
		target any
	}{
		{"glGenTextures", &eglAPI.genTextures}, {"glDeleteTextures", &eglAPI.deleteTextures},
		{"glBindTexture", &eglAPI.bindTexture}, {"glTexParameteri", &eglAPI.texParameter},
		{"glTexImage2D", &eglAPI.texImage}, {"glGenFramebuffers", &eglAPI.genFBO},
		{"glDeleteFramebuffers", &eglAPI.deleteFBO}, {"glBindFramebuffer", &eglAPI.bindFBO},
		{"glBindBuffer", &eglAPI.bindBuffer},
		{"glFramebufferTexture2D", &eglAPI.attach}, {"glCheckFramebufferStatus", &eglAPI.check},
		{"glReadPixels", &eglAPI.readPixels}, {"glPixelStorei", &eglAPI.pixelStore},
		{"glGetError", &eglAPI.getError}, {"glGetString", &eglAPI.getString},
	} {
		name := append([]byte(binding.name), 0)
		p := eglAPI.getProc(&name[0])
		if p == 0 && eglAPI.gl != 0 {
			p, _ = purego.Dlsym(eglAPI.gl, binding.name)
		}
		if p == 0 {
			return fmt.Errorf("missing OpenGL function %s", binding.name)
		}
		purego.RegisterFunc(binding.target, p)
	}
	return nil
}

type eglSurface struct {
	lib                                *mpv.Library
	display, drawable, gl, context, id uintptr
	wayland                            uintptr
	args                               mpv.OpenGLRenderArgs
	texture, fbo                       uint32
	w, h                               int
	buffers                            [frameSlots][]byte
}

var linuxGLOnce sync.Once
var linuxGLErr error

func newEGLSurface(lib *mpv.Library, handle uintptr, signal chan struct{}) (_ *eglSurface, err error) {
	if lib == nil || handle == 0 {
		return nil, errors.New("invalid mpv handle")
	}
	if err = loadEGL(); err != nil {
		return nil, err
	}
	s := &eglSurface{lib: lib, id: uintptr(callbackID.Add(1))}
	defer func() {
		if err != nil {
			s.Close()
		}
	}()
	if os.Getenv("WAYLAND_DISPLAY") != "" && eglAPI.waylandConnect != nil && eglAPI.platformDisplay != nil {
		s.wayland = eglAPI.waylandConnect(nil)
		if s.wayland != 0 {
			s.display = eglAPI.platformDisplay(0x31d8, s.wayland, nil)
		}
	}
	if s.display == 0 {
		if s.wayland != 0 {
			eglAPI.waylandDisconnect(s.wayland)
			s.wayland = 0
		}
		s.display = eglAPI.getDisplay(0)
	}
	initialized := s.display != 0 && eglAPI.initialize(s.display, nil, nil) != 0
	if !initialized && s.wayland != 0 {
		if s.display != 0 {
			eglAPI.terminate(s.display)
		}
		eglAPI.waylandDisconnect(s.wayland)
		s.wayland = 0
		s.display = 0
		if os.Getenv("DISPLAY") != "" {
			s.display = eglAPI.getDisplay(0)
			initialized = s.display != 0 && eglAPI.initialize(s.display, nil, nil) != 0
		}
	}
	if !initialized {
		return nil, errors.New("initialize EGL display")
	}
	if eglAPI.bindAPI(0x30a2) == 0 {
		return nil, errors.New("bind desktop OpenGL")
	}
	configAttrs := [...]int32{0x3033, 1, 0x3040, 8, 0x3024, 8, 0x3023, 8, 0x3022, 8, 0x3038}
	var config uintptr
	var count int32
	if eglAPI.chooseConfig(s.display, &configAttrs[0], &config, 1, &count) == 0 || count == 0 {
		return nil, errors.New("choose EGL pbuffer config")
	}
	pbufferAttrs := [...]int32{0x3057, 1, 0x3056, 1, 0x3038}
	s.drawable = eglAPI.createPbuffer(s.display, config, &pbufferAttrs[0])
	if s.drawable == 0 {
		return nil, errors.New("create EGL pbuffer")
	}
	contextAttrs := [...]int32{0x3098, 3, 0x30fb, 3, 0x30fd, 1, 0x3038}
	s.gl = eglAPI.createContext(s.display, config, 0, &contextAttrs[0])
	if s.gl == 0 || eglAPI.makeCurrent(s.display, s.drawable, s.drawable, s.gl) == 0 {
		return nil, errors.New("create or activate EGL OpenGL context")
	}
	linuxGLOnce.Do(func() { linuxGLErr = loadLinuxGL() })
	if linuxGLErr != nil {
		return nil, linuxGLErr
	}
	renderer := cStringFromPointer((*byte)(foreignPointer(eglAPI.getString(0x1f01))))
	if softwareGLRenderer(renderer) {
		return nil, fmt.Errorf("EGL renderer is not hardware accelerated: %s", renderer)
	}
	var rc int32
	s.context, rc = lib.CreateOpenGLRenderContext(handle, linuxGLGetProc)
	if rc < 0 {
		return nil, fmt.Errorf("create mpv EGL render context: %d", rc)
	}
	s.args.Init(s.context)
	surfaceCallbacks.Store(s.id, signal)
	lib.RenderContextSetUpdateCallback(s.context, renderCallback, s.id)
	return s, nil
}

func (s *eglSurface) Update() uint64 { return s.args.Update(s.lib) }
func (s *eglSurface) Skip()          { s.args.Skip(s.lib) }
func (s *eglSurface) ReportSwap()    { s.args.ReportSwap(s.lib) }

func (s *eglSurface) resize(w, h int) error {
	if s.texture == 0 {
		eglAPI.genTextures(1, &s.texture)
		eglAPI.genFBO(1, &s.fbo)
	}
	if s.texture == 0 || s.fbo == 0 {
		return errors.New("allocate EGL framebuffer")
	}
	eglAPI.bindTexture(0x0de1, s.texture)
	eglAPI.texParameter(0x0de1, 0x2801, 0x2601)
	eglAPI.texParameter(0x0de1, 0x2800, 0x2601)
	eglAPI.texImage(0x0de1, 0, 0x8058, int32(w), int32(h), 0, 0x80e1, 0x1401, 0)
	eglAPI.bindFBO(0x8d40, s.fbo)
	eglAPI.attach(0x8d40, 0x8ce0, 0x0de1, s.texture, 0)
	if status := eglAPI.check(0x8d40); status != 0x8cd5 {
		return fmt.Errorf("EGL framebuffer incomplete: %#x", status)
	}
	if code := eglAPI.getError(); code != 0 {
		return fmt.Errorf("allocate EGL framebuffer: %#x", code)
	}
	s.w, s.h = w, h
	return nil
}

func (s *eglSurface) Render(w, h, slot int) (ui.VideoPicture, error) {
	if s.context == 0 || !validSurfaceSize(w, h) || slot < 0 || slot >= frameSlots {
		return ui.VideoPicture{}, errors.New("invalid EGL render target")
	}
	if s.w != w || s.h != h {
		if err := s.resize(w, h); err != nil {
			return ui.VideoPicture{}, err
		}
	}
	stride := w * 4
	if len(s.buffers[slot]) != stride*h {
		s.buffers[slot] = make([]byte, stride*h)
	}
	pix := s.buffers[slot]
	s.args.Target = mpv.OpenGLFBO{FBO: int32(s.fbo), Width: int32(w), Height: int32(h), InternalFormat: 0x8058}
	if rc := s.args.Render(s.lib, 8); rc < 0 {
		return ui.VideoPicture{}, fmt.Errorf("render EGL frame: %d", rc)
	}
	eglAPI.bindFBO(0x8d40, s.fbo)
	eglAPI.bindBuffer(0x88eb, 0) // GL_PIXEL_PACK_BUFFER
	eglAPI.pixelStore(0x0d05, 1)
	eglAPI.pixelStore(0x0d02, 0) // GL_PACK_ROW_LENGTH
	eglAPI.pixelStore(0x0d03, 0) // GL_PACK_SKIP_ROWS
	eglAPI.pixelStore(0x0d04, 0) // GL_PACK_SKIP_PIXELS
	eglAPI.readPixels(0, 0, int32(w), int32(h), 0x80e1, 0x1401, unsafe.Pointer(&pix[0]))
	runtime.KeepAlive(pix)
	if code := eglAPI.getError(); code != 0 {
		return ui.VideoPicture{}, fmt.Errorf("read EGL frame: %#x", code)
	}
	for i := 3; i < len(pix); i += 4 {
		pix[i] = 255
	}
	return video.PictureBGRA(pix, stride, w, h), nil
}

func (s *eglSurface) Close() {
	if s.context != 0 {
		s.lib.RenderContextSetUpdateCallback(s.context, 0, 0)
		surfaceCallbacks.Delete(s.id)
		s.lib.RenderContextFree(s.context)
		s.context = 0
	}
	if s.fbo != 0 {
		eglAPI.deleteFBO(1, &s.fbo)
		s.fbo = 0
	}
	if s.texture != 0 {
		eglAPI.deleteTextures(1, &s.texture)
		s.texture = 0
	}
	if s.display != 0 && s.gl != 0 {
		eglAPI.makeCurrent(s.display, 0, 0, 0)
		eglAPI.destroyContext(s.display, s.gl)
		s.gl = 0
	}
	if s.display != 0 && s.drawable != 0 {
		eglAPI.destroySurface(s.display, s.drawable)
		s.drawable = 0
	}
	if s.wayland != 0 {
		if s.display != 0 {
			eglAPI.terminate(s.display)
		}
		eglAPI.waylandDisconnect(s.wayland)
		s.wayland = 0
	}
	// EGL displays can also be in use by MyGo. Do not terminate a shared
	// display behind another component's contexts.
	s.buffers = [frameSlots][]byte{}
}
