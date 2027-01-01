//go:build darwin || linux

package ffmpeg

import (
	"errors"
	"fmt"
	"path/filepath"
	"runtime"
	"slices"
	"unsafe"

	"github.com/ebitengine/purego"
)

func discoverLibAV() (*libAV, error) {
	if unsafe.Sizeof(uintptr(0)) != 8 || (runtime.GOARCH != "arm64" && runtime.GOARCH != "amd64") {
		return nil, errLibAVUnavailable
	}
	var cause error
	try := func(paths ...string) *libAV {
		av, err := loadAVSet(paths)
		if err != nil && !errors.Is(err, errLibAVUnavailable) && cause == nil {
			cause = err
		}
		return av
	}
	// Prefer one self-contained framework on mobile. Never mix partial
	// exports from mpv with a second set of dynamically loaded libraries.
	if runtime.GOOS == "ios" {
		if av := try("@rpath/libmpv.framework/libmpv"); av != nil {
			return av, nil
		}
	} else if runtime.GOOS == "android" {
		if av := try("libmpv.so"); av != nil {
			return av, nil
		}
	}
	for _, dir := range append(mediaDirs(), "") {
		if runtime.GOOS == "ios" && dir != "" {
			if av := try(filepath.Join(dir, "libmpv.framework/libmpv")); av != nil {
				return av, nil
			}
		}
		if runtime.GOOS == "android" && dir != "" {
			if av := try(filepath.Join(dir, "libmpv.so")); av != nil {
				return av, nil
			}
		}
		// Load all components from one directory, with consistent SONAMEs.
		for _, major := range []int{0, 63, 62, 61} {
			name := func(lib string, offset int) string {
				files := libraryNames(lib, []int{major - offset})
				if major == 0 {
					return filepath.Join(dir, files[0])
				}
				return filepath.Join(dir, files[1])
			}
			if av := try(name("avutil", 2), name("avcodec", 0), name("avformat", 0), name("swscale", 53)); av != nil {
				return av, nil
			}
		}
	}
	return nil, errors.Join(errLibAVUnavailable, cause)
}

// Successfully bound libraries stay open for the process lifetime. Resolve
// all symbols before publishing the table, checking versions before any
// operation that accesses a native struct.
func loadAVSet(paths []string) (av *libAV, err error) {
	var handles []uintptr
	defer func() {
		if r := recover(); r != nil {
			av = nil
			err = fmt.Errorf("libav binding: %v", r)
		}
		if av == nil {
			slices.Reverse(handles)
			for _, h := range handles {
				_ = purego.Dlclose(h)
			}
		}
	}()
	if len(paths) != 1 && len(paths) != 4 {
		return nil, errLibAVUnavailable
	}
	for _, path := range paths {
		h, e := purego.Dlopen(path, purego.RTLD_NOW|purego.RTLD_LOCAL)
		if e != nil || h == 0 {
			return nil, errLibAVUnavailable
		}
		handles = append(handles, h)
	}
	bind := func(i int, symbol string, target any) {
		h := handles[i%len(handles)]
		address, e := purego.Dlsym(h, symbol)
		if e != nil || address == 0 {
			panic("missing " + symbol)
		}
		purego.RegisterFunc(target, address)
	}
	version := func(i int, name string) uint32 {
		var fn func() uint32
		bind(i, name+"_version", &fn)
		return fn()
	}
	v := LibraryVersions{AVUtil: version(0, "avutil"), AVCodec: version(1, "avcodec"), AVFormat: version(2, "avformat"), SWScale: version(3, "swscale")}
	if !supportedAV(v) {
		return nil, fmt.Errorf("unverified libav ABI: %+v", v)
	}
	a := &libAV{versions: v}
	bind(0, "av_dict_set", &a.dictSet)
	bind(0, "av_dict_free", &a.dictFree)
	bind(0, "av_dict_iterate", &a.iterate)
	bind(0, "av_frame_alloc", &a.allocFrame)
	bind(0, "av_frame_free", &a.freeFrame)
	bind(0, "av_strerror", &a.strError)
	bind(1, "avcodec_get_name", &a.codecName)
	bind(1, "av_packet_alloc", &a.allocPacket)
	bind(1, "av_packet_free", &a.freePacket)
	bind(1, "av_packet_unref", &a.unrefPacket)
	bind(1, "avcodec_find_decoder", &a.findDecoder)
	bind(1, "avcodec_alloc_context3", &a.allocCodec)
	bind(1, "avcodec_free_context", &a.freeCodec)
	bind(1, "avcodec_parameters_to_context", &a.parameters)
	bind(1, "avcodec_open2", &a.openCodec)
	bind(1, "avcodec_send_packet", &a.send)
	bind(1, "avcodec_receive_frame", &a.receive)
	bind(1, "avcodec_decode_subtitle2", &a.decodeSub)
	bind(1, "avsubtitle_free", &a.freeSub)
	bind(2, "avformat_alloc_context", &a.allocFormat)
	bind(2, "avformat_open_input", &a.openInput)
	bind(2, "avformat_find_stream_info", &a.findInfo)
	bind(2, "avformat_close_input", &a.closeInput)
	bind(2, "av_read_frame", &a.read)
	bind(2, "av_seek_frame", &a.seek)
	bind(3, "sws_getContext", &a.getScale)
	bind(3, "sws_scale", &a.scale)
	bind(3, "sws_freeContext", &a.freeScale)
	a.interrupt = purego.NewCallback(avInterrupt)
	return a, nil
}
