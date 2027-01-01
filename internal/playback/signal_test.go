package playback

import (
	"encoding/json"
	"os"
	"testing"
)

func TestBaseSignals(t *testing.T) {
	// Given the platform-independent codec and transfer fixtures.
	data, err := os.ReadFile("testdata/video-signals.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []struct {
		Name, Transfer, Base string
		Profile, Compat      int
	}
	if err := json.Unmarshal(data, &cases); err != nil || len(cases) < 10 {
		t.Fatalf("shared signal cases: %d, %v", len(cases), err)
	}
	for _, row := range cases {
		t.Run(row.Name, func(t *testing.T) {
			// When the selected video is presented on a non-DV display.
			s := Signal{DVProfile: row.Profile, DVCompat: row.Compat, Transfer: row.Transfer, Primaries: "bt.2020"}
			// Then use only a known compatible base, never infer it from the gamut.
			if got := s.Base(); got != row.Base {
				t.Fatalf("base %q, want %q", got, row.Base)
			}
		})
	}
}

func TestPlaybackRoutes(t *testing.T) {
	// Given a decoder with native DV profiles and an HDR display.
	caps := Capabilities{Hardware: Yes, NativeP5: Yes, NativeP7: Yes, NativeP8: Yes, HDR: Yes, DV: Yes, SurfaceHDR: Yes, PeakNits: 640}
	p5 := Signal{DVProfile: 5, Transfer: "pq"}
	p7 := Signal{DVProfile: 7, DVCompat: 6, EL: "FEL"}
	native := Options{HDR: true, NativeDV: true}
	for _, tc := range []struct {
		name         string
		signal       Signal
		opts         Options
		want, reason string
	}{
		{"user cannot pass raw P5 through HEVC", p5, Options{HDR: true}, "blocked", "p5_reshape_required"},
		{"user disables HDR but still needs P5 reshaping", p5, Options{Reshape: true}, "sdr", "hdr_disabled"},
		{"user plays P5 with a DV renderer", p5, native, "dv", "native_dv"},
		{"user watches P7 on a regular GPU", p7, Options{HDR: true}, "pq", "compatible_base"},
		{"user watches P7 with a verified converter", p7, Options{HDR: true, ConvertP7: true}, "dv", "p7_to_p81"},
		{"user opens P8 without compatibility tags", Signal{DVProfile: 8}, Options{HDR: true}, "unknown", "base_unknown"},
		{"user watches SDR in a wide gamut", Signal{Transfer: "bt.1886", Primaries: "bt.2020"}, native, "sdr", "source_sdr"},
		{"user plays HDR10+ without metadata passthrough", Signal{Transfer: "pq", HDR10Plus: true}, native, "pq", "static_base"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// When a plan is selected, then both the target and safe fallback are explicit.
			got := Decide(tc.signal, caps, tc.opts)
			if got.Range != tc.want || got.Reason != tc.reason {
				t.Fatalf("%+v", got)
			}
		})
	}
	t.Run("user moves the window between unequal displays", func(t *testing.T) {
		if p := Decide(p7, caps, Options{HDR: true}); p.PeakNits != 640 {
			t.Fatal(p)
		}
		caps.PeakNits = 0
		caps.EDRHeadroom = 4
		if p := Decide(p7, caps, Options{HDR: true}); p.PeakNits != 0 {
			t.Fatal(p)
		}
		caps.SDRWhiteNits = 100
		if p := Decide(p7, caps, Options{HDR: true}); p.PeakNits != 400 {
			t.Fatal(p)
		}
		caps.HDR = No
		caps.Hardware = No
		if p := Decide(p7, caps, native); p.Range != "sdr" || p.Decode != "software" || p.Mapping != "renderer" {
			t.Fatal(p)
		}
	})
}

func TestUserHasAnHLGOnlyDisplay(t *testing.T) {
	// Given a display that can reproduce HLG but lacks PQ.
	c := Capabilities{HDR: Yes, PQ: No, HLG: Yes, SurfaceHDR: Yes}
	o := Options{HDR: true}
	// When switching between two HDR titles, then only the PQ title is mapped.
	if p := Decide(Signal{Transfer: "hlg"}, c, o); p.Range != "hlg" {
		t.Fatal(p)
	}
	if p := Decide(Signal{Transfer: "pq"}, c, o); p.Range != "sdr" {
		t.Fatal(p)
	}
}

func TestUserKeepsOneMappingOwner(t *testing.T) {
	// Given a confirmed native HDR video plane, only the display owns mapping.
	// Even on the same screen, a renderer fallback must regain its peak target.
	s := Signal{Transfer: "pq"}
	c := Capabilities{HDR: Yes, PQ: Yes, SurfaceHDR: Yes, PeakNits: 630}
	if p := Decide(s, c, Options{HDR: true, DisplayMapping: true}); p.PeakNits != 0 || p.Mapping != "display" {
		t.Fatal(p)
	}
	if p := Decide(s, c, Options{HDR: true}); p.PeakNits != 630 || p.Mapping != "renderer" {
		t.Fatal(p)
	}
}
