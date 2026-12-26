package app

import (
	"cmp"
	"net/http"
	"strings"
	"sync"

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
	if p == nil || !p.Enabled {
		return nil
	}
	h.surfaceMu.Lock()
	defer h.surfaceMu.Unlock()
	entry = strings.TrimPrefix(entry, "@plugin/")
	if existing, ok := a.PluginSurfaces.Get(id, surface); ok {
		if entry != "" && existing.State().Asset != entry {
			if err := existing.LoadFile(entry); err != nil {
				return nil
			}
		}
		return existing
	}
	host := pluginui.NewWebViewSurfaceHost(pluginui.SurfaceHostOptions{
		PluginID: id, SurfaceID: surface, RootDir: p.Root, Clickable: true, NetworkGranted: p.Manifest.HasPermission(plugin.PermissionNetwork), AllowedDomains: p.Manifest.AllowedDomains,
		InitialTheme: h.themeSnapshot(pluginui.SurfaceStyleStudio),
		OnWebViewLog: a.webLogger(id, surface),
		OnMessage: func(name string, data any) {
			a.onPluginAction(pluginui.ActionEvent{PluginID: id, SurfaceID: surface, Action: name, Payload: map[string]any{"data": data}})
		},
		OnInvoke: func(r pluginui.WebViewRPCRequest) (any, error) {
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
	defer h.surfaceMu.Unlock()
	for _, s := range h.a.PluginSurfaces.Snapshot() {
		if s.PluginID == id {
			initialSurfaceRoutes.Delete(s.Origin)
		}
	}
	h.a.PluginSurfaces.UnregisterPlugin(id)
}

func (a *Application) pluginSearchProviders(query string) []welcome.PluginSearchGroup {
	if a.PluginSlots == nil {
		return nil
	}
	var groups []welcome.PluginSearchGroup
	for _, item := range a.PluginSlots.ResolveSlot(pluginui.SlotWelcomeSearchProviders, nil, nil).Items {
		m := item.Mutation
		if m == nil {
			continue
		}
		var items []welcome.PluginSearchItem
		if b := a.pluginHosts.find(m.PluginID, "search", cmp.Or(m.Surface.SurfaceID, m.ID), "global"); b != nil {
			v, e := b.invoke(a.pluginHosts.ctx, map[string]any{"query": query})
			if e != nil {
				continue
			}
			_ = decode(v, &items)
		} else if m.Surface.Meta != nil {
			_ = decode(m.Surface.Meta["items"], &items)
		}
		groups = append(groups, welcome.PluginSearchGroup{PluginID: m.PluginID, Title: m.Surface.Title, Items: items})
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
			schema := welcome.PluginSourceSchema{PluginID: m.PluginID, Label: m.Surface.Title, Icon: m.Surface.Icon}
			_ = decode(m.Surface.Meta["fields"], &schema.Fields)
			out = append(out, schema)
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
