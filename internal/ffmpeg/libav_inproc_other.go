//go:build !darwin && !linux

package ffmpeg

func discoverLibAV() (*libAV, error) { return nil, errLibAVUnavailable }
