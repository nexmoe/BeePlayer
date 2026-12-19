package mpv

import (
	"errors"
	"sync"
	"testing"
	"time"
)

// contractBackend is a stateful headless implementation of the subset of the
// client contract exercised below; the same contract runs against real mpv.
type contractBackend struct {
	mu       sync.Mutex
	values   map[string]any
	events   chan Event
	observed map[string]Format
	started  bool
}

func (b *contractBackend) Start() error {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.started = true
	b.values = map[string]any{"pause": false, "speed": float64(1)}
	b.events = make(chan Event, 128)
	b.observed = map[string]Format{}
	return nil
}
func (b *contractBackend) Get(n string, f Format) (any, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	v, ok := b.values[n]
	if !ok {
		return nil, errors.New("unknown property")
	}
	return v, nil
}
func (b *contractBackend) Set(n string, f Format, v any) error {
	b.mu.Lock()
	b.values[n] = v
	_, observed := b.observed[n]
	b.mu.Unlock()
	if observed {
		b.events <- Event{Type: EventPropertyChange, Name: n, Value: v}
	}
	return nil
}
func (b *contractBackend) Observe(id uint64, n string, f Format) error {
	b.mu.Lock()
	b.observed[n] = f
	b.mu.Unlock()
	return nil
}
func (b *contractBackend) Unobserve(id uint64) error {
	b.mu.Lock()
	b.observed = map[string]Format{}
	b.mu.Unlock()
	return nil
}
func (b *contractBackend) Command(a []string, id uint64, async bool) error {
	if len(a) > 0 && a[0] == "quit" {
		b.events <- Event{Type: EventShutdown}
	}
	return nil
}
func (b *contractBackend) CommandString(string) error { return nil }
func (b *contractBackend) Poll(d time.Duration) (Event, error) {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case e := <-b.events:
		return e, nil
	case <-timer.C:
		return Event{}, nil
	}
}
func (b *contractBackend) Wake() {
	select {
	case b.events <- Event{}:
	default:
	}
}
func (b *contractBackend) AddHook(uint64, string, int) error { return nil }
func (b *contractBackend) ContinueHook(uint64) error         { return nil }
func (b *contractBackend) Close()                            { b.mu.Lock(); b.started = false; b.mu.Unlock() }

func playerContract(t *testing.T, c *Controller) {
	t.Helper()
	// Given a running player with property notifications enabled.
	if err := c.Start(); err != nil {
		t.Fatal(err)
	}
	defer c.Shutdown()
	changes := make(chan Event, 256)
	c.SetEventCallback(func(e Event) {
		select {
		case changes <- e:
		default:
		}
	})
	if err := c.ObserveProperties(); err != nil {
		t.Fatal(err)
	}
	// When the user pauses and changes playback speed.
	if err := c.SetFlag("pause", true); err != nil {
		t.Fatal(err)
	}
	if err := c.SetDouble("speed", 1.5); err != nil {
		t.Fatal(err)
	}
	// Then the current values and a property notification report that change.
	paused, err := c.GetFlag("pause")
	if err != nil || !paused {
		t.Fatalf("pause=%v err=%v", paused, err)
	}
	speed, err := c.GetDouble("speed")
	if err != nil || speed != 1.5 {
		t.Fatalf("speed=%v err=%v", speed, err)
	}
	timer := time.NewTimer(3 * time.Second)
	defer timer.Stop()
	for {
		select {
		case e := <-changes:
			if e.Type == EventPropertyChange && e.Name == "speed" && e.Value == float64(1.5) {
				return
			}
		case <-timer.C:
			t.Fatal("speed change not observed")
		}
	}
}
func TestUserCanControlAHeadlessPlayer(t *testing.T) {
	playerContract(t, NewController(&contractBackend{}))
}
