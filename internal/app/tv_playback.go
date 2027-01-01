package app

import (
	"context"
	"math"
	"sync"
	"time"

	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/mobilebridge"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/platform"
	"github.com/nexmoe/BeePlayer/internal/player"
)

type displayMode struct {
	fps    float64
	hdr    bool
	format string
}

// A single pause can be held by both audio focus and an HDMI switch. Only
// resume the same file and only after both holds have been released.
type tvPlayback struct {
	mu                                     sync.Mutex
	offActive, offInfo                     func()
	core                                   *player.Core
	generation                             uint64
	mode                                   displayMode
	focused                                bool
	autoPaused, interrupted, observedPause bool
	cancelDelay                            func()
	delayID                                uint64
	after                                  func(time.Duration, func()) func()
	lastCall                               chan struct{}
}

// Native calls must not block the UI or overtake an earlier mode change.
func (p *tvPlayback) enqueue(call func(context.Context) error) {
	prev, done := p.lastCall, make(chan struct{})
	p.lastCall = done
	go func() {
		defer close(done)
		if prev != nil {
			<-prev
		}
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = call(ctx)
	}()
}

func (p *tvPlayback) setFocus(on bool) {
	if !platform.IsMobile() || p.focused == on {
		return
	}
	p.focused = on
	if on {
		p.enqueue(mobilebridge.RequestAudioFocus)
	} else {
		p.enqueue(mobilebridge.AbandonAudioFocus)
	}
}

func (p *tvPlayback) setMode(mode displayMode) bool {
	if p.mode == mode {
		return false
	}
	rateChanged := p.mode.fps != mode.fps
	p.mode = mode
	if rateChanged {
		p.enqueue(func(ctx context.Context) error { return mobilebridge.SetFrameRate(ctx, mode.fps) })
	}
	return true
}

func (a *Application) watchTVPlayback() {
	if a.Players == nil {
		return
	}
	p := &a.bigScreen.playback
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.offActive == nil {
		p.offActive = a.Players.OnActiveChanged(func(*player.Core) { a.updateTVPlayback() })
	}
	a.syncTVPlayback(p)
}

func (a *Application) updateTVPlayback() {
	p := &a.bigScreen.playback
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.offActive != nil && !a.closing.Load() {
		a.syncTVPlayback(p)
	}
}

func (a *Application) syncTVPlayback(p *tvPlayback) {
	core := a.Players.Active()
	if p.core != core {
		if p.offInfo != nil {
			p.offInfo()
			p.offInfo = nil
		}
		p.resetPause()
		p.core = core
		if core != nil {
			p.offInfo = core.Info.OnChange(a.updateTVPlayback)
		}
	}
	if core == nil {
		p.setFocus(false)
		p.setMode(displayMode{})
		return
	}
	snap := core.Info.OutputState()
	if snap.PlaybackGeneration != p.generation || snap.State != model.StatePlaying && snap.State != model.StatePaused {
		p.resetPause()
		p.generation = snap.PlaybackGeneration
	}
	switch snap.State {
	case model.StatePlaying:
		if p.observedPause {
			// A user resume supersedes a pending automatic resume.
			p.resetPause()
		}
		p.setFocus(true)
	case model.StatePaused:
		p.observedPause = p.autoPaused
	default:
		if snap.State != model.StateLoading {
			p.setFocus(false)
			p.setMode(displayMode{})
		}
		return
	}
	if !platform.IsTVOrBigScreen() || snap.IsAudioOnly == model.MediaIsAudio {
		p.setMode(displayMode{})
		return
	}
	if snap.FPS <= 0 || math.IsNaN(snap.FPS) || math.IsInf(snap.FPS, 0) {
		return
	}
	if !p.setMode(displayMode{snap.FPS, snap.VideoHDR, snap.HDRFormat}) || a.Config == nil {
		return
	}
	delay := min(5000, max(0, a.Config.Int(config.KeyHDMIHandshakeDelayMS)))
	if delay == 0 || !p.pause() {
		return
	}
	p.stopDelay()
	id := p.delayID
	after := p.after
	if after == nil {
		after = func(d time.Duration, f func()) func() {
			timer := time.AfterFunc(d, f)
			return func() { timer.Stop() }
		}
	}
	p.cancelDelay = after(time.Duration(delay)*time.Millisecond, func() {
		p.mu.Lock()
		defer p.mu.Unlock()
		if id != p.delayID || a.closing.Load() {
			return
		}
		p.cancelDelay = nil
		p.resume(a.Players.Active())
	})
}

func (p *tvPlayback) stopDelay() {
	p.delayID++
	if p.cancelDelay != nil {
		p.cancelDelay()
		p.cancelDelay = nil
	}
}

func (p *tvPlayback) resetPause() {
	p.stopDelay()
	p.autoPaused, p.interrupted, p.observedPause = false, false, false
}

func (p *tvPlayback) pause() bool {
	if p.autoPaused {
		return true
	}
	if p.core == nil || p.core.Info.State() != model.StatePlaying || p.core.MPV == nil {
		return false
	}
	if paused, err := p.core.MPV.GetFlag("pause"); err == nil && paused {
		return false
	}
	// Like SystemSync, set the transport flag directly. User commands
	// publish OSD changes synchronously to this same observer and Play
	// can advance the playlist at EOF.
	p.autoPaused = p.core.MPV.SetFlag("pause", true) == nil
	return p.autoPaused
}

func (p *tvPlayback) resume(active *player.Core) {
	if !p.autoPaused || p.interrupted || p.cancelDelay != nil {
		return
	}
	p.resetPause()
	if active == nil || active != p.core {
		return
	}
	s := active.Info.OutputState()
	if s.PlaybackGeneration == p.generation && (s.State == model.StatePaused || s.State == model.StatePlaying) {
		_ = active.MPV.SetFlag("pause", false)
	}
}

func (a *Application) handleMobileAudio(ev mobilebridge.AudioEvent) {
	p := &a.bigScreen.playback
	p.mu.Lock()
	defer p.mu.Unlock()
	if a.closing.Load() || a.Players == nil {
		return
	}
	// The iOS and Android hosts report camelCase reasons. Accept protocol
	// aliases too, even from hosts that only provide a reason.
	switch ev.Reason {
	case "interruption_began", "interruptionBegan", "focusInterrupted", "focus_loss_transient":
		p.interrupted = p.pause()
	case "becoming_noisy", "unplugged", "focus_loss", "focusLost":
		p.pause()
		p.resetPause()
		if ev.Reason == "focus_loss" || ev.Reason == "focusLost" {
			p.setFocus(false)
		}
	default:
		if ev.Pause {
			p.pause()
			p.resetPause()
		} else if p.interrupted && (ev.MayResume || ev.Reason == "interruption_ended" || ev.Reason == "interruptionEnded" || ev.Reason == "focusGained") {
			p.interrupted = false
			if ev.MayResume {
				p.resume(a.Players.Active())
			} else {
				p.resetPause()
			}
		}
	}
}

func (a *Application) stopTVPlayback() {
	p := &a.bigScreen.playback
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.offActive == nil {
		return
	}
	p.offActive()
	p.offActive = nil
	if p.offInfo != nil {
		p.offInfo()
		p.offInfo = nil
	}
	p.stopDelay()
	if !a.closing.Load() {
		p.resume(a.Players.Active())
	}
	p.resetPause()
	p.setFocus(false)
	p.core = nil
	p.setMode(displayMode{})
}
