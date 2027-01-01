package playback

import (
	"testing"
	"time"
)

func TestUserSeesStableRefreshRate(t *testing.T) {
	// Given a 29.97 interlaced source with a 59.94 Hz output cadence.
	var cadence Cadence
	for _, fps := range []float64{23.976, 24, 29.97, 30, 59.94, 60} {
		if got := Rate(fps); got != fps {
			t.Fatalf("rate %f -> %f", fps, got)
		}
	}
	// When an isolated reading spikes the player must not change the display.
	for i, measured := range []float64{59.94, 30, 59.9399, 59.94, 59.9401} {
		got := cadence.Observe(time.Unix(int64(i), 0), 29.97, measured, true)
		expected := 29.97
		if i == 4 {
			expected = 59.94
		}
		if got != expected {
			t.Fatalf("frame %d got %f", i, got)
		}
	}
	// Then a brief pause cannot undo the correction.
	if got := cadence.Observe(time.Unix(6, 0), 29.97, 0, false); got != 59.94 {
		t.Fatal(got)
	}
}

func TestUserKeepsMatchingDisplayRate(t *testing.T) {
	// Given an active HDMI mode, compare integral multiples without rounding
	// 23.976 to 24 or 59.94 to 60.
	for _, tc := range []struct {
		display, fps float64
		matches      bool
	}{
		{120, 24, true}, {119.88, 23.976, true}, {59.94, 29.97, true}, {60, 59.94, false}, {60, 23.976, false}, {0, 24, false}, {60, 0, false},
	} {
		if got := RateMatches(tc.display, tc.fps); got != tc.matches {
			t.Errorf("%+v got %t", tc, got)
		}
	}
}
