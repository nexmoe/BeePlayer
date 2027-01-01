package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"io/fs"
	"maps"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/protocol"
	s "github.com/egoist/mygo/style"
	mygoui "github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/library"
	"github.com/nexmoe/BeePlayer/internal/player"
	"github.com/nexmoe/BeePlayer/internal/plugin"
	"github.com/nexmoe/BeePlayer/internal/pluginui"
	beeui "github.com/nexmoe/BeePlayer/internal/ui"
	"github.com/nexmoe/BeePlayer/internal/vfs"
)

type pluginSurfaceKind uint8

const (
	surfaceOverlay pluginSurfaceKind = iota
	surfaceSidebar
	surfaceStandalone
)

// pluginWebHost implements plugin.OverlayHost, plugin.SidebarHost, and
// plugin.StandaloneWindowHost for a single (pluginID, root, playerLabel) scope.
type pluginWebHost struct {
	app         *Application
	pluginID    string
	title       string
	root        string
	playerLabel string
	kind        pluginSurfaceKind

	surface      *pluginui.WebViewSurfaceHost
	mu           sync.Mutex
	open         bool
	visible      bool
	simple       bool
	clickable    bool
	opacity      float64
	styleCSS     string
	contentHTML  string
	loadedHTML   string
	asset        string
	origin       string
	page         *mygo.Page
	disposed     bool
	surfaceEpoch uint64
	retire       func()
	baseURL      string
	props        map[string]any
	frame        [4]float64
	wv           *mygo.WebView
	win          *mygo.Window
	listeners    map[uint64]func(string, any)
	nextID       uint64
}

var (
	_ plugin.OverlayHost          = (*pluginWebHost)(nil)
	_ plugin.SidebarHost          = (*pluginWebHost)(nil)
	_ plugin.StandaloneWindowHost = (*pluginWebHost)(nil)
)

// Both hosts allocate surface-N origins. MyGo has one handler per scheme,
// so sharing the v2 scheme would replace its handler and return 404s.
const pluginWebScheme = "beeplayer-plugin-legacy"

type pluginPageMessage struct {
	Name string          `json:"name"`
	Data json.RawMessage `json:"data"`
}

var (
	pluginPageEvent     = mygo.NewEvent[pluginPageMessage]("beeplayer:plugin-message")
	pluginPageRoutes    sync.Map
	pluginPageNext      atomic.Uint64
	registerPluginPages = sync.OnceValue(func() error {
		return protocol.HandleFunc(pluginWebScheme, servePluginPage)
	})
)

func servePluginPage(w http.ResponseWriter, r *http.Request) {
	value, ok := pluginPageRoutes.Load(r.URL.Host)
	if !ok {
		http.NotFound(w, r)
		return
	}
	h := value.(*pluginWebHost)
	h.mu.Lock()
	page := h.page
	h.mu.Unlock()
	if page == nil || mygo.CallerPage(r.Context()) != page {
		http.NotFound(w, r)
		return
	}
	switch {
	case r.Method == http.MethodPost && (r.URL.Path == "/.beeplayer-log" || r.URL.Path == "/.beeplayer-surface"):
		h.surface.ServeHTTP(w, r)
	case r.Method == http.MethodPost && r.URL.Path == "/.beeplayer-message":
		var msg pluginPageMessage
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&msg); err != nil || msg.Name == "" {
			http.Error(w, "invalid plugin message", http.StatusBadRequest)
			return
		}
		var data any
		if len(msg.Data) != 0 && json.Unmarshal(msg.Data, &data) != nil {
			http.Error(w, "invalid plugin message payload", http.StatusBadRequest)
			return
		}
		h.EmitFromPage(msg.Name, data)
		w.WriteHeader(http.StatusNoContent)
	case r.Method == http.MethodGet && r.URL.Path == "/.beeplayer-content":
		doc, _ := h.renderedHTML()
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = io.WriteString(w, doc)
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

func newPluginWebHost(app *Application, pluginID, title, root, playerLabel string, kind pluginSurfaceKind) *pluginWebHost {
	return &pluginWebHost{
		app:         app,
		pluginID:    pluginID,
		title:       title,
		root:        root,
		playerLabel: playerLabel,
		kind:        kind,
		opacity:     1.0,
		clickable:   kind != surfaceOverlay,
		props:       map[string]any{},
		frame:       [4]float64{100, 100, 480, 360},
		listeners:   map[uint64]func(string, any){},
	}
}

// openAsset resolves every component beneath the plugin root, including symlinks.
func (h *pluginWebHost) openAsset(name string) (*os.File, error) {
	if !fs.ValidPath(name) || name == "." {
		return nil, errors.New("invalid plugin asset path")
	}
	root, err := os.OpenRoot(h.root)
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

func (h *pluginWebHost) LoadFile(name string) error {
	f, err := h.openAsset(name)
	if err != nil {
		return err
	}
	defer f.Close()
	data, err := io.ReadAll(f)
	if err != nil {
		return err
	}
	base := "file://" + filepath.ToSlash(filepath.Dir(filepath.Join(h.root, filepath.FromSlash(name)))) + "/"
	h.mu.Lock()
	h.simple = false
	h.loadedHTML = string(data)
	h.asset = name
	h.baseURL = base
	h.mu.Unlock()
	h.updatePage()
	return nil
}

func (h *pluginWebHost) SimpleMode() error {
	h.mu.Lock()
	h.simple = true
	h.mu.Unlock()
	h.updatePage()
	return nil
}

func (h *pluginWebHost) SetStyle(css string) error {
	h.mu.Lock()
	h.styleCSS = css
	h.mu.Unlock()
	h.updatePage()
	return nil
}

func (h *pluginWebHost) SetContent(body string) error {
	h.mu.Lock()
	h.contentHTML = body
	h.mu.Unlock()
	h.updatePage()
	return nil
}

func (h *pluginWebHost) renderedHTML() (string, string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.simple {
		bg := "transparent"
		if h.kind == surfaceStandalone {
			bg = "#1c1c1e"
		}
		doc := fmt.Sprintf(`<!doctype html><html><head><meta charset="utf-8"><style>html,body{margin:0;padding:0;background:%s;color:#fff;font-family:-apple-system,BlinkMacSystemFont,"Segoe UI",sans-serif;}%s</style></head><body>%s</body></html>`, bg, h.styleCSS, h.contentHTML)
		return doc, "file://" + filepath.ToSlash(h.root) + "/"
	}
	return h.loadedHTML, h.baseURL
}

func (h *pluginWebHost) updatePage() {
	if h.app != nil && mygo.App.IsReady() {
		mygo.App.WhenReady(h.syncPageHTML)
	}
}

func (h *pluginWebHost) syncPageHTML() {
	h.mu.Lock()
	page, origin, asset := h.page, h.origin, h.asset
	if h.simple {
		asset = ".beeplayer-content"
	}
	h.mu.Unlock()
	if page != nil && asset != "" {
		page.LoadURL((&url.URL{Scheme: pluginWebScheme, Host: origin, Path: "/" + asset}).String())
	}
}

// bindPage connects an untrusted WebView to only its own plugin host.
func (h *pluginWebHost) bindPage(wv *mygo.WebView, win *mygo.Window, epoch uint64) bool {
	var page *mygo.Page
	if wv != nil {
		page = wv.Page()
	} else {
		page = win.Page()
	}
	if page == nil {
		return false
	}
	origin := fmt.Sprintf("surface-%d", pluginPageNext.Add(1))
	page.OnWillNavigate(func(ev *mygo.NavigateEvent) {
		to, err := url.Parse(ev.URL)
		if err != nil || to.Scheme != pluginWebScheme || to.Host != origin {
			ev.PreventDefault()
		}
	})
	h.mu.Lock()
	if h.disposed || !h.visible || epoch != h.surfaceEpoch {
		h.mu.Unlock()
		return false
	}
	pluginPageRoutes.Delete(h.origin)
	h.wv, h.win, h.page, h.origin = wv, win, page, origin
	pluginPageRoutes.Store(origin, h)
	h.mu.Unlock()
	h.syncPageHTML()
	return true
}

func (h *pluginWebHost) ensureNativeSurface() {
	if h.app == nil || registerPluginPages() != nil {
		return
	}
	h.mu.Lock()
	if !h.visible || h.disposed || h.wv != nil && !h.wv.IsDestroyed() {
		h.mu.Unlock()
		return
	}
	if h.win != nil && !h.win.IsDestroyed() {
		h.mu.Unlock()
		return
	}
	kind := h.kind
	playerLabel := h.playerLabel
	title := h.title
	frame := h.frame
	epoch := h.surfaceEpoch
	if h.surface == nil {
		id := fmt.Sprintf("%s:%d", playerLabel, kind)
		h.surface = pluginui.NewWebViewSurfaceHost(pluginui.SurfaceHostOptions{PluginID: h.pluginID, SurfaceID: id, RootDir: h.root, Clickable: h.clickable, InitialTheme: h.app.pluginHosts.themeSnapshot(pluginui.SurfaceStyleCinema), OnWebViewLog: h.app.webLogger(h.pluginID, id), OnClose: func() { _ = h.Hide() }})
	}
	preload := strings.ReplaceAll(h.surface.PreloadScript(), "beeplayer:pluginui-surface-message", "beeplayer:plugin-message")
	h.mu.Unlock()
	pageOptions := mygo.PageOptions{Untrusted: true, PreloadScript: preload}
	switch kind {
	case surfaceOverlay, surfaceSidebar:
		sess := h.app.sessionByLabel(playerLabel)
		if sess == nil || sess.Main == nil {
			return
		}
		mainW := sess.Main.Window()
		if mainW == nil || mainW.IsDestroyed() {
			return
		}
		wv, err := mainW.NewWebView(mygo.WebViewOptions{
			Transparent: kind == surfaceOverlay,
			Page:        pageOptions,
		})
		if err != nil {
			return
		}
		if !h.bindPage(wv, nil, epoch) {
			_ = wv.Close()
			return
		}
		if kind == surfaceSidebar && sess.Sidebar != nil {
			sess.Sidebar.AttachWebView(h.pluginID, wv)
		}
	case surfaceStandalone:
		w, ht := int(frame[2]), int(frame[3])
		if w <= 0 {
			w = 480
		}
		if ht <= 0 {
			ht = 360
		}
		if title == "" {
			title = h.pluginID
		}
		win := mygo.NewWindow(mygo.WindowOptions{
			Title:  title,
			Page:   pageOptions,
			Hidden: true,
			Width:  w,
			Height: ht,
		})
		if !h.bindPage(nil, win, epoch) {
			win.Close()
		}
	}
}

func (h *pluginWebHost) Show() error {
	h.mu.Lock()
	h.open = true
	h.visible = true
	h.mu.Unlock()
	if h.app != nil && h.app.uiReady {
		mygo.App.WhenReady(func() {
			h.ensureNativeSurface()
			h.mu.Lock()
			visible := h.visible
			h.mu.Unlock()
			if !visible {
				return
			}
			if h.kind == surfaceSidebar {
				if sess := h.app.sessionByLabel(h.playerLabel); sess != nil && sess.Sidebar != nil {
					sess.Sidebar.Show(beeui.SidebarPlugins)
				}
			}
			h.mu.Lock()
			win := h.win
			h.mu.Unlock()
			if win != nil && !win.IsDestroyed() {
				win.Show()
			}
		})
	}
	return nil
}

func (h *pluginWebHost) Hide() error {
	h.mu.Lock()
	h.visible = false
	win := h.win
	h.mu.Unlock()
	if h.app != nil && h.app.uiReady {
		mygo.App.WhenReady(func() {
			if win != nil && !win.IsDestroyed() {
				win.Hide()
			}
		})
	}
	return nil
}

func (h *pluginWebHost) Open(opts map[string]any) error {
	h.mu.Lock()
	for k, v := range opts {
		h.props[k] = v
		if k == "title" {
			if t, ok := v.(string); ok && t != "" {
				h.title = t
			}
		}
	}
	h.open = true
	h.visible = true
	h.mu.Unlock()
	return h.Show()
}

func (h *pluginWebHost) SetOpacity(v float64) error {
	if v < 0 {
		v = 0
	}
	if v > 1 {
		v = 1
	}
	h.mu.Lock()
	h.opacity = v
	h.mu.Unlock()
	return nil
}

func (h *pluginWebHost) SetClickable(v bool) error {
	h.mu.Lock()
	h.clickable = v
	if h.surface != nil {
		h.surface.SetClickable(v)
	}
	h.mu.Unlock()
	return nil
}

func (h *pluginWebHost) SetProperty(key string, val any) error {
	h.mu.Lock()
	h.props[key] = val
	title, ok := val.(string)
	win := h.win
	if key == "title" && ok {
		h.title = title
	}
	h.mu.Unlock()
	if key == "title" && ok && win != nil {
		mygo.App.WhenReady(func() { win.SetTitle(title) })
	}
	return nil
}

func (h *pluginWebHost) SetFrame(x, y, w, ht float64) error {
	h.mu.Lock()
	h.frame = [4]float64{x, y, w, ht}
	win := h.win
	h.mu.Unlock()
	if win != nil && !win.IsDestroyed() {
		mygo.App.WhenReady(func() { win.SetBounds(mygo.Rectangle{X: int(x), Y: int(y), Width: int(w), Height: int(ht)}) })
	}
	return nil
}

func (h *pluginWebHost) PostMessage(name string, payload any) error {
	data, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	if mygo.App.IsReady() {
		mygo.App.WhenReady(func() {
			h.mu.Lock()
			page := h.page
			h.mu.Unlock()
			if page != nil {
				_ = pluginPageEvent.EmitPage(page, pluginPageMessage{Name: name, Data: data})
			}
		})
	}
	return nil
}

// EmitFromPage delivers a message from the WebView page into Go/moejs plugin listeners.
func (h *pluginWebHost) EmitFromPage(name string, payload any) {
	h.mu.Lock()
	fns := make([]func(string, any), 0, len(h.listeners))
	for _, fn := range h.listeners {
		fns = append(fns, fn)
	}
	h.mu.Unlock()
	for _, fn := range fns {
		fn(name, payload)
	}
}

func (h *pluginWebHost) OnMessage(fn func(string, any)) func() {
	h.mu.Lock()
	id := h.nextID
	h.nextID++
	h.listeners[id] = fn
	h.mu.Unlock()
	return func() {
		h.mu.Lock()
		delete(h.listeners, id)
		h.mu.Unlock()
	}
}

func (h *pluginWebHost) IsOpen() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.open
}

func (h *pluginWebHost) Close() error {
	h.mu.Lock()
	h.open = false
	h.visible = false
	h.surfaceEpoch++
	wv := h.wv
	win := h.win
	h.wv = nil
	h.win = nil
	h.page = nil
	pluginPageRoutes.Delete(h.origin)
	h.origin = ""
	h.mu.Unlock()
	if wv != nil || win != nil {
		mygo.App.WhenReady(func() {
			if wv != nil && !wv.IsDestroyed() {
				_ = wv.Close()
			}
			if win != nil && !win.IsDestroyed() {
				win.Close()
			}
		})
	}
	return nil
}

// Dispose releases a host permanently when its plugin instance unloads.
func (h *pluginWebHost) Dispose() error {
	h.mu.Lock()
	retire := h.retire
	h.retire = nil
	h.disposed = true
	if h.surface != nil {
		h.surface.Dispose()
	}
	h.mu.Unlock()
	if retire != nil {
		retire()
	}
	if h.kind == surfaceOverlay && h.app != nil {
		h.app.overlayMu.Lock()
		label := h.playerLabel
		hosts := slices.DeleteFunc(h.app.overlays[label], func(other *pluginWebHost) bool { return h == other })
		if len(hosts) == 0 {
			delete(h.app.overlays, label)
		} else {
			h.app.overlays[label] = hosts
		}
		h.app.overlayMu.Unlock()
	}
	return h.Close()
}

// pluginUtilityHost implements plugin.UIUtilityHost backed by MyGo Dialog, Secrets, Shell, and PlatformExtras.
type pluginUtilityHost struct {
	app *Application
}

var _ plugin.UIUtilityHost = (*pluginUtilityHost)(nil)

func (u *pluginUtilityHost) Ask(title, message string) (bool, error) {
	if !u.app.uiReady {
		return false, nil
	}
	res, err := mygo.Dialog.Message(mygo.MessageOptions{
		Title:         title,
		Message:       message,
		Buttons:       []string{i18n.T("common.ok"), i18n.T("common.cancel")},
		DefaultButton: 0,
		CancelButton:  1,
	})
	if err != nil {
		return false, err
	}
	return res.Button == 0, nil
}

func (u *pluginUtilityHost) Prompt(title, message string) (string, error) {
	if !u.app.uiReady {
		return "", nil
	}
	_, err := mygo.Dialog.Message(mygo.MessageOptions{
		Title:   title,
		Message: message,
		Buttons: []string{i18n.T("common.ok")},
	})
	return "", err
}

func (u *pluginUtilityHost) ChooseFile(_ context.Context, opts map[string]any) ([]string, error) {
	if !u.app.uiReady {
		return nil, nil
	}
	dOpts := mygo.OpenDialogOptions{}
	if t, ok := opts["title"].(string); ok {
		dOpts.Title = t
	}
	if dir, ok := opts["chooseDir"].(bool); ok {
		dOpts.Directory = dir
	}
	if multi, ok := opts["multiple"].(bool); ok {
		dOpts.Multiple = multi
	}
	return mygo.Dialog.Open(dOpts)
}

func (u *pluginUtilityHost) ShowInFinder(path string) error {
	return u.app.Extras.OpenInFileManager(path)
}

func (u *pluginUtilityHost) OpenExternal(raw string) error {
	if strings.TrimSpace(raw) == "" {
		return errors.New("empty URL")
	}
	if !u.app.uiReady {
		return nil
	}
	return mygo.Shell.OpenExternal(raw)
}

func (u *pluginUtilityHost) PreferredLocalizations() []string {
	if u.app != nil && u.app.Config != nil {
		if choice := i18n.NormalizeChoice(u.app.Config.String(config.KeyAppLanguage)); choice != i18n.LangSystem {
			return []string{choice}
		}
	}
	if u.app != nil && u.app.uiReady {
		if loc := mygo.App.Locale(); loc != "" {
			return []string{loc}
		}
	}
	if lang := os.Getenv("LANG"); lang != "" {
		return []string{strings.SplitN(lang, ".", 2)[0]}
	}
	return []string{"en"}
}

func (u *pluginUtilityHost) KeychainRead(key string) (string, error) {
	b, err := u.app.Secrets.Get(key)
	if err != nil {
		return "", err
	}
	return string(b), nil
}

func (u *pluginUtilityHost) KeychainWrite(key, value string) error {
	return u.app.Secrets.Set(key, []byte(value))
}

func (u *pluginUtilityHost) TrashFile(path string) error {
	return u.app.Extras.MoveToTrash(path)
}

func (a *Application) makePluginHosts(m plugin.Manifest, root, playerLabel string) (plugin.OverlayHost, plugin.SidebarHost, plugin.StandaloneWindowHost, plugin.MenuHost) {
	overlay := newPluginWebHost(a, m.Identifier, m.Name, root, playerLabel, surfaceOverlay)
	if m.BeePlayerAPIVersion == plugin.BeePlayerAPIVersionV2 && a.pluginHosts != nil {
		overlay.retire = a.pluginHosts.newLayer(m.Identifier, playerLabel)
	}
	sb := newPluginWebHost(a, m.Identifier, m.Name, root, playerLabel, surfaceSidebar)
	standalone := newPluginWebHost(a, m.Identifier, m.Name, root, playerLabel, surfaceStandalone)

	a.overlayMu.Lock()
	if a.overlays == nil {
		a.overlays = map[string][]*pluginWebHost{}
	}
	a.overlays[playerLabel] = append(a.overlays[playerLabel], overlay)
	a.overlayMu.Unlock()

	menuKey := m.Identifier
	if playerLabel != "" {
		menuKey += ":" + playerLabel
	}
	var mh plugin.MenuHost
	if a.PluginMenus != nil {
		mh = a.PluginMenus.HostFor(menuKey)
	}
	return overlay, sb, standalone, mh
}

func (a *Application) renderPluginOverlays(core *player.Core, _ *mygoui.Context) {
	if core == nil {
		return
	}
	label := core.Label()
	a.overlayMu.RLock()
	hosts := append([]*pluginWebHost(nil), a.overlays[label]...)
	a.overlayMu.RUnlock()

	for _, h := range hosts {
		h.mu.Lock()
		visible := h.visible
		opacity := h.opacity
		clickable := h.clickable
		surface := h.surface
		wv := h.wv
		simple := h.simple
		content := h.contentHTML
		h.mu.Unlock()
		if !visible {
			continue
		}
		if surface != nil {
			state := surface.State()
			clickable = state.Clickable
			if len(state.HitRegions) > 0 && mygo.App.IsReady() {
				if sess := a.sessionByLabel(label); sess != nil {
					if win := sess.Main.Window(); win != nil && !win.IsDestroyed() {
						point := mygo.Screen.CursorScreenPoint()
						x, y := win.Position()
						clickable = surface.ContainsInteractivePoint(float32(point.X-x), float32(point.Y-y))
					}
				}
			}
		}
		if wv != nil && !wv.IsDestroyed() {
			mygoui.WebView(wv).PassThrough(!clickable).IgnoreInput(!clickable).Style(
				s.Position(s.Absolute),
				s.Insets(0),
				s.Opacity(float32(opacity)),
			)
		} else if simple && strings.TrimSpace(content) != "" {
			mygoui.Box().PassThrough(!clickable).IgnoreInput(!clickable).Style(
				s.Position(s.Absolute),
				s.Insets(0),
				s.Opacity(float32(opacity)),
				s.Padding(12),
			).Children(func() {
				mygoui.Text(html.UnescapeString(content)).Style(s.TextColor(s.RGB(255, 255, 255)))
			})
		}
	}
}

func (a *Application) sessionByLabel(label string) *PlayerSession {
	for _, s := range a.Sessions {
		if s != nil && s.Core != nil && s.Core.Label() == label {
			return s
		}
	}
	return nil
}

type scraperHost struct{ app *Application }

func (h scraperHost) RegisterProvider(p library.ScraperProvider) error {
	// Built-in scrapers own their provider IDs in saved media records.
	if builtin := h.app.Plugins.Plugin("io.beeplayer.scraper." + p.ID()); builtin != nil && builtin.Builtin {
		if owner, ok := p.(interface{ PluginID() string }); !ok || owner.PluginID() != builtin.Manifest.Identifier {
			return fs.ErrPermission
		}
	}
	return h.app.media.scrapers.RegisterProvider(p)
}

func (h scraperHost) UnregisterProvider(id string) error {
	return h.app.media.scrapers.UnregisterProvider(id)
}

type sourceHost struct{ app *Application }

func (h sourceHost) Register(p vfs.Provider) error {
	m := &h.app.media
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return fs.ErrClosed
	}
	err := m.sources.Register(p)
	downloads := h.app.Downloads
	m.mu.Unlock()
	if err == nil {
		if downloads != nil {
			downloads.Wake()
		}
		m.changes.notify()
	}
	return err
}

func (h sourceHost) Remove(id string) vfs.Provider {
	p := h.app.media.sources.Remove(id)
	h.app.media.changes.notify()
	return p
}

type danmakuHost struct{ app *Application }

func (h danmakuHost) RegisterProvider(p plugin.DanmakuProvider) error {
	m := &h.app.media
	m.pluginMu.Lock()
	defer m.pluginMu.Unlock()
	if m.danmaku == nil {
		m.danmaku = make(map[string]plugin.DanmakuProvider)
	}
	if _, found := m.danmaku[p.ID]; found {
		return fs.ErrExist
	}
	m.danmaku[p.ID] = p
	return nil
}

func (h danmakuHost) UnregisterProvider(id string) error {
	m := &h.app.media
	m.pluginMu.Lock()
	delete(m.danmaku, id)
	m.pluginMu.Unlock()
	return nil
}

// DanmakuProviders exposes registered match/fetch callbacks to playback surfaces.
func (a *Application) DanmakuProviders() []plugin.DanmakuProvider {
	a.media.pluginMu.RLock()
	defer a.media.pluginMu.RUnlock()
	return slices.Collect(maps.Values(a.media.danmaku))
}

type detailHost struct{ app *Application }

func (h detailHost) RegisterDetailSection(section plugin.DetailSection) error {
	m := &h.app.media
	m.pluginMu.Lock()
	if m.details == nil {
		m.details = make(map[string]plugin.DetailSection)
	}
	if _, found := m.details[section.ID]; found {
		m.pluginMu.Unlock()
		return fs.ErrExist
	}
	m.details[section.ID] = section
	m.pluginMu.Unlock()
	m.changes.notify()
	return nil
}

func (h detailHost) UnregisterDetailSection(id string) error {
	m := &h.app.media
	m.pluginMu.Lock()
	delete(m.details, id)
	m.pluginMu.Unlock()
	m.changes.notify()
	return nil
}
