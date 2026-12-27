package settings

import (
	"encoding/json"
	"fmt"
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

func settingsText(en, zhHans string) string {
	return settingsTextFor(i18n.Locale(), en, zhHans)
}

func settingsTextFor(loc, en, zhHans string) string {
	if strings.HasPrefix(loc, "zh") {
		return zhHans
	}
	return en
}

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

func storeCompatibilityBadge(entry plugin.StoreEntry) (string, string) {
	compat := strings.ToLower(strings.TrimSpace(entry.Compatibility))
	if compat == "" {
		compat = strings.ToLower(strings.TrimSpace(entry.Source))
	}
	switch compat {
	case "iina":
		return settingsText("IINA Compatible", "IINA 兼容"), "brand"
	case "beeplayer":
		return "BeePlayer v2", "positive"
	case "dual":
		return settingsText("Dual Platform", "双平台"), "brand"
	default:
		return "", ""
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

func (ps *pluginPrefStore) Sync(plug *plugin.ManagedPlugin) error {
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

func (ps *pluginPrefStore) SetAndSync(plug *plugin.ManagedPlugin, key string, val any) error {
	ps.SetMemory(plug, key, val)
	return ps.Sync(plug)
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

func bindPluginPref[T comparable](w *SettingsWindow, plug *plugin.ManagedPlugin, key string, read func() T, write func(T)) *ui.Signal[T] {
	sig := ui.NewSignal(read())
	if w == nil || w.pluginPrefs == nil || plug == nil {
		return sig
	}
	var syncing atomic.Bool
	initialized := false
	dispatch := uiDispatcher()
	unsub := w.pluginPrefs.Subscribe(plug.Manifest.Identifier, key, func() {
		if syncing.Load() {
			return
		}
		next := read()
		dispatch(func() {
			syncing.Store(true)
			sig.Set(next)
			syncing.Store(false)
		})
	})
	ui.OnCleanup(unsub)
	ui.Watch(sig.Get, func(v, _ T) {
		if !initialized {
			initialized = true
			return
		}
		if syncing.Load() {
			return
		}
		syncing.Store(true)
		write(v)
		syncing.Store(false)
	})
	return sig
}

// ---------------------------------------------------------------------------
// IINA preferencesPage & helpPage Embedded WebViewSurfaceHost Sheet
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
			ps.errorMsg.Set(settingsText("Blocked unsafe plugin help URL.", "已拦截不安全的插件帮助链接。"))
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
	title := plug.Manifest.Name + " — " + settingsText("Help", "帮助")
	if isPreferences {
		surfaceID = "settings.preferences"
		title = plug.Manifest.Name + " — " + settingsText("Preferences", "偏好设置")
	}

	var host *pluginui.WebViewSurfaceHost
	host = pluginui.NewWebViewSurfaceHost(pluginui.SurfaceHostOptions{
		PluginID:              plug.Manifest.Identifier,
		SurfaceID:             surfaceID,
		RootDir:               plug.Root,
		VisualStyle:           pluginui.SurfaceStyleStudio,
		EnableIINAPreferences: isPreferences,
		NetworkGranted:        plug.Manifest.HasPermission(plugin.PermissionNetwork),
		AllowedDomains:        plug.Manifest.AllowedDomains,
		InitialTheme:          snap,
		OnMessage: func(name string, data any) {
			if !isPreferences {
				return
			}
			switch name {
			case "__iina_pref_set":
				if m, ok := data.(map[string]any); ok {
					key, _ := m["key"].(string)
					if key != "" {
						ps.w.pluginPrefs.SetMemory(plug, key, m["value"])
						host.SetState("preferences", ps.w.pluginPrefs.Snapshot(plug))
					}
				}
			case "__iina_pref_sync":
				if err := ps.w.pluginPrefs.Sync(plug); err != nil {
					ps.postMain(func() { ps.pageSheetErr.Set(err.Error()) })
				}
			}
		},
		OnInvoke: func(req pluginui.WebViewRPCRequest) (any, error) {
			if !isPreferences {
				return nil, fmt.Errorf("unsupported RPC method %q", req.Method)
			}
			params, _ := req.Params.(map[string]any)
			switch req.Method {
			case "preferences.get":
				key, _ := params["key"].(string)
				return ps.w.pluginPrefs.Get(plug, key, nil), nil
			case "preferences.set":
				key, _ := params["key"].(string)
				if key != "" {
					ps.w.pluginPrefs.SetMemory(plug, key, params["value"])
				}
				return true, nil
			case "preferences.sync":
				return true, ps.w.pluginPrefs.Sync(plug)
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
		prefsSnap := ps.w.pluginPrefs.Snapshot(plug)
		host.SetState("preferences", prefsSnap)
		_ = host.PostMessage("__iina_prefs_hydrate", prefsSnap)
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
					_ = host.PostMessage("__iina_prefs_hydrate", ps.w.pluginPrefs.Snapshot(plug))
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
	w.renderPluginPageSheetDialog(colors)
	w.renderPermissionDiffDialog(colors)
}

func (w *SettingsWindow) renderPluginPageSheetDialog(colors func() kubaiColors) {
	ps := w.pluginState
	winSize := ui.Current().Size()
	studio.Dialog(ps.pageSheetOpen, func() studio.Colors { return toStudioColors(colors()) }, func(panel ui.Element) {
		panel.Label("Plugin WebView Page Sheet").Style(
			s.Padding(18),
			s.Gap(12),
			s.Dynamic(func() s.Attr {
				if sz := winSize.Get(); sz.Width > 0 && sz.Width < settingsCompactBreakpoint {
					return s.Of(s.Width(s.Fill), s.MaxWidth(640))
				}
				return s.Of(s.Width(640), s.MaxWidth(760))
			}),
		)

		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(10)).Children(func() {
			ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
				ui.Text(ps.pageSheetTitle).Style(
					s.FontSize(14.5),
					s.FontWeight(s.Semibold),
					s.SingleLine(true),
					s.Ellipsis("…"),
					s.Dynamic(func() s.Attr { return s.TextColor(colors().textPrimary) }),
				)
				ui.Text(func() string {
					return fmt.Sprintf("%s · %s", ps.pageSheetPlugin.Get(), ps.pageSheetPath.Get())
				}).Style(
					s.FontSize(11.5),
					s.Dynamic(func() s.Attr { return s.TextColor(colors().textSecondary) }),
				)
			})
			ui.Button(settingsText("Close", "关闭")).
				Label(settingsText("Close Plugin Page", "关闭插件页面")).
				Style(kubaiCompactSecondaryBtnStyle(colors)).
				OnClick(func() { ps.closePluginPageSheet() })
		})

		ui.Divider().Style(s.Width(s.Fill), s.Dynamic(func() s.Attr { return s.Background(colors().hairline) }))

		ui.Show(func() bool { return ps.pageSheetErr.Get() != "" }, func() {
			renderPluginBanner(&renderCtx{colors: colors}, ps.pageSheetErr, true, func() { ps.pageSheetErr.Set("") })
		})

		ui.Dynamic(func() {
			if wv := ps.pageSheetWebView.Get(); wv != nil {
				ui.WebView(wv).
					Label("Embedded Plugin WebView").
					Style(s.Width(s.Fill), s.Height(420), s.Radius(10), s.Overflow(s.Clip))
				return
			}
			host := ps.pageSheetHost.Get()
			if host == nil {
				return
			}
			st := host.State()
			ui.Column().
				Label("Plugin WebView Host Preview").
				Style(
					s.Width(s.Fill),
					s.Height(260),
					s.Padding(16),
					s.Radius(10),
					s.BorderWidth(1),
					s.Gap(8),
					s.Dynamic(func() s.Attr {
						sc := colors()
						return s.Of(s.Background(sc.tileSurface), s.BorderColor(sc.cardBorder))
					}),
				).Children(func() {
				ui.Row().Style(s.Align(s.Center), s.Gap(6), s.Wrap(true)).Children(func() {
					ui.Badge(pluginui.PluginWebScheme + "://" + st.Origin + "/" + st.Asset).
						Style(kubaiCompactBadgeStyle(colors, "brand"))
					if ps.pageSheetIsPrefs.Get() {
						ui.Badge("window.iina.preferences").Style(kubaiCompactBadgeStyle(colors, "positive"))
					}
				})
				ui.Text(settingsText(
					"Sandboxed plugin WebView surface ready with live Kubai CSS design tokens.",
					"沙盒插件 WebView 页面已就绪，并已注入实时 Kubai CSS 设计令牌。",
				)).Style(
					s.FontSize(12),
					s.Dynamic(func() s.Attr { return s.TextColor(colors().textSecondary) }),
				)
			})
		})
	})
}

// ---------------------------------------------------------------------------
// Tiered Permission Upgrade Diff Modal (L2/L4 approval)
// ---------------------------------------------------------------------------

// ReviewUpgradePermissions checks whether upgrading from oldPerms to newPerms adds
// elevated L2 or L4 permissions. When added L2/L4 permissions exist, it opens the
// approval modal and defers onApprove until the user approves; otherwise it invokes
// onApprove immediately and returns false.
func (ps *PluginPageState) ReviewUpgradePermissions(pluginID string, oldPerms, newPerms []string, onApprove func()) bool {
	diff := plugin.DiffPermissions(oldPerms, newPerms)
	if len(diff.AddedL2) == 0 && len(diff.AddedL4) == 0 {
		if onApprove != nil {
			onApprove()
		}
		return false
	}
	ps.permDiffPluginID.Set(pluginID)
	ps.permDiffResult.Set(diff)
	ps.permDiffOnApprove = onApprove
	ps.permDiffOpen.Set(true)
	return true
}

func (w *SettingsWindow) renderPermissionDiffDialog(colors func() kubaiColors) {
	ps := w.pluginState
	winSize := ui.Current().Size()
	studio.Dialog(ps.permDiffOpen, func() studio.Colors { return toStudioColors(colors()) }, func(panel ui.Element) {
		panel.Label("Permission Upgrade Approval").Style(
			s.Padding(20),
			s.Gap(12),
			s.Dynamic(func() s.Attr {
				if sz := winSize.Get(); sz.Width > 0 && sz.Width < settingsCompactBreakpoint {
					return s.Of(s.Width(s.Fill), s.MaxWidth(460))
				}
				return s.Width(460)
			}),
		)

		ui.Column().Style(s.Gap(4)).Children(func() {
			ui.Text(settingsText("Permission Changes Require Approval", "升级权限变更确认")).Style(
				s.FontSize(15),
				s.FontWeight(s.Semibold),
				s.Dynamic(func() s.Attr { return s.TextColor(colors().textPrimary) }),
			)
			ui.Text(func() string {
				return fmt.Sprintf("%s (%s)",
					settingsText("This update requests new elevated permissions:", "此更新请求新增以下高风险权限："),
					ps.permDiffPluginID.Get(),
				)
			}).Style(
				s.FontSize(12),
				s.Dynamic(func() s.Attr { return s.TextColor(colors().textSecondary) }),
			)
		})

		ui.Dynamic(func() {
			diff := ps.permDiffResult.Get()
			ui.Column().Style(
				s.Width(s.Fill),
				s.Padding(12),
				s.Radius(10),
				s.BorderWidth(1),
				s.Gap(8),
				s.Dynamic(func() s.Attr {
					sc := colors()
					return s.Of(s.Background(sc.tileSurface), s.BorderColor(sc.cardBorder))
				}),
			).Children(func() {
				renderPermList := func(perms []string, level plugin.PermissionLevel) {
					for _, p := range perms {
						spec, _ := plugin.LookupPermission(p)
						ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(8)).Children(func() {
							ui.Badge(fmt.Sprintf("%s · L%d", p, level)).
								Style(kubaiCompactBadgeStyle(colors, permissionTone(level)), s.NoShrink(true))
							ui.Text(spec.Description).Style(
								s.Grow(1),
								s.MinWidth(0),
								s.FontSize(11.5),
								s.Dynamic(func() s.Attr { return s.TextColor(colors().textSecondary) }),
							)
						})
					}
				}
				renderPermList(diff.AddedL4, plugin.L4)
				renderPermList(diff.AddedL2, plugin.L2)
			})
		})

		ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Justify(s.End)).Children(func() {
			ui.Button(settingsText("Cancel", "取消")).
				Label(settingsText("Cancel Permission Upgrade", "取消权限升级")).
				Style(kubaiSecondaryBtnStyle(colors)).
				OnClick(func() {
					ps.permDiffOnApprove = nil
					ps.permDiffOpen.Set(false)
				})
			ui.PrimaryButton(settingsText("Approve & Continue", "授权并继续")).
				Label(settingsText("Approve Permission Upgrade", "授权并继续升级")).
				Style(kubaiPrimaryBtnStyle(colors)).
				OnClick(func() {
					cb := ps.permDiffOnApprove
					ps.permDiffOnApprove = nil
					ps.permDiffOpen.Set(false)
					if cb != nil {
						cb()
					}
				})
		})
	})
}

// ---------------------------------------------------------------------------
// PagePlugin View Tabs & UI Slots & Overrides Management View
// ---------------------------------------------------------------------------

func (w *SettingsWindow) renderPagePluginTabs(colors func() kubaiColors, compact bool) {
	ps := w.pluginState
	seg := ui.Segmented(
		ps.activeTab,
		settingsText("Installed & Store", "已安装与商店"),
		settingsText("UI Slots & Overrides", "UI 槽位与覆盖"),
		settingsText("Extensions (extman)", "按需扩展 (extman)"),
	)
	if compact {
		seg.Label("Plugin Page Tabs").Style(
			kubaiSegmentedStyle(colors),
			s.Width(s.Fill),
			s.Wrap(true),
		)
		for i := range 3 {
			seg.Choice(i).Style(kubaiSegmentItemStyle(colors), s.Padding(0, 8), s.FontSize(12))
		}
		return
	}
	seg.Label("Plugin Page Tabs").Style(
		kubaiSegmentedStyle(colors),
		s.AlignSelf(s.Start),
	)
	for i := range 3 {
		seg.Choice(i).Style(kubaiSegmentItemStyle(colors))
	}
}

func (w *SettingsWindow) renderUISlotsOverridesView(rc *renderCtx) {
	ui.Column().Style(s.Width(s.Fill), s.Gap(18)).Children(func() {
		// 1. Protected Chrome Info Card
		ui.Column().Style(s.Width(s.Fill), s.Gap(10)).Children(func() {
			ui.Box().Style(s.Width(s.Fill), s.Padding(0, 0, 0, settingsCardInnerRailX)).Children(func() {
				ui.Text(settingsText("Protected Chrome", "受保护界面区域 (Protected Chrome)")).Style(
					s.FontSize(12),
					s.FontWeight(s.Semibold),
					s.LetterSpacing(0.3),
					s.Dynamic(func() s.Attr { return s.TextColor(rc.sc().textSecondary) }),
				)
			})

			studio.StudioCard(
				"Protected Chrome Card",
				func() studio.Colors { return toStudioColors(rc.sc()) },
				studioCardLightShadowAttr(rc.sc),
				func() {
					ui.Column().Style(s.Width(s.Fill), s.Padding(14, 16), s.Gap(10)).Children(func() {
						ui.Text(settingsText(
							"These system UI anchors and pages are permanently protected and cannot be hidden, reordered, or replaced by any plugin.",
							"以下系统核心界面受永久保护，任何插件均无法隐藏、重排或替换。",
						)).Style(
							s.FontSize(12),
							s.LineHeight(1.45),
							s.Dynamic(func() s.Attr { return s.TextColor(rc.sc().textSecondary) }),
						)
						ui.Row().Style(s.Width(s.Fill), s.Gap(6), s.Wrap(true)).Children(func() {
							for _, slotID := range []string{
								pluginui.SlotProtectedWindowControls,
								pluginui.SlotProtectedSettingsPlugin,
								pluginui.SlotProtectedPermissionDialog,
								pluginui.SlotProtectedPluginDevTool,
							} {
								ui.Badge(slotID + " · " + settingsText("Protected", "受保护")).
									Label("Protected Chrome " + slotID).
									Style(kubaiCompactBadgeStyle(rc.sc, "brand"))
							}
						})
					})
				},
			)
		})

		// 2. Modified & Conflicting Slots Card
		ui.Column().Style(s.Width(s.Fill), s.Gap(10)).Children(func() {
			ui.Box().Style(s.Width(s.Fill), s.Padding(0, 0, 0, settingsCardInnerRailX)).Children(func() {
				ui.Text(settingsText("Modified & Conflicting UI Slots", "已修改与冲突的 UI 槽位")).Style(
					s.FontSize(12),
					s.FontWeight(s.Semibold),
					s.LetterSpacing(0.3),
					s.Dynamic(func() s.Attr { return s.TextColor(rc.sc().textSecondary) }),
				)
			})

			studio.StudioCard(
				"UI Slots Overrides Card",
				func() studio.Colors { return toStudioColors(rc.sc()) },
				studioCardLightShadowAttr(rc.sc),
				func() {
					ui.Dynamic(func() {
						if w.slotsRev != nil {
							_ = w.slotsRev.Get()
						}
						if w.deps.PluginSlots == nil {
							ui.Box().Style(s.Width(s.Fill), s.Padding(16)).Children(func() {
								ui.Text(settingsText("UI slot registry is unavailable.", "UI 槽位注册表不可用。")).Style(
									s.FontSize(12),
									s.Dynamic(func() s.Attr { return s.TextColor(rc.sc().textSecondary) }),
								)
							})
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
							ui.Box().Style(s.Width(s.Fill), s.Padding(16)).Children(func() {
								ui.Text(settingsText(
									"No UI slots have been modified or overridden by plugins yet.",
									"当前尚无插件修改或覆盖任何 UI 槽位。",
								)).Style(
									s.FontSize(12),
									s.Dynamic(func() s.Attr { return s.TextColor(rc.sc().textSecondary) }),
								)
							})
							return
						}

						for i, sid := range slotIDs {
							slotID := sid
							if i > 0 {
								ui.Box().Style(s.Width(s.Fill), s.Padding(0, 16)).Children(func() {
									ui.Divider().Role(ui.RoleNone).Style(s.Dynamic(func() s.Attr {
										return s.Background(rc.sc().hairline)
									}))
								})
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
								Label("Slot Row " + slotID).
								Style(s.Width(s.Fill), s.Padding(14, 16), s.Gap(8)).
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
												ui.Badge(settingsText("Conflict", "冲突")).Style(kubaiCompactBadgeStyle(rc.sc, "warning"))
											}
											if hasOverride {
												ui.Badge(settingsText("Overridden", "已手动指定")).Style(kubaiCompactBadgeStyle(rc.sc, "brand"))
											}
										})

										if isExclusive {
											ui.Button(settingsText("Restore Default", "恢复默认")).
												Label(settingsText("Restore Default "+slotID, "恢复默认 "+slotID)).
												Style(kubaiCompactSecondaryBtnStyle(rc.sc)).
												Disabled(func() bool { return !hasOverride }).
												OnClick(func() {
													w.deps.PluginSlots.ResetSlotOverride(slotID)
												})
										}
									})

									// Registered mutations summary
									ui.Row().Style(s.Width(s.Fill), s.Gap(4), s.Wrap(true)).Children(func() {
										for _, m := range muts {
											ui.Badge(fmt.Sprintf("%s · %s (%s)", m.PluginID, m.Kind, m.ID)).
												Style(kubaiCompactBadgeStyle(rc.sc, ""))
										}
									})

									// Exclusive replace winner switcher
									if isExclusive {
										ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(6), s.Wrap(true)).Children(func() {
											ui.Text(settingsText("Active Winner:", "当前生效:")).Style(
												s.FontSize(11.5),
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
													btnText = settingsText("BeePlayer Built-in", "BeePlayer 原生")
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
				},
			)
		})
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
		if p == nil || !p.Enabled || p.Manifest.SettingsSchema == nil {
			continue
		}
		plug := p
		schema := plug.Manifest.SettingsSchema
		pageID := allocatePluginPageID(schema.Page.ID, plug.Manifest.Identifier, used)
		title := strings.TrimSpace(schema.Page.Title)
		if title == "" {
			title = plug.Manifest.Name
		}
		icon := strings.TrimSpace(schema.Page.Icon)
		if icon == "" {
			icon = "plugins"
		}
		group := strings.TrimSpace(schema.Page.Group)
		if group == "" {
			group = settingsTextFor(loc, "Plugin Settings", "插件设置")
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
				if compiled := w.compileSchemaItem(plug, pageID, schemaItem, loc); compiled != nil {
					items = append(items, compiled)
				}
			}
			sections = append(sections, &Section{
				ID:    fullSecID,
				Title: sec.Title,
				Items: items,
			})
		}

		page := &Page{
			ID:       pageID,
			Title:    title,
			Icon:     icon,
			Group:    group,
			Sections: sections,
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
	case "toggle":
		defVal, _ := item.Default.(bool)
		it.Render = func(rc *renderCtx) {
			sig := bindPluginPref(w, plug, item.Key,
				func() bool {
					v, ok := w.pluginPrefs.Get(plug, item.Key, defVal).(bool)
					if !ok {
						return defVal
					}
					return v
				},
				func(v bool) { _ = w.pluginPrefs.SetAndSync(plug, item.Key, v) },
			)
			renderRowShell(rc, it.Icon, title, item.Description, prefKey, func() {
				ui.Switch(sig, "").Label(title)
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
			sig := bindPluginPref(w, plug, item.Key,
				func() float64 { return toFloatOr(w.pluginPrefs.Get(plug, item.Key, defNum), defNum) },
				func(v float64) { _ = w.pluginPrefs.SetAndSync(plug, item.Key, v) },
			)
			renderRowShell(rc, it.Icon, title, item.Description, prefKey, func() {
				ui.Badge(func() string {
					v := sig.Get()
					if useInt {
						return fmt.Sprintf("%.0f", v)
					}
					return fmt.Sprintf("%.1f", v)
				}).Style(kubaiBadgeStyle(rc.sc, ""), s.MinWidth(34))
				var sl ui.Element
				if step > 0 {
					sl = ui.StepSlider(sig, minVal, maxVal, step)
				} else {
					sl = ui.Slider(sig, minVal, maxVal)
				}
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
			sig := bindPluginPref(w, plug, item.Key,
				func() float64 { return toFloatOr(w.pluginPrefs.Get(plug, item.Key, defNum), defNum) },
				func(v float64) { _ = w.pluginPrefs.SetAndSync(plug, item.Key, v) },
			)
			renderRowShell(rc, it.Icon, title, item.Description, prefKey, func() {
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
					lbl = l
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
			sig := bindPluginPref(w, plug, item.Key,
				func() string {
					v := w.pluginPrefs.Get(plug, item.Key, defStr)
					if v == nil {
						return defStr
					}
					return fmt.Sprint(v)
				},
				func(v string) {
					rawVal, ok := rawByVal[v]
					if !ok {
						rawVal = v
					}
					_ = w.pluginPrefs.SetAndSync(plug, item.Key, rawVal)
				},
			)
			renderRowShell(rc, it.Icon, title, item.Description, prefKey, func() {
				sel := ui.SelectNamed(sig, values, func(v string) string {
					if l, ok := labels[v]; ok {
						return l
					}
					return v
				}).Label(title)
				if rc.isCompact() {
					sel.Style(s.Width(s.Fill), s.MinWidth(0), kubaiSelectStyle(rc.sc))
				} else {
					sel.Style(s.MinWidth(176), s.MaxWidth(240), kubaiSelectStyle(rc.sc))
				}
			})
		}

	case "input":
		defStr, _ := item.Default.(string)
		it.Render = func(rc *renderCtx) {
			sig := bindPluginPref(w, plug, item.Key,
				func() string {
					v, _ := w.pluginPrefs.Get(plug, item.Key, defStr).(string)
					return v
				},
				func(v string) { _ = w.pluginPrefs.SetAndSync(plug, item.Key, v) },
			)
			renderRowShell(rc, it.Icon, title, item.Description, prefKey, func() {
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

	case "secret":
		secretKey := "plugin:" + plug.Manifest.Identifier + ":" + item.Key
		it.Render = func(rc *renderCtx) {
			initVal := ""
			if w.deps.Secrets != nil {
				if b, err := w.deps.Secrets.Get(secretKey); err == nil {
					initVal = string(b)
				}
			}
			sig := ui.NewSignal(initVal)
			renderRowShell(rc, it.Icon, title, item.Description, prefKey, func() {
				inp := ui.TextInput(sig).
					Password(true).
					Placeholder(item.Placeholder).
					Label(title)
				if rc.isCompact() {
					inp.Style(s.Grow(1), s.MinWidth(120), kubaiInputStyle(rc.sc))
				} else {
					inp.Style(s.Width(176), kubaiInputStyle(rc.sc))
				}
				ui.Button(settingsTextFor(loc, "Save", "保存")).
					Label(settingsTextFor(loc, "Save "+title, "保存 "+title)).
					Style(kubaiCompactPrimaryBtnStyle(rc.sc)).
					OnClick(func() {
						if w.deps.Secrets == nil {
							return
						}
						val := strings.TrimSpace(sig.Peek())
						if val == "" {
							_ = w.deps.Secrets.Delete(secretKey)
						} else {
							_ = w.deps.Secrets.Set(secretKey, []byte(val))
						}
					})
				ui.Button(settingsTextFor(loc, "Clear", "清除")).
					Label(settingsTextFor(loc, "Clear "+title, "清除 "+title)).
					Style(kubaiCompactSecondaryBtnStyle(rc.sc)).
					OnClick(func() {
						sig.Set("")
						if w.deps.Secrets != nil {
							_ = w.deps.Secrets.Delete(secretKey)
						}
					})
			})
		}

	case "path":
		defStr, _ := item.Default.(string)
		it.Render = func(rc *renderCtx) {
			sig := bindPluginPref(w, plug, item.Key,
				func() string {
					v, _ := w.pluginPrefs.Get(plug, item.Key, defStr).(string)
					return v
				},
				func(v string) { _ = w.pluginPrefs.SetAndSync(plug, item.Key, v) },
			)
			renderRowShell(rc, it.Icon, title, item.Description, prefKey, func() {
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
								_ = w.pluginPrefs.SetAndSync(plug, item.Key, paths[0])
							}
						}()
					})
			})
		}

	case "button":
		btnLabel := item.Placeholder
		if btnLabel == "" {
			btnLabel = title
		}
		if btnLabel == "" {
			btnLabel = settingsTextFor(loc, "Run", "执行")
		}
		it.Render = func(rc *renderCtx) {
			renderRowShell(rc, it.Icon, title, item.Description, prefKey, func() {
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
			sig := bindPluginPref(w, plug, item.Key,
				func() string {
					v, _ := w.pluginPrefs.Get(plug, item.Key, defStr).(string)
					return v
				},
				func(v string) { _ = w.pluginPrefs.SetAndSync(plug, item.Key, v) },
			)
			renderRowShell(rc, it.Icon, title, item.Description, prefKey, func() {
				ui.Box().
					Label("Color Swatch " + title).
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
			group = settingsTextFor(loc, "Plugin Settings", "插件设置")
		}
		surfID := mut.Surface.SurfaceID
		if surfID == "" {
			surfID = mut.ID
		}

		page := &Page{
			ID:    pageID,
			Title: title,
			Icon:  icon,
			Group: group,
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
						ui.Text(settingsText("Waiting for plugin surface…", "正在等待插件界面渲染…")).Style(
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
