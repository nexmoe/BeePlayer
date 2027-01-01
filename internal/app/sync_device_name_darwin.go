//go:build darwin && !ios

package app

import (
	"os"
	"runtime"
	"strings"

	"github.com/ebitengine/purego/objc"
)

func friendlyDeviceName() string {
	if cls := objc.GetClass("NSHost"); cls != 0 {
		// NSHost can block. Drain its autorelease pool on the thread that created it.
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		pool := objc.ID(objc.GetClass("NSAutoreleasePool")).Send(objc.RegisterName("new"))
		defer pool.Send(objc.RegisterName("drain"))
		if host := objc.ID(cls).Send(objc.RegisterName("currentHost")); host != 0 {
			if loc := host.Send(objc.RegisterName("localizedName")); loc != 0 {
				if raw := objc.Send[string](loc, objc.RegisterName("UTF8String")); strings.TrimSpace(raw) != "" {
					name := strings.TrimSpace(raw)
					if !strings.EqualFold(name, "localhost") {
						return name
					}
				}
			}
		}
	}
	return cleanHostnameFallback("Mac")
}

func cleanHostnameFallback(fallback string) string {
	host, _ := os.Hostname()
	host = strings.TrimSpace(host)
	host = strings.TrimSuffix(host, ".local")
	if host == "" || strings.EqualFold(host, "localhost") {
		return fallback
	}
	return host
}
