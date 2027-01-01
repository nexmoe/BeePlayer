// Package playback defines the per-track contract between playback, renderers
// and media servers. A requested path is never evidence that it was taken.
package playback

import (
	"math"
	"strings"
)

type Support uint8

const (
	Unknown Support = iota
	Yes
	No
)

type Signal struct {
	Revision                                              uint64
	TrackID                                               int
	Codec, Profile, Transfer, Primaries, Matrix, EL       string
	BitDepth, Width, Height, DVProfile, DVLevel, DVCompat int
	FPS, MaxCLL, MaxFALL, MinLuma, MaxLuma                float64
	HDR10Plus                                             bool
}

type Capabilities struct {
	PQ                                                               Support
	Hardware, NativeP5, NativeP7, NativeP8, HDR, DV, HLG, SurfaceHDR Support
	DisplayID, Decoder, ConfirmedRange                               string
	PeakNits, SDRWhiteNits, RefreshHz                                float64
	EDRHeadroom, PotentialHeadroom                                   float64
}

// Output includes both the request and observations for the same video track.
// ConfirmedRange is empty unless obtained from an actual display readback.
type Output struct {
	RequestedFPS float64
	Recovery     string
	Plan
	Hardware, VO, DisplayID, ConfirmedRange, Processing string
	RefreshHz                                           float64
}

type Plan struct {
	Range, Decode, Mapping, Reason string
	PeakNits                       int
}

// Base returns the compatible signal, independently of display capabilities.
func (s Signal) Base() string {
	if s.DVProfile == 5 {
		return "reshape"
	}
	if s.DVProfile > 0 {
		switch s.DVCompat {
		case 1, 6:
			return "pq"
		case 2:
			return "sdr"
		case 4:
			return "hlg"
		}
	}
	switch strings.ToLower(s.Transfer) {
	case "pq", "smpte2084":
		return "pq"
	case "hlg", "arib-std-b67":
		return "hlg"
	case "bt.1886", "bt.709", "bt709", "srgb", "gamma2.2", "gamma2.4", "gamma2.8", "bt.601":
		return "sdr"
	}
	return "unknown"
}

// Options describes available, enabled paths in the active renderer. Hardware
// support for a codec alone does not authorize metadata passthrough.
type Options struct {
	DisplayMapping                                  bool
	HDR, NativeDV, ConvertP7, Reshape, DynamicHDR10 bool
	Decoder                                         string
}

func (p Plan) HDR() bool { return p.Range == "pq" || p.Range == "hlg" || p.Range == "dv" }

func Decide(s Signal, c Capabilities, o Options) Plan {
	p := Plan{Range: s.Base(), Decode: o.Decoder, Mapping: "none"}
	switch o.Decoder {
	case "", "auto", "auto-safe", "auto-copy", "auto-copy-safe":
		if o.Decoder == "" {
			p.Decode = "auto"
		}
		if c.Hardware == No {
			p.Decode = "software"
		}
	case "no":
		p.Decode = "software"
	}
	hdr := o.HDR && c.HDR != No && c.SurfaceHDR != No
	if hdr && c.DV == Yes && p.Decode != "software" && c.Hardware != No {
		if o.NativeDV && (s.DVProfile == 5 && c.NativeP5 == Yes || s.DVProfile == 7 && c.NativeP7 == Yes || s.DVProfile == 8 && c.NativeP8 == Yes) {
			p.Range, p.Reason, p.Mapping = "dv", "native_dv", "display"
			return p
		}
		if s.DVProfile == 7 && o.ConvertP7 && c.NativeP8 == Yes {
			p.Range, p.Reason, p.Mapping = "dv", "p7_to_p81", "display"
			return p
		}
	}
	switch p.Range {
	case "reshape":
		if !o.Reshape {
			p.Range, p.Reason = "blocked", "p5_reshape_required"
			return p
		}
		p.Range, p.Reason = "pq", "p5_reshape"
	case "unknown":
		p.Reason = "base_unknown"
		return p
	case "sdr":
		p.Reason = "source_sdr"
		return p
	default:
		switch {
		case s.HDR10Plus && !o.DynamicHDR10:
			p.Reason = "static_base"
		case s.DVProfile > 0:
			p.Reason = "compatible_base"
		default:
			p.Reason = "source_transfer"
		}
	}
	if !hdr || (p.Range == "pq" && c.PQ == No) || (p.Range == "hlg" && c.HLG == No) {
		p.Range, p.Mapping, p.Reason = "sdr", "renderer", "display_sdr"
		if !o.HDR {
			p.Reason = "hdr_disabled"
		} else if c.SurfaceHDR == No {
			p.Reason = "surface_sdr"
		}
		return p
	}
	if o.DynamicHDR10 && s.HDR10Plus && p.Range == "pq" {
		p.Mapping, p.Reason = "display", "hdr10plus_passthrough"
		return p
	}
	if o.DisplayMapping {
		p.Mapping = "display"
		return p
	}
	p.Mapping = "renderer"
	peak := c.PeakNits
	if !(peak >= 10 && peak <= 10000) && c.SDRWhiteNits >= 10 && c.EDRHeadroom > 1 {
		peak = c.SDRWhiteNits * c.EDRHeadroom
	}
	if peak >= 10 && peak <= 10000 {
		p.PeakNits = int(math.Round(peak))
	}
	return p
}

// RoutingKey leaves scene-level brightness metadata in the original signal.
// New luminance measurements do not change decoder/display capabilities.
func (s Signal) RoutingKey() Signal {
	s.MaxCLL, s.MaxFALL, s.MinLuma, s.MaxLuma = 0, 0, 0, 0
	return s
}
