//go:build darwin

package mpv

import (
	"os"
	"testing"
	"time"
	"unsafe"
)

func TestUserCanInitializeAndChangePlaybackProperties(t *testing.T) {
	// Given the real libmpv distributed with IINA is installed.
	const path = "/Applications/IINA.app/Contents/Frameworks/libmpv.2.dylib"
	if _, err := os.Stat(path); os.IsNotExist(err) {
		t.Skip("IINA libmpv is not installed")
	} else if err != nil {
		t.Fatal(err)
	}
	lib, err := LoadLibrary(path)
	if err != nil {
		t.Fatal(err)
	}
	h := lib.Create()
	if h == 0 {
		t.Fatal("mpv_create returned null")
	}
	defer lib.TerminateDestroy(h)
	if rc := lib.SetOptionString(h, "config", "no"); rc < 0 {
		t.Fatalf("config: %d", rc)
	}
	if rc := lib.SetOptionString(h, "vo", "null"); rc < 0 {
		t.Fatalf("vo: %d", rc)
	}
	if rc := lib.Initialize(h); rc < 0 {
		t.Fatalf("initialize: %d", rc)
	}
	// When the user changes a playback property.
	v := 0.75
	if rc := lib.SetProperty(h, "speed", FormatDouble, unsafe.Pointer(&v)); rc < 0 {
		t.Fatalf("set speed: %d", rc)
	}
	// Then reading it back returns the new value.
	var got float64
	if rc := lib.GetProperty(h, "speed", FormatDouble, unsafe.Pointer(&got)); rc < 0 {
		t.Fatalf("get speed: %d", rc)
	}
	if got != v {
		t.Fatalf("speed = %v, want %v", got, v)
	}
}

func TestUserCanObserveAndControlARealPlayer(t *testing.T) {
	// Given a real libmpv player and a subscription to playback changes.
	const path = "/Applications/IINA.app/Contents/Frameworks/libmpv.2.dylib"
	if _, err := os.Stat(path); os.IsNotExist(err) {
		t.Skip("IINA is not installed")
	} else if err != nil {
		t.Fatal(err)
	}
	lib, err := LoadLibrary(path)
	if err != nil {
		t.Fatal(err)
	}
	c := NewNativeController(lib)
	if err = c.Start(); err != nil {
		t.Fatal(err)
	}
	defer c.Shutdown()
	events := make(chan Event, 256)
	c.SetEventCallback(func(e Event) {
		select {
		case events <- e:
		default:
		}
	})
	if err = c.ObserveProperties(); err != nil {
		t.Fatal(err)
	}
	// When the user pauses and changes the speed, those values are readable and
	// the player reports the changed property through its event stream.
	if err = c.SetFlag("pause", true); err != nil {
		t.Fatal(err)
	}
	if err = c.SetDouble("speed", 1.5); err != nil {
		t.Fatal(err)
	}
	got, err := c.GetDouble("speed")
	if err != nil || got != 1.5 {
		t.Fatalf("speed %v, err %v", got, err)
	}
	if err = c.SetInt("video-rotate", 90); err != nil {
		t.Fatal(err)
	}
	if v, e := c.GetInt("video-rotate"); e != nil || v != 90 {
		t.Fatalf("video rotate: %d, %v", v, e)
	}
	if err = c.SetString("loop-file", "inf"); err != nil {
		t.Fatal(err)
	}
	if v, e := c.GetString("loop-file"); e != nil || v != "inf" {
		t.Fatalf("loop-file: %q, %v", v, e)
	}
	if err = c.SetNode("vf", []any{}); err != nil {
		t.Fatal(err)
	}
	filters, err := c.GetNode("vf")
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := filters.([]any); !ok {
		t.Fatalf("filters = %T", filters)
	}
	deadline := time.NewTimer(3 * time.Second)
	defer deadline.Stop()
	for {
		select {
		case e := <-events:
			if e.Type == EventPropertyChange && e.Name == "speed" && e.Value == float64(1.5) {
				return
			}
		case <-deadline.C:
			t.Fatal("speed change event not received")
		}
	}
}

func TestUserCanControlTheRealPlayerWithTheHeadlessContract(t *testing.T) {
	const path = "/Applications/IINA.app/Contents/Frameworks/libmpv.2.dylib"
	if _, err := os.Stat(path); os.IsNotExist(err) {
		t.Skip("IINA is not installed")
	} else if err != nil {
		t.Fatal(err)
	}
	lib, err := LoadLibrary(path)
	if err != nil {
		t.Fatal(err)
	}
	playerContract(t, NewNativeController(lib))
}

func TestUserCanPauseAndContinueAnOnLoadHook(t *testing.T) {
	// Given a real player with an on-load hook registered by an owner.
	const path = "/Applications/IINA.app/Contents/Frameworks/libmpv.2.dylib"
	if _, err := os.Stat(path); os.IsNotExist(err) {
		t.Skip("IINA is not installed")
	} else if err != nil {
		t.Fatal(err)
	}
	lib, err := LoadLibrary(path)
	if err != nil {
		t.Fatal(err)
	}
	c := NewNativeController(lib)
	if err = c.Start(); err != nil {
		t.Fatal(err)
	}
	defer c.Shutdown()
	_, handle, err := c.NativeHandle()
	if err != nil {
		t.Fatal(err)
	}
	api := []byte{'s', 'w', 0}
	params := []RenderParam{{Type: 1, Data: unsafe.Pointer(&api[0])}, {}}
	var renderContext uintptr
	if rc := lib.RenderContextCreate(&renderContext, handle, &params[0]); rc < 0 {
		t.Fatalf("create surface: %d", rc)
	}
	defer lib.RenderContextFree(renderContext)
	hooks := make(chan func(), 1)
	id := c.AddHook("plugin", "on_load", 0, func(next func()) { hooks <- next })
	if id == 0 {
		t.Fatal("register hook")
	}
	events := make(chan Event, 32)
	c.SetEventCallback(func(e Event) {
		select {
		case events <- e:
		default:
		}
	})
	if err = c.LoadFile("av://lavfi:color=c=red:s=16x16:r=1"); err != nil {
		t.Fatal(err)
	}
	timer := time.NewTimer(5 * time.Second)
	defer timer.Stop()
	// When the hook continues twice, mpv must still progress exactly once.
	select {
	case next := <-hooks:
		next()
		next()
	case <-timer.C:
		t.Fatal("hook was not called")
	}
	for {
		select {
		case e := <-events:
			if e.Type == EventFileLoaded {
				c.RemoveHooks("plugin")
				return
			}
		case <-timer.C:
			t.Fatal("file did not load after continuing hook")
		}
	}
}

func TestUserCanSetInitializationOnlyOptions(t *testing.T) {
	// Given the real libmpv and an initialization-only option, when the player
	// starts, then the configured value is accepted before initialization.
	lib, err := LoadLibrary("/Applications/IINA.app/Contents/Frameworks/libmpv.2.dylib")
	if err != nil {
		t.Skipf("IINA libmpv unavailable: %v", err)
	}
	c := NewNativeController(lib)
	if err := c.SetPreInitOptions(map[string]string{"config": "no", "volume": "27"}); err != nil {
		t.Fatal(err)
	}
	if err := c.Start(); err != nil {
		t.Fatal(err)
	}
	defer c.Shutdown()
	volume, err := c.GetDouble("volume")
	if err != nil || volume != 27 {
		t.Fatalf("volume=%v err=%v", volume, err)
	}
	if err := c.SetPreInitOptions(map[string]string{"volume": "30"}); err == nil {
		t.Fatal("accepted new initialization options after start")
	}
}

func TestUserReceivesErrorForInvalidInitializationOption(t *testing.T) {
	// Given an invalid mpv option, when a user starts a real player, then startup
	// reports the option error rather than silently ignoring it.
	lib, err := LoadLibrary("/Applications/IINA.app/Contents/Frameworks/libmpv.2.dylib")
	if err != nil {
		t.Skipf("IINA libmpv unavailable: %v", err)
	}
	c := NewNativeController(lib)
	if err := c.SetPreInitOptions(map[string]string{"beeplayer-nonexistent-option": "yes"}); err != nil {
		t.Fatal(err)
	}
	if err := c.Start(); err == nil {
		c.Shutdown()
		t.Fatal("invalid mpv option accepted")
	}
	c.Shutdown()
}
