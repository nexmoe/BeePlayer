//go:build (darwin && !ios) || (linux && !android)

package ffmpeg

import (
	"path/filepath"
	"testing"

	"github.com/ebitengine/purego"
)

func TestUnknownAndroidDecoderCannotEnableDV(t *testing.T) {
	// Given the actual HEVC decoder in the bundled FFmpeg,
	var handle uintptr
	for _, dir := range append(mediaDirs(), "") {
		for _, lib := range libraryNames("avcodec", []int{62, 61, 63}) {
			handle, _ = purego.Dlopen(filepath.Join(dir, lib), purego.RTLD_LOCAL|purego.RTLD_NOW)
			if handle != 0 {
				break
			}
		}
		if handle != 0 {
			break
		}
	}
	if handle == 0 {
		t.Skip("no local FFmpeg")
	}
	defer purego.Dlclose(handle)
	// When checking a decoder's private AVOptions without opening a hardware session,
	if !hasDecoderOptions(handle, "hevc", "apply_defdispwin", "strict-displaywin") {
		t.Fatal("could not read real HEVC AVOptions")
	}
	// Then neither a partial match nor a different decoder authorizes the DV path.
	if hasDecoderOptions(handle, "hevc", "apply_defdispwin", "dv_p7_mode") ||
		hasDecoderOptions(handle, "hevc_mediacodec", "dolby_vision", "dv_p7_mode") ||
		hasDecoderOptions(0, "hevc", "apply_defdispwin") {
		t.Fatal("unexpected private option support")
	}
}
