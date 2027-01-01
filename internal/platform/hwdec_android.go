//go:build android

package platform

import "context"

func probeHardware(context.Context) (map[string]string, error) {
	return map[string]string{
		"h264": "mediacodec-copy",
		"hevc": "mediacodec-copy",
		"vp9":  "mediacodec-copy",
		"av1":  "mediacodec-copy",
	}, nil
}
