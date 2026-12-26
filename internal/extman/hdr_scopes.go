package extman

import (
	"bytes"
	"fmt"
	"io/fs"
	"math"
	"strconv"
	"strings"
)

const HDRScopesABI = 1

const hdrScopesMarker = "// BeePlayer HDR scopes ABI "

type HDRScopeMode int

const (
	HDRScopeLuminance HDRScopeMode = iota
	HDRScopeFalseColor
	HDRScopeGamut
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
	PeakNits float64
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
// gpu-next. Its MAIN hook sees source RGB before linearization and tone
// mapping. Pass the transfer and primaries of that input when mounting it.
func HDRScopesShader(opts HDRScopesOptions) ([]byte, error) {
	if opts.Mode < HDRScopeLuminance || opts.Mode > HDRScopeGamut ||
		opts.Transfer < HDRTransferPQ || opts.Transfer > HDRTransferSDR ||
		opts.Primaries < HDRPrimariesBT2020 || opts.Primaries > HDRPrimariesBT709 ||
		math.IsNaN(opts.PeakNits) || math.IsInf(opts.PeakNits, 0) || opts.PeakNits < 0 || opts.PeakNits > 10000 ||
		opts.PeakNits > 0 && opts.PeakNits < 1 {
		return nil, fs.ErrInvalid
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
		opts.Mode, opts.Transfer, peak, xyzMatrices[opts.Primaries])
	return []byte(fmt.Sprintf("%s%d\n", hdrScopesMarker, HDRScopesABI) +
		hdrStorage + hdrReset + hdrAnalyzeHeader + defines + hdrColorMath + hdrAnalyze +
		hdrDisplayHeader + defines + hdrColorMath + hdrDisplay), nil
}

// ABI 1 storage uses unsigned millinits so GLSL can reduce luminance with
// portable integer atomics. Chromaticity bins cover x=[0,.8], y=[0,.9].
const hdrStorage = `//!BUFFER BEE_HDR_STATS
//!STORAGE
//!VAR uint bee_min_millinits
//!VAR uint bee_max_millinits
//!VAR uint bee_xy_bins[4096]

`

const hdrReset = `//!HOOK MAIN
//!BIND BEE_HDR_STATS
//!SAVE BEE_HDR_RESET
//!WIDTH 1
//!HEIGHT 1
//!COMPONENTS 1
//!COMPUTE 1 1 8 8
//!DESC BeePlayer HDR scopes reset

void hook() {
    for (uint bin = gl_LocalInvocationIndex; bin < 4096u; bin += 64u)
        bee_xy_bins[bin] = 0u;
    if (gl_LocalInvocationIndex == 0u) {
        bee_min_millinits = 10000000u;
        bee_max_millinits = 0u;
        imageStore(out_image, ivec2(0), vec4(1.0));
    }
}

`

const hdrAnalyzeHeader = `//!HOOK MAIN
//!BIND HOOKED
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
`

const hdrAnalyze = `
shared uint bee_local_min;
shared uint bee_local_max;

void hook() {
    if (gl_LocalInvocationIndex == 0u) {
        bee_local_min = 10000000u;
        bee_local_max = 0u;
    }
    barrier();
    ivec2 pixel = ivec2(gl_WorkGroupID.xy * 8u + gl_LocalInvocationID.xy);
    ivec2 dimensions = ivec2(HOOKED_size);
    if (all(lessThan(pixel, dimensions))) {
        vec3 nits = bee_nits(HOOKED_tex((vec2(pixel) + 0.5) / vec2(dimensions)).rgb);
        float light = clamp(dot(nits, bee_y_weights()), 0.0, 10000.0);
        if (!isnan(light)) {
            uint level = uint(light * 1000.0 + 0.5);
            atomicMin(bee_local_min, level);
            atomicMax(bee_local_max, level);
#if BEE_MODE == 2
            if (light > 0.01 && all(equal(pixel % 4, ivec2(0)))) {
                vec3 xyz = BEE_XYZ * nits;
                vec2 xy = xyz.xy / max(xyz.x + xyz.y + xyz.z, 0.000001);
                uvec2 bucket = uvec2(clamp(xy * vec2(80.0, 64.0 / 0.9), 0.0, 63.0));
                atomicAdd(bee_xy_bins[bucket.y * 64u + bucket.x], 1u);
            }
#endif
        }
    }
    barrier();
    if (gl_LocalInvocationIndex == 0u) {
        if (bee_local_max > 0u || bee_local_min == 0u) {
            atomicMin(bee_min_millinits, bee_local_min);
            atomicMax(bee_max_millinits, bee_local_max);
        }
        float reset = BEE_HDR_RESET_tex(vec2(0.5)).r;
        imageStore(out_image, ivec2(gl_WorkGroupID.xy), vec4(reset));
    }
}

`

const hdrDisplayHeader = `//!HOOK MAIN
//!BIND HOOKED
//!BIND BEE_HDR_STATS
//!BIND BEE_HDR_TILES
//!DESC BeePlayer HDR scopes overlay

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
    return vec3(0.90, 0.08, 0.85);
}

float bee_segment(vec2 p, vec2 a, vec2 b) {
    vec2 ab = b - a;
    return length(p - a - clamp(dot(p - a, ab) / dot(ab, ab), 0.0, 1.0) * ab);
}

float bee_triangle(vec2 p, vec2 a, vec2 b, vec2 c) {
    return min(bee_segment(p, a, b), min(bee_segment(p, b, c), bee_segment(p, c, a)));
}

vec4 hook() {
    vec4 input_pixel = HOOKED_tex(HOOKED_pos);
    vec2 uv = HOOKED_pos;
    if (BEE_HDR_TILES_tex(vec2(0.5)).r < 0.5)
        return input_pixel;
#if BEE_MODE == 1
    input_pixel.rgb = bee_paint(bee_false_color(dot(bee_nits(input_pixel.rgb), bee_y_weights())));
#elif BEE_MODE == 2
    vec2 panel = (uv - vec2(0.025, 0.07)) / vec2(0.32, 0.36);
    if (all(greaterThanEqual(panel, vec2(0.0))) && all(lessThan(panel, vec2(1.0)))) {
        panel.y = 1.0 - panel.y;
        vec2 p = panel * vec2(0.8, 0.9);
        uvec2 bin = uvec2(clamp(panel * 64.0, 0.0, 63.0));
        float hits = float(bee_xy_bins[bin.y * 64u + bin.x]);
        vec3 fill = mix(vec3(0.025), vec3(0.0, 0.8, 0.9), min(log2(1.0 + hits) / 8.0, 1.0));
        if (bee_triangle(p, vec2(.708,.292), vec2(.170,.797), vec2(.131,.046)) < .003)
            fill = vec3(.4, .55, 1.0);
        if (bee_triangle(p, vec2(.640,.330), vec2(.300,.600), vec2(.150,.060)) < .003)
            fill = vec3(.95, .75, .3);
        input_pixel.rgb = bee_paint(fill);
    }
#endif
    if (uv.y > 0.94 && uv.y < 0.98 && uv.x > 0.025 && uv.x < 0.975) {
        float fraction = (uv.x - 0.025) / 0.95;
        // Log scale from 0.01 to 10,000 nits.
        float low = (log2(max(float(bee_min_millinits) / 1000.0, 0.01)) / log2(10.0) + 2.0) / 6.0;
        float high = (log2(max(float(bee_max_millinits) / 1000.0, 0.01)) / log2(10.0) + 2.0) / 6.0;
        vec3 color = bee_false_color(pow(10.0, fraction * 6.0 - 2.0)) * 0.55;
        if (abs(fraction - low) < 0.003 || abs(fraction - high) < 0.003)
            color = vec3(1.0);
        input_pixel.rgb = bee_paint(color);
    }
    return input_pixel;
}
`
