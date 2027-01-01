package platform

import (
	"context"
	"math"
	"runtime"
	"testing"

	"github.com/nexmoe/BeePlayer/internal/playback"
)

func TestUserActiveVideoProbe(t *testing.T) {
	t.Run("user changes the source before a capability query completes", func(t *testing.T) {
		// Given a cancelled track request.
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		// When the old worker runs, then no result can determine the new display.
		if got := ProbeVideo(ctx, playback.Signal{Codec: "hevc", DVProfile: 5}); got != (playback.Capabilities{}) {
			t.Fatal(got)
		}
	})
	t.Run("user plays Dolby Vision without a registered playback window", func(t *testing.T) {
		// Given an HEVC 10-bit Dolby Vision track with dimensions and cadence.
		s := playback.Signal{TrackID: 1, Codec: "hvc1", Profile: "Main 10", BitDepth: 10, Width: 3840, Height: 2160, FPS: 23.976, DVProfile: 5}
		// When querying the actual local driver without a display.
		got := ProbeVideo(t.Context(), s)
		// Then codec-only reports and absent readback cannot authorize DV output.
		if got.ConfirmedRange != "" || got.NativeP5 == playback.Yes || got.DisplayID != "" || got.DV == playback.Yes {
			t.Fatal(got)
		}
		if runtime.GOOS == "darwin" && got.Hardware == playback.Yes {
			t.Fatalf("VideoToolbox FourCC was treated as a per-stream certificate: %+v", got)
		}
	})
	t.Run("user sees EDR headroom without guessed brightness", func(t *testing.T) {
		// Given a relative headroom factor with and without a calibrated white.
		for _, tc := range []struct{ peak, white, factor, want float64 }{
			{0, 0, 4, 0}, {0, 200, 4, 800}, {900, 200, 4, 900}, {0, 200, math.NaN(), 0}, {100, 200, 2, 0}, {math.Inf(1), 0, 4, 0},
		} {
			// When the display reports invalid or incomplete evidence, then
			// only a calibrated value can reach the renderer.
			c := normalizeDisplay(playback.Capabilities{PeakNits: tc.peak, SDRWhiteNits: tc.white, EDRHeadroom: tc.factor})
			if c.PeakNits != tc.want {
				t.Fatalf("input %+v got %+v", tc, c)
			}
		}
	})
}
