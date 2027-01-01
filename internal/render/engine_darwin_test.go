//go:build darwin && !ios

package render

import (
	"encoding/binary"
	"fmt"
	"image/color"
	"os"
	"runtime"
	"slices"
	"testing"
	"time"
	"unsafe"

	"github.com/ebitengine/purego"
	"github.com/ebitengine/purego/objc"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/mpv"
)

func TestUserCanRenderAFrameWithInstalledLibmpv(t *testing.T) {
	// Given BeePlayer's bundled libmpv and an initialized controller.
	const path = "../../deps/darwin-" + runtime.GOARCH + "/libmpv.2.dylib"
	if _, err := os.Stat(path); os.IsNotExist(err) {
		t.Skip("BeePlayer libmpv unavailable")
	} else if err != nil {
		t.Fatal(err)
	}
	lib, err := mpv.LoadLibrary(path)
	if err != nil {
		t.Fatal(err)
	}
	ctrl := mpv.NewNativeController(lib)
	if err = ctrl.Start(); err != nil {
		t.Fatal(err)
	}
	defer ctrl.Shutdown()
	e := NewMPVRenderEngine()
	if err = e.AttachMPV(ctrl); err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	rt := e.surface
	backend := make(chan string, 1)
	rt.calls <- func(surface FrameSurface) {
		switch s := surface.(type) {
		case *fallbackSurface:
			backend <- fmt.Sprintf("%T", s.primary)
		default:
			backend <- fmt.Sprintf("%T", s)
		}
	}
	t.Logf("surface: %s", <-backend)
	// When a user requests a video viewport.
	e.SetViewportSize(64, 64, 1)
	_, changed, ok := awaitEngineFrame(t, e)
	// Then libmpv produces a picture and leaves it stable until the next frame.
	if !ok || !changed {
		t.Fatalf("picture: ok=%v changed=%v, state=%v", ok, changed, e.err)
	}
	_, changed, ok = e.Frame(time.Now())
	if !ok || changed {
		t.Fatalf("unchanged picture: ok=%v changed=%v", ok, changed)
	}
}

func TestUserSeesVideoUpright(t *testing.T) {
	for _, backend := range []string{"CGL/IOSurface", "software/IOSurface", "software"} {
		t.Run("user sees red above blue with "+backend, func(t *testing.T) {
			// Given libmpv and a clip with a red top half and blue bottom half.
			const path = "../../deps/darwin-" + runtime.GOARCH + "/libmpv.2.dylib"
			if _, err := os.Stat(path); os.IsNotExist(err) {
				t.Skip("BeePlayer libmpv unavailable")
			} else if err != nil {
				t.Fatal(err)
			}
			lib, err := mpv.LoadLibrary(path)
			if err != nil {
				t.Fatal(err)
			}
			ctrl := mpv.NewNativeController(lib)
			if err := ctrl.Start(); err != nil {
				t.Fatal(err)
			}
			defer ctrl.Shutdown()

			engine := NewMPVRenderEngine()
			if backend != "CGL/IOSurface" {
				detach, err := ctrl.AttachNative(func(lib *mpv.Library, h uintptr) error {
					surface, err := startAsyncSurface(func(signal chan struct{}) (FrameSurface, error) {
						if backend == "software/IOSurface" {
							pixelBuffer, err := newPixelBufferSurface(lib, h, signal)
							if _, ok := pixelBuffer.(*pixelBufferSurface); err == nil && !ok {
								pixelBuffer.Close()
								return nil, fmt.Errorf("software IOSurface unavailable")
							}
							return pixelBuffer, err
						}
						return newSoftwareSurface(lib, h, signal)
					}, ctrl, engine.onUpdate)
					engine.surface = surface
					return err
				}, func() { _ = engine.Close() })
				if err != nil {
					t.Fatal(err)
				}
				engine.detach = detach
				engine.ctrl = ctrl
			} else if err := engine.AttachMPV(ctrl); err != nil {
				t.Fatal(err)
			}
			defer engine.Close()

			// When the user opens the clip in a MyGo video view.
			const clip = "av://lavfi:color=c=red:s=64x64:r=10,drawbox=y=32:w=64:h=32:color=blue:t=fill"
			if err := ctrl.LoadFile(clip); err != nil {
				t.Fatal(err)
			}
			engine.SetViewportSize(64, 64, 1)
			view := ui.NewEngineVideoPlayer(engine)
			defer view.Close()
			tester := ui.NewTester(func() {
				ui.Video(view).Fit(ui.FillBox).Style(style.Width(64), style.Height(64))
			}, 64, 64)
			defer tester.Close()

			// Then the left corners display the source colors in order.
			isRed := func(p color.RGBA) bool { return p.R > 200 && p.G < 30 && p.B < 30 }
			isBlue := func(p color.RGBA) bool { return p.B > 200 && p.R < 30 && p.G < 30 }
			deadline := time.NewTimer(5 * time.Second)
			defer deadline.Stop()
			tick := time.NewTicker(20 * time.Millisecond)
			defer tick.Stop()
			for {
				frame := tester.Image()
				top, bottom := frame.RGBAAt(0, 0), frame.RGBAAt(0, 63)
				if isRed(top) && isBlue(bottom) {
					if backend == "CGL/IOSurface" {
						rt := engine.surface
						active := make(chan bool, 1)
						rt.calls <- func(backend FrameSurface) {
							surface, ok := backend.(*fallbackSurface)
							if !ok {
								active <- false
								return
							}
							_, gl := surface.primary.(*glSurface)
							active <- gl
						}
						if !<-active {
							t.Fatal("expected the oriented frame to use CGL/IOSurface")
						}
					}
					return
				}
				if isBlue(top) && isRed(bottom) {
					t.Fatalf("video is upside down: top-left %v, bottom-left %v", top, bottom)
				}
				select {
				case <-tick.C:
					tester.Frame()
				case <-deadline.C:
					t.Fatalf("expected red top-left and blue bottom-left, got %v and %v", top, bottom)
				}
			}
		})
	}
}

func TestUserCanShutdownPlayerBeforeClosingVideoView(t *testing.T) {
	// Given a player with an attached native render context.
	const path = "../../deps/darwin-" + runtime.GOARCH + "/libmpv.2.dylib"
	if _, err := os.Stat(path); os.IsNotExist(err) {
		t.Skip("BeePlayer libmpv unavailable")
	} else if err != nil {
		t.Fatal(err)
	}
	lib, err := mpv.LoadLibrary(path)
	if err != nil {
		t.Fatal(err)
	}
	c := mpv.NewNativeController(lib)
	if err = c.Start(); err != nil {
		t.Fatal(err)
	}
	e := NewMPVRenderEngine()
	if err = e.AttachMPV(c); err != nil {
		c.Shutdown()
		t.Fatal(err)
	}
	e.SetViewportSize(32, 32, 1)
	if _, _, ok := awaitEngineFrame(t, e); !ok {
		t.Fatal("initial frame unavailable")
	}
	// When shutdown happens before the view closes, the render context is
	// released first and both shutdown and close can safely be repeated.
	c.Shutdown()
	c.Shutdown()
	if err = e.Close(); err != nil {
		t.Fatal(err)
	}
	if _, _, ok := e.Frame(time.Now()); ok {
		t.Fatal("closed player still returned a frame")
	}
}

func TestUserCanCloseViewAndPlayerAtTheSameTime(t *testing.T) {
	// Given a player and its attached rendering view.
	const path = "../../deps/darwin-" + runtime.GOARCH + "/libmpv.2.dylib"
	if _, err := os.Stat(path); os.IsNotExist(err) {
		t.Skip("BeePlayer libmpv unavailable")
	} else if err != nil {
		t.Fatal(err)
	}
	lib, err := mpv.LoadLibrary(path)
	if err != nil {
		t.Fatal(err)
	}
	c := mpv.NewNativeController(lib)
	if err = c.Start(); err != nil {
		t.Fatal(err)
	}
	e := NewMPVRenderEngine()
	if err = e.AttachMPV(c); err != nil {
		c.Shutdown()
		t.Fatal(err)
	}
	// When the window and player close concurrently, both operations finish.
	done := make(chan struct{}, 2)
	go func() { c.Shutdown(); done <- struct{}{} }()
	go func() { _ = e.Close(); done <- struct{}{} }()
	timer := time.NewTimer(5 * time.Second)
	defer timer.Stop()
	for i := 0; i < 2; i++ {
		select {
		case <-done:
		case <-timer.C:
			t.Fatal("concurrent shutdown stalled")
		}
	}
}

func TestUserGetsResponsiveFramesWhenRenderingRepeatedly(t *testing.T) {
	// Given a native IOSurface player that has already drawn a frame.
	const path = "../../deps/darwin-" + runtime.GOARCH + "/libmpv.2.dylib"
	if _, err := os.Stat(path); os.IsNotExist(err) {
		t.Skip("BeePlayer libmpv unavailable")
	} else if err != nil {
		t.Fatal(err)
	}
	lib, err := mpv.LoadLibrary(path)
	if err != nil {
		t.Fatal(err)
	}
	ctrl := mpv.NewNativeController(lib)
	if err = ctrl.Start(); err != nil {
		t.Fatal(err)
	}
	defer ctrl.Shutdown()
	engine := NewMPVRenderEngine()
	if err = engine.AttachMPV(ctrl); err != nil {
		t.Fatal(err)
	}
	defer engine.Close()
	engine.SetViewportSize(64, 64, 1)
	if _, _, ok := awaitEngineFrame(t, engine); !ok {
		t.Fatal("initial picture unavailable")
	}
	surface := engine.surface
	// This checks the specific regression: IOSurface bindings were recreated every frame.
	targets := func() [frameSlots]uint32 {
		ch := make(chan [frameSlots]uint32, 1)
		surface.calls <- func(backend FrameSurface) {
			f := backend.(*fallbackSurface)
			gl, ok := f.primary.(*glSurface)
			if !ok {
				ch <- [frameSlots]uint32{}
				return
			}
			ch <- gl.pool.fbos
		}
		return <-ch
	}
	before := targets()
	if before[0] == 0 || before[1] == 0 || before[2] == 0 || before[3] == 0 {
		t.Fatal("CGL framebuffers unavailable")
	}
	// When mpv renders another frame, the user can still request the current picture promptly.
	rendered := make(chan struct{}, 1)
	engine.SetWake(func() {
		select {
		case rendered <- struct{}{}:
		default:
		}
	})
	surface.forceRedraw()
	select {
	case <-rendered:
	case <-time.After(5 * time.Second):
		t.Fatal("redraw did not finish")
	}
	// Then the existing IOSurface targets remain usable and the caller is not GPU-bound.
	if after := targets(); after != before {
		t.Fatalf("framebuffers changed without resize: %v -> %v", before, after)
	}
	allocs := make(chan float64, 1)
	surface.calls <- func(backend FrameSurface) {
		gl := backend.(*fallbackSurface).primary.(*glSurface)
		allocs <- testing.AllocsPerRun(100, func() {
			_, _ = gl.Render(64, 64, 0)
		})
	}
	if n := <-allocs; n != 0 {
		t.Fatalf("steady CGL render allocates %.2f objects per frame", n)
	}

	start := time.Now()
	const count = 10000
	for i := 0; i < count; i++ {
		engine.onUpdate()
		engine.Frame(time.Time{})
	}
	elapsed := time.Since(start)
	t.Logf("dirty Frame plus notification average: %s (%d calls)", elapsed/count, count)
	if allocs := testing.AllocsPerRun(500, func() {
		engine.onUpdate()
		engine.Frame(time.Time{})
	}); allocs != 0 {
		t.Fatalf("steady Frame handoff allocates %.2f objects per call", allocs)
	}

	if elapsed/count >= 50*time.Microsecond {
		t.Fatalf("average frame call took %s", elapsed/count)
	}
}

func TestUserCanSwitchOffscreenHDR(t *testing.T) {
	t.Run("user can switch from SDR to half float and back while paused", func(t *testing.T) {
		// Given a paused red-over-blue video on a windowless libmpv CGL surface.
		ctrl, engine := offscreenEngine(t)
		engine.SetViewportSize(64, 64, 1)
		if err := ctrl.LoadFile("av://lavfi:color=c=red:s=64x64:r=60,drawbox=y=32:w=64:h=32:color=blue:t=fill"); err != nil {
			t.Fatal(err)
		}

		// When HDR is enabled and disabled, each format is rendered with the same orientation.
		waitForOffscreenPixels(t, engine, false)
		for range 3 {
			engine.SetHDR(true)
			waitForOffscreenPixels(t, engine, true)
			checkReleased := holdHDRPool(t, engine)
			engine.SetHDR(false)
			waitForOffscreenPixels(t, engine, false)
			checkReleased()
		}
	})
}

// holdHDRPool takes one test reference to each native buffer so that the
// retain count stays safe to read after the producer rebuilds the pool.
func holdHDRPool(t *testing.T, e *MPVRenderEngine) func() {
	t.Helper()
	cv, err := purego.Dlopen("/System/Library/Frameworks/CoreVideo.framework/CoreVideo", purego.RTLD_NOW|purego.RTLD_LOCAL)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = purego.Dlclose(cv) })
	cf, err := purego.Dlopen("/System/Library/Frameworks/CoreFoundation.framework/CoreFoundation", purego.RTLD_NOW|purego.RTLD_LOCAL)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = purego.Dlclose(cf) })
	var retain func(uintptr) uintptr
	var refCount func(uintptr) int64
	purego.RegisterLibFunc(&retain, cv, "CVBufferRetain")
	purego.RegisterLibFunc(&refCount, cf, "CFGetRetainCount")
	pool := make(chan glTargets, 1)
	e.surface.calls <- func(backend FrameSurface) {
		targets := backend.(*fallbackSurface).primary.(*glSurface).pool
		for _, buffer := range targets.pool {
			retain(buffer)
		}
		pool <- targets
	}
	old := <-pool
	t.Cleanup(func() {
		for _, buffer := range old.pool {
			coreVideo.release(buffer)
		}
	})
	return func() {
		result := make(chan error, 1)
		e.surface.calls <- func(FrameSurface) {
			for i, buffer := range old.pool {
				if count := refCount(buffer); count != 1 {
					result <- fmt.Errorf("HDR slot %d still owned after switch (refs: %d)", i, count)
					return
				}
			}
			result <- nil
		}
		if err := <-result; err != nil {
			t.Fatal(err)
		}
	}
}

func offscreenEngine(t *testing.T) (*mpv.Controller, *MPVRenderEngine) {
	t.Helper()
	const path = "../../deps/darwin-" + runtime.GOARCH + "/libmpv.2.dylib"
	if _, err := os.Stat(path); os.IsNotExist(err) {
		t.Skip("libmpv is unavailable")
	}
	lib, err := mpv.LoadLibrary(path)
	if err != nil {
		t.Fatal(err)
	}
	c := mpv.NewNativeController(lib)
	if err := c.SetPreInitOptions(map[string]string{"ao": "null", "hwdec": "no"}); err != nil {
		t.Fatal(err)
	}
	if err := c.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(c.Shutdown)
	e := NewMPVRenderEngine()
	if err := e.AttachMPV(c); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = e.Close() })
	return c, e
}

func waitForOffscreenPixels(t *testing.T, e *MPVRenderEngine, hdr bool) {
	t.Helper()
	// Read on the render thread, so a sampled buffer cannot be recycled during inspection.
	s := e.surface
	timer := time.NewTimer(4 * time.Second)
	defer timer.Stop()
	tick := time.NewTicker(time.Millisecond * 10)
	defer tick.Stop()
	for {
		e.Frame(time.Now())
		sample := make(chan bool, 1)
		s.calls <- func(backend FrameSurface) {
			f := backend.(*fallbackSurface)
			gl, ok := f.primary.(*glSurface)
			if !ok {
				sample <- false
				return
			}
			p := gl.pool.pool[gl.index]
			if p == 0 || coreVideo.lock(p, 1) != 0 {
				sample <- false
				return
			}
			stride := int(coreVideo.stride(p))
			pixels := unsafe.Slice((*byte)(coreVideo.base(p)), stride*64)
			top, bottom := pixels[16*stride:], pixels[48*stride:]
			match := coreVideo.pixelFormat(p) == cvRGBAHalf && coreVideo.attachment(p, coreVideo.colorSpaceKey, nil) == coreVideo.colorSpace && stride >= 512 && binary.LittleEndian.Uint16(top) > 0x2800 &&
				binary.LittleEndian.Uint16(top[4:]) < 0x2400 && binary.LittleEndian.Uint16(bottom[4:]) > 0x2800 &&
				binary.LittleEndian.Uint16(bottom) < 0x2400
			if !hdr {
				match = coreVideo.pixelFormat(p) == cvBGRA && top[2] > 200 && top[0] < 30 && bottom[0] > 200 && bottom[2] < 30
			}
			coreVideo.unlock(p, 1)
			sample <- match
		}
		if <-sample {
			return
		}
		select {
		case <-tick.C:
		case <-timer.C:
			t.Fatalf("no upright IOSurface pixels (HDR=%v)", hdr)
		}
	}
}

func awaitEngineFrame(t *testing.T, e *MPVRenderEngine) (ui.VideoPicture, bool, bool) {
	t.Helper()
	deadline := time.NewTimer(5 * time.Second)
	defer deadline.Stop()
	tick := time.NewTicker(time.Millisecond * 2)
	defer tick.Stop()
	for {
		if p, changed, ok := e.Frame(time.Now()); ok {
			return p, changed, ok
		}
		select {
		case <-tick.C:
		case <-deadline.C:
			state, err := e.State()
			t.Fatalf("initial frame unavailable: state %v, error %v", state, err)
		}
	}
}

func TestUserGetsEDRHeadroomOffscreen(t *testing.T) {
	t.Run("user retains HDR highlights in a Metal-readable IOSurface", func(t *testing.T) {
		// Given an offscreen CGL player and a flat PQ test image around 1000 nits.
		c, e := offscreenEngine(t)
		e.SetViewportSize(64, 64, 1)
		e.SetHDR(true)
		const pq = "av://lavfi:nullsrc=s=64x64:r=60,format=yuv420p10le,geq=lum=723:cb=512:cr=512,setparams=range=limited:color_primaries=bt2020:color_trc=smpte2084:colorspace=bt2020nc"
		if err := c.LoadFile(pq); err != nil {
			t.Fatal(err)
		}
		timeout := time.NewTimer(5 * time.Second)
		defer timeout.Stop()
		tick := time.NewTicker(10 * time.Millisecond)
		defer tick.Stop()
		for {
			result := make(chan error, 1)
			// When a consumer imports the HDR render target directly into Metal.
			e.surface.calls <- func(backend FrameSurface) {
				gl, ok := backend.(*fallbackSurface).primary.(*glSurface)
				if !ok {
					result <- fmt.Errorf("CGL unavailable")
					return
				}
				buffer := gl.pool.pool[gl.index]
				if buffer == 0 || coreVideo.pixelFormat(buffer) != cvRGBAHalf || coreVideo.lock(buffer, 1) != 0 {
					result <- fmt.Errorf("half-float frame pending")
					return
				}
				row := unsafe.Slice((*uint16)(coreVideo.base(buffer)), 64*4)
				r, g, b := row[0], row[1], row[2]
				coreVideo.unlock(buffer, 1)
				// Then each linear RGB channel is above EDR reference white (1.0).
				if min(r, g, b) <= 0x3c00 || max(r, g, b) >= 0x7c00 {
					result <- fmt.Errorf("expected extended-range RGB, got half bits %04x %04x %04x", r, g, b)
					return
				}
				result <- checkOffscreenEDRTexture(buffer)
			}
			err := <-result
			if err == nil {
				return
			}
			select {
			case <-timeout.C:
				t.Fatal(err)
			case <-tick.C:
			}
		}
	})
}

func TestUserPlaysOffscreen1080p60(t *testing.T) {
	for _, size := range []frameSize{{1920, 1080}, {1080, 1920}} {
		t.Run(fmt.Sprintf("user gets steady upright frames at %dx%d 60 fps", size.w, size.h), func(t *testing.T) {
			// Given a paused synthetic clip and a CGL surface with warm shaders.
			c, e := offscreenEngine(t)
			wake := make(chan struct{}, 1)
			e.SetWake(func() { signalFrame(wake) })
			e.SetViewportSize(size.w, size.h, 1)
			clip := fmt.Sprintf("av://lavfi:color=c=red:s=%dx%d:r=60,drawbox=y=%d:w=%d:h=%d:color=blue:t=fill",
				size.w, size.h, size.h/2, size.w, size.h/2)
			if err := c.LoadFile(clip); err != nil {
				t.Fatal(err)
			}
			type sample struct {
				cpu, fence, pool time.Duration
				fbos             [frameSlots]uint32
				upright          bool
			}
			samples := make(chan sample, 1)
			read := func() sample {
				e.surface.calls <- func(backend FrameSurface) {
					gl, ok := backend.(*fallbackSurface).primary.(*glSurface)
					if !ok {
						samples <- sample{}
						return
					}
					buffer := gl.pool.pool[gl.index]
					m := sample{cpu: gl.renderTime, fence: gl.fenceTime, pool: gl.poolTime, fbos: gl.pool.fbos}
					if buffer != 0 && coreVideo.lock(buffer, 1) == 0 {
						stride := int(coreVideo.stride(buffer))
						pix := unsafe.Slice((*byte)(coreVideo.base(buffer)), stride*size.h)
						top, bottom := pix[stride*(size.h/4):], pix[stride*(3*size.h/4):]
						m.upright = top[2] > 200 && top[0] < 30 && bottom[0] > 200 && bottom[2] < 30
						coreVideo.unlock(buffer, 1)
					}
					samples <- m
				}
				return <-samples
			}
			ready := time.NewTimer(5 * time.Second)
			defer ready.Stop()
			var initial sample
			for {
				initial = read()
				if initial.upright {
					break
				}
				e.Frame(time.Now())
				select {
				case <-wake:
				case <-ready.C:
					t.Fatal("no upright first frame")
				}
			}
			e.Frame(time.Now())

			// When the user plays for two seconds and takes each published picture.
			e.Play()
			start := time.Now()
			var timings, fences []time.Duration
			var totalMax time.Duration
			end := time.NewTimer(2 * time.Second)
			defer end.Stop()
		playback:
			for {
				select {
				case <-end.C:
					break playback
				case <-wake:
					if _, changed, ok := e.Frame(time.Now()); changed && ok {
						m := read()
						if !m.upright {
							t.Fatal("lost orientation during playback")
						}
						if m.pool != 0 || m.fbos != initial.fbos {
							t.Fatal("render targets rebuilt at a constant viewport size")
						}
						timings = append(timings, m.cpu)
						fences = append(fences, m.fence)
						totalMax = max(totalMax, m.cpu+m.fence)
					}
				}
			}

			// Then all frames remain upright at a steady cadence and reuse their
			// buffers. The mpv call does not spend a refresh period waiting to flip.
			if len(timings) < 105 || len(timings) > 130 {
				t.Fatalf("received %d new frames in %s", len(timings), time.Since(start))
			}
			slices.Sort(timings)
			slices.Sort(fences)
			p50, p95 := timings[len(timings)/2], timings[len(timings)*95/100]
			t.Logf("%d new frames in %s, mpv p50=%s p95=%s max=%s, fence p95=%s, mpv+fence max=%s, pool rebuilds=0",
				len(timings), time.Since(start).Round(time.Millisecond), p50, p95, timings[len(timings)-1],
				fences[len(fences)*95/100], totalMax)
			if p50 >= 8*time.Millisecond || p95 >= 16*time.Millisecond {
				t.Fatalf("mpv encode timing at 60 fps: p50=%s p95=%s", p50, p95)
			}
		})
	}
}

func checkOffscreenEDRTexture(buffer uintptr) error {
	if err := loadEDR(); err != nil {
		return err
	}
	pool := edrAPI.empty(objc.ID(objc.GetClass("NSAutoreleasePool")), edrAPI.poolSEL)
	defer edrAPI.empty(pool, edrAPI.drainSEL)
	device := edrAPI.createDevice()
	if device == 0 {
		return fmt.Errorf("no Metal device")
	}
	defer edrRelease(device)
	texture := importEDRTexture(device, buffer, frameSize{64, 64})
	if texture == 0 {
		return fmt.Errorf("Metal could not import the half-float IOSurface")
	}
	defer edrRelease(texture)
	if format := texture.Send(objc.RegisterName("pixelFormat")); format != metalRGBA16Float {
		return fmt.Errorf("Metal texture format %d, want RGBA16Float", format)
	}
	desc := edrAPI.descriptor(objc.ID(objc.GetClass("MTLTextureDescriptor")), edrAPI.descriptorSEL, metalRGBA16Float, 64, 64, false)
	dst := device.Send(objc.RegisterName("newTextureWithDescriptor:"), desc)
	defer edrRelease(dst)
	queue := edrAPI.empty(device, edrAPI.queueSEL)
	defer edrRelease(queue)
	cmd := edrAPI.empty(queue, edrAPI.commandSEL)
	blit := edrAPI.empty(cmd, edrAPI.blitSEL)
	if dst == 0 || blit == 0 {
		return fmt.Errorf("create offscreen Metal blit")
	}
	edrAPI.copy(blit, edrAPI.copySEL, texture, dst)
	edrAPI.empty(blit, edrAPI.endSEL)
	edrAPI.empty(cmd, edrAPI.commitSEL)
	edrAPI.empty(cmd, edrAPI.waitSEL)
	if status := cmd.Send(objc.RegisterName("status")); status != 4 {
		return fmt.Errorf("offscreen Metal blit status %d, want completed", status)
	}
	return nil
}
