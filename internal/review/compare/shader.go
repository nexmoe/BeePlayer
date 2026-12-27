package compare

import (
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"math"

	"github.com/nexmoe/BeePlayer/internal/review/lut"
	"github.com/nexmoe/BeePlayer/internal/review/timecode"
)

// LavfiComplex packs video tracks A and B into a single texture. Load B via
// mpv external-file and supply the actual mpv track IDs. Width and height
// describe the square-pixel reference canvas. Half SAR keeps the packed
// input's display aspect identical to the single image returned by Shader.
func (s Session) LavfiComplex(trackA, trackB, width, height int, r timecode.Rate) (string, error) {
	if err := r.Validate(); err != nil {
		return "", err
	}
	if trackA <= 0 || trackB <= 0 || trackA == trackB || width <= 0 || height <= 0 || s.FrameOffset < -math.MaxInt32 || s.FrameOffset > math.MaxInt32 {
		return "", fmt.Errorf("invalid comparison tracks, size or offset")
	}
	common := fmt.Sprintf("setpts=PTS-STARTPTS,fps=%d/%d,"+
		"scale=%d:%d:force_original_aspect_ratio=decrease:reset_sar=1,"+
		"pad=%d:%d:(ow-iw)/2:(oh-ih)/2", r.Num, r.Den, width, height, width, height)
	shift := ""
	if s.FrameOffset > 0 {
		shift = fmt.Sprintf(",trim=start_frame=%d,setpts=PTS-STARTPTS", s.FrameOffset)
	}
	if s.FrameOffset < 0 {
		shift = fmt.Sprintf(",tpad=start=%d:start_mode=clone", -s.FrameOffset)
	}
	return fmt.Sprintf("[vid%d]%s[a];[vid%d]%s%s[b];[a][b]hstack=inputs=2:shortest=1,setsar=1/2[vo]", trackA, common, trackB, common, shift), nil
}

func inRange(value, lo, hi float64) bool { return value >= lo && value <= hi }

// Shader uses the packed video from LavfiComplex. The wipe position and
// toggle are dynamic parameters, adjustable through glsl-shader-opts.
func (s Session) Shader() ([]byte, error) {
	if !inRange(s.SplitPos, 0, 1) || s.DiffGain != 1 && s.DiffGain != 4 && s.DiffGain != 16 || s.Orientation != Vertical && s.Orientation != Horizontal {
		return nil, fmt.Errorf("invalid comparison controls")
	}
	axis := "x"
	if s.Orientation == Horizontal {
		axis = "y"
	}
	var out bytes.Buffer
	switch s.Mode {
	case ModeWipe:
		fmt.Fprintf(&out, "//!PARAM bee_split\n//!TYPE DYNAMIC float\n//!MINIMUM 0\n//!MAXIMUM 1\n%.8f\n\n", s.SplitPos)
	case ModeToggle:
		show := 0
		if s.ShowB {
			show = 1
		}
		fmt.Fprintf(&out, "//!PARAM bee_show_b\n//!TYPE DYNAMIC int\n//!MINIMUM 0\n//!MAXIMUM 1\n%d\n\n", show)
	case ModeSideBySide, ModeDifference:
	default:
		return nil, fmt.Errorf("unknown comparison mode %q", s.Mode)
	}
	out.WriteString(`//!HOOK MAIN
//!BIND HOOKED
//!WIDTH HOOKED.w 2 /
//!HEIGHT HOOKED.h
//!DESC BeePlayer A/B comparison

vec4 bee_sample(vec2 uv, bool useB) {
    vec2 edge = HOOKED_pt * vec2(1.0, 0.5);
    uv = clamp(uv, edge, vec2(1.0) - edge);
    uv.x = (uv.x + (useB ? 1.0 : 0.0)) * 0.5;
    return HOOKED_tex(uv);
}

vec4 hook() {
    vec2 uv = HOOKED_pos;
`)
	switch s.Mode {
	case ModeWipe:
		fmt.Fprintf(&out, "    return bee_sample(uv, uv.%s >= bee_split);\n", axis)
	case ModeToggle:
		out.WriteString("    return bee_sample(uv, bee_show_b != 0);\n")
	case ModeDifference:
		fmt.Fprintf(&out, `    vec4 a = bee_sample(uv, false);
    vec4 b = bee_sample(uv, true);
    return vec4(abs(a.rgb - b.rgb) * %d.0, 1.0);
`, s.DiffGain)
	case ModeSideBySide:
		// Fit both complete images in equal panels without stretching.
		fmt.Fprintf(&out, `    bool right = uv.%[1]s >= 0.5;
    vec2 panel = 2.0 * uv - vec2(0.5);
    panel.%[1]s += right ? -0.5 : 0.5;
    if (any(lessThan(panel, vec2(0.0))) || any(greaterThan(panel, vec2(1.0))))
        return vec4(0.0, 0.0, 0.0, 1.0);
    return bee_sample(panel, right);
`, axis)
	}
	out.WriteString("}\n")
	return out.Bytes(), nil
}

type Channel string

const (
	RGB   Channel = "RGB"
	R     Channel = "R"
	G     Channel = "G"
	B     Channel = "B"
	Luma  Channel = "Luma"
	Alpha Channel = "Alpha"
)

type Grade struct {
	ExposureEV        float64 // -4 to +4
	Temperature, Tint float64 // normalized -1 to +1, warm and magenta positive
	LUT               *lut.LUTInfo
	Strength          float64 // 0 bypasses the LUT, 1 applies it fully
	Channel           Channel
}

// GradeShader builds a single MAIN hook. Embedding the table makes both
// sides of the mix available at the same stage. Do not also mount the same
// LUT as image-lut. With no table the hook applies only the input controls
// and channel selection.
func GradeShader(g Grade) ([]byte, error) {
	if !inRange(g.ExposureEV, -4, 4) || !inRange(g.Temperature, -1, 1) || !inRange(g.Tint, -1, 1) || !inRange(g.Strength, 0, 1) {
		return nil, fmt.Errorf("invalid grading controls")
	}
	var out bytes.Buffer
	if g.LUT != nil {
		if err := writeTexture(&out, g.LUT); err != nil {
			return nil, err
		}
	}
	out.WriteString("//!HOOK MAIN\n//!BIND HOOKED\n")
	if g.LUT != nil {
		out.WriteString("//!BIND BEE_LUT\n")
	}
	out.WriteString("//!DESC BeePlayer exposure, balance and LUT\n\n")
	if g.LUT != nil {
		writeLookup(&out, g.LUT)
	}
	fmt.Fprintf(&out, `vec4 hook() {
    vec4 color = HOOKED_tex(HOOKED_pos);
    vec3 balance = vec3(%.8f, %.8f, %.8f);
    color.rgb *= exp2(vec3(%.8f) + balance);
`, g.Temperature*0.5+g.Tint*0.25, -g.Tint*0.5, -g.Temperature*0.5+g.Tint*0.25, g.ExposureEV)
	if g.LUT != nil {
		fmt.Fprintf(&out, "    color.rgb = mix(color.rgb, bee_lookup(color.rgb), %.8f);\n", g.Strength)
	}
	switch g.Channel {
	case "", RGB:
	case R, G, B:
		c := map[Channel]string{R: "r", G: "g", B: "b"}[g.Channel]
		fmt.Fprintf(&out, "    color.rgb = vec3(color.%s);\n", c)
	case Luma:
		out.WriteString("    color.rgb = vec3(dot(color.rgb, vec3(0.2126, 0.7152, 0.0722)));\n")
	case Alpha:
		out.WriteString("    color = vec4(vec3(color.a), 1.0);\n")
	default:
		return nil, fmt.Errorf("unknown channel %q", g.Channel)
	}
	out.WriteString("    return color;\n}\n")
	return out.Bytes(), nil
}

// Long curves are tiled into rows to stay within 2D texture size limits.
const curveWidth = 4096

func writeTexture(out *bytes.Buffer, l *lut.LUTInfo) error {
	n := l.Size
	curve := l.Dimension == 1 && n <= lut.MaxCurveSize && len(l.Samples) == n
	cube := l.Dimension == 3 && n <= lut.MaxCubeSize && len(l.Samples) == n*n*n
	if n < 2 || (!curve && !cube) {
		return fmt.Errorf("invalid LUT dimensions")
	}
	for i, low := range l.DomainMin {
		span := l.DomainMax[i] - low
		if !(span > 0 && span <= math.MaxFloat32) {
			return fmt.Errorf("invalid LUT domain")
		}
	}
	if len(l.Grid) > 0 {
		if l.Dimension != 3 || len(l.Grid) != n {
			return fmt.Errorf("invalid LUT grid size")
		}
		for i := 1; i < n; i++ {
			if l.Grid[i] <= l.Grid[i-1] {
				return fmt.Errorf("invalid LUT grid")
			}
		}
	}
	out.WriteString("//!TEXTURE BEE_LUT\n")
	count := len(l.Samples)
	if l.Dimension == 3 {
		fmt.Fprintf(out, "//!SIZE %d %d %d\n", n, n, n)
	} else {
		width := min(n, curveWidth)
		height := (n + width - 1) / width
		count = width * height
		fmt.Fprintf(out, "//!SIZE %d %d\n", width, height)
	}
	out.WriteString("//!FORMAT rgba32f\n//!FILTER NEAREST\n//!BORDER CLAMP\n")
	out.Grow(count * 32)
	enc := hex.NewEncoder(out)
	var pixel [16]byte
	binary.LittleEndian.PutUint32(pixel[12:], math.Float32bits(1))
	for i := range count {
		for c, v := range l.Samples[min(i, len(l.Samples)-1)] {
			if !(v >= -math.MaxFloat32 && v <= math.MaxFloat32) {
				return fmt.Errorf("non-finite LUT sample %d", i)
			}
			binary.LittleEndian.PutUint32(pixel[c*4:], math.Float32bits(v))
		}
		enc.Write(pixel[:])
	}
	out.WriteString("\n\n")
	return nil
}

func writeLookup(out *bytes.Buffer, l *lut.LUTInfo) {
	if l.Dimension == 1 {
		fmt.Fprintf(out, `vec3 bee_curve(int i) {
    return texelFetch(BEE_LUT, ivec2(i %% %d, i / %d), 0).rgb;
}

`, curveWidth, curveWidth)
	}
	if len(l.Grid) > 0 {
		// Binary search the knots even for nonuniform 3dl shapers.
		fmt.Fprintf(out, "float bee_index(float v) {\n    const float knots[%d] = float[](", l.Size)
		for i, k := range l.Grid {
			if i != 0 {
				out.WriteString(", ")
			}
			fmt.Fprintf(out, "%d.0", k)
		}
		fmt.Fprintf(out, `);
    int lo = 0, hi = %d;
    float x = v * knots[hi];
    while (hi - lo > 1) {
        int mid = (lo + hi) / 2;
        if (x < knots[mid]) hi = mid;
        else lo = mid;
    }
    return float(lo) + clamp((x - knots[lo]) / (knots[hi] - knots[lo]), 0.0, 1.0);
}

`, l.Size-1)
	}
	fmt.Fprintf(out, `vec3 bee_lookup(vec3 rgb) {
    vec3 low = vec3(%.9e, %.9e, %.9e);
    vec3 high = vec3(%.9e, %.9e, %.9e);
    vec3 v = clamp((rgb - low) / (high - low), 0.0, 1.0);
    const int last = %d;
`, l.DomainMin[0], l.DomainMin[1], l.DomainMin[2], l.DomainMax[0], l.DomainMax[1], l.DomainMax[2], l.Size-1)
	if len(l.Grid) > 0 {
		out.WriteString("    vec3 p = vec3(bee_index(v.r), bee_index(v.g), bee_index(v.b));\n")
	} else {
		out.WriteString("    vec3 p = v * float(last);\n")
	}
	out.WriteString(`    ivec3 base = min(ivec3(p), ivec3(last - 1));
    vec3 f = p - vec3(base);
`)
	if l.Dimension == 1 {
		out.WriteString(`    vec3 a = vec3(bee_curve(base.r).r, bee_curve(base.g).g, bee_curve(base.b).b);
    vec3 b = vec3(bee_curve(base.r+1).r, bee_curve(base.g+1).g, bee_curve(base.b+1).b);
    return mix(a, b, f);
}

`)
		return
	}
	// Tetrahedral interpolation. Resolve ties in opposite order so the high
	// and low axes always differ, including along the neutral diagonal.
	out.WriteString(`    float hi = max(f.r, max(f.g, f.b));
    float lo = min(f.r, min(f.g, f.b));
    float mid = f.r + f.g + f.b - hi - lo;
    ivec3 x = ivec3(1, 0, 0), y = ivec3(0, 1, 0), z = ivec3(0, 0, 1);
    ivec3 first = f.r == hi ? x : (f.g == hi ? y : z);
    ivec3 lastAxis = f.b == lo ? z : (f.g == lo ? y : x);
    ivec3 top = base + ivec3(1);
    return (1.0 - hi) * texelFetch(BEE_LUT, base, 0).rgb
         + (hi - mid) * texelFetch(BEE_LUT, base + first, 0).rgb
         + (mid - lo) * texelFetch(BEE_LUT, top - lastAxis, 0).rgb
         + lo * texelFetch(BEE_LUT, top, 0).rgb;
}

`)
}
