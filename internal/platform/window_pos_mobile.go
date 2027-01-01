//go:build ios || android

package platform

// IsWayland reports whether the session uses Wayland (always false on mobile).
func IsWayland() bool { return false }
