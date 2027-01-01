package welcome

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/ui/studio"
)

// renderSettingsView renders the inline Settings route inside WelcomeWindow,
// forming a two-layer sidebar layout on desktop (Layer 1: 80 DIP icon rail,
// Layer 2: 236 DIP Settings category sidebar, Right: Settings content canvas)
// and a compact two-level stack above the bottom navigation bar on narrow viewports.
func (w *WelcomeWindow) renderSettingsView(colors func() studio.Colors) {
	ui.Box().
		Label("Welcome Settings Page").
		Style(
			s.Grow(1),
			s.Width(s.Fill),
			s.MinWidth(0),
			s.MinHeight(0),
			s.Direction(s.Horizontal),
			s.Align(s.Stretch),
			s.Dynamic(func() s.Attr {
				return s.Background(colors().Canvas)
			}),
		).Children(func() {
		ui.Dynamic(func() {
			if w.settingsRev != nil {
				_ = w.settingsRev.Get()
			}
			host := w.settingsHost()
			if host == nil {
				ui.Column().
					Style(
						s.Grow(1),
						s.Width(s.Fill),
						s.Height(s.Fill),
						s.Align(s.Center),
						s.Justify(s.Center),
					).Children(func() {
					ui.Text(i18n.T("settings.windowTitle")).Style(
						s.FontSize(15),
						s.FontWeight(s.Semibold),
						s.Dynamic(func() s.Attr { return s.TextColor(colors().TextSecondary) }),
					)
				})
				return
			}
			host.EmbeddedView()()
		})
	})
}
