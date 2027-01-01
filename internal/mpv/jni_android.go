//go:build android

package mpv

import (
	"sync"

	"github.com/ebitengine/purego"
	"github.com/egoist/mygo"
	"github.com/nexmoe/BeePlayer/internal/ffmpeg"
)

var androidJNIOnce sync.Once

// bindAndroidJavaVM passes the host Activity's JavaVM* to FFmpeg/libavcodec's
// av_jni_set_java_vm so MediaCodec hardware decoding and Android audio paths
// work inside libmpv.so.
func bindAndroidJavaVM(handle uintptr) {
	ffmpeg.BindMediaCodecLibrary(handle)
	androidJNIOnce.Do(func() {
		vm := mygo.JavaVM()
		if vm == 0 {
			return
		}
		tryBind := func(h uintptr) bool {
			if h == 0 {
				return false
			}
			addr, err := purego.Dlsym(h, "av_jni_set_java_vm")
			if err != nil || addr == 0 {
				return false
			}
			var setVM func(uintptr, uintptr) int32
			purego.RegisterFunc(&setVM, addr)
			setVM(vm, 0)
			return true
		}
		if tryBind(handle) {
			return
		}
		for _, libName := range []string{"libavcodec.so", "libmpv.so"} {
			if h, err := purego.Dlopen(libName, purego.RTLD_NOW|purego.RTLD_LOCAL); err == nil {
				if tryBind(h) {
					return
				}
			}
		}
	})
}
