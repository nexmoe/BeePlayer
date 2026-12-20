//go:build darwin

package player

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"testing"
	"time"

	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/ffmpeg"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/mpv"
)

func TestThumbnailRetinaTimelineIgnoresSavedWidth(t *testing.T) {
	for _, saved := range []int{120, 240, 360, 480} {
		t.Run("user opens HD video with a saved width of "+strconv.Itoa(saved), func(t *testing.T) {
			// Given a saved preview width and a real 1080p clip with null video and audio outputs.
			dir := t.TempDir()
			m := behaviorTestManager(t)
			prefs, err := config.OpenStore(filepath.Join(dir, "preferences.json"))
			if err != nil {
				t.Fatal(err)
			}
			if err := prefs.Set(config.KeyThumbnailWidth, saved); err != nil {
				t.Fatal(err)
			}
			if err := prefs.Set(config.KeyEnableThumbnailPreview, false); err != nil {
				t.Fatal(err)
			}
			m.Deps.Config, err = config.OpenStore(filepath.Join(dir, "preferences.json"))
			if err != nil {
				t.Fatal(err)
			}
			m.Deps.FFmpeg = ffmpeg.NewController()
			m.Deps.ThumbnailCache, err = ffmpeg.NewThumbnailCache(filepath.Join(dir, "cache"), 32)
			if err != nil {
				t.Fatal(err)
			}
			clip := behaviorTestClip(t, filepath.Join(dir, "HD.mp4"), "-f", "lavfi", "-i",
				"testsrc2=s=1920x1080:r=2:d=1", "-c:v", "mpeg4", "-g", "1")
			c := m.NewPlayerCoreWithOptions(map[string]string{"config": "no", "ao": "null", "vo": "null", "force-window": "no"})
			// When the user opens the video.
			if c.OpenURLs([]string{clip}) != 1 {
				t.Fatal("open clip")
			}
			waitBehavior(t, c, func(s Snapshot) bool { return s.ThumbnailsProgress == 1 })
			// Then scrubbing returns a Retina bitmap even with an old saved width.
			const wantWidth, wantHeight = 640, 360
			got := c.Info.ThumbnailAt(0)
			if got == nil || got.Width != wantWidth || got.Height != wantHeight || len(got.RGBA) != wantWidth*wantHeight*4 {
				if got == nil {
					t.Fatal("missing timeline preview")
				}
				t.Fatalf("preview=%dx%d (%d bytes), want %dx%d", got.Width, got.Height, len(got.RGBA), wantWidth, wantHeight)
			}
		})
	}
}

func TestUserGetsLocalSubtitlesAndTimelinePreviews(t *testing.T) {
	// Given two local episodes, an external subtitle, real FFmpeg and libmpv.
	const libpath = "../../deps/darwin-" + runtime.GOARCH + "/libmpv.2.dylib"
	if _, err := os.Stat(libpath); os.IsNotExist(err) {
		t.Skip("BeePlayer libmpv unavailable")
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
		if s.ThumbnailsProgress == 1 && s.ThumbnailCount > 0 && len(s.Playlist) >= 2 && len(s.SubTracks) > 0 {
			break
		}
		select {
		case <-changes:
		case <-timer.C:
			t.Fatalf("background work incomplete: thumbnails=%d progress=%v playlist=%d subs=%d state=%v", s.ThumbnailCount, s.ThumbnailsProgress, len(s.Playlist), len(s.SubTracks), s.State)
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

func TestUserDoesNotSeeOldPreviewsAfterSwitchingFiles(t *testing.T) {
	t.Run("user switches videos while previews are being generated", func(t *testing.T) {
		// Given two differently colored videos and the real mpv and FFmpeg.
		lib, err := mpv.LoadLibrary("../../deps/darwin-" + runtime.GOARCH + "/libmpv.2.dylib")
		if err != nil {
			t.Skipf("libmpv unavailable: %v", err)
		}
		bin, err := exec.LookPath("ffmpeg")
		if err != nil {
			t.Skip("ffmpeg unavailable")
		}
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		makeClip := func(color string) string {
			path := filepath.Join(t.TempDir(), color+".mp4")
			cmd := exec.CommandContext(ctx, bin, "-hide_banner", "-loglevel", "error", "-f", "lavfi", "-i", "color="+color+":size=64x36:rate=30", "-t", "5", "-c:v", "mpeg4", "-g", "1", path)
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("create video: %v %s", err, out)
			}
			return path
		}
		red, blue := makeClip("red"), makeClip("blue")
		prefs, err := config.OpenStore("")
		if err != nil {
			t.Fatal(err)
		}
		manager := NewManager(ManagerDeps{Config: prefs, FFmpeg: ffmpeg.NewController(), NewMPV: func() *mpv.Controller { return mpv.NewNativeController(lib) }})
		core := manager.NewPlayerCore()
		defer manager.ShutdownAll(10 * time.Second)
		changes := make(chan struct{}, 1)
		off := core.Info.OnChange(func() {
			select {
			case changes <- struct{}{}:
			default:
			}
		})
		defer off()
		waitFor := func(predicate func(Snapshot) bool) {
			t.Helper()
			for !predicate(core.Info.Snapshot()) {
				select {
				case <-changes:
				case <-ctx.Done():
					t.Fatal("timed out waiting for previews")
				}
			}
		}
		if core.OpenURLs([]string{red}) != 1 {
			t.Fatal("open red video")
		}
		waitFor(func(s Snapshot) bool { return s.ThumbnailCount > 0 })
		// When the user switches before the first video's work is relevant.
		if core.OpenURLs([]string{blue}) != 1 {
			t.Fatal("open blue video")
		}
		waitFor(func(s Snapshot) bool {
			return s.CurrentURL == blue && s.ThumbnailCount > 0 && s.ThumbnailsProgress == 1
		})
		// Then the visible preview belongs to the new video, not the cancelled job.
		thumb := core.Info.ThumbnailAt(0)
		if thumb == nil || len(thumb.RGBA) < 4 || thumb.RGBA[2] < 180 || thumb.RGBA[0] > 50 {
			t.Fatal("the timeline did not show the blue video's preview")
		}
	})
}
