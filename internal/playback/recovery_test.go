package playback

import (
	"testing"
	"time"
)

func TestDecoderRecovery(t *testing.T) {
	t.Run("user who is paused buffering or seeking never consumes a recovery", func(t *testing.T) {
		// Given a rendered frame, when audio moves discontinuously or rendering is suspended.
		var r Recovery
		for i := 0; i < 30; i++ {
			if got := r.Observe(Sample{At: time.Unix(int64(i), 0), Position: float64(i * 20), Frame: 1, Running: i%5 != 0, Speed: 1}); got != Continue {
				t.Fatal(got)
			}
		}
		// Then the full budget remains.
		if r.attempts != 0 {
			t.Fatal(r.attempts)
		}
	})
	t.Run("user gets one retry per stall and three per media", func(t *testing.T) {
		// Given an interrupted hardware decoder while audio progresses.
		var r Recovery
		var i int64
		var serial uint64 = 1
		next := func(progress bool) Action {
			i++
			if progress {
				serial++
			}
			return r.Observe(Sample{At: time.Unix(i, 0), Position: float64(i), Frame: serial, Speed: 1, Running: true})
		}
		// When each failure is separated by at least three seconds of good frames.
		for attempt := 0; attempt < 4; attempt++ {
			for j := 0; j < 5; j++ {
				if got := next(true); got != Continue {
					t.Fatal(got)
				}
			}
			next(false)
			next(false)
			want := Retry
			if attempt == 3 {
				want = Fallback
			}
			// Then the fourth failure is terminal for this hardware path.
			if got := next(false); got != want {
				t.Fatalf("attempt %d got %v", attempt, got)
			}
		}
	})
	t.Run("user does not get stuck in a decoder restart loop", func(t *testing.T) {
		var r Recovery
		for i := 0; i < 12; i++ {
			got := r.Observe(Sample{At: time.Unix(int64(i), 0), Frame: 1, Position: float64(i), Running: true, Speed: 1})
			if i == 3 && got != Retry || i == 6 && got != Fallback || i > 6 && got != Continue {
				t.Fatalf("second %d got %v", i, got)
			}
		}
	})
}

func TestUserChangesAngleAfterDecoderRetry(t *testing.T) {
	// Given a recovery consumed by a previous angle, a new angle starts a
	// fresh consecutive window but must not extend the per-file budget.
	var r Recovery
	for angle := 0; angle < 4; angle++ {
		r.ChangeTrack()
		for i := 0; i < 4; i++ {
			got := r.Observe(Sample{At: time.Unix(int64(i), 0), Frame: 1, Position: float64(i), Running: true, Speed: 1})
			if i == 3 && (angle < 3 && got != Retry || angle == 3 && got != Fallback) {
				t.Fatalf("angle %d got %v", angle, got)
			}
		}
	}
}
