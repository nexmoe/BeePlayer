package welcome

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/ui/studio"
)

type tvSettingsHost interface {
	SelectedPage() string
	SetTVControls(studio.TVControls)
}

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
			if tv, ok := host.(tvSettingsHost); ok && w.isBigScreen() {
				const scope = "nav:" + NavSettings
				// The keyboard restores its opener on dismissal. Wait until the
				// selected settings page is measured before moving off Search.
				var pending string
				ui.AfterFrame(func() {
					key := pending
					pending = ""
					if key != "" && w.tvScope() == scope && !w.focusTVControl(key) {
						w.focusTVControl("category:" + tv.SelectedPage())
					}
				})
				tv.SetTVControls(studio.TVControls{
					FocusSearchHit: func(key string) { pending = key },
					Popup:          w.bindTVMenu,
					Register: func(key string, el ui.Element, activate func()) {
						w.registerFocusElement(scope, key, el, false, activate)
						// Let arrows move between rows without opening a closed select.
						el.OnKey(w.tvSettingsKey)
					},
					RegisterSlider: func(key string, el ui.Element, step func(int) bool) {
						w.registerTVTarget(gamepadTarget{Element: el, scope: scope, key: key, step: step})
						w.bindTVControlArrows(el)
						el.OnKey(w.tvSettingsKey)
					},
					RegisterInput: func(key string, inp *ui.TextInputElement, value *ui.Signal[string], secret bool) {
						w.registerTVInput(scope, key, inp, value, secret, nil)
						w.bindTVFormKeys(inp)
					},
					RegisterSearch: func(inp *ui.TextInputElement, query *ui.Signal[string]) {
						w.registerTVInput(scope, "header:search", inp, query, false, nil)
						w.bindTVSearchKeys(inp)
					},
				})
				ui.OnCleanup(func() { tv.SetTVControls(studio.TVControls{}) })
			}
			host.EmbeddedView()()
		})
	})
}

func (w *WelcomeWindow) tvSettingsKey(ev ui.KeyEvent) bool {
	if ev.Mods == 0 && (ev.Key == ui.KeyDown || ev.Key == ui.KeyUp) && w.tvScope() == "nav:"+NavSettings {
		w.tvKey(ev)
		return true // Do not open SelectBase or adjust a slider at a row boundary.
	}
	return w.tvKey(ev)
}
