package mainwin

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/player"
	"github.com/nexmoe/BeePlayer/internal/plugin"
	appui "github.com/nexmoe/BeePlayer/internal/ui"
)

func TestUserPluginStageInput(t *testing.T) {
	t.Run("user can intercept stage gestures and let other events fall through", func(t *testing.T) {
		// Given a player with real JavaScript listeners and a configured click action.
		dir := t.TempDir()
		root := filepath.Join(dir, "stage.iinaplugin")
		write := func(name, content string) {
			t.Helper()
			if err := os.WriteFile(filepath.Join(root, name), []byte(content), 0600); err != nil {
				t.Fatal(err)
			}
		}
		if err := os.Mkdir(root, 0700); err != nil {
			t.Fatal(err)
		}
		const id = "test.stage"
		write("Info.json", `{"name":"Stage","identifier":"test.stage","version":"1","author":{"name":"Test"},"entry":"main.js"}`)
		write("main.js", `
			globalThis.consume = true;
			globalThis.events = [];
			const input = iina.input;
			input.onMouseDown(input.MOUSE, e => { events.push("down:" + e.clickCount); return false; });
			input.onMouseDrag(input.MOUSE, e => { events.push("drag"); return consume; });
			input.onMouseUp(input.MOUSE, e => { events.push("up:" + e.clickCount); return consume; }, input.PRIORITY_HIGH);
			input.onMouseUp(input.MOUSE, e => { events.push("up-low"); return false; });
			input.onWheel(e => { events.push("wheel:" + e.deltaY); return consume; });
			input.onMouseDown(input.RIGHT_MOUSE, e => { events.push("right:" + e.button); return true; });
			input.onMouseUp(input.OTHER_MOUSE, e => { events.push("other:" + e.button); return true; });
			input.onKeyUp("Ctrl+a", e => { events.push("key-up:" + e.isRepeat); return consume; });
		`)
		plugins, err := plugin.NewManager(dir, plugin.InstanceOptions{})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = plugins.Close() })
		if err := plugins.Enable(id); err != nil {
			t.Fatal(err)
		}
		cfg, err := config.OpenStore("")
		if err != nil {
			t.Fatal(err)
		}
		_ = cfg.Set(config.KeySingleClickAction, config.MouseClickActionHideOSC)
		_ = cfg.Set(config.KeyVerticalScrollAction, config.ScrollActionNone)
		core := player.NewManager(player.ManagerDeps{Config: cfg, Plugins: plugins}).NewPlayerCore()
		t.Cleanup(core.Shutdown)
		if err := plugins.AddPlayer(id, core); err != nil {
			t.Fatal(err)
		}
		instance := plugins.InstancesForPlayer(core.Label())[0]
		w := New(core, cfg, nil, appui.AppActions{})
		t.Cleanup(w.Close)
		clicks := 0
		core.Input.HideOSC = func() { clicks++ }
		stage := ui.NewTester(w.View, 960, 540)
		t.Cleanup(stage.Close)
		p := ui.Point{X: 300, Y: 250}

		// When the user drags on the stage, scrolls and releases a modified key.
		stage.PressButton(p, 0, 1)
		p.X++
		stage.MoveTo(p)
		stage.ReleaseButton(p, 0)
		stage.Wheel(p, 0, 40, true, 0)
		wheel := w.handleScrollEvent(ui.ScrollEvent{DY: 40})
		key := w.handleKeyUp(ui.KeyEvent{Key: ui.KeyA, Mods: ui.Ctrl})

		// Then the high-priority handler suppresses the click, wheel and key fallback.
		if got, err := instance.Eval(`events.join(",")`); err != nil || got != "down:1,drag,up:1,wheel:40,wheel:40,key-up:false" {
			t.Fatalf("plugin events = %v, %v", got, err)
		}
		if clicks != 0 || !wheel || !key {
			t.Fatalf("intercepted input leaked: clicks=%d wheel=%v key=%v", clicks, wheel, key)
		}
		if _, err := instance.Eval(`consume = false`); err != nil {
			t.Fatal(err)
		}
		stage.PressButton(p, 0, 1)
		stage.ReleaseButton(p, 0)
		stage.KeyUp(ui.Ctrl, ui.KeyA)
		if clicks != 1 || w.handleScrollEvent(ui.ScrollEvent{DY: 40}) || w.handleKeyUp(ui.KeyEvent{Key: ui.KeyA, Mods: ui.Ctrl}) {
			t.Fatal("unhandled input failed to fall through")
		}
		stage.PressButton(p, 1, 1)
		stage.ReleaseButton(p, 1)
		stage.PressButton(p, 2, 1)
		stage.ReleaseButton(p, 2)
		if got, err := instance.Eval(`events.slice(6).join(",")`); err != nil || got != "down:1,up:1,up-low,key-up:false,wheel:40,key-up:false,right:1,other:2" {
			t.Fatalf("fallthrough events = %v, %v", got, err)
		}
	})
}
