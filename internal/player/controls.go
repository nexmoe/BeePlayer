package player

import (
	"errors"
	"math"
	"strconv"

	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/model"
)

func (c *Core) Play() error { return c.Resume() }
func (c *Core) Resume() error {
	if p := c.remotePlayback(); p != nil {
		return p.command("resume", 0)
	}
	if err := c.requireMPV(); err != nil {
		return err
	}
	if eof, err := c.MPV.GetFlag("eof-reached"); err == nil && eof {
		if c.shouldAutoPlayNext() {
			c.markCurrentHistoryWatched()
			c.flushCurrentPlaylistProgress(true)
			return c.MPV.PlaylistNext()
		}
		if c.Info.canSeek() {
			_ = c.MPV.SeekAbsolute(0)
		}
	}
	return c.setPaused(false, model.StatePaused, model.OSDResume)
}
func (c *Core) Pause() error {
	if p := c.remotePlayback(); p != nil {
		return p.command("pause", 0)
	}
	return c.setPaused(true, model.StatePlaying, model.OSDPause)
}

// PauseSilent immediately pauses playback and audio without emitting a Pause
// OSD badge, used during embedded exit transitions so the last video frame
// freezes cleanly while libmpv teardown waits for the collapse spring to finish.
func (c *Core) PauseSilent() {
	if c == nil {
		return
	}
	if err := c.requireMPV(); err != nil {
		return
	}
	_ = c.MPV.SetFlag("pause", true)
}

func (c *Core) setPaused(paused bool, from model.PlayerState, badge model.OSDType) error {
	if err := c.requireMPV(); err != nil {
		return err
	}
	// FileLoaded initializes State before mpv starts playback. Keep transport
	// requests during that window quiet, along with redundant pause settings.
	showOSD := c.playbackStarted.Load() && c.Info.published().State == from
	if showOSD {
		current, err := c.MPV.GetFlag("pause")
		showOSD = err == nil && current != paused
	}
	if err := c.MPV.SetFlag("pause", paused); err != nil {
		return err
	}
	c.memory.mu.Lock()
	if c.memory.tempSpeedActive {
		c.memory.tempWasPaused = false
	}
	c.memory.mu.Unlock()
	if showOSD {
		c.osd(badge, "")
	}
	return nil
}
func (c *Core) TogglePause() error {
	if p := c.remotePlayback(); p != nil {
		return p.command("toggle", 0)
	}
	if c.Info.published().State == model.StatePaused {
		return c.Play()
	}
	return c.Pause()
}
func (c *Core) Seek(sec float64, exact bool) error { return c.seek(sec, "relative", exact) }

// SeekBy jumps relative to the current position using the configured seek mode.
func (c *Core) SeekBy(seconds float64) error {
	return c.Seek(seconds, !c.deps.Config.Bool(config.KeySeekUseKeyframes))
}

func (c *Core) SeekAbsolute(sec float64, exact bool) error { return c.seek(sec, "absolute", exact) }
func (c *Core) SeekTo(sec float64) error                   { return c.SeekAbsolute(sec, true) }

// SeekFromSlider implements the shared timeline scrub preference.
func (c *Core) SeekFromSlider(sec float64) error {
	return c.SeekAbsolute(sec, sliderUsesExactSeek(c.deps.Config))
}

var ErrNotSeekable = errors.New("stream has no seekable timeline")

// SeekToPlayback seeks only while the supplied playback snapshot still identifies the loaded item.
func (c *Core) SeekToPlayback(sec float64, snapshot Snapshot) error {
	target := segmentPlayback{generation: snapshot.PlaybackGeneration, url: snapshot.CurrentURL}
	return c.seekPlayback(sec, "absolute", true, &target)
}

func (c *Core) seek(sec float64, mode string, exact bool) error {
	return c.seekPlayback(sec, mode, exact, nil)
}

func (c *Core) seekPlayback(sec float64, mode string, exact bool, target *segmentPlayback) error {
	if target != nil && !target.matches(c.Info.published()) {
		return ErrNotSeekable
	}
	if p := c.remotePlayback(); p != nil {
		if target != nil && p.media != *target || !c.PlaybackView().CanSeek() || math.IsNaN(sec) || math.IsInf(sec, 0) {
			return ErrNotSeekable
		}
		action := "seek"
		if mode == "relative" {
			action = "seek-relative"
		}
		return p.command(action, sec)
	}
	if err := c.requireMPV(); err != nil {
		return err
	}
	if !c.Info.canSeek() {
		return ErrNotSeekable
	}
	if exact {
		mode += "+exact"
	} else {
		mode += "+keyframes"
	}
	if err := c.enqueueSeek(seekRequest{seconds: sec, mode: mode, playback: target}); err != nil {
		return err
	}
	c.osd(model.OSDSeek, model.FormatVideoTime(sec, false))
	return nil
}
func (c *Core) FrameStep() error {
	if err := c.requireMPV(); err != nil {
		return err
	}
	return c.MPV.FrameStep()
}
func (c *Core) FrameBackStep() error {
	if err := c.requireMPV(); err != nil {
		return err
	}
	return c.MPV.FrameBackStep()
}
func (c *Core) JumpToBeginning() error { return c.SeekAbsolute(0, true) }
func (c *Core) SetSpeed(v float64) error {
	if err := c.requireMPV(); err != nil {
		return err
	}
	v = math.Max(.01, math.Min(100, v))
	if err := c.changePlaybackProperty("speed", func() error {
		c.memory.tempSpeedActive = false
		c.memory.tempWasPaused = false
		return c.MPV.SetDouble("speed", v)
	}); err != nil {
		return err
	}
	c.osd(model.OSDSpeed, number(v))
	return nil
}

// IsTemporarySpeedActive reports whether a transient hold-speed override is currently active.
func (c *Core) IsTemporarySpeedActive() bool {
	c.memory.mu.Lock()
	defer c.memory.mu.Unlock()
	return c.memory.tempSpeedActive
}

// BeginTemporarySpeed applies a transient playback speed (such as while holding
// Left/Right arrow keys) without overwriting remembered speed preferences.
// If playback is currently paused on loaded media, it temporarily resumes until
// EndTemporarySpeed restores the original speed and pause state.
func (c *Core) BeginTemporarySpeed(v float64) error {
	if err := c.requireMPV(); err != nil {
		return err
	}
	v = math.Max(.01, math.Min(100, v))
	m := &c.memory
	m.mu.Lock()
	justActivated := !m.tempSpeedActive
	if justActivated {
		snap := c.Info.published()
		saved := snap.Speed
		if current, err := c.MPV.GetDouble("speed"); err == nil && current > 0 && !math.IsNaN(current) && !math.IsInf(current, 0) {
			saved = current
		}
		if saved <= 0 || math.IsNaN(saved) || math.IsInf(saved, 0) {
			saved = 1
		}
		paused := snap.State == model.StatePaused
		if livePaused, err := c.MPV.GetFlag("pause"); err == nil {
			paused = livePaused
		}
		m.tempSavedSpeed = saved
		m.tempWasPaused = paused && snap.State == model.StatePaused
		m.tempSpeedActive = true
	}
	needResume := justActivated && m.tempWasPaused
	if err := c.MPV.SetDouble("speed", v); err != nil {
		if justActivated {
			m.tempSpeedActive = false
			m.tempWasPaused = false
		}
		m.mu.Unlock()
		return err
	}
	if needResume {
		_ = c.MPV.SetFlag("pause", false)
	}
	m.mu.Unlock()

	c.Info.updateScalars(true, func(s *Snapshot) {
		s.Speed = v
	})
	c.Info.EmitOSD(model.OSDMessage{
		Type:     model.OSDSpeed,
		Text:     number(v),
		Duration: model.OSDDurationPersistent,
	})
	return nil
}

// EndTemporarySpeed restores the playback speed (and pause state, if playback
// was temporarily resumed) captured by BeginTemporarySpeed.
func (c *Core) EndTemporarySpeed() error {
	m := &c.memory
	m.mu.Lock()
	if !m.tempSpeedActive {
		m.mu.Unlock()
		return nil
	}
	saved := m.tempSavedSpeed
	wasPaused := m.tempWasPaused
	m.tempSpeedActive = false
	m.tempWasPaused = false
	if c.MPV == nil {
		m.mu.Unlock()
		return nil
	}
	err := c.MPV.SetDouble("speed", saved)
	if wasPaused {
		_ = c.MPV.SetFlag("pause", true)
	}
	m.mu.Unlock()
	if err != nil {
		return err
	}
	c.Info.updateScalars(true, func(s *Snapshot) {
		s.Speed = saved
	})
	c.osd(model.OSDSpeed, number(saved))
	return nil
}
func (c *Core) SpeedUp(slightly bool) error   { return c.adjustSpeed(1, slightly) }
func (c *Core) SpeedDown(slightly bool) error { return c.adjustSpeed(-1, slightly) }

func (c *Core) adjustSpeed(direction float64, slightly bool) error {
	step := config.SpeedStep(c.deps.Config)
	if slightly {
		step /= 10
	}
	speed := c.Info.published().Speed
	if c.MPV != nil {
		if current, err := c.MPV.GetDouble("speed"); err == nil && current > 0 {
			speed = current
		}
	}
	return c.SetSpeed(math.Round((speed+direction*step)*10000) / 10000)
}

func (c *Core) MultiplySpeed(factor float64) error {
	return c.SetSpeed(c.Info.published().Speed * factor)
}
func (c *Core) ResetSpeed() error  { return c.SetSpeed(1) }
func (c *Core) MaxVolume() float64 { return maxPlaybackVolume(c.deps.Config) }
func (c *Core) SetVolume(v float64) error {
	if err := c.requireMPV(); err != nil {
		return err
	}
	max := c.MaxVolume()
	v = math.Max(0, math.Min(max, v))
	if err := c.changePlaybackProperty("volume", func() error { return c.MPV.SetDouble("volume", v) }); err != nil {
		return err
	}
	c.osd(model.OSDVolume, number(v))
	return nil
}
func (c *Core) ChangeVolume(v float64) error { return c.AdjustVolume(v) }
func (c *Core) AdjustVolume(v float64) error { return c.SetVolume(c.Info.published().Volume + v) }
func (c *Core) ToggleMute() error {
	if err := c.requireMPV(); err != nil {
		return err
	}
	muted, err := c.MPV.GetFlag("mute")
	if err != nil {
		return err
	}
	return c.SetMuted(!muted)
}
func (c *Core) SetMuted(v bool) error {
	if err := c.requireMPV(); err != nil {
		return err
	}
	if err := c.changePlaybackProperty("mute", func() error { return c.MPV.SetFlag("mute", v) }); err != nil {
		return err
	}
	t := model.OSDMute
	if !v {
		t = model.OSDUnmute
	}
	c.osd(t, "")
	return nil
}
func (c *Core) SetABLoopA(sec float64) error { return c.setLoopPoint("ab-loop-a", sec) }
func (c *Core) SetABLoopB(sec float64) error { return c.setLoopPoint("ab-loop-b", sec) }

func (c *Core) SetABLoop(start, end float64) error {
	previous := c.Info.published()
	if err := c.SetABLoopA(start); err != nil {
		return err
	}
	if err := c.SetABLoopB(end); err != nil {
		if previous.LoopStatus == model.LoopCleared {
			return errors.Join(err, c.ClearABLoop())
		}
		return errors.Join(err, c.SetABLoopA(previous.ABLoopA))
	}
	return nil
}

func (c *Core) ClearABLoop() error {
	if err := c.requireMPV(); err != nil {
		return err
	}
	if err := c.MPV.SetString("ab-loop-b", "no"); err != nil {
		return err
	}
	c.Info.updateScalars(true, func(s *Snapshot) {
		s.ABLoopB = 0
		if s.LoopStatus != model.LoopCleared {
			s.LoopStatus = model.LoopASet
		}
	})
	if err := c.MPV.SetString("ab-loop-a", "no"); err != nil {
		return err
	}
	c.Info.updateScalars(true, func(s *Snapshot) {
		s.ABLoopA = 0
		s.LoopStatus = model.LoopCleared
	})
	c.osd(model.OSDABLoop, "")
	return nil
}

func (c *Core) setLoopPoint(name string, sec float64) error {
	if err := c.requireMPV(); err != nil {
		return err
	}
	point := math.Max(.000001, sec)
	if err := c.MPV.SetDouble(name, point); err != nil {
		return err
	}
	c.Info.updateScalars(true, func(s *Snapshot) {
		if name == "ab-loop-a" {
			s.ABLoopA = point
		} else {
			s.ABLoopB = point
		}
		if s.ABLoopA != 0 && s.ABLoopB != 0 {
			s.LoopStatus = model.LoopBSet
		} else {
			s.LoopStatus = model.LoopASet
		}
	})
	return nil
}
func (c *Core) ABLoop() error {
	if err := c.requireMPV(); err != nil {
		return err
	}
	s := c.Info.published()
	var err error
	switch s.LoopStatus {
	case model.LoopCleared:
		err = c.SetABLoopA(s.Position)
	case model.LoopASet:
		err = c.SetABLoopB(s.Position)
	default:
		return c.ClearABLoop()
	}
	if err != nil {
		return err
	}
	c.Info.updateScalars(true, func(v *Snapshot) {
		switch s.LoopStatus {
		case model.LoopCleared:
			v.LoopStatus = model.LoopASet
			v.ABLoopA = math.Max(.000001, s.Position)
		case model.LoopASet:
			v.LoopStatus = model.LoopBSet
			v.ABLoopB = math.Max(.000001, s.Position)
		}
	})
	c.osd(model.OSDABLoop, "")
	return nil
}
func (c *Core) ToggleFileLoop() error {
	return c.toggleLoop("loop-file", !c.Info.published().FileLoop, model.OSDFileLoop)
}
func (c *Core) TogglePlaylistLoop() error {
	return c.toggleLoop("loop-playlist", !c.Info.published().PlaylistLoop, model.OSDPlaylistLoop)
}
func (c *Core) toggleLoop(name string, on bool, t model.OSDType) error {
	if err := c.requireMPV(); err != nil {
		return err
	}
	v := "no"
	if on {
		v = "inf"
	}
	if err := c.MPV.SetString(name, v); err != nil {
		return err
	}
	c.Info.updateScalars(true, func(s *Snapshot) {
		if name == "loop-file" {
			s.FileLoop = on
		} else {
			s.PlaylistLoop = on
		}
	})
	c.osd(t, strconv.FormatBool(on))
	return nil
}
