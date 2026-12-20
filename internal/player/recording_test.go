package player

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"testing"
	"time"

	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/mpv"
)

type captureTestBackend struct {
	mpv.Backend
	recording, screenshot string
	setErr                error
}

func (*captureTestBackend) Start() error { return nil }
func (*captureTestBackend) Close()       {}
func (*captureTestBackend) Wake()        {}
func (*captureTestBackend) Unobserve(uint64) error {
	return nil
}
func (*captureTestBackend) Get(name string, _ mpv.Format) (any, error) {
	return nil, fmt.Errorf("unexpected get %q", name)
}
func (*captureTestBackend) Poll(time.Duration) (mpv.Event, error) {
	return mpv.Event{}, errors.New("no events")
}
func (b *captureTestBackend) Set(name string, format mpv.Format, value any) error {
	if name != "stream-record" || format != mpv.FormatString {
		return fmt.Errorf("unexpected property set: %s", name)
	}
	if b.setErr != nil {
		return b.setErr
	}
	b.recording = value.(string)
	return nil
}
func (b *captureTestBackend) Command(args []string, _ uint64, _ bool) error {
	if len(args) != 3 || args[0] != "screenshot-to-file" || args[2] != "video" {
		return fmt.Errorf("unexpected command: %q", args)
	}
	b.screenshot = args[1]
	return os.WriteFile(b.screenshot, []byte("captured frame"), 0600)
}

func newCaptureTestCore(t *testing.T, location string) (*Core, *captureTestBackend) {
	t.Helper()
	b := &captureTestBackend{}
	controller := mpv.NewController(b)
	if err := controller.Start(); err != nil {
		t.Fatal(err)
	}
	c := NewCore(1, CoreDeps{MPV: controller, Config: preferenceTestStore(t)})
	c.Info.Update(func(s *Snapshot) { s.CurrentURL, s.State = location, model.StatePlaying })
	t.Cleanup(c.Shutdown)
	return c, b
}

func TestRecordingControls(t *testing.T) {
	for _, tc := range []struct {
		kind RecordKind
		key  config.Key
		ext  string
	}{
		{RecordVideo, config.KeyRecordVideoFolder, ".mkv"},
		{RecordAudio, config.KeyRecordAudioFolder, ".mka"},
		{RecordStream, config.KeyRecordStreamFolder, ".ts"},
		{RecordLive, config.KeyRecordLiveFolder, ".ts"},
	} {
		t.Run(string(tc.kind), func(t *testing.T) {
			c, b := newCaptureTestCore(t, "https://example.org/Capture.mp4?token=ignored")
			dir := filepath.Join(t.TempDir(), "new", "recordings")
			setTestPreference(t, c.deps.Config, tc.key, dir)
			path, err := c.StartRecording(tc.kind)
			if err != nil {
				t.Fatal(err)
			}
			name := regexp.MustCompile(`^Capture-\d{8}-\d{6}` + regexp.QuoteMeta(tc.ext) + `$`)
			if filepath.Dir(path) != dir || !name.MatchString(filepath.Base(path)) {
				t.Fatalf("recording path = %q, want a timestamped %s in %s", path, tc.ext, dir)
			}
			if b.recording != path || c.RecordingPath() != path || c.Info.Snapshot().LastOSD.Type != model.OSDRecordingStarted {
				t.Fatal("start did not publish the recording path and OSD")
			}
			if _, err := c.StartRecording(tc.kind); err == nil || b.recording != path {
				t.Fatal("duplicate start replaced the active recording")
			}
			if stopped, err := c.StopRecording(); err != nil || stopped != path {
				t.Fatalf("stop returned %q, %v, want %q", stopped, err, path)
			}
			if b.recording != "" || c.RecordingPath() != "" || c.Info.Snapshot().LastOSD.Type != model.OSDRecordingStopped {
				t.Fatal("stop did not clear the recording path and publish the OSD")
			}
			active, next, err := c.ToggleRecording(tc.kind)
			if err != nil || !active || next == path || next != b.recording || next != c.RecordingPath() {
				t.Fatalf("toggle start = %v, %q, %v, property = %q", active, next, err, b.recording)
			}
			active, stopped, err := c.ToggleRecording(tc.kind)
			if err != nil || active || stopped != next || b.recording != "" || c.RecordingPath() != "" {
				t.Fatalf("toggle stop = %v, %q, %v, property = %q", active, stopped, err, b.recording)
			}
		})
	}
}

func TestRecordingRecoversFromPropertyErrors(t *testing.T) {
	c, b := newCaptureTestCore(t, "clip.mp4")
	dir := t.TempDir()
	setTestPreference(t, c.deps.Config, config.KeyRecordVideoFolder, dir)
	failure := errors.New("mpv rejected recording property")
	b.setErr = failure
	if _, err := c.StartRecording(RecordVideo); !errors.Is(err, failure) || c.RecordingPath() != "" {
		t.Fatalf("failed start left an active recording: %q, %v", c.RecordingPath(), err)
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 0 {
		t.Fatalf("failed start left files: %v, %v", entries, err)
	}
	b.setErr = nil
	path, err := c.StartRecording(RecordVideo)
	if err != nil {
		t.Fatal(err)
	}
	b.setErr = failure
	active, stopped, err := c.ToggleRecording(RecordVideo)
	if !active || stopped != path || !errors.Is(err, failure) || c.RecordingPath() != path {
		t.Fatalf("failed stop lost active recording: %v, %q, %v", active, stopped, err)
	}
	b.setErr = nil
	c.handleEvent(mpv.Event{Type: mpv.EventEndFile})
	if b.recording != "" || c.RecordingPath() != "" {
		t.Fatal("end of file left recording enabled")
	}
	if _, err := c.StartRecording(RecordVideo); err == nil {
		t.Fatal("an idle player started recording")
	}
}

func TestCapturePathsFollowMediaDirectoryPreference(t *testing.T) {
	mediaDir, captureDir := t.TempDir(), t.TempDir()
	media := filepath.Join(mediaDir, "Clip.mp4")
	if err := os.WriteFile(media, nil, 0600); err != nil {
		t.Fatal(err)
	}
	c, b := newCaptureTestCore(t, media)
	for _, key := range []config.Key{config.KeyScreenshotFolder, config.KeyRecordVideoFolder, config.KeyRecordAudioFolder} {
		setTestPreference(t, c.deps.Config, key, captureDir)
	}
	setTestPreference(t, c.deps.Config, config.KeyScreenshotSaveToFile, true)
	setTestPreference(t, c.deps.Config, config.KeyScreenshotShowPreview, false)
	for _, tc := range []struct {
		saveNear bool
		want     string
	}{{false, captureDir}, {true, mediaDir}} {
		for _, key := range []config.Key{config.KeyScreenshotSaveToMediaDir, config.KeyRecordVideoSaveToMediaDir, config.KeyRecordAudioSaveToMediaDir} {
			setTestPreference(t, c.deps.Config, key, tc.saveNear)
		}
		if err := c.Screenshot(false); err != nil {
			t.Fatal(err)
		}
		data, err := os.ReadFile(b.screenshot)
		if filepath.Dir(b.screenshot) != tc.want || err != nil || string(data) != "captured frame" {
			t.Fatalf("save alongside %v produced screenshot at %q, want directory %q (read: %v)", tc.saveNear, b.screenshot, tc.want, err)
		}
		if wantName := regexp.MustCompile(`^beeplayer\.org-Clip-\d{4}\.png$`); !wantName.MatchString(filepath.Base(b.screenshot)) {
			t.Fatalf("default screenshot filename = %q, want beeplayer.org-Clip-NNNN.png", filepath.Base(b.screenshot))
		}
		for _, kind := range []RecordKind{RecordVideo, RecordAudio} {
			path, err := c.StartRecording(kind)
			if err != nil || filepath.Dir(path) != tc.want {
				t.Fatalf("save alongside %v produced %s recording at %q, want directory %q (start: %v)", tc.saveNear, kind, path, tc.want, err)
			}
			if _, err := c.StopRecording(); err != nil {
				t.Fatal(err)
			}
		}
	}
}

func TestScreenshotUsesConfiguredTemporaryFolder(t *testing.T) {
	c, b := newCaptureTestCore(t, "clip.mp4")
	dir := filepath.Join(t.TempDir(), "temp-capture")
	setTestPreference(t, c.deps.Config, config.KeyTempStorageFolder, dir)
	setTestPreference(t, c.deps.Config, config.KeyScreenshotSaveToFile, false)
	setTestPreference(t, c.deps.Config, config.KeyScreenshotShowPreview, true)
	if err := c.Screenshot(false); err != nil {
		t.Fatal(err)
	}
	if filepath.Dir(filepath.Dir(b.screenshot)) != dir {
		t.Fatalf("temporary screenshot = %q, want it under %q", b.screenshot, dir)
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 0 {
		t.Fatalf("temporary screenshot was not removed: %v, %v", entries, err)
	}
}

func TestNativeStreamRecordingOffscreen(t *testing.T) {
	m := behaviorTestManager(t)
	dir := t.TempDir()
	media := behaviorTestClip(t, filepath.Join(dir, "color.mkv"), "-f", "lavfi", "-i", "testsrc2=s=64x36:r=12:d=12", "-c:v", "mpeg4", "-g", "6")
	logPath := filepath.Join(dir, "mpv.log")
	setTestPreference(t, m.Deps.Config, config.KeyRecordVideoFolder, filepath.Join(dir, "recorded"))
	c := m.NewPlayerCoreWithOptions(map[string]string{
		"config": "no", "vo": "null", "ao": "null", "cache": "no",
		"demuxer-readahead-secs": "0.1", "log-file": logPath,
	})
	if err := c.Start(); err != nil {
		t.Fatal(err)
	}
	if got := c.OpenURLs([]string{media}); got != 1 {
		t.Fatalf("opened %d sources, want 1", got)
	}
	waitBehavior(t, c, func(s Snapshot) bool { return s.State == model.StatePlaying })
	path, err := c.StartRecording(RecordVideo)
	if err != nil {
		t.Fatal(err)
	}
	waitBehavior(t, c, func(s Snapshot) bool { return s.Position >= 2 })
	if stopped, err := c.StopRecording(); err != nil || stopped != path {
		t.Fatalf("native stop returned %q, %v", stopped, err)
	}
	// The demuxer closes the output asynchronously after the property clears.
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if data, err := os.ReadFile(path); err == nil && len(data) > 1024 && string(data[:4]) == "\x1a\x45\xdf\xa3" {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	data, _ := os.ReadFile(path)
	log, _ := os.ReadFile(logPath)
	t.Fatalf("mpv recording at %s has %d bytes; mpv log:\n%s", path, len(data), log)
}
