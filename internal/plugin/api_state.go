package plugin

import (
	"errors"

	"github.com/MoeForge/moejs"
	"github.com/MoeForge/moejs/engine"
)

func (i *PluginInstance) StateHub() *StateHub { return i.opts.State }

func (i *PluginInstance) stateAPI() map[string]any {
	h := i.opts.State
	return map[string]any{
		"createStore": moejs.NativeFunc(func(_ *moejs.Realm, _ moejs.Value, a []moejs.Value) (moejs.Value, error) {
			ns := moejs.Arg(a, 0).String()
			v, e := i.rt.ToGo(moejs.Arg(a, 1))
			if e != nil {
				return moejs.Undefined(), e
			}
			initial, ok := v.(map[string]any)
			if v != nil && !ok {
				return moejs.Undefined(), errors.New("initial state must be an object")
			}
			opt, e := i.rt.ToGo(moejs.Arg(a, 2))
			if e != nil {
				return moejs.Undefined(), e
			}
			m, _ := opt.(map[string]any)
			if e = h.CreateStore(ns, initial, m["persist"] == true || opt == true); e != nil {
				return moejs.Undefined(), e
			}
			return i.storeAPI(ns)
		}),
		"use": moejs.NativeFunc(func(_ *moejs.Realm, _ moejs.Value, a []moejs.Value) (moejs.Value, error) {
			ns := moejs.Arg(a, 0).String()
			if e := h.CreateStore(ns, nil, false); e != nil {
				return moejs.Undefined(), e
			}
			return i.storeAPI(ns)
		}),
	}
}

func (i *PluginInstance) storeAPI(ns string) (moejs.Value, error) {
	h := i.opts.State
	return i.rt.FromGo(map[string]any{
		"get": moejs.NativeFunc(func(_ *moejs.Realm, _ moejs.Value, a []moejs.Value) (moejs.Value, error) {
			path := ""
			if len(a) > 0 {
				path = a[0].String()
			}
			return i.rt.FromGo(h.Get(ns, path))
		}),
		"set": moejs.NativeFunc(func(_ *moejs.Realm, _ moejs.Value, a []moejs.Value) (moejs.Value, error) {
			v, e := i.rt.ToGo(moejs.Arg(a, 1))
			if e == nil {
				e = h.Set(ns, moejs.Arg(a, 0).String(), v)
			}
			return moejs.Undefined(), e
		}),
		"patch": moejs.NativeFunc(func(_ *moejs.Realm, _ moejs.Value, a []moejs.Value) (moejs.Value, error) {
			v, e := i.rt.ToGo(moejs.Arg(a, 0))
			if e != nil {
				return moejs.Undefined(), e
			}
			m, ok := v.(map[string]any)
			if !ok {
				return moejs.Undefined(), errors.New("patch must be an object")
			}
			return moejs.Undefined(), h.Patch(ns, m)
		}),
		"subscribe": moejs.NativeFunc(func(_ *moejs.Realm, _ moejs.Value, a []moejs.Value) (moejs.Value, error) {
			return i.subscribeState(h, ns, moejs.Arg(a, 0).String(), moejs.Arg(a, 1))
		}),
	})
}

func (i *PluginInstance) subscribeState(h *StateHub, ns, path string, fn moejs.Value) (moejs.Value, error) {
	if !engine.IsCallable(fn) {
		return moejs.Undefined(), errors.New("expected subscription callback")
	}
	i.callbackID++
	id := i.callbackID
	i.callbacks[id] = &extensionObject{object: fn}
	off := h.subscribe(ns, path, func(v any) {
		i.loop.RunOnLoop(func(rt *moejs.Runtime) {
			if i.callbacks[id] == nil {
				return
			}
			arg, e := rt.FromGo(v)
			if e == nil {
				_, e = rt.CallFunction(fn, moejs.Undefined(), arg)
			}
			if e != nil {
				i.runtimeError(e)
			}
		})
	}, h == i.opts.prefs)
	return i.disposer(id, off), nil
}

func (i *PluginInstance) disposer(id uint64, release func()) moejs.Value {
	// Disposers execute on-loop or after Terminate has joined the loop.
	i.releases[id] = release
	return i.rt.Function("dispose", 0, func(_ *moejs.Realm, _ moejs.Value, _ []moejs.Value) (moejs.Value, error) {
		i.releaseCallback(id)
		return moejs.Undefined(), nil
	})
}

func (i *PluginInstance) releaseCallback(id uint64) {
	release := i.releases[id]
	delete(i.releases, id)
	delete(i.callbacks, id)
	if release != nil {
		release()
	}
}
