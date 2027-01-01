package player

import (
	"github.com/nexmoe/BeePlayer/internal/model"
	"math"
	"testing"
	"time"
)

// Surface: sampled stream policy. Synthetic playhead time pins the depletion
// boundary independently of OS scheduler and decoder timing.
func TestStreamPrediction(t *testing.T) {
	t.Run("user gets warned before a double-speed stream runs out of data", func(t *testing.T) {
		// Given a one MB/s program downloading at 1.5 MB/s during 2x playback.
		var meter qualityMeter
		s := Snapshot{IsNetworkResource: true, State: model.StatePlaying, Speed: 2, VideoBitrate: 8000000, CacheSpeed: 1500000, Duration: 300}
		now := time.Now()
		// When a healthy reserve declines over several consecutive measurements.
		for i := range 7 {
			s.Position = 10 + 2*float64(i)
			s.CacheDuration = 10 - .5*float64(i)
			meter.observe(&s, now.Add(time.Duration(i)*time.Second))
		}
		// Then the warning precedes buffering and the media rate reflects playback speed.
		if !s.Quality.AtRisk || s.Quality.Consumption != 2000000 || math.Abs(s.Quality.Ratio-.75) > .001 || math.Abs(s.Quality.DepletionSeconds-14) > 1 {
			t.Fatalf("prediction %+v", s.Quality)
		}
		s.State = model.StatePaused
		meter.observe(&s, now.Add(7*time.Second))
		if s.Quality.AtRisk || s.Quality.Stalls != 0 {
			t.Fatal("pause treated as a network failure")
		}
	})
	t.Run("user sees one stall and its duration without counting startup or seek", func(t *testing.T) {
		// Given startup, progress and a two second interruption.
		var meter qualityMeter
		s := Snapshot{IsNetworkResource: true, State: model.StatePlaying, Speed: 1}
		now := time.Now()
		// When the same player seeks to a remote position and resumes.
		for i, pos := range []float64{0, 1, 2, 2, 2, 3, 73, 74} {
			s.Position = pos
			s.Seeking = i == 6
			s.PausedForCache = i == 0 || i == 3 || i == 4 || i == 6
			meter.observe(&s, now.Add(time.Duration(i)*time.Second))
		}
		// Then the counter and time belong only to the interruption.
		if s.Quality.Stalls != 1 || s.Quality.StallSeconds != 2 {
			t.Fatalf("stall data %+v", s.Quality)
		}
	})
}
