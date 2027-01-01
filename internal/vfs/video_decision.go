package vfs

import (
	"net/url"
	"slices"
	"strings"

	"github.com/nexmoe/BeePlayer/internal/playback"
)

// VideoCodecs describes a client's direct play preferences, not the codec
// ultimately returned by a server. Missing keys preserve server ordering.
type VideoCodecs map[string]playback.Support

func (v VideoCodecs) unsupported(codec string) bool {
	c := strings.ToLower(strings.TrimSpace(codec))
	switch c {
	case "avc", "avc1":
		c = "h264"
	case "h265", "hev1", "hvc1", "dvh1", "dvhe":
		c = "hevc"
	case "av01":
		c = "av1"
	case "vp09":
		c = "vp9"
	}
	return v[c] == playback.No
}

// Stable partition only when needed. The server cache is shared with other
// requests including explicit version and subtitle lookups.
func preferDirect[T any](v VideoCodecs, items []T, codec func(T) string) []T {
	if len(v) == 0 || len(items) < 2 {
		return items
	}
	var supported, other []T
	for _, item := range items {
		if v.unsupported(codec(item)) {
			other = append(other, item)
		} else {
			supported = append(supported, item)
		}
	}
	return append(supported, other...)
}

func (j *Jellyfin) ranked(sources []jellySource) []jellySource {
	return preferDirect(j.codecs, sources, func(s jellySource) string {
		var codec string
		count := 0
		for _, stream := range s.MediaStreams {
			if strings.EqualFold(stream.Type, "video") {
				if stream.IsDefault {
					return stream.Codec
				}
				count++
				codec = stream.Codec
			}
		}
		if count != 1 {
			return ""
		}
		return codec
	})
}

func (v VideoCodecs) transcode(s jellySource) string {
	codecs := []string{"h264"}
	if !v.unsupported("hevc") {
		codecs = append(codecs, "hevc")
	}
	// This endpoint serves a progressive stream. An HLS offer or AV1 input
	// alone cannot authorize AV1 output on this route.
	if v["av1"] == playback.Yes && strings.EqualFold(jellyContainer(s), "mp4") &&
		strings.EqualFold(s.TranscodingContainer, "mp4") && strings.EqualFold(s.TranscodingSubProtocol, "http") {
		if u, err := url.Parse(s.TranscodingUrl); err == nil {
			if slices.Contains(strings.Split(strings.ToLower(u.Query().Get("VideoCodec")), ","), "av1") {
				codecs = append(codecs, "av1")
			}
		}
	}
	return strings.Join(codecs, ",")
}
