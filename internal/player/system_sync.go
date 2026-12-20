package player

import (
	"sync"
	"time"

	"github.com/egoist/mygo"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/model"
)

// PowerController and NowPlayingController are the operating-system boundary.
type PowerController interface{ KeepAwake(string, bool) func() }
type NowPlayingController interface {
	Set(mygo.NowPlayingInfo)
	SetPlayback(mygo.PlaybackState, time.Duration)
	Clear()
	OnCommand(func(mygo.MediaCommand, time.Duration)) func()
}
type SystemSync struct {
	mu       sync.Mutex
	manager  *Manager
	power    PowerController
	now      NowPlayingController
	release  func()
	display  bool
	offs     []func()
	coreOffs map[*Core]func()
	closed   bool
}

func NewSystemSync(m *Manager, p PowerController, n NowPlayingController) *SystemSync {
	if p == nil {
		p = mygo.Power
	}
	if n == nil {
		n = mygo.NowPlaying
	}
	s := &SystemSync{manager: m, power: p, now: n, coreOffs: map[*Core]func(){}}
	s.offs = append(s.offs, m.OnCoreCreated(s.watch), m.OnActiveChanged(func(*Core) { s.Sync() }), n.OnCommand(s.command))
	if events, ok := p.(interface {
		OnSuspend(func()) func()
		OnResume(func()) func()
	}); ok {
		s.offs = append(s.offs, events.OnSuspend(s.suspend), events.OnResume(func() { go s.Sync() }))
	}
	for _, c := range m.All() {
		s.watch(c)
	}
	for _, k := range []config.Key{config.KeyPreventScreenSaver, config.KeyAllowScreenSaverForAudio, config.KeyUseMediaKeys} {
		s.offs = append(s.offs, m.Deps.Config.Subscribe(k, func(config.Key, any) { s.Sync() }))
	}
	s.Sync()
	return s
}

// The wake event only refreshes system state. Playback stays paused until
// the user resumes it.
func (s *SystemSync) suspend() {
	if !s.manager.Deps.Config.Bool(config.KeyPauseWhenGoesToSleep) {
		return
	}
	for _, c := range s.manager.NonIdle() {
		if c.MPV != nil && c.Info.Snapshot().State == model.StatePlaying {
			_ = c.MPV.SetFlag("pause", true)
		}
	}
}

func (s *SystemSync) watch(c *Core) {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	s.coreOffs[c] = c.Info.OnChange(s.Sync)
	s.mu.Unlock()
	s.Sync()
}
func (s *SystemSync) Sync() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return
	}
	prevent := s.manager.Deps.Config.Bool(config.KeyPreventScreenSaver)
	awake, display := false, false
	if prevent {
		for _, c := range s.manager.NonIdle() {
			v := c.Info.Snapshot()
			if v.State == model.StatePlaying {
				awake = true
				if v.IsAudioOnly != model.MediaIsAudio || !s.manager.Deps.Config.Bool(config.KeyAllowScreenSaverForAudio) {
					display = true
				}
			}
		}
	}
	if s.release != nil && (!awake || display != s.display) {
		s.release()
		s.release = nil
	}
	if awake && s.release == nil {
		s.release = s.power.KeepAwake("BeePlayer playback", display)
		s.display = display
	}
	c := s.manager.LastActive()
	if !s.manager.Deps.Config.Bool(config.KeyUseMediaKeys) || c == nil {
		s.now.Clear()
		return
	}
	v := c.Info.Snapshot()
	if v.State != model.StatePlaying && v.State != model.StatePaused {
		s.now.Clear()
		return
	}
	state := mygo.PlaybackPaused
	if v.State == model.StatePlaying {
		state = mygo.PlaybackPlaying
	}
	title := v.MediaTitle
	if title == "" {
		title = v.Title
	}
	s.now.Set(mygo.NowPlayingInfo{Title: title, Artist: v.Artist, Album: v.Album, Artwork: v.Artwork, Duration: time.Duration(v.Duration * float64(time.Second)), Position: time.Duration(v.Position * float64(time.Second)), Rate: v.Speed, State: state, Commands: mygo.MediaPlay | mygo.MediaPause | mygo.MediaNext | mygo.MediaPrevious | mygo.MediaSeek})
}
func (s *SystemSync) command(cmd mygo.MediaCommand, pos time.Duration) {
	c := s.manager.LastActive()
	if c == nil || !s.manager.Deps.Config.Bool(config.KeyUseMediaKeys) {
		return
	}
	switch cmd {
	case mygo.MediaPlay:
		_ = c.Play()
	case mygo.MediaPause:
		_ = c.Pause()
	case mygo.MediaNext:
		_ = c.PlaylistNext()
	case mygo.MediaPrevious:
		_ = c.PlaylistPrev()
	case mygo.MediaSeek:
		_ = c.SeekAbsolute(pos.Seconds(), true)
	}
}
func (s *SystemSync) Close() {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	s.closed = true
	offs := append([]func(){}, s.offs...)
	for _, off := range s.coreOffs {
		offs = append(offs, off)
	}
	release := s.release
	s.release = nil
	s.mu.Unlock()
	for _, off := range offs {
		off()
	}
	if release != nil {
		release()
	}
	s.now.Clear()
}
