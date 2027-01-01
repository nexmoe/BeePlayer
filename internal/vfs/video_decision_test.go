package vfs

import (
	"encoding/json"
	"testing"

	"github.com/nexmoe/BeePlayer/internal/playback"
)

func TestMediaServerCodecChoice(t *testing.T) {
	// Given a client without an HEVC decoder and two versions of the same film.
	codecs := VideoCodecs{"hevc": playback.No, "h264": playback.Yes, "av1": playback.Yes}
	t.Run("user plays the compatible Jellyfin version and keeps explicit overrides", func(t *testing.T) {
		j, err := NewJellyfin(JellyfinConfig{URL: "https://example.invalid", UserID: "me", VideoCodecs: codecs, MaxBitrateMbps: 5})
		if err != nil {
			t.Fatal(err)
		}
		var media []jellySource
		if err = json.Unmarshal([]byte(`[{"Id":"uhd","Container":"mkv","MediaStreams":[{"Type":"Video","Codec":"HEVC"}]},{"Id":"hd","Container":"mp4","MediaStreams":[{"Type":"Video","Codec":"h264"}]}]`), &media); err != nil {
			t.Fatal(err)
		}
		j.versions.set("film", media)
		// When opening without a preference, then use the playable version.
		u, _, err := j.target(t.Context(), "film")
		if err != nil || u.Query().Get("MediaSourceId") != "hd" || u.Query().Get("VideoCodec") != "h264" {
			t.Fatalf("%v %v", u, err)
		}
		u, _, err = j.target(t.Context(), "film/version/uhd/film.mkv")
		if err != nil || u.Query().Get("MediaSourceId") != "uhd" {
			t.Fatalf("%v %v", u, err)
		}
		if media[0].ID != "uhd" {
			t.Fatal("mutated cached media")
		}
	})
	t.Run("user gets the same Plex part for video and external subtitles", func(t *testing.T) {
		p, err := NewPlex(PlexConfig{URL: "https://example.invalid", VideoCodecs: codecs})
		if err != nil {
			t.Fatal(err)
		}
		var item plexItem
		if err = json.Unmarshal([]byte(`{"ratingKey":"7","Media":[{"id":1,"videoCodec":"h265","Part":[{"key":"/one"}]},{"id":2,"videoCodec":"h264","Part":[{"key":"/two","Stream":[{"id":9,"streamType":3,"codec":"srt","key":"/sub"}]}]}]}`), &item); err != nil {
			t.Fatal(err)
		}
		p.items.set("7", item)
		// When default playback follows device capabilities, subtitles follow the same part.
		versions, err := p.GetVersions(t.Context(), "7")
		if err != nil || len(versions) != 2 || versions[0].ID != "2" {
			t.Fatal(versions, err)
		}
		subs, err := p.GetRemoteSubtitles(t.Context(), "7", "")
		if err != nil || len(subs) != 1 {
			t.Fatal(subs, err)
		}
		part, _, err := p.part(t.Context(), "7", "1")
		if err != nil || part.Key != "/one" {
			t.Fatal(part, err)
		}
	})
}

func TestUserLimitsServerBandwidth(t *testing.T) {
	// Given an AV1 capable client, AV1 is an option only after a compatible
	// progressive offer. HLS and unknown clients retain their normal codecs.
	s := jellySource{Container: "mp4", TranscodingContainer: "mp4", TranscodingSubProtocol: "http", TranscodingUrl: "/Videos/id/stream.mp4?VideoCodec=av1"}
	codecs := VideoCodecs{"av1": playback.Yes}
	if v := codecs.transcode(s); v != "h264,hevc,av1" {
		t.Fatal(v)
	}
	s.TranscodingSubProtocol = "hls"
	if v := codecs.transcode(s); v != "h264,hevc" {
		t.Fatal(v)
	}
	s.TranscodingSubProtocol = "http"
	if v := VideoCodecs(nil).transcode(s); v != "h264,hevc" {
		t.Fatal(v)
	}
}
