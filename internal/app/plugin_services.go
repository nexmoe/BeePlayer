package app

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"net/http"
	"net/url"
	"strings"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"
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
	desc, e := h.a.extensionDescriptor(str(arg(c, 0)))
	method := str(arg(c, 1))
	if method == "isInstalled" {
		return result(e == nil, nil)
	}
	if e != nil {
		return result(nil, e)
	}
	switch method {
	case "", "installed", "info", "getInfo":
		return result(desc, nil)
	case "version", "getVersion":
		return result(desc.Version, nil)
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

var sourceRevision atomic.Uint64

type pluginInstance struct {
	fields   map[string]string
	revision uint64
}

type pluginSourceMeta struct {
	revision      uint64
	singleton     *atomic.Pointer[pluginInstance]
	library       vfs.PluginLibrarySchema
	provider      *vfs.PluginSource
	pluginID      string
	key           string
	name          string
	multiInstance bool
	scanEnabled   bool
	scrape        *bool
	hosts         *pluginHostsV2
	call          plugin.HostCall
}

type pluginStreamPayload struct {
	SourceLabel     string                `json:"sourceLabel"`
	SourceGroup     string                `json:"sourceGroup"`
	Language        string                `json:"language"`
	Alternatives    []pluginStreamPayload `json:"alternatives"`
	URL             string                `json:"url"`
	Headers         map[string]string     `json:"headers"`
	Direct          bool                  `json:"direct"`
	Format          string                `json:"format"`
	PreserveReferer bool                  `json:"preserveReferer"`
	AdFilter        *vfs.HLSAdFilter      `json:"adFilter"`
	ExpiresAt       int64                 `json:"expiresAt"`
	Variants        []struct {
		Label      string            `json:"label"`
		URL        string            `json:"url"`
		Headers    map[string]string `json:"headers"`
		Bandwidth  int64             `json:"bandwidth"`
		Resolution string            `json:"resolution"`
	} `json:"variants"`
}

func decodePluginStreamPayload(v any) (vfs.PluginStream, error) {
	var raw pluginStreamPayload
	if err := decode(v, &raw); err != nil {
		return vfs.PluginStream{}, err
	}
	out := raw.stream()
	for _, alt := range raw.Alternatives {
		out.Alternatives = append(out.Alternatives, alt.stream())
	}
	return out, nil
}

func (raw pluginStreamPayload) stream() vfs.PluginStream {
	toHeader := func(m map[string]string) http.Header {
		if len(m) == 0 {
			return nil
		}
		h := make(http.Header, len(m))
		for k, val := range m {
			h.Set(k, val)
		}
		return h
	}
	out := vfs.PluginStream{SourceLabel: raw.SourceLabel, SourceGroup: raw.SourceGroup, Language: raw.Language,
		URL:             raw.URL,
		Headers:         toHeader(raw.Headers),
		Direct:          raw.Direct,
		Format:          raw.Format,
		PreserveReferer: raw.PreserveReferer,
		AdFilter:        raw.AdFilter,
		ExpiresAt:       raw.ExpiresAt,
	}
	if len(raw.Variants) > 0 {
		out.Variants = make([]vfs.PluginStreamVariant, 0, len(raw.Variants))
		for _, rv := range raw.Variants {
			out.Variants = append(out.Variants, vfs.PluginStreamVariant{
				Label:      rv.Label,
				URL:        rv.URL,
				Headers:    toHeader(rv.Headers),
				Bandwidth:  rv.Bandwidth,
				Resolution: rv.Resolution,
			})
		}
	}
	return out
}

func buildPluginVFSProvider(sourceID, name string, fields map[string]string, meta pluginSourceMeta) (*vfs.PluginSource, error) {
	// An instance retains its configuration across reloads, never the JS callbacks
	// of a retired generation. During staging the old binding is still first.
	hosts, pluginID, key := meta.hosts, meta.pluginID, meta.key
	current := func() (pluginSourceMeta, error) {
		for _, b := range hosts.list(pluginID, "source") {
			if b.key == key {
				return b.data.(pluginSourceMeta), nil
			}
		}
		return pluginSourceMeta{}, fs.ErrClosed
	}
	instance := &pluginInstance{fields: maps.Clone(fields), revision: sourceRevision.Add(1)}
	if instance.fields == nil {
		instance.fields = map[string]string{}
	}
	configured := func() *pluginInstance {
		if !meta.multiInstance && fields == nil && meta.singleton != nil {
			if saved := meta.singleton.Load(); saved != nil {
				return saved
			}
		}
		return instance
	}
	makeContext := func() map[string]any {
		return map[string]any{
			"sourceId": sourceID,
			"preview":  strings.HasPrefix(sourceID, "preview-"),
			"config":   configured().fields,
		}
	}
	invoke := func(ctx context.Context, method string, arg any) (any, error) {
		active, err := current()
		if err != nil {
			return nil, err
		}
		instanceCtx := makeContext()
		withConfig := fields != nil || active.multiInstance || active.library.Catalog != nil
		fn := active.call.Callbacks["0."+method]
		if fn == nil && method == "listForScan" && active.library.Catalog == nil {
			fn = active.call.Callbacks["0.list"]
		}
		if fn == nil {
			switch method {
			case "getMetadata":
				return nil, nil
			case "getSubtitles", "search":
				return []any{}, nil
			}
			return nil, fs.ErrInvalid
		}
		if method == "resolveStream" {
			site, _ := ctx.Value(playbackSourceKey{}).(string)
			if site = cmp.Or(vfs.DownloadRoute(ctx), site); site != "" {
				if active.library.PlaybackSourceFilter == "" {
					return nil, fs.ErrInvalid
				}
				request := maps.Clone(instanceCtx)
				request["playbackSource"] = site
				return fn(ctx, arg, request)
			}
			if alternatives, _ := ctx.Value(playbackAlternativesKey{}).(bool); alternatives && withConfig {
				request := maps.Clone(instanceCtx)
				request["playbackAlternatives"] = true
				return fn(ctx, arg, request)
			}
		}
		if withConfig {
			return fn(ctx, arg, instanceCtx)
		}
		return fn(ctx, arg)
	}
	classify := func(rows []vfs.Entry) error {
		active, err := current()
		if err != nil {
			return err
		}
		for n := range rows {
			rows[n].Classification = active.library.Classify(pluginID, key, active.name, rows[n])
			if rows[n].Scrape == nil {
				rows[n].Scrape = active.scrape
			}
		}
		return nil
	}
	list := func(method string) func(context.Context, string) ([]vfs.Entry, error) {
		return func(ctx context.Context, path string) ([]vfs.Entry, error) {
			v, err := invoke(ctx, method, path)
			if err != nil {
				return nil, err
			}
			var rows []vfs.Entry
			if err := decode(v, &rows); err != nil {
				return nil, err
			}
			return rows, classify(rows)
		}
	}
	catalogCall := func(ctx context.Context, method string, req, out any) error {
		var params map[string]any
		if err := decode(req, &params); err != nil {
			return err
		}
		v, err := invoke(ctx, method, params)
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			// Only forward a known cause. The callback's message may contain
			// upstream URLs, credentials or a response body.
			for _, cause := range []error{context.DeadlineExceeded, vfs.ErrCatalogNetwork, fs.ErrNotExist, fs.ErrClosed, fs.ErrInvalid} {
				if errors.Is(err, cause) {
					return cause
				}
			}
			return errors.New("catalog provider request failed")
		}
		data, err := json.Marshal(v)
		if err != nil || len(data) > 4<<20 || json.Unmarshal(data, out) != nil {
			return fs.ErrInvalid
		}
		return nil
	}
	opts := vfs.PluginSourceOptions{
		ScanAllowed: func() bool {
			active, err := current()
			return err == nil && (active.library.Catalog == nil || active.call.Callbacks["0.listForScan"] != nil)
		},
		CatalogCapabilities: func() (vfs.CatalogCapabilities, bool) {
			active, err := current()
			if err != nil || active.library.Catalog == nil && active.library.Layout == nil || active.library.MigrationNotice(configured().fields) != "" {
				return vfs.CatalogCapabilities{}, false
			}
			return vfs.CatalogCapabilities{Provider: url.PathEscape(pluginID) + "/" + url.PathEscape(key), Schema: active.library, Browse: active.call.Callbacks["0.queryCatalog"] != nil, Search: active.call.Callbacks["0.searchCatalog"] != nil, Revision: max(active.revision, configured().revision)}, true
		},
		QueryCatalog: func(ctx context.Context, r vfs.CatalogQueryRequest) (p vfs.CatalogPage, err error) {
			err = catalogCall(ctx, "queryCatalog", r, &p)
			return
		},
		SearchCatalog: func(ctx context.Context, r vfs.CatalogSearchRequest) (p vfs.CatalogPage, err error) {
			err = catalogCall(ctx, "searchCatalog", r, &p)
			return
		},
		GetCatalogDetail: func(ctx context.Context, r vfs.CatalogDetailRequest) (d vfs.CatalogDetail, err error) {
			err = catalogCall(ctx, "getCatalogDetail", r, &d)
			return
		},
		ArtworkAsset: func(name string) string { return hosts.a.pluginArtworkKey(pluginID, name) },
		ID:           sourceID,
		Name:         cmp.Or(name, meta.name, sourceID),
		AllowsURL: func(raw string) bool {
			active, err := current()
			return err == nil && active.call.AllowsNetwork != nil && active.call.AllowsNetwork(raw)
		},
		HasMetadata: func() bool {
			active, err := current()
			return err == nil && active.call.Callbacks["0.getMetadata"] != nil
		},
		GetMetadata: func(ctx context.Context, path string) (vfs.PluginMetadata, error) {
			v, e := invoke(ctx, "getMetadata", path)
			if e != nil || v == nil {
				return vfs.PluginMetadata{}, e
			}
			var out vfs.PluginMetadata
			e = decode(v, &out)
			return out, e
		},
		List:        list("list"),
		ListForScan: list("listForScan"),
		Stat: func(ctx context.Context, path string) (vfs.Entry, error) {
			v, e := invoke(ctx, "stat", path)
			if e != nil {
				return vfs.Entry{}, e
			}
			if v == nil {
				return vfs.Entry{}, fs.ErrNotExist
			}
			var row vfs.Entry
			if err := decode(v, &row); err != nil {
				return row, err
			}
			active, err := current()
			if err == nil {
				row.Classification = active.library.Classify(pluginID, key, active.name, row)
			}
			return row, err
		},
		ResolveStream: func(ctx context.Context, path string) (vfs.PluginStream, error) {
			v, e := invoke(ctx, "resolveStream", path)
			if e != nil {
				return vfs.PluginStream{}, e
			}
			return decodePluginStreamPayload(v)
		},
	}
	opts.GetSubtitles = func(ctx context.Context, path string) ([]vfs.RemoteSubtitle, error) {
		v, e := invoke(ctx, "getSubtitles", path)
		if e != nil {
			return nil, e
		}
		var rows []vfs.RemoteSubtitle
		return rows, decode(v, &rows)
	}
	opts.Search = func(ctx context.Context, query string) ([]vfs.Entry, error) {
		v, e := invoke(ctx, "search", query)
		if e != nil {
			return nil, e
		}
		var rows []vfs.Entry
		if err := decode(v, &rows); err != nil {
			return nil, err
		}
		return rows, classify(rows)
	}
	return vfs.NewPluginSource(opts)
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
	refreshSourceChoices := func() {
		h.onUI(func() {
			if w := h.a.WelcomeWindow; w != nil {
				w.RefreshPluginLayout()
			}
		})
	}
	var offs []func()
	release := func() {
		for _, off := range offs {
			off()
		}
		refreshSourceChoices()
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
		s.ProviderKey = key
		offs = append(offs, h.register(&pluginBinding{kind: "sourceSchema", key: key, call: c, data: s}, nil))
	}
	if c.Method == "vfs.registerConfigSchema" {
		refreshSourceChoices()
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
	if c.AllowsNetwork == nil {
		release()
		return result(nil, fs.ErrNotExist)
	}
	multiInstance, _ := spec["multiInstance"].(bool)
	scanEnabled := true
	if sv, ok := spec["scan"].(bool); ok {
		scanEnabled = sv
	}
	meta := pluginSourceMeta{
		revision:      sourceRevision.Add(1),
		singleton:     new(atomic.Pointer[pluginInstance]),
		pluginID:      c.PluginID,
		key:           key,
		name:          cmp.Or(str(spec["name"]), key),
		multiInstance: multiInstance,
		scanEnabled:   scanEnabled,
		hosts:         h,
		call:          c,
	}
	if raw, ok := spec["library"]; ok {
		if err := decode(raw, &meta.library); err != nil {
			release()
			return result(nil, fmt.Errorf("invalid source library: %w", err))
		}
		if err := meta.library.Validate(); err != nil {
			release()
			return result(nil, err)
		}
	}
	if c := meta.library.Catalog; c != nil && c.HomeOnly && (multiInstance || schema != nil) {
		release()
		return result(nil, errors.New("home-only catalogs register once without subscription settings"))
	}
	if err := meta.library.ValidateCatalogBinding(scanEnabled, c.Callbacks["0.listForScan"] != nil, c.Callbacks["0.queryCatalog"] != nil, c.Callbacks["0.searchCatalog"] != nil, c.Callbacks["0.getCatalogDetail"] != nil, c.HasPermission); err != nil {
		release()
		return result(nil, err)
	}
	if prev := h.find(c.PluginID, "source", key, c.Instance); prev != nil {
		meta.singleton = prev.data.(pluginSourceMeta).singleton
	}
	if raw, ok := spec["scrape"]; ok {
		scrape, valid := raw.(bool)
		if !valid {
			release()
			return result(nil, errors.New("scrape must be a boolean"))
		}
		meta.scrape = &scrape
	}
	p, e := buildPluginVFSProvider(key, meta.name, nil, meta)
	if e != nil {
		release()
		return result(nil, e)
	}
	meta.provider = p
	host := sourceHost{h.a}
	if !multiInstance {
		if b := h.find(c.PluginID, "source", key, c.Instance); b != nil {
			h.a.media.sources.Replace(p)
		} else if e = host.Register(p); e != nil {
			release()
			_ = p.Close()
			return result(nil, e)
		}
	}
	b := &pluginBinding{kind: "source", key: key, call: c, data: meta}
	offs = append(offs, h.register(b, func() {
		defer h.a.media.changes.notify()
		h.a.media.catalog.invalidateProvider(url.PathEscape(c.PluginID) + "/" + url.PathEscape(key))
		if !multiInstance {
			if current, _ := h.a.media.sources.Get(key); current == p {
				if prev := h.find(c.PluginID, "source", key, c.Instance); prev != nil {
					if pm, ok := prev.data.(pluginSourceMeta); ok && pm.provider != nil {
						h.a.media.sources.Replace(pm.provider)
					}
				} else {
					host.Remove(key)
				}
			}
		}
		_ = p.Close()
	}))
	refreshSourceChoices()
	return plugin.HostResult{Release: release}, nil
}

func (a *Application) sourceBinding(cfg welcome.SourceConfig) (pluginSourceMeta, error) {
	bindings := a.pluginHosts.list(cfg.PluginID, "source")
	if len(bindings) == 0 {
		return pluginSourceMeta{}, fs.ErrNotExist
	}
	if cfg.ProviderKey == "" && len(bindings) != 1 {
		return pluginSourceMeta{}, errors.New("choose a source provider before continuing")
	}
	for _, b := range bindings {
		if cfg.ProviderKey == "" || cfg.ProviderKey == b.key {
			return b.data.(pluginSourceMeta), nil
		}
	}
	return pluginSourceMeta{}, fs.ErrNotExist
}

func (a *Application) pluginSecretFieldKeys(pluginID, key string) map[string]bool {
	out := make(map[string]bool)
	for _, schema := range a.pluginSourceSchemas() {
		if schema.PluginID == pluginID && (schema.ProviderKey == "" || schema.ProviderKey == key) {
			for _, f := range schema.Fields {
				if strings.EqualFold(f.Type, "secret") {
					out[f.Key] = true
				}
			}
		}
	}
	return out
}

func (a *Application) configurePluginSource(ctx context.Context, id string, cfg welcome.SourceConfig) (library.Source, error) {
	if _, err := a.sourceBinding(cfg); errors.Is(err, fs.ErrNotExist) {
		if id == "" {
			if p := a.sourcePlugin(cfg.PluginID); p == nil || !p.Available() {
				return library.Source{}, errors.New(i18n.T("welcome.sources.pluginUnavailable"))
			}
		}
		if _, err := a.prepareSourcePlugin(ctx, cfg.PluginID); err != nil {
			return library.Source{}, err
		}
	}
	meta, err := a.sourceBinding(cfg)
	if err != nil {
		return library.Source{}, err
	}
	if c := meta.library.Catalog; c != nil && c.HomeOnly {
		return library.Source{}, fs.ErrInvalid
	}
	isNew := id == ""
	var old library.Source
	if !isNew {
		var err error
		old, err = a.LibraryDB.GetSource(ctx, id)
		if err != nil {
			return old, err
		}
	}

	instanceID := id
	if isNew {
		if meta.multiInstance {
			instanceID = mediaID()
		} else {
			instanceID = meta.provider.ID()
		}
	}

	// Merge persisted secret fields when editing with blank secret inputs.
	if !isNew {
		before, e := sourceSettings(old)
		if e != nil || before.PluginID != cfg.PluginID || before.ProviderKey != "" && before.ProviderKey != meta.key {
			return library.Source{}, fs.ErrInvalid
		}
		if before.ProviderKey == "" {
			if _, e = a.sourceBinding(before); e != nil {
				return library.Source{}, e
			}
		}
		// Preserve removed legacy options (e.g. the subscription mode) for compatibility.
		current := map[string]bool{}
		for _, schema := range a.pluginSourceSchemas() {
			if schema.PluginID == cfg.PluginID && (schema.ProviderKey == meta.key || schema.ProviderKey == "") {
				for _, field := range schema.Fields {
					current[field.Key] = true
				}
			}
		}
		fields := make(map[string]string)
		for k, v := range before.PluginFields {
			if !current[k] {
				fields[k] = v
			}
		}
		maps.Copy(fields, cfg.PluginFields)
		cfg.PluginFields = fields
	}
	secretKeys := a.pluginSecretFieldKeys(cfg.PluginID, meta.key)
	savedSecrets := make(map[string]string)
	if old.SecretRef != "" {
		if raw, err := a.Secrets.Get(old.SecretRef); err == nil {
			_ = json.Unmarshal(raw, &savedSecrets)
		}
	}
	mergedFields := make(map[string]string, len(cfg.PluginFields)+len(savedSecrets))
	publicFields := make(map[string]string, len(cfg.PluginFields))
	newSecrets := make(map[string]string, len(savedSecrets))
	maps.Copy(newSecrets, savedSecrets)

	for k, v := range cfg.PluginFields {
		if secretKeys[k] {
			if v != "" {
				newSecrets[k] = v
				// Preserve legacy single-instance secret key convention as well.
				if !meta.multiInstance && meta.library.Catalog == nil {
					if err := a.pluginHosts.Set("plugin:"+cfg.PluginID+":source:"+k, []byte(v)); err != nil {
						return library.Source{}, err
					}
				}
			}
		} else {
			publicFields[k] = v
			mergedFields[k] = v
		}
	}
	for k, v := range newSecrets {
		if v != "" {
			a.Plugins.RegisterSecret(cfg.PluginID, v)
			mergedFields[k] = v
		}
	}

	instanceCtx := map[string]any{
		"sourceId": instanceID,
		"config":   maps.Clone(mergedFields),
	}
	var scanOnSave bool
	if onCfg := meta.call.Callbacks["0.onConfigure"]; onCfg != nil {
		configured, err := onCfg(ctx, mergedFields, instanceCtx)
		if err != nil {
			return library.Source{}, err
		}
		scanOnSave, _ = object(configured)["scanOnSave"].(bool)
	} else if login := meta.call.Callbacks["0.login"]; login != nil {
		if _, err := login(ctx, mergedFields, instanceCtx); err != nil {
			return library.Source{}, err
		}
	}

	if scanOnSave && meta.library.Catalog != nil && meta.call.Callbacks["0.listForScan"] == nil {
		return library.Source{}, errors.New("catalog without listForScan cannot request a scan")
	}
	displayName := firstNonempty(strings.TrimSpace(cfg.Name), meta.name, instanceID)
	var provider *vfs.PluginSource
	if meta.multiInstance {
		var err error
		provider, err = buildPluginVFSProvider(instanceID, displayName, mergedFields, meta)
		if err != nil {
			return library.Source{}, err
		}
	} else {
		provider = meta.provider
	}

	persistedCfg := welcome.SourceConfig{
		Kind:         welcome.SourcePlugin,
		Name:         displayName,
		PluginID:     cfg.PluginID,
		ProviderKey:  meta.key,
		PluginFields: publicFields,
	}
	settingsJSON, err := json.Marshal(persistedCfg)
	if err != nil {
		if meta.multiInstance {
			_ = provider.Close()
		}
		return library.Source{}, err
	}

	secretRef := ""
	if len(newSecrets) > 0 {
		raw, _ := json.Marshal(newSecrets)
		secretRef = "vfs.source." + instanceID + "." + mediaID()
		if err := a.Secrets.Set(secretRef, raw); err != nil {
			if meta.multiInstance {
				_ = provider.Close()
			}
			return library.Source{}, err
		}
	}

	row := library.Source{
		ID:          instanceID,
		Kind:        string(vfs.SourcePlugin),
		Name:        displayName,
		Endpoint:    firstNonempty(publicFields["endpoint"], publicFields["url"], publicFields["host"]),
		ConfigJSON:  string(settingsJSON),
		SecretRef:   secretRef,
		ScanEnabled: meta.scanEnabled,
	}
	if err := a.LibraryDB.PutSource(ctx, row); err != nil {
		if meta.multiInstance {
			_ = provider.Close()
		}
		if secretRef != "" {
			_ = a.Secrets.Delete(secretRef)
		}
		return library.Source{}, err
	}

	m := &a.media
	m.sourceMu.Lock()
	if meta.multiInstance {
		if prev := m.sources.Replace(provider); prev != nil {
			mediaWarning("close replaced plugin source", prev.Close())
		}
	} else {
		meta.singleton.Store(&pluginInstance{fields: maps.Clone(mergedFields), revision: sourceRevision.Add(1)})
		if _, exists := m.sources.Get(provider.ID()); !exists {
			_ = m.sources.Register(provider)
		}
	}
	if old.SecretRef != "" && old.SecretRef != secretRef {
		mediaWarning("delete replaced plugin source credential", a.Secrets.Delete(old.SecretRef))
	}
	delete(m.sourceErrors, instanceID)
	m.liveSources[instanceID] = row
	m.sourceMu.Unlock()
	m.catalog.invalidate(instanceID)
	m.changes.notify()

	if scanOnSave || row.ScanEnabled {
		if scanCtx, done, serr := a.startMediaWork(); serr == nil {
			m.sourceMu.Lock()
			scan := m.beginSourceScan(instanceID)
			m.sourceMu.Unlock()
			go func() {
				defer done()
				_, err := a.runSourceScan(scanCtx, instanceID, scan)
				mediaWarning("scan plugin source", err)
			}()
		}
	}
	return row, nil
}

func (a *Application) deletePluginSource(ctx context.Context, row library.Source) {
	if a.pluginHosts == nil {
		return
	}
	cfg, err := sourceSettings(row)
	if err != nil || cfg.PluginID == "" {
		return
	}
	a.media.catalog.invalidate(row.ID)
	if meta, e := a.sourceBinding(cfg); e == nil {
		if onDel := meta.call.Callbacks["0.onDelete"]; onDel != nil {
			hookCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
			_, _ = onDel(hookCtx, map[string]any{"sourceId": row.ID})
			cancel()
		}
		if !meta.multiInstance {
			meta.singleton.Store(nil)
		}
	}
}

func (a *Application) restorePluginSource(ctx context.Context, row library.Source) bool {
	if a.pluginHosts == nil {
		return false
	}
	cfg, err := sourceSettings(row)
	if err != nil || cfg.PluginID == "" {
		return false
	}
	if a.Plugins != nil {
		_ = a.Plugins.TriggerActivation("onSource:" + cfg.PluginID)
	}
	meta, err := a.sourceBinding(cfg)
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			a.media.sourceMu.Lock()
			a.media.sourceErrors[row.ID] = err
			a.media.sourceMu.Unlock()
		}
		return false
	}
	mergedFields := make(map[string]string, len(cfg.PluginFields))
	maps.Copy(mergedFields, cfg.PluginFields)
	if row.SecretRef != "" {
		if raw, serr := a.Secrets.Get(row.SecretRef); serr == nil {
			var secrets map[string]string
			if json.Unmarshal(raw, &secrets) == nil {
				for _, secret := range secrets {
					a.Plugins.RegisterSecret(cfg.PluginID, secret)
				}
				maps.Copy(mergedFields, secrets)
			}
		} else if !errors.Is(serr, mygo.ErrSecretNotFound) {
			return false
		}
	}

	m := &a.media
	m.sourceMu.Lock()
	defer m.sourceMu.Unlock()
	// Startup restore may race with a successful form save. Neither reinstall an
	// identical instance nor resurrect old credentials from the startup snapshot.
	current, exists := m.sources.Get(row.ID)
	if live, ok := m.liveSources[row.ID]; ok && exists && sameSourceSettings(live, row) && (meta.multiInstance || meta.singleton.Load() != nil) {
		return true
	}
	if latest, e := a.LibraryDB.GetSource(ctx, row.ID); e != nil || !sameSourceSettings(latest, row) {
		return false
	}
	if !meta.multiInstance {
		if row.ID != meta.key || current != meta.provider {
			return false
		}
		meta.singleton.Store(&pluginInstance{fields: maps.Clone(mergedFields), revision: sourceRevision.Add(1)})
		m.liveSources[row.ID] = row
		delete(m.sourceErrors, row.ID)
		return true
	}
	provider, err := buildPluginVFSProvider(row.ID, row.Name, mergedFields, meta)
	if err != nil {
		return false
	}

	if prev := m.sources.Replace(provider); prev != nil {
		mediaWarning("close replaced plugin source", prev.Close())
	}
	m.liveSources[row.ID] = row
	delete(m.sourceErrors, row.ID)
	return true
}
