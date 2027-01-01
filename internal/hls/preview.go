package hls

import (
	"bytes"
	"fmt"
	"math"
	"net/http"
	"strconv"
	"time"
)

// PreviewSegmentAt exposes a short playlist for a position on the playback
// timeline. Probing it starts in the target segment, even far into a long VOD.
func (s *Session) PreviewSegmentAt(sec float64) (location string, offset float64) {
	p := s.previewMedia()
	if p == nil {
		return "", 0
	}
	for i, duration := range p.durations {
		if duration <= 0 {
			break
		}
		if sec < duration {
			if segmentExtension(p.segments[i]) == ".ts" {
				return "http://" + s.host + s.prefix + "preview/segment.m3u8?i=" + strconv.Itoa(i), sec
			}
			break
		}
		sec -= duration
	}
	return "", 0
}

func (s *Session) previewMedia() *playlist {
	if len(s.variants) != 1 || s.variants[0].url != nil {
		return nil
	}
	// This playlist was prepared before the server started.
	p := s.variants[0].media
	// Keep using the full preview playlist when segments require playlist-wide
	// state such as an init map or keys.
	if p == nil || p.init != nil || len(p.keys) != 0 ||
		bytes.Contains(p.body, []byte("#EXT-X-GAP")) || bytes.Contains(p.body, []byte("#EXT-X-I-FRAMES-ONLY")) {
		return nil
	}
	return p
}

func (s *Session) servePreviewPlaylist(w http.ResponseWriter, r *http.Request) {
	p := s.previewMedia()
	i, err := strconv.Atoi(r.URL.Query().Get("i"))
	if p == nil || err != nil || i < 0 || i >= len(p.segments) ||
		p.durations[i] <= 0 || segmentExtension(p.segments[i]) != ".ts" {
		http.NotFound(w, r)
		return
	}
	body := fmt.Sprintf("#EXTM3U\n#EXT-X-VERSION:3\n#EXT-X-TARGETDURATION:%.0f\n#EXTINF:%.6f,\n%spreview/0/%d.ts\n#EXT-X-ENDLIST\n",
		math.Ceil(p.durations[i]), p.durations[i], s.prefix, i)
	w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
	http.ServeContent(w, r, "segment.m3u8", time.Time{}, bytes.NewReader([]byte(body)))
}
