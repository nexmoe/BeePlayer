package render

import (
	"github.com/nexmoe/BeePlayer/internal/playback"
)

// The request is a hint. Only the current track, an attached subtitle
// surface and a verified native backend can turn it into an active plane.
type videoPlaneRequest struct {
	signal playback.Signal
	caps   playback.Capabilities
}

func (e *MPVRenderEngine) SetVideoPlaneSource(s playback.Signal, c playback.Capabilities, enabled bool) {
	if !enabled || s.TrackID <= 0 {
		e.planeRequest.Store(nil)
		return
	}
	e.planeRequest.Store(&videoPlaneRequest{signal: s, caps: c})
}
func (e *MPVRenderEngine) VideoPlaneConversion() bool {
	return e.videoPlane.Load() && e.planeConvert.Load()
}

// The plane bypasses shader processing. A display's PQ support alone cannot
// authorize raw Profile 5, or the conversion of another Dolby Vision profile.
func (r *videoPlaneRequest) mode(ffmpegDV bool) string {
	if r == nil || r.signal.TrackID <= 0 || r.signal.Width <= 0 || r.signal.Height <= 0 ||
		r.caps.Hardware != playback.Yes || r.caps.SurfaceHDR == playback.No {
		return ""
	}
	s, c := r.signal, r.caps
	if s.DVProfile != 0 {
		if !ffmpegDV || c.DV != playback.Yes {
			return ""
		}
		switch {
		case s.DVProfile == 5 && c.NativeP5 == playback.Yes,
			s.DVProfile == 7 && c.NativeP7 == playback.Yes,
			s.DVProfile == 8 && c.NativeP8 == playback.Yes:
			return "native"
		case s.DVProfile == 7 && c.NativeP8 == playback.Yes:
			return "convert"
		}
		return ""
	}
	if (s.Base() == "pq" && c.HDR == playback.Yes && c.PQ != playback.No) || (s.Base() == "hlg" && c.HLG == playback.Yes) {
		return "base"
	}
	return ""
}
