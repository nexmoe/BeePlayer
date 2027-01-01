package player

import (
	"bytes"
	"sync"
	"time"
	"unsafe"

	"github.com/egoist/mygo"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/i18n"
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
	mu          sync.Mutex
	manager     *Manager
	power       PowerController
	now         NowPlayingController
	release     func()
	display     bool
	hasNow      bool
	nowShowing  bool
	nowSnapshot mygo.NowPlayingInfo
	nowAt       time.Time
	titleMu     sync.Mutex
	titleCache  displayTitleCache
	offs        []func()
	coreOffs    map[*Core]func()
	syncing     bool
	dirty       bool
	scheduled   bool
	closed      bool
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
		if c.MPV != nil && c.Info.published().State == model.StatePlaying {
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
	if _, exists := s.coreOffs[c]; exists {
		s.mu.Unlock()
		return
	}
	s.coreOffs[c] = c.Info.OnChange(s.Sync)
	s.mu.Unlock()
	s.Sync()
}

func (s *SystemSync) Sync() {
	if mygo.App.IsReady() {
		awake, display := s.desiredPower()
		info, show := s.desiredNowPlaying()
		now := time.Now()
		s.mu.Lock()
		if s.closed {
			s.mu.Unlock()
			return
		}
		powerChanged := (s.release != nil) != awake || (awake && s.display != display)
		nowChanged := nowPlayingNeedsUpdate(s.nowSnapshot, s.nowAt, s.nowShowing, s.hasNow, info, show, now)
		if !powerChanged && !nowChanged && !s.syncing && !s.scheduled {
			s.mu.Unlock()
			return
		}
		if s.scheduled {
			s.dirty = true
			s.mu.Unlock()
			return
		}
		s.scheduled = true
		s.mu.Unlock()
		mygo.App.WhenReady(func() {
			s.mu.Lock()
			s.scheduled = false
			s.mu.Unlock()
			s.syncNow()
		})
		return
	}
	s.syncNow()
}

// syncNow serializes OS power/NowPlaying updates without holding s.mu across
// external calls. mygo.Power.KeepAwake and its release callback synchronously
// dispatch onto the main thread (mygo.onMain), so holding s.mu across them
// deadlocks whenever the main thread concurrently invokes Sync.
func (s *SystemSync) syncNow() {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	if s.syncing {
		s.dirty = true
		s.mu.Unlock()
		return
	}
	s.syncing = true
	s.dirty = false
	s.mu.Unlock()

	for {
		s.syncOnce()

		s.mu.Lock()
		if s.closed {
			release := s.release
			s.release = nil
			s.display = false
			s.syncing = false
			s.dirty = false
			s.mu.Unlock()
			if release != nil {
				release()
			}
			s.now.Clear()
			return
		}
		if !s.dirty {
			s.syncing = false
			s.mu.Unlock()
			return
		}
		s.dirty = false
		s.mu.Unlock()
	}
}

func (s *SystemSync) desiredPower() (awake, display bool) {
	if !s.manager.Deps.Config.Bool(config.KeyPreventScreenSaver) {
		return false, false
	}
	allowAudioSaver := s.manager.Deps.Config.Bool(config.KeyAllowScreenSaverForAudio)
	s.manager.forEachCore(func(c *Core) {
		v := c.Info.published()
		if v.State == model.StatePlaying {
			awake = true
			if v.IsAudioOnly != model.MediaIsAudio || !allowAudioSaver {
				display = true
			}
		}
	})
	return awake, display
}

type displayTitleCache struct {
	gen          uint64
	url          string
	title        string
	mediaTitle   string
	catalogTitle string
	catalogShow  string
	locale       string
	result       string
	valid        bool
}

func (s *SystemSync) cachedDisplayTitle(v *Snapshot) string {
	loc := i18n.Locale()
	s.titleMu.Lock()
	c := &s.titleCache
	if c.valid &&
		c.gen == v.PlaybackGeneration &&
		c.url == v.CurrentURL &&
		c.title == v.Title &&
		c.mediaTitle == v.MediaTitle &&
		c.catalogTitle == v.catalogTitle &&
		c.catalogShow == v.catalogShow &&
		c.locale == loc {
		res := c.result
		s.titleMu.Unlock()
		return res
	}
	s.titleMu.Unlock()
	res := v.DisplayTitle(true)
	s.titleMu.Lock()
	s.titleCache = displayTitleCache{
		gen:          v.PlaybackGeneration,
		url:          v.CurrentURL,
		title:        v.Title,
		mediaTitle:   v.MediaTitle,
		catalogTitle: v.catalogTitle,
		catalogShow:  v.catalogShow,
		locale:       loc,
		result:       res,
		valid:        true,
	}
	s.titleMu.Unlock()
	return res
}

func (s *SystemSync) desiredNowPlaying() (mygo.NowPlayingInfo, bool) {
	c := s.manager.LastActive()
	if !s.manager.Deps.Config.Bool(config.KeyUseMediaKeys) || c == nil {
		return mygo.NowPlayingInfo{}, false
	}
	v := c.Info.published()
	if v.State != model.StatePlaying && v.State != model.StatePaused {
		return mygo.NowPlayingInfo{}, false
	}
	state := mygo.PlaybackPaused
	if v.State == model.StatePlaying {
		state = mygo.PlaybackPlaying
	}
	info := mygo.NowPlayingInfo{
		Title:    s.cachedDisplayTitle(v),
		Artist:   v.Artist,
		Album:    v.Album,
		Artwork:  v.Artwork,
		Rate:     v.Speed,
		State:    state,
		Commands: mygo.MediaPlay | mygo.MediaPause | mygo.MediaNext | mygo.MediaPrevious,
	}
	if v.CanSeek() {
		info.Commands |= mygo.MediaSeek
		info.Duration = time.Duration(v.Duration * float64(time.Second))
		info.Position = time.Duration(v.Position * float64(time.Second))
	}
	return info, true
}

func absDuration(d time.Duration) time.Duration {
	if d < 0 {
		return -d
	}
	return d
}

// nowPlayingNeedsUpdate avoids pushing redundant MPNowPlayingInfoCenter updates
// (which re-decode Artwork into NSImage on the main thread on macOS) during
// steady playback when the OS already advances elapsed time at Rate.
func nowPlayingNeedsUpdate(prev mygo.NowPlayingInfo, prevAt time.Time, prevShowing, hasPrev bool, next mygo.NowPlayingInfo, nextShow bool, now time.Time) bool {
	if !nextShow {
		return !hasPrev || prevShowing
	}
	if !hasPrev || !prevShowing {
		return true
	}
	if prev.Title != next.Title ||
		prev.Artist != next.Artist ||
		prev.Album != next.Album ||
		prev.Duration != next.Duration ||
		prev.Rate != next.Rate ||
		prev.State != next.State ||
		prev.Commands != next.Commands {
		return true
	}
	if len(prev.Artwork) != len(next.Artwork) {
		return true
	}
	if len(prev.Artwork) > 0 &&
		unsafe.SliceData(prev.Artwork) != unsafe.SliceData(next.Artwork) &&
		!bytes.Equal(prev.Artwork, next.Artwork) {
		return true
	}
	if next.State == mygo.PlaybackPaused {
		return absDuration(next.Position-prev.Position) >= 250*time.Millisecond
	}
	if next.State == mygo.PlaybackPlaying {
		rate := prev.Rate
		if rate <= 0 {
			rate = 1
		}
		expected := prev.Position + time.Duration(float64(now.Sub(prevAt))*rate)
		if prev.Duration > 0 && expected > prev.Duration {
			expected = prev.Duration
		}
		return absDuration(next.Position-expected) >= 1500*time.Millisecond
	}
	return next.Position != prev.Position
}

func (s *SystemSync) syncOnce() {
	awake, display := s.desiredPower()

	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	var releaseOld func()
	if s.release != nil && (!awake || display != s.display) {
		releaseOld = s.release
		s.release = nil
		s.display = false
	}
	needAcquire := awake && s.release == nil
	s.mu.Unlock()

	if releaseOld != nil {
		releaseOld()
	}

	if needAcquire {
		s.mu.Lock()
		closed := s.closed
		s.mu.Unlock()
		if closed {
			return
		}
		rel := s.power.KeepAwake("BeePlayer playback", display)
		if rel != nil {
			s.mu.Lock()
			if s.closed {
				s.mu.Unlock()
				rel()
				return
			}
			prev := s.release
			s.release = rel
			s.display = display
			s.mu.Unlock()
			if prev != nil {
				prev()
			}
		}
	}

	info, show := s.desiredNowPlaying()
	now := time.Now()
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	if !nowPlayingNeedsUpdate(s.nowSnapshot, s.nowAt, s.nowShowing, s.hasNow, info, show, now) {
		s.mu.Unlock()
		return
	}
	s.hasNow = true
	s.nowShowing = show
	if show {
		s.nowSnapshot = info
		s.nowAt = now
	} else {
		s.nowSnapshot = mygo.NowPlayingInfo{}
		s.nowAt = time.Time{}
	}
	s.mu.Unlock()

	if !show {
		s.now.Clear()
		return
	}
	s.now.Set(info)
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
	s.dirty = false
	offs := append([]func(){}, s.offs...)
	for _, off := range s.coreOffs {
		offs = append(offs, off)
	}
	release := s.release
	s.release = nil
	s.display = false
	s.hasNow = false
	s.nowShowing = false
	s.nowSnapshot = mygo.NowPlayingInfo{}
	s.nowAt = time.Time{}
	s.mu.Unlock()
	for _, off := range offs {
		off()
	}
	if release != nil {
		release()
	}
	s.now.Clear()
}
