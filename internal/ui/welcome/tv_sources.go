package welcome

import (
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/gamepad"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/ui/studio"
)

const sourcesTVScope = "nav:" + NavSources

// A source occupies a full row. Keep vertical movement in the current column.
// In the connector grids, choose the adjacent row before comparing columns.
func sourceVerticalDistance(from, to gamepadTarget, a gamepad.Action) (distance, cross float32, ok bool) {
	origin, r := from.LayoutBounds(), to.LayoutBounds()
	distance = r.Y + r.H/2 - origin.Y - origin.H/2
	if a == gamepad.ActionUp {
		distance = -distance
	}
	if distance <= min(origin.H, r.H)/2 {
		return 0, 0, false
	}
	fromMore, toMore := strings.HasPrefix(from.key, "more:source:"), strings.HasPrefix(to.key, "more:source:")
	if to.key == "sources-clear" {
		return distance, 0, fromMore
	}
	if strings.HasPrefix(to.key, "source:") || toMore {
		return distance, 0, toMore == (fromMore || from.key == "sources-clear")
	}
	if strings.HasPrefix(from.key, "source:") || fromMore {
		return distance, r.X, true
	}
	dx := r.X + r.W/2 - origin.X - origin.W/2
	return distance, dx * dx, true
}

func (w *WelcomeWindow) sourceBack() bool {
	if !w.isBigScreenPeek() || w.tvScope() != sourcesTVScope {
		return false
	}
	cur := w.tvFocused(sourcesTVScope)
	if cur.scope == railScope {
		return false
	}
	if strings.HasPrefix(cur.key, "more:source:") {
		return w.focusTVControl(strings.TrimPrefix(cur.key, "more:"))
	}
	if w.sourcesSearchQuery.Peek() != "" {
		w.sourcesSearchQuery.Set("")
		return w.focusTVControl("header:search")
	}
	if cur.key == "header:search" {
		next := w.nextTVTarget(cur, gamepad.ActionDown)
		return next.Valid() && w.focusTVControl(next.key)
	}
	return false
}

// The same menu is reachable with Right + OK, Menu and the secondary button.
func (w *WelcomeWindow) renderSourceTVActions(src SourceItem, latest func() SourceItem, colors func() studio.Colors) {
	open := ui.NewSignal(false)
	label := i18n.T("welcome.detail.moreActions") + " " + src.Name
	btn := w.tvButton("more:source:"+src.ID, func() { open.Set(true) }).Label(label).
		Style(tvTactileIconBtnStyle(colors))
	btn.Children(func() { welcomeMoreDotsIcon(26, studio.PrimaryIconColor) })
	studio.AttachMenu(btn, open, label+" Menu", 340, colors, func(m *studio.MenuBuilder) {
		m.BindTVItems(w.bindTVMenu(open))
		item := latest()
		if !item.Kind.IsStreaming() && !item.ScanDisabled && item.Status != SourceScanning {
			label := i18n.T("welcome.action.rescan")
			if item.Status == SourceError {
				label = i18n.T("welcome.action.retryScan")
			}
			m.Item(label, false, func() { w.triggerRescanSource(src.ID) })
		}
		m.Item(i18n.T("welcome.sources.editBtn"), false, func() { w.openEditSourceModal(latest()) })
		m.Item(i18n.T("welcome.sources.removeBtn"), true, func() { w.openDeleteSourceDialog(latest()) })
	})
	btn.Role(ui.RoleButton).OnKey(w.tvKey)
}

func (w *WelcomeWindow) renderTVSourcePluginLinks(colors func() studio.Colors) {
	ui.Row().Style(s.Width(s.Fill), s.Gap(16)).Children(func() {
		link := func(key, label string, action func()) {
			w.tvButton(key, action).Label(label).Style(studio.SecondaryBtnStyle(colors), s.MinHeight(58),
				s.Padding(0, 24), s.Radius(29)).Children(func() {
				ui.Text(label).Role(ui.RoleNone).Style(s.FontSize(studio.BigScreenLayoutTokens(0).Type.Control), s.SingleLine(true))
			})
		}
		link("plugins:manage", i18n.T("welcome.sources.managePluginsBtn"), w.openPluginsSettings)
		link("plugins:docs", i18n.T("welcome.sources.pluginBannerDocsBtn"), func() { w.openAboutExternalURL(welcomeSourcePluginDocsURL) })
		if w.deps.EnsureAgent != nil {
			link("plugins:ask-agent", i18n.T("welcome.sources.pluginBannerAskAgentBtn"), w.askAgentToDevelopSourcePlugin)
		}
	})
}
