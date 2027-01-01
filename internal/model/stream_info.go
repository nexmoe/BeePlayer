package model

// StreamSize describes media bytes, never the size of the playlist itself.
// UpperBytes is present when a master offers several adaptive bitrates.
type StreamSize struct {
	Bytes, UpperBytes int64
	Estimated         bool
	Resolution        string // video height or adaptive range, e.g. 720p–1080p
}

// StreamNetworkSample describes a bounded transfer of actual media bytes.
type StreamNetworkSample struct {
	TTFBMillis     int64
	BytesPerSecond int64
}
