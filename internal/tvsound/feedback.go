// Package tvsound adds short, non-blocking feedback to TV navigation.
package tvsound

import (
	"embed"
	"sync"
	"time"

	"github.com/egoist/mygo/audio"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/gamepad"
	"github.com/nexmoe/BeePlayer/internal/platform"
)

const (
	move = iota
	tab
	confirm
	back
	cueCount
)

var session struct {
	sync.Mutex
	cfg  *config.Store
	last [cueCount]time.Time
}

// SetConfig binds the active TV session. Pass nil on exit.
func SetConfig(cfg *config.Store) {
	session.Lock()
	defer session.Unlock()
	if session.cfg != cfg {
		session.cfg = cfg
		session.last = [cueCount]time.Time{}
	}
}

// Play queues feedback on MyGo's asynchronous mixer. Output opens lazily,
// falls back to silence if unavailable, and closes on idle.
func Play(ev gamepad.Event) {
	if sound := cue(ev, time.Now()); sound != nil {
		if ev.Repeat {
			sound.NewPlayer().SetVolume(.55).Play()
		} else {
			sound.Play()
		}
	}
}

func cue(ev gamepad.Event, at time.Time) *audio.Sound {
	if !ev.Pressed || !platform.IsTVOrBigScreen() {
		return nil
	}
	var kind int
	switch ev.Action {
	case gamepad.ActionUp, gamepad.ActionDown, gamepad.ActionLeft, gamepad.ActionRight:
		kind = move
	case gamepad.ActionPrevTab, gamepad.ActionNextTab:
		kind = tab
	case gamepad.ActionConfirm, gamepad.ActionMenu, gamepad.ActionSubtitle, gamepad.ActionAudio:
		kind = confirm
	case gamepad.ActionBack:
		kind = back
	default:
		return nil
	}

	// Coalesce duplicate native/controller presses. A held direction gets
	// fewer ticks, but never swallows an immediate confirmation or return.
	interval := 80 * time.Millisecond
	if ev.Repeat {
		if kind != move {
			return nil
		}
		interval = 150 * time.Millisecond
	}
	session.Lock()
	defer session.Unlock()
	if session.cfg == nil || !session.cfg.Bool(config.KeyTVNavigationSounds) || at.Sub(session.last[kind]) < interval {
		return nil
	}
	session.last[kind] = at
	return sounds()[kind]
}

// Mono 48 kHz effects edited from original soft mechanical and glass taps.
// Embed the short tails so the first key never needs a filesystem lookup.
//
//go:embed cues/*.wav
var assets embed.FS

var sounds = sync.OnceValue(func() [cueCount]*audio.Sound {
	var bank [cueCount]*audio.Sound
	for kind, name := range [cueCount]string{move: "focus", tab: "tab", confirm: "confirm", back: "back"} {
		if data, err := assets.ReadFile("cues/" + name + ".wav"); err == nil {
			// A missing decoder must never prevent navigation.
			bank[kind], _ = audio.DecodeSound(data)
		}
	}
	return bank
})
