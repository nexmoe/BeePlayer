package platform

import (
	"context"
	"math"
	"strings"
	"sync/atomic"

	"github.com/egoist/mygo"
	"github.com/nexmoe/BeePlayer/internal/playback"
)

// Playback belongs to the stage window even when a preferences window has
// focus. A delayed cleanup must not unregister a replacement stage.
type videoStage struct{ window *mygo.Window }

var playbackStage atomic.Pointer[videoStage]

func SetPlaybackWindow(win *mygo.Window) func() {
	stage := &videoStage{win}
	playbackStage.Store(stage)
	return func() { playbackStage.CompareAndSwap(stage, nil) }
}

func withPlaybackWindow(ctx context.Context, f func(uintptr)) {
	stage := playbackStage.Load()
	if stage == nil || stage.window == nil || !mygo.App.IsReady() {
		return
	}
	mygo.RunOnMain(func() {
		if ctx.Err() == nil && playbackStage.Load() == stage && !stage.window.IsDestroyed() {
			if handle := stage.window.NativeHandle(); handle != 0 {
				f(handle)
			}
		}
	})
}

// ProbeVideo runs off the UI thread. Decoder advertisements, display modes
// and render targets are independent. A known codec alone does not prove
// hardware support for a particular track, or any DV passthrough.
func ProbeVideo(ctx context.Context, s playback.Signal) playback.Capabilities {
	if ctx.Err() != nil {
		return playback.Capabilities{}
	}
	s.Codec = strings.ToLower(strings.TrimSpace(s.Codec))
	switch s.Codec {
	case "avc", "avc1":
		s.Codec = "h264"
	case "h265", "hvc1", "hev1", "dvh1", "dvhe":
		s.Codec = "hevc"
	case "vp09":
		s.Codec = "vp9"
	case "av01":
		s.Codec = "av1"
	}
	s.FPS = finitePositive(s.FPS)
	c := probeVideo(ctx, s)
	if ctx.Err() != nil {
		return playback.Capabilities{}
	}
	return normalizeDisplay(c)
}

func normalizeDisplay(c playback.Capabilities) playback.Capabilities {
	c.RefreshHz = finitePositive(c.RefreshHz)
	c.PeakNits, c.SDRWhiteNits = finitePositive(c.PeakNits), finitePositive(c.SDRWhiteNits)
	c.EDRHeadroom, c.PotentialHeadroom = finitePositive(c.EDRHeadroom), finitePositive(c.PotentialHeadroom)
	if c.SDRWhiteNits > 10000 {
		c.SDRWhiteNits = 0
	}
	if c.PeakNits == 0 && c.EDRHeadroom > 1 && c.SDRWhiteNits > 0 {
		c.PeakNits = c.EDRHeadroom * c.SDRWhiteNits
	}
	if c.PeakNits > 10000 || c.PeakNits < c.SDRWhiteNits {
		c.PeakNits = 0
	}
	return c
}

func finitePositive(x float64) float64 {
	if x > 0 && !math.IsInf(x, 1) {
		return x
	}
	return 0
}
