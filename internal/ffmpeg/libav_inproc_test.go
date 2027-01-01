package ffmpeg

import (
	"bytes"
	"context"
	"errors"
	"image/jpeg"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unsafe"

	"github.com/nexmoe/BeePlayer/internal/model"
)

func TestLibAVLayout(t *testing.T) {
	t.Run("user with a mismatched media library gets an unsupported error", func(t *testing.T) {
		// Given FFmpeg library versions, when one component is replaced,
		// then only complete supported release families can read native data.
		for _, major := range []uint32{61, 62, 63} {
			v := LibraryVersions{major << 16, major << 16, (major - 2) << 16, (major - 53) << 16}
			if unsafe.Sizeof(uintptr(0)) == 8 && !supportedAV(v) {
				t.Errorf("rejected %d", major)
			}
			v.AVCodec += 1 << 16
			if supportedAV(v) {
				t.Errorf("accepted mixed %v", v)
			}
		}
		if supportedAV(LibraryVersions{}) || supportedAV(LibraryVersions{60 << 16, 60 << 16, 58 << 16, 7 << 16}) {
			t.Error("unverified version accepted")
		}
	})
}

func TestWebVTTCues(t *testing.T) {
	t.Run("user reads subtitle lines with ASS overrides, commas, Unicode and markup", func(t *testing.T) {
		// Given libavcodec's decoded ASS event, when exporting WebVTT,
		// then timestamps retain milliseconds and cue text cannot inject tags or a new cue.
		var out bytes.Buffer
		cue := assText("9,0,Default,,0,0,0,,{\\i1}Hello, 世界{\\i0}\\N<foo> & a --> b\\h!")
		if err := writeCue(&out, 3599999, 3600123, cue); err != nil {
			t.Fatal(err)
		}
		want := "00:59:59.999 --> 01:00:00.123\nHello, 世界\n&lt;foo&gt; &amp; a --&gt; b !\n\n"
		if out.String() != want {
			t.Fatalf("got %q want %q", out.String(), want)
		}
		out.Reset()
		if err := writeCue(&out, -30, 450, "a\r\n\r\nb"); err != nil || out.String() != "00:00:00.000 --> 00:00:00.450\na\nb\n\n" {
			t.Fatalf("negative start or blank lines: %q %v", out.String(), err)
		}
	})
}

func TestInProcessMedia(t *testing.T) {
	if _, err := loadLibAV(); err != nil {
		if os.Getenv("BEEPLAYER_TEST_LIBAV") != "" {
			t.Fatal(err)
		}
		t.Skip(err)
	}
	c := &Controller{InProcess: true, FFmpeg: "never-run", FFprobe: "never-run"}
	ctx := t.Context()
	t.Run("user cancels an unresponsive network preview", func(t *testing.T) {
		// Given an HTTP endpoint that accepts a request but sends no headers.
		waiting, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		release := make(chan struct{})
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			cancel()
			select {
			case <-r.Context().Done():
			case <-release:
			}
		}))
		defer server.Close()
		defer close(release)
		// When cancelled during open, then the native interrupt callback
		// should abort before the protocol's own read timeout.
		start := time.Now()
		_, err := c.ExtractStreamThumbnail(waiting, server.URL+"/movie", 32, 0)
		if err != nil && strings.Contains(err.Error(), "Protocol not found") {
			t.Skip("FFmpeg built without HTTP")
		}
		if !errors.Is(err, context.Canceled) || time.Since(start) > 5*time.Second {
			t.Fatalf("interrupt after %s: %v", time.Since(start), err)
		}
	})
	t.Run("user exports timed MP4 text and previews a sparse timeline", func(t *testing.T) {
		// Given an MP4 with a single keyframe and a caption after an empty interval.
		dir := t.TempDir()
		captions := compatFile(t, dir, "captions.srt", []byte("1\n00:00:00,250 --> 00:00:00,750\nOne & two\n"))
		path := filepath.Join(dir, "movie.mp4")
		makeMedia(t, ctx, "-f", "lavfi", "-i", "color=blue:size=64x36:rate=12:duration=1", "-i", captions, "-c:v", "mpeg4", "-g", "60", "-c:s", "mov_text", path)
		// When extracting text, then empty samples are skipped and timing preserved.
		vtt, err := c.ExtractSubtitleWebVTT(ctx, path, "0:s:0")
		if err != nil || string(vtt) != "WEBVTT\n\n00:00:00.250 --> 00:00:00.750\nOne &amp; two\n\n" {
			t.Fatalf("MP4: %q %v", vtt, err)
		}
		var progress float64
		batch, err := c.StreamThumbnails(ctx, path, 32, 8, func(_ []model.Thumbnail, p float64) { progress = p })
		if err != nil || len(batch.frames) != 1 || progress != 1 {
			t.Fatalf("sparse timeline: frames=%d progress=%v err=%v", len(batch.frames), progress, err)
		}
	})
	t.Run("user opens a tagged video with subtitles and an attached cover without executables", func(t *testing.T) {
		// Given a real movie with four keyframes, two timed captions and a JPEG cover.
		dir := t.TempDir()
		cover, art := compatCover(t, dir)
		captions := compatFile(t, dir, "captions.srt", []byte("1\n00:00:00,125 --> 00:00:00,375\nHello, 世界\nnext line\n\n2\n00:00:00,500 --> 00:00:00,750\nSecond\n"))
		path := filepath.Join(dir, "test.mkv")
		makeMedia(t, ctx, "-f", "lavfi", "-i", "color=red:size=64x36:rate=12:duration=1", "-i", captions, "-map", "0:v", "-map", "1:s", "-map", "1:s", "-c:v", "mpeg4", "-g", "3", "-c:s:0", "srt", "-c:s:1", "ass", "-metadata", "title=Test clip", "-attach", cover, "-metadata:s:t", "mimetype=image/jpeg", path)
		// When the user probes streams and exports previews, artwork and both caption tracks.
		info, err := c.ProbeVideoInfo(ctx, path)
		if err != nil || info.VideoCodec != "mpeg4" || info.Duration != time.Second || info.Width != 64 || info.Height != 36 || info.FPS != 12 || !info.HasArtwork || !strings.Contains(info.Format, "matroska") {
			t.Fatalf("info: %+v %v", info, err)
		}
		m, err := c.ProbeMediaMetadata(ctx, path)
		if err != nil || m.Title != "Test clip" || !m.HasArtwork || m.VideoCodec != "mpeg4" {
			t.Fatalf("metadata: %+v %v", m, err)
		}
		data, mime, err := c.ReadArtwork(ctx, path)
		if err != nil || mime != "image/jpeg" || !bytes.Equal(data, art) {
			t.Fatalf("cover: %s %d %v", mime, len(data), err)
		}
		// Then thumbnails contain the expected red pixels and use source timestamps.
		var progress float64
		thumbs, err := c.GenerateThumbnails(ctx, path, 32, 4, func(ts []model.Thumbnail, p float64) {
			if p <= progress || p > 1 {
				t.Errorf("progress %v after %v", p, progress)
			}
			progress = p
		})
		if err != nil || len(thumbs) != 4 || progress != 1 {
			t.Fatalf("thumbnails=%d progress=%v %v", len(thumbs), progress, err)
		}
		for i, v := range thumbs {
			if v.Width != 32 || v.Height != 18 || len(v.RGBA) != 32*18*4 || v.RGBA[0] < 220 || v.RGBA[1] > 32 || math.Abs(v.RealTime-float64(i)/4) > .01 {
				t.Fatalf("bad thumbnail %d %dx%d @ %v", i, v.Width, v.Height, v.RealTime)
			}
		}
		thumb, batch, err := c.ExtractPoster(ctx, path, 32, 0.55)
		if err != nil || thumb.Width != 32 || len(batch.frames) != 1 {
			t.Fatalf("poster: %d %v", thumb.Width, err)
		}
		data, err = c.ExtractPosterJPEG(ctx, path, 64, 999)
		if err != nil {
			t.Fatal(err)
		}
		if cfg, e := jpeg.DecodeConfig(bytes.NewReader(data)); e != nil || cfg.Width != 64 || cfg.Height != 36 {
			t.Fatalf("JPEG: %v %v", cfg, e)
		}
		// Stream poster extraction over HTTP (including out-of-range seek fallback to 0).
		streamSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.ServeFile(w, r, path)
		}))
		defer streamSrv.Close()
		sThumb, sBatch, sErr := c.ExtractStreamPoster(ctx, streamSrv.URL+"/movie.mp4", 64, 999)
		if sErr != nil {
			if !strings.Contains(sErr.Error(), "Protocol not found") {
				t.Fatalf("ExtractStreamPoster: %v", sErr)
			}
		} else {
			if sThumb.Width != 64 || sThumb.Height != 36 || len(sBatch.frames) != 1 {
				t.Fatalf("stream poster = (%dx%d, frames=%d)", sThumb.Width, sThumb.Height, len(sBatch.frames))
			}
			sJPEG, jErr := c.ExtractStreamPosterJPEG(ctx, streamSrv.URL+"/movie.mp4", 64, 0.25)
			if jErr != nil {
				t.Fatalf("ExtractStreamPosterJPEG: %v", jErr)
			}
			if cfg, e := jpeg.DecodeConfig(bytes.NewReader(sJPEG)); e != nil || cfg.Width != 64 || cfg.Height != 36 {
				t.Fatalf("stream JPEG: %v %v", cfg, e)
			}
		}
		for _, selector := range []string{"0:1", "0:s:0", "0:s:1"} {
			vtt, err := c.ExtractSubtitleWebVTT(ctx, path, selector)
			if err != nil || string(vtt) != "WEBVTT\n\n00:00:00.125 --> 00:00:00.375\nHello, 世界\nnext line\n\n00:00:00.500 --> 00:00:00.750\nSecond\n\n" {
				t.Fatalf("%s: %q %v", selector, vtt, err)
			}
		}
		for _, bad := range []string{"0:0", "1:s:0", "0:s:2", "0:-1", "0:s:a", "0:s:0:1"} {
			if _, e := c.ExtractSubtitleWebVTT(ctx, path, bad); e == nil {
				t.Errorf("accepted %q", bad)
			}
		}
		cancelled, cancel := context.WithCancel(ctx)
		defer cancel()
		if _, err = c.StreamThumbnails(cancelled, path, 32, 4, func([]model.Thumbnail, float64) { cancel() }); !errors.Is(err, context.Canceled) {
			t.Fatalf("cancel: %v", err)
		}
	})
	t.Run("user opens an audio track with no cover or video", func(t *testing.T) {
		// Given a music track, when artwork and previews are requested,
		// then the same absence errors as the CLI are returned.
		path := filepath.Join(t.TempDir(), "audio.mka")
		makeMedia(t, ctx, "-f", "lavfi", "-i", compatTone, "-c:a", "pcm_s16le", path)
		if m, e := c.ProbeMediaMetadata(ctx, path); e != nil || m.AudioCodec != "pcm_s16le" {
			t.Fatalf("audio: %+v %v", m, e)
		}
		if _, _, e := c.ReadArtwork(ctx, path); !errors.Is(e, ErrNoArtwork) {
			t.Fatalf("art: %v", e)
		}
		if _, e := c.GenerateThumbnails(ctx, path, 20, 3, nil); !errors.Is(e, ErrNoVideo) {
			t.Fatalf("thumb: %v", e)
		}
		if _, e := c.ProbeVideoInfo(ctx, compatFile(t, t.TempDir(), "broken.mkv", []byte("broken"))); e == nil {
			t.Fatal("accepted invalid media")
		}
	})
}

func TestLibAVPrefixes(t *testing.T) {
	t.Run("user loads only native fields verified by the Android build", func(t *testing.T) {
		// Given the LP64 field offsets asserted against FFmpeg headers by the
		// Android compiler, when Go lays out the same prefixes, then offsets match.
		if unsafe.Sizeof(uintptr(0)) != 8 {
			return
		}
		var f avFormat
		var s avStream
		var p avParams
		var pkt avPacket
		var frame avFrame
		var sub avSubtitle
		var r avRect
		for _, field := range []struct {
			name      string
			got, want uintptr
		}{
			{"input", unsafe.Offsetof(f.input), 8}, {"count", unsafe.Offsetof(f.count), 44}, {"streams", unsafe.Offsetof(f.streams), 48}, {"start", unsafe.Offsetof(f.start), 96}, {"tags", unsafe.Offsetof(f.tags), 192}, {"interrupt", unsafe.Offsetof(f.interrupt), 216},
			{"params", unsafe.Offsetof(s.params), 16}, {"time_base", unsafe.Offsetof(s.base), 32}, {"disposition", unsafe.Offsetof(s.disposition), 64}, {"metadata", unsafe.Offsetof(s.tags), 80}, {"fps", unsafe.Offsetof(s.fps), 88}, {"picture", unsafe.Offsetof(s.picture), 96},
			{"extra", unsafe.Offsetof(p.extra), 16}, {"side", unsafe.Offsetof(p.side), 32}, {"width", unsafe.Offsetof(p.width), 72}, {"trc", unsafe.Offsetof(p.transfer), 108}, {"side data size", unsafe.Sizeof(avSideData{}), 24},
			{"packet data", unsafe.Offsetof(pkt.data), 24}, {"index", unsafe.Offsetof(pkt.index), 36}, {"duration", unsafe.Offsetof(pkt.duration), 64},
			{"stride", unsafe.Offsetof(frame.strides), 64}, {"frame width", unsafe.Offsetof(frame.width), 104}, {"format", unsafe.Offsetof(frame.format), 116}, {"pts", unsafe.Offsetof(frame.pts), 136},
			{"rects", unsafe.Offsetof(sub.rects), 16}, {"subtitle size", unsafe.Sizeof(sub), 32}, {"ass", unsafe.Offsetof(r.ass), 88},
		} {
			if field.got != field.want {
				t.Errorf("%s=%d, want %d", field.name, field.got, field.want)
			}
		}
	})
}
