//go:build android

package platform

import (
	"context"

	"github.com/nexmoe/BeePlayer/internal/mobilebridge"
)

func probeHardware(ctx context.Context) (map[string]string, error) {
	codecs, err := mobilebridge.HardwareDecoders(ctx)
	if err != nil {
		// An unavailable plugin gives no evidence about MediaCodec support.
		return nil, err
	}
	supported := make(map[string]string, len(codecs))
	for _, codec := range codecs {
		supported[codec] = "mediacodec"
	}
	return supported, nil
}
