//go:build darwin || linux

package ffmpeg

import "github.com/ebitengine/purego"

// Resolve every symbol through one known handle. In particular, a decoder in
// another copy of libavcodec says nothing about the one libmpv will open.
func hasDecoderOptions(handle uintptr, decoder string, names ...string) bool {
	if handle == 0 {
		return false
	}
	bind := func(name string, target any) bool {
		addr, err := purego.Dlsym(handle, name)
		if err != nil || addr == 0 {
			return false
		}
		purego.RegisterFunc(target, addr)
		return true
	}
	var findDecoder func(string) uintptr
	var alloc func(uintptr) uintptr
	var free func(*uintptr)
	var findOption func(uintptr, string, uintptr, int32, int32) uintptr
	if !bind("avcodec_find_decoder_by_name", &findDecoder) ||
		!bind("avcodec_alloc_context3", &alloc) ||
		!bind("avcodec_free_context", &free) ||
		!bind("av_opt_find", &findOption) {
		return false
	}
	codec := findDecoder(decoder)
	if codec == 0 {
		return false
	}
	ctx := alloc(codec)
	if ctx == 0 {
		return false
	}
	defer free(&ctx)
	const searchChildren = 1 // AV_OPT_SEARCH_CHILDREN includes codec-private AVOptions.
	for _, name := range names {
		if findOption(ctx, name, 0, 0, searchChildren) == 0 {
			return false
		}
	}
	return true
}
