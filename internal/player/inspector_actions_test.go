package player

import (
	"os"
	"runtime"
	"strings"
	"testing"

	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/keybind"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/mpv"
)

func TestUserWatchLaterHash(t *testing.T) {
	// Given a normalized path and equivalent path containing a redundant segment.
	canonical := "/tmp/beeplayer-demo.mp4"
	// When the user inspects the same file using either spelling,
	// then both identifiers resolve to the name mpv uses for the local file.
	if got, want := InspectorWatchLaterHash("/tmp/archive/../beeplayer-demo.mp4", false), InspectorWatchLaterHash(canonical, false); got != want {
		t.Fatalf("hash = %s, want %s", got, want)
	}
	// Given an mpv URL and ignore-path enabled, the full URL is still hashed.
	remote := "https://example.org/a%20b?token=a+b"
	if InspectorWatchLaterHash(remote, true) != InspectorWatchLaterHash(remote, false) {
		t.Fatal("ignore-path changed a URL hash")
	}
}

// Playback bindings are tested through the same profile loader and event
// dispatch used by the window. The native player verifies the resulting state.
func TestUserRunsAppPlaybackBindings(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("requires native libmpv on macOS")
	}
	const library = "../../deps/darwin-" + runtime.GOARCH + "/libmpv.2.dylib"
	if _, err := os.Stat(library); err != nil {
		t.Skip("BeePlayer libmpv unavailable")
	}
	lib, err := mpv.LoadLibrary(library)
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := config.OpenStore("")
	if err != nil {
		t.Fatal(err)
	}
	keys := keybind.NewManager(t.TempDir())
	profile := keybind.ParseInputConf(`#@beeplayer a flip
#@beeplayer b toggle-flip
#@beeplayer c mirror
#@beeplayer d toggle-mirror
#@beeplayer e reset-current-sub-delay
#@beeplayer f reset-speed
#@beeplayer g toggle-pause
#@beeplayer h ab-loop
#@beeplayer i unknown-command
`)
	if err := keys.Save("Parity", profile); err != nil {
		t.Fatal(err)
	}
	if err := cfg.Set(config.KeyCurrentInputConfigName, "Parity"); err != nil {
		t.Fatal(err)
	}
	manager := NewManager(ManagerDeps{Config: cfg, Keybinds: keys, NewMPV: func() *mpv.Controller { return mpv.NewNativeController(lib) }})
	c := manager.NewPlayerCoreWithOptions(map[string]string{"config": "no", "ao": "null", "vo": "null"})
	if err := c.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(c.Shutdown)

	t.Run("user flips and mirrors playback with either command spelling", func(t *testing.T) {
		// Given the live filter chain, when either alias is pressed,
		// then the corresponding filter is added or removed.
		for _, step := range []struct {
			key, filter string
			active      bool
		}{
			{"a", "vflip", true}, {"b", "vflip", false},
			{"c", "hflip", true}, {"d", "hflip", false},
		} {
			if !c.HandleKeyEvent(step.key) {
				t.Fatalf("key %s did not run", step.key)
			}
			if value, err := c.MPV.GetString("vf"); err != nil || strings.Contains(value, step.filter) != step.active {
				t.Fatalf("key %s left vf=%q (%v)", step.key, value, err)
			}
		}
	})

	t.Run("user resets subtitle delay and speed, pauses, and sets loop points", func(t *testing.T) {
		// Given non-default playback controls, when the reset keys are pressed,
		// then the new mpv property values and A/B loop state are visible.
		if err := c.MPV.SetDouble("sub-delay", 1.25); err != nil {
			t.Fatal(err)
		}
		if err := c.SetSpeed(1.5); err != nil {
			t.Fatal(err)
		}
		if !c.HandleKeyEvent("e") || !c.HandleKeyEvent("f") {
			t.Fatal("reset binding was not handled")
		}
		if val, err := c.MPV.GetDouble("sub-delay"); err != nil || val != 0 {
			t.Fatalf("subtitle delay = %v (%v)", val, err)
		}
		if val, err := c.MPV.GetDouble("speed"); err != nil || val != 1 {
			t.Fatalf("speed = %v (%v)", val, err)
		}
		if err := c.MPV.SetFlag("pause", false); err != nil {
			t.Fatal(err)
		}
		if !c.HandleKeyEvent("g") {
			t.Fatal("pause binding was not handled")
		}
		if val, err := c.MPV.GetFlag("pause"); err != nil || !val {
			t.Fatalf("pause = %v (%v)", val, err)
		}
		for _, step := range []struct {
			position float64
			want     model.LoopStatus
		}{
			{2, model.LoopASet}, {4, model.LoopBSet}, {5, model.LoopCleared},
		} {
			c.Info.Update(func(sn *Snapshot) { sn.Position = step.position })
			if !c.HandleKeyEvent("h") || c.Info.Snapshot().LoopStatus != step.want {
				t.Fatalf("loop at %v did not reach %v", step.position, step.want)
			}
		}
		if c.HandleKeyEvent("i") {
			t.Fatal("unknown command was handled")
		}
	})
}
