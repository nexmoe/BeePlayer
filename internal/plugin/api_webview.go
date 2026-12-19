package plugin

import (
	"errors"
	"fmt"

	"github.com/MoeForge/moejs"
)

// WebView hosts receive paths relative to the plugin root and must enforce the
// same root containment when opening the file, including symbolic links.
func (i *PluginInstance) webViewAPI(surface string, host WebViewHost, permission string) map[string]any {
	check := func() error {
		if permission != "" && !i.opts.Manifest.HasPermission(permission) {
			return fmt.Errorf("%s permission required", permission)
		}
		if host == nil {
			return errors.New("web view unavailable")
		}
		return nil
	}
	bind := func(f func([]moejs.Value) (any, error)) moejs.NativeFunc {
		return func(_ *moejs.Realm, _ moejs.Value, a []moejs.Value) (moejs.Value, error) {
			if err := check(); err != nil {
				return moejs.Undefined(), err
			}
			v, err := f(a)
			if err != nil {
				return moejs.Undefined(), err
			}
			if v == nil {
				return moejs.Undefined(), nil
			}
			return i.rt.FromGo(v)
		}
	}
	number := func(v moejs.Value) float64 {
		x, e := i.rt.ToGo(v)
		if e != nil {
			return 0
		}
		switch n := x.(type) {
		case int64:
			return float64(n)
		case float64:
			return n
		}
		return 0
	}
	boolean := func(v moejs.Value) bool {
		x, e := i.rt.ToGo(v)
		if e != nil {
			return false
		}
		b, _ := x.(bool)
		return b
	}
	return map[string]any{
		"show": bind(func([]moejs.Value) (any, error) { return nil, host.Show() }), "hide": bind(func([]moejs.Value) (any, error) { return nil, host.Hide() }),
		"setOpacity": bind(func(a []moejs.Value) (any, error) { return nil, host.SetOpacity(number(moejs.Arg(a, 0))) }),
		"loadFile": bind(func(a []moejs.Value) (any, error) {
			name, e := modulePath("", moejs.Arg(a, 0).String())
			if e != nil {
				return nil, e
			}
			f, e := i.root.Open(name)
			if e != nil {
				return nil, e
			}
			f.Close()
			return nil, host.LoadFile(name)
		}),
		"simpleMode": bind(func([]moejs.Value) (any, error) { return nil, host.SimpleMode() }),
		"setStyle":   bind(func(a []moejs.Value) (any, error) { return nil, host.SetStyle(moejs.Arg(a, 0).String()) }), "setContent": bind(func(a []moejs.Value) (any, error) { return nil, host.SetContent(moejs.Arg(a, 0).String()) }),
		"setClickable": bind(func(a []moejs.Value) (any, error) { return nil, host.SetClickable(boolean(moejs.Arg(a, 0))) }),
		"postMessage": bind(func(a []moejs.Value) (any, error) {
			v, e := i.rt.ToGo(moejs.Arg(a, 1))
			if e != nil {
				return nil, e
			}
			return nil, host.PostMessage(moejs.Arg(a, 0).String(), v)
		}),
		"onMessage": bind(func(a []moejs.Value) (any, error) {
			i.viewMessages[surface][moejs.Arg(a, 0).String()] = moejs.Arg(a, 1)
			return nil, nil
		}),
		"isOpen": bind(func([]moejs.Value) (any, error) { return host.IsOpen(), nil }), "close": bind(func([]moejs.Value) (any, error) { return nil, host.Close() }),
		"setFrame": bind(func(a []moejs.Value) (any, error) {
			return nil, host.SetFrame(number(moejs.Arg(a, 0)), number(moejs.Arg(a, 1)), number(moejs.Arg(a, 2)), number(moejs.Arg(a, 3)))
		}),
		"setProperty": bind(func(a []moejs.Value) (any, error) {
			v, e := i.rt.ToGo(moejs.Arg(a, 0))
			if e != nil {
				return nil, e
			}
			m, ok := v.(map[string]any)
			if !ok {
				return nil, errors.New("properties must be an object")
			}
			for k, x := range m {
				if e = host.SetProperty(k, x); e != nil {
					return nil, e
				}
			}
			return nil, nil
		}),
	}
}
func (i *PluginInstance) attachView(name string, host WebViewHost) {
	if host == nil {
		return
	}
	cancel := host.OnMessage(func(event string, data any) {
		i.loop.RunOnLoop(func(rt *moejs.Runtime) {
			fn, ok := i.viewMessages[name][event]
			if !ok {
				return
			}
			v, e := rt.FromGo(data)
			if e == nil {
				_, e = rt.CallFunction(fn, moejs.Undefined(), v)
			}
			if e != nil {
				i.log("error", e.Error())
			}
		})
	})
	i.viewCancels = append(i.viewCancels, cancel)
}
func (i *PluginInstance) windowAPI() map[string]any {
	m := i.webViewAPI("window", i.opts.Window, "")
	m["open"] = moejs.NativeFunc(func(_ *moejs.Realm, _ moejs.Value, _ []moejs.Value) (moejs.Value, error) {
		if i.opts.Window == nil {
			return moejs.Undefined(), errors.New("window unavailable")
		}
		return moejs.Undefined(), i.opts.Window.Open(nil)
	})
	return m
}
