// Adapted from Alma desktop-native/internal/app/ux_heic_test.go (53ed35a2f).
// Copyright (c) 2025-2026 yetone. MIT, see THIRD_PARTY_LICENSES.md.
package agentpane

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
)

// An iPhone photo (HEIC) attaches and shows: the system decoder turns it
// into a JPEG Go reads (after T3Code #38188).
func TestHEICDecodesThroughTheSystem(t *testing.T) {
	if !isImageFileExt("IMG_0001.HEIC") {
		t.Fatal("HEIC unavailable")
	}
	if runtime.GOOS != "darwin" {
		t.Skip("sips is macOS's")
	}
	img := image.NewRGBA(image.Rect(0, 0, 64, 48))
	for i := range img.Pix {
		img.Pix[i] = 200
	}
	img.Set(3, 3, color.RGBA{255, 0, 0, 255})
	var pb bytes.Buffer
	if err := png.Encode(&pb, img); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	in, out := filepath.Join(dir, "a.png"), filepath.Join(dir, "a.heic")
	os.WriteFile(in, pb.Bytes(), 0o600)
	if err := exec.Command("/usr/bin/sips", "-s", "format", "heic", in, "--out", out).Run(); err != nil {
		t.Skipf("this Mac cannot write HEIC: %v", err)
	}
	heic, _ := os.ReadFile(out)
	if imgDecodable(heic) {
		t.Fatal("Go reads HEIC now; the fallback is not needed")
	}
	j, err := osTranscodeJPEG(heic)
	if err != nil {
		t.Fatalf("transcode: %v", err)
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(j))
	if err != nil || cfg.Width != 64 || cfg.Height != 48 {
		t.Fatalf("jpeg %v %v", cfg, err)
	}
	parts, err := prepareImage(heic)
	if err != nil || len(parts) != 1 {
		t.Fatalf("slices %d %v", len(parts), err)
	}
	if _, err := osTranscodeJPEG([]byte("not an image")); err == nil {
		t.Fatal("garbage transcoded")
	}
}
