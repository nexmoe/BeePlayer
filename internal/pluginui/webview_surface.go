package pluginui

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/protocol"
)

// PluginWebScheme is the isolated custom protocol scheme for all plugin WebView surfaces.
const PluginWebScheme = "beeplayer-plugin"

// Default WebView LRU suspension pool thresholds (DESIGN_PLUGIN.md Section 4.3).
const (
	DefaultMaxActiveWebViews = 6
	DefaultWebViewIdleTTL    = 180 * time.Second
)

// HitRect defines an interactive clickable rectangle on a transparent overlay surface (in DIPs).
type HitRect struct {
	X float32 `json:"x"`
	Y float32 `json:"y"`
	W float32 `json:"w"`
	H float32 `json:"h"`
}

// Contains reports whether (px, py) lies inside this HitRect.
func (r HitRect) Contains(px, py float32) bool {
	return r.W > 0 && r.H > 0 && px >= r.X && px <= r.X+r.W && py >= r.Y && py <= r.Y+r.H
}

// WebViewLogEntry represents a single console or uncaught error forwarded from a WebView surface.
type WebViewLogEntry struct {
	PluginID  string `json:"pluginId,omitempty"`
	SurfaceID string `json:"surfaceId,omitempty"`
	Level     string `json:"level"`
	Source    string `json:"source"` // webview.console | webview.error
	Message   string `json:"message"`
	File      string `json:"file,omitempty"`
	Line      int    `json:"line,omitempty"`
	Col       int    `json:"col,omitempty"`
	Stack     string `json:"stack,omitempty"`
	TS        int64  `json:"ts,omitempty"`
}

// WebViewRPCRequest represents a `window.beeplayer.invoke(method, params)` call.
type WebViewRPCRequest struct {
	PluginID  string `json:"pluginId,omitempty"`
	SurfaceID string `json:"surfaceId,omitempty"`
	Method    string `json:"method"`
	Params    any    `json:"params,omitempty"`
	TraceID   string `json:"traceId"`
}

// SurfaceHostOptions configures a new unified sandboxed WebView SurfaceHost.
type SurfaceHostOptions struct {
	PluginID              string
	SurfaceID             string
	RootDir               string
	VisualStyle           SurfaceVisualStyle
	Transparent           bool
	Clickable             bool
	ExemptFromSuspend     bool
	EnableIINAPreferences bool
	NetworkGranted        bool
	AllowedDomains        []string
	InitialTheme          ThemeSnapshot
	InitialRoute          string

	OnMessage     func(name string, data any)
	OnInvoke      func(req WebViewRPCRequest) (any, error)
	OnWebViewLog  func(entry WebViewLogEntry)
	OnAutoHeight  func(px float32)
	OnNavigate    func(route string)
	OnClose       func()
	OnWillSuspend func(surfaceID string)
}

// NativeSurfaceHandle abstracts a mounted native WebView so SurfacePool can manage real
// `*mygo.WebView` instances in production and mock handles in headless tests.
type NativeSurfaceHandle interface {
	Page() *mygo.Page
	WebView() *mygo.WebView
	Eval(js string)
	LoadURL(rawURL string)
	Close() error
	IsDestroyed() bool
}

type mygoWebViewHandle struct {
	wv *mygo.WebView
}

func (h *mygoWebViewHandle) Page() *mygo.Page {
	if h == nil || h.wv == nil {
		return nil
	}
	return h.wv.Page()
}

func (h *mygoWebViewHandle) WebView() *mygo.WebView {
	if h == nil {
		return nil
	}
	return h.wv
}

func (h *mygoWebViewHandle) Eval(js string) {
	if p := h.Page(); p != nil {
		_, _ = p.Eval(js)
	}
}

func (h *mygoWebViewHandle) LoadURL(rawURL string) {
	if p := h.Page(); p != nil {
		_ = p.LoadURL(rawURL)
	}
}

func (h *mygoWebViewHandle) Close() error {
	if h == nil || h.wv == nil || h.wv.IsDestroyed() {
		return nil
	}
	return h.wv.Close()
}

func (h *mygoWebViewHandle) IsDestroyed() bool {
	return h == nil || h.wv == nil || h.wv.IsDestroyed()
}

// WebViewSurfaceState is an immutable diagnostic snapshot of a WebView surface.
type WebViewSurfaceState struct {
	PluginID          string        `json:"pluginId"`
	SurfaceID         string        `json:"surfaceId"`
	Origin            string        `json:"origin"`
	Visible           bool          `json:"visible"`
	Mounted           bool          `json:"mounted"`
	Suspended         bool          `json:"suspended"`
	SuspendCount      int           `json:"suspendCount"`
	RestoreCount      int           `json:"restoreCount"`
	Route             string        `json:"route,omitempty"`
	Asset             string        `json:"asset,omitempty"`
	AutoHeight        float32       `json:"autoHeight,omitempty"`
	Clickable         bool          `json:"clickable"`
	HitRegions        []HitRect     `json:"hitRegions,omitempty"`
	Opacity           float64       `json:"opacity"`
	ExemptFromSuspend bool          `json:"exemptFromSuspend,omitempty"`
	CSP               string        `json:"csp"`
}

type surfacePageMessage struct {
	Name string          `json:"name"`
	Data json.RawMessage `json:"data"`
}

var (
	surfacePageEvent       = mygo.NewEvent[surfacePageMessage]("beeplayer:pluginui-surface-message")
	globalSurfaceOrigins   sync.Map // origin ("surface-<N>") -> *WebViewSurfaceHost
	globalSurfaceOriginSeq atomic.Uint64
	registerSurfaceScheme  = sync.OnceValue(func() error {
		return protocol.HandleFunc(PluginWebScheme, serveGlobalSurfaceProtocol)
	})
)

func serveGlobalSurfaceProtocol(w http.ResponseWriter, r *http.Request) {
	v, ok := globalSurfaceOrigins.Load(r.URL.Host)
	if !ok {
		http.NotFound(w, r)
		return
	}
	host := v.(*WebViewSurfaceHost)
	host.ServeHTTP(w, r)
}

// IsAllowedNavigation enforces same-origin lockdown (`beeplayer-plugin://<origin>/...`)
// for `Page.OnWillNavigate`.
func IsAllowedNavigation(rawURL, origin string) bool {
	if origin == "" {
		return false
	}
	u, err := url.Parse(rawURL)
	if err != nil {
		return false
	}
	return u.Scheme == PluginWebScheme && u.Host == origin
}

// WebViewSurfaceHost is the unified Mode B sandboxed WebView surface controller.
type WebViewSurfaceHost struct {
	PluginID  string
	SurfaceID string
	RootDir   string

	mu                    sync.RWMutex
	origin                string
	visualStyle           SurfaceVisualStyle
	transparent           bool
	clickable             bool
	hitRegions            []HitRect
	opacity               float64
	autoHeight            float32
	route                 string
	simple                bool
	styleCSS              string
	contentHTML           string
	loadedHTML            string
	asset                 string
	theme                 ThemeSnapshot
	networkGranted        bool
	allowedDomains        []string
	enableIINAPreferences bool
	exemptFromSuspend     bool
	state                 map[string]any

	visible      bool
	mounted      bool
	suspended    bool
	disposed     bool
	suspendCount int
	restoreCount int
	lastActiveAt time.Time
	hiddenAt     time.Time

	handle       NativeSurfaceHandle
	boundPage    *mygo.Page
	callerPageFn func(context.Context) *mygo.Page

	onMessage     func(string, any)
	onInvoke      func(WebViewRPCRequest) (any, error)
	onWebViewLog  func(WebViewLogEntry)
	onAutoHeight  func(float32)
	onNavigate    func(string)
	onClose       func()
	onWillSuspend func(string)

	listeners map[uint64]func(string, any)
	nextSubID uint64
}

// NewWebViewSurfaceHost creates a sandboxed surface host with a unique `surface-<N>` origin.
func NewWebViewSurfaceHost(opts SurfaceHostOptions) *WebViewSurfaceHost {
	origin := fmt.Sprintf("surface-%d", globalSurfaceOriginSeq.Add(1))
	vs := opts.VisualStyle
	if vs == "" {
		vs = SurfaceStyleStudio
	}
	h := &WebViewSurfaceHost{
		PluginID:              opts.PluginID,
		SurfaceID:             opts.SurfaceID,
		RootDir:               opts.RootDir,
		origin:                origin,
		visualStyle:           vs,
		transparent:           opts.Transparent,
		clickable:             opts.Clickable,
		opacity:               1.0,
		route:                 opts.InitialRoute,
		theme:                 opts.InitialTheme,
		networkGranted:        opts.NetworkGranted,
		allowedDomains:        append([]string(nil), opts.AllowedDomains...),
		enableIINAPreferences: opts.EnableIINAPreferences,
		exemptFromSuspend:     opts.ExemptFromSuspend,
		state:                 make(map[string]any),
		callerPageFn:          mygo.CallerPage,
		onMessage:             opts.OnMessage,
		onInvoke:              opts.OnInvoke,
		onWebViewLog:          opts.OnWebViewLog,
		onAutoHeight:          opts.OnAutoHeight,
		onNavigate:            opts.OnNavigate,
		onClose:               opts.OnClose,
		onWillSuspend:         opts.OnWillSuspend,
		listeners:             make(map[uint64]func(string, any)),
	}
	globalSurfaceOrigins.Store(origin, h)
	return h
}

// Origin returns the unique origin host (`surface-<N>`) bound to this surface.
func (h *WebViewSurfaceHost) Origin() string {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return h.origin
}

// CSP returns the strict Content-Security-Policy string for this surface.
func (h *WebViewSurfaceHost) CSP() string {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return BuildCSP(h.allowedDomains, h.networkGranted)
}

// PreloadScript generates the unified window.iina + window.beeplayer preload JS for this surface.
func (h *WebViewSurfaceHost) PreloadScript() string {
	h.mu.RLock()
	opts := PreloadOptions{
		SurfaceID:             h.SurfaceID,
		PluginID:              h.PluginID,
		InitialTheme:          h.theme,
		EnableIINAPreferences: h.enableIINAPreferences,
	}
	h.mu.RUnlock()
	return BuildPreloadScript(opts)
}

// LoadFile loads an HTML asset relative to RootDir using symlink-safe os.OpenRoot.
func (h *WebViewSurfaceHost) LoadFile(name string) error {
	f, err := h.openAsset(name)
	if err != nil {
		return err
	}
	defer f.Close()
	data, err := io.ReadAll(f)
	if err != nil {
		return err
	}
	h.mu.Lock()
	h.simple = false
	h.asset = name
	h.loadedHTML = string(data)
	handle := h.handle
	origin := h.origin
	h.mu.Unlock()

	if handle != nil && !handle.IsDestroyed() {
		handle.LoadURL((&url.URL{Scheme: PluginWebScheme, Host: origin, Path: "/" + name}).String())
	}
	return nil
}

// SetSimpleContent configures simple HTML/CSS mode (compatible with iina.overlay.simpleMode).
func (h *WebViewSurfaceHost) SetSimpleContent(styleCSS, bodyHTML string) {
	h.mu.Lock()
	h.simple = true
	h.styleCSS = styleCSS
	h.contentHTML = bodyHTML
	handle := h.handle
	origin := h.origin
	h.mu.Unlock()

	if handle != nil && !handle.IsDestroyed() {
		handle.LoadURL((&url.URL{Scheme: PluginWebScheme, Host: origin, Path: "/.beeplayer-content"}).String())
	}
}

// SetTheme updates the surface's CSS design tokens and live-syncs them to the mounted WebView.
func (h *WebViewSurfaceHost) SetTheme(snap ThemeSnapshot) {
	h.mu.Lock()
	h.theme = snap
	handle := h.handle
	h.mu.Unlock()

	if handle != nil && !handle.IsDestroyed() {
		handle.Eval(ThemeSyncScript(snap))
		if p := handle.Page(); p != nil {
			b, _ := json.Marshal(snap)
			_ = surfacePageEvent.EmitPage(p, surfacePageMessage{Name: "__bp_theme_sync", Data: b})
		}
	}
}

// SetState updates a retained state key on the surface (preserved across LRU suspend/restore)
// and pushes it to `window.beeplayer.state` if mounted.
func (h *WebViewSurfaceHost) SetState(key string, val any) {
	h.mu.Lock()
	h.state[key] = val
	handle := h.handle
	h.mu.Unlock()

	if handle != nil && !handle.IsDestroyed() {
		if p := handle.Page(); p != nil {
			b, _ := json.Marshal(map[string]any{"key": key, "value": val})
			_ = surfacePageEvent.EmitPage(p, surfacePageMessage{Name: "__bp_state_update", Data: b})
		}
	}
}

// StateSnapshot returns a shallow copy of the retained state map.
func (h *WebViewSurfaceHost) StateSnapshot() map[string]any {
	h.mu.RLock()
	defer h.mu.RUnlock()
	out := make(map[string]any, len(h.state))
	for k, v := range h.state {
		out[k] = v
	}
	return out
}

// SetRoute updates the preserved logical route for this surface.
func (h *WebViewSurfaceHost) SetRoute(route string) {
	h.mu.Lock()
	h.route = route
	h.mu.Unlock()
}

// SetOpacity clamps and sets overlay opacity [0, 1].
func (h *WebViewSurfaceHost) SetOpacity(v float64) {
	v = max(0, min(1, v))
	h.mu.Lock()
	h.opacity = v
	h.mu.Unlock()
}

// SetClickable toggles whether the overlay intercepts pointer events.
func (h *WebViewSurfaceHost) SetClickable(clickable bool) {
	h.mu.Lock()
	h.clickable = clickable
	h.mu.Unlock()
}

// SetHitRegions sets explicit interactive hit rectangles for transparent click-through overlays.
func (h *WebViewSurfaceHost) SetHitRegions(rects []HitRect) {
	h.mu.Lock()
	h.hitRegions = append([]HitRect(nil), rects...)
	h.mu.Unlock()
}

// ContainsInteractivePoint evaluates whether a pointer at (x, y) should be intercepted by this surface
// or pass through to the underlying video stage.
func (h *WebViewSurfaceHost) ContainsInteractivePoint(x, y float32) bool {
	h.mu.RLock()
	clickable := h.clickable
	regions := h.hitRegions
	h.mu.RUnlock()

	if len(regions) > 0 {
		for _, r := range regions {
			if r.Contains(x, y) {
				return true
			}
		}
		return false
	}
	return clickable
}

// OnMessage registers an additional message listener for page->host messages.
func (h *WebViewSurfaceHost) OnMessage(fn func(name string, data any)) func() {
	if fn == nil {
		return func() {}
	}
	h.mu.Lock()
	h.nextSubID++
	id := h.nextSubID
	h.listeners[id] = fn
	h.mu.Unlock()
	return func() {
		h.mu.Lock()
		delete(h.listeners, id)
		h.mu.Unlock()
	}
}

// PostMessage pushes a message from Go/moejs into the mounted WebView page.
func (h *WebViewSurfaceHost) PostMessage(name string, payload any) error {
	data, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	h.mu.RLock()
	handle := h.handle
	h.mu.RUnlock()
	if handle != nil && !handle.IsDestroyed() {
		if p := handle.Page(); p != nil {
			_ = surfacePageEvent.EmitPage(p, surfacePageMessage{Name: name, Data: data})
		}
	}
	return nil
}

// BindNativeHandle binds a native WebView handle (real or test mock) to this surface host,
// installs same-origin navigation lockdown, syncs tokens/state, and loads the target URL.
func (h *WebViewSurfaceHost) BindNativeHandle(handle NativeSurfaceHandle) {
	h.mu.Lock()
	h.handle = handle
	if handle != nil {
		h.boundPage = handle.Page()
		h.mounted = true
		h.suspended = false
	}
	origin := h.origin
	asset := h.asset
	simple := h.simple
	themeSnap := h.theme
	stateCopy := make(map[string]any, len(h.state))
	for k, v := range h.state {
		stateCopy[k] = v
	}
	h.mu.Unlock()

	if handle == nil {
		return
	}
	if p := handle.Page(); p != nil {
		p.OnWillNavigate(func(ev *mygo.NavigateEvent) {
			if !IsAllowedNavigation(ev.URL, origin) {
				ev.PreventDefault()
			}
		})
	}

	targetPath := "/.beeplayer-content"
	if !simple && asset != "" {
		targetPath = "/" + asset
	}
	handle.LoadURL((&url.URL{Scheme: PluginWebScheme, Host: origin, Path: targetPath}).String())
	handle.Eval(ThemeSyncScript(themeSnap))
	for k, v := range stateCopy {
		if p := handle.Page(); p != nil {
			b, _ := json.Marshal(map[string]any{"key": k, "value": v})
			_ = surfacePageEvent.EmitPage(p, surfacePageMessage{Name: "__bp_state_update", Data: b})
		}
	}
}

// MountInWindow lazily creates a real mygo.WebView inside parentWin and binds it.
func (h *WebViewSurfaceHost) MountInWindow(parentWin *mygo.Window) error {
	if parentWin == nil || parentWin.IsDestroyed() {
		return errors.New("parent window unavailable")
	}
	if err := registerSurfaceScheme(); err != nil {
		return err
	}
	h.mu.RLock()
	transparent := h.transparent
	h.mu.RUnlock()

	wv, err := parentWin.NewWebView(mygo.WebViewOptions{
		Transparent: transparent,
		Page: mygo.PageOptions{
			Untrusted:     true,
			PreloadScript: h.PreloadScript(),
		},
	})
	if err != nil {
		return err
	}
	h.BindNativeHandle(&mygoWebViewHandle{wv: wv})
	return nil
}

// Suspend destroys the underlying native WebView while preserving all HTML, route, and state
// metadata so the surface can be restored seamlessly when visible again.
func (h *WebViewSurfaceHost) Suspend() {
	h.mu.Lock()
	if !h.mounted || h.handle == nil {
		h.mu.Unlock()
		return
	}
	onSuspend := h.onWillSuspend
	surfID := h.SurfaceID
	handle := h.handle
	h.handle = nil
	h.boundPage = nil
	h.mounted = false
	h.suspended = true
	h.suspendCount++
	h.mu.Unlock()

	if onSuspend != nil {
		onSuspend(surfID)
	}
	_ = handle.Close()
}

// Dispose permanently closes and unregisters this surface from the protocol router.
func (h *WebViewSurfaceHost) Dispose() {
	h.mu.Lock()
	h.disposed = true
	handle := h.handle
	origin := h.origin
	h.handle = nil
	h.boundPage = nil
	h.mounted = false
	h.mu.Unlock()

	globalSurfaceOrigins.Delete(origin)
	if handle != nil {
		_ = handle.Close()
	}
}

// State returns an immutable diagnostic snapshot of this WebView surface.
func (h *WebViewSurfaceHost) State() WebViewSurfaceState {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return WebViewSurfaceState{
		PluginID:          h.PluginID,
		SurfaceID:         h.SurfaceID,
		Origin:            h.origin,
		Visible:           h.visible,
		Mounted:           h.mounted,
		Suspended:         h.suspended,
		SuspendCount:      h.suspendCount,
		RestoreCount:      h.restoreCount,
		Route:             h.route,
		Asset:             h.asset,
		AutoHeight:        h.autoHeight,
		Clickable:         h.clickable,
		HitRegions:        append([]HitRect(nil), h.hitRegions...),
		Opacity:           h.opacity,
		ExemptFromSuspend: h.exemptFromSuspend,
		CSP:               BuildCSP(h.allowedDomains, h.networkGranted),
	}
}

// openAsset resolves a relative asset strictly beneath RootDir via os.OpenRoot (symlink-safe).
func (h *WebViewSurfaceHost) openAsset(name string) (*os.File, error) {
	if h.RootDir == "" {
		return nil, errors.New("plugin root directory is empty")
	}
	if !fs.ValidPath(name) || name == "." {
		return nil, errors.New("invalid plugin asset path")
	}
	root, err := os.OpenRoot(h.RootDir)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	f, err := root.Open(filepath.FromSlash(name))
	if err != nil {
		return nil, err
	}
	info, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, err
	}
	if !info.Mode().IsRegular() {
		f.Close()
		return nil, errors.New("plugin asset is not a regular file")
	}
	return f, nil
}

// RenderedHTML builds the HTML document with injected CSP meta and CSS design token variables.
func (h *WebViewSurfaceHost) RenderedHTML() string {
	h.mu.RLock()
	simple := h.simple
	transparent := h.transparent
	styleCSS := h.styleCSS
	contentHTML := h.contentHTML
	loadedHTML := h.loadedHTML
	themeSnap := h.theme
	csp := BuildCSP(h.allowedDomains, h.networkGranted)
	h.mu.RUnlock()

	cssVars := RenderCSSVariablesBlock(themeSnap)
	metaTag := fmt.Sprintf(`<meta http-equiv="Content-Security-Policy" content="%s">`, html.EscapeString(csp))
	tokenStyle := fmt.Sprintf(`<style id="bp-design-tokens">%s</style>`, cssVars)

	if simple || loadedHTML == "" {
		bg := "var(--bp-canvas, transparent)"
		if transparent {
			bg = "transparent"
		}
		return fmt.Sprintf(
			`<!doctype html><html data-bp-theme="%s" data-bp-surface="%s" data-bp-locale="%s"><head><meta charset="utf-8">%s%s<style>html,body{margin:0;padding:0;background:%s;color:var(--bp-text-primary,#fff);font-family:var(--bp-font-sans,sans-serif);}%s</style></head><body>%s</body></html>`,
			html.EscapeString(themeSnap.Theme),
			html.EscapeString(themeSnap.Surface),
			html.EscapeString(themeSnap.Locale),
			metaTag,
			tokenStyle,
			bg,
			styleCSS,
			contentHTML,
		)
	}

	// Inject CSP meta + CSS tokens into <head> if present.
	inject := metaTag + tokenStyle
	lower := strings.ToLower(loadedHTML)
	if idx := strings.Index(lower, "<head>"); idx >= 0 {
		pos := idx + len("<head>")
		return loadedHTML[:pos] + inject + loadedHTML[pos:]
	}
	return inject + loadedHTML
}

// ServeHTTP serves the `beeplayer-plugin://<origin>/` endpoints with CallerPage verification,
// strict CSP headers, symlink-safe static assets, RPC, surface controls, and batched log ingestion.
func (h *WebViewSurfaceHost) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h.mu.RLock()
	boundPage := h.boundPage
	callerFn := h.callerPageFn
	csp := BuildCSP(h.allowedDomains, h.networkGranted)
	h.mu.RUnlock()

	// Enforce CallerPage isolation whenever a native page is bound.
	if boundPage != nil && callerFn != nil {
		if callerFn(r.Context()) != boundPage {
			http.NotFound(w, r)
			return
		}
	}

	w.Header().Set("Content-Security-Policy", csp)
	w.Header().Set("X-Content-Type-Options", "nosniff")

	switch {
	case r.Method == http.MethodPost && r.URL.Path == "/.beeplayer-message":
		var msg surfacePageMessage
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&msg); err != nil || msg.Name == "" {
			http.Error(w, "invalid plugin message", http.StatusBadRequest)
			return
		}
		var data any
		if len(msg.Data) > 0 && json.Unmarshal(msg.Data, &data) != nil {
			http.Error(w, "invalid plugin message payload", http.StatusBadRequest)
			return
		}
		h.dispatchMessage(msg.Name, data)
		w.WriteHeader(http.StatusNoContent)

	case r.Method == http.MethodPost && r.URL.Path == "/.beeplayer-rpc":
		var req WebViewRPCRequest
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil || req.Method == "" {
			http.Error(w, "invalid rpc request", http.StatusBadRequest)
			return
		}
		req.PluginID = h.PluginID
		req.SurfaceID = h.SurfaceID
		if req.TraceID == "" {
			req.TraceID = nextTraceID()
		}
		h.mu.RLock()
		handler := h.onInvoke
		h.mu.RUnlock()

		w.Header().Set("Content-Type", "application/json")
		if handler == nil {
			w.WriteHeader(http.StatusNotImplemented)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"error":   "RPC handler not configured",
				"traceId": req.TraceID,
			})
			return
		}
		res, err := handler(req)
		if err != nil {
			w.WriteHeader(http.StatusInternalServerError)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"error":   err.Error(),
				"traceId": req.TraceID,
			})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"result":  res,
			"traceId": req.TraceID,
		})

	case r.Method == http.MethodPost && r.URL.Path == "/.beeplayer-log":
		var body struct {
			Entries []WebViewLogEntry `json:"entries"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&body); err != nil {
			http.Error(w, "invalid log batch", http.StatusBadRequest)
			return
		}
		h.mu.RLock()
		logCb := h.onWebViewLog
		h.mu.RUnlock()
		if logCb != nil {
			for _, e := range body.Entries {
				e.PluginID = h.PluginID
				e.SurfaceID = h.SurfaceID
				logCb(e)
			}
		}
		w.WriteHeader(http.StatusNoContent)

	case r.Method == http.MethodPost && r.URL.Path == "/.beeplayer-surface":
		var ctrl struct {
			Action  string          `json:"action"`
			Payload json.RawMessage `json:"payload"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 256<<10)).Decode(&ctrl); err != nil {
			http.Error(w, "invalid surface control", http.StatusBadRequest)
			return
		}
		h.handleSurfaceControl(ctrl.Action, ctrl.Payload)
		w.WriteHeader(http.StatusNoContent)

	case (r.Method == http.MethodGet || r.Method == http.MethodHead) && r.URL.Path == "/.beeplayer-content":
		doc := h.RenderedHTML()
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		if r.Method == http.MethodGet {
			_, _ = io.WriteString(w, doc)
		}

	case r.Method == http.MethodGet || r.Method == http.MethodHead:
		name := strings.TrimPrefix(r.URL.Path, "/")
		f, err := h.openAsset(name)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		defer f.Close()
		info, err := f.Stat()
		if err != nil {
			http.NotFound(w, r)
			return
		}
		http.ServeContent(w, r, name, info.ModTime(), f)

	default:
		w.WriteHeader(http.StatusMethodNotAllowed)
	}
}

func (h *WebViewSurfaceHost) dispatchMessage(name string, data any) {
	h.mu.RLock()
	primary := h.onMessage
	extra := make([]func(string, any), 0, len(h.listeners))
	for _, fn := range h.listeners {
		extra = append(extra, fn)
	}
	h.mu.RUnlock()
	if primary != nil {
		primary(name, data)
	}
	for _, fn := range extra {
		fn(name, data)
	}
}

func (h *WebViewSurfaceHost) handleSurfaceControl(action string, raw json.RawMessage) {
	switch action {
	case "setAutoHeight":
		var p struct {
			Height float32 `json:"height"`
		}
		if json.Unmarshal(raw, &p) == nil {
			clamped := ClampAutoHeight(p.Height)
			h.mu.Lock()
			h.autoHeight = clamped
			cb := h.onAutoHeight
			h.mu.Unlock()
			if cb != nil {
				cb(clamped)
			}
		}
	case "setClickable":
		var p struct {
			Clickable bool `json:"clickable"`
		}
		if json.Unmarshal(raw, &p) == nil {
			h.SetClickable(p.Clickable)
		}
	case "setHitRegions":
		var p struct {
			Rects []HitRect `json:"rects"`
		}
		if json.Unmarshal(raw, &p) == nil {
			h.SetHitRegions(p.Rects)
		}
	case "navigate":
		var p struct {
			Route string `json:"route"`
		}
		if json.Unmarshal(raw, &p) == nil {
			h.SetRoute(p.Route)
			h.mu.RLock()
			cb := h.onNavigate
			h.mu.RUnlock()
			if cb != nil {
				cb(p.Route)
			}
		}
	case "close":
		h.mu.RLock()
		cb := h.onClose
		h.mu.RUnlock()
		if cb != nil {
			cb()
		}
	}
}

// ---------------------------------------------------------------------------
// SurfacePool: Lazy Mount + WebView LRU Suspension Pool
// ---------------------------------------------------------------------------

// SurfacePoolConfig configures WebView LRU suspension thresholds and mount factory.
type SurfacePoolConfig struct {
	MaxActive   int                                              // default 6
	IdleTimeout time.Duration                                    // default 180s
	Now         func() time.Time                                 // injectable clock for tests
	MountFn     func(h *WebViewSurfaceHost) (NativeSurfaceHandle, error)
}

// SurfacePool manages lazy mounting and LRU idle suspension of WebView surfaces.
type SurfacePool struct {
	mu          sync.Mutex
	maxActive   int
	idleTimeout time.Duration
	nowFn       func() time.Time
	mountFn     func(h *WebViewSurfaceHost) (NativeSurfaceHandle, error)
	surfaces    map[string]*WebViewSurfaceHost // key = pluginID + "::" + surfaceID
}

// NewSurfacePool constructs a SurfacePool with defaults (MaxActive=6, IdleTimeout=180s).
func NewSurfacePool(cfg SurfacePoolConfig) *SurfacePool {
	if cfg.MaxActive <= 0 {
		cfg.MaxActive = DefaultMaxActiveWebViews
	}
	if cfg.IdleTimeout <= 0 {
		cfg.IdleTimeout = DefaultWebViewIdleTTL
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	return &SurfacePool{
		maxActive:   cfg.MaxActive,
		idleTimeout: cfg.IdleTimeout,
		nowFn:       cfg.Now,
		mountFn:     cfg.MountFn,
		surfaces:    make(map[string]*WebViewSurfaceHost),
	}
}

func surfacePoolKey(pluginID, surfaceID string) string {
	return pluginID + "::" + surfaceID
}

// Register adds a WebViewSurfaceHost to the pool without eagerly creating its native WebView.
func (p *SurfacePool) Register(host *WebViewSurfaceHost) {
	if host == nil {
		return
	}
	p.mu.Lock()
	p.surfaces[surfacePoolKey(host.PluginID, host.SurfaceID)] = host
	p.mu.Unlock()
}

// Get retrieves a registered surface host.
func (p *SurfacePool) Get(pluginID, surfaceID string) (*WebViewSurfaceHost, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	h, ok := p.surfaces[surfacePoolKey(pluginID, surfaceID)]
	return h, ok
}

// MarkVisible marks a surface visible, lazily mounting or restoring its native WebView,
// and evicting least-recently-used hidden surfaces if active count exceeds MaxActive.
func (p *SurfacePool) MarkVisible(pluginID, surfaceID string) error {
	p.mu.Lock()
	h, ok := p.surfaces[surfacePoolKey(pluginID, surfaceID)]
	now := p.nowFn()
	mountFn := p.mountFn
	p.mu.Unlock()
	if !ok {
		return fmt.Errorf("surface %s/%s not registered", pluginID, surfaceID)
	}

	h.mu.Lock()
	wasSuspended := h.suspended
	alreadyMounted := h.mounted && h.handle != nil && !h.handle.IsDestroyed()
	h.visible = true
	h.lastActiveAt = now
	h.hiddenAt = time.Time{}
	h.mu.Unlock()

	if !alreadyMounted && mountFn != nil {
		handle, err := mountFn(h)
		if err != nil {
			return err
		}
		h.BindNativeHandle(handle)
		if wasSuspended {
			h.mu.Lock()
			h.restoreCount++
			h.mu.Unlock()
		}
	}

	p.EvictIfNeeded()
	return nil
}

// MarkHidden marks a surface hidden and records its idle start time.
func (p *SurfacePool) MarkHidden(pluginID, surfaceID string) {
	p.mu.Lock()
	h, ok := p.surfaces[surfacePoolKey(pluginID, surfaceID)]
	now := p.nowFn()
	p.mu.Unlock()
	if !ok {
		return
	}
	h.mu.Lock()
	h.visible = false
	h.hiddenAt = now
	h.mu.Unlock()
}

// ActiveCount returns the number of currently mounted (non-suspended) WebView surfaces.
func (p *SurfacePool) ActiveCount() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	count := 0
	for _, h := range p.surfaces {
		h.mu.RLock()
		if h.mounted {
			count++
		}
		h.mu.RUnlock()
	}
	return count
}

// EvictIfNeeded suspends least-recently-used hidden non-exempt surfaces until ActiveCount <= MaxActive.
func (p *SurfacePool) EvictIfNeeded() int {
	p.mu.Lock()
	maxActive := p.maxActive
	all := make([]*WebViewSurfaceHost, 0, len(p.surfaces))
	for _, h := range p.surfaces {
		all = append(all, h)
	}
	p.mu.Unlock()

	active := 0
	type candidate struct {
		host     *WebViewSurfaceHost
		lastUsed time.Time
	}
	var cands []candidate
	for _, h := range all {
		h.mu.RLock()
		mounted := h.mounted
		visible := h.visible
		exempt := h.exemptFromSuspend
		lastUsed := h.lastActiveAt
		h.mu.RUnlock()
		if mounted {
			active++
			if !visible && !exempt {
				cands = append(cands, candidate{host: h, lastUsed: lastUsed})
			}
		}
	}

	if active <= maxActive || len(cands) == 0 {
		return 0
	}
	slices.SortFunc(cands, func(a, b candidate) int {
		if a.lastUsed.Before(b.lastUsed) {
			return -1
		}
		if a.lastUsed.After(b.lastUsed) {
			return 1
		}
		return strings.Compare(a.host.SurfaceID, b.host.SurfaceID)
	})

	suspended := 0
	for _, c := range cands {
		if active <= maxActive {
			break
		}
		c.host.Suspend()
		active--
		suspended++
	}
	return suspended
}

// SweepIdle suspends any hidden non-exempt surface whose idle duration exceeds IdleTimeout.
func (p *SurfacePool) SweepIdle() int {
	p.mu.Lock()
	now := p.nowFn()
	ttl := p.idleTimeout
	all := make([]*WebViewSurfaceHost, 0, len(p.surfaces))
	for _, h := range p.surfaces {
		all = append(all, h)
	}
	p.mu.Unlock()

	suspended := 0
	for _, h := range all {
		h.mu.RLock()
		shouldSuspend := h.mounted && !h.visible && !h.exemptFromSuspend && !h.hiddenAt.IsZero() && now.Sub(h.hiddenAt) >= ttl
		h.mu.RUnlock()
		if shouldSuspend {
			h.Suspend()
			suspended++
		}
	}
	return suspended
}

// SyncThemeAll live-syncs theme tokens to all registered WebView surfaces.
func (p *SurfacePool) SyncThemeAll(snap ThemeSnapshot) {
	p.mu.Lock()
	all := make([]*WebViewSurfaceHost, 0, len(p.surfaces))
	for _, h := range p.surfaces {
		all = append(all, h)
	}
	p.mu.Unlock()
	for _, h := range all {
		h.SetTheme(snap)
	}
}

// UnregisterPlugin disposes and removes all WebView surfaces owned by pluginID.
func (p *SurfacePool) UnregisterPlugin(pluginID string) {
	p.mu.Lock()
	var victims []*WebViewSurfaceHost
	for k, h := range p.surfaces {
		if h.PluginID == pluginID {
			victims = append(victims, h)
			delete(p.surfaces, k)
		}
	}
	p.mu.Unlock()
	for _, h := range victims {
		h.Dispose()
	}
}

// Snapshot returns immutable states for all managed surfaces sorted deterministically.
func (p *SurfacePool) Snapshot() []WebViewSurfaceState {
	p.mu.Lock()
	all := make([]*WebViewSurfaceHost, 0, len(p.surfaces))
	for _, h := range p.surfaces {
		all = append(all, h)
	}
	p.mu.Unlock()
	out := make([]WebViewSurfaceState, len(all))
	for i, h := range all {
		out[i] = h.State()
	}
	slices.SortFunc(out, func(a, b WebViewSurfaceState) int {
		if c := strings.Compare(a.PluginID, b.PluginID); c != 0 {
			return c
		}
		return strings.Compare(a.SurfaceID, b.SurfaceID)
	})
	return out
}
