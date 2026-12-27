package player

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/logger"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/mpv"
)

// Surface: native playback and preferences.json, with null audio and video outputs.
func TestPlaybackMemoryOffscreen(t *testing.T) {
	lib, err := mpv.LoadLibrary()
	if err != nil {
		t.Skipf("libmpv unavailable: %v", err)
	}
	level, enabled := logger.Default().Level(), logger.Default().Enabled()
	t.Cleanup(func() { logger.Default().SetLevel(level); logger.Default().SetEnabled(enabled) })

	t.Run("user gets the same playback controls after restarting", func(t *testing.T) {
		// Given a fresh preferences file and a real player.
		path := filepath.Join(t.TempDir(), "preferences.json")
		first := startMemoryTestCore(t, lib, openMemoryTestStore(t, path))

		// When the user changes the controls and immediately closes the player.
		for _, err := range []error{first.SetVolume(42), first.ToggleMute(), first.SetSpeed(1.75)} {
			if err != nil {
				t.Fatal(err)
			}
		}
		first.Shutdown()

		// Then a new store and a new core see all three saved values at startup.
		saved := openMemoryTestStore(t, path)
		expectSavedPlayback(t, saved, 42, true, 1.75)
		second := startMemoryTestCore(t, lib, saved)
		expectPlaybackControls(t, second, 42, true, 1.75)
	})

	t.Run("user keeps playback controls across files and windows", func(t *testing.T) {
		// Given a player with a file loaded and a second preferences consumer.
		path := filepath.Join(t.TempDir(), "preferences.json")
		cfg := openMemoryTestStore(t, path)
		first := startMemoryTestCore(t, lib, cfg)
		expectNextOpenPause(t, first, "av://lavfi:sine=frequency=440", true)

		// When the user changes the controls and opens another window during the debounce.
		for _, err := range []error{first.SetVolume(48), first.ToggleMute(), first.SetSpeed(1.5)} {
			if err != nil {
				t.Fatal(err)
			}
		}
		second := startMemoryTestCore(t, lib, cfg)

		// Then both the new window and the next file retain the selected values.
		expectPlaybackControls(t, second, 48, true, 1.5)
		expectNextOpenPause(t, first, "av://lavfi:sine=frequency=660", true)
		expectPlaybackControls(t, first, 48, true, 1.5)

		// Changes in the newer window survive closing the older one first.
		for _, err := range []error{second.AdjustVolume(-5), second.SetMuted(false), second.MultiplySpeed(2)} {
			if err != nil {
				t.Fatal(err)
			}
		}
		first.Shutdown()
		expectSavedPlayback(t, openMemoryTestStore(t, path), 43, false, 3)
	})

	t.Run("user resumes an old file with their current playback controls", func(t *testing.T) {
		// Given a local file with a resume record from an older player version.
		dir := t.TempDir()
		path := behaviorTestClip(t, filepath.Join(dir, "audio.wav"), "-f", "lavfi", "-i", "sine=duration=8")
		watchLater := filepath.Join(dir, "watch_later")
		if err := os.Mkdir(watchLater, 0700); err != nil {
			t.Fatal(err)
		}
		resumePath := filepath.Join(watchLater, InspectorWatchLaterHash(path, false))
		if err := os.WriteFile(resumePath, []byte("start=3\nvolume=12\nmute=no\nspeed=2\n"), 0600); err != nil {
			t.Fatal(err)
		}
		cfg := openMemoryTestStore(t, filepath.Join(dir, "preferences.json"))
		setTestPreference(t, cfg, config.KeyResumeAudioPosition, true)
		setTestPreference(t, cfg, config.KeyRememberedVolume, 48)
		setTestPreference(t, cfg, config.KeyRememberedMuted, true)
		setTestPreference(t, cfg, config.KeyRememberedSpeed, 1.5)
		core := startMemoryTestCore(t, lib, cfg, watchLater)

		// When the user opens that file again.
		expectNextOpenPause(t, core, path, true)
		waitBehavior(t, core, func(s Snapshot) bool { return s.Position >= 2.9 && s.Position <= 3.1 })

		// Then the saved position is restored alongside the current controls.
		expectPlaybackControls(t, core, 48, true, 1.5)
		for _, err := range []error{core.SetVolume(46), core.SetMuted(false), core.SetSpeed(1.25)} {
			if err != nil {
				t.Fatal(err)
			}
		}
		if err := core.MPV.WriteWatchLaterConfig(); err != nil {
			t.Fatal(err)
		}
		resume, err := os.ReadFile(resumePath)
		if err != nil {
			t.Fatal(err)
		}
		for _, entry := range strings.Split(string(resume), "\n") {
			name, _, _ := strings.Cut(entry, "=")
			switch name {
			case "volume", "mute", "speed":
				t.Errorf("resume file still includes %s", name)
			}
		}
		expectNextOpenPause(t, core, "av://lavfi:sine=frequency=880", true)
		expectPlaybackControls(t, core, 46, false, 1.25)
	})

	t.Run("user can change controls through mpv and keep the changes", func(t *testing.T) {
		// Given an idle player with a real preferences file location.
		path := filepath.Join(t.TempDir(), "preferences.json")
		cfg := openMemoryTestStore(t, path)
		core := startMemoryTestCore(t, lib, cfg)
		saved := make(chan struct{}, 3)
		for _, key := range []config.Key{config.KeyRememberedVolume, config.KeyRememberedMuted, config.KeyRememberedSpeed} {
			defer cfg.Subscribe(key, func(config.Key, any) { saved <- struct{}{} })()
		}

		// When the user adjusts volume, mute and speed using mpv commands.
		for _, command := range [][]string{
			{"set", "volume", "53"}, {"set", "mute", "yes"}, {"set", "speed", "2"},
		} {
			if err := core.MPV.Command(command...); err != nil {
				t.Fatal(err)
			}
		}

		// Then the debounced write reaches disk while the player is still open.
		timeout := time.NewTimer(5 * time.Second)
		defer timeout.Stop()
		for range 3 {
			select {
			case <-saved:
			case <-timeout.C:
				t.Fatal("mpv changes were not saved")
			}
		}
		expectSavedPlayback(t, openMemoryTestStore(t, path), 53, true, 2)
		if err := core.MPV.Command("set", "speed", "1.25"); err != nil {
			t.Fatal(err)
		}
		core.Shutdown()
		expectSavedPlayback(t, openMemoryTestStore(t, path), 53, true, 1.25)
	})

	t.Run("user can override startup volume without losing playback memory", func(t *testing.T) {
		// Given saved playback controls and a separately configured startup volume.
		path := filepath.Join(t.TempDir(), "preferences.json")
		cfg := openMemoryTestStore(t, path)
		for key, value := range map[config.Key]any{
			config.KeyRememberedVolume: 42, config.KeyRememberedMuted: true, config.KeyRememberedSpeed: 1.75,
			config.KeyInitialVolume: 30, config.KeyEnableInitialVolume: true,
		} {
			setTestPreference(t, cfg, key, value)
		}

		// When the user starts and closes the player without changing the controls.
		core := startMemoryTestCore(t, lib, cfg)
		expectPlaybackControls(t, core, 30, true, 1.75)
		core.Shutdown()

		// Then the original remembered controls remain available for future use.
		expectSavedPlayback(t, openMemoryTestStore(t, path), 42, true, 1.75)
		unopened := NewCore(2, CoreDeps{Config: cfg, MPV: mpv.NewNativeController(lib)})
		unopened.Shutdown()
		expectSavedPlayback(t, openMemoryTestStore(t, path), 42, true, 1.75)
	})

	for _, tc := range []struct {
		name       string
		volume     float64
		speed      any
		wantVolume float64
		wantSpeed  float64
	}{
		{"user gets safe control values for negative volume and zero speed", -10, 0, 0, 1},
		{"user gets safe control values for excessive volume and speed", 9999, 32, 120, 16},
		{"user gets a safe minimum for small positive speed", 42, 0.01, 42, 0.25},
		{"user gets normal speed for malformed speed", 42, "invalid", 42, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Given saved controls outside the supported range or of the wrong type.
			cfg := openMemoryTestStore(t, filepath.Join(t.TempDir(), "preferences.json"))
			setTestPreference(t, cfg, config.KeyMaxVolume, 120)
			setTestPreference(t, cfg, config.KeyRememberedVolume, tc.volume)
			setTestPreference(t, cfg, config.KeyRememberedSpeed, tc.speed)

			// When the user starts a new player.
			core := startMemoryTestCore(t, lib, cfg)

			// Then both mpv and the controls expose safe values.
			expectPlaybackControls(t, core, tc.wantVolume, false, tc.wantSpeed)
		})
	}
	t.Run("temporary hold speed restores original speed and never pollutes remembered speed", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "preferences.json")
		cfg := openMemoryTestStore(t, path)
		core := startMemoryTestCore(t, lib, cfg)
		if err := core.SetSpeed(1.25); err != nil {
			t.Fatal(err)
		}
		core.Info.SetState(model.StatePaused)

		var osdEvents []model.OSDMessage
		unsub := core.Info.OnOSD(func(msg model.OSDMessage) {
			osdEvents = append(osdEvents, msg)
		})
		defer unsub()

		if err := core.BeginTemporarySpeed(2.0); err != nil {
			t.Fatal(err)
		}
		if !core.IsTemporarySpeedActive() {
			t.Fatal("expected temporary speed to be active")
		}
		if got, err := core.MPV.GetDouble("speed"); err != nil || got != 2.0 {
			t.Fatalf("mpv speed during hold = %v (%v), want 2.0", got, err)
		}
		if paused, err := core.MPV.GetFlag("pause"); err != nil || paused {
			t.Fatalf("mpv pause during hold = %v (%v), want false", paused, err)
		}
		if got := core.Info.Snapshot().Speed; got != 2.0 {
			t.Fatalf("snapshot speed during hold = %v, want 2.0", got)
		}

		// Switch directly from fast hold to slow hold while preserving 1.25 original speed.
		if err := core.BeginTemporarySpeed(0.5); err != nil {
			t.Fatal(err)
		}
		if got, err := core.MPV.GetDouble("speed"); err != nil || got != 0.5 {
			t.Fatalf("mpv speed during slow hold = %v (%v), want 0.5", got, err)
		}

		// Wait past playbackSaveDelay to confirm temporary speed is not saved to preferences.json.
		time.Sleep(playbackSaveDelay + 80*time.Millisecond)
		expectSavedPlayback(t, openMemoryTestStore(t, path), 100, false, 1.25)

		if err := core.EndTemporarySpeed(); err != nil {
			t.Fatal(err)
		}
		if core.IsTemporarySpeedActive() {
			t.Fatal("expected temporary speed to be inactive after release")
		}
		if got, err := core.MPV.GetDouble("speed"); err != nil || got != 1.25 {
			t.Fatalf("mpv speed after release = %v (%v), want 1.25", got, err)
		}
		if paused, err := core.MPV.GetFlag("pause"); err != nil || !paused {
			t.Fatalf("mpv pause after release = %v (%v), want true", paused, err)
		}
		if len(osdEvents) < 3 || osdEvents[0].Duration != model.OSDDurationPersistent || osdEvents[0].Text != "2" ||
			osdEvents[1].Duration != model.OSDDurationPersistent || osdEvents[1].Text != "0.5" ||
			osdEvents[len(osdEvents)-1].Duration != 0 || osdEvents[len(osdEvents)-1].Text != "1.25" {
			t.Fatalf("unexpected OSD sequence: %+v", osdEvents)
		}

		// Shutdown while temporary speed is active also keeps 1.25 in preferences.json.
		if err := core.BeginTemporarySpeed(3.0); err != nil {
			t.Fatal(err)
		}
		core.Shutdown()
		expectSavedPlayback(t, openMemoryTestStore(t, path), 100, false, 1.25)
	})
}

func TestPlaybackMemoryDebounce(t *testing.T) {
	t.Run("user sees only the final slider value saved after dragging", func(t *testing.T) {
		// Given a real preferences file and a controlled debounce clock.
		path := filepath.Join(t.TempDir(), "preferences.json")
		cfg := openMemoryTestStore(t, path)
		setTestPreference(t, cfg, config.KeyRememberedVolume, 50)
		synctest.Test(t, func(t *testing.T) {
			// When the user makes several updates with less than 200 ms between them.
			for _, volume := range []float64{55, 65, 72} {
				queuePlaybackWrite(cfg, config.KeyRememberedVolume, volume)
				<-time.After(100 * time.Millisecond)
				synctest.Wait()
				expectSavedPlayback(t, openMemoryTestStore(t, path), 50, false, 1)
			}

			// Then the final level reaches disk after the slider has been idle for 200 ms.
			<-time.After(100 * time.Millisecond)
			synctest.Wait()
			expectSavedPlayback(t, openMemoryTestStore(t, path), 72, false, 1)
		})
	})
}

func openMemoryTestStore(t *testing.T, path string) *config.Store {
	t.Helper()
	cfg, err := config.OpenStore(path)
	if err != nil {
		t.Fatal(err)
	}
	return cfg
}

func startMemoryTestCore(t *testing.T, lib *mpv.Library, cfg *config.Store, watchLater ...string) *Core {
	t.Helper()
	options := map[string]string{"vo": "null", "ao": "null", "force-window": "no", "config": "no", "pause": "yes"}
	if len(watchLater) != 0 {
		options["watch-later-dir"] = watchLater[0]
	}
	core := NewCore(1, CoreDeps{Config: cfg, MPV: mpv.NewNativeController(lib), PreInitOptions: options})
	t.Cleanup(core.Shutdown)
	if err := core.Start(); err != nil {
		t.Fatal(err)
	}
	return core
}

func expectSavedPlayback(t *testing.T, cfg *config.Store, volume float64, muted bool, speed float64) {
	t.Helper()
	if v, m, s := cfg.Float(config.KeyRememberedVolume), cfg.Bool(config.KeyRememberedMuted), cfg.Float(config.KeyRememberedSpeed); v != volume || m != muted || s != speed {
		t.Fatalf("preferences.json volume=%v mute=%v speed=%v, want %v %v %v", v, m, s, volume, muted, speed)
	}
}

func expectPlaybackControls(t *testing.T, core *Core, volume float64, muted bool, speed float64) {
	t.Helper()
	if info := core.Info.Snapshot(); info.Volume != volume || info.Muted != muted || info.Speed != speed {
		t.Errorf("controls volume=%v mute=%v speed=%v, want %v %v %v", info.Volume, info.Muted, info.Speed, volume, muted, speed)
	}
	if got, err := core.MPV.GetDouble("volume"); err != nil || got != volume {
		t.Errorf("mpv volume=%v, want %v (%v)", got, volume, err)
	}
	if got, err := core.MPV.GetFlag("mute"); err != nil || got != muted {
		t.Errorf("mpv mute=%v, want %v (%v)", got, muted, err)
	}
	if got, err := core.MPV.GetDouble("speed"); err != nil || got != speed {
		t.Errorf("mpv speed=%v, want %v (%v)", got, speed, err)
	}
}
