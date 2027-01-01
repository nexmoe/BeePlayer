package agent

import (
	"bytes"
	"context"
	"errors"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nexmoe/BeePlayer/internal/ffmpeg"
	"github.com/nexmoe/BeePlayer/internal/library"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/player"
	"github.com/nexmoe/BeePlayer/internal/subtitle"
)

const fixtureSRT = "1\n00:00:00,500 --> 00:00:01,500\nA subtitle cue.\n"

func mediaContextWithSnapshot(update func(*player.Snapshot), ff *ffmpeg.Controller) *PlayerMediaContext {
	info := player.NewPlaybackInfo()
	info.Update(update)
	return NewPlayerMediaContext(&player.Core{Info: info}, ff)
}

func TestMediaKeyForURL(t *testing.T) {
	for _, raw := range []string{"", "/videos/A Movie.mkv", "C:\\Videos\\A Movie.mkv", "file-id", "file:///videos/A%20Movie.mkv", "http://name:pass@example.com/video?token=secret#p"} {
		got := MediaKeyForURL(raw)
		if got != library.LegacyMediaKey(raw) {
			t.Errorf("key for %q = %q", raw, got)
		}
		if strings.Contains(raw, "://") && !strings.HasPrefix(got, "legacy-url:") {
			t.Errorf("URL key is not private: %q", got)
		}
	}
}

func TestMediaKeyForSnapshotPrefersStableKey(t *testing.T) {
	stable := "file:eaacec056749a54b074b47c6a55d723be884a718f5b7100c9fca83b4d8dcae79"
	m := mediaContextWithSnapshot(func(s *player.Snapshot) {
		s.CurrentURL = "https://route-a.example.com/ep-965/index.m3u8?token=aaa"
		s.MediaKey = stable
	}, nil)
	if got := m.MediaKey(); got != stable {
		t.Fatalf("MediaKey() = %q, want %q", got, stable)
	}
	if got := MediaKeyForSnapshot(m.Core.Info.Snapshot()); got != stable {
		t.Fatalf("MediaKeyForSnapshot() = %q, want %q", got, stable)
	}
	// Switching to a different route/CDN URL for the same episode keeps the exact same MediaKey.
	m.Core.Info.Update(func(s *player.Snapshot) {
		s.CurrentURL = "https://route-b.example.com/ep-965/index.m3u8?token=bbb"
	})
	if got := m.MediaKey(); got != stable {
		t.Fatalf("MediaKey() after route switch = %q, want %q", got, stable)
	}
	// A non-tracked playback without MediaKey falls back to CurrentURL.
	m.Core.Info.Update(func(s *player.Snapshot) {
		s.MediaKey = ""
		s.CurrentURL = "/videos/Local.mkv"
	})
	if got := m.MediaKey(); got != "/videos/Local.mkv" {
		t.Fatalf("fallback MediaKey() = %q, want %q", got, "/videos/Local.mkv")
	}
}

func TestPlayerMediaContextSnapshotAndTranscripts(t *testing.T) {
	sidecar := filepath.Join(t.TempDir(), "sidecar.srt")
	if err := os.WriteFile(sidecar, []byte(fixtureSRT), 0600); err != nil {
		t.Fatal(err)
	}
	m := mediaContextWithSnapshot(func(s *player.Snapshot) {
		s.CurrentURL = "/videos/A Movie.mkv"
		s.MediaTitle = "A Movie"
		s.Duration, s.Position = 120, 20
		s.VideoTracks = []model.Track{{ID: 1, Type: model.TrackVideo}}
		s.SID = 3
		s.SubTracks = []model.Track{
			{ID: 2, Codec: "pgssub"},
			{ID: 3, Codec: "srt", Title: "English", Lang: "eng", External: true, ExternalFilename: sidecar},
		}
		s.Chapters = []model.Chapter{{Index: 0, Title: "Start"}, {Index: 1, Title: "Finish", Time: 100}}
	}, nil)
	if m.MediaKey() != "/videos/A Movie.mkv" || m.Title() != "A Movie" || m.DurationSec() != 120 ||
		m.CurrentTimeSec() != 20 || !m.HasVideo() {
		t.Fatalf("wrong snapshot: %q, %q, %v, %v, %v", m.MediaKey(), m.Title(), m.DurationSec(), m.CurrentTimeSec(), m.HasVideo())
	}
	m.ResolveMediaKey = func(string) string { return "library-file-id" }
	if m.MediaKey() != "library-file-id" {
		t.Fatalf("wrong library ID: %q", m.MediaKey())
	}
	if chapters := m.Chapters(); len(chapters) != 2 || chapters[1] != (ChapterInfo{Index: 1, Title: "Finish", StartSec: 100}) {
		t.Fatalf("chapters = %+v", chapters)
	}
	sources := m.ListSubtitles()
	if len(sources) != 1 || !sources[0].External || !sources[0].Selected || sources[0].Language != "eng" || sources[0].Key != "sub:3" {
		t.Fatalf("sources = %+v", sources)
	}
	ctx := t.Context()
	cues, err := m.LoadTranscript(ctx, sources[0].Key)
	if err != nil || len(cues) != 1 || cues[0].Text != "A subtitle cue." || cues[0].StartMs != 500 || cues[0].EndMs != 1500 {
		t.Fatalf("cues = %+v, %v", cues, err)
	}
	if _, err := m.LoadTranscript(ctx, "sub:2"); !errors.Is(err, subtitle.ErrBitmapSubtitle) {
		t.Fatalf("bitmap error = %v", err)
	}
	if _, err := m.LoadTranscript(ctx, "unknown"); err == nil {
		t.Fatal("accepted an unknown source")
	}

	cached := []subtitle.Cue{{Text: "cached translation", StartMs: 500, EndMs: 1500}}
	m.SubtitleCodepage, m.SubtitleLanguages = "auto", []string{"en"}
	m.TranscriptLoader = func(_ context.Context, media string, track model.Track, tracks []model.Track, cp string, langs []string) ([]subtitle.Cue, error) {
		if media != m.MediaPath() || track.ID != 3 || len(tracks) != 2 || cp != "auto" || len(langs) != 1 || langs[0] != "en" {
			t.Fatalf("loader args = %q, %+v, %+v, %q, %v", media, track, tracks, cp, langs)
		}
		return cached, nil
	}
	cues, err = m.LoadTranscript(ctx, "sub:3")
	if err != nil || len(cues) != 1 || cues[0] != cached[0] {
		t.Fatalf("cached cues = %+v, %v", cues, err)
	}
	cues[0].Text = "caller mutation"
	if cached[0].Text != "cached translation" {
		t.Fatal("caller mutation leaked into shared transcript cache")
	}
}

func TestPlayerMediaContextLoopbackSubtitle(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/track.srt" {
			http.Redirect(w, r, "/track.srt", http.StatusFound)
			return
		}
		io.WriteString(w, fixtureSRT)
	}))
	defer server.Close()
	m := &PlayerMediaContext{}
	cues, err := m.loadExternalTranscript(t.Context(), server.URL+"/track.srt")
	if err != nil || len(cues) != 1 || cues[0].Text != "A subtitle cue." {
		t.Fatalf("loopback cues = %+v, %v", cues, err)
	}
	for _, path := range []string{server.URL + "/redirect.srt", "http://example.com:80/track.srt", "http://127.0.0.1/track.srt"} {
		if _, err := m.loadExternalTranscript(t.Context(), path); err == nil {
			t.Errorf("accepted unsafe sidecar %q", path)
		}
	}
}

func TestPlayerMediaContextRequiresMedia(t *testing.T) {
	m := &PlayerMediaContext{}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if m.Title() != "" || m.MediaKey() != "" || m.HasVideo() {
		t.Fatal("empty player context exposed media")
	}
	if _, err := m.LoadTranscript(ctx, "sub:1"); !errors.Is(err, context.Canceled) {
		t.Errorf("canceled transcript: %v", err)
	}
	if _, _, _, err := m.CaptureFrame(ctx, 0, 48); !errors.Is(err, context.Canceled) {
		t.Errorf("canceled capture: %v", err)
	}
	if err := m.ExportClip(ctx, 0, 1, "ignored.mp4"); !errors.Is(err, context.Canceled) {
		t.Errorf("canceled export: %v", err)
	}
	if err := m.SeekTo(0); err == nil {
		t.Error("seek without a media path")
	}
}

func TestPlayerMediaContextFFmpeg(t *testing.T) {
	bin, err := clipFFmpegBinary("")
	if err != nil {
		t.Skip("ffmpeg unavailable")
	}
	if _, err := exec.LookPath("ffprobe"); err != nil {
		t.Skip("ffprobe unavailable")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	dir := t.TempDir()
	source, srt := filepath.Join(dir, "fixture.mkv"), filepath.Join(dir, "source.srt")
	if err := os.WriteFile(srt, []byte(fixtureSRT), 0600); err != nil {
		t.Fatal(err)
	}
	args := []string{"-v", "error", "-nostdin", "-f", "lavfi", "-i", "testsrc2=s=64x36:r=10:d=2",
		"-i", srt, "-map", "0:v", "-map", "1:s", "-c:v", "mpeg4", "-g", "1", "-c:s", "srt", source}
	if output, err := exec.CommandContext(ctx, bin, args...).CombinedOutput(); err != nil {
		t.Fatalf("create fixture: %v: %s", err, output)
	}
	ff := &ffmpeg.Controller{FFmpeg: bin}
	m := mediaContextWithSnapshot(func(s *player.Snapshot) {
		s.CurrentURL, s.Duration = source, 2
		s.SubTracks = []model.Track{{ID: 2, Codec: "subrip"}}
	}, ff)
	t.Run("embedded transcript", func(t *testing.T) {
		cues, err := m.LoadTranscript(ctx, "sub:2")
		if err != nil || len(cues) != 1 || cues[0].Text != "A subtitle cue." || cues[0].StartMs != 500 {
			t.Fatalf("embedded cues = %+v, %v", cues, err)
		}
	})
	t.Run("encoded frame", func(t *testing.T) {
		data, width, height, err := m.CaptureFrame(ctx, 0.75, 48)
		if err != nil {
			t.Fatal(err)
		}
		d, err := png.DecodeConfig(bytes.NewReader(data))
		if err != nil || width != 48 || height <= 0 || d.Width != width || d.Height != height {
			t.Fatalf("PNG = %+v, method = %dx%d: %v", d, width, height, err)
		}
	})
	t.Run("PQ HDR frame uses the poster tone mapper", func(t *testing.T) {
		path := filepath.Join(dir, "hdr10.mkv")
		args := []string{"-v", "error", "-nostdin", "-f", "lavfi", "-i", "testsrc2=s=64x36:r=10:d=1",
			"-vf", "format=yuv420p10le,setparams=color_primaries=bt2020:color_trc=smpte2084:colorspace=bt2020nc",
			"-c:v", "ffv1", path}
		if output, err := exec.CommandContext(ctx, bin, args...).CombinedOutput(); err != nil {
			t.Fatalf("create HDR10 fixture: %v: %s", err, output)
		}
		info, err := ff.ProbeVideoInfo(ctx, path)
		if err != nil || info.HDRFormat != "PQ" {
			t.Fatalf("HDR10 fixture probe = %+v, %v", info, err)
		}
		hdr := mediaContextWithSnapshot(func(s *player.Snapshot) { s.CurrentURL = path }, ff)
		data, width, height, err := hdr.CaptureFrame(ctx, 0, 48)
		if err != nil && strings.Contains(err.Error(), "HDR thumbnail conversion requires") {
			t.Skip("FFmpeg has no usable HDR tone mapper")
		}
		if err != nil {
			t.Fatal(err)
		}
		d, err := png.DecodeConfig(bytes.NewReader(data))
		if err != nil || d.Width != width || d.Height != height {
			t.Fatalf("HDR10 PNG = %+v, method = %dx%d: %v", d, width, height, err)
		}
	})
	t.Run("copy preserves the source codec", func(t *testing.T) {
		path := filepath.Join(dir, "copy.mkv")
		if err := m.ExportClip(ctx, 0.5, 1.5, path); err != nil {
			t.Fatal(err)
		}
		info, err := ff.ProbeVideoInfo(ctx, path)
		if err != nil || info.VideoCodec != "mpeg4" || info.Duration != time.Second {
			t.Fatalf("copied clip = %+v, %v", info, err)
		}
	})
	t.Run("transcode fallback meets container requirements", func(t *testing.T) {
		path := filepath.Join(dir, "fallback.webm")
		if err := m.ExportClip(ctx, 0.5, 1.5, path); err != nil {
			t.Fatal(err)
		}
		info, err := ff.ProbeVideoInfo(ctx, path)
		if err != nil || !info.HasVideo || info.VideoCodec == "mpeg4" || info.Duration != time.Second {
			t.Fatalf("transcoded clip = %+v, %v", info, err)
		}
	})
	t.Run("failed export preserves existing output", func(t *testing.T) {
		path := filepath.Join(dir, "exists.unsupported-extension")
		content := []byte("existing file")
		if err := os.WriteFile(path, content, 0600); err != nil {
			t.Fatal(err)
		}
		if err := m.ExportClip(ctx, 0, 1, path); err == nil {
			t.Fatal("accepted unsupported output extension")
		}
		data, err := os.ReadFile(path)
		if err != nil || !bytes.Equal(data, content) {
			t.Fatalf("existing file after failed export: %q, %v", data, err)
		}
		if err := m.ExportClip(ctx, 0, 1, source); err == nil {
			t.Fatal("accepted source as a clip destination")
		}
	})
}
