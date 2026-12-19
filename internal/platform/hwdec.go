package platform

import (
	"context"
	"slices"
	"strings"
)

// CodecCapability describes whether the native driver reported a decode profile
// for an mpv codec. Individual media profiles and resolutions remain subject
// to the decoder's runtime checks.
type CodecCapability struct {
	Codec     string
	Supported bool
	Backend   string
}

// HardwareProbe queries the current hardware without starting playback.
// Run Probe on a worker because native driver initialization can block.
type HardwareProbe interface {
	Probe(context.Context) ([]CodecCapability, error)
}

type hardwareProbe struct{}

func NewHardwareProbe() HardwareProbe { return hardwareProbe{} }

var videoCodecs = [...]string{"h264", "hevc", "vp9", "av1", "prores"}

func (hardwareProbe) Probe(ctx context.Context) ([]CodecCapability, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	supported, err := probeHardware(ctx)
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	caps := make([]CodecCapability, 0, len(videoCodecs))
	for _, codec := range videoCodecs {
		backend := supported[codec]
		caps = append(caps, CodecCapability{Codec: codec, Supported: backend != "", Backend: backend})
	}
	return caps, err
}

// HWDecCodecs returns a comma-separated mpv hwdec-codecs whitelist containing
// only known codecs explicitly reported as supported. An empty result means
// callers should disable hardware decoding.
func HWDecCodecs(capabilities []CodecCapability) string {
	var supported []string
	for _, codec := range videoCodecs {
		if slices.ContainsFunc(capabilities, func(c CodecCapability) bool {
			return c.Codec == codec && c.Supported && c.Backend != ""
		}) {
			supported = append(supported, codec)
		}
	}
	return strings.Join(supported, ",")
}
