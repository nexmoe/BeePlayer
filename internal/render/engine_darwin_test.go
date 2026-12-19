//go:build darwin

package render

import (
	"fmt"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"os"
	"testing"
	"time"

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
	rt := e.surface.(*renderThreadSurface)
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
	// When a user requests a software-rendered viewport.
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

func TestUserCanSeeDecodedVideo(t *testing.T) {
	// Given a real mpv instance and an in-memory red video source.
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
	events := make(chan mpv.Event, 100)
	ctrl.SetEventCallback(func(e mpv.Event) {
		select {
		case events <- e:
		default:
		}
	})
	if err = ctrl.LoadFile("av://lavfi:color=c=red:s=64x64:r=1"); err != nil {
		t.Fatal(err)
	}
	timer := time.NewTimer(5 * time.Second)
	defer timer.Stop()
	for {
		select {
		case ev := <-events:
			if ev.Type == mpv.EventEndFile {
				t.Fatalf("media failed: %d", ev.Error)
			}
			if ev.Type == mpv.EventFileLoaded {
				goto loaded
			}
		case <-timer.C:
			t.Fatal("timed out loading test video")
		}
	}
loaded:
	// When the user views the video, the UI displays red pixels.
	engine.SetViewportSize(64, 64, 1)
	wakes := make(chan struct{}, 1)
	engine.SetWake(func() {
		select {
		case wakes <- struct{}{}:
		default:
		}
	})
	player := ui.NewEngineVideoPlayer(engine)
	tester := ui.NewTester(func() { ui.Video(player).Fit(ui.FillBox).Style(style.Width(64), style.Height(64)) }, 64, 64)
	defer tester.Close()
	defer player.Close()
	tick := time.NewTicker(20 * time.Millisecond)
	defer tick.Stop()
	for {
		tester.Frame()
		pixel := tester.Image().RGBAAt(32, 32)
		if pixel.R > 200 && pixel.G < 30 && pixel.B < 30 {
			rt := engine.surface.(*renderThreadSurface)
			result := make(chan string, 1)
			rt.calls <- func() {
				switch s := rt.surface.(type) {
				case *fallbackSurface:
					result <- fmt.Sprintf("%T", s.primary)
				default:
					result <- fmt.Sprintf("%T", s)
				}
			}
			t.Logf("video surface: %s", <-result)
			break
		}
		select {
		case <-wakes:
		case <-tick.C:
		case <-timer.C:
			t.Fatalf("expected red video, got %v", pixel)
		}
	}
}

func TestUserCanSeeVideoWithSoftwareFallback(t *testing.T) {
	// Given a real player and its software rendering surface.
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
	detach, err := ctrl.AttachNative(func(lib *mpv.Library, h uintptr) error {
		engine.surface, err = newThreadSurface(func() (FrameSurface, error) { return NewSoftwareSurface(lib, h, engine.onUpdate) })
		return err
	}, func() { _ = engine.Close() })
	if err != nil {
		t.Fatal(err)
	}
	engine.detach = detach
	engine.ctrl = ctrl
	defer engine.Close()
	events := make(chan mpv.Event, 100)
	ctrl.SetEventCallback(func(e mpv.Event) {
		select {
		case events <- e:
		default:
		}
	})
	if err = ctrl.LoadFile("av://lavfi:color=c=red:s=64x64:r=1"); err != nil {
		t.Fatal(err)
	}
	timeout := time.NewTimer(5 * time.Second)
	defer timeout.Stop()
	for {
		select {
		case ev := <-events:
			if ev.Type == mpv.EventEndFile {
				t.Fatalf("media failed: %d", ev.Error)
			}
			if ev.Type == mpv.EventFileLoaded {
				goto loaded
			}
		case <-timeout.C:
			t.Fatal("video did not load")
		}
	}
loaded:
	// When the user views it in MyGo, the CPU picture contains red pixels.
	wakes := make(chan struct{}, 1)
	engine.SetWake(func() {
		select {
		case wakes <- struct{}{}:
		default:
		}
	})
	engine.SetViewportSize(64, 64, 1)
	player := ui.NewEngineVideoPlayer(engine)
	tester := ui.NewTester(func() { ui.Video(player).Fit(ui.FillBox).Style(style.Width(64), style.Height(64)) }, 64, 64)
	defer tester.Close()
	defer player.Close()
	tick := time.NewTicker(20 * time.Millisecond)
	defer tick.Stop()
	for {
		tester.Frame()
		pixel := tester.Image().RGBAAt(32, 32)
		if pixel.R > 200 && pixel.G < 30 && pixel.B < 30 {
			return
		}
		select {
		case <-wakes:
		case <-tick.C:
		case <-timeout.C:
			t.Fatalf("expected red video, got %v", pixel)
		}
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
