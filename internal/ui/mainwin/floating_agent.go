package mainwin

import (
	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/ui/sidebar/agentpane"
	"github.com/nexmoe/BeePlayer/internal/ui/sidebar/chrome"
	"github.com/nexmoe/BeePlayer/internal/ui/studio"
)

type floatingAgentHost interface {
	Agent() *agentpane.Workspace
	FloatingAgent() *agentpane.FloatingWindow
	OpenFloatingAgent(ui.Rect)
}

func (w *MainWindow) floatingAgentHost() floatingAgentHost {
	host, _ := w.sidebars.(floatingAgentHost)
	return host
}

func (w *MainWindow) renderCinemaAgentControl(layout ui.Reader[CinemaOSCLayout], host floatingAgentHost) {
	window := host.FloatingAgent()
	label := i18n.T("settings.ai.title")
	showLabel := func() bool { return layout.Get().Mode == CinemaOSCModeWide }
	button := ui.ButtonBase().Label(label).Tooltip(label).
		MaterialFunc(func() ui.Material { return agentpane.LauncherMaterial(!w.useVideoGlass()) }).
		IgnoreInput(window.Visible).AccessHidden(window.Visible).
		Style(
			s.NoShrink(true), s.Align(s.Center), s.Justify(s.Center),
			s.Padding(0, 8), s.Gap(5), s.Cursor(s.CursorPointer),
			s.TextColor(s.RGBA(255, 255, 255, 0.94)),
			s.Dynamic(func() s.Attr {
				lay := layout.Get()
				height, slop := lay.IconBtnSize-4, lay.HitSlop
				if w.isMobileChrome() {
					slop = max(slop, (44-height)/2)
				}
				attrs := []s.Attr{s.Height(height), s.MinWidth(height + 8), s.Radius(height / 2), s.HitSlop(slop)}
				if !w.useVideoGlass() {
					attrs = append(attrs, s.Background(s.RGBA(255, 255, 255, 0.10)))
				}
				if window.Visible() {
					attrs = append(attrs, s.Opacity(0))
				}
				return s.Of(attrs...)
			}),
		).
		OnClick(func() {
			if w.isMobileChromePeek() {
				mygo.Haptics.Selection()
			}
			w.closeOSCPopovers()
			w.closeMobileSheets()
			w.FadeInControls()
			host.OpenFloatingAgent(w.agentLauncher.Bounds())
		})
	w.agentLauncher = button
	ui.OnCleanup(func() {
		if w.agentLauncher == button {
			w.agentLauncher = ui.Element{}
		}
	})
	button.Children(func() {
		ui.Icon(chrome.Icon("sparkles")).PassThrough(true).Role(ui.RoleNone).
			Style(s.Dynamic(func() s.Attr {
				size := layout.Get().IconSize - 3
				return s.Of(s.Width(size), s.Height(size), s.NoShrink(true))
			}))
		ui.Show(showLabel, func() {
			ui.Text(label).PassThrough(true).Role(ui.RoleNone).
				Style(s.FontSize(11.5), s.FontWeight(s.Medium), s.SingleLine(true))
		})
	})
}

func (w *MainWindow) renderFloatingAgent() {
	host := w.floatingAgentHost()
	if host == nil {
		return
	}
	window, workspace := host.FloatingAgent(), host.Agent()
	window.Mount()
	ui.OnCleanup(func() {
		window.Hide(ui.Rect{}, false, true)
		workspace.DismissOverlays()
	})
	ctx := ui.Current()
	size, safeArea := ctx.Size(), ctx.SafeArea()
	window.Render(agentpane.FloatingWindowOptions{
		Workspace: workspace,
		Colors:    func() studio.Colors { return studio.DarkColors },
		Area: func(expanded bool, bar ui.TitleBar) ui.Rect {
			sz, safe := size.Get(), safeArea.Get()
			left, right := safe.Left+16, safe.Right+16
			if expanded {
				right = safe.Right
			}
			top, bottom := max(bar.Bottom, safe.Top)+12, max(64, safe.Bottom+16)
			return ui.Rect{X: left, Y: top, W: max(0, sz.Width-left-right), H: max(0, sz.Height-top-bottom)}
		},
		AlignRightWhenExpanded: func() bool { return true },
		Dismiss:                func() { w.dismissFloatingAgent(true) },
		Minimize:               func() { w.dismissFloatingAgent(false) },
		Back:                   w.backFloatingAgent,
	})
}

func (w *MainWindow) backFloatingAgent() bool {
	host := w.floatingAgentHost()
	if host == nil || !ui.Untrack(host.FloatingAgent().IsOpen) {
		return false
	}
	window := host.FloatingAgent()
	switch {
	case host.Agent().DismissOverlays():
	case window.Expanded.Peek():
		window.SetExpanded(false)
	default:
		w.dismissFloatingAgent(true)
	}
	return true
}

func (w *MainWindow) dismissFloatingAgent(resetFrame bool) {
	host := w.floatingAgentHost()
	window := host.FloatingAgent()
	anchor := window.MorphOrigin()
	if w.agentLauncher.Valid() {
		anchor = w.agentLauncher.Bounds()
	}
	w.FadeInControls()
	window.Hide(anchor, true, resetFrame)
	host.Agent().DismissOverlays()
}
