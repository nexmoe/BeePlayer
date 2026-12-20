package ffmpeg

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nexmoe/BeePlayer/internal/model"
)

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
		// Given a macOS host with the reference package's FFmpeg libraries.
		const bundledAVFormat = "/Applications/IINA.app/Contents/Frameworks/libavformat.63.dylib"
		if _, err := os.Stat(bundledAVFormat); err != nil {
			t.Skip("reference IINA FFmpeg package is unavailable")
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
