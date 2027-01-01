package vfs

import (
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestSmartHLSVideoQuality(t *testing.T) {
	// Given a single rendition whose master understates its resolution,
	// plus an adaptive master and a version with a different opening clip.
	header, err := hex.DecodeString("47410030075000007b0c7e00000001e00000808005210007d8610000000109f0000000016764001facd9405005bb011000000300100000030320f18319600000000168ebe3cb22c0")
	if err != nil {
		t.Fatal(err)
	}
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		group, file, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, "/"), "/")
		switch file {
		case "master.m3u8":
			fmt.Fprint(w, "#EXTM3U\n#EXT-X-STREAM-INF:BANDWIDTH=800000,RESOLUTION=1080x608\nmedia.m3u8\n")
			if group == "adaptive" {
				fmt.Fprint(w, "#EXT-X-STREAM-INF:BANDWIDTH=2400000,RESOLUTION=1920x1080\nhigh.m3u8\n")
			}
		case "media.m3u8":
			fmt.Fprint(w, "#EXTM3U\n#EXTINF:30,\na.ts\n#EXTINF:80,\nb.ts\n#EXT-X-ENDLIST\n")
		default:
			data := make([]byte, 64<<10)
			if group != "insert" || file == "a.ts" {
				copy(data, header)
			}
			w.Header().Set("Content-Type", "video/mp2t")
			w.Write(data)
		}
	}))
	defer origin.Close()
	grant := func(raw string) bool { return strings.HasPrefix(raw, origin.URL+"/") }
	p := &PluginSource{opts: PluginSourceOptions{AllowsURL: grant}, client: newPluginHTTPClient(grant, false), refererClient: newPluginHTTPClient(grant, true)}
	defer p.Close()
	for _, tc := range []struct {
		name, group string
		want        int
	}{
		{"user sees measured quality when two video segments agree", "single", 720},
		{"user keeps declared quality if only the opening is readable", "insert", 608},
		{"user keeps the full adaptive quality range", "adaptive", 1080},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// When comparing the same route in the menu and during a cold start.
			stream := PluginStream{URL: origin.URL + "/" + tc.group + "/master.m3u8"}
			size, menu := p.ProbeStreamDetails(t.Context(), stream)
			cold := p.probeRoute(t.Context(), stream, 0)
			// Both paths need the whole playlist duration to compare bitrates.
			if size.DurationSeconds != 110 || size != cold.size {
				t.Fatalf("menu size=%+v startup size=%+v", size, cold.size)
			}
			if menu.Height != tc.want || cold.height != tc.want {
				t.Fatalf("menu=%d startup=%d want=%d", menu.Height, cold.height, tc.want)
			}
		})
	}
}

func TestSmartLateMP4Metadata(t *testing.T) {
	// Given a movie with the track header after the media data and a
	// movie box much larger than the probe budget.
	const offset = 512 << 10
	data := make([]byte, offset+128<<10)
	box := func(start, size int, kind string) {
		binary.BigEndian.PutUint32(data[start:], uint32(size))
		copy(data[start+4:], kind)
	}
	box(0, 24, "ftyp")
	box(24, 8, "free")
	box(32, 1, "mdat")
	binary.BigEndian.PutUint64(data[40:], offset-32)
	box(offset, len(data)-offset, "moov")
	box(offset+8, 108, "mvhd")
	binary.BigEndian.PutUint32(data[offset+16+12:], 1000)
	binary.BigEndian.PutUint32(data[offset+16+16:], 3104000)
	const track = offset + 8 + 108
	box(track, len(data)-track, "trak")
	box(track+8, 92, "tkhd")
	binary.BigEndian.PutUint16(data[track+8+88:], 804)
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body := data
		switch r.URL.Path {
		case "/invalid-size":
			body = bytes.Clone(data)
			binary.BigEndian.PutUint64(body[40:], 9)
		case "/beyond-end":
			body = bytes.Clone(data)
			binary.BigEndian.PutUint64(body[40:], uint64(len(body)))
		case "/no-index":
			body = bytes.Clone(data)
			copy(body[offset+4:], "free")
		case "/ordinary":
			body = bytes.Clone(data)
			binary.BigEndian.PutUint32(body[32:], offset-32)
		}
		if span := r.Header.Get("Range"); span != "" && !strings.HasPrefix(span, "bytes=0-") {
			if span != fmt.Sprintf("bytes=%d-%d", offset, offset+65535) {
				t.Errorf("unexpected metadata range %q", span)
			}
			switch r.URL.Path {
			case "/invalid-size", "/beyond-end":
				t.Errorf("tried to follow an invalid media box on %s", r.URL.Path)
			case "/ignored":
				r.Header.Del("Range")
			case "/wrong":
				w.Header().Set("Content-Range", fmt.Sprintf("bytes 0-65535/%d", len(data)))
				w.WriteHeader(http.StatusPartialContent)
				w.Write(data[offset : offset+65536])
				return
			}
		}
		http.ServeContent(w, r, "movie.mp4", time.Time{}, bytes.NewReader(body))
	}))
	defer origin.Close()
	grant := func(raw string) bool { return strings.HasPrefix(raw, origin.URL+"/") }
	p := &PluginSource{opts: PluginSourceOptions{AllowsURL: grant}, client: newPluginHTTPClient(grant, false), refererClient: newPluginHTTPClient(grant, true)}
	defer p.Close()
	for _, tc := range []struct {
		name, path, label string
		height            int
	}{
		{"user gets the same movie quality in the menu and at startup", "/movie", "804p", 804},
		{"user sees quality for ordinary 32-bit media boxes", "/ordinary", "804p", 804},
		{"user retains speed for an invalid extended size", "/invalid-size", "", 0},
		{"user retains speed for a box extending beyond the file", "/beyond-end", "", 0},
		{"user sees no guessed quality for a missing movie index", "/no-index", "", 0},
		{"user retains throughput when the CDN ignores ranges", "/ignored", "", 0},
		{"user sees no guessed quality for a misaligned response", "/wrong", "", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// When opening the menu and measuring the same route during startup.
			stream := PluginStream{URL: origin.URL + tc.path, Format: "mp4"}
			size := p.ProbeStreamSize(t.Context(), stream)
			media, sample := p.ProbeStreamDetails(t.Context(), stream)
			var wantDuration float64
			if tc.height > 0 {
				wantDuration = 3104
			}
			if media.DurationSeconds != wantDuration || media.Bytes != size.Bytes {
				t.Fatalf("measured media=%+v, want duration %v", media, wantDuration)
			}
			if size.Resolution != tc.label || size.Bytes != int64(len(data)) || sample.Height != tc.height || sample.BytesPerSecond == 0 {
				t.Fatalf("size=%+v sample=%+v", size, sample)
			}
		})
	}
}

func TestSmartMP4MovieClock(t *testing.T) {
	// An entire small mdat precedes a partially fetched movie index.
	data := make([]byte, 80)
	binary.BigEndian.PutUint32(data, 16)
	copy(data[4:], "ftyp")
	binary.BigEndian.PutUint32(data[16:], 16)
	copy(data[20:], "mdat")
	binary.BigEndian.PutUint32(data[32:], 2048)
	copy(data[36:], "moov")
	binary.BigEndian.PutUint32(data[40:], 120)
	copy(data[44:], "mvhd")
	data[48] = 1
	binary.BigEndian.PutUint32(data[68:], 2000000)
	binary.BigEndian.PutUint64(data[72:], 6209000000)
	if got := mp4HeaderDuration(data); got != 3104.5 {
		t.Fatalf("64-bit duration = %v", got)
	}
	for n := range len(data) {
		if got := mp4HeaderDuration(data[:n]); got != 0 {
			t.Fatalf("truncated clock reported %v at byte %d", got, n)
		}
	}
	binary.BigEndian.PutUint64(data[72:], ^uint64(0))
	if got := mp4HeaderDuration(data); got != 0 {
		t.Fatalf("indefinite clock reported %v", got)
	}
}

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
