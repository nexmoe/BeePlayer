package playback

import (
	"math"
	"time"
)

type Action uint8

const (
	Continue Action = iota
	Retry
	Fallback
)

// Frame is an independent renderer serial. Elapsed media time or a dropped
// frame counter alone cannot prove whether the user has received a picture.
type Sample struct {
	At              time.Time
	Position, Speed float64
	Frame           uint64
	Running         bool
}

type Recovery struct {
	previous           Sample
	healthy, stalled   time.Duration
	attempts           int
	retried, exhausted bool
}

func (r *Recovery) Observe(s Sample) Action {
	prev := r.previous
	r.previous = s
	elapsed, advance := s.At.Sub(prev.At), s.Position-prev.Position
	if r.exhausted || !s.Running || !prev.Running || s.Frame == 0 || prev.Frame == 0 ||
		elapsed <= 0 || elapsed > 3*time.Second || !(advance > 0) || s.Speed <= 0 ||
		math.Abs(advance-s.Speed*elapsed.Seconds()) > math.Max(.45, elapsed.Seconds()*s.Speed*.4) {
		r.healthy, r.stalled = 0, 0
		return Continue
	}
	if s.Frame != prev.Frame {
		r.stalled = 0
		r.healthy += elapsed
		if r.healthy >= 3*time.Second {
			r.retried = false
		}
		return Continue
	}
	r.healthy = 0
	r.stalled += elapsed
	if r.stalled < 3*time.Second {
		return Continue
	}
	r.stalled = 0
	if r.retried || r.attempts >= 3 {
		r.exhausted = true
		return Fallback
	}
	r.retried = true
	r.attempts++
	return Retry
}

// ChangeTrack resets only the consecutive stall window. Switching back and
// forth between angles must not replenish the current file's retry budget.
func (r *Recovery) ChangeTrack() { *r = Recovery{attempts: r.attempts} }
