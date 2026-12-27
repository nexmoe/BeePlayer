package extman

import (
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func TestHDRScopesABIAndModes(t *testing.T) {
	if HDRScopesABI != 2 || ValidateHDRScopesABI(2) != nil {
		t.Fatal("expected ABI 2")
	}
	for _, abi := range []int{0, 1, 3} {
		if ValidateHDRScopesABI(abi) == nil {
			t.Errorf("accepted ABI %d", abi)
		}
	}
	for _, shader := range []string{"", "//!HOOK MAIN\n", hdrScopesMarker + "1\n", hdrScopesMarker + "3\n", hdrScopesMarker + "2"} {
		if ValidateHDRScopesShader([]byte(shader)) == nil {
			t.Errorf("accepted invalid shader header %q", shader)
		}
	}
	legacy := HDRScopesOptions{Mode: HDRScopeFalseColor, Transfer: HDRTransferPQ, Primaries: HDRPrimariesBT2020, PeakNits: 1000}
	if copy := legacy; !copy.Equal(legacy) {
		t.Fatal("single-mode copy differs")
	}
	for _, invalid := range []HDRScopesOptions{
		{Mode: -1}, {Mode: HDRScopeHistogram + 1}, {Transfer: -1}, {Primaries: 6},
		{PeakNits: math.NaN()}, {PeakNits: math.Inf(1)}, {PeakNits: .1}, {PeakNits: 12000},
		{Layout: 2}, {Tap: -1}, {FalseColorScale: 2},
		{Scopes: []HDRScopeMode{HDRScopeWaveform, HDRScopeWaveform}},
		{Scopes: []HDRScopeMode{HDRScopeHistogram + 1}},
	} {
		if _, err := HDRScopesShader(invalid); err == nil {
			t.Errorf("accepted invalid options: %+v", invalid)
		}
	}
}

func TestHDRScopesOptionsEqual(t *testing.T) {
	a := HDRScopesOptions{Scopes: []HDRScopeMode{HDRScopeWaveform, HDRScopeParade}}
	b := HDRScopesOptions{Scopes: []HDRScopeMode{HDRScopeWaveform, HDRScopeParade}}
	if !a.Equal(b) || !(HDRScopesOptions{}).Equal(HDRScopesOptions{Scopes: []HDRScopeMode{}}) {
		t.Fatal("equal panels should not trigger shader regeneration")
	}
	b.Scopes[0], b.Scopes[1] = b.Scopes[1], b.Scopes[0]
	if a.Equal(b) {
		t.Fatal("panel order was ignored")
	}
	for _, changed := range []HDRScopesOptions{
		{Mode: 1}, {Transfer: 1}, {Primaries: 1}, {PeakNits: 1},
		{FalseColorScale: 1}, {Layout: 1}, {Tap: 1}, {Scopes: []HDRScopeMode{0}},
	} {
		if changed.Equal(HDRScopesOptions{}) {
			t.Errorf("ignored change %+v", changed)
		}
	}
}

func scopeCases() []HDRScopesOptions {
	var cases []HDRScopesOptions
	for transfer := HDRTransferPQ; transfer <= HDRTransferSDR; transfer++ {
		for mode := HDRScopeLuminance; mode <= HDRScopeHistogram; mode++ {
			cases = append(cases, HDRScopesOptions{Mode: mode, Transfer: transfer, Primaries: HDRPrimaries(mode % 3)})
		}
	}
	return append(cases,
		HDRScopesOptions{Mode: HDRScopeFalseColor, FalseColorScale: FalseColorIRE, Transfer: HDRTransferSDR},
		HDRScopesOptions{Scopes: []HDRScopeMode{HDRScopeWaveform, HDRScopeVectorscope}, Layout: ScopeLayoutFullCanvas, Tap: ScopeTapPostLUT, Transfer: HDRTransferHLG, PeakNits: 600},
		HDRScopesOptions{Scopes: []HDRScopeMode{HDRScopeLuminance, HDRScopeFalseColor, HDRScopeGamut, HDRScopeWaveform, HDRScopeParade, HDRScopeVectorscope, HDRScopeHistogram}, FalseColorScale: FalseColorIRE},
	)
}

func checkScopeMarkers(t *testing.T, source string, markers ...string) {
	t.Helper()
	for _, marker := range markers {
		if !strings.Contains(source, marker) {
			t.Errorf("missing %q", marker)
		}
	}
}

func TestHDRScopeDirectives(t *testing.T) {
	validDefine := regexp.MustCompile(`^#define BEE_[A-Z_]+ (?:[0-9]+(?:\.[0-9]+)?|mat3\([0-9., ]+\))$`)
	for _, opts := range scopeCases() {
		data, err := HDRScopesShader(opts)
		if err != nil {
			t.Fatal(err)
		}
		if err := ValidateHDRScopesShader(data); err != nil {
			t.Fatal(err)
		}
		source := string(data)
		hook := "//!HOOK MAIN\n"
		if opts.Tap == ScopeTapPostLUT {
			hook = "//!HOOK OUTPUT\n"
		}
		if strings.Count(source, hook) != 3 || strings.Count(source, "//!COMPUTE 1 1 8 8\n") != 2 ||
			strings.Count(source, "//!BIND BEE_HDR_STATS\n") != 3 || strings.Contains(source, "%!") ||
			strings.Contains(source, "NaN") || strings.Contains(source, "Inf") {
			t.Fatalf("invalid directives or literals for %+v", opts)
		}
		checkScopeMarkers(t, source, "//!BUFFER BEE_HDR_STATS\n//!STORAGE", "//!SAVE BEE_HDR_RESET", "//!BIND BEE_HDR_RESET", "//!SAVE BEE_HDR_TILES", "//!BIND BEE_HDR_TILES")
		for _, pass := range strings.Split(source, hook)[1:] {
			depth := 0
			for _, ch := range pass {
				switch ch {
				case '{':
					depth++
				case '}':
					depth--
				}
				if depth < 0 {
					t.Fatalf("unmatched brace for %+v", opts)
				}
			}
			if depth != 0 {
				t.Fatalf("unclosed brace for %+v", opts)
			}
			for line := range strings.SplitSeq(pass, "\n") {
				if strings.HasPrefix(line, "#define") && !validDefine.MatchString(line) {
					t.Errorf("invalid macro %q", line)
				}
			}
		}
		if opts.Scopes == nil {
			checkScopeMarkers(t, source, fmt.Sprintf("#define BEE_MODE %d\n", opts.Mode))
			switch opts.Mode {
			case HDRScopeLuminance:
				checkScopeMarkers(t, source, "atomicMin", "atomicMax", "#define BEE_RANGE 1")
			case HDRScopeFalseColor:
				checkScopeMarkers(t, source, fmt.Sprintf("#define BEE_IRE %d", opts.FalseColorScale), "ire < 41.0", "ire <= 58.0", "nits < 0.01", "nits < 10000.0")
			case HDRScopeGamut:
				checkScopeMarkers(t, source, "//!VAR uint bee_xy_bins[4096]", "atomicAdd(bee_xy_bins")
			case HDRScopeWaveform:
				checkScopeMarkers(t, source, "//!VAR uint bee_wave_bins[65536]", "atomicAdd(bee_wave_bins", "bee_log_nits(light)", "bee_graticule")
			case HDRScopeParade:
				checkScopeMarkers(t, source, "//!VAR uint bee_parade_bins[98304]", "atomicAdd(bee_parade_bins", "c * 32768")
			case HDRScopeVectorscope:
				checkScopeMarkers(t, source, "//!VAR uint bee_cbcr_bins[65536]", "atomicAdd(bee_cbcr_bins", "bt709", "bt2020", "radius - .375", "radius - .5", "I-Line")
			case HDRScopeHistogram:
				checkScopeMarkers(t, source, "//!VAR uint bee_rgb_bins[768]", "//!VAR uint bee_clips[6]", "atomicAdd(bee_rgb_bins", "atomicAdd(bee_clips")
			}
		} else if opts.Tap == ScopeTapPostLUT {
			checkScopeMarkers(t, source, "#define BEE_CANVAS 1", "#define BEE_PEAK 600.000000", "#define BEE_COUNT 2", "int[BEE_COUNT](3, 5)", "//!VAR uint bee_wave_bins", "//!VAR uint bee_cbcr_bins")
			if strings.Contains(source, "//!VAR uint bee_parade_bins") {
				t.Fatal("allocated unused parade storage")
			}
		}
	}
}

// Compile each actual pass, including storage members declared by this
// shader's //!VAR directives. The tests above also run without a GLSL SDK.
func TestHDRScopesGLSLCompiles(t *testing.T) {
	glslc, err := exec.LookPath("glslc")
	if err != nil {
		t.Skip("glslc is unavailable")
	}
	dir := t.TempDir()
	const bindings = `};
layout(binding=1) uniform sampler2D src;
layout(binding=2) uniform sampler2D scratch_image;
#define HOOKED_tex(p) texture(src, p)
#define HOOKED_size vec2(textureSize(src, 0))
#define HOOKED_pos vec2(0.5)
#define BEE_HDR_RESET_tex(p) texture(scratch_image, p)
#define BEE_HDR_TILES_tex(p) texture(scratch_image, p)
`
	for _, opts := range scopeCases() {
		shader, err := HDRScopesShader(opts)
		if err != nil {
			t.Fatal(err)
		}
		parts := strings.Split(string(shader), "//!HOOK ")
		if len(parts) != 4 {
			t.Fatal("expected reset, measure and display")
		}
		header := "#version 450\nlayout(std430, binding=0) coherent buffer Stats {\n"
		for line := range strings.SplitSeq(parts[0], "\n") {
			if member, ok := strings.CutPrefix(line, "//!VAR "); ok {
				header += member + ";\n"
			}
		}
		for i, source := range parts[1:] {
			stage := "fragment"
			preamble := header + bindings
			main := "layout(location=0) out vec4 color; void main() { color = hook(); }"
			if i < 2 {
				stage = "compute"
				preamble += "layout(local_size_x=8,local_size_y=8) in;\nlayout(r32f,binding=3) uniform writeonly image2D out_image;\n"
				main = "void main() { hook(); }"
			}
			file := filepath.Join(dir, "shader.glsl")
			if err := os.WriteFile(file, []byte(preamble+"//!HOOK "+source+"\n"+main), 0600); err != nil {
				t.Fatal(err)
			}
			if output, err := exec.CommandContext(t.Context(), glslc, "-fshader-stage="+stage, "-o", filepath.Join(dir, "out.spv"), file).CombinedOutput(); err != nil {
				t.Fatalf("%+v, pass %d: %v\n%s", opts, i, err, output)
			}
		}
	}
}
