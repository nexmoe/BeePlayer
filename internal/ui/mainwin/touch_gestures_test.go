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

	// 2. Dragging +96 DIP horizontally -> +24s preview (+0:24 / 00:14:32) and axis locked even with later vertical drift.
	mw.handleStagePointer(ui.PointerEvent{Kind: ui.PointerMove, Button: 0, Window: ui.Point{X: 296, Y: 302}})
	hud := mw.TouchHUD()
	if !hud.Active || hud.Kind != touchGestureSeek {
		t.Fatalf("expected active seek HUD, got %+v", hud)
	}
	if got := FormatTouchSeekOffset(hud.DeltaSec); got != "+0:24" {
		t.Fatalf("seek offset = %q, want +0:24", got)
	}
	if got := FormatTouchSeekTarget(hud.TargetSec); got != "00:14:32" {
		t.Fatalf("seek target = %q, want 00:14:32", got)
	}
	tt.Frame()
	if !tt.HasText("+0:24") || !tt.HasText("00:14:32") {
		t.Fatalf("expected seek preview HUD text +0:24 and 00:14:32, texts=%v", tt.Texts())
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
	if !strings.HasPrefix(seeks[0][1], "24") {
		t.Fatalf("expected +24s seek command, got %v", seeks[0])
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
	if !tt.HasText("Brightness") {
		t.Fatalf("expected Brightness HUD pill rendered, texts=%v", tt.Texts())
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
	if !tt.HasText("Volume") {
		t.Fatalf("expected Volume HUD pill rendered, texts=%v", tt.Texts())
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
