//go:build android

package platform

import (
	"context"

	"github.com/nexmoe/BeePlayer/internal/mobilebridge"
)

func probeHardware(ctx context.Context) (map[string]string, error) {
	codecs, err := mobilebridge.HardwareDecoders(ctx)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		// Startup before MyGo is ready, or device service unavailable.
		return map[string]string{
			"h264": "mediacodec-copy", "hevc": "mediacodec-copy",
			"vp9": "mediacodec-copy", "av1": "mediacodec-copy",
		}, nil
	}
	supported := make(map[string]string, len(codecs))
	for _, codec := range codecs {
		supported[codec] = "mediacodec"
	}
	return supported, nil
}
