package diagnostics

import (
	"math"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/nexmoe/BeePlayer/internal/logger"
)

// FramePacer records Frame call durations, not intervals between video frames.
// Its zero value is ready for use. Only Snapshot sorts, on a private copy.
type FramePacer struct {
	window                    [256]atomic.Int64
	total, slow, jank, severe atomic.Uint64
	maximum                   atomic.Int64
	recentJank                [3]atomic.Int64
	lastWarn                  atomic.Int64
}

type FramePacerSnapshot struct {
	TotalFrames  uint64        `json:"total_frames"`
	SlowFrames   uint64        `json:"slow_frames"`
	JankFrames   uint64        `json:"jank_frames"`
	SevereStalls uint64        `json:"severe_stalls"`
	P50          time.Duration `json:"p50_ns"`
	P95          time.Duration `json:"p95_ns"`
	P99          time.Duration `json:"p99_ns"`
	Max          time.Duration `json:"max_ns"`
}

func NewFramePacer() *FramePacer { return &FramePacer{} }

func (p *FramePacer) Record(d time.Duration) {
	if d < 0 {
		return
	}
	n := p.total.Add(1)
	p.window[(n-1)%uint64(len(p.window))].Store(int64(d))
	for old := p.maximum.Load(); int64(d) > old; old = p.maximum.Load() {
		if p.maximum.CompareAndSwap(old, int64(d)) {
			break
		}
	}
	if d <= 16700*time.Microsecond {
		return
	}
	p.slow.Add(1)
	if d <= 33300*time.Microsecond {
		return
	}
	p.recordJank(d)
}

func (p *FramePacer) recordJank(d time.Duration) {
	jank := p.jank.Add(1)
	severe := d > 100*time.Millisecond
	if severe {
		p.severe.Add(1)
	}
	now := time.Now().UnixNano()
	p.recentJank[(jank-1)%3].Store(now)
	// Warn on three janky calls in one second or a single severe stall.
	if !severe && (jank < 3 || now-p.recentJank[jank%3].Load() > int64(time.Second)) {
		return
	}
	last := p.lastWarn.Load()
	if (last != 0 && now >= last && now-last < int64(10*time.Second)) || !p.lastWarn.CompareAndSwap(last, now) {
		return
	}
	logger.Event(logger.General, logger.LevelWarning, "render.jank_burst",
		logger.Field{Key: "duration_ms", Value: d.Milliseconds()}, logger.Field{Key: "jank_frames", Value: jank}, logger.Field{Key: "total_frames", Value: p.total.Load()})
}

// Snapshot is a best-effort observation concurrent with Frame calls. The
// percentiles use nearest ranks from the last 256 calls, Max is lifetime.
func (p *FramePacer) Snapshot() FramePacerSnapshot {
	if p == nil {
		return FramePacerSnapshot{}
	}
	s := FramePacerSnapshot{TotalFrames: p.total.Load(), SlowFrames: p.slow.Load(), JankFrames: p.jank.Load(), SevereStalls: p.severe.Load(), Max: time.Duration(p.maximum.Load())}
	if s.TotalFrames == 0 {
		return s
	}
	var window [256]time.Duration
	n := int(min(s.TotalFrames, uint64(len(window))))
	for i := range n {
		window[i] = time.Duration(p.window[i].Load())
	}
	slices.Sort(window[:n])
	s.P50 = window[(n*50-1)/100]
	s.P95 = window[(n*95-1)/100]
	s.P99 = window[(n*99-1)/100]
	return s
}

// PlaybackSample uses mpv's units (seconds for AVSync and CacheDuration).
type PlaybackSample struct {
 State string `json:"-"` // exported once on PlayerSnapshot
	DroppedFrames        int64   `json:"dropped_frames"`
	DecoderDroppedFrames int64   `json:"decoder_dropped_frames"`
	VODelayedFrames      int64   `json:"vo_delayed_frames"`
	AVSync               float64 `json:"avsync_s"`
	EstimatedFPS         float64 `json:"estimated_fps"`
	ContainerFPS         float64 `json:"container_fps"`
	PausedForCache       bool    `json:"paused_for_cache"`
	CacheDuration        float64 `json:"cache_s"`
	HWDec                string  `json:"hwdec"`
	HWDecCurrent         string  `json:"hwdec_current"`
	VideoCodec           string  `json:"video_codec"`
	Resolution           string  `json:"resolution"`
	HDRFormat            string  `json:"hdr_format"`
	Network              bool    `json:"network"`
	Inactive             bool    `json:"inactive"`
}

func finite(v float64) float64 {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return 0
	}
	return v
}

func (s PlaybackSample) clean() PlaybackSample {
	s.State = Redact(s.State)
 s.AVSync = finite(s.AVSync)
	s.EstimatedFPS = finite(s.EstimatedFPS)
	s.ContainerFPS = finite(s.ContainerFPS)
	s.CacheDuration = finite(s.CacheDuration)
	s.HWDec = Redact(s.HWDec)
	s.HWDecCurrent = Redact(s.HWDecCurrent)
	s.VideoCodec = Redact(s.VideoCodec)
	s.Resolution = Redact(s.Resolution)
	s.HDRFormat = Redact(s.HDRFormat)
	return s
}

type PlaybackHealthSnapshot struct {
	PlaybackSample
	At           time.Time `json:"at"`
	DropDelta    int64     `json:"dropped_5s"`
	DecoderDelta int64     `json:"decoder_dropped_5s"`
	DelayedDelta int64     `json:"vo_delayed_5s"`
}

type dropDelta struct {
	at                        time.Time
	dropped, decoder, delayed int64
}

// One tracker per playback worker. Publication is independent of the mpv
// controller so collecting a dump never makes a native property call.
type PlaybackHealthTracker struct {
	player          int
	mu              sync.RWMutex
	current         PlaybackHealthSnapshot
	window          [8]dropDelta
	cursor          int
	drift, fallback int
	lowBuffer       bool
	last            [4]time.Time
}

func NewPlaybackHealthTracker(player int) *PlaybackHealthTracker {
	return &PlaybackHealthTracker{player: player}
}

func (h *PlaybackHealthTracker) Snapshot() PlaybackHealthSnapshot {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return h.current
}

var livePlayback sync.Map

// TrackPlayback binds a worker to a player identity, not its reusable number.
// A cancelled worker must not unregister a more recent media generation.
func TrackPlayback(owner any, h *PlaybackHealthTracker) func() {
	livePlayback.Store(owner, h)
	return func() { livePlayback.CompareAndDelete(owner, h) }
}

func PlaybackFor(owner any) PlaybackHealthSnapshot {
	if h, ok := livePlayback.Load(owner); ok {
		return h.(*PlaybackHealthTracker).Snapshot()
	}
	return PlaybackHealthSnapshot{}
}

func delta(prev, current int64) int64 {
	if prev < 0 || current < prev {
		return 0
	}
	return current - prev
}

func hardware(s string) bool {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "", "no", "none", "off", "false", "0", "software":
		return false
	}
	return true
}

const (
	drops = iota
	drift
	rebuffer
	fallback
)

func (h *PlaybackHealthTracker) update(now time.Time, s PlaybackSample) (PlaybackHealthSnapshot, [4]bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	prev := h.current
	next := PlaybackHealthSnapshot{PlaybackSample: s, At: now}
	continuous := !prev.At.IsZero() && !now.Before(prev.At) && now.Sub(prev.At) <= 5*time.Second
	reset := s.DroppedFrames < prev.DroppedFrames || s.DecoderDroppedFrames < prev.DecoderDroppedFrames || s.VODelayedFrames < prev.VODelayedFrames
 if !continuous || reset || s.Inactive || prev.Inactive {
		h.window = [8]dropDelta{}
		h.drift, h.fallback = 0, 0
		h.lowBuffer = false
	} else {
		h.window[h.cursor] = dropDelta{now, delta(prev.DroppedFrames, s.DroppedFrames), delta(prev.DecoderDroppedFrames, s.DecoderDroppedFrames), delta(prev.VODelayedFrames, s.VODelayedFrames)}
		h.cursor = (h.cursor + 1) % len(h.window)
		for _, d := range h.window {
			if now.Sub(d.at) < 5*time.Second {
				next.DropDelta += d.dropped
				next.DecoderDelta += d.decoder
				next.DelayedDelta += d.delayed
			}
		}
	}
	if !s.Inactive && !s.PausedForCache && math.Abs(s.AVSync) >= 0.080 {
		h.drift++
	} else {
		h.drift = 0
	}
	if !s.Inactive && s.VideoCodec != "" && hardware(s.HWDec) && !hardware(s.HWDecCurrent) {
		h.fallback++
	} else {
		h.fallback = 0
	}
	// Only consider falling network cache after a healthy observation. Empty
	// cache is normal for local files, unbuffered playback and media startup.
	low := s.Network && !s.Inactive && !prev.Inactive && continuous && s.CacheDuration >= 0 && s.CacheDuration < 0.25 && (prev.CacheDuration >= 0.25 || h.lowBuffer)
	warnings := [4]bool{
		drops:    next.DropDelta+next.DecoderDelta+next.DelayedDelta >= 5,
		drift:    h.drift >= 2,
		rebuffer: (s.PausedForCache && !prev.PausedForCache) || (low && !h.lowBuffer),
		fallback: h.fallback == 2,
	}
	h.lowBuffer = low
	for i, emit := range warnings {
		if !emit {
			continue
		}
		if !h.last[i].IsZero() && now.Sub(h.last[i]) < 15*time.Second {
			warnings[i] = false
			continue
		}
		h.last[i] = now
	}
	h.current = next
	return next, warnings
}

// Observe accepts one sample per second. Log outside the lock so a subscriber
// can safely collect a fresh report in response to an anomaly.
func (h *PlaybackHealthTracker) Observe(now time.Time, s PlaybackSample) {
	next, warnings := h.update(now, s.clean())
	for i, emit := range warnings {
		if !emit {
			continue
		}
		name := [4]string{"playback.drop_burst", "playback.avsync_drift", "playback.rebuffer", "playback.hwdec_fallback"}[i]
		logger.Event(logger.General, logger.LevelWarning, name,
			logger.Field{Key: "player", Value: h.player}, logger.Field{Key: "dropped_5s", Value: next.DropDelta},
			logger.Field{Key: "decoder_dropped_5s", Value: next.DecoderDelta}, logger.Field{Key: "vo_delayed_5s", Value: next.DelayedDelta},
			logger.Field{Key: "avsync_ms", Value: next.AVSync * 1000}, logger.Field{Key: "fps", Value: next.EstimatedFPS},
			logger.Field{Key: "container_fps", Value: next.ContainerFPS}, logger.Field{Key: "cache_s", Value: next.CacheDuration},
			logger.Field{Key: "paused_for_cache", Value: next.PausedForCache}, logger.Field{Key: "hwdec", Value: next.HWDec},
			logger.Field{Key: "hwdec_current", Value: next.HWDecCurrent}, logger.Field{Key: "codec", Value: next.VideoCodec},
			logger.Field{Key: "resolution", Value: next.Resolution}, logger.Field{Key: "hdr", Value: next.HDRFormat})
	}
}
