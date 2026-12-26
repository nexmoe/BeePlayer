package render

import "testing"

func TestLinuxGPURendererGating(t *testing.T) {
	if linuxGraphicalSession("", "") || !linuxGraphicalSession(":0", "") || !linuxGraphicalSession("", "wayland-1") {
		t.Fatal("incorrect graphical session detection")
	}
	for _, name := range []string{"", "llvmpipe (LLVM)", "softpipe", "Software Rasterizer", "swrast", "SwiftShader", "lavapipe"} {
		if !softwareGLRenderer(name) {
			t.Errorf("software renderer %q accepted", name)
		}
	}
	if softwareGLRenderer("Mesa Intel(R) Graphics") {
		t.Fatal("hardware renderer rejected")
	}
}
