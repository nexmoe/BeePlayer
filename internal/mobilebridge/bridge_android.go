//go:build android && cgo

package mobilebridge

/*
#include <jni.h>
#include <stdint.h>

// mpv's android context calls ANativeWindow_fromSurface itself. A local
// reference is valid only in this JNI call, while wid outlives it.
static inline jlong retainSurface(JNIEnv *env, jobject surface) {
    return (jlong)(intptr_t)(*env)->NewGlobalRef(env, surface);
}
static inline void releaseSurface(JNIEnv *env, jlong handle) {
    (*env)->DeleteGlobalRef(env, (jobject)(intptr_t)handle);
}
*/
import "C"

import _ "github.com/egoist/mygo/native" // installs ui.NativeView embedding

const mobile = true

//export Java_dev_mygo_MPVSurfaceView_nativeSurface
func Java_dev_mygo_MPVSurfaceView_nativeSurface(env *C.JNIEnv, _ C.jobject, token C.jlong, event C.jint, handle C.jlong, surface C.jobject, width, height C.jint) C.jlong {
	kind := SurfaceKind(event)
	if kind == SurfaceCreated || kind == OSDCreated {
		handle = C.retainSurface(env, surface)
		if handle == 0 {
			return 0
		}
	}
	dispatch(int64(token), SurfaceEvent{kind, uintptr(handle), int(width), int(height)})
	if (kind == SurfaceDestroyed || kind == OSDDestroyed) && handle != 0 {
		// The synchronous callback has already disabled video and cleared wid.
		C.releaseSurface(env, handle)
		return 0
	}
	return handle
}
