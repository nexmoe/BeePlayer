//go:build !darwin && !linux && !windows

package player

func bufferSpaceAvailable(string) bool { return false }
