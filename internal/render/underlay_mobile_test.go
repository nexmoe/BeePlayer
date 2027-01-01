package render

import (
	"errors"
	"maps"
	"slices"
	"testing"
	"testing/synctest"

	"github.com/nexmoe/BeePlayer/internal/mobilebridge"
)

type recordingVO struct {
	values map[string]string
	writes []string
	before func(string, string) error
}

func (c *recordingVO) GetString(key string) (string, error) { return c.values[key], nil }
func (c *recordingVO) SetString(key, value string) error {
	if c.before != nil {
		if err := c.before(key, value); err != nil {
			return err
		}
	}
	c.values[key] = value
	c.writes = append(c.writes, key+"="+value)
	return nil
}

func testOutput(android bool) (*mobileOutput, *recordingVO) {
	ctrl := &recordingVO{values: map[string]string{
		"vid": "3", "options/vo": "libmpv", "options/wid": "0", "options/gpu-context": "auto",
		"options/android-surface-size": "0x0", "pause": "no", "aid": "1",
	}}
	gpu := "moltenvk"
	if android {
		gpu = "android"
	}
	return &mobileOutput{ctrl: ctrl, android: android, options: []videoOutputOption{
		{"gpu-context", gpu}, {"vo", "gpu-next"},
	}}, ctrl
}

func checkEvent(t *testing.T, m *mobileOutput, kind mobilebridge.SurfaceKind, handle uintptr, want bool) {
	t.Helper()
	active, err := m.event(mobilebridge.SurfaceEvent{Kind: kind, Handle: handle, Width: 1920, Height: 1080})
	if err != nil || active != want {
		t.Fatalf("event %d: active=%v error=%v", kind, active, err)
	}
}

func TestMobileMetalSuspendsUntilActive(t *testing.T) {
	m, c := testOutput(false)
	original := maps.Clone(c.values)
	var modes []bool
	m.publish = func(active bool) { modes = append(modes, active) }
	checkEvent(t, m, mobilebridge.SurfaceCreated, 11, true)
	c.writes = nil
	checkEvent(t, m, mobilebridge.WillResignActive, 11, false)
	if !slices.Equal(c.writes, []string{"vid=no", "options/vo=null", "options/wid=0"}) {
		t.Fatalf("background guard: %v", c.writes)
	}
	checkEvent(t, m, mobilebridge.DidEnterBackground, 11, false)
	checkEvent(t, m, mobilebridge.SurfaceDestroyed, 11, false)
	checkEvent(t, m, mobilebridge.SurfaceCreated, 12, false)
	checkEvent(t, m, mobilebridge.WillEnterForeground, 12, false)
	if c.values["vid"] != "no" || c.values["options/vo"] != "null" || c.values["pause"] != "no" {
		t.Fatalf("inactive: %v", c.values)
	}
	checkEvent(t, m, mobilebridge.DidBecomeActive, 12, true)
	if c.values["vid"] != "3" || c.values["options/wid"] != "12" || c.values["options/vo"] != "gpu-next" {
		t.Fatalf("resume: %v", c.values)
	}
	// Control Center can cause an inactive/active pair without backgrounding.
	checkEvent(t, m, mobilebridge.WillResignActive, 12, false)
	checkEvent(t, m, mobilebridge.DidBecomeActive, 12, true)
	if err := m.close(); err != nil || !maps.Equal(original, c.values) {
		t.Fatalf("restore: %v %v", c.values, err)
	}
	checkEvent(t, m, mobilebridge.SurfaceCreated, 13, false)
	if !maps.Equal(original, c.values) || !slices.Equal(modes, []bool{true, false, true, false, true, false}) {
		t.Fatalf("late callback or unexpected render transitions: %v", modes)
	}
}

func TestMobileCloseWhileSuspended(t *testing.T) {
	m, c := testOutput(true)
	original := maps.Clone(c.values)
	checkEvent(t, m, mobilebridge.SurfaceCreated, 42, true)
	checkEvent(t, m, mobilebridge.SurfaceDestroyed, 42, false)
	if err := m.close(); err != nil || !maps.Equal(original, c.values) {
		t.Fatalf("suspended close lost the original track: %v %v", c.values, err)
	}
	writes := len(c.writes)
	checkEvent(t, m, mobilebridge.SurfaceCreated, 43, false)
	if err := m.close(); err != nil || len(c.writes) != writes {
		t.Fatalf("closed output was reused: %v %v", c.writes, err)
	}
}

func TestMobileAndroidSurfaceRebind(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m, c := testOutput(true)
		initial := maps.Clone(c.values)
		active, err := m.event(mobilebridge.SurfaceEvent{Kind: mobilebridge.SurfaceCreated, Handle: 33})
		if active || err != nil || len(c.writes) != 0 {
			t.Fatal("bound before size was known")
		}
		checkEvent(t, m, mobilebridge.SurfaceChanged, 33, true)
		if c.values["options/android-surface-size"] != "1920x1080" {
			t.Fatal(c.values)
		}
		c.writes = nil
		_, err = m.event(mobilebridge.SurfaceEvent{Kind: mobilebridge.SurfaceChanged, Handle: 33, Width: 1080, Height: 1920})
		if err != nil || !slices.Equal(c.writes, []string{"options/android-surface-size=1080x1920"}) {
			t.Fatal(c.writes, err)
		}

		// A user changed tracks after binding. Rotation must keep that selection.
		c.values["vid"], initial["vid"] = "7", "7"
		blocked, release := make(chan struct{}), make(chan struct{})
		c.before = func(name, value string) error {
			if name == "options/wid" && value == "0" {
				close(blocked)
				<-release
			}
			return nil
		}
		lost, rebound := make(chan error, 1), make(chan error, 1)
		go func() {
			_, err := m.event(mobilebridge.SurfaceEvent{Kind: mobilebridge.SurfaceDestroyed, Handle: 33})
			lost <- err
		}()
		<-blocked
		synctest.Wait()
		if len(lost) != 0 || c.values["vid"] != "no" || c.values["options/vo"] != "null" {
			t.Error("destroy returned before wid was cleared")
		}
		// A goroutine waiting on sync.Mutex isn't durably blocked for
		// synctest.Wait. Check exclusion directly before starting the rebind.
		if m.mu.TryLock() {
			m.mu.Unlock()
			t.Error("released output before clearing wid")
		}
		go func() {
			_, err := m.event(mobilebridge.SurfaceEvent{Kind: mobilebridge.SurfaceCreated, Handle: 44, Width: 1280, Height: 720})
			rebound <- err
		}()
		close(release)
		if err := <-lost; err != nil {
			t.Fatal(err)
		}
		if err := <-rebound; err != nil {
			t.Fatal(err)
		}
		c.before = nil
		checkEvent(t, m, mobilebridge.SurfaceDestroyed, 33, true)
		if c.values["options/wid"] != "44" || c.values["vid"] != "7" || c.values["options/android-surface-size"] != "1280x720" {
			t.Fatalf("rebind: %v", c.values)
		}
		for _, write := range c.writes {
			if write == "pause=yes" || write == "aid=no" {
				t.Fatal("interrupted audio")
			}
		}
		if err := m.close(); err != nil || !maps.Equal(initial, c.values) {
			t.Fatalf("restore: %v %v", c.values, err)
		}
	})
}

func TestMobileOutputFailureGuards(t *testing.T) {
	m, c := testOutput(true)
	original := maps.Clone(c.values)
	failure := errors.New("rejected option")
	c.before = func(key, value string) error {
		if key == "options/gpu-context" && value == "android" {
			return failure
		}
		return nil
	}
	if active, err := m.event(mobilebridge.SurfaceEvent{Kind: mobilebridge.SurfaceCreated, Handle: 1, Width: 1, Height: 1}); active || !errors.Is(err, failure) || !maps.Equal(original, c.values) {
		t.Fatalf("failed to roll back: %v %v", c.values, err)
	}
	c.before = nil
	checkEvent(t, m, mobilebridge.SurfaceCreated, 2, true)
	c.before = func(key, value string) error {
		if key == "vid" {
			return failure
		}
		return nil
	}
	_, err := m.event(mobilebridge.SurfaceEvent{Kind: mobilebridge.SurfaceDestroyed, Handle: 2})
	if !errors.Is(err, failure) || c.values["options/wid"] != "0" || c.values["options/vo"] != "null" {
		t.Fatalf("guards after error: %v %v", c.values, err)
	}
}
