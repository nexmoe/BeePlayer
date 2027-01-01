package platform

import (
	"context"
	"slices"

	"github.com/nexmoe/BeePlayer/internal/playback"
)

func probeVideo(ctx context.Context, s playback.Signal) playback.Capabilities {
	c := appleDisplay(ctx)
	if !slices.Contains(videoCodecs[:], s.Codec) {
		return c
	}
	if supported, err := probeHardware(ctx); err == nil {
		c.Decoder = supported[s.Codec]
		// VTIsHardwareDecodeSupported accepts a FourCC only. It cannot
		// certify a stream's profile, bit depth, dimensions or cadence.
		if c.Decoder == "" {
			c.Hardware = playback.No
		} else if s.Profile == "" && s.BitDepth == 0 && s.Width == 0 && s.Height == 0 && s.FPS == 0 && s.DVProfile == 0 {
			c.Hardware = playback.Yes
		}
	}
	return c
}
