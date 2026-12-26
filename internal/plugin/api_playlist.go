package plugin

import (
	"errors"
	"net/url"
	"sort"
	"time"

	"github.com/MoeForge/moejs"
)

func (i *PluginInstance) playlistAPI() map[string]any {
	bind := func(fn func([]moejs.Value) (any, error)) moejs.NativeFunc {
		return func(_ *moejs.Realm, _ moejs.Value, args []moejs.Value) (moejs.Value, error) {
			if i.opts.Player == nil {
				return moejs.Undefined(), errors.New("player unavailable")
			}
			v, e := fn(args)
			if e != nil {
				return moejs.Undefined(), e
			}
			if v == nil {
				return moejs.Undefined(), nil
			}
			return i.rt.FromGo(v)
		}
	}
	integer := func(v moejs.Value) (int, error) {
		x, e := i.rt.ToGo(v)
		if e != nil {
			return 0, e
		}
		switch n := x.(type) {
		case int64:
			return int(n), nil
		case float64:
			return int(n), nil
		}
		return 0, errors.New("expected integer")
	}
	p := i.opts.Player
	return map[string]any{
		"list":  bind(func([]moejs.Value) (any, error) { return p.PlaylistList() }),
		"count": bind(func([]moejs.Value) (any, error) { items, e := p.PlaylistList(); return len(items), e }),
		"add": bind(func(a []moejs.Value) (any, error) {
			value, e := i.rt.ToGo(moejs.Arg(a, 0))
			if e != nil {
				return nil, e
			}
			var paths []string
			switch x := value.(type) {
			case string:
				paths = []string{x}
			case []any:
				for _, v := range x {
					s, ok := v.(string)
					if !ok {
						return false, nil
					}
					paths = append(paths, s)
				}
			default:
				return false, nil
			}
			for _, s := range paths {
				u, e := url.Parse(s)
				if e != nil {
					return false, e
				}
				if u.Scheme == "http" || u.Scheme == "https" {
					if !i.opts.Manifest.AllowsNetwork(s) {
						return false, errors.New("network request not permitted")
					}
				} else if !i.opts.Manifest.HasPermission(PermissionFileSystem) {
					return false, errors.New("file-system permission required")
				}
			}
			at := -1
			if len(a) > 1 && !a[1].IsUndefined() {
				at, e = integer(a[1])
				if e != nil {
					return nil, e
				}
			}
			items, e := p.PlaylistList()
			if e != nil {
				return nil, e
			}
			if at < -1 || at >= len(items) {
				return false, nil
			}
			for n, s := range paths {
				if e = p.PlaylistAdd(s); e != nil {
					return false, e
				}
				if at >= 0 {
					if e = p.PlaylistMove(len(items)+n, at+n); e != nil {
						return false, e
					}
				}
			}
			return true, nil
		}),
		"remove": bind(func(a []moejs.Value) (any, error) {
			v, e := i.rt.ToGo(moejs.Arg(a, 0))
			if e != nil {
				return nil, e
			}
			var indexes []int
			switch x := v.(type) {
			case int64:
				indexes = []int{int(x)}
			case []any:
				for _, v := range x {
					n, ok := v.(int64)
					if !ok {
						return false, nil
					}
					indexes = append(indexes, int(n))
				}
			default:
				return false, nil
			}
			items, e := p.PlaylistList()
			if e != nil {
				return nil, e
			}
			seen := map[int]bool{}
			for _, n := range indexes {
				if n < 0 || n >= len(items) || seen[n] {
					return false, nil
				}
				seen[n] = true
			}
			sort.Sort(sort.Reverse(sort.IntSlice(indexes)))
			for _, n := range indexes {
				if e = p.PlaylistRemove(n); e != nil {
					return false, e
				}
			}
			return true, nil
		}),
		"move": bind(func(a []moejs.Value) (any, error) {
			from, e := integer(moejs.Arg(a, 0))
			if e != nil {
				return nil, e
			}
			to, e := integer(moejs.Arg(a, 1))
			if e != nil {
				return nil, e
			}
			items, e := p.PlaylistList()
			if e != nil {
				return nil, e
			}
			if from < 0 || to < 0 || from >= len(items) || to >= len(items) || from == to {
				return false, nil
			}
			if e = p.PlaylistMove(from, to); e != nil {
				return false, e
			}
			return true, nil
		}),
		"play": bind(func(a []moejs.Value) (any, error) {
			n, e := integer(moejs.Arg(a, 0))
			if e != nil {
				return nil, e
			}
			return nil, p.PlaylistPlay(n)
		}),
		"playNext": bind(func([]moejs.Value) (any, error) { return nil, p.PlaylistNext() }), "playPrevious": bind(func([]moejs.Value) (any, error) { return nil, p.PlaylistPrevious() }),
		"registerMenuItemBuilder": moejs.NativeFunc(func(_ *moejs.Realm, _ moejs.Value, a []moejs.Value) (moejs.Value, error) {
			v := moejs.Arg(a, 0)
			if !v.IsObject() || !v.AsObject().IsCallable() {
				return moejs.Undefined(), errors.New("builder must be callable")
			}
			i.playlistBuilder = v
			return moejs.Undefined(), nil
		}),
	}
}

// BuildPlaylistMenu runs the plugin's menu builder on its event loop.
func (i *PluginInstance) BuildPlaylistMenu(index int) (any, error) {
	type result struct {
		value any
		err   error
	}
	done := make(chan result, 1)
	if !i.loop.RunOnLoop(func(rt *moejs.Runtime) {
		if i.playlistBuilder.IsUndefined() {
			done <- result{}
			return
		}
		v, e := rt.CallFunction(i.playlistBuilder, moejs.Undefined(), moejs.Int(int64(index)))
		if e != nil {
			done <- result{err: e}
			return
		}
		out, e := rt.ToGo(v)
		done <- result{out, e}
	}) {
		return nil, errors.New("plugin closed")
	}
	timer := time.NewTimer(150 * time.Millisecond)
	defer timer.Stop()
	select {
	case <-timer.C:
		i.diagnose(DiagRecord{Source: "playlist", Level: "warn", Code: ERR_RUNTIME_TIMEOUT, Msg: "Playlist menu builder exceeded 150 ms"})
		return nil, nil
	case r := <-done:
		return r.value, r.err
	case <-i.closed:
		return nil, errors.New("plugin closed")
	}
}
