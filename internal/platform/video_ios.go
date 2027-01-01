package platform

import (
	"context"

	"github.com/nexmoe/BeePlayer/internal/mobilebridge"
	"github.com/nexmoe/BeePlayer/internal/playback"
)

func appleDisplay(ctx context.Context) playback.Capabilities {
	return mobilebridge.VideoCapabilities(ctx, playback.Signal{})
}
