// Package color describes source color metadata and reference display options.
// It does not change the player or claim to calibrate the physical display.
package color

import "fmt"

type Preset string

const (
	PresetRec709Gamma24     Preset = "rec709-gamma24"
	PresetRec709Gamma22     Preset = "rec709-gamma22"
	PresetAppleQuickTime196 Preset = "apple-quicktime196"
	PresetDisplayP3         Preset = "display-p3"
	PresetNativeHDR         Preset = "native-hdr"
)

type RangeOverride string

const (
	RangeAuto    RangeOverride = "auto"
	RangeFull    RangeOverride = "full"
	RangeLimited RangeOverride = "limited"
)

type Pipeline struct {
	TargetPrim, TargetTRC, ToneMapping string
	ICCAuto, UseUnderlayHDR            bool
	// GammaAdjust is a power applied to encoded RGB after the target
	// transfer. It is unity except in the QuickTime preview.
	GammaAdjust   float64
	RangeOverride RangeOverride
}

// Pipeline disables automatic ICC selection so the chosen target is explicit.
// The empty preset selects the Studio default. Native HDR preserves HLG and
// otherwise targets PQ. The caller negotiates the actual display surface.
func (p Preset) Pipeline(source ColorInfo, levels RangeOverride) (Pipeline, error) {
	switch levels {
	case "":
		levels = RangeAuto
	case RangeAuto, RangeFull, RangeLimited:
	default:
		return Pipeline{}, fmt.Errorf("unknown range override %q", levels)
	}
	out := Pipeline{TargetPrim: "bt.709", TargetTRC: "gamma2.4", ToneMapping: "auto", GammaAdjust: 1, RangeOverride: levels}
	switch p {
	case "", PresetRec709Gamma24:
	case PresetRec709Gamma22:
		out.TargetTRC = "srgb"
	case PresetAppleQuickTime196:
		out.GammaAdjust = 1.96 / 2.4
	case PresetDisplayP3:
		out.TargetPrim, out.TargetTRC, out.UseUnderlayHDR = "display-p3", "srgb", true
	case PresetNativeHDR:
		out.TargetPrim, out.TargetTRC, out.UseUnderlayHDR = "bt.2020", "pq", true
		if source.Transfer == "HLG" {
			out.TargetTRC = "hlg"
		}
	default:
		return Pipeline{}, fmt.Errorf("unknown review preset %q", p)
	}
	return out, nil
}
