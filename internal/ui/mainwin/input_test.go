package mainwin

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/mpv"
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
		stage.Advance(singleClickActionDelay)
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
		stage.Advance(singleClickActionDelay)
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

func TestStageDefaultMouseActions(t *testing.T) {
	mw, core, cfg, _ := newTestMainWindow(t)
	backend := &stubSpeedMPVBackend{closed: make(chan struct{})}
	var pauseCalls []bool
	backend.onSet = func(prop string, val any) {
		if prop == "pause" {
			if paused, ok := val.(bool); ok {
				pauseCalls = append(pauseCalls, paused)
				core.Info.Update(func(snap *player.Snapshot) {
					if paused {
						snap.State = model.StatePaused
					} else {
						snap.State = model.StatePlaying
					}
				})
			}
		}
	}
	mpvCtrl := mpv.NewController(backend)
	if err := mpvCtrl.Start(); err != nil {
		t.Fatalf("start stub mpv controller: %v", err)
	}
	t.Cleanup(mpvCtrl.Shutdown)
	core.MPV = mpvCtrl
	core.Info.Update(func(snap *player.Snapshot) {
		snap.State = model.StatePlaying
	})

	contextMenuCalls := 0
	mw.actions.ShowAppContextMenu = func(*mygo.Window) {
		contextMenuCalls++
	}

	tt := ui.NewTester(mw.View, 960, 540)
	t.Cleanup(tt.Close)
	p := ui.Point{X: 300, Y: 250}

	// 1. Default single-click on Video Stage toggles Play/Pause (after double-click disambiguation delay).
	tt.ClickCount(p, 1)
	if len(pauseCalls) != 0 {
		t.Fatalf("single-click toggled pause before double-click disambiguation window: pauseCalls=%v", pauseCalls)
	}
	tt.Advance(singleClickActionDelay)
	if len(pauseCalls) != 1 || !pauseCalls[0] || core.Info.Snapshot().State != model.StatePaused {
		t.Fatalf("after first default single-click: pauseCalls=%v state=%v", pauseCalls, core.Info.Snapshot().State)
	}
	tt.Advance(slowDoubleClickUndoWindow)
	tt.ClickCount(p, 1)
	tt.Advance(singleClickActionDelay)
	if len(pauseCalls) != 2 || pauseCalls[1] || core.Info.Snapshot().State != model.StatePlaying {
		t.Fatalf("after second default single-click: pauseCalls=%v state=%v", pauseCalls, core.Info.Snapshot().State)
	}
	tt.Advance(slowDoubleClickUndoWindow)

	// 2. Default double-click (Clicks=1 followed quickly by Clicks=2) toggles Fullscreen
	// without accidentally pausing playback.
	tt.ClickCount(p, 1)
	tt.Advance(singleClickActionDelay / 2)
	tt.ClickCount(p, 2)
	tt.Advance(singleClickActionDelay + slowDoubleClickUndoWindow)
	if !mw.isFullScreenSig.Peek() {
		t.Fatal("expected default double-click to enter fullscreen")
	}
	if len(pauseCalls) != 2 || core.Info.Snapshot().State != model.StatePlaying {
		t.Fatalf("double-click accidentally toggled pause: pauseCalls=%v state=%v", pauseCalls, core.Info.Snapshot().State)
	}
	// Second double-click exits fullscreen, again without toggling pause.
	tt.ClickCount(p, 1)
	tt.Advance(singleClickActionDelay / 2)
	tt.ClickCount(p, 2)
	tt.Advance(singleClickActionDelay + slowDoubleClickUndoWindow)
	if mw.isFullScreenSig.Peek() {
		t.Fatal("expected second default double-click to exit fullscreen")
	}
	if len(pauseCalls) != 2 || core.Info.Snapshot().State != model.StatePlaying {
		t.Fatalf("second double-click accidentally toggled pause: pauseCalls=%v state=%v", pauseCalls, core.Info.Snapshot().State)
	}

	// 3. Slow double-click (click 2 arrives shortly after singleClickActionDelay, still within
	// the OS double-click interval) enters fullscreen and restores Playing state.
	tt.ClickCount(p, 1)
	tt.Advance(singleClickActionDelay)
	if core.Info.Snapshot().State != model.StatePaused {
		t.Fatalf("expected pause to fire at singleClickActionDelay, got %v", core.Info.Snapshot().State)
	}
	tt.Advance(slowDoubleClickUndoWindow / 3)
	tt.ClickCount(p, 2)
	if !mw.isFullScreenSig.Peek() {
		t.Fatal("expected slow double-click to enter fullscreen")
	}
	if core.Info.Snapshot().State != model.StatePlaying {
		t.Fatalf("expected slow double-click to restore playing state, got %v", core.Info.Snapshot().State)
	}
	mw.SetFullScreen(false)
	pauseCountBeforeRightClick := len(pauseCalls)

	// 4. Default right-click on Video Stage opens the context menu immediately.
	tt.PressButton(p, 1, 1)
	tt.ReleaseButton(p, 1)
	if contextMenuCalls != 1 {
		t.Fatalf("contextMenuCalls after default right-click = %d, want 1", contextMenuCalls)
	}

	// 5. macOS Control+Left-Click also opens the context menu.
	mw.goos = "darwin"
	mw.handleMousePress(ui.PointerEvent{
		Kind:   ui.PointerRelease,
		Button: 0,
		Clicks: 1,
		Mods:   ui.Ctrl,
	})
	if contextMenuCalls != 2 {
		t.Fatalf("contextMenuCalls after macOS Ctrl+Left-Click = %d, want 2", contextMenuCalls)
	}

	// 6. Setting KeyRightClickAction = MouseClickActionNone does nothing.
	if err := cfg.Set(config.KeyRightClickAction, config.MouseClickActionNone); err != nil {
		t.Fatal(err)
	}
	tt.PressButton(p, 1, 1)
	tt.ReleaseButton(p, 1)
	if contextMenuCalls != 2 {
		t.Fatalf("contextMenuCalls with RightClickAction=None = %d, want 2", contextMenuCalls)
	}
	if len(pauseCalls) != pauseCountBeforeRightClick || core.Info.Snapshot().State != model.StatePlaying {
		t.Fatalf("state changed unexpectedly on RightClickAction=None: pauseCalls=%v state=%v", pauseCalls, core.Info.Snapshot().State)
	}

	// 7. Disabling double-click makes single-click Pause fire immediately (0ms delay),
	// and rapid consecutive clicks (Clicks=1 then Clicks=2) toggle Play/Pause on every click.
	if err := cfg.Set(config.KeyDoubleClickAction, config.MouseClickActionNone); err != nil {
		t.Fatal(err)
	}
	tt.ClickCount(p, 1)
	if core.Info.Snapshot().State != model.StatePaused {
		t.Fatalf("expected immediate pause with DoubleClickAction=None, got %v", core.Info.Snapshot().State)
	}
	tt.ClickCount(p, 2)
	if core.Info.Snapshot().State != model.StatePlaying {
		t.Fatalf("expected rapid second click to resume with DoubleClickAction=None, got %v", core.Info.Snapshot().State)
	}

	// 8. Overriding KeyDoubleClickAction = MouseClickActionPause and KeySingleClickAction = MouseClickActionNone still works.
	if err := cfg.Set(config.KeySingleClickAction, config.MouseClickActionNone); err != nil {
		t.Fatal(err)
	}
	if err := cfg.Set(config.KeyDoubleClickAction, config.MouseClickActionPause); err != nil {
		t.Fatal(err)
	}
	tt.ClickCount(p, 1)
	tt.Advance(singleClickActionDelay)
	if core.Info.Snapshot().State != model.StatePlaying {
		t.Fatalf("single-click changed state when SingleClickAction=None: %v", core.Info.Snapshot().State)
	}
	tt.ClickCount(p, 2)
	if core.Info.Snapshot().State != model.StatePaused {
		t.Fatalf("double-click did not pause when DoubleClickAction=Pause: %v", core.Info.Snapshot().State)
	}
}

func TestPendingSingleClickCanceledOnSecondPressAndCrop(t *testing.T) {
	mw, core, _, _ := newTestMainWindow(t)
	backend := &stubSpeedMPVBackend{closed: make(chan struct{})}
	pauseCount := 0
	backend.onSet = func(prop string, _ any) {
		if prop == "pause" {
			pauseCount++
		}
	}
	mpvCtrl := mpv.NewController(backend)
	if err := mpvCtrl.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(mpvCtrl.Shutdown)
	core.MPV = mpvCtrl
	core.Info.SetState(model.StatePlaying)

	tt := ui.NewTester(mw.View, 960, 540)
	t.Cleanup(tt.Close)
	p := ui.Point{X: 300, Y: 250}

	// Press 2 held past singleClickActionDelay must still cancel click 1's pending pause.
	tt.ClickCount(p, 1)
	tt.Advance(singleClickActionDelay - 80*time.Millisecond)
	tt.PressButton(p, 0, 2)
	tt.Advance(150 * time.Millisecond)
	if pauseCount != 0 {
		t.Fatalf("click 1 fired pause while click 2 was held: pauseCount=%d", pauseCount)
	}
	tt.ReleaseButton(p, 0)
	if !mw.isFullScreenSig.Peek() || pauseCount != 0 {
		t.Fatalf("held double-click fullscreen=%v pauseCount=%d", mw.isFullScreenSig.Peek(), pauseCount)
	}

	// Entering interactive crop cancels a pending single click.
	mw.SetFullScreen(false)
	tt.ClickCount(p, 1)
	mw.EnterInteractiveCrop()
	beforeCrop := pauseCount
	tt.Advance(singleClickActionDelay * 2)
	if pauseCount != beforeCrop {
		t.Fatalf("pending single click fired after entering interactive crop: pauseCount=%d want %d", pauseCount, beforeCrop)
	}
}

type timelineMPVBackend struct {
	*stubSpeedMPVBackend
	commands chan []string
}

func (b *timelineMPVBackend) Command(args []string, _ uint64, _ bool) error {
	b.commands <- args
	return nil
}

func newTimelineTestWindow(t *testing.T) (*MainWindow, *timelineMPVBackend) {
	t.Helper()
	cfg, err := config.OpenStore("")
	if err != nil {
		t.Fatal(err)
	}
	backend := &timelineMPVBackend{&stubSpeedMPVBackend{closed: make(chan struct{})}, make(chan []string, 16)}
	mpvCtrl := mpv.NewController(backend)
	if err := mpvCtrl.Start(); err != nil {
		t.Fatal(err)
	}
	core := player.NewCore(1, player.CoreDeps{MPV: mpvCtrl, Config: cfg})
	core.Info.SetState(model.StatePlaying)
	w := New(core, cfg, nil, appui.AppActions{})
	t.Cleanup(core.Shutdown)
	t.Cleanup(w.Close)
	return w, backend
}

func expectTimelineCommand(t *testing.T, backend *timelineMPVBackend, want ...string) {
	t.Helper()
	select {
	case got := <-backend.commands:
		if !slices.Equal(got, want) {
			t.Fatalf("mpv command = %v, want %v", got, want)
		}
	case <-time.After(time.Second):
		t.Fatalf("did not receive mpv command %v", want)
	}
}

func TestKeyboardSeekIntervals(t *testing.T) {
	w, backend := newTimelineTestWindow(t)
	for _, tc := range []struct {
		mods ui.Modifiers
		step string
	}{
		{0, "5"}, {ui.Ctrl, "30"}, {ui.Super, "30"}, {ui.Shift, "60"},
		{ui.Ctrl | ui.Alt, "300"}, {ui.Super | ui.Alt, "300"},
	} {
		if !w.handleKeyEvent(ui.KeyEvent{Key: ui.KeyRight, Mods: tc.mods}) {
			t.Fatalf("Right with modifiers %v was not handled", tc.mods)
		}
		expectTimelineCommand(t, backend, "seek", tc.step, "relative+keyframes")
		if !w.handleKeyEvent(ui.KeyEvent{Key: ui.KeyLeft, Mods: tc.mods}) {
			t.Fatalf("Left with modifiers %v was not handled", tc.mods)
		}
		expectTimelineCommand(t, backend, "seek", "-"+tc.step, "relative+keyframes")
	}
	for key, value := range map[config.Key]any{
		config.KeySeekStepExtraLarge: 7.5,
		config.KeySeekUseKeyframes:   false,
	} {
		if err := w.cfg.Set(key, value); err != nil {
			t.Fatal(err)
		}
	}
	w.handleKeyEvent(ui.KeyEvent{Key: ui.KeyRight, Mods: ui.Super | ui.Alt})
	expectTimelineCommand(t, backend, "seek", "7.5", "relative+exact")
}

func TestPauseWhileSeeking(t *testing.T) {
	w, backend := newTimelineTestWindow(t)
	w.beginTimelineScrub()
	w.endTimelineScrub()
	if len(backend.commands) != 0 || w.pausedForScrub {
		t.Fatal("scrubbing changed playback with the preference off")
	}
	if err := w.cfg.Set(config.KeyPauseWhileSeeking, true); err != nil {
		t.Fatal(err)
	}
	w.beginTimelineScrub()
	expectTimelineCommand(t, backend, "set", "pause", "yes")
	if err := w.core.SeekFromSlider(3); err != nil {
		t.Fatal(err)
	}
	expectTimelineCommand(t, backend, "seek", "3", "absolute+keyframes")
	w.endTimelineScrub()
	expectTimelineCommand(t, backend, "set", "pause", "no")
	w.core.Info.SetState(model.StatePaused)
	w.beginTimelineScrub()
	w.endTimelineScrub()
	if len(backend.commands) != 0 || w.pausedForScrub {
		t.Fatal("a paused player must stay paused across a scrub")
	}
}

func TestPlaybackTimeWithMilliseconds(t *testing.T) {
	w, _ := newTimelineTestWindow(t)
	if err := w.cfg.Set(config.KeyShowTimeMilliseconds, true); err != nil {
		t.Fatal(err)
	}
	showMilliseconds := w.timeMillisecondsSig.Peek()
	if !showMilliseconds {
		t.Fatal("the window did not observe the time display preference")
	}
	if elapsed, total := formatCinemaTimeDisplay(11.125, 44.5, 1, false, false, showMilliseconds); elapsed != "0:11.125" || total != "0:44.500" {
		t.Fatalf("elapsed and duration = %q, %q", elapsed, total)
	}
	if remaining, _ := formatCinemaTimeDisplay(11.125, 44.5, 2, true, true, showMilliseconds); remaining != "-0:16.687" {
		t.Fatalf("scaled remaining time = %q", remaining)
	}
}
