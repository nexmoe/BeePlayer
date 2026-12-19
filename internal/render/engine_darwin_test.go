//go:build darwin

package render

import (
	"fmt"
	"image/color"
	"os"
	"testing"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/mpv"
)

func TestUserCanRenderAFrameWithInstalledLibmpv(t *testing.T) {
	// Given IINA's real libmpv and an initialized controller.
	const path = "/Applications/IINA.app/Contents/Frameworks/libmpv.2.dylib"
	if _, err := os.Stat(path); os.IsNotExist(err) {
		t.Skip("IINA is not installed")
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
	rt := e.surface.(*asyncSurface).thread
	backend := make(chan string, 1)
	rt.calls <- func() {
		switch s := rt.surface.(type) {
		case *fallbackSurface:
			backend <- fmt.Sprintf("%T", s.primary)
		default:
			backend <- fmt.Sprintf("%T", s)
		}
	}
	t.Logf("surface: %s", <-backend)
	// When a user requests a video viewport.
	e.SetViewportSize(64, 64, 1)
	_, changed, ok := e.Frame(time.Now())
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
	for _, backend := range []string{"CGL/IOSurface", "software"} {
		t.Run("user sees red above blue with "+backend, func(t *testing.T) {
			// Given libmpv and a clip with a red top half and blue bottom half.
			const path = "/Applications/IINA.app/Contents/Frameworks/libmpv.2.dylib"
			if _, err := os.Stat(path); os.IsNotExist(err) {
				t.Skip("IINA is not installed")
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
			if backend == "software" {
				detach, err := ctrl.AttachNative(func(lib *mpv.Library, h uintptr) error {
					surface, err := newThreadSurface(func() (FrameSurface, error) {
						return NewSoftwareSurface(lib, h, engine.onUpdate)
					})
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
						rt := engine.surface.(*asyncSurface).thread
						active := make(chan bool, 1)
						rt.calls <- func() {
							surface, ok := rt.surface.(*fallbackSurface)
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
	const path = "/Applications/IINA.app/Contents/Frameworks/libmpv.2.dylib"
	if _, err := os.Stat(path); os.IsNotExist(err) {
		t.Skip("IINA is not installed")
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
	if _, _, ok := e.Frame(time.Now()); !ok {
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
	const path = "/Applications/IINA.app/Contents/Frameworks/libmpv.2.dylib"
	if _, err := os.Stat(path); os.IsNotExist(err) {
		t.Skip("IINA is not installed")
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
	const path = "/Applications/IINA.app/Contents/Frameworks/libmpv.2.dylib"
	if _, err := os.Stat(path); os.IsNotExist(err) {
		t.Skip("IINA is not installed")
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
	if _, _, ok := engine.Frame(time.Now()); !ok {
		t.Fatal("initial picture unavailable")
	}
	surface := engine.surface.(*asyncSurface)
	// This checks the specific regression: IOSurface bindings were recreated every frame.
	targets := func() [3]uint32 {
		ch := make(chan [3]uint32, 1)
		surface.thread.calls <- func() {
			f := surface.thread.surface.(*fallbackSurface)
			gl, ok := f.primary.(*glSurface)
			if !ok {
				ch <- [3]uint32{}
				return
			}
			ch <- gl.fbos
		}
		return <-ch
	}
	before := targets()
	if before[0] == 0 || before[1] == 0 || before[2] == 0 {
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
	start := time.Now()
	const count = 10000
	for i := 0; i < count; i++ {
		engine.onUpdate()
		engine.Frame(time.Time{})
	}
	elapsed := time.Since(start)
	t.Logf("dirty Frame plus notification average: %s (%d calls)", elapsed/count, count)
	if elapsed/count >= 50*time.Microsecond {
		t.Fatalf("average frame call took %s", elapsed/count)
	}
}
