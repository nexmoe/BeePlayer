//go:build darwin && !ios

package app

import (
	"strings"
	"sync"
	"testing"
)

func TestLocalizedMacName(t *testing.T) {
	t.Run("user sees a valid device name when sync starts on background workers", func(t *testing.T) {
		// Given independent workers opening the media library.
		var workers sync.WaitGroup
		for range 8 {
			workers.Go(func() {
				// When each worker asks macOS for the localized host name.
				for range 10 {
					name := friendlyDeviceName()
					// Then even the fallback is readable and the native pool closes safely.
					if name == "" || strings.TrimSpace(name) != name || strings.EqualFold(name, "localhost") {
						t.Error("invalid device name")
					}
				}
			})
		}
		workers.Wait()
	})
}
