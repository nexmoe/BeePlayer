package plugin

import (
	"context"
	"errors"
	"io/fs"
	"net/http"

	"github.com/nexmoe/BeePlayer/internal/vfs"
)

type SourceHost interface {
	Register(vfs.Provider) error
	Remove(string) vfs.Provider
}

func (i *PluginInstance) registerSource(object *extensionObject, id string) (func() error, error) {
	if i.opts.Source == nil {
		return nil, errors.New("source host unavailable")
	}
	name, err := object.text("name")
	if err != nil {
		return nil, err
	}
	for _, method := range []string{"list", "stat", "resolveStream", "getSubtitles"} {
		if err := object.method(method, method == "getSubtitles"); err != nil {
			return nil, err
		}
	}
	opts := vfs.PluginSourceOptions{
		ID: id, Name: name, AllowsURL: i.opts.Manifest.AllowsNetwork,
		List: func(ctx context.Context, path string) ([]vfs.Entry, error) {
			var out []vfs.Entry
			err := object.call(ctx, "list", path, &out)
			return out, err
		},
		Stat: func(ctx context.Context, path string) (vfs.Entry, error) {
			var out *vfs.Entry
			if err := object.call(ctx, "stat", path, &out); err != nil {
				return vfs.Entry{}, err
			}
			if out == nil {
				return vfs.Entry{}, fs.ErrNotExist
			}
			return *out, nil
		},
		ResolveStream: func(ctx context.Context, path string) (vfs.PluginStream, error) {
			var out struct {
				URL     string            `json:"url"`
				Headers map[string]string `json:"headers"`
			}
			if err := object.call(ctx, "resolveStream", path, &out); err != nil {
				return vfs.PluginStream{}, err
			}
			headers := make(http.Header, len(out.Headers))
			for k, v := range out.Headers {
				headers.Add(k, v)
			}
			return vfs.PluginStream{URL: out.URL, Headers: headers}, nil
		},
	}
	if _, ok := object.methods["getSubtitles"]; ok {
		opts.GetSubtitles = func(ctx context.Context, path string) ([]vfs.RemoteSubtitle, error) {
			var out []vfs.RemoteSubtitle
			err := object.call(ctx, "getSubtitles", path, &out)
			return out, err
		}
	}
	p, err := vfs.NewPluginSource(opts)
	if err != nil {
		return nil, err
	}
	if err := i.opts.Source.Register(p); err != nil {
		p.Close()
		return nil, err
	}
	return func() error {
		if p := i.opts.Source.Remove(id); p != nil {
			return p.Close()
		}
		return nil
	}, nil
}
