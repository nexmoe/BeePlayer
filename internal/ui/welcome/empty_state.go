package welcome

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/ui/emptystate"
	"github.com/nexmoe/BeePlayer/internal/ui/studio"
)

// Rebuild only when entering or leaving TV mode, including on an already empty page.
func (w *WelcomeWindow) renderEmptyState(cfg emptystate.Config) {
	ui.DynamicOn(w.isBigScreen, func(tv bool) {
		if !tv {
			emptystate.Render(cfg)
			return
		}
		large := cfg
		large.Scale = 1.7
		large.BindAction = func(btn ui.Element, label string, activate func()) {
			w.registerFocusElement(w.currentFocusScope(), "empty:"+label, btn, false, activate)
			btn.FocusRing(false).Style(s.Dynamic(func() s.Attr {
				return s.Of(s.BorderWidth(studio.BigScreenFocusRingOverlayWidth), s.BorderColor(s.Transparent),
					s.Focused(s.BorderColor(cfg.Colors().Title), s.Scale(studio.BigScreenFocusScale)))
			}))
		}
		emptystate.Render(large)
	})
}
