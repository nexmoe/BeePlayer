package plugin

import (
	"context"
	"errors"
)

// ExecutableTool is a host-provided companion for an installed plugin. There
// is deliberately no JS API to run programs or supply a download URL here.
type ExecutableTool interface {
	Status(ctx context.Context, probe bool) ToolStatus
	Update(ctx context.Context, progress func(int64, int64)) error
}

type ToolStatus struct {
	Path, Version string
	Conflict      bool
}

type ResolverOptions struct {
	Enabled                bool
	SearchPath, RawOptions string
}

type ResolvedStream struct {
	URL, Title, Artist, Thumbnail, UserAgent, Referrer string
}

type StreamResolver interface {
	Options() ResolverOptions
	Resolve(context.Context, string) (ResolvedStream, error)
}

// CallExport calls a global plugin's published API on its own event loop.
func (i *PluginInstance) CallExport(ctx context.Context, name string, out any, args ...any) error {
	api := i.apiExports.Load()
	if api == nil {
		return errors.New("plugin API unavailable")
	}
	return api.object.call(ctx, name, args, out)
}

// Context is canceled when this generation of the plugin stops.
func (i *PluginInstance) Context() context.Context { return i.ctx }
