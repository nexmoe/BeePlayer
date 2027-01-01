package tvcontrol

import (
	"sync"
	"time"
)

type BackDecision uint8

const (
	BackExit BackDecision = iota
	BackPromptConfirm
)

const (
	backWindow     = 1500 * time.Millisecond
	BackPromptText = "Press Back again within 1.5s to exit"
)

type BackGuard struct {
	mu       sync.Mutex
	enabled  bool
	deadline time.Time
	now      func() time.Time
}

func NewBackGuard(enabled bool) *BackGuard {
	return &BackGuard{enabled: enabled}
}

// Press handles a Back press. Outside active playback, BackExit permits the
// caller's normal back navigation.
func (g *BackGuard) Press(playbackActive bool) BackDecision {
	g.mu.Lock()
	defer g.mu.Unlock()
	if !g.enabled || !playbackActive {
		g.deadline = time.Time{}
		return BackExit
	}
	now := time.Now()
	if g.now != nil {
		now = g.now()
	}
	if !g.deadline.IsZero() && !now.After(g.deadline) {
		g.deadline = time.Time{}
		return BackExit
	}
	g.deadline = now.Add(backWindow)
	return BackPromptConfirm
}

func (g *BackGuard) SetEnabled(enabled bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.enabled != enabled {
		g.enabled = enabled
		g.deadline = time.Time{}
	}
}

// Reset clears the confirmation window when the playback context changes.
func (g *BackGuard) Reset() {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.deadline = time.Time{}
}
