package welcome

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/ui/studio"
)

// renderEmptyHomeOnboarding renders a calm, focused first-run Home view when
// there are no configured sources or playback history yet: one centered prompt
// with two clear actions (Open Video / Add Source), plus a subtle single-line
// default-player prompt underneath when not yet configured.
func (w *WelcomeWindow) renderEmptyHomeOnboarding(colors func() studio.Colors) {
	ui.Column().
		Label("Empty Home Onboarding").
		Style(
			s.Width(s.Fill),
			s.Gap(28),
			s.Align(s.Center),
			s.Justify(s.Center),
			s.Dynamic(func() s.Attr {
				if isCompactLayout() {
					return s.Padding(40, CompactPagePadX, 24, CompactPagePadX)
				}
				return s.Padding(96, PagePadX, 32, PagePadX)
			}),
		).Children(func() {
		ui.Column().
			Style(
				s.Width(s.Fill),
				s.MaxWidth(440),
				s.Align(s.Center),
				s.Gap(14),
			).Children(func() {
			if bmp := studio.BrandLogoMarkBitmap(); bmp != nil {
				ui.Image(bmp).
					Fit(ui.Contain).
					Label("Onboarding Brand Mark").
					Style(
						s.Width(52),
						s.Height(52),
						s.NoShrink(true),
					)
			}

			ui.Text(i18n.T("welcome.onboarding.title")).Style(
				s.FontSize(20),
				s.FontWeight(s.Semibold),
				s.LetterSpacing(-0.3),
				s.TextAlign(s.Center),
				s.Dynamic(func() s.Attr { return s.TextColor(colors().TextPrimary) }),
			)

			ui.Text(i18n.T("welcome.onboarding.subtitle")).Style(
				s.FontSize(13),
				s.LineHeight(1.5),
				s.TextAlign(s.Center),
				s.Dynamic(func() s.Attr { return s.TextColor(colors().TextSecondary) }),
			)

			ui.Row().
				Style(
					s.Width(s.Fill),
					s.Wrap(true),
					s.Padding(8, 0, 0, 0),
					s.Align(s.Center),
					s.Justify(s.Center),
					s.Gap(10),
				).Children(func() {
				ui.ButtonBase().
					Label(i18n.T("welcome.quickOpen.openFile")).
					OnClick(w.triggerOpenFile).
					Style(
						studio.PrimaryBtnStyle(colors),
						s.Height(36),
						s.Radius(999),
						s.Padding(0, 18),
						s.Gap(6),
						s.Align(s.Center),
						s.Justify(s.Center),
					).Children(func() {
					welcomeLineIcon("folder-open", 14, 1.8, func(bool) s.Color { return s.Hex("#FFFFFF") })
					ui.Text(i18n.T("welcome.quickOpen.openFile")).Style(s.FontSize(13), s.FontWeight(s.Semibold))
				})

				ui.ButtonBase().
					Label(i18n.T("welcome.quickOpen.connectSources")).
					OnClick(func() { w.openAddSourceModal() }).
					Style(
						studio.SecondaryBtnStyle(colors),
						s.Height(36),
						s.Radius(999),
						s.Padding(0, 18),
						s.Gap(6),
						s.Align(s.Center),
						s.Justify(s.Center),
					).Children(func() {
					welcomeLineIcon("plus", 14, 1.8, studio.MutedIconColor)
					ui.Text(i18n.T("welcome.quickOpen.connectSources")).Style(s.FontSize(13), s.FontWeight(s.Medium))
				})
			})
		})

		ui.Box().
			Role(ui.RoleNone).
			Style(s.Width(s.Fill), s.MaxWidth(520), s.Padding(12, 0, 0, 0)).
			Children(func() {
				w.renderDefaultPlayerBannerSlot(colors)
			})
	})
}
