//go:build ios

package syncv2

import "sync"

var iosBridge struct {
	sync.RWMutex
	backend CloudKitBackend
}

// RegisterIOSCloudKitBridge is called by the Swift bridge before creating
// the transport. Passing nil unregisters it for subsequent transports.
func RegisterIOSCloudKitBridge(backend CloudKitBackend) {
	iosBridge.Lock()
	defer iosBridge.Unlock()
	iosBridge.backend = backend
}

func NewPlatformCloudKitBackend() CloudKitBackend {
	iosBridge.RLock()
	defer iosBridge.RUnlock()
	if iosBridge.backend == nil {
		return unavailableBackend{"iOS CloudKit bridge has not been registered"}
	}
	return iosBridge.backend
}
