//go:build !darwin

package syncv2

func NewPlatformLANWakeupBackend() LANWakeupBackend { return noopLANWakeup{} }
