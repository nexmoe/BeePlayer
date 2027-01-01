package sidebar

import (
	"sort"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/plugin"
	"github.com/nexmoe/BeePlayer/internal/ui/emptystate"
	"github.com/nexmoe/BeePlayer/internal/ui/sidebar/chrome"
)

func (c *Controller) sidebarPluginsSorted() []*plugin.ManagedPlugin {
	if c.plugins == nil {
		return nil
	}
	list := c.plugins.SidebarTabPlugins()
	sort.Slice(list, func(i, j int) bool {
		return list[i].Manifest.Identifier < list[j].Manifest.Identifier
	})
	return list
}

func (c *Controller) renderPluginsPane(panelWidth ui.Reader[float32]) {
	ui.Column().
		Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill), s.Align(s.Stretch)).
		Children(func() {
			ui.Dynamic(func() {
				_ = c.webViewRev.Get()
				list := c.sidebarPluginsSorted()
				tk := chrome.Cinema
				if len(list) == 0 {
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
						Label:        "Plugins Empty State",
						Illustration: emptystate.PluginsIllustration(),
						Title:        i18n.T("sidebar.noPluginTabs"),
						Description:  i18n.T("sidebar.noPluginTabsHint"),
						Actions:      actions,
						FillHeight:   true,
					})
					return
				}

				currentID := c.activePlugin.Get()
				found := false
				for _, p := range list {
					if p.Manifest.Identifier == currentID {
						found = true
						break
					}
				}
				if !found {
					currentID = list[0].Manifest.Identifier
				}

				// Clean flat plugin switcher + outline DevTool shortcut.
				ui.Row().
					Style(
						s.Gap(6),
						s.Align(s.Center),
						s.NoShrink(true),
						s.BorderWidth(0, 0, 1, 0),
						s.BorderColor(tk.Hairline),
						s.Dynamic(func() s.Attr {
							if panelWidth != nil {
								if pw := panelWidth.Get(); pw > 0 && pw < chrome.CompactBreakpoint {
									return s.Padding(10, 12)
								}
							}
							return s.Padding(10, 16)
						}),
					).
					Children(func() {
						ui.Row().Style(s.Grow(1), s.MinWidth(0), s.Gap(4), s.Overflow(s.ScrollX)).Children(func() {
							for _, mp := range list {
								id := mp.Manifest.Identifier
								tabName := mp.Manifest.SidebarTab["name"]
								if tabName == "" {
									tabName = mp.Manifest.Name
								}
								active := id == currentID
								ui.ButtonBase().
									Label(tabName).
									Style(s.Of(
										s.Height(28),
										s.Padding(0, 10),
										s.Radius(6),
										s.BorderWidth(1),
										s.Align(s.Center),
										s.Justify(s.Center),
										s.Cursor(s.CursorPointer),
										ui.Animate(chrome.ControlPress),
										s.Pressed(s.Scale(0.96)),
										s.When(active, s.Background(tk.Accent.Alpha(0.12)), s.BorderColor(tk.Accent.Alpha(0.45)), s.TextColor(tk.TextPrimary)),
										s.When(!active, s.Background(s.Transparent), s.BorderColor(s.Transparent), s.TextColor(tk.TextSecondary), s.Hover(s.Background(tk.HoverBg), s.TextColor(tk.TextPrimary))),
									)).
									OnClick(func() { c.activePlugin.Set(id) }).
									Children(func() {
										ui.Text(tabName).Style(s.FontSize(12), s.FontWeight(s.Medium), s.NoWrap(true))
									})
							}
						})

						c.outlineActionButton(i18n.T("sidebar.devTool"), func() {
							if c.actions.OpenPluginDevTool != nil {
								c.actions.OpenPluginDevTool(currentID)
							}
						}).Style(s.Height(28), s.NoShrink(true))
					})

				// Plugin WebView container
				if wv := c.getWebView(currentID); wv != nil {
					ui.WebView(wv).
						Label("Plugin Sidebar WebView").
						Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill))
				} else {
					ui.Column().
						Style(s.Grow(1), s.Align(s.Center), s.Justify(s.Center), s.Padding(24), s.Gap(8)).
						Children(func() {
							ui.Text(i18n.Tf("sidebar.loadingPluginView", map[string]any{"id": currentID})).
								Style(s.FontSize(12.5), s.TextColor(tk.TextSecondary))
						})
				}
			})
		})
}
