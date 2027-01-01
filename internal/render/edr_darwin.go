//go:build darwin && !ios

package render

import (
	"errors"
	"fmt"
	"runtime"
	"structs"
	"sync"
	"sync/atomic"

	"github.com/ebitengine/purego"
	"github.com/ebitengine/purego/objc"
)

type edrPoint struct {
	_    structs.HostLayout
	x, y float64
}
type edrSize struct {
	_    structs.HostLayout
	w, h float64
}
type edrRect struct {
	_      structs.HostLayout
	origin edrPoint
	size   edrSize
}

var edrAPI struct {
	once                                                          sync.Once
	err                                                           error
	view                                                          objc.Class
	poolClass, caTransaction                                      objc.ID
	gravityResizeAspect                                           uintptr
	msgSend                                                       uintptr
	createDevice                                                  func() objc.ID
	drawableSize                                                  func(objc.ID, objc.SEL, edrSize)
	setFrame                                                      func(objc.ID, objc.SEL, edrRect)
	getDouble                                                     func(objc.ID, objc.SEL) float64
	empty                                                         func(objc.ID, objc.SEL) objc.ID
	texture                                                       func(objc.ID, objc.SEL, objc.ID, uintptr, uint) objc.ID
	copy                                                          func(objc.ID, objc.SEL, objc.ID, objc.ID)
	sizeSEL, frameSEL, descriptorSEL, poolSEL, drainSEL           objc.SEL
	beginSEL, disableActionsSEL, caCommitSEL                      objc.SEL
	nextSEL, queueSEL, commandSEL, blitSEL, textureSEL, copySEL   objc.SEL
	endSEL, presentSEL, commitSEL, waitSEL, retainSEL, releaseSEL objc.SEL
	descriptor                                                    func(objc.ID, objc.SEL, uint, uint, uint, bool) objc.ID
}

func loadEDR() error {
	edrAPI.once.Do(func() {
		defer func() {
			if v := recover(); v != nil {
				edrAPI.err = fmt.Errorf("load EDR presentation: %v", v)
			}
		}()
		open := func(path string) uintptr {
			lib, err := purego.Dlopen(path, purego.RTLD_NOW|purego.RTLD_LOCAL)
			if err != nil {
				panic(err)
			}
			return lib
		}
		metal := open("/System/Library/Frameworks/Metal.framework/Metal")
		qc := open("/System/Library/Frameworks/QuartzCore.framework/QuartzCore")
		obj := open("/usr/lib/libobjc.A.dylib")
		purego.RegisterLibFunc(&edrAPI.createDevice, metal, "MTLCreateSystemDefaultDevice")
		purego.RegisterLibFunc(&edrAPI.drawableSize, obj, "objc_msgSend")
		purego.RegisterLibFunc(&edrAPI.setFrame, obj, "objc_msgSend")
		purego.RegisterLibFunc(&edrAPI.getDouble, obj, "objc_msgSend")
		purego.RegisterLibFunc(&edrAPI.empty, obj, "objc_msgSend")
		var err error
		edrAPI.msgSend, err = purego.Dlsym(obj, "objc_msgSend")
		if err != nil {
			edrAPI.err = err
			return
		}
		if p, symErr := purego.Dlsym(qc, "kCAGravityResizeAspect"); symErr == nil && p != 0 {
			edrAPI.gravityResizeAspect = *(*uintptr)(foreignPointer(p))
		}
		edrAPI.poolClass = objc.ID(objc.GetClass("NSAutoreleasePool"))
		edrAPI.caTransaction = objc.ID(objc.GetClass("CATransaction"))
		purego.RegisterLibFunc(&edrAPI.texture, obj, "objc_msgSend")
		purego.RegisterLibFunc(&edrAPI.copy, obj, "objc_msgSend")
		purego.RegisterLibFunc(&edrAPI.descriptor, obj, "objc_msgSend")
		sel := objc.RegisterName
		edrAPI.sizeSEL, edrAPI.frameSEL = sel("setDrawableSize:"), sel("setFrame:")
		edrAPI.beginSEL, edrAPI.disableActionsSEL, edrAPI.caCommitSEL = sel("begin"), sel("setDisableActions:"), sel("commit")
		edrAPI.descriptorSEL = sel("texture2DDescriptorWithPixelFormat:width:height:mipmapped:")
		edrAPI.poolSEL, edrAPI.drainSEL = sel("new"), sel("drain")
		edrAPI.nextSEL, edrAPI.queueSEL = sel("nextDrawable"), sel("newCommandQueue")
		edrAPI.commandSEL, edrAPI.blitSEL = sel("commandBuffer"), sel("blitCommandEncoder")
		edrAPI.textureSEL, edrAPI.copySEL = sel("texture"), sel("copyFromTexture:toTexture:")
		edrAPI.endSEL, edrAPI.presentSEL, edrAPI.commitSEL = sel("endEncoding"), sel("presentDrawable:"), sel("commit")
		edrAPI.waitSEL, edrAPI.retainSEL, edrAPI.releaseSEL = sel("waitUntilCompleted"), sel("retain"), sel("release")
		edrAPI.view, edrAPI.err = objc.RegisterClass("BeePlayerEDRUnderlay", objc.GetClass("NSView"), nil, nil, []objc.MethodDef{
			{Cmd: sel("hitTest:"), Fn: func(_ objc.ID, _ objc.SEL, _ edrPoint) objc.ID { return 0 }},
		})
	})
	return edrAPI.err
}

// Metal's per-frame messages pass only objects and selectors. Use stable
// native arguments to keep the drawable and command-buffer path allocation-free
// in Go. Layout and texture setup use the typed bindings above.
type edrMessages [4]uintptr

func (m *edrMessages) send(to objc.ID, msg objc.SEL, args ...objc.ID) objc.ID {
	m[0], m[1] = uintptr(to), uintptr(msg)
	for i, arg := range args {
		m[i+2] = uintptr(arg)
	}
	result, _, _ := purego.SyscallN(edrAPI.msgSend, m[:2+len(args)]...)
	return objc.ID(result)
}

const metalRGBA16Float = 115

type edrFrame struct {
	buffer uintptr
	size   frameSize
}

type edrTexture struct {
	texture, command objc.ID
}

// EDROutput embeds a dedicated CAMetalLayer under MyGo's content. MyGo's
// video renderer in beta.15 accepts BGRA/NV12, whereas this layer imports
// half-float IOSurfaces and presents linear extended-sRGB drawables.
type EDROutput struct {
	engine                      *MPVRenderEngine
	view, layer, device, queue  objc.ID
	presenter                   nativePresenter
	notify                      func(bool)
	signal, stop                chan struct{}
	mu                          sync.Mutex
	closed                      atomic.Bool
	ready                       bool
	last                        edrFrame
	textures                    map[uintptr]edrTexture
	drawableSize                frameSize
	frame                       edrRect
	drawMessages, drainMessages edrMessages
}

// NewEDROutput must be called on the main thread with an existing NSWindow.
// notify runs on the presentation thread and signals visibility transitions.
func (e *MPVRenderEngine) NewEDROutput(window uintptr, notify func(bool)) (*EDROutput, error) {
	if notify == nil {
		notify = func(bool) {}
	}
	e.mu.Lock()
	s := e.surface
	e.mu.Unlock()
	if s == nil || !s.hdrAvailable.Load() || window == 0 {
		return nil, errors.New("EDR requires an active CGL/IOSurface renderer and window")
	}
	if err := loadEDR(); err != nil {
		return nil, err
	}
	sel := objc.RegisterName
	win := objc.ID(window)
	screen := win.Send(sel("screen"))
	potential := sel("maximumPotentialExtendedDynamicRangeColorComponentValue")
	if screen == 0 || screen.Send(sel("respondsToSelector:"), potential) == 0 || edrAPI.getDouble(screen, potential) <= 1 {
		return nil, errors.New("the window's screen has no EDR headroom")
	}
	content := win.Send(sel("contentView"))
	layer := objc.ID(objc.GetClass("CAMetalLayer")).Send(sel("new"))
	device := edrAPI.createDevice()
	if layer == 0 || device == 0 || content == 0 {
		edrRelease(layer)
		edrRelease(device)
		return nil, errors.New("create EDR Metal layer and device")
	}
	queue := edrAPI.empty(device, edrAPI.queueSEL)
	view := objc.ID(edrAPI.view).Send(sel("new"))
	if view == 0 || queue == 0 {
		edrRelease(view)
		edrRelease(queue)
		edrRelease(layer)
		edrRelease(device)
		return nil, errors.New("create EDR view and Metal queue")
	}
	layer.Send(sel("setDevice:"), device)
	layer.Send(sel("setPixelFormat:"), uintptr(metalRGBA16Float))
	layer.Send(sel("setColorspace:"), coreVideo.colorSpace)
	layer.Send(sel("setWantsExtendedDynamicRangeContent:"), uintptr(1))
	layer.Send(sel("setFramebufferOnly:"), uintptr(0)) // The drawable is a blit destination.
	if edrAPI.gravityResizeAspect != 0 {
		layer.Send(sel("setContentsGravity:"), edrAPI.gravityResizeAspect)
	}
	layer.Send(sel("setMasksToBounds:"), uintptr(1))
	view.Send(sel("setLayer:"), layer)
	view.Send(sel("setWantsLayer:"), uintptr(1))
	content.Send(sel("addSubview:positioned:relativeTo:"), view, ^uintptr(0), uintptr(0))

	out := &EDROutput{engine: e, view: view, layer: layer, device: device, queue: queue, notify: notify,
		signal: make(chan struct{}, 1), stop: make(chan struct{}), textures: make(map[uintptr]edrTexture, frameSlots)}
	out.presenter = out
	e.mu.Lock()
	if e.surface == s {
		s.output.Store(&out.presenter)
		s.forceRedraw()
	}
	e.mu.Unlock()
	go out.run()
	return out, nil
}

// Layout aligns the layer to MyGo's top-left stage rectangle in the window.
// Main-thread only, like Close.
func (o *EDROutput) Layout(x, y, w, h, windowH, scale float64) {
	frame := edrRect{origin: edrPoint{x: x, y: windowH - y - h}, size: edrSize{w: w, h: h}}
	if frame != o.frame {
		o.frame = frame
		if edrAPI.caTransaction != 0 {
			edrAPI.caTransaction.Send(edrAPI.beginSEL)
			edrAPI.caTransaction.Send(edrAPI.disableActionsSEL, uintptr(1))
			edrAPI.setFrame(o.view, edrAPI.frameSEL, frame)
			edrAPI.caTransaction.Send(edrAPI.caCommitSEL)
		} else {
			edrAPI.setFrame(o.view, edrAPI.frameSEL, frame)
		}
	}
	o.engine.SetViewportSize(int(w), int(h), scale)
}

func edrRelease(obj objc.ID) {
	if obj != 0 {
		edrAPI.empty(obj, edrAPI.releaseSEL)
	}
}

func (o *EDROutput) present(buffer uintptr, w, h int) {
	o.mu.Lock()
	if !o.closed.Load() {
		o.last = edrFrame{buffer: buffer, size: frameSize{w, h}}
		signalFrame(o.signal)
	}
	o.mu.Unlock()
}

func (o *EDROutput) drain(buffer uintptr) {
	o.mu.Lock()
	if o.last.buffer == buffer {
		o.last = edrFrame{}
	}
	t, ok := o.textures[buffer]
	cmd := t.command
	if cmd != 0 {
		t.command = 0
		o.textures[buffer] = t
	}
	o.mu.Unlock()
	if ok && cmd != 0 {
		o.drainMessages.send(cmd, edrAPI.waitSEL)
		o.drainMessages.send(cmd, edrAPI.releaseSEL)
	}
}

func (o *EDROutput) clearTexturesLocked() {
	o.last = edrFrame{}
	for buffer, tex := range o.textures {
		if tex.command != 0 {
			edrAPI.empty(tex.command, edrAPI.waitSEL)
			edrRelease(tex.command)
		}
		edrRelease(tex.texture)
		delete(o.textures, buffer)
	}
}

// resetTextures drains in-flight blits and releases IOSurface-backed Metal
// textures before the backing pool is reallocated, while keeping the already
// presented CAMetalLayer drawable visible so resizes never flash black.
func (o *EDROutput) resetTextures() {
	o.mu.Lock()
	o.clearTexturesLocked()
	o.mu.Unlock()
}

func (o *EDROutput) clear() {
	o.mu.Lock()
	o.clearTexturesLocked()
	if o.ready {
		o.ready = false
		o.notify(false)
	}
	o.mu.Unlock()
}

func (o *EDROutput) run() {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	defer edrRelease(o.device)
	defer edrRelease(o.queue)
	defer edrRelease(o.layer)
	defer o.clear()
	for {
		select {
		case <-o.stop:
			return
		case <-o.signal:
			o.draw()
		}
	}
}

func (o *EDROutput) draw() {
	o.mu.Lock()
	next := o.last
	o.mu.Unlock()
	if next.buffer == 0 {
		return
	}
	msg := &o.drawMessages
	pool := msg.send(edrAPI.poolClass, edrAPI.poolSEL)
	defer msg.send(pool, edrAPI.drainSEL)
	if next.size != o.drawableSize {
		o.drawableSize = next.size
		edrAPI.drawableSize(o.layer, edrAPI.sizeSEL, edrSize{w: float64(next.size.w), h: float64(next.size.h)})
	}
	// Obtaining a drawable may wait for the compositor. Keep this off both
	// the main thread and the libmpv render thread, without a lock held.
	drawable := msg.send(o.layer, edrAPI.nextSEL)
	if drawable == 0 {
		return
	}
	o.mu.Lock()
	next = o.last
	if o.closed.Load() || next.buffer == 0 || next.size != o.drawableSize {
		o.mu.Unlock()
		return
	}
	texture := o.textures[next.buffer]
	if texture.texture == 0 {
		texture.texture = importEDRTexture(o.device, next.buffer, next.size)
	}
	if texture.texture == 0 {
		o.mu.Unlock()
		o.engine.SetHDR(false)
		return
	}
	cmd := msg.send(o.queue, edrAPI.commandSEL)
	blit := msg.send(cmd, edrAPI.blitSEL)
	msg.send(blit, edrAPI.copySEL, texture.texture, msg.send(drawable, edrAPI.textureSEL))
	msg.send(blit, edrAPI.endSEL)
	msg.send(cmd, edrAPI.presentSEL, drawable)
	msg.send(cmd, edrAPI.commitSEL)
	if texture.command != 0 {
		msg.send(texture.command, edrAPI.releaseSEL)
	}
	texture.command = msg.send(cmd, edrAPI.retainSEL)
	o.textures[next.buffer] = texture
	o.last = edrFrame{}
	if !o.ready {
		o.ready = true
		o.notify(true)
	}
	o.mu.Unlock()
}

var edrImportSEL = objc.RegisterName("newTextureWithDescriptor:iosurface:plane:")

func importEDRTexture(device objc.ID, buffer uintptr, size frameSize) objc.ID {
	desc := edrAPI.descriptor(objc.ID(objc.GetClass("MTLTextureDescriptor")), edrAPI.descriptorSEL,
		metalRGBA16Float, uint(size.w), uint(size.h), false)
	desc.Send(objc.RegisterName("setStorageMode:"), uintptr(0)) // MTLStorageModeShared
	return edrAPI.texture(device, edrImportSEL, desc, coreVideo.ioSurface(buffer), 0)
}

func (o *EDROutput) Close() {
	e := o.engine
	e.mu.Lock()
	if s := e.surface; s != nil && s.output.CompareAndSwap(&o.presenter, nil) {
		s.forceRedraw()
	}
	e.mu.Unlock()
	if !o.closed.CompareAndSwap(false, true) {
		return
	}
	close(o.stop)
	o.view.Send(objc.RegisterName("removeFromSuperview"))
	edrRelease(o.view)
}
