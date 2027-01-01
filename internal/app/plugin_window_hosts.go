package app

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/player"
	"github.com/nexmoe/BeePlayer/internal/plugin"
	"github.com/nexmoe/BeePlayer/internal/pluginui"
	"github.com/nexmoe/BeePlayer/internal/sourceplugin/ytdlp"
	"github.com/nexmoe/BeePlayer/internal/syncv2"
	"github.com/nexmoe/BeePlayer/internal/ui/windows"
)

func (a *Application) attachPlugins(c *player.Core) {
	for _, p := range a.Plugins.Plugins() {
		if p.Available() {
			if err := c.AttachPluginHost(p.Manifest.Identifier); err != nil {
				a.Plugins.Record(plugin.DiagRecord{PluginID: p.Manifest.Identifier, Instance: c.Label(), Level: "error", Source: "lifecycle", Msg: err.Error()})
			}
		}
	}
}

func (a *Application) setPluginSetting(id, key string, value any) error {
	if err := a.Plugins.SetSetting(id, key, value); err != nil {
		return err
	}
	a.resetSubtitleProviderSettingsForPlugin(id)
	a.syncChanged(syncv2.DomainPluginsReview)
	if id == ytdlp.ID {
		a.refreshResolver()
	}
	if w := a.WelcomeWindow; w != nil {
		w.RefreshPluginLayout()
	}
	return nil
}

func (a *Application) pluginsChanged() {
	a.syncStudioPlugin()
	a.refreshInstallableSources()
	a.resolver.Refresh()
	for _, c := range a.Players.All() {
		a.attachPlugins(c)
		c.RefreshPlaybackPlugins()
	}
	if a.SettingsWindow != nil {
		a.SettingsWindow.Plugins().RefreshInstalled()
	}
	if a.Menu != nil {
		a.Menu.Refresh()
	}
	if a.WelcomeWindow != nil {
		a.WelcomeWindow.RefreshPluginLayout()
		a.WelcomeWindow.Refresh()
	}
}

func (a *Application) activatePluginRoute(route string) {
	_ = a.Plugins.TriggerActivation("onRoute:" + route)
	for _, m := range a.PluginSlots.Snapshot().Mutations {
		if m.Surface.Route == route && (m.SlotID == pluginui.SlotWelcomeSidebarNav || m.SlotID == pluginui.SlotWelcomePage) {
			_ = a.Plugins.TriggerActivation("onSlot:" + m.SlotID)
		}
	}
}

func (a *Application) showSettings(page string) {
	_ = a.Plugins.TriggerActivation("onSettingsOpen")
	if a.SettingsWindow == nil {
		a.SettingsWindow = a.newSettingsWindow(Version, Commit, &UpdateController{config: a.Config, version: Version})
	}
	if a.WelcomeWindow != nil {
		a.WelcomeWindow.SetSettingsHost(a.SettingsWindow)
	}
	if !a.uiReady || !mygo.App.IsReady() {
		if a.WelcomeWindow != nil {
			a.WelcomeWindow.OpenSettings(page)
		} else if page != "" {
			a.SettingsWindow.SelectPage(page)
		} else {
			a.SettingsWindow.OnEnterSettings()
		}
		return
	}
	a.showWelcome()
	if a.WelcomeWindow != nil {
		a.WelcomeWindow.OpenSettings(page)
	}
}

func (a *Application) openPluginDevTool(id string) {
	w := a.PluginDevTools[id]
	if w == nil {
		w = windows.NewPluginDevToolWindow(windows.PluginDevToolDeps{
			PluginID: id, Plugins: a.Plugins, Slots: a.PluginSlots, SDUI: a.PluginSDUI, Surfaces: a.PluginSurfaces,
			DiagLog: a.Plugins.DiagLog, Config: a.Config, EvalFunc: a.evalPlugin,
			DataDir: filepath.Join(a.dataDir, "plugin-data"), TempDir: filepath.Join(a.dataDir, "plugins", ".tmp"),
			PreferencesPath: filepath.Join(a.dataDir, "plugins", ".preferences"),
		})
		a.PluginDevTools[id] = w
	}
	if a.uiReady && mygo.App.IsReady() {
		win := w.Show()
		if a.pluginHosts.window("devtool:"+id) == win {
			return
		}
		win.SetTitle(i18n.T("plugin.devtool.title") + " · " + id)
		a.pluginHosts.track("devtool:"+id, win)
		win.OnClosed(func() {
			if a.PluginDevTools[id] == w {
				delete(a.PluginDevTools, id)
			}
		})
	}
}

func (a *Application) evalPlugin(id, label, expr string) (any, error) {
	if label == "" || label == "global" {
		if i := a.Plugins.GlobalInstance(id); i != nil {
			return i.Eval(expr)
		}
	} else if strings.HasPrefix(label, "player-") {
		// A label is shared by all plugins. Never fall back to the only instance.
		if hub := a.Plugins.StateHub(id); hub != nil {
			for _, i := range a.Plugins.PlayerInstances(label) {
				if i.StateHub() == hub {
					return i.Eval(expr)
				}
			}
		}
	}
	return nil, fmt.Errorf("plugin %s instance %q is not running", id, label)
}

func (h *pluginHostsV2) track(id string, w *mygo.Window) {
	if w == nil {
		return
	}
	h.mu.Lock()
	if h.native[id] == w {
		h.mu.Unlock()
		return
	}
	h.native[id] = w
	h.mu.Unlock()
	h.emit("windowOpened", map[string]any{"id": id})
	w.OnFocus(func() { h.emit("windowFocused", map[string]any{"id": id}) })
	w.OnClosed(func() {
		h.mu.Lock()
		current := h.native[id] == w
		if current {
			delete(h.native, id)
		}
		h.mu.Unlock()
		if current && strings.HasPrefix(id, "plugin:") {
			_ = h.a.PluginWindows.CloseWindow(id)
		}
		h.emit("windowClosed", map[string]any{"id": id})
	})
}

func (h *pluginHostsV2) window(id string) *mygo.Window {
	if id == "main" || id == "mini" {
		if c := h.a.Players.Active(); c != nil {
			id += ":" + c.Label()
		}
	}
	h.mu.RLock()
	defer h.mu.RUnlock()
	return h.native[id]
}

func (h *pluginHostsV2) emit(key string, event any) {
	for _, b := range h.list("", "event") {
		if b.key == key {
			go b.invoke(h.ctx, event)
		}
	}
}

func (h *pluginHostsV2) themeSnapshot(style pluginui.SurfaceVisualStyle) pluginui.ThemeSnapshot {
	pref := config.Theme(h.a.Config.Int(config.KeyThemeMaterial))
	dark := pref != config.ThemeLight
	if h.nativeReady.Load() {
		dark = h.dark.Load()
	}
	return h.a.PluginThemes.EffectiveThemeSnapshot(style, pref, dark, i18n.Locale())
}

func (h *pluginHostsV2) themeChanged() {
	snap := h.themeSnapshot(pluginui.SurfaceStyleStudio)
	h.onUI(func() { h.a.PluginSurfaces.SyncThemeAll(snap) })
	h.emit("themeChanged", snap)
}

func (h *pluginHostsV2) addTheme(c plugin.HostCall, t pluginui.ThemePreset) (func(), error) {
	t.PluginID = c.PluginID
	if t.Layout != (pluginui.Layout{}) && c.Instance != "static" && (c.HasPermission == nil || !c.HasPermission(plugin.PermissionUIModify)) {
		return nil, fmt.Errorf("%s: theme layout requires ui-modify", plugin.ERR_PERMISSION_MISSING)
	}
	if e := h.putTheme(t); e != nil {
		return nil, e
	}
	return h.register(&pluginBinding{kind: "theme", key: t.ID, call: c, data: t}, func() {
		// Only release this preset. Other presets and live patches are independent.
		for _, b := range slices.Backward(h.list(c.PluginID, "theme")) {
			if b.key == t.ID {
				_ = h.putTheme(b.data.(pluginui.ThemePreset))
				return
			}
		}
		h.a.PluginThemes.UnregisterTheme(c.PluginID, t.ID)
	}), nil
}

func (h *pluginHostsV2) Theme(_ context.Context, c plugin.HostCall) (plugin.HostResult, error) {
	switch c.Method {
	case "theme.get":
		return result(h.themeSnapshot(pluginui.SurfaceStyleStudio), nil)
	case "theme.onChange":
		return h.bind(c, "event", "themeChanged", c.Callbacks["0"], nil)
	case "theme.register", "theme.registerTheme":
		var t pluginui.ThemePreset
		v := arg(c, 0)
		if str(v) != "" {
			t.ID = str(v)
			v = arg(c, 1)
		}
		if e := decode(v, &t); e != nil {
			return result(nil, e)
		}
		off, e := h.addTheme(c, t)
		return plugin.HostResult{Release: off}, e
	case "theme.reset":
		h.a.PluginThemes.ClearPatch(h.appearanceKey(c))
		return result(nil, nil)
	default:
		var tokens map[string]string
		v := arg(c, 0)
		if m := object(v); m["tokens"] != nil {
			v = m["tokens"]
		}
		if e := decode(v, &tokens); e != nil {
			return result(nil, e)
		}
		warnings, e := h.a.PluginThemes.PatchTokens(h.appearanceKey(c), tokens)
		if e != nil {
			return result(nil, e)
		}
		return result(warnings, nil)
	}
}

func (h *pluginHostsV2) App(ctx context.Context, c plugin.HostCall) (plugin.HostResult, error) {
	switch c.Method {
	case "app.getVersion":
		return result(buildVersion(), nil)
	case "app.getPlatform":
		return result(runtime.GOOS, nil)
	case "app.getLocale":
		return result(i18n.Locale(), nil)
	case "app.listWindows":
		h.mu.RLock()
		ids := slices.Sorted(maps.Keys(h.native))
		h.mu.RUnlock()
		for _, w := range h.a.PluginWindows.Windows() {
			if !slices.Contains(ids, w.Spec.ID) {
				ids = append(ids, w.Spec.ID)
			}
		}
		return result(ids, nil)
	case "app.focusWindow":
		w := h.window(str(arg(c, 0)))
		if w == nil {
			return result(nil, fs.ErrNotExist)
		}
		mygo.App.WhenReady(func() { focusPluginWindow(w) })
		return result(nil, nil)
	case "app.navigate":
		return h.Route(ctx, c)
	case "app.on":
		key := str(arg(c, 0))
		for _, name := range []string{"window-opened", "window-closed", "window-focused", "theme-changed", "locale-changed"} {
			if key == name {
				prefix, rest, _ := strings.Cut(name, "-")
				key = prefix + strings.ToUpper(rest[:1]) + rest[1:]
				break
			}
		}
		return h.bind(c, "event", key, c.Callbacks["1"], nil)
	default:
		key := strings.TrimPrefix(c.Method, "app.on")
		if key == "" {
			return result(nil, fs.ErrInvalid)
		}
		return h.bind(c, "event", strings.ToLower(key[:1])+key[1:], c.Callbacks["0"], nil)
	}
}

func (h *pluginHostsV2) Route(_ context.Context, c plugin.HostCall) (plugin.HostResult, error) {
	spec := object(arg(c, 0))
	key := cmp.Or(str(arg(c, 0)), str(spec["path"]), str(spec["route"]), str(spec["subpath"]))
	switch c.Method {
	case "routes.register", "routes.onDeepLink", "routes.registerDeepLink", "routes.onOAuthCallback":
		key = strings.TrimPrefix(key, "/")
		if key == "" && c.Method == "routes.onOAuthCallback" {
			key = "oauth"
		}
		return h.bind(c, "route", cmp.Or(key, "*"), callback(c, "0", "1", "0.handler", "0.onDeepLink", "0.handle"), nil)
	}
	if !mygo.App.IsReady() {
		return result(nil, errors.New("UI is not ready"))
	}
	mygo.App.WhenReady(func() {
		a := h.a
		if a.closing.Load() || a.WelcomeWindow == nil {
			return
		}
		switch c.Method {
		case "routes.push", "routes.pushRoute":
			a.WelcomeWindow.PushPluginRoute(key)
		case "routes.pop", "routes.popRoute":
			a.WelcomeWindow.PopPluginRoute()
		default:
			if key == "settings" || strings.HasPrefix(key, "settings:") {
				_, page, _ := strings.Cut(key, ":")
				a.showSettings(page)
				return
			}
			a.showWelcome()
			a.WelcomeWindow.NavigatePluginRoute(strings.TrimPrefix(key, "welcome:"))
		}
	})
	return result(nil, nil)
}

func (h *pluginHostsV2) createNativeWindow(spec pluginui.PluginWindowSpec) (pluginui.NativeWindowHandle, error) {
	wh, err := pluginui.DefaultNativeWindowFactory(spec)
	if wh != nil && err == nil {
		win := wh.Window()
		h.track(spec.ID, win)
		if host := spec.WebViewHost; host != nil {
			host.BindNativeHandle(pluginNativePage{win.Page()})
		}
	}
	return wh, err
}

func (h *pluginHostsV2) Window(ctx context.Context, c plugin.HostCall) (plugin.HostResult, error) {
	v := arg(c, 0)
	spec := object(v)
	rawID := cmp.Or(str(v), str(spec["id"]))
	if spec == nil {
		spec = object(arg(c, 1))
	}
	switch c.Method {
	case "dialogs.alert", "dialogs.confirm", "dialogs.prompt":
		title := cmp.Or(str(spec["title"]), str(v), c.PluginID)
		message := cmp.Or(str(spec["message"]), str(arg(c, 1)), str(v))
		u := pluginUtilityHost{h.a}
		if c.Method == "dialogs.confirm" {
			return result(u.Ask(title, message))
		}
		if c.Method == "dialogs.prompt" {
			return result(h.prompt(ctx, c.PluginID, title, message, str(spec["defaultValue"])))
		}
		if !mygo.App.IsReady() {
			return result(nil, errors.New("UI is not ready"))
		}
		_, e := mygo.Dialog.Message(mygo.MessageOptions{Title: title, Message: message, Buttons: []string{i18n.T("common.ok")}})
		return result(nil, e)
	}
	wm := h.a.PluginWindows
	prefix := "plugin:" + c.PluginID + ":"
	id := prefix + strings.TrimPrefix(cmp.Or(rawID, plugin.NewTraceID()), prefix)
	switch c.Method {
	case "windows.show", "windows.focus":
		return result(nil, wm.FocusWindow(id))
	case "windows.close":
		wm.ClosePopover(id)
		return result(nil, wm.CloseWindow(id))
	case "windows.hide":
		if win := h.window(id); win != nil {
			h.onUI(win.Hide)
			return result(nil, nil)
		}
		return result(nil, fs.ErrNotExist)
	case "windows.update":
		mw, ok := wm.GetWindow(id)
		if !ok {
			return result(nil, fs.ErrNotExist)
		}
		bounds := mw.Bounds
		if e := decode(spec, &bounds); e != nil {
			return result(nil, e)
		}
		if title := str(spec["title"]); title != "" {
			if win := h.window(id); win != nil {
				h.onUI(func() { win.SetTitle(title) })
			}
		}
		return result(nil, wm.SetWindowBounds(id, bounds))
	}
	var w pluginui.PluginWindowSpec
	if spec != nil {
		if err := decode(spec, &w); err != nil {
			return result(nil, err)
		}
	}
	w.PluginID = c.PluginID
	w.ID = id
	if w.StateKey != "" {
		w.StateKey = prefix + w.StateKey
	}
	w.ParentWindow = h.window(str(spec["parentWindow"]))
	surface := object(spec["surface"])
	w.SurfaceID = cmp.Or(w.SurfaceID, str(surface["id"]), str(spec["surface"]), rawID, id)
	w.ContentMode = cmp.Or(w.ContentMode, pluginui.WindowContentMode(str(surface["mode"])), pluginui.WindowContentSDUI)
	if w.ContentMode == pluginui.WindowContentWebView {
		w.WebViewHost = h.a.mountPluginWebView(c.PluginID, w.SurfaceID, cmp.Or(str(surface["entry"]), str(spec["entry"])))
		if w.WebViewHost == nil {
			return result(nil, errors.New("missing WebView surface"))
		}
	} else {
		w.SDUISurface = h.a.PluginSDUI.GetOrCreate(c.PluginID, w.SurfaceID)
		w.RenderCtx = pluginui.RenderContext{OnAction: h.a.pluginActionFor(c.Instance), VisualStyle: pluginui.SurfaceStyleStudio}
	}
	switch c.Method {
	case "windows.openSheet", "dialogs.showSheet":
		w.Style = pluginui.WindowStyleSheet
	case "windows.openModal", "dialogs.showModal":
		w.Style = pluginui.WindowStyleModal
	case "windows.openPopover", "dialogs.showPopover":
		_, e := wm.OpenPopover(pluginui.PopoverSpec{ID: id, PluginID: c.PluginID, AnchorID: str(spec["anchorId"]), Width: w.Width, Height: w.Height, SurfaceID: w.SurfaceID, SDUISurface: w.SDUISurface, WebViewHost: w.WebViewHost, ContentMode: w.ContentMode})
		if e != nil {
			return result(nil, e)
		}
		return plugin.HostResult{Value: id, Release: func() { wm.ClosePopover(id) }}, nil
	}
	if _, ok := wm.GetWindow(id); ok {
		if e := wm.FocusWindow(id); e != nil {
			return result(nil, e)
		}
	} else {
		mw, e := wm.CreateWindow(w)
		if e != nil {
			return result(nil, e)
		}
		id = mw.Spec.ID
	}
	off := h.register(&pluginBinding{kind: "window", call: c, key: id, data: w}, func() {
		for _, b := range h.list(c.PluginID, "window") {
			if b.key == id {
				return
			}
		}
		_ = wm.CloseWindow(id)
	})
	return plugin.HostResult{Value: id, Release: off}, nil
}

// WindowManager can receive windows.create while the main thread is in
// RunEntry, or before MyGo starts. Keep the native work on its event queue.
type queuedPluginWindow struct {
	hosts *pluginHostsV2
	spec  pluginui.PluginWindowSpec
}

func (h *pluginHostsV2) createWindow(spec pluginui.PluginWindowSpec) (pluginui.NativeWindowHandle, error) {
	return &queuedPluginWindow{h, spec}, nil
}

func (h *pluginHostsV2) openNative(spec pluginui.PluginWindowSpec) {
	if h.ctx.Err() != nil {
		return
	}
	mw, ok := h.a.PluginWindows.GetWindow(spec.ID)
	if !ok || mw.Spec.WebViewHost != spec.WebViewHost || mw.Spec.SDUISurface != spec.SDUISurface {
		return
	}
	wh, e := h.createNativeWindow(spec)
	if e != nil {
		h.report(plugin.HostCall{PluginID: spec.PluginID, Instance: "host"}, "host.rpc", "ERR_WINDOW_OPEN", e.Error())
		return
	}
	if wh != nil {
		wh.Show()
	}
}

func (q *queuedPluginWindow) Window() *mygo.Window { return q.hosts.window(q.spec.ID) }
func (q *queuedPluginWindow) IsDestroyed() bool    { w := q.Window(); return w != nil && w.IsDestroyed() }
func (q *queuedPluginWindow) Show() {
	if q.hosts.nativeReady.Load() {
		mygo.App.WhenReady(func() {
			if w := q.Window(); w != nil {
				w.Show()
			} else {
				q.hosts.openNative(q.spec)
			}
		})
	}
}

func (q *queuedPluginWindow) post(fn func(*mygo.Window)) {
	if q.hosts.nativeReady.Load() {
		mygo.App.WhenReady(func() {
			if w := q.Window(); w != nil && !w.IsDestroyed() {
				fn(w)
			}
		})
	}
}

// Recreating a plugin window during a soft reload asks to focus the existing
// window. An explicit Focus would bypass MyGo's background launch behavior.
func focusPluginWindow(w *mygo.Window) {
	if mygo.App.ActivationPolicy() == mygo.ActivationPolicyAccessory {
		w.ShowInactive()
		return
	}
	w.Show()
	w.Focus()
}

func (q *queuedPluginWindow) Focus() { q.post(focusPluginWindow) }
func (q *queuedPluginWindow) Hide()  { q.post(func(w *mygo.Window) { w.Hide() }) }
func (q *queuedPluginWindow) Close() {
	// Detach immediately. A replacement can reuse the ID before MyGo
	// delivers the old window's close event.
	h := q.hosts
	h.mu.Lock()
	w := h.native[q.spec.ID]
	delete(h.native, q.spec.ID)
	h.mu.Unlock()
	if w != nil {
		mygo.App.WhenReady(func() {
			if !w.IsDestroyed() {
				w.Close()
			}
		})
	}
}

func (q *queuedPluginWindow) SetTitle(title string) {
	q.post(func(w *mygo.Window) { w.SetTitle(title) })
}

func (q *queuedPluginWindow) SetBounds(b pluginui.WindowBounds) {
	q.post(func(w *mygo.Window) { w.SetBounds(mygo.Rectangle{X: b.X, Y: b.Y, Width: b.Width, Height: b.Height}) })
}

// MyGo's message dialog has no editable field. Use a modal native view and
// let cancellation of the owning JS call dismiss it on the UI thread.
func (h *pluginHostsV2) prompt(ctx context.Context, owner, title, message, initial string) (any, error) {
	if !h.nativeReady.Load() {
		return nil, errors.New("UI is not ready")
	}
	done := make(chan any, 1)
	var win *mygo.Window
	mygo.App.WhenReady(func() {
		if ctx.Err() != nil {
			return
		}
		value := ui.NewSignal(initial)
		var response any
		submit := func() { response = value.Peek(); win.Close() }
		win = mygo.NewWindow(mygo.WindowOptions{
			Title: owner + " · " + title, Width: 420, Height: 200, Modal: true,
			Content: ui.View(func() {
				ui.Column().Style(s.Padding(18), s.Gap(12)).Children(func() {
					ui.Text(message)
					ui.TextInput(value).OnSubmit(submit).Label(title).Style(s.Width(s.Fill))
					ui.Row().Style(s.Gap(8)).Children(func() {
						ui.Button(i18n.T("common.cancel")).OnClick(func() { win.Close() })
						ui.PrimaryButton(i18n.T("common.ok")).OnClick(submit)
					})
				})
			}),
		})
		win.OnClosed(func() { done <- response })
		win.Show()
	})
	select {
	case v := <-done:
		return v, nil
	case <-ctx.Done():
		mygo.App.WhenReady(func() {
			if win != nil && !win.IsDestroyed() {
				win.Close()
			}
		})
		return nil, ctx.Err()
	}
}
