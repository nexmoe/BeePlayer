package tvcontrol

import (
	"errors"
	"sync"
	"time"
)

const applyTimeout = 10 * time.Second

type pendingApply struct {
	deadline time.Time
	rollback func()
	timer    timer
}

// SafeApplyController runs one reversible setting change at a time.
type SafeApplyController struct {
	operation sync.Mutex
	mu        sync.Mutex
	clock     clock
	pending   *pendingApply
}

func NewSafeApplyController() *SafeApplyController {
	return &SafeApplyController{clock: systemClock{}}
}

// Apply rolls back a pending change, then applies the new one and starts its
// countdown. If apply returns an error, rollback restores the previous value.
// Both callbacks may read RemainingSeconds. Mutating calls are serialized and
// must be made outside callbacks.
func (s *SafeApplyController) Apply(apply func() error, rollback func()) error {
	if apply == nil || rollback == nil {
		return errors.New("safe apply requires apply and rollback callbacks")
	}
	s.operation.Lock()
	defer s.operation.Unlock()
	if previous := s.takePending(nil); previous != nil {
		previous.rollback()
	}
	if err := apply(); err != nil {
		rollback()
		return err
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	pending := &pendingApply{deadline: s.clock.Now().Add(applyTimeout), rollback: rollback}
	s.pending = pending
	pending.timer = s.clock.AfterFunc(applyTimeout, func() {
		s.operation.Lock()
		defer s.operation.Unlock()
		if expired := s.takePending(pending); expired != nil {
			expired.rollback()
		}
	})
	return nil
}

// Confirm keeps a still-pending change and reports whether it was accepted.
func (s *SafeApplyController) Confirm() bool {
	s.operation.Lock()
	defer s.operation.Unlock()
	pending := s.takePending(nil)
	if pending == nil {
		return false
	}
	if !s.clock.Now().Before(pending.deadline) {
		pending.rollback()
		return false
	}
	return true
}

// Cancel rolls back a pending change and reports whether there was one.
func (s *SafeApplyController) Cancel() bool {
	s.operation.Lock()
	defer s.operation.Unlock()
	if pending := s.takePending(nil); pending != nil {
		pending.rollback()
		return true
	}
	return false
}

// RemainingSeconds returns the countdown rounded up, or zero when inactive.
func (s *SafeApplyController) RemainingSeconds() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.pending == nil {
		return 0
	}
	remaining := s.pending.deadline.Sub(s.clock.Now())
	if remaining <= 0 {
		return 0
	}
	return int((remaining-1)/time.Second) + 1
}

func (s *SafeApplyController) takePending(expected *pendingApply) *pendingApply {
	s.mu.Lock()
	defer s.mu.Unlock()
	pending := s.pending
	if pending == nil || (expected != nil && expected != pending) {
		return nil
	}
	s.pending = nil
	pending.timer.Stop()
	return pending
}
