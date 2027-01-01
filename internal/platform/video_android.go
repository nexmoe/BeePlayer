package platform

import (
	"context"

	"github.com/nexmoe/BeePlayer/internal/mobilebridge"
	"github.com/nexmoe/BeePlayer/internal/playback"
)

func probeVideo(ctx context.Context, s playback.Signal) playback.Capabilities {
	return mobilebridge.VideoCapabilities(ctx, s)
}
