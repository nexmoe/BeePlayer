//go:build darwin

package render

import (
	"errors"
	"fmt"
	"runtime"
	"sync"
	"unsafe"

	"github.com/ebitengine/purego"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/video"
	"github.com/nexmoe/BeePlayer/internal/mpv"
)

var macGL struct {
	once               sync.Once
	err                error
	library            uintptr
	choose             func(*int32, *uintptr, *int32) int32
	destroyPixelFormat func(uintptr) int32
	create             func(uintptr, uintptr, *uintptr) int32
	destroy            func(uintptr) int32
	current            func(uintptr) int32
	image              func(uintptr, uint32, uint32, int32, int32, uint32, uint32, uintptr, uint32) int32
	genTextures        func(int32, *uint32)
	deleteTextures     func(int32, *uint32)
	bindTexture        func(uint32, uint32)
	texParameteri      func(uint32, uint32, int32)
	genFBO             func(int32, *uint32)
	deleteFBO          func(int32, *uint32)
	bindFBO            func(uint32, uint32)
	attach             func(uint32, uint32, uint32, uint32, int32)
	check              func(uint32) uint32
	finish             func()
}
var glGetProc = purego.NewCallback(func(_ uintptr, name *byte) uintptr {
	if name == nil {
		return 0
	}
	n := 0
	for *(*byte)(unsafe.Add(unsafe.Pointer(name), n)) != 0 {
		n++
	}
	sym := string(unsafe.Slice(name, n))
	p, _ := purego.Dlsym(macGL.library, sym)
	return p
})

func loadGL() error {
	macGL.once.Do(func() {
		defer func() {
			if v := recover(); v != nil {
				macGL.err = fmt.Errorf("load CGL: %v", v)
			}
		}()
		h, err := purego.Dlopen("/System/Library/Frameworks/OpenGL.framework/OpenGL", purego.RTLD_NOW|purego.RTLD_LOCAL)
		if err != nil {
			macGL.err = err
			return
		}
		macGL.library = h
		purego.RegisterLibFunc(&macGL.choose, h, "CGLChoosePixelFormat")
		purego.RegisterLibFunc(&macGL.destroyPixelFormat, h, "CGLDestroyPixelFormat")
		purego.RegisterLibFunc(&macGL.create, h, "CGLCreateContext")
		purego.RegisterLibFunc(&macGL.destroy, h, "CGLDestroyContext")
		purego.RegisterLibFunc(&macGL.current, h, "CGLSetCurrentContext")
		purego.RegisterLibFunc(&macGL.image, h, "CGLTexImageIOSurface2D")
		purego.RegisterLibFunc(&macGL.genTextures, h, "glGenTextures")
		purego.RegisterLibFunc(&macGL.deleteTextures, h, "glDeleteTextures")
		purego.RegisterLibFunc(&macGL.bindTexture, h, "glBindTexture")
		purego.RegisterLibFunc(&macGL.texParameteri, h, "glTexParameteri")
		purego.RegisterLibFunc(&macGL.genFBO, h, "glGenFramebuffers")
		purego.RegisterLibFunc(&macGL.deleteFBO, h, "glDeleteFramebuffers")
		purego.RegisterLibFunc(&macGL.bindFBO, h, "glBindFramebuffer")
		purego.RegisterLibFunc(&macGL.attach, h, "glFramebufferTexture2D")
		purego.RegisterLibFunc(&macGL.check, h, "glCheckFramebufferStatus")
		purego.RegisterLibFunc(&macGL.finish, h, "glFinish")
	})
	return macGL.err
}

type glSurface struct {
	lib         *mpv.Library
	context, gl uintptr
	id          uintptr
	wake        chan struct{}
	stop, done  chan struct{}
	pool        pixelBufferSurface
	textures    [3]uint32
	fbos        [3]uint32
}

func newGLSurface(lib *mpv.Library, handle uintptr, wake func()) (*glSurface, error) {
	if err := loadPixelBuffers(); err != nil {
		return nil, err
	}
	if err := loadGL(); err != nil {
		return nil, err
	}
	attrs := []int32{99, 0x3200, 73, 96, 0}
	var pix uintptr
	var count int32
	if rc := macGL.choose(&attrs[0], &pix, &count); rc != 0 || pix == 0 {
		return nil, fmt.Errorf("choose CGL pixel format: %d", rc)
	}
	defer macGL.destroyPixelFormat(pix)
	s := &glSurface{lib: lib, id: uintptr(callbackID.Add(1)), wake: make(chan struct{}, 1), stop: make(chan struct{}), done: make(chan struct{})}
	if rc := macGL.create(pix, 0, &s.gl); rc != 0 || s.gl == 0 {
		return nil, fmt.Errorf("create CGL context: %d", rc)
	}
	if rc := macGL.current(s.gl); rc != 0 {
		macGL.destroy(s.gl)
		return nil, fmt.Errorf("activate CGL: %d", rc)
	}
	api := []byte{'o', 'p', 'e', 'n', 'g', 'l', 0}
	init := struct{ GetProc, Context uintptr }{glGetProc, 0}
	params := []mpv.RenderParam{{Type: 1, Data: unsafe.Pointer(&api[0])}, {Type: 2, Data: unsafe.Pointer(&init)}, {}}
	rc := lib.RenderContextCreate(&s.context, handle, &params[0])
	runtime.KeepAlive(api)
	runtime.KeepAlive(init)
	runtime.KeepAlive(params)
	if rc < 0 {
		macGL.destroy(s.gl)
		return nil, fmt.Errorf("create OpenGL render context: %d", rc)
	}
	surfaceCallbacks.Store(s.id, s.wake)
	lib.RenderContextSetUpdateCallback(s.context, renderCallback, s.id)
	go func() {
		defer close(s.done)
		for {
			select {
			case <-s.wake:
				if wake != nil {
					wake()
				}
			case <-s.stop:
				return
			}
		}
	}()
	return s, nil
}
func (s *glSurface) Update() uint64 {
	return s.lib.RenderContextUpdate(s.context)
}
func (s *glSurface) freeTargets() {
	macGL.deleteFBO(3, &s.fbos[0])
	macGL.deleteTextures(3, &s.textures[0])
	s.fbos = [3]uint32{}
	s.textures = [3]uint32{}
}
func (s *glSurface) allocateTargets(w, h int) error {
	s.freeTargets()
	if err := s.pool.allocate(w, h); err != nil {
		return err
	}
	const textureRect = 0x84f5
	const framebuffer = 0x8d40
	macGL.genTextures(3, &s.textures[0])
	macGL.genFBO(3, &s.fbos[0])
	for i, p := range s.pool.pool {
		macGL.bindTexture(textureRect, s.textures[i])
		macGL.texParameteri(textureRect, 0x2801, 0x2601)
		macGL.texParameteri(textureRect, 0x2800, 0x2601)
		if rc := macGL.image(s.gl, textureRect, 0x1908, int32(w), int32(h), 0x80e1, 0x8367, coreVideo.ioSurface(p), 0); rc != 0 {
			s.freeTargets()
			return fmt.Errorf("bind IOSurface: %d", rc)
		}
		macGL.bindFBO(framebuffer, s.fbos[i])
		macGL.attach(framebuffer, 0x8ce0, textureRect, s.textures[i], 0)
		if status := macGL.check(framebuffer); status != 0x8cd5 {
			s.freeTargets()
			return fmt.Errorf("incomplete framebuffer: %x", status)
		}
	}
	return nil
}
func (s *glSurface) Render(w, h int) (ui.VideoPicture, error) {
	if w <= 0 || h <= 0 || w > 16384 || h > 16384 {
		return ui.VideoPicture{}, errors.New("invalid surface size")
	}
	if s.pool.width != w || s.pool.height != h {
		if err := s.allocateTargets(w, h); err != nil {
			return ui.VideoPicture{}, err
		}
	}
	s.pool.index = (s.pool.index + 1) % 3
	p := s.pool.pool[s.pool.index]
	fbo := s.fbos[s.pool.index]
	macGL.bindFBO(0x8d40, fbo)
	target := struct{ FBO, W, H, Format int32 }{int32(fbo), int32(w), int32(h), 0}
	// Metal samples the IOSurface rows in the order mpv writes them.
	flip := int32(0)
	params := []mpv.RenderParam{{Type: 3, Data: unsafe.Pointer(&target)}, {Type: 4, Data: unsafe.Pointer(&flip)}, {}}
	rc := s.lib.RenderContextRender(s.context, &params[0])
	runtime.KeepAlive(target)
	runtime.KeepAlive(flip)
	runtime.KeepAlive(params)
	if rc < 0 {
		return ui.VideoPicture{}, fmt.Errorf("render OpenGL frame: %d", rc)
	}
	macGL.finish()
	s.lib.RenderContextReportSwap(s.context)
	return video.PicturePixelBuffer(p), nil
}
func (s *glSurface) Close() {
	s.lib.RenderContextSetUpdateCallback(s.context, 0, 0)
	surfaceCallbacks.Delete(s.id)
	close(s.stop)
	<-s.done
	s.freeTargets()
	s.lib.RenderContextFree(s.context)
	macGL.current(0)
	macGL.destroy(s.gl)
	s.pool.freePool()
}
