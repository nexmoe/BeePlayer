//go:build darwin || linux

package player

import "golang.org/x/sys/unix"

func bufferSpaceAvailable(path string) bool {
	var s unix.Statfs_t
	return unix.Statfs(path, &s) == nil && uint64(s.Bavail)*uint64(s.Bsize) > 1<<30
}
