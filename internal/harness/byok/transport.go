// Adapted from Alma server-go/internal/turns/runner.go.
// Copyright (c) 2025-2026 yetone. MIT, see THIRD_PARTY_LICENSES.md.
package byok

import (
	"context"
	"net/http"
	"sync/atomic"
	"time"

	"github.com/nexmoe/BeePlayer/internal/ai/providerutils"
	"github.com/nexmoe/BeePlayer/internal/harness/byok/internal/userwait"
)

type timeouts struct {
	StreamTimeoutMs, ToolTimeoutMs float64
	ChattyTimeoutMs                *float64
}

type timeoutError struct {
	Message, Name, Reason string
	ThresholdMs           *float64
	DuringTool            *bool
}

// A new watch belongs to one stream attempt. Retries have their own
// cancellation function, keepalive history and transport callbacks.
type Watch struct {
	timer *watchdog
	waits userwait.Tracker
}

func NewWatch(model string, idle time.Duration, local bool, cancel context.CancelFunc) *Watch {
	v := BuildStream(StreamInputs{ModelID: model, IdleTimeout: float64(idle) / float64(time.Millisecond)})
	p := timeouts{StreamTimeoutMs: v.Val("streamTimeoutMs").(float64), ToolTimeoutMs: v.Val("toolTimeoutMs").(float64)}
	if ms, ok := v.Val("chattyTimeoutMs").(float64); ok {
		p.ChattyTimeoutMs = &ms
	}
	w := &Watch{}
	w.timer = newWatchdog(&p, cancel, func() (bool, time.Duration) { return w.waits.State("turn") })
	if local {
		w.timer.localModel()
	}
	w.timer.reset()
	return w
}

func (w *Watch) Pause() func()        { return w.waits.Begin("turn") }
func (w *Watch) Activity(inTool bool) { w.timer.setInTool(inTool); w.timer.reset() }
func (w *Watch) Stop() {
	if w != nil {
		w.timer.stop()
	}
}

func (w *Watch) Fetch(next providerutils.FetchFunc) providerutils.FetchFunc {
	if w == nil {
		return SSESanitizer(next)
	}
	fetch := withSSECallbacks(next, w.timer.reset, w.timer.keepalive, nil)
	return func(req *http.Request) (*http.Response, error) {
		w.timer.setInTool(false)
		w.timer.resetStep()
		return fetch(req)
	}
}

const BrokenLeakNudge = brokenLeakNudge
const MaxBrokenLeakContinues = maxBrokenLeakContinues

func TrackBroken(ctx context.Context) (context.Context, *atomic.Bool) { return withDSMLBroken(ctx) }
