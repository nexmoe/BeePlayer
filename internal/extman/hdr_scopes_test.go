package extman

import (
	"bytes"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestHDRScopesABIAndModes(t *testing.T) {
	for _, mode := range []HDRScopeMode{HDRScopeLuminance, HDRScopeFalseColor, HDRScopeGamut} {
		options := HDRScopesOptions{Mode: mode, Transfer: HDRTransferHLG, Primaries: HDRPrimariesP3D65}
		shader, err := HDRScopesShader(options)
		if err != nil {
			t.Fatal(err)
		}
		if err := ValidateHDRScopesShader(shader); err != nil {
			t.Fatal(err)
		}
		for _, marker := range []string{"//!BUFFER BEE_HDR_STATS", "//!STORAGE", "atomicMin", "atomicMax", "atomicAdd",
			"//!SAVE BEE_HDR_TILES", "//!BIND BEE_HDR_TILES", fmt.Sprintf("#define BEE_MODE %d", mode), "#define BEE_PEAK 1000.000000"} {
			if !bytes.Contains(shader, []byte(marker)) {
				t.Errorf("mode %d missing %q", mode, marker)
			}
		}
	}
	if err := ValidateHDRScopesABI(HDRScopesABI + 1); err == nil {
		t.Fatal("accepted incompatible ABI")
	}
	for _, shader := range []string{"", "//!HOOK MAIN\n", hdrScopesMarker + "2\n"} {
		if err := ValidateHDRScopesShader([]byte(shader)); err == nil {
			t.Fatalf("accepted missing or incompatible ABI: %q", shader)
		}
	}
	for _, invalid := range []HDRScopesOptions{{Mode: 5}, {Transfer: -1}, {Primaries: 6}, {PeakNits: math.NaN()}, {PeakNits: 12000}} {
		if _, err := HDRScopesShader(invalid); err == nil {
			t.Fatalf("accepted invalid options: %+v", invalid)
		}
	}
}

func TestHDRScopesGLSLCompiles(t *testing.T) {
	glslc, err := exec.LookPath("glslc")
	if err != nil {
		t.Skip("glslc is unavailable")
	}
	dir := t.TempDir()
	const bindings = `#version 450
layout(std430, binding=0) coherent buffer Stats {
    uint bee_min_millinits;
    uint bee_max_millinits;
    uint bee_xy_bins[4096];
};
layout(binding=1) uniform sampler2D src;
layout(binding=2) uniform sampler2D scratch_image;
#define HOOKED_tex(p) texture(src, p)
#define HOOKED_size textureSize(src, 0)
#define HOOKED_pos vec2(0.5)
#define BEE_HDR_RESET_tex(p) texture(scratch_image, p)
#define BEE_HDR_TILES_tex(p) texture(scratch_image, p)
`
	for transfer := HDRTransferPQ; transfer <= HDRTransferSDR; transfer++ {
		for mode := HDRScopeLuminance; mode <= HDRScopeGamut; mode++ {
			shader, err := HDRScopesShader(HDRScopesOptions{Mode: mode, Transfer: transfer, Primaries: HDRPrimaries(mode)})
			if err != nil {
				t.Fatal(err)
			}
			reset, rest, found := strings.Cut(strings.TrimPrefix(string(shader), fmt.Sprintf("%s%d\n", hdrScopesMarker, HDRScopesABI)+hdrStorage), hdrAnalyzeHeader)
			analysis, overlay, foundOverlay := strings.Cut(rest, hdrDisplayHeader)
			if !found || !foundOverlay {
				t.Fatal("missing shader passes")
			}
			for _, pass := range []struct{ stage, source, main string }{
				{"compute", reset, "void main() { hook(); }"},
				{"compute", analysis, "void main() { hook(); }"},
				{"fragment", overlay, "layout(location=0) out vec4 color; void main() { color = hook(); }"},
			} {
				preamble := bindings
				if pass.stage == "compute" {
					preamble += "layout(local_size_x=8,local_size_y=8) in;\nlayout(r32f,binding=3) uniform writeonly image2D out_image;\n"
				}
				file := filepath.Join(dir, "shader.glsl")
				if err := os.WriteFile(file, []byte(preamble+pass.source+"\n"+pass.main), 0600); err != nil {
					t.Fatal(err)
				}
				if output, err := exec.CommandContext(t.Context(), glslc, "-fshader-stage="+pass.stage, "-o", filepath.Join(dir, "out.spv"), file).CombinedOutput(); err != nil {
					t.Fatalf("mode %d, transfer %d, %s: %v\n%s", mode, transfer, pass.stage, err, output)
				}
			}
		}
	}
}
