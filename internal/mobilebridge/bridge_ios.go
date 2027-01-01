//go:build ios && cgo

package mobilebridge

/*
#include <stdint.h>
*/
import "C"

import (
	_ "github.com/egoist/mygo/native" // installs ui.NativeView embedding
	"github.com/nexmoe/BeePlayer/internal/syncv2"
)

func init() {
	syncv2.RegisterIOSCloudKitBridge(cloudKitBridge{invoke: call})
	syncv2.RegisterIOSLANWakeupBridge(newLANWakeupBridge(call))
}

const mobile = true

//export beePlayerMetalEvent
func beePlayerMetalEvent(token C.int64_t, event C.int32_t, handle C.uintptr_t, width, height C.int32_t) {
	dispatch(int64(token), SurfaceEvent{SurfaceKind(event), uintptr(handle), int(width), int(height)})
}
