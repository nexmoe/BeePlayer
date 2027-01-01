package ui

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/i18n"
)

// LogoButton keeps the original artwork and layout on platforms without
// a desktop menu. The menu button owns clicks inside the draggable header.
func (a AppActions) LogoButton(artwork func()) {
	if a.QuickMenu == nil {
		artwork()
		return
	}
	label := i18n.T("osc.titlebar.appMenu")
	ui.ButtonBase().
		Label(label).
		Tooltip(label).
		Menu(a.QuickMenu).
		Style(s.Cursor(s.CursorPointer), s.Radius(6), s.Hover(s.Opacity(0.8))).
		Children(artwork)
}
