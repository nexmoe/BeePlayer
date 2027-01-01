//go:build !windows

package hls

import "os"

func openCachedSegment(path string) (*os.File, error) {
	return os.Open(path)
}
