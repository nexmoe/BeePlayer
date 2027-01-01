package player

import (
	"testing"

	"github.com/nexmoe/BeePlayer/internal/model"
)

// Surface: the recovery policy consumes playback samples. Simulated playhead
// positions make the two-minute stability boundary deterministic without sleeps.
func TestRecoveryPolicy(t *testing.T) {
	t.Run("user gets more reserve after consecutive stalls and normal recovery after stable playback", func(t *testing.T) {
		// Given startup, stable progress, three underruns and two minutes of smooth playback.
		var policy recoveryPolicy
		s := Snapshot{IsNetworkResource: true, State: model.StatePlaying}
		for _, row := range []struct {
			position float64
			stall    bool
			wait     float64
		}{
			{0, true, 8}, {0.2, false, 8}, {1, false, 8}, {1.5, true, 8}, {1.5, true, 8},
			{2, false, 8}, {2.1, true, 15}, {2.1, true, 15}, {3, false, 15}, {3.1, true, 30},
			{3.1, false, 30},
		} {
			// When mpv reports actual buffering rather than a manual pause.
			s.Position, s.PausedForCache = row.position, row.stall
			if got := policy.sample(s, 8); got != row.wait {
				t.Fatalf("at %.1fs, wait %v, want %v", s.Position, got, row.wait)
			}
		}
		// Then the delay goes back to the original value once playback is stable.
		for range 121 {
			s.Position++
			policy.sample(s, 8)
		}
		if got := policy.sample(s, 8); got != 8 {
			t.Fatalf("recovery after two minutes: %v", got)
		}
	})
	t.Run("user seeks and pauses without increasing the configured recovery time", func(t *testing.T) {
		// Given a custom wait, manual pauses, jumps and a live channel.
		var policy recoveryPolicy
		s := Snapshot{IsNetworkResource: true, State: model.StatePlaying}
		// When the user scrubs to a different part of the program.
		for i := range 5 {
			s.Position = float64(i * 15)
			s.PausedForCache = false
			policy.sample(s, 12)
			s.Position += 10
			s.PausedForCache = true
			if wait := policy.sample(s, 12); wait != 12 {
				t.Fatal("seek changed wait")
			}
			s.State = model.StatePaused
			policy.sample(s, 12)
			s.State = model.StatePlaying
		}
		// Then neither seeking, pausing nor switching to live counts as a stall.
		s.Live = true
		if wait := policy.sample(s, 1); wait != 1 {
			t.Fatal("live wait changed")
		}
	})
}
