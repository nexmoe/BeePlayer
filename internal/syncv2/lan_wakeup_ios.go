//go:build ios

package syncv2

import "sync"

var iosWakeup struct {
	sync.RWMutex
	backend LANWakeupBackend
}

// RegisterIOSLANWakeupBridge installs the Swift bridge for subsequent engines.
// Pass nil to unregister it.
func RegisterIOSLANWakeupBridge(backend LANWakeupBackend) {
	iosWakeup.Lock()
	defer iosWakeup.Unlock()
	iosWakeup.backend = backend
}

func NewPlatformLANWakeupBackend() LANWakeupBackend {
	iosWakeup.RLock()
	defer iosWakeup.RUnlock()
	if iosWakeup.backend == nil {
		return noopLANWakeup{}
	}
	return iosWakeup.backend
}
