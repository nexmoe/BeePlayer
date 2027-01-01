package app

import (
	"cmp"
	"context"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/protocol"
	"github.com/nexmoe/BeePlayer/internal/plugin"
	"github.com/nexmoe/BeePlayer/internal/pluginui"
	"github.com/nexmoe/BeePlayer/internal/ui/welcome"
)

// A standalone window binds its own Page, whereas MountInWindow creates
// an embedded WebView. Both go through the same origin and CallerPage checks.
type pluginNativePage struct{ page *mygo.Page }

func (p pluginNativePage) Page() *mygo.Page       { return p.page }
func (p pluginNativePage) WebView() *mygo.WebView { return p.page.WebView() }
func (p pluginNativePage) Eval(js string)         { go func() { _, _ = p.page.Eval(js) }() }
func (p pluginNativePage) LoadURL(url string)     { _ = p.page.LoadURL(url) }
func (p pluginNativePage) IsDestroyed() bool      { return p.page.Window().IsDestroyed() }
func (p pluginNativePage) Close() error           { return nil } // WindowManager owns the parent window.

// MyGo needs the scheme before the first native window is created. Once
// MountInWindow installs pluginui's router it also owns standalone origins.
var initialSurfaceRoutes sync.Map
var registerSurfacePages = sync.OnceValue(func() error {
	return protocol.HandleFunc(pluginui.PluginWebScheme, func(w http.ResponseWriter, r *http.Request) {
		value, ok := initialSurfaceRoutes.Load(r.URL.Host)
		if !ok || mygo.CallerPage(r.Context()) == nil {
			http.NotFound(w, r)
			return
		}
		host := value.(*pluginui.WebViewSurfaceHost)
		if !host.State().Mounted {
			http.NotFound(w, r)
			return
		}
		host.ServeHTTP(w, r)
	})
})

func (a *Application) webLogger(id, surface string) func(pluginui.WebViewLogEntry) {
	return func(e pluginui.WebViewLogEntry) {
		a.Plugins.IngestWebViewLog(id, "webview:"+surface, plugin.DiagRecord{Level: e.Level, Source: e.Source, Msg: e.Message, File: e.File, Line: e.Line, Col: e.Col, Stack: e.Stack})
	}
}

func (a *Application) mountPluginWebView(id, surface, entry string) *pluginui.WebViewSurfaceHost {
	if a.pluginHosts == nil || id == "" || surface == "" {
		return nil
	}
	h := a.pluginHosts
	p := h.managed(id)
	if p == nil || !p.Available() {
		return nil
	}
	entry = strings.TrimPrefix(entry, "@plugin/")
	h.surfaceMu.Lock()
	if existing, ok := a.PluginSurfaces.Get(id, surface); ok {
		h.surfaceMu.Unlock()
		if entry != "" && existing.State().Asset != entry {
			if err := existing.LoadFile(entry); err != nil {
				return nil
			}
		}
		return existing
	}
	defer h.surfaceMu.Unlock()
	host := pluginui.NewWebViewSurfaceHost(pluginui.SurfaceHostOptions{
		PluginID: id, SurfaceID: surface, RootDir: p.Root, Clickable: true, NetworkGranted: p.Manifest.HasPermission(plugin.PermissionNetwork), AllowedDomains: p.Manifest.AllowedDomains,
		InitialTheme: h.themeSnapshot(pluginui.SurfaceStyleStudio),
		OnWebViewLog: a.webLogger(id, surface),
		OnMessage: func(name string, data any) {
			// Web content can post messages without a user gesture.
			go h.dispatch(h.ctx, pluginui.ActionEvent{PluginID: id, SurfaceID: surface, Action: name, Payload: map[string]any{"data": data}, TraceID: plugin.NewTraceID()}, "global")
		},
		OnInvoke: func(r pluginui.WebViewRPCRequest) (any, error) {
			if r.Method == "i18n.t" {
				return h.pluginText(id, "$t:"+str(object(r.Params)["key"]), i18n.Locale()), nil
			}
			return h.dispatch(h.ctx, pluginui.ActionEvent{PluginID: id, SurfaceID: surface, Action: r.Method, Payload: object(r.Params), TraceID: plugin.NewTraceID()}, "global")
		},
		OnNavigate: func(route string) {
			if mygo.App.IsReady() {
				mygo.App.WhenReady(func() {
					if a.WelcomeWindow != nil {
						a.WelcomeWindow.NavigatePluginRoute(route)
					}
				})
			}
		},
		OnClose: func() { a.PluginSurfaces.MarkHidden(id, surface) },
	})
	if entry != "" {
		if err := host.LoadFile(entry); err != nil {
			host.Dispose()
			h.report(plugin.HostCall{PluginID: id, Instance: "webview:" + surface}, "webview.error", plugin.ERR_WEBVIEW_CSP, err.Error())
			return nil
		}
	}
	initialSurfaceRoutes.Store(host.Origin(), host)
	a.PluginSurfaces.Register(host)
	return host
}

func (h *pluginHostsV2) clearSurfaces(id string) {
	h.surfaceMu.Lock()
	surfaces := h.a.PluginSurfaces.DetachPlugin(id)
	for _, surface := range surfaces {
		initialSurfaceRoutes.Delete(surface.Origin())
	}
	h.surfaceMu.Unlock()
	for _, surface := range surfaces {
		surface.Dispose()
	}
}

func (a *Application) pluginSearchProviders(query string) []welcome.PluginSearchGroup {
	if a.pluginHosts == nil {
		return nil
	}
	return a.pluginSearchProvidersCtx(a.pluginHosts.ctx, query)
}

func (a *Application) pluginSearchProvidersCtx(ctx context.Context, query string) []welcome.PluginSearchGroup {
	var groups []welcome.PluginSearchGroup
	for _, result := range a.searchPluginProviders(ctx, query, "") {
		if result.status == "matched" || result.status == "no_match" {
			groups = append(groups, result.PluginSearchGroup)
		}
	}
	return groups
}

type pluginSearchResult struct {
	welcome.PluginSearchGroup
	status string
}

func (a *Application) searchPluginProviders(ctx context.Context, query, pluginID string) []pluginSearchResult {
	if ctx.Err() != nil || a.PluginSlots == nil {
		return nil
	}
	slots := a.PluginSlots.ResolveSlot(pluginui.SlotWelcomeSearchProviders, nil, nil).Items
	if len(slots) == 0 {
		return nil
	}
	type result struct {
		index int
		group pluginSearchResult
	}
	// One buffered reply per provider lets the caller return on cancellation
	// even if a provider is still unwinding. Only the collector writes ordered.
	replies := make(chan result, len(slots))
	ordered := make([]pluginSearchResult, len(slots))
	pending := 0
	for i, item := range slots {
		if ctx.Err() != nil {
			return nil
		}
		m := item.Mutation
		if m == nil || pluginID != "" && m.PluginID != pluginID {
			continue
		}
		group := pluginSearchResult{PluginSearchGroup: welcome.PluginSearchGroup{PluginID: m.PluginID, Title: m.Surface.Title}, status: "no_match"}
		var b *pluginBinding
		if a.pluginHosts != nil {
			b = a.pluginHosts.find(m.PluginID, "search", cmp.Or(m.Surface.SurfaceID, m.ID), "global")
		}
		if b == nil {
			if m.Surface.Meta != nil {
				_ = decode(m.Surface.Meta["items"], &group.Items)
			}
			if len(group.Items) > 0 {
				group.status = "matched"
			}
			ordered[i] = group
			continue
		}
		pending++
		go func() {
			child, cancel := context.WithTimeout(ctx, 8*time.Second)
			defer cancel()
			// A provider may return late even after its deadline. Either the
			// deadline or the normal return publishes exactly one reply.
			stopTimeout := context.AfterFunc(child, func() {
				replies <- result{index: i, group: pluginSearchResult{
					PluginSearchGroup: welcome.PluginSearchGroup{PluginID: m.PluginID, Title: m.Surface.Title},
					status:            "timeout",
				}}
			})
			if child.Err() != nil {
				return
			}
			v, err := b.invoke(child, map[string]any{"query": query})
			if child.Err() == nil && stopTimeout() {
				if err != nil || decode(v, &group.Items) != nil {
					group.status = "failed"
				} else if len(group.Items) > 0 {
					group.status = "matched"
				}
				replies <- result{index: i, group: group}
			}
		}()
	}
	for range pending {
		select {
		case <-ctx.Done():
			return nil
		case r := <-replies:
			ordered[r.index] = r.group
		}
	}
	if ctx.Err() != nil {
		return nil
	}
	var groups []pluginSearchResult
	for _, group := range ordered {
		if group.PluginID != "" {
			groups = append(groups, group)
		}
	}
	return groups
}

func (a *Application) pluginSourceSchemas() []welcome.PluginSourceSchema {
	if a.pluginHosts == nil {
		return nil
	}
	var out []welcome.PluginSourceSchema
	for _, b := range a.pluginHosts.list("", "sourceSchema") {
		out = append(out, b.data.(welcome.PluginSourceSchema))
	}
	for _, it := range a.PluginSlots.ResolveSlot(pluginui.SlotWelcomeSourceModal, nil, nil).Items {
		if m := it.Mutation; m != nil {
			schema := welcome.PluginSourceSchema{
				PluginID: m.PluginID, Label: m.Surface.Title, Icon: m.Surface.Icon,
				Category: str(m.Surface.Meta["category"]),
			}
			_ = decode(m.Surface.Meta["fields"], &schema.Fields)
			out = append(out, schema)
		}
	}
	for _, binding := range a.pluginHosts.list("", "source") {
		meta := binding.data.(pluginSourceMeta)
		if c := meta.library.Catalog; c != nil && c.HomeOnly {
			continue
		}
		if !slices.ContainsFunc(out, func(schema welcome.PluginSourceSchema) bool {
			return schema.PluginID == meta.pluginID && schema.ProviderKey == meta.key
		}) {
			out = append(out, welcome.PluginSourceSchema{PluginID: meta.pluginID, ProviderKey: meta.key, Label: meta.name})
		}
	}
	locale := i18n.Locale()
	for i := range out {
		schema := &out[i]
		t := func(value string) string { return a.pluginHosts.pluginText(schema.PluginID, value, locale) }
		schema.Label, schema.DefaultName = t(schema.Label), t(schema.DefaultName)
		schema.Fields = slices.Clone(schema.Fields)
		for j := range schema.Fields {
			f := &schema.Fields[j]
			f.Label, f.Placeholder = t(f.Label), t(f.Placeholder)
			f.Choices = slices.Clone(f.Choices)
			for k := range f.Choices {
				f.Choices[k].Label = t(f.Choices[k].Label)
			}
		}
	}
	return out
}

// Give each generation fresh origins and a fresh CSP. This also invalidates
// cached subresources when a developer edits a script twice in one second.
// Rebind windows declared by the replacement to the new surface objects.
func (h *pluginHostsV2) refreshWebViews(id string) {
	wm := h.a.PluginWindows
	specs := map[string]pluginui.PluginWindowSpec{}
	for _, b := range h.list(id, "window") {
		w := b.data.(pluginui.PluginWindowSpec)
		current, ok := wm.GetWindow(b.key)
		if !ok {
			continue
		}
		if live, ok := h.a.PluginSDUI.Get(id, w.SurfaceID); ok && w.SDUISurface == live && live == current.Spec.SDUISurface {
			continue
		}
		specs[b.key] = w
	}
	for key := range specs {
		_ = wm.CloseWindow(key)
	}
	h.clearSurfaces(id)
	for _, b := range h.list(id, "web") {
		h.a.mountPluginWebView(id, b.key, str(b.data))
	}
	for key, w := range specs {
		w.ID = key
		if w.WebViewHost != nil {
			w.WebViewHost = h.a.mountPluginWebView(id, w.SurfaceID, w.WebViewHost.State().Asset)
			if w.WebViewHost == nil {
				continue
			}
		} else {
			w.SDUISurface = h.a.PluginSDUI.GetOrCreate(id, w.SurfaceID)
		}
		if _, e := wm.CreateWindow(w); e != nil {
			h.report(plugin.HostCall{PluginID: id, Instance: "host"}, "host.rpc", "ERR_WINDOW_OPEN", e.Error())
		}
	}
}
