package platform

import (
	"context"
	"fmt"
	"sync"

	"github.com/ebitengine/purego"
)

var videoToolbox = sync.OnceValues(func() (map[string]string, error) {
	handle, err := purego.Dlopen("/System/Library/Frameworks/VideoToolbox.framework/VideoToolbox", purego.RTLD_LOCAL|purego.RTLD_NOW)
	if err != nil {
		return nil, fmt.Errorf("VideoToolbox: %w: %v", ErrUnsupported, err)
	}
	defer purego.Dlclose(handle)
	addr, err := purego.Dlsym(handle, "VTIsHardwareDecodeSupported")
	if err != nil {
		return nil, fmt.Errorf("VideoToolbox hardware query: %w", ErrUnsupported)
	}
	var supports func(uint32) bool
	purego.RegisterFunc(&supports, addr)
	var register func(uint32)
	if addr, err := purego.Dlsym(handle, "VTRegisterSupplementalVideoDecoderIfAvailable"); err == nil {
		purego.RegisterFunc(&register, addr)
	}
	out := make(map[string]string)
	for name, profiles := range map[string][]string{
		"h264": {"avc1"}, "hevc": {"hvc1"}, "av1": {"av01"}, "vp9": {"vp09"},
		"prores": {"apcn", "apch", "apcs", "apco", "ap4h", "ap4x", "aprn", "aprh"},
	} {
		for _, fourCC := range profiles {
			codec := uint32(fourCC[0])<<24 | uint32(fourCC[1])<<16 | uint32(fourCC[2])<<8 | uint32(fourCC[3])
			if register != nil {
				register(codec)
			}
			if supports(codec) {
				out[name] = "videotoolbox"
			}
		}
	}
	return out, nil
})

func probeHardware(context.Context) (map[string]string, error) { return videoToolbox() }
