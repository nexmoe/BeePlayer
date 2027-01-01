package ffmpeg

import "sync"

var mediaCodec struct {
	sync.RWMutex
	handle uintptr
	dv     bool
}

// BindMediaCodecLibrary is called only after successfully binding libmpv.
// Loaded handles remain valid for the process lifetime. If multiple copies
// appear we cannot identify the caller's instance through this process API.
func BindMediaCodecLibrary(handle uintptr) {
	mediaCodec.Lock()
	defer mediaCodec.Unlock()
	if mediaCodec.handle == 0 {
		mediaCodec.handle = handle
		mediaCodec.dv = hasDecoderOptions(handle, "hevc_mediacodec", "dolby_vision", "dv_p7_mode")
	} else if handle != mediaCodec.handle {
		mediaCodec.dv = false
	}
}

// MediaCodecDVOptions reports decoder options, not device DV capabilities.
func MediaCodecDVOptions() bool {
	mediaCodec.RLock()
	defer mediaCodec.RUnlock()
	return mediaCodec.dv
}
