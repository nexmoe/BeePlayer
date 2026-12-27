package mpv

import (
	"math"
	"strconv"
	"strings"
)

const (
	maxMeterChannels = 32 // width of a channel mask
	// AudioMeterFloor represents silence and missing samples, including
	// FFmpeg's "-inf". Keep snapshots finite for JSON and display code.
	AudioMeterFloor = -144.0
)

type AudioMeterChannel struct {
	Label                           string
	PeakDBFS, RMSDBFS               float64
	AboveMinus12, AboveMinus6, Clip bool
}

type AudioMeterFrame struct {
	Channels                      []AudioMeterChannel
	MomentaryLUFS, IntegratedLUFS float64
}

// BuildAudioMeterFilter preserves the input layout. ebur128 produces 100 ms
// frames, then astats measures each of those frames without accumulating
// peaks forever. Both sets of tags appear in af-metadata/bee-ameter.
// Place this filter before the monitor downmix.
func BuildAudioMeterFilter(channels int) string {
	if channels < 1 || channels > maxMeterChannels {
		return ""
	}
	return "@bee-ameter:lavfi=[ebur128=metadata=1,astats=metadata=1:reset=1:measure_perchannel=Peak_level+RMS_level:measure_overall=none]"
}

// ParseAudioMeterFrame accepts af-metadata/astats and af-metadata/ebur128
// node maps. For the combined filter pass its map as astats and nil as ebur128.
func ParseAudioMeterFrame(channels int, astats, ebur128 map[string]any) AudioMeterFrame {
	if ebur128 == nil {
		ebur128 = astats
	}
	frame := AudioMeterFrame{
		MomentaryLUFS:  meterLevel(ebur128["lavfi.r128.M"]),
		IntegratedLUFS: meterLevel(ebur128["lavfi.r128.I"]),
	}
	if channels < 1 || channels > maxMeterChannels {
		return frame
	}
	labels := [...]string{"L", "R", "C", "LFE", "Ls", "Rs"}
	frame.Channels = make([]AudioMeterChannel, channels)
	for i := range frame.Channels {
		index := strconv.Itoa(i + 1)
		label := "Ch" + index
		if i < len(labels) {
			label = labels[i]
		}
		prefix := "lavfi.astats." + index + "."
		peak := meterLevel(astats[prefix+"Peak_level"])
		frame.Channels[i] = AudioMeterChannel{
			Label: label, PeakDBFS: peak, RMSDBFS: meterLevel(astats[prefix+"RMS_level"]),
			AboveMinus12: peak >= -12, AboveMinus6: peak >= -6, Clip: peak >= 0,
		}
	}
	return frame
}

func meterLevel(value any) float64 {
	var level float64
	switch v := value.(type) {
	case string:
		n, err := strconv.ParseFloat(strings.TrimSpace(v), 64)
		if err != nil {
			return AudioMeterFloor
		}
		level = n
	case float64:
		level = v
	case int64:
		level = float64(v)
	case int:
		level = float64(v)
	default:
		return AudioMeterFloor
	}
	if math.IsNaN(level) || math.IsInf(level, 0) {
		return AudioMeterFloor
	}
	return max(AudioMeterFloor, level)
}
