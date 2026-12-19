package plugin

import (
	"errors"
	"strings"
	"unicode"

	"github.com/MoeForge/moejs"
)

type InputHost interface{ KeyBindings() map[string]any }
type inputListener struct {
	callback moejs.Value
	priority int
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
	api := map[string]any{"PRIORITY_LOW": 100, "PRIORITY_HIGH": 200, "MOUSE": "*mouse", "RIGHT_MOUSE": "*rightMouse", "OTHER_MOUSE": "*otherMouse"}
	api["normalizeKeyCode"] = moejs.NativeFunc(func(_ *moejs.Realm, _ moejs.Value, a []moejs.Value) (moejs.Value, error) {
		return moejs.String(normalizeKey(moejs.Arg(a, 0).String())), nil
	})
	api["getAllKeyBindings"] = moejs.NativeFunc(func(_ *moejs.Realm, _ moejs.Value, _ []moejs.Value) (moejs.Value, error) {
		if i.opts.Input == nil {
			return i.rt.FromGo(map[string]any{})
		}
		return i.rt.FromGo(i.opts.Input.KeyBindings())
	})
	for method, event := range map[string]string{"onKeyDown": "keyDown", "onKeyUp": "keyUp", "onMouseDown": "mouseDown", "onMouseUp": "mouseUp", "onMouseDrag": "mouseDrag"} {
		event := event
		api[method] = moejs.NativeFunc(func(_ *moejs.Realm, _ moejs.Value, a []moejs.Value) (moejs.Value, error) {
			key := moejs.Arg(a, 0).String()
			if strings.HasPrefix(event, "key") {
				key = normalizeKey(key)
			}
			fn := moejs.Arg(a, 1)
			if !fn.IsObject() || !fn.AsObject().IsCallable() {
				return moejs.Undefined(), errors.New("input listener must be callable")
			}
			prio := 100
			if len(a) > 2 {
				v, _ := i.rt.ToGo(a[2])
				switch n := v.(type) {
				case int64:
					prio = int(n)
				case float64:
					prio = int(n)
				}
			}
			i.inputs[event+"\x00"+key] = inputListener{fn, prio}
			return moejs.Undefined(), nil
		})
	}
	return api
}

// DispatchInput dispatches on the instance loop and returns the listener's handled state.
func (i *PluginInstance) DispatchInput(event, key string, args ...any) (bool, error) {
	if strings.HasPrefix(event, "key") {
		key = normalizeKey(key)
	}
	type result struct {
		handled bool
		err     error
	}
	done := make(chan result, 1)
	if !i.loop.RunOnLoop(func(rt *moejs.Runtime) {
		listener, ok := i.inputs[event+"\x00"+key]
		if !ok {
			done <- result{}
			return
		}
		values := make([]moejs.Value, len(args))
		for n, a := range args {
			v, e := rt.FromGo(a)
			if e != nil {
				done <- result{err: e}
				return
			}
			values[n] = v
		}
		v, e := rt.CallFunction(listener.callback, moejs.Undefined(), values...)
		if e != nil {
			done <- result{err: e}
			return
		}
		x, e := rt.ToGo(v)
		handled, _ := x.(bool)
		done <- result{handled, e}
	}) {
		return false, errors.New("plugin closed")
	}
	select {
	case v := <-done:
		return v.handled, v.err
	case <-i.closed:
		return false, errors.New("plugin closed")
	}
}
