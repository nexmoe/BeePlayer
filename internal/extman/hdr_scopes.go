package extman

import (
	"bytes"
	"fmt"
	"io/fs"
	"math"
	"slices"
	"strconv"
	"strings"
)

const HDRScopesABI = 2

const hdrScopesMarker = "// BeePlayer HDR scopes ABI "

type HDRScopeMode int

const (
	HDRScopeLuminance HDRScopeMode = iota
	HDRScopeFalseColor
	HDRScopeGamut
	HDRScopeWaveform
	HDRScopeParade
	HDRScopeVectorscope
	HDRScopeHistogram
)

type FalseColorScale int

const (
	FalseColorNits FalseColorScale = iota
	FalseColorIRE
)

type ScopeLayout int

const (
	ScopeLayoutCornerHUD ScopeLayout = iota
	ScopeLayoutFullCanvas
)

type ScopeTap int

const (
	ScopeTapPreLUT ScopeTap = iota
	ScopeTapPostLUT
)

type HDRTransfer int

const (
	HDRTransferPQ HDRTransfer = iota
	HDRTransferHLG
	HDRTransferSDR
)

type HDRPrimaries int

const (
	HDRPrimariesBT2020 HDRPrimaries = iota
	HDRPrimariesP3D65
	HDRPrimariesBT709
)

type HDRScopesOptions struct {
	Mode      HDRScopeMode
	Transfer  HDRTransfer
	Primaries HDRPrimaries
	// PeakNits calibrates HLG display luminance or SDR reference white. PQ
	// is absolute. Zero selects 1000 nits for HLG or 100 nits for SDR.
	PeakNits        float64
	FalseColorScale FalseColorScale
	Layout          ScopeLayout
	Tap             ScopeTap
	// Scopes lists panels in display order. Empty selects Mode.
	Scopes []HDRScopeMode
}

// Equal compares all rendering options, including panel order.
func (o HDRScopesOptions) Equal(other HDRScopesOptions) bool {
	return o.Mode == other.Mode && o.Transfer == other.Transfer &&
		o.Primaries == other.Primaries && o.PeakNits == other.PeakNits &&
		o.FalseColorScale == other.FalseColorScale && o.Layout == other.Layout &&
		o.Tap == other.Tap && slices.Equal(o.Scopes, other.Scopes)
}

// ValidateHDRScopesABI is suitable for checking a catalog descriptor before
// loading the associated shader.
func ValidateHDRScopesABI(abi int) error {
	if abi != HDRScopesABI {
		return fmt.Errorf("HDR scopes ABI %d is incompatible with ABI %d", abi, HDRScopesABI)
	}
	return nil
}

// ValidateHDRScopesShader checks an installed shader's embedded ABI against
// the current host. Extension integrity is checked separately by extman.
func ValidateHDRScopesShader(shader []byte) error {
	first, _, found := bytes.Cut(shader, []byte("\n"))
	version, marked := strings.CutPrefix(strings.TrimRight(string(first), "\r"), hdrScopesMarker)
	abi, err := strconv.Atoi(version)
	if !found || !marked || err != nil {
		return fs.ErrInvalid
	}
	return ValidateHDRScopesABI(abi)
}

// HDRScopesShader generates a self-contained libplacebo .hook asset for
// gpu-next. Supply the transfer and primaries at the selected tap. MAIN
// measures source RGB and OUTPUT measures the converted display signal.
func HDRScopesShader(opts HDRScopesOptions) ([]byte, error) {
	if opts.Mode < HDRScopeLuminance || opts.Mode > HDRScopeHistogram ||
		opts.FalseColorScale < FalseColorNits || opts.FalseColorScale > FalseColorIRE ||
		opts.Layout < ScopeLayoutCornerHUD || opts.Layout > ScopeLayoutFullCanvas ||
		opts.Tap < ScopeTapPreLUT || opts.Tap > ScopeTapPostLUT ||
		opts.Transfer < HDRTransferPQ || opts.Transfer > HDRTransferSDR ||
		opts.Primaries < HDRPrimariesBT2020 || opts.Primaries > HDRPrimariesBT709 ||
		math.IsNaN(opts.PeakNits) || math.IsInf(opts.PeakNits, 0) || opts.PeakNits < 0 || opts.PeakNits > 10000 ||
		opts.PeakNits > 0 && opts.PeakNits < 1 {
		return nil, fs.ErrInvalid
	}
	modes := opts.Scopes
	if len(modes) == 0 {
		modes = []HDRScopeMode{opts.Mode}
	}
	var enabled [HDRScopeHistogram + 1]bool
	var order []string
	for _, mode := range modes {
		if mode < HDRScopeLuminance || mode > HDRScopeHistogram || enabled[mode] {
			return nil, fs.ErrInvalid
		}
		enabled[mode] = true
		order = append(order, strconv.Itoa(int(mode)))
	}
	peak := opts.PeakNits
	if peak == 0 {
		peak = 1000
		if opts.Transfer == HDRTransferSDR {
			peak = 100
		}
	}
	xyzMatrices := [...]string{
		"mat3(0.636958,0.262700,0.000000, 0.144617,0.677998,0.028073, 0.168881,0.059302,1.060985)",
		"mat3(0.486571,0.228975,0.000000, 0.265668,0.691739,0.045113, 0.198217,0.079287,1.043944)",
		"mat3(0.412391,0.212639,0.019331, 0.357584,0.715169,0.119195, 0.180481,0.072192,0.950532)",
	}
	defines := fmt.Sprintf("#define BEE_MODE %d\n#define BEE_TRANSFER %d\n#define BEE_PEAK %.6f\n#define BEE_XYZ %s\n",
		modes[0], opts.Transfer, peak, xyzMatrices[opts.Primaries])
	columns := min(3, len(modes))
	if len(modes) == 4 {
		columns = 2
	}
	defines += fmt.Sprintf("#define BEE_IRE %d\n#define BEE_CANVAS %d\n#define BEE_COUNT %d\n#define BEE_COLS %d\n#define BEE_ROWS %d\n",
		opts.FalseColorScale, opts.Layout, len(modes), columns, (len(modes)+columns-1)/columns)
	// Use just the storage needed by the requested panels. One reset
	// invocation clears one element of each active array.
	var storage, clear strings.Builder
	storage.WriteString(hdrStorage)
	maxBins := 1
	for _, bins := range []struct {
		mode        HDRScopeMode
		macro, name string
		size        int
	}{
		{HDRScopeGamut, "GAMUT", "bee_xy_bins", 64 * 64},
		{HDRScopeWaveform, "WAVEFORM", "bee_wave_bins", 256 * 256},
		{HDRScopeParade, "PARADE", "bee_parade_bins", 3 * 128 * 256},
		{HDRScopeVectorscope, "VECTORSCOPE", "bee_cbcr_bins", 256 * 256},
		{HDRScopeHistogram, "HISTOGRAM", "bee_rgb_bins", 3 * 256},
	} {
		if !enabled[bins.mode] {
			defines += "#define BEE_" + bins.macro + " 0\n"
			continue
		}
		defines += "#define BEE_" + bins.macro + " 1\n"
		fmt.Fprintf(&storage, "//!VAR uint %s[%d]\n", bins.name, bins.size)
		fmt.Fprintf(&clear, "    if (bin < %du) %s[bin] = 0u;\n", bins.size, bins.name)
		maxBins = max(maxBins, bins.size)
	}
	if enabled[HDRScopeHistogram] {
		storage.WriteString("//!VAR uint bee_clips[6]\n")
		clear.WriteString("    if (bin < 6u) bee_clips[bin] = 0u;\n")
	}
	// Only the luminance panel and the legacy nits strip need extrema.
	nitsStrip := len(modes) == 1 && opts.Layout == ScopeLayoutCornerHUD &&
		(enabled[HDRScopeGamut] || enabled[HDRScopeFalseColor] && opts.FalseColorScale == FalseColorNits)
	if enabled[HDRScopeLuminance] || nitsStrip {
		defines += "#define BEE_RANGE 1\n"
	} else {
		defines += "#define BEE_RANGE 0\n"
	}
	hook := "//!HOOK MAIN\n"
	if opts.Tap == ScopeTapPostLUT {
		hook = "//!HOOK OUTPUT\n"
	}
	var shader strings.Builder
	fmt.Fprintf(&shader, "%s%d\n%s\n", hdrScopesMarker, HDRScopesABI, storage.String())
	shader.WriteString(hook)
	fmt.Fprintf(&shader, hdrReset, (maxBins+63)/64, clear.String())
	shader.WriteString(hook + hdrAnalyzeHeader + defines + hdrColorMath + hdrAnalyze)
	shader.WriteString(hook + hdrDisplayHeader + defines + hdrColorMath)
	fmt.Fprintf(&shader, "const int bee_modes[BEE_COUNT] = int[BEE_COUNT](%s);\n", strings.Join(order, ", "))
	shader.WriteString(hdrDisplay)
	return []byte(shader.String()), nil
}

// Unsigned millinits permit portable integer atomic reductions.
const hdrStorage = `//!BUFFER BEE_HDR_STATS
//!STORAGE
//!VAR uint bee_min_millinits
//!VAR uint bee_max_millinits
`

const hdrReset = `//!BIND BEE_HDR_STATS
//!SAVE BEE_HDR_RESET
//!WIDTH %d
//!HEIGHT 1
//!COMPONENTS 1
//!COMPUTE 1 1 8 8
//!DESC BeePlayer HDR scopes reset

void hook() {
    uint bin = gl_WorkGroupID.x * 64u + gl_LocalInvocationIndex;
%s    if (bin == 0u) {
        bee_min_millinits = 10000000u;
        bee_max_millinits = 0u;
    }
    if (gl_LocalInvocationIndex == 0u)
        imageStore(out_image, ivec2(gl_WorkGroupID.xy), vec4(1.0));
}

`

const hdrAnalyzeHeader = `//!BIND HOOKED
//!BIND BEE_HDR_STATS
//!BIND BEE_HDR_RESET
//!SAVE BEE_HDR_TILES
//!WIDTH HOOKED.w 8 / 1 +
//!HEIGHT HOOKED.h 8 / 1 +
//!COMPONENTS 1
//!COMPUTE 1 1 8 8
//!DESC BeePlayer HDR scopes measure

`

const hdrColorMath = `
vec3 bee_y_weights() {
    return vec3(BEE_XYZ[0].y, BEE_XYZ[1].y, BEE_XYZ[2].y);
}

vec3 bee_nits(vec3 rgb) {
    rgb = clamp(rgb, 0.0, 1.0);
#if BEE_TRANSFER == 0
    vec3 p = pow(rgb, vec3(1.0 / 78.84375));
    return 10000.0 * pow(max(p - 0.8359375, vec3(0.0)) /
        max(18.8515625 - 18.6875 * p, vec3(0.000001)), vec3(1.0 / 0.1593017578125));
#elif BEE_TRANSFER == 1
    vec3 scene = mix(rgb * rgb / 3.0, (exp((rgb - 0.55991073) / 0.17883277) + 0.28466892) / 12.0,
        step(vec3(0.5), rgb));
    float y = max(dot(scene, bee_y_weights()), 0.000001);
    float gamma = 1.2 + 0.42 * log(BEE_PEAK / 1000.0) / log(10.0);
    return scene * pow(y, max(1.0, gamma) - 1.0) * BEE_PEAK;
#else
    return pow(rgb, vec3(2.4)) * BEE_PEAK;
#endif
}

vec3 bee_paint(vec3 color) {
#if BEE_TRANSFER == 0
    vec3 p = pow(color * 0.016, vec3(0.1593017578125));
    return pow((0.8359375 + 18.8515625 * p) / (1.0 + 18.6875 * p), vec3(78.84375));
#elif BEE_TRANSFER == 1
    vec3 p = color * 0.2;
    return mix(sqrt(3.0 * p), 0.17883277 * log(max(12.0 * p - 0.28466892, vec3(0.000001))) + 0.55991073,
        step(vec3(1.0 / 12.0), p));
#else
    return pow(color, vec3(1.0 / 2.4));
#endif
}

float bee_log_nits(float nits) {
    return clamp((log2(max(nits, 0.01)) / log2(10.0) + 2.0) / 6.0, 0.0, 1.0);
}

vec2 bee_cbcr(vec3 rgb, vec3 weights) {
    return (rgb.br - dot(rgb, weights)) / (2.0 * (1.0 - weights.br));
}

// Panel coordinates have their origin at bottom left.
int bee_bin(vec2 p, int width) {
    ivec2 dims = ivec2(width, 256);
    ivec2 cell = clamp(ivec2(p * vec2(dims)), ivec2(0), dims - 1);
    return cell.y * width + cell.x;
}
`

const hdrAnalyze = `
#if BEE_RANGE
shared uint bee_local_min;
shared uint bee_local_max;
#endif

void hook() {
#if BEE_RANGE
    if (gl_LocalInvocationIndex == 0u) {
        bee_local_min = 10000000u;
        bee_local_max = 0u;
    }
    barrier();
#endif
    ivec2 pixel = ivec2(gl_GlobalInvocationID.xy);
    ivec2 dimensions = ivec2(HOOKED_size);
    if (all(lessThan(pixel, dimensions))) {
        vec2 uv = (vec2(pixel) + 0.5) / vec2(dimensions);
        vec3 rgb = HOOKED_tex(uv).rgb;
        if (!any(isnan(rgb)) && !any(isinf(rgb))) {
            rgb = clamp(rgb, 0.0, 1.0);
#if BEE_RANGE || BEE_GAMUT || (BEE_WAVEFORM && BEE_TRANSFER != 2)
            vec3 nits = bee_nits(rgb);
            float light = clamp(dot(nits, bee_y_weights()), 0.0, 10000.0);
#endif
#if BEE_RANGE
            uint level = uint(light * 1000.0 + 0.5);
            atomicMin(bee_local_min, level);
            atomicMax(bee_local_max, level);
#endif
#if BEE_GAMUT
            if (light > 0.01 && all(equal(pixel % 4, ivec2(0)))) {
                vec3 xyz = BEE_XYZ * nits;
                vec2 xy = xyz.xy / max(xyz.x + xyz.y + xyz.z, 0.000001);
                uvec2 bucket = uvec2(clamp(xy * vec2(80.0, 64.0 / 0.9), 0.0, 63.0));
                atomicAdd(bee_xy_bins[bucket.y * 64u + bucket.x], 1u);
            }
#endif
#if BEE_WAVEFORM
#if BEE_TRANSFER == 2
            float signal = dot(rgb, bee_y_weights());
#else
            float signal = bee_log_nits(light);
#endif
            atomicAdd(bee_wave_bins[bee_bin(vec2(uv.x, signal), 256)], 1u);
#endif
#if BEE_VECTORSCOPE
            vec2 chroma = bee_cbcr(rgb, bee_y_weights());
            atomicAdd(bee_cbcr_bins[bee_bin(chroma / 1.30 + 0.5, 256)], 1u);
#endif
#if BEE_PARADE || BEE_HISTOGRAM
            for (int c = 0; c < 3; c++) {
#if BEE_PARADE
                atomicAdd(bee_parade_bins[c * 32768 + bee_bin(vec2(uv.x, rgb[c]), 128)], 1u);
#endif
#if BEE_HISTOGRAM
                int value = int(rgb[c] * 255.0 + 0.5);
                atomicAdd(bee_rgb_bins[c * 256 + value], 1u);
                // Count actual rail hits separately from near-black/white bins.
                if (rgb[c] <= 0.0) atomicAdd(bee_clips[c], 1u);
                if (rgb[c] >= 1.0) atomicAdd(bee_clips[3 + c], 1u);
#endif
            }
#endif
        }
    }
#if BEE_RANGE
    barrier();
#endif
    if (gl_LocalInvocationIndex == 0u) {
#if BEE_RANGE
        atomicMin(bee_min_millinits, bee_local_min);
        atomicMax(bee_max_millinits, bee_local_max);
#endif
        float reset = BEE_HDR_RESET_tex(vec2(0.5)).r;
        imageStore(out_image, ivec2(gl_WorkGroupID.xy), vec4(reset));
    }
}

`

const hdrDisplayHeader = `//!BIND HOOKED
//!BIND BEE_HDR_STATS
//!BIND BEE_HDR_TILES
//!DESC BeePlayer HDR scopes display

`

const hdrDisplay = `
vec3 bee_false_color(float nits) {
    if (nits < 0.01) return vec3(0.10, 0.00, 0.12);
    if (nits < 1.0)  return vec3(0.10, 0.08, 0.75);
    if (nits < 10.0) return vec3(0.00, 0.65, 0.95);
    if (nits < 100.0) return vec3(0.00, 0.80, 0.28);
    if (nits < 203.0) return vec3(0.92, 0.90, 0.02);
    if (nits < 600.0) return vec3(0.95, 0.36, 0.02);
    if (nits < 1000.0) return vec3(0.94, 0.02, 0.02);
    if (nits < 4000.0) return vec3(0.90, 0.08, 0.85);
    if (nits < 10000.0) return vec3(0.65, 0.18, 1.0);
    return vec3(1.0);
}

vec3 bee_exposure(vec3 rgb) {
#if BEE_IRE
    float ire = 100.0 * dot(clamp(rgb, 0.0, 1.0), bee_y_weights());
    if (ire < 3.0) return vec3(0.25, 0.0, 0.55);
    if (ire < 10.0) return vec3(0.0, 0.15, 0.95);
    if (ire < 41.0) return vec3(0.20);
    if (ire < 46.0) return vec3(0.1, 0.85, 0.2); // mid-gray
    if (ire < 52.0) return vec3(0.38);
    if (ire <= 58.0) return vec3(1.0, 0.36, 0.60); // skin
    if (ire < 90.0) return vec3(0.65);
    if (ire < 98.0) return vec3(1.0, 0.85, 0.0);
    return vec3(1.0, 0.02, 0.01);
#else
    return bee_false_color(dot(bee_nits(rgb), bee_y_weights()));
#endif
}

vec3 bee_range(float x) {
    float low = bee_log_nits(float(bee_min_millinits) / 1000.0);
    float high = bee_log_nits(float(bee_max_millinits) / 1000.0);
    if (abs(x - low) < 0.003 || abs(x - high) < 0.003)
        return vec3(1.0);
    return bee_false_color(pow(10.0, x * 6.0 - 2.0)) * 0.55;
}

float bee_segment(vec2 p, vec2 a, vec2 b) {
    vec2 ab = b - a;
    return length(p - a - clamp(dot(p - a, ab) / max(dot(ab, ab), 0.000001), 0.0, 1.0) * ab);
}

float bee_density(uint hits) {
    return min(log2(1.0 + float(hits)) / 8.0, 1.0);
}

#if BEE_GAMUT
float bee_triangle(vec2 p, vec2 a, vec2 b, vec2 c) {
    return min(bee_segment(p, a, b), min(bee_segment(p, b, c), bee_segment(p, c, a)));
}

vec3 bee_gamut(vec2 panel) {
    vec2 p = panel * vec2(0.8, 0.9);
    ivec2 bin = clamp(ivec2(panel * 64.0), ivec2(0), ivec2(63));
    if (bee_triangle(p, vec2(.708,.292), vec2(.170,.797), vec2(.131,.046)) < .003)
        return vec3(.4, .55, 1.0);
    if (bee_triangle(p, vec2(.680,.320), vec2(.265,.690), vec2(.150,.060)) < .003)
        return vec3(.8, .45, .7);
    if (bee_triangle(p, vec2(.640,.330), vec2(.300,.600), vec2(.150,.060)) < .003)
        return vec3(.95, .75, .3);
    return vec3(.018) + vec3(0.0, .8, .9) * bee_density(bee_xy_bins[bin.y * 64 + bin.x]);
}
#endif

// SDR and parade: 0-100 IRE in steps of 10. HDR waveform: one
// division per decade from 0.01 to 10000 nits. Mark both clip rails.
vec3 bee_graticule(float y, float steps, float height) {
    float dy = abs(y - round(y * steps) / steps) * height;
    if (min(y, 1.0-y) * height < 1.5)
        return vec3(.55, .12, .08);
    return vec3(dy < .75 ? .14 : .014);
}

#if BEE_VECTORSCOPE
vec3 bee_vectorscope(vec2 panel, vec2 size) {
    // Keep the polar graticule circular in non-square panels.
    vec2 p = (panel - 0.5) * size / min(size.x, size.y) * 1.30;
    if (max(abs(p.x), abs(p.y)) > 0.65) return vec3(.014);
    float ink = bee_density(bee_cbcr_bins[bee_bin(p / 1.30 + 0.5, 256)]);
    float radius = length(p);
    float stroke = max(.002, .9 / min(size.x, size.y));
    vec3 grid = vec3(.014);
    // 75% and 100% saturation rings, Cb horizontal, Cr vertical.
    if (min(abs(radius - .375), abs(radius - .5)) < stroke ||
        min(abs(p.x), abs(p.y)) < stroke)
        grid = vec3(.15);
    // Skin-tone I-Line at 123 degrees from +Cb.
    if (bee_segment(p, vec2(0.0), .60 * vec2(-.544639, .838671)) < stroke)
        grid = vec3(.9, .53, .29);
    const vec3 bars[6] = vec3[6](vec3(1,0,0),vec3(1,1,0),vec3(0,1,0),
                                  vec3(0,1,1),vec3(0,0,1),vec3(1,0,1));
    for (int i = 0; i < 6; i++) {
        vec2 bt709 = abs(p - bee_cbcr(bars[i], vec3(.2126,.7152,.0722)));
        vec2 bt2020 = abs(p - bee_cbcr(bars[i], vec3(.2627,.6780,.0593)));
        if (abs(max(bt709.x, bt709.y) - .023) < stroke)
            grid = .15 + .75 * bars[i];
        if (abs(max(bt2020.x, bt2020.y) - .016) < stroke)
            grid = .15 + .45 * bars[i];
    }
    return grid + vec3(.2, 1.0, .75) * ink;
}
#endif

#if BEE_HISTOGRAM
vec3 bee_histogram(vec2 p) {
    int bin = clamp(int(p.x * 256.0), 0, 255);
    vec3 color = vec3(.014);
    float ceiling = log2(1.0 + float(HOOKED_size.x) * float(HOOKED_size.y));
    for (int c = 0; c < 3; c++) {
        float hits = float(bee_rgb_bins[256 * c + bin]);
        if (p.y < log2(1.0 + hits) / max(ceiling, 1.0))
            color[c] = .82;
        // Separate shadow and highlight warnings, colored by clipped channel.
        if (p.y > .93 && ((p.x < .065 && bee_clips[c] > 0u) ||
                         (p.x > .935 && bee_clips[3+c] > 0u)))
            color[c] = 1.0;
    }
    return color;
}
#endif

vec3 bee_panel(int mode, vec2 p, vec2 size) {
    if (mode == 0) return bee_range(p.x);
    if (mode == 1) {
        vec2 uv = vec2(p.x, 1.0 - p.y);
        return bee_exposure(HOOKED_tex(uv).rgb);
    }
#if BEE_GAMUT
    if (mode == 2) return bee_gamut(p);
#endif
#if BEE_WAVEFORM
    if (mode == 3) {
        vec3 grid = bee_graticule(p.y, BEE_TRANSFER == 2 ? 10.0 : 6.0, size.y);
        return grid + vec3(.45, 1.0, .74) * bee_density(bee_wave_bins[bee_bin(p, 256)]);
    }
#endif
#if BEE_PARADE
    if (mode == 4) {
        int c = min(int(3.0 * p.x), 2);
        vec2 q = vec2(3.0 * p.x - float(c), p.y);
        if (min(q.x, 1.0-q.x) * size.x < 3.0) return vec3(.28);
        vec3 grid = bee_graticule(p.y, 10.0, size.y);
        grid[c] += bee_density(bee_parade_bins[c * 32768 + bee_bin(q, 128)]);
        return grid;
    }
#endif
#if BEE_VECTORSCOPE
    if (mode == 5) return bee_vectorscope(p, size);
#endif
#if BEE_HISTOGRAM
    if (mode == 6) return bee_histogram(p);
#endif
    return vec3(.014);
}

vec4 hook() {
    vec2 uv = HOOKED_pos;
    vec4 source_pixel = HOOKED_tex(uv);
    if (BEE_HDR_TILES_tex(vec2(0.5)).r < 0.5)
        return source_pixel;
    vec2 grid = vec2(BEE_COLS, BEE_ROWS);
#if BEE_CANVAS
    vec2 extent = vec2(1.0);
    vec2 origin = vec2(0.0);
#else
#if BEE_COUNT == 1 && BEE_MODE <= 2
    // Preserve the original full-image false color and luminance strip.
    if (uv.y > .94 && uv.y < .98 && uv.x > .025 && uv.x < .975) {
        float fraction = (uv.x - .025) / .95;
#if BEE_MODE == 1 && BEE_IRE
        return vec4(bee_paint(bee_exposure(vec3(fraction))), source_pixel.a);
#else
        return vec4(bee_paint(bee_range(fraction)), source_pixel.a);
#endif
    }
#if BEE_MODE == 0
    return source_pixel;
#elif BEE_MODE == 1
    return vec4(bee_paint(bee_exposure(source_pixel.rgb)), source_pixel.a);
#endif
#endif
    vec2 extent = min(vec2(.95, .84), grid * vec2(.32, .36));
    vec2 origin = vec2(.025, .07);
#endif
    vec2 tile = (uv - origin) / extent * grid;
    if (any(lessThan(tile, vec2(0.0))) || any(greaterThanEqual(tile, grid)))
        return source_pixel;
    int index = int(tile.y) * BEE_COLS + int(tile.x);
    vec2 size = max(vec2(HOOKED_size) * extent / grid, vec2(1.0));
    vec2 p = fract(tile);
    p.y = 1.0 - p.y;
    vec3 fill = vec3(.008);
    if (index < BEE_COUNT)
        fill = bee_panel(bee_modes[index], p, size);
    vec3 painted = bee_paint(clamp(fill, 0.0, 1.0));
#if BEE_CANVAS
    return vec4(painted, 1.0);
#else
    return vec4(mix(source_pixel.rgb, painted, .87), source_pixel.a);
#endif
}
`
