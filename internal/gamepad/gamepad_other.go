//go:build ios || android || (!darwin && !windows && !linux)

package gamepad

func newPoller() poller { return inactivePoller{} }
