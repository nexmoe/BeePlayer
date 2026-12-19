package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	mygoui "github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/player"
	"github.com/nexmoe/BeePlayer/internal/plugin"
	beeui "github.com/nexmoe/BeePlayer/internal/ui"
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

	mu          sync.Mutex
	open        bool
	visible     bool
	simple      bool
	clickable   bool
	opacity     float64
	styleCSS    string
	contentHTML string
	loadedHTML  string
	baseURL     string
	props       map[string]any
	frame       [4]float64
	wv          *mygo.WebView
	win         *mygo.Window
	listeners   map[uint64]func(string, any)
	nextID      uint64
}

var (
	_ plugin.OverlayHost          = (*pluginWebHost)(nil)
	_ plugin.SidebarHost          = (*pluginWebHost)(nil)
	_ plugin.StandaloneWindowHost = (*pluginWebHost)(nil)
)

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
	h.baseURL = base
	h.mu.Unlock()
	h.syncPageHTML()
	return nil
}

func (h *pluginWebHost) SimpleMode() error {
	h.mu.Lock()
	h.simple = true
	h.mu.Unlock()
	h.syncPageHTML()
	return nil
}

func (h *pluginWebHost) SetStyle(css string) error {
	h.mu.Lock()
	h.styleCSS = css
	h.mu.Unlock()
	h.syncPageHTML()
	return nil
}

func (h *pluginWebHost) SetContent(body string) error {
	h.mu.Lock()
	h.contentHTML = body
	h.mu.Unlock()
	h.syncPageHTML()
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

func (h *pluginWebHost) syncPageHTML() {
	doc, base := h.renderedHTML()
	if doc == "" {
		return
	}
	h.mu.Lock()
	wv := h.wv
	win := h.win
	h.mu.Unlock()
	if wv != nil && !wv.IsDestroyed() && wv.Page() != nil {
		wv.Page().LoadHTML(doc, base)
	}
	if win != nil && !win.IsDestroyed() && win.Page() != nil {
		win.Page().LoadHTML(doc, base)
	}
}

func (h *pluginWebHost) ensureNativeSurface() {
	if h.app == nil {
		return
	}
	h.mu.Lock()
	if h.wv != nil && !h.wv.IsDestroyed() {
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
	h.mu.Unlock()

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
		})
		if err != nil {
			return
		}
		h.mu.Lock()
		h.wv = wv
		h.mu.Unlock()
		if kind == surfaceSidebar && sess.Sidebar != nil {
			sess.Sidebar.AttachWebView(h.pluginID, wv)
		}
		h.syncPageHTML()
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
			Width:  w,
			Height: ht,
		})
		h.mu.Lock()
		h.win = win
		h.mu.Unlock()
		h.syncPageHTML()
	}
}

func (h *pluginWebHost) Show() error {
	h.mu.Lock()
	h.open = true
	h.visible = true
	h.mu.Unlock()
	if h.app != nil && h.app.uiReady {
		mygo.RunOnMain(func() {
			h.ensureNativeSurface()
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
		mygo.RunOnMain(func() {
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
	h.mu.Unlock()
	return nil
}

func (h *pluginWebHost) SetProperty(key string, val any) error {
	h.mu.Lock()
	h.props[key] = val
	if key == "title" {
		if t, ok := val.(string); ok {
			h.title = t
			if h.win != nil && !h.win.IsDestroyed() {
				h.win.SetTitle(t)
			}
		}
	}
	h.mu.Unlock()
	return nil
}

func (h *pluginWebHost) SetFrame(x, y, w, ht float64) error {
	h.mu.Lock()
	h.frame = [4]float64{x, y, w, ht}
	win := h.win
	h.mu.Unlock()
	if win != nil && !win.IsDestroyed() {
		win.SetBounds(mygo.Rectangle{X: int(x), Y: int(y), Width: int(w), Height: int(ht)})
	}
	return nil
}

func (h *pluginWebHost) PostMessage(name string, payload any) error {
	data, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	js := fmt.Sprintf(`window.dispatchEvent(new CustomEvent(%q, { detail: %s }));`, "iina:"+name, string(data))
	h.mu.Lock()
	wv := h.wv
	win := h.win
	h.mu.Unlock()
	if wv != nil && !wv.IsDestroyed() && wv.Page() != nil {
		_, _ = wv.Page().Eval(js)
	}
	if win != nil && !win.IsDestroyed() && win.Page() != nil {
		_, _ = win.Page().Eval(js)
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
	wv := h.wv
	win := h.win
	h.wv = nil
	h.win = nil
	h.mu.Unlock()
	if wv != nil && !wv.IsDestroyed() {
		_ = wv.Close()
	}
	if win != nil && !win.IsDestroyed() {
		win.Close()
	}
	return nil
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
		Buttons:       []string{"OK", "Cancel"},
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
		Buttons: []string{"OK"},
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
	if u.app.uiReady {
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
		wv := h.wv
		simple := h.simple
		content := h.contentHTML
		h.mu.Unlock()
		if !visible {
			continue
		}
		if wv != nil && !wv.IsDestroyed() {
			mygoui.WebView(wv).Style(
				s.Position(s.Absolute),
				s.Insets(0),
				s.Opacity(float32(opacity)),
			)
		} else if simple && strings.TrimSpace(content) != "" {
			mygoui.Box().Style(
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
