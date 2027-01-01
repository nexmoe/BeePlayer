// Permission labels and shield states adapted from Alma desktop-native/internal/app/hds_perm.go.
// Copyright (c) 2025-2026 yetone. MIT license, see THIRD_PARTY_LICENSES.md.
package agentpane

import (
	"context"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/harness"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/ui/sidebar/chrome"
)

func permissionLabel(mode string) string {
	switch mode {
	case harness.PermissionModeBypass:
		return i18n.T("sidebar.agent.permission.bypass")
	case harness.PermissionModeAuto:
		return i18n.T("sidebar.agent.permission.auto")
	}
	return i18n.T("sidebar.agent.permission.ask")
}

func permissionDetail(mode string) string {
	switch mode {
	case harness.PermissionModeBypass:
		return i18n.T("sidebar.agent.permission.bypassDetail")
	case harness.PermissionModeAuto:
		return i18n.T("sidebar.agent.permission.autoDetail")
	}
	return i18n.T("sidebar.agent.permission.askDetail")
}

func (a *Workspace) renderPermissionIcon(mode string, size float32) {
	tk := a.palette()
	icon, ink := "shield-check", tk.TextSecondary
	switch mode {
	case harness.PermissionModeBypass:
		icon, ink = "shield-off", s.Hex("#AC5708")
		if tk.Dark {
			ink = s.Hex("#F7B267")
		}
	case harness.PermissionModeAuto:
		icon = "shield-half"
	}
	ui.Icon(agentIcon(icon)).Label(permissionLabel(mode)).Style(s.Width(size), s.Height(size), s.NoShrink(true), s.TextColor(ink))
}

func (a *Workspace) choosePermissionMode(mode string) {
	if a.activeThreadID.Peek() == "" {
		a.ensureActiveTabThread()
	}
	svc, id := a.service(), a.activeThreadID.Peek()
	if svc == nil || id == "" {
		return
	}
	if err := svc.SetThreadPermissionMode(context.Background(), id, mode); err != nil {
		a.setComposerError(err.Error(), false)
		return
	}
	a.permissionMode.Set(mode)
	a.modelMenuOpen.Set(false)
}

func (a *Workspace) renderPermissionSubmenu(popoverView *ui.Signal[string]) {
	tk := a.palette()
	ui.Column().Style(s.Width(s.Fill)).Children(func() {
		a.renderModelSubmenuHeader(i18n.T("sidebar.agent.permission.title"), popoverView)
		ui.Column().Style(s.Width(s.Fill), s.Padding(4), s.Gap(2)).Children(func() {
			for _, mode := range []string{harness.PermissionModeAsk, harness.PermissionModeAuto, harness.PermissionModeBypass} {
				selected := func() bool { return a.permissionMode.Get() == mode }
				label := permissionLabel(mode)
				ui.ButtonBase().Label(label).
					Style(s.Width(s.Fill), s.Padding(8), s.Radius(12), s.Align(s.Center), s.Gap(8),
						s.Cursor(s.CursorPointer), s.Dynamic(func() s.Attr {
							if selected() {
								return s.Background(tk.Tint(0.10))
							}
							return s.Of(s.Background(s.Transparent), s.Hover(s.Background(tk.Tint(0.06))))
						})).
					OnClick(func() { a.choosePermissionMode(mode) }).
					Children(func() {
						a.renderPermissionIcon(mode, 16)
						ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Align(s.Start), s.Gap(2)).Children(func() {
							ui.Text(label).Style(s.FontSize(13.5), s.FontWeight(s.Medium), s.TextColor(tk.TextPrimary))
							ui.Text(permissionDetail(mode)).Style(s.Width(s.Fill), s.TextAlign(s.Start), s.FontSize(12), s.TextColor(tk.TextPrimary.Alpha(0.76)))
						})
						ui.Show(selected, func() {
							ui.Icon(chrome.Icon("check")).Style(s.Width(15), s.Height(15), s.NoShrink(true), s.TextColor(tk.Accent))
						})
					})
			}
		})
	})
}
