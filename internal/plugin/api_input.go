package plugin

import (
	"errors"
	"math"
	"sort"
	"strings"
	"time"
	"unicode"

	"github.com/MoeForge/moejs"
)

type InputHost interface{ KeyBindings() map[string]any }

// InputEvent is a player input event. Key is an mpv key code or an IINA
// mouse button identifier. Args are passed to the JavaScript listener.
type InputEvent struct {
	Type string
	Key  string
	Args []any
}

type inputListener struct {
	callback moejs.Value
	priority float64
}

type inputDispatch struct {
	instance *PluginInstance
	listener inputListener
}

func (ev InputEvent) binding() string {
	key := ev.Key
	if strings.HasPrefix(ev.Type, "key") {
		key = normalizeKey(key)
	}
	if ev.Type == "wheel" && key == "" {
		key = "*mouse"
	}
	return ev.Type + "\x00" + key
}

func normalizeKey(code string) string {
	if code == "default-bindings" || strings.Count(code, "-") > 1 {
		return code
	}
	if code == "+" {
		return "PLUS"
	}
	parts := strings.Split(strings.ReplaceAll(code, "++", "+PLUS"), "+")
	key := parts[len(parts)-1]
	if key == "#" {
		key = "SHARP"
	} else if len([]rune(key)) > 1 {
		key = strings.ToUpper(key)
	}
	mods := map[string]bool{}
	for _, part := range parts[:len(parts)-1] {
		switch strings.ToLower(part) {
		case "shift":
			shifted := map[string]string{"-": "_", "=": "PLUS", "1": "!", "2": "@", "3": "SHARP", "4": "$", "5": "%", "6": "^", "7": "&", "8": "*", "9": "(", "0": ")", "[": "{", "]": "}", ";": ":", "'": "\"", ",": "<", ".": ">", "/": "?", "\\": "|", "`": "~"}
			if v, ok := shifted[key]; ok {
				key = v
			} else if r := []rune(key); len(r) == 1 && unicode.IsLower(r[0]) {
				key = string(unicode.ToUpper(r[0]))
			} else if len([]rune(key)) != 1 || strings.ToUpper(key) != key {
				mods["Shift"] = true
			}
		case "ctrl":
			mods["Ctrl"] = true
		case "alt":
			mods["Alt"] = true
		case "meta":
			mods["Meta"] = true
		}
	}
	out := []string{}
	for _, m := range []string{"Ctrl", "Alt", "Shift", "Meta"} {
		if mods[m] {
			out = append(out, m)
		}
	}
	return strings.Join(append(out, key), "+")
}

func (i *PluginInstance) inputAPI() map[string]any {
	api := map[string]any{"PRIORITY_LOW": 100, "PRIORITY_NORMAL": 150, "PRIORITY_HIGH": 200, "MOUSE": "*mouse", "RIGHT_MOUSE": "*rightMouse", "OTHER_MOUSE": "*otherMouse"}
	api["normalizeKeyCode"] = moejs.NativeFunc(func(_ *moejs.Realm, _ moejs.Value, a []moejs.Value) (moejs.Value, error) {
		return moejs.String(normalizeKey(moejs.Arg(a, 0).String())), nil
	})
	api["getAllKeyBindings"] = moejs.NativeFunc(func(_ *moejs.Realm, _ moejs.Value, _ []moejs.Value) (moejs.Value, error) {
		if i.opts.Input == nil {
			return i.rt.FromGo(map[string]any{})
		}
		return i.rt.FromGo(i.opts.Input.KeyBindings())
	})
	for method, event := range map[string]string{"onKeyDown": "keyDown", "onKeyUp": "keyUp", "onMouseDown": "mouseDown", "onMouseUp": "mouseUp", "onMouseDrag": "mouseDrag", "onWheel": "wheel"} {
		api[method] = moejs.NativeFunc(func(_ *moejs.Realm, _ moejs.Value, a []moejs.Value) (moejs.Value, error) {
			key := moejs.Arg(a, 0)
			fn := moejs.Arg(a, 1)
			priority := moejs.Arg(a, 2)
			if event == "wheel" && key.IsObject() && key.AsObject().IsCallable() {
				fn, priority, key = key, fn, moejs.String("")
			}
			if !fn.IsObject() || !fn.AsObject().IsCallable() {
				return moejs.Undefined(), errors.New("input listener must be callable")
			}
			if priority.IsObject() {
				var err error
				priority, err = i.rt.Get(priority, "priority")
				if err != nil {
					return moejs.Undefined(), err
				}
			}
			prio := 100.0 // IINA defaults to PRIORITY_LOW.
			v, err := i.rt.ToGo(priority)
			if err != nil {
				return moejs.Undefined(), err
			}
			switch n := v.(type) {
			case int64:
				prio = float64(n)
			case float64:
				if !math.IsNaN(n) {
					prio = n
				}
			}
			binding := (InputEvent{Type: event, Key: key.String()}).binding()
			i.inputMu.Lock()
			i.inputs[binding] = append(i.inputs[binding], inputListener{fn, prio})
			i.inputMu.Unlock()
			return moejs.Undefined(), nil
		})
	}
	return api
}

// DispatchInput dispatches to the listeners registered by this instance.
func (i *PluginInstance) DispatchInput(event, key string, args ...any) (bool, error) {
	return dispatchInput([]*PluginInstance{i}, InputEvent{Type: event, Key: key, Args: args})
}

func dispatchInput(instances []*PluginInstance, ev InputEvent) (bool, error) {
	binding := ev.binding()
	var listeners []inputDispatch
	for _, i := range instances {
		i.inputMu.RLock()
		for _, l := range i.inputs[binding] {
			listeners = append(listeners, inputDispatch{i, l})
		}
		i.inputMu.RUnlock()
	}
	sort.SliceStable(listeners, func(a, b int) bool {
		return listeners[a].listener.priority > listeners[b].listener.priority
	})
	var errs error
	for _, l := range listeners {
		handled, err := l.instance.callInput(l.listener.callback, ev.Args)
		errs = errors.Join(errs, err)
		if handled {
			return true, errs
		}
	}
	return false, errs
}

func (i *PluginInstance) callInput(callback moejs.Value, args []any) (bool, error) {
	type result struct {
		handled bool
		err     error
	}
	done := make(chan result, 1)
	if !i.loop.RunOnLoop(func(rt *moejs.Runtime) {
		values := make([]moejs.Value, len(args))
		for n, a := range args {
			v, err := rt.FromGo(a)
			if err != nil {
				done <- result{err: err}
				return
			}
			values[n] = v
		}
		v, err := rt.CallFunction(callback, moejs.Undefined(), values...)
		if err != nil {
			done <- result{err: err}
			return
		}
		done <- result{handled: v.IsBool() && v.AsBool()}
	}) {
		return false, errors.New("plugin closed")
	}
	timer := time.NewTimer(50 * time.Millisecond)
	defer timer.Stop()
	select {
	case <-timer.C:
		i.diagnose(DiagRecord{Level: "warn", Source: "input", Code: WARN_SLOW_INPUT_HANDLER, Msg: "Input handler exceeded 50 ms"})
		return false, nil
	case v := <-done:
		return v.handled, v.err
	case <-i.closed:
		return false, errors.New("plugin closed")
	}
}
