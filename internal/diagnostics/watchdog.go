package diagnostics

import (
	"encoding/json"
	"fmt"
	"os"
	"runtime"
	"sync"
	"time"

	"github.com/nexmoe/BeePlayer/internal/logger"
)

// Watchdog keeps at most one outstanding main-loop probe. Ping must enqueue
// the callback and return without waiting for the UI. StateProvider must be
// safe off the UI thread and must not dispatch back to the UI.
type Watchdog struct {
	Interval, WarnThreshold, HangThreshold, DumpCooldown time.Duration
	LogsDir                                              string
	Ping                                                 func(ack func())
	StateProvider                                        func() map[string]any

	mu         sync.Mutex
	stop, done chan struct{}
}

func (w *Watchdog) Start() {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.stop != nil || w.Ping == nil {
		return
	}
	w.stop, w.done = make(chan struct{}), make(chan struct{})
	go w.run(w.stop, w.done)
}

func (w *Watchdog) Stop() {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.stop == nil {
		return
	}
	close(w.stop)
	<-w.done
	w.stop, w.done = nil, nil
}

func durationOr(d, def time.Duration) time.Duration {
	if d > 0 {
		return d
	}
	return def
}

// Darwin's monotonic clock can stop during sleep. Also reject a long gap
// where the watchdog itself didn't run, as on clocks that count suspend.
func wakeJump(last, now time.Time, interval time.Duration) bool {
	elapsed := now.Sub(last)
	wall := now.Round(0).Sub(last.Round(0))
	slack := max(100*time.Millisecond, interval/2)
	return wall-elapsed > slack || elapsed-wall > slack || elapsed > max(3*interval, interval+slack)
}

func (w *Watchdog) run(stop <-chan struct{}, done chan<- struct{}) {
	defer close(done)
	defer RecoverAndLog(logger.General, "ui.watchdog")
	interval := durationOr(w.Interval, time.Second)
	warn := durationOr(w.WarnThreshold, 400*time.Millisecond)
	hang := durationOr(w.HangThreshold, 2500*time.Millisecond)
	cooldown := durationOr(w.DumpCooldown, 30*time.Second)
	tick := time.NewTicker(interval)
	defer tick.Stop()
	alarm := time.NewTimer(hang)
	defer alarm.Stop()
	var ack <-chan time.Time
	var sent, lastDump time.Time
	last := time.Now()
	probe := func() {
		sent = time.Now()
		ch := make(chan time.Time, 1)
		ack = ch
		alarm.Reset(hang)
		w.Ping(func() {
			select {
			case ch <- time.Now():
			default:
			}
		})
	}
	probe()
	for {
		var received time.Time
		var expired bool
		select {
		case <-stop:
			return
		case received = <-ack:
		case <-alarm.C:
			expired = true
		case <-tick.C:
		}
		now := time.Now()
		woke := wakeJump(last, now, interval)
		last = now
		if woke {
			// Discard even a late acknowledgment from the pre-sleep probe.
			alarm.Stop()
			ack = nil
			continue
		}
		if ack == nil {
			probe()
			continue
		}
		if expired {
			select {
			case received = <-ack:
			default:
			}
		}
		if !received.IsZero() {
			alarm.Stop()
			ack = nil
			if elapsed := received.Sub(sent); elapsed >= warn {
				logger.Event(logger.General, logger.LevelWarning, "ui.stall", logger.Field{Key: "duration_ms", Value: elapsed.Milliseconds()})
			}
			continue
		}
		if expired {
			if lastDump.IsZero() || now.Sub(lastDump) >= cooldown {
				lastDump = now
				w.reportHang(now.Sub(sent))
			}
			alarm.Reset(max(time.Until(lastDump.Add(cooldown)), time.Millisecond))
		}
	}
}

func (w *Watchdog) reportHang(elapsed time.Duration) {
	buf := make([]byte, 2<<20)
	n := runtime.Stack(buf, true)
	stats := runtimeStats()
	path, err := w.dump(elapsed, stats, buf[:n])
	fields := []logger.Field{{Key: "stall_ms", Value: elapsed.Milliseconds()}, {Key: "goroutines", Value: stats.Goroutines}, {Key: "dump_path", Value: path}}
	if err != nil {
		fields = append(fields, logger.Field{Key: "dump_error", Value: err})
	}
	logger.Event(logger.General, logger.LevelError, "ui.hang", fields...)
}

func (w *Watchdog) dump(elapsed time.Duration, stats RuntimeStats, stack []byte) (string, error) {
	if err := os.MkdirAll(w.LogsDir, 0700); err != nil {
		return "", err
	}
	path, err := dumpPath(w.LogsDir, "hang")
	if err != nil {
		return "", err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return "", err
	}
	defer f.Close()
	data, _ := json.Marshal(stats)
	if _, err = fmt.Fprintf(f, "stall_ms=%d runtime=%s\n%s\n", elapsed.Milliseconds(), data, stack); err != nil {
		return path, err
	}
	if w.StateProvider != nil {
		state, encodeErr := marshalState(w.StateProvider())
		if encodeErr != nil {
			return path, encodeErr
		}
		if _, err = fmt.Fprintf(f, "state=%s\n", state); err != nil {
			return path, err
		}
	}
	pruneDumps(w.LogsDir, "hang")
	return path, f.Sync()
}

// SlowOp is intended for defer SlowOp(sub, "open", limit)().
func SlowOp(sub logger.Subsystem, op string, threshold time.Duration, fields ...logger.Field) func() {
	started := time.Now()
	return func() {
		if elapsed := time.Since(started); elapsed >= threshold {
			logger.Event(sub, logger.LevelWarning, "op.slow", append([]logger.Field{{Key: "op", Value: op}, {Key: "duration_ms", Value: elapsed.Milliseconds()}}, fields...)...)
		}
	}
}
