package config

import (
	"bytes"
	"encoding/json"
	"maps"
	"math"
)

// AudioEQPreset pairs a preset name with its ten band gains in dB.
type AudioEQPreset struct {
	Name  string
	Gains [10]float64
}

var AudioEQPresets = []AudioEQPreset{
	{Name: "Flat", Gains: [10]float64{}},
	{Name: "Rock", Gains: [10]float64{5, 4, 3, 1.5, -0.5, -1, 0.5, 2.5, 3.5, 4.5}},
	{Name: "Pop", Gains: [10]float64{-1.5, -1, 0, 2, 4, 4, 2, 0, -1, -1.5}},
	{Name: "Classical", Gains: [10]float64{4.75, 3.75, 3, 2.5, -1.5, -1.5, 0, 2.25, 3.25, 3.75}},
	{Name: "Jazz", Gains: [10]float64{4, 3, 1.5, 2.25, -1.5, -1.5, 0, 1.5, 3, 3.75}},
	{Name: "Bass Boost", Gains: [10]float64{5.5, 4.25, 3.5, 2.5, 1.25, 0, 0, 0, 0, 0}},
	{Name: "Vocal", Gains: [10]float64{-1.5, -3, -3, 1.5, 3.75, 3.75, 3, 1.5, 0, -1.5}},
}

var AudioEQFreqLabels = [10]string{"32", "64", "125", "250", "500", "1k", "2k", "4k", "8k", "16k"}

var VideoAspectPresets = []string{"Default", "4:3", "16:9", "16:10", "21:9", "5:4"}
var VideoCropPresets = []string{"None", "4:3", "16:9", "16:10", "21:9", "5:4"}
var VideoRotationAngles = []int{0, 90, 180, 270}

// ReadAudioEQGains returns ten clamped gains from the stored JSON array.
func ReadAudioEQGains(cfg *Store) [10]float64 {
	return clampAudioEQGains(readValue[[10]float64](cfg, KeyAudioEQGains))
}

// WriteAudioEQ saves the preset and gains together before notifying listeners.
func WriteAudioEQ(cfg *Store, preset string, gains [10]float64) error {
	nameJSON, err := json.Marshal(preset)
	if err != nil {
		return err
	}
	gainsJSON, err := json.Marshal(clampAudioEQGains(gains))
	if err != nil {
		return err
	}
	return cfg.commit(func(old map[Key]json.RawMessage) (map[Key]json.RawMessage, []Key) {
		if bytes.Equal(old[KeyAudioEQPreset], nameJSON) && bytes.Equal(old[KeyAudioEQGains], gainsJSON) {
			return old, nil
		}
		next := maps.Clone(old)
		if next == nil {
			next = make(map[Key]json.RawMessage)
		}
		next[KeyAudioEQPreset] = nameJSON
		next[KeyAudioEQGains] = gainsJSON
		return next, []Key{KeyAudioEQPreset, KeyAudioEQGains}
	})
}

func clampAudioEQGains(gains [10]float64) [10]float64 {
	for i, gain := range gains {
		if math.IsNaN(gain) {
			gain = 0
		}
		gains[i] = min(12, max(-12, gain))
	}
	return gains
}
