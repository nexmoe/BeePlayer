package color

import (
	"testing"

	"github.com/nexmoe/BeePlayer/internal/review/lut"
)

func TestOutput(t *testing.T) {
	t.Run("user selects an explicit reference display and keeps a source levels override", func(t *testing.T) {
		// Given SDR, QuickTime and native display presets.
		for _, v := range []struct {
			p         Preset
			prim, trc string
			native    bool
			gamma     float64
		}{
			{PresetRec709Gamma24, "bt.709", "gamma2.4", false, 1},
			{PresetRec709Gamma22, "bt.709", "srgb", false, 1},
			{PresetAppleQuickTime196, "bt.709", "gamma2.4", false, 1.96 / 2.4},
			{PresetDisplayP3, "display-p3", "srgb", true, 1},
			{PresetNativeHDR, "bt.2020", "pq", true, 1},
		} {
			// When requesting a pipeline, then the target curve and color handling are explicit.
			p, err := v.p.Pipeline(ColorInfo{}, RangeLimited)
			if err != nil || p.TargetPrim != v.prim ||
				p.TargetTRC != v.trc || p.UseUnderlayHDR != v.native ||
				p.ICCAuto || p.GammaAdjust != v.gamma ||
				p.RangeOverride != RangeLimited || p.ToneMapping != "auto" {
				t.Fatalf("%v: %+v %v", v.p, p, err)
			}
		}
		p, err := PresetNativeHDR.Pipeline(ColorInfo{Transfer: "HLG"}, RangeAuto)
		if err != nil || p.TargetTRC != "hlg" || p.RangeOverride != "auto" {
			t.Fatal(p, err)
		}
		if _, e := Preset("missing").Pipeline(ColorInfo{}, ""); e == nil {
			t.Error("accepted invalid preset")
		}
		if _, e := PresetRec709Gamma24.Pipeline(ColorInfo{}, "arbitrary"); e == nil {
			t.Error("accepted invalid range")
		}
	})
}

func TestColorProbe(t *testing.T) {
	t.Run("user sees the camera curve alongside the source gamut and sampled levels", func(t *testing.T) {
		// Given a log camera file with conventional container tags.
		tags := map[string]string{
			"color_primaries":                "bt2020",
			"color_transfer":                 "bt709",
			"color_space":                    "bt2020nc",
			"color_range":                    "pc",
			"pix_fmt":                        "yuv422p10le",
			"com.sony.professional.metadata": "Gamma: S-Log3",
		}
		// When probing it, then the source transfer remains inspectable and the badge identifies Log.
		info := Probe(tags)
		if got := info.SummaryBadge(); got != "10-bit 4:2:2 · BT.2020 · S-Log3 · Full" || info.Matrix != "BT.2020 NCL" ||
			info.Transfer != "BT.709" || !info.IsLog ||
			info.IsHDR || info.DetectedLog != lut.SLog3 {
			t.Fatalf("%s %+v", got, info)
		}
	})
	t.Run("user sees HDR, bit depth and chroma for mpv and ffprobe tags", func(t *testing.T) {
		// Given both probe vocabularies, when normalized, then unknown values do not fabricate precision.
		for _, v := range []struct {
			tags     map[string]string
			badge    string
			hdr, log bool
		}{
			{map[string]string{
				"video-params/primaries":   "bt.2020",
				"video-params/gamma":       "pq",
				"video-params/pixelformat": "p010le",
				"video-params/colorlevels": "limited",
			}, "10-bit 4:2:0 · BT.2020 · PQ · Limited", true, false},
			{map[string]string{
				"color_transfer": "arib-std-b67",
				"pix_fmt":        "yuva444p12be",
				"color_range":    "tv",
			}, "12-bit 4:4:4 · HLG · Limited", true, false},
			{map[string]string{"color_trc": "smpte2084", "pix_fmt": "yuv420p", "bits_per_raw_sample": "10"}, "10-bit 4:2:0 · PQ", true, false},
			{map[string]string{"color_transfer": "C-Log"}, "C-Log", false, true},
			{map[string]string{"color_transfer": "log100", "pix_fmt": "gbrp16le"}, "16-bit 4:4:4 · Log100", false, true},
			{map[string]string{"COLOR_TRANSFER": "bt709", "color_primaries": "bt709", "pix_fmt": "nv12"}, "8-bit 4:2:0 · BT.709 · BT.709", false, false},
			{map[string]string{
				"color_transfer":     "SLog2",
				"color_range":        "jpeg",
				"chroma_subsampling": "422",
				"bit_depth":          "10",
			}, "10-bit 4:2:2 · S-Log2 · Full", false, true},
			{map[string]string{
				"color_primaries": "9",
				"color_transfer":  "16",
				"pix_fmt":         "p210le",
				"color_range":     "1",
			}, "10-bit 4:2:2 · BT.2020 · PQ · Limited", true, false},
			{map[string]string{"color_transfer": "18", "pix_fmt": "p412le"}, "12-bit 4:4:4 · HLG", true, false},
			{map[string]string{
				"color_primaries": "smpte432",
				"color_transfer":  "iec61966-2-1",
				"pix_fmt":         "bgra",
			}, "8-bit 4:4:4 · Display P3 · sRGB", false, false},
			{map[string]string{"pix_fmt": "yuyv422", "bits_per_raw_sample": "0", "bit_depth": "10"}, "10-bit 4:2:2", false, false},
			{map[string]string{"pix_fmt": "rgb48le", "color_primaries": "smpte431"}, "16-bit 4:4:4 · DCI-P3", false, false},
			{map[string]string{"color_primaries": "unknown", "color_transfer": "unspecified", "color_range": "unknown", "bit_depth": "-8"}, "", false, false},
		} {
			c := Probe(v.tags)
			if c.SummaryBadge() != v.badge || c.IsHDR != v.hdr || c.IsLog != v.log {
				t.Errorf("%+v: %q want %q", c, c.SummaryBadge(), v.badge)
			}
		}
	})
}
