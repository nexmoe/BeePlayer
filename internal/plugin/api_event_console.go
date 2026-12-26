package plugin

import (
	"fmt"
	"strings"
	"time"

	"github.com/MoeForge/moejs"
	"github.com/nexmoe/BeePlayer/internal/logger"
)

type LogEntry struct {
	Time    time.Time
	Level   string
	Message string
}

func (i *PluginInstance) Logs() []LogEntry {
	i.logMu.Lock()
	defer i.logMu.Unlock()
	out := make([]LogEntry, 0, len(i.logs))
	out = append(out, i.logs[i.logNext:]...)
	return append(out, i.logs[:i.logNext]...)
}

func (i *PluginInstance) log(level, msg string) {
	r, ok := i.diagnose(DiagRecord{Level: level, Source: "js.console", Msg: msg})
	if !ok {
		return
	}
	i.publishLegacy(r, level)
}

func (i *PluginInstance) publishLegacy(r DiagRecord, level string) {
	msg := r.Msg
	if r.Code == LOG_RATE_LIMITED {
		level = r.Level
	}
	e := LogEntry{Time: r.TS, Level: level, Message: msg}
	i.logMu.Lock()
	if len(i.logs) < 1000 {
		i.logs = append(i.logs, e)
	} else {
		i.logs[i.logNext] = e
		i.logNext = (i.logNext + 1) % len(i.logs)
	}
	subscribers := make([]func(LogEntry), 0, len(i.logSubscribers))
	for _, fn := range i.logSubscribers {
		subscribers = append(subscribers, fn)
	}
	i.logMu.Unlock()
	for _, fn := range subscribers {
		fn(e)
	}
	l := logger.LevelDebug
	if level == "warn" {
		l = logger.LevelWarning
	}
	if level == "error" {
		l = logger.LevelError
	}
	logger.Default().Log(logger.MakeSubsystem("plugin."+i.opts.Manifest.Identifier, ""), l, msg)
}

func (i *PluginInstance) consoleAPI() map[string]any {
	m := map[string]any{}
	for _, level := range []string{"trace", "debug", "info", "log", "warn", "error"} {
		level := level
		m[level] = moejs.NativeFunc(func(_ *moejs.Realm, _ moejs.Value, args []moejs.Value) (moejs.Value, error) {
			parts := make([]string, len(args))
			for n, a := range args {
				parts[n] = a.String()
			}
			i.log(level, strings.Join(parts, " "))
			return moejs.Undefined(), nil
		})
	}
	return m
}

func (i *PluginInstance) eventAPI() map[string]any {
	return map[string]any{
		"on": moejs.NativeFunc(func(_ *moejs.Realm, _ moejs.Value, a []moejs.Value) (moejs.Value, error) {
			name := moejs.Arg(a, 0).String()
			i.eventCounter++
			id := fmt.Sprint(i.eventCounter)
			if i.events[name] == nil {
				i.events[name] = map[string]moejs.Value{}
			}
			i.events[name][id] = moejs.Arg(a, 1)
			return moejs.String(id), nil
		}),
		"off": moejs.NativeFunc(func(_ *moejs.Realm, _ moejs.Value, a []moejs.Value) (moejs.Value, error) {
			delete(i.events[moejs.Arg(a, 0).String()], moejs.Arg(a, 1).String())
			return moejs.Undefined(), nil
		}),
	}
}

// Emit delivers an event on the plugin's loop. Arguments must be Go values.
func (i *PluginInstance) Emit(name string, args ...any) bool {
	return i.loop.RunOnLoop(func(rt *moejs.Runtime) {
		values := make([]moejs.Value, len(args))
		for n, a := range args {
			v, err := rt.FromGo(a)
			if err != nil {
				i.log("error", err.Error())
				return
			}
			values[n] = v
		}
		for _, fn := range i.events[name] {
			if _, err := rt.CallFunction(fn, moejs.Undefined(), values...); err != nil {
				i.log("error", err.Error())
			}
		}
	})
}

// SubscribeLogs registers a listener for future devtool entries.
func (i *PluginInstance) SubscribeLogs(fn func(LogEntry)) func() {
	if fn == nil {
		return func() {}
	}
	i.logMu.Lock()
	if i.logSubscribers == nil {
		i.logSubscribers = make(map[uint64]func(LogEntry))
	}
	i.nextLogSubscriber++
	id := i.nextLogSubscriber
	i.logSubscribers[id] = fn
	i.logMu.Unlock()
	return func() { i.logMu.Lock(); delete(i.logSubscribers, id); i.logMu.Unlock() }
}
