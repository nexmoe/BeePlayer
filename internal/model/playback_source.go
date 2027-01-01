package model

import (
	"errors"
	"net/url"
)

var ErrPlaybackSourceUnavailable = errors.New("playback source unavailable")

// PlaybackSourcePinned reports whether this request explicitly chose a file or route.
func PlaybackSourcePinned(u *url.URL) bool {
	q := u.Query()
	return q.Get("pinned") == "1" || q.Get("route") != "" || q.Get("playbackSource") != ""
}

// PinPlaybackSource marks a version selected in the playback menu without
// changing the stable URLs used by history and episode progress.
func PinPlaybackSource(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "beeplayer-file" && u.Scheme != "beeplayer-vfs") || PlaybackSourcePinned(u) {
		return raw
	}
	q := u.Query()
	q.Set("pinned", "1")
	u.RawQuery = q.Encode()
	return u.String()
}
