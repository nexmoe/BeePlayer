package syncv2

import (
	"context"
	"errors"
	"time"
)

const (
	PlaybackStart                 = "start"
	PlaybackPause                 = "pause"
	PlaybackEpisodeChange         = "episode_change"
	PlaybackExit                  = "exit"
	PlaybackBackground            = "background"
	PlaybackDebounce              = 800 * time.Millisecond
	QuickChangeDebounce           = 400 * time.Millisecond
	DefaultForegroundPollInterval = 15 * time.Second
)

var retryDelays = [...]time.Duration{5 * time.Second, 15 * time.Second, time.Minute, 5 * time.Minute}

type scheduledWork uint8

const (
	wantPull scheduledWork = 1 << iota
	wantPush
)

type scheduler struct {
	timer   *time.Timer
	ticket  uint64
	pending scheduledWork
	pushAt  time.Time
	retries int
	running bool
}

// Start registers the device and installs the silent wakeup subscription.
// Foreground events and pushes are also usable independently of Start.
func (e *Engine) Start(ctx context.Context) error {
	if err := e.Register(ctx); err != nil {
		return err
	}
	e.NotifyForeground()
	return nil
}

// Register sets up wakeups without scheduling a redundant pull when the
// caller needs to await PullRemote before projecting local plugin defaults.
func (e *Engine) Register(ctx context.Context) error {
	if err := e.run(ctx, func(ctx context.Context) error {
		if _, err := e.loadManifest(ctx, true); err != nil {
			return err
		}
		return e.opts.Transport.RegisterDevice(ctx, e.opts.Device)
	}); err != nil {
		return err
	}
	stop, err := e.opts.Transport.SubscribeWakeup(e.ctx, e.NotifyWakeup)
	if err != nil {
		return err
	}
	e.mu.Lock()
	old := e.unsubscribe
	if e.ctx.Err() != nil {
		e.mu.Unlock()
		stop()
		return context.Canceled
	}
	e.unsubscribe = stop
	e.mu.Unlock()
	if old != nil {
		old()
	}
	e.lifecycle.Lock()
	defer e.lifecycle.Unlock()
	if e.ctx.Err() != nil {
		return context.Canceled
	}
	e.started = true
	e.startWakeupLocked()
	return nil
}

// Close cancels scheduled work and any active request. It is idempotent.
func (e *Engine) Close() {
	e.cancel()
	e.SetForeground(false)
	e.mu.Lock()
	if t := e.scheduler.timer; t != nil {
		t.Stop()
	}
	stop := e.unsubscribe
	e.unsubscribe = nil
	clear(e.observers)
	e.mu.Unlock()
	if stop != nil {
		stop()
	}
}

// SetForeground opts into foreground polling and, once Start succeeds,
// LAN discovery. Neither runs until the app reports an active foreground.
func (e *Engine) SetForeground(active bool) {
	e.lifecycle.Lock()
	defer e.lifecycle.Unlock()
	if active && e.ctx.Err() != nil {
		return
	}
	e.foreground = active
	if !active {
		if e.pollCancel != nil {
			e.pollCancel()
			e.pollCancel = nil
		}
		if e.wakeupActive {
			e.opts.Wakeup.Stop()
			e.wakeupActive = false
		}
		return
	}
	if interval := e.opts.ForegroundPollInterval; interval > 0 && e.pollCancel == nil {
		ctx, cancel := context.WithCancel(e.ctx)
		e.pollCancel = cancel
		go e.poll(ctx, time.NewTicker(interval))
	}
	e.startWakeupLocked()
}

func (e *Engine) poll(ctx context.Context, ticker *time.Ticker) {
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			// Ticks are expendable. Never queue behind sync work or start
			// the scheduler's background retries for a missed poll.
			select {
			case e.gate <- struct{}{}:
				if e.scanning() {
					<-e.gate
					continue
				}
				// Keep consuming ticks while even this poll is in flight.
				go e.runAcquired(ctx, func(ctx context.Context) error { return e.pull(ctx, false) })
			default:
			}
		}
	}
}

func (e *Engine) startWakeupLocked() {
	if !e.started || !e.foreground || e.wakeupActive || e.opts.Wakeup == nil {
		return
	}
	v, d, ok := LANWakeupTags(e.opts.Keys, e.opts.VaultID, e.opts.Device.DeviceID)
	if ok {
		// LAN is best effort. A denied local-network permission must not
		// prevent CloudKit sync.
		e.wakeupActive = e.opts.Wakeup.Start(v, d, e.NotifyWakeup) == nil
	}
}

func (e *Engine) nudge() {
	e.lifecycle.Lock()
	defer e.lifecycle.Unlock()
	if e.wakeupActive {
		_ = e.opts.Wakeup.Nudge()
	}
}

func (e *Engine) NotifyPlaybackEvent(event string) {
	switch event {
	case PlaybackStart, PlaybackPause:
		e.schedule(wantPush, PlaybackDebounce)
	case PlaybackEpisodeChange, "switch_episode", "episode", PlaybackExit, PlaybackBackground:
		e.schedule(wantPush, 0)
	}
}

func (e *Engine) NotifyQuickChange() { e.schedule(wantPush, QuickChangeDebounce) }
func (e *Engine) NotifyForeground()  { e.NotifyWakeup() }

// NotifyWakeup schedules an immediate incremental pull using the cached manifest.
func (e *Engine) NotifyWakeup() { e.schedule(wantPull, 0) }

func (e *Engine) BeginLibraryScan() { e.mu.Lock(); e.scans++; e.mu.Unlock() }
func (e *Engine) EndLibraryScan() {
	e.mu.Lock()
	if e.scans == 0 {
		e.mu.Unlock()
		return
	}
	e.scans--
	finished := e.scans == 0
	e.mu.Unlock()
	if finished {
		e.NotifyQuickChange()
	}
}

// A single one-shot timer coalesces events. An event during backoff
// joins the outstanding retry.
func (e *Engine) schedule(work scheduledWork, delay time.Duration) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.ctx.Err() != nil {
		return
	}
	s := &e.scheduler
	// An immediate exit must not be postponed by a subsequent pause.
	if work&wantPush != 0 && (s.pending&wantPush == 0 || time.Now().Before(s.pushAt)) {
		s.pushAt = time.Now().Add(delay)
	}
	s.pending |= work
	if s.running || s.timer != nil && s.retries > 0 {
		return
	}
	e.armLocked(s.delay())
}

// A foreground wakeup can run a pull now without shortening the playback
// debounce. The pending upload keeps its original deadline.
func (s *scheduler) delay() time.Duration {
	if s.pending&wantPull != 0 {
		return 0
	}
	return max(time.Until(s.pushAt), 0)
}

func (e *Engine) armLocked(delay time.Duration) {
	s := &e.scheduler
	if s.timer != nil {
		s.timer.Stop()
	}
	s.ticket++
	ticket := s.ticket
	s.timer = time.AfterFunc(delay, func() { e.fire(ticket) })
}

func (e *Engine) fire(ticket uint64) {
	e.mu.Lock()
	s := &e.scheduler
	if e.ctx.Err() != nil || s.ticket != ticket {
		e.mu.Unlock()
		return
	}
	s.timer = nil
	s.running = true
	work := s.pending
	if time.Now().Before(s.pushAt) {
		work &^= wantPush
	}
	s.pending &^= work
	e.mu.Unlock()
	var err error
	switch work {
	case wantPull:
		err = e.PullRemote(e.ctx)
	case wantPush:
		err = e.PushPending(e.ctx)
	case wantPull | wantPush:
		err = e.syncNow(e.ctx, false)
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	s.running = false
	if e.ctx.Err() != nil {
		return
	}
	if err != nil && !errors.Is(err, context.Canceled) {
		s.pending |= work
		e.armLocked(retryDelays[s.retries])
		s.retries = min(s.retries+1, len(retryDelays)-1)
	} else {
		s.retries = 0
		if s.pending != 0 {
			e.armLocked(s.delay())
		}
	}
}
