//go:build (darwin && !ios) || windows

package platform

// IsWayland reports whether the desktop session uses Wayland.
func IsWayland() bool { return false }
