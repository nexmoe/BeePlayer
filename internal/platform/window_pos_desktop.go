//go:build darwin || windows

package platform

// IsWayland reports whether the desktop session uses Wayland.
func IsWayland() bool { return false }
