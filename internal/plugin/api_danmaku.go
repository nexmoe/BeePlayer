package plugin

import (
	"context"
	"encoding/json"
	"errors"
)

type DanmakuProvider struct {
	ID, Name string
	Match    func(context.Context, map[string]any) (json.RawMessage, error)
	Fetch    func(context.Context, json.RawMessage) (json.RawMessage, error)
}

type DanmakuHost interface {
	RegisterProvider(DanmakuProvider) error
	UnregisterProvider(string) error
}

func (i *PluginInstance) registerDanmaku(object *extensionObject, id string) (func() error, error) {
	if i.opts.Danmaku == nil {
		return nil, errors.New("danmaku host unavailable")
	}
	name, err := object.text("name")
	if err != nil {
		return nil, err
	}
	for _, method := range []string{"match", "fetch"} {
		if err := object.method(method, false); err != nil {
			return nil, err
		}
	}
	p := DanmakuProvider{ID: id, Name: name,
		Match: func(ctx context.Context, query map[string]any) (json.RawMessage, error) {
			var out json.RawMessage
			err := object.call(ctx, "match", query, &out)
			return out, err
		},
		Fetch: func(ctx context.Context, match json.RawMessage) (json.RawMessage, error) {
			var out json.RawMessage
			err := object.call(ctx, "fetch", match, &out)
			return out, err
		},
	}
	if err := i.opts.Danmaku.RegisterProvider(p); err != nil {
		return nil, err
	}
	return func() error { return i.opts.Danmaku.UnregisterProvider(id) }, nil
}
