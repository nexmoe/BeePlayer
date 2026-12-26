package app

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"strings"

	"github.com/nexmoe/BeePlayer/internal/ai"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/library"
	"github.com/nexmoe/BeePlayer/internal/plugin"
	"github.com/nexmoe/BeePlayer/internal/pluginui"
	"github.com/nexmoe/BeePlayer/internal/ui/welcome"
	"github.com/nexmoe/BeePlayer/internal/vfs"
)

// The runtime supplies the plugin:<identifier>: prefix and also redacts JS
// values before invoking this host. Native source forms use the same store.
func (h *pluginHostsV2) registerSecret(key string, v []byte) {
	id, _, ok := strings.Cut(strings.TrimPrefix(key, "plugin:"), ":")
	if ok && id != "" {
		h.a.Plugins.RegisterSecret(id, string(v))
	}
}

func (h *pluginHostsV2) Get(key string) ([]byte, error) {
	v, e := h.a.Secrets.Get(key)
	if e == nil {
		h.registerSecret(key, v)
	}
	return v, e
}

func (h *pluginHostsV2) Set(key string, v []byte) error {
	h.registerSecret(key, v)
	return h.a.Secrets.Set(key, v)
}

func (h *pluginHostsV2) Delete(key string) error { return h.a.Secrets.Delete(key) }

func (h *pluginHostsV2) Agent(_ context.Context, c plugin.HostCall) (plugin.HostResult, error) {
	m := object(arg(c, 0))
	key := str(m["name"])
	for _, b := range h.list("", "tool") {
		if b.key == key && b.call.PluginID != c.PluginID {
			return result(nil, fs.ErrExist)
		}
	}
	return h.bind(c, "tool", key, c.Callbacks["0.execute"], m)
}

// PluginAgentTools snapshots the current tools for the next agent request.
// The runtime wraps execute with ApproveTool for every non-read-only tool.
func (a *Application) PluginAgentTools() *ai.ToolSet {
	tools := ai.NewToolSet()
	for _, b := range a.pluginHosts.list("", "tool") {
		spec := object(b.data)
		tools.Add(b.key, &ai.Tool{Description: str(spec["description"]), InputSchema: ai.JSONSchema(spec["parameters"]), Execute: func(input any, opt ai.ToolExecutionOptions) (any, error) {
			ctx := opt.Ctx
			if ctx == nil {
				ctx = a.pluginHosts.ctx
			}
			return b.invoke(ctx, input)
		}})
	}
	return tools
}

func (a *Application) PluginAgentSkills() map[string][]plugin.Contribution {
	out := map[string][]plugin.Contribution{}
	for _, b := range a.pluginHosts.list("", "skill") {
		out[b.call.PluginID] = append(out[b.call.PluginID], b.data.(plugin.Contribution))
	}
	return out
}

func (a *Application) ReadPluginSkill(id, name string) (string, error) {
	for _, b := range a.pluginHosts.list(id, "skill") {
		if b.key == name {
			v, e := a.pluginHosts.asset(id, b.data.(plugin.Contribution).Path)
			return string(v), e
		}
	}
	return "", fs.ErrNotExist
}

func (h *pluginHostsV2) ApproveTool(ctx context.Context, id, name string, input any) error {
	if e := ctx.Err(); e != nil {
		return e
	}
	u := pluginUtilityHost{h.a}
	ok, e := u.Ask(i18n.T("plugin.agent.approve"), id+"\n"+name)
	if e != nil {
		return e
	}
	if !ok {
		return errors.New("ERR_PERMISSION_MISSING: write tool was not approved")
	}
	return ctx.Err()
}

func (h *pluginHostsV2) ExtMan(_ context.Context, c plugin.HostCall) (plugin.HostResult, error) {
	// Expose only operations implemented by the extension manager. No shell
	// command or executable path is ever accepted from the plugin.
	m, e := h.a.extensionManager()
	if e != nil {
		return result(nil, e)
	}
	installed, e := m.Installed(str(arg(c, 0)))
	method := str(arg(c, 1))
	if method == "isInstalled" {
		return result(e == nil, nil)
	}
	if e != nil {
		return result(nil, e)
	}
	switch method {
	case "", "installed", "info", "getInfo":
		return result(installed.Descriptor, nil)
	case "version", "getVersion":
		return result(installed.Descriptor.Version, nil)
	}
	return result(nil, fmt.Errorf("unsupported extension method %q", method))
}

func (h *pluginHostsV2) Library(ctx context.Context, c plugin.HostCall) (plugin.HostResult, error) {
	m := object(arg(c, 0))
	key := cmp.Or(str(arg(c, 0)), str(m["id"]))
	switch c.Method {
	case "library.registerDetailSection":
		if key == "" {
			return result(nil, fs.ErrInvalid)
		}
		surface := object(m["surface"])
		section := welcome.DetailSection{ID: key, PluginID: c.PluginID, Title: str(m["title"]), SurfaceID: cmp.Or(str(m["surfaceId"]), str(surface["id"]), str(m["surface"]), key), Entry: cmp.Or(str(surface["entry"]), str(m["entry"])), Mode: cmp.Or(str(surface["mode"]), str(m["mode"]))}
		if section.Mode == "" {
			section.Mode = string(pluginui.SurfaceModeSDUI)
			if section.Entry != "" {
				section.Mode = string(pluginui.SurfaceModeWebView)
			}
		}
		release := h.register(&pluginBinding{kind: "detail", key: key, call: c, data: section}, h.a.media.changes.notify)
		h.a.media.changes.notify()
		return plugin.HostResult{Release: release}, nil
	case "library.registerCollection":
		if key == "" {
			return result(nil, fs.ErrInvalid)
		}
		return plugin.HostResult{Release: h.register(&pluginBinding{kind: "collection", key: key, call: c, data: m}, h.a.media.changes.notify)}, nil
	case "library.listCollections":
		out := []any{}
		for _, b := range h.list("", "collection") {
			out = append(out, b.data)
		}
		return result(out, nil)
	case "library.onProgress", "library.onWatched", "library.onScanFinished":
		return h.bind(c, "event", c.Method, c.Callbacks["0"], nil)
	}
	ctx, done, e := h.a.mediaContext(ctx)
	if e != nil {
		return result(nil, e)
	}
	defer done()
	if c.Method == "library.getDetail" {
		return result(h.a.LibraryDB.GetMediaItem(ctx, key))
	}
	q := cmp.Or(str(arg(c, 0)), str(m["query"]), str(m["text"]))
	if q != "" {
		return result(h.a.Library.Search(ctx, q, 100))
	}
	return result(h.a.LibraryDB.ListMediaItems(ctx))
}

func (h *pluginHostsV2) Download(ctx context.Context, c plugin.HostCall) (plugin.HostResult, error) {
	ctx, done, e := h.a.mediaContext(ctx)
	if e != nil {
		return result(nil, e)
	}
	defer done()
	spec := object(arg(c, 0))
	id := cmp.Or(str(arg(c, 0)), str(spec["id"]))
	switch c.Method {
	case "downloads.onChange", "downloads.subscribe":
		b := welcomeDownloads{welcomeBridge{h.a}}
		return h.subscribe(c, b.Subscribe, func() (any, bool) { return b.ListTasks(), true })
	case "downloads.query", "downloads.list":
		if id != "" {
			return result(h.a.LibraryDB.GetDownload(ctx, id))
		}
		return result(h.a.LibraryDB.ListDownloads(ctx))
	case "downloads.enqueue":
		return result(h.a.EnqueueDownload(ctx, cmp.Or(str(spec["sourceId"]), id), cmp.Or(str(spec["path"]), str(arg(c, 1)))))
	case "downloads.pause":
		e = h.a.Downloads.Pause(ctx, id)
	case "downloads.resume":
		e = h.a.Downloads.Resume(ctx, id)
	case "downloads.cancel":
		e = h.a.Downloads.Cancel(ctx, id)
	default:
		e = fs.ErrInvalid
	}
	return result(nil, e)
}

func (h *pluginHostsV2) VFS(ctx context.Context, c plugin.HostCall) (plugin.HostResult, error) {
	spec := object(arg(c, 0))
	key := cmp.Or(str(arg(c, 0)), str(spec["id"]), c.PluginID)
	switch c.Method {
	case "vfs.list", "vfs.stat", "vfs.resolveStream", "vfs.login":
		b := h.find(c.PluginID, "source", key, c.Instance)
		if b == nil {
			return result(nil, fs.ErrNotExist)
		}
		fn := b.call.Callbacks["0."+strings.TrimPrefix(c.Method, "vfs.")]
		if fn == nil {
			return result(nil, fs.ErrInvalid)
		}
		// Synchronous invocation on this JS loop would deadlock. Providers are
		// called by the browser or another instance.
		if b.call.Instance == c.Instance {
			return result(nil, errors.New("cannot recursively invoke a provider on its own JS loop"))
		}
		return result(fn(ctx, arg(c, 1)))
	}
	schema := spec["configSchema"]
	if c.Method == "vfs.registerConfigSchema" {
		schema = arg(c, 0)
		if str(schema) != "" {
			schema = arg(c, 1)
		}
	}
	var offs []func()
	release := func() {
		for _, off := range offs {
			off()
		}
	}
	if schema != nil {
		s := welcome.PluginSourceSchema{Label: cmp.Or(str(spec["name"]), key)}
		if _, ok := schema.([]any); ok {
			schema = map[string]any{"fields": schema}
		}
		if e := decode(schema, &s); e != nil {
			return result(nil, e)
		}
		s.PluginID = c.PluginID
		offs = append(offs, h.register(&pluginBinding{kind: "sourceSchema", key: key, call: c, data: s}, nil))
	}
	if c.Method == "vfs.registerConfigSchema" {
		return plugin.HostResult{Release: release}, nil
	}
	if c.Instance != "global" {
		release()
		// A v2 entry without globalEntry runs once per player as well.
		if h.find(c.PluginID, "source", key, "global") != nil {
			return result(nil, nil)
		}
		return result(nil, errors.New("source providers must be global"))
	}
	for _, k := range []string{"0.list", "0.stat", "0.resolveStream"} {
		if c.Callbacks[k] == nil {
			release()
			return result(nil, fmt.Errorf("source requires %s", k))
		}
	}
	pl := h.managed(c.PluginID)
	if pl == nil {
		release()
		return result(nil, fs.ErrNotExist)
	}
	call := func(ctx context.Context, method, path string, dst any) error {
		v, e := c.Callbacks["0."+method](ctx, path)
		if e != nil {
			return e
		}
		return decode(v, dst)
	}
	opts := vfs.PluginSourceOptions{ID: key, Name: cmp.Or(str(spec["name"]), key), AllowsURL: pl.Manifest.AllowsNetwork,
		List: func(ctx context.Context, path string) ([]vfs.Entry, error) {
			var rows []vfs.Entry
			e := call(ctx, "list", path, &rows)
			return rows, e
		},
		Stat: func(ctx context.Context, path string) (vfs.Entry, error) {
			var row vfs.Entry
			e := call(ctx, "stat", path, &row)
			return row, e
		},
		ResolveStream: func(ctx context.Context, path string) (vfs.PluginStream, error) {
			var stream struct {
				URL     string
				Headers map[string]string
			}
			e := call(ctx, "resolveStream", path, &stream)
			headers := make(http.Header)
			for k, v := range stream.Headers {
				headers.Set(k, v)
			}
			return vfs.PluginStream{URL: stream.URL, Headers: headers}, e
		}}
	if c.Callbacks["0.getSubtitles"] != nil {
		opts.GetSubtitles = func(ctx context.Context, path string) ([]vfs.RemoteSubtitle, error) {
			var rows []vfs.RemoteSubtitle
			e := call(ctx, "getSubtitles", path, &rows)
			return rows, e
		}
	}
	p, e := vfs.NewPluginSource(opts)
	if e != nil {
		release()
		return result(nil, e)
	}
	host := sourceHost{h.a}
	if b := h.find(c.PluginID, "source", key, c.Instance); b != nil {
		h.a.media.sources.Replace(p)
	} else if e = host.Register(p); e != nil {
		release()
		_ = p.Close()
		return result(nil, e)
	}
	b := &pluginBinding{kind: "source", key: key, call: c, data: p}
	offs = append(offs, h.register(b, func() {
		if current, _ := h.a.media.sources.Get(key); current == p {
			if prev := h.find(c.PluginID, "source", key, c.Instance); prev != nil {
				h.a.media.sources.Replace(prev.data.(vfs.Provider))
			} else {
				host.Remove(key)
			}
		}
		_ = p.Close()
	}))
	return plugin.HostResult{Release: release}, nil
}

func (a *Application) configurePluginSource(ctx context.Context, cfg welcome.SourceConfig) (library.Source, error) {
	_ = a.Plugins.TriggerActivation("onSource:" + cfg.PluginID)
	for _, b := range a.pluginHosts.list(cfg.PluginID, "source") {
		p := b.data.(vfs.Provider)
		for _, schema := range a.pluginSourceSchemas() {
			if schema.PluginID == cfg.PluginID {
				for _, f := range schema.Fields {
					if f.Type == "secret" && cfg.PluginFields[f.Key] != "" {
						if e := a.pluginHosts.Set("plugin:"+cfg.PluginID+":source:"+f.Key, []byte(cfg.PluginFields[f.Key])); e != nil {
							return library.Source{}, e
						}
					}
				}
			}
		}
		if login := b.call.Callbacks["0.login"]; login != nil {
			if _, e := login(ctx, cfg.PluginFields); e != nil {
				return library.Source{}, e
			}
		}
		e := a.ensureProviderRow(ctx, p)
		return library.Source{ID: p.ID(), Kind: string(p.Kind()), Name: providerName(p)}, e
	}
	return library.Source{}, fs.ErrNotExist
}
