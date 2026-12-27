package mpv

import (
	"math"
	"strings"
	"testing"
)

func TestAudioMeterFrame(t *testing.T) {
	stats := map[string]any{
		"lavfi.astats.1.Peak_level": "-12.0", "lavfi.astats.1.RMS_level": " -18.25 ",
		"lavfi.astats.2.Peak_level": float64(-6), "lavfi.astats.3.Peak_level": int64(0),
		"lavfi.astats.4.Peak_level": 1.25, "lavfi.astats.5.Peak_level": "-inf",
		"lavfi.astats.6.Peak_level": math.NaN(), "lavfi.astats.7.Peak_level": "bad",
		"lavfi.astats.Overall.Peak_level": 0,
	}
	lufs := map[string]any{"lavfi.r128.M": "-20.35", "lavfi.r128.I": -23.0}
	got := ParseAudioMeterFrame(8, stats, lufs)
	if got.MomentaryLUFS != -20.35 || got.IntegratedLUFS != -23 || len(got.Channels) != 8 || got.Channels[0].RMSDBFS != -18.25 {
		t.Fatal(got)
	}
	for i, label := range []string{"L", "R", "C", "LFE", "Ls", "Rs", "Ch7", "Ch8"} {
		ch := got.Channels[i]
		if ch.Label != label || ch.AboveMinus12 != (i < 4) || ch.AboveMinus6 != (i >= 1 && i < 4) || ch.Clip != (i == 2 || i == 3) {
			t.Errorf("channel %d: %+v", i, ch)
		}
		if i >= 4 && (ch.PeakDBFS != AudioMeterFloor || ch.RMSDBFS != AudioMeterFloor) {
			t.Errorf("expected silence, got %+v", ch)
		}
	}
}

func TestAudioMeterCombinedFilter(t *testing.T) {
	for _, n := range []int{-1, 0, 33, math.MaxInt} {
		if BuildAudioMeterFilter(n) != "" || len(ParseAudioMeterFrame(n, nil, nil).Channels) != 0 {
			t.Fatal("invalid channel count", n)
		}
	}
	graph := BuildAudioMeterFilter(4)
	for _, s := range []string{"@bee-ameter:lavfi=[", "ebur128=metadata=1,astats=metadata=1:reset=1", "Peak_level+RMS_level"} {
		if !strings.Contains(graph, s) {
			t.Fatal(graph)
		}
	}
	frame := ParseAudioMeterFrame(1, map[string]any{"lavfi.astats.1.Peak_level": "-23.2", "lavfi.r128.M": "-22", "lavfi.r128.I": math.Inf(1)}, nil)
	if frame.Channels[0].PeakDBFS != -23.2 || frame.MomentaryLUFS != -22 || frame.IntegratedLUFS != AudioMeterFloor {
		t.Fatal(frame)
	}
}
