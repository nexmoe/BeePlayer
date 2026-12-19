//go:build darwin

package player

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/ffmpeg"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/mpv"
)

func TestUserGetsLocalSubtitlesAndTimelinePreviews(t *testing.T) {
	// Given two local episodes, an external subtitle, real FFmpeg and libmpv.
	const libpath = "/Applications/IINA.app/Contents/Frameworks/libmpv.2.dylib"
	if _, err := os.Stat(libpath); os.IsNotExist(err) {
		t.Skip("IINA libmpv unavailable")
	} else if err != nil {
		t.Fatal(err)
	}
	bin, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("ffmpeg unavailable")
	}
	if _, err = exec.LookPath("ffprobe"); err != nil {
		t.Skip("ffprobe unavailable")
	}
	lib, err := mpv.LoadLibrary(libpath)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	first := filepath.Join(dir, "Show.S01E01.mp4")
	second := filepath.Join(dir, "Show.S01E02.mp4")
	sub := filepath.Join(dir, "Show.S01E01.en.srt")
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, "-hide_banner", "-loglevel", "error", "-f", "lavfi", "-i", "testsrc2=size=64x36:rate=1", "-t", "1", "-c:v", "mpeg4", first)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("media fixture: %v %s", err, out)
	}
	video, err := os.ReadFile(first)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(second, video, 0600); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(sub, []byte("1\n00:00:00,000 --> 00:00:00,900\nHello\n"), 0600); err != nil {
		t.Fatal(err)
	}
	prefs, _ := config.OpenStore("")
	if err = prefs.Set(config.KeyScreenshotFolder, t.TempDir()); err != nil {
		t.Fatal(err)
	}
	if err = prefs.Set(config.KeyScreenshotFormat, config.ScreenshotFormatWebp); err != nil {
		t.Fatal(err)
	}
	cache, err := ffmpeg.NewThumbnailCache(filepath.Join(dir, "cache"), 10)
	if err != nil {
		t.Fatal(err)
	}
	m := NewManager(ManagerDeps{Config: prefs, FFmpeg: ffmpeg.NewController(), ThumbnailCache: cache, NewMPV: func() *mpv.Controller { return mpv.NewNativeController(lib) }})
	c := m.NewPlayerCore()
	if err = c.AttachRender(); err != nil {
		t.Fatalf("attach render: %v", err)
	}
	defer m.ShutdownAll(10 * time.Second)
	changes := make(chan struct{}, 1)
	off := c.Info.OnChange(func() {
		select {
		case changes <- struct{}{}:
		default:
		}
	})
	defer off()
	// When the user opens the first episode, background matching and preview generation run.
	if c.OpenURLs([]string{first}) != 1 {
		t.Fatal("open failed")
	}
	timer := time.NewTimer(20 * time.Second)
	defer timer.Stop()
	for {
		s := c.Info.Snapshot()
		if s.ThumbnailsProgress == 1 && len(s.Thumbnails) > 0 && len(s.Playlist) >= 2 && len(s.SubTracks) > 0 {
			break
		}
		select {
		case <-changes:
		case <-timer.C:
			t.Fatalf("background work incomplete: thumbnails=%d progress=%v playlist=%d subs=%d state=%v", len(s.Thumbnails), s.ThumbnailsProgress, len(s.Playlist), len(s.SubTracks), s.State)
		}
	}
	// Then the player exposes a preview and the matched subtitle and next episode.
	if thumb := c.Info.ThumbnailAt(0); thumb == nil || thumb.Width <= 0 {
		t.Fatal("preview unavailable")
	}
	messages := make(chan model.OSDMessage, 1)
	unsub := c.Info.OnOSD(func(msg model.OSDMessage) {
		if msg.Type == model.OSDScreenshot {
			select {
			case messages <- msg:
			default:
			}
		}
	})
	defer unsub()
	if err = c.Screenshot(true); err != nil {
		t.Fatalf("screenshot: %v", err)
	}
	select {
	case msg := <-messages:
		if msg.ScreenshotW != 64 || msg.ScreenshotH != 36 || len(msg.ScreenshotRGBA) != 64*36*4 {
			t.Fatalf("screenshot preview: %dx%d bytes=%d", msg.ScreenshotW, msg.ScreenshotH, len(msg.ScreenshotRGBA))
		}
	case <-time.After(5 * time.Second):
		t.Fatal("screenshot OSD missing")
	}
}
