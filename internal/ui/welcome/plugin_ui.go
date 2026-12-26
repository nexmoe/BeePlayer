package welcome

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/pluginui"
	"github.com/nexmoe/BeePlayer/internal/ui/studio"
	"github.com/nexmoe/BeePlayer/internal/ui/theme"
)

type welcomeWebViewHandle struct {
	wv *mygo.WebView
}

func (h *welcomeWebViewHandle) Page() *mygo.Page {
	if h == nil || h.wv == nil {
		return nil
	}
	return h.wv.Page()
}

func (h *welcomeWebViewHandle) WebView() *mygo.WebView {
	if h == nil {
		return nil
	}
	return h.wv
}

func (h *welcomeWebViewHandle) Eval(js string) {
	if p := h.Page(); p != nil {
		_, _ = p.Eval(js)
	}
}

func (h *welcomeWebViewHandle) LoadURL(rawURL string) {
	if p := h.Page(); p != nil {
		_ = p.LoadURL(rawURL)
	}
}

func (h *welcomeWebViewHandle) Close() error {
	if h == nil || h.wv == nil || h.wv.IsDestroyed() {
		return nil
	}
	return h.wv.Close()
}

func (h *welcomeWebViewHandle) IsDestroyed() bool {
	return h == nil || h.wv == nil || h.wv.IsDestroyed()
}

// SetPluginUI configures or updates the optional v0.4 Plugin Platform UI hooks
// on an existing WelcomeWindow and reactively refreshes mounted views.
func (w *WelcomeWindow) SetPluginUI(deps WelcomeDeps) {
	w.pluginMu.Lock()
	w.deps.PluginSlots = deps.PluginSlots
	w.deps.PluginSDUI = deps.PluginSDUI
	w.deps.PluginSurfaces = deps.PluginSurfaces
	w.deps.PluginThemes = deps.PluginThemes
	w.deps.MountPluginWebView = deps.MountPluginWebView
	w.deps.PluginSearchProviders = deps.PluginSearchProviders
	w.deps.PluginSourceSchemas = deps.PluginSourceSchemas
	w.deps.OnPluginAction = deps.OnPluginAction
	w.deps.OnPluginRouteActivate = deps.OnPluginRouteActivate
	active := w.pluginViewActive
	w.pluginMu.Unlock()

	if active {
		w.rebindPluginSubscriptions()
	}
	w.bumpPluginRev()
}

func (w *WelcomeWindow) pluginSlots() *pluginui.SlotRegistry {
	w.pluginMu.RLock()
	defer w.pluginMu.RUnlock()
	return w.deps.PluginSlots
}

func (w *WelcomeWindow) pluginSDUI() *pluginui.SDUISurfaceStore {
	w.pluginMu.RLock()
	defer w.pluginMu.RUnlock()
	return w.deps.PluginSDUI
}

func (w *WelcomeWindow) pluginSurfaces() *pluginui.SurfacePool {
	w.pluginMu.RLock()
	defer w.pluginMu.RUnlock()
	return w.deps.PluginSurfaces
}

func (w *WelcomeWindow) pluginThemes() *pluginui.ThemeManager {
	w.pluginMu.RLock()
	defer w.pluginMu.RUnlock()
	return w.deps.PluginThemes
}

func (w *WelcomeWindow) mountPluginWebViewFn() func(pluginID, surfaceID, entry string) *pluginui.WebViewSurfaceHost {
	w.pluginMu.RLock()
	defer w.pluginMu.RUnlock()
	return w.deps.MountPluginWebView
}

func (w *WelcomeWindow) pluginSearchProvidersFn() func(query string) []PluginSearchGroup {
	w.pluginMu.RLock()
	defer w.pluginMu.RUnlock()
	return w.deps.PluginSearchProviders
}

func (w *WelcomeWindow) pluginSourceSchemasFn() func() []PluginSourceSchema {
	w.pluginMu.RLock()
	defer w.pluginMu.RUnlock()
	return w.deps.PluginSourceSchemas
}

func (w *WelcomeWindow) pluginSourceSchemas() []PluginSourceSchema {
	if fn := w.pluginSourceSchemasFn(); fn != nil {
		return fn()
	}
	return nil
}

func (w *WelcomeWindow) bumpPluginRev() {
	w.poster.post(func() {
		w.pluginRev.Set(w.pluginRev.Peek() + 1)
	})
}

func (w *WelcomeWindow) bindPluginSubscriptions() {
	w.pluginMu.Lock()
	w.pluginViewActive = true
	w.pluginMu.Unlock()
	w.rebindPluginSubscriptions()
}

func (w *WelcomeWindow) unbindPluginSubscriptions() {
	w.pluginMu.Lock()
	w.pluginViewActive = false
	unsubs := w.pluginSubUnsubs
	w.pluginSubUnsubs = nil
	w.pluginMu.Unlock()
	for _, fn := range unsubs {
		if fn != nil {
			fn()
		}
	}
}

func (w *WelcomeWindow) rebindPluginSubscriptions() {
	w.pluginMu.Lock()
	oldUnsubs := w.pluginSubUnsubs
	w.pluginSubUnsubs = nil
	slots := w.deps.PluginSlots
	sdui := w.deps.PluginSDUI
	themes := w.deps.PluginThemes
	active := w.pluginViewActive
	w.pluginMu.Unlock()

	for _, fn := range oldUnsubs {
		if fn != nil {
			fn()
		}
	}
	if !active {
		return
	}

	var nextUnsubs []func()
	if slots != nil {
		nextUnsubs = append(nextUnsubs, slots.Subscribe(func() {
			w.bumpPluginRev()
		}))
	}
	if sdui != nil {
		nextUnsubs = append(nextUnsubs, sdui.Subscribe(func(string, string) {
			w.bumpPluginRev()
		}))
	}
	if themes != nil {
		nextUnsubs = append(nextUnsubs, themes.Subscribe(func() {
			w.bumpPluginRev()
		}))
	}

	w.pluginMu.Lock()
	if w.pluginViewActive {
		w.pluginSubUnsubs = nextUnsubs
		nextUnsubs = nil
	}
	w.pluginMu.Unlock()

	for _, fn := range nextUnsubs {
		if fn != nil {
			fn()
		}
	}
}

// NavigatePluginRoute replaces the plugin route stack with route and activates that plugin page.
func (w *WelcomeWindow) NavigatePluginRoute(route string) {
	clean := strings.TrimSpace(strings.TrimPrefix(route, NavPluginPrefix))
	if clean == "" {
		return
	}
	w.detailID.Set("")
	w.closeRematchDialog()
	w.searchQuery.Set("")
	w.pluginRouteStack.Set([]string{clean})
	w.selectedNav.Set(PluginNavID(clean))
	w.notifyPluginRouteActivate(clean)
}

// PushPluginRoute pushes a nested sub-route onto the plugin route stack.
func (w *WelcomeWindow) PushPluginRoute(route string) {
	clean := strings.TrimSpace(strings.TrimPrefix(route, NavPluginPrefix))
	if clean == "" {
		return
	}
	cur := slices.Clone(w.pluginRouteStack.Peek())
	if len(cur) == 0 {
		if active, ok := ParsePluginNavID(w.selectedNav.Peek()); ok {
			cur = []string{active}
		}
	}
	if len(cur) > 0 && cur[len(cur)-1] == clean {
		w.detailID.Set("")
		w.closeRematchDialog()
		w.searchQuery.Set("")
		w.selectedNav.Set(PluginNavID(clean))
		w.notifyPluginRouteActivate(clean)
		return
	}
	cur = append(cur, clean)
	w.detailID.Set("")
	w.closeRematchDialog()
	w.searchQuery.Set("")
	w.pluginRouteStack.Set(cur)
	w.selectedNav.Set(PluginNavID(clean))
	w.notifyPluginRouteActivate(clean)
}

// PopPluginRoute pops the top sub-route from the plugin route stack and returns to the previous route.
func (w *WelcomeWindow) PopPluginRoute() bool {
	cur := slices.Clone(w.pluginRouteStack.Peek())
	if len(cur) <= 1 {
		return false
	}
	cur = cur[:len(cur)-1]
	prev := cur[len(cur)-1]
	w.pluginRouteStack.Set(cur)
	w.selectedNav.Set(PluginNavID(prev))
	w.notifyPluginRouteActivate(prev)
	return true
}

// PluginRouteStack returns a copy of the active plugin navigation route stack.
func (w *WelcomeWindow) PluginRouteStack() []string {
	return slices.Clone(w.pluginRouteStack.Peek())
}

func (w *WelcomeWindow) notifyPluginRouteActivate(route string) {
	w.pluginMu.RLock()
	fn := w.deps.OnPluginRouteActivate
	w.pluginMu.RUnlock()
	if fn != nil {
		fn(route)
	}
}

func (w *WelcomeWindow) emitPluginAction(pluginID, surfaceID, action string, payload map[string]any) {
	w.pluginMu.RLock()
	fn := w.deps.OnPluginAction
	w.pluginMu.RUnlock()
	if fn == nil {
		return
	}
	var cp map[string]any
	if len(payload) > 0 {
		cp = maps.Clone(payload)
	}
	fn(pluginui.ActionEvent{
		PluginID:  pluginID,
		SurfaceID: surfaceID,
		Action:    action,
		Payload:   cp,
	})
}

func (w *WelcomeWindow) slotEvalCtx() map[string]any {
	return map[string]any{
		"window":     "welcome",
		"nav":        w.selectedNav.Peek(),
		"hasSources": w.hasConfiguredSources(),
		"detailId":   w.detailID.Peek(),
	}
}

func firstNonEmptyStr(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

func studioColorsToUITheme(sc studio.Colors) *ui.Theme {
	base := studio.DarkUITheme
	if !sc.Dark {
		base = studio.LightUITheme
	}
	cp := *base
	cp.Dark = sc.Dark
	cp.Background = sc.Canvas
	cp.Surface = sc.RaisedBg
	cp.SurfaceHover = sc.RaisedHover
	cp.SurfacePressed = sc.RaisedPressed
	cp.Border = sc.CardBorder
	cp.BorderStrong = sc.RaisedBorder
	cp.Text = sc.TextPrimary
	cp.TextMuted = sc.TextSecondary
	cp.Accent = sc.Brand
	cp.Danger = sc.Danger
	cp.Warning = sc.Warning
	cp.Success = sc.Positive
	if sc.Dark {
		cp.Selection = sc.Brand.Alpha(0.32)
	} else {
		cp.Selection = sc.Brand.Alpha(0.22)
	}
	cp.Focus = sc.Ring.Alpha(0.65)
	cp.Inverse = sc.PrimaryBg
	cp.InverseText = sc.PrimaryText
	return &cp
}

func (w *WelcomeWindow) effectiveThemeSnapshot(pref config.Theme, osDark bool, style pluginui.SurfaceVisualStyle) pluginui.ThemeSnapshot {
	loc := i18n.Locale()
	if tm := w.pluginThemes(); tm != nil {
		return tm.EffectiveThemeSnapshot(style, pref, osDark, loc)
	}
	sc := studio.ResolveColors(pref, osDark)
	pal := theme.ResolvePalette(pref, osDark)
	return pluginui.CSSDesignTokens(style, sc, pal, loc)
}

func (w *WelcomeWindow) currentThemeSnapshot(colors func() studio.Colors, style pluginui.SurfaceVisualStyle) pluginui.ThemeSnapshot {
	loc := i18n.Locale()
	sc := colors()
	pref := w.readThemePref()
	if tm := w.pluginThemes(); tm != nil {
		return tm.EffectiveThemeSnapshot(style, pref, sc.Dark, loc)
	}
	pal := theme.ResolvePalette(pref, sc.Dark)
	return pluginui.CSSDesignTokens(style, sc, pal, loc)
}

func (w *WelcomeWindow) sduiRenderContext(colors func() studio.Colors, pluginID, surfaceID string, extraPayload map[string]any) pluginui.RenderContext {
	return pluginui.RenderContext{
		VisualStyle:  pluginui.SurfaceStyleStudio,
		StudioColors: colors,
		Dark:         func() bool { return colors().Dark },
		OnAction: func(ev pluginui.ActionEvent) {
			if ev.PluginID == "" {
				ev.PluginID = pluginID
			}
			if ev.SurfaceID == "" {
				ev.SurfaceID = surfaceID
			}
			if len(extraPayload) > 0 {
				if ev.Payload == nil {
					ev.Payload = make(map[string]any, len(extraPayload))
				}
				for k, v := range extraPayload {
					if _, exists := ev.Payload[k]; !exists {
						ev.Payload[k] = v
					}
				}
			}
			w.pluginMu.RLock()
			fn := w.deps.OnPluginAction
			w.pluginMu.RUnlock()
			if fn != nil {
				fn(ev)
			}
		},
		OnError: func(error, string, string) {
			w.bumpPluginRev()
		},
	}
}

func (w *WelcomeWindow) resolveSDUISurface(pluginID string, surfaceIDs ...string) (*pluginui.SDUISurface, bool) {
	store := w.pluginSDUI()
	if store == nil {
		return nil, false
	}
	for _, sid := range surfaceIDs {
		if sid == "" {
			continue
		}
		if pluginID != "" {
			if surf, ok := store.Get(pluginID, sid); ok && surf != nil {
				return surf, true
			}
		} else {
			for _, snap := range store.Snapshot() {
				if snap.SurfaceID == sid {
					if surf, ok := store.Get(snap.PluginID, sid); ok && surf != nil {
						return surf, true
					}
				}
			}
		}
	}
	return nil, false
}

func (w *WelcomeWindow) resolveWebViewHost(pluginID, surfaceID, entry string) *pluginui.WebViewSurfaceHost {
	if pool := w.pluginSurfaces(); pool != nil && pluginID != "" && surfaceID != "" {
		if host, ok := pool.Get(pluginID, surfaceID); ok && host != nil {
			return host
		}
	}
	if mountFn := w.mountPluginWebViewFn(); mountFn != nil && pluginID != "" {
		if host := mountFn(pluginID, surfaceID, entry); host != nil {
			if pool := w.pluginSurfaces(); pool != nil {
				if _, ok := pool.Get(host.PluginID, host.SurfaceID); !ok {
					pool.Register(host)
				}
			}
			return host
		}
	}
	return nil
}

func treeHasPanicProp(n *pluginui.SDUINode) bool {
	if n == nil {
		return false
	}
	if p, ok := n.Props["__panic"].(string); ok && p != "" {
		return true
	}
	for _, ch := range n.Children {
		if treeHasPanicProp(ch) {
			return true
		}
	}
	return false
}

// renderSDUIWithFallback renders surf if valid and panic-free, or runs fallback otherwise.
func (w *WelcomeWindow) renderSDUIWithFallback(surf *pluginui.SDUISurface, rctx pluginui.RenderContext, fallback func()) {
	if surf == nil {
		fallback()
		return
	}
	_ = surf.VersionSignal().Get()
	snap := surf.Snapshot()
	if snap.Tree == nil || snap.LastError != "" {
		fallback()
		return
	}
	if treeHasPanicProp(snap.Tree) {
		err := fmt.Errorf("SDUI render panic in %s/%s", surf.PluginID, surf.SurfaceID)
		surf.RecordError(err)
		if rctx.OnError != nil {
			rctx.OnError(err, surf.PluginID, surf.SurfaceID)
		}
		fallback()
		return
	}
	ui.Errored(func(error, func()) {
		fallback()
	}, func() {
		pluginui.RenderSDUI(surf, rctx)
	})
}

func (w *WelcomeWindow) renderWelcomeWebView(host *pluginui.WebViewSurfaceHost, label string, height float32, colors func() studio.Colors) {
	if host == nil {
		return
	}
	pool := w.pluginSurfaces()
	if pool != nil {
		if _, ok := pool.Get(host.PluginID, host.SurfaceID); !ok {
			pool.Register(host)
		}
		_ = pool.MarkVisible(host.PluginID, host.SurfaceID)
		ui.OnCleanup(func() {
			pool.MarkHidden(host.PluginID, host.SurfaceID)
		})
	}

	ui.Effect(func() {
		snap := w.currentThemeSnapshot(colors, pluginui.SurfaceStyleStudio)
		host.SetTheme(snap)
	})

	if win := w.Window(); win != nil && !win.IsDestroyed() {
		if !host.State().Mounted {
			_ = host.MountInWindow(win)
		}
	}

	// Render a layout-participating WebView element (backed by TestWebView in headless mode
	// or bounding placeholder when mounted directly onto the native window).
	attrs := []s.Attr{s.Width(s.Fill)}
	if height > 0 {
		attrs = append(attrs, s.Height(height))
	} else {
		attrs = append(attrs, s.MinHeight(420), s.Grow(1))
	}
	ui.WebView(&ui.TestWebView{}).
		Label(label).
		Style(attrs...)
}

func mutationBadgeText(m pluginui.SlotMutation) string {
	if b := strings.TrimSpace(m.Surface.Badge); b != "" {
		return b
	}
	if m.Surface.Meta != nil {
		if b, ok := m.Surface.Meta["badge"].(string); ok && strings.TrimSpace(b) != "" {
			return strings.TrimSpace(b)
		}
		if cnt, ok := m.Surface.Meta["count"]; ok && cnt != nil {
			s := fmt.Sprintf("%v", cnt)
			if s != "" && s != "0" {
				return s
			}
		}
	}
	return ""
}

func mutationBadgeTone(m pluginui.SlotMutation) string {
	if m.Surface.Meta != nil {
		if tone, ok := m.Surface.Meta["tone"].(string); ok && tone != "" {
			return tone
		}
	}
	return "brand"
}

func renderPluginAugmentBadges(id string, augments []pluginui.SlotMutation, colors func() studio.Colors) {
	for _, aug := range augments {
		txt := mutationBadgeText(aug)
		if txt == "" {
			txt = strings.TrimSpace(aug.Surface.Title)
		}
		if txt == "" {
			continue
		}
		tone := mutationBadgeTone(aug)
		ui.Badge(txt).
			Label("Sidebar Badge " + id + " " + aug.ID).
			Style(
				studio.BadgeStyle(colors, tone),
				s.Height(18),
				s.Padding(0, 6),
				s.FontSize(10.5),
				s.NoShrink(true),
			)
	}
}

func (w *WelcomeWindow) renderPluginSidebarNavItem(it pluginui.ResolvedItem, colors func() studio.Colors) {
	if it.Mutation == nil {
		return
	}
	m := *it.Mutation
	route := firstNonEmptyStr(m.Surface.Route, m.PluginID+"/"+m.ID)
	navID := PluginNavID(route)
	title := firstNonEmptyStr(m.Surface.Title, m.ID)
	iconName := firstNonEmptyStr(m.Surface.Icon, "puzzle")

	studio.SidebarNavRow(studio.NavRowOptions{
		ID:      navID,
		Label:   title,
		Title:   title,
		Tooltip: m.Surface.Tooltip,
		Selected: func() bool {
			return w.detailID.Get() == "" && strings.TrimSpace(w.searchQuery.Get()) == "" && w.selectedNav.Get() == navID
		},
		OnClick: func() {
			if m.Surface.Route != "" || m.Surface.Action == "" {
				w.NavigatePluginRoute(route)
			}
			if m.Surface.Action != "" {
				w.emitPluginAction(m.PluginID, firstNonEmptyStr(m.Surface.SurfaceID, "welcome.sidebar.nav"), m.Surface.Action, m.Surface.Meta)
			}
		},
		RenderIcon: func(hovered func() bool) ui.Element {
			return ui.Box().
				Style(
					s.Width(studio.SidebarIconBoxSize),
					s.Height(studio.SidebarIconBoxSize),
					s.Align(s.Center),
					s.Justify(s.Center),
					s.NoShrink(true),
				).Children(func() {
				welcomeLineIcon(iconName, 15, 1.65, studio.MutedIconColor)
			})
		},
		Trailing: func() {
			if badge := mutationBadgeText(m); badge != "" {
				ui.Badge(badge).
					Label("Sidebar Badge " + navID).
					Style(
						studio.BadgeStyle(colors, mutationBadgeTone(m)),
						s.Height(18),
						s.Padding(0, 6),
						s.FontSize(10.5),
						s.NoShrink(true),
					)
			}
			renderPluginAugmentBadges(navID, it.Augments, colors)
		},
	}, colors)
}

func (w *WelcomeWindow) findPluginPageMutation(route string) (pluginui.SlotMutation, bool) {
	slots := w.pluginSlots()
	if slots == nil || route == "" {
		return pluginui.SlotMutation{}, false
	}
	evalCtx := w.slotEvalCtx()
	norm := strings.TrimPrefix(route, "/")

	matchMut := func(m pluginui.SlotMutation) bool {
		r := strings.TrimPrefix(m.Surface.Route, "/")
		return r != "" && (m.Surface.Route == route || r == norm)
	}

	pageRes := slots.ResolveSlot(pluginui.SlotWelcomePage, nil, evalCtx)
	for _, it := range pageRes.Items {
		if it.Mutation != nil && matchMut(*it.Mutation) {
			return *it.Mutation, true
		}
	}

	navRes := slots.ResolveSlot(pluginui.SlotWelcomeSidebarNav, nil, evalCtx)
	for _, it := range navRes.Items {
		if it.Mutation != nil && matchMut(*it.Mutation) {
			return *it.Mutation, true
		}
	}

	// Sub-route fallback: match the stack's root route if present.
	stack := w.pluginRouteStack.Peek()
	if len(stack) > 1 && stack[0] != route {
		rootNorm := strings.TrimPrefix(stack[0], "/")
		for _, it := range pageRes.Items {
			if it.Mutation != nil {
				r := strings.TrimPrefix(it.Mutation.Surface.Route, "/")
				if r != "" && (it.Mutation.Surface.Route == stack[0] || r == rootNorm) {
					return *it.Mutation, true
				}
			}
		}
		for _, it := range navRes.Items {
			if it.Mutation != nil {
				r := strings.TrimPrefix(it.Mutation.Surface.Route, "/")
				if r != "" && (it.Mutation.Surface.Route == stack[0] || r == rootNorm) {
					return *it.Mutation, true
				}
			}
		}
	}
	return pluginui.SlotMutation{}, false
}

func (w *WelcomeWindow) resolvePluginRouteTitle(route string) string {
	if mut, ok := w.findPluginPageMutation(route); ok {
		if mut.Surface.Route == route && mut.Surface.Title != "" {
			return mut.Surface.Title
		}
		if mut.Surface.Title != "" {
			return mut.Surface.Title
		}
	}
	return route
}

func (w *WelcomeWindow) renderPluginPageView(_ context.Context, activeRoute string, colors func() studio.Colors) {
	scroll := w.scrollFor("plugin-route:" + activeRoute)
	ui.ScrollView().
		TrackScroll(scroll).
		Label("Plugin Page " + activeRoute).
		Style(
			s.Grow(1),
			s.MinHeight(0),
			s.Width(s.Fill),
			s.Padding(6, studio.ContentPadX, 32, studio.ContentPadX),
			s.Gap(16),
		).Children(func() {
		ui.Dynamic(func() {
			_ = w.pluginRev.Get()
			_ = w.dataRev.Get()

			mut, hasMut := w.findPluginPageMutation(activeRoute)
			pluginID := mut.PluginID
			var surfID, entry string
			var mode pluginui.SurfaceMode
			if hasMut {
				surfID = mut.Surface.SurfaceID
				entry = mut.Surface.Entry
				mode = mut.Surface.Mode
			}

			// First check for an explicit sub-route SDUI surface (e.g. "welcome.page:<activeRoute>").
			if mode != pluginui.SurfaceModeWebView {
				if surf, ok := w.resolveSDUISurface(pluginID,
					"welcome.page:"+activeRoute,
					activeRoute,
					surfID,
					mut.ID,
				); ok {
					pluginui.RenderSDUI(surf, w.sduiRenderContext(colors, surf.PluginID, surf.SurfaceID, map[string]any{
						"route": activeRoute,
					}))
					return
				}
			}

			// Next check Mode B WebViewSurfaceHost.
			if mode == pluginui.SurfaceModeWebView || entry != "" {
				targetSurfID := firstNonEmptyStr(surfID, "welcome.page:"+activeRoute, mut.ID, activeRoute)
				host := w.resolveWebViewHost(pluginID, targetSurfID, entry)
				if host == nil && pluginID != "" {
					// Fallback lookup by route surface ID.
					host = w.resolveWebViewHost(pluginID, "welcome.page:"+activeRoute, entry)
				}
				if host != nil {
					host.SetRoute(activeRoute)
					studio.StudioCard("Plugin WebView Page Card "+activeRoute, colors, s.Of(s.Padding(12), s.Align(s.Stretch), s.Gap(8)), func() {
						w.renderWelcomeWebView(host, "Plugin WebView Page "+activeRoute, 0, colors)
					})
					return
				}
			}

			// Check if SurfacePool already has a surface matching this route directly.
			if pool := w.pluginSurfaces(); pool != nil && pluginID != "" {
				for _, sid := range []string{"welcome.page:" + activeRoute, activeRoute, surfID} {
					if sid == "" {
						continue
					}
					if host, ok := pool.Get(pluginID, sid); ok && host != nil {
						host.SetRoute(activeRoute)
						studio.StudioCard("Plugin WebView Page Card "+activeRoute, colors, s.Of(s.Padding(12), s.Align(s.Stretch), s.Gap(8)), func() {
							w.renderWelcomeWebView(host, "Plugin WebView Page "+activeRoute, 0, colors)
						})
						return
					}
				}
			}

			// Empty fallback if neither SDUI nor WebView has been mounted yet.
			studio.StudioCard("Plugin Page Empty Card", colors, s.Of(s.Padding(40, 20), s.Align(s.Center), s.Gap(8)), func() {
				welcomeLineIcon("puzzle", 26, 1.5, studio.SubtleIconColor)
				ui.Text(welcomeText("Plugin Page", "插件页面")).Style(
					s.FontSize(14),
					s.FontWeight(s.Semibold),
					s.Dynamic(func() s.Attr { return s.TextColor(colors().TextPrimary) }),
				)
				ui.Text(activeRoute).Style(
					s.FontSize(12),
					s.Dynamic(func() s.Attr { return s.TextColor(colors().TextSecondary) }),
				)
			})
		})
	})
}

func (w *WelcomeWindow) renderPluginHeaderActions(colors func() studio.Colors) {
	slots := w.pluginSlots()
	if slots == nil {
		return
	}
	res := slots.ResolveSlot(pluginui.SlotWelcomeHeaderActions, nil, w.slotEvalCtx())
	for _, it := range res.Items {
		if it.Mutation == nil {
			continue
		}
		m := *it.Mutation
		if m.Surface.Mode == pluginui.SurfaceModeSDUI {
			if surf, ok := w.resolveSDUISurface(m.PluginID, firstNonEmptyStr(m.Surface.SurfaceID, m.ID)); ok {
				pluginui.RenderSDUI(surf, w.sduiRenderContext(colors, m.PluginID, surf.SurfaceID, nil))
				continue
			}
		}
		label := firstNonEmptyStr(m.Surface.Title, m.ID)
		icon := firstNonEmptyStr(m.Surface.Icon, "sparkles")
		w.headerActionBtn(label, icon, func() {
			if m.Surface.Route != "" && m.Surface.Action == "" {
				w.NavigatePluginRoute(m.Surface.Route)
				return
			}
			w.emitPluginAction(m.PluginID, firstNonEmptyStr(m.Surface.SurfaceID, pluginui.SlotWelcomeHeaderActions), firstNonEmptyStr(m.Surface.Action, m.ID), m.Surface.Meta)
		}, colors)
	}
}
