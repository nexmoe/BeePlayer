package player

import (
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/model"
)

type testPower struct {
	mu              sync.Mutex
	active, display bool
}

func (p *testPower) KeepAwake(_ string, display bool) func() {
	p.mu.Lock()
	p.active = true
	p.display = display
	p.mu.Unlock()
	return func() { p.mu.Lock(); p.active = false; p.mu.Unlock() }
}

type testNow struct {
	mu      sync.Mutex
	info    mygo.NowPlayingInfo
	show    bool
	command func(mygo.MediaCommand, time.Duration)
}

func (n *testNow) Set(i mygo.NowPlayingInfo) { n.mu.Lock(); n.info = i; n.show = true; n.mu.Unlock() }
func (n *testNow) SetPlayback(s mygo.PlaybackState, p time.Duration) {
	n.mu.Lock()
	n.info.State = s
	n.info.Position = p
	n.mu.Unlock()
}
func (n *testNow) Clear() { n.mu.Lock(); n.show = false; n.mu.Unlock() }
func (n *testNow) OnCommand(f func(mygo.MediaCommand, time.Duration)) func() {
	n.command = f
	return func() {}
}
func TestUserSeesMediaAndSleepStateFollowActivePlayer(t *testing.T) {
	// Given a manager connected to controllable system integrations.
	prefs, _ := config.OpenStore("")
	m := NewManager(ManagerDeps{Config: prefs})
	p := &testPower{}
	n := &testNow{}
	s := NewSystemSync(m, p, n)
	defer s.Close()
	c := m.NewPlayerCore()
	// When a video starts, pauses, and then becomes an audio-only track.
	c.Info.Update(func(v *Snapshot) { v.State = model.StatePlaying; v.Title = "Example"; v.Duration = 120 })
	p.mu.Lock()
	awake, display := p.active, p.display
	p.mu.Unlock()
	n.mu.Lock()
	title, show := n.info.Title, n.show
	n.mu.Unlock()
	if !awake || !display || !show || title != "Example" {
		t.Fatal("playing video not synchronized")
	}
	c.Info.SetState(model.StatePaused)
	p.mu.Lock()
	awake = p.active
	p.mu.Unlock()
	if awake {
		t.Fatal("paused player prevented sleep")
	}
	if err := prefs.Set(config.KeyAllowScreenSaverForAudio, true); err != nil {
		t.Fatal(err)
	}
	c.Info.Update(func(v *Snapshot) { v.State = model.StatePlaying; v.IsAudioOnly = model.MediaIsAudio })
	p.mu.Lock()
	awake, display = p.active, p.display
	p.mu.Unlock()
	// Then audio keeps the computer awake without holding the display awake.
	if !awake || display {
		t.Fatal("audio sleep preference ignored")
	}
	if err := prefs.Set(config.KeyUseMediaKeys, false); err != nil {
		t.Fatal(err)
	}
	n.mu.Lock()
	show = n.show
	n.mu.Unlock()
	if show {
		t.Fatal("media keys preference ignored")
	}
}
