package player

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/platform"
)

func TestMPVPreferencesPlaybackProfiles(t *testing.T) {
	m := behaviorTestManager(t)
	cfg := m.Deps.Config
	for key, value := range map[config.Key]any{
		config.KeySpeedAudioPitchCorrection: false,
		config.KeyAudioAutoLoadExternal:     true,
		config.KeySeekUseKeyframes:          false,
		config.KeyAutoRotateVideo:           false,
		config.KeyVideoRepeatMode:           config.RepeatPlaylist,
		config.KeyAudioRepeatMode:           config.RepeatFile,
		config.KeyAudioShuffle:              true,
		config.KeyPauseWhenOpen:             true,
		config.KeySpeedStep:                 .25,
	} {
		setTestPreference(t, cfg, key, value)
	}
	dir := t.TempDir()
	video := behaviorTestClip(t, filepath.Join(dir, "video.mp4"), "-f", "lavfi", "-i", "testsrc2=s=64x36:r=10:d=5", "-c:v", "mpeg4")
	audio := behaviorTestClip(t, filepath.Join(dir, "audio.wav"), "-f", "lavfi", "-i", "sine=d=5")
	c := m.NewPlayerCoreWithOptions(map[string]string{"vo": "null", "ao": "null", "force-window": "no"})
	if err := c.Start(); err != nil {
		t.Fatal(err)
	}
	expectMPVPreferences(t, c, map[string]string{
		"audio-pitch-correction": "no", "audio-file-auto": "fuzzy", "hr-seek": "yes", "video-rotate": "no",
	})
	if c.OpenURLs([]string{video, audio, video}) != 3 {
		t.Fatal("could not open mixed playlist")
	}
	waitBehavior(t, c, func(s Snapshot) bool { return s.State == model.StatePaused && s.CurrentURL == video })
	expectMPVPreferences(t, c, map[string]string{"loop-file": "no", "loop-playlist": "inf"})
	if c.Info.Snapshot().Shuffle {
		t.Fatal("video profile enabled shuffle")
	}
	if err := c.PlayPlaylistIndex(1); err != nil {
		t.Fatal(err)
	}
	waitBehavior(t, c, func(s Snapshot) bool { return s.State == model.StatePaused && s.CurrentURL == audio && s.Shuffle })
	expectMPVPreferences(t, c, map[string]string{"loop-file": "inf", "loop-playlist": "no"})

	setTestPreference(t, cfg, config.KeySpeedAudioPitchCorrection, true)
	setTestPreference(t, cfg, config.KeyAudioAutoLoadExternal, false)
	setTestPreference(t, cfg, config.KeySeekUseKeyframes, true)
	setTestPreference(t, cfg, config.KeyAutoRotateVideo, true)
	expectMPVPreferences(t, c, map[string]string{
		"audio-pitch-correction": "yes", "audio-file-auto": "no", "hr-seek": "no", "video-rotate": "0",
	})
	if err := c.SetRotation(90); err != nil {
		t.Fatal(err)
	}
	setTestPreference(t, cfg, config.KeyAutoRotateVideo, false)
	expectMPVPreferences(t, c, map[string]string{"video-rotate": "90"})
	setTestPreference(t, cfg, config.KeyAudioShuffle, false)
	if c.Info.Snapshot().Shuffle {
		t.Fatal("turning audio shuffle off did not unshuffle the playlist")
	}
	if got, err := c.MPV.GetString("playlist/1/filename"); err != nil || got != audio {
		t.Fatalf("unshuffle did not restore playlist order: %q, %v", got, err)
	}
	setTestPreference(t, cfg, config.KeyAudioRepeatMode, config.RepeatNone)
	expectMPVPreferences(t, c, map[string]string{"loop-file": "no", "loop-playlist": "no"})
	if err := c.SpeedUp(false); err != nil {
		t.Fatal(err)
	}
	if got, err := c.MPV.GetDouble("speed"); err != nil || got != 1.25 {
		t.Fatalf("speed = %v, %v", got, err)
	}
}

func TestPlaybackResumeDependsOnMediaType(t *testing.T) {
	m := behaviorTestManager(t)
	dir := t.TempDir()
	m.Deps.WatchLaterDir = dir
	audio := behaviorTestClip(t, filepath.Join(dir, "audio.wav"), "-f", "lavfi", "-i", "sine=d=8")
	video := behaviorTestClip(t, filepath.Join(dir, "video.mp4"), "-f", "lavfi", "-i", "testsrc2=s=64x36:r=10:d=8", "-c:v", "mpeg4")
	seedWatchLater := func() {
		for _, path := range []string{audio, video} {
			if err := os.WriteFile(filepath.Join(dir, InspectorWatchLaterHash(path, false)), []byte("start=3\n"), 0600); err != nil {
				t.Fatal(err)
			}
		}
	}
	seedWatchLater()
	setBehaviorPref(t, m, config.KeyPauseWhenOpen, true)
	setBehaviorPref(t, m, config.KeySeekUseKeyframes, false)
	c := m.NewPlayerCoreWithOptions(map[string]string{"vo": "null", "ao": "null", "force-window": "no"})
	if err := c.Start(); err != nil {
		t.Fatal(err)
	}
	expectNextOpenPause(t, c, audio, true)
	waitBehavior(t, c, func(s Snapshot) bool { return s.Duration > 7 })
	if s := c.Info.Snapshot(); s.Position > .2 {
		t.Fatalf("audio unexpectedly resumed at %.3fs", s.Position)
	}
	expectNextOpenPause(t, c, video, true)
	waitBehavior(t, c, func(s Snapshot) bool { return s.Position >= 2.9 && s.Position < 3.2 })
	// mpv consumes watch-later files when loading; re-seed before testing the flipped media-type rules.
	seedWatchLater()
	setBehaviorPref(t, m, config.KeyResumeAudioPosition, true)
	setBehaviorPref(t, m, config.KeyResumeLastPosition, false)
	expectNextOpenPause(t, c, audio, true)
	waitBehavior(t, c, func(s Snapshot) bool { return s.Position >= 2.9 && s.Position < 3.2 })
	expectNextOpenPause(t, c, video, true)
	waitBehavior(t, c, func(s Snapshot) bool { return s.CurrentURL == video && s.Duration > 7 })
	if s := c.Info.Snapshot(); s.Position > .2 {
		t.Fatalf("video unexpectedly resumed at %.3fs", s.Position)
	}
}

type testTrashExtras struct {
	platform.PlatformExtras
	requests chan string
}

func (e testTrashExtras) MoveToTrash(path string) error {
	e.requests <- path
	return nil
}

func TestPlaybackNaturalEOFCanTrashAndClose(t *testing.T) {
	m := behaviorTestManager(t)
	dir := t.TempDir()
	disposable := behaviorTestClip(t, filepath.Join(dir, "finished.wav"), "-f", "lavfi", "-i", "sine=d=0.5")
	early := behaviorTestClip(t, filepath.Join(dir, "stopped.wav"), "-f", "lavfi", "-i", "sine=d=8")
	trash := make(chan string, 2)
	closed := make(chan *Core, 2)
	m.Deps.Extras = testTrashExtras{requests: trash}
	m.Deps.OnPlaybackClose = func(c *Core) { closed <- c }
	setBehaviorPref(t, m, config.KeyTrashFileOnFinish, true)
	setBehaviorPref(t, m, config.KeyKeepOpenOnFileEnd, false)
	setBehaviorPref(t, m, config.KeyPlaylistAutoAdd, false)
	c := m.NewPlayerCoreWithOptions(map[string]string{"vo": "null", "ao": "null", "force-window": "no"})
	if c.OpenURLs([]string{early, disposable}) != 2 {
		t.Fatal("could not open playlist")
	}
	waitBehavior(t, c, func(s Snapshot) bool { return s.State == model.StatePlaying && s.CurrentURL == early })
	if err := c.Stop(); err != nil {
		t.Fatal(err)
	}
	waitBehavior(t, c, func(s Snapshot) bool { return s.State == model.StateIdle })
	if len(trash) != 0 || len(closed) != 0 {
		t.Fatal("user stop triggered Trash or window close")
	}
	if c.OpenURLs([]string{disposable, early}) != 2 {
		t.Fatal("could not reopen playlist")
	}
	waitBehavior(t, c, func(s Snapshot) bool { return s.State == model.StatePlaying && s.CurrentURL == early })
	select {
	case path := <-trash:
		if path != disposable {
			t.Fatalf("sent %q to Trash, want %q", path, disposable)
		}
	default:
		t.Fatal("natural EOF did not send the finished item to Trash")
	}
	if len(closed) != 0 {
		t.Fatal("window closed before the playlist finished")
	}
	if c.OpenURLs([]string{disposable}) != 1 {
		t.Fatal("could not reopen last item")
	}
	select {
	case got := <-closed:
		if got != c {
			t.Fatalf("close requested for %v, want %v", got, c)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("final EOF did not request a window close")
	}
}

func TestPlaybackFailurePolicy(t *testing.T) {
	dir := t.TempDir()
	valid := behaviorTestClip(t, filepath.Join(dir, "valid.wav"), "-f", "lavfi", "-i", "sine=d=5")
	missing := filepath.Join(dir, "missing.wav")
	for _, policy := range []string{config.PlaybackErrorShow, config.PlaybackErrorSkip, config.PlaybackErrorClose, config.PlaybackErrorIgnore} {
		t.Run(policy, func(t *testing.T) {
			m := behaviorTestManager(t)
			setBehaviorPref(t, m, config.KeyOnPlaybackError, policy)
			setBehaviorPref(t, m, config.KeyPauseWhenOpen, true)
			setBehaviorPref(t, m, config.KeyTrashFileOnFinish, true)
			closed := make(chan *Core, 1)
			trash := make(chan string, 1)
			m.Deps.OnPlaybackClose = func(c *Core) { closed <- c }
			m.Deps.Extras = testTrashExtras{requests: trash}
			c := m.NewPlayerCoreWithOptions(map[string]string{"vo": "null", "ao": "null", "force-window": "no"})
			if c.OpenURLs([]string{missing, valid}) != 2 {
				t.Fatal("could not submit playlist")
			}
			switch policy {
			case config.PlaybackErrorSkip:
				waitBehavior(t, c, func(s Snapshot) bool { return s.State == model.StatePaused && s.CurrentURL == valid })
			case config.PlaybackErrorClose:
				select {
				case <-closed:
				case <-time.After(5 * time.Second):
					t.Fatal("failed playback did not request window close")
				}
			case config.PlaybackErrorShow:
				waitBehavior(t, c, func(s Snapshot) bool {
					return s.LastOSD.Type == model.OSDCustom && s.LastOSD.Text == "Playback failed — missing.wav"
				})
			case config.PlaybackErrorIgnore:
				waitBehavior(t, c, func(s Snapshot) bool { return s.State == model.StateIdle })
				if msg := c.Info.Snapshot().LastOSD; msg.Text != "" {
					t.Fatalf("ignored error displayed %q", msg.Text)
				}
			}
			if len(trash) != 0 {
				t.Fatal("failed playback requested Trash")
			}
		})
	}
}

func TestPlaybackRecyclePreservesFileIfShellDeletesIt(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "finished.wav")
	if err := os.WriteFile(path, []byte("original"), 0600); err != nil {
		t.Fatal(err)
	}
	media := captureLoadedMedia(path)
	recycleErr := errors.New("shell deleted the file without recycling it")
	err := recycleWithRecovery(media, func(path string) error {
		if err := os.Remove(path); err != nil {
			return err
		}
		return recycleErr
	})
	if !errors.Is(err, recycleErr) {
		t.Fatalf("recycle error = %v", err)
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != "original" {
		t.Fatalf("recovered file = %q, %v", data, err)
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 1 {
		t.Fatalf("temporary protection link remained after recovery: %v, %v", entries, err)
	}
}
