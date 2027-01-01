package plugin

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"regexp"
	"strings"

	"github.com/MoeForge/moejs"
	"github.com/MoeForge/moejs/engine"
	"github.com/MoeForge/moejs/eventloop"
	"github.com/nexmoe/BeePlayer/internal/vfs"
)

var extensionID = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]{0,127}$`)

type extensionObject struct {
	optionalPermission string
	registration       uint64
	instance           *PluginInstance
	object             moejs.Value
	methods            map[string]moejs.Value
	unregister         func() error
}

func (i *PluginInstance) beePlayerAPI() map[string]any {
	api := map[string]any{
		"apiVersion":       i.opts.Manifest.BeePlayerAPIVersion,
		"i18n":             i.i18nAPI(),
		"console":          i.consoleAPI(),
		"http":             i.httpAPI(),
		"global":           i.globalAPI(),
		"event":            i.eventAPI(),
		"core":             i.coreAPI(),
		"preferences":      i.preferencesAPI(),
		"file":             i.fileAPI(),
		"mpv":              i.mpvAPI(),
		"input":            i.inputAPI(),
		"playlist":         i.playlistAPI(),
		"menu":             i.menuAPI(),
		"subtitle":         i.subtitleAPI(),
		"utils":            i.utilsAPI(),
		"ws":               i.wsAPI(),
		"overlay":          i.webViewAPI("overlay", i.opts.Overlay, PermissionVideoOverlay),
		"sidebar":          i.webViewAPI("sidebar", i.opts.Sidebar, ""),
		"standaloneWindow": i.windowAPI(),
		"scraper":          map[string]any{"registerProvider": i.extensionRegistration(PermissionBeePlayerScraper, i.registerScraper)},
		"source":           map[string]any{"registerProvider": i.extensionRegistration(PermissionBeePlayerSource, i.registerSource)},
		"danmaku":          map[string]any{"registerProvider": i.extensionRegistration(PermissionBeePlayerDanmaku, i.registerDanmaku)},
		"library":          map[string]any{"registerDetailSection": i.extensionRegistration(PermissionBeePlayerLibrary, i.registerDetailSection)},
	}
	if i.opts.Manifest.BeePlayerAPIVersion == BeePlayerAPIVersionV2 {
		i.addV2(api)
	}
	return api
}

func (i *PluginInstance) extensionRegistration(permission string, register func(*extensionObject, string) (func() error, error)) moejs.NativeFunc {
	return func(_ *moejs.Realm, _ moejs.Value, args []moejs.Value) (moejs.Value, error) {
		if e := i.checkPermission(permission); e != nil {
			return moejs.Undefined(), e
		}
		if i.opts.Player != nil || i.opts.Label != "" {
			return moejs.Undefined(), errors.New("BeePlayer providers belong to the global plugin instance")
		}
		object := moejs.Arg(args, 0)
		if !object.IsObject() {
			return moejs.Undefined(), fs.ErrInvalid
		}
		p := &extensionObject{instance: i, object: object, methods: make(map[string]moejs.Value)}
		id, err := p.text("id")
		if err != nil || !extensionID.MatchString(id) {
			return moejs.Undefined(), fs.ErrInvalid
		}
		p.unregister, err = register(p, id)
		if err == nil {
			i.extensions = append(i.extensions, p)
		}
		return moejs.Undefined(), err
	}
}

func (p *extensionObject) text(property string) (string, error) {
	value, err := p.instance.rt.Get(p.object, property)
	if err != nil {
		return "", err
	}
	if !value.IsString() || value.String() == "" {
		return "", fmt.Errorf("%s must be a nonempty string", property)
	}
	return value.String(), nil
}

func (p *extensionObject) method(name string, optional bool) error {
	value, err := p.instance.rt.Get(p.object, name)
	if err != nil {
		return err
	}
	if optional && (value.IsNull() || value.IsUndefined()) {
		return nil
	}
	if !engine.IsCallable(value) {
		return fmt.Errorf("%s must be a function", name)
	}
	p.methods[name] = value
	return nil
}

func (p *extensionObject) call(ctx context.Context, method string, input, output any) error {
	return p.callArgs(ctx, method, []any{input}, output)
}

func (p *extensionObject) callArgs(ctx context.Context, method string, inputs []any, output any) error {
	i := p.instance
	ctx, cancel := context.WithTimeout(ctx, i.extensionTimeout)
	defer cancel()
	// Copy JS results on the loop. Publishing decoded Go values through the
	// channel keeps the caller's output untouched if cancellation wins.
	type result struct {
		data []byte
		err  error
	}
	results := make(chan result, 1)
	send := func(value result) {
		select {
		case results <- value:
		default:
		}
	}
	if !i.loop.RunOnLoop(func(rt *moejs.Runtime) {
		if err := ctx.Err(); err != nil {
			send(result{err: err})
			return
		}
		if p.registration != 0 && i.callbacks[p.registration] != p {
			send(result{err: fs.ErrClosed})
			return
		}
		if p.optionalPermission != "" && !i.hasPermission(p.optionalPermission) {
			send(result{err: fmt.Errorf("%s: %s", ERR_PERMISSION_MISSING, p.optionalPermission)})
			return
		}
		fn, ok := p.methods[method]
		if !ok {
			send(result{err: fs.ErrNotExist})
			return
		}
		jsArgs := make([]moejs.Value, len(inputs))
		for idx, in := range inputs {
			arg, err := rt.FromGo(in)
			if err != nil {
				send(result{err: err})
				return
			}
			jsArgs[idx] = arg
		}
		if len(inputs) > 0 {
			if data, ok := inputs[0].(map[string]any); ok {
				if trace, ok := data["traceId"].(string); ok {
					prev := i.traceID.Swap(&trace)
					defer i.traceID.Store(prev)
				}
			}
		}
		value, err := i.invokeCallback(consumeUserGesture(ctx), fn, p.object, jsArgs...)
		if err != nil {
			i.runtimeError(err)
			if errors.Is(err, eventloop.ErrTaskTimeout) || errors.Is(err, moejs.ErrMemoryLimit) {
				send(result{err: err})
				return
			}
			if reason := i.cleanCallbackError(err.Error()); reason != "" {
				send(result{err: errors.New(reason)})
				return
			}
			send(result{err: fmt.Errorf("plugin callback %s failed", callbackDisplayName(method))})
			return
		}
		resolve := func(value moejs.Value) {
			if ctx.Err() != nil {
				return
			}
			decoded, err := rt.ToGo(value)
			if err != nil {
				send(result{err: errors.New("invalid plugin result")})
				return
			}
			data, err := json.Marshal(decoded)
			if err != nil {
				err = errors.New("invalid plugin result")
			}
			send(result{data: data, err: err})
		}
		if _, _, promise := moejs.PromiseResult(value); !promise {
			resolve(value)
			return
		}
		then, err := rt.Get(value, "then")
		if err != nil {
			send(result{err: errors.New("invalid plugin promise")})
			return
		}
		okHandler := rt.Function("resolve", 1, func(_ *moejs.Realm, _ moejs.Value, args []moejs.Value) (moejs.Value, error) {
			resolve(moejs.Arg(args, 0))
			return moejs.Undefined(), nil
		})
		errHandler := rt.Function("reject", 1, func(_ *moejs.Realm, _ moejs.Value, args []moejs.Value) (moejs.Value, error) {
			value := moejs.Arg(args, 0)
			reason := i.cleanCallbackError(callbackReason(rt, value))
			if reason == "" {
				reason = fmt.Sprintf("plugin callback %s rejected", callbackDisplayName(method))
			}
			err := errors.New(reason)
			if callbackDisplayName(method) == "getCatalogDetail" && value.IsObject() {
				// The public message may omit the cause. Read only recognized
				// diagnostic codes, including non-enumerable Error properties.
				if code, e := rt.Get(value, "diagReason"); e == nil && code.IsString() {
					switch code.String() {
					case "timeout":
						err = fmt.Errorf("%s: %w", reason, context.DeadlineExceeded)
					case "network":
						err = fmt.Errorf("%s: %w", reason, vfs.ErrCatalogNetwork)
					case "not found", "HTTP 404":
						err = fmt.Errorf("%s: %w", reason, fs.ErrNotExist)
					case "invalid JSON", "no list":
						err = fmt.Errorf("%s: %w", reason, fs.ErrInvalid)
					}
				}
			}
			send(result{err: err})
			return moejs.Undefined(), nil
		})
		if _, err := rt.CallFunction(then, value, okHandler, errHandler); err != nil {
			send(result{err: errors.New("invalid plugin promise")})
		}
	}) {
		return fs.ErrClosed
	}
	select {
	case result := <-results:
		if result.err != nil {
			return result.err
		}
		if err := json.Unmarshal(result.data, output); err != nil {
			return fmt.Errorf("invalid result for plugin callback %s: %w", callbackDisplayName(method), fs.ErrInvalid)
		}
		return nil
	case <-ctx.Done():
		return ctx.Err()
	case <-i.closed:
		return fs.ErrClosed
	}
}

func callbackDisplayName(method string) string {
	prefix, rest, ok := strings.Cut(method, ".")
	if !ok || prefix == "" || rest == "" {
		return method
	}
	for i := 0; i < len(prefix); i++ {
		if prefix[i] < '0' || prefix[i] > '9' {
			return method
		}
	}
	return rest
}

func callbackReason(rt *moejs.Runtime, value moejs.Value) string {
	if value.IsUndefined() || value.IsNull() {
		return ""
	}
	if value.IsString() {
		return value.String()
	}
	if value.IsObject() {
		if msg, err := rt.Get(value, "message"); err == nil && msg.IsString() && strings.TrimSpace(msg.String()) != "" {
			return msg.String()
		}
		if text := value.String(); text != "[object Object]" {
			return text
		}
		return ""
	}
	return value.String()
}

func (i *PluginInstance) cleanCallbackError(raw string) string {
	line := ""
	for _, part := range strings.Split(raw, "\n") {
		if trimmed := strings.TrimSpace(part); trimmed != "" {
			line = trimmed
			break
		}
	}
	if line == "" {
		return ""
	}
	if trimmed, ok := strings.CutPrefix(line, "Error:"); ok {
		if trimmed = strings.TrimSpace(trimmed); trimmed != "" {
			line = trimmed
		}
	}
	line = i.opts.Diag.clean(i.opts.Manifest.Identifier, line)
	line = strings.Join(strings.Fields(line), " ")
	const maxRunes = 200
	if runes := []rune(line); len(runes) > maxRunes {
		line = string(runes[:maxRunes]) + "…"
	}
	return line
}
