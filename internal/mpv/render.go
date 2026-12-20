package mpv

import (
	"errors"
	"fmt"
	"runtime"
	"unsafe"

	"github.com/ebitengine/purego"
)

const (
	RenderParamAPIType            = 1
	RenderParamOpenGLInit         = 2
	RenderParamOpenGLFBO          = 3
	RenderParamFlipY              = 4
	RenderParamDepth              = 5
	RenderParamAdvancedControl    = 10
	RenderParamBlockForTargetTime = 12
	RenderParamSkip               = 13
	RenderUpdateFrame             = 1
)

type OpenGLInitParams struct {
	GetProcAddress, Context uintptr
}

type OpenGLFBO struct {
	FBO, Width, Height, InternalFormat int32
}

// These integer/pointer-only calls run every frame. Calling the native
// addresses directly avoids reflect-based allocations in purego.RegisterFunc.
func (l *Library) RenderContextRender(ctx uintptr, params *RenderParam) int32 {
	rc, _, _ := purego.SyscallN(l.render, ctx, uintptr(unsafe.Pointer(params)))
	return int32(rc)
}

// OpenGLRenderArgs holds stable storage for the per-frame FFI parameters.
type OpenGLRenderArgs struct {
	Target             OpenGLFBO
	depth, flip, block int32
	params             [5]RenderParam
	skip               int32
	skipParams         [3]RenderParam
	call, skipCall     [2]uintptr
}

func (a *OpenGLRenderArgs) Init(ctx uintptr) {
	a.params = [5]RenderParam{
		{Type: RenderParamOpenGLFBO, Data: unsafe.Pointer(&a.Target)},
		{Type: RenderParamFlipY, Data: unsafe.Pointer(&a.flip)},
		{Type: RenderParamDepth, Data: unsafe.Pointer(&a.depth)},
		{Type: RenderParamBlockForTargetTime, Data: unsafe.Pointer(&a.block)},
	}
	a.skip = 1
	a.skipParams = [3]RenderParam{
		{Type: RenderParamSkip, Data: unsafe.Pointer(&a.skip)},
		{Type: RenderParamBlockForTargetTime, Data: unsafe.Pointer(&a.block)},
	}
	// The parameter arrays live in the same heap-owned object as the native
	// argument slots, and libmpv only uses them for the duration of each call.
	a.call = [2]uintptr{ctx, uintptr(unsafe.Pointer(&a.params[0]))}
	a.skipCall = [2]uintptr{ctx, uintptr(unsafe.Pointer(&a.skipParams[0]))}
}

func (a *OpenGLRenderArgs) Render(l *Library, depth int32) int32 {
	a.depth = depth
	rc, _, _ := purego.SyscallN(l.render, a.call[:]...)
	runtime.KeepAlive(a)
	return int32(rc)
}

func (a *OpenGLRenderArgs) Skip(l *Library) {
	purego.SyscallN(l.render, a.skipCall[:]...)
	runtime.KeepAlive(a)
}

func (a *OpenGLRenderArgs) Update(l *Library) uint64 {
	flags, _, _ := purego.SyscallN(l.renderUpdate, a.call[:1]...)
	return uint64(flags)
}

func (a *OpenGLRenderArgs) ReportSwap(l *Library) {
	purego.SyscallN(l.reportSwap, a.call[:1]...)
}

func (l *Library) CreateOpenGLRenderContext(handle, getProc uintptr) (uintptr, int32) {
	var ctx uintptr
	api := [...]byte{'o', 'p', 'e', 'n', 'g', 'l', 0}
	init := OpenGLInitParams{GetProcAddress: getProc}
	advanced := int32(1)
	params := [...]RenderParam{
		{Type: RenderParamAPIType, Data: unsafe.Pointer(&api[0])},
		{Type: RenderParamOpenGLInit, Data: unsafe.Pointer(&init)},
		{Type: RenderParamAdvancedControl, Data: unsafe.Pointer(&advanced)},
		{},
	}
	rc := l.RenderContextCreate(&ctx, handle, &params[0])
	return ctx, rc
}

// ConfigureHDROutput targets linear BT.709 RGB in a floating-point framebuffer.
// mpv's linear output is relative to SDR reference white, as macOS EDR expects.
// Keep the tone-mapping parameter so the unset value and user overrides survive
// switching formats. The unset value cannot be written back on mpv 0.41.
// Call from a client goroutine, where mpv can synchronously apply its options.
func (c *Controller) ConfigureHDROutput() (func() error, error) {
	options := [...]struct{ name, value string }{
		{"fbo-format", "rgba16hf"},
		{"target-trc", "linear"},
		{"target-prim", "bt.709"},
		{"target-peak", "1000"},
		{"tone-mapping", "mobius"},
		{"icc-profile-auto", "no"},
	}
	var previous [len(options)]string
	for i, option := range options {
		value, err := c.GetString("options/" + option.name)
		if err != nil {
			return nil, fmt.Errorf("read %s: %w", option.name, err)
		}
		previous[i] = value
	}
	restore := func(n int) error {
		var errs error
		for i := n - 1; i >= 0; i-- {
			if err := c.SetString("options/"+options[i].name, previous[i]); err != nil {
				errs = errors.Join(errs, fmt.Errorf("restore %s: %w", options[i].name, err))
			}
		}
		return errs
	}
	for i, option := range options {
		if err := c.SetString("options/"+option.name, option.value); err != nil {
			return nil, errors.Join(fmt.Errorf("set %s: %w", option.name, err), restore(i))
		}
	}
	return func() error { return restore(len(options)) }, nil
}

// VideoTrackID reports the last selected video track observed by the controller.
func (c *Controller) VideoTrackID() int64 { return c.videoTrack.Load() }
