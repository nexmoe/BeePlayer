package plugin

import (
	"errors"
	"net/url"

	"github.com/MoeForge/moejs"
)

func (i *PluginInstance) coreAPI() map[string]any {
	m := map[string]any{}
	bind := func(name string, f func([]any) (any, error)) {
		m[name] = moejs.NativeFunc(func(_ *moejs.Realm, _ moejs.Value, args []moejs.Value) (moejs.Value, error) {
			if i.opts.Player == nil {
				return moejs.Undefined(), errors.New("player unavailable")
			}
			vals := make([]any, len(args))
			for n, a := range args {
				v, e := i.rt.ToGo(a)
				if e != nil {
					return moejs.Undefined(), e
				}
				vals[n] = v
			}
			v, e := f(vals)
			if e != nil {
				return moejs.Undefined(), e
			}
			if v == nil {
				return moejs.Undefined(), nil
			}
			return i.rt.FromGo(v)
		})
	}
	str := func(a []any, n int) string {
		if n >= len(a) {
			return ""
		}
		v, _ := a[n].(string)
		return v
	}
	number := func(a []any, n int) float64 {
		if n >= len(a) {
			return 0
		}
		switch v := a[n].(type) {
		case int64:
			return float64(v)
		case int32:
			return float64(v)
		case float64:
			return v
		}
		return 0
	}
	boolean := func(a []any, n int) bool {
		if n >= len(a) {
			return false
		}
		v, _ := a[n].(bool)
		return v
	}
	p := i.opts.Player
	m["getVersion"] = moejs.NativeFunc(func(_ *moejs.Realm, _ moejs.Value, _ []moejs.Value) (moejs.Value, error) {
		var mpv string
		if p != nil {
			mpv, _ = p.GetString("mpv-version")
		}
		// BeePlayer does not advertise an IINA build number.
		return i.rt.FromGo(map[string]any{"iina": "", "build": "0", "mpv": mpv, "beeplayer": i.opts.BeePlayerVersion, "apiVersion": BeePlayerAPIVersionV2})
	})
	bind("open", func(a []any) (any, error) {
		s := str(a, 0)
		u, e := url.Parse(s)
		if e != nil {
			return nil, e
		}
		if u.Scheme == "http" || u.Scheme == "https" {
			if !i.opts.Manifest.AllowsNetwork(s) {
				return nil, errors.New("network request not permitted")
			}
		} else if !i.opts.Manifest.HasPermission(PermissionFileSystem) {
			return nil, errors.New("file-system permission required")
		}
		return nil, p.Open(s)
	})
	bind("osd", func(a []any) (any, error) {
		if !i.opts.Manifest.HasPermission(PermissionShowOSD) {
			return nil, errors.New("show-osd permission required")
		}
		return nil, p.OSD(str(a, 0))
	})
	bind("pause", func([]any) (any, error) { return nil, p.Pause() })
	bind("resume", func([]any) (any, error) { return nil, p.Resume() })
	bind("stop", func([]any) (any, error) { return nil, p.Stop() })
	bind("seek", func(a []any) (any, error) { return nil, p.Seek(number(a, 0), boolean(a, 1)) })
	bind("seekTo", func(a []any) (any, error) { return nil, p.SeekTo(number(a, 0)) })
	bind("setSpeed", func(a []any) (any, error) { return nil, p.SetSpeed(number(a, 0)) })
	bind("getChapters", func([]any) (any, error) { return p.Chapters() })
	bind("playChapter", func(a []any) (any, error) { return nil, p.PlayChapter(int(number(a, 0))) })
	bind("setUIVisibility", func(a []any) (any, error) { return nil, p.SetUIVisibility(boolean(a, 0)) })
	bind("getHistory", func([]any) (any, error) { return p.History() })
	return m
}
