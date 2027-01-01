package mainwin

import (
	"math"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/mpv"
	"github.com/nexmoe/BeePlayer/internal/player"
	"github.com/nexmoe/BeePlayer/internal/plugin"
	"github.com/nexmoe/BeePlayer/internal/review"
	appui "github.com/nexmoe/BeePlayer/internal/ui"
	uireview "github.com/nexmoe/BeePlayer/internal/ui/review"
)

func TestUserPluginStageInput(t *testing.T) {
	t.Run("user can intercept stage gestures and let other events fall through", func(t *testing.T) {
		// Given a player with real JavaScript listeners and a configured click action.
		dir := t.TempDir()
		root := filepath.Join(dir, "stage.beeplugin")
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
		write("Info.json", `{"beeplayerApiVersion":1,"name":"Stage","identifier":"test.stage","version":"1","author":{"name":"Test"},"entry":"main.js"}`)
		write("main.js", `
			globalThis.consume = true;
			globalThis.events = [];
			const input = beeplayer.input;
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
		if err := plugins.PrepareInstalled(id); err != nil {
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

type arrowHoldMPVBackend struct {
	*stubSpeedMPVBackend
	mu       sync.Mutex
	speed    float64
	paused   bool
	commands [][]string
	speeds   []float64
	pauses   []bool
}

func newArrowHoldMPVBackend(initialSpeed float64, paused bool) *arrowHoldMPVBackend {
	return &arrowHoldMPVBackend{
		stubSpeedMPVBackend: &stubSpeedMPVBackend{closed: make(chan struct{})},
		speed:               initialSpeed,
		paused:              paused,
	}
}

func (b *arrowHoldMPVBackend) Get(prop string, _ mpv.Format) (any, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	switch prop {
	case "speed":
		return b.speed, nil
	case "pause":
		return b.paused, nil
	default:
		return nil, nil
	}
}

func (b *arrowHoldMPVBackend) Set(prop string, _ mpv.Format, val any) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	switch prop {
	case "speed":
		if v, ok := val.(float64); ok {
			b.speed = v
			b.speeds = append(b.speeds, v)
		}
	case "pause":
		if v, ok := val.(bool); ok {
			b.paused = v
			b.pauses = append(b.pauses, v)
		}
	}
	return nil
}

func (b *arrowHoldMPVBackend) Command(args []string, _ uint64, _ bool) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.commands = append(b.commands, slices.Clone(args))
	return nil
}

func (b *arrowHoldMPVBackend) currentSpeed() float64 {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.speed
}

func (b *arrowHoldMPVBackend) isPaused() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.paused
}

func (b *arrowHoldMPVBackend) takeCommands() [][]string {
	b.mu.Lock()
	defer b.mu.Unlock()
	out := b.commands
	b.commands = nil
	return out
}

func newArrowHoldTestWindow(t *testing.T, initialSpeed float64, paused bool) (*MainWindow, *player.Core, *config.Store, *arrowHoldMPVBackend, *ui.Tester) {
	t.Helper()
	mw, core, cfg, _ := newTestMainWindow(t)
	backend := newArrowHoldMPVBackend(initialSpeed, paused)
	mpvCtrl := mpv.NewController(backend)
	if err := mpvCtrl.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(mpvCtrl.Shutdown)
	core.MPV = mpvCtrl
	core.Info.Update(func(s *player.Snapshot) {
		s.Speed = initialSpeed
		if paused {
			s.State = model.StatePaused
		} else {
			s.State = model.StatePlaying
		}
	})
	tt := ui.NewTester(mw.View, 960, 540)
	t.Cleanup(tt.Close)
	tt.Frame()
	return mw, core, cfg, backend, tt
}

func TestArrowHoldTemporarySpeed(t *testing.T) {
	t.Run("short tap seeks on release without changing speed", func(t *testing.T) {
		mw, _, _, backend, tt := newArrowHoldTestWindow(t, 1.25, false)

		tt.KeyPress(0, ui.KeyRight)
		tt.Advance(arrowHoldDelay / 2)
		if got := backend.currentSpeed(); got != 1.25 {
			t.Fatalf("speed changed before hold delay: %v", got)
		}
		if cmds := backend.takeCommands(); len(cmds) != 0 {
			t.Fatalf("unexpected early seek before release: %v", cmds)
		}

		tt.KeyRelease(0, ui.KeyRight)
		// Wait briefly for seek worker goroutine.
		deadline := time.Now().Add(time.Second)
		var cmds [][]string
		for time.Now().Before(deadline) {
			if cmds = backend.takeCommands(); len(cmds) > 0 {
				break
			}
			time.Sleep(5 * time.Millisecond)
		}
		if len(cmds) != 1 || !slices.Equal(cmds[0], []string{"seek", "5", "relative+keyframes"}) {
			t.Fatalf("short Right tap commands = %v, want seek 5", cmds)
		}
		if got := backend.currentSpeed(); got != 1.25 || mw.core.IsTemporarySpeedActive() {
			t.Fatalf("speed after short tap = %v active=%v, want 1.25 false", got, mw.core.IsTemporarySpeedActive())
		}

		// Quick tap via Tester.Key also seeks immediately.
		tt.Key(0, ui.KeyLeft)
		deadline = time.Now().Add(time.Second)
		for time.Now().Before(deadline) {
			if cmds = backend.takeCommands(); len(cmds) > 0 {
				break
			}
			time.Sleep(5 * time.Millisecond)
		}
		if len(cmds) != 1 || !slices.Equal(cmds[0], []string{"seek", "-5", "relative+keyframes"}) {
			t.Fatalf("short Left tap commands = %v, want seek -5", cmds)
		}
	})

	t.Run("long press Right speeds up and Left slows down with persistent OSD, restoring on release", func(t *testing.T) {
		mw, core, cfg, backend, tt := newArrowHoldTestWindow(t, 1.5, false)
		if err := cfg.Set(config.KeyOsdAutoHideTimeout, 0.5); err != nil {
			t.Fatal(err)
		}

		// Long-press Right -> 2.0x.
		tt.KeyPress(0, ui.KeyRight)
		tt.Advance(arrowHoldDelay)
		if got := backend.currentSpeed(); math.Abs(got-2.0) > 1e-6 {
			t.Fatalf("Right hold speed = %v, want 2.0", got)
		}
		if !core.IsTemporarySpeedActive() {
			t.Fatal("expected temporary speed active while holding Right")
		}
		// OS repeats while held must not trigger seeks or reset speed.
		tt.KeyRepeat(0, ui.KeyRight)
		tt.KeyRepeat(0, ui.KeyRight)
		tt.Advance(2 * time.Second)
		if !mw.osdVisibleSig.Peek() || mw.osdMsgSig.Peek().Type != model.OSDSpeed || mw.osdMsgSig.Peek().Text != "2" {
			t.Fatalf("OSD did not stay visible while holding Right: visible=%v msg=%+v", mw.osdVisibleSig.Peek(), mw.osdMsgSig.Peek())
		}
		if cmds := backend.takeCommands(); len(cmds) != 0 {
			t.Fatalf("unexpected seek commands during Right hold: %v", cmds)
		}

		// Releasing Right (even with Shift pressed before release) restores 1.5x and auto-fades OSD.
		tt.KeyRelease(ui.Shift, ui.KeyRight)
		if got := backend.currentSpeed(); math.Abs(got-1.5) > 1e-6 {
			t.Fatalf("speed after Right release = %v, want 1.5", got)
		}
		if core.IsTemporarySpeedActive() {
			t.Fatal("temporary speed remained active after Right release")
		}
		if mw.osdMsgSig.Peek().Text != "1.5" {
			t.Fatalf("restored OSD text = %q, want 1.5", mw.osdMsgSig.Peek().Text)
		}
		tt.Advance(600 * time.Millisecond)
		if mw.osdVisibleSig.Peek() {
			t.Fatal("restored speed OSD did not auto-fade after release")
		}

		// Long-press Left -> 0.5x slow motion, then release -> restores 1.5x.
		tt.KeyPress(0, ui.KeyLeft)
		tt.Advance(arrowHoldDelay)
		if got := backend.currentSpeed(); math.Abs(got-0.5) > 1e-6 {
			t.Fatalf("Left hold speed = %v, want 0.5", got)
		}
		tt.KeyRepeat(0, ui.KeyLeft)
		if cmds := backend.takeCommands(); len(cmds) != 0 {
			t.Fatalf("unexpected seek commands during Left hold: %v", cmds)
		}
		tt.KeyRelease(0, ui.KeyLeft)
		if got := backend.currentSpeed(); math.Abs(got-1.5) > 1e-6 {
			t.Fatalf("speed after Left release = %v, want 1.5", got)
		}
	})

	t.Run("custom speeds, early OS repeat, and mid-hold direction switch", func(t *testing.T) {
		_, _, cfg, backend, tt := newArrowHoldTestWindow(t, 1.0, false)
		if err := cfg.Set(config.KeyArrowHoldSpeedForward, 3.0); err != nil {
			t.Fatal(err)
		}
		if err := cfg.Set(config.KeyArrowHoldSpeedBackward, 0.25); err != nil {
			t.Fatal(err)
		}

		// Early KeyRepeat before arrowHoldDelay activates immediately without seeking.
		tt.KeyPress(0, ui.KeyRight)
		tt.Advance(arrowHoldDelay / 3)
		tt.KeyRepeat(0, ui.KeyRight)
		if got := backend.currentSpeed(); math.Abs(got-3.0) > 1e-6 {
			t.Fatalf("early-repeat Right speed = %v, want 3.0", got)
		}

		// Switching directly to Left while Right is still held changes to 0.25x and keeps 1.0x saved.
		tt.KeyPress(0, ui.KeyLeft)
		if got := backend.currentSpeed(); math.Abs(got-0.25) > 1e-6 {
			t.Fatalf("switched Left speed = %v, want 0.25", got)
		}
		// Releasing the old Right key does not cancel the active Left hold.
		tt.KeyRelease(0, ui.KeyRight)
		if got := backend.currentSpeed(); math.Abs(got-0.25) > 1e-6 {
			t.Fatalf("speed after releasing superseded Right = %v, want 0.25", got)
		}
		tt.KeyRelease(0, ui.KeyLeft)
		if got := backend.currentSpeed(); math.Abs(got-1.0) > 1e-6 {
			t.Fatalf("speed after releasing Left = %v, want 1.0", got)
		}
		if cmds := backend.takeCommands(); len(cmds) != 0 {
			t.Fatalf("unexpected seek commands: %v", cmds)
		}
	})

	t.Run("holding while paused temporarily plays and re-pauses on release", func(t *testing.T) {
		_, _, _, backend, tt := newArrowHoldTestWindow(t, 1.0, true)

		tt.KeyPress(0, ui.KeyRight)
		tt.Advance(arrowHoldDelay)
		if got := backend.currentSpeed(); math.Abs(got-2.0) > 1e-6 || backend.isPaused() {
			t.Fatalf("while holding from pause: speed=%v paused=%v, want 2.0 false", got, backend.isPaused())
		}
		tt.KeyRelease(0, ui.KeyRight)
		if got := backend.currentSpeed(); math.Abs(got-1.0) > 1e-6 || !backend.isPaused() {
			t.Fatalf("after releasing from pause: speed=%v paused=%v, want 1.0 true", got, backend.isPaused())
		}
	})

	t.Run("Escape, interactive crop, and disabling preference behave cleanly", func(t *testing.T) {
		mw, _, cfg, backend, tt := newArrowHoldTestWindow(t, 1.25, false)

		// Escape cancels active hold and suppresses stray repeats until KeyRelease.
		tt.KeyPress(0, ui.KeyRight)
		tt.Advance(arrowHoldDelay)
		if got := backend.currentSpeed(); math.Abs(got-2.0) > 1e-6 {
			t.Fatalf("speed = %v, want 2.0", got)
		}
		tt.Key(0, ui.KeyEscape)
		if got := backend.currentSpeed(); math.Abs(got-1.25) > 1e-6 {
			t.Fatalf("speed after Escape = %v, want 1.25", got)
		}
		tt.KeyRepeat(0, ui.KeyRight)
		tt.KeyRelease(0, ui.KeyRight)
		if cmds := backend.takeCommands(); len(cmds) != 0 {
			t.Fatalf("stray repeat after Escape triggered seek: %v", cmds)
		}

		// Entering interactive crop restores speed.
		tt.KeyPress(0, ui.KeyLeft)
		tt.Advance(arrowHoldDelay)
		mw.EnterInteractiveCrop()
		if got := backend.currentSpeed(); math.Abs(got-1.25) > 1e-6 {
			t.Fatalf("speed after EnterInteractiveCrop = %v, want 1.25", got)
		}
		mw.ExitInteractiveCrop(false)
		tt.KeyRelease(0, ui.KeyLeft)

		// Turning off KeyArrowHoldSpeedEnabled restores immediate seek on keydown.
		if err := cfg.Set(config.KeyArrowHoldSpeedEnabled, false); err != nil {
			t.Fatal(err)
		}
		tt.KeyPress(0, ui.KeyRight)
		deadline := time.Now().Add(time.Second)
		var cmds [][]string
		for time.Now().Before(deadline) {
			if cmds = backend.takeCommands(); len(cmds) > 0 {
				break
			}
			time.Sleep(5 * time.Millisecond)
		}
		if len(cmds) != 1 || !slices.Equal(cmds[0], []string{"seek", "5", "relative+keyframes"}) {
			t.Fatalf("disabled hold-speed keydown commands = %v, want seek 5", cmds)
		}
		tt.Advance(arrowHoldDelay * 2)
		if got := backend.currentSpeed(); math.Abs(got-1.25) > 1e-6 {
			t.Fatalf("speed changed while preference disabled: %v", got)
		}
		tt.KeyRelease(0, ui.KeyRight)
	})

	t.Run("long press still works when PlaySlider has focus", func(t *testing.T) {
		mw, core, _, backend, tt := newArrowHoldTestWindow(t, 1.0, false)
		core.Info.Update(func(s *player.Snapshot) {
			s.Duration = 120
			s.Position = 30
		})
		mw.FadeInControls()
		tt.Frame()
		// Focus the timeline PlaySlider (simulating a user who just clicked/dragged it).
		if err := tt.Focus("Playback Position"); err != nil {
			t.Fatalf("focus PlaySlider: %v", err)
		}
		tt.KeyPress(0, ui.KeyRight)
		tt.Advance(arrowHoldDelay)
		if got := backend.currentSpeed(); math.Abs(got-2.0) > 1e-6 {
			t.Fatalf("speed while holding Right with PlaySlider focused = %v, want 2.0", got)
		}
		if cmds := backend.takeCommands(); len(cmds) != 0 {
			t.Fatalf("PlaySlider hijacked Right hold into seek: %v", cmds)
		}
		tt.KeyRelease(0, ui.KeyRight)
		if got := backend.currentSpeed(); math.Abs(got-1.0) > 1e-6 {
			t.Fatalf("speed after releasing Right = %v, want 1.0", got)
		}
	})
}

type focusInputSidebarStub struct {
	text *ui.Signal[string]
}

func (f *focusInputSidebarStub) Toggle(appui.SidebarTab)         {}
func (f *focusInputSidebarStub) Show(appui.SidebarTab)           {}
func (f *focusInputSidebarStub) HideAll()                        {}
func (f *focusInputSidebarStub) IsAnyShowing() bool              { return true }
func (f *focusInputSidebarStub) IsShowing(appui.SidebarTab) bool { return false }
func (f *focusInputSidebarStub) RenderLeading()                  {}
func (f *focusInputSidebarStub) RenderTrailing() {
	ui.Column().Style(s.Width(260), s.Height(s.Fill), s.Padding(8)).Children(func() {
		ui.TextInput(f.text).Label("Sidebar Search Input").Style(s.Width(s.Fill))
	})
}

func TestStageClickDismissesPopoverAndRestoresFocusBeforePausing(t *testing.T) {
	newPauseTrackedWindow := func(t *testing.T, sidebars appui.SidebarHost) (*MainWindow, *player.Core, *int) {
		t.Helper()
		cfg, err := config.OpenStore("")
		if err != nil {
			t.Fatal(err)
		}
		backend := &stubSpeedMPVBackend{closed: make(chan struct{})}
		pauseCount := 0
		core := player.NewCore(1, player.CoreDeps{Config: cfg})
		t.Cleanup(core.Shutdown)
		backend.onSet = func(prop string, val any) {
			if prop == "pause" {
				if paused, ok := val.(bool); ok {
					pauseCount++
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
			snap.Duration = 120
			snap.Position = 10
			snap.Chapters = []model.Chapter{
				{Index: 0, Title: "Intro", Time: 0},
				{Index: 1, Title: "Chapter One", Time: 40},
			}
		})
		mw := New(core, cfg, sidebars, appui.AppActions{})
		t.Cleanup(mw.Close)
		return mw, core, &pauseCount
	}

	t.Run("clicking stage while OSC popover is open only closes popover and rapid second click pauses instead of fullscreen", func(t *testing.T) {
		mw, core, pauseCount := newPauseTrackedWindow(t, nil)
		tt := ui.NewTester(mw.View, 960, 540)
		t.Cleanup(tt.Close)
		stagePoint := ui.Point{X: 200, Y: 200}

		// 1. Quick Settings popover open -> clicking video stage closes popover without pausing.
		if err := tt.Click("Quick Settings"); err != nil {
			t.Fatalf("open Quick Settings: %v", err)
		}
		if !mw.settingsPopoverOpen.Peek() {
			t.Fatal("expected Quick Settings popover open")
		}
		tt.ClickCount(stagePoint, 1)
		tt.Advance(singleClickActionDelay + 50*time.Millisecond)
		if mw.settingsPopoverOpen.Peek() {
			t.Fatal("expected clicking video stage to close Quick Settings popover")
		}
		if *pauseCount != 0 || core.Info.Snapshot().State != model.StatePlaying {
			t.Fatalf("clicking stage to dismiss Quick Settings paused video: pauseCount=%d state=%v", *pauseCount, core.Info.Snapshot().State)
		}

		// 2. Speed popover open -> click 1 dismisses popover; rapid click 2 (Clicks=2) pauses instead of toggling fullscreen.
		if err := tt.Click("Playback Speed"); err != nil {
			t.Fatalf("open Playback Speed: %v", err)
		}
		if !mw.speedPopoverOpen.Peek() {
			t.Fatal("expected Speed popover open")
		}
		tt.ClickCount(stagePoint, 1)
		if mw.speedPopoverOpen.Peek() {
			t.Fatal("expected Speed popover closed on stage click")
		}
		tt.Advance(80 * time.Millisecond)
		tt.ClickCount(stagePoint, 2)
		tt.Advance(singleClickActionDelay)
		if mw.isFullScreenSig.Peek() {
			t.Fatal("rapid click after dismissing popover accidentally toggled fullscreen")
		}
		if *pauseCount != 1 || core.Info.Snapshot().State != model.StatePaused {
			t.Fatalf("expected rapid follow-up click to pause video: pauseCount=%d state=%v", *pauseCount, core.Info.Snapshot().State)
		}

		// 3. Chapters popover open -> clicking video stage closes popover without toggling playback.
		core.Info.SetState(model.StatePlaying)
		if err := tt.Click("Current Chapter"); err != nil {
			t.Fatalf("open Chapters: %v", err)
		}
		if !mw.chaptersPopoverOpen.Peek() {
			t.Fatal("expected Chapters popover open")
		}
		tt.ClickCount(stagePoint, 1)
		tt.Advance(singleClickActionDelay + 50*time.Millisecond)
		if mw.chaptersPopoverOpen.Peek() {
			t.Fatal("expected Chapters popover closed on stage click")
		}
		if *pauseCount != 1 || core.Info.Snapshot().State != model.StatePlaying {
			t.Fatalf("dismissing Chapters popover changed playback: pauseCount=%d state=%v", *pauseCount, core.Info.Snapshot().State)
		}
	})

	t.Run("clicking stage while Studio HUD popover is open only closes popover", func(t *testing.T) {
		mw, core, pauseCount := newPauseTrackedWindow(t, nil)
		hudState := ui.NewSignalFunc(uireview.HUDState{
			WorkspaceMode: review.ModeStudio,
		}, nil)
		mw.SetReviewHUD(hudState, uireview.HUDActions{})
		tt := ui.NewTester(mw.View, 1100, 640)
		t.Cleanup(tt.Close)

		mw.review.hudCtrl.ColorPopoverOpen.Set(true)
		tt.Frame()
		if !mw.anyStudioPopoverOpenPeek() {
			t.Fatal("expected Studio Color popover open")
		}
		tt.ClickCount(ui.Point{X: 260, Y: 260}, 1)
		tt.Advance(singleClickActionDelay + 50*time.Millisecond)
		if mw.anyStudioPopoverOpenPeek() {
			t.Fatal("expected Studio Color popover closed on stage click")
		}
		if *pauseCount != 0 || core.Info.Snapshot().State != model.StatePlaying {
			t.Fatalf("dismissing Studio popover paused video: pauseCount=%d state=%v", *pauseCount, core.Info.Snapshot().State)
		}
	})

	t.Run("clicking stage while sidebar text input has focus blurs input without pausing", func(t *testing.T) {
		sb := &focusInputSidebarStub{text: ui.NewSignal("")}
		mw, core, pauseCount := newPauseTrackedWindow(t, sb)
		tt := ui.NewTester(mw.View, 960, 540)
		t.Cleanup(tt.Close)
		stagePoint := ui.Point{X: 200, Y: 200}

		if err := tt.Focus("Sidebar Search Input"); err != nil {
			t.Fatalf("focus sidebar text input: %v", err)
		}
		if !tt.Focused("Sidebar Search Input") {
			t.Fatal("expected Sidebar Search Input to hold focus")
		}

		// First click on Video Stage restores focus to the stage without pausing.
		tt.ClickCount(stagePoint, 1)
		tt.Advance(singleClickActionDelay + 50*time.Millisecond)
		if tt.Focused("Sidebar Search Input") {
			t.Fatal("expected clicking video stage to blur Sidebar Search Input")
		}
		if *pauseCount != 0 || core.Info.Snapshot().State != model.StatePlaying {
			t.Fatalf("clicking stage to blur text input paused video: pauseCount=%d state=%v", *pauseCount, core.Info.Snapshot().State)
		}

		// Subsequent click on Video Stage pauses normally.
		tt.ClickCount(stagePoint, 1)
		tt.Advance(singleClickActionDelay)
		if *pauseCount != 1 || core.Info.Snapshot().State != model.StatePaused {
			t.Fatalf("expected second click after focus restoration to pause: pauseCount=%d state=%v", *pauseCount, core.Info.Snapshot().State)
		}
	})

	t.Run("clicking stage while window is inactive does not pause", func(t *testing.T) {
		mw, core, pauseCount := newPauseTrackedWindow(t, nil)
		tt := ui.NewTester(mw.View, 960, 540)
		t.Cleanup(tt.Close)
		stagePoint := ui.Point{X: 200, Y: 200}

		tt.SetWindowActive(false)
		tt.ClickCount(stagePoint, 1)
		tt.Advance(singleClickActionDelay + 50*time.Millisecond)
		if *pauseCount != 0 || core.Info.Snapshot().State != model.StatePlaying {
			t.Fatalf("clicking stage while window inactive paused video: pauseCount=%d state=%v", *pauseCount, core.Info.Snapshot().State)
		}

		tt.SetWindowActive(true)
		tt.ClickCount(stagePoint, 1)
		tt.Advance(singleClickActionDelay)
		if *pauseCount != 1 || core.Info.Snapshot().State != model.StatePaused {
			t.Fatalf("expected click after window activation to pause: pauseCount=%d state=%v", *pauseCount, core.Info.Snapshot().State)
		}
	})
}
