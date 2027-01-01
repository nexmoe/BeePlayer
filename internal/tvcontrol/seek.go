// Package tvcontrol provides interaction state and LAN pairing for the TV UI.
package tvcontrol

import (
	"math"
	"sync"
	"time"
)

type timer interface{ Stop() bool }

type clock interface {
	Now() time.Time
	AfterFunc(time.Duration, func()) timer
}

type systemClock struct{}

func (systemClock) Now() time.Time { return time.Now() }
func (systemClock) AfterFunc(delay time.Duration, callback func()) timer {
	return time.AfterFunc(delay, callback)
}

type SeekDirection int8

const (
	SeekLeft  SeekDirection = -1
	SeekRight SeekDirection = 1
)

const (
	seekStep      = 10
	seekDebounce  = 300 * time.Millisecond
	shuttleDelay  = 400 * time.Millisecond
	shuttlePeriod = 100 * time.Millisecond
)

var shuttleTiers = [...]struct {
	from  time.Duration
	speed int
}{
	{shuttleDelay, 2},
	{time.Second, 5},
	{2 * time.Second, 15},
	{3 * time.Second, 30},
}

// SeekPreview contains an absolute filmstrip timestamp and a signed delta from
// the player's position at the beginning of the gesture. Speed is zero for taps.
type SeekPreview struct {
	PositionSec float64
	DeltaSec    float64
	Speed       int
}

// ProgressiveSeeker coalesces remote taps and previews a shuttle while held.
// Its callbacks run in order and may be called from the timer goroutine.
type ProgressiveSeeker struct {
	mu        sync.Mutex
	clock     clock
	onPreview func(SeekPreview)
	onCommit  func(float64)

	base, target float64
	direction    SeekDirection
	pressedAt    time.Time
	commitAt     time.Time
	timer        timer
	generation   uint64
	updates      []func()
	dispatching  bool
}

func NewProgressiveSeeker(onPreview func(SeekPreview), onCommit func(deltaSec float64)) *ProgressiveSeeker {
	return newProgressiveSeeker(systemClock{}, onPreview, onCommit)
}

func newProgressiveSeeker(clock clock, onPreview func(SeekPreview), onCommit func(float64)) *ProgressiveSeeker {
	return &ProgressiveSeeker{clock: clock, onPreview: onPreview, onCommit: onCommit}
}

// Press begins a gesture at the player's current position, in seconds.
// While held, further presses (including key repeats) are ignored.
func (s *ProgressiveSeeker) Press(direction SeekDirection, positionSec float64) {
	if (direction != SeekLeft && direction != SeekRight) || math.IsNaN(positionSec) || math.IsInf(positionSec, 0) {
		return
	}
	s.mu.Lock()
	if s.direction != 0 {
		s.mu.Unlock()
		return
	}
	now := s.clock.Now()
	if !s.commitAt.IsZero() && !now.Before(s.commitAt) {
		s.commit(s.target)
	}
	if s.commitAt.IsZero() {
		s.base = math.Max(0, positionSec)
		s.target = s.base
	}
	s.commitAt = time.Time{}
	s.direction = direction
	s.pressedAt = now
	s.schedule(shuttleDelay)
	s.unlockAndDispatch()
}

// Release ends the matching direction. A tap contributes ten seconds, and a
// hold immediately commits its final shuttle position as a signed delta.
func (s *ProgressiveSeeker) Release(direction SeekDirection) {
	s.mu.Lock()
	if direction == 0 || s.direction != direction {
		s.mu.Unlock()
		return
	}
	now := s.clock.Now()
	held := now.Sub(s.pressedAt)
	if held < shuttleDelay {
		s.target += float64(direction) * seekStep
		s.preview(math.Max(0, s.target), 0)
		s.commitAt = now.Add(seekDebounce)
		s.schedule(seekDebounce)
	} else {
		position, speed := s.shuttle(held)
		s.preview(position, speed)
		s.commit(position)
		s.stopTimer()
	}
	s.direction = 0
	s.unlockAndDispatch()
}

// Cancel discards any current gesture and pending tap commit.
func (s *ProgressiveSeeker) Cancel() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.stopTimer()
	s.direction = 0
	s.commitAt = time.Time{}
}

func (s *ProgressiveSeeker) schedule(delay time.Duration) {
	s.stopTimer()
	generation := s.generation
	s.timer = s.clock.AfterFunc(delay, func() {
		s.mu.Lock()
		if s.generation != generation {
			s.mu.Unlock()
			return
		}
		now := s.clock.Now()
		if s.direction != 0 {
			position, speed := s.shuttle(now.Sub(s.pressedAt))
			s.preview(position, speed)
			s.schedule(shuttlePeriod)
		} else {
			s.timer = nil
			s.commit(s.target)
		}
		s.unlockAndDispatch()
	})
}

func (s *ProgressiveSeeker) stopTimer() {
	s.generation++
	if s.timer != nil {
		s.timer.Stop()
		s.timer = nil
	}
}

func (s *ProgressiveSeeker) shuttle(held time.Duration) (position float64, speed int) {
	var distance float64
	for i, tier := range shuttleTiers {
		if held < tier.from {
			break
		}
		end := held
		if i+1 < len(shuttleTiers) {
			end = min(end, shuttleTiers[i+1].from)
		}
		speed = tier.speed
		distance += (end - tier.from).Seconds() * float64(speed)
	}
	return math.Max(0, math.Max(0, s.target)+float64(s.direction)*distance), speed
}

func (s *ProgressiveSeeker) preview(position float64, speed int) {
	if s.onPreview != nil {
		preview := SeekPreview{PositionSec: position, DeltaSec: position - s.base, Speed: speed}
		s.updates = append(s.updates, func() { s.onPreview(preview) })
	}
}

func (s *ProgressiveSeeker) commit(position float64) {
	s.commitAt = time.Time{}
	if delta := math.Max(0, position) - s.base; delta != 0 && s.onCommit != nil {
		s.updates = append(s.updates, func() { s.onCommit(delta) })
	}
}

func (s *ProgressiveSeeker) unlockAndDispatch() {
	if s.dispatching {
		s.mu.Unlock()
		return
	}
	s.dispatching = true
	for len(s.updates) > 0 {
		updates := s.updates
		s.updates = nil
		s.mu.Unlock()
		for _, update := range updates {
			update()
		}
		s.mu.Lock()
	}
	s.dispatching = false
	s.mu.Unlock()
}
