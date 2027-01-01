package settings

import (
	"encoding/json"
	"fmt"
	"image"
	"maps"
	"math"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/plugin"
	"github.com/nexmoe/BeePlayer/internal/pluginui"
	"github.com/nexmoe/BeePlayer/internal/ui/studio"
	"github.com/nexmoe/BeePlayer/internal/ui/theme"
)

func toThemePalette(sc studio.Colors) theme.Palette {
	base := theme.Light
	if sc.Dark {
		base = theme.Dark
	}
	base.WindowBg = sc.Canvas
	base.SidebarFallbackBg = sc.SidebarBg
	base.SurfaceBg = sc.CardBg
	base.BorderSubtle = sc.CardBorder
	base.ControlBg = sc.MutedBg
	base.ControlHoverBg = sc.HoverBg
	base.TextPrimary = sc.TextPrimary
	base.TextSecondary = sc.TextSecondary
	base.TextMuted = sc.TextMuted
	base.Accent = sc.Brand
	base.Danger = sc.Danger
	return base
}

func permissionTone(level plugin.PermissionLevel) string {
	switch level {
	case plugin.L1:
		return "brand"
	case plugin.L2:
		return "warning"
	case plugin.L3:
		return "positive"
	case plugin.L4:
		return "danger"
	default:
		return ""
	}
}

// ---------------------------------------------------------------------------
// Plugin Preferences Store (.preferences/<id>.json + defaults + reactive sync)
// ---------------------------------------------------------------------------

type pluginPrefSub struct {
	pluginID string
	key      string
	fn       func()
}

type pluginPrefStore struct {
	pluginsDir string

	mu     sync.RWMutex
	stores map[string]map[string]any // pluginID -> key -> value
	loaded map[string]bool
	subSeq uint64
	subs   map[uint64]pluginPrefSub
}

func newPluginPrefStore(pluginsDir string) *pluginPrefStore {
	return &pluginPrefStore{
		pluginsDir: pluginsDir,
		stores:     make(map[string]map[string]any),
		loaded:     make(map[string]bool),
		subs:       make(map[uint64]pluginPrefSub),
	}
}

func (ps *pluginPrefStore) prefsPath(plug *plugin.ManagedPlugin) string {
	if plug == nil || plug.Manifest.Identifier == "" {
		return ""
	}
	base := ps.pluginsDir
	if base == "" && !plug.IsExternal && plug.Root != "" {
		base = filepath.Dir(plug.Root)
	}
	if base == "" {
		return ""
	}
	return filepath.Join(base, ".preferences", plug.Manifest.Identifier+".json")
}

func (ps *pluginPrefStore) ensureLoadedLocked(plug *plugin.ManagedPlugin) map[string]any {
	id := plug.Manifest.Identifier
	if ps.loaded[id] {
		if ps.stores[id] == nil {
			ps.stores[id] = make(map[string]any)
		}
		return ps.stores[id]
	}
	data := make(map[string]any)
	if path := ps.prefsPath(plug); path != "" {
		if raw, err := os.ReadFile(path); err == nil {
			_ = json.Unmarshal(raw, &data)
		}
	}
	if data == nil {
		data = make(map[string]any)
	}
	ps.stores[id] = data
	ps.loaded[id] = true
	return data
}

func (ps *pluginPrefStore) Snapshot(plug *plugin.ManagedPlugin) map[string]any {
	if plug == nil {
		return nil
	}
	ps.mu.Lock()
	data := maps.Clone(ps.ensureLoadedLocked(plug))
	ps.mu.Unlock()

	out := make(map[string]any, len(plug.Manifest.PreferenceDefaults)+len(data))
	for k, v := range plug.Manifest.PreferenceDefaults {
		out[k] = v
	}
	if plug.Manifest.SettingsSchema != nil {
		for _, sec := range plug.Manifest.SettingsSchema.Sections {
			for _, it := range sec.Items {
				if it.Key != "" && it.Type != "secret" && it.Default != nil {
					if _, exists := out[it.Key]; !exists {
						out[it.Key] = it.Default
					}
				}
			}
		}
	}
	for k, v := range data {
		out[k] = v
	}
	return out
}

func (ps *pluginPrefStore) Get(plug *plugin.ManagedPlugin, key string, fallback any) any {
	if plug == nil {
		return fallback
	}
	ps.mu.Lock()
	data := ps.ensureLoadedLocked(plug)
	val, ok := data[key]
	ps.mu.Unlock()
	if ok {
		return val
	}
	if v, exists := plug.Manifest.PreferenceDefaults[key]; exists {
		return v
	}
	if plug.Manifest.SettingsSchema != nil {
		for _, sec := range plug.Manifest.SettingsSchema.Sections {
			for _, it := range sec.Items {
				if it.Key == key && it.Type != "secret" && it.Default != nil {
					return it.Default
				}
			}
		}
	}
	return fallback
}

func (ps *pluginPrefStore) SetMemory(plug *plugin.ManagedPlugin, key string, val any) {
	if plug == nil || key == "" {
		return
	}
	id := plug.Manifest.Identifier
	ps.mu.Lock()
	data := ps.ensureLoadedLocked(plug)
	data[key] = val
	fns := ps.matchingSubsLocked(id, key)
	ps.mu.Unlock()
	for _, fn := range fns {
		fn()
	}
}

// RefreshPluginPreferences publishes values already committed by the host.
func (w *SettingsWindow) RefreshPluginPreferences(plug *plugin.ManagedPlugin, values map[string]any) {
	for key, value := range values {
		w.pluginPrefs.SetMemory(plug, key, value)
	}
}

func (ps *pluginPrefStore) Sync(plug *plugin.ManagedPlugin) error {
	return ps.syncWith(plug, "", nil)
}

func (ps *pluginPrefStore) syncWith(plug *plugin.ManagedPlugin, key string, value any) error {
	if plug == nil {
		return nil
	}
	path := ps.prefsPath(plug)
	if path == "" {
		return nil
	}
	ps.mu.Lock()
	data := maps.Clone(ps.ensureLoadedLocked(plug))
	ps.mu.Unlock()
	if key != "" {
		data[key] = value
	}

	raw, err := json.MarshalIndent(data, "", "  ")
	if err != nil {
		return err
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".prefs-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(raw); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

func (w *SettingsWindow) savePluginSetting(plug *plugin.ManagedPlugin, key string, value any) error {
	// The host may share the plugin's live preference store with its JS
	// instances. Only publish to controls after persistence has succeeded.
	var err error
	if save := w.deps.OnPluginSettingChanged; save != nil {
		err = save(plug.Manifest.Identifier, key, value)
	} else {
		err = w.pluginPrefs.syncWith(plug, key, value)
	}
	if err == nil {
		w.pluginPrefs.SetMemory(plug, key, value)
	}
	return err
}

func (ps *pluginPrefStore) Subscribe(pluginID, key string, fn func()) func() {
	if fn == nil {
		return func() {}
	}
	ps.mu.Lock()
	ps.subSeq++
	id := ps.subSeq
	ps.subs[id] = pluginPrefSub{pluginID: pluginID, key: key, fn: fn}
	ps.mu.Unlock()
	return func() {
		ps.mu.Lock()
		delete(ps.subs, id)
		ps.mu.Unlock()
	}
}

func (ps *pluginPrefStore) matchingSubsLocked(pluginID, key string) []func() {
	var out []func()
	for _, s := range ps.subs {
		if s.pluginID == pluginID && (s.key == "" || s.key == key) {
			out = append(out, s.fn)
		}
	}
	return out
}

func bindPluginPref[T comparable](w *SettingsWindow, rc *renderCtx, plug *plugin.ManagedPlugin, key string, read func() T, raw func(T) any) *ui.Signal[T] {
	sig := ui.NewSignal(read())
	toastID := "settings.plugin.pref:" + plug.Manifest.Identifier + ":" + key
	dispatch := uiDispatcher()
	unsub := w.pluginPrefs.Subscribe(plug.Manifest.Identifier, key, func() {
		dispatch(func() { sig.Set(read()) })
	})
	ui.OnCleanup(unsub)
	ui.Watch(sig.Get, func(v, _ T) {
		// Initial binding, subscriber updates and rollbacks already match
		// the persisted value. None should trigger another write.
		previous := read()
		if v == previous {
			return
		}
		var value any = v
		if raw != nil {
			value = raw(v)
		}
		if err := w.savePluginSetting(plug, key, value); err != nil {
			w.showToast(studio.ToastOptions{
				ID:    toastID,
				Tone:  studio.ToastError,
				Title: i18n.Tf("settings.plugin.saveFailed", map[string]any{"error": err.Error()}),
			})
			sig.Set(previous)
			return
		}
		w.dismissToast(toastID)
	})
	return sig
}

// ---------------------------------------------------------------------------
// Embedded plugin preferences and help
// ---------------------------------------------------------------------------

func (w *SettingsWindow) effectiveThemeSnapshot(sysDark bool, loc string) pluginui.ThemeSnapshot {
	pref := config.ThemeSystem
	if w.deps.Config != nil {
		pref = config.Theme(w.deps.Config.Int(config.KeyThemeMaterial))
	}
	if w.deps.PluginThemes != nil {
		return w.deps.PluginThemes.EffectiveThemeSnapshot(pluginui.SurfaceStyleStudio, pref, sysDark, loc)
	}
	sc := studio.ResolveColors(pref, sysDark)
	return pluginui.CSSDesignTokens(pluginui.SurfaceStyleStudio, sc, toThemePalette(sc), loc)
}

func (ps *PluginPageState) openPluginHelpPage(c *ui.Context, plug *plugin.ManagedPlugin) {
	if plug == nil {
		return
	}
	raw := strings.TrimSpace(plug.Manifest.HelpPage)
	if raw == "" {
		return
	}
	if u, err := url.Parse(raw); err == nil && u.Scheme != "" {
		if (u.Scheme != "http" && u.Scheme != "https") || !ui.SafeToOpen(raw) {
			ps.notifyError(i18n.T("settings.plugin.blockedHelp"))
			return
		}
		if c != nil {
			c.OpenURL(raw)
		} else {
			_ = mygo.Shell.OpenExternal(raw)
		}
		if ps.w.deps.OnOpenPluginPage != nil {
			ps.w.deps.OnOpenPluginPage(plug.Manifest.Identifier, raw)
		}
		return
	}
	ps.openPluginPageSheet(plug, raw, false)
}

func (ps *PluginPageState) openPluginPageSheet(plug *plugin.ManagedPlugin, relPath string, isPreferences bool) {
	if plug == nil || strings.TrimSpace(relPath) == "" {
		return
	}
	ps.disposePageSheetHost()

	sysDark := false
	if ps.w.deps.Config != nil {
		sysDark = config.Theme(ps.w.deps.Config.Int(config.KeyThemeMaterial)) == config.ThemeDark
	}
	snap := ps.w.effectiveThemeSnapshot(sysDark, i18n.Locale())
	surfaceID := "settings.help"
	title := plug.Text(i18n.Locale(), plug.Manifest.Name) + " — " + i18n.T("menu.help")
	if isPreferences {
		surfaceID = "settings.preferences"
		title = plug.Text(i18n.Locale(), plug.Manifest.Name) + " — " + i18n.T("settings.plugin.preferencesTitle")
	}

	var pendingMu sync.Mutex
	pending := map[string]any{}
	setPreference := func(key string, value any) {
		if key != "" {
			pendingMu.Lock()
			pending[key] = value
			pendingMu.Unlock()
		}
	}
	preferences := func() map[string]any {
		pendingMu.Lock()
		defer pendingMu.Unlock()
		values := ps.w.pluginPrefs.Snapshot(plug)
		maps.Copy(values, pending)
		return values
	}
	savePreferences := func() error {
		pendingMu.Lock()
		defer pendingMu.Unlock()
		if len(pending) == 0 {
			return nil
		}
		if save := ps.w.deps.SavePluginPreferences; save != nil {
			if err := save(plug.Manifest.Identifier, pending); err != nil {
				return err
			}
			ps.w.RefreshPluginPreferences(plug, pending)
		} else {
			ps.w.RefreshPluginPreferences(plug, pending)
			if err := ps.w.pluginPrefs.Sync(plug); err != nil {
				return err
			}
		}
		clear(pending)
		return nil
	}

	var host *pluginui.WebViewSurfaceHost
	host = pluginui.NewWebViewSurfaceHost(pluginui.SurfaceHostOptions{
		PluginID:          plug.Manifest.Identifier,
		SurfaceID:         surfaceID,
		RootDir:           plug.Root,
		VisualStyle:       pluginui.SurfaceStyleStudio,
		EnablePreferences: isPreferences,
		NetworkGranted:    plug.Manifest.HasPermission(plugin.PermissionNetwork),
		AllowedDomains:    plug.Manifest.AllowedDomains,
		InitialTheme:      snap,
		OnMessage: func(name string, data any) {
			if !isPreferences {
				return
			}
			switch name {
			case "__bp_pref_set":
				if m, ok := data.(map[string]any); ok {
					key, _ := m["key"].(string)
					setPreference(key, m["value"])
					host.SetState("preferences", preferences())
				}
			case "__bp_pref_sync":
				if err := savePreferences(); err != nil {
					ps.postMain(func() { ps.pageSheetErr.Set(err.Error()) })
				}
			}
		},
		OnInvoke: func(req pluginui.WebViewRPCRequest) (any, error) {
			if req.Method == "i18n.t" {
				params, _ := req.Params.(map[string]any)
				key, _ := params["key"].(string)
				return plug.Text(i18n.Locale(), "$t:"+key), nil
			}
			if !isPreferences {
				return nil, fmt.Errorf("unsupported RPC method %q", req.Method)
			}
			params, _ := req.Params.(map[string]any)
			switch req.Method {
			case "preferences.get":
				key, _ := params["key"].(string)
				return preferences()[key], nil
			case "preferences.set":
				key, _ := params["key"].(string)
				setPreference(key, params["value"])
				return true, nil
			case "preferences.sync":
				return true, savePreferences()
			default:
				return nil, fmt.Errorf("unsupported RPC method %q", req.Method)
			}
		},
		OnClose: func() {
			ps.postMain(func() { ps.closePluginPageSheet() })
		},
	})

	loadErr := host.LoadFile(relPath)
	if isPreferences {
		prefsSnap := preferences()
		host.SetState("preferences", prefsSnap)
		_ = host.PostMessage("__bp_prefs_hydrate", prefsSnap)
	}
	if ps.w.deps.PluginSurfaces != nil {
		ps.w.deps.PluginSurfaces.Register(host)
		_ = ps.w.deps.PluginSurfaces.MarkVisible(plug.Manifest.Identifier, surfaceID)
	}

	var wv *mygo.WebView
	if win := ps.w.Window(); win != nil && !win.IsDestroyed() && mygo.App.IsReady() && loadErr == nil {
		if err := host.MountInWindow(win); err == nil {
			if st := host.State(); st.Mounted {
				// Re-hydrate preferences after native page bind.
				if isPreferences {
					_ = host.PostMessage("__bp_prefs_hydrate", preferences())
				}
			}
		} else {
			loadErr = err
		}
	}

	ps.pageSheetTitle.Set(title)
	ps.pageSheetPlugin.Set(plug.Manifest.Identifier)
	ps.pageSheetPath.Set(relPath)
	ps.pageSheetIsPrefs.Set(isPreferences)
	ps.pageSheetHost.Set(host)
	ps.pageSheetWebView.Set(wv)
	if loadErr != nil {
		ps.pageSheetErr.Set(loadErr.Error())
	} else {
		ps.pageSheetErr.Set("")
	}
	ps.pageSheetOpen.Set(true)

	if ps.w.deps.OnOpenPluginPage != nil {
		ps.w.deps.OnOpenPluginPage(plug.Manifest.Identifier, relPath)
	}
}

func (ps *PluginPageState) disposePageSheetHost() {
	if prevWV := ps.pageSheetWebView.Peek(); prevWV != nil && !prevWV.IsDestroyed() {
		_ = prevWV.Close()
	}
	ps.pageSheetWebView.Set(nil)
	if prev := ps.pageSheetHost.Peek(); prev != nil {
		if ps.w.deps.PluginSurfaces != nil {
			ps.w.deps.PluginSurfaces.MarkHidden(prev.PluginID, prev.SurfaceID)
		}
		prev.Dispose()
		ps.pageSheetHost.Set(nil)
	}
}

func (ps *PluginPageState) closePluginPageSheet() {
	ps.pageSheetOpen.Set(false)
	ps.disposePageSheetHost()
}

func (w *SettingsWindow) renderPluginModals(colors func() kubaiColors) {
	protected := builtinSettingsColors(colors)
	w.renderPluginDialog(protected)
	w.renderPluginPageSheetDialog(colors)
	w.renderPermissionDiffDialog(protected)
}

func (w *SettingsWindow) renderPluginPageSheetDialog(colors func() kubaiColors) {
	ps := w.pluginState
	studioColors := func() studio.Colors { return toStudioColors(colors()) }
	studio.ModalDialog(ps.pageSheetOpen, studioColors, studio.DialogOptions{
		Label: "Plugin WebView Page Sheet",
		TitleFn: func() string {
			return ps.pageSheetTitle.Get()
		},
		SubtitleFn: func() string {
			return fmt.Sprintf("%s · %s", ps.pageSheetPlugin.Get(), ps.pageSheetPath.Get())
		},
		ShowClose:  true,
		CloseLabel: i18n.T("settings.plugin.closePage"),
		OnClose:    func() { ps.closePluginPageSheet() },
		Width:      660,
		Body: func() {
			studio.DialogErrorBanner(ps.pageSheetErr.Get, studioColors, "")

			ui.Dynamic(func() {
				if wv := ps.pageSheetWebView.Get(); wv != nil {
					ui.WebView(wv).
						Label("Embedded Plugin WebView").
						Style(s.Width(s.Fill), s.Height(420), s.Radius(14), s.Overflow(s.Clip))
					return
				}
				host := ps.pageSheetHost.Get()
				if host == nil {
					return
				}
				st := host.State()
				studio.SoftCard("Plugin WebView Host Preview", studioColors, s.Of(s.Height(260), s.Padding(18), s.Gap(10)), func() {
					ui.Row().Style(s.Align(s.Center), s.Gap(6), s.Wrap(true)).Children(func() {
						ui.Badge(pluginui.PluginWebScheme + "://" + st.Origin + "/" + st.Asset).
							Style(kubaiCompactBadgeStyle(colors, "brand"))
						if ps.pageSheetIsPrefs.Get() {
							ui.Badge("window.beeplayer.preferences").Style(kubaiCompactBadgeStyle(colors, "positive"))
						}
					})
					ui.Text(i18n.T("settings.plugin.webReady")).Style(
						s.FontSize(12.5),
						s.LineHeight(1.48),
						s.Dynamic(func() s.Attr { return s.TextColor(colors().textSecondary) }),
					)
				})
			})
		},
	})
}

// ---------------------------------------------------------------------------
// Interactive permission review for development reloads. Package changes
// use the same scope renderer in the digest-bound installation preview.
// ---------------------------------------------------------------------------

func (ps *PluginPageState) ReviewUpgradePermissions(id string, oldPerms, newPerms []string, onApprove func()) bool {
	diff := plugin.DiffPermissions(oldPerms, newPerms)
	if len(diff.Added) == 0 {
		if onApprove != nil {
			onApprove()
		}
		return false
	}
	ps.beginPermissionReview(id, diff, nil, onApprove, nil)
	return true
}

// ConfirmPermissionChange must run off the UI thread, with no manager lock held.
// A closed window, parallel prompt or timeout never grants access.
func (ps *PluginPageState) ConfirmPermissionChange(id string, diff plugin.PermissionDiff, domains ...string) bool {
	if len(domains) == 0 {
		domains = diff.AddedDomains
	}
	if len(diff.Added)+len(domains) == 0 {
		return true
	}
	result := make(chan bool, 1)
	deadline := time.Now().Add(2 * time.Minute)
	if !ps.w.postMainAsync(func() {
		if time.Now().After(deadline) || ps.permDiffOpen.Peek() {
			result <- false
			return
		}
		ps.beginPermissionReview(id, diff, domains, func() { result <- true }, func() { result <- false })
		ps.permDiffRequest = result
	}) {
		return false
	}
	timer := time.NewTimer(time.Until(deadline))
	defer timer.Stop()
	select {
	case granted := <-result:
		return granted
	case <-timer.C:
		ps.w.postMainAsync(func() {
			if ps.permDiffRequest == result {
				ps.finishPermissionReview(false)
			}
		})
		return false
	}
}

func (ps *PluginPageState) beginPermissionReview(id string, diff plugin.PermissionDiff, domains []string, onApprove, onCancel func()) {
	if ps.permDiffOpen.Peek() {
		ps.finishPermissionReview(false)
	}
	ps.permDiffPluginID.Set(id)
	ps.permDiffResult.Set(diff)
	ps.permDiffDomains.Set(slices.Clone(domains))
	ps.permDiffOnApprove = onApprove
	ps.permDiffOnCancel = onCancel
	ps.permDiffOpen.Set(true)
}

func (ps *PluginPageState) finishPermissionReview(approved bool) {
	callback := ps.permDiffOnCancel
	if approved {
		callback = ps.permDiffOnApprove
	}
	ps.permDiffOnApprove = nil
	ps.permDiffOnCancel = nil
	ps.permDiffRequest = nil
	ps.permDiffOpen.Set(false)
	if callback != nil {
		callback()
	}
}

func (w *SettingsWindow) renderPermissionDiffDialog(colors func() kubaiColors) {
	ps := w.pluginState
	studioColors := func() studio.Colors { return toStudioColors(colors()) }
	studio.ModalDialog(ps.permDiffOpen, studioColors, studio.DialogOptions{
		Label: "Permission Upgrade Approval",
		Title: pluginMessage("newAccess"), SubtitleFn: func() string { return ps.dependencyName(ps.permDiffPluginID.Get()) },
		ShowClose: true, ScrollBody: true, Width: 480,
		OnClose: func() { ps.finishPermissionReview(false) },
		Body: func() {
			ui.Dynamic(func() {
				renderPermissionScope(&renderCtx{colors: colors}, ps.permDiffResult.Get().Added, ps.permDiffDomains.Get())
			})
		},
		Footer: func() {
			studio.Button(i18n.T("common.cancel"), studio.ButtonSecondary, studioColors, func() { ps.finishPermissionReview(false) })
			studio.Button(pluginMessage("allowUpdate"), studio.ButtonPrimary, studioColors, func() { ps.finishPermissionReview(true) })
		},
	})
}

func (w *SettingsWindow) renderPluginDeveloperAndSlotsSection(rc *renderCtx) {
	devItem := SwitchRow(
		w.deps.Config,
		config.KeyPluginDeveloperMode,
		i18n.T("settings.plugin.developerMode"),
		i18n.T("settings.plugin.developerModeDesc"),
		"MCP", "Agent", "IPC", "dev",
	)

	ui.Column().Style(s.Width(s.Fill), s.Gap(settingsSectionTitleGap)).Children(func() {
		ui.Box().Style(s.Width(s.Fill), pluginSectionHeaderPad(rc)).Children(func() {
			renderPluginSectionHeading(rc, i18n.T("settings.plugin.developerSystem"))
		})

		renderPluginCardContainer(rc, "Developer & System Card", func() {
			ui.Column().Style(s.Width(s.Fill)).Children(func() {
				// Row 1: Developer Mode switch
				ui.Box().Role(ui.RoleNone).Label("Developer Mode Card").Style(s.Width(s.Fill)).Children(func() {
					cardRC := *rc
					cardRC.iconColumn = false
					devItem.Render(&cardRC)
				})

				cardPadX := rc.cardPadX()
				ui.Box().Style(s.Width(s.Fill), s.Padding(0, cardPadX)).Children(func() {
					ui.Divider().Role(ui.RoleNone).Style(s.Dynamic(func() s.Attr {
						return s.Background(pluginHairlineBg(rc))
					}))
				})

				// Row 2: Modified & Conflicting UI Slots
				ui.Column().Role(ui.RoleNone).Label("UI Slots Overrides Card").Style(s.Width(s.Fill), s.Padding(14, cardPadX), s.Gap(10)).Children(func() {
					ui.Text(i18n.T("settings.plugin.modifiedSlots")).Style(
						s.FontSize(13),
						s.FontWeight(s.Semibold),
						s.Dynamic(func() s.Attr { return s.TextColor(rc.sc().textPrimary) }),
					)
					w.renderUISlotsOverridesBody(rc)
				})

				ui.Box().Style(s.Width(s.Fill), s.Padding(0, cardPadX)).Children(func() {
					ui.Divider().Role(ui.RoleNone).Style(s.Dynamic(func() s.Attr {
						return s.Background(pluginHairlineBg(rc))
					}))
				})

				// Row 3: Protected Chrome summary
				ui.Column().Role(ui.RoleNone).Label("Protected Chrome Card").Style(s.Width(s.Fill), s.Padding(14, cardPadX), s.Gap(8)).Children(func() {
					ui.Text(i18n.T("settings.plugin.protectedChrome")).Style(
						s.FontSize(13),
						s.FontWeight(s.Semibold),
						s.Dynamic(func() s.Attr { return s.TextColor(rc.sc().textPrimary) }),
					)
					ui.Text(i18n.T("settings.plugin.protectedDesc")).Style(
						s.FontSize(12),
						s.LineHeight(1.45),
						s.Dynamic(func() s.Attr { return s.TextColor(rc.sc().textMuted) }),
					)
					ui.Row().Style(s.Width(s.Fill), s.Gap(5), s.Wrap(true)).Children(func() {
						for _, slotID := range []string{
							pluginui.SlotProtectedWindowControls,
							pluginui.SlotProtectedSettingsPlugin,
							pluginui.SlotProtectedPermissionDialog,
							pluginui.SlotProtectedPluginDevTool,
						} {
							ui.Badge(slotID+" · "+i18n.T("settings.plugin.protected")).
								Label("Protected Chrome "+slotID).
								Style(kubaiCompactBadgeStyle(rc.sc, ""), s.Height(20), s.FontSize(10.5))
						}
					})
				})
			})
		})
	})
}

func (w *SettingsWindow) renderUISlotsOverridesBody(rc *renderCtx) {
	ui.Dynamic(func() {
		if w.slotsRev != nil {
			_ = w.slotsRev.Get()
		}
		if w.deps.PluginSlots == nil {
			ui.Text(i18n.T("settings.plugin.noRegistry")).Style(
				s.FontSize(12),
				s.Dynamic(func() s.Attr { return s.TextColor(rc.sc().textMuted) }),
			)
			return
		}

		snap := w.deps.PluginSlots.Snapshot()
		mutsBySlot := make(map[string][]pluginui.SlotMutation)
		slotIDSet := make(map[string]bool)
		for _, m := range snap.Mutations {
			mutsBySlot[m.SlotID] = append(mutsBySlot[m.SlotID], m)
			slotIDSet[m.SlotID] = true
		}
		for sid := range snap.Overrides {
			slotIDSet[sid] = true
		}
		for sid := range snap.Conflicts {
			slotIDSet[sid] = true
		}
		slotIDs := make([]string, 0, len(slotIDSet))
		for sid := range slotIDSet {
			slotIDs = append(slotIDs, sid)
		}
		slices.Sort(slotIDs)

		if len(slotIDs) == 0 {
			ui.Text(i18n.T("settings.plugin.noOverrides")).Style(
				s.FontSize(12),
				s.Dynamic(func() s.Attr { return s.TextColor(rc.sc().textMuted) }),
			)
			return
		}

		for i, sid := range slotIDs {
			slotID := sid
			if i > 0 {
				ui.Divider().Role(ui.RoleNone).Style(s.Width(s.Fill), s.Dynamic(func() s.Attr {
					return s.Background(pluginHairlineBg(rc))
				}))
			}
			muts := mutsBySlot[slotID]
			spec, _ := pluginui.LookupSlotSpec(slotID)
			conflict, hasConflict := snap.Conflicts[slotID]
			overrideWinner, hasOverride := snap.Overrides[slotID]

			var replaceContenders []string
			for _, m := range muts {
				if m.Kind == pluginui.MutationReplace && !slices.Contains(replaceContenders, m.PluginID) {
					replaceContenders = append(replaceContenders, m.PluginID)
				}
			}
			isExclusive := spec.Exclusive || len(replaceContenders) > 0 || hasConflict || hasOverride

			activeWinner := ""
			if hasOverride {
				activeWinner = overrideWinner
				if activeWinner == "" {
					activeWinner = "builtin"
				}
			} else if hasConflict {
				activeWinner = conflict.WinnerPluginID
			} else if len(replaceContenders) > 0 {
				activeWinner = replaceContenders[0]
			}

			ui.Column().
				Label("Slot Row "+slotID).
				Style(s.Width(s.Fill), s.Padding(4, 0), s.Gap(8)).
				Children(func() {
					ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(8), s.Wrap(true)).Children(func() {
						ui.Row().Style(s.Align(s.Center), s.Gap(6), s.Wrap(true)).Children(func() {
							ui.Text(slotID).Style(
								s.FontSize(13),
								s.FontWeight(s.Semibold),
								s.Dynamic(func() s.Attr { return s.TextColor(rc.sc().textPrimary) }),
							)
							if spec.Window != "" {
								ui.Badge(spec.Window).Style(kubaiCompactBadgeStyle(rc.sc, ""))
							}
							if hasConflict && len(conflict.Contenders) > 1 {
								ui.Badge(i18n.T("settings.plugin.conflict")).Style(kubaiCompactBadgeStyle(rc.sc, "warning"))
							}
							if hasOverride {
								ui.Badge(i18n.T("settings.plugin.overridden")).Style(kubaiCompactBadgeStyle(rc.sc, "brand"))
							}
						})

						if isExclusive {
							ui.Button(i18n.T("settings.plugin.restoreDefault")).
								Label(i18n.Tf("settings.plugin.restoreNamed", map[string]any{"name": slotID})).
								Style(kubaiCompactSecondaryBtnStyle(rc.sc)).
								Disabled(func() bool { return !hasOverride }).
								OnClick(func() {
									w.deps.PluginSlots.ResetSlotOverride(slotID)
								})
						}
					})

					// Registered mutations summary
					ui.Row().Style(s.Width(s.Fill), s.Gap(5), s.Wrap(true)).Children(func() {
						for _, m := range muts {
							ui.Badge(fmt.Sprintf("%s · %s (%s)", m.PluginID, m.Kind, m.ID)).
								Style(kubaiCompactBadgeStyle(rc.sc, ""))
						}
					})

					// Exclusive replace winner switcher
					if isExclusive {
						ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(6), s.Wrap(true)).Children(func() {
							ui.Text(i18n.T("settings.plugin.winner")).Style(
								s.FontSize(12),
								s.FontWeight(s.Medium),
								s.Dynamic(func() s.Attr { return s.TextColor(rc.sc().textSecondary) }),
							)
							ui.Badge(activeWinner).
								Label("Active Winner " + slotID).
								Style(kubaiCompactBadgeStyle(rc.sc, "positive"))

							choices := append([]string{"builtin"}, replaceContenders...)
							for _, ch := range choices {
								candidate := ch
								btnText := candidate
								if candidate == "builtin" {
									btnText = i18n.T("settings.plugin.builtInUI")
								}
								isSelected := activeWinner == candidate
								btn := ui.Button(btnText).
									Label(fmt.Sprintf("Select Winner %s %s", slotID, candidate)).
									OnClick(func() {
										w.deps.PluginSlots.SetUserReplaceWinner(slotID, candidate)
									})
								if isSelected {
									btn.Style(kubaiCompactPrimaryBtnStyle(rc.sc))
								} else {
									btn.Style(kubaiCompactSecondaryBtnStyle(rc.sc))
								}
							}
						})
					}
				})
		}
	})
}

// ---------------------------------------------------------------------------
// Declarative settingsSchema & Slot-Contributed Settings Pages / Sections
// ---------------------------------------------------------------------------

func isBuiltinSettingsPageID(id string) bool {
	switch strings.ToLower(strings.TrimSpace(id)) {
	case PageGeneral, PageLibrary, PageDownloads, PageSync,
		PagePlayback, PageUI, PageVideo, PageAudio, PageSubtitles, PageControl, PageKeyBindings,
		PageStorage, PageAssociations, PageNetwork, PagePlugin, PageAdvanced, PageUtilities, "about",
		"cloud-sync", pluginui.SlotProtectedSettingsPlugin, pluginui.AnchorSettingsPagePlugin:
		return true
	}
	return false
}

func allocatePluginPageID(rawID, pluginID string, used map[string]*Page) string {
	candidate := strings.TrimSpace(rawID)
	if candidate == "" || isBuiltinSettingsPageID(candidate) || used[candidate] != nil {
		candidate = "plugin:" + pluginID
	}
	if used[candidate] != nil {
		base := candidate
		if rawID != "" && !isBuiltinSettingsPageID(rawID) {
			candidate = base + ":" + rawID
		}
		for n := 2; used[candidate] != nil; n++ {
			candidate = fmt.Sprintf("%s:%d", base, n)
		}
	}
	return candidate
}

func (w *SettingsWindow) schemaPageID(pluginID string) string {
	pages, _, _ := w.ensurePagesLocale()
	for _, p := range pages {
		if p.schemaPluginID == pluginID {
			return p.ID
		}
	}
	return ""
}

func stripItemIcons(items []*Item) {
	for _, it := range items {
		if it == nil {
			continue
		}
		it.Icon = ""
		stripItemIcons(it.Children)
	}
}

func stripPageItemIcons(p *Page) *Page {
	if p == nil {
		return nil
	}
	for _, sec := range p.Sections {
		if sec != nil {
			stripItemIcons(sec.Items)
		}
	}
	return p
}

func (w *SettingsWindow) pluginPageIconImage(p *plugin.ManagedPlugin) image.Image {
	if p == nil {
		return nil
	}
	if img := p.IconImage(); img != nil {
		return img
	}
	if w.pluginState != nil {
		for _, entry := range w.pluginState.storeEntries.Peek() {
			if entry.ID == p.Manifest.Identifier {
				return installedPluginIcon(p, &entry)
			}
		}
	}
	return nil
}

func pluginSettingsGroup(loc string) string {
	return i18n.In(loc, "settings.plugin.settingsGroup")
}

func (w *SettingsWindow) buildPluginSchemaPages(loc string, used map[string]*Page) []*Page {
	if w.deps.Plugins == nil {
		return nil
	}
	plugins := w.deps.Plugins.Plugins()
	slices.SortFunc(plugins, func(a, b *plugin.ManagedPlugin) int {
		return strings.Compare(a.Manifest.Identifier, b.Manifest.Identifier)
	})

	var out []*Page
	for _, p := range plugins {
		if !hasPluginSettingsPage(p) {
			continue
		}
		if providerID, keyed := p.ProviderInfo(); keyed {
			page := w.providerSettingsPage(p, providerID, loc, used)
			used[page.ID] = page
			out = append(out, page)
			continue
		}
		plug := p
		schema := plug.Manifest.SettingsSchema
		pageID := allocatePluginPageID(schema.Page.ID, plug.Manifest.Identifier, used)
		text := func(value string) string { return plug.Text(loc, value) }
		title := strings.TrimSpace(text(schema.Page.Title))
		if title == "" {
			title = text(plug.Manifest.Name)
		}
		icon := strings.TrimSpace(schema.Page.Icon)
		if icon == "" {
			icon = "plugins"
		}
		group := strings.TrimSpace(text(schema.Page.Group))
		if group == "" {
			group = pluginSettingsGroup(loc)
		}

		sections := make([]*Section, 0, len(schema.Sections))
		for si, sec := range schema.Sections {
			secID := sec.ID
			if secID == "" {
				secID = fmt.Sprintf("sec-%d", si)
			}
			fullSecID := sectionID(pageID, secID)
			items := make([]*Item, 0, len(sec.Items))
			for _, schemaItem := range sec.Items {
				schemaItem.Title = text(schemaItem.Title)
				schemaItem.Description = text(schemaItem.Description)
				schemaItem.Placeholder = text(schemaItem.Placeholder)
				schemaItem.LinkLabel = text(schemaItem.LinkLabel)
				if compiled := w.compileSchemaItem(plug, pageID, schemaItem, loc); compiled != nil {
					items = append(items, compiled)
				}
			}
			sections = append(sections, &Section{
				ID:    fullSecID,
				Title: text(sec.Title),
				Items: items,
			})
		}

		page := &Page{
			schemaPluginID: plug.Manifest.Identifier,
			ID:             pageID,
			Title:          title,
			Icon:           icon,
			IconImage:      w.pluginPageIconImage(plug),
			Group:          group,
			Sections:       sections,
		}
		used[page.ID] = page
		out = append(out, page)
	}
	return out
}

func (w *SettingsWindow) compileSchemaItem(plug *plugin.ManagedPlugin, pageID string, item plugin.SettingsItem, loc string) *Item {
	title := item.Title
	if title == "" {
		title = item.Key
	}
	prefKey := config.Key("plugin:" + plug.Manifest.Identifier + ":" + item.Key)
	kws := make([]string, 0, len(item.Keywords)+4)
	kws = append(kws, item.Keywords...)
	kws = append(kws, plug.Manifest.Name, plug.Manifest.Identifier, item.Key, item.Type)

	it := &Item{
		Title:       title,
		Description: item.Description,
		Keywords:    kws,
		PrefKey:     prefKey,
	}

	switch item.Type {
	case "note":
		it.PrefKey = ""
		var link func(*renderCtx)
		target := strings.TrimSpace(item.LinkURL)
		if u, err := url.Parse(target); err == nil && (u.Scheme == "https" || u.Scheme == "http") && u.Hostname() != "" && u.User == nil && ui.SafeToOpen(target) {
			label := item.LinkLabel
			if label == "" {
				label = target
			}
			link = func(rc *renderCtx) {
				c := ui.Current()
				ui.Button(label).Role(ui.RoleLink).Tooltip(target).
					Style(kubaiCompactSecondaryBtnStyle(rc.sc), s.AlignSelf(s.Start)).
					OnClick(func() { c.OpenURL(target) })
			}
		}
		it.Render = func(rc *renderCtx) { renderSettingsBlock(rc, it, link) }

	case "toggle":
		defVal, _ := item.Default.(bool)
		it.Render = func(rc *renderCtx) {
			sig := bindPluginPref(w, rc, plug, item.Key,
				func() bool {
					v, ok := w.pluginPrefs.Get(plug, item.Key, defVal).(bool)
					if !ok {
						return defVal
					}
					return v
				},
				nil,
			)
			renderRowShell(rc, "", title, item.Description, prefKey, func() {
				settingsSwitch(rc, sig, "").Label(title)
			})
		}

	case "slider":
		minVal, maxVal := item.Min, item.Max
		if maxVal <= minVal {
			minVal, maxVal = 0, 100
		}
		step := item.Step
		defNum := toFloatOr(item.Default, minVal)
		useInt := step >= 1 && step == math.Floor(step)
		it.Render = func(rc *renderCtx) {
			sig := bindPluginPref(w, rc, plug, item.Key,
				func() float64 { return toFloatOr(w.pluginPrefs.Get(plug, item.Key, defNum), defNum) },
				nil,
			)
			renderRowShell(rc, "", title, item.Description, prefKey, func() {
				ui.Badge(func() string {
					v := sig.Get()
					if useInt {
						return fmt.Sprintf("%.0f", v)
					}
					return fmt.Sprintf("%.1f", v)
				}).Style(kubaiBadgeStyle(rc.sc, ""), s.MinWidth(34))
				sl := settingsSlider(rc, prefKey, sig, minVal, maxVal, step)
				if rc.isCompact() {
					sl.Label(title).Style(s.Grow(1), s.MinWidth(0))
				} else {
					sl.Label(title).Style(s.Width(156))
				}
			})
		}

	case "number":
		minVal, maxVal := item.Min, item.Max
		if minVal == 0 && maxVal == 0 {
			minVal, maxVal = -1000000, 1000000
		}
		step := item.Step
		if step <= 0 {
			step = 1
		}
		keepPrec := step != math.Floor(step)
		defNum := toFloatOr(item.Default, minVal)
		it.Render = func(rc *renderCtx) {
			sig := bindPluginPref(w, rc, plug, item.Key,
				func() float64 { return toFloatOr(w.pluginPrefs.Get(plug, item.Key, defNum), defNum) },
				nil,
			)
			renderRowShell(rc, "", title, item.Description, prefKey, func() {
				ui.NumberInput(sig, minVal, maxVal, step, ui.NumberInputOptions{KeepPrecision: keepPrec}).
					Label(title).
					Style(s.Height(30), s.FontFeatures("tnum"))
			})
		}

	case "select":
		type optEntry struct {
			strVal string
			label  string
			rawVal any
		}
		opts := make([]optEntry, 0, len(item.Options))
		values := make([]string, 0, len(item.Options))
		labels := make(map[string]string, len(item.Options))
		rawByVal := make(map[string]any, len(item.Options))
		for _, raw := range item.Options {
			var sv, lbl string
			var rv any
			if m, ok := raw.(map[string]any); ok {
				rv = m["value"]
				sv = fmt.Sprint(rv)
				if l, ok := m["label"].(string); ok && l != "" {
					lbl = plug.Text(loc, l)
				} else {
					lbl = sv
				}
			} else {
				rv = raw
				sv = fmt.Sprint(raw)
				lbl = sv
			}
			opts = append(opts, optEntry{strVal: sv, label: lbl, rawVal: rv})
			values = append(values, sv)
			labels[sv] = lbl
			rawByVal[sv] = rv
			it.Keywords = append(it.Keywords, lbl)
		}
		defStr := ""
		if item.Default != nil {
			defStr = fmt.Sprint(item.Default)
		} else if len(opts) > 0 {
			defStr = opts[0].strVal
		}
		it.Render = func(rc *renderCtx) {
			sig := bindPluginPref(w, rc, plug, item.Key,
				func() string {
					v := w.pluginPrefs.Get(plug, item.Key, defStr)
					if v == nil {
						return defStr
					}
					return fmt.Sprint(v)
				},
				func(v string) any {
					rawVal, ok := rawByVal[v]
					if !ok {
						rawVal = v
					}
					return rawVal
				},
			)
			renderRowShell(rc, "", title, item.Description, prefKey, func() {
				sel := settingsSelectNamed(rc, sig, values, func(v string) string {
					if l, ok := labels[v]; ok {
						return l
					}
					return v
				}).Label(title)
				if rc.isCompact() {
					sel.Style(s.Width(s.Fill), s.MinWidth(0))
				} else {
					sel.Style(s.MinWidth(176), s.MaxWidth(240))
				}
			})
		}

	case "input":
		defStr, _ := item.Default.(string)
		it.Render = func(rc *renderCtx) {
			sig := bindPluginPref(w, rc, plug, item.Key,
				func() string {
					v, _ := w.pluginPrefs.Get(plug, item.Key, defStr).(string)
					return v
				},
				nil,
			)
			renderRowShell(rc, "", title, item.Description, prefKey, func() {
				inp := ui.TextInput(sig).
					Placeholder(item.Placeholder).
					Label(title)
				if rc.isCompact() {
					inp.Style(s.Width(s.Fill), s.MinWidth(0), kubaiInputStyle(rc.sc))
				} else {
					inp.Style(s.Width(220), kubaiInputStyle(rc.sc))
				}
			})
		}

	case "collection-list":
		it.Render = func(rc *renderCtx) { w.renderPluginCollectionList(rc, plug, item, loc) }

	case "textarea":
		defStr, _ := item.Default.(string)
		it.Render = func(rc *renderCtx) {
			saved := bindPluginPref(w, rc, plug, item.Key, func() string {
				v, _ := w.pluginPrefs.Get(plug, item.Key, defStr).(string)
				return v
			}, nil)
			draft := ui.NewSignal(saved.Peek())
			ui.Watch(saved.Get, func(value, _ string) { draft.Set(value) })
			renderRowShell(rc, "", title, item.Description, prefKey, func() {
				ui.Column().Style(s.MinWidth(0), s.Gap(8), s.Dynamic(func() s.Attr {
					if rc.isCompact() {
						return s.Width(s.Fill)
					}
					return s.Width(340)
				})).Children(func() {
					ui.TextArea(draft).Label(title).Style(kubaiInputStyle(rc.sc), s.Width(s.Fill), s.Height(180))
					ui.Button(i18n.In(loc, "common.save")).
						Label(i18n.In(loc, "settings.plugin.saveNamed", map[string]any{"name": title})).
						Style(kubaiCompactPrimaryBtnStyle(rc.sc)).
						Disabled(func() bool { return draft.Get() == saved.Get() }).
						OnClick(func() { saved.Set(draft.Peek()) })
				})
			})
		}

	case "secret":
		secretKey := "plugin:" + plug.Manifest.Identifier + ":" + item.Key
		it.Render = func(rc *renderCtx) {
			var disposed atomic.Bool
			ui.OnCleanup(func() { disposed.Store(true) })
			initVal := ""
			asyncSecrets := w.shouldLoadSecretsAsync()
			if w.deps.Secrets != nil && !asyncSecrets {
				if b, err := w.deps.Secrets.Get(secretKey); err == nil {
					initVal = string(b)
				}
			}
			sig := ui.NewSignal(initVal)
			if w.deps.Secrets != nil && asyncSecrets {
				secrets := w.deps.Secrets
				go func() {
					if b, err := secrets.Get(secretKey); err == nil {
						val := string(b)
						w.postMainAsync(func() {
							if !disposed.Load() && sig.Peek() == "" {
								sig.Set(val)
							}
						})
					}
				}()
			}
			renderRowShell(rc, "", title, item.Description, prefKey, func() {
				inp := ui.TextInput(sig).
					Password(true).
					Placeholder(item.Placeholder).
					Label(title)
				if rc.isCompact() {
					inp.Style(s.Grow(1), s.MinWidth(120), kubaiInputStyle(rc.sc))
				} else {
					inp.Style(s.Width(176), kubaiInputStyle(rc.sc))
				}
				ui.Button(i18n.In(loc, "common.save")).
					Label(i18n.In(loc, "settings.plugin.saveNamed", map[string]any{"name": title})).
					Style(kubaiCompactPrimaryBtnStyle(rc.sc)).
					OnClick(func() {
						if w.deps.Secrets == nil {
							return
						}
						val := strings.TrimSpace(sig.Peek())
						secrets := w.deps.Secrets
						run := func() {
							if val == "" {
								_ = secrets.Delete(secretKey)
							} else {
								_ = secrets.Set(secretKey, []byte(val))
							}
						}
						if w.shouldLoadSecretsAsync() {
							go run()
							return
						}
						run()
					})
				ui.Button(i18n.In(loc, "common.clear")).
					Label(i18n.In(loc, "settings.plugin.clearNamed", map[string]any{"name": title})).
					Style(kubaiCompactSecondaryBtnStyle(rc.sc)).
					OnClick(func() {
						sig.Set("")
						if w.deps.Secrets == nil {
							return
						}
						secrets := w.deps.Secrets
						if w.shouldLoadSecretsAsync() {
							go func() { _ = secrets.Delete(secretKey) }()
							return
						}
						_ = secrets.Delete(secretKey)
					})
			})
		}

	case "path":
		defStr, _ := item.Default.(string)
		it.Render = func(rc *renderCtx) {
			sig := bindPluginPref(w, rc, plug, item.Key,
				func() string {
					v, _ := w.pluginPrefs.Get(plug, item.Key, defStr).(string)
					return v
				},
				nil,
			)
			renderRowShell(rc, "", title, item.Description, prefKey, func() {
				inp := ui.TextInput(sig).
					Placeholder(item.Placeholder).
					Label(title)
				if rc.isCompact() {
					inp.Style(s.Grow(1), s.MinWidth(120), kubaiInputStyle(rc.sc))
				} else {
					inp.Style(s.Width(180), kubaiInputStyle(rc.sc))
				}
				ui.Button(i18n.T("common.choose")).
					Label(i18n.T("common.choose") + " — " + title).
					Style(kubaiSecondaryBtnStyle(rc.sc)).
					OnClick(func() {
						if !mygo.App.IsReady() {
							return
						}
						go func() {
							paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
								Parent: w.Window(),
								Title:  title,
							})
							if err == nil && len(paths) > 0 && paths[0] != "" {
								w.postMain(func() { sig.Set(paths[0]) })
							}
						}()
					})
			})
		}

	case "button":
		if tool := w.deps.PluginTools[plug.Manifest.Identifier]; tool != nil && item.Action == "manageExecutable" {
			it.Render = func(rc *renderCtx) { w.renderPluginExecutable(rc, plug, tool, loc, item) }
			break
		}
		btnLabel := item.Placeholder
		if btnLabel == "" {
			btnLabel = title
		}
		if btnLabel == "" {
			btnLabel = i18n.In(loc, "keybind.cmd.run")
		}
		it.Render = func(rc *renderCtx) {
			renderRowShell(rc, "", title, item.Description, prefKey, func() {
				ui.Button(btnLabel).
					Label(btnLabel).
					Style(kubaiSecondaryBtnStyle(rc.sc)).
					OnClick(func() {
						if w.deps.OnPluginAction != nil {
							act := item.Action
							if act == "" {
								act = item.Key
							}
							w.deps.OnPluginAction(pluginui.ActionEvent{
								PluginID:  plug.Manifest.Identifier,
								SurfaceID: "settings.schema." + pageID,
								Action:    act,
								Payload:   map[string]any{"key": item.Key},
							})
						}
					})
			})
		}

	case "color":
		defStr, _ := item.Default.(string)
		placeholder := item.Placeholder
		if placeholder == "" {
			placeholder = "#5393FF"
		}
		it.Render = func(rc *renderCtx) {
			sig := bindPluginPref(w, rc, plug, item.Key,
				func() string {
					v, _ := w.pluginPrefs.Get(plug, item.Key, defStr).(string)
					return v
				},
				nil,
			)
			renderRowShell(rc, "", title, item.Description, prefKey, func() {
				ui.Box().
					Label("Color Swatch "+title).
					Style(
						s.Width(24),
						s.Height(24),
						s.Radius(6),
						s.BorderWidth(1),
						s.NoShrink(true),
						s.Dynamic(func() s.Attr {
							sc := rc.sc()
							bg := sc.mutedBg
							if c, err := s.ParseHex(strings.TrimSpace(sig.Get())); err == nil {
								bg = c
							}
							return s.Of(s.Background(bg), s.BorderColor(sc.cardBorder))
						}),
					)
				inp := ui.TextInput(sig).
					Placeholder(placeholder).
					Label(title)
				if rc.isCompact() {
					inp.Style(s.Grow(1), s.MinWidth(100), kubaiInputStyle(rc.sc))
				} else {
					inp.Style(s.Width(130), kubaiInputStyle(rc.sc))
				}
			})
		}

	default:
		return nil
	}

	return it
}

func (w *SettingsWindow) buildSlotSettingsPages(loc string, used map[string]*Page) []*Page {
	if w.deps.PluginSlots == nil {
		return nil
	}
	resolved := w.deps.PluginSlots.ResolveSlot(pluginui.SlotSettingsPages, nil, nil)
	var out []*Page
	for _, it := range resolved.Items {
		if it.Mutation == nil {
			continue
		}
		mut := *it.Mutation
		rawID := mut.Surface.Route
		if rawID == "" {
			rawID = mut.ID
		}
		pageID := allocatePluginPageID(rawID, mut.PluginID, used)
		title := strings.TrimSpace(mut.Surface.Title)
		if title == "" {
			title = mut.ID
		}
		icon := strings.TrimSpace(mut.Surface.Icon)
		if icon == "" {
			icon = "plugins"
		}
		group := strings.TrimSpace(mut.Surface.Group)
		if group == "" {
			group = pluginSettingsGroup(loc)
		}
		surfID := mut.Surface.SurfaceID
		if surfID == "" {
			surfID = mut.ID
		}

		var iconImg image.Image
		if w.deps.Plugins != nil {
			iconImg = w.pluginPageIconImage(w.deps.Plugins.Plugin(mut.PluginID))
		}
		page := &Page{
			ID:        pageID,
			Title:     title,
			Icon:      icon,
			IconImage: iconImg,
			Group:     group,
			Sections: []*Section{
				{
					ID:        sectionID(pageID, mut.ID),
					Frameless: true,
					Items: []*Item{
						{
							Title:       title,
							Description: mut.Surface.Subtitle,
							Keywords:    []string{mut.PluginID, mut.ID, title, surfID},
							Render: func(rc *renderCtx) {
								w.renderPluginSlotSurface(rc, mut.PluginID, surfID, mut.Surface)
							},
						},
					},
				},
			},
		}
		used[page.ID] = page
		out = append(out, page)
	}
	return out
}

func (w *SettingsWindow) appendSlotPageSections(loc string, pages []*Page) {
	if w.deps.PluginSlots == nil {
		return
	}
	for _, p := range pages {
		// Protected Chrome: PagePlugin can never receive slot sections or mutations.
		if p == nil || p.ID == PagePlugin {
			continue
		}
		slotID := pluginui.SettingsPageSectionsSlot(p.ID)
		resolved := w.deps.PluginSlots.ResolveSlot(slotID, nil, nil)
		for _, it := range resolved.Items {
			if it.Mutation == nil {
				continue
			}
			mut := *it.Mutation
			surfID := mut.Surface.SurfaceID
			if surfID == "" {
				surfID = mut.ID
			}
			secTitle := mut.Surface.Title
			if secTitle == "" {
				secTitle = mut.PluginID
			}
			p.Sections = append(p.Sections, &Section{
				ID:        sectionID(p.ID, "plugin-"+mut.PluginID+"-"+mut.ID),
				Title:     secTitle,
				Frameless: mut.Surface.Mode == pluginui.SurfaceModeSDUI || mut.Surface.Mode == "",
				Items: []*Item{
					{
						Title:       secTitle,
						Description: mut.Surface.Subtitle,
						Keywords:    []string{mut.PluginID, mut.ID, p.ID, surfID},
						Render: func(rc *renderCtx) {
							w.renderPluginSlotSurface(rc, mut.PluginID, surfID, mut.Surface)
						},
					},
				},
			})
		}
	}
}

func (w *SettingsWindow) renderPluginSlotSurface(rc *renderCtx, pluginID, surfaceID string, spec pluginui.SurfaceSpec) {
	if spec.Mode == pluginui.SurfaceModeWebView {
		host := w.ensureEmbeddedWebViewHost(pluginID, surfaceID, spec.Entry)
		st := host.State()
		studio.StudioCard(
			"Plugin WebView Section "+pluginID+" "+surfaceID,
			func() studio.Colors { return toStudioColors(rc.sc()) },
			studioCardLightShadowAttr(rc.sc),
			func() {
				ui.Column().Style(s.Width(s.Fill), s.Padding(14, 16), s.Gap(8)).Children(func() {
					ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween)).Children(func() {
						title := spec.Title
						if title == "" {
							title = surfaceID
						}
						ui.Text(title).Style(
							s.FontSize(13),
							s.FontWeight(s.Semibold),
							s.Dynamic(func() s.Attr { return s.TextColor(rc.sc().textPrimary) }),
						)
						ui.Badge(pluginui.PluginWebScheme + "://" + st.Origin + "/" + st.Asset).
							Style(kubaiCompactBadgeStyle(rc.sc, "brand"))
					})
					if spec.Subtitle != "" {
						ui.Text(spec.Subtitle).Style(
							s.FontSize(12),
							s.Dynamic(func() s.Attr { return s.TextColor(rc.sc().textSecondary) }),
						)
					}
				})
			},
		)
		return
	}

	// Default / SDUI mode
	ui.Dynamic(func() {
		if w.sduiRev != nil {
			_ = w.sduiRev.Get()
		}
		if w.deps.PluginSDUI == nil {
			return
		}
		surf, ok := w.deps.PluginSDUI.Get(pluginID, surfaceID)
		if !ok {
			studio.StudioCard(
				"Plugin SDUI Placeholder "+pluginID+" "+surfaceID,
				func() studio.Colors { return toStudioColors(rc.sc()) },
				studioCardLightShadowAttr(rc.sc),
				func() {
					ui.Box().Style(s.Width(s.Fill), s.Padding(14, 16)).Children(func() {
						ui.Text(i18n.T("settings.plugin.waiting")).Style(
							s.FontSize(12),
							s.Dynamic(func() s.Attr { return s.TextColor(rc.sc().textSecondary) }),
						)
					})
				},
			)
			return
		}
		pluginui.RenderSDUI(surf, pluginui.RenderContext{
			VisualStyle: pluginui.SurfaceStyleStudio,
			StudioColors: func() studio.Colors {
				return toStudioColors(rc.sc())
			},
			Dark: func() bool {
				return rc.sc().dark
			},
			OnAction: func(ev pluginui.ActionEvent) {
				if w.deps.OnPluginAction != nil {
					w.deps.OnPluginAction(ev)
				}
			},
		})
	})
}

func (w *SettingsWindow) ensureEmbeddedWebViewHost(pluginID, surfaceID, entry string) *pluginui.WebViewSurfaceHost {
	key := pluginID + "::" + surfaceID
	w.mu.Lock()
	if existing, ok := w.embeddedHosts[key]; ok {
		w.mu.Unlock()
		return existing
	}
	w.mu.Unlock()

	var rootDir string
	var netGranted bool
	var allowedDomains []string
	if w.deps.Plugins != nil {
		for _, p := range w.deps.Plugins.Plugins() {
			if p != nil && p.Manifest.Identifier == pluginID {
				rootDir = p.Root
				netGranted = p.Manifest.HasPermission(plugin.PermissionNetwork)
				allowedDomains = p.Manifest.AllowedDomains
				break
			}
		}
	}

	host := pluginui.NewWebViewSurfaceHost(pluginui.SurfaceHostOptions{
		PluginID:       pluginID,
		SurfaceID:      surfaceID,
		RootDir:        rootDir,
		VisualStyle:    pluginui.SurfaceStyleStudio,
		NetworkGranted: netGranted,
		AllowedDomains: allowedDomains,
		InitialTheme:   w.effectiveThemeSnapshot(false, i18n.Locale()),
	})
	if entry != "" && rootDir != "" {
		_ = host.LoadFile(entry)
	}
	if w.deps.PluginSurfaces != nil {
		w.deps.PluginSurfaces.Register(host)
	}

	w.mu.Lock()
	if existing, ok := w.embeddedHosts[key]; ok {
		w.mu.Unlock()
		host.Dispose()
		return existing
	}
	w.embeddedHosts[key] = host
	w.mu.Unlock()
	return host
}

func toFloatOr(v any, fallback float64) float64 {
	switch x := v.(type) {
	case float64:
		return x
	case float32:
		return float64(x)
	case int:
		return float64(x)
	case int64:
		return float64(x)
	case json.Number:
		if f, err := x.Float64(); err == nil {
			return f
		}
	case string:
		if f, err := strconv.ParseFloat(x, 64); err == nil {
			return f
		}
	}
	return fallback
}
