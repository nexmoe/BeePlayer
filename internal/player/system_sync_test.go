package player

import (
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/model"
)

// mainThreadPower mirrors mygo.Power: both KeepAwake and its release function
// synchronously dispatch onto a single serialized main-loop goroutine.
type mainThreadPower struct {
	mainQueue chan func()
	stop      chan struct{}
	done      chan struct{}

	mu      sync.Mutex
	active  int
	display bool

	onEnterAcquire func()
	onEnterRelease func()
}

func newMainThreadPower() *mainThreadPower {
	p := &mainThreadPower{
		mainQueue: make(chan func(), 64),
		stop:      make(chan struct{}),
		done:      make(chan struct{}),
	}
	go func() {
		defer close(p.done)
		for {
			select {
			case fn := <-p.mainQueue:
				fn()
			case <-p.stop:
				return
			}
		}
	}()
	return p
}

func (p *mainThreadPower) close() {
	close(p.stop)
	<-p.done
}

func (p *mainThreadPower) runOnMain(fn func()) {
	done := make(chan struct{})
	p.mainQueue <- func() {
		defer close(done)
		fn()
	}
	<-done
}

func (p *mainThreadPower) KeepAwake(_ string, display bool) func() {
	if p.onEnterAcquire != nil {
		p.onEnterAcquire()
	}
	p.runOnMain(func() {
		p.mu.Lock()
		p.active++
		p.display = display
		p.mu.Unlock()
	})
	var once sync.Once
	return func() {
		once.Do(func() {
			if p.onEnterRelease != nil {
				p.onEnterRelease()
			}
			p.runOnMain(func() {
				p.mu.Lock()
				p.active--
				p.mu.Unlock()
			})
		})
	}
}

func (p *mainThreadPower) count() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.active
}

func TestSystemSyncDoesNotDeadlockWithMainThreadOnPauseAndPlay(t *testing.T) {
	// Reproduce the production AB-BA deadlock:
	// 1. Background mpv event goroutine runs SystemSync.Sync(), which calls
	//    KeepAwake or release() -> mygo.onMain() waiting on the main thread.
	// 2. Simultaneously, the main thread handles click-to-pause/play -> EmitOSD
	//    -> PlaybackInfo.Update -> SystemSync.Sync().
	prefs, _ := config.OpenStore("")
	m := NewManager(ManagerDeps{Config: prefs})
	p := newMainThreadPower()
	defer p.close()
	n := &testNow{}
	s := NewSystemSync(m, p, n)
	defer s.Close()

	c := m.NewPlayerCore()
	c.Info.Update(func(v *Snapshot) {
		v.State = model.StatePlaying
		v.Title = "Example"
		v.Duration = 120
	})
	if got := p.count(); got != 1 {
		t.Fatalf("expected 1 active assertion while playing, got %d", got)
	}

	// Phase 1: Pause (release() dispatches onto main thread while main thread emits OSD).
	pauseEntered := make(chan struct{})
	releaseMain := make(chan struct{})
	var pauseNotified atomic.Bool
	p.onEnterRelease = func() {
		if pauseNotified.CompareAndSwap(false, true) {
			close(pauseEntered)
		}
	}

	// Hold the main thread busy until the background Sync enters release(),
	// then call EmitOSD (which invokes SystemSync.Sync()) on the main thread.
	mainDone := make(chan struct{})
	p.mainQueue <- func() {
		defer close(mainDone)
		<-pauseEntered
		c.Info.EmitOSD(model.OSDMessage{Type: model.OSDPause})
		close(releaseMain)
	}

	bgDone := make(chan struct{})
	go func() {
		defer close(bgDone)
		c.Info.SetState(model.StatePaused)
	}()

	select {
	case <-mainDone:
	case <-time.After(3 * time.Second):
		t.Fatal("deadlock: main thread blocked in SystemSync.Sync while waiting on pause release")
	}
	select {
	case <-bgDone:
	case <-time.After(3 * time.Second):
		t.Fatal("deadlock: background Sync did not finish after main thread drained")
	}
	<-releaseMain

	if got := p.count(); got != 0 {
		t.Fatalf("expected 0 active assertions after pause, got %d", got)
	}

	// Phase 2: Play (KeepAwake() dispatches onto main thread while main thread emits OSD).
	playEntered := make(chan struct{})
	var playNotified atomic.Bool
	p.onEnterAcquire = func() {
		if playNotified.CompareAndSwap(false, true) {
			close(playEntered)
		}
	}

	mainDone2 := make(chan struct{})
	p.mainQueue <- func() {
		defer close(mainDone2)
		<-playEntered
		c.Info.EmitOSD(model.OSDMessage{Type: model.OSDResume})
	}

	bgDone2 := make(chan struct{})
	go func() {
		defer close(bgDone2)
		c.Info.SetState(model.StatePlaying)
	}()

	select {
	case <-mainDone2:
	case <-time.After(3 * time.Second):
		t.Fatal("deadlock: main thread blocked in SystemSync.Sync while waiting on KeepAwake")
	}
	select {
	case <-bgDone2:
	case <-time.After(3 * time.Second):
		t.Fatal("deadlock: background Sync did not finish after main thread drained")
	}

	if got := p.count(); got != 1 {
		t.Fatalf("expected 1 active assertion after resume, got %d", got)
	}
}

func TestSystemSyncCloseReleasesInFlightKeepAwakeAndClearsNowPlaying(t *testing.T) {
	prefs, _ := config.OpenStore("")
	m := NewManager(ManagerDeps{Config: prefs})
	p := newMainThreadPower()
	defer p.close()
	n := &testNow{}
	s := NewSystemSync(m, p, n)

	c := m.NewPlayerCore()

	acquireEntered := make(chan struct{})
	var notified atomic.Bool
	p.onEnterAcquire = func() {
		if notified.CompareAndSwap(false, true) {
			close(acquireEntered)
		}
	}

	// Block main thread so KeepAwake is in flight when Close() runs on main thread.
	closeDone := make(chan struct{})
	p.mainQueue <- func() {
		defer close(closeDone)
		<-acquireEntered
		s.Close()
	}

	bgDone := make(chan struct{})
	go func() {
		defer close(bgDone)
		c.Info.Update(func(v *Snapshot) {
			v.State = model.StatePlaying
			v.Title = "Closing"
			v.Duration = 60
		})
	}()

	select {
	case <-closeDone:
	case <-time.After(3 * time.Second):
		t.Fatal("deadlock: Close blocked while KeepAwake was in flight")
	}
	select {
	case <-bgDone:
	case <-time.After(3 * time.Second):
		t.Fatal("deadlock: background Sync did not exit after Close")
	}

	if got := p.count(); got != 0 {
		t.Fatalf("expected 0 leaked assertions after Close, got %d", got)
	}
	n.mu.Lock()
	show := n.show
	n.mu.Unlock()
	if show {
		t.Fatal("expected NowPlaying to remain cleared after Close")
	}
}

type countingNow struct {
	testNow
	sets   atomic.Int64
	clears atomic.Int64
}

func (n *countingNow) Set(i mygo.NowPlayingInfo) {
	n.sets.Add(1)
	n.testNow.Set(i)
}

func (n *countingNow) Clear() {
	n.clears.Add(1)
	n.testNow.Clear()
}

func TestSystemSyncSkipsRedundantNowPlayingUpdatesDuringPlayback(t *testing.T) {
	prefs, _ := config.OpenStore("")
	m := NewManager(ManagerDeps{Config: prefs})
	p := &testPower{}
	n := &countingNow{}
	s := NewSystemSync(m, p, n)
	defer s.Close()

	c := m.NewPlayerCore()
	artwork := []byte{0x89, 'P', 'N', 'G', 1, 2, 3, 4}
	c.Info.Update(func(v *Snapshot) {
		v.State = model.StatePlaying
		v.Title = "Movie"
		v.Artist = "Director"
		v.Artwork = artwork
		v.Duration = 3600
		v.Position = 10.0
		v.Speed = 1.0
	})
	afterStart := n.sets.Load()
	if afterStart == 0 {
		t.Fatal("expected initial NowPlaying.Set when playback starts")
	}

	// Simulate steady 10Hz time-pos ticks (1s of smooth playback) + 1Hz telemetry updates.
	for i := 1; i <= 10; i++ {
		c.Info.updatePosition(10.0+float64(i)*0.1, time.Now())
	}
	c.Info.Update(func(v *Snapshot) {
		v.CacheDuration = 25.0
		v.VideoBitrate = 4_000_000
	})
	if got := n.sets.Load() - afterStart; got != 0 {
		t.Fatalf("expected 0 redundant NowPlaying.Set calls during steady playback, got %d", got)
	}

	// A real seek (>1.5s jump) must immediately update NowPlaying.
	c.Info.updatePosition(120.0, time.Now())
	afterSeek := n.sets.Load()
	if afterSeek <= afterStart {
		t.Fatal("expected NowPlaying.Set on seek jump")
	}

	// Pausing must immediately update NowPlaying, and unchanged telemetry while paused must not.
	c.Info.SetState(model.StatePaused)
	afterPause := n.sets.Load()
	if afterPause <= afterSeek {
		t.Fatal("expected NowPlaying.Set on pause")
	}
	c.Info.Update(func(v *Snapshot) {
		v.CacheDuration = 60.0
	})
	if got := n.sets.Load() - afterPause; got != 0 {
		t.Fatalf("expected 0 redundant NowPlaying.Set calls while paused with unchanged telemetry, got %d", got)
	}

	// Changing rate or metadata must immediately update NowPlaying.
	c.Info.Update(func(v *Snapshot) {
		v.State = model.StatePlaying
		v.Speed = 1.5
	})
	afterResume := n.sets.Load()
	if afterResume <= afterPause {
		t.Fatal("expected NowPlaying.Set on resume/rate change")
	}

	// Idle transitions should clear once and not spam Clear on subsequent ticks.
	c.Info.SetState(model.StateStopping)
	c.Info.SetState(model.StateIdle)
	afterClear := n.clears.Load()
	c.Info.Update(func(v *Snapshot) {
		v.CacheUsed = 0
	})
	if got := n.clears.Load() - afterClear; got != 0 {
		t.Fatalf("expected 0 redundant NowPlaying.Clear calls while already idle, got %d", got)
	}
}
