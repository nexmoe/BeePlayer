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
	"strings"

	"github.com/egoist/mygo"
	"github.com/nexmoe/BeePlayer/internal/ai"
	"github.com/nexmoe/BeePlayer/internal/config"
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

type pluginSourceMeta struct {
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

func decodePluginStreamPayload(v any) (vfs.PluginStream, error) {
	var raw struct {
		URL             string            `json:"url"`
		Headers         map[string]string `json:"headers"`
		Direct          bool              `json:"direct"`
		Format          string            `json:"format"`
		PreserveReferer bool              `json:"preserveReferer"`
		ExpiresAt       int64             `json:"expiresAt"`
		Variants        []struct {
			Label      string            `json:"label"`
			URL        string            `json:"url"`
			Headers    map[string]string `json:"headers"`
			Bandwidth  int64             `json:"bandwidth"`
			Resolution string            `json:"resolution"`
		} `json:"variants"`
	}
	if err := decode(v, &raw); err != nil {
		return vfs.PluginStream{}, err
	}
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
	out := vfs.PluginStream{
		URL:             raw.URL,
		Headers:         toHeader(raw.Headers),
		Direct:          raw.Direct,
		Format:          raw.Format,
		PreserveReferer: raw.PreserveReferer,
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
	return out, nil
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
	withConfig := fields != nil || meta.multiInstance
	instanceCtx := map[string]any{
		"sourceId": sourceID,
		"preview":  strings.HasPrefix(sourceID, "preview-"),
		"config":   maps.Clone(fields),
	}
	invoke := func(ctx context.Context, method string, arg any) (any, error) {
		active, err := current()
		if err != nil {
			return nil, err
		}
		fn := active.call.Callbacks["0."+method]
		if fn == nil {
			switch method {
			case "getMetadata":
				return nil, nil
			case "getSubtitles", "search":
				return []any{}, nil
			}
			return nil, fs.ErrInvalid
		}
		if withConfig {
			return fn(ctx, arg, instanceCtx)
		}
		return fn(ctx, arg)
	}
	opts := vfs.PluginSourceOptions{
		ID:   sourceID,
		Name: cmp.Or(name, meta.name, sourceID),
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
		List: func(ctx context.Context, path string) ([]vfs.Entry, error) {
			v, e := invoke(ctx, "list", path)
			if e != nil {
				return nil, e
			}
			var rows []vfs.Entry
			if e = decode(v, &rows); e != nil {
				return nil, e
			}
			active, err := current()
			if err != nil {
				return nil, err
			}
			for n := range rows {
				if rows[n].Scrape == nil {
					rows[n].Scrape = active.scrape
				}
			}
			return rows, nil
		},
		Stat: func(ctx context.Context, path string) (vfs.Entry, error) {
			v, e := invoke(ctx, "stat", path)
			if e != nil {
				return vfs.Entry{}, e
			}
			if v == nil {
				return vfs.Entry{}, fs.ErrNotExist
			}
			var row vfs.Entry
			e = decode(v, &row)
			return row, e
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
		return rows, decode(v, &rows)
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
		pluginID:      c.PluginID,
		key:           key,
		name:          cmp.Or(str(spec["name"]), key),
		multiInstance: multiInstance,
		scanEnabled:   scanEnabled,
		hosts:         h,
		call:          c,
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
	return plugin.HostResult{Release: release}, nil
}

func (a *Application) pluginSecretFieldKeys(pluginID string) map[string]bool {
	out := make(map[string]bool)
	for _, schema := range a.pluginSourceSchemas() {
		if schema.PluginID == pluginID {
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
	if a.Plugins != nil {
		_ = a.Plugins.TriggerActivation("onSource:" + cfg.PluginID)
	}
	bindings := a.pluginHosts.list(cfg.PluginID, "source")
	if len(bindings) == 0 {
		return library.Source{}, fs.ErrNotExist
	}
	meta, ok := bindings[0].data.(pluginSourceMeta)
	if !ok {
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
	secretKeys := a.pluginSecretFieldKeys(cfg.PluginID)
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
				if err := a.pluginHosts.Set("plugin:"+cfg.PluginID+":source:"+k, []byte(v)); err != nil {
					return library.Source{}, err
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
	if onCfg := meta.call.Callbacks["0.onConfigure"]; onCfg != nil {
		if _, err := onCfg(ctx, mergedFields, instanceCtx); err != nil {
			return library.Source{}, err
		}
	} else if login := meta.call.Callbacks["0.login"]; login != nil {
		if _, err := login(ctx, mergedFields, instanceCtx); err != nil {
			return library.Source{}, err
		}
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
	} else if _, exists := m.sources.Get(provider.ID()); !exists {
		_ = m.sources.Register(provider)
	}
	if old.SecretRef != "" && old.SecretRef != secretRef {
		mediaWarning("delete replaced plugin source credential", a.Secrets.Delete(old.SecretRef))
	}
	delete(m.sourceErrors, instanceID)
	m.liveSources[instanceID] = row
	m.sourceMu.Unlock()
	m.changes.notify()

	if row.ScanEnabled && (isNew || a.Config.Bool(config.KeyLibraryAutoScan)) {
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
	for _, b := range a.pluginHosts.list(cfg.PluginID, "source") {
		if meta, ok := b.data.(pluginSourceMeta); ok {
			if onDel := meta.call.Callbacks["0.onDelete"]; onDel != nil {
				_, _ = onDel(ctx, map[string]any{"sourceId": row.ID})
			}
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
	bindings := a.pluginHosts.list(cfg.PluginID, "source")
	if len(bindings) == 0 {
		return false
	}
	meta, ok := bindings[0].data.(pluginSourceMeta)
	if !ok {
		return false
	}
	if !meta.multiInstance {
		if _, exists := a.VFSRegistry.Get(row.ID); exists {
			return true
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

	provider, err := buildPluginVFSProvider(row.ID, row.Name, mergedFields, meta)
	if err != nil {
		return false
	}
	m := &a.media
	m.sourceMu.Lock()
	if prev := m.sources.Replace(provider); prev != nil {
		mediaWarning("close replaced plugin source", prev.Close())
	}
	m.liveSources[row.ID] = row
	delete(m.sourceErrors, row.ID)
	m.sourceMu.Unlock()
	return true
}
