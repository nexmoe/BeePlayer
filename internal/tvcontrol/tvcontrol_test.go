package tvcontrol

import (
	"errors"
	"math"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type testClock struct {
	mu     sync.Mutex
	now    time.Time
	timers []*testTimer
}

type testTimer struct {
	clock    *testClock
	at       time.Time
	callback func()
	stopped  bool
}

func newTestClock() *testClock {
	return &testClock{now: time.Unix(100, 0)}
}

func (c *testClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *testClock) AfterFunc(delay time.Duration, callback func()) timer {
	c.mu.Lock()
	defer c.mu.Unlock()
	timer := &testTimer{clock: c, at: c.now.Add(delay), callback: callback}
	c.timers = append(c.timers, timer)
	return timer
}

func (t *testTimer) Stop() bool {
	t.clock.mu.Lock()
	defer t.clock.mu.Unlock()
	active := !t.stopped
	t.stopped = true
	return active
}

func (c *testClock) advance(delta time.Duration) {
	target := c.Now().Add(delta)
	for {
		c.mu.Lock()
		var due *testTimer
		for _, timer := range c.timers {
			if !timer.stopped && !timer.at.After(target) && (due == nil || timer.at.Before(due.at)) {
				due = timer
			}
		}
		if due == nil {
			c.now = target
			c.mu.Unlock()
			return
		}
		c.now = due.at
		due.stopped = true
		c.mu.Unlock()
		due.callback()
	}
}

func (c *testClock) elapseWithoutTimers(delta time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(delta)
}

func TestProgressiveSeekMergesTaps(t *testing.T) {
	clock := newTestClock()
	var previews []SeekPreview
	var commits []float64
	seeker := newProgressiveSeeker(clock, func(preview SeekPreview) {
		previews = append(previews, preview)
	}, func(delta float64) { commits = append(commits, delta) })
	tap := func(direction SeekDirection, position float64) {
		seeker.Press(direction, position)
		clock.advance(30 * time.Millisecond)
		seeker.Release(direction)
	}

	tap(SeekRight, 100)
	clock.advance(seekDebounce - 10*time.Millisecond)
	seeker.Press(SeekRight, 103)
	clock.advance(50 * time.Millisecond)
	seeker.Release(SeekRight)
	clock.advance(100 * time.Millisecond)
	tap(SeekRight, 109)
	tap(SeekLeft, 111)
	clock.advance(seekDebounce - time.Nanosecond)
	if len(commits) != 0 {
		t.Fatalf("seek committed before debounce: %v", commits)
	}
	clock.advance(time.Nanosecond)
	if !slices.Equal(commits, []float64{20}) {
		t.Fatalf("merged commits = %v", commits)
	}
	want := []SeekPreview{{110, 10, 0}, {120, 20, 0}, {130, 30, 0}, {120, 20, 0}}
	if !slices.Equal(previews, want) {
		t.Fatalf("previews = %+v, want %+v", previews, want)
	}

	tap(SeekLeft, 4)
	tap(SeekRight, 4)
	clock.advance(seekDebounce)
	if len(commits) != 1 || previews[len(previews)-2].PositionSec != 0 || previews[len(previews)-1].PositionSec != 4 {
		t.Fatalf("opposite taps at the start: %+v, commits %v", previews, commits)
	}
}

func TestProgressiveSeekShuttle(t *testing.T) {
	clock := newTestClock()
	var previews []SeekPreview
	var commits []float64
	seeker := newProgressiveSeeker(clock, func(preview SeekPreview) {
		previews = append(previews, preview)
	}, func(delta float64) { commits = append(commits, delta) })

	seeker.Press(SeekLeft, 100)
	clock.advance(shuttleDelay - time.Nanosecond)
	if len(previews) != 0 {
		t.Fatalf("shuttle began early: %+v", previews)
	}
	seeker.Press(SeekLeft, 90) // Directional input repeat.
	seeker.Release(SeekRight)
	clock.advance(time.Nanosecond)
	if got := previews[len(previews)-1]; got != (SeekPreview{PositionSec: 100, Speed: 2}) {
		t.Fatalf("first shuttle preview: %+v", got)
	}
	for _, tier := range []struct {
		wait time.Duration
		want int
	}{{600 * time.Millisecond, 5}, {time.Second, 15}, {time.Second, 30}} {
		clock.advance(tier.wait)
		if got := previews[len(previews)-1].Speed; got != tier.want {
			t.Fatalf("shuttle speed %d, want %d", got, tier.want)
		}
	}
	clock.advance(250 * time.Millisecond)
	if len(commits) != 0 {
		t.Fatalf("commit while holding: %v", commits)
	}
	seeker.Release(SeekLeft)
	last := previews[len(previews)-1]
	if len(commits) != 1 || math.Abs(commits[0]-(-28.7)) > 1e-8 || math.Abs(last.PositionSec-71.3) > 1e-8 {
		t.Fatalf("final target %+v, commits %v", last, commits)
	}
	clock.advance(time.Second)
	if len(commits) != 1 || previews[len(previews)-1] != last {
		t.Fatal("shuttle timer survived release")
	}
}

func TestProgressiveSeekCancelAndQueuedTimers(t *testing.T) {
	clock := newTestClock()
	var commits []float64
	var previews []SeekPreview
	seeker := newProgressiveSeeker(clock, func(preview SeekPreview) {
		previews = append(previews, preview)
	}, func(delta float64) { commits = append(commits, delta) })
	seeker.Press(SeekRight, 40)
	seeker.Release(SeekRight)
	oldTimer := clock.timers[len(clock.timers)-1]
	seeker.Cancel()
	oldTimer.callback() // Simulate a timer already queued during cancellation.
	clock.advance(time.Second)
	if len(commits) != 0 {
		t.Fatalf("cancelled tap committed: %v", commits)
	}

	seeker.Press(SeekRight, 40)
	seeker.Release(SeekRight)
	seeker.Press(SeekLeft, 41)
	clock.advance(500 * time.Millisecond)
	seeker.Release(SeekLeft)
	if len(commits) != 1 || math.Abs(commits[0]-9.8) > 1e-8 {
		t.Fatalf("shuttle did not retain the tap preview: %v", commits)
	}

	seeker.Press(SeekRight, 55)
	clock.advance(shuttleDelay)
	shuttling := len(previews)
	seeker.Cancel()
	clock.advance(time.Second)
	seeker.Release(SeekRight)
	if len(commits) != 1 || len(previews) != shuttling {
		t.Fatalf("cancelled shuttle emitted more updates: %v, %v", commits, previews)
	}
}

func TestBackGuard(t *testing.T) {
	clock := newTestClock()
	guard := NewBackGuard(true)
	guard.now = clock.Now

	if guard.Press(false) != BackExit || guard.Press(true) != BackPromptConfirm {
		t.Fatal("guard must prompt only during playback")
	}
	clock.advance(backWindow + time.Nanosecond)
	if guard.Press(true) != BackPromptConfirm {
		t.Fatal("expired press exited playback")
	}
	clock.advance(backWindow)
	if guard.Press(true) != BackExit || guard.Press(true) != BackPromptConfirm {
		t.Fatal("second press should exit and disarm the guard")
	}
	guard.Reset()
	if guard.Press(true) != BackPromptConfirm {
		t.Fatal("reset must disarm the previous prompt")
	}
	guard.SetEnabled(false)
	if guard.Press(true) != BackExit {
		t.Fatal("disabled guard blocked exit")
	}
	guard.SetEnabled(true)
	if guard.Press(true) != BackPromptConfirm || guard.Press(false) != BackExit || guard.Press(true) != BackPromptConfirm {
		t.Fatal("a new playback session must start without an armed guard")
	}
}

func TestFocusMemoryLRU(t *testing.T) {
	memory := NewFocusMemory(2)
	memory.Remember("home", "hero")
	memory.Remember("library", "movie")
	if key, ok := memory.Restore("home"); !ok || key != "hero" {
		t.Fatalf("home focus = %q, %v", key, ok)
	}
	memory.Remember("sources", "smb")
	if _, ok := memory.Restore("library"); ok {
		t.Fatal("least recently used scope was retained")
	}
	memory.Remember("home", "continue")
	if key, ok := memory.Restore("home"); !ok || key != "continue" {
		t.Fatalf("updated focus = %q, %v", key, ok)
	}
	memory.Clear("home")
	memory.Clear("missing")
	if _, ok := memory.Restore("home"); ok {
		t.Fatal("cleared scope restored")
	}
	var zero FocusMemory
	zero.Remember("", "")
	if key, ok := zero.Restore(""); !ok || key != "" {
		t.Fatalf("empty focus key = %q, %v", key, ok)
	}
}

func TestFocusMemoryConcurrentAccess(t *testing.T) {
	memory := NewFocusMemory(2)
	var work sync.WaitGroup
	for range 8 {
		work.Go(func() {
			for range 100 {
				memory.Remember("home", "hero")
				memory.Restore("library")
				memory.Clear("home")
			}
		})
	}
	work.Wait()
}

func TestSafeApplyCountdownAndExpiry(t *testing.T) {
	clock := newTestClock()
	controller := &SafeApplyController{clock: clock}
	applied := false
	rollbackCount := 0
	err := controller.Apply(func() error {
		if controller.RemainingSeconds() != 0 {
			t.Fatal("countdown started before the setting was applied")
		}
		applied = true
		return nil
	}, func() {
		applied = false
		rollbackCount++
	})
	if err != nil || !applied || controller.RemainingSeconds() != 10 {
		t.Fatalf("initial apply: %v, applied %v, remaining %d", err, applied, controller.RemainingSeconds())
	}
	clock.advance(1100 * time.Millisecond)
	if got := controller.RemainingSeconds(); got != 9 {
		t.Fatalf("countdown = %d", got)
	}
	clock.advance(8899 * time.Millisecond)
	if !applied || controller.RemainingSeconds() != 1 {
		t.Fatal("setting rolled back early")
	}
	clock.advance(time.Millisecond)
	if applied || rollbackCount != 1 || controller.RemainingSeconds() != 0 || controller.Confirm() || controller.Cancel() {
		t.Fatal("expired setting did not roll back exactly once")
	}
}

func TestSafeApplyConfirmCancelReplaceAndFailure(t *testing.T) {
	clock := newTestClock()
	controller := &SafeApplyController{clock: clock}
	setting := 0
	apply := func(value int) {
		t.Helper()
		if err := controller.Apply(func() error { setting = value; return nil }, func() { setting = 0 }); err != nil {
			t.Fatal(err)
		}
	}
	apply(1)
	clock.advance(2 * time.Second)
	if !controller.Confirm() {
		t.Fatal("confirmation was rejected")
	}
	clock.advance(20 * time.Second)
	if setting != 1 || controller.RemainingSeconds() != 0 {
		t.Fatal("confirmed setting was rolled back")
	}
	apply(2)
	stale := clock.timers[len(clock.timers)-1]
	settingBeforeReplacement := -1
	err := controller.Apply(func() error {
		settingBeforeReplacement = setting
		setting = 3
		return nil
	}, func() { setting = 0 })
	if err != nil || settingBeforeReplacement != 0 {
		t.Fatalf("replacement did not roll back first: %v, value %d", err, settingBeforeReplacement)
	}
	stale.callback()
	if setting != 3 || !controller.Cancel() || setting != 0 || controller.Cancel() {
		t.Fatal("replacement rolled back the wrong change")
	}

	apply(4)
	clock.elapseWithoutTimers(applyTimeout)
	if controller.Confirm() || setting != 0 {
		t.Fatal("delayed timer allowed confirmation after expiry")
	}

	wantErr := errors.New("apply failed")
	err = controller.Apply(func() error { setting = 5; return wantErr }, func() { setting = 0 })
	if !errors.Is(err, wantErr) || setting != 0 || controller.RemainingSeconds() != 0 {
		t.Fatal("failed apply did not roll back its partial change")
	}
}

func TestSafeApplyConcurrentConfirmAndCancel(t *testing.T) {
	controller := &SafeApplyController{clock: newTestClock()}
	var rollbacks atomic.Int32
	if err := controller.Apply(func() error { return nil }, func() { rollbacks.Add(1) }); err != nil {
		t.Fatal(err)
	}

	var work sync.WaitGroup
	var confirmed, cancelled bool
	work.Go(func() { confirmed = controller.Confirm() })
	work.Go(func() { cancelled = controller.Cancel() })
	work.Wait()
	if confirmed == cancelled || (rollbacks.Load() == 1) != cancelled || controller.RemainingSeconds() != 0 {
		t.Fatalf("confirmed %v, cancelled %v, rollbacks %d", confirmed, cancelled, rollbacks.Load())
	}
}
