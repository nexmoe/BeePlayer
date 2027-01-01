package mobilebridge

import (
	"context"

	"github.com/nexmoe/BeePlayer/internal/playback"
)

// Pointer flags preserve the distinction between "no" and a missing field
// when the plugin is older, a query fails, or a display is disconnected.
type nativeVideoCapabilities struct {
	Hardware, NativeP5, NativeP7, NativeP8, HDR, PQ, HLG, DV, SurfaceHDR *bool
	Decoder, DisplayID                                                   string
	RefreshHz, PeakNits, EDRHeadroom, PotentialHeadroom                  float64
}

func reportedSupport(value *bool) playback.Support {
	if value == nil {
		return playback.Unknown
	}
	if *value {
		return playback.Yes
	}
	return playback.No
}

func VideoCapabilities(ctx context.Context, s playback.Signal) playback.Capabilities {
	r, err := query[nativeVideoCapabilities](ctx, "videoCapabilities", map[string]any{
		"codec": s.Codec, "profile": s.Profile, "bitDepth": s.BitDepth,
		"width": s.Width, "height": s.Height, "fps": s.FPS, "dvProfile": s.DVProfile, "dvLevel": s.DVLevel,
	})
	if err != nil {
		return playback.Capabilities{}
	}
	return playback.Capabilities{
		Hardware: reportedSupport(r.Hardware), NativeP5: reportedSupport(r.NativeP5),
		NativeP7: reportedSupport(r.NativeP7), NativeP8: reportedSupport(r.NativeP8),
		HDR: reportedSupport(r.HDR), PQ: reportedSupport(r.PQ), DV: reportedSupport(r.DV), HLG: reportedSupport(r.HLG),
		SurfaceHDR: reportedSupport(r.SurfaceHDR), DisplayID: r.DisplayID, Decoder: r.Decoder,
		PeakNits: r.PeakNits, RefreshHz: r.RefreshHz,
		EDRHeadroom: r.EDRHeadroom, PotentialHeadroom: r.PotentialHeadroom,
	}
}
