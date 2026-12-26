package ffmpeg

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/nexmoe/BeePlayer/internal/model"
)

func TestThumbnailHDRColorFilter(t *testing.T) {
	var p probeResult
	if err := json.Unmarshal([]byte(`{"streams":[{"codec_type":"video","color_transfer":"smpte2084","side_data_list":[{"dv_profile":5}]}]}`), &p); err != nil {
		t.Fatal(err)
	}
	video, _, _ := p.tracks()
	if !video.needsSDRConversion() {
		t.Fatal("HDR / Dolby Vision was not detected")
	}
	filters := map[string]bool{"libplacebo": true, "zscale": true, "tonemap": true}
	graph, args, err := thumbnailColorFilter(video, filters, true)
	if err != nil || !strings.Contains(graph, "libplacebo=") || !strings.Contains(graph, "color_trc=bt709") || len(args) == 0 {
		t.Fatalf("Vulkan graph %q args %v error %v", graph, args, err)
	}
	graph, args, err = thumbnailColorFilter(video, filters, false)
	if err != nil || !strings.Contains(graph, "zscale=") || !strings.Contains(graph, "tonemap=tonemap=mobius") || len(args) != 0 {
		t.Fatalf("fallback graph %q args %v error %v", graph, args, err)
	}
	// The fallback is conventional HDR tone mapping, not an IPTPQc2 / RPU
	// reshaper. Its presence must not be interpreted as verified P5 color.
	if strings.Contains(graph, "libplacebo=") {
		t.Fatalf("fallback incorrectly selects libplacebo: %q", graph)
	}
	if _, _, err := thumbnailColorFilter(video, nil, false); err == nil {
		t.Fatal("missing HDR filters must not silently produce incorrect previews")
	}
	graph, args, err = thumbnailColorFilter(&stream{ColorTransfer: "bt709"}, nil, false)
	if graph != "" || len(args) != 0 || err != nil {
		t.Fatalf("SDR graph %q args %v error %v", graph, args, err)
	}
}

func TestTimeline(t *testing.T) {
	t.Run("user previews a local video and cancels stale thumbnail work", func(t *testing.T) {
		// Given a one-second video with a documented frame rate and metadata.
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		path := filepath.Join(t.TempDir(), "- test # clip.mp4")
		makeMedia(t, ctx, "-f", "lavfi", "-i", "testsrc2=size=64x36:rate=12", "-t", "1",
			"-c:v", "mpeg4", "-g", "3", "-metadata", "title=Test clip", path)
		c := NewController()
		// When the user opens the file and requests timeline previews.
		info, err := c.ProbeVideoInfo(ctx, path)
		if err != nil {
			t.Fatal(err)
		}
		if !info.HasVideo || info.HasAudio || info.HasArtwork || info.Width != 64 || info.Height != 36 ||
			info.Duration != time.Second || info.FPS != 12 || info.VideoCodec != "mpeg4" || info.Title != "Test clip" ||
			info.FileSize <= 0 || info.Format == "" {
			t.Fatalf("unexpected metadata: %+v", info)
		}
		var progress float64
		thumbs, err := c.GenerateThumbnails(ctx, path, 32, 4, func(batch []model.Thumbnail, p float64) {
			if len(batch) == 0 || p <= progress || p > 1 {
				t.Errorf("invalid progress: %v after %v", p, progress)
			}
			progress = p
		})
		// Then four scaled previews cover the timeline and the final progress is complete.
		if err != nil || len(thumbs) != 4 || progress != 1 {
			t.Fatalf("previews=%d progress=%v err=%v", len(thumbs), progress, err)
		}
		for i, thumb := range thumbs {
			if thumb.Width != 32 || thumb.Height != 18 || len(thumb.RGBA) != 32*18*4 ||
				math.Abs(thumb.RealTime-float64(i)/4) > 0.084 {
				t.Fatalf("unexpected thumbnail %d: %dx%d at %f", i, thumb.Width, thumb.Height, thumb.RealTime)
			}
		}
		stale, stop := context.WithCancel(ctx)
		defer stop()
		_, err = c.GenerateThumbnails(stale, path, 32, 40, func([]model.Thumbnail, float64) { stop() })
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("switching files returned %v", err)
		}
		if _, _, err = c.ReadArtwork(ctx, path); !errors.Is(err, ErrNoArtwork) {
			t.Fatalf("video without artwork returned %v", err)
		}
	})
	t.Run("user previews a video with sparse keyframes at their actual timestamps", func(t *testing.T) {
		// Given a one-second video containing only its first keyframe.
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		path := filepath.Join(t.TempDir(), "sparse.mp4")
		makeMedia(t, ctx, "-f", "lavfi", "-i", "testsrc2=size=64x36:rate=12", "-t", "1", "-c:v", "mpeg4", "-g", "120", path)
		// When previews are extracted with bounded decoding work.
		progress := 0.0
		thumbs, err := NewController().GenerateThumbnails(ctx, path, 32, 4, func(_ []model.Thumbnail, p float64) { progress = p })
		// Then the single actual keyframe is available without invented timestamps.
		if err != nil || len(thumbs) != 1 || thumbs[0].RealTime != 0 || progress != 1 {
			t.Fatalf("preview count=%d progress=%v err=%v", len(thumbs), progress, err)
		}
	})
	t.Run("user reads audio artwork from the original attachment", func(t *testing.T) {
		// Given a JPEG cover embedded in an MP3.
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		dir := t.TempDir()
		cover, audio := filepath.Join(dir, "cover.jpg"), filepath.Join(dir, "track.mp3")
		picture := image.NewRGBA(image.Rect(0, 0, 64, 32))
		buf := new(bytes.Buffer)
		if err := jpeg.Encode(buf, picture, nil); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(cover, buf.Bytes(), 0600); err != nil {
			t.Fatal(err)
		}
		makeMedia(t, ctx, "-f", "lavfi", "-i", "sine=frequency=440:duration=1", "-i", cover,
			"-map", "0:a", "-map", "1:v", "-c:v", "copy", "-disposition:v:0", "attached_pic", audio)
		// When BeePlayer reads the metadata and attached picture.
		c := NewController()
		info, err := c.ProbeVideoInfo(ctx, audio)
		if err != nil || !info.HasAudio || !info.HasArtwork || info.HasVideo {
			t.Fatalf("audio metadata: %+v, %v", info, err)
		}
		data, mime, err := c.ReadArtwork(ctx, audio)
		// Then the original JPEG is returned without treating it as video.
		if err != nil || mime != "image/jpeg" || !bytes.Equal(data, buf.Bytes()) {
			t.Fatalf("artwork mime=%s bytes=%d err=%v", mime, len(data), err)
		}
	})
}

func TestRetinaTimeline(t *testing.T) {
	for _, tc := range []struct {
		name, size string
		w, h       int
	}{
		{"user previews 1080p video at Retina resolution", "1920x1080", 640, 360},
		{"user previews portrait video at Retina resolution", "1080x1920", 360, 640},
		{"user previews a low-resolution video at its native size", "320x240", 320, 240},
		{"user previews widescreen video with non-square source pixels", "720x480", 640, 360},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Given a real video with the specified source dimensions and a 16:9
			// display aspect where the source uses non-square pixels.
			ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
			defer cancel()
			path := filepath.Join(t.TempDir(), "clip.mp4")
			args := []string{"-f", "lavfi", "-i", "testsrc2=size=" + tc.size + ":rate=1:duration=1"}
			if tc.size == "720x480" {
				args = append(args, "-vf", "setsar=32/27")
			}
			makeMedia(t, ctx, append(args, "-c:v", "mpeg4", path)...)
			// When the user asks for a Retina timeline preview.
			thumbs, err := NewController().GenerateThumbnails(ctx, path, 640, 1, nil)
			// Then the preview fits the Retina target without changing the
			// display aspect ratio or enlarging small source frames.
			if err != nil || len(thumbs) != 1 {
				t.Fatalf("previews=%d err=%v", len(thumbs), err)
			}
			if got := thumbs[0]; got.Width != tc.w || got.Height != tc.h || len(got.RGBA) != tc.w*tc.h*4 {
				t.Fatalf("preview=%dx%d (%d bytes), want %dx%d", got.Width, got.Height, len(got.RGBA), tc.w, tc.h)
			}
		})
	}
}

func TestRetinaExtractionQualityAndPriority(t *testing.T) {
	t.Run("user gets detailed previews from one low-priority extraction", func(t *testing.T) {
		// Given a detailed 1080p clip and a reference JPEG produced by real FFmpeg.
		ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
		defer cancel()
		dir := t.TempDir()
		clip, reference := filepath.Join(dir, "clip.mp4"), filepath.Join(dir, "reference.jpg")
		makeMedia(t, ctx, "-f", "lavfi", "-i", "testsrc2=s=1920x1080:r=8:d=1", "-c:v", "mpeg4", "-g", "1", clip)
		makeMedia(t, ctx, "-i", clip, "-vf", "scale=640:360:flags=lanczos,setsar=1", "-frames:v", "1",
			"-c:v", "mjpeg", "-q:v", "2", "-qmin", "2", "-qmax", "3", "-pix_fmt", "yuvj444p", "-threads:v", "1", reference)
		want, err := os.ReadFile(reference)
		if err != nil {
			t.Fatal(err)
		}
		c := NewController()
		runs := filepath.Join(dir, "runs")
		if runtime.GOOS != "windows" {
			bin, err := findExecutable("ffmpeg")
			if err != nil {
				t.Fatal(err)
			}
			t.Setenv("BEEPLAYER_TEST_FFMPEG", bin)
			t.Setenv("BEEPLAYER_TEST_FFMPEG_RUNS", runs)
			c.FFmpeg = filepath.Join(dir, "ffmpeg-launcher")
			// Observe the actual process priority before replacing this launcher
			// with the real encoder in the same process.
			const launcher = "#!/bin/sh\nps -o nice= -p \"$$\" >> \"$BEEPLAYER_TEST_FFMPEG_RUNS\" || exit 1\nexec \"$BEEPLAYER_TEST_FFMPEG\" \"$@\"\n"
			if err := os.WriteFile(c.FFmpeg, []byte(launcher), 0700); err != nil {
				t.Fatal(err)
			}
		}
		// When the user requests multiple timeline previews.
		batch, err := c.StreamThumbnails(ctx, clip, 640, 8, nil)
		// Then all frames arrive in one pass, with Lanczos and JPEG quality 2.
		if err != nil || len(batch.frames) != 8 {
			t.Fatalf("preview count=%d err=%v", len(batch.frames), err)
		}
		if !bytes.Equal(batch.frames[0].data, want) {
			t.Fatal("preview JPEG differs from the Lanczos quality-2 reference")
		}
		if runtime.GOOS != "windows" {
			data, err := os.ReadFile(runs)
			if err != nil {
				t.Fatal(err)
			}
			lines := strings.Fields(string(data))
			if len(lines) != 1 {
				t.Fatalf("expected one FFmpeg process, observed %d", len(lines))
			}
			priority, err := strconv.Atoi(lines[0])
			if err != nil || priority < 10 {
				t.Fatalf("FFmpeg niceness=%q, expected at least 10", lines[0])
			}
		}
	})
}

func TestDecodePNG(t *testing.T) {
	t.Run("user opens a transparent screenshot with premultiplied pixels", func(t *testing.T) {
		// Given a PNG with a translucent pixel.
		picture := image.NewNRGBA(image.Rect(0, 0, 2, 1))
		picture.SetNRGBA(1, 0, color.NRGBA{R: 200, G: 100, B: 50, A: 128})
		var buf bytes.Buffer
		if err := png.Encode(&buf, picture); err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(t.TempDir(), "screen.png")
		if err := os.WriteFile(path, buf.Bytes(), 0600); err != nil {
			t.Fatal(err)
		}
		// When the user opens the screenshot.
		rgba, w, h, err := new(Controller).DecodeImage(context.Background(), path)
		// Then dimensions and premultiplied channels can be used directly by the UI.
		if err != nil || w != 2 || h != 1 || !bytes.Equal(rgba, []byte{0, 0, 0, 0, 100, 50, 25, 128}) {
			t.Fatalf("pixels %v (%dx%d): %v", rgba, w, h, err)
		}
	})
}

func makeMedia(t *testing.T, ctx context.Context, args ...string) {
	t.Helper()
	bin, err := findExecutable("ffmpeg")
	if err != nil {
		t.Skip("ffmpeg unavailable")
	}
	if _, err := findExecutable("ffprobe"); err != nil {
		t.Skip("ffprobe unavailable")
	}
	args = append([]string{"-hide_banner", "-loglevel", "error", "-nostdin", "-y"}, args...)
	if out, err := exec.CommandContext(ctx, bin, args...).CombinedOutput(); err != nil {
		t.Fatalf("create media fixture: %v: %s", err, out)
	}
}

// The fixtures are 2x2 lossless images made with cwebp and cjxl.
func TestDecodeScreenshots(t *testing.T) {
	for _, fixture := range []struct{ extension, data string }{
		{"webp", "UklGRh4AAABXRUJQVlA4TBEAAAAvAUAAAAfQlmpVuv+BiOh/AAA="},
		{"jxl", "/woIEBBQXAgIAAEAYABLEsWChSTSI+4GAABPwTsAFfg3ONEYLQI="},
	} {
		t.Run("user opens a "+fixture.extension+" screenshot", func(t *testing.T) {
			// Given a lossless screenshot with known RGB values.
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			c := NewController()
			if fixture.extension == "jxl" {
				if _, err := findExecutable("djxl"); err != nil {
					data, err := runTool(ctx, "", "ffmpeg", 1<<20, nil, "-hide_banner", "-decoders")
					if err != nil || !strings.Contains(string(data), "jpegxl") {
						t.Skip("neither FFmpeg JPEG XL decoding nor djxl is installed")
					}
				}
			} else {
				c.FFmpeg = filepath.Join(t.TempDir(), "unused-ffmpeg")
			}
			data, err := base64.StdEncoding.DecodeString(fixture.data)
			if err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(t.TempDir(), "screenshot."+fixture.extension)
			if err := os.WriteFile(path, data, 0600); err != nil {
				t.Fatal(err)
			}
			// When BeePlayer decodes it for the thumbnail overlay.
			pixels, w, h, err := c.DecodeImage(ctx, path)
			// Then every pixel is opaque and its source color is preserved.
			want := bytes.Repeat([]byte{90, 45, 210, 255}, 4)
			if err != nil || w != 2 || h != 2 || !bytes.Equal(want, pixels) {
				t.Fatalf("pixels %v (%dx%d): %v", pixels, w, h, err)
			}
		})
	}
}

func TestLibraryVersions(t *testing.T) {
	t.Run("user can inspect packaged FFmpeg versions independently of the CLI", func(t *testing.T) {
		if runtime.GOOS != "darwin" {
			t.Skip("packaged macOS FFmpeg libraries required")
		}
		t.Chdir(filepath.Join("..", ".."))
		bundled, err := filepath.Glob(filepath.Join("deps", "darwin-"+runtime.GOARCH, "libavformat.*.dylib"))
		if err != nil {
			t.Fatal(err)
		}
		if len(bundled) == 0 {
			t.Skip("BeePlayer's packaged FFmpeg libraries are unavailable")
		}
		// When probing library versions.
		versions, err := ProbeLibraryVersions()
		// Then every library reports a plausible packed major version.
		if err != nil || versions.AVFormat>>16 < 59 || versions.AVCodec>>16 < 59 ||
			versions.AVUtil>>16 < 57 || versions.SWScale>>16 < 6 {
			t.Fatalf("versions %+v: %v", versions, err)
		}
	})
}

func TestExtractPoster(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	dir := t.TempDir()
	path := filepath.Join(dir, "sample.mp4")
	makeMedia(t, ctx, "-f", "lavfi", "-i", "testsrc2=size=320x180:rate=12", "-t", "2", "-c:v", "mpeg4", "-g", "6", path)

	c := NewController()
	thumb, batch, err := c.ExtractPoster(ctx, path, 160, 0.5)
	if err != nil {
		t.Fatalf("ExtractPoster: %v", err)
	}
	if thumb.Width != 160 || thumb.Height != 90 || len(thumb.RGBA) != 160*90*4 {
		t.Fatalf("unexpected poster dimensions: %dx%d (%d bytes)", thumb.Width, thumb.Height, len(thumb.RGBA))
	}

	// Store batch in ThumbnailCache and verify LookupFrame returns it cleanly.
	cache, err := NewThumbnailCache(filepath.Join(dir, "cache"), 4)
	if err != nil {
		t.Fatal(err)
	}
	key, err := NewCacheKey(path, 160)
	if err != nil {
		t.Fatal(err)
	}
	if err := cache.StoreBatch(key, batch); err != nil {
		t.Fatalf("StoreBatch: %v", err)
	}
	cached, ok, err := cache.LookupFrame(ctx, key, 0)
	if err != nil || !ok || cached.Width != 160 || cached.Height != 90 {
		t.Fatalf("LookupFrame cached poster = (%dx%d, ok=%v, err=%v)", cached.Width, cached.Height, ok, err)
	}

	// Seeking past EOF gracefully falls back to frame at 0s.
	fallback, _, err := c.ExtractPoster(ctx, path, 160, 999)
	if err != nil || fallback.Width != 160 || fallback.Height != 90 {
		t.Fatalf("ExtractPoster fallback = (%dx%d, err=%v)", fallback.Width, fallback.Height, err)
	}
}

func TestProbeMediaMetadataAndEmbeddedCovers(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	bin, err := findExecutable("ffmpeg")
	if err != nil {
		t.Skip("ffmpeg unavailable")
	}
	probeBin, err := findExecutable("ffprobe")
	if err != nil {
		t.Fatal(err)
	}
	controller := &Controller{FFmpeg: bin, FFprobe: probeBin}
	dir := t.TempDir()
	webp, err := base64.StdEncoding.DecodeString("UklGRiQAAABXRUJQVlA4IBgAAAAwAQCdASoQABAAAgA0JaQAA3AA/vv9UAA=")
	if err != nil {
		t.Fatal(err)
	}
	cover := filepath.Join(dir, "cover.webp")
	if err := os.WriteFile(cover, webp, 0600); err != nil {
		t.Fatal(err)
	}
	mkv := filepath.Join(dir, "fixture.mkv")
	makeMedia(t, ctx, "-f", "lavfi", "-i", "color=s=64x36:r=10:d=1",
		"-f", "lavfi", "-i", "anullsrc=r=8000:cl=mono", "-t", "1", "-c:v", "mpeg4", "-c:a", "pcm_s16le",
		"-metadata", "title=Version 5.1", "-metadata", "ALBUM_ARTIST=Fixture creator", "-metadata", "DATE=20260903",
		"-metadata", "GENRE=Education", "-metadata", "SYNOPSIS=Embedded overview",
		"-metadata", "PURL=https://www.youtube.com/watch?v=1-abCD2eF34", "-metadata", "COMMENT=Other note",
		"-attach", cover, "-metadata:s:t", "mimetype=image/webp", mkv)
	p, err := controller.probe(ctx, mkv)
	if err != nil {
		t.Fatal(err)
	}
	_, _, attachment := p.tracks()
	if attachment == nil || attachment.Type != "attachment" {
		t.Fatalf("fixture must exercise raw MKV attachment extraction: %+v", attachment)
	}
	want := MediaMetadata{
		Title: "Version 5.1", Artist: "Fixture creator", Genre: "Education", Date: "20260903",
		Description: "Embedded overview", SourceURL: "https://www.youtube.com/watch?v=1-abCD2eF34", DurationSec: 1,
		Width: 64, Height: 36, VideoCodec: "mpeg4", AudioCodec: "pcm_s16le", HasArtwork: true,
	}
	metadata, err := controller.ProbeMediaMetadata(ctx, mkv)
	if err != nil || *metadata != want {
		t.Fatalf("MKV metadata %+v, %v, want %+v", metadata, err, want)
	}
	if data, mime, err := controller.ReadArtwork(ctx, mkv); err != nil || mime != "image/webp" || !bytes.Equal(data, webp) {
		t.Fatalf("MKV cover length %d MIME %q error %v", len(data), mime, err)
	}

	var jpg bytes.Buffer
	if err := jpeg.Encode(&jpg, image.NewRGBA(image.Rect(0, 16, 32, 40)), nil); err != nil {
		t.Fatal(err)
	}
	cover = filepath.Join(dir, "cover.jpg")
	if err := os.WriteFile(cover, jpg.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	mp4 := filepath.Join(dir, "fixture.mp4")
	makeMedia(t, ctx, "-f", "lavfi", "-i", "color=s=64x36:r=10:d=1", "-i", cover, "-map", "0:v", "-map", "1:v",
		"-c:v:0", "mpeg4", "-c:v:1", "copy", "-disposition:v:1", "attached_pic", "-metadata", "artist=光影学院",
		"-metadata", "comment=https://www.bilibili.com/video/BV1ab2cD3eFg", mp4)
	metadata, err = controller.ProbeMediaMetadata(ctx, mp4)
	if err != nil || !metadata.HasArtwork || metadata.Artist != "光影学院" || metadata.Description != "" ||
		metadata.SourceURL != "https://www.bilibili.com/video/BV1ab2cD3eFg" || metadata.Width != 64 {
		t.Fatalf("MP4 metadata %+v, %v", metadata, err)
	}
	if data, mime, err := controller.ReadArtwork(ctx, mp4); err != nil || mime != "image/jpeg" || !bytes.Equal(data, jpg.Bytes()) {
		t.Fatalf("MP4 cover length %d MIME %q error %v", len(data), mime, err)
	}
}

func TestTracksPreferAttachedPicture(t *testing.T) {
	p := probeResult{Streams: []stream{
		{Index: 1, Type: "attachment", Tags: probeTags{"FILENAME": "Thumb.PNG"}},
		{Index: 2, Type: "video"},
		{Index: 3, Type: "video"},
	}}
	p.Streams[2].Disposition.Attached = 1
	video, _, artwork := p.tracks()
	if video == nil || video.Index != 2 || artwork == nil || artwork.Index != 3 {
		t.Fatalf("video=%+v artwork=%+v", video, artwork)
	}
	if got := metadataURL("Watch at https://youtu.be/1-abCD2eF34。"); got != "https://youtu.be/1-abCD2eF34" {
		t.Errorf("extracted URL %q", got)
	}
}
