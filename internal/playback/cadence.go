package playback

import (
	"math"
	"time"
)

// Rate removes timing noise without merging integer and NTSC rates.
func Rate(fps float64) float64 {
	if !(fps > 0 && fps <= 1000) {
		return 0
	}
	for _, rate := range []float64{23.976, 24, 25, 29.97, 30, 47.952, 48, 50, 59.94, 60, 100, 119.88, 120} {
		if math.Abs(rate-fps) < .008 {
			return rate
		}
	}
	return math.Round(fps*1000) / 1000
}

// Cadence accepts a correction after three observations spanning at least
// two seconds. A seek, pause or buffering gap invalidates pending evidence.
type Cadence struct {
	source, stable, candidate float64
	count                     int
	since                     time.Time
}

func (c *Cadence) Observe(now time.Time, source, measured float64, running bool) float64 {
	source, measured = Rate(source), Rate(measured)
	if c.source != source {
		*c = Cadence{source: source, stable: source}
	}
	if !running || measured == 0 || measured == c.stable {
		c.count = 0
		return c.stable
	}
	if measured != c.candidate || c.count == 0 {
		c.since = now
		c.candidate = measured
		c.count = 0
	}
	c.count++
	if c.count >= 3 && now.Sub(c.since) >= 2*time.Second {
		c.stable = c.candidate
		c.count = 0
	}
	return c.stable
}

// RateMatches permits exact integer repetition, for example 24 fps at 120 Hz.
func RateMatches(refresh, fps float64) bool {
	refresh, fps = Rate(refresh), Rate(fps)
	if refresh == 0 || fps == 0 {
		return false
	}
	n := math.Round(refresh / fps)
	return n >= 1 && math.Abs(refresh-n*fps) < .01
}
