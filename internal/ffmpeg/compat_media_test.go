package ffmpeg

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"math"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nexmoe/BeePlayer/internal/model"
)

func compatFile(t *testing.T, dir, name string, data []byte) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	return path
}

func compatCover(t *testing.T, dir string) (string, []byte) {
	t.Helper()
	var b bytes.Buffer
	if err := jpeg.Encode(&b, image.NewRGBA(image.Rect(0, 0, 24, 24)), nil); err != nil {
		t.Fatal(err)
	}
	return compatFile(t, dir, "cover.jpg", b.Bytes()), b.Bytes()
}

const compatTone = "sine=frequency=440:sample_rate=48000:duration=1"

func compatCheckContainer(t *testing.T, path, formats string) {
	t.Helper()
	want := strings.TrimPrefix(filepath.Ext(path), ".")
	switch want {
	case "mkv":
		want = "matroska"
	case "ts":
		want = "mpegts"
	}
	// ffprobe groups related demuxers such as mov,mp4 and matroska,webm.
	if !slices.Contains(strings.Split(formats, ","), want) {
		t.Errorf("container %q for %q, want %s", formats, path, want)
	}
}

func TestCompatVideo(t *testing.T) {
	for _, tc := range []struct {
		name, video, audio, hdr  string
		w, h, previewW, previewH int
	}{
		{"faststart.mp4", "h264", "aac", "", 160, 90, 64, 36},
		{"tail.mp4", "h264", "aac", "", 160, 90, 64, 36},
		{"chapters.mkv", "h264", "flac", "", 160, 90, 64, 36},
		{"web.webm", "vp9", "opus", "", 160, 90, 64, 36},
		{"broadcast.ts", "h264", "aac", "", 160, 90, 64, 36},
		{"quicktime.mov", "h264", "pcm_s16le", "", 160, 90, 64, 36},
		{"portrait.mp4", "h264", "", "", 90, 160, 36, 64},
		{"anamorphic.mp4", "h264", "", "", 96, 72, 64, 36},
		{"pq.mp4", "h264", "", "PQ", 160, 90, 64, 36},
		{"hlg.mp4", "h264", "", "HLG", 160, 90, 64, 36},
		{"single.mp4", "h264", "", "", 160, 90, 64, 36},
	} {
		t.Run("user previews "+tc.name, func(t *testing.T) {
			// Given deterministic one-second sources with frequent keyframes.
			ctx, cancel := context.WithTimeout(t.Context(), 45*time.Second)
			defer cancel()
			dir := t.TempDir()
			path := filepath.Join(dir, tc.name)
			args := []string{"-f", "lavfi", "-i", fmt.Sprintf("testsrc2=s=%dx%d:r=25:d=1", tc.w, tc.h)}
			if tc.audio != "" {
				args = append(args, "-f", "lavfi", "-i", compatTone)
			}
			var cover []byte
			if tc.name == "chapters.mkv" {
				var jpg string
				jpg, cover = compatCover(t, dir)
				chapters := compatFile(t, dir, "chapters.txt", []byte(";FFMETADATA1\n[CHAPTER]\nTIMEBASE=1/1000\nSTART=0\nEND=500\ntitle=Opening\n[CHAPTER]\nTIMEBASE=1/1000\nSTART=500\nEND=1000\ntitle=Finale\n"))
				for i, line := range []string{"Hello", "你好"} {
					srt := compatFile(t, dir, fmt.Sprintf("%d.srt", i), []byte("1\n00:00:00,100 --> 00:00:00,800\n"+line+"\n"))
					args = append(args, "-i", srt)
				}
				args = append(args, "-i", chapters, "-map", "0:v", "-map", "1:a", "-map", "1:a", "-map", "2:s", "-map", "3:s", "-map_chapters", "4",
					"-c:a:0", "aac", "-c:a:1", "flac", "-disposition:a:0", "0", "-disposition:a:1", "default", "-c:s", "srt", "-attach", jpg, "-metadata:s:t", "mimetype=image/jpeg")
			} else if tc.audio != "" {
				encoder := tc.audio
				if encoder == "opus" {
					encoder = "libopus"
				}
				args = append(args, "-c:a", encoder)
			}
			if tc.video == "vp9" {
				args = append(args, "-c:v", "libvpx-vp9", "-deadline", "realtime", "-cpu-used", "8")
			} else {
				args = append(args, "-c:v", "libx264", "-preset", "ultrafast")
			}
			switch tc.name {
			case "faststart.mp4":
				args = append(args, "-movflags", "+faststart")
			case "single.mp4":
				args = append(args, "-frames:v", "1")
			case "anamorphic.mp4":
				args = append(args, "-vf", "setsar=4/3")
			case "pq.mp4", "hlg.mp4":
				trc := "smpte2084"
				if tc.hdr == "HLG" {
					trc = "arib-std-b67"
				}
				args = append(args, "-vf", "setparams=color_primaries=bt2020:colorspace=bt2020nc:color_trc="+trc)
			}
			makeMedia(t, ctx, append(args, "-threads:v", "1", "-g", "5", path)...)
			if tc.name == "faststart.mp4" || tc.name == "tail.mp4" {
				data, err := os.ReadFile(path)
				if err != nil {
					t.Fatal(err)
				}
				moov, mdat := bytes.Index(data, []byte("moov")), bytes.Index(data, []byte("mdat"))
				if min(moov, mdat) < 0 || (moov < mdat) != (tc.name == "faststart.mp4") {
					t.Fatalf("unexpected atoms moov=%d mdat=%d", moov, mdat)
				}
			}
			// When the library and player inspect the same file.
			c := NewController()
			meta, err := c.ProbeMediaMetadata(ctx, path)
			if err != nil {
				t.Fatal(err)
			}
			info, err := c.ProbeVideoInfo(ctx, path)
			if err != nil {
				t.Fatal(err)
			}
			// Then track selection ignores cover art and honors the default audio stream.
			compatCheckContainer(t, path, info.Format)
			duration, tolerance := 1.0, 0.05
			if tc.name == "single.mp4" {
				duration, tolerance = 0.04, 0.001
			}
			if !info.HasVideo || info.HasAudio != (tc.audio != "") || info.HasArtwork != (cover != nil) ||
				info.Width != tc.w || info.Height != tc.h || info.VideoCodec != tc.video || info.AudioCodec != tc.audio ||
				info.HDRFormat != tc.hdr || info.FPS != 25 || math.Abs(info.Duration.Seconds()-duration) > tolerance ||
				info.FileSize <= 0 {
				t.Fatalf("unexpected playback info %+v", info)
			}
			if meta.VideoCodec != tc.video || meta.AudioCodec != tc.audio || meta.Width != tc.w || meta.Height != tc.h ||
				meta.HasArtwork != info.HasArtwork || meta.HDRFormat != tc.hdr || math.Abs(meta.DurationSec-info.Duration.Seconds()) > 1e-6 {
				t.Fatalf("metadata %+v disagrees with playback info %+v", meta, info)
			}
			compatCheckCover(t, ctx, c, path, cover)
			if tc.name == "chapters.mkv" {
				compatCheckMKV(t, ctx, c, path)
			}
			count := 2
			if tc.name == "single.mp4" {
				count = 1
			}
			compatCheckPreviews(t, ctx, c, path, tc.previewW, tc.previewH, count, tc.hdr != "")
			// Homebrew installs ffmpeg-full alongside its smaller default build.
			// Exercise real tone mapping as well when that build is present.
			if tc.hdr != "" {
				if full, err := exec.LookPath("/opt/homebrew/opt/ffmpeg-full/bin/ffmpeg"); err == nil {
					compatCheckPreviews(t, ctx, &Controller{FFmpeg: full}, path, tc.previewW, tc.previewH, count, false)
				}
			}
		})
	}
}

func compatCheckMKV(t *testing.T, ctx context.Context, c *Controller, path string) {
	t.Helper()
	probe, err := findExecutable("ffprobe")
	if err != nil {
		t.Fatal(err)
	}
	chapters, err := exec.CommandContext(ctx, probe, "-v", "error", "-show_chapters", "-of", "json", path).Output()
	if err != nil || !bytes.Contains(chapters, []byte("Opening")) || !bytes.Contains(chapters, []byte("Finale")) {
		t.Fatalf("chapter fixture %s: %v", chapters, err)
	}
	review, err := c.ProbeReviewMetadata(ctx, path)
	if err != nil || len(review.AudioStreams) != 2 || review.AudioStreams[0].Codec != "aac" || review.AudioStreams[1].Codec != "flac" {
		t.Fatalf("audio tracks %+v: %v", review, err)
	}
	for i, line := range []string{"Hello", "你好"} {
		vtt, err := c.ExtractSubtitleWebVTT(ctx, path, fmt.Sprintf("0:s:%d", i))
		if err != nil || !bytes.HasPrefix(vtt, []byte("WEBVTT")) || !bytes.Contains(vtt, []byte(" --> ")) || !bytes.Contains(vtt, []byte(line)) {
			t.Errorf("track %d: %q, %v", i, vtt, err)
		}
	}
	if _, err := c.ExtractSubtitleWebVTT(ctx, path, "0:s:2"); err == nil {
		t.Error("accepted missing subtitle track")
	}
}

func compatCheckCover(t *testing.T, ctx context.Context, c *Controller, path string, want []byte) {
	t.Helper()
	data, mime, err := c.ReadArtwork(ctx, path)
	if want == nil {
		if !errors.Is(err, ErrNoArtwork) || len(data) != 0 || mime != "" {
			t.Errorf("unexpected cover: %d bytes, %s, %v", len(data), mime, err)
		}
	} else if err != nil || mime != "image/jpeg" || !bytes.Equal(data, want) {
		t.Errorf("original JPEG lost: %d bytes, %s, %v", len(data), mime, err)
	}
}

func compatCheckPreviews(t *testing.T, ctx context.Context, c *Controller, path string, w, h, count int, allowMissingHDRFilters bool) {
	t.Helper()
	poster, _, posterErr := c.ExtractPoster(ctx, path, 64, 0)
	var frames []model.Thumbnail
	var progress float64
	batch, err := c.StreamThumbnails(ctx, path, 64, count, func(ts []model.Thumbnail, p float64) {
		if !(p > progress && p <= 1) {
			t.Errorf("progress %v after %v", p, progress)
		}
		progress = p
		frames = append(frames, ts...)
	})
	// Minimal FFmpeg distributions cannot tone map. Require an explicit capability
	// error from both preview paths, never an incorrectly colored SDR preview.
	if allowMissingHDRFilters && posterErr != nil && err != nil && strings.Contains(posterErr.Error(), "HDR thumbnail conversion requires") && strings.Contains(err.Error(), "HDR thumbnail conversion requires") {
		bin, e := findExecutable("ffmpeg")
		if e != nil {
			t.Fatal(e)
		}
		filters, e := exec.CommandContext(ctx, bin, "-hide_banner", "-filters").Output()
		if e != nil || (bytes.Contains(filters, []byte(" zscale ")) && bytes.Contains(filters, []byte(" tonemap "))) || len(frames) != 0 {
			t.Fatalf("unexpected HDR rejection: %v / %v", posterErr, e)
		}
		t.Log("HDR tags recognized, SDR conversion unavailable")
		return
	}
	if posterErr != nil || err != nil || len(frames) != count || progress != 1 {
		t.Fatalf("poster=%v stream=%v frames=%d progress=%g", posterErr, err, len(frames), progress)
	}
	for i, f := range append(frames, poster) {
		if f.Width != w || f.Height != h || len(f.RGBA) != 4*w*h {
			t.Errorf("image %d: %dx%d, %d bytes, want %dx%d", i, f.Width, f.Height, len(f.RGBA), w, h)
		}
		if i < count && !(f.RealTime >= 0 && f.RealTime < 1.1 && (i == 0 || f.RealTime > frames[i-1].RealTime)) {
			t.Errorf("timestamp %d: %v", i, f.RealTime)
		}
	}
	dir := t.TempDir()
	cache, err := NewThumbnailCache(dir, 4)
	if err != nil {
		t.Fatal(err)
	}
	key, err := NewCacheKey(path, 64)
	if err != nil {
		t.Fatal(err)
	}
	if err = cache.StoreBatch(key, batch); err != nil {
		t.Fatal(err)
	}
	cold, err := NewThumbnailCache(dir, 4)
	if err != nil {
		t.Fatal(err)
	}
	cached, ok, err := cold.LookupContext(ctx, key)
	if err != nil || !ok || !reflect.DeepEqual(cached, frames) {
		t.Fatalf("disk timeline differs: %d frames, hit=%v, %v", len(cached), ok, err)
	}
}

func TestCompatAudio(t *testing.T) {
	for _, tc := range []struct {
		name, codec string
		art         bool
	}{
		{"id3.mp3", "mp3", true}, {"picture.flac", "flac", true}, {"plain.wav", "pcm_s16le", false}, {"plain.ogg", "opus", false},
	} {
		t.Run("user opens "+tc.name, func(t *testing.T) {
			// Given a track with or without an embedded album cover.
			ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
			defer cancel()
			dir := t.TempDir()
			path := filepath.Join(dir, tc.name)
			args := []string{"-f", "lavfi", "-i", compatTone}
			var cover []byte
			if tc.art {
				var jpg string
				jpg, cover = compatCover(t, dir)
				args = append(args, "-i", jpg, "-map", "0:a", "-map", "1:v", "-c:v", "copy", "-disposition:v", "attached_pic")
			}
			encoder := tc.codec
			switch encoder {
			case "mp3":
				encoder = "libmp3lame"
				args = append(args, "-id3v2_version", "3")
			case "opus":
				encoder = "libopus"
			}
			makeMedia(t, ctx, append(args, "-c:a", encoder, "-metadata", "title=Bee Song", path)...)
			// When playback, library and timeline read it.
			c := NewController()
			m, err := c.ProbeMediaMetadata(ctx, path)
			if err != nil {
				t.Fatal(err)
			}
			info, err := c.ProbeVideoInfo(ctx, path)
			if err != nil {
				t.Fatal(err)
			}
			// Then the picture can be read independently and never becomes a video track.
			compatCheckContainer(t, path, info.Format)
			if m.VideoCodec != "" || m.AudioCodec != tc.codec || m.HasArtwork != tc.art || info.HasVideo || !info.HasAudio || info.HasArtwork != tc.art || info.AudioCodec != tc.codec || info.Title != "Bee Song" || math.Abs(m.DurationSec-1) > .1 {
				t.Fatalf("metadata=%+v playback=%+v", m, info)
			}
			compatCheckCover(t, ctx, c, path, cover)
			if _, _, err := c.ExtractPoster(ctx, path, 64, 0); !errors.Is(err, ErrNoVideo) {
				t.Errorf("poster: %v", err)
			}
			if _, err := c.StreamThumbnails(ctx, path, 64, 2, nil); !errors.Is(err, ErrNoVideo) {
				t.Errorf("timeline: %v", err)
			}
		})
	}
}

func TestCompatDamagedMedia(t *testing.T) {
	for _, name := range []string{"empty.mp4", "noise.mp4", "noise.mkv", "cut.mp4", "missing.mp4", "directory"} {
		t.Run("user opens "+name, func(t *testing.T) {
			// Given invalid media or a real MP4 cut before the sample table.
			ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
			defer cancel()
			dir := t.TempDir()
			path := filepath.Join(dir, name)
			switch name {
			case "directory":
				path = dir
			case "missing.mp4":
			case "cut.mp4":
				makeMedia(t, ctx, "-f", "lavfi", "-i", "testsrc2=s=160x90:r=25:d=1", "-c:v", "libx264", "-preset", "ultrafast", path)
				stat, err := os.Stat(path)
				if err != nil || stat.Size() <= 4096 {
					t.Fatalf("invalid source: %v %v", stat, err)
				}
				if err = os.Truncate(path, 4096); err != nil {
					t.Fatal(err)
				}
			case "empty.mp4":
				compatFile(t, dir, name, nil)
			default:
				data := make([]byte, 8192)
				rand.New(rand.NewSource(31)).Read(data)
				compatFile(t, dir, name, data)
			}
			// When each consumer tries to read it.
			c := NewController()
			m, e1 := c.ProbeMediaMetadata(ctx, path)
			i, e2 := c.ProbeVideoInfo(ctx, path)
			a, _, e3 := c.ReadArtwork(ctx, path)
			p, _, e4 := c.ExtractPoster(ctx, path, 64, 0)
			b, e5 := c.StreamThumbnails(ctx, path, 64, 1, nil)
			sub, e6 := c.ExtractSubtitleWebVTT(ctx, path, "0:s:0")
			// Then no partial data escapes, and a deadline is never counted as rejection.
			if ctx.Err() != nil || e1 == nil || e2 == nil || e3 == nil || e4 == nil || e5 == nil || e6 == nil || m != nil || i != nil || len(a)+len(p.RGBA)+len(b.frames)+len(sub) != 0 {
				t.Fatalf("unexpected results: %v %v %v %v %v %v context=%v", e1, e2, e3, e4, e5, e6, ctx.Err())
			}
		})
	}
}

func TestCompatCorruptThumbnailCache(t *testing.T) {
	t.Run("user scrubs again after a broken disk entry", func(t *testing.T) {
		// Given a real cache entry overwritten with a broken header.
		dir := t.TempDir()
		cache, err := NewThumbnailCache(dir, 1)
		if err != nil {
			t.Fatal(err)
		}
		key := CacheKey{FileHash: "sample", Width: 2}
		want := []model.Thumbnail{{Width: 2, Height: 2, RGBA: bytes.Repeat([]byte{42, 64, 10, 255}, 4)}}
		if err = cache.Store(key, want); err != nil {
			t.Fatal(err)
		}
		files, err := filepath.Glob(filepath.Join(dir, "*.beethumb"))
		if err != nil || len(files) != 1 {
			t.Fatalf("cache files: %v %v", files, err)
		}
		if err = os.WriteFile(files[0], []byte("bad cache"), 0600); err != nil {
			t.Fatal(err)
		}
		// When the user reopens the player and seeks.
		cache, err = NewThumbnailCache(dir, 1)
		if err != nil {
			t.Fatal(err)
		}
		got, ok, err := cache.Lookup(key)
		// Then corruption becomes a clean miss and a fresh write can replace it.
		if ok || err != nil || len(got) != 0 {
			t.Fatalf("hit=%v err=%v", ok, err)
		}
		if _, err = os.Stat(files[0]); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("damaged cache remains: %v", err)
		}
		if err = cache.Store(key, want); err != nil {
			t.Fatal(err)
		}
		frame, ok, err := cache.LookupFrame(t.Context(), key, 0)
		if !ok || err != nil || !reflect.DeepEqual(frame, want[0]) {
			t.Fatalf("recovery: %+v hit=%v err=%v", frame, ok, err)
		}
	})
}
