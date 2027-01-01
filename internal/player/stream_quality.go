package player

import (
	"errors"
	"math"
	"strings"
	"time"

	"github.com/nexmoe/BeePlayer/internal/hls"
	"github.com/nexmoe/BeePlayer/internal/model"
)

// StreamQuality is tied to one file generation. No URL, playlist path or
// credentials are exposed through this snapshot or the MCP diagnostic tools.
type StreamQuality struct {
	Route            string  `json:"route,omitempty"`
	Alternatives     int64   `json:"alternatives"`
	Switches         int64   `json:"sourceSwitches"`
	TTFBMillis       int64   `json:"ttfbMs"`
	StartupMillis    int64   `json:"startupMs"`
	Active           int64   `json:"requests"`
	Target           int64   `json:"targetRequests"`
	Retries          int64   `json:"retries"`
	ABRSwitches      int64   `json:"qualitySwitches"`
	Bitrate          int64   `json:"variantBitrate"`
	MediaBitrate     int64   `json:"estimatedBitrate"`
	CacheHits        int64   `json:"segmentHits"`
	BytesLimit       int64   `json:"testLimitBytesPerSecond"`
	MemoryBytes      int64   `json:"memoryBytes"`
	DiskBytes        int64   `json:"diskBytes"`
	Consumption      int64   `json:"consumptionBytesPerSecond"`
	Ratio            float64 `json:"throughputRatio"`
	DepletionSeconds float64 `json:"depletionSeconds,omitempty"`
	AtRisk           bool    `json:"atRisk"`
	TargetSeconds    int     `json:"targetSeconds"`
	Recovery         float64 `json:"recoverySeconds"`
	Stalls           int     `json:"stalls"`
	StallSeconds     float64 `json:"stallSeconds"`
	DroppedPercent   float64 `json:"droppedPercent"`
	Cause            string  `json:"diagnosis"`
	NextEpisode      string  `json:"nextEpisode,omitempty"`
}

type qualityMeter struct {
	last                                       time.Time
	prevPosition, prevBuffer, rate, totalStall float64
	frames                                     float64
	dropped, lastDropped                       int64
	flowing, buffering                         bool
	stalls, declining                          int
}

// Estimate consumption at the actual playback speed. Use a smoothed aggregate
// upstream rate, not loopback bursts. Full/idle caches and seeks are not outages.
func (m *qualityMeter) observe(s *Snapshot, now time.Time) {
	q := &s.Quality
	q.AtRisk, q.DepletionSeconds, q.Ratio = false, 0, 0
	q.Cause = "healthy"
	dt, delta := now.Sub(m.last).Seconds(), s.Position-m.prevPosition
	speed := s.Speed
	if speed <= 0 || math.IsNaN(speed) || math.IsInf(speed, 0) {
		speed = 1
	}
	continuous := !m.last.IsZero() && dt > 0 && dt <= 5 && delta >= -.1 && delta <= math.Max(5, speed*dt+2)
	active := s.State == model.StatePlaying && !s.Seeking
	stalled := active && continuous && m.flowing && s.PausedForCache
	if continuous && m.buffering {
		m.totalStall += dt
	}
	if stalled && !m.buffering {
		m.stalls++
	}
	q.Stalls, q.StallSeconds = m.stalls, math.Round(m.totalStall*10)/10
	if active && continuous && delta > 0 && !stalled {
		m.frames += delta * max(s.FPS, s.EstimatedFPS)
		m.dropped += max(0, s.DroppedFrames-m.lastDropped)
	}
	if m.frames > 0 {
		q.DroppedPercent = math.Min(100, 100*float64(m.dropped)/m.frames)
	}
	bits := max(0, s.VideoBitrate) + max(0, s.AudioBitrate)
	if q.MediaBitrate > 0 {
		// When paused, mpv may expose only the audio track or no track
		// bitrate at all. The segment rate includes all multiplexed tracks.
		bits = q.MediaBitrate
	} else if bits == 0 {
		bits = q.Bitrate
	}
	// A manifest's file size belongs to its playlist, not its video.
	if bits == 0 && q.Target == 0 && !s.Live && !strings.Contains(s.FileFormat, "hls") && !strings.Contains(s.FileFormat, "dash") && s.FileSize > 0 && s.Duration > 0 {
		bits = int64(8 * float64(s.FileSize) / s.Duration)
	}
	q.Consumption = int64(float64(bits) * speed / 8)
	rate := float64(max(0, s.CacheSpeed))
	if !continuous || !m.flowing || m.rate == 0 {
		m.rate = rate
	} else {
		m.rate = .65*m.rate + .35*rate
	}
	if q.Consumption > 0 {
		q.Ratio = m.rate / float64(q.Consumption)
	}
	remaining := s.Duration - s.Position
	falling := continuous && active && m.flowing && !s.PausedForCache && s.CacheDuration > 0 && s.CacheDuration < m.prevBuffer-.05 && (s.Duration <= 0 || remaining > s.CacheDuration+2)
	if falling && (bits == 0 || q.Ratio < 1) {
		m.declining++
	} else {
		m.declining = 0
	}
	if m.declining >= 3 {
		drain := speed * (1 - q.Ratio)
		if bits == 0 {
			drain = (m.prevBuffer - s.CacheDuration) / dt
		}
		if drain > .01 {
			q.DepletionSeconds = math.Round(s.CacheDuration/drain*10) / 10
			q.AtRisk = q.DepletionSeconds <= 30
		}
	}
	switch {
	case !active:
		q.Cause = "inactive"
	case stalled:
		q.Cause = "buffering"
	case q.AtRisk:
		q.Cause = "underflow-risk"
	case continuous && s.DroppedFrames-m.lastDropped >= 3 && s.CacheDuration > 3:
		q.Cause = "frame-drops"
	case continuous && math.Abs(s.AVSync) > .15:
		q.Cause = "av-sync"
	}
	m.buffering = stalled
	m.flowing = active && (stalled || !s.PausedForCache && s.Position > 0)
	m.prevPosition, m.prevBuffer, m.lastDropped, m.last = s.Position, s.CacheDuration, s.DroppedFrames, now
}

func (h *hlsPlayback) activeSession() *hls.Session {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.session
}

// Limit only an already active HLS session, never the whole application.
func (c *Core) LimitStream(kib float64) error {
	if kib < 0 || kib > 1048576 || math.Trunc(kib) != kib {
		return errors.New("expected an integer KiB/s between 0 and 1048576")
	}
	session := c.hls.activeSession()
	if session == nil {
		return errors.New("no active HLS prefetch session")
	}
	session.LimitNetwork(int64(kib) * 1024)
	return nil
}
func (c *Core) StreamLimit() int64 {
	if s := c.hls.activeSession(); s != nil {
		return s.NetworkLimit()
	}
	return 0
}

func (c *Core) measureStream(m *qualityMeter, s *Snapshot, cache networkCache) {
	q := &s.Quality
	q.MemoryBytes, q.DiskBytes = max(0, cache.bytes-cache.disk), cache.disk
	q.StartupMillis = c.startupMillis.Load()
	if session := c.hls.activeSession(); session != nil {
		session.Update(s.CacheDuration, s.Speed, s.State == model.StatePaused)
		stats := session.Stats()
		q.Active, q.Target, q.Retries = stats.Active, stats.Target, stats.Retries
		q.ABRSwitches, q.Bitrate, q.CacheHits = stats.Switches, stats.Bitrate, stats.CacheHits
		q.TTFBMillis = stats.TTFBMillis
		q.MediaBitrate = stats.MediaBitrate
		q.BytesLimit = session.NetworkLimit()
	}
	m.observe(s, time.Now())
	r := c.updateSources(*s, q.AtRisk)
	if !strings.ContainsAny(r.Label, "/:?@=\\\r\n") {
		q.Route = r.Label
	}
	q.Alternatives, q.Switches = r.Alternatives, r.Switches
	if q.TTFBMillis <= 0 {
		q.TTFBMillis = r.TTFBMillis
	}
	q.NextEpisode = c.episodePreloadState()
}
