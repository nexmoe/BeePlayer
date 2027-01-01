//go:build !darwin || ios

package cast

func SystemAirPlayAvailable() bool { return false }
func newSystemAirPlay() Renderer   { return nil }
