package config

import "math"

// SpeedStep is the bounded increment shared by the player and its controls.
func SpeedStep(cfg *Store) float64 {
	if cfg == nil {
		return 0.1
	}
	return max(0.01, min(2, cfg.Float(KeySpeedStep)))
}

// ArrowHoldSpeedForward returns the bounded fast-forward speed used while holding Right Arrow.
func ArrowHoldSpeedForward(cfg *Store) float64 {
	if cfg != nil {
		if v := cfg.Float(KeyArrowHoldSpeedForward); v > 0 && !math.IsNaN(v) && !math.IsInf(v, 0) {
			return max(1.0, min(16.0, v))
		}
	}
	return readValue[float64](nil, KeyArrowHoldSpeedForward)
}

// ArrowHoldSpeedBackward returns the bounded slow-motion speed used while holding Left Arrow.
func ArrowHoldSpeedBackward(cfg *Store) float64 {
	if cfg != nil {
		if v := cfg.Float(KeyArrowHoldSpeedBackward); v > 0 && !math.IsNaN(v) && !math.IsInf(v, 0) {
			return max(0.1, min(1.0, v))
		}
	}
	return readValue[float64](nil, KeyArrowHoldSpeedBackward)
}

// SeekStep uses the default if a saved interval is invalid.
func SeekStep(cfg *Store, key Key) float64 {
	if cfg != nil {
		if seconds := cfg.Float(key); seconds > 0 && !math.IsInf(seconds, 0) {
			return seconds
		}
	}
	return readValue[float64](nil, key)
}
