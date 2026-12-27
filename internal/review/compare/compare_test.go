package compare

import (
	"bytes"
	"fmt"
	"math"
	"slices"
	"strings"
	"testing"

	"github.com/nexmoe/BeePlayer/internal/review/lut"
	"github.com/nexmoe/BeePlayer/internal/review/timecode"
)

func TestAlignment(t *testing.T) {
	t.Run("user lines up two clips to the same source picture", func(t *testing.T) {
		// Given start labels on either side of dropped minutes or at different rates.
		for _, v := range []struct {
			a, b       string
			fpsA, fpsB float64
			want       int64
		}{
			{"00:01:00;02", "00:00:59;29", 29.97, 29.97, 1},
			{"00:09:59;29", "00:10:00;00", 29.97, 29.97, -1},
			{"01:00:00;00", "00:00:00;00", 29.97, 29.97, 107892},
			{"00:01:00;04", "00:00:59;59", 59.94, 59.94, 1},
			{"00:10:00;00", "00:09:59;59", 59.94, 59.94, 1},
			{"00:10:00:00", "00:10:00;00", 29.97, 29.97, 18},
			{"01:00:00:12", "01:00:00:00", 24, 25, 12},
			{"00:00:00:00", "00:00:00:01", 25, 50, -1},
			{"00:00:00:12", "00:00:00:23", 23.976, 23.976, -11},
		} {
			ra, _ := timecode.RateFromFPS(v.fpsA, false)
			rb, _ := timecode.RateFromFPS(v.fpsB, false)
			a, err := timecode.Parse(v.a, ra)
			if err != nil {
				t.Fatal(err)
			}
			b, err := timecode.Parse(v.b, rb)
			if err != nil {
				t.Fatal(err)
			}
			// When aligning, then the signed shift selects B's matching image on A's timeline.
			s := NewSession()
			s.LUTPathA, s.LUTPathB = "a.cube", "b.cube"
			if err := s.AutoAlign(a, b); err != nil || s.FrameOffset != v.want ||
				s.Alignment != AlignTimecode || s.LUTPathA != "a.cube" ||
				s.LUTPathB != "b.cube" {
				t.Errorf("%+v: %+v %v", v, s, err)
			}
			if err := s.AutoAlign(a, timecode.Timecode{}); err == nil || s.Alignment != AlignFirstFrame || s.FrameOffset != 0 {
				t.Fatal(s, err)
			}
		}
	})
	t.Run("user aligns by first frame when an extracted timecode is missing", func(t *testing.T) {
		// Given a real midnight start and a second source with no timecode.
		r := timecode.Rate{Num: 25, Den: 1}
		a := timecode.Extract(r, "a.mov", map[string]string{"timecode": "00:00:00:00"})
		b := timecode.Extract(r, "b.mov", nil)
		s := NewSession()
		// When switching between these sources, then a fallback zero never acts as a real start.
		s.FrameOffset = 42
		if err := s.AlignSources(a, b); err != nil || s.Alignment != AlignFirstFrame || s.FrameOffset != 0 {
			t.Fatal(s, err)
		}
		b = timecode.Extract(r, "b.mov", map[string]string{"timecode": "00:00:01:00"})
		if err := s.AlignSources(a, b); err != nil || s.Alignment != AlignTimecode || s.FrameOffset != -25 {
			t.Fatal(s, err)
		}
		if _, err := AutoAlign(timecode.Timecode{}, b.Timecode); err == nil {
			t.Fatal("invalid A accepted")
		}
		if _, err := s.LavfiComplex(1, 2, 10, 10, timecode.Rate{}); err == nil {
			t.Fatal("invalid reference rate accepted")
		}
	})
	t.Run("user nudges B without changing the graph when dragging the wipe", func(t *testing.T) {
		// Given an external video track 3 and a 30000/1001 reference.
		s := NewSession()
		r := timecode.Rate{Num: 30000, Den: 1001, DropFrame: true}
		s.FrameOffset = 2
		g, err := s.LavfiComplex(1, 3, 1920, 1080, r)
		if err != nil {
			t.Fatal(err)
		}
		// When moving the divider, then the same graph trims B, stacks equal images and restores display aspect.
		s.SplitPos = .75
		g2, e := s.LavfiComplex(1, 3, 1920, 1080, r)
		if e != nil || g2 != g {
			t.Fatal(g2, e)
		}
		for _, part := range []string{"[vid1]", "[vid3]", "fps=30000/1001", "scale=1920:1080", "trim=start_frame=2", "hstack", "setsar=1/2", "[vo]"} {
			if !strings.Contains(g, part) {
				t.Errorf("missing %q in %s", part, g)
			}
		}
		s.FrameOffset = -7
		g, err = s.LavfiComplex(1, 2, 1920, 1080, r)
		if err != nil || !strings.Contains(g, "tpad=start=7:start_mode=clone") {
			t.Fatal(g, err)
		}
		for _, v := range [][4]int{{0, 2, 10, 10}, {1, 1, 10, 10}, {1, 2, -1, 10}, {1, 2, 10, 0}} {
			if _, err := s.LavfiComplex(v[0], v[1], v[2], v[3], r); err == nil {
				t.Error(v)
			}
		}
	})
}

func TestShaders(t *testing.T) {
	t.Run("user compares packed sources in all four views without an external sampler", func(t *testing.T) {
		// Given horizontal and vertical dividers on an hstack input.
		for _, orientation := range []Orientation{Vertical, Horizontal} {
			for mode, part := range map[Mode]string{ModeWipe: "bee_split", ModeSideBySide: "vec2 panel", ModeDifference: "abs(a.rgb - b.rgb)", ModeToggle: "bee_show_b"} {
				s := NewSession()
				s.Mode = mode
				s.Orientation = orientation
				s.DiffGain = 16
				s.SplitPos = 0.25
				// When loading each hook, then it uses a single mpv texture and outputs one source width.
				data, err := s.Shader()
				if err != nil {
					t.Fatal(err)
				}
				for _, fragment := range []string{"//!HOOK MAIN", "//!BIND HOOKED", "//!WIDTH HOOKED.w 2 /", "vec4 hook()", part} {
					if !bytes.Contains(data, []byte(fragment)) {
						t.Errorf("mode %s missing %q", mode, fragment)
					}
				}
				if bytes.Count(data, []byte("//!BIND")) != 1 {
					t.Error("external binding required")
				}
			}
		}
	})
	t.Run("user adjusts exposure and isolates channels around a real LUT", func(t *testing.T) {
		// Given a two-point curve and a 2x2x2 cube.
		for _, source := range []string{"LUT_1D_SIZE 2\n0 0 0\n1 1 1", "LUT_3D_SIZE 2\n" + strings.Repeat("1 0 0\n", 8)} {
			info, e := lut.ParseCube(strings.NewReader(source))
			if e != nil {
				t.Fatal(e)
			}
			for ch, part := range map[Channel]string{RGB: "return color", R: "color.r", G: "color.g", B: "color.b", Luma: "dot(", Alpha: "color.a"} {
				// When mounting the shader, then the table is embedded, exposure precedes the mix and isolation follows it.
				data, err := GradeShader(Grade{ExposureEV: -4, Temperature: 1, Tint: -1, LUT: &info, Strength: .5, Channel: ch})
				if err != nil {
					t.Fatal(err)
				}
				s := string(data)
				for _, key := range []string{
					"//!TEXTURE BEE_LUT", "//!FORMAT rgba32f", "//!BIND BEE_LUT",
					"//!BIND HOOKED", "0000803f", "0.500000",
					"exp2(", "mix(",
				} {
					if !strings.Contains(s, key) {
						t.Errorf("missing %q", key)
					}
				}
				if mix := strings.LastIndex(s, "mix("); mix < 0 || strings.Index(s, "exp2(") > mix || !strings.Contains(s[mix:], part) {
					t.Error(s)
				}
			}
		}
		data, err := GradeShader(Grade{ExposureEV: 4})
		if err != nil || bytes.Contains(data, []byte("BEE_LUT")) {
			t.Fatal(string(data), err)
		}
	})
	t.Run("user loads a nonuniform 3dl mesh and rejects corrupt sample data", func(t *testing.T) {
		// Given three unevenly spaced input knots and 27 RGB triples.
		info, err := lut.Parse3DL(strings.NewReader("0 100 1023\n" + strings.Repeat("0 0 4095\n", 27)))
		if err != nil {
			t.Fatal(err)
		}
		// When generating the hook, then the input knots and full grid survive.
		data, err := GradeShader(Grade{LUT: &info, Strength: 1})
		if err != nil || !bytes.Contains(data, []byte("0.0, 100.0, 1023.0")) ||
			!bytes.Contains(data, []byte("//!SIZE 3 3 3")) || bytes.Count(data, []byte("00000000000000000000803f0000803f")) != 27 {
			t.Fatal(string(data), err)
		}
		for _, damage := range []func(*lut.LUTInfo){
			func(i *lut.LUTInfo) { i.Grid = []uint16{0, 1} },
			func(i *lut.LUTInfo) { i.Grid = []uint16{0, 0, 1023} },
			func(i *lut.LUTInfo) { i.DomainMax[1] = 0 },
			func(i *lut.LUTInfo) { i.Samples[2][1] = float32(math.NaN()) },
		} {
			invalid := info
			invalid.Samples = slices.Clone(info.Samples)
			damage(&invalid)
			if _, err := GradeShader(Grade{LUT: &invalid}); err == nil {
				t.Error("corrupted table accepted")
			}
		}
	})
	t.Run("user can move the divider to either edge and change the difference gain", func(t *testing.T) {
		// Given a valid comparison, when changing each legal control, then the hook preserves its value.
		s := NewSession()
		for _, pos := range []float64{0, 1} {
			s.SplitPos = pos
			data, err := s.Shader()
			if err != nil || !bytes.Contains(data, []byte(fmt.Sprintf("\n%.8f\n", pos))) {
				t.Fatal(string(data), err)
			}
		}
		s.Mode = ModeDifference
		for _, gain := range []int{1, 4, 16} {
			s.DiffGain = gain
			data, err := s.Shader()
			if err != nil || !bytes.Contains(data, []byte(fmt.Sprintf("abs(a.rgb - b.rgb) * %d.0", gain))) {
				t.Fatal(string(data), err)
			}
		}
		s.Mode, s.ShowB = ModeToggle, true
		data, err := s.Shader()
		if err != nil || !bytes.Contains(data, []byte("//!MAXIMUM 1\n1\n")) {
			t.Fatal(string(data), err)
		}
	})
	t.Run("user cannot apply an invalid control value or inject shader directives", func(t *testing.T) {
		// Given malformed state, when generating assets, then no shader is returned.
		for _, g := range []Grade{
			{ExposureEV: 4.01}, {ExposureEV: -5}, {Temperature: math.NaN()},
			{Tint: math.Inf(-1)}, {Strength: -.1}, {Strength: 1.1},
			{Channel: "bad\n//!BIND X"}, {LUT: &lut.LUTInfo{Size: 2, Dimension: 3}},
		} {
			if data, err := GradeShader(g); err == nil || data != nil {
				t.Error(g)
			}
		}
		for _, edit := range []func(*Session){
			func(s *Session) { s.SplitPos = math.NaN() },
			func(s *Session) { s.SplitPos = -.1 },
			func(s *Session) { s.SplitPos = 1.1 },
			func(s *Session) { s.Mode = "bad" },
			func(s *Session) { s.Orientation = "bad" },
			func(s *Session) { s.DiffGain = 2 },
		} {
			s := NewSession()
			edit(&s)
			if data, err := s.Shader(); err == nil || data != nil {
				t.Error(s)
			}
		}
	})
}
