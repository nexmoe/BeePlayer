package mainwin

import (
	"context"
	"math"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/mpv"
	"github.com/nexmoe/BeePlayer/internal/player"
	appuib "github.com/nexmoe/BeePlayer/internal/ui"
)

type recordingMPVBackend struct {
	mu       sync.Mutex
	commands [][]string
	props    map[string]any
	onSet    func(prop string, val any)
	closed   chan struct{}
}

func newRecordingMPVBackend() *recordingMPVBackend {
	return &recordingMPVBackend{
		props:  make(map[string]any),
		closed: make(chan struct{}),
	}
}

func (b *recordingMPVBackend) Start() error                             { return nil }
func (b *recordingMPVBackend) Observe(uint64, string, mpv.Format) error { return nil }
func (b *recordingMPVBackend) Unobserve(uint64) error                   { return nil }
func (b *recordingMPVBackend) CommandString(string) error               { return nil }
func (b *recordingMPVBackend) Wake()                                    {}
func (b *recordingMPVBackend) AddHook(uint64, string, int) error        { return nil }
func (b *recordingMPVBackend) ContinueHook(uint64) error                { return nil }

func (b *recordingMPVBackend) Get(prop string, _ mpv.Format) (any, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.props[prop], nil
}

func (b *recordingMPVBackend) Set(prop string, _ mpv.Format, val any) error {
	b.mu.Lock()
	b.props[prop] = val
	fn := b.onSet
	b.mu.Unlock()
	if fn != nil {
		fn(prop, val)
	}
	return nil
}

func (b *recordingMPVBackend) Command(args []string, _ uint64, _ bool) error {
	b.mu.Lock()
	cp := append([]string(nil), args...)
	b.commands = append(b.commands, cp)
	b.mu.Unlock()
	return nil
}

func (b *recordingMPVBackend) Poll(d time.Duration) (mpv.Event, error) {
	select {
	case <-b.closed:
		return mpv.Event{Type: mpv.EventShutdown}, nil
	case <-time.After(d):
		return mpv.Event{}, nil
	}
}

func (b *recordingMPVBackend) Close() {
	select {
	case <-b.closed:
	default:
		close(b.closed)
	}
}

func (b *recordingMPVBackend) seekCommands() [][]string {
	b.mu.Lock()
	defer b.mu.Unlock()
	var out [][]string
	for _, cmd := range b.commands {
		if len(cmd) > 0 && cmd[0] == "seek" {
			out = append(out, cmd)
		}
	}
	return out
}

func (b *recordingMPVBackend) waitSeekCount(t *testing.T, want int) [][]string {
	t.Helper()
	deadline := time.Now().Add(500 * time.Millisecond)
	for time.Now().Before(deadline) {
		if cmds := b.seekCommands(); len(cmds) >= want {
			return cmds
		}
		time.Sleep(5 * time.Millisecond)
	}
	return b.seekCommands()
}

func (b *recordingMPVBackend) hasCommand(prefix ...string) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, cmd := range b.commands {
		if len(cmd) < len(prefix) {
			continue
		}
		match := true
		for i := range prefix {
			if cmd[i] != prefix[i] {
				match = false
				break
			}
		}
		if match {
			return true
		}
	}
	return false
}

func (b *recordingMPVBackend) prop(name string) (any, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	v, ok := b.props[name]
	return v, ok
}

func newEmbeddedTestPlayer(t *testing.T) (*MainWindow, *player.Core, *recordingMPVBackend) {
	t.Helper()
	cfg, err := config.OpenStore("")
	if err != nil {
		t.Fatalf("open config: %v", err)
	}
	backend := newRecordingMPVBackend()
	mpvCtrl := mpv.NewController(backend)
	if err := mpvCtrl.Start(); err != nil {
		t.Fatalf("start mpv: %v", err)
	}
	t.Cleanup(mpvCtrl.Shutdown)

	core := player.NewCore(1, player.CoreDeps{Config: cfg, MPV: mpvCtrl})
	backend.onSet = func(prop string, val any) {
		switch prop {
		case "volume":
			if v, ok := val.(float64); ok {
				core.Info.Update(func(s *player.Snapshot) { s.Volume = v })
			}
		case "speed":
			if v, ok := val.(float64); ok {
				core.Info.Update(func(s *player.Snapshot) { s.Speed = v })
			}
		case "pause":
			if v, ok := val.(bool); ok {
				core.Info.Update(func(s *player.Snapshot) {
					if v {
						s.State = model.StatePaused
					} else {
						s.State = model.StatePlaying
					}
				})
			}
		case "sub-delay":
			if v, ok := val.(float64); ok {
				core.Info.Update(func(s *player.Snapshot) { s.SubDelay = v })
			}
		case "audio-delay":
			if v, ok := val.(float64); ok {
				core.Info.Update(func(s *player.Snapshot) { s.AudioDelay = v })
			}
		case "video-crop":
			if v, ok := val.(string); ok {
				core.Info.Update(func(s *player.Snapshot) { s.Crop = v })
			}
		}
	}
	core.Info.Update(func(s *player.Snapshot) {
		s.State = model.StatePlaying
		s.Title = "Episode 01"
		s.CurrentURL = "file:///ep01.mkv"
		s.Position = 848 // 00:14:08
		s.Duration = 3600
		s.Volume = 50
		s.Speed = 1.0
		s.VideoWidth = 1920
		s.VideoHeight = 1080
	})
	mw := New(core, cfg, newStubSidebarHost(), appuib.AppActions{})
	mw.SetEmbeddedHost(nil, nil, nil)
	t.Cleanup(mw.Close)
	return mw, core, backend
}

func TestTouchGestureHorizontalSeekPreviewCommitAndCancel(t *testing.T) {
	mw, _, backend := newEmbeddedTestPlayer(t)
	tt := ui.NewTester(mw.View, 400, 700)
	defer tt.Close()

	// 1. Small movement below 12 DIP threshold does NOT engage drag HUD.
	mw.handleStagePointer(ui.PointerEvent{Kind: ui.PointerPress, Button: 0, Window: ui.Point{X: 200, Y: 300}})
	mw.handleStagePointer(ui.PointerEvent{Kind: ui.PointerMove, Button: 0, Window: ui.Point{X: 208, Y: 302}})
	if mw.TouchHUD().Active {
		t.Fatalf("expected drag below 12 DIP threshold not to activate HUD, got %+v", mw.TouchHUD())
	}

	// 2. Dragging +96 DIP horizontally on a 400 DIP stage -> proportional seek preview (+0:22 / 00:14:30)
	// and axis locked even with later vertical drift.
	mw.handleStagePointer(ui.PointerEvent{Kind: ui.PointerMove, Button: 0, Window: ui.Point{X: 296, Y: 302}})
	hud := mw.TouchHUD()
	if !hud.Active || hud.Kind != touchGestureSeek {
		t.Fatalf("expected active seek HUD, got %+v", hud)
	}
	wantDelta := 96 * TouchSeekSecPerDIP(400)
	wantOffset := FormatTouchSeekOffset(wantDelta)
	wantTarget := FormatTouchSeekTarget(848 + wantDelta)
	if got := FormatTouchSeekOffset(hud.DeltaSec); got != wantOffset {
		t.Fatalf("seek offset = %q, want %s", got, wantOffset)
	}
	if got := FormatTouchSeekTarget(hud.TargetSec); got != wantTarget {
		t.Fatalf("seek target = %q, want %s", got, wantTarget)
	}
	tt.Frame()
	if !tt.HasText(wantOffset) || !tt.HasText(wantTarget) {
		t.Fatalf("expected seek preview HUD text %s and %s, texts=%v", wantOffset, wantTarget, tt.Texts())
	}

	// Vertical drift after horizontal axis lock must stay in seek mode (not switch to brightness/volume).
	mw.handleStagePointer(ui.PointerEvent{Kind: ui.PointerMove, Button: 0, Window: ui.Point{X: 296, Y: 100}})
	if mw.TouchHUD().Kind != touchGestureSeek {
		t.Fatalf("expected horizontal axis lock to remain seek, got %+v", mw.TouchHUD())
	}
	if len(backend.seekCommands()) != 0 {
		t.Fatalf("expected no seek committed before pointer release, got %v", backend.seekCommands())
	}

	// Release inside stage commits a single w.core.Seek.
	mw.handleStagePointer(ui.PointerEvent{Kind: ui.PointerRelease, Button: 0, Window: ui.Point{X: 296, Y: 302}})
	if mw.TouchHUD().Active {
		t.Fatal("expected seek HUD hidden after pointer release")
	}
	seeks := backend.waitSeekCount(t, 1)
	if len(seeks) != 1 {
		t.Fatalf("expected exactly 1 committed seek, got %d (%v)", len(seeks), seeks)
	}
	if !strings.HasPrefix(seeks[0][1], "21.6") {
		t.Fatalf("expected +21.6s seek command, got %v", seeks[0])
	}

	// 3. PointerCancel must cancel safely without committing another seek.
	mw.handleStagePointer(ui.PointerEvent{Kind: ui.PointerPress, Button: 0, Window: ui.Point{X: 200, Y: 300}})
	mw.handleStagePointer(ui.PointerEvent{Kind: ui.PointerMove, Button: 0, Window: ui.Point{X: 280, Y: 300}})
	if !mw.TouchHUD().Active {
		t.Fatal("expected HUD active during second drag")
	}
	mw.handleStagePointer(ui.PointerEvent{Kind: ui.PointerCancel, Button: 0, Window: ui.Point{X: 280, Y: 300}})
	if mw.TouchHUD().Active {
		t.Fatal("expected HUD cleared on PointerCancel")
	}
	if len(backend.seekCommands()) != 1 {
		t.Fatalf("expected PointerCancel not to commit seek, got %v", backend.seekCommands())
	}

	// 4. Release outside stage bounds cancels safely without committing seek.
	mw.handleStagePointer(ui.PointerEvent{Kind: ui.PointerPress, Button: 0, Window: ui.Point{X: 200, Y: 300}})
	mw.handleStagePointer(ui.PointerEvent{Kind: ui.PointerMove, Button: 0, Window: ui.Point{X: 280, Y: 300}})
	mw.handleStagePointer(ui.PointerEvent{Kind: ui.PointerRelease, Button: 0, Window: ui.Point{X: 520, Y: 300}})
	if len(backend.seekCommands()) != 1 {
		t.Fatalf("expected out-of-bounds release not to commit seek, got %v", backend.seekCommands())
	}
}

func TestTouchGestureVerticalBrightnessAndVolumeZones(t *testing.T) {
	mw, _, backend := newEmbeddedTestPlayer(t)
	tt := ui.NewTester(mw.View, 400, 600)
	defer tt.Close()

	// Hook brightness bridge to verify calls (and fallback behavior).
	var gotBrightness float64
	brightnessCalls := 0
	mw.touchDrag.getBrightness = func(context.Context) (float64, error) { return 0.5, nil }
	mw.touchDrag.setBrightness = func(_ context.Context, v float64) error {
		gotBrightness = v
		brightnessCalls++
		return nil
	}

	// Left 35% (x=60 of 400 = 15%) vertical drag up -> increases brightness.
	mw.handleStagePointer(ui.PointerEvent{Kind: ui.PointerPress, Button: 0, Window: ui.Point{X: 60, Y: 360}})
	mw.handleStagePointer(ui.PointerEvent{Kind: ui.PointerMove, Button: 0, Window: ui.Point{X: 60, Y: 260}})
	hud := mw.TouchHUD()
	if !hud.Active || hud.Kind != touchGestureBrightness {
		t.Fatalf("expected brightness HUD, got %+v", hud)
	}
	if brightnessCalls == 0 || gotBrightness <= 0.5 {
		t.Fatalf("expected brightness > 0.5 after upward drag, got %.2f (calls=%d)", gotBrightness, brightnessCalls)
	}
	tt.Frame()
	if rect, ok := tt.Find("Touch Brightness HUD"); !ok {
		t.Fatalf("expected compact Touch Brightness HUD pill rendered")
	} else if rect.H > 40 {
		t.Fatalf("expected slim single-line Brightness HUD pill (H <= 40), got %+v", rect)
	}
	if tt.HasText("%") {
		t.Fatalf("expected minimal icon+bar Brightness HUD without verbose percentage text, texts=%v", tt.Texts())
	}
	// Axis stays locked to brightness even on subsequent horizontal drift.
	mw.handleStagePointer(ui.PointerEvent{Kind: ui.PointerMove, Button: 0, Window: ui.Point{X: 240, Y: 260}})
	if mw.TouchHUD().Kind != touchGestureBrightness {
		t.Fatalf("expected vertical brightness axis lock, got %+v", mw.TouchHUD())
	}
	mw.handleStagePointer(ui.PointerEvent{Kind: ui.PointerRelease, Button: 0, Window: ui.Point{X: 240, Y: 260}})

	// Right 35% (x=340 of 400 = 85%) vertical drag up -> increases volume via core.SetVolume.
	mw.handleStagePointer(ui.PointerEvent{Kind: ui.PointerPress, Button: 0, Window: ui.Point{X: 340, Y: 360}})
	mw.handleStagePointer(ui.PointerEvent{Kind: ui.PointerMove, Button: 0, Window: ui.Point{X: 340, Y: 240}})
	hud = mw.TouchHUD()
	if !hud.Active || hud.Kind != touchGestureVolume {
		t.Fatalf("expected volume HUD, got %+v", hud)
	}
	volProp, ok := backend.prop("volume")
	if !ok {
		t.Fatal("expected volume property updated on core")
	}
	if volFloat, _ := volProp.(float64); volFloat <= 50 {
		t.Fatalf("expected volume > 50 after upward drag, got %.1f", volFloat)
	}
	tt.Frame()
	if rect, ok := tt.Find("Touch Volume HUD"); !ok {
		t.Fatalf("expected compact Touch Volume HUD pill rendered")
	} else if rect.H > 40 {
		t.Fatalf("expected slim single-line Volume HUD pill (H <= 40), got %+v", rect)
	}
	if tt.HasText("%") {
		t.Fatalf("expected minimal icon+bar Volume HUD without verbose percentage text, texts=%v", tt.Texts())
	}
	mw.handleStagePointer(ui.PointerEvent{Kind: ui.PointerRelease, Button: 0, Window: ui.Point{X: 340, Y: 240}})

	// Middle 30% (x=200 of 400 = 50%) vertical drag -> ignored (neither brightness nor volume).
	prevBrightCalls := brightnessCalls
	mw.handleStagePointer(ui.PointerEvent{Kind: ui.PointerPress, Button: 0, Window: ui.Point{X: 200, Y: 360}})
	mw.handleStagePointer(ui.PointerEvent{Kind: ui.PointerMove, Button: 0, Window: ui.Point{X: 200, Y: 240}})
	if mw.TouchHUD().Active || brightnessCalls != prevBrightCalls {
		t.Fatalf("expected middle zone vertical drag ignored, hud=%+v calls=%d", mw.TouchHUD(), brightnessCalls)
	}
	mw.handleStagePointer(ui.PointerEvent{Kind: ui.PointerRelease, Button: 0, Window: ui.Point{X: 200, Y: 240}})
}

func TestTouchGesturePreservesExistingDoubleTapZones(t *testing.T) {
	mw, _, backend := newEmbeddedTestPlayer(t)
	tt := ui.NewTester(mw.View, 400, 600)
	defer tt.Close()

	// Left double-tap (< 30%) seeks -10s.
	mw.handleStagePointer(ui.PointerEvent{Kind: ui.PointerPress, Button: 0, Clicks: 2, Window: ui.Point{X: 60, Y: 300}})
	mw.handleStagePointer(ui.PointerEvent{Kind: ui.PointerRelease, Button: 0, Clicks: 2, Window: ui.Point{X: 60, Y: 300}})
	seeks := backend.waitSeekCount(t, 1)
	if len(seeks) != 1 || !strings.HasPrefix(seeks[0][1], "-10") {
		t.Fatalf("expected -10 double-tap seek, got %v", seeks)
	}
	// Right double-tap (> 70%) seeks +10s.
	mw.handleStagePointer(ui.PointerEvent{Kind: ui.PointerPress, Button: 0, Clicks: 2, Window: ui.Point{X: 340, Y: 300}})
	mw.handleStagePointer(ui.PointerEvent{Kind: ui.PointerRelease, Button: 0, Clicks: 2, Window: ui.Point{X: 340, Y: 300}})

	seeks = backend.waitSeekCount(t, 2)
	if len(seeks) != 2 {
		t.Fatalf("expected 2 double-tap seeks, got %v", seeks)
	}
	if !strings.HasPrefix(seeks[0][1], "-10") || !strings.HasPrefix(seeks[1][1], "10") {
		t.Fatalf("expected -10 and +10 double-tap seeks, got %v", seeks)
	}
	// Verify brightness local fallback works gracefully with nil bridge hooks.
	mw.touchDrag.getBrightness = nil
	mw.touchDrag.setBrightness = nil
	mw.handleStagePointer(ui.PointerEvent{Kind: ui.PointerPress, Button: 0, Window: ui.Point{X: 50, Y: 360}})
	mw.handleStagePointer(ui.PointerEvent{Kind: ui.PointerMove, Button: 0, Window: ui.Point{X: 50, Y: 260}})
	if !mw.TouchHUD().Active || math.Abs(mw.TouchHUD().Level-0.5) < 0.05 {
		t.Fatalf("expected local brightness fallback to update level, got %+v", mw.TouchHUD())
	}
	mw.handleStagePointer(ui.PointerEvent{Kind: ui.PointerRelease, Button: 0, Window: ui.Point{X: 50, Y: 260}})
}

func TestTouchGestureDoubleTapAccumulation(t *testing.T) {
	mw, _, backend := newEmbeddedTestPlayer(t)
	tt := ui.NewTester(mw.View, 400, 600)
	defer tt.Close()
	tt.Frame()

	dispatched := 0
	tap := func(x, y float32, clicks int) {
		mw.handleStagePointer(ui.PointerEvent{Kind: ui.PointerPress, Button: 0, Clicks: clicks, Window: ui.Point{X: x, Y: y}})
		mw.handleStagePointer(ui.PointerEvent{Kind: ui.PointerRelease, Button: 0, Clicks: clicks, Window: ui.Point{X: x, Y: y}})
		// Advancing the UI clock alone does not run the player's seek worker.
		dispatched++
		backend.waitSeekCount(t, dispatched)
	}

	// Left double-tap (< 30%) accumulates -10s -> -20s -> -30s within 650ms without side prompt overlays.
	tap(60, 300, 2)
	tt.Advance(200 * time.Millisecond)
	tap(60, 300, 1)
	tt.Advance(200 * time.Millisecond)
	tap(60, 300, 1)
	if st := mw.TouchDoubleTapHUD(); !st.Active || st.Side != -1 || st.AccumSec != -30 {
		t.Fatalf("expected -30s left accumulated state, got %+v", st)
	}
	tt.Frame()
	if _, ok := tt.Find("Double Tap Seek Feedback"); ok {
		t.Fatal("did not expect left/right side Double Tap Seek Feedback overlay")
	}

	// Wait past 650ms accumulation window for auto-clear.
	tt.Advance(700 * time.Millisecond)
	tt.Frame()
	if mw.TouchDoubleTapHUD().Active {
		t.Fatalf("expected double-tap state cleared after 650ms window")
	}

	// Right double-tap (> 70%) starts fresh at +10s -> +20s without side prompt overlays.
	tap(340, 300, 2)
	tt.Advance(200 * time.Millisecond)
	tap(340, 300, 2)
	if st := mw.TouchDoubleTapHUD(); !st.Active || st.Side != +1 || st.AccumSec != 20 {
		t.Fatalf("expected +20s right accumulated state, got %+v", st)
	}
	tt.Frame()
	if _, ok := tt.Find("Double Tap Seek Feedback"); ok {
		t.Fatal("did not expect right side Double Tap Seek Feedback overlay")
	}
	seeks := backend.waitSeekCount(t, 5)
	if len(seeks) != 5 {
		t.Fatalf("expected 5 cumulative seek commands (-10x3, +10x2), got %d", len(seeks))
	}

	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("untracked reads: %v", u)
	}
	if ow := tt.OwnedWrites(); len(ow) > 0 {
		t.Errorf("owned writes: %v", ow)
	}
}

func TestTouchGestureLongPressTemp2xSpeedAndMutualExclusionWithDrag(t *testing.T) {
	mw, core, _ := newEmbeddedTestPlayer(t)
	core.Info.Update(func(s *player.Snapshot) { s.Speed = 1.25 })
	tt := ui.NewTester(mw.View, 400, 700)
	defer tt.Close()
	tt.Frame()

	// 1. Holding finger still (< 10 DIP) for 420ms engages temporary 2x speed.
	mw.handleStagePointer(ui.PointerEvent{Kind: ui.PointerPress, Button: 0, Clicks: 1, Window: ui.Point{X: 200, Y: 320}})
	mw.handleStagePointer(ui.PointerEvent{Kind: ui.PointerMove, Button: 0, Window: ui.Point{X: 205, Y: 324}}) // ~6.4 DIP < 10 DIP
	tt.Advance(300 * time.Millisecond)
	if mw.IsTouchTempSpeed2xActive() {
		t.Fatal("expected 2x speed NOT to engage before 420ms")
	}

	tt.Advance(150 * time.Millisecond)
	tt.Frame()
	if !mw.IsTouchTempSpeed2xActive() {
		t.Fatal("expected temporary 2x speed active after 420ms hold")
	}
	if got := core.Info.Snapshot().Speed; math.Abs(got-2.0) > 0.01 {
		t.Fatalf("playback speed during long-press = %.2f, want 2.0", got)
	}
	if !tt.HasText("2x >>") {
		t.Fatalf("expected frosted 2x >> capsule rendered, texts=%v", tt.Texts())
	}

	// Mutual exclusion: once 2x is active, dragging across the stage must NOT activate seek HUD.
	mw.handleStagePointer(ui.PointerEvent{Kind: ui.PointerMove, Button: 0, Window: ui.Point{X: 340, Y: 324}})
	if mw.TouchHUD().Active {
		t.Fatalf("expected drag ignored while temporary 2x speed is active, got HUD=%+v", mw.TouchHUD())
	}

	// Releasing finger immediately restores prior speed (1.25x).
	mw.handleStagePointer(ui.PointerEvent{Kind: ui.PointerRelease, Button: 0, Window: ui.Point{X: 340, Y: 324}})
	tt.Frame()
	if mw.IsTouchTempSpeed2xActive() {
		t.Fatal("expected temporary 2x speed ended on PointerRelease")
	}
	if got := core.Info.Snapshot().Speed; math.Abs(got-1.25) > 0.01 {
		t.Fatalf("restored playback speed = %.2f, want 1.25", got)
	}

	// 2. Mutual exclusion in the other direction: once drag engages (>= 12 DIP), pending long-press is cancelled.
	mw.handleStagePointer(ui.PointerEvent{Kind: ui.PointerPress, Button: 0, Clicks: 1, Window: ui.Point{X: 200, Y: 320}})
	mw.handleStagePointer(ui.PointerEvent{Kind: ui.PointerMove, Button: 0, Window: ui.Point{X: 260, Y: 320}})
	if !mw.TouchHUD().Active || mw.TouchHUD().Kind != touchGestureSeek {
		t.Fatalf("expected horizontal drag to engage seek HUD, got %+v", mw.TouchHUD())
	}
	tt.Advance(500 * time.Millisecond)
	if mw.IsTouchTempSpeed2xActive() {
		t.Fatal("expected drag engagement to cancel pending long-press 2x timer")
	}
	mw.handleStagePointer(ui.PointerEvent{Kind: ui.PointerCancel, Button: 0, Window: ui.Point{X: 260, Y: 320}})

	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("untracked reads: %v", u)
	}
	if ow := tt.OwnedWrites(); len(ow) > 0 {
		t.Errorf("owned writes: %v", ow)
	}
}

func TestTouchGestureScreenLockBlocksStageAndUnlocksCleanly(t *testing.T) {
	mw, core, backend := newEmbeddedTestPlayer(t)
	tt := ui.NewTester(mw.View, 390, 844)
	defer tt.Close()
	tt.Frame()

	// Lock via right-center Lock Screen button.
	lockRect, okLock := tt.Find("Lock Screen")
	if !okLock {
		t.Fatal("expected right-center Lock Screen button")
	}
	if math.Abs(float64((lockRect.Y+lockRect.H/2)-422)) > 4.0 {
		t.Fatalf("expected Lock Screen vertically centered around Y=422, got %+v", lockRect)
	}
	if err := tt.Click("Lock Screen"); err != nil {
		t.Fatalf("click Lock Screen: %v", err)
	}
	tt.Advance(250 * time.Millisecond)
	tt.Frame()
	if !mw.IsTouchLocked() {
		t.Fatal("expected Screen Lock active after clicking Lock Screen")
	}
	if mw.shouldShowFadeableControls() {
		t.Fatal("expected OSC/titlebar hidden while Screen Lock is active")
	}
	if !mw.IsUnlockPromptVisible() {
		t.Fatal("expected Unlock icon briefly visible immediately after locking")
	}
	unlockRect, okUnlock := tt.Find("Unlock Screen")
	if !okUnlock {
		t.Fatal("expected Unlock Screen icon button rendered")
	}
	if unlockRect.W < 44 || unlockRect.H < 44 {
		t.Fatalf("Unlock Screen touch target too small: %+v (want >= 44x44)", unlockRect)
	}
	if math.Abs(float64(unlockRect.X-lockRect.X)) > 2.0 || math.Abs(float64(unlockRect.Y-lockRect.Y)) > 2.0 {
		t.Fatalf("expected Unlock Screen at same right-center slot as Lock Screen: lock=%+v unlock=%+v", lockRect, unlockRect)
	}

	// Unlock prompt auto-hides after 3s.
	tt.Advance(3100 * time.Millisecond)
	tt.Frame()
	if mw.IsUnlockPromptVisible() {
		t.Fatal("expected Unlock capsule to auto-hide after 3s")
	}

	// While locked: drag, double-tap, and long-press on stage are completely blocked.
	mw.handleStagePointer(ui.PointerEvent{Kind: ui.PointerPress, Button: 0, Window: ui.Point{X: 200, Y: 400}})
	mw.handleStagePointer(ui.PointerEvent{Kind: ui.PointerMove, Button: 0, Window: ui.Point{X: 320, Y: 400}})
	tt.Advance(500 * time.Millisecond)
	if mw.TouchHUD().Active || mw.IsTouchTempSpeed2xActive() {
		t.Fatalf("expected drag and long-press blocked while locked, hud=%+v 2x=%v", mw.TouchHUD(), mw.IsTouchTempSpeed2xActive())
	}
	mw.handleStagePointer(ui.PointerEvent{Kind: ui.PointerRelease, Button: 0, Window: ui.Point{X: 320, Y: 400}})

	// Double-tap left side while locked must NOT seek.
	mw.handleStagePointer(ui.PointerEvent{Kind: ui.PointerPress, Button: 0, Clicks: 2, Window: ui.Point{X: 60, Y: 400}})
	mw.handleStagePointer(ui.PointerEvent{Kind: ui.PointerRelease, Button: 0, Clicks: 2, Window: ui.Point{X: 60, Y: 400}})
	tt.Frame()
	if len(backend.seekCommands()) != 0 {
		t.Fatalf("expected zero seeks while locked, got %v", backend.seekCommands())
	}
	if core.Info.Snapshot().State != model.StatePlaying {
		t.Fatalf("expected playback state unchanged while locked, got %v", core.Info.Snapshot().State)
	}
	// Tapping the locked screen reveals ONLY the Unlock capsule (OSC stays hidden).
	if !mw.IsUnlockPromptVisible() {
		t.Fatal("expected tapping locked stage to reveal Unlock capsule")
	}
	if mw.shouldShowFadeableControls() {
		t.Fatal("expected OSC/titlebar to remain hidden when tapping locked screen")
	}

	// Clicking Unlock Screen cleanly unlocks and restores controls.
	if err := tt.Click("Unlock Screen"); err != nil {
		t.Fatalf("click Unlock Screen: %v", err)
	}
	tt.Frame()
	if mw.IsTouchLocked() {
		t.Fatal("expected Screen Lock disabled after clicking Unlock Screen")
	}
	if !mw.shouldShowFadeableControls() {
		t.Fatal("expected controls revealed after unlocking")
	}

	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("untracked reads: %v", u)
	}
	if ow := tt.OwnedWrites(); len(ow) > 0 {
		t.Errorf("owned writes: %v", ow)
	}
}

func TestTouchGestureSwipeDownDoesNotMinimizeEmbeddedPlayer(t *testing.T) {
	mw, _, _ := newEmbeddedTestPlayer(t)
	minimized := 0
	mw.SetEmbeddedHost(nil, nil, func() { minimized++ })

	tt := ui.NewTester(mw.View, 390, 844)
	defer tt.Close()
	tt.Frame()

	// Downward swipe starting in the top header band must NOT minimize the player
	// (collapse/minimize-to-MiniPlayer is deprecated on mobile).
	mw.handleStagePointer(ui.PointerEvent{Kind: ui.PointerPress, Button: 0, Window: ui.Point{X: 195, Y: 60}})
	mw.handleStagePointer(ui.PointerEvent{Kind: ui.PointerMove, Button: 0, Window: ui.Point{X: 195, Y: 180}})
	mw.handleStagePointer(ui.PointerEvent{Kind: ui.PointerRelease, Button: 0, Window: ui.Point{X: 195, Y: 180}})
	if minimized != 0 {
		t.Fatalf("expected swipe-down not to minimize player, got %d", minimized)
	}

	// Downward swipe starting mid-screen must also not minimize the player.
	mw.handleStagePointer(ui.PointerEvent{Kind: ui.PointerPress, Button: 0, Window: ui.Point{X: 195, Y: 200}})
	mw.handleStagePointer(ui.PointerEvent{Kind: ui.PointerMove, Button: 0, Window: ui.Point{X: 195, Y: 340}})
	mw.handleStagePointer(ui.PointerEvent{Kind: ui.PointerRelease, Button: 0, Window: ui.Point{X: 195, Y: 340}})
	if minimized != 0 {
		t.Fatalf("expected mid-screen swipe down not to minimize player, got %d", minimized)
	}

	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("untracked reads: %v", u)
	}
}

func TestMobilePointerMoveNeverShowsControlsAndTapTogglesCleanly(t *testing.T) {
	mw, _, _ := newEmbeddedTestPlayer(t)
	mw.goos = "ios"
	_ = mw.cfg.Set(config.KeyEnableControlBarAutoHide, true)
	_ = mw.cfg.Set(config.KeyControlBarAutoHideTimeout, 1.5) // short desktop timeout must clamp to >= 4.5s on mobile

	tt := ui.NewTester(mw.EmbeddedView(), 402, 874)
	defer tt.Close()
	tt.Frame()

	// Start with controls hidden.
	mw.FadeOutControls()
	tt.Frame()
	if mw.controlsVisible.Peek() {
		t.Fatal("expected controls hidden after FadeOutControls")
	}

	// 1. Pointer movement / hover on mobile stage MUST NOT call FadeInControls or set cursorMovedOnStage.
	tt.MoveTo(ui.Point{X: 201, Y: 437})
	tt.MoveTo(ui.Point{X: 390, Y: 437})
	tt.Frame()
	if mw.controlsVisible.Peek() {
		t.Fatal("expected mobile stage OnPointerMove NOT to reveal controls")
	}
	if mw.cursorMovedOnStage {
		t.Fatal("expected mobile stage OnPointerMove NOT to set cursorMovedOnStage")
	}

	// 2. Touch drags (horizontal seek, vertical brightness) and long-press 2x MUST NOT pop open controls.
	mw.handleStagePointer(ui.PointerEvent{Kind: ui.PointerPress, Button: 0, Window: ui.Point{X: 160, Y: 400}})
	mw.handleStagePointer(ui.PointerEvent{Kind: ui.PointerMove, Button: 0, Window: ui.Point{X: 260, Y: 400}})
	tt.Frame()
	if !mw.TouchHUD().Active || mw.controlsVisible.Peek() {
		t.Fatalf("expected seek HUD active with controls hidden during drag, hud=%+v vis=%v", mw.TouchHUD(), mw.controlsVisible.Peek())
	}
	mw.handleStagePointer(ui.PointerEvent{Kind: ui.PointerRelease, Button: 0, Window: ui.Point{X: 260, Y: 400}})
	tt.Frame()
	if mw.controlsVisible.Peek() {
		t.Fatal("expected controls to remain hidden after completing seek drag")
	}

	// Long-press 2x speed while controls hidden must show ONLY 2x pill, not OSC.
	mw.handleStagePointer(ui.PointerEvent{Kind: ui.PointerPress, Button: 0, Clicks: 1, Window: ui.Point{X: 201, Y: 400}})
	tt.Advance(450 * time.Millisecond)
	tt.Frame()
	if !mw.IsTouchTempSpeed2xActive() || mw.controlsVisible.Peek() {
		t.Fatalf("expected 2x capsule active with controls hidden, 2x=%v vis=%v", mw.IsTouchTempSpeed2xActive(), mw.controlsVisible.Peek())
	}
	mw.handleStagePointer(ui.PointerEvent{Kind: ui.PointerRelease, Button: 0, Window: ui.Point{X: 201, Y: 400}})
	tt.Frame()
	if mw.controlsVisible.Peek() {
		t.Fatal("expected controls to remain hidden after ending 2x long-press")
	}

	// 3. Single tap cleanly toggles controls ON within snappy 180ms disambiguation window.
	tapStage := func() {
		mw.handleStagePointer(ui.PointerEvent{Kind: ui.PointerPress, Button: 0, Clicks: 1, Window: ui.Point{X: 201, Y: 400}})
		mw.handleStagePointer(ui.PointerEvent{Kind: ui.PointerRelease, Button: 0, Clicks: 1, Window: ui.Point{X: 201, Y: 400}})
	}
	tapStage()
	tt.Advance(200 * time.Millisecond) // < 250ms desktop delay, > 180ms mobile delay
	tt.Frame()
	if !mw.controlsVisible.Peek() {
		t.Fatal("expected mobile single tap to reveal controls within 180ms")
	}

	// 4. Single tap while visible cleanly hides controls, and subsequent pointer move keeps them hidden.
	tapStage()
	tt.Advance(200 * time.Millisecond)
	tt.Frame()
	if mw.controlsVisible.Peek() {
		t.Fatal("expected mobile single tap while visible to hide controls")
	}
	tt.MoveTo(ui.Point{X: 220, Y: 420})
	tt.Frame()
	if mw.controlsVisible.Peek() {
		t.Fatal("expected pointer move after tap-to-hide NOT to re-reveal controls")
	}

	// 5. While playing, controls stay visible past desktop's 1.5s timeout and auto-hide cleanly after 4.5s.
	tapStage()
	tt.Advance(200 * time.Millisecond)
	tt.Frame()
	if !mw.controlsVisible.Peek() {
		t.Fatal("expected controls visible after tap")
	}
	tt.Advance(3500 * time.Millisecond)
	tt.Frame()
	if !mw.controlsVisible.Peek() {
		t.Fatal("expected mobile controls still visible at 3.5s (calm 4.5s timeout)")
	}
	// Tapping a mobile button resets the 4.5s timer while playing.
	if err := tt.Click("Full Screen"); err != nil {
		t.Fatalf("click Full Screen: %v", err)
	}
	tt.Advance(3500 * time.Millisecond)
	tt.Frame()
	if !mw.controlsVisible.Peek() {
		t.Fatal("expected tapping Full Screen to reset 4.5s mobile auto-hide timer")
	}
	tt.Advance(1500 * time.Millisecond)
	tt.Frame()
	if mw.controlsVisible.Peek() {
		t.Fatal("expected mobile controls to auto-hide after 4.5s idle")
	}

	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("untracked reads: %v", u)
	}
	if ow := tt.OwnedWrites(); len(ow) > 0 {
		t.Errorf("owned writes: %v", ow)
	}
}

func TestMobileLandscapeUniformOuterMarginsAndSingleItemChrome(t *testing.T) {
	mw, core, _ := newEmbeddedTestPlayer(t)
	mw.goos = "ios"
	core.Info.Update(func(s *player.Snapshot) {
		s.IsNetworkResource = true
		s.CacheSpeed = 0
		s.Buffering = false
		s.PausedForCache = false
		s.Playlist = []model.PlaylistItem{{Filename: "/solo.mkv", Title: "Solo Video", IsCurrent: true, IsPlaying: true}}
		s.CurrentPlaylistIndex = 0
	})

	tt := ui.NewTester(mw.EmbeddedView(), 951, 669)
	defer tt.Close()
	tt.SetInsets(0, 88, 21, 0)
	tt.SetReserved(ui.Reserved{Occlusions: []ui.Rect{{X: 851, Y: 0, W: 100, H: 669}}})
	tt.Frame()
	tt.Frame()

	backRect, okBack := tt.Find("Back")
	lockRect, okLock := tt.Find("Lock Screen")
	sliderRect, okSlider := tt.Find("Playback Position")
	oscRow, okRow := tt.Find("Bottom Controls Row")
	if !okBack || !okLock || !okSlider || !okRow {
		t.Fatalf("missing player chrome: back=%v lock=%v slider=%v row=%v", okBack, okLock, okSlider, okRow)
	}
	topGap := backRect.Y
	leftGap := backRect.X
	rightGap := 951 - (lockRect.X + lockRect.W)
	bottomGap := 669 - (oscRow.Y + oscRow.H)
	if math.Abs(float64(topGap-20)) > 1 || math.Abs(float64(rightGap-20)) > 1 ||
		math.Abs(float64(bottomGap-20)) > 1 || math.Abs(float64(leftGap-20)) > 1 {
		t.Fatalf("landscape 951x669 outer margins = (T=%.1f R=%.1f B=%.1f L=%.1f), want uniform (20, 20, 20, 20)",
			topGap, rightGap, bottomGap, leftGap)
	}
	if math.Abs(float64(sliderRect.X-20)) > 1 || math.Abs(float64(951-(sliderRect.X+sliderRect.W)-20)) > 1 {
		t.Fatalf("PlaySlider should span both 20 DIP outer margins, got %+v", sliderRect)
	}
	netRect, okNet := tt.Find("Network Info")
	if !okNet {
		t.Fatalf("expected steady Network Info button on active network stream, texts=%v", tt.Texts())
	}
	settingsRect, okSettings := tt.Find("Quick Settings")
	if !okSettings || netRect.X < 951/2 || netRect.X+netRect.W > settingsRect.X || netRect.Y < oscRow.Y || netRect.Y+netRect.H > oscRow.Y+oscRow.H {
		t.Fatalf("network speed should be in the bottom-right controls: net=%+v settings=%+v row=%+v", netRect, settingsRect, oscRow)
	}
	if _, hasPrev := tt.Find("Previous Item"); hasPrev {
		t.Fatal("did not expect Previous Item button for single-item playlist")
	}
	if _, hasNext := tt.Find("Next Item"); hasNext {
		t.Fatal("did not expect Next Item button for single-item playlist")
	}
	if _, hasSidebar := tt.Find("Toggle Sidebar"); hasSidebar {
		t.Fatal("did not expect desktop Toggle Sidebar button on mobile player")
	}
	if !tt.HasText("0 B/s") {
		t.Fatalf("expected steady network speed indicator on active network stream, texts=%v", tt.Texts())
	}

	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("untracked reads: %v", u)
	}
	if ow := tt.OwnedWrites(); len(ow) > 0 {
		t.Errorf("owned writes: %v", ow)
	}
}

func TestTouchLongPressSpeedSyncsWithDesktopConfigAndShowsSingleIndicator(t *testing.T) {
	mw, core, _ := newEmbeddedTestPlayer(t)
	mw.goos = "ios"
	const holdSpeed = 4.25
	_ = mw.cfg.Set(config.KeyEnableOSD, true)
	_ = mw.cfg.Set(config.KeyArrowHoldSpeedEnabled, true)
	_ = mw.cfg.Set(config.KeyArrowHoldSpeedForward, holdSpeed)
	core.Info.Update(func(s *player.Snapshot) { s.Speed = 1.0 })

	tt := ui.NewTester(mw.EmbeddedView(), 402, 874)
	defer tt.Close()
	tt.Frame()

	// 1. Long-press uses desktop's configured KeyArrowHoldSpeedForward
	//    and shows ONLY ONE top-center speed indicator (no duplicate OSD Toast).
	mw.handleStagePointer(ui.PointerEvent{Kind: ui.PointerPress, Button: 0, Clicks: 1, Window: ui.Point{X: 201, Y: 420}})
	tt.Advance(450 * time.Millisecond)
	tt.Frame()

	if !mw.IsTouchTempSpeed2xActive() {
		t.Fatal("expected mobile long-press temporary speed active")
	}
	if got := core.Info.Snapshot().Speed; math.Abs(got-holdSpeed) > 0.01 {
		t.Fatalf("playback speed during long-press = %.2f, want synced desktop config %.2f", got, holdSpeed)
	}
	if !tt.HasText("4.25x >>") {
		t.Fatalf("expected synced '4.25x >>' capsule rendered, texts=%v", tt.Texts())
	}
	if _, hasDupOSD := tt.Find("OSD Toast"); hasDupOSD {
		t.Fatalf("expected NO duplicate OSD Toast alongside mobile temporary speed capsule, texts=%v", tt.Texts())
	}
	capsuleRect, okCap := tt.Find("Touch Temporary 2x Speed Capsule")
	if !okCap {
		t.Fatal("expected Touch Temporary 2x Speed Capsule visible")
	}
	if math.Abs(float64((capsuleRect.X+capsuleRect.W/2)-201)) > 2.0 {
		t.Fatalf("expected speed capsule horizontally centered at 201, got rect=%+v", capsuleRect)
	}

	// 2. Releasing restores 1.0x and suppresses the redundant restore-speed OSD toast.
	mw.handleStagePointer(ui.PointerEvent{Kind: ui.PointerRelease, Button: 0, Window: ui.Point{X: 201, Y: 420}})
	tt.Frame()
	if mw.IsTouchTempSpeed2xActive() {
		t.Fatal("expected temporary speed ended on release")
	}
	if got := core.Info.Snapshot().Speed; math.Abs(got-1.0) > 0.01 {
		t.Fatalf("restored speed = %.2f, want 1.0", got)
	}
	if _, hasRestoreOSD := tt.Find("OSD Toast"); hasRestoreOSD {
		t.Fatalf("expected no duplicate speed restore OSD toast after releasing mobile long-press, texts=%v", tt.Texts())
	}

	// 3. Disabling desktop's KeyArrowHoldSpeedEnabled disables mobile long-press speed too.
	_ = mw.cfg.Set(config.KeyArrowHoldSpeedEnabled, false)
	mw.handleStagePointer(ui.PointerEvent{Kind: ui.PointerPress, Button: 0, Clicks: 1, Window: ui.Point{X: 201, Y: 420}})
	tt.Advance(500 * time.Millisecond)
	tt.Frame()
	if mw.IsTouchTempSpeed2xActive() {
		t.Fatal("expected mobile long-press speed disabled when KeyArrowHoldSpeedEnabled is false")
	}
	if got := core.Info.Snapshot().Speed; math.Abs(got-1.0) > 0.01 {
		t.Fatalf("speed should remain 1.0 when disabled, got %.2f", got)
	}
	mw.handleStagePointer(ui.PointerEvent{Kind: ui.PointerRelease, Button: 0, Window: ui.Point{X: 201, Y: 420}})

	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("untracked reads: %v", u)
	}
	if ow := tt.OwnedWrites(); len(ow) > 0 {
		t.Errorf("owned writes: %v", ow)
	}
}
