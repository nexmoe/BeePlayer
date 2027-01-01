package hls

import (
	"context"
	"math"
	"net/http"
	"strconv"
	"sync/atomic"
	"time"
)

// Stats is one stream's origin traffic. Target counts the demand slot plus
// the allowed lookahead, not extra copies of the loopback player's reads.
type Stats struct {
	Active, Target, Retries, Switches, TTFBMillis, Bitrate, MediaBitrate, CacheHits int64
}

// schedule is protected by Session.mu except counters touched by HTTP bodies.
type schedule struct {
	active, retries, ttfb, cacheHits atomic.Int64
	buffer, speed, bps               float64
	level, good, target              int
	cap, okStreak                    int
	switches, bitrate, mediaBitrate  int64
	cooldown                         time.Time
	paused, falling                  bool
}

func (s *Session) Stats() Stats {
	s.mu.Lock()
	defer s.mu.Unlock()
	f := &s.flow
	return Stats{Active: f.active.Load(), Target: int64(f.target), Retries: f.retries.Load(),
		Switches: f.switches, TTFBMillis: f.ttfb.Load(), Bitrate: f.bitrate, MediaBitrate: f.mediaBitrate, CacheHits: f.cacheHits.Load()}
}

// Update receives media seconds ahead, the playback multiplier and the user's
// pause state. The foreground always retains one slot. Shrinking the window
// cancels the most distant transfers before the player needs the next segment.
func (s *Session) Update(bufferSeconds, speed float64, paused bool) {
	if s.opts.DisablePrefetch {
		return
	}
	if speed <= 0 || math.IsNaN(speed) || math.IsInf(speed, 0) {
		speed = 1
	}
	if bufferSeconds < 0 || math.IsNaN(bufferSeconds) || math.IsInf(bufferSeconds, 0) {
		bufferSeconds = 0
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	f := &s.flow
	f.falling = bufferSeconds+0.25 < f.buffer && !paused
	f.buffer, f.speed, f.paused = bufferSeconds, speed, paused
	runway := bufferSeconds / speed
	target := 4
	switch {
	case time.Now().Before(f.cooldown):
		target = 1
	case paused:
		target = maxConcurrent
	case runway >= 120:
		target = 2
	case runway >= 45:
		target = 3
	case runway < 8 && f.falling:
		target = maxConcurrent
	case runway < 20 && speed > 1:
		target = 5
	}
	if f.cap > 0 && target > f.cap {
		target = f.cap
	}
	if f.target != target {
		f.target = target
		if s.current != nil {
			s.planLocked()
		}
	}
}

func retryDelay(retry string, fallback time.Duration) time.Duration {
	if seconds, err := strconv.ParseInt(retry, 10, 32); err == nil && seconds > 0 {
		return time.Duration(seconds) * time.Second
	}
	if at, err := http.ParseTime(retry); err == nil && time.Until(at) > 0 {
		return time.Until(at)
	}
	return fallback
}

// Do not amplify a 429 with more speculative downloads or mirror races.
// Retry-After may contain either seconds or an HTTP date.
func (s *Session) backoff(retry string) {
	delay := retryDelay(retry, 3*time.Second)
	s.mu.Lock()
	defer s.mu.Unlock()
	f := &s.flow
	if until := time.Now().Add(delay); f.cooldown.Before(until) {
		f.cooldown = until
	}
	f.target = 1
	s.cancelPendingLocked()
}

// Origin 5xx responses on HLS CDNs often reflect per-client concurrency limits.
// Pause speculation briefly and halve the concurrency cap. Give foreground
// retries priority over unfinished prefetches.
func (s *Session) serverError(ctx context.Context, retry string, failed *download) {
	delay := retryDelay(retry, 4*time.Second)
	s.mu.Lock()
	defer s.mu.Unlock()
	if ctx.Err() != nil {
		return
	}
	f := &s.flow
	if until := time.Now().Add(delay); f.cooldown.Before(until) {
		f.cooldown = until
	}
	if f.cap <= 0 || f.cap > maxConcurrent {
		f.cap = maxConcurrent
	}
	if f.cap > 1 {
		f.cap = max(1, f.cap/2)
	}
	f.okStreak = 0
	f.target = 1
	s.cancelExcessPendingLocked(failed)
}

// Estimate the aggregate wire rate over a complete transfer (including
// simultaneous segments). Cached bytes and idle periods must not count.
func (s *Session) measured(start time.Time, before int64) {
	elapsed := time.Since(start).Seconds()
	bps := 8 * float64(s.input.Load()-before) / elapsed
	if elapsed <= 0 || bps <= 0 {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	f := &s.flow
	if f.bps == 0 || bps < f.bps {
		f.bps = bps
	} else {
		f.bps += 0.25 * (bps - f.bps)
	}
	if f.bitrate > 0 && f.bps > float64(f.bitrate)*f.speed*1.5 {
		f.good++
	} else {
		f.good = 0
	}
	if f.cap > 0 && f.cap < maxConcurrent && !time.Now().Before(f.cooldown) {
		f.okStreak++
		if f.okStreak >= 6 {
			f.cap++
			f.okStreak = 0
		}
	}
}

// Account only for complete media segments handed to the demuxer. The
// playlist byte length, keys, initialization data, request retries and
// speculative downloads never contribute to this consumption estimate.
func (s *Session) delivered(p *playlist, i int, size int64) {
	d := p.durations[i]
	if d <= 0 || size <= 0 {
		return
	}
	raw := int64(8 * float64(size) / d)
	if raw <= 0 || raw > 1<<40 {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	f := &s.flow
	if f.mediaBitrate == 0 {
		f.mediaBitrate = raw
	} else {
		f.mediaBitrate = (3*f.mediaBitrate + raw) / 4
	}
}
