package vfs

import (
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// Surface: plugin stream-size HTTP contract. Crafted manifests exercise cases
// that real feeds cannot reliably supply, especially a blocked relative URL.
func TestPluginStreamSize(t *testing.T) {
	// Given a CDN with signed segment requests, byte ranges, VOD and a live window.
	cdn := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" || r.Referer() != "https://player.example/" {
			http.Error(w, "invalid credentials", http.StatusForbidden)
			return
		}
		w.Header().Set("Content-Length", "6000")
	}))
	defer cdn.Close()
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer test" {
			http.Error(w, "denied", 403)
			return
		}
		switch r.URL.Path {
		case "/fast.mp4":
			// FFmpeg fast-start 1920x1080 MP4 through the track header.
			data, _ := hex.DecodeString(
				"000000246674797069736f6d0000020069736f6d69736f3669736f32617663316d703431000002f06d6f6f760000006c6d766864000000000000000000000000" +
					"000003e8000000000001000001000000000000000000000000010000000000000000000000000000000100000000000000000000000000004000000000000000" +
					"000000000000000000000000000000000000000000000002000001f37472616b0000005c746b6864000000030000000000000000000000010000000000000000" +
					"000000000000000000000000000000000001000000000000000000000000000000010000000000000000000000000000400000000780000004380000")
			// A CDN that ignores Range should still yield the full file size.
			w.Header().Set("Content-Length", "5242880")
			w.Write(data)
		case "/average.m3u8":
			fmt.Fprint(w, "#EXTM3U\n#EXT-X-STREAM-INF:AVERAGE-BANDWIDTH=800000\nsample.m3u8\n")
		case "/sample.m3u8":
			fmt.Fprint(w, "#EXTM3U\n#EXTINF:10,\nfirst.ts\n#EXT-X-ENDLIST\n")
		case "/first.ts", "/hevc.ts":
			if r.Header.Get("Range") != "bytes=0-65535" {
				http.Error(w, "expected bounded sample", http.StatusBadRequest)
				return
			}
			// First video packet prefixes from FFmpeg color=size=1280x720
			// encoded with libx264 and libx265, respectively.
			header := "47410030075000007b0c7e00000001e00000808005210007d8610000000109f0000000016764001facd9405005bb011000000300100000030320f18319600000000168ebe3cb22c0"
			if r.URL.Path == "/hevc.ts" {
				header = "47410030075000007b0c7e00000001e00000808005210007d861000000014601500000000140010c01ffff01600000030090000003000003005d9598090000000142010101600000030090000003000003005da00280802d165959a4932bc05a020000030002000003003210000000014401c172b4624000"
			}
			data, _ := hex.DecodeString(header)
			w.Header().Set("Content-Range", "bytes 0-65535/1048576")
			w.WriteHeader(http.StatusPartialContent)
			w.Write(append(data, make([]byte, 65536-len(data))...))
		case "/range.mp4":
			if r.Method != http.MethodGet || r.Header.Get("Range") != "bytes=0-0" {
				http.Error(w, "unsupported", 405)
				return
			}
			w.Header().Set("Content-Range", "bytes 0-0/12345678")
			w.WriteHeader(206)
			fmt.Fprint(w, "x")
		case "/movie.m3u8":
			http.Redirect(w, r, "/media/master.m3u8", 302)
		case "/media/master.m3u8":
			fmt.Fprint(w, "#EXTM3U\n#EXT-X-STREAM-INF:BANDWIDTH=800000\nv.m3u8\n")
		case "/media/v.m3u8":
			fmt.Fprint(w, "#EXTM3U\n#EXTINF:4,\n1.ts\n#EXTINF:5.5,\n2.ts\n#EXT-X-ENDLIST\n")
		case "/media/1.ts", "/media/2.ts":
			w.Header().Set("Content-Length", "50000")
		case "/multi.m3u8":
			fmt.Fprint(w, "#EXTM3U\r\n#EXT-X-STREAM-INF:BANDWIDTH=800000,AVERAGE-BANDWIDTH=400000,RESOLUTION=1280x720\r\nmedia/v.m3u8\r\n#EXT-X-STREAM-INF:BANDWIDTH=1600000,RESOLUTION=1920x1080\r\nmedia/v2.m3u8\r\n")
		case "/range.m3u8":
			fmt.Fprint(w, "#EXTM3U\n#EXTINF:1,\n#EXT-X-BYTERANGE:500@0\nf.ts\n#EXTINF:2,\n#EXT-X-BYTERANGE:350\nf.ts\n#EXT-X-ENDLIST\n")
		case "/remote.m3u8":
			fmt.Fprintf(w, "#EXTM3U\n#EXTINF:4,\n%s/1.ts\n#EXT-X-ENDLIST\n", cdn.URL)
		case "/live.m3u8":
			fmt.Fprint(w, "#EXTM3U\n#EXTINF:4,\nmedia/1.ts\n")
		case "/bad.m3u8":
			fmt.Fprint(w, "#EXTM3U\n#EXTINF:NaN,\nmedia/1.ts\n#EXT-X-ENDLIST\n")
		case "/cyclic.m3u8":
			fmt.Fprint(w, "#EXTM3U\n#EXT-X-STREAM-INF:BANDWIDTH=400000\ncyclic.m3u8\n")
		case "/denied.m3u8":
			fmt.Fprint(w, "#EXTM3U\n#EXTINF:3,\nblocked.ts\n#EXT-X-ENDLIST\n")
		case "/blocked.ts":
			w.Header().Set("Content-Length", "98765")
		default:
			http.NotFound(w, r)
		}
	}))
	defer origin.Close()
	grant := func(raw string) bool {
		return strings.HasPrefix(raw, origin.URL+"/") && !strings.HasSuffix(raw, "/blocked.ts") || strings.HasPrefix(raw, cdn.URL+"/")
	}
	p := &PluginSource{opts: PluginSourceOptions{AllowsURL: grant}, client: newPluginHTTPClient(grant, false), refererClient: newPluginHTTPClient(grant, true)}
	defer p.Close()
	for _, tc := range []struct {
		name, path string
		want       StreamSize
	}{
		{"user sees AVC resolution on single-quality HLS without a master", "sample.m3u8", StreamSize{Bytes: 1048576, Estimated: true, Resolution: "720p"}},
		{"user sees the declared average size alongside sampled resolution", "average.m3u8", StreamSize{Bytes: 1000000, Estimated: true, Resolution: "720p"}},
		{"user sees dimensions from a direct MP4 track", "fast.mp4", StreamSize{Bytes: 5242880, Resolution: "1080p"}},
		{"user sees HEVC resolution without downloading a whole segment", "hevc.ts", StreamSize{Bytes: 1048576, Resolution: "720p"}},
		{"user sees the full object size when HEAD is disabled", "range.mp4", StreamSize{Bytes: 12345678}},
		{"user sees sampled size instead of declared peak bitrate", "movie.m3u8", StreamSize{Bytes: 100000, Estimated: true}},
		{"user sees an adaptive range based on actual playlist duration", "multi.m3u8", StreamSize{Bytes: 475000, UpperBytes: 1900000, Estimated: true, Resolution: "720p–1080p"}},
		{"user sees segment ranges summed once", "range.m3u8", StreamSize{Bytes: 850, Estimated: true}},
		{"user can estimate on another origin without sharing authorization", "remote.m3u8", StreamSize{Bytes: 6000, Estimated: true}},
		{"user sees no total for a rolling window", "live.m3u8", StreamSize{}},
		{"user sees no total for invalid durations", "bad.m3u8", StreamSize{}},
		{"user sees no total for recursive playlists", "cyclic.m3u8", StreamSize{}},
		{"user network permissions apply to segments", "denied.m3u8", StreamSize{}},
		{"user sees no size for an expired link", "missing.mp4", StreamSize{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// When the app requests the size for a resolved source.
			got := p.ProbeStreamSize(t.Context(), PluginStream{URL: origin.URL + "/" + tc.path, Headers: http.Header{"Authorization": {"Bearer test"}, "Referer": {"https://player.example/"}}, PreserveReferer: true})
			// Then exact sizes, estimates, ranges and unknowns stay distinct.
			if got != tc.want {
				t.Fatalf("got %+v, want %+v", got, tc.want)
			}
		})
	}
	t.Run("user sees only validated dimensions when the plugin advertises adaptive renditions", func(t *testing.T) {
		// Given a DASH source with two actual dimensions and untrusted strings.
		stream := PluginStream{URL: origin.URL + "/movie.mpd", Variants: []PluginStreamVariant{
			{Resolution: "1920x1080"}, {Resolution: "720P"}, {Resolution: "0x480"},
			{Resolution: "broken"}, {Resolution: "2160p?token=secret"}, {Resolution: "65535p"},
		}}
		// When comparing it to another route.
		got := p.ProbeStreamSize(t.Context(), stream)
		// Then no manifest length or raw plugin text appears in the summary.
		if got != (StreamSize{Resolution: "720p–1080p"}) {
			t.Fatalf("unexpected DASH summary: %+v", got)
		}
	})
}
