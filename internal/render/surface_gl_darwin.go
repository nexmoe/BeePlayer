//go:build darwin && !ios

package render

import (
	"errors"
	"fmt"
	"sync"
	"time"
	"unsafe"

	"github.com/ebitengine/purego"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/video"
	"github.com/nexmoe/BeePlayer/internal/logger"
	"github.com/nexmoe/BeePlayer/internal/mpv"
)

func newPlatformSurface(lib *mpv.Library, handle uintptr, ctrl *mpv.Controller, signal chan struct{}) (FrameSurface, error) {
	gl, err := newGLSurface(lib, handle, signal)
	if err == nil {
		logger.Logf(logger.General, logger.LevelDebug, "video render backend: CGL/IOSurface")
		return &fallbackSurface{primary: gl, lib: lib, handle: handle, ctrl: ctrl, signal: signal}, nil
	}
	logger.Logf(logger.General, logger.LevelWarning, "CGL/IOSurface unavailable; using software rendering: %v", err)
	return newPixelBufferSurface(lib, handle, signal)
}

var macGL struct {
	once                           sync.Once
	err                            error
	library                        uintptr
	choose                         func(*int32, *uintptr, *int32) int32
	destroyPixelFormat             func(uintptr) int32
	create                         func(uintptr, uintptr, *uintptr) int32
	destroy                        func(uintptr) int32
	current                        func(uintptr) int32
	image                          func(uintptr, uint32, uint32, int32, int32, uint32, uint32, uintptr, uint32) int32
	genTextures                    func(int32, *uint32)
	deleteTextures                 func(int32, *uint32)
	bindTexture                    func(uint32, uint32)
	texParameteri                  func(uint32, uint32, int32)
	genFBO                         func(int32, *uint32)
	deleteFBO                      func(int32, *uint32)
	bindFBO                        func(uint32, uint32)
	attach                         func(uint32, uint32, uint32, uint32, int32)
	check                          func(uint32) uint32
	flush, fence, wait, deleteSync uintptr
	enable                         func(uintptr, uint32) int32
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
		for _, symbol := range []struct {
			name string
			addr *uintptr
		}{
			{"glFlush", &macGL.flush}, {"glFenceSync", &macGL.fence},
			{"glClientWaitSync", &macGL.wait}, {"glDeleteSync", &macGL.deleteSync},
		} {
			p, err := purego.Dlsym(h, symbol.name)
			if err != nil {
				macGL.err = err
				return
			}
			*symbol.addr = p
		}
		purego.RegisterLibFunc(&macGL.enable, h, "CGLEnable")
	})
	return macGL.err
}

const (
	glTextureRectangle   = 0x84f5
	glFramebuffer        = 0x8d40
	glRGBA8              = 0x8058
	glRGBA16F            = 0x881a
	glRGBA               = 0x1908
	glBGRA               = 0x80e1
	glHalfFloat          = 0x140b
	glUnsignedInt8888Rev = 0x8367
)

type glTargets struct {
	pixelBufferPool
	hdr            bool
	textures, fbos [frameSlots]uint32
	pictures       [frameSlots]ui.VideoPicture
}

type glSurface struct {
	lib                             *mpv.Library
	context, gl, id                 uintptr
	args                            mpv.OpenGLRenderArgs
	hdr                             bool
	output                          *nativePresenter
	pool                            glTargets
	index                           int
	renderTime, fenceTime, poolTime time.Duration
	glArgs                          [3]uintptr
}

func newGLSurface(lib *mpv.Library, handle uintptr, signal chan struct{}) (*glSurface, error) {
	if err := loadPixelBuffers(); err != nil {
		return nil, err
	}
	if err := loadGL(); err != nil {
		return nil, err
	}
	// Core profile, accelerated, offline renderers allowed. There is no drawable.
	attrs := [...]int32{99, 0x3200, 73, 96, 0}
	var pix uintptr
	var count int32
	if rc := macGL.choose(&attrs[0], &pix, &count); rc != 0 || pix == 0 {
		return nil, fmt.Errorf("choose CGL pixel format: %d", rc)
	}
	defer macGL.destroyPixelFormat(pix)
	s := &glSurface{lib: lib, id: uintptr(callbackID.Add(1))}
	if rc := macGL.create(pix, 0, &s.gl); rc != 0 || s.gl == 0 {
		return nil, fmt.Errorf("create CGL context: %d", rc)
	}
	if rc := macGL.current(s.gl); rc != 0 {
		macGL.destroy(s.gl)
		return nil, fmt.Errorf("activate CGL: %d", rc)
	}
	var rc int32
	s.context, rc = lib.CreateOpenGLRenderContext(handle, glGetProc)
	if rc < 0 {
		macGL.current(0)
		macGL.destroy(s.gl)
		return nil, fmt.Errorf("create OpenGL render context: %d", rc)
	}
	s.args.Init(s.context)
	surfaceCallbacks.Store(s.id, signal)
	lib.RenderContextSetUpdateCallback(s.context, renderCallback, s.id)
	return s, nil
}

func (s *glSurface) Update() uint64    { return s.args.Update(s.lib) }
func (s *glSurface) Skip()             { s.args.Skip(s.lib) }
func (s *glSurface) ReportSwap()       { s.args.ReportSwap(s.lib) }
func (s *glSurface) supportsHDR() bool { return true }

// releasePool frees the IOSurface/texture/FBO pool when video is presented via
// a native underlay (e.g. macvk) or cleared, reclaiming 130–265 MB of VRAM.
func (s *glSurface) releasePool() {
	if s.output != nil {
		return
	}
	if s.pool.width != 0 || s.pool.height != 0 {
		s.pool.close()
	}
}

func (s *glSurface) setHDR(enabled bool, output *nativePresenter) {
	if s.output != nil && s.output != output {
		(*s.output).clear()
	}
	s.hdr, s.output = enabled, output
	if !enabled && output != nil {
		(*output).clear()
	}
}

func (s *glTargets) close() {
	macGL.deleteFBO(frameSlots, &s.fbos[0])
	macGL.deleteTextures(frameSlots, &s.textures[0])
	s.freePool()
	*s = glTargets{}
}

func (s *glSurface) replaceTargets(w, h int) error {
	targets := glTargets{hdr: s.hdr}
	format, internal, external, components := uint32(cvBGRA), uint32(glRGBA8), uint32(glBGRA), uint32(glUnsignedInt8888Rev)
	if s.hdr {
		format, internal, external, components = cvRGBAHalf, glRGBA16F, glRGBA, glHalfFloat
	}
	if err := targets.allocate(w, h, format); err != nil {
		return err
	}
	macGL.genTextures(frameSlots, &targets.textures[0])
	macGL.genFBO(frameSlots, &targets.fbos[0])
	for i, p := range targets.pool {
		macGL.bindTexture(glTextureRectangle, targets.textures[i])
		macGL.texParameteri(glTextureRectangle, 0x2801, 0x2601)
		macGL.texParameteri(glTextureRectangle, 0x2800, 0x2601)
		if rc := macGL.image(s.gl, glTextureRectangle, internal, int32(w), int32(h), external, components, coreVideo.ioSurface(p), 0); rc != 0 {
			targets.close()
			return fmt.Errorf("bind IOSurface: %d", rc)
		}
		macGL.bindFBO(glFramebuffer, targets.fbos[i])
		macGL.attach(glFramebuffer, 0x8ce0, glTextureRectangle, targets.textures[i], 0)
		if status := macGL.check(glFramebuffer); status != 0x8cd5 {
			targets.close()
			return fmt.Errorf("incomplete framebuffer: %x", status)
		}
		if !s.hdr {
			targets.pictures[i] = video.PicturePixelBuffer(p)
		}
	}
	if s.output != nil {
		(*s.output).resetTextures()
	}
	s.pool.close()
	s.pool = targets
	return nil
}

func (s *glSurface) timings() string {
	return fmt.Sprintf("mpv=%s fence=%s pool=%s", s.renderTime.Round(time.Microsecond),
		s.fenceTime.Round(time.Microsecond), s.poolTime.Round(time.Microsecond))
}

func (s *glSurface) Render(w, h, slot int) (ui.VideoPicture, error) {
	s.renderTime, s.fenceTime, s.poolTime = 0, 0, 0
	if !validSurfaceSize(w, h) {
		return ui.VideoPicture{}, errors.New("invalid surface size")
	}
	if s.pool.width != w || s.pool.height != h || s.pool.hdr != s.hdr {
		start := time.Now()
		err := s.replaceTargets(w, h)
		s.poolTime = time.Since(start)
		if err != nil {
			return ui.VideoPicture{}, err
		}
	}
	p := s.pool.pool[slot]
	if s.hdr && s.output != nil {
		(*s.output).drain(p)
	}
	format, depth := int32(glRGBA8), int32(8)
	if s.hdr {
		format, depth = glRGBA16F, 16
	}
	// IOSurface consumers read memory from the top, so GL's first row must
	// receive the top of the video. MPV_RENDER_PARAM_FLIP_Y stays at zero.
	s.args.Target = mpv.OpenGLFBO{FBO: int32(s.pool.fbos[slot]), Width: int32(w), Height: int32(h), InternalFormat: format}
	start := time.Now()
	rc := s.args.Render(s.lib, depth)
	s.renderTime = time.Since(start)
	if rc < 0 {
		return ui.VideoPicture{}, fmt.Errorf("render OpenGL frame: %d", rc)
	}

	// There is no window drawable to synchronize with. Flush the command
	// buffer and poll the fence with short sleeps so Apple's GL-on-Metal
	// driver never busy-spins a CPU core waiting for GPU completion.
	s.glArgs = [3]uintptr{0x9117, 0, 0}
	fence, _, _ := purego.SyscallN(macGL.fence, s.glArgs[:2]...) // GL_SYNC_GPU_COMMANDS_COMPLETE
	if fence == 0 {
		return ui.VideoPicture{}, errors.New("create IOSurface write fence")
	}
	waitStarted := time.Now()
	const (
		glSyncFlushCommandsBit = 0x00000001
		glAlreadySignaled      = 0x911a
		glTimeoutExpired       = 0x911b
		glConditionSatisfied   = 0x911c
	)
	s.glArgs = [3]uintptr{fence, glSyncFlushCommandsBit, 0}
	status, _, _ := purego.SyscallN(macGL.wait, s.glArgs[:]...)
	if status == glTimeoutExpired {
		deadline := waitStarted.Add(250 * time.Millisecond)
		backoff := 100 * time.Microsecond
		s.glArgs[1] = 0
		for status == glTimeoutExpired && time.Now().Before(deadline) {
			time.Sleep(backoff)
			if backoff < 250*time.Microsecond {
				backoff += 50 * time.Microsecond
			}
			status, _, _ = purego.SyscallN(macGL.wait, s.glArgs[:]...)
		}
		if status == glTimeoutExpired {
			// Final bounded wait if the GPU took unusually long.
			s.glArgs[2] = uintptr(50 * time.Millisecond)
			status, _, _ = purego.SyscallN(macGL.wait, s.glArgs[:]...)
		}
	}
	s.fenceTime = time.Since(waitStarted)
	purego.SyscallN(macGL.deleteSync, s.glArgs[:1]...)
	if status != glAlreadySignaled && status != glConditionSatisfied {
		return ui.VideoPicture{}, fmt.Errorf("wait for IOSurface write: %#x", status)
	}
	s.index = slot
	if s.hdr && s.output != nil {
		(*s.output).present(p, w, h)
	}
	return s.pool.pictures[slot], nil
}

func (s *glSurface) Close() {
	if s.context == 0 {
		return
	}
	if s.output != nil {
		(*s.output).clear()
		s.output = nil
	}
	s.lib.RenderContextSetUpdateCallback(s.context, 0, 0)
	surfaceCallbacks.Delete(s.id)
	s.lib.RenderContextFree(s.context)
	s.context = 0
	s.pool.close()
	macGL.current(0)
	macGL.destroy(s.gl)
}
