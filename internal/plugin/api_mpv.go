package plugin

import (
	"errors"
	"fmt"
	"sync"

	"github.com/MoeForge/moejs"
)

func (i *PluginInstance) mpvAPI() map[string]any {
	bind := func(f func([]any) (any, error)) moejs.NativeFunc {
		return func(_ *moejs.Realm, _ moejs.Value, args []moejs.Value) (moejs.Value, error) {
			if i.opts.Player == nil {
				return moejs.Undefined(), errors.New("player unavailable")
			}
			a := make([]any, len(args))
			for n, v := range args {
				x, e := i.rt.ToGo(v)
				if e != nil {
					return moejs.Undefined(), e
				}
				a[n] = x
			}
			v, e := f(a)
			if e != nil {
				return moejs.Undefined(), e
			}
			if v == nil {
				return moejs.Undefined(), nil
			}
			return i.rt.FromGo(v)
		}
	}
	str := func(a []any, n int) string {
		if n >= len(a) {
			return ""
		}
		v, _ := a[n].(string)
		return v
	}
	p := i.opts.Player
	return map[string]any{
		"getFlag": bind(func(a []any) (any, error) {
			value, _ := p.GetFlag(str(a, 0))
			return value, nil
		}),
		"getNumber": bind(func(a []any) (any, error) {
			value, _ := p.GetNumber(str(a, 0))
			return value, nil
		}),
		"getString": bind(func(a []any) (any, error) {
			value, err := p.GetString(str(a, 0))
			if err != nil {
				return moejs.Null(), nil
			}
			return value, nil
		}),
		"getNative": bind(func(a []any) (any, error) {
			value, err := p.GetNative(str(a, 0))
			if err != nil || value == nil {
				return moejs.Null(), nil
			}
			return value, nil
		}),
		"set": bind(func(a []any) (any, error) {
			name := str(a, 0)
			if !i.opts.Manifest.HasPermission(PermissionFileSystem) && !safeMPVOptions[name] {
				return nil, errors.New("mpv option requires file-system permission")
			}
			if len(a) < 2 {
				return nil, errors.New("missing value")
			}
			return nil, p.Set(name, a[1])
		}),
		"command": bind(func(a []any) (any, error) {
			name := str(a, 0)
			if !i.opts.Manifest.HasPermission(PermissionFileSystem) && !safeMPVCommands[name] {
				return nil, errors.New("mpv command requires file-system permission")
			}
			var args []string
			if len(a) > 1 {
				v, ok := a[1].([]any)
				if !ok {
					return nil, errors.New("command arguments must be an array")
				}
				for _, x := range v {
					s, ok := x.(string)
					if !ok {
						return nil, errors.New("command arguments must be strings")
					}
					args = append(args, s)
				}
			}
			return nil, p.Command(name, args)
		}),
		"addHook": moejs.NativeFunc(func(_ *moejs.Realm, _ moejs.Value, a []moejs.Value) (moejs.Value, error) {
			if p == nil {
				return moejs.Undefined(), errors.New("player unavailable")
			}
			fn := moejs.Arg(a, 2)
			if !fn.IsObject() || !fn.AsObject().IsCallable() {
				return moejs.Undefined(), errors.New("hook callback must be callable")
			}
			v, e := i.rt.ToGo(moejs.Arg(a, 1))
			if e != nil {
				return moejs.Undefined(), e
			}
			priority := 0
			switch x := v.(type) {
			case int64:
				priority = int(x)
			case float64:
				priority = int(x)
			}
			i.hookValues = append(i.hookValues, fn)
			cancel, e := p.AddHook(moejs.Arg(a, 0).String(), priority, func(next func()) {
				cont := &hookContinuation{next: next, owner: i}
				i.hookMu.Lock()
				if i.hookClosed {
					i.hookMu.Unlock()
					cont.finish()
					return
				}
				i.hookPending[cont] = struct{}{}
				i.hookMu.Unlock()
				finish := cont.finish
				if !i.loop.RunOnLoop(func(rt *moejs.Runtime) {
					continuation := rt.Function("next", 0, func(_ *moejs.Realm, _ moejs.Value, _ []moejs.Value) (moejs.Value, error) {
						finish()
						return moejs.Undefined(), nil
					})
					result, err := rt.CallFunction(fn, moejs.Undefined(), continuation)
					if err != nil {
						i.log("error", fmt.Sprint(err))
						finish()
						return
					}
					if _, _, isPromise := moejs.PromiseResult(result); !isPromise {
						finish()
					}
				}) {
					finish()
				}
			})
			if e == nil {
				i.hookCancels = append(i.hookCancels, cancel)
			}
			return moejs.Undefined(), e
		}),
	}
}

type hookContinuation struct {
	once  sync.Once
	next  func()
	owner *PluginInstance
}

func (c *hookContinuation) finish() {
	c.once.Do(func() { c.owner.hookMu.Lock(); delete(c.owner.hookPending, c); c.owner.hookMu.Unlock(); c.next() })
}
func (i *PluginInstance) cancelHookContinuations() {
	i.hookMu.Lock()
	i.hookClosed = true
	pending := make([]*hookContinuation, 0, len(i.hookPending))
	for c := range i.hookPending {
		pending = append(pending, c)
	}
	i.hookMu.Unlock()
	for _, c := range pending {
		c.finish()
	}
}
