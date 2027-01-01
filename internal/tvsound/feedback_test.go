package tvsound

import (
	"bytes"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/audio"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/gamepad"
	"github.com/nexmoe/BeePlayer/internal/platform"
)

func tvSession(t *testing.T) (*config.Store, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "preferences.json")
	cfg, err := config.OpenStore(path)
	if err != nil {
		t.Fatal(err)
	}
	platform.SetBigScreenMode(true)
	SetConfig(cfg)
	t.Cleanup(func() {
		SetConfig(nil)
		platform.SetBigScreenMode(false)
		platform.SetTVDeviceDetected(false)
	})
	return cfg, path
}

func TestNavigationSounds(t *testing.T) {
	t.Run("user can turn off TV feedback and never hears it on desktop", func(t *testing.T) {
		// Given the user has enabled big screen mode with default preferences.
		cfg, path := tvSession(t)
		ev := gamepad.Event{Action: gamepad.ActionConfirm, Pressed: true}
		now := time.Now()
		if cue(ev, now) == nil {
			t.Fatal("expected confirmation sound by default")
		}
		// When TV sounds are disabled, including on a subsequent launch.
		if err := cfg.Set(config.KeyTVNavigationSounds, false); err != nil {
			t.Fatal(err)
		}
		if cue(ev, now.Add(time.Second)) != nil {
			t.Fatal("still audible after switch was turned off")
		}
		cfg, err := config.OpenStore(path)
		if err != nil {
			t.Fatal(err)
		}
		SetConfig(cfg)
		// Then feedback stays muted until enabled and still requires an active TV session.
		if cue(ev, now.Add(2*time.Second)) != nil {
			t.Fatal("mute was lost after relaunch")
		}
		if err := cfg.Set(config.KeyTVNavigationSounds, true); err != nil {
			t.Fatal(err)
		}
		platform.SetBigScreenMode(false)
		if cue(ev, now.Add(3*time.Second)) != nil {
			t.Fatal("desktop confirmation made a sound")
		}
		platform.SetTVDeviceDetected(true)
		if cue(ev, now.Add(4*time.Second)) == nil {
			t.Fatal("detected TV did not regain feedback")
		}
		SetConfig(nil)
		if cue(ev, now.Add(5*time.Second)) != nil {
			t.Fatal("stale input sounded after leaving TV mode")
		}
	})

	t.Run("user holding a direction hears spaced ticks and immediate confirmation", func(t *testing.T) {
		// Given the user is moving through a shelf.
		tvSession(t)
		now := time.Now()
		move := gamepad.Event{Pressed: true, Action: gamepad.ActionLeft, Device: gamepad.DeviceXbox}
		if cue(move, now) == nil {
			t.Fatal("first movement was silent")
		}
		// When a held direction repeats at the controller's accelerated rate.
		move.Repeat = true
		for _, ms := range []int{60, 120} {
			if cue(move, now.Add(time.Duration(ms)*time.Millisecond)) != nil {
				t.Fatalf("too many ticks after %d ms", ms)
			}
		}
		// Then feedback resumes without suppressing confirm, back, or playing on release.
		now = now.Add(180 * time.Millisecond)
		if cue(move, now) == nil {
			t.Fatal("held navigation never ticked again")
		}
		for _, a := range []gamepad.Action{gamepad.ActionConfirm, gamepad.ActionBack} {
			ev := gamepad.Event{Action: a, Pressed: true}
			if cue(ev, now) == nil || cue(ev, now) != nil {
				t.Fatalf("expected one audible cue for %v", a)
			}
			ev.Repeat = true
			if cue(ev, now.Add(time.Second)) != nil {
				t.Fatalf("held %v sounded twice", a)
			}
			ev.Pressed = false
			ev.Repeat = false
			if cue(ev, now.Add(2*time.Second)) != nil {
				t.Fatalf("release of %v made a sound", a)
			}
		}
		if cue(gamepad.Event{Pressed: true}, now) != nil {
			t.Fatal("unknown key made a sound")
		}
	})

	t.Run("user hears a light tick, a page change, a brighter confirmation and a lower return", func(t *testing.T) {
		// Given a TV session with controller, remote and keyboard navigation.
		tvSession(t)
		now := time.Now()
		// When the user moves, changes pages, confirms and goes back.
		move := cue(gamepad.Event{Pressed: true, Device: gamepad.DeviceXbox, Action: gamepad.ActionRight}, now)
		page := cue(gamepad.Event{Pressed: true, Device: gamepad.DeviceSwitch, Action: gamepad.ActionNextTab}, now)
		ok := cue(gamepad.Event{Pressed: true, Device: gamepad.DeviceKeyboard, Action: gamepad.ActionConfirm}, now)
		back := cue(gamepad.Event{Pressed: true, Device: gamepad.DeviceRemote, Action: gamepad.ActionBack}, now)
		// Then the most frequent feedback has the lowest energy. The longer
		// confirm and back taps remain distinct even without stereo playback.
		m, p, c, b := checkSound(t, move), checkSound(t, page), checkSound(t, ok), checkSound(t, back)
		if move.Duration() > 50*time.Millisecond || move.Duration() >= page.Duration() || page.Duration() >= min(ok.Duration(), back.Duration()) ||
			m.energy >= p.energy || p.energy >= min(c.energy, b.energy) || c.brightness <= b.brightness {
			t.Fatalf("unexpected feedback mix: move %+v, page %+v, confirm %+v, back %+v", m, p, c, b)
		}
	})
	t.Run("user seeking or pausing a movie hears no navigation sound", func(t *testing.T) {
		// Given a big-screen playback session.
		tvSession(t)
		// When the remote sends playback commands.
		for _, action := range []gamepad.Action{gamepad.ActionSeekBack, gamepad.ActionSeekForward, gamepad.ActionPlayPause} {
			// Then navigation effects do not cover the movie.
			if cue(gamepad.Event{Action: action, Pressed: true}, time.Now()) != nil {
				t.Fatalf("unexpected feedback on %v", action)
			}
		}
	})
}

type mixStats struct {
	energy, brightness float64
}

// Read back the actual PCM played by the app. Normalized first-difference
// energy is a simple measure of how much high-frequency detail is audible.
func checkSound(t *testing.T, s *audio.Sound) mixStats {
	t.Helper()
	if s == nil || s.Duration() < 20*time.Millisecond || s.Duration() > 160*time.Millisecond {
		t.Fatal("expected a brief navigation cue")
	}
	var wav bytes.Buffer
	if err := s.WriteWAV(&wav); err != nil {
		t.Fatal(err)
	}
	d, _, err := audio.NewDecoder(bytes.NewReader(wav.Bytes()))
	if err != nil {
		t.Fatal(err)
	}
	frames, _, err := audio.ReadPeaks(d, 1)
	if err != nil {
		t.Fatal(err)
	}
	var m mixStats
	var peak float32
	var prev float64
	for _, f := range frames {
		peak = max(peak, f.Max, -f.Min)
		y := float64(f.Max)
		m.energy += y * y
		m.brightness += (y - prev) * (y - prev)
		prev = y
	}
	if peak < .02 || peak > .10 || frames[0].Max != 0 || frames[len(frames)-1].Max != 0 {
		t.Fatalf("expected gentle attack and release with low peak, got %v, %v, %v", frames[0], peak, frames[len(frames)-1])
	}
	m.brightness /= m.energy
	return m
}
