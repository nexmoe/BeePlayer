package welcome

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/ui/emptystate"
	"github.com/nexmoe/BeePlayer/internal/ui/studio"
)

// renderEmptyHomeOnboarding renders a calm, focused first-run Home view when
// there are no configured sources or playback history yet: one centered prompt
// with two clear actions (Open Video / Add Source), plus a subtle single-line
// default-player prompt underneath when not yet configured.
func (w *WelcomeWindow) renderEmptyHomeOnboarding(colors func() studio.Colors, fillHeight bool) {
	column := ui.Column().
		Label("Empty Home Onboarding").
		Style(
			s.Width(s.Fill),
			s.Gap(8),
			s.Align(s.Center),
			s.Justify(s.Center),
			s.Dynamic(func() s.Attr {
				padL := homePagePadLeft()
				padR := homePagePadRight()
				if isCompactLayout() {
					return s.Padding(16, padR, 16, padL)
				}
				return s.Padding(24, padR, 24, padL)
			}),
		)
	if fillHeight {
		column.Style(s.Grow(1))
	}
	column.Children(func() {
		w.renderEmptyState(emptystate.Config{
			Illustration: emptystate.MediaIllustration(),
			Title:        i18n.T("welcome.onboarding.title"),
			Description:  i18n.T("welcome.onboarding.subtitle"),
			Colors:       studio.EmptyStatePalette(colors),
			Actions: []emptystate.Action{
				{Label: i18n.T("welcome.quickOpen.openFile"), Primary: true, OnClick: w.triggerOpenFile},
				{Label: i18n.T("welcome.quickOpen.connectSources"), OnClick: w.showSourceChoices},
			},
		})

		ui.Box().
			Role(ui.RoleNone).
			Style(s.Width(s.Fill), s.MaxWidth(520), s.Padding(12, 0, 0, 0)).
			Children(func() {
				w.renderDefaultPlayerBannerSlot(colors)
			})
	})
}
