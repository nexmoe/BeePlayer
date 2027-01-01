//go:build linux && !android

package platform

import (
	"context"
	"github.com/nexmoe/BeePlayer/internal/playback"
)

func probeVideo(context.Context, playback.Signal) playback.Capabilities {
	// MyGo cannot currently embed a color-managed Wayland subsurface.
	// Leave the monitor and per-stream VA-API limits unknown.
	return playback.Capabilities{SurfaceHDR: playback.No}
}
