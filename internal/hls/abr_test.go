package hls

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Surface: ffmpeg-packaged HLS over HTTP, decoded by FFmpeg's native HLS demuxer.
func TestAdaptivePlaybackDecode(t *testing.T) {
	t.Run("user sees all frames when playback switches to a larger picture", func(t *testing.T) {
		// Given two independently decodable versions of the same twelve-second program.
		encoder, err := exec.LookPath("ffmpeg")
		if err != nil {
			t.Skip(err)
		}
		decoder, err := exec.LookPath("ffprobe")
		if err != nil {
			t.Skip(err)
		}
		ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
		defer cancel()
		dir := t.TempDir()
		var master strings.Builder
		fmt.Fprintln(&master, "#EXTM3U")
		for i, size := range []string{"320x180", "640x360"} {
			cmd := exec.CommandContext(ctx, encoder, "-v", "error", "-nostdin", "-f", "lavfi", "-i", "testsrc2=size="+size+":rate=20:duration=12", "-c:v", "libx264", "-preset", "ultrafast", "-profile:v", "baseline", "-level:v", "3.0", "-g", "20", "-f", "hls", "-hls_flags", "independent_segments", "-hls_playlist_type", "vod", "-hls_time", "1", size+".m3u8")
			cmd.Dir = dir
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("encode: %v %s", err, out)
			}
			fmt.Fprintf(&master, "#EXT-X-STREAM-INF:BANDWIDTH=%d,CODECS=\"avc1.42c01e\",RESOLUTION=%s\n%s.m3u8\n", (i+1)*700000, size, size)
		}
		if err := os.WriteFile(filepath.Join(dir, "master.m3u8"), []byte(master.String()), 0600); err != nil {
			t.Fatal(err)
		}
		origin := httptest.NewServer(http.FileServer(http.Dir(dir)))
		defer origin.Close()
		s, err := Open(ctx, origin.URL+"/master.m3u8", Options{})
		if err != nil {
			t.Fatal(err)
		}
		defer s.Close()
		// When the native demuxer consumes the VOD with a healthy reserve.
		s.Update(128, 1, false)
		out, err := exec.CommandContext(ctx, decoder, "-v", "error", "-select_streams", "v:0", "-show_entries", "frame=width", "-of", "csv=p=0", s.URL).CombinedOutput()
		if err != nil {
			t.Fatalf("decode: %v %s", err, out)
		}
		// Then both widths were rendered and no frames were lost at the transition.
		low, high := 0, 0
		for line := range strings.SplitSeq(string(out), "\n") {
			width, _, _ := strings.Cut(line, ",")
			switch width {
			case "320":
				low++
			case "640":
				high++
			case "":
			default:
				t.Errorf("decoder error %q", line)
			}
		}
		t.Logf("decoded %d low and %d high frames, stats %+v", low, high, s.Stats())
		if low == 0 || high == 0 || low+high != 240 || s.Stats().Switches != 1 {
			t.Fatalf("unexpected ABR output (%d,%d)", low, high)
		}
	})
}
