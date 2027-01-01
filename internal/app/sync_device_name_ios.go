//go:build ios

package app

import (
	"context"
	"strings"
	"time"

	"github.com/nexmoe/BeePlayer/internal/mobilebridge"
	"golang.org/x/sys/unix"
)

var iosModelNames = map[string]string{
	"iPhone14,2": "iPhone 13 Pro", "iPhone14,3": "iPhone 13 Pro Max",
	"iPhone14,4": "iPhone 13 mini", "iPhone14,5": "iPhone 13",
	"iPhone14,7": "iPhone 14", "iPhone14,8": "iPhone 14 Plus",
	"iPhone15,2": "iPhone 14 Pro", "iPhone15,3": "iPhone 14 Pro Max",
	"iPhone15,4": "iPhone 15", "iPhone15,5": "iPhone 15 Plus",
	"iPhone16,1": "iPhone 15 Pro", "iPhone16,2": "iPhone 15 Pro Max",
	"iPhone17,1": "iPhone 16 Pro", "iPhone17,2": "iPhone 16 Pro Max",
	"iPhone17,3": "iPhone 16", "iPhone17,4": "iPhone 16 Plus", "iPhone17,5": "iPhone 16e",
	"iPhone18,1": "iPhone 17 Pro", "iPhone18,2": "iPhone 17 Pro Max",
	"iPhone18,3": "iPhone 17", "iPhone18,4": "iPhone Air",
	"iPhone19,1": "iPhone 18", "iPhone19,2": "iPhone 18 Pro",
	"iPhone19,3": "iPhone 18 Pro Max", "iPhone19,4": "iPhone Duo",
	"iPad16,1": "iPad mini (A17 Pro)", "iPad16,2": "iPad mini (A17 Pro)",
	"iPad16,3": "iPad Pro 11\"", "iPad16,4": "iPad Pro 11\"",
	"iPad16,5": "iPad Pro 13\"", "iPad16,6": "iPad Pro 13\"",
}

func friendlyDeviceName() string {
	if mobilebridge.Available() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		if name, err := mobilebridge.DeviceName(ctx); err == nil {
			name = strings.TrimSpace(name)
			if name != "" && !strings.EqualFold(name, "localhost") && name != "iPhone" && name != "iPad" {
				return name
			}
		}
	}
	var uts unix.Utsname
	if unix.Uname(&uts) == nil {
		machine := unix.ByteSliceToString(uts.Machine[:])
		if mapped, ok := iosModelNames[machine]; ok {
			return mapped
		}
		if strings.HasPrefix(machine, "iPad") {
			return "iPad"
		}
	}
	return "iPhone"
}
