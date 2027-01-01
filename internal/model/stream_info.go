package model

import "time"

// StreamSize describes media bytes, never the size of the playlist itself.
// UpperBytes is present when a master offers several adaptive bitrates.
type StreamSize struct {
	Bytes, UpperBytes int64
	DurationSeconds   float64 // measured presentation duration, zero when unknown
	Estimated         bool
	Resolution        string // video height or adaptive range, e.g. 720p–1080p
}

// StreamNetworkSample describes a bounded transfer of actual media bytes.
type StreamNetworkSample struct {
	MeasuredAt             time.Time `json:"-"` // Original sample time, retained across display replays.
	TTFBMillis             int64
	BytesPerSecond         int64
	RequiredBytesPerSecond int64   // Higher HLS segment demand after first-byte latency, zero when unavailable.
	Height                 int     // actual sampled height, when available
	ManualOnly             bool    // selectable, but not eligible for this automatic route
	HistoryPenalty         float64 // fraction discounted for recent host failures
}
