package sidebar

import (
	"fmt"
	"sort"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/plugin"
	"github.com/nexmoe/BeePlayer/internal/ui/theme"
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
		Style(s.Grow(1), s.Width(s.Fill), s.Align(s.Stretch)).
		Children(func() {
			ui.Dynamic(func() {
				_ = c.webViewRev.Get()
				list := c.sidebarPluginsSorted()
				if len(list) == 0 {
					ui.Column().
						Style(s.Grow(1), s.Align(s.Center), s.Justify(s.Center), s.Padding(20), s.Gap(8)).
						Children(func() {
							ui.Icon(theme.Icon("plugins")).Style(s.Width(28), s.Height(28), s.TextColor(s.Palette.TextMuted))
							ui.Text("No plugin sidebar tabs active").
								Style(s.FontSize(12.5), s.TextColor(s.Palette.TextMuted))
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

				// Plugin tab switcher + DevTool shortcut
				ui.Row().
					Style(s.Padding(8, 12), s.Gap(6), s.Align(s.Center), s.BorderWidth(0, 0, 1, 0), s.BorderColor(s.Palette.Border)).
					Children(func() {
						ui.Row().Style(s.Grow(1), s.Gap(4), s.Overflow(s.ScrollX)).Children(func() {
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
										s.Padding(5, 10),
										s.Radius(6),
										s.When(active, s.Background(s.Palette.Accent), s.TextColor(s.Palette.AccentText)),
										s.When(!active, s.Background(s.Palette.Surface), s.TextColor(s.Palette.Text)),
									)).
									OnClick(func() { c.activePlugin.Set(id) }).
									Children(func() {
										ui.Text(tabName).Style(s.FontSize(11.5), s.NoWrap(true))
									})
							}
						})

						ui.Button("DevTool").
							Tooltip("Open Plugin DevTool").
							OnClick(func() {
								if c.actions.OpenPluginDevTool != nil {
									c.actions.OpenPluginDevTool(currentID)
								}
							})
					})

				// Plugin WebView container
				if wv := c.getWebView(currentID); wv != nil {
					ui.WebView(wv).
						Label("Plugin Sidebar WebView").
						Style(s.Grow(1), s.Width(s.Fill))
				} else {
					ui.Column().
						Style(s.Grow(1), s.Align(s.Center), s.Justify(s.Center), s.Padding(20), s.Gap(8)).
						Children(func() {
							ui.Text(fmt.Sprintf("Loading plugin view (%s)…", currentID)).
								Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
						})
				}
			})
		})
}
