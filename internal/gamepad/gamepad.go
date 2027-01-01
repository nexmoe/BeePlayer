// Package gamepad turns desktop controller input and bridge input into TV actions.
package gamepad

import (
	"context"
	"math"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"
)

type InputDeviceKind uint8

const (
	DeviceKeyboard InputDeviceKind = iota
	DeviceRemote
	DeviceXbox
	DevicePlayStation
	DeviceSwitch
	DeviceGeneric
)

type Action uint8

const (
	ActionUp Action = iota + 1
	ActionDown
	ActionLeft
	ActionRight
	ActionConfirm
	ActionBack
	ActionPrevTab
	ActionNextTab
	ActionSeekBack
	ActionSeekForward
	ActionSubtitle
	ActionAudio
	ActionMenu
	ActionPlayPause
	ActionScroll
)

const (
	stickDeadzone         = 0.20
	rightStickScrollSpeed = 1100.0 // DIPs/sec at full right-stick deflection.
	maxScrollStep         = 50 * time.Millisecond
	firstRepeatDelay      = 350 * time.Millisecond
	repeatInterval        = 100 * time.Millisecond
	fastRepeatInterval    = 60 * time.Millisecond
	accelerateAfter       = 1200 * time.Millisecond
	confirmHold           = 500 * time.Millisecond
	connectedPoll         = time.Second / 60
	idlePoll              = time.Second
)

type Event struct {
	Action         Action
	Pressed        bool
	Repeat         bool
	LongPress      bool
	ScrollX        float64
	ScrollY        float64
	Device         InputDeviceKind
	ControllerName string
	Timestamp      time.Time
}

type ControllerInfo struct {
	ID   string
	Name string
	Kind InputDeviceKind
}

type actionSet uint32

func actionBit(action Action) actionSet { return 1 << action }

type controls struct {
	buttons actionSet
	x, y    float64 // Left stick: positive right and down.
	rx, ry  float64 // Right stick: positive right and down.
}

func normalizeAxis(value int16) float64 {
	if value < 0 {
		return float64(value) / 32768
	}
	return float64(value) / 32767
}

func (c controls) actions() actionSet {
	buttons := c.buttons
	if math.Hypot(c.x, c.y) <= stickDeadzone {
		return buttons
	}
	switch {
	case math.Abs(c.x) >= math.Abs(c.y) && c.x > 0:
		return buttons | actionBit(ActionRight)
	case math.Abs(c.x) >= math.Abs(c.y) && c.x < 0:
		return buttons | actionBit(ActionLeft)
	case c.y > 0:
		return buttons | actionBit(ActionDown)
	default:
		return buttons | actionBit(ActionUp)
	}
}

type controllerSample struct {
	info    ControllerInfo
	state   controls
	history []controls // Earlier transitions buffered by an event-based driver.
}

type poller interface {
	poll() []controllerSample
	close()
}

type inactivePoller struct{}

func (inactivePoller) poll() []controllerSample { return nil }
func (inactivePoller) close()                   {}

type heldAction struct {
	accelerate time.Time
	next       time.Time
	long       bool
}

type inputState struct {
	swap    bool
	buttons actionSet
	held    [ActionPlayPause + 1]heldAction
}

func (s *inputState) edge(event Event, events []Event) []Event {
	bit := actionBit(event.Action)
	if event.Pressed == (s.buttons&bit != 0) {
		return events
	}
	held := &s.held[event.Action]
	if event.Pressed {
		s.buttons |= bit
		switch {
		case event.Action == ActionConfirm:
			held.next = event.Timestamp.Add(confirmHold)
			return events
		case event.Action <= ActionRight:
			held.next = event.Timestamp.Add(firstRepeatDelay)
			held.accelerate = event.Timestamp.Add(accelerateAfter)
		}
		return append(events, event)
	}

	s.buttons &^= bit
	if event.Action == ActionConfirm {
		if !held.long {
			press := event
			press.Pressed = true
			press.LongPress = !event.Timestamp.Before(held.next)
			held.long = press.LongPress
			events = append(events, press)
		}
		event.LongPress = held.long
	}
	*held = heldAction{}
	return append(events, event)
}

func (s *inputState) advance(event Event, events []Event) ([]Event, time.Time) {
	var next time.Time
	for action := ActionUp; action <= ActionConfirm; action++ {
		held := &s.held[action]
		if held.next.IsZero() {
			continue
		}
		if !event.Timestamp.Before(held.next) {
			event.Action, event.Pressed = action, true
			event.Repeat, event.LongPress = action != ActionConfirm, action == ActionConfirm
			events = append(events, event)
			if action == ActionConfirm {
				*held = heldAction{long: true}
			} else {
				interval := repeatInterval
				if !event.Timestamp.Before(held.accelerate) {
					interval = fastRepeatInterval
				}
				held.next = event.Timestamp.Add(interval)
			}
		}
		next = earlier(next, held.next)
	}
	return events, next
}

func (s *inputState) release(event Event, events []Event) []Event {
	for action := ActionUp; action <= ActionPlayPause; action++ {
		if s.buttons&actionBit(action) == 0 {
			continue
		}
		// A pending confirm is abandoned when its device disappears.
		if action != ActionConfirm || s.held[action].long {
			event.Action, event.Pressed = action, false
			event.LongPress = action == ActionConfirm
			events = append(events, event)
		}
	}
	return events
}

func earlier(a, b time.Time) time.Time {
	if a.IsZero() || (!b.IsZero() && b.Before(a)) {
		return b
	}
	return a
}

type inputSource struct {
	nativeID string
	device   InputDeviceKind
	name     string
}

func (s inputSource) event(now time.Time) Event {
	return Event{Device: s.device, ControllerName: s.name, Timestamp: now}
}

func controllerSource(info ControllerInfo) inputSource {
	return inputSource{nativeID: info.ID, device: info.Kind, name: info.Name}
}

type pollSession struct {
	ctx     context.Context
	cancel  context.CancelFunc
	wake    chan struct{}
	backend poller
}

// Manager polls native controllers and delivers semantic events. Its zero value is ready to use.
// A Manager must not be copied after first use.
type Manager struct {
	mu          sync.Mutex
	session     *pollSession
	active      InputDeviceKind
	swap        bool
	controllers []ControllerInfo
	inputs      map[inputSource]*inputState
	scrollTime  map[inputSource]time.Time

	nextSubscriber      uint64
	eventListeners      map[uint64]func(Event)
	controllerListeners map[uint64]func([]ControllerInfo)
	deliveries          []func()
	dispatching         bool
}

func NewManager() *Manager { return &Manager{} }

// Start starts native polling and the timing loop for injected edges.
// Repeated calls while running are harmless. Cancelling ctx has the same effect as Stop.
func (m *Manager) Start(ctx context.Context) {
	m.start(ctx, newPoller)
}

func (m *Manager) start(ctx context.Context, open func() poller) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.session != nil || ctx.Err() != nil {
		return
	}
	ctx, cancel := context.WithCancel(ctx)
	session := &pollSession{ctx: ctx, cancel: cancel, wake: make(chan struct{}, 1), backend: open()}
	m.session = session
	go m.run(session)
}

// Stop closes native devices, clears held actions, and allows a subsequent Start.
func (m *Manager) Stop() {
	m.mu.Lock()
	if m.session != nil {
		m.stopSession(m.session)
	} else {
		m.clearInput(time.Now())
	}
	m.unlockAndDispatch()
}

func (m *Manager) stopSession(session *pollSession) {
	session.cancel()
	session.backend.close()
	m.session = nil
	m.clearInput(time.Now())
}

func (m *Manager) clearInput(now time.Time) {
	var events []Event
	for source, state := range m.inputs {
		events = state.release(source.event(now), events)
	}
	m.inputs = nil
	m.scrollTime = nil
	m.queueEvents(events)
	m.setControllers(nil)
}

func (m *Manager) run(session *pollSession) {
	timer := time.NewTimer(0)
	defer timer.Stop()
	var nextPoll time.Time
	for {
		select {
		case <-session.ctx.Done():
		case <-timer.C:
		case <-session.wake:
		}

		m.mu.Lock()
		if m.session != session {
			m.mu.Unlock()
			return
		}
		if session.ctx.Err() != nil {
			m.stopSession(session)
			m.unlockAndDispatch()
			return
		}
		now := time.Now()
		if !now.Before(nextPoll) {
			samples := session.backend.poll()
			now = time.Now()
			m.pollControllers(samples, now)
			nextPoll = now.Add(idlePoll)
			if len(m.controllers) > 0 {
				nextPoll = now.Add(connectedPoll)
			}
		}
		next := earlier(nextPoll, m.advance(now))
		m.unlockAndDispatch()
		timer.Reset(time.Until(next))
	}
}

func (m *Manager) pollControllers(samples []controllerSample, now time.Time) {
	controllers := make([]ControllerInfo, 0, len(samples))
	for _, sample := range samples {
		controllers = append(controllers, sample.info)
	}
	var events []Event
	for _, previous := range m.controllers {
		if !slices.Contains(controllers, previous) {
			source := controllerSource(previous)
			if state := m.inputs[source]; state != nil {
				events = state.release(source.event(now), events)
				delete(m.inputs, source)
			}
			delete(m.scrollTime, source)
		}
	}
	m.setControllers(controllers)
	for _, sample := range samples {
		source := controllerSource(sample.info)
		for _, state := range sample.history {
			events = m.applyActions(source, state.actions(), now, events)
		}
		events = m.applyActions(source, sample.state.actions(), now, events)
		events = m.applyRightStick(source, sample.state.rx, sample.state.ry, now, events)
	}
	m.queueEvents(events)
}

func (m *Manager) applyRightStick(source inputSource, rx, ry float64, now time.Time, events []Event) []Event {
	mag := math.Hypot(rx, ry)
	if mag <= stickDeadzone {
		delete(m.scrollTime, source)
		return events
	}
	dt := connectedPoll
	if prev, ok := m.scrollTime[source]; ok {
		dt = now.Sub(prev)
		if dt <= 0 {
			dt = time.Millisecond
		} else if dt > maxScrollStep {
			dt = maxScrollStep
		}
	}
	if m.scrollTime == nil {
		m.scrollTime = make(map[inputSource]time.Time)
	}
	m.scrollTime[source] = now

	norm := min(1.0, (mag-stickDeadzone)/(1.0-stickDeadzone))
	speed := math.Pow(norm, 1.5) * rightStickScrollSpeed * dt.Seconds()
	ux, uy := rx/mag, ry/mag
	// Lock clearly vertical or horizontal tilts to one axis to avoid drift wobble.
	switch {
	case math.Abs(ry) >= math.Abs(rx)*1.5:
		ux = 0
		if ry > 0 {
			uy = 1
		} else {
			uy = -1
		}
	case math.Abs(rx) >= math.Abs(ry)*1.5:
		uy = 0
		if rx > 0 {
			ux = 1
		} else {
			ux = -1
		}
	}
	m.active = source.device
	ev := source.event(now)
	ev.Action = ActionScroll
	ev.Pressed = true
	ev.ScrollX = ux * speed
	ev.ScrollY = uy * speed
	return append(events, ev)
}

func (m *Manager) applyActions(source inputSource, buttons actionSet, now time.Time, events []Event) []Event {
	var previous actionSet
	if state := m.inputs[source]; state != nil {
		previous = state.buttons
		if state.swap {
			previous = swapButtons(previous)
		}
	}
	changed := previous ^ buttons
	if changed == 0 {
		return events
	}
	// Release the previous direction before pressing a new one.
	for _, pressed := range [...]bool{false, true} {
		for action := ActionUp; action <= ActionPlayPause; action++ {
			bit := actionBit(action)
			if changed&bit != 0 && (buttons&bit != 0) == pressed {
				event := source.event(now)
				event.Action, event.Pressed = action, pressed
				events = m.applyEdge(source, event, events)
			}
		}
	}
	return events
}

func (m *Manager) applyEdge(source inputSource, event Event, events []Event) []Event {
	state := m.inputs[source]
	if state == nil {
		if !event.Pressed {
			return events
		}
		state = &inputState{swap: m.swap && source.device.IsController()}
		if m.inputs == nil {
			m.inputs = make(map[inputSource]*inputState)
		}
		m.inputs[source] = state
	}
	if state.swap {
		event.Action = swapFace(event.Action)
	}
	if event.Pressed && state.buttons&actionBit(event.Action) == 0 {
		m.active = event.Device
	}
	events = state.edge(event, events)
	if state.buttons == 0 {
		delete(m.inputs, source)
	}
	return events
}

func (m *Manager) advance(now time.Time) time.Time {
	var next time.Time
	var events []Event
	for source, state := range m.inputs {
		var deadline time.Time
		events, deadline = state.advance(source.event(now), events)
		next = earlier(next, deadline)
	}
	m.queueEvents(events)
	return next
}

// InjectEvent accepts raw action edges from keyboard and remote bridges. If the
// bridge already handles timing, events marked Repeat or LongPress can also be
// forwarded. Start enables timed repeats and long-press notifications while held.
func (m *Manager) InjectEvent(event Event) {
	if event.Action < ActionUp || event.Action > ActionScroll {
		return
	}
	if event.Timestamp.IsZero() {
		event.Timestamp = time.Now()
	}
	m.mu.Lock()
	if event.Action == ActionScroll {
		if event.ScrollX != 0 || event.ScrollY != 0 {
			if event.Pressed {
				m.active = event.Device
			}
			m.queueEvents([]Event{event})
		}
		m.unlockAndDispatch()
		return
	}
	source := inputSource{device: event.Device, name: event.ControllerName}
	state := m.inputs[source]
	switch {
	case event.LongPress:
		// Pre-classified events are semantic, including their release.
		if event.Pressed {
			m.active = event.Device
		}
		if event.Action != ActionConfirm || state == nil || state.buttons&actionBit(ActionConfirm) == 0 {
			m.queueEvents([]Event{event})
		} else if !event.Pressed {
			// A classified release also clears any unclassified press.
			state.held[ActionConfirm] = heldAction{long: true}
			if state.swap {
				event.Action = swapFace(event.Action)
			}
			m.queueEvents(m.applyEdge(source, event, nil))
		} else if !state.held[ActionConfirm].long {
			state.held[ActionConfirm] = heldAction{long: true}
			m.queueEvents([]Event{event})
		}
	case event.Repeat:
		if event.Action > ActionRight || state == nil || state.buttons&actionBit(event.Action) == 0 {
			m.queueEvents([]Event{event})
		}
	default:
		m.queueEvents(m.applyEdge(source, event, nil))
	}
	if m.session != nil {
		select {
		case m.session.wake <- struct{}{}:
		default:
		}
	}
	m.unlockAndDispatch()
}

// The preference applies to controller button edges before hold classification.
// Keep a held input on its original mapping until it has been released.
func (m *Manager) SetSwapConfirmBack(swap bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.swap = swap
}

func (d InputDeviceKind) IsController() bool {
	return d >= DeviceXbox && d <= DeviceGeneric
}

func swapFace(a Action) Action {
	switch a {
	case ActionBack:
		return ActionConfirm
	case ActionConfirm:
		return ActionBack
	}
	return a
}

func swapButtons(buttons actionSet) actionSet {
	pair := actionBit(ActionConfirm) | actionBit(ActionBack)
	if b := buttons & pair; b != 0 && b != pair {
		return buttons ^ pair
	}
	return buttons
}

func (m *Manager) ActiveDevice() InputDeviceKind {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.active
}

// SetActiveDevice selects the glyph set, for example after a keyboard or remote action.
func (m *Manager) SetActiveDevice(device InputDeviceKind) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.active = device
}

func (m *Manager) ConnectedControllers() []ControllerInfo {
	m.mu.Lock()
	defer m.mu.Unlock()
	return slices.Clone(m.controllers)
}

// Subscribe registers an input callback and returns an idempotent unsubscribe.
// Callbacks run serially, outside the manager lock. An already queued callback may still run.
func (m *Manager) Subscribe(callback func(Event)) func() {
	return subscribe(m, &m.eventListeners, callback)
}

// SubscribeControllers reports changes to the native controller list, including
// disconnects. Each callback receives its own snapshot.
func (m *Manager) SubscribeControllers(callback func([]ControllerInfo)) func() {
	return subscribe(m, &m.controllerListeners, callback)
}

func subscribe[T any](m *Manager, listeners *map[uint64]func(T), callback func(T)) func() {
	if callback == nil {
		return func() {}
	}
	m.mu.Lock()
	m.nextSubscriber++
	id := m.nextSubscriber
	if *listeners == nil {
		*listeners = make(map[uint64]func(T))
	}
	(*listeners)[id] = callback
	m.mu.Unlock()
	return func() {
		m.mu.Lock()
		defer m.mu.Unlock()
		delete(*listeners, id)
	}
}

func (m *Manager) setControllers(controllers []ControllerInfo) {
	slices.SortFunc(controllers, func(a, b ControllerInfo) int { return strings.Compare(a.ID, b.ID) })
	if slices.Equal(m.controllers, controllers) {
		return
	}
	m.controllers = controllers
	for _, callback := range m.controllerListeners {
		m.deliveries = append(m.deliveries, func() { callback(slices.Clone(controllers)) })
	}
}

func (m *Manager) queueEvents(events []Event) {
	for _, event := range events {
		for _, callback := range m.eventListeners {
			m.deliveries = append(m.deliveries, func() { callback(event) })
		}
	}
}

func (m *Manager) unlockAndDispatch() {
	if m.dispatching {
		m.mu.Unlock()
		return
	}
	m.dispatching = true
	for len(m.deliveries) > 0 {
		deliveries := m.deliveries
		m.deliveries = nil
		m.mu.Unlock()
		for _, deliver := range deliveries {
			deliver()
		}
		m.mu.Lock()
	}
	m.dispatching = false
	m.mu.Unlock()
}

// ControllerKind resolves an Android gamepad or remote without storing its name.
func ControllerKind(vendorID int, name string) InputDeviceKind {
	switch vendorID {
	case 0x054c:
		return DevicePlayStation
	case 0x057e:
		return DeviceSwitch
	case 0x045e:
		return DeviceXbox
	}
	return classifyController(name)
}

func classifyController(name string) InputDeviceKind {
	name = strings.ToLower(name)
	switch {
	case strings.Contains(name, "xbox"), strings.Contains(name, "x-box"), strings.Contains(name, "xinput"):
		return DeviceXbox
	case strings.Contains(name, "playstation"), strings.Contains(name, "dualshock"),
		strings.Contains(name, "dualsense"), strings.Contains(name, "ps3 controller"),
		strings.Contains(name, "ps4 controller"), strings.Contains(name, "ps5 controller"),
		strings.Contains(name, "sony interactive"), strings.Contains(name, "sony computer"):
		return DevicePlayStation
	case name == "pro controller", strings.Contains(name, "nintendo"), strings.Contains(name, "switch"), strings.Contains(name, "joy-con"):
		return DeviceSwitch
	case strings.Contains(name, "remote"):
		return DeviceRemote
	default:
		return DeviceGeneric
	}
}

// GlyphHint identifies the action to localize and the physical button label to display.
type GlyphHint struct {
	Action Action
	Button string
}

// GlyphHints returns legends in confirm, back, tabs, seek, subtitle, audio, menu order
// adapted to the current operating system when device is DeviceKeyboard.
func GlyphHints(device InputDeviceKind) []GlyphHint {
	return GlyphHintsForOS(runtime.GOOS, device)
}

// GlyphHintsForOS returns legends in confirm, back, tabs, seek, subtitle, audio, menu order
// for the given operating system (e.g. "darwin" vs "windows"/"linux").
func GlyphHintsForOS(goos string, device InputDeviceKind) []GlyphHint {
	actions := [...]Action{
		ActionConfirm, ActionBack, ActionPrevTab, ActionNextTab,
		ActionSeekBack, ActionSeekForward, ActionSubtitle, ActionAudio, ActionMenu,
	}
	var labels [len(actions)]string
	switch device {
	case DeviceXbox:
		labels = [...]string{"A", "B", "LB", "RB", "LT", "RT", "X", "Y", "Menu"}
	case DevicePlayStation:
		labels = [...]string{"×", "○", "L1", "R1", "L2", "R2", "□", "△", "Options"}
	case DeviceSwitch:
		labels = [...]string{"A", "B", "L", "R", "ZL", "ZR", "Y", "X", "+"}
	case DeviceGeneric:
		labels = [...]string{"A", "B", "L", "R", "L2", "R2", "X", "Y", "Start"}
	case DeviceRemote:
		labels = [...]string{"OK", "BACK", "CH−", "CH+", "◀", "▶", "CC", "AUDIO", "MENU"}
	default:
		if goos == "darwin" {
			labels = [...]string{"Return", "Esc", "[", "]", "←", "→", "S", "A", "M"}
		} else {
			labels = [...]string{"Enter", "Esc", "PgUp", "PgDn", "←", "→", "S", "A", "Menu"}
		}
	}
	hints := make([]GlyphHint, len(actions))
	for i, action := range actions {
		hints[i] = GlyphHint{Action: action, Button: labels[i]}
	}
	return hints
}

// ButtonLabel uses the same logical button mapping as the input manager.
func ButtonLabel(device InputDeviceKind, action Action, swap bool) string {
	return ButtonLabelForOS(runtime.GOOS, device, action, swap)
}

// ButtonLabelForOS returns the platform-adapted button label for the given OS.
func ButtonLabelForOS(goos string, device InputDeviceKind, action Action, swap bool) string {
	if swap && device.IsController() {
		action = swapFace(action)
	}
	for _, hint := range GlyphHintsForOS(goos, device) {
		if hint.Action == action {
			return hint.Button
		}
	}
	return ""
}
