package platform

import (
	"github.com/egoist/mygo"
	"github.com/nexmoe/BeePlayer/internal/platform/leanback"
)

func init() {
	// Android's application context is available before the first window.
	mygo.App.WhenReady(func() {
		if device, err := leanback.NewDevice(); err == nil {
			if tv, err := device.IsTelevision(); err == nil {
				SetTVDeviceDetected(tv)
			}
		}
	})
}
