package sidebar

import (
	"fmt"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/plugin"
	"github.com/nexmoe/BeePlayer/internal/pluginui"
	beeui "github.com/nexmoe/BeePlayer/internal/ui"
	"github.com/nexmoe/BeePlayer/internal/ui/emptystate"
	"github.com/nexmoe/BeePlayer/internal/ui/sidebar/chrome"
)

const playlistPluginMenuTimeout = 150 * time.Millisecond

// SetPluginUI attaches optional PluginUI subsystems (SlotRegistry, SDUISurfaceStore, action callback)
// to the sidebar controller. Safe when any or all arguments are nil.
func (c *Controller) SetPluginUI(
	reg *pluginui.SlotRegistry,
	sdui *pluginui.SDUISurfaceStore,
	onAction func(pluginui.ActionEvent),
) {
	c.pluginUIMu.Lock()
	oldUnsub := c.pluginRegUnsub
	c.pluginRegUnsub = nil
	c.pluginReg = reg
	c.pluginSDUI = sdui
	c.onPluginAction = onAction
	if reg != nil {
		c.pluginRegUnsub = reg.Subscribe(func() {
			rev := reg.Revision()
			c.dispatch(func() {
				c.pluginRegRev.Set(rev)
			})
		})
	}
	c.pluginUIMu.Unlock()

	if oldUnsub != nil {
		oldUnsub()
	}

	var initRev uint64
	if reg != nil {
		initRev = reg.Revision()
	}
	c.dispatch(func() {
		c.pluginRegRev.Set(initRev)
		c.pluginUISig.Update(func(v uint64) uint64 { return v + 1 })
	})
}

func (c *Controller) pluginUIDeps() (*pluginui.SlotRegistry, *pluginui.SDUISurfaceStore, func(pluginui.ActionEvent)) {
	c.pluginUIMu.RLock()
	defer c.pluginUIMu.RUnlock()
	return c.pluginReg, c.pluginSDUI, c.onPluginAction
}

func (c *Controller) cleanupPluginUI() {
	c.pluginUIMu.Lock()
	unsub := c.pluginRegUnsub
	c.pluginRegUnsub = nil
	c.pluginUIMu.Unlock()
	if unsub != nil {
		unsub()
	}
}

func (c *Controller) pluginRenderContext() pluginui.RenderContext {
	_, _, onAction := c.pluginUIDeps()
	return pluginui.RenderContext{
		VisualStyle:   pluginui.SurfaceStyleCinema,
		CinemaPalette: c.playerPalette,
		OnAction:      onAction,
	}
}

func (c *Controller) dispatchPluginAction(mut pluginui.SlotMutation, slotID string, extra map[string]any) {
	_, _, onAction := c.pluginUIDeps()
	if onAction == nil {
		return
	}
	action := mut.Surface.Action
	if action == "" {
		action = mut.ID
	}
	payload := map[string]any{
		"slot":       slotID,
		"mutationId": mut.ID,
	}
	for k, v := range extra {
		payload[k] = v
	}
	onAction(pluginui.ActionEvent{
		PluginID:  mut.PluginID,
		SurfaceID: mut.Surface.SurfaceID,
		Action:    action,
		Payload:   payload,
	})
}

// ShowPluginTab opens the sidebar directly on a top-level plugin tab identified by "<pluginId>:<mutationId>".
func (c *Controller) ShowPluginTab(tabKey string) {
	if tabKey == "" {
		return
	}
	c.reopenPluginTab(tabKey)
	c.activeCustomTab.Set(tabKey)
	c.collapsedEdgeNear.Set(false)
	c.collapsedTabHovered.Set(false)
	c.lastGroup.Set(GroupPluginTab)
	c.setTrailingGroup(GroupPluginTab)
}

// ActivePluginTab returns the currently selected top-level plugin tab key ("<pluginId>:<mutationId>"),
// or "" if a built-in tab is active.
func (c *Controller) ActivePluginTab() string {
	if c.trailingGroup.Peek() != GroupPluginTab {
		return ""
	}
	return c.activeCustomTab.Peek()
}

func (c *Controller) isPluginTabClosed(tabKey string) bool {
	c.pluginUIMu.RLock()
	defer c.pluginUIMu.RUnlock()
	return c.closedPluginTabs[tabKey]
}

func (c *Controller) closePluginTab(tabKey string) {
	c.pluginUIMu.Lock()
	if c.closedPluginTabs == nil {
		c.closedPluginTabs = make(map[string]bool)
	}
	c.closedPluginTabs[tabKey] = true
	c.pluginUIMu.Unlock()

	if c.trailingGroup.Peek() == GroupPluginTab && c.activeCustomTab.Peek() == tabKey {
		c.activeCustomTab.Set("")
		c.Show(beeui.SidebarTranscript)
	}
	c.pluginClosedRev.Update(func(v uint64) uint64 { return v + 1 })
}

func (c *Controller) reopenPluginTab(tabKey string) {
	c.pluginUIMu.Lock()
	existed := c.closedPluginTabs[tabKey]
	delete(c.closedPluginTabs, tabKey)
	c.pluginUIMu.Unlock()
	if existed {
		c.pluginClosedRev.Update(func(v uint64) uint64 { return v + 1 })
	}
}

func (c *Controller) resolveTopLevelPluginTabsTracked() []pluginui.SlotMutation {
	_ = c.pluginUISig.Get()
	_ = c.pluginRegRev.Get()
	_ = c.pluginClosedRev.Get()
	reg, _, _ := c.pluginUIDeps()
	if reg == nil {
		return nil
	}
	builtins := []pluginui.BuiltinItem{
		{ID: string(beeui.SidebarTranscript), AnchorID: pluginui.AnchorMainSidebarTranscript},
		{ID: string(beeui.SidebarPlaylist), AnchorID: pluginui.AnchorMainSidebarPlaylist},
		{ID: string(beeui.SidebarPlugins), AnchorID: pluginui.AnchorMainSidebarPlugins},
	}
	resolved := reg.ResolveSlot(pluginui.SlotMainSidebarTabs, builtins, nil)
	var out []pluginui.SlotMutation
	for _, it := range resolved.Items {
		if it.IsBuiltin() || it.Mutation == nil {
			continue
		}
		key := it.Mutation.PluginID + ":" + it.Mutation.ID
		if c.isPluginTabClosed(key) {
			continue
		}
		out = append(out, *it.Mutation)
	}
	return out
}

// renderCustomPluginTabPane renders the body for a top-level main.sidebar.tabs plugin tab
// using Mode A SDUI or an attached Mode B WebView.
func (c *Controller) renderCustomPluginTabPane() {
	ui.Column().
		Label("Plugin Sidebar Tab Pane").
		Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill), s.Align(s.Stretch)).
		Children(func() {
			ui.Dynamic(func() {
				_ = c.webViewRev.Get()
				tabs := c.resolveTopLevelPluginTabsTracked()
				activeKey := c.activeCustomTab.Get()
				tk := chrome.Cinema

				var activeMut *pluginui.SlotMutation
				for i := range tabs {
					k := tabs[i].PluginID + ":" + tabs[i].ID
					if k == activeKey {
						cp := tabs[i]
						activeMut = &cp
						break
					}
				}
				if activeMut == nil && len(tabs) > 0 {
					cp := tabs[0]
					activeMut = &cp
					activeKey = cp.PluginID + ":" + cp.ID
				}
				if activeMut == nil {
					var actions []emptystate.Action
					if c.actions.OpenSettingsWindow != nil {
						actions = append(actions, emptystate.Action{
							Label:   i18n.T("sidebar.managePlugins"),
							Primary: true,
							OnClick: func() {
								c.actions.OpenSettingsWindow("plugin")
							},
						})
					}
					emptystate.Render(emptystate.Config{
						Label:        "Plugin Tab Empty State",
						Illustration: emptystate.PluginsIllustration(),
						Title:        i18n.T("sidebar.noActivePluginTab"),
						Description:  i18n.T("sidebar.noPluginTabsHint"),
						Actions:      actions,
						FillHeight:   true,
					})
					return
				}

				_, sduiStore, _ := c.pluginUIDeps()
				if activeMut.Surface.Mode == pluginui.SurfaceModeWebView {
					wv := c.getWebView(activeKey)
					if wv == nil {
						wv = c.getWebView(activeMut.PluginID)
					}
					if wv != nil {
						ui.WebView(wv).
							Label("Plugin Tab WebView").
							Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill))
						return
					}
				}

				if sduiStore != nil {
					surfID := activeMut.Surface.SurfaceID
					if surfID == "" {
						surfID = activeMut.ID
					}
					// A player entry may mount after the tab is first selected.
					// Fall back to a global contribution until a local tree arrives.
					var surf *pluginui.SDUISurface
					ctx := c.pluginRenderContext()
					if c.core != nil {
						local := sduiStore.GetOrCreate(activeMut.PluginID, pluginui.PlayerSidebarID(surfID, c.core.Label()))
						if local.VersionSignal().Get() > 0 {
							surf = local
							if dispatch := ctx.OnAction; dispatch != nil {
								ctx.OnAction = func(ev pluginui.ActionEvent) {
									ev.SurfaceID = surfID
									dispatch(ev)
								}
							}
						}
					}
					if surf == nil {
						surf = sduiStore.GetOrCreate(activeMut.PluginID, surfID)
					}
					ui.ScrollView().
						Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill)).
						Children(func() {
							ui.Column().
								Style(s.Width(s.Fill), s.Padding(12, 16), s.Gap(10), s.Align(s.Stretch)).
								Children(func() {
									pluginui.RenderSDUI(surf, ctx)
								})
						})
					return
				}

				ui.Column().
					Style(s.Grow(1), s.Align(s.Center), s.Justify(s.Center), s.Padding(24), s.Gap(8)).
					Children(func() {
						ui.Text(activeMut.Surface.Title).Style(s.FontSize(13), s.TextColor(tk.TextSecondary))
					})
			})
		})
}

// ---------------------------------------------------------------------------
// Playlist context menu contributions with a per-plugin timeout
// ---------------------------------------------------------------------------

// PlaylistMenuBuilder abstracts *plugin.PluginInstance.BuildPlaylistMenu for clean testing.
type PlaylistMenuBuilder interface {
	BuildPlaylistMenu(index int) (any, error)
}

type parsedPlaylistMenuItem struct {
	Title     string
	Enabled   bool
	Checked   bool
	Separator bool
	Action    string
	OnClick   func()
	Children  []parsedPlaylistMenuItem
}

func collectPlaylistMenuItems(
	plugins *plugin.Manager,
	playerLabel string,
	itemIndex int,
	timeout time.Duration,
) []parsedPlaylistMenuItem {
	if plugins == nil || playerLabel == "" {
		return nil
	}
	instances := plugins.InstancesForPlayer(playerLabel)
	if len(instances) == 0 {
		return nil
	}
	builders := make([]PlaylistMenuBuilder, len(instances))
	for i, inst := range instances {
		builders[i] = inst
	}
	return collectPlaylistMenuFromBuilders(builders, itemIndex, timeout)
}

func collectPlaylistMenuFromBuilders(
	builders []PlaylistMenuBuilder,
	itemIndex int,
	timeout time.Duration,
) []parsedPlaylistMenuItem {
	if len(builders) == 0 {
		return nil
	}
	if timeout <= 0 {
		timeout = playlistPluginMenuTimeout
	}
	var out []parsedPlaylistMenuItem
	for _, b := range builders {
		if b == nil {
			continue
		}
		raw, ok := invokePlaylistBuilderWithTimeout(b, itemIndex, timeout)
		if !ok || raw == nil {
			continue
		}
		items := parsePlaylistMenuValue(raw)
		if len(items) > 0 {
			out = append(out, items...)
		}
	}
	return out
}

func invokePlaylistBuilderWithTimeout(b PlaylistMenuBuilder, itemIndex int, timeout time.Duration) (any, bool) {
	type res struct {
		val any
		err error
	}
	ch := make(chan res, 1)
	go func() {
		v, err := b.BuildPlaylistMenu(itemIndex)
		ch <- res{val: v, err: err}
	}()
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case r := <-ch:
		if r.err != nil {
			return nil, false
		}
		return r.val, true
	case <-timer.C:
		// Guard: slow plugin timed out (>150ms); skip gracefully without stalling context menu.
		return nil, false
	}
}

func parsePlaylistMenuValue(raw any) []parsedPlaylistMenuItem {
	switch v := raw.(type) {
	case map[string]any:
		if it, ok := parsePlaylistMenuMap(v); ok {
			return []parsedPlaylistMenuItem{it}
		}
	case []any:
		out := make([]parsedPlaylistMenuItem, 0, len(v))
		for _, elem := range v {
			if m, ok := elem.(map[string]any); ok {
				if it, ok := parsePlaylistMenuMap(m); ok {
					out = append(out, it)
				}
			}
		}
		return out
	case []map[string]any:
		out := make([]parsedPlaylistMenuItem, 0, len(v))
		for _, m := range v {
			if it, ok := parsePlaylistMenuMap(m); ok {
				out = append(out, it)
			}
		}
		return out
	}
	return nil
}

func parsePlaylistMenuMap(m map[string]any) (parsedPlaylistMenuItem, bool) {
	if sep, ok := m["separator"].(bool); ok && sep {
		return parsedPlaylistMenuItem{Separator: true}, true
	}
	title, _ := m["title"].(string)
	if strings.TrimSpace(title) == "" {
		if lbl, ok := m["label"].(string); ok {
			title = lbl
		}
	}
	if strings.TrimSpace(title) == "" {
		return parsedPlaylistMenuItem{}, false
	}
	enabled := true
	if en, ok := m["enabled"].(bool); ok {
		enabled = en
	}
	checked := false
	if sel, ok := m["selected"].(bool); ok {
		checked = sel
	} else if chk, ok := m["checked"].(bool); ok {
		checked = chk
	}
	it := parsedPlaylistMenuItem{
		Title:   title,
		Enabled: enabled,
		Checked: checked,
	}
	if act, ok := m["action"].(string); ok {
		it.Action = act
	} else if fn, ok := m["action"].(func()); ok {
		it.OnClick = fn
	}
	if sub, ok := m["items"]; ok {
		it.Children = parsePlaylistMenuValue(sub)
	} else if sub, ok := m["children"]; ok {
		it.Children = parsePlaylistMenuValue(sub)
	}
	return it, true
}

func appendParsedPlaylistMenuItems(
	m *ui.Menu,
	items []parsedPlaylistMenuItem,
	itemIndex int,
	onAction func(pluginui.ActionEvent),
) {
	for i, raw := range items {
		it := raw
		if it.Separator {
			m.Separator()
			continue
		}
		if len(it.Children) > 0 {
			m.Submenu(it.Title, func(sub *ui.Menu) {
				appendParsedPlaylistMenuItems(sub, it.Children, itemIndex, onAction)
			}).Disabled(!it.Enabled)
			continue
		}
		mi := m.Item(it.Title).
			ID(fmt.Sprintf("beeplayer.playlist.item.%d", i)).
			Disabled(!it.Enabled).
			Checked(it.Checked)
		if it.OnClick != nil {
			mi.OnClick(it.OnClick)
		} else if onAction != nil {
			action := it.Action
			if action == "" {
				action = it.Title
			}
			mi.OnClick(func() {
				onAction(pluginui.ActionEvent{
					PluginID: "beeplayer.playlist",
					Action:   action,
					Payload:  map[string]any{"index": itemIndex, "title": it.Title},
				})
			})
		}
	}
}
