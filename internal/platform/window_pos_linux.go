//go:build linux && !android

package platform

import (
	"os"
	"strings"
)

// IsWayland reports whether the Linux desktop session uses Wayland.
func IsWayland() bool {
	if backend := strings.ToLower(strings.TrimSpace(os.Getenv("GDK_BACKEND"))); backend == "x11" || backend == "wayland" {
		return backend == "wayland"
	}
	session := strings.TrimSpace(os.Getenv("XDG_SESSION_TYPE"))
	return strings.EqualFold(session, "wayland") ||
		(!strings.EqualFold(session, "x11") && os.Getenv("WAYLAND_DISPLAY") != "")
}
