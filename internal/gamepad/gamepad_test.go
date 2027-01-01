package gamepad

import (
	"context"
	"runtime"
	"slices"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

var testStart = time.Unix(100, 0)

func TestStickDeadzoneAndDPad(t *testing.T) {
	for _, test := range []struct {
		name  string
		state controls
		want  actionSet
	}{
		{"neutral drift", controls{x: .12, y: .15}, 0},
		{"boundary", controls{x: .25}, 0},
		{"radial diagonal", controls{x: .18, y: -.19}, actionBit(ActionUp)},
		{"right", controls{x: .26}, actionBit(ActionRight)},
		{"left", controls{x: -.4, y: .33}, actionBit(ActionLeft)},
		{"down", controls{y: .7}, actionBit(ActionDown)},
		{"dpad in deadzone", controls{buttons: actionBit(ActionUp), y: -.05}, actionBit(ActionUp)},
		{"dpad and stick agree", controls{buttons: actionBit(ActionUp), y: -.7}, actionBit(ActionUp)},
	} {
		t.Run(test.name, func(t *testing.T) {
			if got := test.state.actions(); got != test.want {
				t.Fatalf("actions = %016b, want %016b", got, test.want)
			}
		})
	}
	if normalizeAxis(-32768) != -1 || normalizeAxis(0) != 0 || normalizeAxis(32767) != 1 {
		t.Fatal("stick endpoints must map to [-1, 1]")
	}
}

func TestDirectionalRepeat(t *testing.T) {
	manager := NewManager()
	events := recordEvents(t, manager)
	manager.InjectEvent(Event{Action: ActionLeft, Pressed: true, Device: DeviceRemote, Timestamp: testStart})
	manager.InjectEvent(Event{Action: ActionLeft, Pressed: true, Repeat: true, Device: DeviceRemote, Timestamp: testStart.Add(time.Millisecond)})
	if next := advanceManager(manager, testStart.Add(firstRepeatDelay-time.Nanosecond)); next != testStart.Add(firstRepeatDelay) {
		t.Fatalf("first repeat scheduled at %v", next)
	}
	if len(*events) != 1 {
		t.Fatalf("early repeat: %+v", *events)
	}
	advanceManager(manager, testStart.Add(firstRepeatDelay))
	advanceManager(manager, testStart.Add(firstRepeatDelay+repeatInterval-time.Nanosecond))
	advanceManager(manager, testStart.Add(firstRepeatDelay+repeatInterval))
	// A suspended poll loop emits just one repeat on resuming.
	advanceManager(manager, testStart.Add(10*time.Second))
	manager.InjectEvent(Event{Action: ActionLeft, Device: DeviceRemote, Timestamp: testStart.Add(10*time.Second + time.Millisecond)})
	if next := advanceManager(manager, testStart.Add(20*time.Second)); !next.IsZero() {
		t.Fatalf("repeat after release at %v", next)
	}
	got := *events
	if len(got) != 5 || got[0].Repeat || got[4].Pressed {
		t.Fatalf("repeat sequence: %+v", got)
	}
	for _, event := range got[1:4] {
		if !event.Pressed || !event.Repeat || event.Action != ActionLeft || event.Device != DeviceRemote {
			t.Fatalf("invalid repeat: %+v", event)
		}
	}
}

func TestConfirmShortAndLong(t *testing.T) {
	for _, test := range []struct {
		name    string
		release time.Duration
		tick    bool
		long    bool
	}{
		{"short click", confirmHold - time.Nanosecond, false, false},
		{"long hold", confirmHold + time.Second, true, true},
		{"threshold reached between polls", confirmHold, false, true},
	} {
		t.Run(test.name, func(t *testing.T) {
			manager := NewManager()
			events := recordEvents(t, manager)
			press := Event{Action: ActionConfirm, Pressed: true, Device: DevicePlayStation, ControllerName: "DualSense", Timestamp: testStart}
			manager.InjectEvent(press)
			advanceManager(manager, testStart.Add(confirmHold-time.Nanosecond))
			if len(*events) != 0 || manager.ActiveDevice() != DevicePlayStation {
				t.Fatalf("pending confirm: %+v, active device %v", *events, manager.ActiveDevice())
			}
			wantPressTime := testStart.Add(test.release)
			if test.tick {
				wantPressTime = testStart.Add(confirmHold)
				advanceManager(manager, wantPressTime)
				advanceManager(manager, wantPressTime.Add(time.Millisecond))
				if len(*events) != 1 {
					t.Fatalf("long hold events: %+v", *events)
				}
			}
			release := press
			release.Pressed, release.Timestamp = false, testStart.Add(test.release)
			manager.InjectEvent(release)
			got := *events
			if len(got) != 2 || !got[0].Pressed || got[1].Pressed || got[0].Timestamp != wantPressTime {
				t.Fatalf("confirm events: %+v", got)
			}
			for _, event := range got {
				if event.LongPress != test.long || event.Repeat || event.ControllerName != press.ControllerName || event.Action != ActionConfirm {
					t.Fatalf("invalid confirm event: %+v", event)
				}
			}
		})
	}
}

func TestBridgeLongPressAndActiveDevice(t *testing.T) {
	var manager Manager
	events := recordEvents(t, &manager)
	manager.SetActiveDevice(DeviceRemote)
	if manager.ActiveDevice() != DeviceRemote {
		t.Fatal("explicit device selection was ignored")
	}
	manager.InjectEvent(Event{Action: ActionConfirm, Pressed: true, Device: DeviceXbox, Timestamp: testStart})
	manager.InjectEvent(Event{
		Action: ActionConfirm, Pressed: true, LongPress: true, Device: DeviceXbox, Timestamp: testStart.Add(confirmHold),
	})
	manager.InjectEvent(Event{Action: ActionConfirm, Device: DeviceXbox, Timestamp: testStart.Add(time.Second)})
	if got := *events; len(got) != 2 || !got[0].LongPress || !got[1].LongPress || got[1].Pressed {
		t.Fatalf("bridge long press: %+v", got)
	}
	manager.InjectEvent(Event{Action: ActionPlayPause, Pressed: true, Device: DeviceKeyboard})
	if manager.ActiveDevice() != DeviceKeyboard || (*events)[2].Timestamp.IsZero() {
		t.Fatalf("keyboard event: %+v, active device %v", (*events)[2], manager.ActiveDevice())
	}
}

func TestGlyphHintsAndClassification(t *testing.T) {
	for _, test := range []struct {
		name string
		kind InputDeviceKind
		want []string
	}{
		{"Xbox Wireless Controller", DeviceXbox, []string{"A", "B", "LB", "RB", "LT", "RT", "X", "Y", "Menu"}},
		{"DualSense Wireless Controller", DevicePlayStation, []string{"×", "○", "L1", "R1", "L2", "R2", "□", "△", "Options"}},
		{"DualShock 4", DevicePlayStation, []string{"×", "○", "L1", "R1", "L2", "R2", "□", "△", "Options"}},
		{"Nintendo Switch Pro", DeviceSwitch, []string{"A", "B", "L", "R", "ZL", "ZR", "X", "Y", "+"}},
		{"Siri Remote", DeviceRemote, []string{"OK", "BACK", "CH−", "CH+", "◀", "▶", "CC", "AUDIO", "MENU"}},
		{"USB Gamepad", DeviceGeneric, []string{"A", "B", "L", "R", "L2", "R2", "X", "Y", "Start"}},
		{"", DeviceKeyboard, []string{"Enter", "Esc", "PgUp", "PgDn", "←", "→", "S", "A", "Menu"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			if test.name != "" && classifyController(test.name) != test.kind {
				t.Fatalf("classification for %q = %v", test.name, classifyController(test.name))
			}
			hints := GlyphHints(test.kind)
			wantActions := []Action{ActionConfirm, ActionBack, ActionPrevTab, ActionNextTab, ActionSeekBack, ActionSeekForward, ActionSubtitle, ActionAudio, ActionMenu}
			for i, want := range test.want {
				if len(hints) != len(test.want) || hints[i] != (GlyphHint{Action: wantActions[i], Button: want}) {
					t.Fatalf("glyph hints = %+v", hints)
				}
			}
		})
	}
}

func TestHotplugNotificationsAndRelease(t *testing.T) {
	manager := NewManager()
	events := recordEvents(t, manager)
	var snapshots [][]ControllerInfo
	manager.SubscribeControllers(func(snapshot []ControllerInfo) {
		snapshots = append(snapshots, slices.Clone(snapshot))
		if len(snapshot) > 0 {
			snapshot[0].Name = "mutated"
		}
	})
	second := ControllerInfo{ID: "2", Name: "Xbox", Kind: DeviceXbox}
	first := ControllerInfo{ID: "1", Name: "DualSense", Kind: DevicePlayStation}
	drive := func(now time.Time, samples ...controllerSample) {
		manager.mu.Lock()
		manager.pollControllers(samples, now)
		manager.unlockAndDispatch()
	}
	drive(testStart, controllerSample{info: second}, controllerSample{info: first})
	if got := manager.ConnectedControllers(); !slices.Equal(got, []ControllerInfo{first, second}) {
		t.Fatalf("controllers = %+v", got)
	}
	manager.ConnectedControllers()[0].Name = "mutated again"
	drive(testStart, controllerSample{info: first, state: controls{buttons: actionBit(ActionConfirm) | actionBit(ActionRight)}}, controllerSample{info: second})
	// Unplug before confirming. The right direction receives a release.
	drive(testStart.Add(time.Millisecond), controllerSample{info: second})
	drive(testStart.Add(2 * time.Millisecond))
	if len(snapshots) != 3 || !slices.Equal(snapshots[0], []ControllerInfo{first, second}) ||
		!slices.Equal(snapshots[1], []ControllerInfo{second}) || len(snapshots[2]) != 0 {
		t.Fatalf("hotplug notifications: %+v", snapshots)
	}
	if got := *events; len(got) != 2 || got[0].Action != ActionRight || !got[0].Pressed || got[1].Pressed || got[1].Action != ActionRight {
		t.Fatalf("disconnect events: %+v", got)
	}
}

func TestBufferedNativeTransitions(t *testing.T) {
	manager := NewManager()
	events := recordEvents(t, manager)
	info := ControllerInfo{ID: "0", Name: "Controller", Kind: DeviceGeneric}
	manager.mu.Lock()
	manager.pollControllers([]controllerSample{{
		info: info, history: []controls{{buttons: actionBit(ActionBack)}, {}},
	}}, testStart)
	manager.unlockAndDispatch()
	if got := *events; len(got) != 2 || !got[0].Pressed || got[1].Pressed || got[0].Action != ActionBack || got[1].Action != ActionBack {
		t.Fatalf("buffered tap: %+v", got)
	}
}

func TestConcurrentSubscribeAndInject(t *testing.T) {
	manager := NewManager()
	var delivered atomic.Int64
	stop := manager.Subscribe(func(Event) {
		_ = manager.ActiveDevice()
		delivered.Add(1)
	})
	defer stop()

	const workers, rounds = 12, 100
	var work sync.WaitGroup
	for worker := range workers {
		work.Go(func() {
			name := strconv.Itoa(worker)
			for range rounds {
				unsubscribe := manager.Subscribe(func(Event) {})
				manager.InjectEvent(Event{Action: ActionBack, Pressed: true, ControllerName: name})
				unsubscribe()
				unsubscribe()
				manager.InjectEvent(Event{Action: ActionBack, ControllerName: name})
			}
		})
	}
	work.Wait()
	if got, want := delivered.Load(), int64(workers*rounds*2); got != want {
		t.Fatalf("delivered %d events, want %d", got, want)
	}
}

func TestManagerLifecycleAndReentrantStop(t *testing.T) {
	manager := NewManager()
	events := recordEvents(t, manager)
	unsubscribe := manager.Subscribe(func(event Event) {
		if event.Action == ActionBack && event.Pressed {
			manager.Stop()
		}
	})
	t.Cleanup(unsubscribe)

	for range 2 {
		ctx, cancel := context.WithCancel(t.Context())
		manager.start(ctx, func() poller { return inactivePoller{} })
		manager.start(ctx, func() poller {
			t.Fatal("running manager reopened its native backend")
			return nil
		})
		manager.InjectEvent(Event{Action: ActionBack, Pressed: true, Device: DeviceRemote})
		manager.Stop()
		cancel()
	}
	got := *events
	if len(got) != 4 {
		t.Fatalf("wanted one release per stop: %+v", got)
	}
	for _, event := range got {
		if event.Action != ActionBack || event.Device != DeviceRemote {
			t.Fatalf("unexpected lifecycle event: %+v", event)
		}
	}
}

func TestDarwinFrameworkProbeSafety(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("GameController framework is macOS-only")
	}
	for range 2 {
		poller := newPoller()
		for _, sample := range poller.poll() {
			if sample.info.ID == "" || sample.info.Name == "" {
				t.Fatalf("incomplete controller info: %+v", sample.info)
			}
		}
		poller.close()
	}
}

func recordEvents(t *testing.T, manager *Manager) *[]Event {
	t.Helper()
	var events []Event
	t.Cleanup(manager.Subscribe(func(event Event) { events = append(events, event) }))
	return &events
}

func advanceManager(manager *Manager, now time.Time) time.Time {
	manager.mu.Lock()
	next := manager.advance(now)
	manager.unlockAndDispatch()
	return next
}
