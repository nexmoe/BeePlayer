package sidebar

import (
	"sort"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/plugin"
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

func (c *Controller) renderPluginsPane() {
	ui.Column().
		Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill), s.Align(s.Stretch)).
		Children(func() {
			ui.Dynamic(func() {
				_ = c.webViewRev.Get()
				list := c.sidebarPluginsSorted()
				tk := c.tokensTracked()
				if len(list) == 0 {
					ui.Column().
						Style(s.Grow(1), s.Align(s.Center), s.Justify(s.Center), s.Padding(24), s.Gap(8)).
						Children(func() {
							ui.Icon(sbIcon("plugins")).Style(s.Width(26), s.Height(26), s.TextColor(tk.textMuted))
							ui.Text(i18n.T("sidebar.noPluginTabs")).
								Style(s.FontSize(13), s.TextColor(tk.textSecondary))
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
						s.Padding(10, 16),
						s.Gap(6),
						s.Align(s.Center),
						s.NoShrink(true),
						s.BorderWidth(0, 0, 1, 0),
						s.BorderColor(tk.hairline),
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
										ui.Animate(controlPressTransition),
										s.Pressed(s.Scale(0.96)),
										s.When(active, s.Background(tk.accent.Alpha(0.12)), s.BorderColor(tk.accent.Alpha(0.45)), s.TextColor(tk.textPrimary)),
										s.When(!active, s.Background(s.Transparent), s.BorderColor(s.Transparent), s.TextColor(tk.textSecondary), s.Hover(s.Background(tk.hoverBg), s.TextColor(tk.textPrimary))),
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
								Style(s.FontSize(12.5), s.TextColor(tk.textSecondary))
						})
				}
			})
		})
}
