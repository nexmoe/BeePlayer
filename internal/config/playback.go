package config

import "math"

// SpeedStep is the bounded increment shared by the player and its controls.
func SpeedStep(cfg *Store) float64 {
	if cfg == nil {
		return 0.1
	}
	return max(0.01, min(2, cfg.Float(KeySpeedStep)))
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
