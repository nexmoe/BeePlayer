//go:build !darwin

package library

func resizeArtworkNative([]byte, int, int) ([]byte, bool) {
	return nil, false
}
