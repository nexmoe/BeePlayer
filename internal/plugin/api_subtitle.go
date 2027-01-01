package plugin

import (
	"context"
	"errors"
	"fmt"

	"github.com/MoeForge/moejs"
)

func (i *PluginInstance) subtitleAPI() map[string]any {
	return map[string]any{
		"CUSTOM_IMPLEMENTATION": "custom-implementation",
		"item": moejs.NativeFunc(func(_ *moejs.Realm, _ moejs.Value, a []moejs.Value) (moejs.Value, error) {
			script, err := moejs.CompileScript("<subtitle-item>", `(function(data,desc){return {data,desc}})`)
			if err != nil {
				return moejs.Undefined(), err
			}
			fn, err := i.rt.RunScript(script)
			if err != nil {
				return moejs.Undefined(), err
			}
			return i.rt.CallFunction(fn, moejs.Undefined(), moejs.Arg(a, 0), moejs.Arg(a, 1))
		}),
		"registerProvider": moejs.NativeFunc(func(_ *moejs.Realm, _ moejs.Value, a []moejs.Value) (moejs.Value, error) {
			if i.opts.Subtitle == nil {
				return moejs.Undefined(), errors.New("subtitle host unavailable")
			}
			id := moejs.Arg(a, 0).String()
			provider := moejs.Arg(a, 1)
			if id == "" || !provider.IsObject() {
				return moejs.Undefined(), errors.New("invalid subtitle provider")
			}
			if _, exists := i.subtitleProviders[id]; exists {
				return moejs.Undefined(), errors.New("subtitle provider already registered")
			}
			name := id
			for _, v := range i.opts.Manifest.SubProviders {
				if v["id"] == id && v["name"] != "" {
					name = v["name"]
					break
				}
			}
			version, _ := i.rt.Get(provider, "requestVersion")
			structured := version.String() == "2"
			fingerprint := ""
			if structured {
				value, _ := i.rt.Get(provider, "fingerprint")
				switch s := value.String(); s {
				case "opensubtitles", "shooter":
					fingerprint = s
				}
			}
			search := func(ctx context.Context, params map[string]any) (any, error) {
				result, err := i.callSubtitleWithContext(ctx, id, "search", params)
				if result == "custom-implementation" {
					return []any{}, err
				}
				return result, err
			}
			download := func(ctx context.Context, item any) ([]string, error) {
				v, e := i.callSubtitleWithContext(ctx, id, "download", item)
				if e != nil {
					return nil, e
				}
				a, ok := v.([]any)
				if !ok {
					return nil, errors.New("subtitle download must return an array")
				}
				result := make([]string, len(a))
				for n, x := range a {
					s, ok := x.(string)
					if !ok {
						return nil, errors.New("subtitle paths must be strings")
					}
					result[n] = s
				}
				return result, nil
			}
			i.subtitleProviders[id] = provider
			e := i.opts.Subtitle.RegisterProvider(SubtitleProvider{
				ID: id, Name: name, Structured: structured, Fingerprint: fingerprint,
				SearchContext: search, DownloadContext: download,
				Search:   func(params map[string]any) (any, error) { return search(context.Background(), params) },
				Download: func(item any) ([]string, error) { return download(context.Background(), item) },
			})
			if e != nil {
				delete(i.subtitleProviders, id)
				return moejs.Undefined(), e
			}
			i.subtitleRegistered = append(i.subtitleRegistered, id)
			return moejs.Undefined(), nil
		}),
	}
}
func (i *PluginInstance) callSubtitleWithContext(ctx context.Context, id, method string, params any) (any, error) {
	type response struct {
		value any
		err   error
	}
	done := make(chan response, 1)
	send := func(r response) {
		select {
		case done <- r:
		default:
		}
	}
	if !i.loop.RunOnLoop(func(rt *moejs.Runtime) {
		if err := ctx.Err(); err != nil {
			send(response{err: err})
			return
		}
		provider, ok := i.subtitleProviders[id]
		if !ok {
			send(response{err: errors.New("provider not found")})
			return
		}
		fn, e := rt.Get(provider, method)
		if e != nil {
			send(response{err: e})
			return
		}
		arg, e := rt.FromGo(params)
		if e != nil {
			send(response{err: e})
			return
		}
		v, e := rt.CallFunction(fn, provider, arg)
		if e != nil {
			send(response{err: e})
			return
		}
		if _, _, isPromise := moejs.PromiseResult(v); !isPromise {
			out, e := rt.ToGo(v)
			send(response{out, e})
			return
		}
		then, e := rt.Get(v, "then")
		if e != nil {
			send(response{err: e})
			return
		}
		resolve := rt.Function("resolve", 1, func(_ *moejs.Realm, _ moejs.Value, a []moejs.Value) (moejs.Value, error) {
			out, e := rt.ToGo(moejs.Arg(a, 0))
			send(response{out, e})
			return moejs.Undefined(), nil
		})
		reject := rt.Function("reject", 1, func(_ *moejs.Realm, _ moejs.Value, a []moejs.Value) (moejs.Value, error) {
			send(response{err: fmt.Errorf("subtitle search: %s", moejs.Arg(a, 0).String())})
			return moejs.Undefined(), nil
		})
		if _, e = rt.CallFunction(then, v, resolve, reject); e != nil {
			send(response{err: e})
		}
	}) {
		return nil, errors.New("plugin closed")
	}
	select {
	case result := <-done:
		return result.value, result.err
	case <-i.closed:
		return nil, errors.New("plugin closed")
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}
